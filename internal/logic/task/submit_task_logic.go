package task

import (
	"context"

	"github.com/jiangbyte/light-sandbox/internal/logic"
	"github.com/jiangbyte/light-sandbox/internal/svc"
	"github.com/jiangbyte/light-sandbox/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
)

type SubmitTaskLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewSubmitTaskLogic(ctx context.Context, svcCtx *svc.ServiceContext) *SubmitTaskLogic {
	return &SubmitTaskLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

// SubmitTask 提交异步任务。
func (l *SubmitTaskLogic) SubmitTask(req *types.SubmitReq) (resp *types.SubmitResp, err error) {
	// 1. 转换请求
	runReq := logic.ToRunRequest(req.Language, req.Code, req.Stdin, req.Files, req.Command, req.Args, req.Env, req.Limits, req.TestCases, req.StopOnFail, req.CallbackUrl)
	// 2. 入队
	t, err := l.svcCtx.TaskStore.Submit(runReq)
	if err != nil {
		return nil, logic.MapExecErr(err)
	}
	return &types.SubmitResp{TaskId: t.ID, State: string(t.State)}, nil
}
