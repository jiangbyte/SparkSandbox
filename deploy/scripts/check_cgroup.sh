#!/usr/bin/env bash
set -euo pipefail

echo "== light-sandbox cgroup 自检 =="
if [[ "$(uname -s)" != "Linux" ]]; then
  echo "FAIL: 需要 Linux"
  exit 1
fi

ver="unknown"
if [[ -f /sys/fs/cgroup/cgroup.controllers ]]; then
  ver="v2"
  if [[ -f /sys/fs/cgroup/memory/memory.limit_in_bytes ]]; then
    ver="hybrid"
  fi
elif [[ -f /sys/fs/cgroup/memory/memory.limit_in_bytes ]]; then
  ver="v1"
else
  echo "FAIL: 未检测到 cgroup v1/v2"
  exit 1
fi
echo "detected: $ver"

if [[ "$ver" == "v2" || "$ver" == "hybrid" ]]; then
  echo "v2 controllers: $(cat /sys/fs/cgroup/cgroup.controllers)"
  self="$(awk -F: '$1=="0" {print $3}' /proc/self/cgroup)"
  echo "self cgroup: $self"
  parent="/sys/fs/cgroup$(dirname "$self")"
  root="$parent/light-sandbox"
  mkdir -p "$root" || { echo "FAIL: 无法创建 $root"; exit 1; }
  probe="$root/.probe-$$"
  mkdir -p "$probe"
  if ! echo max >"$probe/memory.max" 2>/dev/null; then
    echo "+memory +pids" >"$root/cgroup.subtree_control" 2>/dev/null || true
    mkdir -p "$probe"
    if ! echo max >"$probe/memory.max" 2>/dev/null; then
      echo "FAIL: 无法写入 memory.max"
      rmdir "$probe" 2>/dev/null || true
      exit 1
    fi
  fi
  rmdir "$probe" 2>/dev/null || true
  echo "OK: cgroup v2 可写 root=$root"
fi

if [[ "$ver" == "v1" || "$ver" == "hybrid" ]]; then
  ok=0
  for c in memory cpu cpuacct pids "cpu,cpuacct"; do
    base="/sys/fs/cgroup/$c"
    [[ -d "$base" ]] || continue
    root="$base/light-sandbox"
    if mkdir -p "$root" 2>/dev/null; then
      echo "OK: cgroup v1 可写 $root"
      ok=1
    fi
  done
  if [[ "$ver" == "v1" && "$ok" -eq 0 ]]; then
    echo "FAIL: cgroup v1 目录不可写"
    exit 1
  fi
fi

if unshare --user --map-root-user --net --pid --fork --mount-proc true 2>/dev/null; then
  echo "OK: user namespace 可用"
else
  echo "FAIL: user namespace 不可用"
  exit 1
fi

echo "全部通过"
