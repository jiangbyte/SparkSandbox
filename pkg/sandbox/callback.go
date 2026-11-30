package sandbox

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/jiangbyte/light-sandbox/pkg/auth"
)

// CallbackConfig 出站回调配置。
type CallbackConfig struct {
	Timeout        time.Duration
	MaxRetries     int
	RetryBackoff   time.Duration
	AllowPrivateIP bool
	AccessKeyID    string
	SignSecret     string
}

// CallbackPoster 任务终态推送。
type CallbackPoster struct {
	cfg    CallbackConfig
	client *http.Client
}

func NewCallbackPoster(cfg CallbackConfig) *CallbackPoster {
	if cfg.Timeout <= 0 {
		cfg.Timeout = 3 * time.Second
	}
	if cfg.MaxRetries < 0 {
		cfg.MaxRetries = 0
	}
	if cfg.RetryBackoff <= 0 {
		cfg.RetryBackoff = 500 * time.Millisecond
	}
	return &CallbackPoster{
		cfg: cfg,
		client: &http.Client{
			Timeout: cfg.Timeout,
			Transport: &http.Transport{
				MaxIdleConnsPerHost: 8,
				IdleConnTimeout:     30 * time.Second,
			},
		},
	}
}

// CallbackPayload 与 GetTask 对齐的推送体。
type CallbackPayload struct {
	TaskID string     `json:"task_id"`
	State  string     `json:"state"`
	Error  string     `json:"error,omitempty"`
	Result *RunResult `json:"result,omitempty"`
}

// Notify 带重试推送；不返回错误给调用方（内部打日志由上层决定）。
func (p *CallbackPoster) Notify(ctx context.Context, callbackURL string, payload CallbackPayload) error {
	if p == nil || strings.TrimSpace(callbackURL) == "" {
		return nil
	}
	if err := validateCallbackURL(callbackURL, p.cfg.AllowPrivateIP); err != nil {
		return err
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	var last error
	attempts := p.cfg.MaxRetries + 1
	for i := 0; i < attempts; i++ {
		if i > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(p.cfg.RetryBackoff * time.Duration(i)):
			}
		}
		last = p.postOnce(ctx, callbackURL, body, payload.TaskID)
		if last == nil {
			return nil
		}
	}
	return last
}

func (p *CallbackPoster) postOnce(ctx context.Context, callbackURL string, body []byte, taskID string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, callbackURL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	ts := fmt.Sprintf("%d", time.Now().Unix())
	nonce := randomNonce(16)
	accessKey := p.cfg.AccessKeyID
	if accessKey == "" {
		accessKey = "sandbox"
	}
	secret := p.cfg.SignSecret
	canonical := auth.BuildCanonical(accessKey, ts, nonce, auth.BodySHA256Hex(body))
	sign := auth.Sign(secret, canonical)

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", taskID)
	req.Header.Set("X-Sandbox-Task-Id", taskID)
	req.Header.Set("X-Access-Key", accessKey)
	req.Header.Set("X-Timestamp", ts)
	req.Header.Set("X-Nonce", nonce)
	req.Header.Set("X-Sign", sign)

	resp, err := p.client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("callback status %d", resp.StatusCode)
	}
	return nil
}

func randomNonce(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func validateCallbackURL(raw string, allowPrivate bool) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return fmt.Errorf("非法 callback_url")
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return fmt.Errorf("callback_url 仅支持 http/https")
	}
	if allowPrivate {
		return nil
	}
	host := u.Hostname()
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return fmt.Errorf("不允许私网 callback_url")
	}
	if ip := net.ParseIP(host); ip != nil {
		if isPrivateOrLocal(ip) {
			return fmt.Errorf("不允许私网 callback_url")
		}
		return nil
	}
	// 解析主机名，拒绝落到私网的地址（防 SSRF）
	addrs, err := net.LookupIP(host)
	if err != nil || len(addrs) == 0 {
		return fmt.Errorf("callback_url 主机不可解析")
	}
	for _, ip := range addrs {
		if isPrivateOrLocal(ip) {
			return fmt.Errorf("不允许私网 callback_url")
		}
	}
	return nil
}

func isPrivateOrLocal(ip net.IP) bool {
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() || ip.IsUnspecified()
}
