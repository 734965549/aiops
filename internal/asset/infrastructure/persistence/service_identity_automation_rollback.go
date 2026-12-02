package persistence

import (
	"context"
	"errors"
	"time"

	"github.com/734965549/aiops/internal/asset/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// ServiceIdentityAutomationRollbackExecutor 在单事务内撤销自动登记产物。
// 只要用户后续增加了资源、手工关系或其他依赖，就拒绝自动回滚并转人工，避免误删人工事实。
type ServiceIdentityAutomationRollbackExecutor struct{ db *gorm.DB }

func NewServiceIdentityAutomationRollbackExecutor(db *gorm.DB) *ServiceIdentityAutomationRollbackExecutor {
	return &ServiceIdentityAutomationRollbackExecutor{db: db}
}

func (e *ServiceIdentityAutomationRollbackExecutor) RollbackAtomic(ctx context.Context, batchID, userID string, at time.Time) (*domain.ServiceIdentityAutomationBatch, error) {
	if e == nil || e.db == nil {
		return nil, errors.New("service identity automation rollback executor is not configured")
	}
	var out domain.ServiceIdentityAutomationBatch
	err := e.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var row serviceIdentityAutomationModel
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("batch_id = ?", batchID).First(&row).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return domain.ErrNotFound
			}
			return err
		}
		batch := serviceIdentityAutomationDomain(&row)
		if batch.Status == domain.ServiceIdentityAutomationRolledBack {
			out = batch
			return nil
		}
		if batch.Status != domain.ServiceIdentityAutomationAutoRegistered || batch.ApplicationID == "" || batch.ResourceID == "" {
			return apperr.New(apperr.CodeFailedPrecondition, "only auto_registered batch can be rolled back")
		}

		// 自动回滚只允许撤销“仍保持自动产物原貌”的对象。用户已改名、追加别名、
		// 移除 auto_created 标记、手工再登记或复用该应用/资源时，一律转人工清理。
		var identityRow serviceIdentityCandidateModel
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("identity_id = ?", batch.IdentityID).First(&identityRow).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return domain.ErrNotFound
			}
			return err
		}
		if identityRow.Status != domain.ServiceIdentityStatusRegistered ||
			dependencyStringValue(identityRow.RegisteredApplicationID) != batch.ApplicationID ||
			dependencyStringValue(identityRow.RegisteredResourceID) != batch.ResourceID {
			return apperr.New(apperr.CodeFailedPrecondition, "identity registration artifacts changed; rollback requires human cleanup")
		}
		var appRow applicationModel
		if err := tx.Where("application_id = ?", batch.ApplicationID).First(&appRow).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return apperr.New(apperr.CodeFailedPrecondition, "auto-created application is missing")
			}
			return err
		}
		aliases := unmarshalObservabilityServiceNames(appRow.ObservabilityServiceNames)
		if appRow.Name != batch.IdentityName || len(aliases) != 1 || aliases[0] != batch.IdentityName {
			return apperr.New(apperr.CodeFailedPrecondition, "auto-created application changed; rollback requires human cleanup")
		}

		// 先撤销本批次确曾新建的自动依赖边；只有批次外仍存在的人工/云同步边才阻止回滚。
		for _, relationID := range automationPayloadStringSlice(batch.DecisionPayload, "auto_created_relation_ids") {
			var rel resourceRelationModel
			err := tx.Where("relation_id = ?", relationID).First(&rel).Error
			if errors.Is(err, gorm.ErrRecordNotFound) {
				continue
			}
			if err != nil {
				return err
			}
			if rel.SourceResourceID != batch.ResourceID || rel.RelationType != domain.RelationDependsOn {
				return apperr.New(apperr.CodeFailedPrecondition, "auto-created relation changed; rollback requires human cleanup")
			}
			if err := tx.Where("relation_id = ?", relationID).Delete(&resourceRelationModel{}).Error; err != nil {
				return err
			}
		}
		var manualRelations int64
		if err := tx.Model(&resourceRelationModel{}).Where("source_resource_id = ? OR target_resource_id = ?", batch.ResourceID, batch.ResourceID).Count(&manualRelations).Error; err != nil {
			return err
		}
		if manualRelations > 0 {
			return apperr.New(apperr.CodeFailedPrecondition, "resource has manual or confirmed relations; rollback requires human cleanup")
		}
		var resources []resourceModel
		if err := tx.Where("application_id = ?", batch.ApplicationID).Find(&resources).Error; err != nil {
			return err
		}
		if len(resources) != 1 || resources[0].ResourceID != batch.ResourceID {
			return apperr.New(apperr.CodeFailedPrecondition, "application has additional resources; rollback requires human cleanup")
		}
		resourceLabels := unmarshalResourceLabels(resources[0].Labels)
		if resources[0].Name != batch.IdentityName || resourceLabels["auto_created"] != "true" || resourceLabels["automation"] != "service_identity_ai" {
			return apperr.New(apperr.CodeFailedPrecondition, "auto-created resource changed; rollback requires human cleanup")
		}
		if err := tx.Where("source_resource_id = ?", batch.ResourceID).Delete(&dependencyCandidateModel{}).Error; err != nil {
			return err
		}
		if err := tx.Where("resource_id = ?", batch.ResourceID).Delete(&resourceModel{}).Error; err != nil {
			return err
		}
		if err := tx.Where("application_id = ?", batch.ApplicationID).Delete(&applicationModel{}).Error; err != nil {
			return err
		}
		now := time.Now().UTC()
		res := tx.Model(&serviceIdentityCandidateModel{}).Where("identity_id = ?", batch.IdentityID).Updates(map[string]any{
			"status": domain.ServiceIdentityStatusProposed, "registered_application_id": nil, "registered_resource_id": nil,
			"registered_by": nil, "registered_at": nil, "updated_at": now,
		})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return domain.ErrNotFound
		}

		batch.Status = domain.ServiceIdentityAutomationRolledBack
		batch.RolledBackBy = userID
		batch.RolledBackAt = &at
		update := tx.Model(&serviceIdentityAutomationModel{}).Where("batch_id = ?", batch.ID).Updates(map[string]any{
			"status": batch.Status, "rolled_back_by": nullableDependencyString(userID), "rolled_back_at": at, "updated_at": now,
		})
		if update.Error != nil {
			return update.Error
		}
		if update.RowsAffected == 0 {
			return domain.ErrNotFound
		}
		out = batch
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
}

func automationPayloadStringSlice(payload map[string]any, key string) []string {
	raw, ok := payload[key]
	if !ok {
		return nil
	}
	switch values := raw.(type) {
	case []string:
		return append([]string(nil), values...)
	case []any:
		out := make([]string, 0, len(values))
		for _, value := range values {
			if text, ok := value.(string); ok && text != "" {
				out = append(out, text)
			}
		}
		return out
	default:
		return nil
	}
}
