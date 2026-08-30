"""文件系统小工具：优先 hardlink，失败则 copy。

Copyright (c) 2026 SparkSandbox
Author: Charlie
"""

from __future__ import annotations

import os
import shutil
from pathlib import Path
from typing import Iterable


def link_or_copy(src: Path, dst: Path, *, mode: int | None = 0o755) -> None:
    """将 ``src`` 链接到 ``dst``；跨设备或不支持时回退为 ``copy2``。"""
    src = Path(src)
    dst = Path(dst)
    dst.parent.mkdir(parents=True, exist_ok=True)
    if dst.exists() or dst.is_symlink():
        dst.unlink()
    try:
        os.link(src, dst)
    except OSError:
        shutil.copy2(src, dst)
    if mode is not None:
        try:
            dst.chmod(mode)
        except OSError:
            pass


def link_tree(
    src_dir: Path,
    dst_dir: Path,
    *,
    skip_names: Iterable[str] = (),
    mode: int | None = None,
) -> None:
    """将目录内普通文件逐个 hardlink/copy 到目标目录（不递归子目录）。"""
    skip = set(skip_names)
    dst_dir.mkdir(parents=True, exist_ok=True)
    for item in Path(src_dir).iterdir():
        if not item.is_file() or item.name in skip:
            continue
        link_or_copy(item, dst_dir / item.name, mode=mode)
