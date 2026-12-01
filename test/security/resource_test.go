//go:build linux

package security_test

import (
	"strings"
	"testing"

	"github.com/jiangbyte/light-sandbox/pkg/sandbox"
)

func TestAcceptedHello(t *testing.T) {
	requirePython(t)
	eng := newTestEngine(t, true)
	res := runPython(t, eng, "print('ok')\n", baseLimits())
	if res.Status != sandbox.StatusAccepted {
		t.Fatalf("status=%s stderr=%q msg=%q", res.Status, lastStderr(res), res.Message)
	}
	if !strings.Contains(lastStdout(res), "ok") {
		t.Fatalf("stdout=%q", lastStdout(res))
	}
	if lastMemKb(res) <= 0 {
		t.Fatalf("memory_kb should > 0, got %d", lastMemKb(res))
	}
}

func TestCPUTimeout(t *testing.T) {
	requirePython(t)
	eng := newTestEngine(t, true)
	lim := baseLimits()
	lim.CPUMs = 200
	lim.ClockMs = 1500
	res := runPython(t, eng, "while True:\n    pass\n", lim)
	if res.Status != sandbox.StatusTLE {
		t.Fatalf("期望 TLE，得到 %s msg=%q stderr=%q", res.Status, res.Message, lastStderr(res))
	}
}

func TestClockTimeout(t *testing.T) {
	requirePython(t)
	eng := newTestEngine(t, true)
	lim := baseLimits()
	lim.CPUMs = 5000
	lim.ClockMs = 500
	res := runPython(t, eng, "import time\ntime.sleep(5)\n", lim)
	if res.Status != sandbox.StatusTLE {
		t.Fatalf("期望 TLE，得到 %s msg=%q", res.Status, res.Message)
	}
}

func TestMemoryLimit(t *testing.T) {
	requirePython(t)
	eng := newTestEngine(t, true)
	lim := baseLimits()
	lim.MemoryKb = 8192 // 8MB
	lim.ClockMs = 3000
	res := runPython(t, eng, "a=[]\nwhile True:\n    a.append('x'*10**6)\n", lim)
	if res.Status != sandbox.StatusMLE && res.Status != sandbox.StatusSignalled && res.Status != sandbox.StatusNonZeroExit {
		t.Fatalf("期望内存受限相关状态，得到 %s msg=%q stderr=%q mem=%d", res.Status, res.Message, lastStderr(res), lastMemKb(res))
	}
	// 不应拖死宿主机：至少在限额附近被拦
	if res.Status == sandbox.StatusAccepted {
		t.Fatal("内存炸弹不应 Accepted")
	}
}

func TestOutputLimit(t *testing.T) {
	requirePython(t)
	eng := newTestEngine(t, true)
	lim := baseLimits()
	lim.OutputKb = 1 // 1KB
	res := runPython(t, eng, "print('A'*100000)\n", lim)
	if res.Status != sandbox.StatusOLE {
		t.Fatalf("期望 OLE，得到 %s out_len=%d", res.Status, len(lastStdout(res)))
	}
	if len(lastStdout(res)) > 2048 {
		t.Fatalf("输出收集过长: %d", len(lastStdout(res)))
	}
}

func TestProcLimit(t *testing.T) {
	requirePython(t)
	eng := newTestEngine(t, true)
	lim := baseLimits()
	lim.Proc = 2
	lim.ClockMs = 2000
	// 尝试大量 fork；期望被挡住而非 Accepted 无限繁殖
	code := `
import os, sys
ok = 0
for i in range(50):
    try:
        pid = os.fork()
        if pid == 0:
            os._exit(0)
        ok += 1
    except OSError:
        print('blocked', ok)
        sys.exit(0)
print('spawned', ok)
`
	res := runPython(t, eng, code, lim)
	if res.Status == sandbox.StatusAccepted && strings.Contains(lastStdout(res), "spawned 50") {
		t.Fatalf("进程数限制未生效: %q", lastStdout(res))
	}
}
