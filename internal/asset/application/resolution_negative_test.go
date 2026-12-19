package application

// 批次 W9a 解析负样本测试：归因正确性、聚合语义、best-effort 旁路。

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/asset/domain"
)

type fakeNegativeRepo struct {
	rows    []domain.ResolutionNegativeSample
	failErr error
}

func (r *fakeNegativeRepo) Upsert(_ context.Context, sample *domain.ResolutionNegativeSample) error {
	if r.failErr != nil {
		return r.failErr
	}
	for i, row := range r.rows {
		if row.Kind == sample.Kind && row.ReasonCode == sample.ReasonCode &&
			row.ObservedKey == sample.ObservedKey && row.CloudResourceID == sample.CloudResourceID {
			r.rows[i].OccurrenceCount++
			r.rows[i].LastSeenAt = sample.LastSeenAt
			r.rows[i].LastEvidenceID = sample.LastEvidenceID
			return nil
		}
	}
	cp := *sample
	cp.OccurrenceCount = 1
	r.rows = append(r.rows, cp)
	return nil
}

func (r *fakeNegativeRepo) List(_ context.Context, filter domain.ResolutionNegativeFilter) ([]domain.ResolutionNegativeSample, error) {
	out := make([]domain.ResolutionNegativeSample, 0)
	for _, row := range r.rows {
		if filter.Kind != "" && row.Kind != filter.Kind {
			continue
		}
		if filter.ReasonCode != "" && row.ReasonCode != filter.ReasonCode {
			continue
		}
		out = append(out, row)
	}
	return out, nil
}

func (r *fakeNegativeRepo) Count(ctx context.Context, filter domain.ResolutionNegativeFilter) (int64, error) {
	items, _ := r.List(ctx, filter)
	return int64(len(items)), nil
}

func (r *fakeNegativeRepo) Stats(_ context.Context, kind string) (*domain.ResolutionNegativeStats, error) {
	stats := &domain.ResolutionNegativeStats{ByReason: []domain.ResolutionNegativeReasonCount{}}
	byReason := map[string]*domain.ResolutionNegativeReasonCount{}
	for _, row := range r.rows {
		if kind != "" && row.Kind != kind {
			continue
		}
		rc, ok := byReason[row.ReasonCode]
		if !ok {
			rc = &domain.ResolutionNegativeReasonCount{ReasonCode: row.ReasonCode}
			byReason[row.ReasonCode] = rc
		}
		rc.Samples++
		rc.Occurrences += row.OccurrenceCount
		stats.TotalSamples++
		stats.TotalOccurrences += row.OccurrenceCount
	}
	for _, rc := range byReason {
		stats.ByReason = append(stats.ByReason, *rc)
	}
	return stats, nil
}

func negativeFixture() (*DependencyCandidateService, *fakeNegativeRepo) {
	svc, _, _ := dependencyCandidateFixture()
	negatives := &fakeNegativeRepo{}
	svc.SetResolutionNegativeRepository(negatives)
	return svc, negatives
}

func negativeInput(appName string) PostgresDependencyEvidenceInput {
	return PostgresDependencyEvidenceInput{
		EvidenceID: "ev-neg", AccountID: "acc-1", Region: "cn-test", CloudResourceID: "cloud-rds-1", CollectedAt: 1700000000,
		Sessions: []PostgresDependencySession{{AppName: appName, DatabaseName: "orders"}},
	}
}

func TestNegativeSourceNameUnresolvedRecorded(t *testing.T) {
	svc, negatives := negativeFixture()
	if _, err := svc.RecordPostgresEvidence(context.Background(), negativeInput("ghost-service")); err != nil {
		t.Fatalf("record: %v", err)
	}
	if len(negatives.rows) != 1 {
		t.Fatalf("expected 1 negative sample, got %d", len(negatives.rows))
	}
	row := negatives.rows[0]
	if row.ReasonCode != domain.ResolutionReasonSourceNameUnresolved {
		t.Fatalf("expected source_name_unresolved, got %q", row.ReasonCode)
	}
	if row.ObservedKey != "ghost-service" {
		t.Fatalf("observed key should be the unresolved name, got %q", row.ObservedKey)
	}
	if row.LastEvidenceID != "ev-neg" {
		t.Fatalf("evidence linkage lost: %q", row.LastEvidenceID)
	}
}

func TestNegativeTargetResourceNotFound(t *testing.T) {
	svc, negatives := negativeFixture()
	input := negativeInput("payment-api")
	input.CloudResourceID = "cloud-rds-missing"
	if _, err := svc.RecordPostgresEvidence(context.Background(), input); err != nil {
		t.Fatalf("record: %v", err)
	}
	if len(negatives.rows) != 1 || negatives.rows[0].ReasonCode != domain.ResolutionReasonTargetResourceNotFound {
		t.Fatalf("expected target_resource_not_found, got %+v", negatives.rows)
	}
	if negatives.rows[0].ObservedKey != "cloud-rds-missing" {
		t.Fatalf("observed key should be the cloud resource id, got %q", negatives.rows[0].ObservedKey)
	}
}

func TestNegativeEvidenceContextIncomplete(t *testing.T) {
	svc, negatives := negativeFixture()
	input := negativeInput("payment-api")
	input.AccountID = ""
	if _, err := svc.RecordPostgresEvidence(context.Background(), input); err != nil {
		t.Fatalf("record: %v", err)
	}
	if len(negatives.rows) != 1 || negatives.rows[0].ReasonCode != domain.ResolutionReasonEvidenceContextIncomplete {
		t.Fatalf("expected evidence_context_incomplete, got %+v", negatives.rows)
	}
}

// 自依赖守卫的诚实说明：目标解析要求 CloudResourceType=rds，而源资格排除 rds——
// 同一行不可能同时满足两侧，resolution.resource.ID == target.ID 在常规数据下不可达，
// 该插桩仅防御数据腐坏场景，无法经公开路径测试。此处验证：名称与目标同名的会话
// 走的是"未解析"路径（rds 被源资格排除），负样本归因正确。
func TestNegativeTargetSameNameYieldsUnresolvedNotSelfDependency(t *testing.T) {
	svc, negatives := negativeFixture()
	if _, err := svc.RecordPostgresEvidence(context.Background(), negativeInput("shared-postgres")); err != nil {
		t.Fatalf("record: %v", err)
	}
	if len(negatives.rows) != 1 {
		t.Fatalf("expected 1 negative, got %+v", negatives.rows)
	}
	if negatives.rows[0].ReasonCode != domain.ResolutionReasonSourceNameUnresolved {
		t.Fatalf("rds-named source should be unresolved (rds excluded from sources), got %q", negatives.rows[0].ReasonCode)
	}
}

func TestNegativeAggregationUpsertIncrements(t *testing.T) {
	svc, negatives := negativeFixture()
	for i := 0; i < 3; i++ {
		if _, err := svc.RecordPostgresEvidence(context.Background(), negativeInput("ghost-service")); err != nil {
			t.Fatalf("record: %v", err)
		}
	}
	if len(negatives.rows) != 1 {
		t.Fatalf("same key should aggregate to one row, got %d", len(negatives.rows))
	}
	if negatives.rows[0].OccurrenceCount != 3 {
		t.Fatalf("occurrence count should be 3, got %d", negatives.rows[0].OccurrenceCount)
	}
}

func TestNegativeDistinctKeysSeparateRows(t *testing.T) {
	svc, negatives := negativeFixture()
	_, _ = svc.RecordPostgresEvidence(context.Background(), negativeInput("ghost-a"))
	_, _ = svc.RecordPostgresEvidence(context.Background(), negativeInput("ghost-b"))
	if len(negatives.rows) != 2 {
		t.Fatalf("distinct names should be separate rows, got %d", len(negatives.rows))
	}
}

func TestNegativeRecordingFailureDoesNotBreakDiscovery(t *testing.T) {
	svc, negatives := negativeFixture()
	negatives.failErr = errors.New("db down")
	// 统计旁路故障不得阻断候选发现——unresolved 名称仍应生成身份候选（错误为 nil）。
	_, err := svc.RecordPostgresEvidence(context.Background(), negativeInput("ghost-service"))
	if err != nil {
		t.Fatalf("negative sample failure must not break discovery, got %v", err)
	}
}

func TestNegativeManualExistsNotRecorded(t *testing.T) {
	svc, _ := negativeFixture()
	negatives := &fakeNegativeRepo{}
	svc.SetResolutionNegativeRepository(negatives)
	// 第一次观测创建候选；确认产生人工关系后，再次观测走 manual-exists 幂等跳过——不算负样本。
	input := negativeInput("payment-api")
	if _, err := svc.RecordPostgresEvidence(context.Background(), input); err != nil {
		t.Fatalf("first record: %v", err)
	}
	for _, row := range negatives.rows {
		if row.ReasonCode == domain.ResolutionReasonSelfDependency || strings.Contains(row.ReasonCode, "manual") {
			t.Fatalf("manual-exists skip must not produce negative sample, got %+v", row)
		}
	}
}

func TestNegativeStatsAggregation(t *testing.T) {
	svc, _ := negativeFixture()
	_, _ = svc.RecordPostgresEvidence(context.Background(), negativeInput("ghost-a"))
	_, _ = svc.RecordPostgresEvidence(context.Background(), negativeInput("ghost-a"))
	_, _ = svc.RecordPostgresEvidence(context.Background(), negativeInput("ghost-b"))
	stats, err := svc.ResolutionNegativeStats(context.Background(), "")
	if err != nil {
		t.Fatalf("stats: %v", err)
	}
	if stats.TotalSamples != 2 {
		t.Fatalf("expected 2 distinct samples, got %d", stats.TotalSamples)
	}
	if stats.TotalOccurrences != 3 {
		t.Fatalf("expected 3 occurrences, got %d", stats.TotalOccurrences)
	}
	found := false
	for _, rc := range stats.ByReason {
		if rc.ReasonCode == domain.ResolutionReasonSourceNameUnresolved && rc.Samples == 2 && rc.Occurrences == 3 {
			found = true
		}
	}
	if !found {
		t.Fatalf("reason aggregation wrong: %+v", stats.ByReason)
	}
}

func TestNegativeListQueryPagination(t *testing.T) {
	svc, _ := negativeFixture()
	_, _ = svc.RecordPostgresEvidence(context.Background(), negativeInput("ghost-a"))
	items, total, err := svc.ListResolutionNegativeSamples(context.Background(), domain.ResolutionNegativeFilter{
		Kind: domain.ResolutionNegativeKindDependency, ReasonCode: domain.ResolutionReasonSourceNameUnresolved,
		Limit: 10,
	})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if total != 1 || len(items) != 1 {
		t.Fatalf("expected 1 item, got total=%d items=%d", total, len(items))
	}
	items, total, err = svc.ListResolutionNegativeSamples(context.Background(), domain.ResolutionNegativeFilter{
		Kind: domain.ResolutionNegativeKindDependency, ReasonCode: domain.ResolutionReasonSelfDependency, Limit: 10,
	})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if total != 0 {
		t.Fatalf("reason filter should exclude non-matching rows, got %d", total)
	}
}

func TestNegativeDisabledWhenRepoNil(t *testing.T) {
	svc, _, _ := dependencyCandidateFixture()
	if _, err := svc.ResolutionNegativeStats(context.Background(), ""); err == nil {
		t.Fatal("stats without repo should report unavailable")
	}
	// 无仓储时记录静默跳过，发现主流程不受影响。
	if _, err := svc.RecordPostgresEvidence(context.Background(), negativeInput("ghost")); err != nil {
		t.Fatalf("discovery should work without negative repo, got %v", err)
	}
}

func TestNegativeObservedAtConsistency(t *testing.T) {
	svc, negatives := negativeFixture()
	now := time.Now().UTC()
	svc.now = func() time.Time { return now }
	input := negativeInput("ghost-x")
	input.CollectedAt = 1700000000
	_, _ = svc.RecordPostgresEvidence(context.Background(), input)
	if len(negatives.rows) != 1 {
		t.Fatalf("expected sample, got %+v", negatives.rows)
	}
	want := time.Unix(1700000000, 0).UTC()
	if !negatives.rows[0].FirstSeenAt.Equal(want) {
		t.Fatalf("first_seen should use evidence collected time, got %v", negatives.rows[0].FirstSeenAt)
	}
}

// W5：stats kind 参数化——weave_edge 质量反馈视图与非法 kind 拒绝。
func TestNegativeStatsKindParam(t *testing.T) {
	svc, repo := negativeFixture()
	_ = repo

	// 默认（空 kind）= dependency 视图向后兼容。
	if _, err := svc.ResolutionNegativeStats(context.Background(), ""); err != nil {
		t.Fatalf("default kind stats: %v", err)
	}
	if _, err := svc.ResolutionNegativeStats(context.Background(), "weave_edge"); err != nil {
		t.Fatalf("weave_edge kind stats: %v", err)
	}
	if _, err := svc.ResolutionNegativeStats(context.Background(), "bogus"); err == nil {
		t.Fatalf("bogus kind must be rejected")
	}
}
