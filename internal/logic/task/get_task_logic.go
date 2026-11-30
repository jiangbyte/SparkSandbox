package task

import (
	"context"

	"github.com/jiangbyte/light-sandbox/common/errorx"
	"github.com/jiangbyte/light-sandbox/internal/logic"
	"github.com/jiangbyte/light-sandbox/internal/svc"
	"github.com/jiangbyte/light-sandbox/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
)

type GetTaskLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewGetTaskLogic(ctx context.Context, svcCtx *svc.ServiceContext) *GetTaskLogic {
	return &GetTaskLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

// GetTask 查询异步任务状态与结果。
func (l *GetTaskLogic) GetTask(req *types.GetTaskReq) (resp *types.GetTaskResp, err error) {
	// 1. 查存储
	t, ok := l.svcCtx.TaskStore.Get(req.Id)
	if !ok {
		return nil, errorx.New(404, "任务不存在")
	}
	// 2. 组装
	out := &types.GetTaskResp{
		TaskId:    t.ID,
		State:     string(t.State),
		Error:     t.Error,
		CreatedAt: t.CreatedAt.Unix(),
		UpdatedAt: t.UpdatedAt.Unix(),
	}
	if t.Result != nil {
		out.Result = logic.ToRunResp(t.Result)
	}
	return out, nil
}
