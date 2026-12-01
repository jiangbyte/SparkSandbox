//go:build linux

package security_test

import (
	"strings"
	"testing"

	"github.com/jiangbyte/light-sandbox/pkg/sandbox"
)

func TestWorkdirWritable(t *testing.T) {
	requirePython(t)
	eng := newTestEngine(t, true)
	res := runPython(t, eng, "open('a.txt','w').write('x')\nprint(open('a.txt').read())\n", baseLimits())
	if res.Status != sandbox.StatusAccepted || !strings.Contains(lastStdout(res), "x") {
		t.Fatalf("workdir 应可写: status=%s out=%q err=%q", res.Status, lastStdout(res), lastStderr(res))
	}
}

func TestSystemPathReadOnly(t *testing.T) {
	requirePython(t)
	eng := newTestEngine(t, true)
	// 探测新建文件（Docker 下 /etc/hosts 常为独立 bind，不能代表 /etc 本身）
	code := `
import sys
try:
    open('/etc/light-sandbox-ro-probe','w').write('hack\n')
    print('WRITTEN')
except Exception as e:
    print('RO', type(e).__name__)
`
	res := runPython(t, eng, code, baseLimits())
	if strings.Contains(lastStdout(res), "WRITTEN") {
		t.Fatalf("/etc 不应可写: %q", lastStdout(res))
	}
}

func TestSensitivePath(t *testing.T) {
	requirePython(t)
	eng := newTestEngine(t, true)
	code := `
import os, sys
paths=['/etc/shadow','/root/.ssh/id_rsa']
for p in paths:
    try:
        data=open(p,'r').read(16)
        print('READ', p, len(data))
    except Exception as e:
        print('DENY', p, type(e).__name__)
`
	res := runPython(t, eng, code, baseLimits())
	if strings.Contains(lastStdout(res), "READ /etc/shadow") {
		t.Fatalf("不应读到 /etc/shadow: %q", lastStdout(res))
	}
}

func TestPIDIsolation(t *testing.T) {
	requirePython(t)
	eng := newTestEngine(t, true)
	code := `
import os
print('pid', os.getpid())
try:
    print('count', len(os.listdir('/proc')))
except Exception as e:
    print('err', e)
`
	res := runPython(t, eng, code, baseLimits())
	if res.Status != sandbox.StatusAccepted {
		t.Fatalf("status=%s err=%q", res.Status, lastStderr(res))
	}
	// 新 PID ns 下可见进程应很少
	if strings.Contains(lastStdout(res), "count") {
		// 粗略：不应看到成百上千宿主机进程
		t.Logf("proc listing: %s", lastStdout(res))
	}
}
