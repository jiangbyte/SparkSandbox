"""上传体积与数量限制。

Copyright (c) 2026 SparkSandbox
Author: Charlie
"""

from __future__ import annotations

from fastapi import HTTPException, UploadFile


async def read_upload_capped(
    upload: UploadFile,
    *,
    max_bytes: int,
    label: str = "file",
    chunk_size: int = 1024 * 1024,
) -> bytes:
    """分块读取上传内容；超过 ``max_bytes`` 时返回 HTTP 413。"""
    if max_bytes <= 0:
        raise HTTPException(status_code=500, detail="upload size limit misconfigured")
    chunks: list[bytes] = []
    total = 0
    while True:
        chunk = await upload.read(chunk_size)
        if not chunk:
            break
        total += len(chunk)
        if total > max_bytes:
            raise HTTPException(
                status_code=413,
                detail=f"{label} exceeds upload limit of {max_bytes} bytes",
            )
        chunks.append(chunk)
    return b"".join(chunks)


def ensure_upload_count(count: int, *, max_files: int, label: str = "files") -> None:
    """校验单次请求文件数量。"""
    if max_files > 0 and count > max_files:
        raise HTTPException(
            status_code=400,
            detail=f"too many {label}: {count} > {max_files}",
        )


def ensure_content_length(content_length: str | None, *, max_bytes: int, label: str = "body") -> None:
    """若请求带 Content-Length，提前拒绝明显过大的体。"""
    if not content_length or max_bytes <= 0:
        return
    try:
        size = int(content_length)
    except ValueError:
        return
    if size > max_bytes:
        raise HTTPException(
            status_code=413,
            detail=f"{label} Content-Length {size} exceeds limit of {max_bytes} bytes",
        )
