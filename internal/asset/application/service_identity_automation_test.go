package application

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/asset/domain"
)

type fakeAutomationBatchRepo struct {
	rows []domain.ServiceIdentityAutomationBatch
}

func (r *fakeAutomationBatchRepo) Create(_ context.Context, b *domain.ServiceIdentityAutomationBatch) error {
	r.rows = append(r.rows, *b)
	return nil
}
func (r *fakeAutomationBatchRepo) GetByID(_ context.Context, id string) (*domain.ServiceIdentityAutomationBatch, error) {
	for i := range r.rows {
		if r.rows[i].ID == id {
			cp := r.rows[i]
			return &cp, nil
		}
	}
	return nil, domain.ErrNotFound
}
func (r *fakeAutomationBatchRepo) Update(_ context.Context, b *domain.ServiceIdentityAutomationBatch) error {
	for i := range r.rows {
		if r.rows[i].ID == b.ID {
			r.rows[i] = *b
			return nil
		}
	}
	return domain.ErrNotFound
}
func (r *fakeAutomationBatchRepo) List(context.Context, int, int) ([]domain.ServiceIdentityAutomationBatch, int64, error) {
	return append([]domain.ServiceIdentityAutomationBatch(nil), r.rows...), int64(len(r.rows)), nil
}
func (r *fakeAutomationBatchRepo) GetLatestByIdentity(_ context.Context, identityID string) (*domain.ServiceIdentityAutomationBatch, error) {
	for i := len(r.rows) - 1; i >= 0; i-- {
		if r.rows[i].IdentityID == identityID {
			cp := r.rows[i]
			return &cp, nil
		}
	}
	return nil, domain.ErrNotFound
}

type fakeAutomationVerifier struct{ evidence *assetappEvidence }
type assetappEvidence = ServiceIdentityIndependentEvidence

func (f fakeAutomationVerifier) VerifyServiceName(context.Context, string) (*ServiceIdentityIndependentEvidence, error) {
	return f.evidence, nil
}

type fakeAutomationJudge struct{ raws []string }

func (f fakeAutomationJudge) JudgeServiceIdentity(context.Context, ServiceIdentityJudgeInput) []ServiceIdentityModelRawJudgment {
	out := make([]ServiceIdentityModelRawJudgment, 0, len(f.raws))
	for i, raw := range f.raws {
		out = append(out, ServiceIdentityModelRawJudgment{ProviderID: string(rune('a' + i)), Model: "m", Raw: raw})
	}
	return out
}

type fakeAutomationRollback struct {
	batch *domain.ServiceIdentityAutomationBatch
	err   error
}

func (f fakeAutomationRollback) RollbackAtomic(context.Context, string, string, time.Time) (*domain.ServiceIdentityAutomationBatch, error) {
	return f.batch, f.err
}

func automationFixture(t *testing.T, verification *ServiceIdentityIndependentEvidence, raws []string) (*ServiceIdentityAutomationService, *serviceIdentityServiceFixture, *fakeAutomationBatchRepo) {
	t.Helper()
	fx := newServiceIdentityServiceFixture()
	identity := proposedServiceIdentity()
	identity.ObservationCount = 2
	identity.EvidenceRefs = append(identity.EvidenceRefs, domain.ServiceIdentityEvidenceRef{EvidenceID: "ev-2", EvidenceType: "postgres_activity", ObservedAt: identity.LastSeenAt.Unix(), TargetResourceID: "res-rds", DatabaseNames: []string{"orders"}, SessionCount: 1})
	fx.identities.rows = append(fx.identities.rows, identity)
	batches := &fakeAutomationBatchRepo{}
	svc := NewServiceIdentityAutomationService(fx.identities, batches, fx.svc, fakeAutomationVerifier{verification}, fakeAutomationJudge{raws}, fakeAutomationRollback{}, fx.audit)
	return svc, fx, batches
}

func acceptJudgment(evidenceIDs ...string) string {
	encoded, _ := json.Marshal(evidenceIDs)
	return `{"decision":"accept","confidence":0.91,"reason":"双证据一致","cited_evidence_ids":` + string(encoded) + `}`
}

func TestServiceIdentityAutomationAutoRegistersWhenDualModelsAndSignozAgree(t *testing.T) {
	verification := &ServiceIdentityIndependentEvidence{Source: "signoz_service_name", Matched: true, ServiceName: "jgcloud-usage", EvidenceID: "sig-ev", EntryCount: 3}
	svc, fx, batches := automationFixture(t, verification, []string{acceptJudgment("ev-1", "ev-2"), acceptJudgment("ev-1", "ev-2")})
	out, err := svc.EvaluateAndRegisterCandidate(context.Background(), "ident-1", Actor{UserID: "u-1"})
	if err != nil {
		t.Fatalf("evaluate: %v", err)
	}
	if !out.AutoRegistered || out.Registration == nil || out.Batch.Status != domain.ServiceIdentityAutomationAutoRegistered {
		t.Fatalf("unexpected auto result: %+v", out)
	}
	if out.Batch.ApplicationID != out.Registration.Application.ID || out.Batch.ResourceID != out.Registration.Resource.ID || len(batches.rows) != 1 {
		t.Fatalf("batch artifacts missing: %+v rows=%+v", out.Batch, batches.rows)
	}
	if len(fx.candidates.rows) != 1 || fx.identities.rows[0].Status != domain.ServiceIdentityStatusRegistered {
		t.Fatalf("registration/dependency replay missing: candidates=%+v identity=%+v", fx.candidates.rows, fx.identities.rows[0])
	}
	// adr-cmdb-trust-provenance 决策 6：纯名称类证据（postgres_session_*）不再是
	// 边级独立证据，自动确认需要 T3（IP 精确关联/trace span）；在 T3 证据落地前
	// 候选保持 proposed、不写关系，自动资产登记本身不受此门槛影响。
	if fx.candidates.rows[0].Status != domain.DependencyCandidateStatusProposed || len(fx.relations.rows) != 0 {
		t.Fatalf("name-only dependency edge must stay proposed: candidate=%+v relations=%+v", fx.candidates.rows[0], fx.relations.rows)
	}
	if relations, ok := out.Batch.DecisionPayload["auto_created_relation_ids"].([]string); !ok || len(relations) != 0 {
		t.Fatalf("no relation should be auto-created without T3 edge evidence: %+v", out.Batch.DecisionPayload)
	}
	if skipped, ok := out.Batch.DecisionPayload["dependency_auto_confirm_skipped"].(int); !ok || skipped != 1 {
		t.Fatalf("skipped dependency count missing: %+v", out.Batch.DecisionPayload)
	}
}

func TestServiceIdentityAutomationRequiresSignozAndValidCitations(t *testing.T) {
	verification := &ServiceIdentityIndependentEvidence{Source: "signoz_service_name", Matched: false, ServiceName: "jgcloud-usage"}
	svc, fx, batches := automationFixture(t, verification, []string{acceptJudgment("ev-1"), acceptJudgment("ev-1")})
	out, err := svc.EvaluateAndRegisterCandidate(context.Background(), "ident-1", Actor{})
	if err != nil {
		t.Fatalf("evaluate without signoz: %v", err)
	}
	if out.AutoRegistered || !out.ManualRequired || len(fx.apps.apps) != 0 || batches.rows[0].Status != domain.ServiceIdentityAutomationManualRequired {
		t.Fatalf("missing signoz must stay manual: out=%+v apps=%+v", out, fx.apps.apps)
	}

	verification.Matched = true
	svc, fx, _ = automationFixture(t, verification, []string{`{"decision":"accept","confidence":0.9,"reason":"x","cited_evidence_ids":["unknown"]}`, acceptJudgment("ev-2")})
	out, err = svc.EvaluateAndRegisterCandidate(context.Background(), "ident-1", Actor{})
	if err != nil {
		t.Fatalf("evaluate unknown citation: %v", err)
	}
	if out.AutoRegistered || len(fx.apps.apps) != 0 {
		t.Fatalf("unknown evidence citation must not auto register: %+v", out)
	}
}

func TestServiceIdentityAutomationRejectAndIgnoredIdentity(t *testing.T) {
	verification := &ServiceIdentityIndependentEvidence{Source: "signoz_service_name", Matched: true, ServiceName: "jgcloud-usage"}
	reject := `{"decision":"reject","confidence":0.95,"reason":"generic driver","cited_evidence_ids":["ev-1"]}`
	svc, fx, batches := automationFixture(t, verification, []string{reject, acceptJudgment("ev-2")})
	out, err := svc.EvaluateAndRegisterCandidate(context.Background(), "ident-1", Actor{})
	if err != nil {
		t.Fatalf("evaluate reject: %v", err)
	}
	if out.AutoRegistered || batches.rows[0].Status != domain.ServiceIdentityAutomationRejected || len(fx.apps.apps) != 0 {
		t.Fatalf("reject must not register: %+v", out)
	}

	svc, fx, _ = automationFixture(t, verification, []string{acceptJudgment("ev-1"), acceptJudgment("ev-1")})
	fx.identities.rows[0].Status = domain.ServiceIdentityStatusIgnored
	if _, err = svc.EvaluateAndRegisterCandidate(context.Background(), "ident-1", Actor{}); err == nil {
		t.Fatal("ignored identity must not be auto evaluated")
	}
}

func TestServiceIdentityAutomationRollbackDelegatesAndAudits(t *testing.T) {
	fx := newServiceIdentityServiceFixture()
	batch := &domain.ServiceIdentityAutomationBatch{ID: "batch-1", IdentityID: "ident-1", Status: domain.ServiceIdentityAutomationRolledBack}
	svc := NewServiceIdentityAutomationService(fx.identities, &fakeAutomationBatchRepo{}, fx.svc, fakeAutomationVerifier{}, fakeAutomationJudge{}, fakeAutomationRollback{batch: batch}, fx.audit)
	out, err := svc.RollbackBatch(context.Background(), "batch-1", Actor{UserID: "u-1"})
	if err != nil || out.Status != domain.ServiceIdentityAutomationRolledBack {
		t.Fatalf("rollback: %+v err=%v", out, err)
	}
	if len(fx.audit.rows) == 0 {
		t.Fatal("rollback audit missing")
	}
	svc = NewServiceIdentityAutomationService(fx.identities, &fakeAutomationBatchRepo{}, fx.svc, fakeAutomationVerifier{}, fakeAutomationJudge{}, fakeAutomationRollback{err: errors.New("db down")}, fx.audit)
	if _, err = svc.RollbackBatch(context.Background(), "batch-1", Actor{}); err == nil {
		t.Fatal("rollback executor error must propagate")
	}
}

func TestIsLowRiskAutoDependencyCandidateRequiresT3Evidence(t *testing.T) {
	cited := map[string]bool{"ev-1": true}
	base := &domain.DependencyCandidate{
		ID: "cand-1", Status: domain.DependencyCandidateStatusProposed,
		RelationType: domain.RelationDependsOn, Confidence: domain.DependencyConfidenceHigh,
		EvidenceRefs: []domain.DependencyEvidenceRef{{EvidenceID: "ev-1"}},
		SourceTypes:  []string{domain.DependencySourcePostgresResourceName},
	}
	if isLowRiskAutoDependencyCandidate(base, cited) {
		t.Fatal("name-only evidence must not pass auto-confirm threshold")
	}
	withT3 := *base
	withT3.SourceTypes = []string{domain.DependencySourcePostgresResourceName, domain.DependencySourceClientIPExactMatch}
	if !isLowRiskAutoDependencyCandidate(&withT3, cited) {
		t.Fatal("client_ip_exact_match is T3 edge evidence and must pass")
	}
	withTrace := *base
	withTrace.SourceTypes = []string{domain.DependencySourceTraceServerAddress}
	if !isLowRiskAutoDependencyCandidate(&withTrace, cited) {
		t.Fatal("trace_server_address is T3 edge evidence and must pass")
	}
}

func TestDependencyEdgeTrustLevel(t *testing.T) {
	if got := domain.DependencyEdgeTrustLevel([]string{domain.DependencySourcePostgresResourceName, domain.DependencySourcePostgresServiceAlias}); got != domain.TrustT1 {
		t.Fatalf("same-channel name evidence must stay T1, got %s", got)
	}
	if got := domain.DependencyEdgeTrustLevel([]string{domain.DependencySourcePostgresResourceName, domain.DependencySourceClientIPExactMatch}); got != domain.TrustT3 {
		t.Fatalf("T3 evidence present must yield T3, got %s", got)
	}
}

func TestEvaluateTriggeredCandidateRejudgesOnlyEvidenceMissing(t *testing.T) {
	verification := &ServiceIdentityIndependentEvidence{Source: "signoz_service_name", Matched: false, ServiceName: "jgcloud-usage"}
	svc, _, batches := automationFixture(t, verification, []string{acceptJudgment("ev-1"), acceptJudgment("ev-1")})

	// 首次触发：第二证据缺失 -> manual_required，记录 independent_evidence_missing。
	out, err := svc.EvaluateTriggeredCandidate(context.Background(), "ident-1")
	if err != nil {
		t.Fatalf("first triggered evaluate: %v", err)
	}
	if out == nil || !out.ManualRequired || len(batches.rows) != 1 {
		t.Fatalf("first evaluate must produce manual_required batch: out=%+v rows=%d", out, len(batches.rows))
	}

	// 防护：上次批次是 evidence missing -> 允许重判（证据仍缺失则再次 manual_required）。
	out, err = svc.EvaluateTriggeredCandidate(context.Background(), "ident-1")
	if err != nil {
		t.Fatalf("re-triggered evaluate: %v", err)
	}
	if out == nil || len(batches.rows) != 2 {
		t.Fatalf("evidence-missing batch must be re-judgeable: out=%+v rows=%d", out, len(batches.rows))
	}

	// 上次失败原因不是证据缺失（insufficient_observations）-> 自动触发跳过。
	svc2, _, batches2 := automationFixture(t, verification, []string{acceptJudgment("ev-1"), acceptJudgment("ev-1")})
	batches2.rows = append(batches2.rows, domain.ServiceIdentityAutomationBatch{
		ID: "b-prev", IdentityID: "ident-1", Status: domain.ServiceIdentityAutomationManualRequired,
		DecisionPayload: map[string]any{"validation_failures": []any{"insufficient_observations"}},
	})
	out, err = svc2.EvaluateTriggeredCandidate(context.Background(), "ident-1")
	if err != nil {
		t.Fatalf("guarded evaluate: %v", err)
	}
	if out != nil || len(batches2.rows) != 1 {
		t.Fatalf("non-evidence-missing batch must skip auto re-judge: out=%+v rows=%d", out, len(batches2.rows))
	}
}

func TestServiceIdentityAutomationDegradesOnRollbackRate(t *testing.T) {
	verification := &ServiceIdentityIndependentEvidence{Source: "signoz_service_name", Matched: true, ServiceName: "jgcloud-usage", EvidenceID: "sig-ev", EntryCount: 3}
	svc, fx, batches := automationFixture(t, verification, []string{acceptJudgment("ev-1", "ev-2"), acceptJudgment("ev-1", "ev-2")})
	// 窗口内 5 个自动登记批次中 2 个被回滚（40% > 30% 阈值）-> 必须降级为仅预填。
	now := time.Now()
	for i := 0; i < 5; i++ {
		batch := domain.ServiceIdentityAutomationBatch{
			ID: "prev-" + string(rune('a'+i)), IdentityID: "ident-other", Status: domain.ServiceIdentityAutomationAutoRegistered,
			DecisionPayload: map[string]any{}, CreatedAt: now,
		}
		if i < 2 {
			batch.RolledBackBy = "ops"
			rb := now
			batch.RolledBackAt = &rb
		}
		batches.rows = append(batches.rows, batch)
	}
	out, err := svc.EvaluateAndRegisterCandidate(context.Background(), "ident-1", Actor{UserID: "u-1"})
	if err != nil {
		t.Fatalf("evaluate: %v", err)
	}
	if out.AutoRegistered || !out.ManualRequired || len(fx.apps.apps) != 0 {
		t.Fatalf("rollback rate above threshold must degrade to manual: out=%+v apps=%+v", out, fx.apps.apps)
	}
	latest := batches.rows[len(batches.rows)-1]
	if latest.Status != domain.ServiceIdentityAutomationManualRequired {
		t.Fatalf("degraded batch must be manual_required: %+v", latest.Status)
	}
	raw, _ := latest.DecisionPayload["validation_failures"].([]string)
	found := false
	for _, f := range raw {
		if f == "auto_degraded_rollback_rate" {
			found = true
		}
	}
	if !found {
		t.Fatalf("degradation reason must be recorded: %+v", latest.DecisionPayload["validation_failures"])
	}
}

func TestServiceIdentityAutomationNoDegradationBelowMinSamples(t *testing.T) {
	verification := &ServiceIdentityIndependentEvidence{Source: "signoz_service_name", Matched: true, ServiceName: "jgcloud-usage", EvidenceID: "sig-ev", EntryCount: 3}
	svc, _, batches := automationFixture(t, verification, []string{acceptJudgment("ev-1", "ev-2"), acceptJudgment("ev-1", "ev-2")})
	// 仅 2 个回滚批次（样本不足 5）-> 不降级。
	now := time.Now()
	for i := 0; i < 2; i++ {
		rb := now
		batches.rows = append(batches.rows, domain.ServiceIdentityAutomationBatch{
			ID: "prev-rb-" + string(rune('a'+i)), IdentityID: "ident-other", Status: domain.ServiceIdentityAutomationAutoRegistered,
			DecisionPayload: map[string]any{}, RolledBackBy: "ops", RolledBackAt: &rb, CreatedAt: now,
		})
	}
	out, err := svc.EvaluateAndRegisterCandidate(context.Background(), "ident-1", Actor{UserID: "u-1"})
	if err != nil {
		t.Fatalf("evaluate: %v", err)
	}
	if !out.AutoRegistered {
		t.Fatalf("small samples must not trigger degradation: %+v", out)
	}
}
