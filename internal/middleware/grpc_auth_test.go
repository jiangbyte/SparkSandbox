package middleware

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/jiangbyte/light-sandbox/pkg/auth"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

func TestUnarySignAuth(t *testing.T) {
	v := newTestVerifier()
	interceptor := UnarySignAuth(true, v)
	handler := func(ctx context.Context, req any) (any, error) { return "ok", nil }

	// Health 跳过
	out, err := interceptor(context.Background(), nil, &grpc.UnaryServerInfo{FullMethod: "/sandbox.Sandbox/Health"}, handler)
	if err != nil || out != "ok" {
		t.Fatalf("health: %v %v", out, err)
	}

	// 无签名
	_, err = interceptor(context.Background(), nil, &grpc.UnaryServerInfo{FullMethod: "/sandbox.Sandbox/Run"}, handler)
	if status.Code(err) != codes.Unauthenticated {
		t.Fatalf("want Unauthenticated got %v", err)
	}

	// Bearer 拒绝
	md := metadata.Pairs("authorization", "Bearer xxx")
	ctx := metadata.NewIncomingContext(context.Background(), md)
	_, err = interceptor(ctx, nil, &grpc.UnaryServerInfo{FullMethod: "/sandbox.Sandbox/Run"}, handler)
	if status.Code(err) != codes.Unauthenticated {
		t.Fatalf("bearer: %v", err)
	}

	// 合法签名（空 body hash）
	now := time.Now()
	ts := fmt.Sprintf("%d", now.Unix())
	nonce := "nonce-grpc-000001"
	sign := auth.Sign("change-me", auth.BuildCanonical("demo", ts, nonce, auth.BodySHA256Hex(nil)))
	md = metadata.Pairs(
		"x-access-key", "demo",
		"x-timestamp", ts,
		"x-nonce", nonce,
		"x-sign", sign,
	)
	ctx = metadata.NewIncomingContext(context.Background(), md)
	out, err = interceptor(ctx, nil, &grpc.UnaryServerInfo{FullMethod: "/sandbox.Sandbox/Submit"}, handler)
	if err != nil || out != "ok" {
		t.Fatalf("signed: %v %v", out, err)
	}
}
