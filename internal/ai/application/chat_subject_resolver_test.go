package application

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/ai/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

type fakeSubjectAssetDetailPort struct {
	mu      sync.Mutex
	results map[string]*AssetDetailResult
	err     error
	calls   []AssetDetailQuery
}

func (f *fakeSubjectAssetDetailPort) Get(_ context.Context, _ string, q AssetDetailQuery) (*AssetDetailResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, q)
	if f.err != nil {
		return nil, f.err
	}
	if result, ok := f.results[q.Keyword]; ok {
		return result, nil
	}
	return &AssetDetailResult{Status: EvidenceStatusOK, Assets: []AssetDetail{}}, nil
}

type fakeSubjectAssetReader struct {
	mu        sync.Mutex
	resources map[string]*AssetContext
	errByID   map[string]error
	calls     []string
}

func (f *fakeSubjectAssetReader) GetForAnalysis(_ context.Context, _ string, resourceID string) (*AssetContext, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, resourceID)
	if err := f.errByID[resourceID]; err != nil {
		return nil, err
	}
	if resource, ok := f.resources[resourceID]; ok {
		return resource, nil
	}
	return nil, apperr.New(apperr.CodeNotFound, "resource not found")
}

type subjectConcurrencyCollector struct {
	mu        sync.Mutex
	active    int
	maxActive int
	queries   []MetricEvidenceQuery
	delay     time.Duration
}

func (f *subjectConcurrencyCollector) Collect(_ context.Context, _ string, q MetricEvidenceQuery) (*MetricEvidenceResult, error) {
	f.mu.Lock()
	f.active++
	if f.active > f.maxActive {
		f.maxActive = f.active
	}
	f.queries = append(f.queries, q)
	delay := f.delay
	f.mu.Unlock()
	if delay > 0 {
		time.Sleep(delay)
	}
	f.mu.Lock()
	f.active--
	f.mu.Unlock()
	return &MetricEvidenceResult{Status: EvidenceStatusOK, Metrics: []MetricEvidence{{Metric: q.Metric, Points: [][2]float64{{1700000000, 60}}}}}, nil
}

func subjectTestAsset(id, name string) *AssetContext {
	return &AssetContext{
		ResourceID: id, Name: name, ApplicationID: "app-1",
		ResourceType: "database", CloudResourceType: "rds", CloudResourceID: id + "-cloud",
		Region: "cn-north-4", AccountID: "acc-1", Source: "cloud_sync", Verified: true,
		Labels: map[string]string{
			"namespace": "SYS.RDS", "dim_name": "rds_cluster_id", "rds_cluster_id": id + "-cloud",
		},
	}
}

func TestExtractSubjectCandidateTerms(t *testing.T) {
	got := extractSubjectCandidateTerms("2026-12-26 早上 aurora-test-gaussdb-02_gz CPU 为什么高")
	if len(got) != 1 || got[0] != "aurora-test-gaussdb-02_gz" {
		t.Fatalf("terms = %v", got)
	}
	got = extractSubjectCandidateTerms("分析“订单库-prod”和 \"my-rds\"，时间 14:00–16:00，实例 96dbcc3bc9404b8da52f32f9c74bb625in01")
	joined := strings.Join(got, ",")
	for _, want := range []string{"订单库-prod", "my-rds", "96dbcc3bc9404b8da52f32f9c74bb625in01"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing %q in terms %v", want, got)
		}
	}
	if strings.Contains(joined, "2026") || strings.Contains(joined, "14:00") {
		t.Fatalf("date/time must not be extracted: %v", got)
	}
	if terms := extractSubjectCandidateTerms("hello world thanks"); len(terms) != 0 {
		t.Fatalf("plain English words must not trigger query: %v", terms)
	}
}

func TestResolveQuestionSubjectUniqueHitAndAutoEvidence(t *testing.T) {
	svc, repo, _, chat, _, evidence := newChatTestService(t)
	name := "aurora-test-gaussdb-02_gz"
	poll := &fakeSubjectAssetDetailPort{results: map[string]*AssetDetailResult{
		name: {Status: EvidenceStatusOK, Assets: []AssetDetail{{
			AssetType: "resource", AssetID: "res-aurora", Name: name,
			CloudID: "cluster-1", CloudType: "rds", AccountID: "acc-1", Region: "cn-north-4",
			Source: "cloud_sync", Verified: true,
		}}},
	}}
	svc.SetAssetDetails(poll)
	svc.SetAssets(&fakeSubjectAssetReader{resources: map[string]*AssetContext{
		"res-aurora": subjectTestAsset("res-aurora", name),
	}})
	seedChatSession(t, repo, "u-1", domain.SessionContext{})

	result, err := svc.SendMessage(context.Background(), SendChatMessageInput{
		UserID: "u-1", SessionID: "s-1", Content: name + " CPU 怎么了",
	})
	if err != nil {
		t.Fatalf("send message: %v", err)
	}
	if len(poll.calls) != 1 || poll.calls[0].Keyword != name {
		t.Fatalf("asset detail lookup = %+v", poll.calls)
	}
	if !hasToolCall(result.ToolCalls, chatToolResourceAnalyze, EvidenceStatusOK) {
		t.Fatalf("missing resource.analyze success: %+v", result.ToolCalls)
	}
	if !hasToolCall(result.ToolCalls, chatToolMetricsQuery, EvidenceStatusOK) {
		t.Fatalf("missing auto metrics.query: %+v", result.ToolCalls)
	}
	if evidence.calls == 0 || evidence.queries[0].ResourceID != "res-aurora" {
		t.Fatalf("auto evidence not bound to question resource: %+v", evidence.queries)
	}
	if !strings.Contains(chat.user, `"subject_resolution"`) ||
		!strings.Contains(chat.user, `"status":"unique"`) ||
		!strings.Contains(chat.user, name) {
		t.Fatalf("subject resolution not injected into prompt: %s", chat.user)
	}
}

func TestResolveQuestionSubjectMultipleCapsResourcesAndConcurrency(t *testing.T) {
	svc, repo, _, chat, _, _ := newChatTestService(t)
	assets := make([]AssetDetail, 0, 6)
	reader := &fakeSubjectAssetReader{resources: map[string]*AssetContext{}}
	for i := 1; i <= 6; i++ {
		id := "res-" + string(rune('0'+i))
		assets = append(assets, AssetDetail{
			AssetType: "resource", AssetID: id, Name: "mysql-prod",
			CloudID: id + "-cloud", CloudType: "rds", AccountID: "acc-1", Region: "cn-north-4",
			Source: "cloud_sync", Verified: true,
		})
		reader.resources[id] = subjectTestAsset(id, "mysql-prod")
	}
	svc.SetAssetDetails(&fakeSubjectAssetDetailPort{results: map[string]*AssetDetailResult{
		"mysql-prod": {Status: EvidenceStatusOK, Assets: assets},
	}})
	svc.SetAssets(reader)
	collector := &subjectConcurrencyCollector{delay: 10 * time.Millisecond}
	svc.evidence = collector
	seedChatSession(t, repo, "u-1", domain.SessionContext{})

	result, err := svc.SendMessage(context.Background(), SendChatMessageInput{
		UserID: "u-1", SessionID: "s-1", Content: "mysql-prod 这 6 个实例的 CPU 怎么了",
	})
	if err != nil {
		t.Fatalf("send message: %v", err)
	}
	if len(reader.calls) != 5 {
		t.Fatalf("should load at most 5 resources, got %d: %v", len(reader.calls), reader.calls)
	}
	if len(collector.queries) != 10 {
		t.Fatalf("expected 5 resources x 2 metrics = 10 queries, got %d", len(collector.queries))
	}
	if collector.maxActive > 3 || collector.maxActive < 2 {
		t.Fatalf("concurrency = %d, want 2..3", collector.maxActive)
	}
	perResource := map[string]int{}
	for _, q := range collector.queries {
		perResource[q.ResourceID]++
	}
	for id, count := range perResource {
		if count > 2 {
			t.Fatalf("resource %s got %d metrics, want <=2", id, count)
		}
	}
	if !strings.Contains(chat.user, `"status":"multiple"`) || !strings.Contains(chat.user, `"not_analyzed"`) {
		t.Fatalf("multiple resolution missing in prompt: %s", chat.user)
	}
	if !hasToolCall(result.ToolCalls, chatToolMetricsQuery, EvidenceStatusOK) {
		t.Fatalf("missing multi-resource metric observation: %+v", result.ToolCalls)
	}
}

func TestResolveQuestionSubjectFuzzyListsCandidatesWithoutEvidence(t *testing.T) {
	svc, repo, _, chat, _, evidence := newChatTestService(t)
	svc.SetAssetDetails(&fakeSubjectAssetDetailPort{results: map[string]*AssetDetailResult{
		"aurora-db": {Status: EvidenceStatusOK, Assets: []AssetDetail{
			{AssetType: "resource", AssetID: "res-a1", Name: "aurora-db-01", CloudID: "c-1"},
			{AssetType: "resource", AssetID: "res-a2", Name: "aurora-db-02", CloudID: "c-2"},
		}},
	}})
	reader := &fakeSubjectAssetReader{}
	svc.SetAssets(reader)
	seedChatSession(t, repo, "u-1", domain.SessionContext{})

	result, err := svc.SendMessage(context.Background(), SendChatMessageInput{
		UserID: "u-1", SessionID: "s-1", Content: "aurora-db 的 CPU 怎么了",
	})
	if err != nil {
		t.Fatalf("send message: %v", err)
	}
	if len(reader.calls) != 0 || evidence.calls != 0 {
		t.Fatalf("fuzzy match must not auto-fetch: reader=%v evidence=%d", reader.calls, evidence.calls)
	}
	var call *domain.ToolCall
	for i := range result.ToolCalls {
		if result.ToolCalls[i].ToolCode == chatToolResourceAnalyze {
			call = &result.ToolCalls[i]
		}
	}
	if call == nil || call.Status != EvidenceStatusSkipped || call.Reason != "ambiguous_resource_name" {
		t.Fatalf("fuzzy tool call = %+v", call)
	}
	if !strings.Contains(chat.user, `"status":"fuzzy"`) ||
		!strings.Contains(chat.user, "aurora-db-01") || !strings.Contains(chat.user, "aurora-db-02") {
		t.Fatalf("candidates not injected: %s", chat.user)
	}
}

func TestResolveQuestionSubjectNotFoundAndDeniedDoNotLeak(t *testing.T) {
	t.Run("not found", func(t *testing.T) {
		svc, repo, _, chat, _, evidence := newChatTestService(t)
		svc.SetAssetDetails(&fakeSubjectAssetDetailPort{})
		reader := &fakeSubjectAssetReader{}
		svc.SetAssets(reader)
		seedChatSession(t, repo, "u-1", domain.SessionContext{})
		result, err := svc.SendMessage(context.Background(), SendChatMessageInput{
			UserID: "u-1", SessionID: "s-1", Content: "ghost-db CPU 怎么了",
		})
		if err != nil {
			t.Fatalf("send message: %v", err)
		}
		if len(reader.calls) != 0 || evidence.calls != 0 {
			t.Fatalf("not found must not fetch: reader=%v evidence=%d", reader.calls, evidence.calls)
		}
		var call *domain.ToolCall
		for i := range result.ToolCalls {
			if result.ToolCalls[i].ToolCode == chatToolResourceAnalyze {
				call = &result.ToolCalls[i]
			}
		}
		if call == nil || call.Status != EvidenceStatusSkipped || call.Reason != "no_matching_resource" {
			t.Fatalf("not found call = %+v", call)
		}
		if !strings.Contains(chat.user, `"status":"not_found"`) {
			t.Fatalf("not_found resolution missing: %s", chat.user)
		}
	})
	t.Run("permission denied", func(t *testing.T) {
		svc, repo, _, chat, _, evidence := newChatTestService(t)
		svc.SetAssetDetails(&fakeSubjectAssetDetailPort{results: map[string]*AssetDetailResult{
			"secret-db": {Status: EvidenceStatusPermissionDenied, Reason: "data_scope_denied"},
		}})
		reader := &fakeSubjectAssetReader{}
		svc.SetAssets(reader)
		seedChatSession(t, repo, "u-1", domain.SessionContext{})
		result, err := svc.SendMessage(context.Background(), SendChatMessageInput{
			UserID: "u-1", SessionID: "s-1", Content: "secret-db CPU 怎么了",
		})
		if err != nil {
			t.Fatalf("send message: %v", err)
		}
		if len(reader.calls) != 0 || evidence.calls != 0 {
			t.Fatalf("denied lookup must not fetch: reader=%v evidence=%d", reader.calls, evidence.calls)
		}
		var call *domain.ToolCall
		for i := range result.ToolCalls {
			if result.ToolCalls[i].ToolCode == chatToolResourceAnalyze {
				call = &result.ToolCalls[i]
			}
		}
		if call == nil || call.Status != "denied" || call.Reason != "resource_lookup_denied" {
			t.Fatalf("denied call = %+v", call)
		}
		if !strings.Contains(chat.user, `"status":"denied"`) || strings.Contains(chat.user, `"resources"`) {
			t.Fatalf("denied resolution must not expose resources: %s", chat.user)
		}
	})
	t.Run("search hit then resource read denied", func(t *testing.T) {
		svc, repo, _, chat, _, evidence := newChatTestService(t)
		svc.SetAssetDetails(&fakeSubjectAssetDetailPort{results: map[string]*AssetDetailResult{
			"search-term": {Status: EvidenceStatusOK, Assets: []AssetDetail{{
				AssetType: "resource", AssetID: "res-secret", Name: "super-secret-resource",
			}}},
		}})
		svc.SetAssets(&fakeSubjectAssetReader{errByID: map[string]error{
			"res-secret": apperr.New(apperr.CodePermissionDenied, "no access"),
		}})
		seedChatSession(t, repo, "u-1", domain.SessionContext{})
		_, err := svc.SendMessage(context.Background(), SendChatMessageInput{
			UserID: "u-1", SessionID: "s-1", Content: "search-term CPU 怎么了",
		})
		if err != nil {
			t.Fatalf("send message: %v", err)
		}
		if evidence.calls != 0 {
			t.Fatalf("denied resource must not fetch metrics: %d", evidence.calls)
		}
		if strings.Contains(chat.user, "super-secret-resource") {
			t.Fatalf("denied resource name leaked into prompt: %s", chat.user)
		}
	})
}

func TestResolveQuestionSubjectConflictPrefersQuestion(t *testing.T) {
	svc, repo, _, chat, _, evidence := newChatTestService(t)
	svc.SetAssetDetails(&fakeSubjectAssetDetailPort{results: map[string]*AssetDetailResult{
		"bi-prd-mysql": {Status: EvidenceStatusOK, Assets: []AssetDetail{{
			AssetType: "resource", AssetID: "res-question", Name: "bi-prd-mysql",
			CloudID: "cluster-q", CloudType: "rds", AccountID: "acc-question", Region: "cn-north-4",
		}}},
	}})
	questionRes := subjectTestAsset("res-question", "bi-prd-mysql")
	questionRes.AccountID = "acc-question"
	questionRes.Labels["rds_cluster_id"] = "cluster-q"
	pageRes := subjectTestAsset("page-res", "page-mysql")
	reader := &fakeSubjectAssetReader{resources: map[string]*AssetContext{
		"res-question": questionRes, "page-res": pageRes,
	}}
	svc.SetAssets(reader)
	seedChatSession(t, repo, "u-1", domain.SessionContext{Page: "assets", ResourceID: "page-res"})

	_, err := svc.SendMessage(context.Background(), SendChatMessageInput{
		UserID: "u-1", SessionID: "s-1", Content: "bi-prd-mysql CPU 怎么了",
	})
	if err != nil {
		t.Fatalf("send message: %v", err)
	}
	for _, id := range reader.calls {
		if id == "page-res" {
			t.Fatalf("page resource must not override question resource: %v", reader.calls)
		}
	}
	if len(reader.calls) == 0 || reader.calls[0] != "res-question" {
		t.Fatalf("question resource not loaded: %v", reader.calls)
	}
	if evidence.calls == 0 || evidence.queries[0].AccountID != "acc-question" {
		t.Fatalf("metrics not bound to question resource: %+v", evidence.queries)
	}
	if !strings.Contains(chat.user, `"conflict"`) || !strings.Contains(chat.user, `"page_resource_id":"page-res"`) {
		t.Fatalf("conflict not injected: %s", chat.user)
	}
}

func TestResolveQuestionSubjectClassAsksForName(t *testing.T) {
	svc, repo, _, chat, _, evidence := newChatTestService(t)
	poll := &fakeSubjectAssetDetailPort{}
	svc.SetAssetDetails(poll)
	seedChatSession(t, repo, "u-1", domain.SessionContext{})
	result, err := svc.SendMessage(context.Background(), SendChatMessageInput{
		UserID: "u-1", SessionID: "s-1", Content: "4 个 MySQL 从库 CPU 怎么样",
	})
	if err != nil {
		t.Fatalf("send message: %v", err)
	}
	if len(poll.calls) != 0 || evidence.calls != 0 {
		t.Fatalf("class question must ask back, not guess/fetch: calls=%v evidence=%d", poll.calls, evidence.calls)
	}
	var call *domain.ToolCall
	for i := range result.ToolCalls {
		if result.ToolCalls[i].ToolCode == chatToolResourceAnalyze {
			call = &result.ToolCalls[i]
		}
	}
	if call == nil || call.Status != EvidenceStatusSkipped || call.Reason != "resource_class_requires_name" {
		t.Fatalf("class clarification call = %+v", call)
	}
	if !strings.Contains(chat.user, `"status":"needs_clarification"`) {
		t.Fatalf("clarification resolution missing: %s", chat.user)
	}
}

func TestResolveQuestionSubjectSkippedInCasualChat(t *testing.T) {
	svc, _, _, _, _, _ := newChatTestService(t)
	poll := &fakeSubjectAssetDetailPort{}
	svc.SetAssetDetails(poll)
	session := domain.Session{SessionID: "s-1", UserID: "u-1"}
	svc.gatherContextWithQuestion(context.Background(), "u-1", &session, "m-1", "hello-world", chatConversationModeCasual)
	if len(poll.calls) != 0 {
		t.Fatalf("casual chat must not query asset details: %+v", poll.calls)
	}
}

func TestResourceAnalyzeSupportsOptionalResourceID(t *testing.T) {
	svc, repo, _, chat, _, _ := newChatTestService(t)
	reader := &fakeSubjectAssetReader{resources: map[string]*AssetContext{
		"res-2": subjectTestAsset("res-2", "target-resource"),
	}}
	svc.SetAssets(reader)
	chat.script = []string{
		`tool:resource.analyze:{"resource_id":"res-2"}`,
		"已切换到目标资源",
	}
	seedChatSession(t, repo, "u-1", domain.SessionContext{Page: "dashboard"})
	result, err := svc.SendMessage(context.Background(), SendChatMessageInput{
		UserID: "u-1", SessionID: "s-1", Content: "分析一下资源",
	})
	if err != nil {
		t.Fatalf("send message: %v", err)
	}
	if len(reader.calls) != 1 || reader.calls[0] != "res-2" {
		t.Fatalf("resource_id param not used: %v", reader.calls)
	}
	if !hasToolCall(result.ToolCalls, chatToolResourceAnalyze, EvidenceStatusOK) {
		t.Fatalf("missing resource.analyze tool call: %+v", result.ToolCalls)
	}
}
