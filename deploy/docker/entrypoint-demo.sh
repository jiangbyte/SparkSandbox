#!/usr/bin/env bash
# demo 入口：后台启动沙箱，前台跑 nginx（8880 同源托管页面与 /api）
set -euo pipefail

mkdir -p /var/tmp/light-sandbox /var/tmp/light-sandbox.ws

# 1. 启动沙箱进程（demo 配置已关鉴权）
light-sandbox -f /etc/light-sandbox/sandbox.yaml &
SANDBOX_PID=$!

cleanup() {
  if kill -0 "$SANDBOX_PID" 2>/dev/null; then
    kill "$SANDBOX_PID" 2>/dev/null || true
    wait "$SANDBOX_PID" 2>/dev/null || true
  fi
}
trap cleanup EXIT INT TERM

# 2. 等待 HTTP 就绪，避免 nginx 先起来时健康检查失败
for _ in $(seq 1 50); do
  if curl -sf "http://127.0.0.1:8888/api/v1/health" >/dev/null 2>&1; then
    break
  fi
  if ! kill -0 "$SANDBOX_PID" 2>/dev/null; then
    echo "light-sandbox 进程已退出" >&2
    exit 1
  fi
  sleep 0.2
done

# 3. 前台 nginx
exec nginx -g 'daemon off;'
