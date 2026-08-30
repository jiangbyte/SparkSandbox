"""/v1/exec API 模型。

Copyright (c) 2026 SparkSandbox
Author: Charlie
"""

from __future__ import annotations

from typing import Any

from pydantic import BaseModel, Field

from spark_sandbox.server.models.limits import LimitsModel
from spark_sandbox.server.models.run import ProcessResultModel



class CopyInSpec(BaseModel):
    """exec 的 copy_in 项：文件仓 id 或内联内容。"""

    file_id: str | None = None
    content: str | None = None
    base64: bool = False


class ExecCmd(BaseModel):
    """``/v1/exec`` 单条命令规格。"""

    args: list[str]
    env: list[str] = Field(default_factory=list)
    stdin: str | dict[str, Any] | None = None
    copy_in: dict[str, str | CopyInSpec] = Field(default_factory=dict)
    copy_out: list[str] = Field(default_factory=list)
    copy_out_cached: list[str] = Field(default_factory=list)
    limits: LimitsModel | None = None
    seccomp: str = "none"
    memory_limit_check_only: bool = False
    stop_on_fail: bool = True
    isolation: dict[str, Any] | None = None
    cgroup: dict[str, Any] | None = None


class ExecRequest(BaseModel):
    """``/v1/exec`` 请求：顺序执行的命令列表。"""

    cmds: list[ExecCmd]


class ExecCmdResult(BaseModel):
    """单条 exec 命令的执行结果。"""

    status: str
    message: str = ""
    stdout: str = ""
    stderr: str = ""
    run: ProcessResultModel | None = None
    files: dict[str, str] = Field(default_factory=dict)
    file_ids: dict[str, str] = Field(default_factory=dict)


class ExecResponse(BaseModel):
    """``/v1/exec`` 响应。"""

    status: str
    results: list[ExecCmdResult] = Field(default_factory=list)

