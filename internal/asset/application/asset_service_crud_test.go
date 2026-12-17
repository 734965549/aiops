package application

import (
	"context"
	"strings"
	"testing"

	"github.com/734965549/aiops/internal/asset/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

func TestAssetService_UpdateApplication(t *testing.T) {
	audit := &capturingAssetAudit{}
	apps := &fakeAppRepo{apps: map[string]domain.Application{
		"payment-service": {ID: "app-1", Name: "payment-service", Environment: "prod"},
	}}
	svc := NewAssetService(apps, &fakeResRepo{}, nil, nil, nil, audit, nil)
	out, err := svc.UpdateApplication(context.Background(), "app-1", Actor{UserID: "u1"}, UpdateApplicationInput{
		Name: "payment-v2", Environment: "staging", Namespace: "pay", Description: "updated",
	})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if out.Name != "payment-v2" || out.Environment != "staging" {
		t.Fatalf("unexpected dto: %+v", out)
	}
	if len(audit.rows) != 1 || audit.rows[0].Action != AuditUpdateApplication {
		t.Fatalf("unexpected audit: %+v", audit.rows)
	}
}

func TestAssetService_DeleteApplicationBlockedWhenHasResources(t *testing.T) {
	apps := &fakeAppRepo{apps: map[string]domain.Application{
		"payment-service": {ID: "app-1", Name: "payment-service"},
	}}
	resources := &fakeResRepo{rows: []domain.Resource{
		{ID: "res-1", ApplicationID: "app-1", Pod: "p1"},
	}}
	svc := NewAssetService(apps, resources, nil, nil, nil, NoopAuditRecorder{}, nil)
	err := svc.DeleteApplication(context.Background(), "app-1", Actor{UserID: "u1"})
	if err == nil || apperr.FromError(err).Code != apperr.CodeFailedPrecondition {
		t.Fatalf("expected failed precondition, got %v", err)
	}
}

func TestAssetService_DeleteApplicationAfterResourcesRemoved(t *testing.T) {
	audit := &capturingAssetAudit{}
	apps := &fakeAppRepo{apps: map[string]domain.Application{
		"payment-service": {ID: "app-1", Name: "payment-service"},
	}}
	svc := NewAssetService(apps, &fakeResRepo{}, nil, nil, nil, audit, nil)
	if err := svc.DeleteApplication(context.Background(), "app-1", Actor{UserID: "u1"}); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, ok := apps.apps["payment-service"]; ok {
		t.Fatal("application should be deleted")
	}
	if len(audit.rows) != 1 || audit.rows[0].Action != AuditDeleteApplication {
		t.Fatalf("unexpected audit: %+v", audit.rows)
	}
}

func TestAssetService_UpdateAndDeleteResource(t *testing.T) {
	audit := &capturingAssetAudit{}
	resources := &fakeResRepo{rows: []domain.Resource{
		{ID: "res-1", ApplicationID: "app-1", Name: "old", Pod: "p1"},
	}}
	svc := NewAssetService(&fakeAppRepo{apps: map[string]domain.Application{}}, resources, nil, nil, nil, audit, nil)
	out, err := svc.UpdateResource(context.Background(), "res-1", Actor{UserID: "u1"}, UpdateResourceInput{
		Name: "new-name", Pod: "p2", ResourceType: "pod",
	})
	if err != nil {
		t.Fatalf("update resource: %v", err)
	}
	if out.Name != "new-name" || out.Pod != "p2" {
		t.Fatalf("unexpected dto: %+v", out)
	}
	if err := svc.DeleteResource(context.Background(), "res-1", Actor{UserID: "u1"}); err != nil {
		t.Fatalf("delete resource: %v", err)
	}
	if len(resources.rows) != 0 {
		t.Fatal("resource should be deleted")
	}
	if len(audit.rows) != 2 {
		t.Fatalf("expected 2 audit rows, got %d", len(audit.rows))
	}
}

func TestAssetService_DeleteApplicationBlockedWhenHasMatchRules(t *testing.T) {
	apps := &fakeAppRepo{apps: map[string]domain.Application{
		"payment-service": {ID: "app-1", Name: "payment-service"},
	}}
	rules := &fakeRuleRepo{rules: []domain.MatchRule{
		{ID: "rule-1", ApplicationID: "app-1", LabelKey: "service", LabelValuePattern: "payment-*"},
	}}
	svc := NewAssetService(apps, &fakeResRepo{}, rules, nil, nil, NoopAuditRecorder{}, nil)
	err := svc.DeleteApplication(context.Background(), "app-1", Actor{UserID: "u1"})
	if err == nil || apperr.FromError(err).Code != apperr.CodeFailedPrecondition {
		t.Fatalf("expected failed precondition, got %v", err)
	}
}

func TestAssetService_DeleteResourceBlockedWhenHasMatchRules(t *testing.T) {
	resources := &fakeResRepo{rows: []domain.Resource{
		{ID: "res-1", ApplicationID: "app-1", Pod: "p1"},
	}}
	rules := &fakeRuleRepo{rules: []domain.MatchRule{
		{ID: "rule-1", ApplicationID: "app-1", ResourceID: "res-1", LabelKey: "service", LabelValuePattern: "payment-*"},
	}}
	svc := NewAssetService(&fakeAppRepo{apps: map[string]domain.Application{}}, resources, rules, nil, nil, NoopAuditRecorder{}, nil)
	err := svc.DeleteResource(context.Background(), "res-1", Actor{UserID: "u1"})
	if err == nil || apperr.FromError(err).Code != apperr.CodeFailedPrecondition {
		t.Fatalf("expected failed precondition, got %v", err)
	}
}

// 验收清单要求删除被关系阻塞的错误"为中文且含资源名与数量"（2026-12-17 补资源名）。
func TestAssetService_DeleteResourceBlockedMessageIncludesNameAndCount(t *testing.T) {
	resources := &fakeResRepo{rows: []domain.Resource{
		{ID: "res-1", ApplicationID: "app-1", Name: "gateway", ResourceType: "service"},
		{ID: "res-2", ApplicationID: "app-1", Name: "database", ResourceType: "rds"},
	}}
	relations := &fakeRelationRepo{rows: []domain.ResourceRelation{{
		ID: "rel-1", SourceResourceID: "res-1", TargetResourceID: "res-2",
		RelationType: domain.RelationDependsOn, Origin: domain.RelationOriginManual,
	}}}
	svc := NewAssetService(&fakeAppRepo{apps: map[string]domain.Application{}}, resources, nil, nil, nil, NoopAuditRecorder{}, relations)
	err := svc.DeleteResource(context.Background(), "res-1", Actor{UserID: "u1"})
	if err == nil || apperr.FromError(err).Code != apperr.CodeFailedPrecondition {
		t.Fatalf("expected failed precondition, got %v", err)
	}
	msg := apperr.FromError(err).Message
	if !strings.Contains(msg, "gateway") {
		t.Fatalf("blocked message must include resource name, got %q", msg)
	}
	if !strings.Contains(msg, "1") {
		t.Fatalf("blocked message must include relation count, got %q", msg)
	}
}

// fakeRefChecker 用于测试的跨上下文引用检查器。
type fakeRefChecker struct {
	alertCount     int64
	policyCount    int64
	alertErr       error
	policyErr      error
	detachErr      error
	detachAllCalls int
	scrubCalls     int
}

func (f *fakeRefChecker) CountAlertsByApplicationID(_ context.Context, _ string) (int64, error) {
	return f.alertCount, f.alertErr
}

func (f *fakeRefChecker) CountInspectionPoliciesByApplicationID(_ context.Context, _ string) (int64, error) {
	return f.policyCount, f.policyErr
}

func (f *fakeRefChecker) DetachClosedAlertReferences(_ context.Context, _ string) error {
	return f.detachErr
}

func (f *fakeRefChecker) DetachAllAlertReferences(_ context.Context, _ string) (int64, error) {
	f.detachAllCalls++
	return f.alertCount, nil
}

func (f *fakeRefChecker) ScrubInspectionPolicyScopes(_ context.Context, _ string) (int64, error) {
	f.scrubCalls++
	return f.policyCount, nil
}

// 未关闭告警不再阻塞删除（产品决策：写权限 + 删除确认即授权）；解除关联后应用正常删除。
func TestAssetService_DeleteApplicationDetachesAlertReferences(t *testing.T) {
	apps := &fakeAppRepo{apps: map[string]domain.Application{
		"payment-service": {ID: "app-1", Name: "payment-service"},
	}}
	refChecker := &fakeRefChecker{alertCount: 2}
	svc := NewAssetService(apps, &fakeResRepo{}, nil, refChecker, nil, NoopAuditRecorder{}, nil)
	err := svc.DeleteApplication(context.Background(), "app-1", Actor{UserID: "u1"})
	if err != nil {
		t.Fatalf("expected delete success, got %v", err)
	}
	if refChecker.detachAllCalls != 1 {
		t.Fatalf("expected detach all alerts to be called once, got %d", refChecker.detachAllCalls)
	}
	if _, ok := apps.apps["payment-service"]; ok {
		t.Fatal("application should be deleted even with alert references")
	}
}

// 巡检策略引用同样不再阻塞：应用从策略 scope 中移出后删除成功。
func TestAssetService_DeleteApplicationScrubsInspectionPolicyReferences(t *testing.T) {
	apps := &fakeAppRepo{apps: map[string]domain.Application{
		"payment-service": {ID: "app-1", Name: "payment-service"},
	}}
	refChecker := &fakeRefChecker{policyCount: 1}
	svc := NewAssetService(apps, &fakeResRepo{}, nil, refChecker, nil, NoopAuditRecorder{}, nil)
	err := svc.DeleteApplication(context.Background(), "app-1", Actor{UserID: "u1"})
	if err != nil {
		t.Fatalf("expected delete success, got %v", err)
	}
	if refChecker.scrubCalls != 1 {
		t.Fatalf("expected scope scrub to be called once, got %d", refChecker.scrubCalls)
	}
	if _, ok := apps.apps["payment-service"]; ok {
		t.Fatal("application should be deleted even with inspection policy references")
	}
}

func TestAssetService_DeleteApplicationSucceedsWithRefCheckerNil(t *testing.T) {
	audit := &capturingAssetAudit{}
	apps := &fakeAppRepo{apps: map[string]domain.Application{
		"payment-service": {ID: "app-1", Name: "payment-service"},
	}}
	// refChecker 为 nil 时应向后兼容，不检查跨上下文引用
	svc := NewAssetService(apps, &fakeResRepo{}, nil, nil, nil, audit, nil)
	if err := svc.DeleteApplication(context.Background(), "app-1", Actor{UserID: "u1"}); err != nil {
		t.Fatalf("delete should succeed with nil refChecker: %v", err)
	}
	if _, ok := apps.apps["payment-service"]; ok {
		t.Fatal("application should be deleted")
	}
	if len(audit.rows) != 1 || audit.rows[0].Action != AuditDeleteApplication {
		t.Fatalf("unexpected audit: %+v", audit.rows)
	}
}

func TestAssetService_DeleteApplicationSucceedsWhenNoCrossContextReferences(t *testing.T) {
	audit := &capturingAssetAudit{}
	apps := &fakeAppRepo{apps: map[string]domain.Application{
		"payment-service": {ID: "app-1", Name: "payment-service"},
	}}
	// refChecker 报告 0 条引用时，删除应成功
	refChecker := &fakeRefChecker{alertCount: 0, policyCount: 0}
	svc := NewAssetService(apps, &fakeResRepo{}, nil, refChecker, nil, audit, nil)
	if err := svc.DeleteApplication(context.Background(), "app-1", Actor{UserID: "u1"}); err != nil {
		t.Fatalf("delete should succeed with no references: %v", err)
	}
	if _, ok := apps.apps["payment-service"]; ok {
		t.Fatal("application should be deleted")
	}
	if len(audit.rows) != 1 || audit.rows[0].Action != AuditDeleteApplication {
		t.Fatalf("unexpected audit: %+v", audit.rows)
	}
}
