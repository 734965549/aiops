package agentruntime

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// rotationControlPlane 模拟控制面：注册/心跳按脚本响应。
func rotationControlPlane(t *testing.T, rotatedToken string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		data := map[string]any{"agent_id": "agent-1", "medium_id": "med-1", "status": "online"}
		if strings.Contains(r.URL.Path, "/heartbeat") && rotatedToken != "" {
			data["rotated_token"] = rotatedToken
			data["token_expires_at"] = 1799999999
		}
		raw, _ := json.Marshal(map[string]any{
			"code": "OK", "message": "ok", "trace_id": "t-1", "data": data,
		})
		w.Write(raw)
	}))
}

func TestHeartbeatParsesRotationResponse(t *testing.T) {
	srv := rotationControlPlane(t, "agt_rotated_new")
	defer srv.Close()

	c := NewClient(srv.URL, "agent-1", "med-1", "0.1.0")
	c.SetAgentToken("agt_original")
	resp, err := c.Heartbeat(context.Background(), 0, 1)
	if err != nil {
		t.Fatalf("heartbeat: %v", err)
	}
	if resp.RotatedToken != "agt_rotated_new" {
		t.Fatalf("expected rotated token, got %q", resp.RotatedToken)
	}
	if resp.TokenExpiresAt != 1799999999 {
		t.Fatalf("expected expires_at, got %d", resp.TokenExpiresAt)
	}
}

func TestApplyRotatedTokenPersistsBeforeMemorySwitch(t *testing.T) {
	dir := t.TempDir()
	tokenPath := filepath.Join(dir, "agent-token.json")

	var logBuf strings.Builder
	agent := NewAgent(Config{TokenFile: tokenPath}, log.New(&logBuf, "", 0))
	agent.client.SetAgentToken("agt_original")
	agent.client.AgentID = "agent-1"
	agent.client.MediumID = "med-1"

	agent.applyRotatedToken(&HeartbeatResponse{RotatedToken: "agt_rotated_new", TokenExpiresAt: 1799999999})

	// 内存已切换。
	if got := agent.client.currentToken(); got != "agt_rotated_new" {
		t.Fatalf("memory token not switched: %q", got)
	}
	// 文件已持久化。
	state, err := loadTokenFile(tokenPath)
	if err != nil {
		t.Fatalf("load token file: %v", err)
	}
	if state.AgentToken != "agt_rotated_new" {
		t.Fatalf("file token not rotated: %q", state.AgentToken)
	}
	if state.AgentID != "agent-1" || state.MediumID != "med-1" {
		t.Fatal("agent/medium identity must survive rotation")
	}
	// 无临时文件残留。
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".agent-token-") {
			t.Fatalf("temp file residue: %s", e.Name())
		}
	}
	// 0600 权限（Linux 语义）。
	if runtime.GOOS != "windows" {
		info, _ := os.Stat(tokenPath)
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("expected 0600, got %o", info.Mode().Perm())
		}
	}
	// 明文 token 永不入日志。
	if strings.Contains(logBuf.String(), "agt_rotated_new") {
		t.Fatal("rotated token plaintext must never enter logs")
	}
	if !strings.Contains(logBuf.String(), "token rotated") {
		t.Fatal("rotation event should be logged (without plaintext)")
	}
}

func TestApplyRotatedTokenPersistFailureKeepsMemoryToken(t *testing.T) {
	// 目录不存在且不可创建（文件占位冲突）→ 持久化失败 → 内存不切换。
	dir := t.TempDir()
	blocker := filepath.Join(dir, "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	tokenPath := filepath.Join(blocker, "agent-token.json") // blocker 是文件不是目录

	var logBuf strings.Builder
	agent := NewAgent(Config{TokenFile: tokenPath}, log.New(&logBuf, "", 0))
	agent.client.SetAgentToken("agt_original")
	agent.client.AgentID = "agent-1"
	agent.client.MediumID = "med-1"

	agent.applyRotatedToken(&HeartbeatResponse{RotatedToken: "agt_rotated_new", TokenExpiresAt: 1799999999})

	if got := agent.client.currentToken(); got != "agt_original" {
		t.Fatalf("persist failure must not switch memory token, got %q", got)
	}
	if !strings.Contains(logBuf.String(), "persist failed") {
		t.Fatal("persist failure should be logged for ops visibility")
	}
}

func TestConcurrentTokenAccessNoRace(t *testing.T) {
	// bearer 读与 SetAgentToken 写并发——go test -race 下验证互斥。
	c := NewClient("http://127.0.0.1", "agent-1", "med-1", "0.1.0")
	done := make(chan struct{})
	go func() {
		for i := 0; i < 200; i++ {
			c.SetAgentToken("agt_w")
		}
		close(done)
	}()
	for i := 0; i < 200; i++ {
		_ = c.bearer()
	}
	<-done
}
