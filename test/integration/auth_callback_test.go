//go:build linux

package integration_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jiangbyte/light-sandbox/pb"
	"github.com/jiangbyte/light-sandbox/pkg/auth"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
)

func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}

func signReq(accessKey, secret string, body []byte, nonce string) (ts, sign string) {
	ts = fmt.Sprintf("%d", time.Now().Unix())
	sign = auth.Sign(secret, auth.BuildCanonical(accessKey, ts, nonce, auth.BodySHA256Hex(body)))
	return ts, sign
}

func TestAuthAndCallbackE2E(t *testing.T) {
	bin := os.Getenv("LIGHT_SANDBOX_BIN")
	if bin == "" {
		bin = filepath.Join("..", "..", "bin", "light-sandbox")
	}
	if abs, err := filepath.Abs(bin); err == nil {
		bin = abs
	}
	if _, err := os.Stat(bin); err != nil {
		t.Skip("binary missing; run make build")
	}

	httpPort := freePort(t)
	grpcPort := freePort(t)
	promPort := freePort(t)
	workDir := filepath.Join(os.TempDir(), fmt.Sprintf("ls-auth-%d", time.Now().UnixNano()))
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = exec.Command("chmod", "-R", "u+rwx", workDir).Run()
		_ = os.RemoveAll(workDir)
		_ = os.RemoveAll(workDir + ".ws")
	}()

	var cbHits atomic.Int32
	var cbOK atomic.Bool
	cb := http.Server{Addr: "127.0.0.1:0"}
	mux := http.NewServeMux()
	mux.HandleFunc("/cb", func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		ak := r.Header.Get("X-Access-Key")
		ts := r.Header.Get("X-Timestamp")
		nonce := r.Header.Get("X-Nonce")
		sign := r.Header.Get("X-Sign")
		expect := auth.Sign("out-secret", auth.BuildCanonical(ak, ts, nonce, auth.BodySHA256Hex(raw)))
		if sign == expect && ak == "sandbox-out" && r.Header.Get("Idempotency-Key") != "" {
			cbOK.Store(true)
		}
		cbHits.Add(1)
		w.WriteHeader(200)
	})
	cb.Handler = mux
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = cb.Serve(ln) }()
	defer func() { _ = cb.Close() }()
	callbackURL := "http://" + ln.Addr().String() + "/cb"

	cfg := fmt.Sprintf(`
Name: light-sandbox-auth-test
Host: 127.0.0.1
Port: %d
Timeout: 30000
MaxBytes: 16777216
Http:
  Enabled: true
Grpc:
  Enabled: true
RpcServerConf:
  Name: auth-test.rpc
  ListenOn: 127.0.0.1:%d
  Timeout: 30000
Prometheus:
  Host: 127.0.0.1
  Port: %d
  Path: /metrics
Sandbox:
  PoolSize: 2
  MaxConcurrent: 4
  WorkDir: %s
  Seccomp: true
  NetworkDefault: false
  RequireCgroup: true
  TaskTTLSeconds: 120
Auth:
  Enabled: true
  SkewSeconds: 300
  AccessKeys:
    - Id: demo
      Secret: "change-me"
Callbacks:
  - Name: primary
    URL: %s
    TimeoutMs: 2000
    MaxRetries: 2
    RetryBackoffMs: 50
    AllowPrivateIP: true
    SignSecret: "out-secret"
    AccessKeyId: sandbox-out
Log:
  ServiceName: auth-test
  Mode: console
  Level: error
`, httpPort, grpcPort, promPort, workDir, callbackURL)

	cfgPath := filepath.Join(t.TempDir(), "sandbox.yaml")
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command(bin, "-f", cfgPath)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
	}()

	base := fmt.Sprintf("http://127.0.0.1:%d", httpPort)
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		resp, err := http.Get(base + "/api/v1/health")
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == 200 {
				break
			}
		}
		time.Sleep(50 * time.Millisecond)
	}

	// /health 免鉴权
	resp, err := http.Get(base + "/api/v1/health")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("health status=%d", resp.StatusCode)
	}

	// 无签名 → 401 包络
	body, _ := json.Marshal(pyHTTP("print(1)", map[string]any{"cpu_ms": 2000, "clock_ms": 5000, "memory_kb": 65536}))
	resp, err = http.Post(base+"/api/v1/run", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if !strings.Contains(string(raw), `"code":401`) {
		t.Fatalf("unsigned want 401: %s", raw)
	}

	// Bearer → 401
	req, _ := http.NewRequest(http.MethodPost, base+"/api/v1/run", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer nope")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ = io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if !strings.Contains(string(raw), `"code":401`) {
		t.Fatalf("bearer want 401: %s", raw)
	}

	// 合法签名 Run
	ts, sign := signReq("demo", "change-me", body, "nonce-e2e-run-0001")
	req, _ = http.NewRequest(http.MethodPost, base+"/api/v1/run", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Access-Key", "demo")
	req.Header.Set("X-Timestamp", ts)
	req.Header.Set("X-Nonce", "nonce-e2e-run-0001")
	req.Header.Set("X-Sign", sign)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ = io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	var env envelope
	if err := json.Unmarshal(raw, &env); err != nil || env.Code != 0 {
		t.Fatalf("signed run: %s", raw)
	}

	// Submit + yaml 回调（请求不再带 callback_url）
	submitMap := pyHTTP("print(42)", map[string]any{"cpu_ms": 2000, "clock_ms": 5000, "memory_kb": 65536})
	submitBody, _ := json.Marshal(submitMap)
	ts, sign = signReq("demo", "change-me", submitBody, "nonce-e2e-sub-0001")
	req, _ = http.NewRequest(http.MethodPost, base+"/api/v1/tasks", bytes.NewReader(submitBody))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Access-Key", "demo")
	req.Header.Set("X-Timestamp", ts)
	req.Header.Set("X-Nonce", "nonce-e2e-sub-0001")
	req.Header.Set("X-Sign", sign)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ = io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err := json.Unmarshal(raw, &env); err != nil || env.Code != 0 {
		t.Fatalf("submit: %s", raw)
	}
	var sub struct {
		TaskId string `json:"task_id"`
	}
	_ = json.Unmarshal(env.Data, &sub)
	if sub.TaskId == "" {
		t.Fatalf("no task_id: %s", raw)
	}

	// GetTask 轮询
	deadline = time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		nonce := fmt.Sprintf("nonce-e2e-get-%d", time.Now().UnixNano())
		ts, sign = signReq("demo", "change-me", nil, nonce)
		req, _ = http.NewRequest(http.MethodGet, base+"/api/v1/tasks/"+sub.TaskId, nil)
		req.Header.Set("X-Access-Key", "demo")
		req.Header.Set("X-Timestamp", ts)
		req.Header.Set("X-Nonce", nonce)
		req.Header.Set("X-Sign", sign)
		resp, err = http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ = io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		var env2 envelope
		_ = json.Unmarshal(raw, &env2)
		var task struct {
			State string `json:"state"`
		}
		_ = json.Unmarshal(env2.Data, &task)
		if task.State == "done" || task.State == "failed" {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}

	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && !cbOK.Load() {
		time.Sleep(50 * time.Millisecond)
	}
	if !cbOK.Load() || cbHits.Load() < 1 {
		t.Fatalf("callback not received/verified hits=%d", cbHits.Load())
	}

	// gRPC metadata 签名
	conn, err := grpc.NewClient(fmt.Sprintf("127.0.0.1:%d", grpcPort), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	cli := pb.NewSandboxClient(conn)
	nonce := "nonce-e2e-grpc-0001"
	ts, sign = signReq("demo", "change-me", nil, nonce)
	md := metadata.Pairs(
		"x-access-key", "demo",
		"x-timestamp", ts,
		"x-nonce", nonce,
		"x-sign", sign,
	)
	ctx := metadata.NewOutgoingContext(context.Background(), md)
	run, err := cli.Run(ctx, pyPB("print(7)", map[string]any{"cpu_ms": 2000, "clock_ms": 5000, "memory_kb": 65536}))
	if err != nil {
		t.Fatalf("grpc signed run: %v", err)
	}
	if pbExitCode(run) != 0 {
		t.Fatalf("grpc exit=%d msg=%s", pbExitCode(run), run.Message)
	}
}

// TestDualCallbacksE2E 验证 yaml 配置两个 Callbacks 时终态并行扇出，且各目标独立 HMAC 验签。
func TestDualCallbacksE2E(t *testing.T) {
	bin := os.Getenv("LIGHT_SANDBOX_BIN")
	if bin == "" {
		bin = filepath.Join("..", "..", "bin", "light-sandbox")
	}
	if abs, err := filepath.Abs(bin); err == nil {
		bin = abs
	}
	if _, err := os.Stat(bin); err != nil {
		t.Skip("binary missing; run make build")
	}

	httpPort := freePort(t)
	promPort := freePort(t)
	workDir := filepath.Join(os.TempDir(), fmt.Sprintf("ls-dual-cb-%d", time.Now().UnixNano()))
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = exec.Command("chmod", "-R", "u+rwx", workDir).Run()
		_ = os.RemoveAll(workDir)
		_ = os.RemoveAll(workDir + ".ws")
	}()

	// 1. 拉起两个独立回调接收端，各自用不同 AccessKey/Secret 验签
	type cbState struct {
		hits atomic.Int32
		ok   atomic.Bool
		ak   atomic.Value // string
	}
	startCB := func(expectAK, secret string) (*http.Server, *cbState, string) {
		st := &cbState{}
		st.ak.Store("")
		mux := http.NewServeMux()
		mux.HandleFunc("/cb", func(w http.ResponseWriter, r *http.Request) {
			raw, _ := io.ReadAll(r.Body)
			ak := r.Header.Get("X-Access-Key")
			ts := r.Header.Get("X-Timestamp")
			nonce := r.Header.Get("X-Nonce")
			sign := r.Header.Get("X-Sign")
			st.ak.Store(ak)
			expect := auth.Sign(secret, auth.BuildCanonical(ak, ts, nonce, auth.BodySHA256Hex(raw)))
			if sign == expect && ak == expectAK && r.Header.Get("Idempotency-Key") != "" {
				st.ok.Store(true)
			}
			st.hits.Add(1)
			w.WriteHeader(200)
		})
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		srv := &http.Server{Handler: mux}
		go func() { _ = srv.Serve(ln) }()
		return srv, st, "http://" + ln.Addr().String() + "/cb"
	}

	srvA, stA, urlA := startCB("sandbox-a", "out-a")
	srvB, stB, urlB := startCB("sandbox-b", "out-b")
	defer func() { _ = srvA.Close() }()
	defer func() { _ = srvB.Close() }()

	// 2. 写配置：入站 demo/in-secret；出站 a、b 两套密钥
	cfg := fmt.Sprintf(`
Name: light-sandbox-dual-cb
Host: 127.0.0.1
Port: %d
Timeout: 30000
MaxBytes: 16777216
Http:
  Enabled: true
Grpc:
  Enabled: false
Prometheus:
  Host: 127.0.0.1
  Port: %d
  Path: /metrics
Sandbox:
  PoolSize: 2
  MaxConcurrent: 4
  WorkDir: %s
  Seccomp: true
  NetworkDefault: false
  RequireCgroup: true
  TaskTTLSeconds: 120
Auth:
  Enabled: true
  SkewSeconds: 300
  AccessKeys:
    - Id: demo
      Secret: "in-secret"
Callbacks:
  - Name: a
    URL: %s
    TimeoutMs: 2000
    MaxRetries: 1
    RetryBackoffMs: 50
    AllowPrivateIP: true
    SignSecret: "out-a"
    AccessKeyId: sandbox-a
  - Name: b
    URL: %s
    TimeoutMs: 2000
    MaxRetries: 1
    RetryBackoffMs: 50
    AllowPrivateIP: true
    SignSecret: "out-b"
    AccessKeyId: sandbox-b
Log:
  ServiceName: dual-cb
  Mode: console
  Level: error
`, httpPort, promPort, workDir, urlA, urlB)

	cfgPath := filepath.Join(t.TempDir(), "sandbox.yaml")
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command(bin, "-f", cfgPath)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
	}()

	base := fmt.Sprintf("http://127.0.0.1:%d", httpPort)
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		resp, err := http.Get(base + "/api/v1/health")
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == 200 {
				break
			}
		}
		time.Sleep(50 * time.Millisecond)
	}

	// 3. 无签名应 401；合法签名 Submit 后等待双目标回调
	body, _ := json.Marshal(pyHTTP("print(1)", map[string]any{"cpu_ms": 2000, "clock_ms": 5000, "memory_kb": 65536}))
	resp, err := http.Post(base+"/api/v1/run", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if !strings.Contains(string(raw), `"code":401`) {
		t.Fatalf("unsigned want 401: %s", raw)
	}

	submitMap := pyHTTP("print(42)", map[string]any{"cpu_ms": 2000, "clock_ms": 5000, "memory_kb": 65536})
	submitBody, _ := json.Marshal(submitMap)
	ts, sign := signReq("demo", "in-secret", submitBody, "nonce-dual-sub-0001")
	req, _ := http.NewRequest(http.MethodPost, base+"/api/v1/tasks", bytes.NewReader(submitBody))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Access-Key", "demo")
	req.Header.Set("X-Timestamp", ts)
	req.Header.Set("X-Nonce", "nonce-dual-sub-0001")
	req.Header.Set("X-Sign", sign)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ = io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	var env envelope
	if err := json.Unmarshal(raw, &env); err != nil || env.Code != 0 {
		t.Fatalf("submit: %s", raw)
	}
	var sub struct {
		TaskId string `json:"task_id"`
	}
	_ = json.Unmarshal(env.Data, &sub)
	if sub.TaskId == "" {
		t.Fatalf("no task_id: %s", raw)
	}

	deadline = time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		nonce := fmt.Sprintf("nonce-dual-get-%d", time.Now().UnixNano())
		ts, sign = signReq("demo", "in-secret", nil, nonce)
		req, _ = http.NewRequest(http.MethodGet, base+"/api/v1/tasks/"+sub.TaskId, nil)
		req.Header.Set("X-Access-Key", "demo")
		req.Header.Set("X-Timestamp", ts)
		req.Header.Set("X-Nonce", nonce)
		req.Header.Set("X-Sign", sign)
		resp, err = http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ = io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		var env2 envelope
		_ = json.Unmarshal(raw, &env2)
		var task struct {
			State string `json:"state"`
		}
		_ = json.Unmarshal(env2.Data, &task)
		if task.State == "done" || task.State == "failed" {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}

	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && !(stA.ok.Load() && stB.ok.Load()) {
		time.Sleep(50 * time.Millisecond)
	}
	if !stA.ok.Load() || !stB.ok.Load() {
		t.Fatalf("dual callback verify fail a_ok=%v hits=%d ak=%v b_ok=%v hits=%d ak=%v",
			stA.ok.Load(), stA.hits.Load(), stA.ak.Load(),
			stB.ok.Load(), stB.hits.Load(), stB.ak.Load())
	}
	if stA.hits.Load() < 1 || stB.hits.Load() < 1 {
		t.Fatalf("expected both targets hit a=%d b=%d", stA.hits.Load(), stB.hits.Load())
	}
}
