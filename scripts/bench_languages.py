#!/usr/bin/env python3
"""按语言测 HTTP 性能：先 warmup 编译，再并发跑，输出表格与 JSON。

用法::

    SPARK_SANDBOX_BASE_URL=http://127.0.0.1:8080 PYTHONPATH=. \\
      .venv/bin/python scripts/bench_languages.py --count 30 --concurrency 4 \\
      --out /tmp/bench_langs.json
"""

from __future__ import annotations

import argparse
import json
import os
import statistics
import time
from concurrent.futures import ThreadPoolExecutor, as_completed
from dataclasses import asdict, dataclass
from pathlib import Path
from typing import Any

import httpx

# 与 smoke_languages 对齐的可测载荷
PAYLOADS: dict[str, dict[str, Any]] = {
    "python3": {"code": "print(1)", "stdin": ""},
    "c11": {
        "code": '#include <stdio.h>\nint main(void){puts("1");return 0;}\n',
        "stdin": "",
    },
    "cpp17": {
        "code": '#include <iostream>\nint main(){std::cout<<1;}\n',
        "stdin": "",
    },
    "java17": {
        "code": 'public class Main{public static void main(String[]a){System.out.print(1);}}\n',
        "stdin": "",
    },
    "go": {
        "code": 'package main\nimport "fmt"\nfunc main(){fmt.Print(1)}\n',
        "stdin": "",
    },
    "nodejs": {"code": "console.log(1)", "stdin": ""},
    "rust": {
        "code": 'fn main(){print!("1");}\n',
        "stdin": "",
    },
    "sql_sqlite": {
        "code": "SELECT 1;\n",
        "stdin": "",
    },
}


@dataclass
class LangBench:
    language: str
    warmup_ms: float
    ok: int
    errors: int
    wall_s: float
    rps: float
    latency_ms_p50: float
    latency_ms_p95: float
    latency_ms_max: float
    skipped: bool = False
    skip_reason: str = ""


def _quantiles_ms(latencies: list[float]) -> tuple[float, float, float]:
    if not latencies:
        return 0.0, 0.0, 0.0
    ms = [x * 1000 for x in latencies]
    p50 = statistics.median(ms)
    p95 = statistics.quantiles(ms, n=20)[18] if len(ms) >= 20 else max(ms)
    return p50, p95, max(ms)


def bench_language(
    client: httpx.Client,
    language: str,
    *,
    count: int,
    concurrency: int,
) -> LangBench:
    payload = PAYLOADS.get(language)
    if not payload:
        return LangBench(
            language=language,
            warmup_ms=0,
            ok=0,
            errors=0,
            wall_s=0,
            rps=0,
            latency_ms_p50=0,
            latency_ms_p95=0,
            latency_ms_max=0,
            skipped=True,
            skip_reason="no payload",
        )

    body = {"language": language, "code": payload["code"]}
    if payload.get("stdin"):
        body["stdin"] = payload["stdin"]

    t0 = time.perf_counter()
    warm = client.post("/v1/run", json=body)
    warmup_ms = (time.perf_counter() - t0) * 1000
    if warm.status_code != 200 or warm.json().get("status") != "succeeded":
        return LangBench(
            language=language,
            warmup_ms=warmup_ms,
            ok=0,
            errors=0,
            wall_s=0,
            rps=0,
            latency_ms_p50=0,
            latency_ms_p95=0,
            latency_ms_max=0,
            skipped=True,
            skip_reason=f"warmup failed: {warm.text[:160]}",
        )

    latencies: list[float] = []
    errors = 0

    def one() -> float:
        t1 = time.perf_counter()
        r = client.post("/v1/run", json=body)
        dt = time.perf_counter() - t1
        if r.status_code != 200 or r.json().get("status") != "succeeded":
            raise RuntimeError(r.text[:200])
        return dt

    wall0 = time.perf_counter()
    with ThreadPoolExecutor(max_workers=max(1, concurrency)) as pool:
        futs = [pool.submit(one) for _ in range(count)]
        for fut in as_completed(futs):
            try:
                latencies.append(fut.result())
            except Exception:
                errors += 1
    wall = time.perf_counter() - wall0
    ok = len(latencies)
    p50, p95, mx = _quantiles_ms(latencies)
    return LangBench(
        language=language,
        warmup_ms=warmup_ms,
        ok=ok,
        errors=errors,
        wall_s=wall,
        rps=(ok / wall) if wall > 0 else 0.0,
        latency_ms_p50=p50,
        latency_ms_p95=p95,
        latency_ms_max=mx,
    )


def main() -> int:
    parser = argparse.ArgumentParser(description="按语言 HTTP 性能基准")
    parser.add_argument(
        "--base-url",
        default=os.environ.get("SPARK_SANDBOX_BASE_URL", "http://127.0.0.1:8080"),
    )
    parser.add_argument(
        "--signing-secret",
        default=os.environ.get("SPARK_SANDBOX_SIGNING_SECRET") or None,
    )
    parser.add_argument("--count", type=int, default=30)
    parser.add_argument("--concurrency", type=int, default=4)
    parser.add_argument("--out", type=Path, default=None)
    args = parser.parse_args()

    from spark_sandbox.signing import httpx_signing_hook

    event_hooks = {}
    if args.signing_secret:
        event_hooks["request"] = [httpx_signing_hook(args.signing_secret)]

    rows: list[LangBench] = []
    with httpx.Client(
        base_url=args.base_url.rstrip("/"), timeout=180.0, event_hooks=event_hooks
    ) as client:
        health = client.get("/v1/health")
        health.raise_for_status()
        enabled = list(client.get("/v1/languages").json().get("keys") or [])
        # 先测有载荷的启用语言，再列出无载荷的
        order = [lang for lang in PAYLOADS if lang in enabled]
        order += [lang for lang in enabled if lang not in PAYLOADS]

        print(
            f"{'lang':<14} {'warmup_ms':>10} {'ok':>4} {'err':>4} "
            f"{'rps':>8} {'p50_ms':>8} {'p95_ms':>8} {'max_ms':>8} note"
        )
        for lang in order:
            row = bench_language(
                client, lang, count=args.count, concurrency=args.concurrency
            )
            rows.append(row)
            if row.skipped:
                print(
                    f"{lang:<14} {row.warmup_ms:10.1f} {'-':>4} {'-':>4} "
                    f"{'-':>8} {'-':>8} {'-':>8} {'-':>8} {row.skip_reason[:40]}"
                )
            else:
                print(
                    f"{lang:<14} {row.warmup_ms:10.1f} {row.ok:4d} {row.errors:4d} "
                    f"{row.rps:8.1f} {row.latency_ms_p50:8.1f} {row.latency_ms_p95:8.1f} "
                    f"{row.latency_ms_max:8.1f}"
                )

    report = {
        "base_url": args.base_url,
        "params": {"count": args.count, "concurrency": args.concurrency},
        "languages": [asdict(r) for r in rows],
    }
    if args.out:
        args.out.parent.mkdir(parents=True, exist_ok=True)
        args.out.write_text(json.dumps(report, indent=2), encoding="utf-8")
        print(f"wrote {args.out}")

    hard_fail = [r for r in rows if not r.skipped and r.errors > 0]
    return 1 if hard_fail else 0


if __name__ == "__main__":
    raise SystemExit(main())
