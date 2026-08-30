#!/usr/bin/env bash
set -euo pipefail
# Concurrent java stress to capture error bodies
python3 - <<'PY'
import json, urllib.request
from concurrent.futures import ThreadPoolExecutor, as_completed

BASE = "http://127.0.0.1:18081"
body = json.dumps({
    "language": "java17",
    "code": "public class Main{public static void main(String[]a){System.out.print(1);}}\n",
}).encode()

def one(i):
    req = urllib.request.Request(
        BASE + "/v1/run", data=body,
        headers={"Content-Type": "application/json"}, method="POST")
    try:
        with urllib.request.urlopen(req, timeout=120) as r:
            data = json.loads(r.read().decode())
            return i, data.get("status"), data.get("message"), data.get("feedback"), data.get("compile"), data.get("run")
    except Exception as e:
        return i, "http_err", str(e), None, None, None

# warmup
one(-1)
errs = []
oks = 0
with ThreadPoolExecutor(max_workers=4) as pool:
    futs = [pool.submit(one, i) for i in range(24)]
    for f in as_completed(futs):
        i, st, msg, fb, comp, run = f.result()
        if st == "succeeded":
            oks += 1
        else:
            errs.append((i, st, msg, fb, comp, run))
print(f"ok={oks} err={len(errs)}")
for e in errs[:5]:
    print("---")
    print(json.dumps({"i": e[0], "status": e[1], "message": e[2], "feedback": e[3], "compile": e[4], "run": e[5]}, indent=2, ensure_ascii=False)[:1500])
PY
