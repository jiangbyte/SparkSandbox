package response

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jiangbyte/light-sandbox/common/errorx"
	"github.com/zeromicro/go-zero/rest/httpx"
)

func TestUnifiedEnvelope(t *testing.T) {
	Setup()

	t.Run("ok", func(t *testing.T) {
		rr := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		httpx.OkJsonCtx(req.Context(), rr, map[string]any{"ok": true})
		var body Body
		if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if body.Code != 0 || body.Message != msgOK {
			t.Fatalf("%+v", body)
		}
		raw, _ := json.Marshal(body.Data)
		if !strings.Contains(string(raw), `"ok":true`) {
			t.Fatalf("data=%s", raw)
		}
	})

	t.Run("code_error", func(t *testing.T) {
		rr := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		httpx.ErrorCtx(req.Context(), rr, errorx.New(401, "未授权"))
		var body Body
		_ = json.Unmarshal(rr.Body.Bytes(), &body)
		if rr.Code != http.StatusOK || body.Code != 401 || body.Message != "未授权" {
			t.Fatalf("status=%d body=%+v", rr.Code, body)
		}
	})

	t.Run("not_found_handler", func(t *testing.T) {
		rr := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/missing", nil)
		NotFoundHandler().ServeHTTP(rr, req)
		var body Body
		_ = json.Unmarshal(rr.Body.Bytes(), &body)
		if rr.Code != http.StatusNotFound || body.Code != 404 {
			t.Fatalf("status=%d body=%+v", rr.Code, body)
		}
	})

	t.Run("parse_bad_request", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{`))
		req.Header.Set("Content-Type", "application/json")
		var dst struct {
			Name string `json:"name"`
		}
		err := Parse(req, &dst)
		ce, ok := err.(*errorx.CodeError)
		if !ok || ce.Code != 400 {
			t.Fatalf("want CodeError 400, got %v", err)
		}
		_ = context.Background()
	})
}
