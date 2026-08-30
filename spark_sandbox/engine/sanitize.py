"""路径与文件名脱敏：避免对外泄露宿主机绝对路径。

Copyright (c) 2026 SparkSandbox
Author: Charlie
"""

from __future__ import annotations

import re
import uuid
from pathlib import Path, PurePosixPath
from typing import Any

_CONTROL_RE = re.compile(r"[\x00-\x1f\x7f]")
_UNSAFE_NAME_RE = re.compile(r'[<>:"|?*\\]')


def sanitize_filename(name: str | None, *, fallback: str = "file") -> str:
    """净化上传/展示用文件名：去掉路径成分与控制字符。"""
    raw = (name or "").strip() or fallback
    base = raw.replace("\\", "/").split("/")[-1].strip()
    if not base or base in {".", ".."}:
        base = fallback
    base = _CONTROL_RE.sub("", base)
    base = _UNSAFE_NAME_RE.sub("_", base)
    if not base or base in {".", ".."}:
        ext = Path(raw).suffix
        base = f"{uuid.uuid4().hex}{ext}" if ext else uuid.uuid4().hex
    if len(base) > 200:
        p = Path(base)
        stem = p.stem[:180]
        base = f"{stem}{p.suffix}" if p.suffix else stem
    return base


def sanitize_relative_path(path: str, *, max_parts: int = 32) -> str:
    """校验并规范化工作区内相对路径；拒绝绝对路径与穿越。"""
    raw = (path or "").replace("\\", "/").strip()
    if not raw:
        raise ValueError("empty relative path")
    if raw.startswith("/") or re.match(r"^[A-Za-z]:/", raw):
        raise ValueError(f"absolute path not allowed: {path}")
    parts: list[str] = []
    for part in PurePosixPath(raw).parts:
        if part in {"", "."}:
            continue
        if part == "..":
            raise ValueError(f"path escape not allowed: {path}")
        if _CONTROL_RE.search(part):
            raise ValueError(f"invalid path component: {path}")
        parts.append(part)
    if not parts:
        raise ValueError(f"invalid relative path: {path}")
    if len(parts) > max_parts:
        raise ValueError(f"path too deep: {path}")
    return "/".join(parts)


class PathRedactor:
    """将已知敏感路径前缀替换为占位符。"""

    def __init__(self, prefixes: dict[str, str] | None = None) -> None:
        self._rules: list[tuple[str, str]] = []
        if prefixes:
            for real, token in prefixes.items():
                self.add(real, token)

    def add(self, path: str | Path, token: str) -> None:
        """注册一条前缀替换规则（最长匹配优先）。"""
        text = str(Path(path).resolve()) if Path(path).exists() else str(path)
        text = text.replace("\\", "/").rstrip("/")
        if not text:
            return
        self._rules.append((text, token))
        # 同时注册未 resolve 的形式
        alt = str(path).replace("\\", "/").rstrip("/")
        if alt and alt != text:
            self._rules.append((alt, token))
        self._rules.sort(key=lambda x: len(x[0]), reverse=True)

    def redact(self, text: str | None) -> str:
        """对文本中出现的敏感路径做替换。"""
        if not text:
            return ""
        out = text.replace("\\", "/")
        for real, token in self._rules:
            if real and real in out:
                out = out.replace(real, token)
        out = re.sub(
            r"(?<![A-Za-z0-9_])(/tmp|/var/tmp|/home|/Users|/root|/opt|/usr/local)(/[^\s\"']+)",
            lambda m: f"<path>/{Path(m.group(0)).name}",
            out,
        )
        return out

    def redact_obj(self, value: Any) -> Any:
        """递归脱敏 dict/list/str。"""
        if isinstance(value, str):
            return self.redact(value)
        if isinstance(value, dict):
            return {k: self.redact_obj(v) for k, v in value.items()}
        if isinstance(value, list):
            return [self.redact_obj(v) for v in value]
        return value
