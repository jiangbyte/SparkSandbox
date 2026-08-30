"""全面能力测试：模拟真实 HTTP 调用（本地 TestClient 或远程服务）。

环境变量：
- ``SPARK_SANDBOX_BASE_URL``：若设置则打真实服务（如 Docker 容器）
- 否则在本地用 TestClient + ``SPARK_SANDBOX_BINARY`` 拉起应用

运行::

    PYTHONPATH=. .venv/bin/python -m pytest tests/test_capability_suite.py -v
    SPARK_SANDBOX_BASE_URL=http://127.0.0.1:18080 \\
      PYTHONPATH=. .venv/bin/python -m pytest tests/test_capability_suite.py -v
"""

from __future__ import annotations

import io
import json
import os
import sys
import tempfile
import time
import zipfile
from concurrent.futures import ThreadPoolExecutor, as_completed
from pathlib import Path
from typing import Any, Iterator

import pytest
from fastapi.testclient import TestClient

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT))


def _binary_path() -> Path:
    env = os.environ.get("SPARK_SANDBOX_BINARY")
    if env:
        return Path(env)
    return ROOT / "build" / "sparksandbox"


def _has_binary() -> bool:
    return _binary_path().is_file()


def _remote_base() -> str | None:
    url = (os.environ.get("SPARK_SANDBOX_BASE_URL") or "").strip()
    return url.rstrip("/") if url else None


@pytest.fixture(scope="module")
def http() -> Iterator[Any]:
    """提供可对沙箱发真实请求的 HTTP 客户端（远程 httpx 或本地 TestClient）。"""
    remote = _remote_base()
    if remote:
        import httpx

        from spark_sandbox.signing import httpx_signing_hook

        secret = (os.environ.get("SPARK_SANDBOX_SIGNING_SECRET") or "").strip()
        event_hooks = {"request": [httpx_signing_hook(secret)]} if secret else {}
        with httpx.Client(base_url=remote, timeout=180.0, event_hooks=event_hooks) as client:
            for _ in range(60):
                try:
                    r = client.get("/v1/health")
                    if r.status_code == 200:
                        break
                except httpx.HTTPError:
                    pass
                time.sleep(0.5)
            else:
                pytest.fail(f"service not healthy at {remote}")
            yield client
        return

    if not _has_binary():
        pytest.skip("sparksandbox binary not found; set SPARK_SANDBOX_BINARY or BASE_URL")

    os.environ["SPARK_SANDBOX_BINARY"] = str(_binary_path())
    os.environ.setdefault("SPARK_SANDBOX_CONFIG", str(ROOT / "configs" / "dev.yaml"))
    os.environ["SPARK_SANDBOX_DISABLE_ISOLATION"] = "1"

    from spark_sandbox.config import load_config
    from spark_sandbox.server import create_app

    tmp = tempfile.TemporaryDirectory(prefix="spark-cap-")
    cfg = load_config(ROOT / "configs" / "dev.yaml")
    cfg.binary = str(_binary_path())
    cfg.workspace_root = tmp.name
    cfg.file_store_root = str(Path(tmp.name) / "files")
    cfg.compile_cache_root = str(Path(tmp.name) / "ccache")
    cfg.worker_pool_size = 2
    cfg.max_concurrency = 4
    cfg.case_parallelism = 2
    cfg.batch_parallelism = 2
    cfg.upload_max_file_bytes = 256 * 1024
    cfg.upload_max_batch_files = 4
    cfg.upload_max_bundle_bytes = 512 * 1024
    cfg.upload_max_multipart_files = 4
    cfg.upload_max_multipart_total_bytes = 512 * 1024
    cfg.isolation.enable_namespaces = False
    cfg.cgroup.enabled = False
    # 扩展可测语言（缺客户端时用 skip）
    for lang in ("sql_sqlite", "rust"):
        if lang not in cfg.enabled_languages:
            cfg.enabled_languages = list(cfg.enabled_languages) + [lang]

    app = create_app(cfg)
    with TestClient(app) as client:
        yield client
    tmp.cleanup()


def _assert_ok(resp: Any) -> dict[str, Any]:
    assert resp.status_code == 200, f"{resp.status_code} {resp.text}"
    return resp.json()


# ---- 基础面 ----


def test_health_version_languages_metrics(http: Any):
    h = _assert_ok(http.get("/v1/health"))
    assert h["status"] == "ok"
    assert "pool" in h
    assert "compile_cache" in h
    v = _assert_ok(http.get("/v1/version"))
    assert v["name"] == "SparkSandbox"
    langs = _assert_ok(http.get("/v1/languages"))
    assert "python3" in langs["keys"]
    m = http.get("/v1/metrics")
    assert m.status_code == 200
    assert b"spark_sandbox_up" in m.content


def test_root(http: Any):
    r = _assert_ok(http.get("/"))
    assert "docs" in r


# ---- 执行能力 ----


def test_run_python_echo(http: Any):
    body = _assert_ok(
        http.post(
            "/v1/run",
            json={"language": "python3", "code": "print(input())", "stdin": "hello-suite"},
        )
    )
    assert body["status"] == "succeeded"
    assert "hello-suite" in (body.get("stdout") or "")
    assert "feedback" in body


def test_run_result_policies(http: Any):
    for policy in ("inline", "summary", "auto"):
        body = _assert_ok(
            http.post(
                "/v1/run",
                json={
                    "language": "python3",
                    "code": "print('x'*100)",
                    "result_policy": policy,
                },
            )
        )
        assert body["status"] == "succeeded", policy


def test_run_cases_many(http: Any):
    n = 40
    cases = [{"stdin": str(i), "case_id": f"c{i}"} for i in range(n)]
    body = _assert_ok(
        http.post(
            "/v1/run_cases",
            json={
                "language": "python3",
                "source": "print(int(input())*2)",
                "cases": cases,
                "case_parallelism": 2,
            },
        )
    )
    assert body["status"] == "succeeded", body
    assert len(body["cases"]) == n
    for i, c in enumerate(body["cases"]):
        assert c["status"] == "succeeded", c
        assert str(i * 2) in (c.get("stdout") or "")


def test_run_cases_batch(http: Any):
    subs = [
        {
            "language": "python3",
            "source": "print(1)",
            "cases": [{"stdin": ""}],
        },
        {
            "language": "python3",
            "source": "print(2)",
            "cases": [{"stdin": ""}],
        },
        {
            "language": "python3",
            "source": "print(3)",
            "cases": [{"stdin": ""}],
        },
    ]
    body = _assert_ok(http.post("/v1/run_cases/batch", json={"submissions": subs}))
    assert len(body["results"]) == 3
    for r in body["results"]:
        assert r["status"] == "succeeded", r


def test_run_pipeline_checker(http: Any):
    body = _assert_ok(
        http.post(
            "/v1/run_pipeline",
            json={
                "mode": "checker",
                "language": "python3",
                "source": "print('out')",
                "cases": [{"stdin": ""}],
                "checker": {
                    "language": "python3",
                    "argv": ["/usr/bin/python3", "-c", "raise SystemExit(0)"],
                },
            },
        )
    )
    assert body.get("mode") == "checker"
    assert len(body.get("cases") or []) >= 1


def test_exec_python(http: Any):
    body = _assert_ok(
        http.post(
            "/v1/exec",
            json={
                "cmds": [
                    {
                        "args": ["/usr/bin/python3", "-c", "print(99)"],
                        "copy_out": [],
                    }
                ]
            },
        )
    )
    assert body["status"] == "succeeded"


def test_run_stream_sse(http: Any):
    with http.stream(
        "POST",
        "/v1/run/stream",
        json={"language": "python3", "code": "print('sse-ok')"},
    ) as resp:
        assert resp.status_code == 200
        text = "".join(resp.iter_text())
    assert "event:" in text
    assert "done" in text or "sse-ok" in text


def test_concurrent_runs(http: Any):
    def one(i: int) -> dict[str, Any]:
        r = http.post(
            "/v1/run",
            json={"language": "python3", "code": f"print({i})"},
        )
        assert r.status_code == 200, r.text
        return r.json()

    with ThreadPoolExecutor(max_workers=6) as pool:
        futs = [pool.submit(one, i) for i in range(20)]
        results = [f.result() for f in as_completed(futs)]
    assert all(r["status"] == "succeeded" for r in results)


# ---- 文件与上传限制 ----


def test_files_lifecycle(http: Any):
    up = _assert_ok(http.post("/v1/files", files={"file": ("note.txt", b"payload-suite")}))
    fid = up["file_id"]
    listed = _assert_ok(http.get("/v1/files"))
    assert fid in listed["ids"]
    down = http.get(f"/v1/files/{fid}")
    assert down.status_code == 200
    assert down.content == b"payload-suite"
    deleted = _assert_ok(http.post("/v1/files/delete", json={"file_id": fid}))
    assert deleted["deleted"] is True
    assert http.get(f"/v1/files/{fid}").status_code == 404


def test_upload_rejects_oversize(http: Any):
    # 本地 fixture 限制 256KiB；远程用 default 16MiB —— 构造略大于本地限制的体，
    # 若远程限制更大则跳过断言 413，只保证小文件成功。
    big = b"x" * (300 * 1024)
    resp = http.post("/v1/files", files={"file": ("big.bin", big)})
    if _remote_base() is None:
        assert resp.status_code == 413, resp.text
    else:
        # 远程默认 16MiB，300KiB 应成功
        assert resp.status_code == 200, resp.text
        http.post("/v1/files/delete", json={"file_id": resp.json()["file_id"]})


def test_upload_batch_count_limit(http: Any):
    if _remote_base() is not None:
        pytest.skip("batch count limit differs on remote default config")
    files = [("files", (f"f{i}.txt", b"a")) for i in range(8)]
    resp = http.post("/v1/files/batch", files=files)
    assert resp.status_code == 400, resp.text


def test_upload_bundle_and_run_cases(http: Any):
    buf = io.BytesIO()
    with zipfile.ZipFile(buf, "w") as zf:
        zf.writestr("1.in", "7\n")
        zf.writestr("1.out", "14\n")
        zf.writestr("2.in", "9\n")
        zf.writestr("2.out", "18\n")
    up = http.post("/v1/files/bundle", files={"file": ("cases.zip", buf.getvalue())})
    assert up.status_code == 200, up.text
    parsed = up.json()
    assert parsed["file_count"] >= 2
    assert len(parsed["cases"]) == 2
    body = _assert_ok(
        http.post(
            "/v1/run_cases",
            json={
                "language": "python3",
                "source": "print(int(input())*2)",
                "cases": [
                    {"stdin_file_id": c["stdin_file_id"], "case_id": c["case_id"]}
                    for c in parsed["cases"]
                ],
            },
        )
    )
    assert body["status"] == "succeeded", body
    outs = [(c.get("stdout") or "").strip() for c in body["cases"]]
    assert "14" in outs and "18" in outs


def test_run_with_uploaded_stdin_file(http: Any):
    up = _assert_ok(http.post("/v1/files", files={"file": ("in.txt", b"123")}))
    fid = up["file_id"]
    body = _assert_ok(
        http.post(
            "/v1/run_cases",
            json={
                "language": "python3",
                "source": "print(input())",
                "cases": [{"stdin_file_id": fid}],
            },
        )
    )
    assert body["status"] == "succeeded"
    assert "123" in (body["cases"][0].get("stdout") or "")


def test_multipart_run(http: Any):
    payload = json.dumps({"language": "python3", "code": "print(open('data.txt').read())"})
    resp = http.post(
        "/v1/run",
        files={
            "payload": (None, payload, "application/json"),
            "data.txt": ("data.txt", b"from-multipart"),
        },
    )
    assert resp.status_code == 200, resp.text
    body = resp.json()
    assert body["status"] == "succeeded"
    assert "from-multipart" in (body.get("stdout") or "")


# ---- 可选编译语言 ----


def test_run_cpp_if_available(http: Any):
    code = r"""#include <iostream>
int main(){int x; if(std::cin>>x) std::cout<<x*2; return 0;}
"""
    r1 = http.post("/v1/run", json={"language": "cpp17", "code": code, "stdin": "21"})
    if r1.status_code != 200 or r1.json().get("status") == "compile_failed":
        pytest.skip(f"cpp17 unavailable or compile failed: {r1.text[:200]}")
    assert r1.json()["status"] == "succeeded"
    assert "42" in (r1.json().get("stdout") or "")
    # 第二次应走 compile cache（message 可能为 cache hit）
    r2 = http.post("/v1/run", json={"language": "cpp17", "code": code, "stdin": "21"})
    assert r2.status_code == 200
    assert r2.json()["status"] == "succeeded"


def test_run_c11_if_available(http: Any):
    code = r"""#include <stdio.h>
int main(void){int x; if(scanf("%d",&x)==1) printf("%d",x*2); return 0;}
"""
    r = http.post("/v1/run", json={"language": "c11", "code": code, "stdin": "7"})
    if r.status_code != 200 or r.json().get("status") == "compile_failed":
        pytest.skip(f"c11 unavailable: {r.text[:200]}")
    assert r.json()["status"] == "succeeded"
    assert "14" in (r.json().get("stdout") or "")


def test_run_java_if_available(http: Any):
    code = """
import java.util.Scanner;
public class Main {
  public static void main(String[] args) {
    Scanner sc = new Scanner(System.in);
    System.out.print(sc.nextInt() * 2);
  }
}
"""
    r = http.post("/v1/run", json={"language": "java17", "code": code, "stdin": "11"})
    if r.status_code != 200 or r.json().get("status") in {"compile_failed", "internal_error"}:
        pytest.skip(f"java17 unavailable: {r.text[:240]}")
    assert r.json()["status"] == "succeeded"
    assert "22" in (r.json().get("stdout") or "")


def test_run_go_if_available(http: Any):
    code = """package main
import "fmt"
func main(){var x int; fmt.Scan(&x); fmt.Print(x*2)}
"""
    r = http.post("/v1/run", json={"language": "go", "code": code, "stdin": "9"})
    if r.status_code != 200 or r.json().get("status") == "compile_failed":
        pytest.skip(f"go unavailable: {r.text[:200]}")
    assert r.json()["status"] == "succeeded"
    assert "18" in (r.json().get("stdout") or "")


def test_run_nodejs_if_available(http: Any):
    code = (
        "let s='';process.stdin.on('data',d=>s+=d);"
        "process.stdin.on('end',()=>console.log(parseInt(s.trim(),10)*2));"
    )
    r = http.post("/v1/run", json={"language": "nodejs", "code": code, "stdin": "15"})
    if r.status_code != 200:
        pytest.skip(f"nodejs request failed: {r.text[:200]}")
    body = r.json()
    if body.get("status") != "succeeded":
        pytest.skip(f"nodejs unavailable: {body}")
    assert "30" in (body.get("stdout") or "")


def test_run_rust_if_available(http: Any):
    langs = _assert_ok(http.get("/v1/languages"))
    if "rust" not in langs.get("keys", []):
        pytest.skip("rust not enabled")
    code = (
        "use std::io::{self,BufRead};\nfn main(){let mut s=String::new();"
        "io::stdin().lock().read_line(&mut s).unwrap();"
        "let x:i32=s.trim().parse().unwrap();print!(\"{}\",x*2);}\n"
    )
    r = http.post("/v1/run", json={"language": "rust", "code": code, "stdin": "9"})
    if r.status_code != 200:
        pytest.skip(f"rust request failed: {r.text[:200]}")
    body = r.json()
    if body.get("status") != "succeeded":
        pytest.skip(f"rust unavailable: {body}")
    assert "18" in (body.get("stdout") or "")


def test_run_sql_sqlite_if_available(http: Any):
    langs = _assert_ok(http.get("/v1/languages"))
    if "sql_sqlite" not in langs.get("keys", []):
        pytest.skip("sql_sqlite not enabled")
    sql = "CREATE TABLE t(x INT);\nINSERT INTO t VALUES(1),(2);\nSELECT SUM(x) FROM t;\n"
    r = http.post("/v1/run", json={"language": "sql_sqlite", "code": sql})
    if r.status_code != 200:
        pytest.skip(f"sql_sqlite request failed: {r.text[:200]}")
    body = r.json()
    if body.get("status") != "succeeded":
        pytest.skip(f"sqlite3 CLI unavailable or failed: {body}")
    assert "3" in (body.get("stdout") or "")


def test_run_compile_failed(http: Any):
    r = http.post(
        "/v1/run",
        json={"language": "cpp17", "code": "int main(){ this is not valid C++; }"},
    )
    if r.status_code != 200:
        pytest.skip(f"cpp17 not usable for negative test: {r.text[:160]}")
    body = r.json()
    assert body["status"] == "compile_failed", body


def test_run_unsupported_language(http: Any):
    r = http.post("/v1/run", json={"language": "no_such_lang", "code": "x"})
    assert r.status_code == 400


def test_languages_catalog_from_yaml(http: Any):
    langs = _assert_ok(http.get("/v1/languages"))
    keys = set(langs["keys"])
    for need in ("c11", "cpp17", "python3", "java17", "go", "nodejs"):
        assert need in keys, need
    # rust / sql_* 默认可不启用；本地 fixture 会启用 sql_sqlite
    meta = {row["id"]: row for row in langs.get("languages") or []}
    assert meta["python3"]["source_filename"] == "main.py"
