"""CompileCache 与 fsutil 单元测试。"""

from __future__ import annotations

from pathlib import Path

from spark_sandbox.engine.compile_cache import CompileCache
from spark_sandbox.engine.fsutil import link_or_copy


def test_compile_cache_hit_miss(tmp_path: Path):
    cache = CompileCache(tmp_path / "ccache", max_bytes=10 * 1024 * 1024, ttl_seconds=3600)
    key = CompileCache.fingerprint(
        language="cpp17",
        source="int main(){return 0;}",
        compile_argv=["g++", "-o", "{exe}", "{source}"],
        compile_env=[],
        compile_limits={"cpu_time_ms": 10000},
        exe_filename="main",
    )
    assert cache.materialize(key, tmp_path / "out1") is None

    art = tmp_path / "built"
    art.mkdir()
    exe = art / "main"
    exe.write_bytes(b"\x7fELF-fake")
    cache.store(key, exe)

    dest = tmp_path / "out2"
    prepared = cache.materialize(key, dest)
    assert prepared is not None
    assert prepared.is_file()
    assert prepared.read_bytes() == b"\x7fELF-fake"
    stats = cache.stats()
    assert stats["hits"] == 1
    assert stats["misses"] == 1


def test_compile_cache_dir_artifact(tmp_path: Path):
    cache = CompileCache(tmp_path / "ccache")
    key = "abc123"
    prep = tmp_path / "prep"
    prep.mkdir()
    (prep / "Main.class").write_bytes(b"class")
    (prep / "stdin.txt").write_text("")
    cache.store(key, prep)
    out = tmp_path / "out"
    prepared = cache.materialize(key, out)
    assert prepared == out
    assert (out / "Main.class").read_bytes() == b"class"
    assert not (out / "stdin.txt").exists()


def test_link_or_copy(tmp_path: Path):
    src = tmp_path / "a.bin"
    src.write_bytes(b"data")
    dst = tmp_path / "b.bin"
    link_or_copy(src, dst, mode=0o755)
    assert dst.read_bytes() == b"data"
