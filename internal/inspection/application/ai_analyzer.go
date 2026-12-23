package application

import (
	"context"

	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/734965549/aiops/pkg/logger"
)

// 分析路径模式。run 级语义：一次运行的 Analyze 只走一条路径。
const (
	// AnalysisModeAI 模型产出合法结论。
	AnalysisModeAI = "ai"
	// AnalysisModeRule 未尝试 AI 路径（开关关闭、无可用模型或无证据）。
	AnalysisModeRule = "rule"
	// AnalysisModeRuleFallback 已尝试 AI 路径但失败（调用错误/输出非法），
	// 回退固定规则；FallbackReason 记录机器可读原因。
	AnalysisModeRuleFallback = "rule_fallback"
)

// AnalysisOutcome 一次巡检分析的输出与路径元数据。
type AnalysisOutcome struct {
	Results        []AnalysisResult
	Mode           string
	FallbackReason string
}

// AnalysisModelPort 巡检 AI 分析的模型调用端口（平台级结构化单发）。
//
// 与服务身份双判（ai/infrastructure/asset）同一先例：巡检是平台发起的
// 自动化分析（手动/定时/告警触发），定时与告警触发没有可继承的用户身份，
// 因此不经用户工具权限网关；安全边界由「只读分析、不产生执行动作」承载——
// 建议转执行仍走 Execution 原有权限/确认/审计链。
type AnalysisModelPort interface {
	// Available 报告当前是否配置了可用分析模型（启用中的类型 b provider）。
	Available() bool
	// CompleteAnalysis 执行一次结构化单发分析，返回模型原始文本。
	CompleteAnalysis(ctx context.Context, systemPrompt, userPrompt string) (string, error)
}

// AIAnalyzer 在规则分析器之上叠加 AI 分析路径：模型可用且输出合法时采用
// 模型结论；任何失败（无模型/调用错误/输出非法/超时）回退固定规则路径，
// 并如实登记回退原因。采集路径完全委托规则分析器，两条分析路径消费同一
// 脱敏证据链。
type AIAnalyzer struct {
	rules   *EvidenceAnalyzer
	model   AnalysisModelPort
	enabled bool
}

// NewAIAnalyzer 构造 AI 增强分析器；rules 必填（兜底路径），model 可 nil
//（nil 等价于无模型，恒走规则路径）。
func NewAIAnalyzer(rules *EvidenceAnalyzer, model AnalysisModelPort, enabled bool) *AIAnalyzer {
	return &AIAnalyzer{rules: rules, model: model, enabled: enabled}
}

// CollectEvidence 委托规则分析器——采集语义不因 AI 路径改变。
func (a *AIAnalyzer) CollectEvidence(ctx context.Context, actor Actor, input CheckEvidenceInput) (*EvidenceSummary, error) {
	if a == nil || a.rules == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "inspection analyzer is not configured")
	}
	return a.rules.CollectEvidence(ctx, actor, input)
}

// CollectContextEvidence 委托规则分析器采集调用拓扑等上下文证据。
func (a *AIAnalyzer) CollectContextEvidence(ctx context.Context, actor Actor, input ContextEvidenceInput) ([]EvidenceSummary, error) {
	if a == nil || a.rules == nil {
		return nil, nil
	}
	return a.rules.CollectContextEvidence(ctx, actor, input)
}

// Analyze 按 AI 优先、规则兜底分流。规则路径行为与 EvidenceAnalyzer 逐字节一致。
func (a *AIAnalyzer) Analyze(ctx context.Context, checks []string, evidence []EvidenceSummary) (*AnalysisOutcome, error) {
	if a == nil || a.rules == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "inspection analyzer is not configured")
	}
	if !a.enabled {
		return a.rules.Analyze(ctx, checks, evidence)
	}
	if a.model == nil || !a.model.Available() {
		return a.rules.Analyze(ctx, checks, evidence)
	}
	if len(evidence) == 0 {
		// 无证据时模型无输入可依，直接走规则（产出空结果集），不记 fallback——
		// 这不是 AI 失败，是无米之炊的固有语义。
		return a.rules.Analyze(ctx, checks, evidence)
	}

	raw, err := a.model.CompleteAnalysis(ctx, inspectionAnalysisSystemPrompt, buildAnalysisUserPrompt(checks, evidence))
	if err != nil {
		logger.From(ctx).Warn("inspection ai analysis invoke failed, falling back to rules",
			logger.Error(err))
		return a.fallback(ctx, checks, evidence, "model_invoke_failed")
	}
	results, validateErr := parseAIAnalysisOutput(raw, checks, evidence)
	if validateErr != nil {
		logger.From(ctx).Warn("inspection ai analysis output invalid, falling back to rules",
			logger.String("reason", validateErr.Error()))
		return a.fallback(ctx, checks, evidence, "model_output_invalid")
	}
	return &AnalysisOutcome{Results: results, Mode: AnalysisModeAI}, nil
}

func (a *AIAnalyzer) fallback(ctx context.Context, checks []string, evidence []EvidenceSummary, reason string) (*AnalysisOutcome, error) {
	outcome, err := a.rules.Analyze(ctx, checks, evidence)
	if err != nil {
		return nil, err
	}
	if outcome == nil {
		outcome = &AnalysisOutcome{}
	}
	outcome.Mode = AnalysisModeRuleFallback
	outcome.FallbackReason = reason
	return outcome, nil
}
