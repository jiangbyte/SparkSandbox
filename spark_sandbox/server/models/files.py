"""文件仓 API 模型。

Copyright (c) 2026 SparkSandbox
Author: Charlie
"""

from __future__ import annotations

from typing import Any

from pydantic import BaseModel, Field



class FileUploadResponse(BaseModel):
    """文件上传成功后返回的 file_id。"""

    file_id: str
    name: str | None = None


class FileDeleteRequest(BaseModel):
    """删除文件仓条目。"""

    file_id: str


class FileBundleResponse(BaseModel):
    """测例包解析结果。"""

    bundle_name: str
    file_count: int
    cases: list[dict[str, Any]] = Field(default_factory=list)

