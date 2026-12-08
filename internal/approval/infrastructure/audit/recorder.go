// Package audit 适配 Approval 审计端口到平台操作审计服务（批次 W4a）。
package audit

import (
	"context"

	"github.com/734965549/aiops/internal/approval/application"
	auditapp "github.com/734965549/aiops/internal/audit/application"
)

type Recorder struct {
	svc *auditapp.OperationAuditService
}

func NewRecorder(svc *auditapp.OperationAuditService) *Recorder {
	return &Recorder{svc: svc}
}

// Record best-effort 写入：审计失败不阻断审批用例（与平台审计语义一致）。
func (r *Recorder) Record(ctx context.Context, entry application.AuditEntry) {
	if r == nil || r.svc == nil {
		return
	}
	_ = r.svc.Record(ctx, auditapp.RecordInput{
		UserID:       entry.Actor.UserID,
		ResourceType: "approval",
		ResourceID:   entry.ObjectID,
		Action:       entry.Action,
		Payload:      entry.Payload,
	})
}
