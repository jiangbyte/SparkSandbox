package middleware

import (
	"context"
	"strings"
	"time"

	"github.com/jiangbyte/light-sandbox/pkg/auth"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

// UnarySignAuth gRPC 签名鉴权拦截器；跳过 Health。
func UnarySignAuth(enabled bool, verifier *auth.Verifier) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		if !enabled || verifier == nil {
			return handler(ctx, req)
		}
		if info != nil && strings.HasSuffix(info.FullMethod, "/Health") {
			return handler(ctx, req)
		}
		md, _ := metadata.FromIncomingContext(ctx)
		authVals := md.Get("authorization")
		for _, v := range authVals {
			if strings.HasPrefix(strings.ToLower(v), "bearer ") {
				return nil, status.Error(codes.Unauthenticated, auth.ReasonMessage("bearer_forbidden"))
			}
		}
		cred := auth.Credentials{
			AccessKey: firstMD(md, "x-access-key"),
			Timestamp: firstMD(md, "x-timestamp"),
			Nonce:     firstMD(md, "x-nonce"),
			Sign:      firstMD(md, "x-sign"),
		}
		// gRPC 无 HTTP body；对 protobuf 消息不纳入 body 哈希（与空 body 一致），参数仅在 metadata
		res := verifier.Check(cred, nil, false, time.Now())
		if !res.OK {
			return nil, status.Error(codes.Unauthenticated, auth.ReasonMessage(res.Reason))
		}
		return handler(ctx, req)
	}
}

func firstMD(md metadata.MD, key string) string {
	if md == nil {
		return ""
	}
	vals := md.Get(key)
	if len(vals) == 0 {
		return ""
	}
	return strings.TrimSpace(vals[0])
}
