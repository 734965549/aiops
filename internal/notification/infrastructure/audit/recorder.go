// Package audit 将 Notification application.AuditRecorder 适配到 Audit 模块。
package audit

import (
	"context"

	auditapp "github.com/734965549/aiops/internal/audit/application"
	"github.com/734965549/aiops/internal/notification/application"
)

// Recorder 实现 notification AuditRecorder，写入 audit_operation 表。
type Recorder struct {
	svc *auditapp.OperationAuditService
}

// NewRecorder 构造适配器。
func NewRecorder(svc *auditapp.OperationAuditService) *Recorder {
	return &Recorder{svc: svc}
}

func (r *Recorder) Record(ctx context.Context, action, resourceType, resourceID, detail string) {
	if r == nil || r.svc == nil {
		return
	}
	// detail 只含名称类非敏感摘要；endpoint/凭据永不在此出现（端口契约）。
	_ = r.svc.Record(ctx, auditapp.RecordInput{
		UserID:       application.ActorFromContext(ctx),
		ResourceType: resourceType,
		ResourceID:   resourceID,
		Action:       action,
		Payload:      map[string]any{"detail": detail},
	})
}
