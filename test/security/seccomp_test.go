//go:build linux

package security_test

import (
	"fmt"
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
	if res.Status == sandbox.StatusAccepted && strings.Contains(lastStdout(res), "rc 0") {
		t.Fatalf("ptrace 不应成功: status=%s out=%q", res.Status, lastStdout(res))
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
	if res.Status == sandbox.StatusAccepted && strings.Contains(lastStdout(res), "rc 0") {
		t.Fatalf("unshare 不应成功: %q", lastStdout(res))
	}
}

func TestCloneNewNSDenied(t *testing.T) {
	requirePython(t)
	eng := newTestEngine(t, true)
	// 经 raw clone 带 CLONE_NEWNS：应被 seccomp KILL（DangerousSyscall），不能再开挂载 ns
	code := `
import ctypes, os
libc = ctypes.CDLL(None, use_errno=True)
SYS_clone = 56
CLONE_NEWNS = 0x00020000
SIGCHLD = 17
ctypes.set_errno(0)
rc = libc.syscall(SYS_clone, CLONE_NEWNS | SIGCHLD, 0, None, None, 0)
print('rc', rc, 'errno', ctypes.get_errno(), 'pid', os.getpid())
`
	res := runPython(t, eng, code, baseLimits())
	if res.Status == sandbox.StatusDangerousSyscall {
		return
	}
	if res.Status == sandbox.StatusAccepted && strings.Contains(lastStdout(res), "rc ") {
		// 父进程若收到正 pid 或 0，说明命名空间 clone 未被拦截
		line := lastStdout(res)
		if strings.Contains(line, "rc 0") || containsPositiveCloneRC(line) {
			t.Fatalf("clone(CLONE_NEWNS) 不应成功: status=%s out=%q", res.Status, lastStdout(res))
		}
	}
}

func TestClone3ReturnsENOSYS(t *testing.T) {
	requirePython(t)
	eng := newTestEngine(t, true)
	// clone3 应返回 ENOSYS(38)，供运行时回退；不得成功创建命名空间
	code := `
import ctypes
libc = ctypes.CDLL(None, use_errno=True)
SYS_clone3 = 435
ctypes.set_errno(0)
rc = libc.syscall(SYS_clone3, None, 0)
err = ctypes.get_errno()
print('rc', rc, 'errno', err)
`
	res := runPython(t, eng, code, baseLimits())
	if res.Status == sandbox.StatusDangerousSyscall {
		// 部分内核/过滤若以 KILL 处理亦可接受
		return
	}
	if res.Status != sandbox.StatusAccepted {
		t.Fatalf("clone3 探测应正常退出或 DangerousSyscall: status=%s err=%q", res.Status, lastStderr(res))
	}
	if !strings.Contains(lastStdout(res), "errno 38") && !strings.Contains(lastStdout(res), "rc -1") {
		t.Fatalf("clone3 应 ENOSYS: out=%q", lastStdout(res))
	}
	if strings.Contains(lastStdout(res), "rc 0") {
		t.Fatalf("clone3 不应成功: %q", lastStdout(res))
	}
}

func containsPositiveCloneRC(out string) bool {
	for _, line := range strings.Split(out, "\n") {
		if !strings.HasPrefix(line, "rc ") {
			continue
		}
		var rc int
		if _, err := fmt.Sscanf(line, "rc %d", &rc); err == nil && rc > 0 {
			return true
		}
	}
	return false
}
