"""多测例与 checker 相关 API 模型。

Copyright (c) 2026 SparkSandbox
Author: Charlie
"""

from __future__ import annotations

from typing import Any, Literal

from pydantic import BaseModel, Field

from spark_sandbox.server.models.limits import LimitsModel
from spark_sandbox.server.models.run import ProcessResultModel

ResultPolicy = Literal["inline", "file_id", "summary", "auto"]



class RunCaseModel(BaseModel):
    """多测例执行中的单个测例。"""

    case_id: str | None = None
    stdin: str | None = None
    stdin_file_id: str | None = None
    input_file_id: str | None = None
    answer_file_id: str | None = None
    files: dict[str, str] = Field(default_factory=dict)
    limits: LimitsModel | None = None


class CheckerSpecModel(BaseModel):
    """特判程序规格：编译运行后返回进程结果与 exit_code。"""

    language: str | None = None
    source: str | None = None
    source_file_id: str | None = None
    argv: list[str] = Field(
        default_factory=lambda: ["./checker", "input.txt", "output.txt", "answer.txt"]
    )
    limits: LimitsModel | None = None
    seccomp: str = "c_cpp_file_io"


class InteractorSpecModel(BaseModel):
    """交互器规格：与用户程序双向 pipe。"""

    language: str | None = None
    source: str | None = None
    source_file_id: str | None = None
    argv: list[str] = Field(default_factory=lambda: ["./interactor", "input.txt"])
    limits: LimitsModel | None = None
    seccomp: str = "c_cpp_file_io"


class RunCasesRequest(BaseModel):
    """``/v1/run_cases``：编译一次后对多组输入分别执行。"""

    language: str
    source: str
    cases: list[RunCaseModel] = Field(default_factory=list)
    case_bundle_file_id: str | None = None
    stop_on_first_error: bool = False
    limits: LimitsModel | None = None
    compile_limits: LimitsModel | None = None
    case_parallelism: int | None = None
    result_policy: ResultPolicy = "auto"
    checker: CheckerSpecModel | None = None
    variables: dict[str, str] = Field(default_factory=dict)

class RunCaseResultModel(BaseModel):
    """单个测例的执行结果。"""

    case_id: str
    index: int
    status: str
    message: str = ""
    stdout: str = ""
    stderr: str = ""
    run: ProcessResultModel | None = None
    checker: ProcessResultModel | None = None
    stdout_file_id: str | None = None
    stderr_file_id: str | None = None
    stdout_preview: str | None = None
    stderr_preview: str | None = None
    stdout_truncated: bool = False
    stderr_truncated: bool = False
    stdout_bytes: int | None = None
    stderr_bytes: int | None = None
    result_policy: str | None = None


class RunCasesResponse(BaseModel):
    """``/v1/run_cases`` 响应。"""

    status: str
    message: str = ""
    compiler_output: str = ""
    compile: ProcessResultModel | None = None
    cases: list[RunCaseResultModel] = Field(default_factory=list)
    wall_time_ms: int = 0


class RunCasesBatchRequest(BaseModel):
    """批量多测例执行请求。"""

    submissions: list[RunCasesRequest]


class RunCasesBatchResponse(BaseModel):
    """批量多测例执行响应。"""

    results: list[RunCasesResponse]

