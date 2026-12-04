package application

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/ai/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

type fakeTurnLock struct {
	acquired bool
	err      error
	calls    int
	released int
}

func (f *fakeTurnLock) TryAcquire(context.Context, string) (func(), bool, error) {
	f.calls++
	if f.err != nil {
		return nil, false, f.err
	}
	if !f.acquired {
		return nil, false, nil
	}
	return func() { f.released++ }, true, nil
}

func TestSendMessageTurnLockBusyDifferentKey(t *testing.T) {
	svc, repo, _, chat, _, _ := newChatTestService(t)
	seedChatSession(t, repo, "u-1", domain.SessionContext{Page: "alerts", AlertID: "a1"})
	lock := &fakeTurnLock{acquired: false}
	svc.SetSessionTurnLock(lock)

	_, err := svc.SendMessage(context.Background(), SendChatMessageInput{
		UserID: "u-1", SessionID: "s-1", Content: "并发提问", ClientMessageID: "cm-new",
	})
	if apperr.CodeOf(err) != apperr.CodeFailedPrecondition {
		t.Fatalf("expected failed precondition for busy session, got %v", err)
	}
	if got := len(repo.messages["s-1"]); got != 0 {
		t.Fatalf("expected no message persisted when lock busy, got %d", got)
	}
	if chat.calls != 0 {
		t.Fatalf("expected no model call when lock busy, got %d", chat.calls)
	}
}

func TestSendMessageTurnLockBusySameKeyPreservesSemantics(t *testing.T) {
	svc, repo, _, _, _, _ := newChatTestService(t)
	seedChatSession(t, repo, "u-1", domain.SessionContext{Page: "alerts", AlertID: "a1"})
	// 预置同 key 用户消息且无回答：模拟上一次请求仍在处理。
	now := time.Now().UTC()
	repo.messages["s-1"] = append(repo.messages["s-1"], domain.Message{
		MessageID: "m-inflight", SessionID: "s-1", Role: domain.RoleUser,
		Content: "处理中", ClientMessageID: "cm-dup", CreatedAt: now, UpdatedAt: now,
	})
	lock := &fakeTurnLock{acquired: false}
	svc.SetSessionTurnLock(lock)

	_, err := svc.SendMessage(context.Background(), SendChatMessageInput{
		UserID: "u-1", SessionID: "s-1", Content: "处理中", ClientMessageID: "cm-dup",
	})
	if apperr.CodeOf(err) != apperr.CodeFailedPrecondition {
		t.Fatalf("expected failed precondition for same-key inflight, got %v", err)
	}
	if err == nil || !strings.Contains(err.Error(), "client_message_id") {
		t.Fatalf("expected same-key conflict message preserved, got %v", err)
	}
}

func TestSendMessageTurnLockAcquiredAndReleased(t *testing.T) {
	svc, repo, _, _, _, _ := newChatTestService(t)
	seedChatSession(t, repo, "u-1", domain.SessionContext{Page: "alerts", AlertID: "a1"})
	lock := &fakeTurnLock{acquired: true}
	svc.SetSessionTurnLock(lock)

	if _, err := svc.SendMessage(context.Background(), SendChatMessageInput{
		UserID: "u-1", SessionID: "s-1", Content: "帮我分析这个告警",
	}); err != nil {
		t.Fatalf("send message: %v", err)
	}
	if lock.calls != 1 {
		t.Fatalf("expected one lock acquisition, got %d", lock.calls)
	}
	if lock.released != 1 {
		t.Fatalf("expected lock released exactly once, got %d", lock.released)
	}
}

func TestSendMessageTurnLockError(t *testing.T) {
	svc, repo, _, _, _, _ := newChatTestService(t)
	seedChatSession(t, repo, "u-1", domain.SessionContext{Page: "alerts", AlertID: "a1"})
	lock := &fakeTurnLock{err: errors.New("db down")}
	svc.SetSessionTurnLock(lock)

	_, err := svc.SendMessage(context.Background(), SendChatMessageInput{
		UserID: "u-1", SessionID: "s-1", Content: "帮我分析这个告警",
	})
	if apperr.CodeOf(err) != apperr.CodeInternal {
		t.Fatalf("expected internal error when lock fails, got %v", err)
	}
	if got := len(repo.messages["s-1"]); got != 0 {
		t.Fatalf("expected no message persisted when lock errors, got %d", got)
	}
}

func contains(s, sub string) bool {
	return len(s) >= len(sub) && (s == sub || len(sub) == 0 || indexOf(s, sub) >= 0)
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
