package application

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// 模型输出文本字段长度上限。长度超限按截断处理（展示边界，不影响正确性）；
// 必填字段为空则整条输出非法（内容缺失是正确性问题），触发规则兜底。
const (
	aiFindingSummaryMaxLen     = 500
	aiFindingDetailMaxLen      = 4000
	aiFindingUncertaintyMaxLen = 1000
	aiRecTitleMaxLen           = 200
	aiRecReasonMaxLen          = 1000
	aiRecActionMaxLen          = 1000
	aiRecStepMaxLen            = 300
	aiRecSolutionMaxLen        = 1000
	aiMaxSolutionSteps         = 8
	aiMaxFindings              = 20
	aiMaxRecsPerFinding        = 3
)

// aiAnalysisOutput 模型输出的线格式（与 inspectionAnalysisSystemPrompt 契约一致）。
type aiAnalysisOutput struct {
	Findings []aiFindingOutput `json:"findings"`
}

type aiFindingOutput struct {
	Category         string             `json:"category"`
	RiskLevel        string             `json:"risk_level"`
	Summary          string             `json:"summary"`
	Detail           string             `json:"detail"`
	AffectedServices []string           `json:"affected_services"`
	EvidenceRefs     []string           `json:"evidence_refs"`
	Confidence       *float64           `json:"confidence"`
	Uncertainty      string             `json:"uncertainty"`
	Recommendations  []aiRecOutput      `json:"recommendations"`
}

type aiRecOutput struct {
	Title           string   `json:"title"`
	Reason          string   `json:"reason"`
	SuggestedAction string   `json:"suggested_action"`
	Steps           []string `json:"steps"`
	Impact          string   `json:"impact"`
	Verification    string   `json:"verification"`
	Rollback        string   `json:"rollback"`
	ExpectedEffect  string   `json:"expected_effect"`
}

// parseAIAnalysisOutput 解析并校验模型输出。任何违反输出契约的内容（非法
// JSON、幻觉 evidence_ref/服务名、越界 risk/confidence、缺失必填字段）都使
// 整体输出非法——调用方回退规则路径，不做部分保留（部分保留会把幻觉与真实
// 分析混杂进同一运行，违背诚实语义）。
//
// 平台执行安全不变量在此强制而非信任模型：CanCreateExecution 由 category
// 查表派生，建议风险等级由发现风险按规则降级推导——模型只提供文本内容。
func parseAIAnalysisOutput(raw string, checks []string, evidence []EvidenceSummary) ([]AnalysisResult, error) {
	content := strings.TrimSpace(raw)
	// 宽容剥离 markdown 围栏（模型常见违规形态），再提取首个 JSON 对象。
	content = strings.TrimPrefix(content, "```json")
	content = strings.TrimPrefix(content, "```")
	content = strings.TrimSuffix(content, "```")
	start := strings.Index(content, "{")
	end := strings.LastIndex(content, "}")
	if start < 0 || end <= start {
		return nil, errors.New("no json object in model output")
	}
	var out aiAnalysisOutput
	if err := json.Unmarshal([]byte(content[start:end+1]), &out); err != nil {
		return nil, fmt.Errorf("decode findings json: %w", err)
	}
	if out.Findings == nil {
		return nil, errors.New("findings field is required")
	}
	if len(out.Findings) > aiMaxFindings {
		return nil, fmt.Errorf("findings count %d exceeds limit %d", len(out.Findings), aiMaxFindings)
	}

	checkSet := map[string]bool{}
	for _, c := range checks {
		checkSet[c] = true
	}
	evidenceIDs := map[string]bool{}
	services := map[string]bool{}
	for _, ev := range evidence {
		if ev.EvidenceID != "" {
			evidenceIDs[ev.EvidenceID] = true
		}
		if ev.Service != "" {
			services[ev.Service] = true
		}
	}

	results := make([]AnalysisResult, 0, len(out.Findings))
	for i, f := range out.Findings {
		result, err := validateAIFinding(f, checkSet, evidenceIDs, services)
		if err != nil {
			return nil, fmt.Errorf("finding[%d]: %w", i, err)
		}
		results = append(results, *result)
	}
	return results, nil
}

func validateAIFinding(f aiFindingOutput, checkSet, evidenceIDs, services map[string]bool) (*AnalysisResult, error) {
	category := strings.TrimSpace(f.Category)
	if !checkSet[category] {
		return nil, fmt.Errorf("category %q is not one of the input checks", category)
	}
	risk := strings.TrimSpace(f.RiskLevel)
	switch risk {
	case "low", "medium", "high", "critical":
	default:
		return nil, fmt.Errorf("risk_level %q is invalid", risk)
	}
	summary := strings.TrimSpace(f.Summary)
	if summary == "" {
		return nil, errors.New("summary is required")
	}
	uncertainty := strings.TrimSpace(f.Uncertainty)
	if uncertainty == "" {
		return nil, errors.New("uncertainty is required")
	}
	if len(f.EvidenceRefs) == 0 {
		return nil, errors.New("evidence_refs must not be empty")
	}
	refs := make([]string, 0, len(f.EvidenceRefs))
	for _, ref := range f.EvidenceRefs {
		ref = strings.TrimSpace(ref)
		if !evidenceIDs[ref] {
			return nil, fmt.Errorf("evidence_ref %q is not one of the collected evidence ids", ref)
		}
		refs = append(refs, ref)
	}
	confidence := 0.5
	if f.Confidence != nil {
		if *f.Confidence < 0 || *f.Confidence > 1 {
			return nil, fmt.Errorf("confidence %v out of range [0,1]", *f.Confidence)
		}
		confidence = *f.Confidence
	}
	affected := make([]AffectedResourceDTO, 0, len(f.AffectedServices))
	for _, svc := range f.AffectedServices {
		svc = strings.TrimSpace(svc)
		if svc == "" {
			continue
		}
		if !services[svc] {
			return nil, fmt.Errorf("affected_service %q is not one of the evidence services", svc)
		}
		affected = append(affected, AffectedResourceDTO{Type: "service", ID: svc, Name: svc})
	}
	if len(f.Recommendations) == 0 {
		return nil, errors.New("recommendations must not be empty")
	}
	if len(f.Recommendations) > aiMaxRecsPerFinding {
		return nil, fmt.Errorf("recommendations count %d exceeds limit %d", len(f.Recommendations), aiMaxRecsPerFinding)
	}

	// 平台派生执行语义：是否可转执行由 category 查表（与规则路径同一张表），
	// 风险等级按规则路径同一降级推导——模型不控制执行安全边界。
	canExec := canCreateExecutionForCheck(category)
	recRisk := risk
	if canExec && (risk == "high" || risk == "critical") {
		recRisk = "medium"
	}
	recs := make([]RecommendationDraft, 0, len(f.Recommendations))
	for _, r := range f.Recommendations {
		title := strings.TrimSpace(r.Title)
		reason := strings.TrimSpace(r.Reason)
		action := strings.TrimSpace(r.SuggestedAction)
		if title == "" || reason == "" || action == "" {
			return nil, errors.New("recommendation title/reason/suggested_action are all required")
		}
		if len(r.Steps) > aiMaxSolutionSteps {
			return nil, fmt.Errorf("recommendation steps count %d exceeds limit %d", len(r.Steps), aiMaxSolutionSteps)
		}
		steps := make([]string, 0, len(r.Steps))
		for _, step := range r.Steps {
			step = strings.TrimSpace(step)
			if step == "" {
				continue
			}
			steps = append(steps, truncateRunes(step, aiRecStepMaxLen))
		}
		draft := RecommendationDraft{
			Title:              truncateRunes(title, aiRecTitleMaxLen),
			Reason:             truncateRunes(reason, aiRecReasonMaxLen),
			SuggestedAction:    truncateRunes(action, aiRecActionMaxLen),
			RiskLevel:          recRisk,
			CanCreateExecution: canExec,
			Confidence:         confidence,
			Uncertainty:        truncateRunes(uncertainty, aiFindingUncertaintyMaxLen),
			Steps:              steps,
			Impact:             truncateRunes(strings.TrimSpace(r.Impact), aiRecSolutionMaxLen),
			Verification:       truncateRunes(strings.TrimSpace(r.Verification), aiRecSolutionMaxLen),
			Rollback:           truncateRunes(strings.TrimSpace(r.Rollback), aiRecSolutionMaxLen),
			ExpectedEffect:     truncateRunes(strings.TrimSpace(r.ExpectedEffect), aiRecSolutionMaxLen),
		}
		// 模型未提供结构化方案字段时以平台模板兜底，保证每条建议都有可验证、
		// 可回滚的结构化方案；模型提供的内容优先保留。
		applySolutionTemplate(&draft, category)
		recs = append(recs, draft)
	}

	return &AnalysisResult{
		Category:          category,
		RiskLevel:         risk,
		Summary:           truncateRunes(summary, aiFindingSummaryMaxLen),
		Detail:            truncateRunes(strings.TrimSpace(f.Detail), aiFindingDetailMaxLen),
		AffectedResources: affected,
		EvidenceRefs:      refs,
		Confidence:        confidence,
		Uncertainty:       truncateRunes(uncertainty, aiFindingUncertaintyMaxLen),
		Recommendations:   recs,
	}, nil
}

func truncateRunes(s string, max int) string {
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return string(runes[:max])
}
