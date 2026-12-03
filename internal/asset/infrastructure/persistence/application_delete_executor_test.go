package persistence

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/asset/domain"
	"github.com/google/uuid"
)

func TestApplicationDeleteExecutor_DeleteApplicationAtomic_NotFound(t *testing.T) {
	db := openAssetTestPostgres(t)
	exec := NewApplicationDeleteExecutor(db)
	err := exec.DeleteApplicationAtomic(context.Background(), uuid.NewString())
	if !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("expected not found, got %v", err)
	}
}

func TestApplicationDeleteExecutor_DeleteApplicationAtomic_DetachesClosedAlerts(t *testing.T) {
	db := openAssetTestPostgres(t)
	ctx := context.Background()
	appID := "app-del-" + uuid.NewString()
	alertID := "alert-del-" + uuid.NewString()

	appRepo := NewApplicationRepository(db)
	if err := appRepo.Create(ctx, &domain.Application{ID: appID, Name: "delete-test"}); err != nil {
		t.Fatalf("create app: %v", err)
	}
	t.Cleanup(func() {
		_ = db.Exec("DELETE FROM asset_application WHERE application_id = ?", appID).Error
	})

	createTestAlert(t, db, alertID, appID, "closed")
	t.Cleanup(func() { deleteTestAlerts(t, db, alertID) })

	exec := NewApplicationDeleteExecutor(db)
	if err := exec.DeleteApplicationAtomic(ctx, appID); err != nil {
		t.Fatalf("delete application: %v", err)
	}

	var appCount int64
	if err := db.Table("asset_application").Where("application_id = ?", appID).Count(&appCount).Error; err != nil {
		t.Fatalf("count app: %v", err)
	}
	if appCount != 0 {
		t.Fatal("application should be deleted")
	}

	var alertAppID string
	if err := db.Raw("SELECT application_id FROM alert_alert WHERE alert_id = ?", alertID).Scan(&alertAppID).Error; err != nil {
		t.Fatalf("load alert: %v", err)
	}
	if alertAppID != "" {
		t.Fatalf("closed alert should be detached, got application_id=%q", alertAppID)
	}
}

// 未关闭告警不再阻塞删除：删除后告警行保留但解除应用关联（migration 0073 后的产品决策：
// 持有写权限并确认删除即授权承担后果，优于迫使用户逐条手工清理）。
func TestApplicationDeleteExecutor_DeleteApplicationAtomic_DetachesOpenAlerts(t *testing.T) {
	db := openAssetTestPostgres(t)
	ctx := context.Background()
	appID := "app-block-" + uuid.NewString()
	alertID := "alert-block-" + uuid.NewString()

	appRepo := NewApplicationRepository(db)
	if err := appRepo.Create(ctx, &domain.Application{ID: appID, Name: "block-test"}); err != nil {
		t.Fatalf("create app: %v", err)
	}
	t.Cleanup(func() {
		_ = db.Exec("DELETE FROM asset_application WHERE application_id = ?", appID).Error
	})

	createTestAlert(t, db, alertID, appID, "open")
	t.Cleanup(func() { deleteTestAlerts(t, db, alertID) })

	exec := NewApplicationDeleteExecutor(db)
	if err := exec.DeleteApplicationAtomic(ctx, appID); err != nil {
		t.Fatalf("delete application: %v", err)
	}

	var appCount int64
	if err := db.Table("asset_application").Where("application_id = ?", appID).Count(&appCount).Error; err != nil {
		t.Fatalf("count app: %v", err)
	}
	if appCount != 0 {
		t.Fatal("application should be deleted even with open alerts")
	}

	var alertAppID string
	if err := db.Raw("SELECT application_id FROM alert_alert WHERE alert_id = ?", alertID).Scan(&alertAppID).Error; err != nil {
		t.Fatalf("load alert: %v", err)
	}
	if alertAppID != "" {
		t.Fatalf("open alert should be detached, got application_id=%q", alertAppID)
	}
}

// 级联删除：开放告警/巡检策略不再硬阻塞，改为解除关联与移出 scope；
// 资源、关系、匹配规则随应用一并删除，stats 完整反映各类清理数量。
func TestApplicationDeleteExecutor_CascadeDeleteApplicationAtomic_DetachesInsteadOfBlocking(t *testing.T) {
	db := openAssetTestPostgres(t)
	ctx := context.Background()
	appID := "app-cascade-" + uuid.NewString()
	resID := "res-cascade-" + uuid.NewString()
	peerAppID := "app-cascade-peer-" + uuid.NewString()
	peerResID := "res-cascade-peer-" + uuid.NewString()
	alertID := "alert-cascade-" + uuid.NewString()
	policyID := "policy-cascade-" + uuid.NewString()
	ruleID := "rule-cascade-" + uuid.NewString()

	appRepo := NewApplicationRepository(db)
	if err := appRepo.Create(ctx, &domain.Application{ID: appID, Name: "cascade-test"}); err != nil {
		t.Fatalf("create app: %v", err)
	}
	if err := appRepo.Create(ctx, &domain.Application{ID: peerAppID, Name: "cascade-peer"}); err != nil {
		t.Fatalf("create peer app: %v", err)
	}
	t.Cleanup(func() { deleteTestApplications(t, db, appID, peerAppID) })

	resRepo := NewResourceRepository(db)
	if err := resRepo.Create(ctx, &domain.Resource{ID: resID, ApplicationID: appID, Name: "cascade-res"}); err != nil {
		t.Fatalf("create resource: %v", err)
	}
	if err := resRepo.Create(ctx, &domain.Resource{ID: peerResID, ApplicationID: peerAppID, Name: "cascade-peer-res"}); err != nil {
		t.Fatalf("create peer resource: %v", err)
	}
	now := time.Now().UTC()
	if err := db.Exec(`
		INSERT INTO asset_resource_relation
			(relation_id, source_resource_id, target_resource_id, relation_type, origin, created_at, updated_at)
		VALUES (?, ?, ?, 'depends_on', 'manual', ?, ?)
	`, "rel-cascade-"+uuid.NewString(), resID, peerResID, now, now).Error; err != nil {
		t.Fatalf("create relation: %v", err)
	}
	if err := db.Exec(`
		INSERT INTO asset_match_rule
			(rule_id, name, enabled, priority, target_type, source_type, label_key, label_value_pattern, application_id, created_at, updated_at)
		VALUES (?, 'cascade-rule', TRUE, 1, 'resource', 'otel', 'service.name', 'x', ?, ?, ?)
	`, ruleID, appID, now, now).Error; err != nil {
		t.Fatalf("create match rule: %v", err)
	}
	t.Cleanup(func() {
		_ = db.Exec("DELETE FROM asset_match_rule WHERE rule_id = ?", ruleID).Error
		_ = db.Exec("DELETE FROM asset_resource_relation WHERE source_resource_id = ? OR target_resource_id = ?", resID, resID).Error
	})

	createTestAlert(t, db, alertID, appID, "open")
	t.Cleanup(func() { deleteTestAlerts(t, db, alertID) })
	createTestInspectionPolicy(t, db, policyID, []string{appID}, false)
	t.Cleanup(func() { deleteTestInspectionPolicies(t, db, policyID) })

	exec := NewApplicationDeleteExecutor(db)
	stats, err := exec.CascadeDeleteApplicationAtomic(ctx, appID)
	if err != nil {
		t.Fatalf("cascade delete: %v", err)
	}
	if stats.ResourcesDeleted != 1 {
		t.Fatalf("expected 1 resource deleted, got %d", stats.ResourcesDeleted)
	}
	if stats.RelationsDeleted != 1 {
		t.Fatalf("expected 1 relation deleted, got %d", stats.RelationsDeleted)
	}
	if stats.MatchRulesDeleted != 1 {
		t.Fatalf("expected 1 match rule deleted, got %d", stats.MatchRulesDeleted)
	}
	if stats.AlertsDetached != 1 {
		t.Fatalf("expected 1 alert detached, got %d", stats.AlertsDetached)
	}
	if stats.PoliciesUpdated != 1 {
		t.Fatalf("expected 1 policy updated, got %d", stats.PoliciesUpdated)
	}

	var alertAppID string
	if err := db.Raw("SELECT application_id FROM alert_alert WHERE alert_id = ?", alertID).Scan(&alertAppID).Error; err != nil {
		t.Fatalf("load alert: %v", err)
	}
	if alertAppID != "" {
		t.Fatalf("alert should be detached, got %q", alertAppID)
	}

	var scope string
	if err := db.Raw("SELECT scope::text FROM inspection_policy WHERE policy_id = ?", policyID).Scan(&scope).Error; err != nil {
		t.Fatalf("load policy scope: %v", err)
	}
	if strings.Contains(scope, appID) {
		t.Fatalf("policy scope should not contain application, got %s", scope)
	}

	// 对端应用的资源与关系清理不越界：peer 资源必须保留。
	var peerCount int64
	if err := db.Table("asset_resource").Where("resource_id = ?", peerResID).Count(&peerCount).Error; err != nil {
		t.Fatalf("count peer resource: %v", err)
	}
	if peerCount != 1 {
		t.Fatal("peer resource of another application must survive the cascade")
	}
}
