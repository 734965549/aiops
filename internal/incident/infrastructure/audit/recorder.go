// Package audit 适配 Incident 审计端口到平台操作审计服务（批次 W3b）。
package audit

import (
	"context"

	auditapp "github.com/734965549/aiops/internal/audit/application"
	"github.com/734965549/aiops/internal/incident/application"
)

type Recorder struct {
	svc *auditapp.OperationAuditService
}

func NewRecorder(svc *auditapp.OperationAuditService) *Recorder {
	return &Recorder{svc: svc}
}

// Record best-effort 写入：审计失败不阻断事件用例（与平台审计语义一致）。
func (r *Recorder) Record(ctx context.Context, entry application.AuditEntry) {
	if r == nil || r.svc == nil {
		return
	}
	_ = r.svc.Record(ctx, auditapp.RecordInput{
		UserID:       entry.Actor.UserID,
		ResourceType: entry.ResourceType,
		ResourceID:   entry.ResourceID,
		Action:       entry.Action,
		Payload:      entry.Payload,
	})
}
