package logic

import (
	"errors"

	"github.com/jiangbyte/light-sandbox/common/errorx"
	"github.com/jiangbyte/light-sandbox/internal/types"
	"github.com/jiangbyte/light-sandbox/pkg/sandbox"
)

// ToRunRequest 将 HTTP/DTO 转为引擎请求。
func ToRunRequest(req *types.RunReq, callbackURL string) *sandbox.RunRequest {
	if req == nil {
		return &sandbox.RunRequest{}
	}
	outFiles := make([]sandbox.FileContent, 0, len(req.Files))
	for _, f := range req.Files {
		outFiles = append(outFiles, sandbox.FileContent{Path: f.Path, Content: []byte(f.Content)})
	}
	steps := make([]sandbox.Step, 0, len(req.Steps))
	for _, s := range req.Steps {
		steps = append(steps, sandbox.Step{
			Name:    s.Name,
			Command: append([]string{}, s.Command...),
			Env:     append([]string{}, s.Env...),
		})
	}
	cases := make([]sandbox.TestCase, 0, len(req.TestCases))
	for _, tc := range req.TestCases {
		cases = append(cases, sandbox.TestCase{ID: tc.Id, Stdin: tc.Stdin})
	}
	return &sandbox.RunRequest{
		Language:    req.Language,
		Files:       outFiles,
		Steps:       steps,
		Artifacts:   append([]string{}, req.Artifacts...),
		Stdin:       req.Stdin,
		TestCases:   cases,
		StopOnFail:  req.StopOnFail,
		CallbackURL: callbackURL,
		Env:         req.Env,
		Limits: sandbox.Limits{
			CPUMs:      req.Limits.CpuMs,
			ClockMs:    req.Limits.ClockMs,
			MemoryKb:   req.Limits.MemoryKb,
			StackKb:    req.Limits.StackKb,
			OutputKb:   req.Limits.OutputKb,
			Proc:       req.Limits.Proc,
			Network:    req.Limits.Network,
			FileSizeKb: req.Limits.FileSizeKb,
		},
	}
}

// SubmitToRunRequest 将异步提交 DTO 转为引擎请求。
func SubmitToRunRequest(req *types.SubmitReq) *sandbox.RunRequest {
	if req == nil {
		return &sandbox.RunRequest{}
	}
	return ToRunRequest(&types.RunReq{
		Language:   req.Language,
		Files:      req.Files,
		Steps:      req.Steps,
		Artifacts:  req.Artifacts,
		Stdin:      req.Stdin,
		TestCases:  req.TestCases,
		StopOnFail: req.StopOnFail,
		Env:        req.Env,
		Limits:     req.Limits,
	}, req.CallbackUrl)
}

// ToRunResp 引擎结果转响应。
func ToRunResp(r *sandbox.RunResult) *types.RunResp {
	if r == nil {
		return &types.RunResp{Status: string(sandbox.StatusInternalError), Message: "空结果"}
	}
	cases := make([]types.CaseResult, 0, len(r.Cases))
	for _, c := range r.Cases {
		cases = append(cases, types.CaseResult{
			Id: c.ID, Status: string(c.Status), ExitCode: c.ExitCode, Signal: c.Signal,
			TimeMs: c.TimeMs, WallTimeMs: c.WallTimeMs, MemoryKb: c.MemoryKb,
			Stdout: c.Stdout, Stderr: c.Stderr, Message: c.Message, OomKilled: c.OOMKilled,
		})
	}
	return &types.RunResp{
		Status:     string(r.Status),
		ExitCode:   r.ExitCode,
		Signal:     r.Signal,
		TimeMs:     r.TimeMs,
		WallTimeMs: r.WallTimeMs,
		MemoryKb:   r.MemoryKb,
		Stdout:     r.Stdout,
		Stderr:     r.Stderr,
		Message:    r.Message,
		OomKilled:  r.OOMKilled,
		Cases:      cases,
	}
}

// MapExecErr 映射执行错误为业务错误。
func MapExecErr(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, sandbox.ErrBusy) {
		return errorx.New(429, "沙箱繁忙，请稍后重试")
	}
	return errorx.New(500, "执行失败")
}
