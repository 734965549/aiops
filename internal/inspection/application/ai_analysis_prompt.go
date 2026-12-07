package application

import (
	"encoding/json"
	"fmt"
	"strings"
)

// inspectionAnalysisSystemPrompt 巡检 AI 分析系统提示词。
//
// 输出契约与 parseAIAnalysisOutput 的校验规则必须保持一致——修改任一处时
// 同步检查另一处（与 analyze-alert 的 prompt/parse 双处同步惯例一致）。
const inspectionAnalysisSystemPrompt = `你是企业运维平台的巡检分析器。输入是一次巡检采集到的结构化证据摘要（指标峰值、错误 Span 计数、错误日志条数等），全部已脱敏。

要求：
1. 只根据输入证据分析，不得臆造证据、服务名或数值；evidence_refs 必须逐条来自输入的 evidence_id，affected_services 必须逐条来自输入证据的 service 字段。
2. 跨证据关联：同一服务的多类证据可以合并为一个发现；证据不足以下结论时宁可少报，不得为凑数产出无证据支撑的发现。
3. 每个发现必须给出 uncertainty，说明结论的局限与缺失证据（例如未覆盖的维度、采样窗口限制）。
4. category 必须是输入 checks 数组中的某一项；risk_level 只能是 low/medium/high/critical；confidence 取 0 到 1，反映证据充分程度而非语气强弱。
5. 输出且只输出一个 JSON 对象，不要输出任何其他文字或 markdown 围栏，格式：
{"findings":[{"category":"metrics.cpu","risk_level":"high","summary":"一句话结论","detail":"分析过程与依据","affected_services":["svc"],"evidence_refs":["ev-xxx"],"confidence":0.8,"uncertainty":"局限性说明","recommendations":[{"title":"建议标题","reason":"建议依据","suggested_action":"具体操作建议"}]}]}
6. findings 最多 20 条，每个发现的 recommendations 最多 3 条、至少 1 条；没有任何值得报告的异常时输出 {"findings":[]}。
7. 建议面向人工排查或只读诊断，不得建议直接重启、删除、变更生产配置；不得输出 SQL、IP 地址、凭据或命令正文。`

// analysisEvidenceInput 喂给模型的单条证据摘要（与 EvidenceSummary 同构的线格式）。
type analysisEvidenceInput struct {
	EvidenceID string  `json:"evidence_id"`
	Check      string  `json:"check"`
	Type       string  `json:"type"`
	Service    string  `json:"service,omitempty"`
	Metric     string  `json:"metric,omitempty"`
	MaxValue   float64 `json:"max_value,omitempty"`
	SpanCount  int     `json:"span_count,omitempty"`
	ErrorSpans int     `json:"error_spans,omitempty"`
	EntryCount int     `json:"entry_count,omitempty"`
}

type analysisPromptInput struct {
	Checks   []string                 `json:"checks"`
	Evidence []analysisEvidenceInput  `json:"evidence"`
}

// buildAnalysisUserPrompt 把本次运行的检查项与证据摘要序列化为模型输入。
// 输入全是已脱敏的计数值与业务 ID，不含日志正文/SQL/连接信息。
func buildAnalysisUserPrompt(checks []string, evidence []EvidenceSummary) string {
	in := analysisPromptInput{
		Checks:   checks,
		Evidence: make([]analysisEvidenceInput, 0, len(evidence)),
	}
	for _, ev := range evidence {
		in.Evidence = append(in.Evidence, analysisEvidenceInput{
			EvidenceID: ev.EvidenceID,
			Check:      ev.Check,
			Type:       ev.Type,
			Service:    ev.Service,
			Metric:     ev.Metric,
			MaxValue:   ev.MaxValue,
			SpanCount:  ev.SpanCount,
			ErrorSpans: ev.ErrorSpans,
			EntryCount: ev.EntryCount,
		})
	}
	raw, err := json.Marshal(in)
	if err != nil {
		// 输入全是可序列化基础类型，正常不会失败；失败时退化为计数描述，
		// 模型输出几乎必然非法并触发规则兜底，不伪造输入。
		return fmt.Sprintf("输入序列化失败，请输出 {\"findings\":[]}。checks=%s evidence_count=%d",
			strings.Join(checks, ","), len(evidence))
	}
	return "请分析以下巡检证据并按要求输出 JSON：\n" + string(raw)
}
