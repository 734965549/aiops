package application

import (
	"context"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/asset/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

// 编织批次回滚测试（W5）：任何 AI 边可回滚——删除批次产出、留痕、幂等。

type weaveRollbackFixture struct {
	service   *TopologyWeaveService
	relations *fakeRelationRepo
	runs      *fakeWeaveRunRepo
	audit     *captureAuditRecorder
}

func newWeaveRollbackFixture() *weaveRollbackFixture {
	relations := &fakeRelationRepo{}
	runs := newFakeWeaveRunRepo()
	audit := &captureAuditRecorder{}
	service := NewTopologyWeaveService(&fakeResRepo{}, relations, &fakeDependencyCandidateRepo{}, runs, nil, audit, 40, 20)
	return &weaveRollbackFixture{service: service, relations: relations, runs: runs, audit: audit}
}

func finishedWeaveRun(runID string) *domain.TopologyWeaveRun {
	return &domain.TopologyWeaveRun{
		RunID: runID, TriggerType: domain.WeaveRunTriggerManual,
		Status: domain.WeaveRunStatusSuccess, StartedAt: time.Now().UTC(),
	}
}

func TestWeaveRollbackDeletesRunEdgesAndStamps(t *testing.T) {
	f := newWeaveRollbackFixture()
	ctx := context.Background()
	run := finishedWeaveRun("run-rb-1")
	if err := f.runs.Create(ctx, run); err != nil {
		t.Fatal(err)
	}
	// 批次产出两边 + 一条其他批次的边（不得误删）+ 一条人工边（不得误删）。
	f.relations.rows = append(f.relations.rows,
		weaveEdgeRow("rel-1", "a", "b", domain.RelationDependsOn, domain.TrustT3),
		weaveEdgeRow("rel-2", "a", "c", domain.RelationDependsOn, domain.TrustT0),
		domain.ResourceRelation{ID: "rel-other-run", SourceResourceID: "a", TargetResourceID: "d",
			RelationType: domain.RelationDependsOn, Origin: domain.RelationOriginAIWeave, TrustLevel: domain.TrustT1, AIRunID: "run-other"},
		domain.ResourceRelation{ID: "rel-manual", SourceResourceID: "a", TargetResourceID: "e",
			RelationType: domain.RelationDependsOn, Origin: domain.RelationOriginManual, TrustLevel: domain.TrustT4},
	)
	f.relations.rows[0].AIRunID = "run-rb-1"
	f.relations.rows[1].AIRunID = "run-rb-1"

	result, err := f.service.RollbackWeaveRun(ctx, "run-rb-1", Actor{UserID: "op-1"})
	if err != nil {
		t.Fatalf("rollback: %v", err)
	}
	if result.EdgesDeleted != 2 {
		t.Fatalf("edges deleted = %d want 2", result.EdgesDeleted)
	}
	if result.AlreadyRolledBack {
		t.Fatalf("first rollback should not be marked as repeat")
	}
	// 批次行留痕。
	if result.Run.RolledBackAt == nil || result.Run.RolledBackBy != "op-1" {
		t.Fatalf("run should be stamped, got %+v", result.Run)
	}
	stored, _ := f.runs.GetByID(ctx, "run-rb-1")
	if stored.RolledBackAt == nil || stored.RolledBackBy != "op-1" {
		t.Fatalf("stored run should be stamped")
	}
	// 其他批次边与人工边存活。
	if findRelation(f.relations.rows, "rel-other-run") == nil {
		t.Fatalf("other run edges must survive")
	}
	if findRelation(f.relations.rows, "rel-manual") == nil {
		t.Fatalf("manual edges must survive")
	}
	if findRelation(f.relations.rows, "rel-1") != nil || findRelation(f.relations.rows, "rel-2") != nil {
		t.Fatalf("run edges should be deleted")
	}
	// 审计：一次回滚一条含删除边数。
	if len(f.audit.records) != 1 || f.audit.records[0].Action != AuditRollbackWeaveRun {
		t.Fatalf("want 1 rollback audit, got %+v", f.audit.records)
	}
	if f.audit.records[0].Payload["edges_deleted"].(int64) != 2 {
		t.Fatalf("audit should carry deleted count, got %+v", f.audit.records[0].Payload)
	}
}

func TestWeaveRollbackRejectsRunningRun(t *testing.T) {
	f := newWeaveRollbackFixture()
	ctx := context.Background()
	run := finishedWeaveRun("run-running")
	run.Status = domain.WeaveRunStatusRunning
	if err := f.runs.Create(ctx, run); err != nil {
		t.Fatal(err)
	}
	_, err := f.service.RollbackWeaveRun(ctx, "run-running", Actor{UserID: "op-1"})
	if err == nil {
		t.Fatalf("running run rollback must be rejected")
	}
	if apperr.CodeOf(err) != apperr.CodeFailedPrecondition {
		t.Fatalf("error code = %v want FAILED_PRECONDITION", apperr.CodeOf(err))
	}
	// 未产生删除与留痕。
	stored, _ := f.runs.GetByID(ctx, "run-running")
	if stored.RolledBackAt != nil {
		t.Fatalf("rejected rollback must not stamp")
	}
}

func TestWeaveRollbackIdempotentRepeat(t *testing.T) {
	f := newWeaveRollbackFixture()
	ctx := context.Background()
	run := finishedWeaveRun("run-rb-2")
	if err := f.runs.Create(ctx, run); err != nil {
		t.Fatal(err)
	}
	f.relations.rows = append(f.relations.rows, weaveEdgeRow("rel-1", "a", "b", domain.RelationDependsOn, domain.TrustT1))
	f.relations.rows[0].AIRunID = "run-rb-2"

	first, err := f.service.RollbackWeaveRun(ctx, "run-rb-2", Actor{UserID: "op-1"})
	if err != nil {
		t.Fatalf("first rollback: %v", err)
	}
	firstStamp := first.Run.RolledBackAt

	// 重复回滚：幂等返回，edges_deleted=0，不重刷首次留痕，不重复审计。
	second, err := f.service.RollbackWeaveRun(ctx, "run-rb-2", Actor{UserID: "op-2"})
	if err != nil {
		t.Fatalf("repeat rollback should be idempotent success: %v", err)
	}
	if !second.AlreadyRolledBack {
		t.Fatalf("repeat should be marked already_rolled_back")
	}
	if second.EdgesDeleted != 0 {
		t.Fatalf("repeat should delete 0, got %d", second.EdgesDeleted)
	}
	if !second.Run.RolledBackAt.Equal(*firstStamp) || second.Run.RolledBackBy != "op-1" {
		t.Fatalf("first stamp must be preserved, got %+v", second.Run)
	}
	if len(f.audit.records) != 1 {
		t.Fatalf("repeat rollback should not re-audit, got %d records", len(f.audit.records))
	}
}

func TestWeaveRollbackNotFound(t *testing.T) {
	f := newWeaveRollbackFixture()
	_, err := f.service.RollbackWeaveRun(context.Background(), "run-missing", Actor{UserID: "op-1"})
	if err == nil {
		t.Fatalf("missing run must error")
	}
}
