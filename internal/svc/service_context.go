package svc

import (
	"time"

	"github.com/jiangbyte/light-sandbox/internal/config"
	"github.com/jiangbyte/light-sandbox/internal/middleware"
	"github.com/jiangbyte/light-sandbox/pkg/auth"
	"github.com/jiangbyte/light-sandbox/pkg/sandbox"
	"github.com/zeromicro/go-zero/rest"
)

// ServiceContext 共享依赖：引擎、任务存储、鉴权、回调。
type ServiceContext struct {
	Config    config.Config
	Auth      rest.Middleware
	Verifier  *auth.Verifier
	Executor  sandbox.Executor
	TaskStore *sandbox.TaskStore
}

// NewServiceContext 初始化沙箱引擎、签名验签器与任务存储。
func NewServiceContext(c config.Config) *ServiceContext {
	lim := sandbox.DefaultLimits()
	if c.Sandbox.DefaultLimits.CpuMs > 0 {
		lim.CPUMs = c.Sandbox.DefaultLimits.CpuMs
	}
	if c.Sandbox.DefaultLimits.ClockMs > 0 {
		lim.ClockMs = c.Sandbox.DefaultLimits.ClockMs
	}
	if c.Sandbox.DefaultLimits.MemoryKb > 0 {
		lim.MemoryKb = c.Sandbox.DefaultLimits.MemoryKb
	}
	if c.Sandbox.DefaultLimits.StackKb > 0 {
		lim.StackKb = c.Sandbox.DefaultLimits.StackKb
	}
	if c.Sandbox.DefaultLimits.OutputKb > 0 {
		lim.OutputKb = c.Sandbox.DefaultLimits.OutputKb
	}
	if c.Sandbox.DefaultLimits.Proc > 0 {
		lim.Proc = c.Sandbox.DefaultLimits.Proc
	}
	if c.Sandbox.DefaultLimits.FileSizeKb > 0 {
		lim.FileSizeKb = c.Sandbox.DefaultLimits.FileSizeKb
	}

	cacheTTL := time.Duration(c.Sandbox.CompileCache.TTLSeconds) * time.Second
	if cacheTTL <= 0 {
		cacheTTL = 7 * 24 * time.Hour
	}
	eng, err := sandbox.NewEngine(sandbox.EngineConfig{
		PoolSize:       c.Sandbox.PoolSize,
		MaxConcurrent:  c.Sandbox.MaxConcurrent,
		WorkDir:        c.Sandbox.WorkDir,
		CgroupRoot:     c.Sandbox.CgroupRoot,
		Seccomp:        c.Sandbox.Seccomp,
		NetworkDefault: c.Sandbox.NetworkDefault,
		RequireCgroup:  c.Sandbox.RequireCgroup,
		DefaultLimits:  lim,
		CompileCache: sandbox.CompileCacheConfig{
			Enabled:    c.Sandbox.CompileCache.Enabled,
			Dir:        c.Sandbox.CompileCache.Dir,
			TTL:        cacheTTL,
			MaxEntries: c.Sandbox.CompileCache.MaxEntries,
		},
	})
	if err != nil {
		panic(err)
	}

	keys := &auth.AtomicKeys{}
	keys.Store(auth.NewKeyTable(c.ResolveAccessKeys()))
	skew := time.Duration(c.Auth.SkewSeconds) * time.Second
	if skew <= 0 {
		skew = 5 * time.Minute
	}
	verifier := &auth.Verifier{
		Keys:   keys,
		Nonces: auth.NewNonceStore(skew, c.Auth.NonceMax),
		Skew:   skew,
	}

	// 多出站目标：各目标独立密钥，不回落入站 AccessKeys；终态并行扇出
	cbCfgs := make([]sandbox.CallbackConfig, 0, len(c.Callbacks))
	for _, cb := range c.Callbacks {
		cbCfgs = append(cbCfgs, sandbox.CallbackConfig{
			Name:           cb.Name,
			URL:            cb.URL,
			Timeout:        time.Duration(cb.TimeoutMs) * time.Millisecond,
			MaxRetries:     cb.MaxRetries,
			RetryBackoff:   time.Duration(cb.RetryBackoffMs) * time.Millisecond,
			AllowPrivateIP: cb.AllowPrivateIP,
			AccessKeyID:    cb.AccessKeyId,
			SignSecret:     cb.SignSecret,
		})
	}
	hooks := sandbox.NewCallbackDispatcher(cbCfgs, 0)

	ttl := time.Duration(c.Sandbox.TaskTTLSeconds) * time.Second
	maxBytes := c.MaxBytes
	return &ServiceContext{
		Config:    c,
		Auth:      middleware.NewAuthMiddleware(c.Auth.Enabled, maxBytes, verifier).Handle,
		Verifier:  verifier,
		Executor:  eng,
		TaskStore: sandbox.NewTaskStore(eng, ttl, hooks),
	}
}
