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
		res := httpRun(t, map[string]any{
			"language": "python3",
			"code":     "a,b=map(int,input().split())\nprint(a+b)\n",
			"stdin":    "3 5\n",
			"limits":   limitsOK(),
		})
		if res.Status != "Accepted" || !strings.Contains(res.Stdout, "8") {
			t.Fatalf("status=%s out=%q err=%q", res.Status, res.Stdout, res.Stderr)
		}
	})

	t.Run("multifile_c", func(t *testing.T) {
		res := httpRun(t, map[string]any{
			"language": "c",
			"files": []map[string]any{
				{"path": "main.c", "content": "#include \"add.h\"\n#include <stdio.h>\nint main(){printf(\"%d\\n\", add(2,3));}\n"},
				{"path": "add.h", "content": "static inline int add(int a,int b){return a+b;}\n"},
			},
			"limits": limitsOK(),
		})
		if res.Status != "Accepted" || !strings.Contains(res.Stdout, "5") {
			t.Fatalf("status=%s out=%q err=%q msg=%q", res.Status, res.Stdout, res.Stderr, res.Message)
		}
	})

	t.Run("compile_error", func(t *testing.T) {
		res := httpRun(t, map[string]any{
			"language": "cpp",
			"code":     "int main(){ return missing; }\n",
			"limits":   limitsOK(),
		})
		if res.Status != "NonZeroExit" {
			t.Fatalf("期望编译失败 NonZeroExit, got %s msg=%q", res.Status, res.Message)
		}
		if res.Message != "编译失败" {
			t.Fatalf("msg=%q", res.Message)
		}
	})

	t.Run("wa_style_output", func(t *testing.T) {
		res := httpRun(t, map[string]any{
			"language": "python3",
			"code":     "print(41)\n",
			"limits":   limitsOK(),
		})
		if res.Status != "Accepted" {
			t.Fatalf("沙箱只负责运行，对错由评测端判: %s", res.Status)
		}
		if strings.TrimSpace(res.Stdout) != "41" {
			t.Fatalf("stdout=%q", res.Stdout)
		}
	})

	t.Run("tle", func(t *testing.T) {
		res := httpRun(t, map[string]any{
			"language": "python3",
			"code":     "while True:\n pass\n",
			"limits": map[string]any{"cpu_ms": 200, "clock_ms": 2000, "memory_kb": 65536, "output_kb": 256, "proc": 16},
		})
		if res.Status != "TimeLimitExceeded" {
			t.Fatalf("got %s", res.Status)
		}
	})

	t.Run("mle", func(t *testing.T) {
		res := httpRun(t, map[string]any{
			"language": "python3",
			"code":     "a=[]\nwhile True:\n a.append(bytearray(256*1024))\n",
			"limits": map[string]any{"cpu_ms": 2000, "clock_ms": 4000, "memory_kb": 8192, "output_kb": 256, "proc": 16},
		})
		if res.Status != "MemoryLimitExceeded" {
			t.Fatalf("got %s mem=%d oom=%v", res.Status, res.MemoryKb, res.OomKilled)
		}
	})

	t.Run("ole", func(t *testing.T) {
		res := httpRun(t, map[string]any{
			"language": "python3",
			"code":     "print('x'*20000)\n",
			"limits": map[string]any{"cpu_ms": 1000, "clock_ms": 2000, "memory_kb": 65536, "output_kb": 1, "proc": 16},
		})
		if res.Status != "OutputLimitExceeded" {
			t.Fatalf("got %s", res.Status)
		}
	})
}

// LLM 常用：解释器式执行、多文件项目、禁网、工作区写文件、异步任务
func TestLLMCommonScenarios(t *testing.T) {
	t.Run("interpreter_python", func(t *testing.T) {
		res := httpRun(t, map[string]any{
			"language": "python3",
			"code": `
def fib(n):
    a,b=0,1
    for _ in range(n):
        a,b=b,a+b
    return a
print(fib(10))
print(sum(range(100)))
`,
			"limits": limitsOK(),
		})
		if res.Status != "Accepted" {
			t.Fatalf("status=%s err=%q", res.Status, res.Stderr)
		}
		if !strings.Contains(res.Stdout, "55") || !strings.Contains(res.Stdout, "4950") {
			t.Fatalf("stdout=%q", res.Stdout)
		}
	})

	t.Run("workspace_files", func(t *testing.T) {
		res := httpRun(t, map[string]any{
			"language": "python3",
			"files": []map[string]any{
				{"path": "data.txt", "content": "hello llm\n"},
				{"path": "main.py", "content": "print(open('data.txt').read().strip().upper())\n"},
			},
			"limits": limitsOK(),
		})
		if res.Status != "Accepted" || !strings.Contains(res.Stdout, "HELLO LLM") {
			t.Fatalf("status=%s out=%q err=%q", res.Status, res.Stdout, res.Stderr)
		}
	})

	t.Run("no_network", func(t *testing.T) {
		res := httpRun(t, map[string]any{
			"language": "python3",
			"code": `
import socket
try:
    socket.create_connection(('1.1.1.1', 80), timeout=1)
    print('NET_OK')
except Exception as e:
    print('NET_DENY', type(e).__name__)
`,
			"limits": limitsOK(),
		})
		if res.Status != "Accepted" {
			t.Fatalf("status=%s err=%q", res.Status, res.Stderr)
		}
		if strings.Contains(res.Stdout, "NET_OK") {
			t.Fatalf("默认应禁网: %q", res.Stdout)
		}
	})

	t.Run("go_snippet", func(t *testing.T) {
		res := httpRun(t, map[string]any{
			"language": "go",
			"code":     "package main\nimport \"fmt\"\nfunc main(){fmt.Println(\"llm-go\")}\n",
			"limits":   limitsGo(),
		})
		if res.Status != "Accepted" || !strings.Contains(res.Stdout, "llm-go") {
			t.Fatalf("status=%s out=%q err=%q msg=%q cpu=%d wall=%d", res.Status, res.Stdout, res.Stderr, res.Message, res.TimeMs, res.WallTimeMs)
		}
	})

	t.Run("async_task", func(t *testing.T) {
		cli := grpcClient(t)
		ctx := context.Background()
		sub, err := cli.Submit(ctx, &pb.SubmitRequest{
			Language: "python3",
			Code:     "print('async-llm')\n",
			Limits:   &pb.Limits{CpuMs: 3000, ClockMs: 5000, MemoryKb: 65536, OutputKb: 256, Proc: 32},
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
				if got.Result == nil || !strings.Contains(got.Result.Stdout, "async-llm") {
					t.Fatalf("async: %+v", got)
				}
				return
			}
			time.Sleep(40 * time.Millisecond)
		}
		t.Fatal("async timeout")
	})
}
