package application

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/ai/domain"
)

func assistantContent(t *testing.T, answer ChatAnswer) string {
	t.Helper()
	raw, err := json.Marshal(answer)
	if err != nil {
		t.Fatalf("marshal answer: %v", err)
	}
	return string(raw)
}

func historyService(repo *fakeChatSessionRepo) *ChatService {
	return NewChatService(repo, nil, nil, nil, nil, nil)
}

func seedMessages(repo *fakeChatSessionRepo, sessionID string, messages ...domain.Message) {
	repo.sessions[sessionID] = domain.Session{SessionID: sessionID, UserID: "u-1", Status: domain.SessionStatusActive}
	repo.messages[sessionID] = messages
}

func userMsg(id, content string) domain.Message {
	return domain.Message{MessageID: id, Role: domain.RoleUser, Content: content, CreatedAt: time.Now()}
}

func TestLoadHistoryExcludesDegradedAndIncomplete(t *testing.T) {
	repo := newFakeChatSessionRepo()
	normal := assistantContent(t, ChatAnswer{Summary: "正常结论"})
	degraded := assistantContent(t, ChatAnswer{Summary: "降级固定文案", Degraded: true, DegradedReason: "model_failed"})
	incomplete := assistantContent(t, ChatAnswer{Summary: "半截回答", Incomplete: true, IncompleteReason: "stream_read_error"})
	seedMessages(repo, "s-1",
		userMsg("u1", "告警是什么"),
		domain.Message{MessageID: "a1", Role: domain.RoleAssistant, Content: normal},
		userMsg("u2", "哪个应用"),
		domain.Message{MessageID: "a2", Role: domain.RoleAssistant, Content: degraded},
		userMsg("u3", "哪个应用"),
		domain.Message{MessageID: "a3", Role: domain.RoleAssistant, Content: incomplete},
	)
	history, err := historyService(repo).loadHistory(context.Background(), "s-1")
	if err != nil {
		t.Fatalf("loadHistory: %v", err)
	}
	var roles, contents []string
	for _, h := range history {
		roles = append(roles, h.Role)
		contents = append(contents, h.Content)
	}
	for i, c := range contents {
		if c == "降级固定文案" || c == "半截回答" {
			t.Fatalf("degraded/incomplete leaked into history at %d: %v", i, contents)
		}
	}
	// 降级与中断被剔除后，u2/u3 成为连续重复提问，折叠为一条。
	want := []string{"user", "assistant", "user"}
	if len(roles) != len(want) {
		t.Fatalf("roles=%v contents=%v", roles, contents)
	}
	for i := range want {
		if roles[i] != want[i] {
			t.Fatalf("roles=%v want %v", roles, want)
		}
	}
	if contents[0] != "告警是什么" || contents[1] != "正常结论" || contents[2] != "哪个应用" {
		t.Fatalf("contents=%v", contents)
	}
}

func TestLoadHistoryKeepsNonConsecutiveDuplicateQuestions(t *testing.T) {
	repo := newFakeChatSessionRepo()
	normal := assistantContent(t, ChatAnswer{Summary: "结论"})
	seedMessages(repo, "s-1",
		userMsg("u1", "现在呢"),
		domain.Message{MessageID: "a1", Role: domain.RoleAssistant, Content: normal},
		userMsg("u2", "现在呢"),
	)
	history, err := historyService(repo).loadHistory(context.Background(), "s-1")
	if err != nil {
		t.Fatalf("loadHistory: %v", err)
	}
	if len(history) != 3 {
		t.Fatalf("expected 3 entries (valid answer separates duplicates), got %d: %+v", len(history), history)
	}
}

func TestLoadHistoryCompensatesFilteredWindow(t *testing.T) {
	repo := newFakeChatSessionRepo()
	degraded := assistantContent(t, ChatAnswer{Summary: "降级文案", Degraded: true, DegradedReason: "model_failed"})
	normal := assistantContent(t, ChatAnswer{Summary: "早期有效结论"})
	messages := []domain.Message{
		userMsg("u0", "最早的有效提问"),
		{MessageID: "a0", Role: domain.RoleAssistant, Content: normal},
	}
	// 追加 20 条「重复提问 + 降级回答」，验证拉取窗口补偿后最早的有效问答仍保留。
	for i := 0; i < 10; i++ {
		messages = append(messages,
			userMsg("ux"+string(rune('a'+i)), "同样的问题"),
			domain.Message{MessageID: "ax" + string(rune('a'+i)), Role: domain.RoleAssistant, Content: degraded},
		)
	}
	seedMessages(repo, "s-1", messages...)
	history, err := historyService(repo).loadHistory(context.Background(), "s-1")
	if err != nil {
		t.Fatalf("loadHistory: %v", err)
	}
	if len(history) == 0 || history[0].Content != "最早的有效提问" {
		t.Fatalf("expected earliest valid exchange preserved, got %+v", history)
	}
}
