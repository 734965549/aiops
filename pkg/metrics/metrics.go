// Package metrics 平台自身 Prometheus 指标导出（批次 6，§11.1）。
//
// 分层：
//   - HTTP RED：RequestsTotal/RequestDuration 由 Middleware() 按路由模板采集（c.FullPath() 防基数爆炸）；
//   - Go runtime：client_golang 默认 collector（goroutine/GC/内存）；
//   - DB 连接池：RegisterDBStats 采集 sql.DBStats；
//   - 业务核心：AI 调用与执行任务的结果/耗时/token 计数器，由各模块在状态收口处上报。
//
// 未覆盖（已登记台账）：队列堆积量（无独立队列中间层）、缓存命中率（缓存散在各适配器内）。
package metrics

import (
	"database/sql"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

var (
	// RequestsTotal HTTP 请求计数（method/path_template/status）。
	RequestsTotal = prometheus.NewCounterVec(prometheus.CounterOpts{
		Namespace: "aiops", Subsystem: "http", Name: "requests_total",
		Help: "Total HTTP requests by method, route template and status code.",
	}, []string{"method", "path", "status"})

	// RequestDuration HTTP 请求耗时直方图（秒）。
	RequestDuration = prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Namespace: "aiops", Subsystem: "http", Name: "request_duration_seconds",
		Help:    "HTTP request latency in seconds by route template.",
		Buckets: []float64{0.01, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30, 60},
	}, []string{"method", "path"})

	// AICallsTotal AI 调用结果计数（result: success/failed/aborted——aborted 为流式路径客户端中断/父级取消，批次 Z5 起）。
	AICallsTotal = prometheus.NewCounterVec(prometheus.CounterOpts{
		Namespace: "aiops", Subsystem: "ai", Name: "calls_total",
		Help: "Total AI provider calls by result.",
	}, []string{"result"})

	// AICallDuration AI 调用耗时直方图（秒）。
	AICallDuration = prometheus.NewHistogram(prometheus.HistogramOpts{
		Namespace: "aiops", Subsystem: "ai", Name: "call_duration_seconds",
		Help:    "AI provider call latency in seconds.",
		Buckets: []float64{0.5, 1, 2.5, 5, 10, 20, 30, 60, 120},
	})

	// AITokensTotal AI token 消耗计数（kind: prompt/completion）。
	AITokensTotal = prometheus.NewCounterVec(prometheus.CounterOpts{
		Namespace: "aiops", Subsystem: "ai", Name: "tokens_total",
		Help: "Total AI tokens consumed by kind.",
	}, []string{"kind"})

	// ExecutionTasksTotal 执行任务终态计数（result: success/failed/cancelled）。
	ExecutionTasksTotal = prometheus.NewCounterVec(prometheus.CounterOpts{
		Namespace: "aiops", Subsystem: "execution", Name: "tasks_total",
		Help: "Total execution tasks reaching terminal state by result.",
	}, []string{"result"})
)

func init() {
	prometheus.MustRegister(RequestsTotal, RequestDuration, AICallsTotal, AICallDuration, AITokensTotal, ExecutionTasksTotal)
}

// Handler 返回 /metrics 端点 handler（根路径公开，与 /healthz 同级——批次 6 决策）。
func Handler() http.Handler {
	return promhttp.Handler()
}

// Middleware 采集 HTTP RED 指标。path 使用 c.FullPath() 路由模板而非原始路径，
// 避免 /alerts/:id 类参数化路径产生无界标签基数；未匹配路由（404）落到空模板归入 "unmatched"。
func Middleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		c.Next()
		path := c.FullPath()
		if path == "" {
			path = "unmatched"
		}
		status := strconv.Itoa(c.Writer.Status())
		RequestsTotal.WithLabelValues(c.Request.Method, path, status).Inc()
		RequestDuration.WithLabelValues(c.Request.Method, path).Observe(time.Since(start).Seconds())
	}
}

// RegisterDBStats 把 database/sql 连接池指标挂入默认 registry。
// db 为 nil 时静默跳过（测试/未装配场景）。
func RegisterDBStats(db *sql.DB) {
	if db == nil {
		return
	}
	prometheus.MustRegister(prometheus.NewGaugeFunc(prometheus.GaugeOpts{
		Namespace: "aiops", Subsystem: "db", Name: "pool_open_connections",
		Help: "Current number of established database connections.",
	}, func() float64 { return float64(db.Stats().OpenConnections) }))
	prometheus.MustRegister(prometheus.NewGaugeFunc(prometheus.GaugeOpts{
		Namespace: "aiops", Subsystem: "db", Name: "pool_in_use",
		Help: "Current number of database connections in use.",
	}, func() float64 { return float64(db.Stats().InUse) }))
	prometheus.MustRegister(prometheus.NewGaugeFunc(prometheus.GaugeOpts{
		Namespace: "aiops", Subsystem: "db", Name: "pool_idle",
		Help: "Current number of idle database connections.",
	}, func() float64 { return float64(db.Stats().Idle) }))
}

// ReportAICall 上报一次 AI 调用的结果与耗时；tokens>0 时同步累计 token 消耗。
func ReportAICall(result string, duration time.Duration, promptTokens, completionTokens int) {
	AICallsTotal.WithLabelValues(result).Inc()
	AICallDuration.Observe(duration.Seconds())
	if promptTokens > 0 {
		AITokensTotal.WithLabelValues("prompt").Add(float64(promptTokens))
	}
	if completionTokens > 0 {
		AITokensTotal.WithLabelValues("completion").Add(float64(completionTokens))
	}
}

// ReportExecutionTerminal 上报执行任务到达终态（success/failed/cancelled）。
func ReportExecutionTerminal(result string) {
	ExecutionTasksTotal.WithLabelValues(result).Inc()
}
