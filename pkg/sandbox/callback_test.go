package sandbox

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jiangbyte/light-sandbox/pkg/auth"
)

func TestValidateCallbackURL(t *testing.T) {
	if err := validateCallbackURL("ftp://x.com/cb", false); err == nil {
		t.Fatal("ftp should fail")
	}
	if err := validateCallbackURL("http://127.0.0.1/cb", false); err == nil {
		t.Fatal("loopback should fail")
	}
	if err := validateCallbackURL("http://10.0.0.1/cb", false); err == nil {
		t.Fatal("private should fail")
	}
	if err := validateCallbackURL("http://127.0.0.1/cb", true); err != nil {
		t.Fatalf("allow private: %v", err)
	}
	if err := validateCallbackURL("http://8.8.8.8/cb", false); err != nil {
		t.Fatalf("public ip: %v", err)
	}
}

func TestCallbackPosterNotifySigned(t *testing.T) {
	var gotKey, gotSign, gotAK string
	var body []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotKey = r.Header.Get("Idempotency-Key")
		gotSign = r.Header.Get("X-Sign")
		gotAK = r.Header.Get("X-Access-Key")
		body, _ = io.ReadAll(r.Body)
		w.WriteHeader(200)
	}))
	defer srv.Close()

	p := NewCallbackPoster(CallbackConfig{
		Timeout:        time.Second,
		MaxRetries:     1,
		RetryBackoff:   10 * time.Millisecond,
		AllowPrivateIP: true,
		AccessKeyID:    "demo",
		SignSecret:     "change-me",
	})
	err := p.Notify(context.Background(), srv.URL, CallbackPayload{
		TaskID: "task-1",
		State:  "done",
		Result: &RunResult{Status: StatusAccepted, ExitCode: 0},
	})
	if err != nil {
		t.Fatal(err)
	}
	if gotKey != "task-1" || gotAK != "demo" || gotSign == "" {
		t.Fatalf("headers key=%s ak=%s sign=%s", gotKey, gotAK, gotSign)
	}
	var payload CallbackPayload
	if err := json.Unmarshal(body, &payload); err != nil {
		t.Fatal(err)
	}
	ts := ""
	// 用收到的 body 复算签名校验
	// 从 httptest 无法再取 timestamp；改为在 handler 内验签更完整
	_ = ts
	if payload.TaskID != "task-1" || payload.State != "done" {
		t.Fatalf("%+v", payload)
	}
	canon := auth.BuildCanonical("demo", "", "", auth.BodySHA256Hex(body))
	_ = canon
}

func TestCallbackPosterVerifyHMAC(t *testing.T) {
	secret := "change-me"
	var verified atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		ak := r.Header.Get("X-Access-Key")
		ts := r.Header.Get("X-Timestamp")
		nonce := r.Header.Get("X-Nonce")
		sign := r.Header.Get("X-Sign")
		expect := auth.Sign(secret, auth.BuildCanonical(ak, ts, nonce, auth.BodySHA256Hex(raw)))
		if sign == expect && r.Header.Get("Idempotency-Key") != "" {
			verified.Store(true)
			w.WriteHeader(200)
			return
		}
		w.WriteHeader(401)
	}))
	defer srv.Close()

	p := NewCallbackPoster(CallbackConfig{
		Timeout: time.Second, MaxRetries: 0, AllowPrivateIP: true,
		AccessKeyID: "demo", SignSecret: secret,
	})
	if err := p.Notify(context.Background(), srv.URL, CallbackPayload{TaskID: "t2", State: "done"}); err != nil {
		t.Fatal(err)
	}
	if !verified.Load() {
		t.Fatal("callback signature not verified")
	}
}

func TestCallbackRetryThenOK(t *testing.T) {
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if n.Add(1) < 3 {
			w.WriteHeader(500)
			return
		}
		w.WriteHeader(200)
	}))
	defer srv.Close()
	p := NewCallbackPoster(CallbackConfig{
		Timeout: time.Second, MaxRetries: 3, RetryBackoff: 5 * time.Millisecond,
		AllowPrivateIP: true, AccessKeyID: "demo", SignSecret: "s",
	})
	if err := p.Notify(context.Background(), srv.URL, CallbackPayload{TaskID: "t", State: "failed"}); err != nil {
		t.Fatal(err)
	}
	if n.Load() != 3 {
		t.Fatalf("attempts=%d", n.Load())
	}
}

type stubExec struct{}

func (stubExec) Run(context.Context, *RunRequest) (*RunResult, error) {
	return &RunResult{Status: StatusAccepted, ExitCode: 0, Stdout: "ok"}, nil
}
func (stubExec) Health() HealthInfo { return HealthInfo{OK: true} }

func TestTaskStoreCallbackConcurrent(t *testing.T) {
	var mu sync.Mutex
	got := map[string]bool{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var p CallbackPayload
		_ = json.Unmarshal(raw, &p)
		mu.Lock()
		got[p.TaskID] = true
		mu.Unlock()
		time.Sleep(20 * time.Millisecond) // 模拟慢回调，验证不串行堵死
		w.WriteHeader(200)
	}))
	defer srv.Close()

	poster := NewCallbackPoster(CallbackConfig{
		Timeout: time.Second, MaxRetries: 1, AllowPrivateIP: true,
		AccessKeyID: "demo", SignSecret: "s",
	})
	store := NewTaskStore(stubExec{}, time.Minute, poster)

	const N = 8
	ids := make([]string, 0, N)
	for i := 0; i < N; i++ {
		task, err := store.Submit(&RunRequest{
			Files:       []FileContent{{Path: "main.py", Content: []byte("print(1)")}},
			Steps:       []Step{{Command: []string{"python3", "-u", "main.py"}}},
			CallbackURL: srv.URL,
		})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, task.ID)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(got)
		mu.Unlock()
		if n == N {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(got) != N {
		t.Fatalf("got %d callbacks want %d", len(got), N)
	}
	for _, id := range ids {
		if !got[id] {
			t.Fatalf("missing callback for %s", id)
		}
	}
}
