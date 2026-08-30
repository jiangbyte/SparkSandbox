#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."

VERSION="${VERSION:-0.1.1}"
REG="${REG:-registry.cn-beijing.aliyuncs.com/czbyte/spark-sandbox}"
LOCAL="${LOCAL:-spark-sandbox:server}"
BASE_IMAGE="${BASE_IMAGE:-spark-sandbox:base}"

echo "==> build server ${VERSION} FROM ${BASE_IMAGE}"
docker build --pull=false \
  --build-arg "BASE_IMAGE=${BASE_IMAGE}" \
  -f scripts/Dockerfile.server \
  -t "${LOCAL}" \
  -t "${REG}:${VERSION}" \
  .

echo "==> push ${REG}:${VERSION}"
docker push "${REG}:${VERSION}"

echo "==> done"
docker image inspect "${REG}:${VERSION}" --format '{{index .RepoDigests 0}}'
docker image ls "${REG}:${VERSION}" --format '{{.Repository}}:{{.Tag}} {{.ID}} {{.Size}}'
