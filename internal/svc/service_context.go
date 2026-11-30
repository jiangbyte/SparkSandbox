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

	signSecret := c.Callback.SignSecret
	accessKeyID := c.Callback.AccessKeyId
	if signSecret == "" {
		signSecret = keys.Load().FirstSecret()
	}
	if accessKeyID == "" {
		accessKeyID = keys.Load().FirstID()
	}
	poster := sandbox.NewCallbackPoster(sandbox.CallbackConfig{
		Timeout:        time.Duration(c.Callback.TimeoutMs) * time.Millisecond,
		MaxRetries:     c.Callback.MaxRetries,
		RetryBackoff:   time.Duration(c.Callback.RetryBackoffMs) * time.Millisecond,
		AllowPrivateIP: c.Callback.AllowPrivateIP,
		AccessKeyID:    accessKeyID,
		SignSecret:     signSecret,
	})

	ttl := time.Duration(c.Sandbox.TaskTTLSeconds) * time.Second
	maxBytes := c.MaxBytes
	return &ServiceContext{
		Config:    c,
		Auth:      middleware.NewAuthMiddleware(c.Auth.Enabled, maxBytes, verifier).Handle,
		Verifier:  verifier,
		Executor:  eng,
		TaskStore: sandbox.NewTaskStore(eng, ttl, poster),
	}
}
