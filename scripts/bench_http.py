#!/usr/bin/env python3
"""SparkSandbox HTTP 基准：多场景吞吐与延迟，输出 JSON 报告。

示例::

    PYTHONPATH=. .venv/bin/python scripts/bench_http.py \\
      --base-url http://127.0.0.1:8080 --out /tmp/bench.json
"""

from __future__ import annotations

import argparse
import json
import statistics
import time
from concurrent.futures import ThreadPoolExecutor, as_completed
from dataclasses import asdict, dataclass
from pathlib import Path
from typing import Any, Callable

import httpx


@dataclass
class ScenarioResult:
    name: str
    ok: int
    errors: int
    wall_s: float
    rps: float
    latency_ms_p50: float
    latency_ms_p95: float
    latency_ms_max: float


def _quantiles_ms(latencies: list[float]) -> tuple[float, float, float]:
    if not latencies:
        return 0.0, 0.0, 0.0
    ms = [x * 1000 for x in latencies]
    p50 = statistics.median(ms)
    if len(ms) >= 20:
        p95 = statistics.quantiles(ms, n=20)[18]
    else:
        p95 = max(ms)
    return p50, p95, max(ms)


def run_scenario(
    name: str,
    fn: Callable[[], None],
    *,
    count: int,
    concurrency: int,
) -> ScenarioResult:
    latencies: list[float] = []
    errors = 0

    def one() -> float:
        t0 = time.perf_counter()
        fn()
        return time.perf_counter() - t0

    t0 = time.perf_counter()
    with ThreadPoolExecutor(max_workers=max(1, concurrency)) as pool:
        futs = [pool.submit(one) for _ in range(count)]
        for fut in as_completed(futs):
            try:
                latencies.append(fut.result())
            except Exception:
                errors += 1
    wall = time.perf_counter() - t0
    ok = len(latencies)
    p50, p95, mx = _quantiles_ms(latencies)
    return ScenarioResult(
        name=name,
        ok=ok,
        errors=errors,
        wall_s=wall,
        rps=(ok / wall) if wall > 0 else 0.0,
        latency_ms_p50=p50,
        latency_ms_p95=p95,
        latency_ms_max=mx,
    )


def main() -> int:
    import os

    parser = argparse.ArgumentParser(description="SparkSandbox HTTP 基准")
    parser.add_argument("--base-url", default="http://127.0.0.1:8080")
    parser.add_argument(
        "--signing-secret",
        default=os.environ.get("SPARK_SANDBOX_SIGNING_SECRET") or None,
    )
    parser.add_argument("--count", type=int, default=40)
    parser.add_argument("--concurrency", type=int, default=8)
    parser.add_argument("--cases", type=int, default=20, help="run_cases 测例数")
    parser.add_argument("--out", type=Path, default=None, help="写入 JSON 报告路径")
    args = parser.parse_args()

    from spark_sandbox.signing import httpx_signing_hook

    event_hooks = {}
    if args.signing_secret:
        event_hooks["request"] = [httpx_signing_hook(args.signing_secret)]

    results: list[ScenarioResult] = []
    with httpx.Client(
        base_url=args.base_url.rstrip("/"), timeout=180.0, event_hooks=event_hooks
    ) as client:
        health = client.get("/v1/health")
        health.raise_for_status()
        health_body = health.json()

        def run_py() -> None:
            r = client.post("/v1/run", json={"language": "python3", "code": "print(1)"})
            r.raise_for_status()
            if r.json().get("status") != "succeeded":
                raise RuntimeError(r.text)

        def run_cases() -> None:
            cases = [{"stdin": str(i)} for i in range(args.cases)]
            r = client.post(
                "/v1/run_cases",
                json={
                    "language": "python3",
                    "source": "print(int(input())+1)",
                    "cases": cases,
                    "case_parallelism": 2,
                },
            )
            r.raise_for_status()
            if r.json().get("status") != "succeeded":
                raise RuntimeError(r.text)

        def upload_download() -> None:
            up = client.post("/v1/files", files={"file": ("b.txt", b"bench-payload")})
            up.raise_for_status()
            fid = up.json()["file_id"]
            down = client.get(f"/v1/files/{fid}")
            down.raise_for_status()
            client.post("/v1/files/delete", json={"file_id": fid}).raise_for_status()

        results.append(
            run_scenario("run_python", run_py, count=args.count, concurrency=args.concurrency)
        )
        results.append(
            run_scenario(
                "run_cases_parallel",
                run_cases,
                count=max(4, args.count // 4),
                concurrency=max(2, args.concurrency // 2),
            )
        )
        results.append(
            run_scenario(
                "upload_download",
                upload_download,
                count=max(10, args.count // 2),
                concurrency=args.concurrency,
            )
        )

    report: dict[str, Any] = {
        "base_url": args.base_url,
        "health": {
            "pool": health_body.get("pool"),
            "compile_cache": health_body.get("compile_cache"),
        },
        "params": {
            "count": args.count,
            "concurrency": args.concurrency,
            "cases": args.cases,
        },
        "scenarios": [asdict(r) for r in results],
    }

    for r in results:
        print(
            f"{r.name}: ok={r.ok} err={r.errors} rps={r.rps:.1f} "
            f"p50={r.latency_ms_p50:.1f}ms p95={r.latency_ms_p95:.1f}ms max={r.latency_ms_max:.1f}ms"
        )

    if args.out:
        args.out.parent.mkdir(parents=True, exist_ok=True)
        args.out.write_text(json.dumps(report, indent=2), encoding="utf-8")
        print(f"wrote {args.out}")

    return 0 if all(r.errors == 0 for r in results) else 1


if __name__ == "__main__":
    raise SystemExit(main())
