package application

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/ai/domain"
)

// 取证链独立预算测试（证据完备性 P1-5，design §7.2）：
// chainCtx 总预算约束确定性采集，超时不阻塞回答、不侵蚀循环预算。

type deadlineCaptureEvidenceCollector struct {
	*fakeEvidenceCollector
	mu        sync.Mutex
	deadline  time.Time
	hasCutoff bool
}

func (f *deadlineCaptureEvidenceCollector) Collect(ctx context.Context, userID string, q MetricEvidenceQuery) (*MetricEvidenceResult, error) {
	deadline, hasCutoff := ctx.Deadline()
	f.mu.Lock()
	f.deadline, f.hasCutoff = deadline, hasCutoff
	f.mu.Unlock()
	return f.fakeEvidenceCollector.Collect(ctx, userID, q)
}

func (f *deadlineCaptureEvidenceCollector) deadlineInfo() (time.Time, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.deadline, f.hasCutoff
}

// 采集器收到的 ctx 带有链预算截止（远小于 turn 预算默认值 10min）。
func TestEvidenceChainBudgetBoundsCollectorContext(t *testing.T) {
	svc, repo, _, _, _, evidence := newChatTestService(t)
	capture := &deadlineCaptureEvidenceCollector{fakeEvidenceCollector: evidence}
	svc.evidence = capture
	svc.SetEvidenceChainBudget(90 * time.Second)
	before := time.Now()
	session := seedChatSession(t, repo, "user-1", domain.SessionContext{Page: "alerts", AlertID: "a1"})
	data := svc.gatherContext(context.Background(), "user-1", &session, "msg-1", chatConversationModeDiagnostic)
	_ = data
	deadline, hasCutoff := capture.deadlineInfo()
	if !hasCutoff {
		t.Fatalf("collector context must carry chain budget deadline")
	}
	remaining := time.Until(deadline)
	if remaining > 90*time.Second+time.Second || remaining < 80*time.Second {
		t.Fatalf("deadline should reflect ~90s chain budget, got %v remaining (before=%v)", remaining, before)
	}
}

// 未注入预算时默认 90s。
func TestEvidenceChainBudgetDefaultsTo90Seconds(t *testing.T) {
	svc, repo, _, _, _, evidence := newChatTestService(t)
	capture := &deadlineCaptureEvidenceCollector{fakeEvidenceCollector: evidence}
	svc.evidence = capture
	session := seedChatSession(t, repo, "user-1", domain.SessionContext{Page: "alerts", AlertID: "a1"})
	data := svc.gatherContext(context.Background(), "user-1", &session, "msg-1", chatConversationModeDiagnostic)
	_ = data
	deadline, hasCutoff := capture.deadlineInfo()
	if !hasCutoff {
		t.Fatalf("collector context must carry default chain budget deadline")
	}
	remaining := time.Until(deadline)
	if remaining > 90*time.Second+time.Second || remaining < 80*time.Second {
		t.Fatalf("default deadline should be ~90s, got %v remaining", remaining)
	}
}

// 链预算到期后采集降级，但 gatherContext 立即返回不阻塞——审计与观测追加在父 ctx 上完成。
func TestEvidenceChainBudgetExpiryDegradesWithoutBlocking(t *testing.T) {
	svc, repo, _, _, _, _ := newChatTestService(t)
	svc.SetEvidenceChainBudget(time.Nanosecond)
	time.Sleep(5 * time.Millisecond)
	start := time.Now()
	session := seedChatSession(t, repo, "user-1", domain.SessionContext{Page: "alerts", AlertID: "a1"})
	data := svc.gatherContext(context.Background(), "user-1", &session, "msg-1", chatConversationModeDiagnostic)
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("expired chain budget must not block gatherContext: %v", elapsed)
	}
	// 父 ctx 未取消：观测回路（含审计）仍然完整执行。
	if len(data.Observations) == 0 {
		t.Fatalf("observations must still be recorded on parent context")
	}
}
