package application

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/asset/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

type fakeWeaveSettingRepo struct {
	row       *domain.WeaveRuntimeSetting
	getErr    error
	upsertErr error
}

func (r *fakeWeaveSettingRepo) Get(context.Context) (*domain.WeaveRuntimeSetting, error) {
	if r.getErr != nil {
		return nil, r.getErr
	}
	if r.row == nil {
		return nil, domain.ErrNotFound
	}
	cp := *r.row
	return &cp, nil
}

func (r *fakeWeaveSettingRepo) Upsert(_ context.Context, setting *domain.WeaveRuntimeSetting) error {
	if r.upsertErr != nil {
		return r.upsertErr
	}
	now := time.Now().UTC()
	cp := *setting
	cp.CreatedAt = now
	cp.UpdatedAt = now
	r.row = &cp
	return nil
}

func boolPtr(value bool) *bool { return &value }

func TestWeaveSettingsGetDefaultsToDeploymentConfig(t *testing.T) {
	repo := &fakeWeaveSettingRepo{}
	svc := NewTopologyWeaveSettingsService(repo, &captureAuditRecorder{}, TopologyWeaveSettingsConfig{
		WeaveEnabled: true, LifecycleEnabled: true,
	})
	view, err := svc.Get(context.Background())
	if err != nil {
		t.Fatalf("get settings: %v", err)
	}
	if !view.WeaveEnabled || !view.LifecycleEnabled {
		t.Fatalf("defaults should follow config true/true: %+v", view)
	}
	if !view.ConfigWeaveEnabled || !view.ConfigLifecycleEnabled {
		t.Fatalf("config layer flags should be exposed: %+v", view)
	}
	if view.WeaveIntervalSeconds != defaultWeaveIntervalSeconds || view.LifecycleIntervalSeconds != defaultWeaveLifecycleIntervalSeconds {
		t.Fatalf("interval defaults = %d/%d", view.WeaveIntervalSeconds, view.LifecycleIntervalSeconds)
	}
	if view.UpdatedAt != nil || view.UpdatedBy != "" {
		t.Fatalf("no persisted row should leave update metadata empty: %+v", view)
	}
}

func TestWeaveSettingsGetAppliesPersistedOverrideWithinConfigCap(t *testing.T) {
	repo := &fakeWeaveSettingRepo{row: &domain.WeaveRuntimeSetting{
		SettingID: domain.DefaultWeaveSettingID, WeaveEnabled: false, LifecycleEnabled: true,
		UpdatedBy: "user-1", UpdatedAt: time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC),
	}}
	svc := NewTopologyWeaveSettingsService(repo, nil, TopologyWeaveSettingsConfig{WeaveEnabled: true, LifecycleEnabled: false})
	view, err := svc.Get(context.Background())
	if err != nil {
		t.Fatalf("get settings: %v", err)
	}
	if view.WeaveEnabled {
		t.Fatal("persisted false should disable weave")
	}
	if view.LifecycleEnabled {
		t.Fatal("deployment config false is upper bound even if persisted row is true")
	}
	if view.UpdatedBy != "user-1" || view.UpdatedAt == nil {
		t.Fatalf("update metadata missing: %+v", view)
	}
}

func TestWeaveSettingsUpdatePersistsAndAudits(t *testing.T) {
	repo := &fakeWeaveSettingRepo{}
	audit := &captureAuditRecorder{}
	svc := NewTopologyWeaveSettingsService(repo, audit, TopologyWeaveSettingsConfig{WeaveEnabled: true, LifecycleEnabled: true})

	view, err := svc.Update(context.Background(), Actor{UserID: "user-1"}, TopologyWeaveSettingsInput{WeaveEnabled: boolPtr(false)})
	if err != nil {
		t.Fatalf("update settings: %v", err)
	}
	if view.WeaveEnabled || !view.LifecycleEnabled {
		t.Fatalf("partial update should only toggle weave: %+v", view)
	}
	if repo.row == nil || repo.row.WeaveEnabled || !repo.row.LifecycleEnabled || repo.row.UpdatedBy != "user-1" {
		t.Fatalf("persisted row mismatch: %+v", repo.row)
	}
	if len(audit.records) != 1 || audit.records[0].Action != AuditUpdateWeaveSettings {
		t.Fatalf("audit records = %+v", audit.records)
	}
	if audit.records[0].ResourceType != "topology_weave_settings" || audit.records[0].UserID != "user-1" {
		t.Fatalf("audit identity mismatch: %+v", audit.records[0])
	}
	if audit.records[0].Payload["weave_enabled"] != false || audit.records[0].Payload["lifecycle_enabled"] != true {
		t.Fatalf("audit payload mismatch: %+v", audit.records[0].Payload)
	}

	// 重新开启：保持 lifecycle 的既有值并更新持久化行。
	view, err = svc.Update(context.Background(), Actor{UserID: "user-2"}, TopologyWeaveSettingsInput{WeaveEnabled: boolPtr(true)})
	if err != nil {
		t.Fatalf("re-enable weave: %v", err)
	}
	if !view.WeaveEnabled || !view.LifecycleEnabled || repo.row.UpdatedBy != "user-2" {
		t.Fatalf("re-enable mismatch: view=%+v row=%+v", view, repo.row)
	}
}

func TestWeaveSettingsUpdateRejectsEnablingWhenDeploymentDisabled(t *testing.T) {
	repo := &fakeWeaveSettingRepo{}
	svc := NewTopologyWeaveSettingsService(repo, nil, TopologyWeaveSettingsConfig{WeaveEnabled: false, LifecycleEnabled: true})
	_, err := svc.Update(context.Background(), Actor{UserID: "user-1"}, TopologyWeaveSettingsInput{WeaveEnabled: boolPtr(true)})
	if err == nil || apperr.FromError(err).Code != apperr.CodeFailedPrecondition {
		t.Fatalf("expected FAILED_PRECONDITION, got %v", err)
	}
	if repo.row != nil {
		t.Fatalf("rejected update must not persist: %+v", repo.row)
	}
}

func TestWeaveSettingsUpdateRejectsEmptyInput(t *testing.T) {
	svc := NewTopologyWeaveSettingsService(&fakeWeaveSettingRepo{}, nil, TopologyWeaveSettingsConfig{WeaveEnabled: true, LifecycleEnabled: true})
	_, err := svc.Update(context.Background(), Actor{UserID: "user-1"}, TopologyWeaveSettingsInput{})
	if err == nil || apperr.FromError(err).Code != apperr.CodeInvalidArgument {
		t.Fatalf("expected INVALID_ARGUMENT, got %v", err)
	}
}

func TestWeaveSettingsGateFailClosedOnRepoError(t *testing.T) {
	repo := &fakeWeaveSettingRepo{getErr: errors.New("db down")}
	svc := NewTopologyWeaveSettingsService(repo, nil, TopologyWeaveSettingsConfig{WeaveEnabled: true, LifecycleEnabled: true})
	if svc.WeaveEnabled(context.Background()) {
		t.Fatal("repo failure must fail-closed for weave worker")
	}
	if svc.LifecycleEnabled(context.Background()) {
		t.Fatal("repo failure must fail-closed for lifecycle worker")
	}
}

func TestWeaveSettingsGateReadsEffectiveValues(t *testing.T) {
	repo := &fakeWeaveSettingRepo{row: &domain.WeaveRuntimeSetting{
		SettingID: domain.DefaultWeaveSettingID, WeaveEnabled: false, LifecycleEnabled: true,
	}}
	svc := NewTopologyWeaveSettingsService(repo, nil, TopologyWeaveSettingsConfig{WeaveEnabled: true, LifecycleEnabled: true})
	if svc.WeaveEnabled(context.Background()) {
		t.Fatal("persisted false should gate off weave worker")
	}
	if !svc.LifecycleEnabled(context.Background()) {
		t.Fatal("persisted true should keep lifecycle worker enabled")
	}
}
