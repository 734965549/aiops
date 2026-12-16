package agentruntime

import (
	"context"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type memSink struct {
	mu      sync.Mutex
	entries []sinkEntry
}

type sinkEntry struct {
	stream    string
	content   string
	truncated bool
}

func (s *memSink) Send(stream, content string, truncated bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.entries = append(s.entries, sinkEntry{stream, content, truncated})
	return nil
}

func (s *memSink) joined(stream string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var b strings.Builder
	for _, e := range s.entries {
		if e.stream == stream {
			b.WriteString(e.content)
		}
	}
	return b.String()
}

func echoArgv(t *testing.T, text string) []string {
	t.Helper()
	if runtime.GOOS == "windows" {
		// cmd /c echo 不经 shell 元字符（文本无特殊字符）；直接起进程语义一致。
		return []string{"cmd", "/c", "echo " + text}
	}
	return []string{"echo", text}
}

func TestRunCommandCapturesStdout(t *testing.T) {
	sink := &memSink{}
	result := RunCommand(context.Background(), echoArgv(t, "hello-agent"), 10, "", sink)
	if result.Err != nil {
		t.Fatal(result.Err)
	}
	if result.ExitCode != 0 {
		t.Fatalf("expected exit 0, got %d", result.ExitCode)
	}
	if !strings.Contains(sink.joined("stdout"), "hello-agent") {
		t.Fatalf("stdout not captured: %q", sink.joined("stdout"))
	}
}

func failArgv(t *testing.T) []string {
	t.Helper()
	if runtime.GOOS == "windows" {
		return []string{"cmd", "/c", "exit 3"}
	}
	return []string{"sh", "-c", "exit 3"}
}

func TestRunCommandNonZeroExit(t *testing.T) {
	sink := &memSink{}
	result := RunCommand(context.Background(), failArgv(t), 10, "", sink)
	if result.ExitCode != 3 {
		t.Fatalf("expected exit 3, got %d (err=%v)", result.ExitCode, result.Err)
	}
}

func sleepArgv(t *testing.T, seconds string) []string {
	t.Helper()
	if runtime.GOOS == "windows" {
		return []string{"cmd", "/c", "ping -n " + seconds + " 127.0.0.1 >nul"}
	}
	return []string{"sleep", seconds}
}

func TestRunCommandTimeoutKills(t *testing.T) {
	sink := &memSink{}
	start := time.Now()
	var result ExecResult
	if runtime.GOOS == "windows" {
		t.Skip("windows ping 计时语义不稳定，超时路径在 linux 目标平台覆盖")
	}
	result = RunCommand(context.Background(), sleepArgv(t, "30"), 1, "", sink)
	if !result.TimedOut {
		t.Fatalf("expected timeout, got %+v", result)
	}
	if time.Since(start) > 5*time.Second {
		t.Fatal("timeout kill took too long")
	}
	_ = result
}

func TestRunCommandEmptyArgv(t *testing.T) {
	result := RunCommand(context.Background(), nil, 10, "", &memSink{})
	if result.Err == nil {
		t.Fatal("expected empty argv error")
	}
}

func TestPumpStreamTruncatesAt64KB(t *testing.T) {
	sink := &memSink{}
	big := strings.Repeat("x", MaxStreamBytes+10*1024)
	pumpStream(strings.NewReader(big), "stdout", sink)
	joined := sink.joined("stdout")
	// 截断后内容不应显著超过 64KB（允许末尾截断标记开销）。
	if len(joined) > MaxStreamBytes+1024 {
		t.Fatalf("expected truncation near 64KB, got %d bytes", len(joined))
	}
	hasTruncatedMark := false
	sink.mu.Lock()
	for _, e := range sink.entries {
		if e.truncated {
			hasTruncatedMark = true
		}
	}
	sink.mu.Unlock()
	if !hasTruncatedMark {
		t.Fatal("truncated flag must be marked")
	}
}

func TestResolveWorkDirWhitelist(t *testing.T) {
	agent := NewAgent(Config{AllowedWorkDirs: []string{"/opt/ops", "/tmp/ops"}}, nil)
	got, err := agent.resolveWorkDir("")
	if err != nil || got != "" {
		t.Fatalf("empty workdir must pass through, got %q err=%v", got, err)
	}
	got, err = agent.resolveWorkDir("/opt/ops")
	if err != nil || got != "/opt/ops" {
		t.Fatalf("whitelisted dir must pass, got %q err=%v", got, err)
	}
	if _, err = agent.resolveWorkDir("/etc"); err == nil {
		t.Fatal("non-whitelisted dir must be rejected")
	}
}

func TestResolveWorkDirEmptyWhitelistRejectsExplicit(t *testing.T) {
	agent := NewAgent(Config{}, nil)
	if _, err := agent.resolveWorkDir("/tmp"); err == nil {
		t.Fatal("explicit dir must be rejected when whitelist empty")
	}
}

func TestTokenFileRoundTrip(t *testing.T) {
	path := t.TempDir() + "/token.json"
	state := tokenState{AgentID: "a1", MediumID: "m1", AgentToken: "secret"}
	if err := saveTokenFile(path, state); err != nil {
		t.Fatal(err)
	}
	loaded, err := loadTokenFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.AgentToken != "secret" || loaded.AgentID != "a1" {
		t.Fatalf("round trip mismatch: %+v", loaded)
	}
}

func TestRunSendsInitialHeartbeatBeforeFirstLease(t *testing.T) {
	tokenPath := filepath.Join(t.TempDir(), "agent-token.json")
	if err := saveTokenFile(tokenPath, tokenState{AgentID: "agent-1", MediumID: "med-1", AgentToken: "secret"}); err != nil {
		t.Fatal(err)
	}

	var heartbeats atomic.Int32
	var leaseBeforeHeartbeat atomic.Bool
	leaseSeen := make(chan struct{})
	var leaseSeenOnce sync.Once
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/heartbeat"):
			heartbeats.Add(1)
			writeEnvelope(t, w, "OK", "ok", http.StatusOK)
		case strings.HasSuffix(r.URL.Path, "/lease"):
			if heartbeats.Load() == 0 {
				leaseBeforeHeartbeat.Store(true)
			}
			writeEnvelope(t, w, "OK", "ok", http.StatusOK)
			leaseSeenOnce.Do(func() { close(leaseSeen) })
		default:
			writeEnvelope(t, w, "NOT_FOUND", "not found", http.StatusNotFound)
		}
	}))
	defer srv.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	agent := NewAgent(Config{
		ServerURL: srv.URL, TokenFile: tokenPath,
		HeartbeatInterval: time.Hour, LeaseInterval: time.Millisecond,
	}, log.New(io.Discard, "", 0))
	runDone := make(chan error, 1)
	go func() { runDone <- agent.Run(ctx) }()

	select {
	case <-leaseSeen:
		cancel()
	case <-time.After(5 * time.Second):
		t.Fatal("agent did not attempt first lease")
	}
	select {
	case err := <-runDone:
		if err != nil {
			t.Fatalf("run agent: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("agent did not stop after cancel")
	}
	if leaseBeforeHeartbeat.Load() {
		t.Fatal("first lease raced ahead of the initial heartbeat")
	}
	if got := heartbeats.Load(); got != 1 {
		t.Fatalf("expected exactly one initial heartbeat with hour-long ticker, got %d", got)
	}
}
