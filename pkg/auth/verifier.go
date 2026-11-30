package auth

import (
	"strings"
	"time"
)

// Verifier 组合密钥表 + nonce 的完整验签入口。
type Verifier struct {
	Keys   *AtomicKeys
	Nonces *NonceStore
	Skew   time.Duration
}

// Precheck 在读取 body 前做早失败：缺参 / 时间窗 / access_key 是否存在（不算 HMAC）。
func (v *Verifier) Precheck(cred Credentials, now time.Time) VerifyResult {
	if v == nil || v.Keys == nil {
		return VerifyResult{Reason: "unknown_key"}
	}
	if cred.AccessKey == "" || cred.Timestamp == "" || cred.Nonce == "" || cred.Sign == "" {
		return VerifyResult{Reason: "missing"}
	}
	if len(cred.Nonce) < 8 {
		return VerifyResult{Reason: "missing"}
	}
	if res := CheckSkew(cred.Timestamp, now, v.Skew); !res.OK {
		return res
	}
	if _, ok := v.Keys.Lookup(cred.AccessKey); !ok {
		return VerifyResult{Reason: "unknown_key"}
	}
	return VerifyResult{OK: true}
}

// Check 执行早失败顺序：Bearer → 缺参/时间窗/密钥 → 签名 → nonce。
func (v *Verifier) Check(cred Credentials, body []byte, rejectBearer bool, now time.Time) VerifyResult {
	if v == nil || v.Keys == nil {
		return VerifyResult{Reason: "unknown_key"}
	}
	secret, ok := v.Keys.Lookup(cred.AccessKey)
	if !ok {
		secret = ""
	}
	res := Verify(VerifyInput{
		Cred:         cred,
		Body:         body,
		Secret:       secret,
		Now:          now,
		Skew:         v.Skew,
		RejectBearer: rejectBearer,
	})
	if !res.OK {
		return res
	}
	if v.Nonces != nil && !v.Nonces.See(cred.AccessKey, cred.Nonce, now) {
		return VerifyResult{Reason: "replay"}
	}
	return VerifyResult{OK: true}
}

// ParseAccessKeysEnv 解析 SANDBOX_ACCESS_KEYS=id1:secret1,id2:secret2
func ParseAccessKeysEnv(raw string) map[string]string {
	out := make(map[string]string)
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return out
	}
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		id, secret, ok := strings.Cut(part, ":")
		if !ok {
			continue
		}
		id = strings.TrimSpace(id)
		secret = strings.TrimSpace(secret)
		if id != "" && secret != "" {
			out[id] = secret
		}
	}
	return out
}

// ReasonMessage 对外错误文案（不暴露内部细节）。
func ReasonMessage(reason string) string {
	switch reason {
	case "bearer_forbidden":
		return "不支持 Bearer 鉴权"
	case "missing":
		return "缺少签名参数"
	case "skew":
		return "请求已过期"
	case "unknown_key":
		return "无效的 access_key"
	case "bad_sign":
		return "签名校验失败"
	case "replay":
		return "重复请求"
	case "too_large":
		return "请求体过大"
	default:
		return "未授权"
	}
}
