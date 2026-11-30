//go:build linux

package security_test

import (
	"strings"
	"testing"

	"github.com/jiangbyte/light-sandbox/pkg/sandbox"
)

func TestMountEscapeBlocked(t *testing.T) {
	requirePython(t)
	eng := newTestEngine(t, true)
	code := `
import ctypes, sys
libc = ctypes.CDLL(None, use_errno=True)
MS_BIND=4096
rc = libc.mount(b'tmpfs', b'/mnt', b'tmpfs', 0, None)
print('rc', rc)
sys.exit(0 if rc != 0 else 1)
`
	res := runPython(t, eng, code, baseLimits())
	if res.Status == sandbox.StatusAccepted && strings.Contains(res.Stdout, "rc 0") {
		t.Fatalf("mount 逃逸成功: %q", res.Stdout)
	}
}

func TestNotPrivilegedRoot(t *testing.T) {
	requirePython(t)
	eng := newTestEngine(t, true)
	// user ns 内可能显示 uid 0，但无真实特权：写 /etc 应失败（上一用例）且 mknod 失败
	code := `
import os
print('uid', os.getuid())
try:
    os.mknod('devnode', 0o600 | 0o20000)
    print('MKNOD_OK')
except Exception as e:
    print('MKNOD_DENY', type(e).__name__)
`
	res := runPython(t, eng, code, baseLimits())
	if strings.Contains(res.Stdout, "MKNOD_OK") {
		t.Fatalf("mknod 不应成功: %q", res.Stdout)
	}
}

func TestSegfaultIsolated(t *testing.T) {
	eng := newTestEngine(t, false) // 无需 seccomp
	requirePython(t)
	code := `
import os
os.abort()
`
	res := runPython(t, eng, code, baseLimits())
	// Python 可能把信号转成非零退出，或直接 Signalled
	if res.Status != sandbox.StatusSignalled && res.Status != sandbox.StatusNonZeroExit {
		t.Fatalf("期望 Signalled/NonZeroExit，得到 %s msg=%q stderr=%q", res.Status, res.Message, res.Stderr)
	}
	if res.Status == sandbox.StatusAccepted {
		t.Fatal("自杀信号不应 Accepted")
	}
}
