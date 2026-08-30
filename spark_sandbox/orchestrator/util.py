"""编排层通用小工具与 EngineResult。

Copyright (c) 2026 SparkSandbox
Author: Charlie
"""

from __future__ import annotations

import base64
from dataclasses import dataclass
from pathlib import Path
from typing import Any

from spark_sandbox.types import ProcessResult, Stage, Status


def subst_argv(argv: list[str], mapping: dict[str, str]) -> list[str]:
    """替换 argv 中的 {workspace}/{source}/{exe} 等占位符。"""
    out: list[str] = []
    for item in argv:
        cur = item
        for key, value in mapping.items():
            cur = cur.replace("{" + key + "}", value)
        out.append(cur)
    return out


def truncate(text: str, limit: int) -> str:
    """按字节上限截断文本，超限时追加截断标记。"""
    if limit <= 0 or len(text.encode("utf-8", errors="replace")) <= limit:
        return text
    raw = text.encode("utf-8", errors="replace")[:limit]
    return raw.decode("utf-8", errors="replace") + "\n...[truncated]"


def ensure_workspace_accessible(path: Path) -> None:
    """将工作区目录改为 0755。

    ``tempfile.TemporaryDirectory`` 默认 0700；引擎在 chdir 后 setuid 到 nobody，
    若用绝对路径打开源码，会因无法穿越父目录而 Permission denied。
    """
    try:
        path.chmod(0o755)
    except OSError:
        pass


def decode_file_content(value: str | None) -> bytes:
    """将字符串内容解码为字节：优先按 base64，失败则按 UTF-8。"""
    if value is None:
        return b""
    try:
        return base64.b64decode(value, validate=True)
    except Exception:
        return value.encode("utf-8")


def read_text(path: Path, limit: int) -> str:
    """读取文件文本，可选按字节数截断。"""
    if not path.exists():
        return ""
    data = path.read_bytes()
    if limit > 0:
        data = data[:limit]
    return data.decode("utf-8", errors="replace")


@dataclass
class EngineResult:
    """引擎单次 judge 请求的解析结果。"""

    status: Status
    stage: Stage
    message: str
    compiler_output: str
    compile: ProcessResult
    run: ProcessResult
    stdout: str
    stderr: str
    raw: dict[str, Any]
