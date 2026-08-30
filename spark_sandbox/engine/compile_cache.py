"""编译产物缓存：按源码与编译规格指纹复用可执行文件。

Copyright (c) 2026 SparkSandbox
Author: Charlie
"""

from __future__ import annotations

import hashlib
import json
import shutil
import threading
import time
import uuid
from dataclasses import dataclass
from pathlib import Path
from typing import Any, Iterable

from spark_sandbox.engine.fsutil import link_or_copy, link_tree


_SKIP_NAMES = frozenset({"stdin.txt", "stdout.txt", "stderr.txt", ".kind", ".meta.json"})
# 布置编译产物到工作区时跳过 stdio 与缓存元数据，避免覆盖测例 stdin。
COMPILE_ARTIFACT_SKIP_NAMES = _SKIP_NAMES


@dataclass(slots=True)
class _CacheEntry:
    key: str
    path: Path
    size_bytes: int
    created_at: float
    last_access: float


class CompileCache:
    """编译产物磁盘缓存（TTL + 容量上限）。"""

    def __init__(
        self,
        root: str | Path,
        *,
        max_bytes: int = 512 * 1024 * 1024,
        ttl_seconds: int = 3600,
        enabled: bool = True,
    ) -> None:
        self.root = Path(root)
        self.max_bytes = max_bytes
        self.ttl_seconds = ttl_seconds
        self.enabled = enabled
        self._lock = threading.RLock()
        self._index: dict[str, _CacheEntry] = {}
        self._total_bytes = 0
        self._hits = 0
        self._misses = 0
        if enabled:
            self.root.mkdir(parents=True, exist_ok=True)
            self._load_existing()

    @staticmethod
    def fingerprint(
        *,
        language: str,
        source: str,
        compile_argv: Iterable[str],
        compile_env: Iterable[str],
        compile_limits: dict[str, Any] | None,
        exe_filename: str,
    ) -> str:
        """计算编译缓存键（源码与编译命令/限制变更即失效）。"""
        payload = {
            "language": language,
            "source": source,
            "compile_argv": list(compile_argv),
            "compile_env": list(compile_env),
            "compile_limits": compile_limits or {},
            "exe_filename": exe_filename,
        }
        raw = json.dumps(payload, ensure_ascii=False, sort_keys=True, separators=(",", ":"))
        return hashlib.sha256(raw.encode("utf-8")).hexdigest()

    def stats(self) -> dict[str, Any]:
        """返回命中率与容量统计。"""
        with self._lock:
            return {
                "enabled": self.enabled,
                "entries": len(self._index),
                "total_bytes": self._total_bytes,
                "hits": self._hits,
                "misses": self._misses,
            }

    def materialize(self, key: str, dest_dir: Path) -> Path | None:
        """命中则将产物 hardlink/copy 到 dest_dir，返回 prepared 路径；未命中返回 None。"""
        if not self.enabled:
            return None
        with self._lock:
            self._evict_expired()
            entry = self._index.get(key)
            if entry is None or not entry.path.is_dir():
                self._misses += 1
                return None
            if time.time() - entry.created_at > self.ttl_seconds:
                self._delete_locked(key)
                self._misses += 1
                return None
            entry.last_access = time.time()
            self._hits += 1
            src = entry.path

        dest_dir.mkdir(parents=True, exist_ok=True)
        kind_path = src / ".kind"
        kind = kind_path.read_text(encoding="utf-8").strip() if kind_path.exists() else "dir"
        if kind.startswith("file:"):
            name = kind.split(":", 1)[1] or "main"
            target = dest_dir / name
            link_or_copy(src / name, target, mode=0o755)
            return target
        link_tree(src, dest_dir, skip_names=_SKIP_NAMES, mode=None)
        return dest_dir

    def store(self, key: str, prepared: Path) -> None:
        """将编译产物写入缓存（已存在则跳过）。"""
        if not self.enabled:
            return
        prepared = Path(prepared)
        if not prepared.exists():
            return
        with self._lock:
            self._evict_expired()
            if key in self._index and self._index[key].path.is_dir():
                return
            tmp = self.root / f".tmp-{uuid.uuid4().hex}"
            try:
                tmp.mkdir(parents=True, exist_ok=False)
                if prepared.is_file():
                    link_or_copy(prepared, tmp / prepared.name, mode=0o755)
                    (tmp / ".kind").write_text(f"file:{prepared.name}", encoding="utf-8")
                else:
                    link_tree(prepared, tmp, skip_names=_SKIP_NAMES, mode=None)
                    (tmp / ".kind").write_text("dir", encoding="utf-8")
                meta = {
                    "key": key,
                    "created_at": time.time(),
                    "size_bytes": _dir_size(tmp),
                }
                (tmp / ".meta.json").write_text(json.dumps(meta), encoding="utf-8")
                final = self.root / key
                if final.exists():
                    shutil.rmtree(final, ignore_errors=True)
                tmp.rename(final)
                size = int(meta["size_bytes"])
                now = float(meta["created_at"])
                self._index[key] = _CacheEntry(
                    key=key, path=final, size_bytes=size, created_at=now, last_access=now
                )
                self._total_bytes += size
                self._evict_capacity()
            except Exception:
                shutil.rmtree(tmp, ignore_errors=True)
                raise

    def _load_existing(self) -> None:
        for path in self.root.iterdir():
            if not path.is_dir() or path.name.startswith("."):
                continue
            meta_path = path / ".meta.json"
            created = path.stat().st_mtime
            size = _dir_size(path)
            if meta_path.exists():
                try:
                    meta = json.loads(meta_path.read_text(encoding="utf-8"))
                    created = float(meta.get("created_at", created))
                    size = int(meta.get("size_bytes", size))
                except (OSError, ValueError, TypeError, json.JSONDecodeError):
                    pass
            self._index[path.name] = _CacheEntry(
                key=path.name,
                path=path,
                size_bytes=size,
                created_at=created,
                last_access=created,
            )
            self._total_bytes += size

    def _evict_expired(self) -> None:
        now = time.time()
        expired = [
            key
            for key, entry in self._index.items()
            if now - entry.created_at > self.ttl_seconds
        ]
        for key in expired:
            self._delete_locked(key)

    def _evict_capacity(self) -> None:
        if self.max_bytes <= 0:
            return
        while self._total_bytes > self.max_bytes and self._index:
            oldest = min(self._index.values(), key=lambda e: e.last_access)
            self._delete_locked(oldest.key)

    def _delete_locked(self, key: str) -> None:
        entry = self._index.pop(key, None)
        if entry is None:
            return
        self._total_bytes = max(0, self._total_bytes - entry.size_bytes)
        shutil.rmtree(entry.path, ignore_errors=True)


def _dir_size(path: Path) -> int:
    total = 0
    for p in path.rglob("*"):
        if p.is_file():
            try:
                total += p.stat().st_size
            except OSError:
                pass
    return total
