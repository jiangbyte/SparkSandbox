package health

import (
	"context"

	"github.com/jiangbyte/light-sandbox/internal/svc"
	"github.com/jiangbyte/light-sandbox/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
)

type HealthLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewHealthLogic(ctx context.Context, svcCtx *svc.ServiceContext) *HealthLogic {
	return &HealthLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

// Health 返回引擎健康信息。
func (l *HealthLogic) Health(_ *types.HealthReq) (resp *types.HealthResp, err error) {
	h := l.svcCtx.Executor.Health()
	return &types.HealthResp{
		Ok:            h.OK,
		Cgroup:        h.Cgroup,
		CgroupVersion: h.CgroupVersion,
		CgroupRoot:    h.CgroupRoot,
		PoolSize:      h.PoolSize,
		MaxConcurrent: h.MaxConcurrent,
		InFlight:      h.InFlight,
		Seccomp:       h.Seccomp,
		CacheEnabled:  h.CacheEnabled,
		CacheHits:     h.CacheHits,
		CacheMisses:   h.CacheMisses,
	}, nil
}
