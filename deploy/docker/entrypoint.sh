#!/usr/bin/env bash
# 容器入口：尽量启用 cgroup 委派提示，再执行 CMD
set -euo pipefail
mkdir -p /var/tmp/light-sandbox /var/tmp/light-sandbox.ws
exec "$@"
