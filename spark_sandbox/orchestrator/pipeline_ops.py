"""run_pipeline：checker / interactive 编排。

Copyright (c) 2026 SparkSandbox
Author: Charlie
"""

from __future__ import annotations

import tempfile
import time
from pathlib import Path
from typing import Any

from spark_sandbox.engine import SandboxError
from spark_sandbox.engine.compile_cache import COMPILE_ARTIFACT_SKIP_NAMES
from spark_sandbox.engine.fsutil import link_or_copy, link_tree
from spark_sandbox.engine.output_policy import materialize_case_files
from spark_sandbox.orchestrator.helpers import expand_cases
from spark_sandbox.orchestrator.util import ensure_workspace_accessible, read_text, subst_argv
from spark_sandbox.types import CgroupConfig, IsolationConfig, Limits, ProcessResult, Status


class PipelineOps:
    def run_pipeline_sync(
        self,
        *,
        mode: str = "checker",
        language: str,
        source: str,
        cases: list[dict[str, Any]] | None = None,
        case_bundle_file_id: str | None = None,
        stop_on_first_error: bool = False,
        limits: Limits | None = None,
        compile_limits: Limits | None = None,
        isolation: IsolationConfig | None = None,
        cgroup: CgroupConfig | None = None,
        case_parallelism: int | None = None,
        result_policy: str = "auto",
        checker: dict[str, Any] | None = None,
        interactor: dict[str, Any] | None = None,
        variables: dict[str, str] | None = None,
    ) -> dict[str, Any]:
        """checker 或 interactive 编排：运行用户程序与 checker/interactor，返回两侧结果。"""
        if mode == "checker":
            if not checker:
                raise SandboxError("checker mode requires checker spec")
            result = self.run_cases_sync(
                language=language,
                source=source,
                cases=cases,
                case_bundle_file_id=case_bundle_file_id,
                stop_on_first_error=stop_on_first_error,
                limits=limits,
                compile_limits=compile_limits,
                isolation=isolation,
                cgroup=cgroup,
                case_parallelism=case_parallelism,
                result_policy=result_policy,
                checker=checker,
                variables=variables,
            )
            result["mode"] = "checker"
            return result
        if mode != "interactive":
            raise SandboxError(f"unknown pipeline mode: {mode}")
        if not interactor:
            raise SandboxError("interactive mode requires interactor spec")
        return self._run_interactive_pipeline(
            language=language,
            source=source,
            cases=cases,
            case_bundle_file_id=case_bundle_file_id,
            stop_on_first_error=stop_on_first_error,
            limits=limits,
            compile_limits=compile_limits,
            isolation=isolation,
            cgroup=cgroup,
            result_policy=result_policy,
            interactor=interactor,
            variables=variables,
        )

    def _run_interactive_pipeline(
        self,
        *,
        language: str,
        source: str,
        cases: list[dict[str, Any]] | None,
        case_bundle_file_id: str | None,
        stop_on_first_error: bool,
        limits: Limits | None,
        compile_limits: Limits | None,
        isolation: IsolationConfig | None,
        cgroup: CgroupConfig | None,
        result_policy: str,
        interactor: dict[str, Any],
        variables: dict[str, str] | None = None,
    ) -> dict[str, Any]:
        if not self.languages.has(language):
            raise SandboxError(f"unsupported language: {language}")
        try:
            cases = expand_cases(cases, case_bundle_file_id, self.file_store)
        except ValueError as exc:
            raise SandboxError(str(exc)) from exc
        limits = limits or self.config.default_limits
        compile_limits = compile_limits or self.config.default_compile_limits
        isolation = self.isolation_for_language(language, isolation)
        cgroup = cgroup or self.cgroup
        run_vars = self.variables_for_language(language, variables)
        started = time.monotonic()
        redactor = self._redactor()
        user = self._default_user()

        with tempfile.TemporaryDirectory(prefix="spark-inter-", dir=self.config.workspace_root) as tmp:
            work = Path(tmp)
            ensure_workspace_accessible(work)
            redactor = self._redactor(work)
            compile_info, compiler_output, prepared_exe, early, early_msg = self._compile_once(
                work=work,
                language=language,
                source=source,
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
                        "mode": "interactive",
                        "status": early.value,
                        "message": early_msg,
                        "compiler_output": compiler_output,
                        "compile": compile_info.to_dict(),
                        "cases": [],
                        "wall_time_ms": int((time.monotonic() - started) * 1000),
                    }
                )

            inter_exe = self._prepare_checker_exe(work, interactor, isolation, cgroup, redactor)
            lang = self.languages.get(language)
            case_results: list[dict[str, Any]] = []
            overall = Status.SUCCEEDED

            for i, case in enumerate(cases, start=1):
                case_id = str(case.get("case_id") or i)
                case_dir = work / f"case_{i}"
                case_dir.mkdir(parents=True, exist_ok=True)
                ensure_workspace_accessible(case_dir)
                materialize_case_files(case_dir, case.get("files"), self.file_store)
                if case.get("stdin_file_id") or case.get("stdin") is not None:
                    stdin_data = case.get("stdin")
                    if stdin_data is None:
                        data = self.file_store.read_bytes(str(case["stdin_file_id"]))
                        if data is None:
                            raise SandboxError("stdin_file_id not found")
                        stdin_data = data.decode("utf-8", errors="replace")
                    (case_dir / "input.txt").write_text(stdin_data or "", encoding="utf-8")
                if case.get("input_file_id"):
                    data = self.file_store.read_bytes(str(case["input_file_id"]))
                    if data is None:
                        raise SandboxError("input_file_id not found")
                    (case_dir / "input.txt").write_bytes(data)

                # 布置用户程序
                source_path = case_dir / lang.source_filename
                exe_path = case_dir / lang.exe_filename
                if prepared_exe is not None and prepared_exe.is_file():
                    link_or_copy(prepared_exe, exe_path, mode=0o755)
                elif prepared_exe is not None and prepared_exe.is_dir():
                    link_tree(prepared_exe, case_dir, skip_names=COMPILE_ARTIFACT_SKIP_NAMES)
                else:
                    source_path.write_text(source, encoding="utf-8")

                argv_vars = {
                    "workspace": str(case_dir),
                    "source": str(source_path),
                    "exe": str(exe_path),
                    "exe_dir": str(case_dir),
                }
                if prepared_exe is not None and prepared_exe.is_file() and lang.compile is not None:
                    user_argv = [str(exe_path)]
                else:
                    user_argv = subst_argv(list(lang.run.argv), argv_vars)

                inter_argv = list(interactor.get("argv") or ["./interactor", "input.txt"])
                if inter_exe is not None:
                    ilang = self.languages.get(interactor.get("language") or "cpp17")
                    if inter_exe.is_file():
                        idest = case_dir / (ilang.exe_filename if ilang else "interactor")
                        link_or_copy(inter_exe, idest, mode=0o755)
                        inter_argv = [str(idest)] + list(inter_argv[1:])
                    else:
                        link_tree(inter_exe, case_dir, skip_names=COMPILE_ARTIFACT_SKIP_NAMES)

                resolved_inter = subst_argv(inter_argv, argv_vars)
                resolved_inter = [
                    str(case_dir / a[2:]) if a.startswith("./") else
                    str(case_dir / a) if a in {"input.txt", "output.txt", "answer.txt"} else a
                    for a in resolved_inter
                ]

                user_stderr = case_dir / "user_stderr.txt"
                inter_stderr = case_dir / "interactor_stderr.txt"
                user_stderr.write_bytes(b"")
                inter_stderr.write_bytes(b"")

                case_limits = Limits.from_dict(case.get("limits")) if case.get("limits") else limits
                inter_limits = (
                    Limits.from_dict(interactor["limits"])
                    if interactor.get("limits")
                    else case_limits
                )

                # 交互：pipe 跨 mount namespace 可用；保持与配置一致的隔离
                user_spec = {
                    "argv": user_argv,
                    "env": list(lang.run.env),
                    "cwd": str(case_dir),
                    "stderr_path": str(user_stderr),
                    "limits": case_limits.to_dict(),
                    "run_user": user.to_dict(),
                    "isolation": isolation.to_dict(),
                    "cgroup": cgroup.to_dict(),
                    "seccomp_profile": lang.run.seccomp,
                    "memory_limit_check_only": lang.run.memory_limit_check_only,
                }
                inter_spec = {
                    "argv": resolved_inter,
                    "env": [],
                    "cwd": str(case_dir),
                    "stderr_path": str(inter_stderr),
                    "limits": inter_limits.to_dict(),
                    "run_user": user.to_dict(),
                    "isolation": isolation.to_dict(),
                    "cgroup": cgroup.to_dict(),
                    "seccomp_profile": str(interactor.get("seccomp") or "c_cpp_file_io"),
                }

                worker = self.pool.borrow(timeout=self.config.borrow_timeout)
                try:
                    raw = worker.request(
                        {"user": user_spec, "interactor": inter_spec},
                        request_type="interactive",
                        timeout=self.config.request_timeout or None,
                    )
                finally:
                    self.pool.return_worker(worker)

                user_run = ProcessResult.from_dict(raw.get("user")).to_dict()
                inter_run = ProcessResult.from_dict(raw.get("interactor")).to_dict()
                user_err_text = read_text(user_stderr, self.config.capture_output_limit)
                inter_err_text = read_text(inter_stderr, self.config.capture_output_limit)
                packed = self._pack(
                    "",
                    user_err_text,
                    policy=result_policy,
                    name_prefix=f"inter{i}",
                    redactor=redactor,
                )
                status = user_run.get("status", Status.INTERNAL_ERROR.value)
                cr = {
                    "case_id": case_id,
                    "index": i,
                    "status": status,
                    "message": redactor.redact(user_run.get("message", "")),
                    "run": redactor.redact_obj(user_run),
                    "interactor": redactor.redact_obj({**inter_run, "stderr": inter_err_text}),
                    **packed,
                }
                case_results.append(cr)
                if status != Status.SUCCEEDED.value:
                    overall = Status(status)
                    if stop_on_first_error:
                        break

            return redactor.redact_obj(
                {
                    "mode": "interactive",
                    "status": overall.value,
                    "message": "",
                    "compiler_output": compiler_output,
                    "compile": compile_info.to_dict(),
                    "cases": case_results,
                    "wall_time_ms": int((time.monotonic() - started) * 1000),
                }
            )

