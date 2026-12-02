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

// applyLimitsConf 用 yaml 正数字段覆盖 base（0 表示沿用 base）。
func applyLimitsConf(base sandbox.Limits, conf config.LimitsConf) sandbox.Limits {
	out := base
	if conf.CpuMs > 0 {
		out.CPUMs = conf.CpuMs
	}
	if conf.ClockMs > 0 {
		out.ClockMs = conf.ClockMs
	}
	if conf.MemoryKb > 0 {
		out.MemoryKb = conf.MemoryKb
	}
	if conf.StackKb > 0 {
		out.StackKb = conf.StackKb
	}
	if conf.OutputKb > 0 {
		out.OutputKb = conf.OutputKb
	}
	if conf.Proc > 0 {
		out.Proc = conf.Proc
	}
	if conf.FileSizeKb > 0 {
		out.FileSizeKb = conf.FileSizeKb
	}
	return out
}

// NewServiceContext 初始化沙箱引擎、签名验签器与任务存储。
func NewServiceContext(c config.Config) *ServiceContext {
	lim := applyLimitsConf(sandbox.DefaultLimits(), c.Sandbox.DefaultLimits)
	compileLim := applyLimitsConf(sandbox.DefaultCompileLimits(), c.Sandbox.CompileLimits)

	cacheTTL := time.Duration(c.Sandbox.CompileCache.TTLSeconds) * time.Second
	if cacheTTL <= 0 {
		cacheTTL = 7 * 24 * time.Hour
	}
	testCaseRoot := c.Sandbox.TestCaseRoot
	if testCaseRoot == "" {
		testCaseRoot = c.Sandbox.WorkDir + "/cases"
	}
	outputRoot := c.Sandbox.OutputRoot
	if outputRoot == "" {
		outputRoot = c.Sandbox.WorkDir + "/outputs"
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
		CompileLimits:  compileLim,
		MaxTestCases:   c.Sandbox.MaxTestCases,
		TestCaseRoot:   testCaseRoot,
		OutputRoot:     outputRoot,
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
