package application

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/ai/domain"
)

func TestDeriveFreeQuestionMetricQueriesForContextUsesMetricAsPrimary(t *testing.T) {
	now := int64(1_700_100_000)
	from := now - 2*3600
	window := AnalysisWindow{From: from, To: now, Source: analysisWindowSourcePage, Timezone: "Asia/Shanghai"}
	ecs := &AssetContext{
		ResourceID: "res-1", CloudResourceType: "ecs", CloudResourceID: "ecs-1",
		AccountID: "acc-1", Region: "cn-north-4",
		Labels: map[string]string{"namespace": "SYS.ECS", "dim_name": "instance_id", "instance_id": "ecs-1"},
	}

	queries := deriveFreeQuestionMetricQueriesForContext(ecs, domain.SessionContext{
		Namespace: "SYS.ECS", Metric: "disk_util",
	}, window, now)
	if len(queries) != 2 {
		t.Fatalf("expected primary + companion, got %+v", queries)
	}
	if queries[0].Metric != "disk_util" || queries[1].Metric != "cpu_util" {
		t.Fatalf("context metric must be primary then companion: %+v", queries)
	}
	for _, q := range queries {
		if q.Namespace != "SYS.ECS" || q.From != from || q.To != now || q.Dimensions["instance_id"] != "ecs-1" {
			t.Fatalf("unexpected query: %+v", q)
		}
	}

	// Metric equals first default: companion must be the next default, no duplicate.
	queries = deriveFreeQuestionMetricQueriesForContext(ecs, domain.SessionContext{Metric: "cpu_util"}, window, now)
	if len(queries) != 2 || queries[0].Metric != "cpu_util" || queries[1].Metric != "mem_util" {
		t.Fatalf("duplicate primary must be skipped in companions: %+v", queries)
	}

	// RDS context metric primary + companion.
	rds := &AssetContext{
		ResourceID: "res-rds", CloudResourceType: "rds", CloudResourceID: "rds-1",
		AccountID: "acc-1", Region: "cn-north-4",
		Labels: map[string]string{"namespace": "SYS.RDS", "dim_name": "rds_cluster_id", "rds_cluster_id": "rds-1"},
	}
	queries = deriveFreeQuestionMetricQueriesForContext(rds, domain.SessionContext{
		Namespace: "SYS.RDS", Metric: "rds083_conn_usage",
	}, window, now)
	if len(queries) != 2 || queries[0].Metric != "rds083_conn_usage" || queries[1].Metric != "rds001_cpu_util" {
		t.Fatalf("unexpected rds context metric queries: %+v", queries)
	}

	// Namespace from context overrides resource-derived namespace.
	queries = deriveFreeQuestionMetricQueriesForContext(ecs, domain.SessionContext{
		Namespace: "AGT.ECS", Metric: "cpu_usage",
	}, window, now)
	if len(queries) != 2 || queries[0].Namespace != "AGT.ECS" || queries[0].Metric != "cpu_usage" ||
		queries[1].Namespace != "AGT.ECS" || queries[1].Metric != "mem_usedPercent" {
		t.Fatalf("context namespace override failed: %+v", queries)
	}
}

func TestChatPageMetricContextDrivesAutoEvidenceWindowAndCompanion(t *testing.T) {
	svc, repo, _, chat, _, evidence := newChatTestService(t)
	pageRes := subjectTestAsset("page-res", "orders-rds")
	reader := &fakeSubjectAssetReader{resources: map[string]*AssetContext{"page-res": pageRes}}
	svc.SetAssets(reader)
	svc.SetAssetDetails(&fakeSubjectAssetDetailPort{})

	loc := time.UTC
	from := time.Date(2026, 1, 1, 14, 0, 0, 0, loc).Unix()
	to := time.Date(2026, 1, 1, 16, 0, 0, 0, loc).Unix()
	seedChatSession(t, repo, "u-1", domain.SessionContext{
		Page: "observability", PageTitle: "观测查询",
		ResourceID: "page-res", ResourceType: "rds",
		Namespace: "SYS.RDS", Metric: "rds083_conn_usage",
		From: from, To: to,
	})

	result, err := svc.SendMessage(context.Background(), SendChatMessageInput{
		UserID: "u-1", SessionID: "s-1", Content: "分析这段趋势有没有异常",
	})
	if err != nil {
		t.Fatalf("send message: %v", err)
	}
	if evidence.calls < 2 {
		t.Fatalf("expected primary + companion metric evidence, got calls=%d queries=%+v", evidence.calls, evidence.queries)
	}
	primary := evidence.queries[0]
	if primary.Metric != "rds083_conn_usage" || primary.Namespace != "SYS.RDS" ||
		primary.From != from || primary.To != to {
		t.Fatalf("context metric primary query wrong: %+v", primary)
	}
	companion := evidence.queries[1]
	if companion.Metric != "rds001_cpu_util" || companion.From != from || companion.To != to {
		t.Fatalf("companion metric query wrong: %+v", companion)
	}
	if !hasToolCall(result.ToolCalls, chatToolMetricsQuery, EvidenceStatusOK) {
		t.Fatalf("missing auto metrics.query observation: %+v", result.ToolCalls)
	}
	for _, want := range []string{`"metric":"rds083_conn_usage"`, `"from":` + jsonInt(from), `"to":` + jsonInt(to)} {
		if !strings.Contains(chat.user, want) {
			t.Fatalf("user prompt missing %s: %s", want, chat.user)
		}
	}
}

func TestPrefilledTrendPromptResolvesSelectedWindow(t *testing.T) {
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatalf("load location: %v", err)
	}
	now := time.Date(2026, 12, 27, 10, 0, 0, 0, loc)
	cases := []struct {
		question string
		from     time.Time
		to       time.Time
	}{
		{
			"分析 aurora-test-gaussdb-02_gz 的 rds001_cpu_util 在 2026-12-26 14:00–16:00 的变化，找出异常和可能原因。",
			time.Date(2026, 12, 26, 14, 0, 0, 0, loc), time.Date(2026, 12, 26, 16, 0, 0, 0, loc),
		},
		{
			"分析 ecs-prod-01 的 CPU 使用率 在 2026-12-26 22:00–2026-12-27 02:00 的变化，找出异常和可能原因。",
			time.Date(2026, 12, 26, 22, 0, 0, 0, loc), time.Date(2026, 12, 27, 2, 0, 0, 0, loc),
		},
	}
	for _, tc := range cases {
		got, ok := parseQuestionAnalysisWindow(tc.question, now, loc)
		if !ok || got.From != tc.from.Unix() || got.To != tc.to.Unix() {
			t.Fatalf("prompt %q parsed %+v ok=%v, want %d..%d", tc.question, got, ok, tc.from.Unix(), tc.to.Unix())
		}
	}
}

func jsonInt(v int64) string {
	return strconv.FormatInt(v, 10)
}
