package application

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/734965549/aiops/internal/ai/domain"
)

func TestDetectChatConversationMode(t *testing.T) {
	tests := []struct {
		name     string
		question string
		context  domain.SessionContext
		images   int
		want     string
	}{
		{name: "short greeting", question: "你好", context: domain.SessionContext{Page: "dashboard"}, want: chatConversationModeCasual},
		{name: "english greeting punctuation", question: " Hello! ", context: domain.SessionContext{Page: "dashboard"}, want: chatConversationModeCasual},
		{name: "operations question stays diagnostic", question: "你好，帮我看看 CPU 为什么高", context: domain.SessionContext{Page: "dashboard"}, want: chatConversationModeDiagnostic},
		{name: "alert context stays diagnostic", question: "你好", context: domain.SessionContext{AlertID: "a1"}, want: chatConversationModeDiagnostic},
		{name: "resource context stays diagnostic", question: "你好", context: domain.SessionContext{ResourceID: "r1"}, want: chatConversationModeDiagnostic},
		{name: "image stays diagnostic", question: "你好", context: domain.SessionContext{}, images: 1, want: chatConversationModeDiagnostic},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := detectChatConversationMode(tt.question, tt.context, tt.images); got != tt.want {
				t.Fatalf("mode = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestSendMessageCasualSkipsPrefetchAndUsesPlainConversation(t *testing.T) {
	svc, repo, _, chat, _, _ := newChatTestService(t)
	accounts := &fakeAccountListPort{result: &AccountListResult{Status: EvidenceStatusOK, Total: 1, Accounts: []AccountSummary{{AccountID: "acc-1", Name: "生产账号"}}}}
	svc.SetAccounts(accounts)
	seedChatSession(t, repo, "u-1", domain.SessionContext{Page: "dashboard"})
	chat.content = `{"summary":"你好，我可以帮你分析告警、指标和资产。","evidence":[],"impact":[],"recommendations":[],"risk_level":"info","require_confirm":false,"rollback":"无变更动作","uncertainties":[],"insufficient_context":false}`

	result, err := svc.SendMessage(context.Background(), SendChatMessageInput{UserID: "u-1", SessionID: "s-1", Content: "你好"})
	if err != nil {
		t.Fatalf("send casual message: %v", err)
	}
	if accounts.calls != 0 {
		t.Fatalf("casual message must not prefetch accounts, calls=%d", accounts.calls)
	}
	if chat.system != chatCasualSystemPrompt {
		t.Fatalf("casual system prompt not used: %s", chat.system)
	}
	if strings.Contains(chat.user, "acc-1") || strings.Contains(chat.user, "accounts") {
		t.Fatalf("casual prompt must not contain account observations: %s", chat.user)
	}
	if result.Answer.ConversationMode != chatConversationModeCasual || result.Answer.InsufficientContext || len(result.Answer.Evidence) != 0 || len(result.Answer.Recommendations) != 0 {
		t.Fatalf("unexpected casual answer: %+v", result.Answer)
	}
	if len(result.ToolCalls) != 0 || len(result.Answer.Actions) != 0 {
		t.Fatalf("casual message must not create diagnostic tool/action metadata: tools=%+v actions=%+v", result.ToolCalls, result.Answer.Actions)
	}
	if result.Answer.Analysis == nil || result.Answer.Analysis.PromptVersion != chatCasualPromptVersion {
		t.Fatalf("casual prompt version missing: %+v", result.Answer.Analysis)
	}
}

func TestSendMessageGreetingWithAlertContextStaysDiagnostic(t *testing.T) {
	svc, repo, _, chat, _, _ := newChatTestService(t)
	accounts := &fakeAccountListPort{result: &AccountListResult{Status: EvidenceStatusOK, Total: 1, Accounts: []AccountSummary{{AccountID: "acc-1"}}}}
	svc.SetAccounts(accounts)
	seedChatSession(t, repo, "u-1", domain.SessionContext{Page: "alerts", AlertID: "a1"})

	result, err := svc.SendMessage(context.Background(), SendChatMessageInput{UserID: "u-1", SessionID: "s-1", Content: "你好"})
	if err != nil {
		t.Fatalf("send diagnostic greeting: %v", err)
	}
	if accounts.calls != 1 || chat.system == chatCasualSystemPrompt || result.Answer.ConversationMode == chatConversationModeCasual {
		t.Fatalf("alert context must stay diagnostic: calls=%d answer=%+v", accounts.calls, result.Answer)
	}
}

func TestSendMessageCasualModelFailureIsNotRenderedAsCasual(t *testing.T) {
	svc, repo, _, chat, _, _ := newChatTestService(t)
	seedChatSession(t, repo, "u-1", domain.SessionContext{Page: "dashboard"})
	chat.err = errors.New("provider unavailable")

	result, err := svc.SendMessage(context.Background(), SendChatMessageInput{UserID: "u-1", SessionID: "s-1", Content: "你好"})
	if err != nil {
		t.Fatalf("send casual degraded message: %v", err)
	}
	if !result.Answer.Degraded || result.Answer.ConversationMode == chatConversationModeCasual {
		t.Fatalf("degraded casual answer must keep diagnostic degradation rendering: %+v", result.Answer)
	}
}
