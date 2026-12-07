package application

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/notification/domain"
)

func buildRetryStack(t *testing.T, endpoint string) (*Service, *fakeMessageRepo, *fakeChannelRepo) {
	t.Helper()
	channels := newFakeChannelRepo()
	templates := newFakeTemplateRepo()
	messages := newFakeMessageRepo()
	svc := NewService(channels, templates, messages, NewSenderRegistry(nil), &spyAudit{})
	svc.ConfigureRetry(3, time.Minute)
	channels.byID["ch-1"] = &domain.Channel{
		ChannelID: "ch-1", Name: "test", ChannelType: domain.ChannelTypeWebhook,
		Endpoint: endpoint, Enabled: true,
	}
	return svc, messages, channels
}

func failedMessage(id string, attempts, maxAttempts int, failedAt time.Time) *domain.Message {
	return &domain.Message{
		MessageID: id, ChannelID: "ch-1", Title: "t", Content: "c",
		Status: domain.MessageStatusFailed, Attempts: attempts, MaxAttempts: maxAttempts,
		LastError: "boom", SourceType: "test", SourceID: id,
		CreatedAt: failedAt.Add(-time.Hour), UpdatedAt: failedAt,
	}
}

func TestRetryBackoffExponentialWithCap(t *testing.T) {
	base := time.Minute
	if got := domain.RetryBackoff(1, base); got != time.Minute {
		t.Fatalf("attempt 1 backoff = %v, want 1m", got)
	}
	if got := domain.RetryBackoff(2, base); got != 2*time.Minute {
		t.Fatalf("attempt 2 backoff = %v, want 2m", got)
	}
	if got := domain.RetryBackoff(3, base); got != 4*time.Minute {
		t.Fatalf("attempt 3 backoff = %v, want 4m", got)
	}
	// 大 attempt 封顶 30 分钟，且位移不溢出。
	if got := domain.RetryBackoff(30, base); got != domain.RetryBackoffCap {
		t.Fatalf("attempt 30 backoff = %v, want cap %v", got, domain.RetryBackoffCap)
	}
}

func TestMessageRetryableEligibility(t *testing.T) {
	now := time.Now()
	base := time.Minute

	// 退避窗口未过：attempt1 失败于 30 秒前，需等 1 分钟。
	m := failedMessage("m1", 1, 3, now.Add(-30*time.Second))
	if m.Retryable(now, base) {
		t.Fatal("message within backoff window must not be retryable")
	}
	// 退避窗口已过。
	m.UpdatedAt = now.Add(-61 * time.Second)
	if !m.Retryable(now, base) {
		t.Fatal("message past backoff window must be retryable")
	}
	// attempts 达上限。
	m.Attempts = 3
	if m.Retryable(now, base) {
		t.Fatal("message at max attempts must not be retryable")
	}
	// 非 failed 状态。
	m.Attempts = 1
	m.Status = domain.MessageStatusPending
	if m.Retryable(now, base) {
		t.Fatal("pending message must not be retryable")
	}
}

func TestRetryWorkerDeliversRetryableMessage(t *testing.T) {
	var hits int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	svc, messages, _ := buildRetryStack(t, server.URL)
	// 失败于 2 分钟前、attempt1/上限3：退避（1m）已过，应被重投。
	msg := failedMessage("m-retry", 1, 3, time.Now().Add(-2*time.Minute))
	messages.byID[msg.MessageID] = msg

	worker := NewRetryWorker(svc, messages, time.Minute, 20)
	worker.scan(context.Background())

	if atomic.LoadInt32(&hits) != 1 {
		t.Fatalf("expected 1 delivery hit, got %d", hits)
	}
	if msg.Status != domain.MessageStatusSuccess {
		t.Fatalf("expected success after retry, got %s", msg.Status)
	}
	if msg.Attempts != 2 {
		t.Fatalf("attempts should accumulate to 2, got %d", msg.Attempts)
	}
}

func TestRetryWorkerSkipsIneligibleMessages(t *testing.T) {
	var hits int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	svc, messages, _ := buildRetryStack(t, server.URL)
	// 退避未到期。
	withinBackoff := failedMessage("m-wait", 1, 3, time.Now().Add(-10*time.Second))
	// attempts 达上限。
	exhausted := failedMessage("m-exhausted", 3, 3, time.Now().Add(-time.Hour))
	messages.byID[withinBackoff.MessageID] = withinBackoff
	messages.byID[exhausted.MessageID] = exhausted

	worker := NewRetryWorker(svc, messages, time.Minute, 20)
	worker.scan(context.Background())

	if atomic.LoadInt32(&hits) != 0 {
		t.Fatalf("no delivery expected, got %d hits", hits)
	}
	if withinBackoff.Status != domain.MessageStatusFailed || exhausted.Status != domain.MessageStatusFailed {
		t.Fatal("ineligible messages must remain failed untouched")
	}
}

func TestRetryWorkerSkipsDisabledChannelWithoutConsumingAttempts(t *testing.T) {
	var hits int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	svc, messages, channels := buildRetryStack(t, server.URL)
	channels.byID["ch-1"].Enabled = false
	msg := failedMessage("m-disabled", 1, 3, time.Now().Add(-2*time.Minute))
	messages.byID[msg.MessageID] = msg

	worker := NewRetryWorker(svc, messages, time.Minute, 20)
	worker.scan(context.Background())

	if atomic.LoadInt32(&hits) != 0 {
		t.Fatalf("disabled channel must not be delivered, got %d hits", hits)
	}
	// 前置校验失败不消耗 attempts：消息保持 failed 原态留待配置修复。
	if msg.Status != domain.MessageStatusFailed || msg.Attempts != 1 {
		t.Fatalf("message must stay failed with attempts=1, got %s/%d", msg.Status, msg.Attempts)
	}
}

func TestRetryWorkerSkipsNonFailedRecords(t *testing.T) {
	var hits int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	svc, messages, _ := buildRetryStack(t, server.URL)
	msg := failedMessage("m-race", 1, 3, time.Now().Add(-2*time.Minute))
	messages.byID[msg.MessageID] = msg

	// 记录已离开 failed（手动重发进行中等）：扫描候选与 Retryable 判定均排除。
	msg.Status = domain.MessageStatusSending
	worker := NewRetryWorker(svc, messages, time.Minute, 20)
	worker.scan(context.Background())

	if atomic.LoadInt32(&hits) != 0 {
		t.Fatalf("non-failed record must not be delivered, got %d hits", hits)
	}
}

func TestMarkPendingIfFailedConcurrencyPrimitive(t *testing.T) {
	// 条件重置原语：只有当前状态为 failed 时翻转成功，保证自动重试与手动
	// 重发并发时只有一路获胜（真实仓储经 WHERE status='failed' 实现）。
	repo := newFakeMessageRepo()
	msg := failedMessage("m-cas", 1, 3, time.Now().Add(-time.Hour))
	repo.byID[msg.MessageID] = msg

	won, err := repo.MarkPendingIfFailed(context.Background(), msg.MessageID, time.Now())
	if err != nil || !won {
		t.Fatalf("first reset should win, won=%v err=%v", won, err)
	}
	// 状态已离开 failed，第二次重置必须失败。
	won, err = repo.MarkPendingIfFailed(context.Background(), msg.MessageID, time.Now())
	if err != nil || won {
		t.Fatalf("second reset must lose, won=%v err=%v", won, err)
	}
}

func TestSendCarriesConfiguredMaxAttempts(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	svc, messages, _ := buildRetryStack(t, server.URL)
	msg, err := svc.Send(context.Background(), SendCommand{
		ChannelID: "ch-1", Title: "t", Content: "c", SourceType: "test", SourceID: "x",
	})
	if err != nil {
		t.Fatalf("send failed: %v", err)
	}
	if msg.MaxAttempts != 3 {
		t.Fatalf("new message max_attempts = %d, want configured 3", msg.MaxAttempts)
	}
	if messages.byID[msg.MessageID].MaxAttempts != 3 {
		t.Fatal("persisted message must carry configured max_attempts")
	}
}
