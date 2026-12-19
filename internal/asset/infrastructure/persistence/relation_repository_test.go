package persistence

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/asset/domain"
	"github.com/google/uuid"
)

func TestResourceRelationRepositoryLifecycle(t *testing.T) {
	db := openAssetTestPostgres(t)
	ctx := context.Background()
	appID := uniqueAssetAppID(t)
	sourceID := uniqueAssetResourceID(t)
	targetID := uniqueAssetResourceID(t)
	relationID := uuid.NewString()
	t.Cleanup(func() {
		_ = db.Exec("DELETE FROM asset_resource_relation WHERE relation_id = ?", relationID).Error
		deleteTestApplications(t, db, appID)
	})

	apps := NewApplicationRepository(db)
	if err := apps.Create(ctx, &domain.Application{ID: appID, Name: "topology-test"}); err != nil {
		t.Fatalf("create application: %v", err)
	}
	resources := NewResourceRepository(db)
	for _, id := range []string{sourceID, targetID} {
		if err := resources.Create(ctx, &domain.Resource{ID: id, ApplicationID: appID, Name: id}); err != nil {
			t.Fatalf("create resource: %v", err)
		}
	}

	repo := NewResourceRelationRepository(db)
	relation := &domain.ResourceRelation{
		ID: relationID, SourceResourceID: sourceID, TargetResourceID: targetID,
		RelationType: domain.RelationDependsOn, Origin: domain.RelationOriginManual,
	}
	if err := repo.Create(ctx, relation); err != nil {
		t.Fatalf("create relation: %v", err)
	}
	if relation.CreatedAt.IsZero() || relation.UpdatedAt.IsZero() {
		t.Fatal("gorm hooks should maintain timestamps")
	}
	if err := repo.Create(ctx, relation); !errors.Is(err, domain.ErrAlreadyExists) {
		t.Fatalf("expected unique conflict, got %v", err)
	}
	count, err := repo.CountByResourceID(ctx, sourceID)
	if err != nil || count != 1 {
		t.Fatalf("count=%d err=%v", count, err)
	}
	rows, err := repo.ListByResourceIDs(ctx, []string{targetID})
	if err != nil || len(rows) != 1 || rows[0].ID != relationID {
		t.Fatalf("rows=%+v err=%v", rows, err)
	}
	loaded, err := repo.GetByID(ctx, relationID)
	if err != nil || loaded.SourceResourceID != sourceID {
		t.Fatalf("loaded=%+v err=%v", loaded, err)
	}
	if err := repo.Delete(ctx, relationID); err != nil {
		t.Fatalf("delete relation: %v", err)
	}
	if _, err := repo.GetByID(ctx, relationID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("expected not found, got %v", err)
	}
}

// TestResourceRelationRepositoryAIWeaveFields 覆盖 migration 0119 编织增量字段的
// 读写往返与存储边界（adr-huawei-native-first-sync §3.4，W1）。
func TestResourceRelationRepositoryAIWeaveFields(t *testing.T) {
	db := openAssetTestPostgres(t)
	ctx := context.Background()
	appID := uniqueAssetAppID(t)
	sourceID := uniqueAssetResourceID(t)
	targetID := uniqueAssetResourceID(t)
	weaveRelID := uuid.NewString()
	manualRelID := uuid.NewString()
	t.Cleanup(func() {
		_ = db.Exec("DELETE FROM asset_resource_relation WHERE relation_id IN ?", []string{weaveRelID, manualRelID}).Error
		deleteTestApplications(t, db, appID)
	})

	apps := NewApplicationRepository(db)
	if err := apps.Create(ctx, &domain.Application{ID: appID, Name: "weave-test"}); err != nil {
		t.Fatalf("create application: %v", err)
	}
	resources := NewResourceRepository(db)
	for _, id := range []string{sourceID, targetID} {
		if err := resources.Create(ctx, &domain.Resource{ID: id, ApplicationID: appID, Name: id}); err != nil {
			t.Fatalf("create resource: %v", err)
		}
	}
	repo := NewResourceRelationRepository(db)

	// 1) 编织边全字段往返：origin=ai_weave、显式 T1（inferred 档）、confidence、
	//    reasoning_summary、ai_run_id。
	confidence := 0.72
	weave := &domain.ResourceRelation{
		ID: weaveRelID, SourceResourceID: sourceID, TargetResourceID: targetID,
		RelationType: domain.RelationDependsOn, Origin: domain.RelationOriginAIWeave,
		TrustLevel:       domain.TrustT1,
		Confidence:       &confidence,
		ReasoningSummary: "网段包含+命名规律：支付服务与支付库同 VPC 且命名同前缀",
		AIRunID:          "weave-run-001",
		EvidenceRefs:     []string{"ev-1", "ev-2"},
	}
	if err := repo.Create(ctx, weave); err != nil {
		t.Fatalf("create weave relation: %v", err)
	}
	loaded, err := repo.GetByID(ctx, weaveRelID)
	if err != nil {
		t.Fatalf("load weave relation: %v", err)
	}
	if loaded.Origin != domain.RelationOriginAIWeave || loaded.TrustLevel != domain.TrustT1 {
		t.Fatalf("origin/trust mismatch: %+v", loaded)
	}
	if loaded.Confidence == nil || *loaded.Confidence != confidence {
		t.Fatalf("confidence mismatch: %+v", loaded.Confidence)
	}
	if loaded.ReasoningSummary != weave.ReasoningSummary {
		t.Fatalf("reasoning mismatch: %q", loaded.ReasoningSummary)
	}
	if loaded.AIRunID != "weave-run-001" {
		t.Fatalf("ai_run_id mismatch: %q", loaded.AIRunID)
	}
	if len(loaded.EvidenceRefs) != 2 {
		t.Fatalf("evidence refs mismatch: %+v", loaded.EvidenceRefs)
	}

	// 2) 非编织边：confidence 必须读出 NULL（nil），编织字段为空。
	manual := &domain.ResourceRelation{
		ID: manualRelID, SourceResourceID: targetID, TargetResourceID: sourceID,
		RelationType: domain.RelationDependsOn, Origin: domain.RelationOriginManual,
	}
	if err := repo.Create(ctx, manual); err != nil {
		t.Fatalf("create manual relation: %v", err)
	}
	loadedManual, err := repo.GetByID(ctx, manualRelID)
	if err != nil {
		t.Fatalf("load manual relation: %v", err)
	}
	if loadedManual.Confidence != nil {
		t.Fatalf("manual edge confidence should be NULL, got %+v", *loadedManual.Confidence)
	}
	if loadedManual.ReasoningSummary != "" || loadedManual.AIRunID != "" {
		t.Fatalf("manual edge weave fields should be empty: %+v", loadedManual)
	}
	if loadedManual.TrustLevel != domain.TrustT4 {
		t.Fatalf("manual edge default trust should be T4, got %q", loadedManual.TrustLevel)
	}
}

// TestResourceRelationRepositoryWeaveDefaults 验证空级别编织边按 origin 推导 T0 兜底，
// 以及 reasoning_summary 超长按字符截断（含多字节字符）。
func TestResourceRelationRepositoryWeaveDefaults(t *testing.T) {
	db := openAssetTestPostgres(t)
	ctx := context.Background()
	appID := uniqueAssetAppID(t)
	sourceID := uniqueAssetResourceID(t)
	targetID := uniqueAssetResourceID(t)
	relationID := uuid.NewString()
	t.Cleanup(func() {
		_ = db.Exec("DELETE FROM asset_resource_relation WHERE relation_id = ?", relationID).Error
		deleteTestApplications(t, db, appID)
	})

	apps := NewApplicationRepository(db)
	if err := apps.Create(ctx, &domain.Application{ID: appID, Name: "weave-default-test"}); err != nil {
		t.Fatalf("create application: %v", err)
	}
	resources := NewResourceRepository(db)
	for _, id := range []string{sourceID, targetID} {
		if err := resources.Create(ctx, &domain.Resource{ID: id, ApplicationID: appID, Name: id}); err != nil {
			t.Fatalf("create resource: %v", err)
		}
	}
	repo := NewResourceRelationRepository(db)

	// 空 TrustLevel 的编织边必须归一为 T0（hypothesis 兜底），不得虚高。
	longReasoning := ""
	for len([]rune(longReasoning)) < 250 {
		longReasoning += "编织推理"
	}
	zero := 0.0
	relation := &domain.ResourceRelation{
		ID: relationID, SourceResourceID: sourceID, TargetResourceID: targetID,
		RelationType: domain.RelationLocatedIn, Origin: domain.RelationOriginAIWeave,
		Confidence:       &zero, // 0 是合法置信度，必须与 NULL 区分
		ReasoningSummary: longReasoning,
		AIRunID:          "weave-run-002",
	}
	if err := repo.Create(ctx, relation); err != nil {
		t.Fatalf("create weave relation: %v", err)
	}
	loaded, err := repo.GetByID(ctx, relationID)
	if err != nil {
		t.Fatalf("load weave relation: %v", err)
	}
	if loaded.TrustLevel != domain.TrustT0 {
		t.Fatalf("empty trust on ai_weave should normalize to T0, got %q", loaded.TrustLevel)
	}
	if loaded.Confidence == nil || *loaded.Confidence != 0 {
		t.Fatalf("zero confidence must round-trip distinct from NULL: %+v", loaded.Confidence)
	}
	if got := len([]rune(loaded.ReasoningSummary)); got != 200 {
		t.Fatalf("reasoning should truncate to 200 runes, got %d", got)
	}
}

// W5 新增仓储方法的 PG 集成测试：ListByOrigin/UpdateTrustAndEvidence/DeleteByAIRunID。
// 本地 PG 不可用时按既有机制 skip——dev 环境实跑。

func TestResourceRelationRepositoryLifecycleMethods(t *testing.T) {
	db := openAssetTestPostgres(t)
	ctx := context.Background()
	appID := uniqueAssetAppID(t)
	resA := uniqueAssetResourceID(t)
	resB := uniqueAssetResourceID(t)
	resC := uniqueAssetResourceID(t)
	t.Cleanup(func() {
		_ = db.Exec("DELETE FROM asset_resource_relation WHERE source_resource_id IN ?", []string{resA, resB, resC}).Error
		deleteTestApplications(t, db, appID)
	})

	apps := NewApplicationRepository(db)
	if err := apps.Create(ctx, &domain.Application{ID: appID, Name: "lifecycle-test"}); err != nil {
		t.Fatalf("create application: %v", err)
	}
	resources := NewResourceRepository(db)
	for _, id := range []string{resA, resB, resC} {
		if err := resources.Create(ctx, &domain.Resource{ID: id, ApplicationID: appID, Name: id}); err != nil {
			t.Fatalf("create resource: %v", err)
		}
	}
	repo := NewResourceRelationRepository(db)

	// 两条编织边（同批次 run-pg-1）+ 一条其他批次编织边 + 一条人工边。
	now := time.Now().UTC()
	weave1 := &domain.ResourceRelation{
		ID: uuid.NewString(), SourceResourceID: resA, TargetResourceID: resB,
		RelationType: domain.RelationDependsOn, Origin: domain.RelationOriginAIWeave,
		TrustLevel: domain.TrustT3, AIRunID: "run-pg-1", VerifiedAt: &now,
	}
	weave2 := &domain.ResourceRelation{
		ID: uuid.NewString(), SourceResourceID: resA, TargetResourceID: resC,
		RelationType: domain.RelationDependsOn, Origin: domain.RelationOriginAIWeave,
		TrustLevel: domain.TrustT1, AIRunID: "run-pg-1",
	}
	other := &domain.ResourceRelation{
		ID: uuid.NewString(), SourceResourceID: resB, TargetResourceID: resC,
		RelationType: domain.RelationDependsOn, Origin: domain.RelationOriginAIWeave,
		TrustLevel: domain.TrustT0, AIRunID: "run-pg-other",
	}
	manual := &domain.ResourceRelation{
		ID: uuid.NewString(), SourceResourceID: resB, TargetResourceID: resA,
		RelationType: domain.RelationDependsOn, Origin: domain.RelationOriginManual,
	}
	for _, rel := range []*domain.ResourceRelation{weave1, weave2, other, manual} {
		if err := repo.Create(ctx, rel); err != nil {
			t.Fatalf("create relation: %v", err)
		}
	}

	// ListByOrigin：只命中编织边，人工边排除。
	rows, err := repo.ListByOrigin(ctx, domain.RelationOriginAIWeave, 100, 0)
	if err != nil {
		t.Fatalf("list by origin: %v", err)
	}
	ids := map[string]bool{}
	for _, row := range rows {
		ids[row.ID] = true
	}
	if !ids[weave1.ID] || !ids[weave2.ID] || !ids[other.ID] {
		t.Fatalf("weave edges should all be listed: %v", ids)
	}
	if ids[manual.ID] {
		t.Fatalf("manual edge must not appear in ai_weave scan")
	}
	// 空 origin 防御返回空。
	if empty, _ := repo.ListByOrigin(ctx, "", 100, 0); len(empty) != 0 {
		t.Fatalf("empty origin should return empty")
	}

	// UpdateTrustAndEvidence：降档 T3→T0 并刷新证据引用与 verified_at；
	// 产出时事实（ai_run_id/origin）不可变。
	newTime := time.Now().UTC()
	if err := repo.UpdateTrustAndEvidence(ctx, weave1.ID, domain.TrustT0, []string{"ev-x"}, &newTime); err != nil {
		t.Fatalf("update trust: %v", err)
	}
	got, err := repo.GetByID(ctx, weave1.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.TrustLevel != domain.TrustT0 {
		t.Fatalf("trust = %s want T0", got.TrustLevel)
	}
	if len(got.EvidenceRefs) != 1 || got.EvidenceRefs[0] != "ev-x" {
		t.Fatalf("evidence refs not refreshed: %v", got.EvidenceRefs)
	}
	if got.AIRunID != "run-pg-1" {
		t.Fatalf("production-time facts must be immutable, ai_run_id = %s", got.AIRunID)
	}
	if got.Origin != domain.RelationOriginAIWeave {
		t.Fatalf("origin must not change")
	}
	// 不存在 id 报 ErrNotFound。
	if err := repo.UpdateTrustAndEvidence(ctx, "missing", domain.TrustT0, nil, &newTime); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("missing id should ErrNotFound, got %v", err)
	}

	// DeleteByAIRunID：只删目标批次边，其他批次与人工边存活；返回行数精确。
	deleted, err := repo.DeleteByAIRunID(ctx, "run-pg-1")
	if err != nil {
		t.Fatalf("delete by run: %v", err)
	}
	if deleted != 2 {
		t.Fatalf("deleted = %d want 2", deleted)
	}
	if _, err := repo.GetByID(ctx, other.ID); err != nil {
		t.Fatalf("other run edge must survive")
	}
	if _, err := repo.GetByID(ctx, manual.ID); err != nil {
		t.Fatalf("manual edge must survive")
	}
	// 重复删除幂等 0 行不报错。
	again, err := repo.DeleteByAIRunID(ctx, "run-pg-1")
	if err != nil || again != 0 {
		t.Fatalf("repeat delete should be idempotent 0, got %d err %v", again, err)
	}
	// 空 run id 防御。
	if n, err := repo.DeleteByAIRunID(ctx, ""); err != nil || n != 0 {
		t.Fatalf("empty run id should no-op")
	}
}
