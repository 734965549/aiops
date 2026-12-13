// 缺口整改 AI 叙述增强（批次 G5，证据完备性 P2-1 增强）。
//
// 与 dashboard ai-focus / 变更风险分析 / 工单摘要同一先例：类型 b 结构化单发，
// 输入仅为聚合视图已产出的事实层（缺口码/告警数/探测状态/确定性整改映射），
// 输出为建议性叙述、不构成事实证据，不落库不缓存（本页 admin 专用，每次实时生成）。
// 反臆造不变量：模型输出引用闭集外缺口码的条目一律丢弃；全部臆造按 output_parse_failed 降级。
// 降级语义五类与 ai-focus 对齐，端点永不失败：service_disabled / no_enabled_chat_model /
// input_collection_failed / model_call_failed / output_parse_failed。
package application

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"time"
)

const evidenceGapNarrativeMaxItems = 5

// narrativeFactInputCap 是输入事实的缺口码条数上限（聚合视图已按优先级排序，取头部）。
const narrativeFactInputCap = 10

// narrativeEvidenceItemsCap 是每个缺口码带入模型的覆盖项样例上限。
const narrativeEvidenceItemsCap = 5

// GapNarrativeModelPort 类型 b 模型端口（与 FocusModelPort 同形）。
type GapNarrativeModelPort interface {
	Available() bool
	CompleteAnalysis(ctx context.Context, systemPrompt, userPrompt string) (string, error)
}

// NarrativeSummarySource 是叙述服务的事实来源端口（*EvidenceGapService 实现）。
type NarrativeSummarySource interface {
	Summary(ctx context.Context, windowHours int) (*EvidenceGapSummary, error)
}

// EvidenceGapNarrativeItem 是一条按缺口码的叙述建议。
type EvidenceGapNarrativeItem struct {
	GapCode   string `json:"gap_code"`
	Priority  string `json:"priority"` // high/medium/low
	Narrative string `json:"narrative"`
	FactBasis string `json:"fact_basis"`
}

// EvidenceGapNarrative 端点响应；Degraded 语义与 ai-focus 一致——
// 降级时 items 为空的语义是"不可用"而非"无缺口"。
type EvidenceGapNarrative struct {
	Overview    string                     `json:"overview,omitempty"`
	Items       []EvidenceGapNarrativeItem `json:"items"`
	WindowHours int                        `json:"window_hours"`
	GeneratedAt time.Time                  `json:"generated_at"`
	Degraded    bool                       `json:"degraded"`
	Reason      string                     `json:"reason,omitempty"`
}

// EvidenceGapNarrativeService 编排叙述生成：取聚合事实 -> 构造 Prompt -> 校验解析。
type EvidenceGapNarrativeService struct {
	summary NarrativeSummarySource
	model   GapNarrativeModelPort
	nowFn   func() time.Time
}

// NewEvidenceGapNarrativeService 构造服务；summary/model 任一为 nil 时恒降级。
// 类型化 nil（如 (*EvidenceGapService)(nil)）归一化为 nil 接口，避免端口调用 panic。
func NewEvidenceGapNarrativeService(summary NarrativeSummarySource, model GapNarrativeModelPort) *EvidenceGapNarrativeService {
	return &EvidenceGapNarrativeService{summary: normalizeTypedNil(summary), model: normalizeTypedNil(model), nowFn: time.Now}
}

func normalizeTypedNil[T any](port T) T {
	if any(port) == nil {
		return port
	}
	v := reflect.ValueOf(port)
	if v.Kind() == reflect.Ptr && v.IsNil() {
		var zero T
		return zero
	}
	return port
}

func (s *EvidenceGapNarrativeService) now() time.Time {
	if s.nowFn != nil {
		return s.nowFn()
	}
	return time.Now()
}

func (s *EvidenceGapNarrativeService) degraded(windowHours int, reason string) *EvidenceGapNarrative {
	return &EvidenceGapNarrative{
		Items: []EvidenceGapNarrativeItem{}, WindowHours: windowHours,
		GeneratedAt: s.now(), Degraded: true, Reason: reason,
	}
}

// Generate 生成缺口整改叙述；端点语义不返回错误（降级走响应字段）。
func (s *EvidenceGapNarrativeService) Generate(ctx context.Context, windowHours int) (*EvidenceGapNarrative, error) {
	if s == nil || s.summary == nil {
		return s.degraded(windowHours, "service_disabled"), nil
	}
	if s.model == nil || !s.model.Available() {
		return s.degraded(windowHours, "no_enabled_chat_model"), nil
	}
	summary, err := s.summary.Summary(ctx, windowHours)
	if err != nil {
		return s.degraded(windowHours, "input_collection_failed"), nil
	}
	facts := buildNarrativeFacts(summary)
	if len(facts.Gaps) == 0 {
		// 窗口内无缺口是有效事实状态而非降级：无对象可叙述，跳过模型调用。
		return &EvidenceGapNarrative{
			Items: []EvidenceGapNarrativeItem{}, WindowHours: windowHours,
			GeneratedAt: s.now(), Degraded: false,
		}, nil
	}

	systemPrompt, userPrompt := buildGapNarrativePrompts(facts)
	raw, err := s.model.CompleteAnalysis(ctx, systemPrompt, userPrompt)
	if err != nil {
		return s.degraded(windowHours, "model_call_failed"), nil
	}
	overview, items, err := parseGapNarrativeOutput(raw, facts)
	if err != nil {
		return s.degraded(windowHours, "output_parse_failed"), nil
	}
	return &EvidenceGapNarrative{
		Overview: overview, Items: items, WindowHours: windowHours,
		GeneratedAt: s.now(), Degraded: false,
	}, nil
}

// narrativeFacts 是模型输入快照：仅聚合视图事实层，不含告警/输出明细标识。
type narrativeFacts struct {
	WindowHours int                `json:"window_hours"`
	Truncated   bool               `json:"truncated"`
	Gaps        []narrativeFactGap `json:"gaps"`
}

type narrativeFactGap struct {
	GapCode             string              `json:"gap_code"`
	AlertCount          int                 `json:"alert_count"`
	OccurrenceCount     int                 `json:"occurrence_count"`
	EvidenceItems       []string            `json:"evidence_items,omitempty"`
	RemediationAction   string              `json:"remediation_action"`
	RemediationCategory string              `json:"remediation_category"`
	RemediationPriority string              `json:"remediation_priority"`
	RemediationOwner    string              `json:"remediation_owner"`
	RequiresExecution   bool                `json:"requires_execution"`
	Probe               *narrativeFactProbe `json:"probe,omitempty"`
}

type narrativeFactProbe struct {
	TargetsTotal   int    `json:"targets_total"`
	TargetsGap     int    `json:"targets_gap"`
	TargetsError   int    `json:"targets_error"`
	TargetsUnknown int    `json:"targets_unknown"`
	ProbeType      string `json:"probe_type,omitempty"`
}

// buildNarrativeFacts 把聚合视图转为模型输入；输入规模有界（头部缺口码 + 截断覆盖项）。
func buildNarrativeFacts(summary *EvidenceGapSummary) *narrativeFacts {
	facts := &narrativeFacts{WindowHours: summary.WindowHours, Truncated: summary.Truncated, Gaps: []narrativeFactGap{}}
	for i, item := range summary.Items {
		if i >= narrativeFactInputCap {
			break
		}
		gap := narrativeFactGap{
			GapCode:             item.GapCode,
			AlertCount:          item.AlertCount,
			OccurrenceCount:     item.OccurrenceCount,
			RemediationAction:   item.Remediation.Action,
			RemediationCategory: item.Remediation.Category,
			RemediationPriority: item.Remediation.Priority,
			RemediationOwner:    item.Remediation.Owner,
			RequiresExecution:   item.Remediation.RequiresExecution,
		}
		for j, evidenceItem := range item.EvidenceItems {
			if j >= narrativeEvidenceItemsCap {
				break
			}
			gap.EvidenceItems = append(gap.EvidenceItems, evidenceItem)
		}
		if item.Probe != nil {
			gap.Probe = &narrativeFactProbe{
				TargetsTotal:   item.Probe.TargetsTotal,
				TargetsGap:     item.Probe.TargetsGap,
				TargetsError:   item.Probe.TargetsError,
				TargetsUnknown: item.Probe.TargetsUnknown,
				ProbeType:      item.Probe.ProbeType,
			}
		}
		facts.Gaps = append(facts.Gaps, gap)
	}
	return facts
}

const gapNarrativeSystemPrompt = `你是企业运维平台的数据源治理顾问。基于输入的证据缺口聚合事实，输出缺口整改的叙述性增强建议。
硬性要求：
1. 只依据输入事实推理，不得臆造输入中不存在的缺口码、数量或系统状态；
2. 输出严格为 JSON 对象：{"overview":"...","items":[{"gap_code":"...","priority":"high|medium|low","narrative":"...","fact_basis":"..."}]}；
3. items 最多 5 条，按整改优先级排序；每条 gap_code 必须原样取自输入 gaps[].gap_code；
4. narrative 说明该缺口的影响面与整改建议（可引用输入 remediation_action 并补充上下文），fact_basis 必须引用输入中的具体数字（如 alert_count、targets_gap）；
5. overview 用一到两句话概括整体治理态势；requires_execution=true 的整改须提示走执行模块人工确认；
6. 不输出 JSON 以外的任何文字。`

func buildGapNarrativePrompts(facts *narrativeFacts) (string, string) {
	payload, _ := json.Marshal(facts)
	return gapNarrativeSystemPrompt, "证据缺口聚合事实（JSON）：\n" + string(payload)
}

// parseGapNarrativeOutput 宽容解析并校验模型输出：
// 提取首个 JSON 对象；丢弃闭集外 gap_code 条目；事实非空而条目全部臆造视为解析失败。
func parseGapNarrativeOutput(raw string, facts *narrativeFacts) (string, []EvidenceGapNarrativeItem, error) {
	start := strings.Index(raw, "{")
	end := strings.LastIndex(raw, "}")
	if start < 0 || end <= start {
		return "", nil, fmt.Errorf("no json object in model output")
	}
	var parsed struct {
		Overview string                     `json:"overview"`
		Items    []EvidenceGapNarrativeItem `json:"items"`
	}
	if err := json.Unmarshal([]byte(raw[start:end+1]), &parsed); err != nil {
		return "", nil, err
	}
	known := map[string]bool{}
	for _, gap := range facts.Gaps {
		known[gap.GapCode] = true
	}
	items := make([]EvidenceGapNarrativeItem, 0, len(parsed.Items))
	for _, item := range parsed.Items {
		if !known[item.GapCode] {
			continue
		}
		if strings.TrimSpace(item.Narrative) == "" {
			continue
		}
		if item.Priority != "high" && item.Priority != "medium" && item.Priority != "low" {
			item.Priority = "medium"
		}
		items = append(items, item)
		if len(items) >= evidenceGapNarrativeMaxItems {
			break
		}
	}
	if len(facts.Gaps) > 0 && len(parsed.Items) > 0 && len(items) == 0 {
		return "", nil, fmt.Errorf("all narrative items reference unknown gap codes")
	}
	overview := strings.TrimSpace(parsed.Overview)
	if len(overview) > 2000 {
		overview = overview[:2000]
	}
	return overview, items, nil
}
