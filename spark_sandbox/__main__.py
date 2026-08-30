"""命令行入口：启动 SparkSandbox HTTP 服务。

Copyright (c) 2026 SparkSandbox
Author: Charlie
"""

from __future__ import annotations

import argparse

import uvicorn

from spark_sandbox.config import load_config
from spark_sandbox.server import create_app


def main() -> None:
    """解析命令行参数并启动 uvicorn HTTP 服务。"""
    parser = argparse.ArgumentParser(description="SparkSandbox HTTP 服务")
    parser.add_argument("--config", default=None, help="YAML 配置文件路径")
    parser.add_argument("--host", default=None)
    parser.add_argument("--port", type=int, default=None)
    args = parser.parse_args()

    cfg = load_config(args.config)
    if args.host:
        cfg.host = args.host
    if args.port:
        cfg.port = args.port

    app = create_app(cfg)
    uvicorn.run(app, host=cfg.host, port=cfg.port, log_level="info")


if __name__ == "__main__":
    main()
