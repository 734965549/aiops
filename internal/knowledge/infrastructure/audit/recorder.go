// Package audit 适配 Knowledge 审计端口到平台操作审计服务。
package audit

import (
	"context"

	auditapp "github.com/734965549/aiops/internal/audit/application"
	knowledgeapp "github.com/734965549/aiops/internal/knowledge/application"
)

type Recorder struct {
	svc *auditapp.OperationAuditService
}

func NewRecorder(svc *auditapp.OperationAuditService) *Recorder {
	return &Recorder{svc: svc}
}

func (r *Recorder) Record(ctx context.Context, rec knowledgeapp.AuditRecord) error {
	if r == nil || r.svc == nil {
		return nil
	}
	return r.svc.Record(ctx, auditapp.RecordInput{
		UserID:       rec.UserID,
		ResourceType: rec.ResourceType,
		ResourceID:   rec.ResourceID,
		Action:       rec.Action,
		Payload:      rec.Payload,
	})
}
