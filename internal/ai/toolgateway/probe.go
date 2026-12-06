package toolgateway

import (
	"context"
	"time"

	apperr "github.com/734965549/aiops/pkg/errors"
)

// probeTimeout 测试连接探测的超时上限：不管 provider 自身超时配多大，
// 连通性测试都不应让管理端长时间等待。
const probeTimeout = 15 * time.Second

// ProbeResult 测试连接结果；detail 为脱敏错误类别，不含密钥/URL 认证参数。
type ProbeResult struct {
	OK       bool   `json:"ok"`
	LatencyMS int64 `json:"latency_ms"`
	Detail   string `json:"detail,omitempty"`
}

// ProbeProvider 测试 provider 连通性与可用性（W3a）。
// 类型 b（native chat completion）：以 max_tokens=1 的最小补全探针验证
// 网络可达 + 鉴权有效 + 模型存在，一次调用覆盖三类故障；token 消耗可忽略。
// 类型 a/c：暂无语义化探针（a 为遗留文本协议、c 为参考编排服务），
// 显式返回不支持而非虚假的"可达"——契约如实登记。
func (r *ProviderRegistry) ProbeProvider(ctx context.Context, providerID string) (*ProbeResult, error) {
	if r == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "provider registry is not configured")
	}
	r.mu.RLock()
	cfg, ok := r.providers[providerID]
	exec, hasExec := r.executors[cfg.Type]
	policy := r.policy
	r.mu.RUnlock()
	if !ok {
		return nil, apperr.New(apperr.CodeNotFound, "provider not found")
	}
	completer, isCompleter := exec.(interface {
		CompleteNative(ctx context.Context, cfg ProviderConfig, messages []NativeMessage, tools []NativeToolSpec, policy OutboundPolicy) (*NativeCompletionResult, error)
	})
	if !hasExec || !isCompleter {
		return nil, apperr.New(apperr.CodeFailedPrecondition, "provider type has no semantic probe (only type b supported)")
	}
	// 探针配置：最小输出 + 有界超时，不改变注册表中的原配置。
	probeCfg := cfg
	probeCfg.MaxOutputTokens = 1
	if probeCfg.TimeoutMS <= 0 || time.Duration(probeCfg.TimeoutMS)*time.Millisecond > probeTimeout {
		probeCfg.TimeoutMS = int64(probeTimeout / time.Millisecond)
	}
	start := time.Now()
	_, err := completer.CompleteNative(ctx, probeCfg, []NativeMessage{{Role: "user", Content: "ping"}}, nil, policy)
	latency := time.Since(start).Milliseconds()
	if err != nil {
		return &ProbeResult{OK: false, LatencyMS: latency, Detail: sanitizeProbeError(err)}, nil
	}
	return &ProbeResult{OK: true, LatencyMS: latency}, nil
}

// sanitizeProbeError 提取错误类别而不泄露敏感细节：SSRF 拦截/鉴权/超时/网络/模型错误。
func sanitizeProbeError(err error) string {
	switch apperr.CodeOf(err) {
	case apperr.CodeFailedPrecondition:
		return "configuration or outbound policy rejection"
	case apperr.CodeUnavailable:
		return "provider unreachable"
	default:
		return "provider returned error"
	}
}
