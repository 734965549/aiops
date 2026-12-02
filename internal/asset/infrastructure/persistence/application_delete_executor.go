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
		alertCount, err := countOpenAlertsByApplicationID(tx, applicationID)
		if err != nil {
			return err
		}
		if alertCount > 0 {
			return domain.ErrHasAlertReferences
		}
		policyCount, err := countActivePoliciesByApplicationID(tx, applicationID)
		if err != nil {
			return err
		}
		if policyCount > 0 {
			return domain.ErrHasInspectionPolicyReferences
		}
		if err := detachClosedAlertReferencesTx(tx, applicationID); err != nil {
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

func countOpenAlertsByApplicationID(tx *gorm.DB, applicationID string) (int64, error) {
	var n int64
	err := tx.Table("alert_alert").
		Where("application_id = ? AND status <> ?", applicationID, "closed").
		Count(&n).Error
	return n, err
}

func countActivePoliciesByApplicationID(tx *gorm.DB, applicationID string) (int64, error) {
	var n int64
	err := tx.Table("inspection_policy").
		Where("deleted = FALSE AND scope->'application_ids' @> jsonb_build_array(?::text)", applicationID).
		Count(&n).Error
	return n, err
}

func detachClosedAlertReferencesTx(tx *gorm.DB, applicationID string) error {
	now := time.Now().UTC()
	return tx.Exec(`
		UPDATE alert_alert
		SET application_id = '', application_name = '', updated_at = ?
		WHERE application_id = ? AND status = ?
	`, now, applicationID, "closed").Error
}

// CascadeDeleteApplicationAtomic 在单事务内级联删除应用：
// 开放告警/巡检策略硬阻塞；资源关系、匹配规则、资源随应用一并删除，closed 告警解除关联。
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
		alertCount, err := countOpenAlertsByApplicationID(tx, applicationID)
		if err != nil {
			return err
		}
		if alertCount > 0 {
			return domain.ErrHasAlertReferences
		}
		policyCount, err := countActivePoliciesByApplicationID(tx, applicationID)
		if err != nil {
			return err
		}
		if policyCount > 0 {
			return domain.ErrHasInspectionPolicyReferences
		}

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

		if err := detachClosedAlertReferencesTx(tx, applicationID); err != nil {
			return err
		}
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
