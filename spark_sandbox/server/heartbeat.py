"""主动心跳上报：按间隔向业务 URL POST JSON，并用 HMAC 加签。

Copyright (c) 2026 SparkSandbox
Author: Charlie
"""

from __future__ import annotations

import asyncio
import logging
import time
from typing import Any, Callable

import httpx

from spark_sandbox import __version__
from spark_sandbox.signing import sign_request

logger = logging.getLogger(__name__)

HEARTBEAT_TIMEOUT_S = 5.0
MIN_INTERVAL_S = 5.0


class HeartbeatReporter:
    """后台循环向 ``heartbeat_url`` 发送加签心跳。"""

    def __init__(
        self,
        *,
        url: str,
        secret: str,
        interval_seconds: float,
        started_at: float,
        pool_stats: Callable[[], dict[str, Any]] | None = None,
        client: httpx.AsyncClient | None = None,
    ) -> None:
        self._url = url.strip()
        self._secret = secret
        self._interval = max(MIN_INTERVAL_S, float(interval_seconds))
        self._started_at = float(started_at)
        self._pool_stats = pool_stats
        self._client = client
        self._owns_client = client is None
        self._task: asyncio.Task[None] | None = None
        self._stop = asyncio.Event()

    def start(self) -> None:
        """启动后台协程（须在运行中的事件循环内调用）。"""
        if self._task is not None:
            return
        self._stop.clear()
        self._task = asyncio.create_task(self._run(), name="spark-sandbox-heartbeat")

    async def stop(self) -> None:
        """取消循环并关闭自建 httpx 客户端。"""
        self._stop.set()
        if self._task is not None:
            self._task.cancel()
            try:
                await self._task
            except asyncio.CancelledError:
                pass
            self._task = None
        if self._owns_client and self._client is not None:
            await self._client.aclose()
            self._client = None

    def build_payload(self) -> dict[str, Any]:
        """构造心跳 JSON 体。"""
        pool: dict[str, Any] = {}
        if self._pool_stats is not None:
            try:
                pool = dict(self._pool_stats() or {})
            except Exception:  # noqa: BLE001 — 心跳不能因统计失败中断
                logger.exception("heartbeat: pool.stats() failed")
                pool = {}
        return {
            "service": "SparkSandbox",
            "version": __version__,
            "status": "ok",
            "started_at": self._started_at,
            "sent_at": time.time(),
            "pool": pool,
        }

    async def send_once(self) -> None:
        """发送一次心跳（供循环与测试调用）。"""
        if self._client is None:
            self._client = httpx.AsyncClient(timeout=HEARTBEAT_TIMEOUT_S)
            self._owns_client = True
        headers = {"Content-Type": "application/json"}
        headers.update(sign_request(self._secret))
        body = self.build_payload()
        resp = await self._client.post(self._url, json=body, headers=headers)
        if resp.status_code >= 400:
            logger.warning(
                "heartbeat POST %s -> HTTP %s: %s",
                self._url,
                resp.status_code,
                (resp.text or "")[:200],
            )
        else:
            logger.debug("heartbeat POST %s -> HTTP %s", self._url, resp.status_code)

    async def _run(self) -> None:
        while not self._stop.is_set():
            try:
                await self.send_once()
            except asyncio.CancelledError:
                raise
            except Exception:  # noqa: BLE001
                logger.exception("heartbeat POST to %s failed", self._url)
            try:
                await asyncio.wait_for(self._stop.wait(), timeout=self._interval)
                break
            except asyncio.TimeoutError:
                continue
