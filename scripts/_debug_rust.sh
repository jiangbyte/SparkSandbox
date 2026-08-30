#!/usr/bin/env bash
set -euo pipefail
echo "== rustc in container =="
docker exec spark-debug rustc --version
docker exec spark-debug bash -c 'cd /tmp && cat > t.rs <<EOF
fn main(){println!("hi");}
EOF
rustc -O t.rs -o t
./t
'

echo "== health =="
curl -fsS http://127.0.0.1:18081/v1/health
echo

echo "== rust API =="
curl -sS --max-time 60 -H 'Content-Type: application/json' \
  -d '{"language":"rust","code":"fn main(){println!(\"hi\");}\n"}' \
  http://127.0.0.1:18081/v1/run | python3 -m json.tool | head -100

echo "== java API =="
curl -sS --max-time 60 -H 'Content-Type: application/json' \
  -d '{"language":"java17","code":"public class Main{public static void main(String[] a){System.out.println(42);}}\n"}' \
  http://127.0.0.1:18081/v1/run | python3 -m json.tool | head -60
