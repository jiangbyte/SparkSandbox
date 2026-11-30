package middleware

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jiangbyte/light-sandbox/common/errorx"
	"github.com/jiangbyte/light-sandbox/pkg/auth"
	"github.com/zeromicro/go-zero/rest/httpx"
)

const (
	hdrAccessKey = "X-Access-Key"
	hdrTimestamp = "X-Timestamp"
	hdrNonce     = "X-Nonce"
	hdrSign      = "X-Sign"
)

// AuthMiddleware 类微信签名鉴权（禁止 Bearer）。
type AuthMiddleware struct {
	enabled  bool
	maxBytes int64
	verifier *auth.Verifier
}

func NewAuthMiddleware(enabled bool, maxBytes int64, verifier *auth.Verifier) *AuthMiddleware {
	if maxBytes <= 0 {
		maxBytes = 16 << 20
	}
	return &AuthMiddleware{enabled: enabled, maxBytes: maxBytes, verifier: verifier}
}

func (m *AuthMiddleware) Handle(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !m.enabled {
			next(w, r)
			return
		}
		// 1. 明确拒绝 Bearer，避免旧客户端误用
		if authHdr := r.Header.Get("Authorization"); strings.HasPrefix(strings.ToLower(authHdr), "bearer ") {
			httpx.ErrorCtx(r.Context(), w, errorx.New(401, auth.ReasonMessage("bearer_forbidden")))
			return
		}

		now := time.Now()
		// 2. Header/query 优先抽取；齐全则先做缺参/时间窗/密钥早失败，再读 body
		cred := extractHTTPCred(r, nil)
		headerComplete := cred.AccessKey != "" && cred.Timestamp != "" && cred.Nonce != "" && cred.Sign != ""
		if headerComplete {
			if res := m.verifier.Precheck(cred, now); !res.OK {
				httpx.ErrorCtx(r.Context(), w, errorx.New(401, auth.ReasonMessage(res.Reason)))
				return
			}
		}

		// 3. 限长读取 body（仅非 GET/HEAD），流式限长后还原给 handler
		var body []byte
		if r.Body != nil && r.Method != http.MethodGet && r.Method != http.MethodHead {
			limited := io.LimitReader(r.Body, m.maxBytes+1)
			raw, err := io.ReadAll(limited)
			_ = r.Body.Close()
			if err != nil {
				httpx.ErrorCtx(r.Context(), w, errorx.New(401, "未授权"))
				return
			}
			if int64(len(raw)) > m.maxBytes {
				httpx.ErrorCtx(r.Context(), w, errorx.New(401, auth.ReasonMessage("too_large")))
				return
			}
			body = raw
			r.Body = io.NopCloser(bytes.NewReader(body))
			r.ContentLength = int64(len(body))
		}

		// 4. Header 不全时再从 body JSON 补字段
		if !headerComplete {
			cred = extractHTTPCred(r, body)
		}
		res := m.verifier.Check(cred, body, false, now)
		if !res.OK {
			httpx.ErrorCtx(r.Context(), w, errorx.New(401, auth.ReasonMessage(res.Reason)))
			return
		}
		next(w, r)
	}
}

func extractHTTPCred(r *http.Request, body []byte) auth.Credentials {
	q := r.URL.Query()
	cred := auth.Credentials{
		AccessKey: firstNonEmpty(r.Header.Get(hdrAccessKey), q.Get("access_key")),
		Timestamp: firstNonEmpty(r.Header.Get(hdrTimestamp), q.Get("timestamp")),
		Nonce:     firstNonEmpty(r.Header.Get(hdrNonce), q.Get("nonce")),
		Sign:      firstNonEmpty(r.Header.Get(hdrSign), q.Get("sign")),
	}
	if cred.AccessKey != "" && cred.Timestamp != "" && cred.Nonce != "" && cred.Sign != "" {
		return cred
	}
	if len(body) == 0 {
		return cred
	}
	var m map[string]any
	if err := json.Unmarshal(body, &m); err != nil {
		return cred
	}
	if cred.AccessKey == "" {
		cred.AccessKey = asString(m["access_key"])
	}
	if cred.Timestamp == "" {
		cred.Timestamp = asString(m["timestamp"])
	}
	if cred.Nonce == "" {
		cred.Nonce = asString(m["nonce"])
	}
	if cred.Sign == "" {
		cred.Sign = asString(m["sign"])
	}
	return cred
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func asString(v any) string {
	switch t := v.(type) {
	case string:
		return strings.TrimSpace(t)
	case float64:
		return strconv.FormatInt(int64(t), 10)
	case json.Number:
		return t.String()
	default:
		return ""
	}
}
