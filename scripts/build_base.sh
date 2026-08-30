#!/usr/bin/env bash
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
