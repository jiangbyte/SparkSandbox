package server

import (
	"context"

	"github.com/jiangbyte/light-sandbox/common/errorx"
	"github.com/jiangbyte/light-sandbox/internal/logic"
	"github.com/jiangbyte/light-sandbox/internal/svc"
	"github.com/jiangbyte/light-sandbox/internal/types"
	"github.com/jiangbyte/light-sandbox/pb"
	"github.com/jiangbyte/light-sandbox/pkg/sandbox"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// SandboxServer gRPC 实现，复用同一 Executor / TaskStore。
type SandboxServer struct {
	pb.UnimplementedSandboxServer
	svcCtx *svc.ServiceContext
}

func NewSandboxServer(svcCtx *svc.ServiceContext) *SandboxServer {
	return &SandboxServer{svcCtx: svcCtx}
}

func (s *SandboxServer) Run(ctx context.Context, in *pb.RunRequest) (*pb.RunResponse, error) {
	req := fromPBRun(in)
	res, err := s.svcCtx.Executor.Run(ctx, req)
	if err != nil {
		return nil, mapGRPCErr(err)
	}
	return toPBRun(res), nil
}

func (s *SandboxServer) Submit(_ context.Context, in *pb.SubmitRequest) (*pb.SubmitResponse, error) {
	if in == nil {
		return nil, status.Error(codes.InvalidArgument, "空请求")
	}
	req := fromPBRun(&pb.RunRequest{
		Language:    in.Language,
		Files:       in.Files,
		Steps:       in.Steps,
		Artifacts:   in.Artifacts,
		Stdin:       in.Stdin,
		Env:         in.Env,
		Limits:      in.Limits,
		TestCaseDir: in.TestCaseDir,
		StopOnFail:  in.StopOnFail,
	})
	t, err := s.svcCtx.TaskStore.Submit(req)
	if err != nil {
		return nil, mapGRPCErr(err)
	}
	return &pb.SubmitResponse{TaskId: t.ID, State: string(t.State)}, nil
}

func (s *SandboxServer) GetTask(_ context.Context, in *pb.GetTaskRequest) (*pb.GetTaskResponse, error) {
	t, ok := s.svcCtx.TaskStore.Get(in.Id)
	if !ok {
		return nil, status.Error(codes.NotFound, "任务不存在")
	}
	out := &pb.GetTaskResponse{
		TaskId:    t.ID,
		State:     string(t.State),
		Error:     t.Error,
		CreatedAt: t.CreatedAt.Unix(),
		UpdatedAt: t.UpdatedAt.Unix(),
	}
	if t.Result != nil {
		out.Result = toPBRun(t.Result)
	}
	return out, nil
}

func (s *SandboxServer) Health(_ context.Context, _ *pb.HealthRequest) (*pb.HealthResponse, error) {
	h := s.svcCtx.Executor.Health()
	return &pb.HealthResponse{
		Ok:            h.OK,
		Cgroup:        h.Cgroup,
		CgroupRoot:    h.CgroupRoot,
		PoolSize:      int32(h.PoolSize),
		MaxConcurrent: int32(h.MaxConcurrent),
		InFlight:      h.InFlight,
		Seccomp:       h.Seccomp,
	}, nil
}

func fromPBRun(in *pb.RunRequest) *sandbox.RunRequest {
	if in == nil {
		return &sandbox.RunRequest{}
	}
	files := make([]types.FileContent, 0, len(in.Files))
	for _, f := range in.Files {
		files = append(files, types.FileContent{Path: f.Path, Content: string(f.Content)})
	}
	steps := make([]types.Step, 0, len(in.Steps))
	for _, s := range in.Steps {
		if s == nil {
			continue
		}
		steps = append(steps, types.Step{
			Name:    s.Name,
			Command: append([]string{}, s.Command...),
			Env:     append([]string{}, s.Env...),
		})
	}
	lim := types.Limits{}
	if in.Limits != nil {
		lim = types.Limits{
			CpuMs:      in.Limits.CpuMs,
			ClockMs:    in.Limits.ClockMs,
			MemoryKb:   in.Limits.MemoryKb,
			StackKb:    in.Limits.StackKb,
			OutputKb:   in.Limits.OutputKb,
			Proc:       in.Limits.Proc,
			Network:    in.Limits.Network,
			FileSizeKb: in.Limits.FileSizeKb,
		}
	}
	return logic.ToRunRequest(&types.RunReq{
		Language:    in.Language,
		Files:       files,
		Steps:       steps,
		Artifacts:   append([]string{}, in.Artifacts...),
		Stdin:       in.Stdin,
		TestCaseDir: in.TestCaseDir,
		StopOnFail:  in.StopOnFail,
		Env:         in.Env,
		Limits:      lim,
	})
}

func toPBRun(r *sandbox.RunResult) *pb.RunResponse {
	if r == nil {
		return &pb.RunResponse{
			Status:  string(sandbox.StatusInternalError),
			Message: "空结果",
			Steps:   []*pb.StepResult{},
		}
	}
	steps := make([]*pb.StepResult, 0, len(r.Steps))
	for _, s := range r.Steps {
		cases := make([]*pb.ExecResult, 0, len(s.Cases))
		for _, c := range s.Cases {
			cases = append(cases, &pb.ExecResult{
				Id: c.ID, Status: string(c.Status), ExitCode: int32(c.ExitCode), Signal: int32(c.Signal),
				TimeMs: c.TimeMs, WallTimeMs: c.WallTimeMs, MemoryKb: c.MemoryKb,
				Stdout: c.Stdout, Stderr: c.Stderr, Message: c.Message, OomKilled: c.OOMKilled,
			})
		}
		steps = append(steps, &pb.StepResult{
			Index: int32(s.Index), Name: s.Name, Cached: s.Cached,
			Status: string(s.Status), ExitCode: int32(s.ExitCode), Signal: int32(s.Signal),
			TimeMs: s.TimeMs, WallTimeMs: s.WallTimeMs, MemoryKb: s.MemoryKb,
			Stdout: s.Stdout, Stderr: s.Stderr, Message: s.Message, OomKilled: s.OOMKilled,
			Cases: cases,
		})
	}
	return &pb.RunResponse{
		Status:       string(r.Status),
		Message:      r.Message,
		Steps:        steps,
		CaseCount:    int32(r.CaseCount),
		CaseFinished: int32(r.CaseFinished),
		CasesFile:    r.CasesFile,
		OutputDir:    r.OutputDir,
	}
}

func mapGRPCErr(err error) error {
	if err == nil {
		return nil
	}
	if ce, ok := err.(*errorx.CodeError); ok && ce != nil {
		return status.Error(codes.FailedPrecondition, ce.Message)
	}
	mapped := logic.MapExecErr(err)
	if ce, ok := mapped.(*errorx.CodeError); ok && ce != nil {
		if ce.Code == 429 {
			return status.Error(codes.ResourceExhausted, ce.Message)
		}
		return status.Error(codes.Internal, ce.Message)
	}
	return status.Error(codes.Internal, "执行失败")
}
