"""HMAC-SHA256 请求签名工具（无 FastAPI 依赖，可供客户端与服务端共用）。

Copyright (c) 2026 SparkSandbox
Author: Charlie
"""

from __future__ import annotations

import hashlib
import hmac
import threading
import time
import uuid
from collections import OrderedDict
from urllib.parse import parse_qsl, urlencode

HEADER_TIMESTAMP = "X-Spark-Timestamp"
HEADER_NONCE = "X-Spark-Nonce"
HEADER_SIGNATURE = "X-Spark-Signature"


def body_sha256_hex(body: bytes) -> str:
    """对请求体做 SHA-256，返回小写 hex。"""
    return hashlib.sha256(body or b"").hexdigest()


def sorted_query(query: str) -> str:
    """将 query string 按 key 排序后重新编码；空则返回空串。"""
    if not query:
        return ""
    pairs = parse_qsl(query, keep_blank_values=True)
    return urlencode(sorted(pairs))


def canonical_string(
    method: str,
    path: str,
    timestamp: str,
    nonce: str,
    body: bytes,
    *,
    query: str = "",
) -> str:
    """构造待签名字符串（行以 ``\\n`` 分隔）。

    固定五行：METHOD、PATH、timestamp、nonce、body_sha256。
    若有 query，追加第六行：排序后的 query。
    """
    parts = [
        method.upper(),
        path,
        str(timestamp),
        nonce,
        body_sha256_hex(body),
    ]
    sq = sorted_query(query)
    if sq:
        parts.append(sq)
    return "\n".join(parts)


def sign_canonical(secret: str, canonical: str) -> str:
    """HMAC-SHA256(secret, canonical) → 小写 hex。"""
    return hmac.new(
        secret.encode("utf-8"),
        canonical.encode("utf-8"),
        hashlib.sha256,
    ).hexdigest()


def sign_request(
    secret: str,
    *,
    method: str,
    path: str,
    body: bytes = b"",
    query: str = "",
    timestamp: int | None = None,
    nonce: str | None = None,
) -> dict[str, str]:
    """生成验签相关请求头。"""
    ts = str(int(time.time()) if timestamp is None else timestamp)
    n = nonce or uuid.uuid4().hex
    canonical = canonical_string(method, path, ts, n, body, query=query)
    return {
        HEADER_TIMESTAMP: ts,
        HEADER_NONCE: n,
        HEADER_SIGNATURE: sign_canonical(secret, canonical),
    }


def verify_signature(
    secret: str,
    *,
    method: str,
    path: str,
    body: bytes,
    timestamp: str,
    nonce: str,
    signature: str,
    query: str = "",
) -> bool:
    """恒定时间比较签名是否匹配。"""
    if not secret or not signature:
        return False
    canonical = canonical_string(method, path, timestamp, nonce, body, query=query)
    expected = sign_canonical(secret, canonical)
    return hmac.compare_digest(expected, signature.strip().lower())


class NonceCache:
    """进程内 nonce 去重（TTL 滑动清理）。"""

    def __init__(self, ttl_seconds: float = 600.0, max_entries: int = 100_000) -> None:
        self._ttl = float(ttl_seconds)
        self._max = max_entries
        self._lock = threading.Lock()
        self._items: OrderedDict[str, float] = OrderedDict()

    def _purge(self, now: float) -> None:
        while self._items:
            _key, exp = next(iter(self._items.items()))
            if exp > now and len(self._items) <= self._max:
                break
            self._items.popitem(last=False)
        while len(self._items) > self._max:
            self._items.popitem(last=False)

    def accept(self, nonce: str) -> bool:
        """首次见到的 nonce 返回 True 并记录；重复或空串返回 False。"""
        if not nonce or len(nonce) > 128:
            return False
        now = time.time()
        with self._lock:
            self._purge(now)
            if nonce in self._items:
                return False
            self._items[nonce] = now + self._ttl
            return True


def httpx_signing_hook(secret: str):
    """返回 httpx event hook：在发送前为请求附加验签头。"""

    def on_request(request: object) -> None:
        req = request
        content = getattr(req, "content", None)
        if content is None:
            content = b""
        elif isinstance(content, str):
            content = content.encode("utf-8")
        url = req.url
        path = url.path
        raw_q = url.query
        if isinstance(raw_q, (bytes, bytearray)):
            query = raw_q.decode("utf-8")
        else:
            query = str(raw_q or "")
        signed = sign_request(
            secret,
            method=req.method,
            path=path,
            body=bytes(content),
            query=query,
        )
        for key, value in signed.items():
            req.headers[key] = value

    return on_request
