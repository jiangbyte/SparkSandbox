"""HMAC 请求验签：开关、正例、篡改、过期、重放、缺头。"""

from __future__ import annotations

import json
import os
import sys
import tempfile
import time
from pathlib import Path

import pytest
from fastapi.testclient import TestClient

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT))

from spark_sandbox.config import ServerConfig
from spark_sandbox.server import create_app
from spark_sandbox.signing import sign_request


def _binary_path() -> Path:
    env = os.environ.get("SPARK_SANDBOX_BINARY")
    if env:
        return Path(env)
    return ROOT / "build" / "sparksandbox"


SECRET = "test-signing-secret-please-change"


def _base_cfg(tmp: str) -> ServerConfig:
    cfg = ServerConfig()
    cfg.host = "127.0.0.1"
    cfg.port = 18099
    cfg.binary = str(_binary_path())
    cfg.workspace_root = tmp
    cfg.file_store_root = str(Path(tmp) / "files")
    cfg.compile_cache_root = str(Path(tmp) / "ccache")
    cfg.worker_pool_size = 1
    cfg.max_concurrency = 2
    cfg.enabled_languages = ["python3"]
    cfg.isolation.enable_namespaces = False
    cfg.cgroup.enabled = False
    cfg.signing_secret = SECRET
    cfg.auth_skew_seconds = 300
    return cfg


@pytest.fixture
def unsigned_client(tmp_path: Path):
    """signing_enabled=false：无需验签。"""
    if not _binary_path().is_file():
        pytest.skip("sparksandbox binary not found")
    cfg = _base_cfg(str(tmp_path))
    cfg.signing_enabled = False
    app = create_app(cfg)
    with TestClient(app) as client:
        yield client


@pytest.fixture
def signed_client(tmp_path: Path):
    """signing_enabled=true。"""
    if not _binary_path().is_file():
        pytest.skip("sparksandbox binary not found")
    cfg = _base_cfg(str(tmp_path))
    cfg.signing_enabled = True
    app = create_app(cfg)
    with TestClient(app) as client:
        yield client


def _post_run(client: TestClient, headers: dict[str, str] | None, body: dict):
    raw = json.dumps(body).encode("utf-8")
    h = {"Content-Type": "application/json"}
    if headers:
        h.update(headers)
    return client.post("/v1/run", content=raw, headers=h), raw


def test_signing_disabled_allows_bare_request(unsigned_client: TestClient) -> None:
    resp, _ = _post_run(
        unsigned_client,
        None,
        {"language": "python3", "code": "print(1)"},
    )
    assert resp.status_code == 200, resp.text
    assert resp.json()["status"] == "succeeded"


def test_signing_enabled_missing_headers(signed_client: TestClient) -> None:
    resp, _ = _post_run(
        signed_client,
        None,
        {"language": "python3", "code": "print(1)"},
    )
    assert resp.status_code == 401


def test_signing_enabled_authorization_alone_rejected(signed_client: TestClient) -> None:
    resp, _ = _post_run(
        signed_client,
        {"Authorization": "Bearer irrelevant"},
        {"language": "python3", "code": "print(1)"},
    )
    assert resp.status_code == 401


def test_signing_enabled_valid_signature(signed_client: TestClient) -> None:
    body = {"language": "python3", "code": "print(2)"}
    raw = json.dumps(body).encode("utf-8")
    headers = sign_request(SECRET, method="POST", path="/v1/run", body=raw)
    headers["Content-Type"] = "application/json"
    resp = signed_client.post("/v1/run", content=raw, headers=headers)
    assert resp.status_code == 200, resp.text
    assert resp.json()["status"] == "succeeded"
    assert resp.json()["stdout"].strip() == "2"


def test_signing_enabled_tampered_body(signed_client: TestClient) -> None:
    body = {"language": "python3", "code": "print(1)"}
    raw = json.dumps(body).encode("utf-8")
    headers = sign_request(SECRET, method="POST", path="/v1/run", body=raw)
    headers["Content-Type"] = "application/json"
    tampered = json.dumps({"language": "python3", "code": "print(9)"}).encode("utf-8")
    resp = signed_client.post("/v1/run", content=tampered, headers=headers)
    assert resp.status_code == 401


def test_signing_enabled_expired_timestamp(signed_client: TestClient) -> None:
    body = {"language": "python3", "code": "print(1)"}
    raw = json.dumps(body).encode("utf-8")
    headers = sign_request(
        SECRET,
        method="POST",
        path="/v1/run",
        body=raw,
        timestamp=int(time.time()) - 10_000,
    )
    headers["Content-Type"] = "application/json"
    resp = signed_client.post("/v1/run", content=raw, headers=headers)
    assert resp.status_code == 401
    assert "timestamp" in resp.json()["detail"]


def test_signing_enabled_nonce_replay(signed_client: TestClient) -> None:
    body = {"language": "python3", "code": "print(1)"}
    raw = json.dumps(body).encode("utf-8")
    headers = sign_request(
        SECRET,
        method="POST",
        path="/v1/run",
        body=raw,
        nonce="fixed-nonce-for-replay-test",
    )
    headers["Content-Type"] = "application/json"
    first = signed_client.post("/v1/run", content=raw, headers=headers)
    assert first.status_code == 200, first.text
    second = signed_client.post("/v1/run", content=raw, headers=headers)
    assert second.status_code == 401


def test_create_app_rejects_enabled_without_secret() -> None:
    with tempfile.TemporaryDirectory() as tmp:
        cfg = _base_cfg(tmp)
        cfg.signing_enabled = True
        cfg.signing_secret = ""
        with pytest.raises(ValueError, match="signing_secret"):
            create_app(cfg)


def test_multipart_signed(signed_client: TestClient) -> None:
    """对 multipart raw body 验签后上传。"""
    # 构造简单 multipart：仅 payload JSON（无文件）也可走 multipart 路径
    boundary = "----SparkBoundary7MA4YWxk"
    payload = json.dumps({"language": "python3", "code": "print(3)"})
    parts = (
        f"--{boundary}\r\n"
        f'Content-Disposition: form-data; name="payload"\r\n\r\n'
        f"{payload}\r\n"
        f"--{boundary}--\r\n"
    )
    raw = parts.encode("utf-8")
    headers = sign_request(SECRET, method="POST", path="/v1/run", body=raw)
    headers["Content-Type"] = f"multipart/form-data; boundary={boundary}"
    resp = signed_client.post("/v1/run", content=raw, headers=headers)
    assert resp.status_code == 200, resp.text
    assert resp.json()["status"] == "succeeded"
    assert resp.json()["stdout"].strip() == "3"


def test_health_unsigned_when_signing_on(signed_client: TestClient) -> None:
    resp = signed_client.get("/v1/health")
    assert resp.status_code == 200
