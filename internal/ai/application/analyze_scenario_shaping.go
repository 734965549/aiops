package application

import "strings"

// applyScenarioPlatformDiagnosisFallback 是 analyze-alert 的专项场景兜底整形。
// 模型正常返回时保留其上下文叙事；模型失败、未产出或只剩本地通用摘要时，
// 用场景包确定性分类与平台建议兜底，避免已确认的饱和状态被“暂无规则”覆盖。
func applyScenarioPlatformDiagnosisFallback(result *AnalyzeAlertResult, baseSummary string, diagnosis *ChatDiagnosis, toolFailed bool) {
	if result == nil || diagnosis == nil {
		return
	}
	switch diagnosis.scenario {
	case DiagnosisScenarioHostSaturation, DiagnosisScenarioRDSConnection, DiagnosisScenarioELB,
		DiagnosisScenarioEVS, DiagnosisScenarioDMS, DiagnosisScenarioDCS,
		DiagnosisScenarioRDSInst, DiagnosisScenarioECSProc, DiagnosisScenarioOBS:
	default:
		return
	}
	if toolFailed || strings.TrimSpace(result.Summary) == "" || result.Summary == baseSummary {
		if statement := strings.TrimSpace(diagnosis.RootCause.Statement); statement != "" {
			result.Summary = statement
		}
	}
	if toolFailed || len(result.Recommendations) == 0 {
		result.Recommendations = diagnosisPlatformRecommendationTexts(diagnosis)
		result.RecommendationItems = diagnosisPlatformRecommendationItems(diagnosis, result.Recommendations)
	}
}
