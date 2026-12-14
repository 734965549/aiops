package agentruntime

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// 批次 J3：执行期续租循环测试（契约 §7.2 agent 侧行为）。

func writeEnvelope(t *testing.T, w http.ResponseWriter, code, message string, status int) {
	t.Helper()
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	env := map[string]any{"code": code, "message": message, "trace_id": "t-test", "data": map[string]any{}}
	raw, err := json.Marshal(env)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write(raw)
}

func TestIsLeaseLostError(t *testing.T) {
	if IsLeaseLostError(context.DeadlineExceeded) {
		t.Fatal("deadline exceeded is transient, not lease loss")
	}
	if !IsLeaseLostError(&APIError{Code: "FAILED_PRECONDITION", Status: 409}) {
		t.Fatal("FAILED_PRECONDITION must classify as lease loss")
	}
	if IsLeaseLostError(&APIError{Code: "INTERNAL", Status: 500}) {
		t.Fatal("5xx must not classify as lease loss")
	}
}

func TestLeaseRenewLoopKillsOnLeaseLost(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeEnvelope(t, w, "FAILED_PRECONDITION", "execution lease is not active", http.StatusConflict)
	}))
	defer srv.Close()

	a := NewAgent(Config{ServerURL: srv.URL, AgentID: "agent-1", MediumID: "med-1"}, nil)
	a.client.SetAgentToken("test-token")

	leased := &LeaseResult{LeaseID: "lease-1", TaskID: "task-1", StepID: "step-1", LeaseTTLSeconds: 2}
	execCtx, execCancel := context.WithCancel(context.Background())
	defer execCancel()
	var leaseLost atomic.Bool
	stop := make(chan struct{})
	defer close(stop)

	cancelled := make(chan struct{})
	go func() {
		<-execCtx.Done()
		close(cancelled)
	}()

	go a.leaseRenewLoop(execCtx, leased, execCancel, &leaseLost, stop)

	select {
	case <-cancelled:
	case <-time.After(5 * time.Second):
		t.Fatal("exec ctx not cancelled within 5s of lease loss")
	}
	if !leaseLost.Load() {
		t.Fatal("leaseLost flag not set")
	}
}

func TestLeaseRenewLoopToleratesTransientFailure(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		if n == 1 {
			// 首次瞬时失败：500。
			writeEnvelope(t, w, "INTERNAL", "db down", http.StatusInternalServerError)
			return
		}
		writeEnvelope(t, w, "OK", "ok", http.StatusOK)
	}))
	defer srv.Close()

	a := NewAgent(Config{ServerURL: srv.URL, AgentID: "agent-1", MediumID: "med-1"}, nil)
	a.client.SetAgentToken("test-token")

	leased := &LeaseResult{LeaseID: "lease-1", TaskID: "task-1", StepID: "step-1", LeaseTTLSeconds: 2}
	execCtx, execCancel := context.WithCancel(context.Background())
	defer execCancel()
	var leaseLost atomic.Bool
	stop := make(chan struct{})
	defer close(stop)

	go a.leaseRenewLoop(execCtx, leased, execCancel, &leaseLost, stop)

	// 等至少 2 次续租调用（首次 500、其后成功）——循环不得因瞬时失败退出或 kill。
	deadline := time.Now().Add(5 * time.Second)
	for calls.Load() < 2 && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	if calls.Load() < 2 {
		t.Fatalf("renew loop did not retry after transient failure, calls=%d", calls.Load())
	}
	if leaseLost.Load() {
		t.Fatal("transient failure must not mark lease lost")
	}
	if execCtx.Err() != nil {
		t.Fatal("transient failure must not cancel exec ctx")
	}
}

func TestRenewIntervalDerivation(t *testing.T) {
	// TTL=300 → min(150, 30)=30s；TTL=4 → 2s；TTL=2 → 1s（下限）；缺字段 → 60s 回退。
	cases := []struct {
		ttl  int
		want time.Duration
	}{
		{300, 30 * time.Second},
		{4, 2 * time.Second},
		{2, time.Second},
		{1, time.Second},
		{0, 60 * time.Second},
	}
	for _, tc := range cases {
		got := renewInterval(tc.ttl)
		if got != tc.want {
			t.Fatalf("ttl=%d interval=%v want %v", tc.ttl, got, tc.want)
		}
	}
}
