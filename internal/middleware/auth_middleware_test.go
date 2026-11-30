package middleware

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jiangbyte/light-sandbox/common/response"
	"github.com/jiangbyte/light-sandbox/pkg/auth"
)

func init() {
	response.Setup()
}

func newTestVerifier() *auth.Verifier {
	keys := &auth.AtomicKeys{}
	keys.Store(auth.NewKeyTable(map[string]string{"demo": "change-me"}))
	return &auth.Verifier{
		Keys:   keys,
		Nonces: auth.NewNonceStore(5*time.Minute, 10000),
		Skew:   5 * time.Minute,
	}
}

func signHeaders(body []byte, nonce string) (ts, sign string) {
	ts = fmt.Sprintf("%d", time.Now().Unix())
	canon := auth.BuildCanonical("demo", ts, nonce, auth.BodySHA256Hex(body))
	return ts, auth.Sign("change-me", canon)
}

func TestAuthMiddlewareBearerRejected(t *testing.T) {
	m := NewAuthMiddleware(true, 1024, newTestVerifier())
	h := m.Handle(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(200) })
	req := httptest.NewRequest(http.MethodPost, "/api/v1/run", bytes.NewReader([]byte(`{}`)))
	req.Header.Set("Authorization", "Bearer xxx")
	rr := httptest.NewRecorder()
	h(rr, req)
	if rr.Code != http.StatusOK { // go-zero httpx 仍写 200 + envelope code
		// 检查 envelope
	}
	if !strings.Contains(rr.Body.String(), "Bearer") && !strings.Contains(rr.Body.String(), "401") {
		// envelope: code 401
		if !strings.Contains(rr.Body.String(), `"code":401`) {
			t.Fatalf("body=%s", rr.Body.String())
		}
	}
}

func TestAuthMiddlewareNoSignUnauthorized(t *testing.T) {
	m := NewAuthMiddleware(true, 1024, newTestVerifier())
	h := m.Handle(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) })
	req := httptest.NewRequest(http.MethodPost, "/api/v1/run", bytes.NewReader([]byte(`{"language":"python"}`)))
	rr := httptest.NewRecorder()
	h(rr, req)
	if !strings.Contains(rr.Body.String(), `"code":401`) {
		t.Fatalf("want 401 envelope, got %s", rr.Body.String())
	}
}

func TestAuthMiddlewareValidSign(t *testing.T) {
	m := NewAuthMiddleware(true, 1<<20, newTestVerifier())
	called := false
	h := m.Handle(func(w http.ResponseWriter, r *http.Request) {
		called = true
		b, _ := io.ReadAll(r.Body)
		if string(b) != `{"language":"python"}` {
			t.Errorf("body not restored: %s", b)
		}
		w.WriteHeader(204)
	})
	body := []byte(`{"language":"python"}`)
	ts, sign := signHeaders(body, "nonce-test-0001")
	req := httptest.NewRequest(http.MethodPost, "/api/v1/run", bytes.NewReader(body))
	req.Header.Set("X-Access-Key", "demo")
	req.Header.Set("X-Timestamp", ts)
	req.Header.Set("X-Nonce", "nonce-test-0001")
	req.Header.Set("X-Sign", sign)
	rr := httptest.NewRecorder()
	h(rr, req)
	if !called {
		t.Fatalf("handler not called, body=%s", rr.Body.String())
	}
}

func TestAuthMiddlewareTooLarge(t *testing.T) {
	m := NewAuthMiddleware(true, 16, newTestVerifier())
	h := m.Handle(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) })
	body := []byte(strings.Repeat("a", 64))
	ts, sign := signHeaders(body, "nonce-test-large")
	req := httptest.NewRequest(http.MethodPost, "/api/v1/run", bytes.NewReader(body))
	req.Header.Set("X-Access-Key", "demo")
	req.Header.Set("X-Timestamp", ts)
	req.Header.Set("X-Nonce", "nonce-test-large")
	req.Header.Set("X-Sign", sign)
	rr := httptest.NewRecorder()
	h(rr, req)
	if !strings.Contains(rr.Body.String(), `"code":401`) {
		t.Fatalf("want too_large 401, got %s", rr.Body.String())
	}
}

func TestAuthMiddlewareDisabled(t *testing.T) {
	m := NewAuthMiddleware(false, 1024, newTestVerifier())
	called := false
	h := m.Handle(func(w http.ResponseWriter, _ *http.Request) {
		called = true
		w.WriteHeader(204)
	})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/run", bytes.NewReader([]byte(`{}`)))
	rr := httptest.NewRecorder()
	h(rr, req)
	if !called {
		t.Fatal("disabled auth should pass")
	}
}

func TestAuthMiddlewareBodyFields(t *testing.T) {
	m := NewAuthMiddleware(true, 1<<20, newTestVerifier())
	called := false
	h := m.Handle(func(w http.ResponseWriter, _ *http.Request) {
		called = true
		w.WriteHeader(204)
	})
	now := time.Now()
	ts := fmt.Sprintf("%d", now.Unix())
	nonce := "nonce-body-fields1"
	// body 含业务字段 + 签名字段；HMAC 对完整 body 字节
	inner := fmt.Sprintf(`{"language":"python","access_key":"demo","timestamp":"%s","nonce":"%s","sign":"PLACEHOLDER"}`, ts, nonce)
	// 先占位再替换 sign 会导致 body 变化；改为先算不含 sign 的方式不行——计划是 body_hash = sha256(整包 body)
	// 因此签名字段放 header，body 仅业务；本测用 query
	body := []byte(`{"language":"python"}`)
	sign := auth.Sign("change-me", auth.BuildCanonical("demo", ts, nonce, auth.BodySHA256Hex(body)))
	req := httptest.NewRequest(http.MethodPost, "/api/v1/run?access_key=demo&timestamp="+ts+"&nonce="+nonce+"&sign="+sign, bytes.NewReader(body))
	rr := httptest.NewRecorder()
	h(rr, req)
	if !called {
		t.Fatalf("query sign failed: %s", rr.Body.String())
	}
	_ = inner
}
