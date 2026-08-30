"""资源限制 API 模型。

Copyright (c) 2026 SparkSandbox
Author: Charlie
"""

from __future__ import annotations

from pydantic import BaseModel

from spark_sandbox.types import Limits


class LimitsModel(BaseModel):
    """API 侧资源限制模型，可转换为内部 ``Limits``。"""

    cpu_time_ms: int = 1000
    real_time_ms: int = 3000
    memory_bytes: int = 256 * 1024 * 1024
    stack_bytes: int = 128 * 1024 * 1024
    processes: int = 32
    output_bytes: int = 1024 * 1024

    def to_limits(self) -> Limits:
        """转换为引擎使用的 ``Limits`` 数据类。"""
        return Limits(
            cpu_time_ms=self.cpu_time_ms,
            real_time_ms=self.real_time_ms,
            memory_bytes=self.memory_bytes,
            stack_bytes=self.stack_bytes,
            processes=self.processes,
            output_bytes=self.output_bytes,
        )
