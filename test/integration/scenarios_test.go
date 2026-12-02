//go:build linux

package integration_test

import (
	"strings"
	"testing"
)

// 常用运行场景：stdin、多文件、编译失败、TLE/MLE/OLE、Accepted
func TestCommonRunScenarios(t *testing.T) {
	t.Run("stdin_ac", func(t *testing.T) {
		body := pyHTTP("a,b=map(int,input().split())\nprint(a+b)\n", limitsOK())
		body["stdin"] = "3 5\n"
		res := httpRun(t, body)
		if res.Status != "Accepted" || !strings.Contains(lastStdout(res), "8") {
			t.Fatalf("status=%s out=%q err=%q", res.Status, lastStdout(res), lastStderr(res))
		}
	})

	t.Run("multifile_c", func(t *testing.T) {
		body := cHTTP("#include \"add.h\"\n#include <stdio.h>\nint main(){printf(\"%d\\n\", add(2,3));}\n", limitsOK())
		body["files"] = []map[string]any{
			{"path": "main.c", "content": "#include \"add.h\"\n#include <stdio.h>\nint main(){printf(\"%d\\n\", add(2,3));}\n"},
			{"path": "add.h", "content": "static inline int add(int a,int b){return a+b;}\n"},
		}
		res := httpRun(t, body)
		if res.Status != "Accepted" || !strings.Contains(lastStdout(res), "5") {
			t.Fatalf("status=%s out=%q err=%q msg=%q", res.Status, lastStdout(res), lastStderr(res), res.Message)
		}
	})

	t.Run("compile_error", func(t *testing.T) {
		res := httpRun(t, cppHTTP("int main(){ return missing; }\n", limitsOK()))
		if res.Status != "NonZeroExit" {
			t.Fatalf("期望编译失败 NonZeroExit, got %s msg=%q", res.Status, res.Message)
		}
		if res.Message != "编译失败" {
			t.Fatalf("msg=%q", res.Message)
		}
	})

	t.Run("output_passthrough", func(t *testing.T) {
		res := httpRun(t, pyHTTP("print(41)\n", limitsOK()))
		if res.Status != "Accepted" {
			t.Fatalf("沙箱只负责运行，对错由业务判定: %s", res.Status)
		}
		if strings.TrimSpace(lastStdout(res)) != "41" {
			t.Fatalf("stdout=%q", lastStdout(res))
		}
	})

	t.Run("tle", func(t *testing.T) {
		res := httpRun(t, pyHTTP("while True:\n pass\n", map[string]any{"cpu_ms": 200, "clock_ms": 2000, "memory_kb": 65536, "output_kb": 256, "proc": 16}))
		if res.Status != "TimeLimitExceeded" {
			t.Fatalf("got %s", res.Status)
		}
	})

	t.Run("mle", func(t *testing.T) {
		res := httpRun(t, pyHTTP("a=[]\nwhile True:\n a.append(bytearray(256*1024))\n", map[string]any{"cpu_ms": 2000, "clock_ms": 4000, "memory_kb": 8192, "output_kb": 256, "proc": 16}))
		if res.Status != "MemoryLimitExceeded" {
			t.Fatalf("got %s mem=%d oom=%v", res.Status, lastMemKb(res), lastOOM(res))
		}
	})

	t.Run("ole", func(t *testing.T) {
		res := httpRun(t, pyHTTP("print('x'*20000)\n", map[string]any{"cpu_ms": 1000, "clock_ms": 2000, "memory_kb": 65536, "output_kb": 1, "proc": 16}))
		if res.Status != "OutputLimitExceeded" {
			t.Fatalf("got %s", res.Status)
		}
	})
}
