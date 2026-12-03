package application

import (
	"context"
	"strings"

	apperr "github.com/734965549/aiops/pkg/errors"
)

// ServiceIdentityAutomationBulkRollbackItem 是批量回滚的单批结果。
type ServiceIdentityAutomationBulkRollbackItem struct {
	BatchID string `json:"batch_id"`
	OK      bool   `json:"ok"`
	Status  string `json:"status,omitempty"`
	Message string `json:"message,omitempty"`
}

// ServiceIdentityAutomationBulkRollbackResult 汇总批量回滚结果；逐批独立成败，互不影响。
type ServiceIdentityAutomationBulkRollbackResult struct {
	Items        []ServiceIdentityAutomationBulkRollbackItem `json:"items"`
	SuccessCount int                                         `json:"success_count"`
	FailedCount  int                                         `json:"failed_count"`
}

// RollbackBatches 批量回滚自动登记批次（adr-cmdb-trust-provenance 拓扑页批量回滚）。
// 每批独立走单事务原子回滚：单批失败（如产物已被人工改动）不影响其他批次；
// 每批的审计由 RollbackBatch 内记录。输入去重去空，最多 50 批防止误操作放大。
func (s *ServiceIdentityAutomationService) RollbackBatches(ctx context.Context, batchIDs []string, actor Actor) (*ServiceIdentityAutomationBulkRollbackResult, error) {
	if s == nil || s.rollback == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "service identity automation rollback is not enabled")
	}
	seen := map[string]bool{}
	clean := make([]string, 0, len(batchIDs))
	for _, id := range batchIDs {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] || len(clean) >= 50 {
			continue
		}
		seen[id] = true
		clean = append(clean, id)
	}
	out := &ServiceIdentityAutomationBulkRollbackResult{}
	for _, id := range clean {
		batch, err := s.RollbackBatch(ctx, id, actor)
		item := ServiceIdentityAutomationBulkRollbackItem{BatchID: id}
		if err != nil {
			item.Message = rollbackFailureMessage(err)
			out.FailedCount++
		} else if batch != nil {
			item.OK = true
			item.Status = batch.Status
			out.SuccessCount++
		}
		out.Items = append(out.Items, item)
	}
	return out, nil
}

// rollbackFailureMessage 提取脱敏失败原因：预条件失败（产物已变更）用稳定文案，
// 其他错误不给底层细节。
func rollbackFailureMessage(err error) string {
	if err == nil {
		return ""
	}
	msg := err.Error()
	if strings.Contains(msg, "rollback requires human cleanup") || strings.Contains(msg, "can be rolled back") {
		return "产物已被人工改动或状态不允许回滚，需人工清理"
	}
	return "回滚失败，请查看审计日志"
}
