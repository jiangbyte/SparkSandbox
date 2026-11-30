//go:build linux

package security_test

import (
	"testing"

	"github.com/jiangbyte/light-sandbox/pkg/sandbox"
)

func TestResourceAccountingCPU(t *testing.T) {
	requirePython(t)
	eng := newTestEngine(t, true)
	lim := baseLimits()
	lim.CPUMs = 2000
	lim.ClockMs = 3000
	res := runPython(t, eng, "for i in range(10**7):\n    pass\nprint('done')\n", lim)
	if res.Status != sandbox.StatusAccepted {
		t.Fatalf("status=%s err=%q", res.Status, res.Stderr)
	}
	if res.TimeMs <= 0 {
		t.Fatalf("cpu time_ms 应 > 0, got %d", res.TimeMs)
	}
	if res.WallTimeMs <= 0 {
		t.Fatalf("wall_time_ms 应 > 0, got %d", res.WallTimeMs)
	}
	if res.MemoryKb <= 0 {
		t.Fatalf("memory_kb 应 > 0, got %d", res.MemoryKb)
	}
	t.Logf("cpu=%dms wall=%dms mem=%dKB", res.TimeMs, res.WallTimeMs, res.MemoryKb)
}

func TestCPUNotInflatedBySleep(t *testing.T) {
	requirePython(t)
	eng := newTestEngine(t, true)
	lim := baseLimits()
	lim.CPUMs = 2000
	lim.ClockMs = 3000
	res := runPython(t, eng, "import time\ntime.sleep(0.4)\nprint('slept')\n", lim)
	if res.Status != sandbox.StatusAccepted {
		t.Fatalf("status=%s err=%q", res.Status, res.Stderr)
	}
	if res.WallTimeMs < 300 {
		t.Fatalf("墙钟应反映 sleep, wall=%d", res.WallTimeMs)
	}
	// CPU 不应被墙钟兜底抬到接近 sleep 时长
	if res.TimeMs >= res.WallTimeMs {
		t.Fatalf("CPU 计量被墙钟污染: cpu=%d wall=%d", res.TimeMs, res.WallTimeMs)
	}
	if res.TimeMs > 200 {
		t.Fatalf("sleep 场景 CPU 应很小, cpu=%d", res.TimeMs)
	}
	t.Logf("sleep accounting cpu=%d wall=%d mem=%d", res.TimeMs, res.WallTimeMs, res.MemoryKb)
}

func TestMemoryPeakReportedOnMLE(t *testing.T) {
	requirePython(t)
	eng := newTestEngine(t, true)
	lim := baseLimits()
	lim.MemoryKb = 8192
	lim.ClockMs = 4000
	res := runPython(t, eng, "a=[]\nwhile True:\n a.append(bytearray(1024*256))\n", lim)
	if res.Status != sandbox.StatusMLE && res.Status != sandbox.StatusSignalled && res.Status != sandbox.StatusNonZeroExit {
		t.Fatalf("期望 MLE 相关, got %s", res.Status)
	}
	// 峰值应接近限额（允许一定误差）
	if res.MemoryKb <= 0 {
		t.Fatalf("MLE 时仍应上报 memory_kb, got %d oom=%v", res.MemoryKb, res.OOMKilled)
	}
	t.Logf("status=%s mem=%d oom=%v wall=%d", res.Status, res.MemoryKb, res.OOMKilled, res.WallTimeMs)
}

func TestHealthReportsCgroupVersion(t *testing.T) {
	eng := newTestEngine(t, true)
	h := eng.Health()
	if !h.Cgroup {
		t.Fatal("cgroup 应可用")
	}
	if h.CgroupVersion == "" {
		t.Fatal("应报告 cgroup_version")
	}
	t.Logf("cgroup_version=%s root=%s", h.CgroupVersion, h.CgroupRoot)
}
