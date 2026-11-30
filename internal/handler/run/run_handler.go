// Code scaffolded by goctl. Safe to edit.
// goctl 1.9.2

package run

import (
	"net/http"

	"github.com/jiangbyte/light-sandbox/common/response"
	"github.com/jiangbyte/light-sandbox/internal/logic/run"
	"github.com/jiangbyte/light-sandbox/internal/svc"
	"github.com/jiangbyte/light-sandbox/internal/types"
	"github.com/zeromicro/go-zero/rest/httpx"
)

func RunHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.RunReq
		if err := response.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}

		l := run.NewRunLogic(r.Context(), svcCtx)
		resp, err := l.Run(&req)
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
		} else {
			httpx.OkJsonCtx(r.Context(), w, resp)
		}
	}
}
