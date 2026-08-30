"""有界并行执行：滑动窗口提交，避免嵌套同一线程池死锁。

Copyright (c) 2026 SparkSandbox
Author: Charlie
"""

from __future__ import annotations

from concurrent.futures import FIRST_COMPLETED, Future, ThreadPoolExecutor, wait
from typing import Callable, Iterable, TypeVar

T = TypeVar("T")
R = TypeVar("R")


def map_ordered_bounded(
    executor: ThreadPoolExecutor,
    fn: Callable[[T], R],
    items: Iterable[T],
    *,
    max_in_flight: int,
) -> list[R]:
    """在独立线程池上有界并行执行，按输入顺序返回结果。

    仅保持最多 ``max_in_flight`` 个未完成任务，避免一次性塞满队列；
    调用方线程不应属于 ``executor``（禁止嵌套阻塞等待）。
    """
    items_list = list(items)
    if not items_list:
        return []
    limit = max(1, min(int(max_in_flight), len(items_list)))
    results: dict[int, R] = {}
    pending: set[Future[R]] = set()
    index_of: dict[Future[R], int] = {}
    next_i = 0
    n = len(items_list)

    while next_i < n or pending:
        while next_i < n and len(pending) < limit:
            fut = executor.submit(fn, items_list[next_i])
            pending.add(fut)
            index_of[fut] = next_i
            next_i += 1
        done, pending = wait(pending, return_when=FIRST_COMPLETED)
        for fut in done:
            i = index_of.pop(fut)
            results[i] = fut.result()

    return [results[i] for i in range(n)]
