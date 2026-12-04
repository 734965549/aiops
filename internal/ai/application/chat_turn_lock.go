package application

import (
	"context"

	"github.com/734965549/aiops/internal/ai/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

// SetSessionTurnLock 注入会话级串行锁；未注入时退化为无串行保护（与历史行为一致）。
func (s *ChatService) SetSessionTurnLock(lock SessionTurnLock) {
	if s == nil {
		return
	}
	s.turnLock = lock
}

// acquireSessionTurn 在消息处理前尝试获取会话串行锁。
// 幂等重放在调用点之前已短路，因此走到这里锁被占用意味着会话另有在途消息：
//   - 同 client_message_id 用户消息已落库：保留 FAILED_PRECONDITION 语义（提示刷新重试）；
//   - 不同 key 并发：返回 FAILED_PRECONDITION + 会话忙提示，客户端刷新会话确认状态。
//
// 成功时返回 release（调用方 defer 执行）；未装配锁端口时返回 (nil, nil) 不阻断。
func (s *ChatService) acquireSessionTurn(ctx context.Context, session *domain.Session, clientMessageID string) (func(), error) {
	if s.turnLock == nil {
		return nil, nil
	}
	release, acquired, err := s.turnLock.TryAcquire(ctx, session.SessionID)
	if err != nil {
		return nil, apperr.Wrap(err, apperr.CodeInternal, "acquire session turn lock failed")
	}
	if acquired {
		return release, nil
	}
	if clientMessageID != "" {
		existing, findErr := s.findUserMessageByClientID(ctx, session.SessionID, clientMessageID)
		if findErr == nil && existing != nil {
			return nil, apperr.New(apperr.CodeFailedPrecondition,
				"the same client_message_id is still being processed; refresh the session before retrying")
		}
	}
	return nil, apperr.New(apperr.CodeFailedPrecondition,
		"session has another message being processed; refresh the session before sending a new one")
}
