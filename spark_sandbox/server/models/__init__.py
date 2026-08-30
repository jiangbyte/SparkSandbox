"""HTTP API 的 Pydantic 请求/响应模型。

沙箱负责隔离执行并返回状态、输出与资源用量。

Copyright (c) 2026 SparkSandbox
Author: Charlie
"""

from __future__ import annotations

from spark_sandbox.server.models.cases import (
    CheckerSpecModel,
    InteractorSpecModel,
    RunCaseModel,
    RunCaseResultModel,
    RunCasesBatchRequest,
    RunCasesBatchResponse,
    RunCasesRequest,
    RunCasesResponse,
)
from spark_sandbox.server.models.exec_models import (
    CopyInSpec,
    ExecCmd,
    ExecCmdResult,
    ExecRequest,
    ExecResponse,
)
from spark_sandbox.server.models.files import FileBundleResponse, FileDeleteRequest, FileUploadResponse
from spark_sandbox.server.models.limits import LimitsModel
from spark_sandbox.server.models.pipeline import RunPipelineRequest, RunPipelineResponse
from spark_sandbox.server.models.run import (
    FeedbackModel,
    FileRef,
    OutputMode,
    ProcessResultModel,
    ResultPolicy,
    RunRequest,
    RunResponse,
)

__all__ = [
    "CheckerSpecModel",
    "CopyInSpec",
    "ExecCmd",
    "ExecCmdResult",
    "ExecRequest",
    "ExecResponse",
    "FeedbackModel",
    "FileBundleResponse",
    "FileDeleteRequest",
    "FileRef",
    "FileUploadResponse",
    "InteractorSpecModel",
    "LimitsModel",
    "OutputMode",
    "ProcessResultModel",
    "ResultPolicy",
    "RunCaseModel",
    "RunCaseResultModel",
    "RunCasesBatchRequest",
    "RunCasesBatchResponse",
    "RunCasesRequest",
    "RunCasesResponse",
    "RunPipelineRequest",
    "RunPipelineResponse",
    "RunRequest",
    "RunResponse",
]
