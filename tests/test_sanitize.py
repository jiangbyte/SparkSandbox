"""脱敏与测例包单测。

Copyright (c) 2026 SparkSandbox
Author: Charlie
"""

from __future__ import annotations

import io
import tempfile
import zipfile
from pathlib import Path

import pytest

from spark_sandbox.engine.bundle import extract_case_bundle
from spark_sandbox.engine.file_store import FileStore
from spark_sandbox.engine.output_policy import apply_output_policy
from spark_sandbox.engine.sanitize import PathRedactor, sanitize_filename, sanitize_relative_path


def test_sanitize_filename_strips_traversal():
    assert sanitize_filename("../../etc/passwd") == "passwd"
    assert sanitize_filename("a\\b\\c.txt") == "c.txt"
    assert ".." not in sanitize_filename("../x")


def test_sanitize_relative_path_rejects_escape():
    assert sanitize_relative_path("in/1.in") == "in/1.in"
    with pytest.raises(ValueError):
        sanitize_relative_path("../secret")
    with pytest.raises(ValueError):
        sanitize_relative_path("/tmp/x")


def test_path_redactor_masks_prefixes():
    redactor = PathRedactor({"/tmp/spark-sandbox": "<workspace>"})
    text = redactor.redact("failed at /tmp/spark-sandbox/case_1/main.cpp")
    assert "/tmp/spark-sandbox" not in text
    assert "<workspace>" in text


def test_file_store_sanitizes_name_and_list_meta():
    with tempfile.TemporaryDirectory() as tmp:
        store = FileStore(tmp, max_bytes=1024 * 1024, ttl_seconds=3600)
        fid = store.put(b"data", name="../../evil.bin")
        assert store.list_ids()[fid] == "evil.bin"
        meta = store.list_meta()
        assert meta[0]["file_id"] == fid
        assert "path" not in meta[0]
        assert str(tmp) not in str(meta)


def test_output_policy_file_id():
    with tempfile.TemporaryDirectory() as tmp:
        store = FileStore(tmp, max_bytes=10 * 1024 * 1024, ttl_seconds=3600)
        big = "x" * 1000
        packed = apply_output_policy(
            stdout=big,
            stderr="err",
            file_store=store,
            policy="file_id",
            inline_limit=64,
            preview_bytes=32,
            name_prefix="t",
        )
        assert packed["stdout"] == ""
        assert packed["stdout_file_id"]
        assert packed["stdout_preview"]
        assert store.read_bytes(packed["stdout_file_id"]) == big.encode()


def test_extract_case_bundle_zip():
    with tempfile.TemporaryDirectory() as tmp:
        store = FileStore(tmp, max_bytes=10 * 1024 * 1024, ttl_seconds=3600)
        buf = io.BytesIO()
        with zipfile.ZipFile(buf, "w") as zf:
            zf.writestr("in/1.in", b"1 2\n")
            zf.writestr("out/1.out", b"3\n")
            zf.writestr("../evil", b"nope")
        parsed = extract_case_bundle(buf.getvalue(), file_store=store, filename="cases.zip")
        assert parsed["file_count"] >= 2
        assert len(parsed["cases"]) == 1
        assert parsed["cases"][0]["stdin_file_id"]
        assert parsed["cases"][0]["answer_file_id"]
