"""沙箱 Worker：管理持久化 sparksandbox 子进程与 JSON 行协议。

Copyright (c) 2026 SparkSandbox
Author: Charlie
"""

from __future__ import annotations

import itertools
import json
import logging
import os
import select
import subprocess
import tempfile
import threading
import time
import atexit
from pathlib import Path
from typing import Any, Mapping, Protocol

from .binary import default_binary_path

logger = logging.getLogger("spark_sandbox.engine.worker")


class LanguagesWritable(Protocol):
    """可写出语言配置的协议（文件路径或内存对象均可）。"""

    def write_json(self, path: str | Path) -> Path: ...

    def to_dict(self) -> dict[str, Any]: ...


class SandboxError(RuntimeError):
    """沙箱可执行文件无法启动或返回非法输出时抛出。"""


class SandboxQueueTimeout(SandboxError):
    """池中所有 worker 在排队预算内均不可用时抛出。"""


class SandboxWorker:
    """单个长期存活的引擎 worker 进程封装。

    通过 stdin/stdout 的 JSON Lines 协议发送 judge/ping/shutdown 请求。
    """

    def __init__(
        self,
        *,
        binary: str | os.PathLike[str] | None = None,
        languages: str | os.PathLike[str] | LanguagesWritable,
        max_requests: int = 10000,
    ) -> None:
        self.binary = Path(binary) if binary is not None else default_binary_path()
        self.languages = languages
        self.max_requests = max_requests
        self._tmp: tempfile.TemporaryDirectory[str] | None = None
        self._languages_path: Path | None = None
        self._proc: subprocess.Popen[str] | None = None
        self._lock = threading.Lock()
        self._ids = itertools.count(1)
        self._request_count = 0
        self._emergency = False
        atexit.register(self.close)

    @property
    def ready(self) -> bool:
        """worker 子进程是否仍在运行。"""
        return self._proc is not None and self._proc.poll() is None

    @property
    def request_count(self) -> int:
        """自启动以来已处理的请求数。"""
        return self._request_count

    def start(self) -> SandboxWorker:
        """启动（或在已运行时复用）worker 子进程。"""
        if self._proc is not None and self._proc.poll() is None:
            return self
        self.close()
        self._tmp = tempfile.TemporaryDirectory(prefix="spark-worker-")
        tmp = Path(self._tmp.name)
        self._languages_path = self._languages_path_for_worker(tmp)
        self._proc = subprocess.Popen(
            [str(self.binary), "worker", "--languages", str(self._languages_path)],
            text=True,
            stdin=subprocess.PIPE,
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
            bufsize=1,
        )
        self._request_count = 0
        return self

    def close(self) -> None:
        """向 worker 发送 shutdown 并清理临时目录。"""
        proc = self._proc
        self._proc = None
        if proc is not None and proc.poll() is None:
            try:
                if proc.stdin is not None:
                    proc.stdin.write(json.dumps({"id": "shutdown", "type": "shutdown"}) + "\n")
                    proc.stdin.flush()
            except (BrokenPipeError, OSError):
                pass
            try:
                proc.wait(timeout=1)
            except subprocess.TimeoutExpired:
                proc.kill()
                proc.wait(timeout=2)
        if self._tmp is not None:
            self._tmp.cleanup()
            self._tmp = None
        self._languages_path = None

    def request(
        self,
        request: Mapping[str, Any],
        *,
        languages: str | os.PathLike[str] | LanguagesWritable | None = None,
        timeout: float | None = None,
        request_type: str = "judge",
    ) -> dict[str, Any]:
        """发送一条 worker 请求（judge / interactive）并返回引擎 result 字典。"""
        with self._lock:
            if self._request_count >= self.max_requests:
                self.close()
            self.start()
            proc = self._proc
            if proc is None or proc.stdin is None or proc.stdout is None:
                raise SandboxError("sandbox worker is not available")
            request_id = str(next(self._ids))
            payload: dict[str, Any] = {
                "id": request_id,
                "type": request_type,
                "payload": dict(request),
            }
            if languages is not None and not self._same_languages(languages):
                _attach_languages_payload(payload, languages)
            try:
                proc.stdin.write(json.dumps(payload, separators=(",", ":")) + "\n")
                proc.stdin.flush()
                line = _read_worker_line(proc, timeout)
            except (BrokenPipeError, OSError) as exc:
                stderr = proc.stderr.read() if proc.stderr is not None else ""
                self.close()
                raise SandboxError(stderr or str(exc)) from exc
            except subprocess.TimeoutExpired as exc:
                self.close()
                raise SandboxError(f"sandbox worker request timeout after {exc.timeout:.1f}s") from exc
            if not line:
                stderr = proc.stderr.read() if proc.stderr is not None else ""
                self.close()
                raise SandboxError(stderr or "sandbox worker exited without a response")
            self._request_count += 1
            response = json.loads(line)
            if response.get("id") != request_id:
                raise SandboxError(f"sandbox worker response id mismatch: {response!r}")
            if not response.get("ok", False):
                raise SandboxError(response.get("error", "sandbox worker request failed"))
            return dict(response.get("result", {}))

    def ping(self, timeout: float | None = None) -> bool:
        """发送 ping 探测 worker 是否健康。"""
        with self._lock:
            if not self.ready:
                return False
            proc = self._proc
            if proc is None or proc.stdin is None or proc.stdout is None:
                return False
            try:
                request_id = str(next(self._ids))
                proc.stdin.write(json.dumps({"id": request_id, "type": "ping"}) + "\n")
                proc.stdin.flush()
                line = _read_worker_line(proc, timeout)
                return bool(line and json.loads(line).get("ok"))
            except (BrokenPipeError, OSError, subprocess.TimeoutExpired):
                self.close()
                return False

    def _languages_path_for_worker(self, tmp: Path) -> Path:
        """解析或写出本 worker 使用的 languages.json 路径。"""
        if isinstance(self.languages, (str, os.PathLike)):
            return Path(self.languages)
        path = tmp / "languages.json"
        self.languages.write_json(path)
        return path

    def _same_languages(
        self, languages: str | os.PathLike[str] | LanguagesWritable
    ) -> bool:
        """判断请求侧语言配置是否与 worker 启动时一致。"""
        if languages is self.languages:
            return True
        if isinstance(languages, (str, os.PathLike)) and isinstance(
            self.languages, (str, os.PathLike)
        ):
            return Path(languages) == Path(self.languages)
        return False


def _attach_languages_payload(
    payload: dict[str, Any],
    languages: str | os.PathLike[str] | LanguagesWritable,
) -> None:
    """将语言覆盖写入请求载荷（路径或内联字典）。"""
    if isinstance(languages, (str, os.PathLike)):
        payload["languages_path"] = str(languages)
    else:
        payload["languages"] = languages.to_dict()


def _read_worker_line(proc: subprocess.Popen[str], timeout: float | None) -> str:
    """从 worker stdout 读取一行；可带超时。"""
    stdout = proc.stdout
    if stdout is None:
        raise SandboxError("sandbox worker stdout is not available")
    if timeout is None or timeout <= 0:
        return stdout.readline()

    fd = stdout.fileno()
    deadline = time.monotonic() + timeout
    chunks = bytearray()
    while b"\n" not in chunks:
        remaining = deadline - time.monotonic()
        if remaining <= 0:
            raise subprocess.TimeoutExpired(proc.args, timeout)
        ready, _, _ = select.select([fd], [], [], remaining)
        if not ready:
            raise subprocess.TimeoutExpired(proc.args, timeout)
        chunk = os.read(fd, 4096)
        if not chunk:
            break
        chunks.extend(chunk)
    return chunks.decode("utf-8", errors="replace")
