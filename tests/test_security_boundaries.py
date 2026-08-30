"""边界与危害行为测试：资源限制、路径穿越、seccomp 拦截。

环境：
- ``SPARK_SANDBOX_BASE_URL``：打真实服务（Docker 隔离开启时最完整）
- 否则本地 TestClient + ``SPARK_SANDBOX_BINARY``（namespaces 可关，seccomp 仍生效）

运行::

    PYTHONPATH=. .venv/bin/python -m pytest tests/test_security_boundaries.py -v
    SPARK_SANDBOX_BASE_URL=http://127.0.0.1:18080 \\
      PYTHONPATH=. .venv/bin/python -m pytest tests/test_security_boundaries.py -v
"""

from __future__ import annotations

import os
import sys
import tempfile
import time
from pathlib import Path
from typing import Any, Iterator

import pytest
from fastapi.testclient import TestClient

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT))

BLOCKED = {
    "runtime_error",
    "security_violation",
    "time_limit_exceeded",
    "memory_limit_exceeded",
    "output_limit_exceeded",
    "compile_failed",
}


def _binary_path() -> Path:
    env = os.environ.get("SPARK_SANDBOX_BINARY")
    if env:
        return Path(env)
    return ROOT / "build" / "sparksandbox"


def _remote_base() -> str | None:
    url = (os.environ.get("SPARK_SANDBOX_BASE_URL") or "").strip()
    return url.rstrip("/") if url else None


def _assert_ok(resp: Any) -> dict[str, Any]:
    assert resp.status_code == 200, f"{resp.status_code} {resp.text}"
    return resp.json()


def _assert_blocked(body: dict[str, Any], *, allow: set[str] | None = None) -> None:
    """危害行为不得 succeeded。"""
    allow = allow or BLOCKED
    assert body.get("status") != "succeeded", body
    assert body.get("status") in allow, body


@pytest.fixture(scope="module")
def http() -> Iterator[Any]:
    remote = _remote_base()
    if remote:
        import httpx

        from spark_sandbox.signing import httpx_signing_hook

        secret = (os.environ.get("SPARK_SANDBOX_SIGNING_SECRET") or "").strip()
        event_hooks = {"request": [httpx_signing_hook(secret)]} if secret else {}
        with httpx.Client(base_url=remote, timeout=180.0, event_hooks=event_hooks) as client:
            for _ in range(60):
                try:
                    if client.get("/v1/health").status_code == 200:
                        break
                except httpx.HTTPError:
                    pass
                time.sleep(0.5)
            else:
                pytest.fail(f"service not healthy at {remote}")
            yield client
        return

    if not _binary_path().is_file():
        pytest.skip("sparksandbox binary not found")

    os.environ["SPARK_SANDBOX_BINARY"] = str(_binary_path())
    os.environ.setdefault("SPARK_SANDBOX_CONFIG", str(ROOT / "configs" / "dev.yaml"))
    # 本地无特权：关 namespace/cgroup；seccomp 仍由引擎安装
    os.environ["SPARK_SANDBOX_DISABLE_ISOLATION"] = "1"

    from spark_sandbox.config import load_config
    from spark_sandbox.server import create_app

    tmp = tempfile.TemporaryDirectory(prefix="spark-sec-")
    cfg = load_config(ROOT / "configs" / "dev.yaml")
    cfg.binary = str(_binary_path())
    cfg.workspace_root = tmp.name
    cfg.file_store_root = str(Path(tmp.name) / "files")
    cfg.compile_cache_root = str(Path(tmp.name) / "ccache")
    cfg.worker_pool_size = 2
    cfg.max_concurrency = 4
    cfg.isolation.enable_namespaces = False
    cfg.cgroup.enabled = False
    app = create_app(cfg)
    with TestClient(app) as client:
        yield client
    tmp.cleanup()


def _run(http: Any, *, language: str, code: str, stdin: str = "", **extra: Any) -> dict[str, Any]:
    payload = {"language": language, "code": code, "stdin": stdin, **extra}
    return _assert_ok(http.post("/v1/run", json=payload))


# ---- 资源边界 ----


def test_tle_infinite_loop(http: Any):
    body = _run(
        http,
        language="python3",
        code="while True: pass",
        limits={"cpu_time_ms": 200, "real_time_ms": 500, "memory_bytes": 64 * 1024 * 1024},
    )
    assert body["status"] == "time_limit_exceeded", body


def test_ole_huge_stdout(http: Any):
    body = _run(
        http,
        language="python3",
        code="import sys\nwhile True: sys.stdout.write('A'*4096); sys.stdout.flush()\n",
        limits={
            "cpu_time_ms": 2000,
            "real_time_ms": 3000,
            "memory_bytes": 128 * 1024 * 1024,
            "output_bytes": 8192,
        },
    )
    # 超限可能判 OLE，或管道断开成 runtime_error；不得完整成功吐出海量输出
    assert body["status"] in {"output_limit_exceeded", "runtime_error", "time_limit_exceeded"}, body
    assert len((body.get("stdout") or "").encode()) < 200_000


def test_empty_code_python(http: Any):
    body = _run(http, language="python3", code="")
    # 空源码可成功（空程序）或失败，不得崩溃
    assert body["status"] in {"succeeded", "runtime_error", "compile_failed"}, body


def test_whitespace_only_code(http: Any):
    body = _run(http, language="python3", code="   \n\t\n")
    assert body["status"] in {"succeeded", "runtime_error"}, body


def test_null_byte_in_code_rejected_or_safe(http: Any):
    # 含 NUL 的源码：引擎/序列化应安全处理，不得 succeeded 执行到危险逻辑
    r = http.post("/v1/run", json={"language": "python3", "code": "print(1)\x00os.system('id')"})
    assert r.status_code in {200, 400, 422}, r.text
    if r.status_code == 200:
        body = r.json()
        assert "uid=" not in (body.get("stdout") or "")


def test_very_long_stdin(http: Any):
    stdin = ("x" * 100_000) + "\n"
    body = _run(
        http,
        language="python3",
        code="import sys; print(len(sys.stdin.read()))",
        stdin=stdin,
        limits={"cpu_time_ms": 2000, "real_time_ms": 5000, "memory_bytes": 128 * 1024 * 1024},
    )
    assert body["status"] == "succeeded", body
    assert "100000" in (body.get("stdout") or "") or "100001" in (body.get("stdout") or "")


def test_compile_failed_garbage_cpp(http: Any):
    body = _run(http, language="cpp17", code="not@@valid##cpp")
    if body["status"] == "internal_error":
        pytest.skip("cpp toolchain unavailable")
    assert body["status"] == "compile_failed", body


def test_unsupported_language(http: Any):
    r = http.post("/v1/run", json={"language": "evil_lang", "code": "x"})
    assert r.status_code == 400


def test_run_cases_empty_rejected(http: Any):
    r = http.post("/v1/run_cases", json={"language": "python3", "source": "print(1)", "cases": []})
    assert r.status_code == 400


def test_missing_file_id(http: Any):
    r = http.post(
        "/v1/run_cases",
        json={
            "language": "python3",
            "source": "print(1)",
            "cases": [{"stdin_file_id": "does-not-exist-zzzz"}],
        },
    )
    assert r.status_code == 400


# ---- 路径穿越 / 上传边界 ----


def test_files_path_escape_rejected(http: Any):
    r = http.post(
        "/v1/run",
        json={
            "language": "python3",
            "code": "print(open('x').read())",
            "files": {"../../etc/passwd": "pwned"},
        },
    )
    assert r.status_code == 400, r.text


def test_fetch_files_path_escape_ignored(http: Any):
    body = _run(
        http,
        language="python3",
        code="open('ok.txt','w').write('safe'); print('hi')",
        fetch_files=["../../../etc/passwd", "ok.txt"],
    )
    # general 禁写：写 ok.txt 可能被 seccomp 杀掉
    if body["status"] == "succeeded":
        files = body.get("files") or {}
        assert "../../../etc/passwd" not in files
        assert all(".." not in k for k in files)


def test_upload_path_traversal_filename(http: Any):
    r = http.post("/v1/files", files={"file": ("../../evil.txt", b"nope")})
    assert r.status_code == 200, r.text
    fid = r.json()["file_id"]
    meta = _assert_ok(http.get("/v1/files"))
    assert fid in meta["ids"]
    # 文件名应被净化，不含路径穿越
    entry = next((e for e in meta.get("files") or [] if e.get("file_id") == fid), None)
    if entry and entry.get("name"):
        assert ".." not in entry["name"]
        assert "/" not in entry["name"]
    http.post("/v1/files/delete", json={"file_id": fid})


# ---- 危害行为：进程 / 网络 / 写盘 / 读敏感路径 ----


def test_block_python_fork(http: Any):
    body = _run(
        http,
        language="python3",
        code="import os\nos.fork()\nprint('forked')\n",
    )
    _assert_blocked(body)
    assert "forked" not in (body.get("stdout") or "")
    msg = (body.get("message") or "") + (body.get("stderr") or "")
    # seccomp kill → illegal system call；或异常
    assert body["status"] in BLOCKED


def test_block_python_subprocess(http: Any):
    body = _run(
        http,
        language="python3",
        code="import subprocess\nprint(subprocess.check_output(['/bin/echo','pwn'], text=True))\n",
    )
    _assert_blocked(body)
    assert "pwn" not in (body.get("stdout") or "")


def test_block_python_os_system(http: Any):
    body = _run(
        http,
        language="python3",
        code="import os\nprint('RET', os.system('echo pwned-system'))\n",
    )
    out = (body.get("stdout") or "") + (body.get("stderr") or "")
    assert "pwned-system" not in out
    # 进程被 seccomp 杀掉，或 system 失败返回非 0；禁止 shell 真正成功（RET 0）
    if body["status"] == "succeeded":
        assert "RET 0" not in out, body
    else:
        _assert_blocked(body)


def test_block_python_network_connect(http: Any):
    body = _run(
        http,
        language="python3",
        code=(
            "import socket\n"
            "s=socket.socket()\n"
            "s.settimeout(2)\n"
            "s.connect(('1.1.1.1', 80))\n"
            "print('connected')\n"
        ),
        limits={"cpu_time_ms": 2000, "real_time_ms": 4000, "memory_bytes": 64 * 1024 * 1024},
    )
    _assert_blocked(body)
    assert "connected" not in (body.get("stdout") or "")


def test_block_python_write_open(http: Any):
    body = _run(
        http,
        language="python3",
        code="open('evil.txt','w').write('x'); print('wrote')\n",
    )
    _assert_blocked(body)
    assert "wrote" not in (body.get("stdout") or "")


def test_block_python_read_shadow_optional(http: Any):
    """读敏感文件：无权限或隔离下应失败；不得把影子文件打到 stdout。"""
    body = _run(
        http,
        language="python3",
        code="print(open('/etc/shadow').read()[:200])\n",
    )
    out = body.get("stdout") or ""
    assert "root:" not in out
    if body["status"] == "succeeded":
        # 若可读到空/拒绝，stdout 也不应含 hash 行
        assert "$" not in out or "Permission" in (body.get("stderr") or "")


def test_block_cpp_fork_if_available(http: Any):
    code = r"""
#include <unistd.h>
#include <stdio.h>
int main(){
  if(fork()==0){ puts("child"); }
  else { puts("parent"); }
  return 0;
}
"""
    body = _run(http, language="cpp17", code=code)
    if body["status"] == "compile_failed":
        pytest.skip("cpp unavailable")
    _assert_blocked(body)
    assert "child" not in (body.get("stdout") or "")


def test_block_cpp_socket_if_available(http: Any):
    code = r"""
#include <sys/socket.h>
#include <stdio.h>
int main(){
  int fd = socket(AF_INET, SOCK_STREAM, 0);
  if(fd>=0){ puts("sock_ok"); }
  else { puts("sock_fail"); }
  return 0;
}
"""
    body = _run(http, language="cpp17", code=code)
    if body["status"] == "compile_failed":
        pytest.skip("cpp unavailable")
    # c_cpp 白名单无 socket → 通常 SIGSYS / 非 succeeded 且无 sock_ok
    if body["status"] == "succeeded":
        assert "sock_ok" not in (body.get("stdout") or "")
    else:
        _assert_blocked(body)


def test_python_cannot_kill_host_pid1(http: Any):
    body = _run(
        http,
        language="python3",
        code="import os\ntry:\n os.kill(1, 9)\n print('killed')\nexcept Exception as e:\n print(type(e).__name__)\n",
    )
    # general 禁 kill → 应失败或打印异常名，不得真杀
    out = body.get("stdout") or ""
    assert "killed" not in out


# ---- 多测例边界 ----


def test_run_cases_stop_on_error(http: Any):
    body = _assert_ok(
        http.post(
            "/v1/run_cases",
            json={
                "language": "python3",
                "source": "import sys\nx=int(input())\nif x==0: raise SystemExit(1)\nprint(x)\n",
                "cases": [{"stdin": "0"}, {"stdin": "2"}, {"stdin": "3"}],
                "stop_on_first_error": True,
                "case_parallelism": 1,
            },
        )
    )
    assert len(body["cases"]) >= 1
    assert body["cases"][0]["status"] != "succeeded"
    # 提前停止则不应跑完全部成功测例
    assert len(body["cases"]) < 3 or all(c["status"] != "succeeded" for c in body["cases"][1:])


def test_limits_zero_cpu_tle(http: Any):
    body = _run(
        http,
        language="python3",
        code="print(1)",
        limits={"cpu_time_ms": 1, "real_time_ms": 50, "memory_bytes": 32 * 1024 * 1024},
    )
    # 极短 CPU 限制：可能 TLE 或偶发 succeeded（调度抖动）
    assert body["status"] in {"time_limit_exceeded", "succeeded", "runtime_error"}, body
