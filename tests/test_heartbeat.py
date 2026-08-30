"""主动心跳上报：开关、加签头、加密信封与配置校验。"""

from __future__ import annotations

import asyncio
import hashlib
import hmac
import json
import sys
import time
from pathlib import Path

import httpx
import pytest

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT))

from spark_sandbox import __version__
from spark_sandbox.config import ServerConfig, load_config
from spark_sandbox.server import create_app
from spark_sandbox.server.heartbeat import (
    MIN_INTERVAL_S,
    HeartbeatReporter,
    decrypt_heartbeat_payload,
    encrypt_heartbeat_payload,
)
from spark_sandbox.signing import HEADER_NONCE, HEADER_SIGNATURE, HEADER_TIMESTAMP, canonical_string

SECRET = "heartbeat-test-secret"


def _verify_headers(headers: httpx.Headers, secret: str) -> None:
    ts = headers[HEADER_TIMESTAMP]
    nonce = headers[HEADER_NONCE]
    sig = headers[HEADER_SIGNATURE]
    expected = hmac.new(
        secret.encode("utf-8"),
        canonical_string(ts, nonce).encode("utf-8"),
        hashlib.sha256,
    ).hexdigest()
    assert hmac.compare_digest(sig, expected)


def test_send_once_posts_encrypted_signed_envelope():
    captured: list[httpx.Request] = []

    def handler(request: httpx.Request) -> httpx.Response:
        captured.append(request)
        return httpx.Response(200, json={"ok": True})

    async def _run() -> None:
        client = httpx.AsyncClient(transport=httpx.MockTransport(handler), timeout=5.0)
        reporter = HeartbeatReporter(
            url="http://biz.example/heartbeat",
            secret=SECRET,
            interval_seconds=5,
            started_at=1_710_000_000.0,
            pool_stats=lambda: {"pool_size": 2, "active_count": 0},
            client=client,
        )
        await reporter.send_once()
        await client.aclose()

    asyncio.run(_run())

    assert len(captured) == 1
    req = captured[0]
    assert req.method == "POST"
    assert str(req.url) == "http://biz.example/heartbeat"
    assert req.headers["content-type"].startswith("application/json")
    _verify_headers(req.headers, SECRET)
    envelope = json.loads(req.read())
    # 线上 body 只有密文信封，不能直接读到业务字段
    assert set(envelope.keys()) == {"v", "alg", "iv", "ciphertext"}
    assert "service" not in envelope
    assert "pool" not in envelope
    aad = req.headers[HEADER_TIMESTAMP].encode("utf-8")
    data = decrypt_heartbeat_payload(SECRET, envelope, aad=aad)
    assert data["service"] == "SparkSandbox"
    assert data["version"] == __version__
    assert data["status"] == "ok"
    assert data["started_at"] == 1_710_000_000.0
    assert isinstance(data["sent_at"], float)
    assert data["uptime_seconds"] >= 0
    assert data["pool"] == {"pool_size": 2, "active_count": 0}
    assert "hostname" in data["node"]
    assert "cpu_count" in data["resources"]


def test_send_once_without_pool_stats():
    captured: list[httpx.Request] = []

    def handler(request: httpx.Request) -> httpx.Response:
        captured.append(request)
        return httpx.Response(200)

    async def _run() -> None:
        client = httpx.AsyncClient(transport=httpx.MockTransport(handler))
        reporter = HeartbeatReporter(
            url="http://example/hb",
            secret=SECRET,
            interval_seconds=10,
            started_at=100.0,
            pool_stats=None,
            client=client,
        )
        await reporter.send_once()
        await client.aclose()

    asyncio.run(_run())
    req = captured[0]
    envelope = json.loads(req.read())
    aad = req.headers[HEADER_TIMESTAMP].encode("utf-8")
    data = decrypt_heartbeat_payload(SECRET, envelope, aad=aad)
    assert data["pool"] == {}


def test_wrong_aad_or_secret_cannot_decrypt():
    payload = {"service": "SparkSandbox", "pool": {}}
    env = encrypt_heartbeat_payload(SECRET, payload, aad=b"111")
    with pytest.raises(Exception):
        decrypt_heartbeat_payload(SECRET, env, aad=b"222")
    with pytest.raises(Exception):
        decrypt_heartbeat_payload("other-secret", env, aad=b"111")


def test_loop_posts_then_stop():
    posts = 0

    def handler(request: httpx.Request) -> httpx.Response:
        nonlocal posts
        posts += 1
        return httpx.Response(204)

    async def _run() -> None:
        client = httpx.AsyncClient(transport=httpx.MockTransport(handler))
        reporter = HeartbeatReporter(
            url="http://example/hb",
            secret=SECRET,
            interval_seconds=5,
            started_at=1.0,
            client=client,
        )
        reporter._interval = 0.05
        reporter.start()
        await asyncio.sleep(0.18)
        await reporter.stop()
        await client.aclose()

    asyncio.run(_run())
    assert posts >= 2


def test_create_app_rejects_heartbeat_without_url():
    cfg = ServerConfig()
    cfg.heartbeat_enabled = True
    cfg.heartbeat_url = ""
    cfg.signing_secret = SECRET
    with pytest.raises(ValueError, match="heartbeat_url"):
        create_app(cfg)


def test_create_app_rejects_heartbeat_without_secret():
    cfg = ServerConfig()
    cfg.heartbeat_enabled = True
    cfg.heartbeat_url = "http://example/hb"
    cfg.signing_secret = ""
    with pytest.raises(ValueError, match="signing_secret"):
        create_app(cfg)


def test_create_app_ok_when_heartbeat_disabled_without_url():
    cfg = ServerConfig()
    cfg.heartbeat_enabled = False
    cfg.heartbeat_url = ""
    cfg.signing_secret = ""
    app = create_app(cfg)
    assert app.title == "SparkSandbox"


def test_heartbeat_config_from_yaml_and_env(monkeypatch, tmp_path: Path):
    yaml_path = tmp_path / "hb.yaml"
    yaml_path.write_text(
        "\n".join(
            [
                "host: 127.0.0.1",
                "port: 8080",
                "heartbeat_enabled: false",
                "heartbeat_url: http://from-yaml/hb",
                "heartbeat_interval_seconds: 45",
                "signing_secret: yaml-secret",
            ]
        ),
        encoding="utf-8",
    )
    cfg = load_config(yaml_path)
    assert cfg.heartbeat_enabled is False
    assert cfg.heartbeat_url == "http://from-yaml/hb"
    assert cfg.heartbeat_interval_seconds == 45.0

    monkeypatch.setenv("SPARK_SANDBOX_HEARTBEAT_ENABLED", "true")
    monkeypatch.setenv("SPARK_SANDBOX_HEARTBEAT_URL", "http://from-env/hb")
    monkeypatch.setenv("SPARK_SANDBOX_HEARTBEAT_INTERVAL_SECONDS", "12")
    cfg2 = load_config(yaml_path)
    assert cfg2.heartbeat_enabled is True
    assert cfg2.heartbeat_url == "http://from-env/hb"
    assert cfg2.heartbeat_interval_seconds == 12.0


def test_min_interval_constant():
    assert MIN_INTERVAL_S == 5.0


def test_build_payload_includes_listen_and_capacity():
    reporter = HeartbeatReporter(
        url="http://example/hb",
        secret=SECRET,
        interval_seconds=30,
        started_at=time.time() - 10,
        listen_host="0.0.0.0",
        listen_port=8080,
        max_concurrency=8,
        worker_pool_size=4,
        pool_stats=lambda: {"pool_size": 4},
        compile_cache_stats=lambda: {"hits": 1, "misses": 2},
        languages_info=lambda: {
            "keys": ["python3"],
            "languages": [{"id": "python3", "label": "Python 3", "source_filename": "main.py"}],
        },
    )
    data = reporter.build_payload()
    assert data["listen"] == {"host": "0.0.0.0", "port": 8080}
    assert data["capacity"] == {"max_concurrency": 8, "worker_pool_size": 4}
    assert data["pool"] == {"pool_size": 4}
    assert data["compile_cache"] == {"hits": 1, "misses": 2}
    assert data["languages"]["keys"] == ["python3"]
    assert data["uptime_seconds"] >= 9
    assert isinstance(data["node"]["hostname"], str)
    assert data["resources"]["cpu_count"] >= 0


def test_collect_node_and_resources_helpers():
    from spark_sandbox.server.heartbeat import collect_node_info, collect_resources

    node = collect_node_info()
    assert node["hostname"]
    assert isinstance(node["ips"], list)
    assert "primary_ip" in node
    resources = collect_resources()
    assert "cpu_count" in resources
