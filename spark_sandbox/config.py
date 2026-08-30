"""服务端配置加载：YAML 文件与环境变量覆盖。

Copyright (c) 2026 SparkSandbox
Author: Charlie
"""

from __future__ import annotations

import os
from dataclasses import dataclass, field
from pathlib import Path
from typing import Any

import yaml

from .types import CgroupConfig, IsolationConfig, Limits


def _env_bool(name: str, default: bool) -> bool:
    """将环境变量解析为布尔值；未设置时返回默认值。"""
    raw = os.environ.get(name)
    if raw is None:
        return default
    return raw.strip().lower() in {"1", "true", "yes", "on"}


@dataclass
class ServerConfig:
    """HTTP 服务与沙箱运行时的全部可配置项。"""

    host: str = "127.0.0.1"
    port: int = 8080
    # HMAC 请求验签：开关与密钥分离；关闭时不校验（即使配了密钥）
    signing_enabled: bool = False
    signing_secret: str = ""
    auth_skew_seconds: int = 300
    # 主动心跳：向业务 URL POST；开启时必须配置 url + signing_secret
    heartbeat_enabled: bool = False
    heartbeat_url: str = ""
    heartbeat_interval_seconds: float = 30.0
    max_concurrency: int = 8
    worker_pool_size: int = 4
    case_parallelism: int = 4
    batch_parallelism: int = 2
    borrow_timeout: float = 30.0
    max_queue_wait_seconds: float = 0.0
    allow_emergency_worker: bool = False
    request_timeout: float = 0.0
    capture_output_limit: int = 1024 * 1024
    inline_output_limit: int = 64 * 1024
    output_preview_bytes: int = 4096
    workspace_root: str = "/tmp/spark-sandbox"
    file_store_root: str = "/tmp/spark-sandbox-files"
    file_store_max_bytes: int = 512 * 1024 * 1024
    file_store_ttl_seconds: int = 3600
    # 单文件 / 批量 / 测例包 / multipart 上传限制
    upload_max_file_bytes: int = 16 * 1024 * 1024
    upload_max_batch_files: int = 32
    upload_max_bundle_bytes: int = 64 * 1024 * 1024
    upload_max_multipart_files: int = 32
    upload_max_multipart_total_bytes: int = 64 * 1024 * 1024
    compile_cache_root: str = "/tmp/spark-sandbox-ccache"
    compile_cache_max_bytes: int = 512 * 1024 * 1024
    compile_cache_ttl_seconds: int = 3600
    compile_cache_enabled: bool = True
    enable_metrics: bool = True
    binary: str = ""
    isolation: IsolationConfig = field(default_factory=IsolationConfig)
    cgroup: CgroupConfig = field(default_factory=CgroupConfig)
    default_limits: Limits = field(default_factory=Limits)
    default_compile_limits: Limits = field(
        default_factory=lambda: Limits(
            cpu_time_ms=10000,
            real_time_ms=15000,
            memory_bytes=512 * 1024 * 1024,
            stack_bytes=128 * 1024 * 1024,
            processes=-1,
            output_bytes=8 * 1024 * 1024,
        )
    )
    enabled_languages: list[str] = field(
        default_factory=lambda: ["c11", "cpp17", "python3", "java17", "go", "nodejs"]
    )
    # 语言命令表路径；空则使用仓库 configs/languages.yaml
    languages_file: str = ""


def _merge_dict(base: dict[str, Any], override: dict[str, Any]) -> dict[str, Any]:
    """深度合并两个字典，override 覆盖同名键。"""
    out = dict(base)
    for key, value in override.items():
        if isinstance(value, dict) and isinstance(out.get(key), dict):
            out[key] = _merge_dict(out[key], value)
        else:
            out[key] = value
    return out


def load_config(path: str | Path | None = None) -> ServerConfig:
    """从 YAML 加载配置，并用环境变量覆盖关键字段。

    优先使用显式 path 或 ``SPARK_SANDBOX_CONFIG``；否则尝试仓库内
    ``configs/default.yaml``。``SPARK_SANDBOX_DISABLE_ISOLATION=1`` 可关闭隔离便于开发。
    """
    config_path = path or os.environ.get("SPARK_SANDBOX_CONFIG")
    data: dict[str, Any] = {}
    if config_path:
        raw = Path(config_path).read_text(encoding="utf-8")
        loaded = yaml.safe_load(raw) or {}
        if not isinstance(loaded, dict):
            raise ValueError("config file must contain a mapping")
        data = loaded
    else:
        default = Path(__file__).resolve().parents[1] / "configs" / "default.yaml"
        if default.exists():
            loaded = yaml.safe_load(default.read_text(encoding="utf-8")) or {}
            if isinstance(loaded, dict):
                data = loaded

    isolation = IsolationConfig.from_dict(data.get("isolation"))
    cgroup = CgroupConfig.from_dict(data.get("cgroup"))
    # 开发友好：可通过环境变量关闭隔离，无需改 YAML。
    if os.environ.get("SPARK_SANDBOX_DISABLE_ISOLATION") == "1":
        isolation.enable_namespaces = False
        cgroup.enabled = False

    cfg = ServerConfig(
        host=str(data.get("host", "127.0.0.1")),
        port=int(data.get("port", 8080)),
        signing_enabled=bool(data.get("signing_enabled", False)),
        signing_secret=str(data.get("signing_secret", "")),
        auth_skew_seconds=int(data.get("auth_skew_seconds", 300)),
        heartbeat_enabled=bool(data.get("heartbeat_enabled", False)),
        heartbeat_url=str(data.get("heartbeat_url", "")),
        heartbeat_interval_seconds=float(data.get("heartbeat_interval_seconds", 30.0)),
        max_concurrency=int(data.get("max_concurrency", 8)),
        worker_pool_size=int(data.get("worker_pool_size", 4)),
        case_parallelism=int(data.get("case_parallelism", 4)),
        batch_parallelism=int(data.get("batch_parallelism", 2)),
        borrow_timeout=float(data.get("borrow_timeout", 30.0)),
        max_queue_wait_seconds=float(data.get("max_queue_wait_seconds", 0.0)),
        allow_emergency_worker=bool(data.get("allow_emergency_worker", False)),
        request_timeout=float(data.get("request_timeout", 0.0)),
        capture_output_limit=int(data.get("capture_output_limit", 1024 * 1024)),
        inline_output_limit=int(data.get("inline_output_limit", 64 * 1024)),
        output_preview_bytes=int(data.get("output_preview_bytes", 4096)),
        workspace_root=str(data.get("workspace_root", "/tmp/spark-sandbox")),
        file_store_root=str(data.get("file_store_root", "/tmp/spark-sandbox-files")),
        file_store_max_bytes=int(data.get("file_store_max_bytes", 512 * 1024 * 1024)),
        file_store_ttl_seconds=int(data.get("file_store_ttl_seconds", 3600)),
        upload_max_file_bytes=int(data.get("upload_max_file_bytes", 16 * 1024 * 1024)),
        upload_max_batch_files=int(data.get("upload_max_batch_files", 32)),
        upload_max_bundle_bytes=int(data.get("upload_max_bundle_bytes", 64 * 1024 * 1024)),
        upload_max_multipart_files=int(data.get("upload_max_multipart_files", 32)),
        upload_max_multipart_total_bytes=int(
            data.get("upload_max_multipart_total_bytes", 64 * 1024 * 1024)
        ),
        compile_cache_root=str(data.get("compile_cache_root", "/tmp/spark-sandbox-ccache")),
        compile_cache_max_bytes=int(data.get("compile_cache_max_bytes", 512 * 1024 * 1024)),
        compile_cache_ttl_seconds=int(data.get("compile_cache_ttl_seconds", 3600)),
        compile_cache_enabled=bool(data.get("compile_cache_enabled", True)),
        enable_metrics=bool(data.get("enable_metrics", True)),
        binary=str(data.get("binary", "")),
        isolation=isolation,
        cgroup=cgroup,
        default_limits=Limits.from_dict(data.get("default_limits")),
        default_compile_limits=(
            Limits.from_dict(data["default_compile_limits"])
            if data.get("default_compile_limits")
            else ServerConfig().default_compile_limits
        ),
        enabled_languages=list(data.get("enabled_languages") or ServerConfig().enabled_languages),
        languages_file=str(data.get("languages_file") or ""),
    )

    if os.environ.get("SPARK_SANDBOX_HOST"):
        cfg.host = os.environ["SPARK_SANDBOX_HOST"]
    if os.environ.get("SPARK_SANDBOX_PORT"):
        cfg.port = int(os.environ["SPARK_SANDBOX_PORT"])
    cfg.signing_enabled = _env_bool("SPARK_SANDBOX_SIGNING_ENABLED", cfg.signing_enabled)
    if os.environ.get("SPARK_SANDBOX_SIGNING_SECRET") is not None:
        cfg.signing_secret = os.environ["SPARK_SANDBOX_SIGNING_SECRET"]
    if os.environ.get("SPARK_SANDBOX_AUTH_SKEW_SECONDS"):
        cfg.auth_skew_seconds = int(os.environ["SPARK_SANDBOX_AUTH_SKEW_SECONDS"])
    cfg.heartbeat_enabled = _env_bool("SPARK_SANDBOX_HEARTBEAT_ENABLED", cfg.heartbeat_enabled)
    if os.environ.get("SPARK_SANDBOX_HEARTBEAT_URL") is not None:
        cfg.heartbeat_url = os.environ["SPARK_SANDBOX_HEARTBEAT_URL"]
    if os.environ.get("SPARK_SANDBOX_HEARTBEAT_INTERVAL_SECONDS"):
        cfg.heartbeat_interval_seconds = float(
            os.environ["SPARK_SANDBOX_HEARTBEAT_INTERVAL_SECONDS"]
        )
    if os.environ.get("SPARK_SANDBOX_BINARY"):
        cfg.binary = os.environ["SPARK_SANDBOX_BINARY"]
    if os.environ.get("SPARK_SANDBOX_MAX_CONCURRENCY"):
        cfg.max_concurrency = int(os.environ["SPARK_SANDBOX_MAX_CONCURRENCY"])
    if os.environ.get("SPARK_SANDBOX_WORKER_POOL_SIZE"):
        cfg.worker_pool_size = int(os.environ["SPARK_SANDBOX_WORKER_POOL_SIZE"])
    if os.environ.get("SPARK_SANDBOX_CASE_PARALLELISM"):
        cfg.case_parallelism = int(os.environ["SPARK_SANDBOX_CASE_PARALLELISM"])
    if os.environ.get("SPARK_SANDBOX_BATCH_PARALLELISM"):
        cfg.batch_parallelism = int(os.environ["SPARK_SANDBOX_BATCH_PARALLELISM"])
    if os.environ.get("SPARK_SANDBOX_ALLOW_EMERGENCY_WORKER") is not None:
        cfg.allow_emergency_worker = _env_bool(
            "SPARK_SANDBOX_ALLOW_EMERGENCY_WORKER", cfg.allow_emergency_worker
        )
    if os.environ.get("SPARK_SANDBOX_MAX_QUEUE_WAIT_SECONDS"):
        cfg.max_queue_wait_seconds = float(os.environ["SPARK_SANDBOX_MAX_QUEUE_WAIT_SECONDS"])
    cfg.enable_metrics = _env_bool("SPARK_SANDBOX_ENABLE_METRICS", cfg.enable_metrics)
    return cfg
