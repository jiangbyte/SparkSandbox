"""单次 run 与 SSE 流式执行。

Copyright (c) 2026 SparkSandbox
Author: Charlie
"""

from __future__ import annotations

import base64
import tempfile
import threading
import time
from pathlib import Path
from typing import Any, Iterator

from spark_sandbox.engine import SandboxError
from spark_sandbox.engine.sanitize import sanitize_relative_path
from spark_sandbox.types import CgroupConfig, IsolationConfig, Limits, Status

from spark_sandbox.orchestrator.util import ensure_workspace_accessible, read_text


class RunOps:
    def run_sync(
        self,
        *,
        language: str,
        code: str,
        stdin: str | None = None,
        files: dict[str, Any] | None = None,
        fetch_files: list[str] | None = None,
        limits: Limits | None = None,
        compile_limits: Limits | None = None,
        isolation: IsolationConfig | None = None,
        cgroup: CgroupConfig | None = None,
        result_policy: str = "auto",
        output_mode: str | None = None,
        max_stdout_bytes: int | None = None,
        max_stderr_bytes: int | None = None,
        session_id: str | None = None,
        variables: dict[str, str] | None = None,
    ) -> dict[str, Any]:
        """同步执行单次 run：写工作区、调引擎、返回状态与输出。"""
        if not self.languages.has(language):
            raise SandboxError(f"unsupported language: {language}")
        lang = self.languages.get(language)
        limits = limits or self.config.default_limits
        compile_limits = compile_limits or self.config.default_compile_limits
        isolation = self.isolation_for_language(language, isolation)
        cgroup = cgroup or self.cgroup
        run_vars = self.variables_for_language(language, variables)
        fetch_files = fetch_files or []
        redactor = self._redactor()

        with tempfile.TemporaryDirectory(prefix="spark-run-", dir=self.config.workspace_root) as tmp:
            work = Path(tmp)
            ensure_workspace_accessible(work)
            redactor = self._redactor(work)
            stdin_path = work / "stdin.txt"
            stdout_path = work / "stdout.txt"
            stderr_path = work / "stderr.txt"
            stdin_path.write_text(stdin or "", encoding="utf-8")
            stdout_path.write_bytes(b"")
            stderr_path.write_bytes(b"")

            extra_files, extra_files_b64, allow_file_io = self._materialize_run_files(
                work, files, session_id
            )

            from spark_sandbox.engine.compile_cache import COMPILE_ARTIFACT_SKIP_NAMES
            from spark_sandbox.engine.fsutil import link_or_copy, link_tree
            from spark_sandbox.orchestrator.helpers import single_language_config
            from spark_sandbox.types import ProcessResult, Stage

            source_files = {lang.source_filename: code}
            compile_info = ProcessResult(status=Status.SUCCEEDED, stage=Stage.NONE)
            compiler_output = ""
            languages_override = None

            if lang.compile is not None:
                compile_info, compiler_output, prepared, early, early_msg = self._compile_once(
                    work=work / "build",
                    language=language,
                    source=code,
                    limits=limits,
                    compile_limits=compile_limits,
                    isolation=isolation,
                    cgroup=cgroup,
                    redactor=redactor,
                    variables=run_vars,
                )
                if early is not None:
                    return redactor.redact_obj(
                        {
                            "status": early.value,
                            "message": early_msg,
                            "compiler_output": compiler_output,
                            "compile": compile_info.to_dict(),
                            "run": ProcessResult(status=Status.SUCCEEDED, stage=Stage.NONE).to_dict(),
                            "files": {},
                            "feedback": self._feedback(
                                early.value, {}, "", early_msg or compiler_output
                            ),
                            "session_id": session_id,
                            "stdout": "",
                            "stderr": "",
                        }
                    )
                if prepared is not None:
                    if prepared.is_dir():
                        link_tree(prepared, work, skip_names=COMPILE_ARTIFACT_SKIP_NAMES)
                    else:
                        link_or_copy(prepared, work / lang.exe_filename, mode=0o755)
                source_files = {lang.source_filename: ""}
                languages_override = single_language_config(lang, compile_spec=None)

            request = {
                "language": language,
                "workspace": str(work),
                "source_files": source_files,
                "stdin_path": str(stdin_path),
                "stdout_path": str(stdout_path),
                "stderr_path": str(stderr_path),
                "allow_file_io": allow_file_io,
                "run_user": self._default_user().to_dict(),
                "limits": limits.to_dict(),
                "isolation": isolation.to_dict(),
                "cgroup": cgroup.to_dict(),
                "extra_files": extra_files,
                "extra_files_base64": extra_files_b64,
                "variables": run_vars,
            }

            worker = self.pool.borrow(timeout=self.config.borrow_timeout)
            try:
                raw = worker.request(
                    request,
                    languages=languages_override,
                    timeout=self.config.request_timeout or None,
                )
            finally:
                self.pool.return_worker(worker)

            result = self._parse_engine_result(
                raw, stdout_path=stdout_path, stderr_path=stderr_path, redactor=redactor
            )
            packed = self._pack(
                result.stdout,
                result.stderr,
                policy=result_policy,
                name_prefix="run",
                redactor=redactor,
                max_stdout_bytes=max_stdout_bytes,
                max_stderr_bytes=max_stderr_bytes,
                output_mode=output_mode,
            )
            out_files: dict[str, str] = {}
            session_map: dict[str, str] = {}
            for rel in fetch_files:
                try:
                    safe = sanitize_relative_path(rel)
                except ValueError:
                    continue
                path = work / safe
                if path.is_file():
                    out_files[safe] = base64.b64encode(path.read_bytes()).decode("ascii")
                    if session_id:
                        session_map[safe] = self.file_store.put_path(path, name=safe)
            if session_id and session_map:
                self._sessions.setdefault(session_id, {}).update(session_map)

            run_dict = result.run.to_dict()
            resp = {
                "status": result.status.value,
                "message": result.message,
                "compiler_output": compiler_output or result.compiler_output,
                "compile": compile_info.to_dict() if lang.compile is not None else result.compile.to_dict(),
                "run": run_dict,
                "files": out_files,
                "feedback": self._feedback(
                    result.status.value, run_dict, packed.get("stderr") or packed.get("stderr_preview") or "", result.message
                ),
                "session_id": session_id,
                **packed,
            }
            return redactor.redact_obj(resp)

    def iter_run_stream_events(
        self,
        *,
        language: str,
        code: str,
        stdin: str | None = None,
        files: dict[str, Any] | None = None,
        fetch_files: list[str] | None = None,
        limits: Limits | None = None,
        compile_limits: Limits | None = None,
        result_policy: str = "auto",
        session_id: str | None = None,
        variables: dict[str, str] | None = None,
    ) -> Iterator[dict[str, Any]]:
        """生成 SSE 事件：编译阶段事件 + 运行期 tail stdout 文件 + done。"""
        if not self.languages.has(language):
            yield {"event": "error", "data": {"message": f"unsupported language: {language}"}}
            return
        lang = self.languages.get(language)
        limits = limits or self.config.default_limits
        compile_limits = compile_limits or self.config.default_compile_limits
        isolation = self.isolation_for_language(language)
        cgroup = self.cgroup
        run_vars = self.variables_for_language(language, variables)
        fetch_files = fetch_files or []
        redactor = self._redactor()

        with tempfile.TemporaryDirectory(prefix="spark-stream-", dir=self.config.workspace_root) as tmp:
            work = Path(tmp)
            ensure_workspace_accessible(work)
            redactor = self._redactor(work)
            stdin_path = work / "stdin.txt"
            stdout_path = work / "stdout.txt"
            stderr_path = work / "stderr.txt"
            stdin_path.write_text(stdin or "", encoding="utf-8")
            stdout_path.write_bytes(b"")
            stderr_path.write_bytes(b"")
            extra_files, extra_files_b64, allow_file_io = self._materialize_run_files(
                work, files, session_id
            )

            from spark_sandbox.engine.compile_cache import COMPILE_ARTIFACT_SKIP_NAMES
            from spark_sandbox.engine.fsutil import link_or_copy, link_tree
            from spark_sandbox.orchestrator.helpers import single_language_config
            from spark_sandbox.types import ProcessResult, Stage

            source_files = {lang.source_filename: code}
            compile_info = ProcessResult(status=Status.SUCCEEDED, stage=Stage.NONE)
            compiler_output = ""
            languages_override = None

            yield {"event": "compile_start", "data": {"language": language}}
            if lang.compile is not None:
                compile_info, compiler_output, prepared, early, early_msg = self._compile_once(
                    work=work / "build",
                    language=language,
                    source=code,
                    limits=limits,
                    compile_limits=compile_limits,
                    isolation=isolation,
                    cgroup=cgroup,
                    redactor=redactor,
                    variables=run_vars,
                )
                yield {
                    "event": "compile_done",
                    "data": {
                        "status": compile_info.status.value,
                        "compile": compile_info.to_dict(),
                        "compiler_output": compiler_output,
                    },
                }
                if early is not None:
                    yield {
                        "event": "done",
                        "data": redactor.redact_obj(
                            {
                                "status": early.value,
                                "message": early_msg,
                                "compile": compile_info.to_dict(),
                                "run": ProcessResult(status=Status.SUCCEEDED, stage=Stage.NONE).to_dict(),
                                "feedback": self._feedback(early.value, {}, "", early_msg or ""),
                                "stdout": "",
                                "stderr": "",
                            }
                        ),
                    }
                    return
                if prepared is not None:
                    if prepared.is_dir():
                        link_tree(prepared, work, skip_names=COMPILE_ARTIFACT_SKIP_NAMES)
                    else:
                        link_or_copy(prepared, work / lang.exe_filename, mode=0o755)
                source_files = {lang.source_filename: ""}
                languages_override = single_language_config(lang, compile_spec=None)
            else:
                yield {
                    "event": "compile_done",
                    "data": {
                        "status": Status.SUCCEEDED.value,
                        "compile": compile_info.to_dict(),
                        "compiler_output": "",
                    },
                }

            request = {
                "language": language,
                "workspace": str(work),
                "source_files": source_files,
                "stdin_path": str(stdin_path),
                "stdout_path": str(stdout_path),
                "stderr_path": str(stderr_path),
                "allow_file_io": allow_file_io,
                "run_user": self._default_user().to_dict(),
                "limits": limits.to_dict(),
                "isolation": isolation.to_dict(),
                "cgroup": cgroup.to_dict(),
                "extra_files": extra_files,
                "extra_files_base64": extra_files_b64,
                "variables": run_vars,
            }

            holder: dict[str, Any] = {"raw": None, "error": None}

            def _do_request() -> None:
                worker = self.pool.borrow(timeout=self.config.borrow_timeout)
                try:
                    holder["raw"] = worker.request(
                        request,
                        languages=languages_override,
                        timeout=self.config.request_timeout or None,
                    )
                except Exception as exc:  # noqa: BLE001
                    holder["error"] = exc
                finally:
                    self.pool.return_worker(worker)

            thread = threading.Thread(target=_do_request, daemon=True)
            thread.start()

            stdout_pos = 0
            stderr_pos = 0
            while True:
                if stdout_path.exists():
                    data = stdout_path.read_bytes()
                    if len(data) > stdout_pos:
                        chunk = data[stdout_pos:]
                        stdout_pos = len(data)
                        yield {
                            "event": "stdout",
                            "data": {"text": chunk.decode("utf-8", errors="replace")},
                        }
                if stderr_path.exists():
                    data = stderr_path.read_bytes()
                    if len(data) > stderr_pos:
                        chunk = data[stderr_pos:]
                        stderr_pos = len(data)
                        yield {
                            "event": "stderr",
                            "data": {"text": redactor.redact(chunk.decode("utf-8", errors="replace"))},
                        }
                if not thread.is_alive():
                    break
                time.sleep(0.05)

            thread.join()
            if holder["error"] is not None:
                yield {"event": "error", "data": {"message": redactor.redact(str(holder["error"]))}}
                return

            raw = holder["raw"] or {}
            result = self._parse_engine_result(
                raw, stdout_path=stdout_path, stderr_path=stderr_path, redactor=redactor
            )
            if stdout_path.exists():
                data = stdout_path.read_bytes()
                if len(data) > stdout_pos:
                    yield {
                        "event": "stdout",
                        "data": {"text": data[stdout_pos:].decode("utf-8", errors="replace")},
                    }
            packed = self._pack(
                result.stdout, result.stderr, policy=result_policy, name_prefix="stream", redactor=redactor
            )
            yield {
                "event": "metrics",
                "data": {"run": result.run.to_dict(), "status": result.status.value},
            }
            done = {
                "status": result.status.value,
                "message": result.message,
                "compile": compile_info.to_dict(),
                "compiler_output": compiler_output,
                "run": result.run.to_dict(),
                "feedback": self._feedback(
                    result.status.value, result.run.to_dict(), result.stderr, result.message
                ),
                **packed,
            }
            yield {"event": "done", "data": redactor.redact_obj(done)}
