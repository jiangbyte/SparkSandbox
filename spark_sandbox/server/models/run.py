"""单次 /v1/run 请求与响应模型。

Copyright (c) 2026 SparkSandbox
Author: Charlie
"""

from __future__ import annotations

from typing import Literal

from pydantic import BaseModel, Field

from spark_sandbox.server.models.limits import LimitsModel

ResultPolicy = Literal["inline", "file_id", "summary", "auto"]
OutputMode = Literal["full", "preview", "file_id"]



class FileRef(BaseModel):
    """文件引用：文件仓 id 或内联内容。"""

    file_id: str | None = None
    content: str | None = None
    base64: bool = False


class RunRequest(BaseModel):
    """``/v1/run`` 请求体：语言、源码、stdin 与可选附加文件。"""

    language: str = Field(..., examples=["python3"])
    code: str = Field(..., examples=['print("hello")'])
    stdin: str | None = None
    files: dict[str, str | FileRef | None] = Field(default_factory=dict)
    fetch_files: list[str] = Field(default_factory=list)
    limits: LimitsModel | None = None
    compile_limits: LimitsModel | None = None
    result_policy: ResultPolicy = "auto"
    output_mode: OutputMode | None = None
    max_stdout_bytes: int | None = None
    max_stderr_bytes: int | None = None
    session_id: str | None = None
    variables: dict[str, str] = Field(default_factory=dict)


class ProcessResultModel(BaseModel):
    """单次编译/运行进程结果的 API 表示。"""

    status: str
    stage: str
    cpu_time_ms: int = 0
    real_time_ms: int = 0
    memory_bytes: int = 0
    signal: int = 0
    exit_code: int = 0
    error_code: str = ""
    message: str = ""


class FeedbackModel(BaseModel):
    """面向 LLM 的结构化反馈摘要。"""

    status: str
    signal: int = 0
    exit_code: int = 0
    stderr_tail: str = ""
    message: str = ""


class RunResponse(BaseModel):
    """``/v1/run`` 响应：执行状态、编译信息、stdout/stderr 与取回文件。"""

    status: str
    message: str = ""
    compiler_output: str = ""
    compile: ProcessResultModel | None = None
    run: ProcessResultModel | None = None
    stdout: str = ""
    stderr: str = ""
    files: dict[str, str] = Field(default_factory=dict)
    stdout_file_id: str | None = None
    stderr_file_id: str | None = None
    stdout_preview: str | None = None
    stderr_preview: str | None = None
    stdout_truncated: bool = False
    stderr_truncated: bool = False
    stdout_bytes: int | None = None
    stderr_bytes: int | None = None
    result_policy: str | None = None
    feedback: FeedbackModel | None = None
    session_id: str | None = None

