// Package audit 将 Identity MFA 审计端口适配到 Audit 模块操作审计。
package audit

import (
	"context"

	auditapp "github.com/734965549/aiops/internal/audit/application"
	identityapp "github.com/734965549/aiops/internal/identity/application"
)

// MFARecorder 实现 identity MFAAuditRecorder（契约 §10.5：payload 只含
// user/actor/action/result/码型，秘密与码本体永不进入）。
type MFARecorder struct {
	svc *auditapp.OperationAuditService
}

func NewMFARecorder(svc *auditapp.OperationAuditService) *MFARecorder {
	return &MFARecorder{svc: svc}
}

func (r *MFARecorder) RecordMFAEvent(ctx context.Context, event identityapp.MFAuditEvent) error {
	if r == nil || r.svc == nil {
		return nil
	}
	actor := event.ActorID
	if actor == "" {
		actor = event.UserID
	}
	return r.svc.Record(ctx, auditapp.RecordInput{
		UserID:       actor,
		ResourceType: "identity_mfa",
		ResourceID:   event.UserID,
		Action:       "mfa." + event.Action,
		Payload: map[string]any{
			"target_user_id": event.UserID,
			"actor_user_id":  actor,
			"result":         event.Result,
			"code_kind":      event.CodeKind,
		},
	})
}
