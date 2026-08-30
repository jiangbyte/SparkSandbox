"""FastAPI 验签依赖：在 signing_enabled 时校验 HMAC 请求签名。

Copyright (c) 2026 SparkSandbox
Author: Charlie
"""

from __future__ import annotations

import time

from fastapi import Header, HTTPException, Request

from spark_sandbox.signing import (
    HEADER_NONCE,
    HEADER_SIGNATURE,
    HEADER_TIMESTAMP,
    NonceCache,
    verify_signature,
)

__all__ = [
    "HEADER_NONCE",
    "HEADER_SIGNATURE",
    "HEADER_TIMESTAMP",
    "NonceCache",
    "verify_auth",
]


async def verify_auth(
    request: Request,
    x_spark_timestamp: str | None = Header(default=None, alias=HEADER_TIMESTAMP),
    x_spark_nonce: str | None = Header(default=None, alias=HEADER_NONCE),
    x_spark_signature: str | None = Header(default=None, alias=HEADER_SIGNATURE),
) -> None:
    """受保护路由依赖：``signing_enabled`` 时校验 HMAC；关闭则直接通过。"""
    enabled = bool(getattr(request.app.state, "signing_enabled", False))
    if not enabled:
        return

    secret = getattr(request.app.state, "signing_secret", "") or ""
    if not secret:
        raise HTTPException(status_code=503, detail="signing enabled but secret not configured")

    if not x_spark_timestamp or not x_spark_nonce or not x_spark_signature:
        raise HTTPException(status_code=401, detail="missing signature headers")

    try:
        ts = int(x_spark_timestamp)
    except ValueError as exc:
        raise HTTPException(status_code=401, detail="invalid timestamp") from exc

    skew = int(getattr(request.app.state, "auth_skew_seconds", 300) or 300)
    now = int(time.time())
    if abs(now - ts) > skew:
        raise HTTPException(status_code=401, detail="timestamp out of range")

    nonce_cache: NonceCache | None = getattr(request.app.state, "nonce_cache", None)
    if nonce_cache is None or not nonce_cache.accept(x_spark_nonce):
        raise HTTPException(status_code=401, detail="invalid or replayed nonce")

    body = await request.body()
    path = request.url.path
    query = request.url.query or ""
    ok = verify_signature(
        secret,
        method=request.method,
        path=path,
        body=body,
        timestamp=x_spark_timestamp,
        nonce=x_spark_nonce,
        signature=x_spark_signature,
        query=query,
    )
    if not ok:
        raise HTTPException(status_code=401, detail="invalid signature")
