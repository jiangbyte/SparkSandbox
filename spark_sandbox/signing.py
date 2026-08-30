"""HMAC-SHA256 请求签名工具（服务端验签与仓库内测试复用；非对外 SDK）。

Canonical 仅为 timestamp + nonce（不绑定 method/path/body）。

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

HEADER_TIMESTAMP = "X-Spark-Timestamp"
HEADER_NONCE = "X-Spark-Nonce"
HEADER_SIGNATURE = "X-Spark-Signature"


def canonical_string(timestamp: str, nonce: str) -> str:
    """构造待签名字符串：``timestamp\\nnonce``。"""
    return f"{timestamp}\n{nonce}"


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
    timestamp: int | None = None,
    nonce: str | None = None,
) -> dict[str, str]:
    """生成验签相关请求头（仅依赖 secret + 时间戳 + nonce）。"""
    ts = str(int(time.time()) if timestamp is None else timestamp)
    n = nonce or uuid.uuid4().hex
    canonical = canonical_string(ts, n)
    return {
        HEADER_TIMESTAMP: ts,
        HEADER_NONCE: n,
        HEADER_SIGNATURE: sign_canonical(secret, canonical),
    }


def verify_signature(
    secret: str,
    *,
    timestamp: str,
    nonce: str,
    signature: str,
) -> bool:
    """恒定时间比较签名是否匹配。"""
    if not secret or not signature:
        return False
    canonical = canonical_string(timestamp, nonce)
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
    """返回 httpx event hook：在发送前附加验签头（不读 body）。"""

    def on_request(request: object) -> None:
        signed = sign_request(secret)
        for key, value in signed.items():
            request.headers[key] = value

    return on_request
