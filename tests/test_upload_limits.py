"""上传限制单元/集成测试（不依赖引擎二进制）。"""

from __future__ import annotations

from pathlib import Path

import pytest
from fastapi.testclient import TestClient

from spark_sandbox.config import ServerConfig
from spark_sandbox.server import create_app
from spark_sandbox.types import CgroupConfig, IsolationConfig


@pytest.fixture()
def client(tmp_path: Path):
    cfg = ServerConfig(
        workspace_root=str(tmp_path / "ws"),
        file_store_root=str(tmp_path / "files"),
        compile_cache_root=str(tmp_path / "ccache"),
        compile_cache_enabled=False,
        worker_pool_size=1,
        max_concurrency=1,
        upload_max_file_bytes=1024,
        upload_max_batch_files=2,
        upload_max_bundle_bytes=2048,
        upload_max_multipart_files=2,
        upload_max_multipart_total_bytes=2048,
        isolation=IsolationConfig(enable_namespaces=False),
        cgroup=CgroupConfig(enabled=False),
        binary="",  # 不上真实引擎；仅测上传路由
        enabled_languages=["python3"],
    )
    # Orchestrator 启动需要 binary —— 用假路径会失败。跳过若无 binary。
    binary = Path(__file__).resolve().parents[1] / "build" / "sparksandbox"
    if not binary.is_file():
        pytest.skip("binary required to boot app for upload route tests")
    cfg.binary = str(binary)

    app = create_app(cfg)
    with TestClient(app) as c:
        yield c


def test_upload_file_too_large(client: TestClient):
    resp = client.post("/v1/files", files={"file": ("x.bin", b"a" * 2000)})
    assert resp.status_code == 413
    assert "exceeds" in resp.json()["detail"]


def test_upload_file_ok(client: TestClient):
    resp = client.post("/v1/files", files={"file": ("ok.txt", b"hello")})
    assert resp.status_code == 200
    assert resp.json()["file_id"]


def test_upload_batch_too_many(client: TestClient):
    files = [("files", (f"{i}.txt", b"a")) for i in range(5)]
    resp = client.post("/v1/files/batch", files=files)
    assert resp.status_code == 400
    assert "too many" in resp.json()["detail"]
