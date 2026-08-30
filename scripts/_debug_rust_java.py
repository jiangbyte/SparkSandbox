#!/usr/bin/env python3
import json
import time
import urllib.request

BASE = "http://127.0.0.1:18081"


def post(path, body):
    data = json.dumps(body).encode()
    req = urllib.request.Request(
        BASE + path,
        data=data,
        headers={"Content-Type": "application/json"},
        method="POST",
    )
    with urllib.request.urlopen(req, timeout=60) as r:
        return json.loads(r.read().decode())


def wait_health():
    for _ in range(60):
        try:
            with urllib.request.urlopen(BASE + "/v1/health", timeout=2) as r:
                if r.status == 200:
                    return
        except Exception:
            time.sleep(1)
    raise SystemExit("health timeout")


def main():
    wait_health()
    rust = post(
        "/v1/run",
        {"language": "rust", "code": 'fn main(){println!("hi");}\n'},
    )
    print("=== RUST ===")
    print(json.dumps(rust, indent=2, ensure_ascii=False)[:4000])
    java = post(
        "/v1/run",
        {
            "language": "java17",
            "code": "public class Main{public static void main(String[] a){System.out.println(42);}}\n",
        },
    )
    print("=== JAVA ===")
    print(json.dumps(java, indent=2, ensure_ascii=False)[:2000])


if __name__ == "__main__":
    main()
