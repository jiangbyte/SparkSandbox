"""文件仓：带 TTL 与容量上限的临时文件缓存。

Copyright (c) 2026 SparkSandbox
Author: Charlie
"""

from __future__ import annotations

import os
import shutil
import threading
import time
import uuid
from dataclasses import dataclass
from pathlib import Path

from spark_sandbox.engine.sanitize import sanitize_filename


@dataclass(slots=True)
class StoredFile:
    """文件仓中单条文件元数据。"""

    file_id: str
    name: str
    size_bytes: int
    created_at: float
    last_access: float
    path: Path


class FileStore:
    """带 TTL 与总容量限制的本地文件缓存，供执行 copy_in / 测例输入复用。"""

    def __init__(
        self,
        root: str | os.PathLike[str],
        *,
        max_bytes: int = 512 * 1024 * 1024,
        ttl_seconds: int = 3600,
    ) -> None:
        self.root = Path(root)
        self.root.mkdir(parents=True, exist_ok=True)
        self.max_bytes = max_bytes
        self.ttl_seconds = ttl_seconds
        self._lock = threading.RLock()
        self._index: dict[str, StoredFile] = {}
        self._total_bytes = 0
        self._load_existing()

    def _load_existing(self) -> None:
        """启动时扫描目录，重建内存索引。"""
        for path in self.root.glob("*"):
            if not path.is_file() or path.name.endswith(".meta"):
                continue
            meta_path = path.with_suffix(path.suffix + ".meta")
            name = path.name
            created = path.stat().st_mtime
            if meta_path.exists():
                try:
                    name = meta_path.read_text(encoding="utf-8").strip() or path.name
                except OSError:
                    pass
            size = path.stat().st_size
            entry = StoredFile(
                file_id=path.name,
                name=name,
                size_bytes=size,
                created_at=created,
                last_access=created,
                path=path,
            )
            self._index[entry.file_id] = entry
            self._total_bytes += size

    def put(self, content: bytes, *, name: str = "file", ttl_seconds: int | None = None) -> str:
        """写入内容并返回新的 file_id；必要时淘汰过期/超量文件。"""
        safe_name = sanitize_filename(name)
        with self._lock:
            self._evict_expired()
            file_id = uuid.uuid4().hex
            path = self.root / file_id
            path.write_bytes(content)
            meta = path.with_suffix(path.suffix + ".meta")
            meta.write_text(safe_name, encoding="utf-8")
            now = time.time()
            entry = StoredFile(
                file_id=file_id,
                name=safe_name,
                size_bytes=len(content),
                created_at=now,
                last_access=now,
                path=path,
            )
            self._index[file_id] = entry
            self._total_bytes += entry.size_bytes
            self._evict_capacity()
            # ttl_seconds 预留：当前统一用 store.ttl；参数便于 API 扩展
            _ = ttl_seconds
            return file_id

    def put_path(self, src: str | os.PathLike[str], *, name: str | None = None) -> str:
        """从本地路径读入文件并入库。"""
        src_path = Path(src)
        return self.put(src_path.read_bytes(), name=name or src_path.name)

    def get(self, file_id: str) -> StoredFile | None:
        """按 id 获取元数据；过期则删除并返回 None。"""
        with self._lock:
            entry = self._index.get(file_id)
            if entry is None:
                return None
            if time.time() - entry.created_at > self.ttl_seconds:
                self._delete_locked(file_id)
                return None
            entry.last_access = time.time()
            return entry

    def read_bytes(self, file_id: str) -> bytes | None:
        """读取文件字节内容。"""
        entry = self.get(file_id)
        if entry is None:
            return None
        return entry.path.read_bytes()

    def delete(self, file_id: str) -> bool:
        """删除指定文件；成功返回 True。"""
        with self._lock:
            return self._delete_locked(file_id)

    def list_ids(self) -> dict[str, str]:
        """列出当前有效 file_id 到净化后文件名的映射（不含磁盘路径）。"""
        with self._lock:
            self._evict_expired()
            return {fid: entry.name for fid, entry in self._index.items()}

    def list_meta(self) -> list[dict[str, object]]:
        """列出脱敏元数据：file_id / name / size / 剩余 TTL，不含绝对路径。"""
        with self._lock:
            self._evict_expired()
            now = time.time()
            rows: list[dict[str, object]] = []
            for fid, entry in self._index.items():
                remain = max(0, int(self.ttl_seconds - (now - entry.created_at)))
                rows.append(
                    {
                        "file_id": fid,
                        "name": entry.name,
                        "size_bytes": entry.size_bytes,
                        "ttl_seconds": remain,
                    }
                )
            return rows

    def _delete_locked(self, file_id: str) -> bool:
        """在已持锁前提下删除索引项与磁盘文件。"""
        entry = self._index.pop(file_id, None)
        if entry is None:
            return False
        self._total_bytes = max(0, self._total_bytes - entry.size_bytes)
        try:
            entry.path.unlink(missing_ok=True)
            meta = entry.path.with_suffix(entry.path.suffix + ".meta")
            meta.unlink(missing_ok=True)
        except OSError:
            pass
        return True

    def _evict_expired(self) -> None:
        """淘汰超过 TTL 的文件。"""
        now = time.time()
        expired = [
            fid
            for fid, entry in self._index.items()
            if now - entry.created_at > self.ttl_seconds
        ]
        for fid in expired:
            self._delete_locked(fid)

    def _evict_capacity(self) -> None:
        """总容量超限时按最近最少访问淘汰至约 80% 上限。"""
        if self._total_bytes <= self.max_bytes:
            return
        ordered = sorted(self._index.values(), key=lambda e: e.last_access)
        target = int(self.max_bytes * 0.8)
        for entry in ordered:
            if self._total_bytes <= target:
                break
            self._delete_locked(entry.file_id)

    def clear(self) -> None:
        """清空文件仓目录与索引。"""
        with self._lock:
            for fid in list(self._index):
                self._delete_locked(fid)
            if self.root.exists():
                shutil.rmtree(self.root, ignore_errors=True)
            self.root.mkdir(parents=True, exist_ok=True)
