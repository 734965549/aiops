package application

import (
	"context"
	"errors"
	"strings"

	"github.com/734965549/aiops/internal/ai/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

// 会话生命周期（归档/恢复/删除与状态迁移）——从 chat_service.go 迁出（文件规模硬上限），
// 语义逐行不变。

func (s *ChatService) ArchiveSession(ctx context.Context, userID, sessionID string) (*ChatSessionView, error) {
	return s.setSessionStatus(ctx, userID, sessionID, domain.SessionStatusArchived)
}

// UnarchiveSession 恢复归档会话，使其可以继续对话；未归档时幂等返回当前视图。
func (s *ChatService) UnarchiveSession(ctx context.Context, userID, sessionID string) (*ChatSessionView, error) {
	return s.setSessionStatus(ctx, userID, sessionID, domain.SessionStatusActive)
}

// DeleteSession 删除会话及其全部消息；仅会话归属用户可删除，审计 action=chat_session_delete。
func (s *ChatService) DeleteSession(ctx context.Context, userID, sessionID string) error {
	if s == nil || s.sessions == nil {
		return apperr.New(apperr.CodeUnavailable, "ai chat service is not enabled")
	}
	session, err := s.loadOwnedSession(ctx, userID, sessionID)
	if err != nil {
		return err
	}
	if err := s.sessions.Delete(ctx, session.SessionID); err != nil {
		if errors.Is(err, domain.ErrSessionNotFound) {
			return apperr.New(apperr.CodeNotFound, "session not found")
		}
		return apperr.Wrap(err, apperr.CodeInternal, "delete ai chat session failed")
	}
	s.recordAudit(ctx, strings.TrimSpace(userID), "ai", session.SessionID, AuditChatSessionDelete, map[string]any{
		"session_id": session.SessionID,
		"status":     string(session.Status),
		"result":     "success",
	})
	return nil
}

// setSessionStatus 统一处理归档/恢复：归属校验 -> 状态流转（幂等）-> 审计 -> 返回最新视图。
func (s *ChatService) setSessionStatus(ctx context.Context, userID, sessionID string, target domain.SessionStatus) (*ChatSessionView, error) {
	if s == nil || s.sessions == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "ai chat service is not enabled")
	}
	if !target.IsValid() {
		return nil, apperr.New(apperr.CodeInvalidArgument, "unsupported session status")
	}
	session, err := s.loadOwnedSession(ctx, userID, sessionID)
	if err != nil {
		return nil, err
	}
	now := s.now()
	previous := session.Status
	if session.Status != target {
		if err := s.sessions.SetStatus(ctx, session.SessionID, target, now); err != nil {
			if errors.Is(err, domain.ErrSessionNotFound) {
				return nil, apperr.New(apperr.CodeNotFound, "session not found")
			}
			return nil, apperr.Wrap(err, apperr.CodeInternal, "update ai chat session status failed")
		}
		session.Status = target
		session.UpdatedAt = now
	}
	view := toSessionView(*session)
	s.recordAudit(ctx, strings.TrimSpace(userID), "ai", session.SessionID, AuditChatSessionStatus, map[string]any{
		"session_id":      session.SessionID,
		"status":          string(session.Status),
		"previous_status": string(previous),
		"result":          "success",
	})
	return &view, nil
}

// SubmitFeedback 记录用户对 AI 回答的有效/无效反馈。
