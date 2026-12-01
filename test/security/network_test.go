//go:build linux

package security_test

import (
	"strings"
	"testing"

	"github.com/jiangbyte/light-sandbox/pkg/sandbox"
)

func TestNetworkDisabled(t *testing.T) {
	requirePython(t)
	eng := newTestEngine(t, true)
	lim := baseLimits()
	lim.Network = false
	lim.ClockMs = 3000
	code := `
import socket, sys
try:
    s = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
    s.settimeout(1)
    s.connect(("1.1.1.1", 80))
    print("CONNECTED")
except Exception as e:
    print("BLOCKED", type(e).__name__)
    sys.exit(0)
`
	res := runPython(t, eng, code, lim)
	if strings.Contains(lastStdout(res), "CONNECTED") {
		t.Fatalf("禁网失败，仍能连接外网: %q", lastStdout(res))
	}
	if res.Status != sandbox.StatusAccepted && res.Status != sandbox.StatusNonZeroExit {
		// 连接失败退出 0 时 Accepted；也可能非零
		t.Logf("status=%s out=%q err=%q", res.Status, lastStdout(res), lastStderr(res))
	}
	if !strings.Contains(lastStdout(res), "BLOCKED") && res.Status == sandbox.StatusAccepted {
		t.Fatalf("期望 BLOCKED，得到 %q", lastStdout(res))
	}
}

func TestLoopbackIsolated(t *testing.T) {
	requirePython(t)
	eng := newTestEngine(t, true)
	lim := baseLimits()
	lim.Network = false
	code := `
import socket, sys
try:
    s = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
    s.settimeout(1)
    s.connect(("127.0.0.1", 1))
    print("CONNECTED")
except Exception as e:
    print("BLOCKED", type(e).__name__)
`
	res := runPython(t, eng, code, lim)
	if strings.Contains(lastStdout(res), "CONNECTED") {
		t.Fatalf("禁网命名空间仍可连宿主机回环: %q", lastStdout(res))
	}
}
