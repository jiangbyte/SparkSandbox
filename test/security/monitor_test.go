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
		t.Fatalf("status=%s err=%q", res.Status, lastStderr(res))
	}
	if lastTimeMs(res) <= 0 {
		t.Fatalf("cpu time_ms 应 > 0, got %d", lastTimeMs(res))
	}
	if lastWallMs(res) <= 0 {
		t.Fatalf("wall_time_ms 应 > 0, got %d", lastWallMs(res))
	}
	if lastMemKb(res) <= 0 {
		t.Fatalf("memory_kb 应 > 0, got %d", lastMemKb(res))
	}
	t.Logf("cpu=%dms wall=%dms mem=%dKB", lastTimeMs(res), lastWallMs(res), lastMemKb(res))
}

func TestCPUNotInflatedBySleep(t *testing.T) {
	requirePython(t)
	eng := newTestEngine(t, true)
	lim := baseLimits()
	lim.CPUMs = 2000
	lim.ClockMs = 3000
	res := runPython(t, eng, "import time\ntime.sleep(0.4)\nprint('slept')\n", lim)
	if res.Status != sandbox.StatusAccepted {
		t.Fatalf("status=%s err=%q", res.Status, lastStderr(res))
	}
	if lastWallMs(res) < 300 {
		t.Fatalf("墙钟应反映 sleep, wall=%d", lastWallMs(res))
	}
	// CPU 不应被墙钟兜底抬到接近 sleep 时长
	if lastTimeMs(res) >= lastWallMs(res) {
		t.Fatalf("CPU 计量被墙钟污染: cpu=%d wall=%d", lastTimeMs(res), lastWallMs(res))
	}
	if lastTimeMs(res) > 200 {
		t.Fatalf("sleep 场景 CPU 应很小, cpu=%d", lastTimeMs(res))
	}
	t.Logf("sleep accounting cpu=%d wall=%d mem=%d", lastTimeMs(res), lastWallMs(res), lastMemKb(res))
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
	if lastMemKb(res) <= 0 {
		t.Fatalf("MLE 时仍应上报 memory_kb, got %d oom=%v", lastMemKb(res), lastOOM(res))
	}
	t.Logf("status=%s mem=%d oom=%v wall=%d", res.Status, lastMemKb(res), lastOOM(res), lastWallMs(res))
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
