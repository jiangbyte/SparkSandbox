"""底层 /v1/exec 顺序命令执行。

Copyright (c) 2026 SparkSandbox
Author: Charlie
"""

from __future__ import annotations

import base64
import tempfile
from pathlib import Path
from typing import Any

from spark_sandbox.engine import SandboxError
from spark_sandbox.engine.sanitize import sanitize_relative_path
from spark_sandbox.orchestrator.util import decode_file_content, ensure_workspace_accessible
from spark_sandbox.types import CgroupConfig, IsolationConfig, Limits, Status


class ExecOps:
    def exec_sync(self, cmds: list[dict[str, Any]]) -> dict[str, Any]:
        """底层顺序执行多条沙箱命令。"""
        results = []
        redactor = self._redactor()
        with tempfile.TemporaryDirectory(prefix="spark-exec-", dir=self.config.workspace_root) as tmp:
            work = Path(tmp)
            ensure_workspace_accessible(work)
            redactor = self._redactor(work)
            for index, cmd in enumerate(cmds):
                args = list(cmd.get("args") or [])
                if not args:
                    raise SandboxError("exec cmd.args must not be empty")
                env = list(cmd.get("env") or [])
                copy_in = cmd.get("copy_in") or {}
                for rel, spec in copy_in.items():
                    safe = sanitize_relative_path(str(rel))
                    target = work / safe
                    target.parent.mkdir(parents=True, exist_ok=True)
                    if isinstance(spec, str):
                        target.write_bytes(decode_file_content(spec))
                    elif isinstance(spec, dict):
                        if "file_id" in spec:
                            data = self.file_store.read_bytes(str(spec["file_id"]))
                            if data is None:
                                raise SandboxError(f"file_id not found: {spec['file_id']}")
                            target.write_bytes(data)
                        elif "content" in spec:
                            content = spec["content"]
                            if isinstance(content, str):
                                if spec.get("base64"):
                                    target.write_bytes(base64.b64decode(content))
                                else:
                                    target.write_text(content, encoding="utf-8")
                            else:
                                target.write_bytes(bytes(content))
                        else:
                            raise SandboxError(f"invalid copy_in for {rel}")
                    else:
                        raise SandboxError(f"invalid copy_in for {rel}")

                stdin_path = work / f"stdin_{index}.txt"
                stdout_path = work / f"stdout_{index}.txt"
                stderr_path = work / f"stderr_{index}.txt"
                stdin_data = cmd.get("stdin")
                if stdin_data is None:
                    stdin_path.write_bytes(b"")
                elif isinstance(stdin_data, dict) and "file_id" in stdin_data:
                    data = self.file_store.read_bytes(str(stdin_data["file_id"]))
                    if data is None:
                        raise SandboxError("stdin file_id not found")
                    stdin_path.write_bytes(data)
                else:
                    stdin_path.write_text(str(stdin_data), encoding="utf-8")
                stdout_path.write_bytes(b"")
                stderr_path.write_bytes(b"")

                limits = Limits.from_dict(cmd.get("limits")) if cmd.get("limits") else self.config.default_limits
                isolation = (
                    IsolationConfig.from_dict(cmd.get("isolation"))
                    if cmd.get("isolation")
                    else self.isolation
                )
                cgroup = CgroupConfig.from_dict(cmd.get("cgroup")) if cmd.get("cgroup") else self.cgroup
                seccomp = str(cmd.get("seccomp") or "none")

                from spark_sandbox.languages import CommandSpec, LanguageSpec, LanguagesConfig

                lang_id = f"exec_{index}"
                resolved_args = [a.replace("{workspace}", str(work)) for a in args]
                cfg = LanguagesConfig(
                    [
                        LanguageSpec(
                            id=lang_id,
                            source_filename="main.txt",
                            exe_filename="main",
                            run=CommandSpec(
                                argv=resolved_args,
                                env=env,
                                seccomp=seccomp,
                                memory_limit_check_only=bool(cmd.get("memory_limit_check_only", False)),
                            ),
                        )
                    ]
                )

                request = {
                    "language": lang_id,
                    "workspace": str(work),
                    "source_files": {"main.txt": ""},
                    "stdin_path": str(stdin_path),
                    "stdout_path": str(stdout_path),
                    "stderr_path": str(stderr_path),
                    "allow_file_io": True,
                    "run_user": self._default_user().to_dict(),
                    "limits": limits.to_dict(),
                    "isolation": isolation.to_dict(),
                    "cgroup": cgroup.to_dict(),
                    "extra_files": {},
                    "extra_files_base64": {},
                    "variables": {"workspace": str(work)},
                }
                worker = self.pool.borrow(timeout=self.config.borrow_timeout)
                try:
                    raw = worker.request(
                        request,
                        languages=cfg,
                        timeout=self.config.request_timeout or None,
                    )
                finally:
                    self.pool.return_worker(worker)

                er = self._parse_engine_result(
                    raw, stdout_path=stdout_path, stderr_path=stderr_path, redactor=redactor
                )
                out_files: dict[str, str] = {}
                cached: dict[str, str] = {}
                for rel in cmd.get("copy_out") or []:
                    optional = rel.endswith("?")
                    name = rel[:-1] if optional else rel
                    safe = sanitize_relative_path(name)
                    path = work / safe
                    if path.is_file():
                        out_files[safe] = base64.b64encode(path.read_bytes()).decode("ascii")
                    elif not optional:
                        raise SandboxError(f"copy_out missing: {safe}")
                for rel in cmd.get("copy_out_cached") or []:
                    optional = rel.endswith("?")
                    name = rel[:-1] if optional else rel
                    safe = sanitize_relative_path(name)
                    path = work / safe
                    if path.is_file():
                        cached[safe] = self.file_store.put_path(path, name=safe)
                    elif not optional:
                        raise SandboxError(f"copy_out_cached missing: {safe}")

                results.append(
                    redactor.redact_obj(
                        {
                            "status": er.status.value,
                            "message": er.message,
                            "stdout": er.stdout,
                            "stderr": er.stderr,
                            "run": er.run.to_dict(),
                            "files": out_files,
                            "file_ids": cached,
                        }
                    )
                )
                if er.status not in {Status.SUCCEEDED} and cmd.get("stop_on_fail", True):
                    break

        overall = results[-1]["status"] if results else Status.INTERNAL_ERROR.value
        if all(r["status"] == Status.SUCCEEDED.value for r in results):
            overall = Status.SUCCEEDED.value
        return {"status": overall, "results": results}

