package sandbox

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"sync/atomic"

	"github.com/jiangbyte/light-sandbox/pkg/sandbox/linux"
)

// Executor 对外执行接口。
type Executor interface {
	Run(ctx context.Context, req *RunRequest) (*RunResult, error)
	Health() HealthInfo
}

// HealthInfo 健康检查信息。
type HealthInfo struct {
	OK            bool   `json:"ok"`
	Cgroup        bool   `json:"cgroup"`
	CgroupVersion string `json:"cgroup_version,omitempty"`
	CgroupRoot    string `json:"cgroup_root,omitempty"`
	PoolSize      int    `json:"pool_size"`
	MaxConcurrent int    `json:"max_concurrent"`
	InFlight      int64  `json:"in_flight"`
	Seccomp       bool   `json:"seccomp"`
	CacheEnabled  bool   `json:"cache_enabled,omitempty"`
	CacheHits     int64  `json:"cache_hits,omitempty"`
	CacheMisses   int64  `json:"cache_misses,omitempty"`
}

// Engine 编排语言步骤与底层 Runner。
type Engine struct {
	cfg      EngineConfig
	runner   *linux.Runner
	cgroup   *linux.CgroupManager
	cache    *CompileCache
	sem      chan struct{}
	inFlight atomic.Int64
}

// NewEngine 初始化 cgroup（v1/v2）、runner 与并发闸门。
func NewEngine(cfg EngineConfig) (*Engine, error) {
	if cfg.WorkDir == "" {
		cfg.WorkDir = "/var/tmp/light-sandbox"
	}
	if cfg.MaxConcurrent <= 0 {
		cfg.MaxConcurrent = 8
	}
	if cfg.PoolSize <= 0 {
		cfg.PoolSize = 4
	}
	if cfg.DefaultLimits.CPUMs == 0 {
		cfg.DefaultLimits = DefaultLimits()
	}
	if cfg.CompileLimits.CPUMs == 0 {
		cfg.CompileLimits = DefaultCompileLimits()
	}

	cg, err := linux.DetectAndOpenCgroup(cfg.CgroupRoot)
	if err != nil {
		if cfg.RequireCgroup {
			return nil, fmt.Errorf("cgroup 不可用: %w", err)
		}
		cg = nil
	}

	runner, err := linux.NewRunner(cfg.WorkDir, cg, cfg.Seccomp, cfg.SelfPath)
	if err != nil {
		return nil, err
	}

	cacheCfg := cfg.CompileCache
	if cacheCfg.Dir == "" {
		cacheCfg.Dir = filepath.Join(cfg.WorkDir, "compile-cache")
	}
	cache, err := NewCompileCache(cacheCfg)
	if err != nil {
		return nil, fmt.Errorf("编译缓存: %w", err)
	}

	return &Engine{
		cfg:    cfg,
		runner: runner,
		cgroup: cg,
		cache:  cache,
		sem:    make(chan struct{}, cfg.MaxConcurrent),
	}, nil
}

func (e *Engine) Health() HealthInfo {
	cgOK := e.cgroup != nil && e.cgroup.Available()
	root := ""
	ver := ""
	if e.cgroup != nil {
		root = e.cgroup.Root()
		switch e.cgroup.Version() {
		case linux.CgroupV1:
			ver = "v1"
		case linux.CgroupV2:
			ver = "v2"
		case linux.CgroupHybrid:
			ver = "hybrid"
		}
	}
	hits, misses := int64(0), int64(0)
	if e.cache != nil {
		hits, misses = e.cache.Stats()
	}
	return HealthInfo{
		OK:            true,
		Cgroup:        cgOK,
		CgroupVersion: ver,
		CgroupRoot:    root,
		PoolSize:      e.cfg.PoolSize,
		MaxConcurrent: e.cfg.MaxConcurrent,
		InFlight:      e.inFlight.Load(),
		Seccomp:       e.cfg.Seccomp,
		CacheEnabled:  e.cache != nil && e.cache.Enabled(),
		CacheHits:     hits,
		CacheMisses:   misses,
	}
}

func (e *Engine) Run(ctx context.Context, req *RunRequest) (*RunResult, error) {
	if req == nil {
		return nil, fmt.Errorf("空请求")
	}

	select {
	case e.sem <- struct{}{}:
		defer func() { <-e.sem }()
	default:
		return nil, ErrBusy
	}
	e.inFlight.Add(1)
	defer e.inFlight.Add(-1)

	// 1. 运行限额：请求 limits 覆盖 DefaultLimits；网络仅运行步可开
	runLim := MergeLimits(e.cfg.DefaultLimits, req.Limits)
	runLim.Network = req.Limits.Network
	// 2. 编译限额：独立 CompileLimits，不继承题面 limits；编译始终禁网
	compileLim := e.cfg.CompileLimits
	compileLim.Network = false

	cases, err := normalizeTestCases(req)
	if err != nil {
		return &RunResult{Status: StatusFileError, Message: err.Error()}, nil
	}

	steps, err := ResolveSteps(req)
	if err != nil {
		return &RunResult{Status: StatusFileError, Message: err.Error()}, nil
	}

	files := make([]linux.FileContent, 0, len(req.Files))
	for _, f := range req.Files {
		files = append(files, linux.FileContent{Path: f.Path, Content: f.Content})
	}

	workDir, err := e.runner.PrepareWorkdir(files)
	if err != nil {
		return &RunResult{Status: StatusFileError, Message: "准备文件失败"}, nil
	}
	defer e.runner.CleanupWorkdir(workDir)

	compileStepLim := toLinuxLimits(compileLim)
	runStepLim := toLinuxLimits(runLim)
	buildSteps := steps[:len(steps)-1]
	// 3. 有编译步且声明 artifacts 时先查缓存；命中则跳过编译
	cacheKey := ""
	if len(buildSteps) > 0 && len(req.Artifacts) > 0 && e.cache != nil && e.cache.Enabled() {
		cacheKey = CompileCacheKey(req.Language, buildSteps, req.Files)
		if e.cache.Get(cacheKey, workDir) {
			buildSteps = nil
		}
	}
	// 4. 未命中则执行编译（宽限额），成功后按 artifacts 写入缓存
	for _, step := range buildSteps {
		env := append(append([]string{}, req.Env...), step.Env...)
		env = absolutizeWorkdirEnv(env, e.runner.WorkMount)
		raw := e.runner.RunStep(ctx, workDir, step.Command, "", env, compileStepLim)
		res := fromLinuxResult(raw)
		if res.Status != StatusAccepted {
			if step.Name == "compile" && res.Status == StatusNonZeroExit {
				res.Message = "编译失败"
			}
			return &res, nil
		}
	}
	if cacheKey != "" && len(buildSteps) > 0 && len(req.Artifacts) > 0 {
		_ = e.cache.Put(cacheKey, req.Language, workDir, req.Artifacts)
	}

	// 5. 运行步：按测试点多次执行，套请求/默认运行限额
	runStep := steps[len(steps)-1]
	runEnv := append(append([]string{}, req.Env...), runStep.Env...)
	runEnv = absolutizeWorkdirEnv(runEnv, e.runner.WorkMount)

	caseResults := make([]CaseResult, 0, len(cases))
	for _, tc := range cases {
		if err := ctx.Err(); err != nil {
			break
		}
		raw := e.runner.RunStep(ctx, workDir, runStep.Command, tc.Stdin, runEnv, runStepLim)
		one := fromLinuxResult(raw)
		cr := CaseResult{
			ID: tc.ID, Status: one.Status, ExitCode: one.ExitCode, Signal: one.Signal,
			TimeMs: one.TimeMs, WallTimeMs: one.WallTimeMs, MemoryKb: one.MemoryKb,
			Stdout: one.Stdout, Stderr: one.Stderr, Message: one.Message, OOMKilled: one.OOMKilled,
		}
		caseResults = append(caseResults, cr)
		if req.StopOnFail && cr.Status != StatusAccepted {
			break
		}
	}
	return aggregateCaseResults(caseResults), nil
}

// normalizeTestCases 归一化测试点：优先 test_cases，否则退回单 stdin。
func normalizeTestCases(req *RunRequest) ([]TestCase, error) {
	if req == nil {
		return nil, fmt.Errorf("空请求")
	}
	if len(req.TestCases) > 0 {
		if len(req.TestCases) > MaxTestCases {
			return nil, fmt.Errorf("测试点过多，最多 %d 个", MaxTestCases)
		}
		out := make([]TestCase, 0, len(req.TestCases))
		for i, tc := range req.TestCases {
			id := strings.TrimSpace(tc.ID)
			if id == "" {
				id = fmt.Sprintf("%d", i+1)
			}
			out = append(out, TestCase{ID: id, Stdin: tc.Stdin})
		}
		return out, nil
	}
	return []TestCase{{ID: "1", Stdin: req.Stdin}}, nil
}

// aggregateCaseResults 汇总多测结果：状态取首个失败，时间/内存取峰值，墙钟求和。
func aggregateCaseResults(cases []CaseResult) *RunResult {
	if len(cases) == 0 {
		return &RunResult{Status: StatusInternalError, Message: "无测试点结果"}
	}
	if len(cases) == 1 {
		c := cases[0]
		return &RunResult{
			Status: c.Status, ExitCode: c.ExitCode, Signal: c.Signal,
			TimeMs: c.TimeMs, WallTimeMs: c.WallTimeMs, MemoryKb: c.MemoryKb,
			Stdout: c.Stdout, Stderr: c.Stderr, Message: c.Message, OOMKilled: c.OOMKilled,
			Cases: cases,
		}
	}
	out := &RunResult{
		Status: StatusAccepted,
		Cases:  cases,
	}
	for _, c := range cases {
		if c.TimeMs > out.TimeMs {
			out.TimeMs = c.TimeMs
		}
		if c.MemoryKb > out.MemoryKb {
			out.MemoryKb = c.MemoryKb
		}
		out.WallTimeMs += c.WallTimeMs
		if c.OOMKilled {
			out.OOMKilled = true
		}
		if out.Status == StatusAccepted && c.Status != StatusAccepted {
			out.Status = c.Status
			out.ExitCode = c.ExitCode
			out.Signal = c.Signal
			out.Message = c.Message
			if out.Message == "" {
				out.Message = fmt.Sprintf("测试点 %s: %s", c.ID, c.Status)
			}
		}
	}
	if out.Status == StatusAccepted {
		out.Message = fmt.Sprintf("%d 个测试点全部通过", len(cases))
	}
	return out
}

// absolutizeWorkdirEnv 将相对 GOCACHE/GOPATH 转为沙箱内统一挂载点绝对路径。
func absolutizeWorkdirEnv(env []string, workMount string) []string {
	out := make([]string, len(env))
	for i, kv := range env {
		k, v, ok := strings.Cut(kv, "=")
		if ok && (k == "GOCACHE" || k == "GOPATH") && v != "" && !filepath.IsAbs(v) {
			base := workMount
			if base == "" {
				base = "."
			}
			out[i] = k + "=" + filepath.Join(base, v)
			continue
		}
		out[i] = kv
	}
	return out
}

func toLinuxLimits(l Limits) linux.Limits {
	return linux.Limits{
		CPUMs: l.CPUMs, ClockMs: l.ClockMs, MemoryKb: l.MemoryKb,
		StackKb: l.StackKb, OutputKb: l.OutputKb, Proc: l.Proc,
		Network: l.Network, FileSizeKb: l.FileSizeKb,
	}
}

func fromLinuxResult(r linux.Result) RunResult {
	return RunResult{
		Status:     Status(r.Status),
		ExitCode:   r.ExitCode,
		Signal:     r.Signal,
		TimeMs:     r.TimeMs,
		WallTimeMs: r.WallTimeMs,
		MemoryKb:   r.MemoryKb,
		Stdout:     r.Stdout,
		Stderr:     r.Stderr,
		Message:    r.Message,
		OOMKilled:  r.OOMKilled,
	}
}

var ErrBusy = fmt.Errorf("沙箱繁忙，请稍后重试")
