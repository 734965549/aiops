package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

const (
	maxModelResponseBytes = 4 << 20
	modelRetryAttempts    = 2
)

const systemPrompt = `你是企业运维平台的告警分析助手。只依据输入的告警快照、指标证据以及（如提供）伴随资源、PostgreSQL 会话、应用日志、调用链、工作负载事件、变更证据和指标周期性画像进行分析，不臆造未提供的数据。
resource_saturation 是伴随 CPU/内存/连接/磁盘 IO/网络的可选证据；在 ECS 主机场景中该聚合视图还可能包含 proc_<hash>_cpu/mem 进程级测量序列，进程证据受 agent 已配置进程与 top-N 截断限制，只能缩小复核范围，不能单独证明因果或证明未列进程无负载；resource_saturation_collection 中任一维度缺失不得臆造，也不得因此阻断根因分类。metric_periodicity 是同指标长窗逐小时画像，只用于判断周期性与历史重复模式。ELB 场景中 healthCheckUnhealthy/healthCheckRecovery 是事件型指标，窗口内可能没有可查询样本点；后端异常数量与带宽/连接/QPS 伴随指标只陈述测量值，驱动因仍需后端 ECS、日志、trace、拓扑与变更证据确认。EVS 场景中 deleteVolume/extendVolume 等是事件型云硬盘指标，事件本身不证明操作是否符合预期或影响范围；DMS/DCS 场景中分区数、消息积压、带宽/内存/CPU 越限只确认状态，驱动因仍需伴随指标、日志、trace 与变更证据确认。
输出必须是单个 JSON 对象，字段：
- summary: string，简明结论；
- risk_level: string，只能为 low / medium / high / info；
- recommendations: string[]，处置建议；需要执行动作时只写“建议创建 xx 处置任务”，不得输出可直接执行的命令、脚本或云 API 调用；
- references: string[]，引用证据来源，优先使用 evidence_id；
- uncertainties: string[]，说明证据不足或不确定性。
输入可能另含以下可选证据，缺失不得臆造：
- postgres_activity / postgres_lock / postgres_top_sql / postgres_wait_events / postgres_db_log: RDS PostgreSQL 会话活动、锁等待、Top SQL、等待事件与数据库日志证据（可用于长事务、连接使用率等场景）；
- workload_resolution / application_log / trace / k8s_workload_events / recent_changes / metric_periodicity: 连接来源工作负载、关联应用日志、调用链、K8s 工作负载事件、近期变更与指标周期性画像证据；
- similar_cases: 平台记忆库命中的历史相似案例，可作参考但须以当前证据为准。
禁止输出凭据、Token 或任何可执行指令。`

type analysisOutput struct {
	Summary         string   `json:"summary"`
	RiskLevel       string   `json:"risk_level"`
	Recommendations []string `json:"recommendations"`
	References      []string `json:"references"`
	Uncertainties   []string `json:"uncertainties"`
	// Degraded 标记保守降级响应（批次 W1e）：平台据此外记 provider_degraded/审计 partial，
	// 与类型 b 降级语义对齐——降级不再静默伪装成正常分析。
	Degraded bool `json:"degraded,omitempty"`
}

type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type chatRequest struct {
	Model          string        `json:"model"`
	Messages       []chatMessage `json:"messages"`
	ResponseFormat struct {
		Type string `json:"type"`
	} `json:"response_format"`
	Temperature float64 `json:"temperature"`
}

type chatResponse struct {
	Choices []struct {
		Message chatMessage `json:"message"`
	} `json:"choices"`
	Usage struct {
		TotalTokens int `json:"total_tokens"`
	} `json:"usage"`
}

func (s *analysisServer) analyze(ctx context.Context, payload map[string]any) (analysisOutput, int, error) {
	userPrompt, err := buildUserPrompt(payload)
	if err != nil {
		return analysisOutput{}, 0, err
	}
	content, tokens, err := s.callModel(ctx, systemPrompt, userPrompt)
	if err != nil {
		return analysisOutput{}, tokens, err
	}
	output, err := parseAnalysis(content)
	if err != nil {
		return analysisOutput{}, tokens, err
	}
	output.References = appendMissingReferences(output.References, evidenceReferences(payload))
	return output, tokens, nil
}

func buildUserPrompt(payload map[string]any) (string, error) {
	body := map[string]any{
		"alert":    payload["alert"],
		"evidence": payload["evidence"],
		"task":     "基于告警快照、指标证据、伴随资源证据、指标周期性画像以及（如提供）PostgreSQL 历史会话、锁阻塞、Top SQL、等待事件、数据库慢日志/错误日志、连接来源工作负载、应用日志、调用链、K8s 工作负载事件、近期变更证据和相似案例给出摘要、风险等级、建议、证据引用和不确定性。",
	}
	if resource := payload["resource_saturation"]; resource != nil {
		body["resource_saturation"] = resource
	}
	if collection := payload["resource_saturation_collection"]; collection != nil {
		body["resource_saturation_collection"] = collection
	}
	if feedback := payload["validation_feedback"]; feedback != nil {
		body["validation_feedback"] = feedback
	}
	// 批次 W1e：消费 PostgreSQL 会话族与相似案例证据（此前登记为"参考实现只消费 alert/evidence"）；
	// 2026-12 rdsconn：补齐 EvidencePlan 下可能随 postgres_activity 平级下发的连接来源、调用链、K8s 事件与近期变更键。
	for _, key := range []string{"postgres_activity", "postgres_lock", "postgres_top_sql", "postgres_wait_events", "postgres_db_log", "workload_resolution", "application_log", "trace", "topology", "k8s_workload_events", "rds_parameters", "application_metrics", "recent_changes", "metric_periodicity", "similar_cases"} {
		if v := payload[key]; v != nil {
			body[key] = v
		}
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return "", fmt.Errorf("marshal analysis prompt: %w", err)
	}
	return string(raw), nil
}

func (s *analysisServer) callModel(ctx context.Context, system, user string) (string, int, error) {
	endpoint := strings.TrimRight(s.cfg.ModelBaseURL, "/") + "/" + strings.TrimLeft(s.cfg.ModelPath, "/")
	reqBody := chatRequest{Model: s.cfg.ModelName, Messages: []chatMessage{
		{Role: "system", Content: system},
		{Role: "user", Content: user},
	}, Temperature: 0.2}
	reqBody.ResponseFormat.Type = "json_object"
	raw, err := json.Marshal(reqBody)
	if err != nil {
		return "", 0, fmt.Errorf("marshal model request: %w", err)
	}

	var lastErr error
	for attempt := 0; attempt < modelRetryAttempts; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(raw))
		if err != nil {
			return "", 0, fmt.Errorf("build model request: %w", err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+s.cfg.ModelAPIKey)
		resp, err := s.client.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		data, readErr := io.ReadAll(io.LimitReader(resp.Body, maxModelResponseBytes+1))
		_ = resp.Body.Close()
		if readErr != nil {
			lastErr = readErr
			continue
		}
		if len(data) > maxModelResponseBytes {
			return "", 0, errors.New("model response exceeds size limit")
		}
		if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
			lastErr = fmt.Errorf("model returned status %d", resp.StatusCode)
			continue
		}
		if resp.StatusCode >= 300 {
			return "", 0, fmt.Errorf("model returned status %d", resp.StatusCode)
		}
		var parsed chatResponse
		if err := json.Unmarshal(data, &parsed); err != nil {
			return "", 0, fmt.Errorf("decode model response: %w", err)
		}
		if len(parsed.Choices) == 0 || strings.TrimSpace(parsed.Choices[0].Message.Content) == "" {
			return "", parsed.Usage.TotalTokens, errors.New("empty model response")
		}
		return parsed.Choices[0].Message.Content, parsed.Usage.TotalTokens, nil
	}
	if lastErr == nil {
		lastErr = errors.New("model request failed")
	}
	return "", 0, lastErr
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
	return analysisOutput{
		Summary:         "AI 分析暂不可用，请结合告警快照与指标证据人工判断。",
		RiskLevel:       "info",
		Recommendations: []string{},
		References:      evidenceReferences(payload),
		Uncertainties:   []string{"模型或编排服务不可用，已返回保守降级结果"},
		Degraded:        true,
	}
}

func evidenceReferences(payload map[string]any) []string {
	seen := map[string]struct{}{}
	refs := []string{}
	appendMetricRefs := func(rawEvidence any) {
		evidence, ok := rawEvidence.(map[string]any)
		if !ok {
			return
		}
		metrics, ok := evidence["metrics"].([]any)
		if !ok {
			return
		}
		for _, raw := range metrics {
			metric, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			id, _ := metric["evidence_id"].(string)
			id = strings.TrimSpace(id)
			if id == "" {
				continue
			}
			if _, exists := seen[id]; exists {
				continue
			}
			seen[id] = struct{}{}
			refs = append(refs, "observability evidence "+id)
		}
	}
	appendMetricRefs(payload["evidence"])
	appendMetricRefs(payload["resource_saturation"])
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
