"""FastAPI 应用工厂：生命周期内挂载 Orchestrator 与可选心跳。

Copyright (c) 2026 SparkSandbox
Author: Charlie
"""

from __future__ import annotations

import logging
import time
from contextlib import asynccontextmanager
from typing import AsyncIterator

from fastapi import FastAPI

from spark_sandbox import __version__
from spark_sandbox.config import ServerConfig, load_config
from spark_sandbox.orchestrator import Orchestrator
from spark_sandbox.server.heartbeat import HeartbeatReporter
from spark_sandbox.server.routes import router
from spark_sandbox.signing import NonceCache

logger = logging.getLogger(__name__)


def create_app(config: ServerConfig | None = None) -> FastAPI:
    """根据配置创建 FastAPI 应用，并在 lifespan 中启停编排器。"""
    cfg = config or load_config()
    if cfg.signing_enabled and not (cfg.signing_secret or "").strip():
        raise ValueError(
            "signing_enabled=true requires a non-empty signing_secret "
            "(set signing_secret or SPARK_SANDBOX_SIGNING_SECRET)"
        )
    if cfg.heartbeat_enabled:
        if not (cfg.heartbeat_url or "").strip():
            raise ValueError(
                "heartbeat_enabled=true requires a non-empty heartbeat_url "
                "(set heartbeat_url or SPARK_SANDBOX_HEARTBEAT_URL)"
            )
        if not (cfg.signing_secret or "").strip():
            raise ValueError(
                "heartbeat_enabled=true requires a non-empty signing_secret "
                "(heartbeat POST is always signed)"
            )

    @asynccontextmanager
    async def lifespan(app: FastAPI) -> AsyncIterator[None]:
        orch = Orchestrator(cfg)
        app.state.orchestrator = orch
        app.state.signing_enabled = cfg.signing_enabled
        app.state.signing_secret = cfg.signing_secret
        app.state.auth_skew_seconds = cfg.auth_skew_seconds
        app.state.nonce_cache = NonceCache(ttl_seconds=max(600.0, float(cfg.auth_skew_seconds) * 2))
        app.state.enable_metrics = cfg.enable_metrics
        app.state.started_at = time.time()

        reporter: HeartbeatReporter | None = None
        if cfg.heartbeat_enabled:
            reporter = HeartbeatReporter(
                url=cfg.heartbeat_url,
                secret=cfg.signing_secret,
                interval_seconds=cfg.heartbeat_interval_seconds,
                started_at=app.state.started_at,
                listen_host=cfg.host,
                listen_port=cfg.port,
                max_concurrency=cfg.max_concurrency,
                worker_pool_size=cfg.worker_pool_size,
                pool_stats=lambda: orch.pool.stats(),
                compile_cache_stats=lambda: orch.compile_cache.stats(),
                languages_info=lambda: {
                    "keys": orch.languages.keys(),
                    "languages": orch.languages.list_public(),
                },
            )
            reporter.start()
            logger.info(
                "heartbeat enabled: url=%s interval=%ss",
                cfg.heartbeat_url,
                max(5.0, float(cfg.heartbeat_interval_seconds)),
            )
        app.state.heartbeat = reporter

        try:
            yield
        finally:
            if reporter is not None:
                await reporter.stop()
            orch.close()

    app = FastAPI(
        title="SparkSandbox",
        version=__version__,
        description="SparkSandbox HTTP 代码执行服务",
        lifespan=lifespan,
    )
    app.include_router(router)

    @app.get("/")
    async def root() -> dict[str, str]:
        """根路径：返回服务名、版本与文档入口。"""
        return {
            "name": "SparkSandbox",
            "version": __version__,
            "docs": "/docs",
        }

    return app


app = create_app()
