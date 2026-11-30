package run

import (
	"context"

	"github.com/jiangbyte/light-sandbox/internal/logic"
	"github.com/jiangbyte/light-sandbox/internal/svc"
	"github.com/jiangbyte/light-sandbox/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
)

type RunLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewRunLogic(ctx context.Context, svcCtx *svc.ServiceContext) *RunLogic {
	return &RunLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

// Run 同步执行用户代码/命令。
func (l *RunLogic) Run(req *types.RunReq) (resp *types.RunResp, err error) {
	// 1. DTO 转换（含多测 test_cases）
	runReq := logic.ToRunRequest(req.Language, req.Code, req.Stdin, req.Files, req.Command, req.Args, req.Env, req.Limits, req.TestCases, req.StopOnFail, "")
	// 2. 调用引擎
	result, err := l.svcCtx.Executor.Run(l.ctx, runReq)
	if err != nil {
		return nil, logic.MapExecErr(err)
	}
	// 3. 组装响应
	return logic.ToRunResp(result), nil
}
