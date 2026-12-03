package persistence

import (
	"context"
	"errors"
	"strings"
	"time"

	assetapp "github.com/734965549/aiops/internal/asset/application"
	"github.com/734965549/aiops/internal/asset/domain"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// ApplicationDeleteExecutor 在单事务内完成应用删除的前置校验与写入。
type ApplicationDeleteExecutor struct {
	db *gorm.DB
}

// NewApplicationDeleteExecutor 创建应用删除执行器。
func NewApplicationDeleteExecutor(db *gorm.DB) *ApplicationDeleteExecutor {
	return &ApplicationDeleteExecutor{db: db}
}

// DeleteApplicationAtomic 锁定应用行后重新计数引用，解除 closed 告警关联并删除应用。
func (e *ApplicationDeleteExecutor) DeleteApplicationAtomic(ctx context.Context, applicationID string) error {
	if e == nil || e.db == nil {
		return errors.New("application delete executor is not configured")
	}
	applicationID = strings.TrimSpace(applicationID)
	if applicationID == "" {
		return domain.ErrNotFound
	}
	return e.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockApplicationForDelete(tx, applicationID); err != nil {
			return err
		}
		resourceCount, err := countResourcesByApplicationID(tx, applicationID)
		if err != nil {
			return err
		}
		if resourceCount > 0 {
			return domain.ErrHasResources
		}
		ruleCount, err := countMatchRulesByApplicationID(tx, applicationID)
		if err != nil {
			return err
		}
		if ruleCount > 0 {
			return domain.ErrHasMatchRules
		}
		// 告警与巡检策略不再硬阻塞删除：告警解除应用关联（告警本身是运维事实，行保留），
		// 巡检策略把该应用移出 scope；删除结果对操作者可预期，优于迫使用户逐条手工清理。
		if _, err := detachAllAlertReferencesTx(tx, applicationID); err != nil {
			return err
		}
		if _, err := scrubInspectionPolicyScopesTx(tx, applicationID); err != nil {
			return err
		}
		res := tx.Where("application_id = ?", applicationID).Delete(&applicationModel{})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return domain.ErrNotFound
		}
		return nil
	})
}

func lockApplicationForDelete(tx *gorm.DB, applicationID string) error {
	var row applicationModel
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("application_id = ?", applicationID).
		First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return domain.ErrNotFound
	}
	return err
}

func countResourcesByApplicationID(tx *gorm.DB, applicationID string) (int64, error) {
	var n int64
	err := tx.Model(&resourceModel{}).Where("application_id = ?", applicationID).Count(&n).Error
	return n, err
}

func countMatchRulesByApplicationID(tx *gorm.DB, applicationID string) (int64, error) {
	var n int64
	err := tx.Model(&matchRuleModel{}).Where("application_id = ?", applicationID).Count(&n).Error
	return n, err
}

// detachAllAlertReferencesTx 解除应用的全部告警关联（含未关闭告警），返回行数。
// 告警行本身保留——告警是已发生的运维事实，只是不再指向被删除的应用。
func detachAllAlertReferencesTx(tx *gorm.DB, applicationID string) (int64, error) {
	now := time.Now().UTC()
	res := tx.Exec(`
		UPDATE alert_alert
		SET application_id = '', application_name = '', updated_at = ?
		WHERE application_id = ?
	`, now, applicationID)
	return res.RowsAffected, res.Error
}

// scrubInspectionPolicyScopesTx 把应用从全部巡检策略 scope.application_ids 中移除，返回行数。
// jsonb 的 `- text` 运算符按值删除数组元素；scope 变空的策略自然不再选中任何应用，
// 策略本身保留，可由用户在巡检页面调整或删除。
func scrubInspectionPolicyScopesTx(tx *gorm.DB, applicationID string) (int64, error) {
	now := time.Now().UTC()
	res := tx.Exec(`
		UPDATE inspection_policy
		SET scope = jsonb_set(scope, '{application_ids}', COALESCE(scope->'application_ids', '[]'::jsonb) - ?::text),
		    updated_at = ?
		WHERE deleted = FALSE AND scope->'application_ids' @> jsonb_build_array(?::text)
	`, applicationID, now, applicationID)
	return res.RowsAffected, res.Error
}

// CascadeDeleteApplicationAtomic 在单事务内级联删除应用：
// 资源关系、匹配规则、资源随应用一并删除；全部告警解除应用关联，
// 巡检策略把该应用移出 scope。无硬阻塞项，confirm_text=DELETE 是唯一的确认门槛。
func (e *ApplicationDeleteExecutor) CascadeDeleteApplicationAtomic(ctx context.Context, applicationID string) (*assetapp.CascadeDeleteApplicationStats, error) {
	if e == nil || e.db == nil {
		return nil, errors.New("application delete executor is not configured")
	}
	applicationID = strings.TrimSpace(applicationID)
	if applicationID == "" {
		return nil, domain.ErrNotFound
	}
	stats := &assetapp.CascadeDeleteApplicationStats{}
	err := e.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockApplicationForDelete(tx, applicationID); err != nil {
			return err
		}
		// 告警/巡检策略不再硬阻塞级联：解除全部告警关联、把应用移出巡检策略 scope，
		// 数量计入 stats 供响应与审计展示。持有 app:assets:write 且输入 DELETE 确认
		// 即视为已授权承担该后果。
		alertsDetached, err := detachAllAlertReferencesTx(tx, applicationID)
		if err != nil {
			return err
		}
		stats.AlertsDetached = alertsDetached
		policiesUpdated, err := scrubInspectionPolicyScopesTx(tx, applicationID)
		if err != nil {
			return err
		}
		stats.PoliciesUpdated = policiesUpdated

		resourceIDs := make([]string, 0)
		var resourceRows []resourceModel
		if err := tx.Where("application_id = ?", applicationID).Find(&resourceRows).Error; err != nil {
			return err
		}
		for _, row := range resourceRows {
			resourceIDs = append(resourceIDs, row.ResourceID)
		}
		if len(resourceIDs) > 0 {
			res := tx.Where("source_resource_id IN ? OR target_resource_id IN ?", resourceIDs, resourceIDs).Delete(&resourceRelationModel{})
			if res.Error != nil {
				return res.Error
			}
			stats.RelationsDeleted = res.RowsAffected

			res = tx.Where("resource_id IN ?", resourceIDs).Delete(&matchRuleModel{})
			if res.Error != nil {
				return res.Error
			}
			stats.MatchRulesDeleted += res.RowsAffected

			res = tx.Where("application_id = ?", applicationID).Delete(&resourceModel{})
			if res.Error != nil {
				return res.Error
			}
			stats.ResourcesDeleted = res.RowsAffected
		}

		res := tx.Where("application_id = ?", applicationID).Delete(&matchRuleModel{})
		if res.Error != nil {
			return res.Error
		}
		stats.MatchRulesDeleted += res.RowsAffected

		res = tx.Where("application_id = ?", applicationID).Delete(&applicationModel{})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return domain.ErrNotFound
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return stats, nil
}

var _ assetapp.CascadeDeleteApplicationExecutor = (*ApplicationDeleteExecutor)(nil)
