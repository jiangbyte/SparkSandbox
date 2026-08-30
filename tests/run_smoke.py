from __future__ import annotations

"""Engine smoke via Orchestrator (requires Linux + sparksandbox binary)."""

import argparse
import os
import sys
import tempfile
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT))


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--binary", default=str(ROOT / "build" / "sparksandbox"))
    args = parser.parse_args()
    binary = Path(args.binary)
    if not binary.exists():
        print(f"skip: binary not found: {binary}")
        return 0

    os.environ["SPARK_SANDBOX_BINARY"] = str(binary)
    os.environ["SPARK_SANDBOX_DISABLE_ISOLATION"] = "1"

    from spark_sandbox.config import load_config
    from spark_sandbox.orchestrator import Orchestrator

    with tempfile.TemporaryDirectory(prefix="spark-smoke-") as tmp:
        cfg = load_config(ROOT / "configs" / "dev.yaml")
        cfg.binary = str(binary)
        cfg.workspace_root = tmp
        cfg.file_store_root = str(Path(tmp) / "files")
        cfg.worker_pool_size = 1
        cfg.isolation.enable_namespaces = False
        cfg.cgroup.enabled = False
        orch = Orchestrator(cfg)
        try:
            run = orch.run_sync(
                language="python3",
                code="print(input())",
                stdin="hello",
            )
            assert run["status"] == "succeeded", run
            assert "hello" in run["stdout"]

            cases = orch.run_cases_sync(
                language="python3",
                source="print(int(input())*2)",
                cases=[{"stdin": "21"}],
            )
            assert cases["status"] == "succeeded", cases
            assert cases["cases"][0]["stdout"].strip() == "42"

            keys = orch.languages.keys()
            assert "python3" in keys
            print("smoke ok", keys)
        finally:
            orch.close()
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
