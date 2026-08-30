"""主动心跳上报：按间隔向业务 URL POST 加密 JSON，并用 HMAC 加签。

Body 使用 AES-256-GCM 加密（密钥由 signing_secret 派生），HTTP 上仅为密文信封；
请求头仍带三个 X-Spark-* HMAC 头。

Copyright (c) 2026 SparkSandbox
Author: Charlie
"""

from __future__ import annotations

import asyncio
import base64
import hashlib
import json
import logging
import os
import platform
import secrets
import socket
import time
from pathlib import Path
from typing import Any, Callable

import httpx
from cryptography.hazmat.primitives.ciphers.aead import AESGCM

from spark_sandbox import __version__
from spark_sandbox.signing import HEADER_TIMESTAMP, sign_request

logger = logging.getLogger(__name__)

HEARTBEAT_TIMEOUT_S = 5.0
MIN_INTERVAL_S = 5.0
HEARTBEAT_ENC_ALG = "A256GCM"
HEARTBEAT_ENC_VERSION = 1
_KEY_INFO = b"spark-sandbox-heartbeat-aes256-v1"


def derive_heartbeat_key(secret: str) -> bytes:
    """由 signing_secret 派生 32 字节 AES 密钥。"""
    return hashlib.sha256(_KEY_INFO + b"\0" + secret.encode("utf-8")).digest()


def encrypt_heartbeat_payload(
    secret: str,
    payload: dict[str, Any],
    *,
    aad: bytes | None = None,
) -> dict[str, Any]:
    """将明文心跳 dict 加密为可 JSON 序列化的信封（无明文业务字段）。"""
    key = derive_heartbeat_key(secret)
    iv = secrets.token_bytes(12)
    plaintext = json.dumps(payload, ensure_ascii=False, separators=(",", ":")).encode("utf-8")
    ciphertext = AESGCM(key).encrypt(iv, plaintext, aad)
    return {
        "v": HEARTBEAT_ENC_VERSION,
        "alg": HEARTBEAT_ENC_ALG,
        "iv": base64.b64encode(iv).decode("ascii"),
        "ciphertext": base64.b64encode(ciphertext).decode("ascii"),
    }


def decrypt_heartbeat_payload(
    secret: str,
    envelope: dict[str, Any],
    *,
    aad: bytes | None = None,
) -> dict[str, Any]:
    """解密心跳信封；供接收方与测试使用。"""
    if int(envelope.get("v", 0)) != HEARTBEAT_ENC_VERSION:
        raise ValueError(f"unsupported heartbeat envelope version: {envelope.get('v')}")
    if envelope.get("alg") != HEARTBEAT_ENC_ALG:
        raise ValueError(f"unsupported heartbeat alg: {envelope.get('alg')}")
    iv = base64.b64decode(envelope["iv"])
    ciphertext = base64.b64decode(envelope["ciphertext"])
    key = derive_heartbeat_key(secret)
    plaintext = AESGCM(key).decrypt(iv, ciphertext, aad)
    data = json.loads(plaintext.decode("utf-8"))
    if not isinstance(data, dict):
        raise ValueError("decrypted heartbeat payload must be an object")
    return data


def _safe_call(fn: Callable[[], dict[str, Any]], label: str) -> dict[str, Any]:
    try:
        return dict(fn() or {})
    except Exception:  # noqa: BLE001 — 心跳不能因统计失败中断
        logger.exception("heartbeat: %s failed", label)
        return {}


def collect_node_info() -> dict[str, Any]:
    """主机名、平台、本机 IP 等节点信息。"""
    hostname = socket.gethostname()
    ips = _collect_ipv4s(hostname)
    primary = _guess_primary_ipv4()
    if primary and primary not in ips:
        ips.append(primary)
    return {
        "hostname": hostname,
        "pid": os.getpid(),
        "platform": platform.system(),
        "platform_release": platform.release(),
        "arch": platform.machine(),
        "python": platform.python_version(),
        "ips": ips,
        "primary_ip": primary or (ips[0] if ips else ""),
    }


def _collect_ipv4s(hostname: str) -> list[str]:
    found: list[str] = []
    try:
        for info in socket.getaddrinfo(hostname, None, family=socket.AF_INET):
            ip = info[4][0]
            if ip and not ip.startswith("127."):
                found.append(ip)
    except OSError:
        pass
    return list(dict.fromkeys(found))


def _guess_primary_ipv4() -> str:
    """通过 UDP connect 推断默认出站网卡 IPv4（不实际发包）。"""
    try:
        with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as sock:
            sock.connect(("8.8.8.8", 80))
            ip = sock.getsockname()[0]
            if ip and not ip.startswith("127."):
                return ip
    except OSError:
        pass
    return ""


def collect_resources() -> dict[str, Any]:
    """当前节点 CPU / 内存 / 本进程资源（尽量用 stdlib，失败则省略字段）。"""
    out: dict[str, Any] = {
        "cpu_count": os.cpu_count() or 0,
    }
    try:
        load1, load5, load15 = os.getloadavg()
        out["load_avg_1m"] = round(load1, 3)
        out["load_avg_5m"] = round(load5, 3)
        out["load_avg_15m"] = round(load15, 3)
    except (AttributeError, OSError):
        pass

    mem = _read_meminfo()
    if mem:
        total = mem.get("MemTotal")
        available = mem.get("MemAvailable")
        if total is not None:
            out["memory_total_bytes"] = total
        if available is not None:
            out["memory_available_bytes"] = available
        if total is not None and available is not None:
            used = max(0, total - available)
            out["memory_used_bytes"] = used
            out["memory_used_percent"] = round(used * 100.0 / total, 2) if total else 0.0

    proc = _read_process_memory()
    out.update(proc)
    return out


def _read_meminfo() -> dict[str, int]:
    """解析 /proc/meminfo（Linux / 容器）；单位转为字节。"""
    path = Path("/proc/meminfo")
    if not path.is_file():
        return {}
    try:
        text = path.read_text(encoding="utf-8", errors="replace")
    except OSError:
        return {}
    result: dict[str, int] = {}
    for line in text.splitlines():
        if ":" not in line:
            continue
        key, raw = line.split(":", 1)
        parts = raw.strip().split()
        if not parts:
            continue
        try:
            value = int(parts[0])
        except ValueError:
            continue
        if len(parts) > 1 and parts[1].lower() == "kb":
            value *= 1024
        result[key] = value
    return result


def _read_process_memory() -> dict[str, int]:
    """本进程 RSS / VmSize（Linux /proc/self/status）。"""
    path = Path("/proc/self/status")
    if not path.is_file():
        return {}
    try:
        text = path.read_text(encoding="utf-8", errors="replace")
    except OSError:
        return {}
    out: dict[str, int] = {}
    for line in text.splitlines():
        if line.startswith("VmRSS:"):
            parts = line.split()
            if len(parts) >= 2:
                try:
                    out["process_rss_bytes"] = int(parts[1]) * 1024
                except ValueError:
                    pass
        elif line.startswith("VmSize:"):
            parts = line.split()
            if len(parts) >= 2:
                try:
                    out["process_vms_bytes"] = int(parts[1]) * 1024
                except ValueError:
                    pass
    return out


class HeartbeatReporter:
    """后台循环向 ``heartbeat_url`` 发送加密且加签的心跳。"""

    def __init__(
        self,
        *,
        url: str,
        secret: str,
        interval_seconds: float,
        started_at: float,
        listen_host: str = "",
        listen_port: int = 0,
        max_concurrency: int = 0,
        worker_pool_size: int = 0,
        pool_stats: Callable[[], dict[str, Any]] | None = None,
        compile_cache_stats: Callable[[], dict[str, Any]] | None = None,
        languages_info: Callable[[], dict[str, Any]] | None = None,
        client: httpx.AsyncClient | None = None,
    ) -> None:
        self._url = url.strip()
        self._secret = secret
        self._interval = max(MIN_INTERVAL_S, float(interval_seconds))
        self._started_at = float(started_at)
        self._listen_host = listen_host
        self._listen_port = int(listen_port)
        self._max_concurrency = int(max_concurrency)
        self._worker_pool_size = int(worker_pool_size)
        self._pool_stats = pool_stats
        self._compile_cache_stats = compile_cache_stats
        self._languages_info = languages_info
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
        """构造明文心跳 dict（发送前会再加密）。"""
        now = time.time()
        pool = _safe_call(self._pool_stats, "pool.stats()") if self._pool_stats else {}
        compile_cache = (
            _safe_call(self._compile_cache_stats, "compile_cache.stats()")
            if self._compile_cache_stats
            else {}
        )
        languages = (
            _safe_call(self._languages_info, "languages.info()")
            if self._languages_info
            else {}
        )
        try:
            node = collect_node_info()
        except Exception:  # noqa: BLE001
            logger.exception("heartbeat: collect_node_info failed")
            node = {}
        try:
            resources = collect_resources()
        except Exception:  # noqa: BLE001
            logger.exception("heartbeat: collect_resources failed")
            resources = {}

        return {
            "service": "SparkSandbox",
            "version": __version__,
            "status": "ok",
            "started_at": self._started_at,
            "sent_at": now,
            "uptime_seconds": round(max(0.0, now - self._started_at), 3),
            "node": node,
            "listen": {
                "host": self._listen_host,
                "port": self._listen_port,
            },
            "capacity": {
                "max_concurrency": self._max_concurrency,
                "worker_pool_size": self._worker_pool_size,
            },
            "resources": resources,
            "pool": pool,
            "compile_cache": compile_cache,
            "languages": languages,
        }

    def build_encrypted_body(self, *, aad: bytes | None = None) -> dict[str, Any]:
        """构造线上发送的加密信封。"""
        return encrypt_heartbeat_payload(self._secret, self.build_payload(), aad=aad)

    async def send_once(self) -> None:
        """发送一次加密心跳（供循环与测试调用）。"""
        if self._client is None:
            self._client = httpx.AsyncClient(timeout=HEARTBEAT_TIMEOUT_S)
            self._owns_client = True
        headers = {"Content-Type": "application/json"}
        sign_headers = sign_request(self._secret)
        headers.update(sign_headers)
        # AAD 绑定请求时间戳，密文与头一致才可解密
        aad = sign_headers[HEADER_TIMESTAMP].encode("utf-8")
        body = self.build_encrypted_body(aad=aad)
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
            except httpx.HTTPError as exc:
                # 连通性/超时属预期可恢复错误，避免每轮打满 traceback
                logger.warning(
                    "heartbeat POST to %s failed: %s: %s",
                    self._url,
                    type(exc).__name__,
                    exc,
                )
                if "host.docker.internal" in self._url or "172.17.0.1" in self._url:
                    logger.warning(
                        "hint: ensure the receiver listens on 0.0.0.0 (not 127.0.0.1), "
                        "and the container has --add-host=host.docker.internal:host-gateway"
                    )
            except Exception:  # noqa: BLE001
                logger.exception("heartbeat POST to %s failed", self._url)
            try:
                await asyncio.wait_for(self._stop.wait(), timeout=self._interval)
                break
            except asyncio.TimeoutError:
                continue
