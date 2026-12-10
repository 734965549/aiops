package telemetry

import (
	"context"
	"testing"

	"github.com/734965549/aiops/pkg/config"
	"go.opentelemetry.io/otel"
)

func TestInitDisabledReturnsNil(t *testing.T) {
	p, err := Init(context.Background(), config.TelemetryConfig{Enabled: false}, "1.0.0")
	if err != nil {
		t.Fatalf("disabled init must not error: %v", err)
	}
	if p != nil {
		t.Fatal("disabled init must return nil provider")
	}
	// nil Shutdown 安全（装配层判空逻辑的语义支点）。
	if err := p.Shutdown(context.Background()); err != nil {
		t.Fatalf("nil shutdown must be safe: %v", err)
	}
}

func TestInitEnabledConstructsProvider(t *testing.T) {
	// OTLP HTTP exporter 懒连接——无 collector 亦可构造；
	// 全局状态污染经 cleanup 还原（测试包内串行无竞态）。
	prevTP := otel.GetTracerProvider()
	prevProp := otel.GetTextMapPropagator()
	t.Cleanup(func() {
		otel.SetTracerProvider(prevTP)
		otel.SetTextMapPropagator(prevProp)
	})

	p, err := Init(context.Background(), config.TelemetryConfig{
		Enabled:  true,
		Endpoint: "localhost:4318",
	}, "1.0.0")
	if err != nil {
		t.Fatalf("enabled init: %v", err)
	}
	if p == nil {
		t.Fatal("enabled init must return provider")
	}
	// 全局 propagator 注册——中间件 traceparent 提取的功能前提。
	if otel.GetTextMapPropagator() == nil {
		t.Fatal("propagator must be registered")
	}
	if err := p.Shutdown(context.Background()); err != nil {
		t.Fatalf("shutdown: %v", err)
	}
}

func TestConfigDefaults(t *testing.T) {
	var c config.TelemetryConfig
	if c.EndpointValue() != "localhost:4318" {
		t.Fatalf("endpoint default: %q", c.EndpointValue())
	}
	if c.ServiceNameValue() != "aiops-api" {
		t.Fatalf("service name default: %q", c.ServiceNameValue())
	}
	if c.SampleRatioValue() != 1.0 {
		t.Fatalf("sample ratio default: %v", c.SampleRatioValue())
	}
	if !c.InsecureValue() {
		t.Fatal("insecure default true (dev-friendly)")
	}
	// 显式 false 覆盖。
	f := false
	c.Insecure = &f
	if c.InsecureValue() {
		t.Fatal("explicit insecure=false must win")
	}
	// 越界采样回落全采。
	c.SampleRatio = 1.5
	if c.SampleRatioValue() != 1.0 {
		t.Fatal("out-of-range ratio falls back to 1.0")
	}
}
