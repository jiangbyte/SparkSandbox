"""编排器核心：初始化、脱敏、编译与公共辅助。

Copyright (c) 2026 SparkSandbox
Author: Charlie
"""

from __future__ import annotations

import asyncio
import base64
import os
import tempfile
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path
from typing import Any

from spark_sandbox.config import ServerConfig
from spark_sandbox.engine import FileStore, SandboxError, SandboxWorkerPool
from spark_sandbox.engine.binary import default_binary_path
from spark_sandbox.engine.compile_cache import CompileCache
from spark_sandbox.engine.sanitize import sanitize_relative_path
from spark_sandbox.languages import LanguagesConfig, default_languages_path, load_languages
from spark_sandbox.orchestrator.helpers import make_redactor, pack_stdio, resolve_file_entry, single_language_config
from spark_sandbox.orchestrator.util import EngineResult, read_text, truncate
from spark_sandbox.types import (
    CgroupConfig,
    IsolationConfig,
    Limits,
    ProcessResult,
    RunUser,
    Stage,
    Status,
)


class OrchestratorCore:
    """沙箱编排器核心状态与公共方法。"""

    def __init__(self, config: ServerConfig) -> None:
        self.config = config
        languages_path = Path(config.languages_file) if config.languages_file else default_languages_path()
        self.languages: LanguagesConfig = load_languages(
            languages_path,
            enabled=config.enabled_languages,
            compile_limits=config.default_compile_limits,
        )
        binary = Path(config.binary) if config.binary else default_binary_path()
        self.binary = binary
        self.file_store = FileStore(
            config.file_store_root,
            max_bytes=config.file_store_max_bytes,
            ttl_seconds=config.file_store_ttl_seconds,
        )
        self.compile_cache = CompileCache(
            config.compile_cache_root,
            max_bytes=config.compile_cache_max_bytes,
            ttl_seconds=config.compile_cache_ttl_seconds,
            enabled=config.compile_cache_enabled,
        )
        Path(config.workspace_root).mkdir(parents=True, exist_ok=True)
        from spark_sandbox.orchestrator.util import ensure_workspace_accessible

        ensure_workspace_accessible(Path(config.workspace_root))
        # 请求准入与 worker 池对齐：过多线程只会空等 borrow
        admit = max(1, min(config.max_concurrency, max(config.worker_pool_size * 2, config.worker_pool_size)))
        self._admit_limit = admit
        self.pool = SandboxWorkerPool(
            pool_size=config.worker_pool_size,
            binary=binary,
            languages=self.languages,
            borrow_timeout=config.borrow_timeout,
            allow_emergency_worker=config.allow_emergency_worker,
            max_queue_wait_seconds=config.max_queue_wait_seconds,
            prewarm=True,
        )
        self._semaphore = asyncio.Semaphore(admit)
        self.admission = self._semaphore
        # HTTP 同步编排线程池：仅承载 run_limited 顶层任务，禁止在其内再 submit 自身
        self._executor = ThreadPoolExecutor(
            max_workers=admit,
            thread_name_prefix="spark-req",
        )
        self.request_executor = self._executor
        # 测例扇出专用池：与请求池隔离，避免嵌套死锁
        case_workers = max(
            config.worker_pool_size,
            min(max(config.case_parallelism, 1), config.worker_pool_size * 2),
            2,
        )
        self._case_executor = ThreadPoolExecutor(
            max_workers=case_workers,
            thread_name_prefix="spark-case",
        )
        self.isolation = config.isolation
        self.cgroup = config.cgroup
        self._closed = False
        self._sessions: dict[str, dict[str, str]] = {}

    def close(self) -> None:
        """关闭 worker 池与线程池。"""
        if self._closed:
            return
        self._closed = True
        self.pool.close()
        self._case_executor.shutdown(wait=False, cancel_futures=True)
        self._executor.shutdown(wait=False, cancel_futures=True)

    async def run_limited(self, fn, *args, **kwargs):
        """在并发信号量限制下，于请求线程池中执行同步编排函数。"""
        async with self._semaphore:
            loop = asyncio.get_running_loop()
            return await loop.run_in_executor(self._executor, lambda: fn(*args, **kwargs))

    def case_inflight_limit(self, requested: int | None) -> int:
        """测例并行度：不超过 worker 池大小（每测例需要独占一个引擎 worker）。"""
        want = requested if requested is not None else self.config.case_parallelism
        want = max(1, int(want))
        return max(1, min(want, self.config.worker_pool_size))

    def isolation_for_language(
        self,
        language: str,
        isolation: IsolationConfig | None = None,
    ) -> IsolationConfig:
        """合并语言级 isolate_network 覆盖到隔离配置。"""
        base = isolation or self.isolation
        if not self.languages.has(language):
            return base
        lang = self.languages.get(language)
        if lang.isolate_network is None:
            return base
        data = base.to_dict()
        data["isolate_network"] = lang.isolate_network
        return IsolationConfig.from_dict(data)

    def variables_for_language(
        self,
        language: str,
        variables: dict[str, str] | None = None,
    ) -> dict[str, str]:
        """合并语言 default_variables 与请求 variables（请求优先）。"""
        out: dict[str, str] = {}
        if self.languages.has(language):
            out.update(self.languages.get(language).default_variables)
        if variables:
            out.update({str(k): str(v) for k, v in variables.items()})
        return out

    def _redactor(self, *extra: str | Path):
        return make_redactor(self.config, *extra)

    def _default_user(self) -> RunUser:
        """选择沙箱内运行用户：root 用默认 nobody，否则用当前 uid/gid。"""
        if hasattr(os, "geteuid") and os.geteuid() == 0:
            return RunUser()
        if hasattr(os, "getuid") and hasattr(os, "getgid"):
            return RunUser(uid=os.getuid(), gid=os.getgid())
        return RunUser()

    def _parse_engine_result(
        self,
        raw: dict[str, Any],
        *,
        stdout_path: Path | None = None,
        stderr_path: Path | None = None,
        redactor=None,
    ) -> EngineResult:
        """将引擎 JSON 结果解析为 ``EngineResult``，并读取 stdout/stderr。"""
        try:
            status = Status(raw.get("status", "internal_error"))
        except ValueError:
            status = Status.INTERNAL_ERROR
        try:
            stage = Stage(raw.get("stage", "none"))
        except ValueError:
            stage = Stage.NONE
        compile_pr = ProcessResult.from_dict(raw.get("compile"))
        run_pr = ProcessResult.from_dict(raw.get("run"))
        limit = self.config.capture_output_limit
        stdout = read_text(stdout_path, limit) if stdout_path else ""
        stderr = read_text(stderr_path, limit) if stderr_path else ""
        message = str(raw.get("message", ""))
        compiler_output = truncate(str(raw.get("compiler_output", "")), limit)
        if redactor is not None:
            message = redactor.redact(message)
            compiler_output = redactor.redact(compiler_output)
            compile_pr.message = redactor.redact(compile_pr.message)
            run_pr.message = redactor.redact(run_pr.message)
        return EngineResult(
            status=status,
            stage=stage,
            message=message,
            compiler_output=compiler_output,
            compile=compile_pr,
            run=run_pr,
            stdout=stdout,
            stderr=stderr,
            raw=raw,
        )

    def _pack(
        self,
        stdout: str,
        stderr: str,
        *,
        policy: str,
        name_prefix: str,
        redactor,
        max_stdout_bytes: int | None = None,
        max_stderr_bytes: int | None = None,
        output_mode: str | None = None,
    ) -> dict[str, Any]:
        effective = policy
        if output_mode == "full":
            effective = "inline"
        elif output_mode == "preview":
            effective = "summary"
        elif output_mode == "file_id":
            effective = "file_id"
        return pack_stdio(
            stdout=stdout,
            stderr=stderr,
            file_store=self.file_store,
            redactor=redactor,
            policy=effective,
            inline_limit=self.config.inline_output_limit,
            preview_bytes=self.config.output_preview_bytes,
            name_prefix=name_prefix,
            max_stdout_bytes=max_stdout_bytes,
            max_stderr_bytes=max_stderr_bytes,
        )

    def _feedback(self, status: str, run: dict[str, Any], stderr: str, message: str) -> dict[str, Any]:
        tail = stderr[-2000:] if stderr else ""
        return {
            "status": status,
            "signal": int(run.get("signal") or 0),
            "exit_code": int(run.get("exit_code") or 0),
            "stderr_tail": tail,
            "message": message,
        }

    def _materialize_run_files(
        self,
        work: Path,
        files: dict[str, Any] | None,
        session_id: str | None,
    ) -> tuple[dict[str, str], dict[str, str], bool]:
        """写入附加文件，返回 (extra_files, extra_files_b64, allow_file_io)。"""
        extra_files: dict[str, str] = {}
        extra_files_b64: dict[str, str] = {}
        allow = False
        if session_id and session_id in self._sessions:
            for rel, fid in self._sessions[session_id].items():
                try:
                    safe = sanitize_relative_path(rel)
                except ValueError:
                    continue
                data = self.file_store.read_bytes(fid)
                if data is None:
                    continue
                target = work / safe
                target.parent.mkdir(parents=True, exist_ok=True)
                target.write_bytes(data)
                allow = True
        for rel, spec in (files or {}).items():
            try:
                safe = sanitize_relative_path(str(rel))
            except ValueError as exc:
                raise SandboxError(str(exc)) from exc
            data = resolve_file_entry(spec, self.file_store)
            target = work / safe
            target.parent.mkdir(parents=True, exist_ok=True)
            target.write_bytes(data)
            try:
                text = data.decode("utf-8")
                if "\x00" not in text:
                    extra_files[safe] = text
                else:
                    extra_files_b64[safe] = base64.b64encode(data).decode("ascii")
            except UnicodeDecodeError:
                extra_files_b64[safe] = base64.b64encode(data).decode("ascii")
            allow = True
        return extra_files, extra_files_b64, allow

    def _compile_once(
        self,
        *,
        work: Path,
        language: str,
        source: str,
        limits: Limits,
        compile_limits: Limits,
        isolation: IsolationConfig,
        cgroup: CgroupConfig,
        redactor,
        variables: dict[str, str] | None = None,
    ) -> tuple[ProcessResult, str, Path | None, Status | None, str]:
        """编译一次；返回 compile_info, compiler_output, prepared_exe, early_status, early_message。"""
        lang = self.languages.get(language)
        if lang.compile is None:
            return ProcessResult(Status.SUCCEEDED, Stage.NONE), "", None, None, ""

        # 语言 YAML 中的 compile.limits 优先于服务端 default_compile_limits
        effective_compile_limits = lang.compile.limits or compile_limits

        work.mkdir(parents=True, exist_ok=True)
        prep_dir = work / "prep"
        prep_dir.mkdir(exist_ok=True)

        cache_key = CompileCache.fingerprint(
            language=language,
            source=source,
            compile_argv=lang.compile.argv,
            compile_env=lang.compile.env,
            compile_limits=effective_compile_limits.to_dict(),
            exe_filename=lang.exe_filename,
        )
        cached = self.compile_cache.materialize(cache_key, prep_dir)
        if cached is not None:
            hit = ProcessResult(
                status=Status.SUCCEEDED,
                stage=Stage.COMPILE,
                message="compile cache hit",
            )
            return hit, "", cached, None, ""

        stdin_path = prep_dir / "stdin.txt"
        stdout_path = prep_dir / "stdout.txt"
        stderr_path = prep_dir / "stderr.txt"
        stdin_path.write_text("", encoding="utf-8")
        stdout_path.write_bytes(b"")
        stderr_path.write_bytes(b"")

        from spark_sandbox.languages import CommandSpec

        override = single_language_config(
            lang,
            compile_spec=CommandSpec(
                argv=list(lang.compile.argv),
                env=list(lang.compile.env),
                seccomp=lang.compile.seccomp,
                limits=effective_compile_limits,
            ),
        )

        request = {
            "language": language,
            "workspace": str(prep_dir),
            "source_files": {lang.source_filename: source},
            "stdin_path": str(stdin_path),
            "stdout_path": str(stdout_path),
            "stderr_path": str(stderr_path),
            "allow_file_io": False,
            "run_user": self._default_user().to_dict(),
            "limits": limits.to_dict(),
            "isolation": isolation.to_dict(),
            "cgroup": cgroup.to_dict(),
            "extra_files": {},
            "extra_files_base64": {},
            "variables": dict(variables or {}),
        }
        worker = self.pool.borrow(timeout=self.config.borrow_timeout)
        try:
            raw = worker.request(
                request,
                languages=override,
                timeout=self.config.request_timeout or None,
            )
        finally:
            self.pool.return_worker(worker)
        er = self._parse_engine_result(
            raw, stdout_path=stdout_path, stderr_path=stderr_path, redactor=redactor
        )
        if er.status == Status.COMPILE_FAILED or er.compile.status == Status.COMPILE_FAILED:
            return er.compile, er.compiler_output, None, Status.COMPILE_FAILED, er.message or "compile failed"
        exe_path = prep_dir / lang.exe_filename
        prepared = prep_dir if not exe_path.exists() else exe_path
        try:
            self.compile_cache.store(cache_key, prepared)
        except OSError:
            pass
        return er.compile, er.compiler_output, prepared, None, ""

