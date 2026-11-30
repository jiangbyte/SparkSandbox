package logic

import (
	"errors"

	"github.com/jiangbyte/light-sandbox/common/errorx"
	"github.com/jiangbyte/light-sandbox/internal/types"
	"github.com/jiangbyte/light-sandbox/pkg/sandbox"
)

// ToRunRequest 将 HTTP/DTO 转为引擎请求。
func ToRunRequest(language, code, stdin string, files []types.FileContent, command, args, env []string, lim types.Limits, testCases []types.TestCase, stopOnFail bool, callbackURL string) *sandbox.RunRequest {
	outFiles := make([]sandbox.FileContent, 0, len(files))
	for _, f := range files {
		outFiles = append(outFiles, sandbox.FileContent{Path: f.Path, Content: []byte(f.Content)})
	}
	cases := make([]sandbox.TestCase, 0, len(testCases))
	for _, tc := range testCases {
		cases = append(cases, sandbox.TestCase{ID: tc.Id, Stdin: tc.Stdin})
	}
	return &sandbox.RunRequest{
		Language:    language,
		Code:        code,
		Files:       outFiles,
		Command:     command,
		Args:        args,
		Stdin:       stdin,
		TestCases:   cases,
		StopOnFail:  stopOnFail,
		CallbackURL: callbackURL,
		Env:         env,
		Limits: sandbox.Limits{
			CPUMs:      lim.CpuMs,
			ClockMs:    lim.ClockMs,
			MemoryKb:   lim.MemoryKb,
			StackKb:    lim.StackKb,
			OutputKb:   lim.OutputKb,
			Proc:       lim.Proc,
			Network:    lim.Network,
			FileSizeKb: lim.FileSizeKb,
		},
	}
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
