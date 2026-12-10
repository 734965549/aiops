// Package telemetry 批次 14B：OpenTelemetry 链路追踪装配。
//
// 设计语义（ops/telemetry-contract.md）：
//   - 默认关闭：Enabled=false 时 Init 不触碰 SDK，全局保持 no-op tracer——
//     中间件/插桩点走无效 span 分支零开销回落既有 UUID trace_id 路径；
//   - 启用后 trace_id 统一派生自 OTel trace ID（32 位小写 hex），
//     响应/日志/审计/链路后端四域同一关联键——分布式追踪的核心价值；
//   - exporter 仅 OTLP HTTP（4318）；采集端不在平台部署面内（dev compose 附 jaeger
//     作验证后端，生产接既有观测栈）。
package telemetry

import (
	"context"
	"fmt"
	"time"

	"github.com/734965549/aiops/pkg/config"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.26.0"
)

// Provider 持有 SDK 生命周期句柄；Enabled=false 时为 nil（调用方判空跳过 Shutdown）。
type Provider struct {
	tp *sdktrace.TracerProvider
}

// Init 初始化 tracer provider 并注册全局传播器/tracer。
// exporter 连接失败不致命——OTLP 客户端懒连接，span 在 collector 恢复后补发；
// 但配置非法（endpoint 畸形等） fail-fast 返回错误，启动期暴露配置错误。
func Init(ctx context.Context, cfg config.TelemetryConfig, version string) (*Provider, error) {
	if !cfg.Enabled {
		return nil, nil
	}
	opts := []otlptracehttp.Option{
		otlptracehttp.WithEndpoint(cfg.EndpointValue()),
	}
	if cfg.InsecureValue() {
		opts = append(opts, otlptracehttp.WithInsecure())
	}
	exporter, err := otlptracehttp.New(ctx, opts...)
	if err != nil {
		return nil, fmt.Errorf("init otlp exporter: %w", err)
	}
	// NewSchemaless 而非 NewWithAttributes：SDK 默认资源的 schema 版本随库升级漂移，
	// 固定 semconv SchemaURL 会在升级时产生 Merge 冲突——服务名/版本本无 schema 敏感语义。
	res, err := resource.Merge(
		resource.Default(),
		resource.NewSchemaless(
			semconv.ServiceName(cfg.ServiceNameValue()),
			semconv.ServiceVersion(version),
		),
	)
	if err != nil {
		return nil, fmt.Errorf("build otel resource: %w", err)
	}
	// ParentBased(TraceIDRatioBased)：尊重上游采样决定（分布式一致性），
	// 根 span 按比例——平台的 head sampling 标准形态。
	sampler := sdktrace.ParentBased(sdktrace.TraceIDRatioBased(cfg.SampleRatioValue()))
	tp := sdktrace.NewTracerProvider(
		sdktrace.WithResource(res),
		sdktrace.WithSampler(sampler),
		sdktrace.WithBatcher(exporter),
	)
	otel.SetTracerProvider(tp)
	// W3C traceparent+baggage 双向传播——跨进程链路连续性的协议基础。
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(
		propagation.TraceContext{},
		propagation.Baggage{},
	))
	return &Provider{tp: tp}, nil
}

// Shutdown 排空批处理器内残余 span 并停止导出；须在进程退出前调用（超时兜底）。
func (p *Provider) Shutdown(ctx context.Context) error {
	if p == nil || p.tp == nil {
		return nil
	}
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
	}
	return p.tp.Shutdown(ctx)
}
