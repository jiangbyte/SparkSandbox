#!/usr/bin/env python3
"""Rewrite shell scripts with Unix LF (no CR)."""
from pathlib import Path

root = Path(__file__).resolve().parents[1]

BUILD_BASE = r'''#!/usr/bin/env bash
# Build language-toolchain base image (gcc/g++/jdk/go/node/rustc/sqlite3/python).
# Daily code changes only need to rebuild the server image.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

BASE_IMAGE="${BASE_IMAGE:-spark-sandbox:base}"
PULL="${PULL:-0}"

echo "==> building base image $BASE_IMAGE"
extra=()
if [[ "$PULL" == "1" ]]; then
  extra+=(--pull)
else
  extra+=(--pull=false)
fi

docker build "${extra[@]}" -f scripts/Dockerfile.base -t "$BASE_IMAGE" .

echo "==> verifying toolchains in $BASE_IMAGE"
docker run --rm "$BASE_IMAGE" bash -lc '
  set -e
  python3 --version
  gcc --version | head -1
  g++ --version | head -1
  java -version
  javac -version
  go version
  node --version
  rustc --version
  sqlite3 -version
'

echo "==> done: $BASE_IMAGE"
docker image ls "$BASE_IMAGE"
'''

DOCKER_E2E = r'''#!/usr/bin/env bash
# Build image -> start container -> capability/security/language/bench reports
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

IMAGE="${IMAGE:-spark-sandbox:server}"
BASE_IMAGE="${BASE_IMAGE:-spark-sandbox:base}"
CONTAINER_NAME="${CONTAINER_NAME:-spark-sandbox-e2e}"
HOST_PORT="${HOST_PORT:-18080}"
REPORT_DIR="${REPORT_DIR:-/tmp/spark-sandbox-e2e}"
SKIP_BUILD="${SKIP_BUILD:-0}"
# 1=force rebuild base; default builds base only when missing
BUILD_BASE="${BUILD_BASE:-0}"

mkdir -p "$REPORT_DIR"

if ! command -v docker >/dev/null 2>&1; then
  echo "error: docker not found in PATH" >&2
  exit 1
fi

need_base=0
if [[ "$BUILD_BASE" == "1" ]]; then
  need_base=1
elif ! docker image inspect "$BASE_IMAGE" >/dev/null 2>&1; then
  need_base=1
fi
if [[ "$need_base" == "1" ]]; then
  echo "==> building base image $BASE_IMAGE"
  BASE_IMAGE="$BASE_IMAGE" bash scripts/build_base.sh
fi

if [[ "$SKIP_BUILD" != "1" ]]; then
  echo "==> building image $IMAGE (FROM $BASE_IMAGE)"
  docker build --pull=false \
    --build-arg "BASE_IMAGE=$BASE_IMAGE" \
    -f scripts/Dockerfile.server \
    -t "$IMAGE" .
fi

docker rm -f "$CONTAINER_NAME" >/dev/null 2>&1 || true

echo "==> starting container $CONTAINER_NAME on :$HOST_PORT"
docker run -d --name "$CONTAINER_NAME" \
  --privileged --cgroupns=host \
  -p "${HOST_PORT}:8080" \
  -e SPARK_SANDBOX_CONFIG=/app/configs/docker.yaml \
  "$IMAGE"

cleanup() {
  docker logs "$CONTAINER_NAME" >"$REPORT_DIR/container.log" 2>&1 || true
  docker rm -f "$CONTAINER_NAME" >/dev/null 2>&1 || true
}
trap cleanup EXIT

echo "==> waiting for health"
ok=0
for _ in $(seq 1 90); do
  if curl -fsS "http://127.0.0.1:${HOST_PORT}/v1/health" >/dev/null 2>&1; then
    ok=1
    break
  fi
  sleep 1
done
if [[ "$ok" != "1" ]]; then
  echo "error: container did not become healthy" >&2
  docker logs "$CONTAINER_NAME" | tail -80 >&2 || true
  exit 1
fi

export PYTHONPATH="$ROOT"
export SPARK_SANDBOX_BASE_URL="http://127.0.0.1:${HOST_PORT}"

if [[ -x "$ROOT/.venv/bin/python" ]]; then
  PY="$ROOT/.venv/bin/python"
else
  PY="${PYTHON:-python3}"
fi

echo "==> capability suite"
"$PY" -m pytest tests/test_capability_suite.py -v --tb=short | tee "$REPORT_DIR/capability.log"

echo "==> security / boundary suite"
"$PY" -m pytest tests/test_security_boundaries.py -v --tb=short | tee "$REPORT_DIR/security.log"

echo "==> language smoke"
"$PY" scripts/smoke_languages.py | tee "$REPORT_DIR/languages.log"

echo "==> language performance"
"$PY" scripts/bench_languages.py \
  --base-url "$SPARK_SANDBOX_BASE_URL" \
  --count 24 \
  --concurrency 4 \
  --out "$REPORT_DIR/bench_langs.json" | tee "$REPORT_DIR/bench_langs.log"

echo "==> benchmark"
"$PY" scripts/bench_http.py \
  --base-url "$SPARK_SANDBOX_BASE_URL" \
  --count 40 \
  --concurrency 8 \
  --cases 16 \
  --out "$REPORT_DIR/bench.json" | tee "$REPORT_DIR/bench.log"

echo "==> done; reports in $REPORT_DIR"
cat "$REPORT_DIR/bench_langs.json"
echo
cat "$REPORT_DIR/bench.json"
'''

for name, text in (("build_base.sh", BUILD_BASE), ("docker_e2e.sh", DOCKER_E2E)):
    path = root / "scripts" / name
    path.write_bytes(text.encode("utf-8").replace(b"\r\n", b"\n"))
    print("wrote", path, "bytes", path.stat().st_size)
