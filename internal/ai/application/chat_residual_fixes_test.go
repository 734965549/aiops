package application

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/ai/domain"
)

func TestQuestionTimeRelativeDayWithClockRange(t *testing.T) {
	loc := analysisTestLocation(t)
	now := analysisTestTime(t, 2026, time.December, 26, 19, 0)
	cases := []struct {
		question string
		from     time.Time
		to       time.Time
	}{
		{
			question: "昨天 14:00-16:00 CPU 为什么高",
			from:     time.Date(2026, 12, 25, 14, 0, 0, 0, loc),
			to:       time.Date(2026, 12, 25, 16, 0, 0, 0, loc),
		},
		{
			question: "前天 14:00-16:00 CPU 为什么高",
			from:     time.Date(2026, 12, 24, 14, 0, 0, 0, loc),
			to:       time.Date(2026, 12, 24, 16, 0, 0, 0, loc),
		},
		{
			question: "今天 14:00-16:00 CPU 为什么高",
			from:     time.Date(2026, 12, 26, 14, 0, 0, 0, loc),
			to:       time.Date(2026, 12, 26, 16, 0, 0, 0, loc),
		},
		{
			question: "昨天 14点到16点 CPU 为什么高",
			from:     time.Date(2026, 12, 25, 14, 0, 0, 0, loc),
			to:       time.Date(2026, 12, 25, 16, 0, 0, 0, loc),
		},
		{
			question: "14点到16点 CPU 为什么高",
			from:     time.Date(2026, 12, 26, 14, 0, 0, 0, loc),
			to:       time.Date(2026, 12, 26, 16, 0, 0, 0, loc),
		},
	}
	for _, tc := range cases {
		t.Run(tc.question, func(t *testing.T) {
			got, ok := parseQuestionAnalysisWindow(tc.question, now, loc)
			if !ok {
				t.Fatalf("expected parsed window for %q", tc.question)
			}
			if got.From != tc.from.Unix() || got.To != tc.to.Unix() {
				t.Fatalf("window = %d..%d (%s), want %d..%d", got.From, got.To, got.Label(), tc.from.Unix(), tc.to.Unix())
			}
		})
	}
	// 14点到16点在上午 10 点提问时仍取前一天。
	morning := analysisTestTime(t, 2026, time.December, 26, 10, 0)
	got, ok := parseQuestionAnalysisWindow("14点到16点 CPU", morning, loc)
	if !ok || got.From != time.Date(2026, 12, 25, 14, 0, 0, 0, loc).Unix() || got.To != time.Date(2026, 12, 25, 16, 0, 0, 0, loc).Unix() {
		t.Fatalf("future 点 time range must use previous day: %+v", got)
	}
}

func TestQuestionTimeAdditionalCommonPhrases(t *testing.T) {
	loc := analysisTestLocation(t)
	now := analysisTestTime(t, 2026, time.December, 26, 19, 0)
	cases := []struct {
		question string
		from     time.Time
		to       time.Time
	}{
		{question: "最近 30 分钟 CPU 高吗", from: now.Add(-30 * time.Minute), to: now},
		{question: "最近半小时 CPU 高吗", from: now.Add(-30 * time.Minute), to: now},
		{question: "最近一小时 CPU 高吗", from: now.Add(-time.Hour), to: now},
		{question: "最近两个小时 CPU 高吗", from: now.Add(-2 * time.Hour), to: now},
		{question: "最近两天 CPU 高吗", from: now.Add(-48 * time.Hour), to: now},
		{question: "最近一周 CPU 高吗", from: now.Add(-7 * 24 * time.Hour), to: now},
		{
			question: "今早 CPU 为什么高",
			from:     time.Date(2026, 12, 26, 6, 0, 0, 0, loc),
			to:       time.Date(2026, 12, 26, 12, 0, 0, 0, loc),
		},
		{
			question: "12-24 早上 CPU 为什么高",
			from:     time.Date(2026, 12, 24, 6, 0, 0, 0, loc),
			to:       time.Date(2026, 12, 24, 12, 0, 0, 0, loc),
		},
		{
			question: "12/24 早上 CPU 为什么高",
			from:     time.Date(2026, 12, 24, 6, 0, 0, 0, loc),
			to:       time.Date(2026, 12, 24, 12, 0, 0, 0, loc),
		},
		{
			question: "12月24号 CPU 为什么高",
			from:     time.Date(2026, 12, 24, 0, 0, 0, 0, loc),
			to:       time.Date(2026, 12, 25, 0, 0, 0, 0, loc),
		},
		{
			question: "12月24号早上 CPU 为什么高",
			from:     time.Date(2026, 12, 24, 6, 0, 0, 0, loc),
			to:       time.Date(2026, 12, 24, 12, 0, 0, 0, loc),
		},
		{
			question: "2026-12-26 14点到16点 CPU 为什么高",
			from:     time.Date(2026, 12, 26, 14, 0, 0, 0, loc),
			to:       time.Date(2026, 12, 26, 16, 0, 0, 0, loc),
		},
	}
	for _, tc := range cases {
		t.Run(tc.question, func(t *testing.T) {
			got, ok := parseQuestionAnalysisWindow(tc.question, now, loc)
			if !ok {
				t.Fatalf("expected parsed window for %q", tc.question)
			}
			if got.From != tc.from.Unix() || got.To != tc.to.Unix() {
				t.Fatalf("window = %d..%d (%s), want %d..%d", got.From, got.To, got.Label(), tc.from.Unix(), tc.to.Unix())
			}
		})
	}
	// 12-24 / 12月24号 在 1 月初应落到上一年。
	newYear := analysisTestTime(t, 2027, time.January, 2, 10, 0)
	for _, q := range []string{"12-24 早上 CPU", "12/24 早上 CPU", "12月24号早上 CPU"} {
		got, ok := parseQuestionAnalysisWindow(q, newYear, loc)
		if !ok || got.From != time.Date(2026, 12, 24, 6, 0, 0, 0, loc).Unix() {
			t.Fatalf("%q cross-year wrong: %+v", q, got)
		}
	}
}

func TestSubjectMultiAndClassIgnoreTimeAndSqlCounters(t *testing.T) {
	for _, q := range []string{
		"最近 3 个小时 CPU 为什么高",
		"最近 2 个小时有没有异常",
		"3 个慢 SQL 怎么优化",
		"5 个慢查询导致 CPU 高吗",
	} {
		if subjectRequestsMultiple(q) {
			t.Fatalf("counter in %q must not be treated as multiple resources", q)
		}
		if isResourceClassQuestion(q) {
			t.Fatalf("counter in %q must not trigger class clarification", q)
		}
	}
	if !subjectRequestsMultiple("mysql-prod 这 6 个实例的 CPU 怎么了") {
		t.Fatal("6 个实例 must be detected as multiple resources")
	}
	if !subjectRequestsMultiple("两个实例的 CPU 对比") {
		t.Fatal("两个实例 must be detected as multiple resources")
	}
	if !isResourceClassQuestion("4 个 MySQL 从库 CPU 怎么样") {
		t.Fatal("4 个 MySQL 从库 must trigger class clarification")
	}
}

func TestPageResourceUsedWhenQuestionSaysThisRDSInstance(t *testing.T) {
	svc, repo, _, _, _, evidence := newChatTestService(t)
	pageRes := subjectTestAsset("page-res", "orders-rds")
	pageRes.AccountID = "acc-page"
	reader := &fakeSubjectAssetReader{resources: map[string]*AssetContext{"page-res": pageRes}}
	poll := &fakeSubjectAssetDetailPort{}
	svc.SetAssets(reader)
	svc.SetAssetDetails(poll)
	seedChatSession(t, repo, "u-1", domain.SessionContext{Page: "assets", ResourceID: "page-res"})

	result, err := svc.SendMessage(context.Background(), SendChatMessageInput{
		UserID: "u-1", SessionID: "s-1", Content: "这台 RDS 实例 CPU 为什么高",
	})
	if err != nil {
		t.Fatalf("send message: %v", err)
	}
	if len(poll.calls) != 0 {
		t.Fatalf("generic this RDS question must not call asset detail lookup: %+v", poll.calls)
	}
	if len(reader.calls) != 1 || reader.calls[0] != "page-res" {
		t.Fatalf("page resource not used: %v", reader.calls)
	}
	if evidence.calls == 0 || evidence.queries[0].AccountID != "acc-page" {
		t.Fatalf("free question metrics not bound to page resource: %+v", evidence.queries)
	}
	for _, call := range result.ToolCalls {
		if call.Reason == "resource_class_requires_name" || call.Reason == "ambiguous_resource_name" {
			t.Fatalf("must not ask clarification with page resource: %+v", call)
		}
	}
	if !hasToolCall(result.ToolCalls, chatToolResourceAnalyze, EvidenceStatusOK) {
		t.Fatalf("missing resource.analyze ok: %+v", result.ToolCalls)
	}
}

func TestPageResourceQuestionWithHoursCounterUsesTwoHourWindow(t *testing.T) {
	svc, repo, _, _, _, evidence := newChatTestService(t)
	pageRes := subjectTestAsset("page-res", "orders-rds")
	svc.SetAssets(&fakeSubjectAssetReader{resources: map[string]*AssetContext{"page-res": pageRes}})
	poll := &fakeSubjectAssetDetailPort{}
	svc.SetAssetDetails(poll)
	seedChatSession(t, repo, "u-1", domain.SessionContext{Page: "assets", ResourceID: "page-res"})

	result, err := svc.SendMessage(context.Background(), SendChatMessageInput{
		UserID: "u-1", SessionID: "s-1", Content: "最近 2 个小时有没有异常",
	})
	if err != nil {
		t.Fatalf("send message: %v", err)
	}
	if len(poll.calls) != 0 {
		t.Fatalf("hours counter must not query assets: %+v", poll.calls)
	}
	if evidence.calls == 0 {
		t.Fatal("expected page resource metric evidence")
	}
	if evidence.queries[0].To-evidence.queries[0].From != 2*3600 {
		t.Fatalf("window = %d, want 2h", evidence.queries[0].To-evidence.queries[0].From)
	}
	for _, call := range result.ToolCalls {
		if call.Reason == "resource_class_requires_name" {
			t.Fatalf("must not ask clarification: %+v", call)
		}
	}
}

func TestFollowupWithNewTimeForcesRefreshNotReuse(t *testing.T) {
	svc, repo, _, _, _, evidence := newChatTestService(t)
	svc.SetAssets(&fakeSubjectAssetReader{resources: map[string]*AssetContext{"res-1": testAssetContext()}})
	seedChatSession(t, repo, "u-1", domain.SessionContext{Page: "assets", ResourceID: "res-1"})
	if _, err := svc.SendMessage(context.Background(), SendChatMessageInput{UserID: "u-1", SessionID: "s-1", Content: "分析这个实例"}); err != nil {
		t.Fatalf("first send: %v", err)
	}
	reader := &fakeSessionEvidenceReader{result: reusableSessionEvidence()}
	svc.SetSessionEvidenceReader(reader)
	evidence.queries = nil
	if _, err := svc.SendMessage(context.Background(), SendChatMessageInput{UserID: "u-1", SessionID: "s-1", Content: "那昨天下午呢"}); err != nil {
		t.Fatalf("followup send: %v", err)
	}
	if reader.calls != 0 {
		t.Fatalf("new time followup must not reuse evidence, reader calls=%d", reader.calls)
	}
	if len(evidence.queries) == 0 {
		t.Fatal("new time followup must refresh evidence")
	}
	wantFrom := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC).Unix()
	wantTo := time.Date(2026, 1, 1, 18, 0, 0, 0, time.UTC).Unix()
	if evidence.queries[0].From != wantFrom || evidence.queries[0].To != wantTo {
		t.Fatalf("refreshed window = %d..%d, want %d..%d", evidence.queries[0].From, evidence.queries[0].To, wantFrom, wantTo)
	}
}

func TestFollowupWithNewResourceForcesRefreshAndSwitchesResource(t *testing.T) {
	svc, repo, _, _, _, evidence := newChatTestService(t)
	pageRes := subjectTestAsset("page-res", "page-mysql")
	pageRes.AccountID = "acc-page"
	questionRes := subjectTestAsset("question-res", "bi-prd-mysql")
	questionRes.AccountID = "acc-question"
	reader := &fakeSubjectAssetReader{resources: map[string]*AssetContext{
		"page-res": pageRes, "question-res": questionRes,
	}}
	svc.SetAssets(reader)
	svc.SetAssetDetails(&fakeSubjectAssetDetailPort{results: map[string]*AssetDetailResult{
		"bi-prd-mysql": {Status: EvidenceStatusOK, Assets: []AssetDetail{{
			AssetType: "resource", AssetID: "question-res", Name: "bi-prd-mysql",
			CloudID: "question-res-cloud", CloudType: "rds", AccountID: "acc-question", Region: "cn-north-4",
		}}},
	}})
	seedChatSession(t, repo, "u-1", domain.SessionContext{Page: "assets", ResourceID: "page-res"})
	if _, err := svc.SendMessage(context.Background(), SendChatMessageInput{UserID: "u-1", SessionID: "s-1", Content: "分析这个实例"}); err != nil {
		t.Fatalf("first send: %v", err)
	}
	evidenceReader := &fakeSessionEvidenceReader{result: reusableSessionEvidence()}
	svc.SetSessionEvidenceReader(evidenceReader)
	evidence.queries = nil
	reader.calls = nil
	if _, err := svc.SendMessage(context.Background(), SendChatMessageInput{UserID: "u-1", SessionID: "s-1", Content: "换成 bi-prd-mysql 看看"}); err != nil {
		t.Fatalf("followup send: %v", err)
	}
	if evidenceReader.calls != 0 {
		t.Fatalf("new resource followup must not reuse evidence, reader calls=%d", evidenceReader.calls)
	}
	if len(reader.calls) == 0 || reader.calls[len(reader.calls)-1] != "question-res" {
		t.Fatalf("new resource not loaded: %v", reader.calls)
	}
	if len(evidence.queries) == 0 || evidence.queries[0].ResourceID != "question-res" {
		t.Fatalf("metrics not bound to new resource: %+v", evidence.queries)
	}
}

func TestFollowupSwitchIntentWithoutNameDoesNotReuse(t *testing.T) {
	svc, repo, _, _, _, _ := newChatTestService(t)
	svc.SetAssets(&fakeSubjectAssetReader{resources: map[string]*AssetContext{"res-1": testAssetContext()}})
	seedChatSession(t, repo, "u-1", domain.SessionContext{Page: "assets", ResourceID: "res-1"})
	if _, err := svc.SendMessage(context.Background(), SendChatMessageInput{UserID: "u-1", SessionID: "s-1", Content: "分析这个实例"}); err != nil {
		t.Fatalf("first send: %v", err)
	}
	reader := &fakeSessionEvidenceReader{result: reusableSessionEvidence()}
	svc.SetSessionEvidenceReader(reader)
	if _, err := svc.SendMessage(context.Background(), SendChatMessageInput{UserID: "u-1", SessionID: "s-1", Content: "换成另一个实例看看"}); err != nil {
		t.Fatalf("followup send: %v", err)
	}
	if reader.calls != 0 {
		t.Fatalf("switch-resource followup must not reuse evidence, reader calls=%d", reader.calls)
	}
}

func TestReusedEvidenceAnalysisWindowMatchesReusedWindow(t *testing.T) {
	svc, repo, _, chat, _, evidence := newChatTestService(t)
	seedChatSession(t, repo, "u-1", domain.SessionContext{Page: "alerts", AlertID: "a1", TimeRange: "30m"})
	if _, err := svc.SendMessage(context.Background(), SendChatMessageInput{UserID: "u-1", SessionID: "s-1", Content: "帮我分析这个告警"}); err != nil {
		t.Fatalf("first send: %v", err)
	}
	reader := &fakeSessionEvidenceReader{result: reusableSessionEvidence()}
	svc.SetSessionEvidenceReader(reader)
	evidence.calls = 0
	evidence.queries = nil
	if _, err := svc.SendMessage(context.Background(), SendChatMessageInput{UserID: "u-1", SessionID: "s-1", Content: "为什么会出现这种情况？"}); err != nil {
		t.Fatalf("followup send: %v", err)
	}
	if reader.calls != 1 || evidence.calls != 0 {
		t.Fatalf("followup should reuse evidence: reader=%d evidence=%d", reader.calls, evidence.calls)
	}
	if !strings.Contains(chat.user, `"source":"reused_evidence"`) || !strings.Contains(chat.user, `"from":1700000000`) {
		t.Fatalf("reused analysis window not reflected in prompt: %s", chat.user)
	}
}

func TestSubjectPlainNameAndApplicationMatch(t *testing.T) {
	terms := extractSubjectCandidateTerms("orderdb CPU 怎么了")
	if len(terms) != 1 || terms[0] != "orderdb" {
		t.Fatalf("plain instance name not extracted: %v", terms)
	}

	t.Run("plain name auto evidence", func(t *testing.T) {
		svc, repo, _, _, _, evidence := newChatTestService(t)
		svc.SetAssetDetails(&fakeSubjectAssetDetailPort{results: map[string]*AssetDetailResult{
			"orderdb": {Status: EvidenceStatusOK, Assets: []AssetDetail{{
				AssetType: "resource", AssetID: "res-orderdb", Name: "orderdb",
				CloudID: "orderdb-cloud", CloudType: "rds", AccountID: "acc-1", Region: "cn-north-4",
			}}},
		}})
		svc.SetAssets(&fakeSubjectAssetReader{resources: map[string]*AssetContext{
			"res-orderdb": subjectTestAsset("res-orderdb", "orderdb"),
		}})
		seedChatSession(t, repo, "u-1", domain.SessionContext{})
		if _, err := svc.SendMessage(context.Background(), SendChatMessageInput{
			UserID: "u-1", SessionID: "s-1", Content: "orderdb CPU 怎么了",
		}); err != nil {
			t.Fatalf("send message: %v", err)
		}
		if evidence.calls == 0 || evidence.queries[0].ResourceID != "res-orderdb" {
			t.Fatalf("plain name resource not analyzed: %+v", evidence.queries)
		}
	})

	t.Run("unregistered app in change question does not emit not_found", func(t *testing.T) {
		svc, repo, _, chat, _, evidence := newChatTestService(t)
		svc.SetAssetDetails(&fakeSubjectAssetDetailPort{})
		seedChatSession(t, repo, "u-1", domain.SessionContext{})
		result, err := svc.SendMessage(context.Background(), SendChatMessageInput{
			UserID: "u-1", SessionID: "s-1", Content: "2026-12-17 app-e2e 有没有发版",
		})
		if err != nil {
			t.Fatalf("send message: %v", err)
		}
		if evidence.calls != 0 {
			t.Fatalf("change question must not auto-fetch metrics: %d", evidence.calls)
		}
		if strings.Contains(chat.user, `"subject_resolution"`) || strings.Contains(chat.user, `"status":"not_found"`) {
			t.Fatalf("change question with unregistered app must not inject not_found: %s", chat.user)
		}
		for _, call := range result.ToolCalls {
			if call.Reason == "no_matching_resource" {
				t.Fatalf("change question must not emit resource not_found observation: %+v", call)
			}
		}
	})

	t.Run("application hit returns application info", func(t *testing.T) {
		svc, repo, _, chat, _, evidence := newChatTestService(t)
		svc.SetAssetDetails(&fakeSubjectAssetDetailPort{results: map[string]*AssetDetailResult{
			"app-e2e": {Status: EvidenceStatusOK, Assets: []AssetDetail{{
				AssetType: "application", AssetID: "app-e2e", Name: "app-e2e",
				Environment: "prod", Namespace: "default",
				ServiceNames: []string{"e2e-service"}, ResourceCount: 3,
			}}},
		}})
		seedChatSession(t, repo, "u-1", domain.SessionContext{})
		result, err := svc.SendMessage(context.Background(), SendChatMessageInput{
			UserID: "u-1", SessionID: "s-1", Content: "2026-12-17 app-e2e 有没有发版",
		})
		if err != nil {
			t.Fatalf("send message: %v", err)
		}
		if evidence.calls != 0 {
			t.Fatalf("application match must not auto-fetch resource metrics: %d", evidence.calls)
		}
		if !strings.Contains(chat.user, `"status":"application"`) ||
			!strings.Contains(chat.user, `"applications"`) ||
			!strings.Contains(chat.user, `"e2e-service"`) {
			t.Fatalf("application info not injected: %s", chat.user)
		}
		if strings.Contains(chat.user, `"status":"not_found"`) {
			t.Fatalf("application match must not be reported as not_found: %s", chat.user)
		}
		if !hasToolCall(result.ToolCalls, chatToolAssetsGet, EvidenceStatusOK) {
			t.Fatalf("missing application observation: %+v", result.ToolCalls)
		}
	})
}
