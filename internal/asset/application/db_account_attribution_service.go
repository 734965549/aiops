package application

import (
	"context"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/asset/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/734965549/aiops/pkg/logger"
)

// 数据库账号归属登记用例（证据完备性 P1-7，design §5.5）。
// 共现候选（candidate）由证据采集内存阶段上报，人工确认后生效（confirmed=T4）；
// 扫描绝不回写 confirmed/rejected 状态——人工决定优先于机器共现。

// DBAccountAttributionService 归属登记用例服务。
type DBAccountAttributionService struct {
	attributions domain.DBAccountAttributionRepository
	audit        AuditRecorder
	now          func() time.Time
}

func NewDBAccountAttributionService(attributions domain.DBAccountAttributionRepository, audit AuditRecorder) *DBAccountAttributionService {
	if audit == nil {
		audit = NoopAuditRecorder{}
	}
	return &DBAccountAttributionService{attributions: attributions, audit: audit, now: time.Now}
}

// RecordCooccurrence 记录“账号×工作负载”共现候选（采集内存阶段上报）。
// best-effort：采集链不因登记失败而降级；失败只记日志。
func (s *DBAccountAttributionService) RecordCooccurrence(ctx context.Context, observations []domain.ObservedDBAccountWorkload, observedAt time.Time) {
	if s == nil || s.attributions == nil || len(observations) == 0 {
		return
	}
	if observedAt.IsZero() {
		observedAt = s.now().UTC()
	}
	if _, err := s.attributions.RecordCooccurrence(ctx, observations, observedAt.UTC()); err != nil {
		logger.From(ctx).Warn("db account attribution cooccurrence record failed", logger.Error(err))
	}
}

// ListAttributions 分页查询归属登记。
func (s *DBAccountAttributionService) ListAttributions(ctx context.Context, filter domain.DBAccountAttributionFilter) ([]domain.DBAccountAttribution, int64, error) {
	if s == nil || s.attributions == nil {
		return nil, 0, nil
	}
	return s.attributions.List(ctx, filter)
}

// GetAttribution 按业务 ID 读取。
func (s *DBAccountAttributionService) GetAttribution(ctx context.Context, attributionID string) (*domain.DBAccountAttribution, error) {
	if s == nil || s.attributions == nil {
		return nil, nil
	}
	return s.attributions.GetByID(ctx, attributionID)
}

// ConfirmAttribution 人工确认候选归属（候选→T4 生效）；写审计。
func (s *DBAccountAttributionService) ConfirmAttribution(ctx context.Context, attributionID, operatorID, note string) error {
	return s.transition(ctx, attributionID, domain.DBAccountAttributionStatusConfirmed, operatorID, note, AuditConfirmDBAccountAttribution)
}

// RejectAttribution 人工拒绝候选归属；写审计。
func (s *DBAccountAttributionService) RejectAttribution(ctx context.Context, attributionID, operatorID, note string) error {
	return s.transition(ctx, attributionID, domain.DBAccountAttributionStatusRejected, operatorID, note, AuditRejectDBAccountAttribution)
}

func (s *DBAccountAttributionService) transition(ctx context.Context, attributionID, status, operatorID, note string, action AuditAction) error {
	if s == nil || s.attributions == nil {
		return apperr.New(apperr.CodeUnavailable, "db account attribution service is not configured")
	}
	if strings.TrimSpace(attributionID) == "" {
		return apperr.New(apperr.CodeInvalidArgument, "attribution_id is required")
	}
	updated, err := s.attributions.UpdateStatus(ctx, attributionID, status, operatorID, note, s.now().UTC())
	if err != nil {
		return wrapAssetError(err, "update db account attribution status failed")
	}
	if !updated {
		return apperr.New(apperr.CodeNotFound, "db account attribution not found")
	}
	_ = s.audit.Record(ctx, AuditRecord{
		ResourceType: "db_account_attribution", ResourceID: attributionID,
		Action: action, UserID: operatorID,
		Payload: map[string]any{"status": status, "note": strings.TrimSpace(note)},
	})
	return nil
}

// RegisterManualAttribution 人工登记归属（design §5.5：DBA/运维登记核实为 T4）。
// 人工登记直接生效（confirmed）——登记人即核实人；写审计。
func (s *DBAccountAttributionService) RegisterManualAttribution(ctx context.Context, input domain.DBAccountAttribution, operatorID string) error {
	if s == nil || s.attributions == nil {
		return apperr.New(apperr.CodeUnavailable, "db account attribution service is not configured")
	}
	if strings.TrimSpace(input.InstanceID) == "" || strings.TrimSpace(input.AccountName) == "" || strings.TrimSpace(input.IntegrationAccountID) == "" {
		return apperr.New(apperr.CodeInvalidArgument, "instance_id, account_name and integration_account_id are required")
	}
	now := s.now().UTC()
	input.Status = domain.DBAccountAttributionStatusConfirmed
	input.ConfirmedBy = strings.TrimSpace(operatorID)
	input.ConfirmedAt = &now
	input.AttributionID = ""
	if err := s.attributions.UpsertManual(ctx, input, now); err != nil {
		return wrapAssetError(err, "register db account attribution failed")
	}
	_ = s.audit.Record(ctx, AuditRecord{
		ResourceType: "db_account_attribution", ResourceID: strings.TrimSpace(input.InstanceID),
		Action: AuditRegisterDBAccountAttribution, UserID: operatorID,
		Payload: map[string]any{
			"instance_id": input.InstanceID, "account_name": input.AccountName,
			"workload": input.Namespace + "/" + input.WorkloadName, "is_shared": input.IsShared,
		},
	})
	return nil
}
