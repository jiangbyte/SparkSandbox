"""/v1/run_pipeline API 模型。

Copyright (c) 2026 SparkSandbox
Author: Charlie
"""

from __future__ import annotations

from typing import Literal

from pydantic import BaseModel, Field

from spark_sandbox.server.models.cases import (
    CheckerSpecModel,
    InteractorSpecModel,
    RunCaseModel,
    RunCasesResponse,
)
from spark_sandbox.server.models.limits import LimitsModel

PipelineMode = Literal["checker", "interactive"]
ResultPolicy = Literal["inline", "file_id", "summary", "auto"]



class RunPipelineRequest(BaseModel):
    """``/v1/run_pipeline``：checker 或 interactive 编排（只运行）。"""

    mode: PipelineMode = "checker"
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
    interactor: InteractorSpecModel | None = None
    variables: dict[str, str] = Field(default_factory=dict)

class RunPipelineResponse(RunCasesResponse):
    """pipeline 响应与 run_cases 同形，另可含 interactor 字段于 case 内。"""

    mode: str = "checker"

