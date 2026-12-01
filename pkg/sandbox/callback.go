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
	"sync"
	"time"

	"github.com/jiangbyte/light-sandbox/pkg/auth"
)

const defaultCallbackMaxInFlight = 64

// CallbackConfig 单个出站回调目标（URL 来自 yaml；签名与入站同一套 HMAC）。
type CallbackConfig struct {
	Name           string // 日志标识，可空
	URL            string
	Timeout        time.Duration
	MaxRetries     int
	RetryBackoff   time.Duration
	AllowPrivateIP bool
	AccessKeyID    string
	SignSecret     string
}

// CallbackDispatcher 多目标出站：终态并行扇出，全局信号量限制在途投递数。
type CallbackDispatcher struct {
	targets []*callbackTarget
	client  *http.Client
	sem     chan struct{}
}

type callbackTarget struct {
	cfg CallbackConfig
}

// NewCallbackDispatcher 由若干目标构建调度器；空列表表示不回调。
func NewCallbackDispatcher(cfgs []CallbackConfig, maxInFlight int) *CallbackDispatcher {
	if maxInFlight <= 0 {
		maxInFlight = defaultCallbackMaxInFlight
	}
	d := &CallbackDispatcher{
		client: &http.Client{
			// 单次请求超时由 context 控制；此处给一个宽松上限
			Timeout: 0,
			Transport: &http.Transport{
				MaxIdleConns:        maxInFlight * 2,
				MaxIdleConnsPerHost: 16,
				IdleConnTimeout:     30 * time.Second,
			},
		},
		sem: make(chan struct{}, maxInFlight),
	}
	for _, cfg := range cfgs {
		cfg = normalizeCallbackConfig(cfg)
		if strings.TrimSpace(cfg.URL) == "" {
			continue
		}
		cp := cfg
		d.targets = append(d.targets, &callbackTarget{cfg: cp})
	}
	return d
}

func normalizeCallbackConfig(cfg CallbackConfig) CallbackConfig {
	if cfg.Timeout <= 0 {
		cfg.Timeout = 3 * time.Second
	}
	if cfg.MaxRetries < 0 {
		cfg.MaxRetries = 0
	}
	if cfg.RetryBackoff <= 0 {
		cfg.RetryBackoff = 500 * time.Millisecond
	}
	if strings.TrimSpace(cfg.AccessKeyID) == "" {
		cfg.AccessKeyID = "sandbox"
	}
	if strings.TrimSpace(cfg.Name) == "" {
		cfg.Name = cfg.URL
	}
	return cfg
}

// Enabled 是否至少有一个有效回调目标。
func (d *CallbackDispatcher) Enabled() bool {
	return d != nil && len(d.targets) > 0
}

// TargetCount 有效目标数。
func (d *CallbackDispatcher) TargetCount() int {
	if d == nil {
		return 0
	}
	return len(d.targets)
}

// CallbackPayload 与 GetTask 对齐的推送体。
type CallbackPayload struct {
	TaskID string     `json:"task_id"`
	State  string     `json:"state"`
	Error  string     `json:"error,omitempty"`
	Result *RunResult `json:"result,omitempty"`
}

// NotifyResult 单个目标投递结果（供日志汇总）。
type NotifyResult struct {
	Name string
	Host string
	Err  error
}

// NotifyAll 并行推送到全部目标；各目标独立重试，互不影响。
// 返回各目标错误（成功项 Err==nil）；调用方只打日志，不回滚任务状态。
func (d *CallbackDispatcher) NotifyAll(ctx context.Context, payload CallbackPayload) []NotifyResult {
	if d == nil || len(d.targets) == 0 {
		return nil
	}
	body, err := json.Marshal(payload)
	if err != nil {
		out := make([]NotifyResult, len(d.targets))
		for i, t := range d.targets {
			out[i] = NotifyResult{Name: t.cfg.Name, Err: err}
		}
		return out
	}

	results := make([]NotifyResult, len(d.targets))
	var wg sync.WaitGroup
	for i, t := range d.targets {
		wg.Add(1)
		go func(idx int, tgt *callbackTarget) {
			defer wg.Done()
			host := ""
			if u, e := url.Parse(tgt.cfg.URL); e == nil {
				host = u.Host
			}
			res := NotifyResult{Name: tgt.cfg.Name, Host: host}
			// 1. 获取全局在途名额，避免任务洪峰 × 多 URL 打爆出站连接
			select {
			case <-ctx.Done():
				res.Err = ctx.Err()
				results[idx] = res
				return
			case d.sem <- struct{}{}:
			}
			defer func() { <-d.sem }()
			// 2. 对该目标独立重试
			res.Err = d.notifyOne(ctx, tgt, body, payload.TaskID)
			results[idx] = res
		}(i, t)
	}
	wg.Wait()
	return results
}

func (d *CallbackDispatcher) notifyOne(ctx context.Context, tgt *callbackTarget, body []byte, taskID string) error {
	cfg := tgt.cfg
	if strings.TrimSpace(cfg.SignSecret) == "" {
		return fmt.Errorf("Callbacks[%s].SignSecret 未配置", cfg.Name)
	}
	if err := validateCallbackURL(cfg.URL, cfg.AllowPrivateIP); err != nil {
		return err
	}
	var last error
	attempts := cfg.MaxRetries + 1
	for i := 0; i < attempts; i++ {
		if i > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(cfg.RetryBackoff * time.Duration(i)):
			}
		}
		reqCtx := ctx
		var cancel context.CancelFunc
		if cfg.Timeout > 0 {
			reqCtx, cancel = context.WithTimeout(ctx, cfg.Timeout)
		}
		last = d.postOnce(reqCtx, cfg, body, taskID)
		if cancel != nil {
			cancel()
		}
		if last == nil {
			return nil
		}
	}
	return last
}

func (d *CallbackDispatcher) postOnce(ctx context.Context, cfg CallbackConfig, body []byte, taskID string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cfg.URL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	ts := fmt.Sprintf("%d", time.Now().Unix())
	nonce := randomNonce(16)
	accessKey := cfg.AccessKeyID
	canonical := auth.BuildCanonical(accessKey, ts, nonce, auth.BodySHA256Hex(body))
	sign := auth.Sign(cfg.SignSecret, canonical)

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", taskID)
	req.Header.Set("X-Sandbox-Task-Id", taskID)
	req.Header.Set("X-Access-Key", accessKey)
	req.Header.Set("X-Timestamp", ts)
	req.Header.Set("X-Nonce", nonce)
	req.Header.Set("X-Sign", sign)

	resp, err := d.client.Do(req)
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
		return fmt.Errorf("非法 Callbacks.URL")
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return fmt.Errorf("Callbacks.URL 仅支持 http/https")
	}
	if allowPrivate {
		return nil
	}
	host := u.Hostname()
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return fmt.Errorf("不允许私网 Callbacks.URL")
	}
	if ip := net.ParseIP(host); ip != nil {
		if isPrivateOrLocal(ip) {
			return fmt.Errorf("不允许私网 Callbacks.URL")
		}
		return nil
	}
	addrs, err := net.LookupIP(host)
	if err != nil || len(addrs) == 0 {
		return fmt.Errorf("Callbacks.URL 主机不可解析")
	}
	for _, ip := range addrs {
		if isPrivateOrLocal(ip) {
			return fmt.Errorf("不允许私网 Callbacks.URL")
		}
	}
	return nil
}

func isPrivateOrLocal(ip net.IP) bool {
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() || ip.IsUnspecified()
}
