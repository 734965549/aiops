package observability

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	obsapp "github.com/734965549/aiops/internal/observability/application"
	obsdomain "github.com/734965549/aiops/internal/observability/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

type fakeLogAccountLister struct {
	accounts []obsdomain.AccountSnapshot
	err      error
}

func (f *fakeLogAccountLister) ListLogAccounts(context.Context) ([]obsdomain.AccountSnapshot, error) {
	return f.accounts, f.err
}

type fakeApplicationLogSearcher struct {
	entriesByAccount        map[string][]obsdomain.LogEntry
	entriesByAccountService map[string][]obsdomain.LogEntry
	errsByAccount           map[string]error
	errsByAccountService    map[string]error
	queries                 []obsdomain.LogQuery
	actors                  []obsapp.Actor
	mu                      sync.Mutex
}

func (f *fakeApplicationLogSearcher) SearchLogs(_ context.Context, actor obsapp.Actor, q obsdomain.LogQuery) (*obsapp.LogSearchResult, error) {
	f.mu.Lock()
	f.queries = append(f.queries, q)
	f.actors = append(f.actors, actor)
	f.mu.Unlock()
	key := q.AccountID + "|" + q.Service
	if err := f.errsByAccountService[key]; err != nil {
		return nil, err
	}
	if err := f.errsByAccount[q.AccountID]; err != nil {
		return nil, err
	}
	entries := f.entriesByAccountService[key]
	if entries == nil {
		entries = f.entriesByAccount[q.AccountID]
	}
	return &obsapp.LogSearchResult{Entries: append([]obsdomain.LogEntry(nil), entries...)}, nil
}

type fakeApplicationLogAccess struct {
	denied map[string]bool
	refs   []aiapp.AccountRef
}

func (f *fakeApplicationLogAccess) Authorize(_ context.Context, _ string, ref aiapp.AccountRef) error {
	f.refs = append(f.refs, ref)
	if f.denied[ref.AccountID] {
		return apperr.New(apperr.CodePermissionDenied, "denied")
	}
	return nil
}

func applicationLogTestQuery() aiapp.ApplicationLogCollectQuery {
	return aiapp.ApplicationLogCollectQuery{
		ServiceCandidates: []string{"jgcloud-usage"},
		From:              1700000000,
		To:                1700003600,
		Limit:             10,
	}
}

func applicationLogTestAccounts() []obsdomain.AccountSnapshot {
	return []obsdomain.AccountSnapshot{
		{AccountID: "acc-signoz", Provider: "signoz", CredentialRefID: "cred-signoz", OwnerTeam: "sre", Regions: []string{"cn-north-4"}},
	}
}

func TestApplicationLogCollectorAuthorizesAccountAndPassesUserActor(t *testing.T) {
	accounts := applicationLogTestAccounts()
	searcher := &fakeApplicationLogSearcher{entriesByAccount: map[string][]obsdomain.LogEntry{
		"acc-signoz": {{Timestamp: 1700000100, Level: "ERROR", Service: "jgcloud-usage", Message: "connection reset"}},
	}}
	access := &fakeApplicationLogAccess{}
	collector := NewApplicationLogCollector(&fakeLogAccountLister{accounts: accounts}, searcher, access, 0)

	result, err := collector.CollectApplicationLogs(context.Background(), "user-1", applicationLogTestQuery())
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	if result.Status != aiapp.EvidenceStatusOK || len(result.Entries) != 1 {
		t.Fatalf("unexpected result: %+v", result)
	}
	if result.AccountID != "acc-signoz" || result.Provider != "signoz" {
		t.Fatalf("evidence must be attributed to the selected log backend: %+v", result)
	}
	if result.Query == nil || result.Query.BackendAccountID != "acc-signoz" || result.Query.BackendProvider != "signoz" {
		t.Fatalf("query context missing backend lineage: %+v", result.Query)
	}
	if len(access.refs) != 1 || access.refs[0].AccountID != "acc-signoz" || access.refs[0].OwnerTeam != "sre" {
		t.Fatalf("account access was not checked: %+v", access.refs)
	}
	if len(searcher.actors) != 1 || searcher.actors[0].UserID != "user-1" {
		t.Fatalf("search actor must inherit user identity: %+v", searcher.actors)
	}
}

func TestApplicationLogCollectorDeniedAccountIsNotQueried(t *testing.T) {
	accounts := applicationLogTestAccounts()
	searcher := &fakeApplicationLogSearcher{entriesByAccount: map[string][]obsdomain.LogEntry{}}
	access := &fakeApplicationLogAccess{denied: map[string]bool{"acc-signoz": true}}
	collector := NewApplicationLogCollector(&fakeLogAccountLister{accounts: accounts}, searcher, access, 0)

	result, err := collector.CollectApplicationLogs(context.Background(), "user-1", applicationLogTestQuery())
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	if result.Status != aiapp.EvidenceStatusPermissionDenied {
		t.Fatalf("denied accounts must produce permission_denied: %+v", result)
	}
	if len(searcher.queries) != 0 {
		t.Fatalf("denied account must not be queried: %+v", searcher.queries)
	}
}

func TestApplicationLogCollectorExcludesFakeScaffoldAndUsesNextRealBackend(t *testing.T) {
	accounts := []obsdomain.AccountSnapshot{
		{AccountID: "acc-fake", Provider: "signoz"},
		{AccountID: "acc-real", Provider: "signoz", CredentialRefID: "cred-real"},
	}
	searcher := &fakeApplicationLogSearcher{entriesByAccount: map[string][]obsdomain.LogEntry{
		"acc-fake": {{Timestamp: 1700000100, Level: "INFO", Service: "jgcloud-usage", Message: "scaffold", Labels: map[string]string{"fake": "true"}}},
		"acc-real": {{Timestamp: 1700000200, Level: "WARN", Service: "jgcloud-usage", Message: "real"}},
	}}
	collector := NewApplicationLogCollector(&fakeLogAccountLister{accounts: accounts}, searcher, nil, 0)

	result, err := collector.CollectApplicationLogs(context.Background(), "user-1", applicationLogTestQuery())
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	if result.Status != aiapp.EvidenceStatusOK || result.AccountID != "acc-real" || len(result.Entries) != 1 {
		t.Fatalf("fake scaffold must not become diagnostic evidence: %+v", result)
	}
	if result.Entries[0].BodySummary != "real" {
		t.Fatalf("wrong entries selected: %+v", result.Entries)
	}
	if len(result.Limitations) == 0 {
		t.Fatalf("fake scaffold exclusion must be visible: %+v", result.Limitations)
	}
	for _, query := range searcher.queries {
		if query.AccountID == "acc-fake" {
			t.Fatalf("account without credential material must not be queried: %+v", searcher.queries)
		}
	}
}

func TestApplicationLogCollectorSingleBackendDoesNotProbeLaterAccounts(t *testing.T) {
	accounts := []obsdomain.AccountSnapshot{
		{AccountID: "acc-a", Provider: "signoz", CredentialRefID: "cred-a"},
		{AccountID: "acc-b", Provider: "signoz", CredentialRefID: "cred-b"},
	}
	searcher := &fakeApplicationLogSearcher{entriesByAccount: map[string][]obsdomain.LogEntry{
		"acc-a": {{Timestamp: 1700000100, Level: "ERROR", Service: "jgcloud-usage", Message: "first backend"}},
		"acc-b": {{Timestamp: 1700000200, Level: "ERROR", Service: "jgcloud-usage", Message: "must not merge"}},
	}}
	collector := NewApplicationLogCollector(&fakeLogAccountLister{accounts: accounts}, searcher, nil, 0)

	result, err := collector.CollectApplicationLogs(context.Background(), "user-1", applicationLogTestQuery())
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	if result.Status != aiapp.EvidenceStatusOK || result.AccountID != "acc-a" || len(result.Entries) != 1 || result.Entries[0].BodySummary != "first backend" {
		t.Fatalf("single backend selection invalid: %+v", result)
	}
	for _, query := range searcher.queries {
		if query.AccountID == "acc-b" {
			t.Fatalf("later backend must not be queried or merged once first real backend succeeds: %+v", searcher.queries)
		}
	}
}

func TestApplicationLogCollectorPropagatesCandidateProvenanceAndResolutionLimitations(t *testing.T) {
	searcher := &fakeApplicationLogSearcher{entriesByAccount: map[string][]obsdomain.LogEntry{"acc-signoz": {}}}
	collector := NewApplicationLogCollector(&fakeLogAccountLister{accounts: applicationLogTestAccounts()}, searcher, nil, 0)
	q := applicationLogTestQuery()
	q.ServiceCandidateSources = map[string]string{"svc-payment": "cmdb_alias", "jgcloud-usage": "session_application_name"}
	q.ResolutionLimitations = []string{"cmdb_dependency_missing"}
	result, err := collector.CollectApplicationLogs(context.Background(), "user-1", q)
	if err != nil {
		t.Fatalf("collect application logs: %v", err)
	}
	if result.Query.ServiceCandidateSources["svc-payment"] != "cmdb_alias" {
		t.Fatalf("candidate provenance missing from query context: %+v", result.Query)
	}
	found := false
	for _, limitation := range result.Limitations {
		if limitation == "cmdb_dependency_missing" {
			found = true
		}
	}
	if !found {
		t.Fatalf("resolution limitation missing: %+v", result.Limitations)
	}
}

func TestApplicationLogCollectorZeroEntriesIsSuccessfulEmptyEvidence(t *testing.T) {
	searcher := &fakeApplicationLogSearcher{entriesByAccount: map[string][]obsdomain.LogEntry{"acc-signoz": {}}}
	collector := NewApplicationLogCollector(&fakeLogAccountLister{accounts: applicationLogTestAccounts()}, searcher, nil, 0)

	result, err := collector.CollectApplicationLogs(context.Background(), "user-1", applicationLogTestQuery())
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	if result.Status != aiapp.EvidenceStatusOK || len(result.Entries) != 0 || result.AccountID != "acc-signoz" {
		t.Fatalf("zero-entry real backend should still be a successful evidence collection: %+v", result)
	}
	if len(result.Limitations) == 0 {
		t.Fatalf("zero-entry exact-match outcome must be explicit: %+v", result.Limitations)
	}
}

func TestApplicationLogCollectorAllQueryFailuresAreError(t *testing.T) {
	searcher := &fakeApplicationLogSearcher{errsByAccount: map[string]error{"acc-signoz": errors.New("backend down")}}
	collector := NewApplicationLogCollector(&fakeLogAccountLister{accounts: applicationLogTestAccounts()}, searcher, nil, 0)

	result, err := collector.CollectApplicationLogs(context.Background(), "user-1", applicationLogTestQuery())
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	if result.Status != aiapp.EvidenceStatusError || result.Reason == "" || len(result.CollectionErrors) == 0 {
		t.Fatalf("query failures must remain explicit: %+v", result)
	}
}

func TestApplicationLogCollectorPartialFailureDoesNotMasqueradeAsEmptyEvidence(t *testing.T) {
	searcher := &fakeApplicationLogSearcher{
		errsByAccountService: map[string]error{
			"acc-signoz|jgcloud-usage": apperr.New(apperr.CodeUnavailable, "signoz query_range returned status 500"),
		},
		entriesByAccountService: map[string][]obsdomain.LogEntry{},
	}
	collector := NewApplicationLogCollector(&fakeLogAccountLister{accounts: applicationLogTestAccounts()}, searcher, nil, 0)
	q := applicationLogTestQuery()
	q.ServiceCandidates = []string{"jgcloud-usage", "jgcloud-usage-worker"}

	result, err := collector.CollectApplicationLogs(context.Background(), "user-1", q)
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	if result.Status != aiapp.EvidenceStatusError {
		t.Fatalf("partial query failure with zero entries must not be ok empty evidence: %+v", result)
	}
	joined := strings.Join(result.CollectionErrors, " ")
	if !strings.Contains(joined, "signoz query_range returned status 500") {
		t.Fatalf("backend failure detail must remain visible in sanitized form: %+v", result.CollectionErrors)
	}
}

func TestApplicationLogCollectorPartialFailureWithEntriesIsExplicitlyLimited(t *testing.T) {
	searcher := &fakeApplicationLogSearcher{
		errsByAccountService: map[string]error{
			"acc-signoz|bad-service": apperr.New(apperr.CodePermissionDenied, "signoz api token rejected"),
		},
		entriesByAccountService: map[string][]obsdomain.LogEntry{
			"acc-signoz|jgcloud-usage": {{Timestamp: 1700000100, Level: "ERROR", Service: "jgcloud-usage", Message: "connection reset"}},
		},
	}
	collector := NewApplicationLogCollector(&fakeLogAccountLister{accounts: applicationLogTestAccounts()}, searcher, nil, 0)
	q := applicationLogTestQuery()
	q.ServiceCandidates = []string{"bad-service", "jgcloud-usage"}

	result, err := collector.CollectApplicationLogs(context.Background(), "user-1", q)
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	if result.Status != aiapp.EvidenceStatusOK || len(result.Entries) != 1 {
		t.Fatalf("successful candidates should still produce evidence: %+v", result)
	}
	found := false
	for _, limitation := range result.Limitations {
		if limitation == "some_service_queries_failed" {
			found = true
		}
	}
	if !found {
		t.Fatalf("partial failure limitation missing: %+v", result.Limitations)
	}
}
