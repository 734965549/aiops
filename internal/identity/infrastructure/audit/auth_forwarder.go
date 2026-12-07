package audit

import (
	"context"

	auditapp "github.com/734965549/aiops/internal/audit/application"
	"github.com/734965549/aiops/internal/identity/domain"
)

// AuthForwarder 认证事件到操作审计的适配器：resource_type=auth_session，
// action 统一 auth_ 前缀（login/logout/refresh/token_rejected 等），
// 认证细节入 payload（用户名/方式/结果/provider/原因），密钥与令牌永不进载荷。
type AuthForwarder struct {
	svc *auditapp.OperationAuditService
}

func NewAuthForwarder(svc *auditapp.OperationAuditService) *AuthForwarder {
	return &AuthForwarder{svc: svc}
}

func (f *AuthForwarder) RecordAuth(ctx context.Context, audit domain.AuthAudit) error {
	if f == nil || f.svc == nil {
		return nil
	}
	return f.svc.Record(ctx, auditapp.RecordInput{
		UserID:       audit.UserID,
		ResourceType: "auth_session",
		ResourceID:   audit.ID,
		Action:       "auth_" + string(audit.Event),
		Payload: map[string]any{
			"username":    audit.Username,
			"method":      string(audit.Method),
			"result":      string(audit.Result),
			"provider_id": audit.ProviderID,
			"reason":      audit.Reason,
		},
		IP:        audit.IP,
		UserAgent: audit.UserAgent,
	})
}
