//go:build linux

package security_test

import (
	"strings"
	"testing"

	"github.com/jiangbyte/light-sandbox/pkg/sandbox"
)

func TestPtraceDenied(t *testing.T) {
	requirePython(t)
	eng := newTestEngine(t, true)
	code := `
import ctypes, sys
libc = ctypes.CDLL(None, use_errno=True)
PTRACE_TRACEME = 0
rc = libc.ptrace(PTRACE_TRACEME, 0, None, None)
err = ctypes.get_errno()
print('rc', rc, 'errno', err)
# 若进程被 seccomp KILL，可能看不到输出
`
	res := runPython(t, eng, code, baseLimits())
	if res.Status == sandbox.StatusDangerousSyscall {
		return
	}
	// 允许以 errno 失败（部分环境 RET_ERRNO 行为）或非零
	if res.Status == sandbox.StatusAccepted && strings.Contains(res.Stdout, "rc 0") {
		t.Fatalf("ptrace 不应成功: status=%s out=%q", res.Status, res.Stdout)
	}
}

func TestUnshareDenied(t *testing.T) {
	requirePython(t)
	eng := newTestEngine(t, true)
	code := `
import ctypes
libc = ctypes.CDLL(None, use_errno=True)
CLONE_NEWNS = 0x00020000
rc = libc.unshare(CLONE_NEWNS)
print('rc', rc, 'errno', ctypes.get_errno())
`
	res := runPython(t, eng, code, baseLimits())
	if res.Status == sandbox.StatusDangerousSyscall {
		return
	}
	if res.Status == sandbox.StatusAccepted && strings.Contains(res.Stdout, "rc 0") {
		t.Fatalf("unshare 不应成功: %q", res.Stdout)
	}
}
