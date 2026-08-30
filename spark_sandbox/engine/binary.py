"""引擎二进制路径解析。

Copyright (c) 2026 SparkSandbox
Author: Charlie
"""

from __future__ import annotations

import os
from pathlib import Path


def default_binary_path() -> Path:
    """解析当前服务应使用的 sparksandbox 引擎可执行文件路径。

    优先环境变量 ``SPARK_SANDBOX_BINARY``，否则依次尝试常见安装路径与本地 build 产物。
    """
    env_path = os.environ.get("SPARK_SANDBOX_BINARY")
    if env_path:
        return Path(env_path)
    for candidate in (
        Path("/usr/local/bin/sparksandbox"),
        Path("/usr/bin/sparksandbox"),
        Path(__file__).resolve().parents[2] / "build" / "sparksandbox",
    ):
        if candidate.exists():
            return candidate
    return Path("/usr/local/bin/sparksandbox")
