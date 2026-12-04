package application

import (
	"context"

	"github.com/734965549/aiops/internal/ai/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

// findUserMessageByClientID 查询幂等键对应的用户消息；仓储错误统一转换为业务错误码。
func (s *ChatService) findUserMessageByClientID(ctx context.Context, sessionID, clientMessageID string) (*domain.Message, error) {
	message, err := s.sessions.FindUserMessageByClientID(ctx, sessionID, clientMessageID)
	if err != nil {
		return nil, apperr.Wrap(err, apperr.CodeInternal, "load ai chat message by client id failed")
	}
	return message, nil
}

// replayChatMessage 幂等键命中时回放首次结果；流式通道存在时补推一条 answer 事件，
// 避免客户端只收到阶段事件后一直等待。
func (s *ChatService) replayChatMessage(ctx context.Context, session *domain.Session, userMessage *domain.Message) (*SendChatMessageResult, error) {
	result, err := s.replayOrConflict(ctx, session, userMessage)
	if err == nil && result != nil {
		_ = emitChatEvent(ctx, ChatEvent{Type: ChatEventAnswer, Result: result})
	}
	return result, err
}

// replayOrConflict 处理幂等键命中：
//   - 已有对应回答：原样返回首次结果（不落库、不调模型、不重复写审计之外的副作用）；
//   - 尚未产生回答：返回 409，提示上一次请求仍在处理或已中断，客户端应刷新会话。
func (s *ChatService) replayOrConflict(ctx context.Context, session *domain.Session, userMessage *domain.Message) (*SendChatMessageResult, error) {
	assistant, err := s.sessions.FindAssistantAnswer(ctx, session.SessionID, userMessage.MessageID)
	if err != nil {
		return nil, apperr.Wrap(err, apperr.CodeInternal, "load ai chat answer failed")
	}
	if assistant == nil {
		return nil, apperr.New(apperr.CodeFailedPrecondition,
			"the same client_message_id is still being processed; refresh the session before retrying")
	}
	answer, parseErr := parseChatAnswerForReplay(assistant.Content)
	if parseErr != nil {
		return nil, apperr.New(apperr.CodeInternal, "stored ai chat answer is invalid")
	}
	status := chatResultStatus(answer)
	s.recordAudit(ctx, session.UserID, "ai", session.SessionID, AuditChatMessage, map[string]any{
		"session_id":        session.SessionID,
		"message_id":        assistant.MessageID,
		"client_message_id": userMessage.ClientMessageID,
		"status":            status,
		"risk_level":        answer.RiskLevel,
		"require_confirm":   answer.RequireConfirm,
		"tool_codes":        toolCodes(assistant.ToolCalls),
		"tool_denied":       deniedToolCodes(assistant.ToolCalls),
		"reference_count":   len(assistant.References),
		"degraded_reason":   answer.DegradedReason,
		"incomplete_reason": answer.IncompleteReason,
		"replayed":          true,
		"result":            auditResult(status),
	})
	return &SendChatMessageResult{
		SessionID: session.SessionID, MessageID: assistant.MessageID, Status: status,
		Answer: answer, ToolCalls: assistant.ToolCalls, References: assistant.References,
		Context: session.Context, CreatedAt: assistant.CreatedAt,
	}, nil
}
