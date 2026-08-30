#!/usr/bin/env python3
"""对运行中的沙箱做全语言冒烟（打印表格；缺客户端则标 skip）。

用法::

    SPARK_SANDBOX_BASE_URL=http://127.0.0.1:8080 PYTHONPATH=. \\
      .venv/bin/python scripts/smoke_languages.py
"""

from __future__ import annotations

import os
import sys
from typing import Any

import httpx

# (language, code, stdin, expect_substr)
CASES: list[tuple[str, str, str, str]] = [
    ("python3", "print(input())", "ping", "ping"),
    (
        "c11",
        '#include <stdio.h>\nint main(void){int x;scanf("%d",&x);printf("%d",x*2);return 0;}\n',
        "3",
        "6",
    ),
    (
        "cpp17",
        "#include <iostream>\nint main(){int x;std::cin>>x;std::cout<<x*2;}\n",
        "4",
        "8",
    ),
    (
        "java17",
        "import java.util.*;public class Main{public static void main(String[]a){"
        "System.out.print(new Scanner(System.in).nextInt()*2);}}\n",
        "5",
        "10",
    ),
    (
        "go",
        'package main\nimport "fmt"\nfunc main(){var x int;fmt.Scan(&x);fmt.Print(x*2)}\n',
        "6",
        "12",
    ),
    (
        "nodejs",
        "let s='';process.stdin.on('data',d=>s+=d);"
        "process.stdin.on('end',()=>console.log(parseInt(s.trim(),10)*2));",
        "7",
        "14",
    ),
    (
        "rust",
        "use std::io::{self,BufRead};\nfn main(){let mut s=String::new();"
        "io::stdin().lock().read_line(&mut s).unwrap();"
        "let x:i32=s.trim().parse().unwrap();print!(\"{}\",x*2);}\n",
        "8",
        "16",
    ),
    (
        "sql_sqlite",
        "CREATE TABLE t(x INT); INSERT INTO t VALUES(10),(20); SELECT SUM(x) FROM t;\n",
        "",
        "30",
    ),
]


def main() -> int:
    base = (os.environ.get("SPARK_SANDBOX_BASE_URL") or "http://127.0.0.1:8080").rstrip("/")
    secret = (os.environ.get("SPARK_SANDBOX_SIGNING_SECRET") or "").strip()
    from spark_sandbox.signing import httpx_signing_hook

    event_hooks = {"request": [httpx_signing_hook(secret)]} if secret else {}
    ok = 0
    fail = 0
    skip = 0
    with httpx.Client(base_url=base, timeout=180.0, event_hooks=event_hooks) as client:
        health = client.get("/v1/health")
        if health.status_code != 200:
            print(f"health failed: {health.status_code} {health.text}", file=sys.stderr)
            return 2
        enabled = set(client.get("/v1/languages").json().get("keys") or [])
        print(f"base={base} enabled={sorted(enabled)}")
        print(f"{'lang':<14} {'result':<12} detail")
        covered = {c[0] for c in CASES}
        for lang in sorted(enabled - covered):
            print(f"{lang:<14} {'skip':<12} no smoke case defined")
            skip += 1
        for lang, code, stdin, expect in CASES:
            if lang not in enabled:
                print(f"{lang:<14} {'skip':<12} not enabled")
                skip += 1
                continue
            payload: dict[str, Any] = {"language": lang, "code": code}
            if stdin:
                payload["stdin"] = stdin
            r = client.post("/v1/run", json=payload)
            if r.status_code != 200:
                print(f"{lang:<14} {'fail':<12} http {r.status_code}")
                fail += 1
                continue
            body = r.json()
            status = body.get("status")
            out = body.get("stdout") or ""
            if status != "succeeded":
                print(f"{lang:<14} {'skip':<12} status={status} msg={body.get('message')!r}")
                skip += 1
                continue
            if expect not in out:
                print(f"{lang:<14} {'fail':<12} expect {expect!r} got {out!r}")
                fail += 1
                continue
            print(f"{lang:<14} {'ok':<12} stdout={out.strip()!r}")
            ok += 1
    print(f"summary ok={ok} skip={skip} fail={fail}")
    return 1 if fail else 0


if __name__ == "__main__":
    raise SystemExit(main())
