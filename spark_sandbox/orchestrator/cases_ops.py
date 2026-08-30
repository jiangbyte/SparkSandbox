"""多测例执行与 checker 编排。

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
from spark_sandbox.orchestrator.helpers import expand_cases, single_language_config
from spark_sandbox.orchestrator.parallel import map_ordered_bounded
from spark_sandbox.orchestrator.util import ensure_workspace_accessible
from spark_sandbox.types import CgroupConfig, IsolationConfig, Limits, Status


class CasesOps:
    def _run_prepared_case(
        self,
        *,
        work: Path,
        language: str,
        source: str,
        index: int,
        case: dict[str, Any],
        limits: Limits,
        isolation: IsolationConfig,
        cgroup: CgroupConfig,
        prepared_exe: Path | None,
        result_policy: str,
        redactor,
        checker: dict[str, Any] | None = None,
        checker_exe: Path | None = None,
        variables: dict[str, str] | None = None,
    ) -> dict[str, Any]:
        lang = self.languages.get(language)
        case_id = str(case.get("case_id") or index)
        case_limits = Limits.from_dict(case.get("limits")) if case.get("limits") else limits
        case_dir = work / f"case_{index}"
        case_dir.mkdir(parents=True, exist_ok=True)
        ensure_workspace_accessible(case_dir)
        stdin_path = case_dir / "stdin.txt"
        stdout_path = case_dir / "stdout.txt"
        stderr_path = case_dir / "stderr.txt"

        stdin_data = case.get("stdin")
        if stdin_data is None and case.get("stdin_file_id"):
            data = self.file_store.read_bytes(str(case["stdin_file_id"]))
            if data is None:
                raise SandboxError(f"stdin_file_id not found: {case['stdin_file_id']}")
            stdin_data = data.decode("utf-8", errors="replace")
        stdin_path.write_text(stdin_data if stdin_data is not None else "", encoding="utf-8")

        if case.get("input_file_id"):
            data = self.file_store.read_bytes(str(case["input_file_id"]))
            if data is None:
                raise SandboxError(f"input_file_id not found: {case['input_file_id']}")
            (case_dir / "input.txt").write_bytes(data)
        if case.get("answer_file_id"):
            data = self.file_store.read_bytes(str(case["answer_file_id"]))
            if data is None:
                raise SandboxError(f"answer_file_id not found: {case['answer_file_id']}")
            (case_dir / "answer.txt").write_bytes(data)

        materialize_case_files(case_dir, case.get("files"), self.file_store)
        allow_file_io = bool(case.get("files") or case.get("input_file_id") or case.get("answer_file_id") or checker)

        stdout_path.write_bytes(b"")
        stderr_path.write_bytes(b"")

        source_files = {lang.source_filename: source}
        languages_override = None
        if prepared_exe is not None and lang.compile is not None:
            if prepared_exe.is_dir():
                link_tree(prepared_exe, case_dir, skip_names=COMPILE_ARTIFACT_SKIP_NAMES)
                source_files = {}
            else:
                dest = case_dir / lang.exe_filename
                link_or_copy(prepared_exe, dest, mode=0o755)
                source_files = {}
            languages_override = single_language_config(lang, compile_spec=None)

        run_vars = dict(variables or {})
        request = {
            "language": language,
            "workspace": str(case_dir),
            "source_files": source_files or {lang.source_filename: ""},
            "stdin_path": str(stdin_path),
            "stdout_path": str(stdout_path),
            "stderr_path": str(stderr_path),
            "allow_file_io": allow_file_io,
            "run_user": self._default_user().to_dict(),
            "limits": case_limits.to_dict(),
            "isolation": isolation.to_dict(),
            "cgroup": cgroup.to_dict(),
            "extra_files": {},
            "extra_files_base64": {},
            "variables": run_vars,
        }
        # 可执行文件已布置到 case_dir，无需再经 base64 传给引擎

        worker = self.pool.borrow(timeout=self.config.borrow_timeout)
        try:
            raw = worker.request(
                request,
                languages=languages_override,
                timeout=self.config.request_timeout or None,
            )
            er = self._parse_engine_result(
                raw, stdout_path=stdout_path, stderr_path=stderr_path, redactor=redactor
            )
            packed = self._pack(
                er.stdout, er.stderr, policy=result_policy, name_prefix=f"case{index}", redactor=redactor
            )
            case_result: dict[str, Any] = {
                "case_id": case_id,
                "index": index,
                "status": er.status.value,
                "message": er.message,
                "run": er.run.to_dict(),
                **packed,
            }

            if checker and er.status == Status.SUCCEEDED:
                (case_dir / "output.txt").write_text(er.stdout, encoding="utf-8")
                if not (case_dir / "input.txt").exists():
                    link_or_copy(stdin_path, case_dir / "input.txt", mode=None)
                chk = self._run_checker_process(
                    case_dir=case_dir,
                    checker=checker,
                    checker_exe=checker_exe,
                    isolation=isolation,
                    cgroup=cgroup,
                    redactor=redactor,
                    worker=worker,
                )
                case_result["checker"] = chk
        finally:
            self.pool.return_worker(worker)

        return redactor.redact_obj(case_result)

    def _prepare_checker_exe(
        self,
        work: Path,
        checker: dict[str, Any],
        isolation: IsolationConfig,
        cgroup: CgroupConfig,
        redactor,
    ) -> Path | None:
        """编译 checker 源码（若提供），返回可执行路径或 None（解释型/预编译 argv）。"""
        source = checker.get("source")
        if not source and checker.get("source_file_id"):
            data = self.file_store.read_bytes(str(checker["source_file_id"]))
            if data is None:
                raise SandboxError("checker source_file_id not found")
            source = data.decode("utf-8", errors="replace")
        lang_id = checker.get("language") or "cpp17"
        if not source:
            return None
        if not self.languages.has(lang_id):
            raise SandboxError(f"unsupported checker language: {lang_id}")
        compile_info, _, prepared, early, msg = self._compile_once(
            work=work / "checker_build",
            language=lang_id,
            source=source,
            limits=self.config.default_limits,
            compile_limits=self.config.default_compile_limits,
            isolation=isolation,
            cgroup=cgroup,
            redactor=redactor,
        )
        _ = compile_info
        if early is not None:
            raise SandboxError(msg or "checker compile failed")
        return prepared

    def _run_checker_process(
        self,
        *,
        case_dir: Path,
        checker: dict[str, Any],
        checker_exe: Path | None,
        isolation: IsolationConfig,
        cgroup: CgroupConfig,
        redactor,
        worker=None,
    ) -> dict[str, Any]:
        """运行 checker，返回 ProcessResult 字典（含原始 exit_code）。

        若传入 worker，则复用同一引擎进程（避免每测例二次 borrow）。
        """
        from spark_sandbox.languages import CommandSpec, LanguageSpec, LanguagesConfig

        argv = list(checker.get("argv") or ["./checker", "input.txt", "output.txt", "answer.txt"])
        if checker_exe is not None:
            lang = self.languages.get(checker.get("language") or "cpp17")
            if checker_exe.is_dir():
                link_tree(checker_exe, case_dir, skip_names=COMPILE_ARTIFACT_SKIP_NAMES)
            else:
                dest = case_dir / (lang.exe_filename if lang else "checker")
                link_or_copy(checker_exe, dest, mode=0o755)
                argv = [f"./{dest.name}"] + argv[1:]

        resolved = []
        for a in argv:
            if a.startswith("./"):
                resolved.append(str(case_dir / a[2:]))
            elif a in {"input.txt", "output.txt", "answer.txt"}:
                resolved.append(str(case_dir / a))
            else:
                resolved.append(a.replace("{workspace}", str(case_dir)))

        limits = (
            Limits.from_dict(checker["limits"])
            if checker.get("limits")
            else self.config.default_limits
        )
        seccomp = str(checker.get("seccomp") or "c_cpp_file_io")
        lang_id = "checker_run"
        cfg = LanguagesConfig(
            [
                LanguageSpec(
                    id=lang_id,
                    source_filename="checker_dummy.txt",
                    exe_filename="checker",
                    run=CommandSpec(argv=resolved, env=[], seccomp=seccomp),
                )
            ]
        )
        stdin_path = case_dir / "checker_stdin.txt"
        stdout_path = case_dir / "checker_stdout.txt"
        stderr_path = case_dir / "checker_stderr.txt"
        stdin_path.write_bytes(b"")
        stdout_path.write_bytes(b"")
        stderr_path.write_bytes(b"")
        request = {
            "language": lang_id,
            "workspace": str(case_dir),
            "source_files": {"checker_dummy.txt": ""},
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
            "variables": {"workspace": str(case_dir)},
            "exit_codes_ok": list(range(0, 16)),
        }
        owned = worker is None
        if owned:
            worker = self.pool.borrow(timeout=self.config.borrow_timeout)
        try:
            raw = worker.request(request, languages=cfg, timeout=self.config.request_timeout or None)
        finally:
            if owned:
                self.pool.return_worker(worker)
        er = self._parse_engine_result(
            raw, stdout_path=stdout_path, stderr_path=stderr_path, redactor=redactor
        )
        d = er.run.to_dict()
        d["message"] = redactor.redact(er.message or er.stderr or d.get("message", ""))
        d["stderr"] = redactor.redact(er.stderr)
        d["stdout"] = redactor.redact(er.stdout)
        return d

    def run_cases_sync(
        self,
        *,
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
        variables: dict[str, str] | None = None,
    ) -> dict[str, Any]:
        """多测例执行：编译后对多组输入分别运行；可选再跑 checker / 返回原始 exit_code。"""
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
        inflight = self.case_inflight_limit(case_parallelism)
        started = time.monotonic()
        redactor = self._redactor()

        with tempfile.TemporaryDirectory(prefix="spark-cases-", dir=self.config.workspace_root) as tmp:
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
                        "status": early.value,
                        "message": early_msg,
                        "compiler_output": compiler_output,
                        "compile": compile_info.to_dict(),
                        "cases": [],
                        "wall_time_ms": int((time.monotonic() - started) * 1000),
                    }
                )

            checker_exe = None
            if checker:
                checker_exe = self._prepare_checker_exe(work, checker, isolation, cgroup, redactor)

            case_results: list[dict[str, Any]] = []
            overall = Status.SUCCEEDED

            def run_one(item: tuple[int, dict[str, Any]]) -> dict[str, Any]:
                index, case = item
                return self._run_prepared_case(
                    work=work,
                    language=language,
                    source=source,
                    index=index,
                    case=case,
                    limits=limits,
                    isolation=isolation,
                    cgroup=cgroup,
                    prepared_exe=prepared_exe,
                    result_policy=result_policy,
                    redactor=redactor,
                    checker=checker,
                    checker_exe=checker_exe,
                    variables=run_vars,
                )

            indexed = list(enumerate(cases, start=1))
            if inflight <= 1 or stop_on_first_error:
                for item in indexed:
                    cr = run_one(item)
                    case_results.append(cr)
                    if cr["status"] != Status.SUCCEEDED.value:
                        overall = Status(cr["status"])
                        if stop_on_first_error:
                            break
            else:
                # 使用测例专用池，避免嵌套请求线程池死锁；inflight ≤ worker 池
                case_results = map_ordered_bounded(
                    self._case_executor,
                    run_one,
                    indexed,
                    max_in_flight=inflight,
                )
                for cr in case_results:
                    if cr["status"] != Status.SUCCEEDED.value:
                        overall = Status(cr["status"])
                        break

            return redactor.redact_obj(
                {
                    "status": overall.value,
                    "message": "",
                    "compiler_output": compiler_output,
                    "compile": compile_info.to_dict(),
                    "cases": case_results,
                    "wall_time_ms": int((time.monotonic() - started) * 1000),
                }
            )

