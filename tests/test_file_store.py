from __future__ import annotations

import tempfile
from pathlib import Path

from spark_sandbox.engine.file_store import FileStore


def test_file_store_roundtrip():
    with tempfile.TemporaryDirectory() as tmp:
        store = FileStore(tmp, max_bytes=1024 * 1024, ttl_seconds=3600)
        fid = store.put(b"hello", name="hello.txt")
        assert store.read_bytes(fid) == b"hello"
        assert store.list_ids()[fid] == "hello.txt"
        assert store.delete(fid) is True
        assert store.read_bytes(fid) is None
