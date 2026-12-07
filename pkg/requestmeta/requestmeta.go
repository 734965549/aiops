// Package requestmeta 在请求 context 中携带客户端元数据（IP/User-Agent），
// 供审计等跨层消费者读取——application/repository 层不感知 gin，
// 元数据必须经 context 传播（与 trace/user 链路同构，W4b）。
package requestmeta

import "context"

type ctxKey struct{}

// Meta 客户端请求元数据。字段为空表示未注入（非 HTTP 入口、后台 worker）。
type Meta struct {
	ClientIP  string
	UserAgent string
}

// WithMeta 把客户端元数据注入 context。
func WithMeta(ctx context.Context, m Meta) context.Context {
	return context.WithValue(ctx, ctxKey{}, m)
}

// From 读取客户端元数据；未注入时返回零值。
func From(ctx context.Context) Meta {
	if ctx == nil {
		return Meta{}
	}
	if m, ok := ctx.Value(ctxKey{}).(Meta); ok {
		return m
	}
	return Meta{}
}
