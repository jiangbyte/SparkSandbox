//go:build linux

package integration_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jiangbyte/light-sandbox/pb"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
)

type envelope struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
}

type caseResp struct {
	Id         string `json:"id"`
	Status     string `json:"status"`
	ExitCode   int    `json:"exit_code"`
	TimeMs     int64  `json:"time_ms"`
	WallTimeMs int64  `json:"wall_time_ms"`
	MemoryKb   int64  `json:"memory_kb"`
	Stdout     string `json:"stdout"`
	Stderr     string `json:"stderr"`
	Message    string `json:"message"`
	OomKilled  bool   `json:"oom_killed"`
}

type runResp struct {
	Status     string     `json:"status"`
	ExitCode   int        `json:"exit_code"`
	TimeMs     int64      `json:"time_ms"`
	WallTimeMs int64      `json:"wall_time_ms"`
	MemoryKb   int64      `json:"memory_kb"`
	Stdout     string     `json:"stdout"`
	Stderr     string     `json:"stderr"`
	Message    string     `json:"message"`
	OomKilled  bool       `json:"oom_killed"`
	Cases      []caseResp `json:"cases"`
}

func TestMain(m *testing.M) {
	bin := os.Getenv("LIGHT_SANDBOX_BIN")
	if bin == "" {
		bin = filepath.Join("..", "..", "bin", "light-sandbox")
		if abs, err := filepath.Abs(bin); err == nil {
			bin = abs
		}
	}
	cfg := filepath.Join("..", "..", "etc", "sandbox.yaml")
	if abs, err := filepath.Abs(cfg); err == nil {
		cfg = abs
	}
	cmd := exec.Command(bin, "-f", cfg)
	cmd.Env = os.Environ()
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		fmt.Fprintf(os.Stderr, "start server: %v\n", err)
		os.Exit(1)
	}
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		resp, err := http.Get("http://127.0.0.1:8888/api/v1/health")
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == 200 {
				break
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	code := m.Run()
	_ = cmd.Process.Kill()
	_, _ = cmd.Process.Wait()
	os.Exit(code)
}

func httpRun(t *testing.T, body any) runResp {
	t.Helper()
	b, _ := json.Marshal(body)
	resp, err := http.Post("http://127.0.0.1:8888/api/v1/run", "application/json", bytes.NewReader(b))
	if err != nil {
		t.Fatalf("http: %v", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var env envelope
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatalf("decode envelope: %v body=%s", err, raw)
	}
	if env.Code != 0 {
		t.Fatalf("biz code=%d msg=%s body=%s", env.Code, env.Message, raw)
	}
	var out runResp
	if err := json.Unmarshal(env.Data, &out); err != nil {
		t.Fatalf("decode data: %v", err)
	}
	return out
}

func grpcClient(t *testing.T) pb.SandboxClient {
	t.Helper()
	conn, err := grpc.NewClient("127.0.0.1:8889", grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatalf("grpc dial: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return pb.NewSandboxClient(conn)
}

func limitsOK() map[string]any {
	return map[string]any{
		"cpu_ms": 10000, "clock_ms": 20000, "memory_kb": 512000,
		"output_kb": 1024, "proc": 128, "stack_kb": 65536, "file_size_kb": 65536,
	}
}

// limitsGo 冷编译 stdlib 的 CPU 累计较高，避免被 cgroup CPU 误判 TLE
func limitsGo() map[string]any {
	return map[string]any{
		"cpu_ms": 60000, "clock_ms": 90000, "memory_kb": 512000,
		"output_kb": 1024, "proc": 128, "stack_kb": 65536, "file_size_kb": 65536,
	}
}

func TestHTTPHealth(t *testing.T) {
	resp, err := http.Get("http://127.0.0.1:8888/api/v1/health")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if !strings.Contains(string(raw), `"ok":true`) {
		t.Fatalf("health: %s", raw)
	}
}

func TestHTTPLanguages(t *testing.T) {
	cases := []struct {
		lang string
		code string
		want string
	}{
		{"python3", "print(40+2)\n", "42"},
		{"c", "#include <stdio.h>\nint main(){printf(\"%d\\n\", 40+2);return 0;}\n", "42"},
		{"cpp", "#include <iostream>\nint main(){std::cout<<(40+2)<<std::endl;}\n", "42"},
		{"java", "public class Main{public static void main(String[] a){System.out.println(40+2);}}\n", "42"},
		{"go", "package main\nimport \"fmt\"\nfunc main(){fmt.Println(40+2)}\n", "42"},
	}
	for _, tc := range cases {
		t.Run(tc.lang, func(t *testing.T) {
			lim := limitsOK()
			if tc.lang == "go" {
				lim = limitsGo()
			}
			res := httpRun(t, map[string]any{
				"language": tc.lang,
				"code":     tc.code,
				"limits":   lim,
			})
			if res.Status != "Accepted" {
				t.Fatalf("status=%s stderr=%q msg=%q", res.Status, res.Stderr, res.Message)
			}
			if !strings.Contains(res.Stdout, tc.want) {
				t.Fatalf("stdout=%q want contains %q", res.Stdout, tc.want)
			}
			t.Logf("%s ok cpu=%d wall=%d mem=%d", tc.lang, res.TimeMs, res.WallTimeMs, res.MemoryKb)
		})
	}
}

func TestHTTPSecuritySuite(t *testing.T) {
	t.Run("cpu_tle", func(t *testing.T) {
		res := httpRun(t, map[string]any{
			"language": "python3",
			"code":     "while True:\n pass\n",
			"limits": map[string]any{"cpu_ms": 200, "clock_ms": 2000, "memory_kb": 65536, "output_kb": 256, "proc": 16},
		})
		if res.Status != "TimeLimitExceeded" {
			t.Fatalf("got %s", res.Status)
		}
	})
	t.Run("clock_tle", func(t *testing.T) {
		res := httpRun(t, map[string]any{
			"language": "python3",
			"code":     "import time\ntime.sleep(5)\n",
			"limits": map[string]any{"cpu_ms": 5000, "clock_ms": 400, "memory_kb": 65536, "output_kb": 256, "proc": 16},
		})
		if res.Status != "TimeLimitExceeded" {
			t.Fatalf("got %s", res.Status)
		}
	})
	t.Run("memory", func(t *testing.T) {
		res := httpRun(t, map[string]any{
			"language": "python3",
			"code":     "a=[]\nwhile True:\n a.append(bytearray(1024*256))\n",
			"limits": map[string]any{"cpu_ms": 3000, "clock_ms": 4000, "memory_kb": 8192, "output_kb": 256, "proc": 16},
		})
		if res.Status == "Accepted" {
			t.Fatal("memory bomb Accepted")
		}
		t.Logf("mem status=%s mem=%d oom=%v", res.Status, res.MemoryKb, res.OomKilled)
	})
	t.Run("output_ole", func(t *testing.T) {
		res := httpRun(t, map[string]any{
			"language": "python3",
			"code":     "print('A'*200000)\n",
			"limits": map[string]any{"cpu_ms": 2000, "clock_ms": 3000, "memory_kb": 65536, "output_kb": 1, "proc": 16},
		})
		if res.Status != "OutputLimitExceeded" {
			t.Fatalf("got %s len=%d", res.Status, len(res.Stdout))
		}
	})
	t.Run("network_denied", func(t *testing.T) {
		res := httpRun(t, map[string]any{
			"language": "python3",
			"code": `import socket
try:
 s=socket.create_connection(('1.1.1.1',80),1); print('CONNECTED')
except Exception as e:
 print('BLOCKED', type(e).__name__)
`,
			"limits": map[string]any{"cpu_ms": 2000, "clock_ms": 3000, "memory_kb": 65536, "output_kb": 256, "proc": 16, "network": false},
		})
		if strings.Contains(res.Stdout, "CONNECTED") {
			t.Fatalf("network leak: %q", res.Stdout)
		}
	})
	t.Run("fs_readonly", func(t *testing.T) {
		res := httpRun(t, map[string]any{
			"language": "python3",
			"code": `try:
 open('/etc/light-sandbox-ro-probe','w').write('x')
 print('WRITTEN')
except Exception as e:
 print('RO', type(e).__name__)
`,
			"limits": limitsOK(),
		})
		if strings.Contains(res.Stdout, "WRITTEN") {
			t.Fatalf("/etc writable: %q", res.Stdout)
		}
	})

	t.Run("escape_mount", func(t *testing.T) {
		res := httpRun(t, map[string]any{
			"language": "python3",
			"code": `import ctypes
libc=ctypes.CDLL(None, use_errno=True)
rc=libc.mount(b'tmpfs', b'/mnt', b'tmpfs', 0, None)
print('rc', rc)
`,
			"limits": limitsOK(),
		})
		if res.Status == "Accepted" && strings.Contains(res.Stdout, "rc 0") {
			t.Fatalf("mount escape: %q", res.Stdout)
		}
	})
	t.Run("seccomp_ptrace", func(t *testing.T) {
		res := httpRun(t, map[string]any{
			"language": "python3",
			"code": `import ctypes
libc=ctypes.CDLL(None, use_errno=True)
rc=libc.ptrace(0,0,None,None)
print('rc', rc, 'errno', ctypes.get_errno())
`,
			"limits": limitsOK(),
		})
		if res.Status == "Accepted" && strings.Contains(res.Stdout, "rc 0") {
			t.Fatalf("ptrace allowed: %s %q", res.Status, res.Stdout)
		}
	})
	t.Run("concurrency", func(t *testing.T) {
		ok := 0
		var mu sync.Mutex
		var cwg sync.WaitGroup
		errs := make([]string, 0)
		for i := 0; i < 8; i++ {
			cwg.Add(1)
			go func() {
				defer cwg.Done()
				b, _ := json.Marshal(map[string]any{
					"language": "python3",
					"code":     "print(1)\n",
					"limits":   limitsOK(),
				})
				resp, err := http.Post("http://127.0.0.1:8888/api/v1/run", "application/json", bytes.NewReader(b))
				if err != nil {
					mu.Lock()
					errs = append(errs, err.Error())
					mu.Unlock()
					return
				}
				raw, _ := io.ReadAll(resp.Body)
				_ = resp.Body.Close()
				var env envelope
				_ = json.Unmarshal(raw, &env)
				var out runResp
				_ = json.Unmarshal(env.Data, &out)
				if env.Code == 0 && out.Status == "Accepted" {
					mu.Lock()
					ok++
					mu.Unlock()
				} else if env.Code == 429 {
					// 繁忙可接受
					return
				} else {
					mu.Lock()
					errs = append(errs, string(raw))
					mu.Unlock()
				}
			}()
		}
		cwg.Wait()
		if ok == 0 {
			t.Fatalf("并发无成功请求 errs=%v", errs)
		}
		t.Logf("concurrency ok=%d errs=%d", ok, len(errs))
	})
}

func TestGRPCLanguagesAndSecurity(t *testing.T) {
	cli := grpcClient(t)
	ctx := context.Background()

	h, err := cli.Health(ctx, &pb.HealthRequest{})
	if err != nil || !h.Ok {
		t.Fatalf("grpc health: %v %+v", err, h)
	}

	langs := []struct {
		lang, code, want string
	}{
		{"python3", "print('g42')\n", "g42"},
		{"c", "#include <stdio.h>\nint main(){puts(\"g42\");}\n", "g42"},
		{"cpp", "#include <cstdio>\nint main(){puts(\"g42\");}\n", "g42"},
		{"java", "public class Main{public static void main(String[] a){System.out.println(\"g42\");}}\n", "g42"},
		{"go", "package main\nimport \"fmt\"\nfunc main(){fmt.Println(\"g42\")}\n", "g42"},
	}
	for _, tc := range langs {
		t.Run("grpc_"+tc.lang, func(t *testing.T) {
			lim := &pb.Limits{CpuMs: 10000, ClockMs: 20000, MemoryKb: 512000, OutputKb: 1024, Proc: 128, StackKb: 65536, FileSizeKb: 65536}
			if tc.lang == "go" {
				lim.CpuMs, lim.ClockMs = 60000, 90000
			}
			res, err := cli.Run(ctx, &pb.RunRequest{
				Language: tc.lang,
				Code:     tc.code,
				Limits:   lim,
			})
			if err != nil {
				t.Fatal(err)
			}
			if res.Status != "Accepted" || !strings.Contains(res.Stdout, tc.want) {
				t.Fatalf("status=%s out=%q err=%q msg=%q", res.Status, res.Stdout, res.Stderr, res.Message)
			}
		})
	}

	t.Run("grpc_tle", func(t *testing.T) {
		res, err := cli.Run(ctx, &pb.RunRequest{
			Language: "python3",
			Code:     "while True:\n pass\n",
			Limits:   &pb.Limits{CpuMs: 200, ClockMs: 2000, MemoryKb: 65536, OutputKb: 256, Proc: 16},
		})
		if err != nil {
			t.Fatal(err)
		}
		if res.Status != "TimeLimitExceeded" {
			t.Fatalf("got %s", res.Status)
		}
	})

	t.Run("grpc_async", func(t *testing.T) {
		sub, err := cli.Submit(ctx, &pb.SubmitRequest{
			Language: "python3",
			Code:     "print(99)\n",
			Limits:   &pb.Limits{CpuMs: 2000, ClockMs: 3000, MemoryKb: 65536, OutputKb: 256, Proc: 16},
		})
		if err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			got, err := cli.GetTask(ctx, &pb.GetTaskRequest{Id: sub.TaskId})
			if err != nil {
				t.Fatal(err)
			}
			if got.State == "done" {
				if got.Result == nil || !strings.Contains(got.Result.Stdout, "99") {
					t.Fatalf("async result: %+v", got)
				}
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatal("async timeout")
	})
}
