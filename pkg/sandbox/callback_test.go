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

func TestDispatcherNotifyAllSigned(t *testing.T) {
	var gotKey, gotSign, gotAK, gotTS, gotNonce string
	var body []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotKey = r.Header.Get("Idempotency-Key")
		gotSign = r.Header.Get("X-Sign")
		gotAK = r.Header.Get("X-Access-Key")
		gotTS = r.Header.Get("X-Timestamp")
		gotNonce = r.Header.Get("X-Nonce")
		body, _ = io.ReadAll(r.Body)
		w.WriteHeader(200)
	}))
	defer srv.Close()

	d := NewCallbackDispatcher([]CallbackConfig{{
		Name: "primary", URL: srv.URL, Timeout: time.Second, MaxRetries: 1,
		RetryBackoff: 10 * time.Millisecond, AllowPrivateIP: true,
		AccessKeyID: "sandbox-out", SignSecret: "out-secret",
	}}, 8)
	results := d.NotifyAll(context.Background(), CallbackPayload{
		TaskID: "task-1", State: "done",
		Result: &RunResult{Status: StatusAccepted, Steps: []StepResult{}},
	})
	if len(results) != 1 || results[0].Err != nil {
		t.Fatalf("%+v", results)
	}
	if gotKey != "task-1" || gotAK != "sandbox-out" || gotSign == "" {
		t.Fatalf("headers key=%s ak=%s sign=%s", gotKey, gotAK, gotSign)
	}
	expect := auth.Sign("out-secret", auth.BuildCanonical(gotAK, gotTS, gotNonce, auth.BodySHA256Hex(body)))
	if gotSign != expect {
		t.Fatalf("bad sign")
	}
}

func TestDispatcherSkipEmpty(t *testing.T) {
	d := NewCallbackDispatcher(nil, 4)
	if d.Enabled() {
		t.Fatal("empty should disable")
	}
	if res := d.NotifyAll(context.Background(), CallbackPayload{TaskID: "t", State: "done"}); res != nil {
		t.Fatalf("%+v", res)
	}
}

func TestDispatcherMultiFanOutParallel(t *testing.T) {
	var hits atomic.Int32
	var slowGate sync.WaitGroup
	slowGate.Add(1)
	makeSrv := func(delay bool) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if delay {
				slowGate.Wait()
			}
			hits.Add(1)
			w.WriteHeader(200)
		}))
	}
	s1 := makeSrv(true)
	s2 := makeSrv(false)
	defer s1.Close()
	defer s2.Close()

	d := NewCallbackDispatcher([]CallbackConfig{
		{Name: "slow", URL: s1.URL, Timeout: 2 * time.Second, AllowPrivateIP: true, SignSecret: "a", AccessKeyID: "a"},
		{Name: "fast", URL: s2.URL, Timeout: time.Second, AllowPrivateIP: true, SignSecret: "b", AccessKeyID: "b"},
	}, 8)

	done := make(chan []NotifyResult, 1)
	go func() {
		done <- d.NotifyAll(context.Background(), CallbackPayload{TaskID: "fan", State: "done"})
	}()

	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if hits.Load() >= 1 { // fast 先完成，证明未串行等 slow
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if hits.Load() < 1 {
		t.Fatal("fast callback should complete while slow still blocked")
	}
	slowGate.Done()
	results := <-done
	if len(results) != 2 || results[0].Err != nil || results[1].Err != nil {
		t.Fatalf("%+v", results)
	}
	if hits.Load() != 2 {
		t.Fatalf("hits=%d", hits.Load())
	}
}

func TestDispatcherOneFailOthersOK(t *testing.T) {
	okSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
	}))
	defer okSrv.Close()
	badSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(500)
	}))
	defer badSrv.Close()

	d := NewCallbackDispatcher([]CallbackConfig{
		{Name: "ok", URL: okSrv.URL, MaxRetries: 0, AllowPrivateIP: true, SignSecret: "s", AccessKeyID: "k"},
		{Name: "bad", URL: badSrv.URL, MaxRetries: 0, AllowPrivateIP: true, SignSecret: "s", AccessKeyID: "k"},
	}, 8)
	results := d.NotifyAll(context.Background(), CallbackPayload{TaskID: "t", State: "done"})
	if len(results) != 2 {
		t.Fatalf("%+v", results)
	}
	var okErr, badErr error
	for _, r := range results {
		if r.Name == "ok" {
			okErr = r.Err
		}
		if r.Name == "bad" {
			badErr = r.Err
		}
	}
	if okErr != nil || badErr == nil {
		t.Fatalf("ok=%v bad=%v", okErr, badErr)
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
	d := NewCallbackDispatcher([]CallbackConfig{{
		URL: srv.URL, Timeout: time.Second, MaxRetries: 3, RetryBackoff: 5 * time.Millisecond,
		AllowPrivateIP: true, AccessKeyID: "demo", SignSecret: "s",
	}}, 4)
	results := d.NotifyAll(context.Background(), CallbackPayload{TaskID: "t", State: "failed"})
	if len(results) != 1 || results[0].Err != nil {
		t.Fatalf("%+v", results)
	}
	if n.Load() != 3 {
		t.Fatalf("attempts=%d", n.Load())
	}
}

type stubExec struct{}

func (stubExec) Run(context.Context, *RunRequest) (*RunResult, error) {
	return &RunResult{
		Status: StatusAccepted,
		Steps: []StepResult{{
			Index: 0, Name: "run", Status: StatusAccepted, Stdout: "ok",
			Cases: []ExecResult{{ID: "1", Status: StatusAccepted, Stdout: "ok"}},
		}},
	}, nil
}
func (stubExec) Health() HealthInfo { return HealthInfo{OK: true} }

func TestTaskStoreMultiCallbackConcurrent(t *testing.T) {
	var mu sync.Mutex
	got := map[string]map[string]bool{} // task -> endpoint
	makeSrv := func(name string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			raw, _ := io.ReadAll(r.Body)
			var p CallbackPayload
			_ = json.Unmarshal(raw, &p)
			mu.Lock()
			if got[p.TaskID] == nil {
				got[p.TaskID] = map[string]bool{}
			}
			got[p.TaskID][name] = true
			mu.Unlock()
			time.Sleep(15 * time.Millisecond)
			w.WriteHeader(200)
		}))
	}
	s1 := makeSrv("a")
	s2 := makeSrv("b")
	defer s1.Close()
	defer s2.Close()

	hooks := NewCallbackDispatcher([]CallbackConfig{
		{Name: "a", URL: s1.URL, AllowPrivateIP: true, SignSecret: "s", AccessKeyID: "k"},
		{Name: "b", URL: s2.URL, AllowPrivateIP: true, SignSecret: "s", AccessKeyID: "k"},
	}, 16)
	store := NewTaskStore(stubExec{}, time.Minute, hooks)

	const N = 8
	ids := make([]string, 0, N)
	for i := 0; i < N; i++ {
		task, err := store.Submit(&RunRequest{
			Files: []FileContent{{Path: "main.py", Content: []byte("print(1)")}},
			Steps: []Step{{Command: []string{"python3", "-u", "main.py"}}},
		})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, task.ID)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := 0
		for _, m := range got {
			if m["a"] && m["b"] {
				n++
			}
		}
		mu.Unlock()
		if n == N {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	for _, id := range ids {
		if !got[id]["a"] || !got[id]["b"] {
			t.Fatalf("task %s incomplete: %+v", id, got[id])
		}
	}
}
