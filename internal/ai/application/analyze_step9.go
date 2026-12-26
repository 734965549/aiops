package application

import (
	"strings"
	"time"

	"github.com/734965549/aiops/internal/ai/domain"
)

// 步骤 9：告警分析弹窗的日志开关与时间范围真正参与取证。
const (
	// userLogsNotSelectedNote 写入 AnalyzeAlertResult.EvidenceNotes 与模型 payload，
	// 说明用户主动取消“包含日志”，应用日志/数据库日志/调用链未采集不按数据缺失处理。
	userLogsNotSelectedNote = "用户未选择日志，已跳过应用日志、数据库日志与调用链采集"
	// userLogsNotSelectedReason 写入覆盖度/诊断条目的原因文本。
	userLogsNotSelectedReason = "用户未选择日志"
)

// AnalyzeWindowMeta 是 analyze-alert 响应中回显的分析时段（步骤 7/9 统一窗口口径）。
type AnalyzeWindowMeta struct {
	From     int64  `json:"from"`
	To       int64  `json:"to"`
	Source   string `json:"source"`
	Timezone string `json:"timezone"`
	Label    string `json:"label"`
	Note     string `json:"note,omitempty"`
}

// SetEvidenceChainBudget 设置告警分析确定性取证链总预算；<=0 时保持默认 90s，
// 与 AI 助手 ChatService.SetEvidenceChainBudget 使用同一配置项（ai.evidence_chain_timeout_s）。
func (s *AnalyzeService) SetEvidenceChainBudget(budget time.Duration) {
	if s != nil {
		s.evidenceChainBudget = budget
	}
}

// evidenceChainBudgetValue 返回取证链预算；未注入时与 AI 助手一致默认 90s。
func (s *AnalyzeService) evidenceChainBudgetValue() time.Duration {
	if s == nil || s.evidenceChainBudget <= 0 {
		return chatDefaultEvidenceChainBudget
	}
	return s.evidenceChainBudget
}

// currentTime 返回分析服务当前时间（测试可注入）。
func (s *AnalyzeService) currentTime() time.Time {
	if s != nil && s.now != nil {
		return s.now()
	}
	return time.Now()
}

// resolveAnalyzeWindow 复用步骤 7 的统一分析窗口：弹窗 time_range 支持 30m/2h 等时长，
// 也支持“昨天 14:00-16:00”等自然语言范围；为空时按告警时间窗口自动推导。
func resolveAnalyzeWindow(raw string, alert *AlertContext, now time.Time, timezone string) AnalysisWindow {
	raw = strings.TrimSpace(raw)
	var ctx domain.SessionContext
	if raw != "" {
		ctx.TimeRange = raw
	}
	return resolveAnalysisWindowFor(ctx, raw, alert, now, timezone)
}

// newAnalyzeWindowMeta 转换为响应可序列化的分析时段（无效窗口返回 nil）。
func newAnalyzeWindowMeta(window AnalysisWindow) *AnalyzeWindowMeta {
	if !window.Valid() {
		return nil
	}
	return &AnalyzeWindowMeta{
		From: window.From, To: window.To, Source: window.Source,
		Timezone: EvidenceLocation(window.Timezone).String(),
		Label:    window.Label(), Note: strings.TrimSpace(window.Note),
	}
}

// userSkippedLogEvidenceTypes 是用户取消“包含日志”后不应按数据缺失展示的证据类型
// （应用日志、数据库日志、调用链以及由日志派生的事务结束方式）。
var userSkippedLogEvidenceTypes = map[string]bool{
	"application_log":  true,
	"application_logs": true,
	"trace":            true,
	"call_chain_trace": true,
	"postgres_db_log":  true,
	"postgres_db_logs": true,
	"session_end":      true,
}

// applyUserSkippedLogsDiagnosis 在用户未选择日志时：
// 1) 从 missing_evidence / 假设缺失项中移除日志与链路（不按数据缺失处理）；
// 2) 覆盖度条目改为 not_applicable 并写“用户未选择日志”，清空 gap_code/gap_tool；
// 3) 重算应用原因必需组，避免把主动跳过的日志算成缺失。
func applyUserSkippedLogsDiagnosis(diagnosis *ChatDiagnosis, data *chatContextData) {
	if diagnosis == nil || data == nil || !data.LogsNotSelected {
		return
	}
	filter := func(items []string) []string {
		out := make([]string, 0, len(items))
		for _, item := range items {
			if userSkippedLogEvidenceTypes[item] {
				continue
			}
			out = append(out, item)
		}
		return out
	}
	diagnosis.MissingEvidence = filter(diagnosis.MissingEvidence)
	for i := range diagnosis.Hypotheses {
		diagnosis.Hypotheses[i].MissingEvidence = filter(diagnosis.Hypotheses[i].MissingEvidence)
	}
	coverage := diagnosis.Coverage
	if coverage == nil {
		return
	}
	for i := range coverage.Items {
		item := &coverage.Items[i]
		if !userSkippedLogEvidenceTypes[item.Evidence] {
			continue
		}
		item.Status = EvidenceCoverageNotApplicable
		item.Reason = userLogsNotSelectedReason
		item.EvidenceID = ""
		item.GapCode = ""
		item.GapTool = ""
	}
	coverage.RequiredMissing = filter(coverage.RequiredMissing)
	if coverage.ApplicationCause != nil {
		summary := summarizeApplicationCauseCoverage(coverage.Items)
		missing := make([]string, 0, len(summary.Missing))
		for _, item := range summary.Missing {
			if item == "call_chain_trace_or_application_logs" || item == "session_end" {
				continue
			}
			missing = append(missing, item)
		}
		coverage.ApplicationCause = &ApplicationCauseCoverage{
			Satisfied: len(missing) == 0,
			Missing:   missing,
		}
	}
}
