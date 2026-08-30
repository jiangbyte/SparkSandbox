"""测例包（zip/tar）解包：安全提取并生成测例索引。

Copyright (c) 2026 SparkSandbox
Author: Charlie
"""

from __future__ import annotations

import io
import tarfile
import zipfile
from pathlib import Path
from typing import Any

from spark_sandbox.engine.file_store import FileStore
from spark_sandbox.engine.sanitize import sanitize_filename, sanitize_relative_path


def _safe_members_zip(zf: zipfile.ZipFile) -> list[zipfile.ZipInfo]:
    out = []
    for info in zf.infolist():
        if info.is_dir():
            continue
        name = info.filename.replace("\\", "/")
        if name.startswith("/") or ".." in PureParts(name):
            continue
        try:
            sanitize_relative_path(name)
        except ValueError:
            continue
        out.append(info)
    return out


def PureParts(name: str) -> set[str]:
    return set(Path(name).parts)


def extract_case_bundle(
    content: bytes,
    *,
    file_store: FileStore,
    filename: str = "bundle.zip",
) -> dict[str, Any]:
    """解包测例包，将每个输入文件入库，返回 cases 索引。

    约定目录：
    - ``in/1.in`` + 可选 ``out/1.out`` / ``ans/1.ans``
    - 或扁平 ``1.in`` / ``1.out``
    """
    name = sanitize_filename(filename)
    lower = name.lower()
    stored: dict[str, bytes] = {}

    if lower.endswith(".zip") or content[:2] == b"PK":
        with zipfile.ZipFile(io.BytesIO(content)) as zf:
            for info in _safe_members_zip(zf):
                rel = sanitize_relative_path(info.filename.replace("\\", "/"))
                stored[rel] = zf.read(info)
    elif lower.endswith((".tar", ".tar.gz", ".tgz", ".tar.bz2")):
        mode = "r:*"
        with tarfile.open(fileobj=io.BytesIO(content), mode=mode) as tf:
            for member in tf.getmembers():
                if not member.isfile():
                    continue
                rel_raw = member.name.replace("\\", "/")
                if rel_raw.startswith("/") or ".." in Path(rel_raw).parts:
                    continue
                try:
                    rel = sanitize_relative_path(rel_raw)
                except ValueError:
                    continue
                f = tf.extractfile(member)
                if f is None:
                    continue
                stored[rel] = f.read()
    else:
        raise ValueError("unsupported bundle format; use zip or tar")

    # 建立 case 列表
    inputs: dict[str, str] = {}
    answers: dict[str, str] = {}
    for rel, data in stored.items():
        base = Path(rel).name
        parent = str(Path(rel).parent).replace("\\", "/")
        stem = Path(base).stem
        suf = Path(base).suffix.lower()
        if parent in {"in", "input", "inputs"} or (parent == "." and suf == ".in"):
            key = stem
            inputs[key] = file_store.put(data, name=sanitize_filename(base))
        elif parent in {"out", "ans", "answer", "outputs", "answers"} or (
            parent == "." and suf in {".out", ".ans", ".a"}
        ):
            key = stem
            answers[key] = file_store.put(data, name=sanitize_filename(base))
        elif suf == ".in":
            inputs[stem] = file_store.put(data, name=sanitize_filename(base))
        elif suf in {".out", ".ans", ".a"}:
            answers[stem] = file_store.put(data, name=sanitize_filename(base))

    keys = sorted(inputs.keys(), key=lambda k: (len(k), k))
    cases = []
    for i, key in enumerate(keys, start=1):
        item: dict[str, Any] = {
            "case_id": key,
            "index": i,
            "stdin_file_id": inputs[key],
        }
        if key in answers:
            item["answer_file_id"] = answers[key]
        cases.append(item)

    return {
        "bundle_name": name,
        "file_count": len(stored),
        "cases": cases,
    }
