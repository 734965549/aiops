package toolgateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/734965549/aiops/pkg/logger"
	"github.com/734965549/aiops/pkg/metrics"
)

const (
	chatMaxResponseBytes = 4 << 20
	// chatMaxAttempts 为非流式请求的总尝试次数（首次 + 2 次退避重试）。
	chatMaxAttempts = 3
	// DefaultMaxOutputTokens 是未显式配置时的输出上限（与 ai.chat_max_output_tokens 默认一致）。
	DefaultMaxOutputTokens = 4096
)

// 平台直连模型时的默认 system prompt；analyze-alert 路径由 application 层传入固定提示词，
// 直接工具调用未指定时使用本默认值。payload 不支持覆盖，避免绕过安全护栏。
// 与 application/analysis_prompt.go 的 analysisSystemPrompt 保持一致；修改 prompt 时两处必须同步。
const chatDefaultSystemPrompt = `你是企业运维平台的告警分析助手。只依据输入的告警快照、指标证据以及（如提供）PostgreSQL 历史会话、锁阻塞、Top SQL、等待事件、数据库日志、连接来源工作负载、应用日志、调用链、K8s 工作负载事件、近期变更证据和指标周期性画像进行分析，不臆造未提供的数据。similar_cases 是历史相似案例，只能作为参考并以当前证据为准，不得把历史案例结论写成当前已确认根因。
分析前先基于证据判断越限是否呈周期性；周期性假设必须给出验证动作与缺失证据，不得直接写成已确认根因。指标证据中的 breach_by_hour / breach_days / timezone 可用于判断时段分布，引用时间时统一使用证据时区。
PostgreSQL 锁阻塞证据只证明 blocked/blocking 会话关系；锁模式和对象细节可能缺失，阻塞链根因仍需人工复核，不得建议直接终止会话。专项场景的 summary 和 recommendations 必须引用输入快照中的具体事实（数值、阈值、状态分布、application_name、Query ID、脱敏 SQL 摘要、工作负载或参数值等），禁止只写“结合日志/Query ID 核对”这类没有指向的套话；长事务场景优先包含会话数量、最长事务时长、application_name、数据库名、最后脱敏 SQL 摘要和 Query ID。
所有告警的根因分析必须先回答通用资源三问：①被诊断资源是什么（名称/类型/云资源 ID/区域/应用/资源组，来自 CMDB 与资源健康事实）；②资源是否仍存在（CMDB active/stale/missing；stale/missing 必须明确提示可能已下线或移除）；③是否健康、异常的具体证据与用途（例如 ELB 异常后端成员、所属监听器/服务/集群）；不得只给“需进一步排查”的泛化套话。通用资源事实由所有实现 ResourceHealthSource 的资源健康证据统一贡献（如 elb_backend_health），后续资源类型探针同构接入。
elb_backend_health 是 ELB 后端健康明细证据（云侧 listener/pool/member operating_status、reason_code，含地址/端口、实例 ID 与 CMDB 补齐的资源名称/存在状态/集群/资源组用途）：ELB 告警必须据此点名异常后端资源（名称+地址/端口+实例 ID）、说明资源是否仍存在（active/stale/missing）以及后端用途与监听器/主机组名称；reason_code 如 CONNECT_FAILED 仅表示健康检查连接后端失败，不得无证据臆断为进程或配置根因。resource_saturation 是伴随 CPU/内存/连接/磁盘 IO/网络的可选证据，只用于判断是否存在资源瓶颈伴随因素；在 ECS 主机场景中该聚合视图还可能包含 proc_<hash>_cpu/mem 进程级测量序列，进程证据受 agent 已配置进程与 top-N 截断限制，只能缩小复核范围，不能单独证明因果或证明未列进程无负载；任一维度缺失不得臆造，也不得因此把根因分类阻断为 undetermined。metric_periodicity 是同指标长窗逐小时画像，只用于判断周期性与历史重复模式。
输出必须是单个 JSON 对象，字段：
- summary: string，简明结论；
- risk_level: string，只能为 low / medium / high / info；
- recommendations: string[]，处置建议；需要执行动作时只写“建议创建 xx 处置任务”，不得输出可直接执行的命令、脚本或云 API 调用；建议若依据某条证据，应在该条文本中显式附 evidence_id，否则会被标注为通用实践；
- references: string[]，引用证据来源，优先使用 evidence_id；
- uncertainties: string[]，说明证据不足或不确定性；
- inferences: array，可选，结构化分析推断；每项含 statement、confidence（low/medium/high）和 evidence[]（evidence_id+可选 pointer）；无 ok 证据支撑不得输出。
禁止输出凭据、Token 或任何可执行指令。`

type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// chatRequestMessage 是请求侧消息：Content 纯文本时为字符串，
// 带图片时为 OpenAI 兼容多模态 content 数组（migration 0059）。
type chatRequestMessage struct {
	Role    string `json:"role"`
	Content any    `json:"content"`
}

type chatContentPart struct {
	Type     string        `json:"type"`
	Text     string        `json:"text,omitempty"`
	ImageURL *chatImageURL `json:"image_url,omitempty"`
}

type chatImageURL struct {
	URL string `json:"url"`
}

// buildChatRequestMessages 构造 system+user 两条请求消息；images 非空时 user 消息
// 使用多模态 content 数组（text + image_url），否则保持纯文本字符串。
func buildChatRequestMessages(systemPrompt, userPrompt string, images []string) []chatRequestMessage {
	messages := []chatRequestMessage{{Role: "system", Content: systemPrompt}}
	if len(images) == 0 {
		return append(messages, chatRequestMessage{Role: "user", Content: userPrompt})
	}
	parts := make([]chatContentPart, 0, len(images)+1)
	parts = append(parts, chatContentPart{Type: "text", Text: userPrompt})
	for _, image := range images {
		image = strings.TrimSpace(image)
		if image == "" {
			continue
		}
		parts = append(parts, chatContentPart{Type: "image_url", ImageURL: &chatImageURL{URL: image}})
	}
	return append(messages, chatRequestMessage{Role: "user", Content: parts})
}

type chatRequest struct {
	Model    string               `json:"model"`
	Messages []chatRequestMessage `json:"messages"`
	// ResponseFormat 仅在需要强制 JSON 输出时设置（告警分析等结构化路径）；
	// chat 对话路径保持 nil——最终回答是自由 Markdown 文本（Hermes 式），
	// 强制 json_object 会逼模型把正文塞进 JSON 字符串，换行转义失败即整轮报废。
	ResponseFormat *struct {
		Type string `json:"type"`
	} `json:"response_format,omitempty"`
	Temperature float64 `json:"temperature"`
	// ReasoningEffort 思考型模型推理强度（low/high/max）；空串不发送。
	ReasoningEffort string `json:"reasoning_effort,omitempty"`
	// MaxTokens 是单次输出 token 上限；0 不发送，由 provider 使用自身默认值。
	MaxTokens int `json:"max_tokens,omitempty"`
	// Stream 为 true 时请求 OpenAI 兼容 SSE 流式响应；同步与分析路径保持 false。
	Stream bool `json:"stream,omitempty"`
}

type chatResponse struct {
	Choices []struct {
		Message chatMessage `json:"message"`
	} `json:"choices"`
	Usage struct {
		TotalTokens      int `json:"total_tokens"`
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
	} `json:"usage"`
}

type analysisOutput struct {
	Summary         string   `json:"summary"`
	RiskLevel       string   `json:"risk_level"`
	Recommendations []string `json:"recommendations"`
	References      []string `json:"references"`
	Uncertainties   []string `json:"uncertainties"`
}

// chatStreamDelta 是一行 "data: {...}" 的解析结果。
// reasoning_content 只透传给前端思考进度；只有 content 累积成最终回答 JSON。
type chatStreamDelta struct {
	Reasoning        string
	Content          string
	Usage            int
	PromptTokens     int
	CompletionTokens int
	Done             bool
	FinishReason     string
}

// parseChatStreamLine 解析单行 SSE；非 data 行/注释/非法 JSON 返回 ok=false。
func parseChatStreamLine(line []byte) (chatStreamDelta, bool) {
	trimmed := bytes.TrimSpace(line)
	if len(trimmed) == 0 || trimmed[0] == ':' {
		return chatStreamDelta{}, false
	}
	if !bytes.HasPrefix(trimmed, []byte("data:")) {
		return chatStreamDelta{}, false
	}
	payload := bytes.TrimSpace(trimmed[len("data:"):])
	if len(payload) == 0 {
		return chatStreamDelta{}, false
	}
	if bytes.Equal(payload, []byte("[DONE]")) {
		return chatStreamDelta{Done: true}, true
	}
	var chunk struct {
		Choices []struct {
			Delta struct {
				Content          string `json:"content"`
				ReasoningContent string `json:"reasoning_content"`
			} `json:"delta"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
		Usage struct {
			TotalTokens      int `json:"total_tokens"`
			PromptTokens     int `json:"prompt_tokens"`
			CompletionTokens int `json:"completion_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(payload, &chunk); err != nil {
		return chatStreamDelta{}, false
	}
	delta := chatStreamDelta{
		Usage:            chunk.Usage.TotalTokens,
		PromptTokens:     chunk.Usage.PromptTokens,
		CompletionTokens: chunk.Usage.CompletionTokens,
	}
	if len(chunk.Choices) > 0 {
		delta.Content = chunk.Choices[0].Delta.Content
		delta.Reasoning = chunk.Choices[0].Delta.ReasoningContent
		delta.FinishReason = strings.TrimSpace(chunk.Choices[0].FinishReason)
	}
	return delta, true
}

// ChatCompletionExecutor 是 type b 的平台直连模型执行器：
// 构造 chat/completions 请求，解析 choices[0].message.content 并校验分析 JSON。
type ChatCompletionExecutor struct {
	typeName          ProviderType
	requestPath       string
	streamIdleTimeout time.Duration
	// defaultMaxOutputTokens 是 provider 未配置 max_output_tokens 时的全局输出上限。
	defaultMaxOutputTokens int
}

func NewChatCompletionExecutor(t ProviderType, requestPath string) *ChatCompletionExecutor {
	return &ChatCompletionExecutor{
		typeName: t, requestPath: requestPath,
		defaultMaxOutputTokens: DefaultMaxOutputTokens,
	}
}

// SetStreamIdleTimeout 覆盖流式空闲超时；<=0 保持默认（chatStreamIdleTimeout）。
func (e *ChatCompletionExecutor) SetStreamIdleTimeout(timeout time.Duration) {
	if e != nil && timeout > 0 {
		e.streamIdleTimeout = timeout
	}
}

func (e *ChatCompletionExecutor) effectiveStreamIdleTimeout() time.Duration {
	if e != nil && e.streamIdleTimeout > 0 {
		return e.streamIdleTimeout
	}
	return chatStreamIdleTimeout
}

// SetDefaultMaxOutputTokens 覆盖 provider 未配置时的全局输出上限；<=0 保持不发送 max_tokens。
func (e *ChatCompletionExecutor) SetDefaultMaxOutputTokens(tokens int) {
	if e != nil && tokens > 0 {
		e.defaultMaxOutputTokens = tokens
	}
}

// EffectiveOutputTokens 计算实际下发的 max_tokens：
// 优先 provider 显式配置，其次全局默认；配置了上下文窗口时不超过窗口的一半，给输入留空间。
func EffectiveOutputTokens(window, configured, fallback int) int {
	out := configured
	if out <= 0 {
		out = fallback
	}
	if out <= 0 {
		return 0
	}
	if window > 0 {
		maxOut := window / 2
		if maxOut < 1 {
			maxOut = 1
		}
		if out > maxOut {
			out = maxOut
		}
	}
	return out
}

func (e *ChatCompletionExecutor) effectiveMaxOutputTokens(cfg ProviderConfig) int {
	fallback := 0
	if e != nil {
		fallback = e.defaultMaxOutputTokens
	}
	return EffectiveOutputTokens(cfg.ContextWindowTokens, cfg.MaxOutputTokens, fallback)
}

func (e *ChatCompletionExecutor) Type() ProviderType { return e.typeName }

func (e *ChatCompletionExecutor) Validate(cfg ProviderConfig) error {
	if strings.TrimSpace(cfg.BaseURL) == "" {
		return apperr.New(apperr.CodeInvalidArgument, "base_url is required")
	}
	if strings.TrimSpace(cfg.APIKey) == "" {
		return apperr.New(apperr.CodeInvalidArgument, "api_key is required")
	}
	if strings.TrimSpace(cfg.Model) == "" {
		return apperr.New(apperr.CodeInvalidArgument, "model is required for provider type b")
	}
	return nil
}

func (e *ChatCompletionExecutor) Invoke(ctx context.Context, cfg ProviderConfig, req ToolRequest, policy OutboundPolicy) (*ToolResponse, error) {
	if err := e.Validate(cfg); err != nil {
		return nil, err
	}
	systemPrompt, userPrompt := buildChatPrompts(req)
	body, err := json.Marshal(chatRequest{
		Model:    cfg.Model,
		Messages: buildChatRequestMessages(systemPrompt, userPrompt, nil),
		ResponseFormat: &struct {
			Type string `json:"type"`
		}{Type: "json_object"},
		Temperature:     0.2,
		ReasoningEffort: cfg.ReasoningEffort,
		MaxTokens:       e.effectiveMaxOutputTokens(cfg),
	})
	if err != nil {
		return nil, apperr.Wrap(err, apperr.CodeInternal, "build model request failed")
	}
	timeout := time.Duration(cfg.TimeoutMS) * time.Millisecond
	if timeout <= 0 {
		timeout = 300 * time.Second
	}
	targetURL, err := joinProviderURL(cfg.BaseURL, e.requestPath)
	if err != nil {
		return nil, apperr.Wrap(err, apperr.CodeFailedPrecondition, "provider base_url is invalid")
	}
	if err := ValidateOutboundURL(ctx, targetURL, policy); err != nil {
		return nil, apperr.Wrap(err, apperr.CodeFailedPrecondition, "provider target url is invalid")
	}

	started := time.Now()
	var lastErr error
	for attempt := 0; attempt < chatMaxAttempts; attempt++ {
		content, tokens, retry, err := e.callModel(ctx, cfg, policy, timeout, targetURL, body)
		if err != nil {
			lastErr = err
			// 父级 context 已结束（前端断开/整体超时）或本次尝试已耗尽模型超时预算时不再重试：
			// 思考型模型同样 prompt 二次推理大概率仍然超时，重试只会撞上前端断开。
			if ctx.Err() != nil || errors.Is(err, context.DeadlineExceeded) {
				return nil, err
			}
			if retry {
				if attempt < chatMaxAttempts-1 {
					if sleepErr := chatRetrySleep(ctx, chatRetryDelay(attempt)); sleepErr != nil {
						return nil, sleepErr
					}
				}
				continue
			}
			return nil, err
		}
		output, parseErr := parseAnalysis(content)
		if parseErr != nil {
			lastErr = parseErr
			continue
		}
		output.References = appendMissingReferences(output.References, payloadEvidenceReferences(req.Payload))
		logger.From(ctx).Info("ai model analysis completed",
			logger.String("provider_id", cfg.ID),
			logger.String("model", cfg.Model),
			logger.Int64("duration_ms", time.Since(started).Milliseconds()),
			logger.Int("tokens", tokens),
		)
		return &ToolResponse{Allowed: true, Provider: cfg.ID, Data: analysisData(output)}, nil
	}
	if lastErr == nil {
		lastErr = errors.New("model request failed")
	}
	logger.From(ctx).Warn("ai model analysis degraded",
		logger.String("provider_id", cfg.ID),
		logger.String("model", cfg.Model),
		logger.Int64("duration_ms", time.Since(started).Milliseconds()),
		logger.Error(lastErr),
	)
	output := fallbackAnalysis(req.Payload)
	data := analysisData(output)
	data["degraded"] = true
	data["degraded_reason"] = "model_unavailable"
	return &ToolResponse{Allowed: true, Provider: cfg.ID, Data: data}, nil
}

// callModel 发起一次模型请求；retry 表示失败可重试（网络、429、5xx、响应为空）。
// doChatRequest 执行一次模型 HTTP 往返：请求构造、出站策略、状态码分类、
// 限流提示解析与响应体大小保护。返回 (原始响应体, 是否可重试, 错误)；
// 文本协议与原生 tools 协议共用，差别仅在响应解析层。
func (e *ChatCompletionExecutor) doChatRequest(ctx context.Context, cfg ProviderConfig, policy OutboundPolicy, timeout time.Duration, targetURL string, body []byte) ([]byte, bool, error) {
	// 批次 6：AI 调用结果/耗时计量（流式 chat 路径的计量为后续切片，见台账）。
	startedAt := time.Now()
	result := "success"
	defer func() { metrics.ReportAICall(result, time.Since(startedAt), 0, 0) }()
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	httpReq, err := http.NewRequestWithContext(cctx, http.MethodPost, targetURL, bytes.NewReader(body))
	if err != nil {
		result = "failed"
		return nil, false, apperr.Wrap(err, apperr.CodeInternal, "build provider request failed")
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+cfg.APIKey)
	for k, v := range cfg.Headers {
		httpReq.Header.Set(k, v)
	}
	client := newOutboundHTTPClient(policy, timeout)
	resp, err := client.Do(httpReq)
	if err != nil {
		result = "failed"
		return nil, true, apperr.Wrap(err, apperr.CodeUnavailable, "model provider request failed")
	}
	data, readErr := io.ReadAll(io.LimitReader(resp.Body, chatMaxResponseBytes+1))
	_ = resp.Body.Close()
	if readErr != nil {
		result = "failed"
		return nil, true, apperr.Wrap(readErr, apperr.CodeUnavailable, "read model provider response failed")
	}
	if len(data) > chatMaxResponseBytes {
		result = "failed"
		return nil, false, apperr.New(apperr.CodeUnavailable, "model provider response exceeds size limit")
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		retryAfter := parseRetryAfterDuration(resp.Header.Get("Retry-After"))
		resetAfter := parseQuotaResetHint(string(data))
		if resetAfter <= 0 {
			resetAfter = retryAfter
		}
		rateErr := &RateLimitError{StatusCode: resp.StatusCode, RetryAfter: retryAfter, ResetAfter: resetAfter}
		result = "failed"
		return nil, true, apperr.Wrap(rateErr, apperr.CodeUnavailable, "model provider rate limited")
	}
	if resp.StatusCode >= 500 {
		result = "failed"
		return nil, true, apperr.Newf(apperr.CodeUnavailable, "model provider returned status %d", resp.StatusCode)
	}
	if resp.StatusCode >= 300 {
		result = "failed"
		return nil, false, apperr.Newf(apperr.CodeUnavailable, "model provider returned status %d", resp.StatusCode)
	}
	return data, false, nil
}

func (e *ChatCompletionExecutor) callModel(ctx context.Context, cfg ProviderConfig, policy OutboundPolicy, timeout time.Duration, targetURL string, body []byte) (string, int, bool, error) {
	data, retry, err := e.doChatRequest(ctx, cfg, policy, timeout, targetURL, body)
	if err != nil {
		return "", 0, retry, err
	}
	var parsed chatResponse
	if err := json.Unmarshal(data, &parsed); err != nil {
		return "", 0, true, apperr.Wrap(err, apperr.CodeUnavailable, "decode model provider response failed")
	}
	if len(parsed.Choices) == 0 || strings.TrimSpace(parsed.Choices[0].Message.Content) == "" {
		return "", parsed.Usage.TotalTokens, true, apperr.New(apperr.CodeUnavailable, "empty model response")
	}
	if parsed.Usage.TotalTokens > 0 {
		// 批次 G7：usage 带 prompt/completion 拆分时按拆分标签上报（与流式路径同口径）；
		// 仅有 total 时回退 total 标签，避免拆分缺失时丢失计量或双计。
		if parsed.Usage.PromptTokens > 0 || parsed.Usage.CompletionTokens > 0 {
			metrics.AITokensTotal.WithLabelValues("prompt").Add(float64(parsed.Usage.PromptTokens))
			metrics.AITokensTotal.WithLabelValues("completion").Add(float64(parsed.Usage.CompletionTokens))
		} else {
			metrics.AITokensTotal.WithLabelValues("total").Add(float64(parsed.Usage.TotalTokens))
		}
	}
	return parsed.Choices[0].Message.Content, parsed.Usage.TotalTokens, false, nil
}

func buildChatPrompts(req ToolRequest) (string, string) {
	system := strings.TrimSpace(req.SystemPrompt)
	if system == "" {
		system = chatDefaultSystemPrompt
	}
	if user := strings.TrimSpace(req.UserPrompt); user != "" {
		return system, user
	}
	body := map[string]any{
		"alert":    req.Payload["alert"],
		"evidence": req.Payload["evidence"],
		"task":     "基于告警快照、指标证据、伴随资源证据、指标周期性画像以及（如提供）PostgreSQL 历史会话、锁阻塞、Top SQL、等待事件、数据库慢日志/错误日志、连接来源工作负载、应用日志、调用链、K8s 工作负载事件、近期变更证据和相似案例给出摘要、风险等级、建议、证据引用和不确定性。",
	}
	if req.Payload["postgres_activity"] != nil {
		body["postgres_activity"] = req.Payload["postgres_activity"]
	}
	if req.Payload["postgres_lock"] != nil {
		body["postgres_lock"] = req.Payload["postgres_lock"]
	}
	if req.Payload["postgres_top_sql"] != nil {
		body["postgres_top_sql"] = req.Payload["postgres_top_sql"]
	}
	if req.Payload["postgres_wait_events"] != nil {
		body["postgres_wait_events"] = req.Payload["postgres_wait_events"]
	}
	if req.Payload["postgres_db_log"] != nil {
		body["postgres_db_log"] = req.Payload["postgres_db_log"]
	}
	if req.Payload["workload_resolution"] != nil {
		body["workload_resolution"] = req.Payload["workload_resolution"]
	}
	if req.Payload["application_log"] != nil {
		body["application_log"] = req.Payload["application_log"]
	}
	if req.Payload["trace"] != nil {
		body["trace"] = req.Payload["trace"]
	}
	if req.Payload["k8s_workload_events"] != nil {
		body["k8s_workload_events"] = req.Payload["k8s_workload_events"]
	}
	if req.Payload["elb_backend_health"] != nil {
		body["elb_backend_health"] = req.Payload["elb_backend_health"]
	}
	if req.Payload["cmdb_topology"] != nil {
		body["cmdb_topology"] = req.Payload["cmdb_topology"]
	}
	if req.Payload["resource_saturation"] != nil {
		body["resource_saturation"] = req.Payload["resource_saturation"]
	}
	if req.Payload["resource_saturation_collection"] != nil {
		body["resource_saturation_collection"] = req.Payload["resource_saturation_collection"]
	}
	if req.Payload["metric_periodicity"] != nil {
		body["metric_periodicity"] = req.Payload["metric_periodicity"]
	}
	if req.Payload["recent_changes"] != nil {
		body["recent_changes"] = req.Payload["recent_changes"]
	}
	if req.Payload["similar_cases"] != nil {
		body["similar_cases"] = req.Payload["similar_cases"]
	}
	if req.Payload["validation_feedback"] != nil {
		body["validation_feedback"] = req.Payload["validation_feedback"]
	}
	if req.Payload["alert"] == nil && req.Payload["evidence"] == nil {
		body = req.Payload
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return system, fmt.Sprintf("payload: %v", req.Payload)
	}
	return system, string(raw)
}

func parseAnalysis(content string) (analysisOutput, error) {
	var out analysisOutput
	if err := json.Unmarshal([]byte(extractJSONObject(content)), &out); err != nil {
		return analysisOutput{}, fmt.Errorf("decode analysis json: %w", err)
	}
	if strings.TrimSpace(out.Summary) == "" {
		return analysisOutput{}, errors.New("analysis summary is required")
	}
	out.RiskLevel = normalizeRiskLevel(out.RiskLevel)
	if out.Recommendations == nil {
		out.Recommendations = []string{}
	}
	if out.References == nil {
		out.References = []string{}
	}
	if out.Uncertainties == nil {
		out.Uncertainties = []string{}
	}
	return out, nil
}

func normalizeRiskLevel(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "low", "medium", "high", "info":
		return strings.ToLower(strings.TrimSpace(raw))
	default:
		return "info"
	}
}

func extractJSONObject(content string) string {
	start := strings.Index(content, "{")
	end := strings.LastIndex(content, "}")
	if start >= 0 && end > start {
		return content[start : end+1]
	}
	return content
}

func fallbackAnalysis(payload map[string]any) analysisOutput {
	references := payloadEvidenceReferences(payload)
	if references == nil {
		references = []string{}
	}
	return analysisOutput{
		Summary:         "AI 分析暂不可用，请结合告警快照与指标证据人工判断。",
		RiskLevel:       "info",
		Recommendations: []string{},
		References:      references,
		Uncertainties:   []string{"模型或编排服务不可用，已返回保守降级结果"},
	}
}

func analysisData(out analysisOutput) map[string]any {
	raw, err := json.Marshal(out)
	if err != nil {
		return map[string]any{"summary": out.Summary, "risk_level": out.RiskLevel}
	}
	data := map[string]any{}
	if err := json.Unmarshal(raw, &data); err != nil {
		return map[string]any{"summary": out.Summary, "risk_level": out.RiskLevel}
	}
	return data
}

// payloadEvidenceReferences 同时兼容进程内 *MetricEvidenceResult 和 JSON map 两种 evidence 形态。
func payloadEvidenceReferences(payload map[string]any) []string {
	raw, err := json.Marshal(payload["evidence"])
	if err != nil {
		return nil
	}
	var evidence struct {
		Metrics []struct {
			EvidenceID string `json:"evidence_id"`
		} `json:"metrics"`
	}
	if err := json.Unmarshal(raw, &evidence); err != nil {
		return nil
	}
	seen := make(map[string]struct{}, len(evidence.Metrics))
	refs := make([]string, 0, len(evidence.Metrics))
	for _, metric := range evidence.Metrics {
		id := strings.TrimSpace(metric.EvidenceID)
		if id == "" {
			continue
		}
		if _, exists := seen[id]; exists {
			continue
		}
		seen[id] = struct{}{}
		refs = append(refs, "observability evidence "+id)
	}
	return refs
}

func appendMissingReferences(existing, extra []string) []string {
	if len(extra) == 0 {
		return existing
	}
	seen := make(map[string]struct{}, len(existing))
	for _, ref := range existing {
		seen[strings.TrimSpace(ref)] = struct{}{}
	}
	out := append([]string(nil), existing...)
	for _, ref := range extra {
		ref = strings.TrimSpace(ref)
		if ref == "" {
			continue
		}
		if _, exists := seen[ref]; exists {
			continue
		}
		seen[ref] = struct{}{}
		out = append(out, ref)
	}
	return out
}
