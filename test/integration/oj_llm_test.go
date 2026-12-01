//go:build linux

package integration_test

import (
	"context"
	"strings"
	"testing"
	"time"

	pb "github.com/jiangbyte/light-sandbox/pb"
)

// OJ 常用：stdin、多文件、编译失败、TLE/MLE/OLE、Accepted
func TestOJCommonScenarios(t *testing.T) {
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

	t.Run("wa_style_output", func(t *testing.T) {
		res := httpRun(t, pyHTTP("print(41)\n", limitsOK()))
		if res.Status != "Accepted" {
			t.Fatalf("沙箱只负责运行，对错由评测端判: %s", res.Status)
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

// LLM 常用：解释器式执行、多文件项目、禁网、工作区写文件、异步任务
func TestLLMCommonScenarios(t *testing.T) {
	t.Run("interpreter_python", func(t *testing.T) {
		res := httpRun(t, pyHTTP(`
def fib(n):
    a,b=0,1
    for _ in range(n):
        a,b=b,a+b
    return a
print(fib(10))
print(sum(range(100)))
`, limitsOK()))
		if res.Status != "Accepted" {
			t.Fatalf("status=%s err=%q", res.Status, lastStderr(res))
		}
		if !strings.Contains(lastStdout(res), "55") || !strings.Contains(lastStdout(res), "4950") {
			t.Fatalf("stdout=%q", lastStdout(res))
		}
	})

	t.Run("workspace_files", func(t *testing.T) {
		body := pyHTTP("print(open('data.txt').read().strip().upper())\n", limitsOK())
		body["files"] = []map[string]any{
			{"path": "data.txt", "content": "hello llm\n"},
			{"path": "main.py", "content": "print(open('data.txt').read().strip().upper())\n"},
		}
		res := httpRun(t, body)
		if res.Status != "Accepted" || !strings.Contains(lastStdout(res), "HELLO LLM") {
			t.Fatalf("status=%s out=%q err=%q", res.Status, lastStdout(res), lastStderr(res))
		}
	})

	t.Run("no_network", func(t *testing.T) {
		res := httpRun(t, pyHTTP(`
import socket
try:
    socket.create_connection(('1.1.1.1', 80), timeout=1)
    print('NET_OK')
except Exception as e:
    print('NET_DENY', type(e).__name__)
`, limitsOK()))
		if res.Status != "Accepted" {
			t.Fatalf("status=%s err=%q", res.Status, lastStderr(res))
		}
		if strings.Contains(lastStdout(res), "NET_OK") {
			t.Fatalf("默认应禁网: %q", lastStdout(res))
		}
	})

	t.Run("go_snippet", func(t *testing.T) {
		res := httpRun(t, goHTTP("package main\nimport \"fmt\"\nfunc main(){fmt.Println(\"llm-go\")}\n", limitsGo()))
		if res.Status != "Accepted" || !strings.Contains(lastStdout(res), "llm-go") {
			t.Fatalf("status=%s out=%q err=%q msg=%q cpu=%d wall=%d", res.Status, lastStdout(res), lastStderr(res), res.Message, lastTimeMs(res), lastWallMs(res))
		}
	})

	t.Run("async_task", func(t *testing.T) {
		cli := grpcClient(t)
		ctx := context.Background()
		run := pyPB("print('async-llm')\n", map[string]any{"cpu_ms": 3000, "clock_ms": 5000, "memory_kb": 65536, "output_kb": 256, "proc": 32})
		sub, err := cli.Submit(ctx, &pb.SubmitRequest{
			Files: run.Files, Steps: run.Steps, Artifacts: run.Artifacts, Limits: run.Limits,
		})
		if err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(8 * time.Second)
		for time.Now().Before(deadline) {
			got, err := cli.GetTask(ctx, &pb.GetTaskRequest{Id: sub.TaskId})
			if err != nil {
				t.Fatal(err)
			}
			if got.State == "done" {
				if got.Result == nil || !strings.Contains(pbStdout(got.Result), "async-llm") {
					t.Fatalf("async: %+v", got)
				}
				return
			}
			time.Sleep(40 * time.Millisecond)
		}
		t.Fatal("async timeout")
	})
}
