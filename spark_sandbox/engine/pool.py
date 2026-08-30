"""Worker 进程池：借用/归还、健康检查与应急 worker。

Copyright (c) 2026 SparkSandbox
Author: Charlie
"""

from __future__ import annotations

import logging
import os
import queue
import threading
import time
from pathlib import Path
from typing import Any

from .binary import default_binary_path
from .worker import LanguagesWritable, SandboxError, SandboxQueueTimeout, SandboxWorker

logger = logging.getLogger("spark_sandbox.engine.pool")


class SandboxWorkerPool:
    """进程级 SandboxWorker 池，供多线程共享借用与归还。"""

    _PING_INTERVAL = 32

    def __init__(
        self,
        *,
        pool_size: int = 4,
        binary: str | os.PathLike[str] | None = None,
        languages: str | os.PathLike[str] | LanguagesWritable,
        max_requests: int = 10000,
        borrow_timeout: float = 30.0,
        allow_emergency_worker: bool = True,
        max_queue_wait_seconds: float = 0.0,
        queue_wait_warn_seconds: float = 5.0,
        health_check_timeout: float = 1.0,
        prewarm: bool = True,
    ) -> None:
        if pool_size < 1:
            raise SandboxError("pool_size must be >= 1")
        self._pool_size = pool_size
        self._binary = Path(binary) if binary is not None else default_binary_path()
        self._languages = languages
        self._max_requests = max_requests
        self._borrow_timeout = borrow_timeout
        self._allow_emergency_worker = allow_emergency_worker
        self._max_queue_wait_seconds = max_queue_wait_seconds
        self._queue_wait_warn_seconds = queue_wait_warn_seconds
        self._health_check_timeout = health_check_timeout
        self._queue: queue.Queue[SandboxWorker] = queue.Queue()
        self._lock = threading.Lock()
        self._created = 0
        self._closed = False
        self._metrics_callback: Any = None
        self._stats_borrow_count = 0
        self._stats_borrow_wait_total = 0.0
        self._stats_borrow_wait_last = 0.0
        self._stats_borrow_wait_max = 0.0
        self._stats_waiting_count = 0
        self._stats_emergency_count = 0
        self._stats_queue_timeout_count = 0
        self._stats_replaced_count = 0
        if prewarm:
            for _ in range(pool_size):
                worker = self._create_worker()
                with self._lock:
                    self._created += 1
                    self._queue.put(worker)

    def borrow(self, timeout: float | None = None) -> SandboxWorker:
        """从池中借用一个健康 worker；超时可抛异常或创建应急 worker。"""
        timeout = self._borrow_timeout if timeout is None else timeout
        t0 = time.monotonic()
        warned_slow_wait = False
        with self._lock:
            self._stats_waiting_count += 1
        try:
            while True:
                remaining = None
                if timeout > 0:
                    remaining = timeout - (time.monotonic() - t0)
                    if remaining <= 0:
                        self._record_queue_timeout(t0)
                        if self._max_queue_wait_seconds > 0:
                            raise SandboxQueueTimeout(
                                f"sandbox worker pool borrow timeout after {timeout:.1f}s"
                            )
                        if not self._allow_emergency_worker:
                            raise SandboxQueueTimeout(
                                f"sandbox worker pool borrow timeout after {timeout:.1f}s"
                            )
                        break
                try:
                    worker = self._queue.get(timeout=0.2 if remaining is None else min(0.2, remaining))
                except queue.Empty:
                    waited = time.monotonic() - t0
                    if self._max_queue_wait_seconds > 0 and waited >= self._max_queue_wait_seconds:
                        self._record_queue_timeout(t0)
                        raise SandboxQueueTimeout(
                            f"sandbox worker pool queue wait exceeded {self._max_queue_wait_seconds:.1f}s"
                        )
                    if (
                        self._queue_wait_warn_seconds > 0
                        and waited >= self._queue_wait_warn_seconds
                        and not warned_slow_wait
                    ):
                        warned_slow_wait = True
                        logger.warning(
                            "borrow queued for %.1fs; pool_size=%d active=%d waiting=%d",
                            waited,
                            self._pool_size,
                            self._created - self._queue.qsize(),
                            self._stats_waiting_count,
                        )
                    continue
                if self._worker_healthy(worker):
                    self._record_borrow(t0)
                    return worker
                with self._lock:
                    self._created = max(0, self._created - 1)
                worker.close()
                self._replace_one()
        finally:
            with self._lock:
                self._stats_waiting_count = max(0, self._stats_waiting_count - 1)

        emergency = SandboxWorker(
            binary=self._binary,
            languages=self._languages,
            max_requests=self._max_requests,
        )
        emergency.start()
        emergency._emergency = True
        with self._lock:
            self._stats_emergency_count += 1
        self._record_borrow(t0)
        return emergency

    def return_worker(self, worker: SandboxWorker) -> None:
        """归还 worker；不健康或接近请求上限时关闭并补位。"""
        if getattr(worker, "_emergency", False):
            worker.close()
            return
        if not worker.ready:
            with self._lock:
                self._stats_replaced_count += 1
                self._created = max(0, self._created - 1)
            worker.close()
            self._replace_one()
            return
        if worker.request_count >= self._max_requests * 0.9:
            with self._lock:
                self._created = max(0, self._created - 1)
            worker.close()
            self._replace_one()
            return
        if self._closed:
            worker.close()
            with self._lock:
                self._created = max(0, self._created - 1)
            return
        self._queue.put(worker)

    def close(self) -> None:
        """关闭池中全部 worker。"""
        with self._lock:
            if self._closed:
                return
            self._closed = True
        while True:
            try:
                worker = self._queue.get_nowait()
            except queue.Empty:
                break
            with self._lock:
                self._created = max(0, self._created - 1)
            worker.close()

    def stats(self) -> dict[str, Any]:
        """返回池容量、等待时间与应急/超时等统计。"""
        with self._lock:
            borrow_count = self._stats_borrow_count
            wait_total = self._stats_borrow_wait_total
            wait_last = self._stats_borrow_wait_last
            wait_max = self._stats_borrow_wait_max
            waiting = self._stats_waiting_count
            emergency = self._stats_emergency_count
            timeouts = self._stats_queue_timeout_count
            replaced = self._stats_replaced_count
            created = self._created
        return {
            "pool_size": self._pool_size,
            "available_count": self._queue.qsize(),
            "total_count": created,
            "active_count": created - self._queue.qsize(),
            "borrow_count": borrow_count,
            "borrow_avg_wait_ms": int(wait_total / max(borrow_count, 1) * 1000),
            "borrow_last_wait_ms": int(wait_last * 1000),
            "borrow_max_wait_ms": int(wait_max * 1000),
            "waiting_count": waiting,
            "emergency_count": emergency,
            "queue_timeout_count": timeouts,
            "replaced_count": replaced,
        }

    def set_metrics_callback(self, callback: Any) -> None:
        """设置借用成功时的可选指标回调。"""
        self._metrics_callback = callback

    def _record_borrow(self, t0: float) -> None:
        """记录一次成功借用的等待耗时。"""
        waited = time.monotonic() - t0
        with self._lock:
            self._stats_borrow_count += 1
            self._stats_borrow_wait_total += waited
            self._stats_borrow_wait_last = waited
            self._stats_borrow_wait_max = max(self._stats_borrow_wait_max, waited)
        try:
            if self._metrics_callback is not None:
                self._metrics_callback(self)
        except Exception:
            pass

    def _record_queue_timeout(self, t0: float) -> None:
        """记录一次排队超时。"""
        waited = time.monotonic() - t0
        with self._lock:
            self._stats_queue_timeout_count += 1
            self._stats_borrow_wait_last = waited
            self._stats_borrow_wait_max = max(self._stats_borrow_wait_max, waited)

    def _worker_healthy(self, worker: SandboxWorker) -> bool:
        """检查 worker 是否就绪；周期性 ping。"""
        if not worker.ready:
            return False
        if worker.request_count % self._PING_INTERVAL == 0:
            try:
                return worker.ping(timeout=self._health_check_timeout)
            except Exception:
                return False
        return True

    def _create_worker(self) -> SandboxWorker:
        """创建并启动一个新的池内 worker。"""
        w = SandboxWorker(
            binary=self._binary,
            languages=self._languages,
            max_requests=self._max_requests,
        )
        w.start()
        return w

    def _replace_one(self) -> None:
        """在池未关闭且未满时预留槽位并补充一个新 worker。"""
        with self._lock:
            if self._closed or self._created >= self._pool_size:
                return
            self._created += 1
        try:
            worker = self._create_worker()
        except Exception:
            with self._lock:
                self._created = max(0, self._created - 1)
            raise
        self._queue.put(worker)
