"""核心数据类型：执行状态、资源限制、隔离与进程结果。

Copyright (c) 2026 SparkSandbox
Author: Charlie
"""

from __future__ import annotations

from dataclasses import asdict, dataclass, field
from enum import StrEnum
from typing import Any


class Status(StrEnum):
    """沙箱执行状态（仅描述进程执行结果）。

    succeeded：正常结束；compile_failed：编译失败；runtime_error：运行异常；
    time_limit_exceeded：超时；memory_limit_exceeded：超内存；
    output_limit_exceeded：输出超限；security_violation：安全策略拦截；
    internal_error：沙箱内部错误。
    """

    SUCCEEDED = "succeeded"
    COMPILE_FAILED = "compile_failed"
    RUNTIME_ERROR = "runtime_error"
    TIME_LIMIT_EXCEEDED = "time_limit_exceeded"
    MEMORY_LIMIT_EXCEEDED = "memory_limit_exceeded"
    OUTPUT_LIMIT_EXCEEDED = "output_limit_exceeded"
    SECURITY_VIOLATION = "security_violation"
    INTERNAL_ERROR = "internal_error"


class Stage(StrEnum):
    """当前所处阶段：无 / 编译 / 运行。"""

    NONE = "none"
    COMPILE = "compile"
    RUN = "run"


@dataclass(slots=True)
class Limits:
    """单次进程的资源限制（CPU、墙钟、内存、栈、进程数、输出大小）。"""

    cpu_time_ms: int = 1000
    real_time_ms: int = 3000
    memory_bytes: int = 256 * 1024 * 1024
    stack_bytes: int = 128 * 1024 * 1024
    processes: int = 32
    output_bytes: int = 1024 * 1024

    def to_dict(self) -> dict[str, Any]:
        """序列化为字典，便于传给引擎 JSON 协议。"""
        return asdict(self)

    @classmethod
    def from_dict(cls, data: dict[str, Any] | None) -> Limits:
        """从字典反序列化；缺省字段使用默认值。"""
        if not data:
            return cls()
        return cls(
            cpu_time_ms=int(data.get("cpu_time_ms", 1000)),
            real_time_ms=int(data.get("real_time_ms", 3000)),
            memory_bytes=int(data.get("memory_bytes", 256 * 1024 * 1024)),
            stack_bytes=int(data.get("stack_bytes", 128 * 1024 * 1024)),
            processes=int(data.get("processes", 32)),
            output_bytes=int(data.get("output_bytes", 1024 * 1024)),
        )


@dataclass(slots=True)
class RunUser:
    """沙箱内运行用户的 uid/gid（默认 nobody）。"""

    uid: int = 65534
    gid: int = 65534

    def to_dict(self) -> dict[str, Any]:
        """序列化为字典。"""
        return asdict(self)


@dataclass(slots=True)
class BindMount:
    """命名空间内的绑定挂载项。"""

    source: str
    target: str
    read_only: bool = True
    recursive: bool = True

    def to_dict(self) -> dict[str, Any]:
        """序列化为字典。"""
        return asdict(self)


@dataclass(slots=True)
class IsolationConfig:
    """命名空间与 rootfs 隔离配置。"""

    enable_namespaces: bool = True
    isolate_network: bool = True
    isolate_ipc: bool = True
    isolate_uts: bool = True
    private_mounts: bool = True
    rootfs_path: str = ""
    use_pivot_root: bool = True
    bind_workspace: bool = True
    bind_mounts: list[BindMount] = field(default_factory=list)

    def to_dict(self) -> dict[str, Any]:
        """序列化为引擎可识别的隔离配置字典。"""
        return {
            "enable_namespaces": self.enable_namespaces,
            "isolate_network": self.isolate_network,
            "isolate_ipc": self.isolate_ipc,
            "isolate_uts": self.isolate_uts,
            "private_mounts": self.private_mounts,
            "rootfs_path": self.rootfs_path,
            "use_pivot_root": self.use_pivot_root,
            "bind_workspace": self.bind_workspace,
            "bind_mounts": [m.to_dict() for m in self.bind_mounts],
        }

    @classmethod
    def from_dict(cls, data: dict[str, Any] | None) -> IsolationConfig:
        """从字典反序列化隔离配置。"""
        if not data:
            return cls()
        mounts = [
            BindMount(
                source=m["source"],
                target=m["target"],
                read_only=bool(m.get("read_only", True)),
                recursive=bool(m.get("recursive", True)),
            )
            for m in data.get("bind_mounts", [])
        ]
        return cls(
            enable_namespaces=bool(data.get("enable_namespaces", True)),
            isolate_network=bool(data.get("isolate_network", True)),
            isolate_ipc=bool(data.get("isolate_ipc", True)),
            isolate_uts=bool(data.get("isolate_uts", True)),
            private_mounts=bool(data.get("private_mounts", True)),
            rootfs_path=str(data.get("rootfs_path", "")),
            use_pivot_root=bool(data.get("use_pivot_root", True)),
            bind_workspace=bool(data.get("bind_workspace", True)),
            bind_mounts=mounts,
        )


@dataclass(slots=True)
class CgroupConfig:
    """cgroup 路径与版本配置，用于内存/进程数限制。"""

    enabled: bool = True
    version: str = "auto"
    base_path: str = "/sys/fs/cgroup/spark-sandbox"
    v1_memory_base_path: str = ""
    v1_pids_base_path: str = ""

    def to_dict(self) -> dict[str, Any]:
        """序列化为字典。"""
        return asdict(self)

    @classmethod
    def from_dict(cls, data: dict[str, Any] | None) -> CgroupConfig:
        """从字典反序列化 cgroup 配置。"""
        if not data:
            return cls()
        return cls(
            enabled=bool(data.get("enabled", True)),
            version=str(data.get("version", "auto")),
            base_path=str(data.get("base_path", "/sys/fs/cgroup/spark-sandbox")),
            v1_memory_base_path=str(data.get("v1_memory_base_path", "")),
            v1_pids_base_path=str(data.get("v1_pids_base_path", "")),
        )


@dataclass(slots=True)
class ProcessResult:
    """单次编译或运行进程的结果摘要。"""

    status: Status
    stage: Stage
    cpu_time_ms: int = 0
    real_time_ms: int = 0
    memory_bytes: int = 0
    signal: int = 0
    exit_code: int = 0
    error_code: str = ""
    message: str = ""

    @classmethod
    def from_dict(cls, data: dict[str, Any] | None) -> ProcessResult:
        """从引擎返回的字典解析进程结果；非法状态回落为 INTERNAL_ERROR / NONE。"""
        data = data or {}
        status_raw = data.get("status", "succeeded")
        try:
            status = Status(status_raw)
        except ValueError:
            status = Status.INTERNAL_ERROR
        stage_raw = data.get("stage", "none")
        try:
            stage = Stage(stage_raw)
        except ValueError:
            stage = Stage.NONE
        return cls(
            status=status,
            stage=stage,
            cpu_time_ms=int(data.get("cpu_time_ms", 0)),
            real_time_ms=int(data.get("real_time_ms", 0)),
            memory_bytes=int(data.get("memory_bytes", 0)),
            signal=int(data.get("signal", 0)),
            exit_code=int(data.get("exit_code", 0)),
            error_code=str(data.get("error_code", "")),
            message=str(data.get("message", "")),
        )

    def to_dict(self) -> dict[str, Any]:
        """序列化为 API/引擎可交换的字典。"""
        return {
            "status": self.status.value,
            "stage": self.stage.value,
            "cpu_time_ms": self.cpu_time_ms,
            "real_time_ms": self.real_time_ms,
            "memory_bytes": self.memory_bytes,
            "signal": self.signal,
            "exit_code": self.exit_code,
            "error_code": self.error_code,
            "message": self.message,
        }
