from __future__ import annotations

"""Integration smoke for HTTP API — requires Linux + sparksandbox binary.

Run::

    SPARK_SANDBOX_BINARY=./build/sparksandbox \\
    SPARK_SANDBOX_CONFIG=configs/dev.yaml \\
    python tests/test_http_integration.py
"""

import os
import sys
import tempfile
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT))


def main() -> int:
    binary = os.environ.get("SPARK_SANDBOX_BINARY") or str(ROOT / "build" / "sparksandbox")
    if not Path(binary).exists():
        print(f"skip: binary not found at {binary}")
        return 0

    os.environ["SPARK_SANDBOX_BINARY"] = binary
    os.environ.setdefault("SPARK_SANDBOX_CONFIG", str(ROOT / "configs" / "dev.yaml"))
    os.environ["SPARK_SANDBOX_DISABLE_ISOLATION"] = "1"

    from fastapi.testclient import TestClient

    from spark_sandbox.config import load_config
    from spark_sandbox.server import create_app

    with tempfile.TemporaryDirectory() as tmp:
        cfg = load_config(ROOT / "configs" / "dev.yaml")
        cfg.binary = binary
        cfg.workspace_root = tmp
        cfg.file_store_root = str(Path(tmp) / "files")
        cfg.worker_pool_size = 1
        cfg.max_concurrency = 2
        cfg.isolation.enable_namespaces = False
        cfg.cgroup.enabled = False

        app = create_app(cfg)
        with TestClient(app) as client:
            h = client.get("/v1/health")
            assert h.status_code == 200, h.text

            langs = client.get("/v1/languages")
            assert langs.status_code == 200
            body = langs.json()
            assert "python3" in body["keys"]

            run = client.post(
                "/v1/run",
                json={"language": "python3", "code": "print(input())", "stdin": "hi"},
            )
            assert run.status_code == 200, run.text
            rbody = run.json()
            assert rbody["status"] == "succeeded", rbody
            assert "hi" in rbody["stdout"]

            # 多测例只执行并返回 stdout，业务层自行比对
            cases = client.post(
                "/v1/run_cases",
                json={
                    "language": "python3",
                    "source": "print(sum(map(int, input().split())))",
                    "cases": [
                        {"stdin": "1 2"},
                        {"stdin": "10 20"},
                    ],
                },
            )
            assert cases.status_code == 200, cases.text
            cbody = cases.json()
            assert cbody["status"] == "succeeded", cbody
            assert cbody["cases"][0]["stdout"].strip() == "3"
            assert cbody["cases"][1]["stdout"].strip() == "30"

            exe = client.post(
                "/v1/exec",
                json={
                    "cmds": [
                        {
                            "args": ["/usr/bin/python3", "-c", "print(42)"],
                            "copy_out": [],
                        }
                    ]
                },
            )
            assert exe.status_code == 200, exe.text
            assert exe.json()["status"] == "succeeded"

            up = client.post("/v1/files", files={"file": ("a.txt", b"payload")})
            assert up.status_code == 200, up.text
            fid = up.json()["file_id"]
            down = client.get(f"/v1/files/{fid}")
            assert down.content == b"payload"
            assert client.post("/v1/files/delete", json={"file_id": fid}).status_code == 200

    print("http integration ok")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
