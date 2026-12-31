package application

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/ai/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

// 统一分析窗口（步骤 7）：所有自动取证与工具默认时间都从同一窗口结果派生，
// 优先级：问题中写明的时间 > 页面选择 from/to > time_range 时长 > 告警时间 > 默认值。
const (
	analysisWindowSourceQuestion  = "question"
	analysisWindowSourcePage      = "page"
	analysisWindowSourceTimeRange = "time_range"
	analysisWindowSourceAlert     = "alert"
	analysisWindowSourceReused    = "reused_evidence"
	analysisWindowSourceDefault   = "default"

	analysisWindowDefaultSeconds     = int64(3600)
	analysisWindowMaxSeconds         = int64(30 * 24 * 3600)
	analysisWindowChangesLeadSeconds = int64(24 * 3600)
	analysisWindowDefaultNote        = "未识别到明确时间范围，默认分析最近 1 小时"
	analysisWindowClampedNote        = "问题时间范围超过 30 天上限，已按最近 30 天截断"
)

// AnalysisWindow 是统一计算后的分析时段（Unix 秒）及来源。
type AnalysisWindow struct {
	From     int64
	To       int64
	Source   string
	Timezone string
	Note     string
}

// Valid 判定窗口是否可用于查询。
func (w AnalysisWindow) Valid() bool {
	return w.From > 0 && w.To > w.From && w.To-w.From <= analysisWindowMaxSeconds
}

// Label 输出可读时段文本，例如「12-24 06:00–12:00（北京时间）」。
func (w AnalysisWindow) Label() string {
	return formatAnalysisWindowLabel(w.From, w.To, w.Timezone)
}

// PromptData 是进入模型 prompt 的分析窗口结构。
func (w AnalysisWindow) PromptData() map[string]any {
	data := map[string]any{
		"from":     w.From,
		"to":       w.To,
		"source":   w.Source,
		"label":    w.Label(),
		"timezone": EvidenceLocation(w.Timezone).String(),
	}
	if strings.TrimSpace(w.Note) != "" {
		data["note"] = strings.TrimSpace(w.Note)
	}
	return data
}

// validateChatSessionContextTime 校验页面选择的分析时段（from/to）。
func validateChatSessionContextTime(ctx domain.SessionContext) error {
	if ctx.From == 0 && ctx.To == 0 {
		return nil
	}
	if ctx.From <= 0 || ctx.To <= 0 {
		return apperr.New(apperr.CodeInvalidArgument, "from and to must be provided together")
	}
	if ctx.From >= ctx.To {
		return apperr.New(apperr.CodeInvalidArgument, "from must be earlier than to")
	}
	if ctx.To-ctx.From > analysisWindowMaxSeconds {
		return apperr.New(apperr.CodeInvalidArgument, "time range exceeds maximum 30 days")
	}
	return nil
}

// analysisWindowFor 读取上下文已解析窗口，缺失时按会话上下文与告警兜底。
func (s *ChatService) analysisWindowFor(session *domain.Session, data *chatContextData) AnalysisWindow {
	if data != nil && data.AnalysisWindow.Valid() {
		return data.AnalysisWindow
	}
	var ctx domain.SessionContext
	if session != nil {
		ctx = session.Context
	}
	var alert *AlertContext
	if data != nil {
		alert = data.Alert
	}
	return resolveAnalysisWindowFor(ctx, "", alert, s.now(), s.timezone)
}

// annotateChangeListLocalTimes 按业务时区补充本地时间文本，避免模型自行换算 Unix 秒出错。
func annotateChangeListLocalTimes(items []ChangeListItem, timezone string) {
	loc := EvidenceLocation(timezone)
	format := func(ts int64) string {
		if ts <= 0 {
			return ""
		}
		return time.Unix(ts, 0).In(loc).Format("2006-01-02 15:04:05")
	}
	for i := range items {
		items[i].CreatedAtLocal = format(items[i].CreatedAt)
		items[i].ScheduledAtLocal = format(items[i].ScheduledAt)
		items[i].FinishedAtLocal = format(items[i].FinishedAt)
	}
}

// annotateChangeReleaseLocalTimes 为发版事件条目按业务时区标注开始/完成时间（步骤 13）。
func annotateChangeReleaseLocalTimes(items []ChangeListReleaseItem, timezone string) {
	loc := EvidenceLocation(timezone)
	format := func(ts int64) string {
		if ts <= 0 {
			return ""
		}
		return time.Unix(ts, 0).In(loc).Format("2006-01-02 15:04:05")
	}
	for i := range items {
		items[i].StartedAtLocal = format(items[i].StartedAt)
		items[i].FinishedAtLocal = format(items[i].FinishedAt)
	}
}

// annotateObservationWindow 把实际查询时段写入工具观测，供模型引用可读时段。
func annotateObservationWindow(obs *ChatObservation, window AnalysisWindow) {
	if obs == nil {
		return
	}
	if obs.Data == nil {
		obs.Data = map[string]any{}
	}
	obs.Data["from"] = window.From
	obs.Data["to"] = window.To
	obs.Data["time_label"] = window.Label()
	obs.Data["time_source"] = window.Source
	obs.Data["timezone"] = EvidenceLocation(window.Timezone).String()
}

// resolveAnalysisWindowFor 按统一优先级计算会话分析窗口。
func resolveAnalysisWindowFor(sessionContext domain.SessionContext, question string, alert *AlertContext, now time.Time, timezone string) AnalysisWindow {
	if now.IsZero() {
		now = time.Now()
	}
	loc := EvidenceLocation(timezone)
	if w, ok := parseQuestionAnalysisWindow(question, now, loc); ok {
		return w
	}
	if sessionContext.From > 0 || sessionContext.To > 0 {
		if validAnalysisWindowRange(sessionContext.From, sessionContext.To) {
			return AnalysisWindow{
				From: sessionContext.From, To: sessionContext.To,
				Source: analysisWindowSourcePage, Timezone: loc.String(),
			}
		}
	}
	if duration, ok := parseAnalysisTimeRangeDuration(sessionContext.TimeRange); ok {
		nowUnix := now.Unix()
		from := nowUnix - duration
		if from < 0 {
			from = 0
		}
		if validAnalysisWindowRange(from, nowUnix) {
			return AnalysisWindow{From: from, To: nowUnix, Source: analysisWindowSourceTimeRange, Timezone: loc.String()}
		}
	}
	if alert != nil {
		from, to := evidenceTimeWindowAt(alert, now.Unix())
		if validAnalysisWindowRange(from, to) {
			return AnalysisWindow{From: from, To: to, Source: analysisWindowSourceAlert, Timezone: loc.String()}
		}
	}
	nowUnix := now.Unix()
	from := nowUnix - analysisWindowDefaultSeconds
	if from < 0 {
		from = 0
	}
	return AnalysisWindow{
		From: from, To: nowUnix, Source: analysisWindowSourceDefault,
		Timezone: loc.String(), Note: analysisWindowDefaultNote,
	}
}

// analysisChangesWindow 计算变更证据窗口：起点比分析窗口开始早 24 小时，
// 覆盖故障前可能引入问题的变更；总跨度仍受 30 天上限约束。
func analysisChangesWindow(base AnalysisWindow) AnalysisWindow {
	if !base.Valid() {
		return base
	}
	from := base.From - analysisWindowChangesLeadSeconds
	if from < 0 {
		from = 0
	}
	if base.To-from > analysisWindowMaxSeconds {
		from = base.To - analysisWindowMaxSeconds
	}
	return AnalysisWindow{
		From: from, To: base.To, Source: base.Source,
		Timezone: base.Timezone, Note: base.Note,
	}
}

// chooseMetricPeriodForWindow 按窗口长度选择默认指标粒度，满足现有上限：
// 最多 1440 点；超过 7 天时粒度不小于 3600 秒；总窗口最长 30 天。
func chooseMetricPeriodForWindow(from, to int64) int {
	window := to - from
	if window <= 0 {
		window = analysisWindowDefaultSeconds
	}
	period := chatMetricDefaultPeriod
	if window > chatMetricMaxWindowSec && period < chatMetricLongWindowMinPeriodSec {
		period = chatMetricLongWindowMinPeriodSec
	}
	// points = window/period + 1 <= chatMetricMaxPoints
	minPeriod := int((window + int64(chatMetricMaxPoints) - 2) / int64(chatMetricMaxPoints-1))
	if minPeriod > period {
		period = minPeriod
	}
	if period > 60 {
		period = ((period + 59) / 60) * 60
	}
	if window > chatMetricMaxWindowSec && period < chatMetricLongWindowMinPeriodSec {
		period = chatMetricLongWindowMinPeriodSec
	}
	if period < chatMetricMinPeriod {
		period = chatMetricMinPeriod
	}
	return period
}

// fitMetricPeriodForWindow 对自动推导的指标粒度做窗口约束修正；模型显式指定 period 时仍走严格校验。
func fitMetricPeriodForWindow(period int, from, to int64) int {
	if period <= 0 {
		return chooseMetricPeriodForWindow(from, to)
	}
	window := to - from
	if window <= 0 {
		return period
	}
	if window > chatMetricMaxWindowSec && period < chatMetricLongWindowMinPeriodSec {
		period = chatMetricLongWindowMinPeriodSec
	}
	minPeriod := int((window + int64(chatMetricMaxPoints) - 2) / int64(chatMetricMaxPoints-1))
	if minPeriod > period {
		period = minPeriod
	}
	if period > 60 {
		period = ((period + 59) / 60) * 60
	}
	if window > chatMetricMaxWindowSec && period < chatMetricLongWindowMinPeriodSec {
		period = chatMetricLongWindowMinPeriodSec
	}
	if period < chatMetricMinPeriod {
		period = chatMetricMinPeriod
	}
	return period
}

func validAnalysisWindowRange(from, to int64) bool {
	if from <= 0 || to <= from {
		return false
	}
	return to-from <= analysisWindowMaxSeconds
}

var analysisDurationPattern = regexp.MustCompile(`^\s*([0-9]{1,5})\s*([mhdMHD])\s*$`)

func parseAnalysisTimeRangeDuration(raw string) (int64, bool) {
	match := analysisDurationPattern.FindStringSubmatch(strings.TrimSpace(raw))
	if len(match) != 3 {
		return 0, false
	}
	n, err := strconv.ParseInt(match[1], 10, 64)
	if err != nil || n <= 0 {
		return 0, false
	}
	unit := strings.ToLower(match[2])
	multiplier := int64(60)
	switch unit {
	case "h":
		multiplier = 3600
	case "d":
		multiplier = 24 * 3600
	}
	seconds := n * multiplier
	if seconds <= 0 || seconds > analysisWindowMaxSeconds {
		return 0, false
	}
	return seconds, true
}

func finalizeQuestionWindow(from, to int64, now time.Time, loc *time.Location) (AnalysisWindow, bool) {
	nowUnix := now.Unix()
	if to > nowUnix {
		to = nowUnix
	}
	if from <= 0 || to <= from {
		return AnalysisWindow{}, false
	}
	note := ""
	if to-from > analysisWindowMaxSeconds {
		from = to - analysisWindowMaxSeconds
		note = analysisWindowClampedNote
	}
	return AnalysisWindow{
		From: from, To: to, Source: analysisWindowSourceQuestion,
		Timezone: loc.String(), Note: note,
	}, true
}

// formatAnalysisWindowLabel 把 Unix 秒窗口格式化为业务时区的可读文本。
func formatAnalysisWindowLabel(from, to int64, timezone string) string {
	if from <= 0 || to <= 0 {
		return ""
	}
	loc := EvidenceLocation(timezone)
	fromTime := time.Unix(from, 0).In(loc)
	toTime := time.Unix(to, 0).In(loc)
	var span string
	switch {
	case fromTime.Year() == toTime.Year() && fromTime.YearDay() == toTime.YearDay():
		span = fmt.Sprintf("%s–%s", fromTime.Format("01-02 15:04"), toTime.Format("15:04"))
	case fromTime.Year() == toTime.Year():
		span = fmt.Sprintf("%s–%s", fromTime.Format("01-02 15:04"), toTime.Format("01-02 15:04"))
	default:
		span = fmt.Sprintf("%s–%s", fromTime.Format("2006-01-02 15:04"), toTime.Format("2006-01-02 15:04"))
	}
	return span + "（" + analysisTimezoneLabel(timezone) + "）"
}

func analysisTimezoneLabel(timezone string) string {
	loc := EvidenceLocation(timezone)
	name := strings.TrimSpace(loc.String())
	switch name {
	case "UTC", "Etc/UTC":
		return "UTC"
	case "Asia/Shanghai", "Asia/Chongqing":
		return "北京时间"
	default:
		if name == "" {
			return "UTC"
		}
		return name
	}
}

// evidenceTimeWindowAt 是 evidenceTimeWindow 的确定性版本：以传入的 now 判断窗口上限。
func evidenceTimeWindowAt(alert *AlertContext, nowUnix int64) (int64, int64) {
	from := nowUnix - evidenceMinWindow
	if alert.FirstSeenAt > 0 {
		from = alert.FirstSeenAt - evidenceWindowBefore
	}
	to := nowUnix
	if alert.LastSeenAt > 0 {
		to = alert.LastSeenAt + evidenceWindowAfter
	}
	if to <= from {
		to = from + evidenceMinWindow
	}
	if to > nowUnix {
		to = nowUnix
	}
	if from >= to {
		from = to - evidenceMinWindow
	}
	if to-from > evidenceMaxWindow {
		from = to - evidenceMaxWindow
	}
	if from < 0 {
		from = 0
	}
	return from, to
}
