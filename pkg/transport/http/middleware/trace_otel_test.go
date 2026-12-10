package middleware

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"testing"

	httpx "github.com/734965549/aiops/pkg/transport/http"
	"github.com/gin-gonic/gin"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

// trace_otel_test.go 批次 14B：OTel 启用态的中间件语义钉扎。
// 关键断言面：trace_id 统一派生、traceparent 上游链接、路由模板 span 名、5xx Error 语义。

func setupTestTracer(t *testing.T) (*tracetest.InMemoryExporter, func()) {
	t.Helper()
	exporter := tracetest.NewInMemoryExporter()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))
	prevTP := otel.GetTracerProvider()
	prevProp := otel.GetTextMapPropagator()
	otel.SetTracerProvider(tp)
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(propagation.TraceContext{}, propagation.Baggage{}))
	return exporter, func() {
		otel.SetTracerProvider(prevTP)
		otel.SetTextMapPropagator(prevProp)
		_ = tp.Shutdown(t.Context())
	}
}

var hex32Pattern = regexp.MustCompile(`^[0-9a-f]{32}$`)

func TestTraceOTelDerivesTraceIDFromSpan(t *testing.T) {
	exporter, cleanup := setupTestTracer(t)
	defer cleanup()

	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(Trace())
	r.GET("/api/test/:id", func(c *gin.Context) {
		c.JSON(200, gin.H{"trace_id": httpx.TraceIDFrom(c)})
	})

	recorder := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/test/42", nil)
	r.ServeHTTP(recorder, req)

	// 响应头 trace_id 为 32 位小写 hex（OTel 格式）非 UUID 形态。
	headerTrace := recorder.Header().Get(httpx.HeaderTraceID)
	if !hex32Pattern.MatchString(headerTrace) {
		t.Fatalf("trace_id should be otel 32-hex, got %q", headerTrace)
	}
	if len(headerTrace) == 36 {
		t.Fatal("uuid form indicates otel derivation failed")
	}

	spans := exporter.GetSpans()
	if len(spans) != 1 {
		t.Fatalf("exactly one server span, got %d", len(spans))
	}
	// span trace id 与响应 trace_id 一致——统一关联键的核心语义。
	if spans[0].SpanContext.TraceID().String() != headerTrace {
		t.Fatalf("span trace %s != response trace_id %s", spans[0].SpanContext.TraceID(), headerTrace)
	}
	// 路由模板 span 名——高基数控制。
	if spans[0].Name != "GET /api/test/:id" {
		t.Fatalf("span name should use route template, got %q", spans[0].Name)
	}
	// aiops.trace_id 属性回填（后端检索桥）。
	found := false
	for _, attr := range spans[0].Attributes {
		if attr.Key == "aiops.trace_id" && attr.Value.AsString() == headerTrace {
			found = true
		}
	}
	if !found {
		t.Fatal("aiops.trace_id attribute missing on span")
	}
}

func TestTraceOTelLinksUpstreamTraceparent(t *testing.T) {
	exporter, cleanup := setupTestTracer(t)
	defer cleanup()

	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(Trace())
	r.GET("/api/x", func(c *gin.Context) { c.Status(200) })

	recorder := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/x", nil)
	// 合法 W3C traceparent：version 00, trace-id 32hex, parent-id 16hex, flags 01。
	upstreamTrace := "4bf92f3577b34da6a3ce929d0e0e4736"
	req.Header.Set("traceparent", "00-"+upstreamTrace+"-00f067aa0ba902b7-01")
	r.ServeHTTP(recorder, req)

	spans := exporter.GetSpans()
	if len(spans) != 1 {
		t.Fatalf("one span, got %d", len(spans))
	}
	// 上游 trace 连续性：span 属于上游 trace 而非新根。
	if spans[0].SpanContext.TraceID().String() != upstreamTrace {
		t.Fatalf("span should continue upstream trace %s, got %s", upstreamTrace, spans[0].SpanContext.TraceID())
	}
	if spans[0].Parent.SpanID().String() != "00f067aa0ba902b7" {
		t.Fatalf("parent linkage: %s", spans[0].Parent.SpanID())
	}
	// trace_id 即上游 trace——跨系统排障一键关联。
	if got := recorder.Header().Get(httpx.HeaderTraceID); got != upstreamTrace {
		t.Fatalf("trace_id should echo upstream trace: %q", got)
	}
}

func TestTraceOTelDisabledFallsBackToUUID(t *testing.T) {
	// 不设置 tracer——全局 no-op；既有 UUID 语义不受 OTel 代码路径影响。
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(Trace())
	r.GET("/api/x", func(c *gin.Context) { c.Status(200) })

	recorder := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/x", nil)
	inbound := "550e8400-e29b-41d4-a716-446655440000"
	req.Header.Set(httpx.HeaderTraceID, inbound)
	r.ServeHTTP(recorder, req)

	if got := recorder.Header().Get(httpx.HeaderTraceID); got != inbound {
		t.Fatalf("no-op mode must honor inbound X-Trace-Id: %q", got)
	}
}

func TestTraceOTelServerErrorMarksSpanError(t *testing.T) {
	exporter, cleanup := setupTestTracer(t)
	defer cleanup()

	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(Trace())
	r.GET("/api/fail", func(c *gin.Context) { c.Status(500) })

	recorder := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/fail", nil)
	r.ServeHTTP(recorder, req)

	spans := exporter.GetSpans()
	if len(spans) != 1 {
		t.Fatalf("one span, got %d", len(spans))
	}
	if spans[0].Status.Code.String() != "Error" {
		t.Fatalf("5xx should mark span Error, got %s", spans[0].Status.Code)
	}
}
