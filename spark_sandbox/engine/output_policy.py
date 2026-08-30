"""输出回传策略：inline / file_id / summary，以及大输出自动转存。

Copyright (c) 2026 SparkSandbox
Author: Charlie
"""

from __future__ import annotations

from pathlib import Path
from typing import Any, Literal

from spark_sandbox.engine.file_store import FileStore
from spark_sandbox.engine.sanitize import PathRedactor

ResultPolicy = Literal["inline", "file_id", "summary", "auto"]


def apply_output_policy(
    *,
    stdout: str,
    stderr: str,
    file_store: FileStore,
    policy: ResultPolicy = "auto",
    inline_limit: int = 64 * 1024,
    preview_bytes: int = 4096,
    name_prefix: str = "out",
    redactor: PathRedactor | None = None,
) -> dict[str, Any]:
    """按策略打包 stdout/stderr。

    - inline：全文（仍受调用方截断）
    - file_id：写入文件仓，仅返回 id 与预览
    - summary：仅长度与预览
    - auto：超过 inline_limit 则按 file_id，否则 inline
    """
    redact = redactor.redact if redactor else (lambda s: s or "")
    stdout = redact(stdout)
    stderr = redact(stderr)
    stdout_b = stdout.encode("utf-8", errors="replace")
    stderr_b = stderr.encode("utf-8", errors="replace")

    effective: ResultPolicy = policy
    if policy == "auto":
        effective = (
            "file_id"
            if len(stdout_b) > inline_limit or len(stderr_b) > inline_limit
            else "inline"
        )

    def preview(data: bytes) -> str:
        chunk = data[:preview_bytes]
        text = chunk.decode("utf-8", errors="replace")
        if len(data) > preview_bytes:
            text += "\n...[truncated]"
        return text

    out: dict[str, Any] = {
        "stdout_bytes": len(stdout_b),
        "stderr_bytes": len(stderr_b),
        "result_policy": effective,
    }

    if effective == "summary":
        out.update(
            {
                "stdout": "",
                "stderr": "",
                "stdout_preview": preview(stdout_b),
                "stderr_preview": preview(stderr_b),
                "stdout_truncated": len(stdout_b) > preview_bytes,
                "stderr_truncated": len(stderr_b) > preview_bytes,
            }
        )
        return out

    if effective == "file_id":
        stdout_id = file_store.put(stdout_b, name=f"{name_prefix}.stdout.txt")
        stderr_id = file_store.put(stderr_b, name=f"{name_prefix}.stderr.txt")
        out.update(
            {
                "stdout": "",
                "stderr": "",
                "stdout_file_id": stdout_id,
                "stderr_file_id": stderr_id,
                "stdout_preview": preview(stdout_b),
                "stderr_preview": preview(stderr_b),
                "stdout_truncated": True,
                "stderr_truncated": True,
            }
        )
        return out

    # inline
    out.update(
        {
            "stdout": stdout,
            "stderr": stderr,
            "stdout_truncated": False,
            "stderr_truncated": False,
        }
    )
    return out


def materialize_case_files(
    case_dir: Path,
    files: dict[str, str] | None,
    file_store: FileStore,
) -> None:
    """将 case.files {rel_path: file_id} 写入测例工作区。"""
    if not files:
        return
    from spark_sandbox.engine.sanitize import sanitize_relative_path

    for rel, fid in files.items():
        safe = sanitize_relative_path(str(rel))
        data = file_store.read_bytes(str(fid))
        if data is None:
            raise FileNotFoundError(f"file_id not found: {fid}")
        target = case_dir / safe
        target.parent.mkdir(parents=True, exist_ok=True)
        target.write_bytes(data)
