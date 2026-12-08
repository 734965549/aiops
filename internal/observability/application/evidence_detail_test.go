package application

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	integdomain "github.com/734965549/aiops/internal/integration/domain"
	"github.com/734965549/aiops/internal/observability/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

type evidenceDetailRepo struct {
	ref *domain.EvidenceRef
	err error
}

func (r evidenceDetailRepo) Create(context.Context, *domain.EvidenceRef) error { return nil }
func (r evidenceDetailRepo) GetByID(context.Context, string) (*domain.EvidenceRef, error) {
	return r.ref, r.err
}

type stubScopePort struct {
	scope *AccountScopeSnapshot
	err   error
}

func (s stubScopePort) ResolveAccountScope(context.Context, string) (*AccountScopeSnapshot, error) {
	return s.scope, s.err
}

type stubEvidenceAccess struct {
	err     error
	called  bool
	userID  string
	owner   string
	regions []string
}

func (s *stubEvidenceAccess) AuthorizeEvidenceAccess(_ context.Context, userID string, scope *AccountScopeSnapshot) error {
	s.called = true
	s.userID = userID
	if scope != nil {
		s.owner = scope.OwnerTeam
		s.regions = scope.Regions
	}
	return s.err
}

func sampleEvidenceRef() *domain.EvidenceRef {
	start := time.Unix(1700000000, 0).UTC()
	end := time.Unix(1700003600, 0).UTC()
	collected := time.Unix(1700003601, 0).UTC()
	count := 720
	return &domain.EvidenceRef{
		EvidenceID:      "ev-test-1",
		TraceID:         "trace-1",
		AccountID:       "acc-1",
		EvidenceType:    "metrics",
		Provider:        "huawei_cloud",
		Collector:       "ai.metric_evidence.v1",
		QueryType:       "metrics",
		QueryHash:       "hash-1",
		QueryParams:     map[string]any{"namespace": "SYS.RDS", "metric": "rds001_cpu_util"},
		ResourceID:      "res-1",
		CloudResourceID: "cloud-res-1",
		WindowStart:     &start,
		WindowEnd:       &end,
		CollectedAt:     &collected,
		Status:          "ok",
		Summary:         map[string]any{"series_count": 1},
		Payload:         json.RawMessage(`{"metrics":[{"metric":"rds001_cpu_util"}]}`),
		PayloadHash:     "payload-hash",
		SchemaVersion:   "ai.metric_evidence.v1",
		Truncated:       true,
		OriginalCount:   &count,
	}
}

func newDetailService(repo domain.EvidenceRepository, scopes IntegrationAccountScopePort, access EvidenceAccessAuthorizer, audit AuditRecorder) *EvidenceDetailService {
	return NewEvidenceDetailService(repo, scopes, access, audit)
}

func TestEvidenceDetailHappyPath(t *testing.T) {
	access := &stubEvidenceAccess{}
	audit := &captureAudit{}
	svc := newDetailService(
		evidenceDetailRepo{ref: sampleEvidenceRef()},
		stubScopePort{scope: &AccountScopeSnapshot{AccountID: "acc-1", OwnerTeam: "sre", Regions: []string{"cn-north-4"}}},
		access,
		audit,
	)
	out, err := svc.GetEvidenceDetail(context.Background(), Actor{UserID: "u-1"}, "ev-test-1")
	if err != nil {
		t.Fatalf("get evidence detail: %v", err)
	}
	if out.EvidenceID != "ev-test-1" || out.QueryType != "metrics" || out.Status != "ok" {
		t.Fatalf("unexpected detail: %+v", out)
	}
	if out.WindowStart != 1700000000 || out.WindowEnd != 1700003600 || out.CollectedAt != 1700003601 {
		t.Fatalf("unexpected unix timestamps: %+v", out)
	}
	if !out.Truncated || out.OriginalCount == nil || *out.OriginalCount != 720 {
		t.Fatalf("truncation metadata lost: %+v", out)
	}
	if len(out.Payload) == 0 {
		t.Fatal("payload should be returned for snapshot evidence")
	}
	if !access.called || access.userID != "u-1" || access.owner != "sre" || len(access.regions) != 1 {
		t.Fatalf("evidence access not enforced: %+v", access)
	}
	if audit.last.Action != AuditEvidenceGet || audit.last.ResourceType != "observability_evidence" || audit.last.ResourceID != "ev-test-1" {
		t.Fatalf("audit record mismatch: %+v", audit.last)
	}
}

func TestEvidenceDetailNotFound(t *testing.T) {
	svc := newDetailService(evidenceDetailRepo{err: domain.ErrNotFound}, stubScopePort{}, &stubEvidenceAccess{}, nil)
	_, err := svc.GetEvidenceDetail(context.Background(), Actor{UserID: "u-1"}, "ev-missing")
	if apperr.CodeOf(err) != apperr.CodeNotFound {
		t.Fatalf("expected NOT_FOUND, got %v", err)
	}
}

func TestEvidenceDetailEmptyID(t *testing.T) {
	svc := newDetailService(evidenceDetailRepo{}, stubScopePort{}, &stubEvidenceAccess{}, nil)
	if _, err := svc.GetEvidenceDetail(context.Background(), Actor{UserID: "u-1"}, "  "); apperr.CodeOf(err) != apperr.CodeInvalidArgument {
		t.Fatalf("expected INVALID_ARGUMENT, got %v", err)
	}
}

func TestEvidenceDetailPermissionDeniedPropagates(t *testing.T) {
	access := &stubEvidenceAccess{err: apperr.New(apperr.CodePermissionDenied, "no access")}
	audit := &captureAudit{}
	svc := newDetailService(
		evidenceDetailRepo{ref: sampleEvidenceRef()},
		stubScopePort{scope: &AccountScopeSnapshot{AccountID: "acc-1", OwnerTeam: "sre"}},
		access,
		audit,
	)
	_, err := svc.GetEvidenceDetail(context.Background(), Actor{UserID: "u-1"}, "ev-test-1")
	if apperr.CodeOf(err) != apperr.CodePermissionDenied {
		t.Fatalf("expected PERMISSION_DENIED, got %v", err)
	}
	if audit.last.Action == AuditEvidenceGet {
		t.Fatal("denied read must not be audited as success")
	}
}

func TestEvidenceDetailAccountRowMissingFallbackRBAC(t *testing.T) {
	access := &stubEvidenceAccess{}
	svc := newDetailService(
		evidenceDetailRepo{ref: sampleEvidenceRef()},
		stubScopePort{err: integdomain.ErrNotFound},
		access,
		nil,
	)
	out, err := svc.GetEvidenceDetail(context.Background(), Actor{UserID: "u-1"}, "ev-test-1")
	if err != nil {
		t.Fatalf("missing account row should fall back to RBAC only: %v", err)
	}
	if out == nil || access.called {
		t.Fatal("access authorizer must not run when account row is unresolvable")
	}
}

func TestEvidenceDetailScopeResolutionErrorIsFailClosed(t *testing.T) {
	svc := newDetailService(
		evidenceDetailRepo{ref: sampleEvidenceRef()},
		stubScopePort{err: errors.New("db down")},
		&stubEvidenceAccess{},
		nil,
	)
	_, err := svc.GetEvidenceDetail(context.Background(), Actor{UserID: "u-1"}, "ev-test-1")
	if apperr.CodeOf(err) != apperr.CodeInternal {
		t.Fatalf("scope resolution failure must propagate as error, got %v", err)
	}
}

func TestEvidenceDetailEmptyAccountSkipsScopeCheck(t *testing.T) {
	ref := sampleEvidenceRef()
	ref.AccountID = ""
	access := &stubEvidenceAccess{}
	svc := newDetailService(evidenceDetailRepo{ref: ref}, stubScopePort{}, access, nil)
	if _, err := svc.GetEvidenceDetail(context.Background(), Actor{UserID: "u-1"}, "ev-test-1"); err != nil {
		t.Fatalf("empty account evidence should be readable with RBAC only: %v", err)
	}
	if access.called {
		t.Fatal("no account means no object scope check")
	}
}

func TestEvidenceDetailSummaryOnlyPayloadNull(t *testing.T) {
	ref := sampleEvidenceRef()
	ref.Payload = nil
	ref.PayloadHash = ""
	svc := newDetailService(evidenceDetailRepo{ref: ref}, stubScopePort{scope: &AccountScopeSnapshot{AccountID: "acc-1"}}, &stubEvidenceAccess{}, nil)
	out, err := svc.GetEvidenceDetail(context.Background(), Actor{UserID: "u-1"}, "ev-test-1")
	if err != nil {
		t.Fatalf("get evidence detail: %v", err)
	}
	if out.Payload != nil {
		t.Fatal("legacy summary-only evidence must return null payload")
	}
}

func TestEvidenceDetailServiceUnavailable(t *testing.T) {
	svc := NewEvidenceDetailService(nil, nil, nil, nil)
	if _, err := svc.GetEvidenceDetail(context.Background(), Actor{UserID: "u-1"}, "ev-1"); apperr.CodeOf(err) != apperr.CodeUnavailable {
		t.Fatalf("expected UNAVAILABLE, got %v", err)
	}
}

func TestLoadEvidenceForInternalReuseAuthorizesWithoutGetAudit(t *testing.T) {
	access := &stubEvidenceAccess{}
	audit := &captureAudit{}
	svc := newDetailService(
		evidenceDetailRepo{ref: sampleEvidenceRef()},
		stubScopePort{scope: &AccountScopeSnapshot{AccountID: "acc-1", OwnerTeam: "sre"}},
		access,
		audit,
	)
	out, err := svc.LoadEvidenceForInternalReuse(context.Background(), Actor{UserID: "u-1"}, "ev-test-1")
	if err != nil {
		t.Fatalf("load internal reuse: %v", err)
	}
	if out.EvidenceID != "ev-test-1" || !access.called {
		t.Fatalf("unexpected internal reuse result: %+v access=%+v", out, access)
	}
	if audit.last.Action == AuditEvidenceGet {
		t.Fatal("internal reuse must not write user evidence_get audit")
	}
}
