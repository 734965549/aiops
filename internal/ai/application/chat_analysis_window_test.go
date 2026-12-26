package application

import (
	"strings"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/ai/domain"
)

func analysisTestLocation(t *testing.T) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatalf("load timezone: %v", err)
	}
	return loc
}

func analysisTestTime(t *testing.T, year int, month time.Month, day, hour, minute int) time.Time {
	t.Helper()
	return time.Date(year, month, day, hour, minute, 0, 0, analysisTestLocation(t))
}

func TestParseQuestionAnalysisWindowCommonPhrases(t *testing.T) {
	now := analysisTestTime(t, 2026, time.December, 26, 18, 0)
	loc := analysisTestLocation(t)

	cases := []struct {
		name     string
		question string
		from     time.Time
		to       time.Time
	}{
		{
			name: "今天早上", question: "今天早上 aurora CPU 为什么高",
			from: time.Date(2026, 12, 26, 6, 0, 0, 0, loc), to: time.Date(2026, 12, 26, 12, 0, 0, 0, loc),
		},
		{
			name: "今天上午", question: "今天上午的情况",
			from: time.Date(2026, 12, 26, 6, 0, 0, 0, loc), to: time.Date(2026, 12, 26, 12, 0, 0, 0, loc),
		},
		{
			name: "昨天下午", question: "昨天下午有没有异常",
			from: time.Date(2026, 12, 25, 12, 0, 0, 0, loc), to: time.Date(2026, 12, 25, 18, 0, 0, 0, loc),
		},
		{
			name: "昨晚", question: "昨晚数据库慢了吗",
			from: time.Date(2026, 12, 25, 18, 0, 0, 0, loc), to: time.Date(2026, 12, 26, 6, 0, 0, 0, loc),
		},
		{
			name: "最近 3 小时", question: "最近 3 小时 CPU 趋势",
			from: time.Date(2026, 12, 26, 15, 0, 0, 0, loc), to: now,
		},
		{
			name: "最近 2 天", question: "近 2 天有没有告警",
			from: time.Date(2026, 12, 24, 18, 0, 0, 0, loc), to: now,
		},
		{
			name: "月日早上", question: "12 月 24 日早上 CPU 为什么高",
			from: time.Date(2026, 12, 24, 6, 0, 0, 0, loc), to: time.Date(2026, 12, 24, 12, 0, 0, 0, loc),
		},
		{
			name: "Q2指定日期早上", question: "2026-12-26 早上 aurora-test-gaussdb-02_gz CPU 为什么高",
			from: time.Date(2026, 12, 26, 6, 0, 0, 0, loc), to: time.Date(2026, 12, 26, 12, 0, 0, 0, loc),
		},
		{
			name: "Q3指定日期时间段", question: "分析 aurora-test-gaussdb-02_gz 的 rds001_cpu_util 在 2026-12-26 14:00–16:00 的变化，找出异常和可能原因。",
			from: time.Date(2026, 12, 26, 14, 0, 0, 0, loc), to: time.Date(2026, 12, 26, 16, 0, 0, 0, loc),
		},
		{
			name: "仅时间段当天已过", question: "14:00–16:00 的曲线",
			from: time.Date(2026, 12, 26, 14, 0, 0, 0, loc), to: time.Date(2026, 12, 26, 16, 0, 0, 0, loc),
		},
		{
			name: "昨天全天", question: "erp-crm 昨天报了什么错",
			from: time.Date(2026, 12, 25, 0, 0, 0, 0, loc), to: time.Date(2026, 12, 26, 0, 0, 0, 0, loc),
		},
		{
			name: "今天全天截到现在", question: "2026-12-26 bi-prd-mysql 有没有异常",
			from: time.Date(2026, 12, 26, 0, 0, 0, 0, loc), to: now,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := parseQuestionAnalysisWindow(tc.question, now, loc)
			if !ok {
				t.Fatalf("expected parsed window for %q", tc.question)
			}
			if got.From != tc.from.Unix() || got.To != tc.to.Unix() {
				t.Fatalf("window = %d..%d (%s), want %d..%d", got.From, got.To, got.Label(), tc.from.Unix(), tc.to.Unix())
			}
			if got.Source != analysisWindowSourceQuestion {
				t.Fatalf("source = %q", got.Source)
			}
		})
	}
}

func TestParseQuestionAnalysisWindowCrossDayMonthYearAndFutureClamp(t *testing.T) {
	loc := analysisTestLocation(t)

	// 当天 10:00 问 14:00–16:00：时段还没到，取前一天。
	morningNow := analysisTestTime(t, 2026, time.December, 26, 10, 0)
	w, ok := parseQuestionAnalysisWindow("14:00–16:00 的趋势", morningNow, loc)
	if !ok {
		t.Fatal("expected time range parsed")
	}
	if w.From != time.Date(2026, 12, 25, 14, 0, 0, 0, loc).Unix() ||
		w.To != time.Date(2026, 12, 25, 16, 0, 0, 0, loc).Unix() {
		t.Fatalf("future time range must use previous day: %s", w.Label())
	}

	// 跨年：2027-01-02 问 12月24日早上 → 2026-12-24。
	newYearNow := analysisTestTime(t, 2027, time.January, 2, 10, 0)
	w, ok = parseQuestionAnalysisWindow("12 月 24 日早上发生了什么", newYearNow, loc)
	if !ok {
		t.Fatal("expected month/day parsed")
	}
	if w.From != time.Date(2026, 12, 24, 6, 0, 0, 0, loc).Unix() ||
		w.To != time.Date(2026, 12, 24, 12, 0, 0, 0, loc).Unix() {
		t.Fatalf("cross-year month/day wrong: %s", w.Label())
	}

	// 跨月：2027-01-02 问昨晚 → 2027-01-01 18:00 到 2027-01-02 06:00。
	w, ok = parseQuestionAnalysisWindow("昨晚的日志", newYearNow, loc)
	if !ok {
		t.Fatal("expected last night parsed")
	}
	if w.From != time.Date(2027, 1, 1, 18, 0, 0, 0, loc).Unix() ||
		w.To != time.Date(2027, 1, 2, 6, 0, 0, 0, loc).Unix() {
		t.Fatalf("cross-month last night wrong: %s", w.Label())
	}

	// 结束时间晚于现在时截到现在。
	lateMorningNow := analysisTestTime(t, 2026, time.December, 26, 8, 30)
	w, ok = parseQuestionAnalysisWindow("今天早上怎么了", lateMorningNow, loc)
	if !ok {
		t.Fatal("expected today morning parsed")
	}
	if w.To != lateMorningNow.Unix() || w.From != time.Date(2026, 12, 26, 6, 0, 0, 0, loc).Unix() {
		t.Fatalf("end must clamp to now: %s", w.Label())
	}

	// 超过 30 天截断并标注说明。
	longNow := analysisTestTime(t, 2026, time.December, 26, 18, 0)
	w, ok = parseQuestionAnalysisWindow("最近 60 天趋势", longNow, loc)
	if !ok {
		t.Fatal("expected recent days parsed")
	}
	if w.To-w.From != analysisWindowMaxSeconds || !strings.Contains(w.Note, "30 天") {
		t.Fatalf("long range must clamp to 30 days with note: %+v", w)
	}
}

func TestResolveAnalysisWindowPriorityAndDefault(t *testing.T) {
	now := analysisTestTime(t, 2026, time.December, 26, 18, 0)
	loc := analysisTestLocation(t)
	questionWindow := AnalysisWindow{
		From: time.Date(2026, 12, 26, 6, 0, 0, 0, loc).Unix(),
		To:   time.Date(2026, 12, 26, 12, 0, 0, 0, loc).Unix(),
	}
	pageCtx := domain.SessionContext{
		From: time.Date(2026, 12, 20, 0, 0, 0, 0, loc).Unix(),
		To:   time.Date(2026, 12, 20, 6, 0, 0, 0, loc).Unix(),
	}
	alert := &AlertContext{
		FirstSeenAt: time.Date(2026, 12, 26, 13, 42, 0, 0, loc).Unix(),
		LastSeenAt:  time.Date(2026, 12, 26, 13, 48, 0, 0, loc).Unix(),
	}

	// 问题 > 页面 > time_range > 告警 > 默认。
	got := resolveAnalysisWindowFor(pageCtx, "今天早上 CPU 为什么高", alert, now, "Asia/Shanghai")
	if got.Source != analysisWindowSourceQuestion || got.From != questionWindow.From || got.To != questionWindow.To {
		t.Fatalf("question priority failed: %+v", got)
	}
	got = resolveAnalysisWindowFor(domain.SessionContext{From: pageCtx.From, To: pageCtx.To, TimeRange: "2h"}, "CPU 趋势", alert, now, "Asia/Shanghai")
	if got.Source != analysisWindowSourcePage || got.From != pageCtx.From || got.To != pageCtx.To {
		t.Fatalf("page priority failed: %+v", got)
	}
	got = resolveAnalysisWindowFor(domain.SessionContext{TimeRange: "2h"}, "CPU 趋势", alert, now, "Asia/Shanghai")
	if got.Source != analysisWindowSourceTimeRange || got.To != now.Unix() || got.To-got.From != 2*3600 {
		t.Fatalf("time_range priority failed: %+v", got)
	}
	got = resolveAnalysisWindowFor(domain.SessionContext{}, "CPU 趋势", alert, now, "Asia/Shanghai")
	if got.Source != analysisWindowSourceAlert || got.From != alert.FirstSeenAt-1800 || got.To != alert.LastSeenAt+600 {
		t.Fatalf("alert priority failed: %+v", got)
	}
	got = resolveAnalysisWindowFor(domain.SessionContext{}, "看看 CPU", nil, now, "Asia/Shanghai")
	if got.Source != analysisWindowSourceDefault || got.To != now.Unix() || got.To-got.From != analysisWindowDefaultSeconds || got.Note == "" {
		t.Fatalf("default window failed: %+v", got)
	}
	if label := got.Label(); !strings.Contains(label, "北京时间") {
		t.Fatalf("label must carry business timezone: %s", label)
	}
}

func TestValidateChatSessionContextTimeRejectsInvalidRange(t *testing.T) {
	if err := validateChatSessionContextTime(domain.SessionContext{}); err != nil {
		t.Fatalf("empty context must pass: %v", err)
	}
	if err := validateChatSessionContextTime(domain.SessionContext{From: 100}); err == nil {
		t.Fatal("one-sided range must be rejected")
	}
	if err := validateChatSessionContextTime(domain.SessionContext{From: 200, To: 100}); err == nil {
		t.Fatal("start after end must be rejected")
	}
	if err := validateChatSessionContextTime(domain.SessionContext{From: 100, To: 100 + analysisWindowMaxSeconds + 1}); err == nil {
		t.Fatal("range over 30 days must be rejected")
	}
	if err := validateChatSessionContextTime(domain.SessionContext{From: 100, To: 200}); err != nil {
		t.Fatalf("valid range rejected: %v", err)
	}
}

func TestChooseMetricPeriodForWindowBounds(t *testing.T) {
	cases := []struct {
		name   string
		window int64
		check  func(int) bool
	}{
		{"1h keeps 300s", 3600, func(p int) bool { return p == chatMetricDefaultPeriod }},
		{"7d fits 1440 points", 7 * 24 * 3600, func(p int) bool { return (7*24*3600)/int64(p)+1 <= chatMetricMaxPoints }},
		{"30d uses hourly minimum", 30 * 24 * 3600, func(p int) bool {
			return p >= chatMetricLongWindowMinPeriodSec && (30*24*3600)/int64(p)+1 <= chatMetricMaxPoints
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			period := chooseMetricPeriodForWindow(1000, 1000+tc.window)
			if !tc.check(period) {
				t.Fatalf("window=%d period=%d violates bounds", tc.window, period)
			}
		})
	}
}

func TestSameResourceDifferentWindowsProduceDifferentMetricQueries(t *testing.T) {
	now := analysisTestTime(t, 2026, time.December, 26, 18, 0)
	loc := analysisTestLocation(t)
	alert := evidenceTestAlert()
	oneHour := AnalysisWindow{From: now.Add(-time.Hour).Unix(), To: now.Unix(), Source: analysisWindowSourceQuestion, Timezone: loc.String()}
	sevenDays := AnalysisWindow{From: now.Add(-7 * 24 * time.Hour).Unix(), To: now.Unix(), Source: analysisWindowSourceQuestion, Timezone: loc.String()}

	q1, status, reason := buildMetricEvidenceQueryWithWindow(alert, nil, nil, map[string]any{"metric": "cpu_util"}, now.Unix(), oneHour)
	if status != "" || reason != "" {
		t.Fatalf("1h query failed: %s %s", status, reason)
	}
	q7, status, reason := buildMetricEvidenceQueryWithWindow(alert, nil, nil, map[string]any{"metric": "cpu_util"}, now.Unix(), sevenDays)
	if status != "" || reason != "" {
		t.Fatalf("7d query failed: %s %s", status, reason)
	}
	if q1.From != oneHour.From || q1.To != oneHour.To || q7.From != sevenDays.From || q7.To != sevenDays.To {
		t.Fatalf("windows not applied: q1=%+v q7=%+v", q1, q7)
	}
	if q1.Period == q7.Period {
		t.Fatalf("period must adapt to window: q1=%d q7=%d", q1.Period, q7.Period)
	}
	if q7.To-q7.From > chatMetricMaxLongWindowSec {
		t.Fatalf("7d within 30d limit")
	}
	if q7.From >= q7.To || q7.To-q7.From > chatMetricMaxLongWindowSec {
		t.Fatalf("invalid q7 window: %+v", q7)
	}
}

func TestFreeQuestionMetricQueriesUseUnifiedWindow(t *testing.T) {
	now := int64(1_700_100_000)
	ecs := &AssetContext{
		ResourceID: "res-1", CloudResourceType: "ecs", CloudResourceID: "ecs-1",
		AccountID: "acc-1", Region: "cn-north-4",
		Labels: map[string]string{"namespace": "SYS.ECS", "dim_name": "instance_id", "instance_id": "ecs-1"},
	}
	from := now - 7*24*3600
	window := AnalysisWindow{From: from, To: now, Source: analysisWindowSourceQuestion, Timezone: "Asia/Shanghai"}
	queries := deriveFreeQuestionMetricQueriesForWindow(ecs, window, now)
	if len(queries) != 2 {
		t.Fatalf("queries = %+v", queries)
	}
	for _, q := range queries {
		if q.From != from || q.To != now {
			t.Fatalf("free question window not applied: %+v", q)
		}
		if (q.To-q.From)/int64(q.Period)+1 > chatMetricMaxPoints {
			t.Fatalf("free question window exceeds point cap: %+v", q)
		}
	}
	oneHourNow := int64(1_700_100_000)
	oneHour := AnalysisWindow{From: oneHourNow - 3600, To: oneHourNow, Source: analysisWindowSourceTimeRange, Timezone: "Asia/Shanghai"}
	q1 := deriveFreeQuestionMetricQueriesForWindow(ecs, oneHour, oneHourNow)
	if q1[0].From != oneHour.From || q1[0].Period == queries[0].Period {
		t.Fatalf("1h window must differ from 7d: q1=%+v q7=%+v", q1[0], queries[0])
	}
}

func TestToolBuildersAcceptFromToAndRejectMixedTimeParams(t *testing.T) {
	now := int64(1_800_000_000)
	window := AnalysisWindow{
		From:   time.Date(2026, 12, 24, 6, 0, 0, 0, analysisTestLocation(t)).Unix(),
		To:     time.Date(2026, 12, 24, 12, 0, 0, 0, analysisTestLocation(t)).Unix(),
		Source: analysisWindowSourceQuestion, Timezone: "Asia/Shanghai",
	}
	resource := &AssetContext{AccountID: "acc-1"}

	logQ, status, reason := buildLogSearchQueryWithWindow(resource, map[string]any{}, window, now)
	if status != "" || reason != "" || logQ.From != window.From || logQ.To != window.To || logQ.TimeLabel == "" {
		t.Fatalf("logs default window: %+v status=%s reason=%s", logQ, status, reason)
	}
	if _, status, _ := buildLogSearchQueryWithWindow(resource, map[string]any{"from": window.From, "to": window.To, "minutes": 30}, window, now); status != chatObservationStatusInvalidArgument {
		t.Fatalf("logs mixed from/minutes must be invalid: %s", status)
	}
	if _, status, _ := buildLogSearchQueryWithWindow(resource, map[string]any{"from": window.From}, window, now); status != chatObservationStatusInvalidArgument {
		t.Fatalf("logs one-sided range must be invalid: %s", status)
	}
	if _, status, _ := buildLogSearchQueryWithWindow(resource, map[string]any{"from": window.To, "to": window.From}, window, now); status != chatObservationStatusInvalidArgument {
		t.Fatalf("logs reversed range must be invalid: %s", status)
	}
	if _, status, _ := buildLogSearchQueryWithWindow(resource, map[string]any{"from": window.To, "to": window.To + analysisWindowMaxSeconds + 1}, window, now); status != chatObservationStatusInvalidArgument {
		t.Fatalf("logs over 30d range must be invalid: %s", status)
	}
	explicitLog, status, _ := buildLogSearchQueryWithWindow(resource, map[string]any{"from": window.From, "to": window.To}, window, now)
	if status != "" || explicitLog.From != window.From || explicitLog.To != window.To {
		t.Fatalf("logs explicit range: %+v status=%s", explicitLog, status)
	}

	traceQ, status, _ := buildTraceSearchQueryWithWindow(resource, map[string]any{}, window, now)
	if status != "" || traceQ.From != window.From || traceQ.To != window.To {
		t.Fatalf("traces default window: %+v status=%s", traceQ, status)
	}
	if _, status, _ := buildTraceSearchQueryWithWindow(resource, map[string]any{"from": window.From, "to": window.To, "minutes": 30}, window, now); status != chatObservationStatusInvalidArgument {
		t.Fatalf("traces mixed params must be invalid: %s", status)
	}
	topoQ, status, _ := buildTopologyGetQueryWithWindow(resource, map[string]any{}, window, now)
	if status != "" || topoQ.From != window.From || topoQ.To != window.To {
		t.Fatalf("topology default window: %+v status=%s", topoQ, status)
	}
	if _, status, _ := buildTopologyGetQueryWithWindow(resource, map[string]any{"from": window.From, "to": window.To, "minutes": 60}, window, now); status != chatObservationStatusInvalidArgument {
		t.Fatalf("topology mixed params must be invalid: %s", status)
	}

	changeQ, status, _ := buildChangeListQueryWithWindow(map[string]any{}, window, now)
	changeWindow := analysisChangesWindow(window)
	if status != "" || changeQ.From != changeWindow.From || changeQ.To != changeWindow.To {
		t.Fatalf("changes default window: %+v status=%s", changeQ, status)
	}
	if changeQ.From != window.From-analysisWindowChangesLeadSeconds {
		t.Fatalf("changes window must start 24h earlier: %d vs %d", changeQ.From, window.From)
	}
	if _, status, _ := buildChangeListQueryWithWindow(map[string]any{"from": window.From, "to": window.To, "days": 7}, window, now); status != chatObservationStatusInvalidArgument {
		t.Fatalf("changes mixed params must be invalid: %s", status)
	}
	if _, status, _ := buildChangeListQueryWithWindow(map[string]any{"from": window.To, "to": window.From}, window, now); status != chatObservationStatusInvalidArgument {
		t.Fatalf("changes reversed range must be invalid: %s", status)
	}
}

func TestAnalysisChangesWindowAndSubjectChanged(t *testing.T) {
	base := AnalysisWindow{From: 10 * 24 * 3600, To: 10*24*3600 + 3600, Source: analysisWindowSourceQuestion, Timezone: "Asia/Shanghai"}
	changed := analysisChangesWindow(base)
	if changed.From != base.From-24*3600 || changed.To != base.To {
		t.Fatalf("changes window = %+v", changed)
	}
	before := domain.SessionContext{From: base.From, To: base.To}
	after := domain.SessionContext{From: base.From + 3600, To: base.To + 3600}
	if !diagnosisSubjectChanged(before, after) {
		t.Fatal("from/to change must mark diagnosis subject changed")
	}
}

func TestAnnotateChangeListLocalTimesUsesBeijingTime(t *testing.T) {
	ts := time.Date(2026, 12, 17, 11, 10, 17, 0, analysisTestLocation(t)).Unix()
	items := []ChangeListItem{{CreatedAt: ts, FinishedAt: ts, ScheduledAt: ts}}
	annotateChangeListLocalTimes(items, "Asia/Shanghai")
	if items[0].FinishedAtLocal != "2026-12-17 11:10:17" || items[0].CreatedAtLocal != "2026-12-17 11:10:17" {
		t.Fatalf("local times = %+v", items[0])
	}
}

func TestAlertFactsFallbackToConfiguredTimezoneWithoutMetricEvidence(t *testing.T) {
	loc := analysisTestLocation(t)
	firstSeen := time.Date(2026, 12, 26, 13, 42, 0, 0, loc).Unix()
	data := &chatContextData{
		Timezone: "Asia/Shanghai",
		Alert: &AlertContext{
			Name: "HighCPU", Severity: "p1", Status: "recovered",
			FirstSeenAt: firstSeen, LastSeenAt: firstSeen + 300,
		},
	}
	facts := buildPlatformFacts(data)
	if len(facts) == 0 {
		t.Fatal("expected alert fact")
	}
	statement := facts[0].Statement
	if !strings.Contains(statement, "GMT+8") || strings.Contains(statement, "GMT+0") || !strings.Contains(statement, "13:42") {
		t.Fatalf("alert fact timezone fallback wrong: %s", statement)
	}
}
