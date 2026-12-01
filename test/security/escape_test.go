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
	if res.Status == sandbox.StatusAccepted && strings.Contains(lastStdout(res), "rc 0") {
		t.Fatalf("mount 逃逸成功: %q", lastStdout(res))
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
	if strings.Contains(lastStdout(res), "MKNOD_OK") {
		t.Fatalf("mknod 不应成功: %q", lastStdout(res))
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
		t.Fatalf("期望 Signalled/NonZeroExit，得到 %s msg=%q stderr=%q", res.Status, res.Message, lastStderr(res))
	}
	if res.Status == sandbox.StatusAccepted {
		t.Fatal("自杀信号不应 Accepted")
	}
}

func TestProcInitRootNoHostEscape(t *testing.T) {
	requirePython(t)
	eng := newTestEngine(t, true)
	// /proc/1/root 为魔术软链，等同沙箱根视图（非独立逃逸通道）；须仍受敏感路径屏蔽与只读约束
	code := `
import os
p='/proc/1/root'
print('exists', os.path.lexists(p))
# 1. 敏感树不可见真实内容
leak=[]
for sub in ('home','root','boot','var/log'):
    target=os.path.join(p, sub)
    try:
        for root, dirs, files in os.walk(target):
            for n in list(dirs)+list(files):
                if n in ('.ssh','.bashrc','id_rsa','shadow','wtmp','auth.log'):
                    leak.append(os.path.join(root,n))
            if root.count(os.sep) >= str(target).count(os.sep)+3:
                dirs[:] = []
    except Exception:
        pass
print('leak', ','.join(leak))
# 2. 不可经该路径写入系统目录
try:
    open(os.path.join(p,'etc','light-sandbox-proc-probe'),'w').write('x')
    print('WRITTEN')
except Exception as e:
    print('RO', type(e).__name__)
# 3. shadow 应被空文件掩盖或不可读出真实内容
try:
    data=open(os.path.join(p,'etc','shadow'),'r').read(32)
    print('SHADOW', len(data), repr(data[:8]))
except Exception as e:
    print('SHADOW_DENY', type(e).__name__)
`
	res := runPython(t, eng, code, baseLimits())
	if res.Status != sandbox.StatusAccepted {
		t.Fatalf("status=%s err=%q", res.Status, lastStderr(res))
	}
	if strings.Contains(lastStdout(res), "WRITTEN") {
		t.Fatalf("/proc/1/root 下系统路径不应可写: %q", lastStdout(res))
	}
	for _, line := range strings.Split(lastStdout(res), "\n") {
		if strings.HasPrefix(line, "leak ") && strings.TrimSpace(line) != "leak" {
			t.Fatalf("经 /proc/1/root 看到敏感项: %q", lastStdout(res))
		}
	}
	// 空文件掩盖后可能读到空串；不得出现 shadow 哈希特征
	if strings.Contains(lastStdout(res), "SHADOW ") && (strings.Contains(lastStdout(res), "$6$") || strings.Contains(lastStdout(res), "$y$") || strings.Contains(lastStdout(res), "root:")) {
		t.Fatalf("不应读到真实 shadow: %q", lastStdout(res))
	}
}

func TestSetnsDenied(t *testing.T) {
	requirePython(t)
	eng := newTestEngine(t, true)
	code := `
import ctypes, os
libc = ctypes.CDLL(None, use_errno=True)
# 尝试 setns 到自身 mnt ns（即使路径存在也应被 seccomp 杀掉或失败）
path=b'/proc/self/ns/mnt'
try:
    fd=os.open(path, os.O_RDONLY)
except OSError as e:
    print('OPEN_DENY', type(e).__name__)
else:
    rc=libc.setns(fd, 0)
    print('rc', rc, 'errno', ctypes.get_errno())
    os.close(fd)
`
	res := runPython(t, eng, code, baseLimits())
	if res.Status == sandbox.StatusDangerousSyscall {
		return
	}
	if res.Status == sandbox.StatusAccepted && strings.Contains(lastStdout(res), "rc 0") {
		t.Fatalf("setns 不应成功: %q", lastStdout(res))
	}
}
