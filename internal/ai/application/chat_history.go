package application

import (
	"context"
	"strings"

	"github.com/734965549/aiops/internal/ai/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

// chatHistoryFetchWindow 是比 chatHistoryLimit 更大的拉取窗口：
// 降级/中断回答与折叠的重复提问不进模型历史，多取一段才能保证有效历史不被挤光。
const chatHistoryFetchWindow = chatHistoryLimit * 2

// loadHistory 组装送入模型的会话历史（ADR 决策 6）：
//   - degraded / incomplete 的 assistant 消息保留在会话界面与审计中，但不进入模型历史，
//     避免重复重试把固定降级文案塞进有限的历史窗口；
//   - 连续重复的相同用户问题折叠为一条（常见于降级后原样重试）。
func (s *ChatService) loadHistory(ctx context.Context, sessionID string) ([]ChatHistoryMessage, error) {
	rows, err := s.sessions.ListRecentMessages(ctx, sessionID, chatHistoryFetchWindow)
	if err != nil {
		return nil, apperr.Wrap(err, apperr.CodeInternal, "list ai chat history failed")
	}
	out := make([]ChatHistoryMessage, 0, len(rows))
	for _, row := range rows {
		content := row.Content
		if row.Role == domain.RoleAssistant {
			answer, parseErr := parseChatAnswer(row.Content)
			if parseErr == nil {
				if answer.Degraded || answer.Incomplete {
					continue
				}
				content = answer.Summary
			}
		}
		if row.Role == domain.RoleUser {
			content = strings.TrimSpace(content)
			if n := len(out); n > 0 && out[n-1].Role == string(domain.RoleUser) && out[n-1].Content == content {
				continue
			}
		}
		out = append(out, ChatHistoryMessage{Role: string(row.Role), Content: content})
	}
	if len(out) > chatHistoryLimit {
		out = out[len(out)-chatHistoryLimit:]
	}
	return out, nil
}
