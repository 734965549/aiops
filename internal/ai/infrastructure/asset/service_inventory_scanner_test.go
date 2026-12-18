package asset

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/observability/infrastructure/provider/signoz"
)

// 批次 L11：自适应窗口——服务端 500（ClickHouse resource limit）随窗口收窄消失，
// 扫描必须逐次减半直至成功并记忆窗口（203 实测 24h/1h/30m 均 500、10m 可用的真实行为模型）。
func newTestScanner() *ServiceInventorySigNozScanner {
	return &ServiceInventorySigNozScanner{
		client: signoz.NewClient(), window: 24 * time.Hour, validWindows: map[string]time.Duration{},
	}
}

type windowCapture struct {
	calls int32
	// failAboveMs：窗口毫秒数大于该值时返回 500，否则成功——模拟资源限制随窗口收窄消失
	failAboveMs int64
	always400   bool
	always500   bool
}

func (c *windowCapture) handler(t *testing.T) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&c.calls, 1)
		body, _ := io.ReadAll(r.Body)
		var req struct {
			Start int64 `json:"start"`
			End   int64 `json:"end"`
		}
		if err := json.Unmarshal(body, &req); err != nil {
			t.Errorf("bad request json: %v", err)
		}
		windowMs := req.End - req.Start
		switch {
		case c.always400:
			w.WriteHeader(http.StatusBadRequest)
		case c.always500 || windowMs > c.failAboveMs:
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"status":"error","message":"resource bytes limit exceeded"}`))
		default:
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"status":"success","data":{"result":[{"queryName":"A","series":[
				{"labels":{"service.name":"order-api"},"values":[{"timestamp":1704207845000,"value":3}]}
			]}]}}`))
		}
	}
}

func TestAdaptiveWindowHalvesUntilSuccess(t *testing.T) {
	capture := &windowCapture{failAboveMs: int64(3*time.Hour) / int64(time.Millisecond)} // >3h 失败，<=3h 成功
	server := httptest.NewServer(capture.handler(t))
	defer server.Close()

	scanner := newTestScanner()
	now := time.Now().UTC()
	counts, used, err := scanner.listWithAdaptiveWindow(context.Background(), signoz.Endpoint{BaseURL: server.URL}, "logs", "acc/logs", now)
	if err != nil {
		t.Fatalf("adaptive scan must eventually succeed: %v", err)
	}
	if len(counts) != 1 || counts[0].Name != "order-api" {
		t.Fatalf("counts must parse: %+v", counts)
	}
	// 24h→12h→6h 失败，3h 成功
	if used != 3*time.Hour {
		t.Fatalf("expected degradation to 3h, got %v", used)
	}
	if atomic.LoadInt32(&capture.calls) != 4 {
		t.Fatalf("expected 4 attempts (24/12/6 fail + 3 ok), got %d", capture.calls)
	}
	if cached := scanner.windowFor("acc/logs"); cached != 3*time.Hour {
		t.Fatalf("successful window must be cached: %v", cached)
	}
}

func TestAdaptiveWindowStartsFromCachedWindow(t *testing.T) {
	capture := &windowCapture{failAboveMs: int64(3*time.Hour) / int64(time.Millisecond)}
	server := httptest.NewServer(capture.handler(t))
	defer server.Close()

	scanner := newTestScanner()
	scanner.rememberWindow("acc/logs", 3*time.Hour)
	_, used, err := scanner.listWithAdaptiveWindow(context.Background(), signoz.Endpoint{BaseURL: server.URL}, "logs", "acc/logs", time.Now().UTC())
	if err != nil {
		t.Fatalf("scan from cached window: %v", err)
	}
	if used != 3*time.Hour || atomic.LoadInt32(&capture.calls) != 1 {
		t.Fatalf("cached window must skip probing larger windows: used=%v calls=%d", used, capture.calls)
	}
}

func TestAdaptiveWindowGivesUpAtFloor(t *testing.T) {
	capture := &windowCapture{always500: true}
	server := httptest.NewServer(capture.handler(t))
	defer server.Close()

	scanner := newTestScanner()
	_, _, err := scanner.listWithAdaptiveWindow(context.Background(), signoz.Endpoint{BaseURL: server.URL}, "logs", "acc/logs", time.Now().UTC())
	if err == nil {
		t.Fatalf("persistent 500 must surface as error")
	}
	// 24h→12h→6h→3h→1.5h→45m→22.5m→11.25m→10m（floor 失败即停）= 9 次尝试
	calls := atomic.LoadInt32(&capture.calls)
	if calls != 9 {
		t.Fatalf("halving must stop at floor after bounded attempts, got %d", calls)
	}
}

func TestAdaptiveWindowDoesNotRetryClientErrors(t *testing.T) {
	capture := &windowCapture{always400: true}
	server := httptest.NewServer(capture.handler(t))
	defer server.Close()

	scanner := newTestScanner()
	_, _, err := scanner.listWithAdaptiveWindow(context.Background(), signoz.Endpoint{BaseURL: server.URL}, "logs", "acc/logs", time.Now().UTC())
	if err == nil {
		t.Fatalf("400 must surface as error")
	}
	if calls := atomic.LoadInt32(&capture.calls); calls != 1 {
		t.Fatalf("4xx is a construction problem; halving must not retry, got %d calls", calls)
	}
}
