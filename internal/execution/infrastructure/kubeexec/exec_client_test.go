package kubeexec

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/execution/application"
	"github.com/gorilla/websocket"
)

// fakeK8sScript 描述 fake API server 的帧脚本。
type fakeK8sScript struct {
	stdout     []string
	stderr     []string
	statusJSON string
	closeFirst bool // 不发状态帧直接关闭（pod 死亡语义）
}

// fakeK8sExecServer 模拟 k8s exec 端点：升级 WebSocket 后按脚本发帧。
func fakeK8sExecServer(t *testing.T, script fakeK8sScript, assertFn func(r *http.Request)) (*httptest.Server, *sync.WaitGroup) {
	t.Helper()
	upgrader := websocket.Upgrader{Subprotocols: []string{"v4.channel.k8s.io"}}
	var wg sync.WaitGroup
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if assertFn != nil {
			assertFn(r)
		}
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			t.Errorf("upgrade: %v", err)
			return
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer conn.Close()
			frame := func(channel byte, data string) {
				payload := append([]byte{channel}, []byte(data)...)
				_ = conn.WriteMessage(websocket.BinaryMessage, payload)
			}
			for _, line := range script.stdout {
				frame(1, line)
			}
			for _, line := range script.stderr {
				frame(2, line)
			}
			if script.closeFirst {
				_ = conn.WriteMessage(websocket.CloseMessage,
					websocket.FormatCloseMessage(websocket.CloseNormalClosure, "bye"))
				return
			}
			if script.statusJSON != "" {
				frame(3, script.statusJSON)
			}
			_ = conn.WriteMessage(websocket.CloseMessage,
				websocket.FormatCloseMessage(websocket.CloseNormalClosure, "bye"))
			time.Sleep(20 * time.Millisecond)
		}()
	}))
	return srv, &wg
}

func credsForHTTP(server string) *application.KubeClusterCredentials {
	return &application.KubeClusterCredentials{Server: server, BearerToken: "test-token"}
}

func successStatus() string {
	st := map[string]any{"metadata": map[string]any{}, "status": "Success"}
	raw, _ := json.Marshal(st)
	return string(raw)
}

func failureStatus(exitCode string) string {
	st := map[string]any{
		"metadata": map[string]any{}, "status": "Failure",
		"message": "command terminated with non-zero exit code",
		"reason":  "NonZeroExitCode",
		"details": map[string]any{"causes": []map[string]string{
			{"reason": "ExitCode", "message": exitCode},
		}},
	}
	raw, _ := json.Marshal(st)
	return string(raw)
}

func TestExecHappyPathExitZero(t *testing.T) {
	srv, wg := fakeK8sExecServer(t, fakeK8sScript{
		stdout: []string{"hello\n", "world\n"}, stderr: []string{"warn\n"},
		statusJSON: successStatus(),
	}, func(r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer test-token" {
			t.Errorf("bearer header missing: %q", got)
		}
		q := r.URL.Query()
		if q.Get("stdin") != "false" || q.Get("stdout") != "true" || q.Get("tty") != "false" {
			t.Errorf("stream params wrong: %v", q)
		}
		cmds := q["command"]
		if len(cmds) != 2 || cmds[0] != "echo" || cmds[1] != "hi" {
			t.Errorf("argv must map to repeated command params: %v", cmds)
		}
		if q.Get("container") != "app" {
			t.Errorf("container param missing")
		}
		if !strings.Contains(r.URL.Path, "/api/v1/namespaces/ops/pods/pod-1/exec") {
			t.Errorf("path wrong: %s", r.URL.Path)
		}
	})
	defer srv.Close()

	var out, errOut strings.Builder
	res, err := NewClient().ExecInPod(context.Background(), credsForHTTP(srv.URL), application.KubeExecTarget{
		Namespace: "ops", Pod: "pod-1", Container: "app", Argv: []string{"echo", "hi"},
	}, func(stream string, data []byte) {
		if stream == "stdout" {
			out.Write(data)
		} else {
			errOut.Write(data)
		}
	})
	wg.Wait()
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	if res.ExitCode != 0 {
		t.Fatalf("expected exit 0, got %d", res.ExitCode)
	}
	if out.String() != "hello\nworld\n" {
		t.Fatalf("stdout mismatch: %q", out.String())
	}
	if errOut.String() != "warn\n" {
		t.Fatalf("stderr mismatch: %q", errOut.String())
	}
}

func TestExecNonZeroExitParsedFromCauses(t *testing.T) {
	srv, _ := fakeK8sExecServer(t, fakeK8sScript{statusJSON: failureStatus("3")}, nil)
	defer srv.Close()
	res, err := NewClient().ExecInPod(context.Background(), credsForHTTP(srv.URL), application.KubeExecTarget{
		Namespace: "ops", Pod: "pod-1", Argv: []string{"false"},
	}, nil)
	if err != nil {
		t.Fatalf("non-zero exit is not an exec error: %v", err)
	}
	if res.ExitCode != 3 {
		t.Fatalf("expected exit 3, got %d", res.ExitCode)
	}
	if res.ServerMessage == "" {
		t.Fatal("server message should capture failure reason")
	}
}

func TestExecStreamBreakWithoutStatus(t *testing.T) {
	srv, _ := fakeK8sExecServer(t, fakeK8sScript{stdout: []string{"partial\n"}, closeFirst: true}, nil)
	defer srv.Close()
	_, err := NewClient().ExecInPod(context.Background(), credsForHTTP(srv.URL), application.KubeExecTarget{
		Namespace: "ops", Pod: "pod-1", Argv: []string{"x"},
	}, nil)
	execErr, ok := err.(*application.KubeExecError)
	if !ok {
		t.Fatalf("expected KubeExecError, got %T: %v", err, err)
	}
	if execErr.Kind != application.KubeExecErrStream {
		t.Fatalf("pod-death semantics must be stream error, got %s", execErr.Kind)
	}
}

func TestExecHandshakeFailureClassified(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	defer srv.Close()
	_, err := NewClient().ExecInPod(context.Background(), credsForHTTP(srv.URL), application.KubeExecTarget{
		Namespace: "ops", Pod: "pod-1", Argv: []string{"x"},
	}, nil)
	execErr, ok := err.(*application.KubeExecError)
	if !ok || execErr.Kind != application.KubeExecErrHandshake {
		t.Fatalf("expected handshake error, got %T: %v", err, err)
	}
	if execErr.StatusCode != http.StatusForbidden {
		t.Fatalf("status code must propagate for RBAC diagnosis, got %d", execErr.StatusCode)
	}
}

func TestExecContextTimeout(t *testing.T) {
	// 服务端升级后静默挂起——永不发帧。
	upgrader := websocket.Upgrader{Subprotocols: []string{"v4.channel.k8s.io"}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		time.Sleep(5 * time.Second)
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	_, err := NewClient().ExecInPod(ctx, credsForHTTP(srv.URL), application.KubeExecTarget{
		Namespace: "ops", Pod: "pod-1", Argv: []string{"sleep", "10"},
	}, nil)
	execErr, ok := err.(*application.KubeExecError)
	if !ok || execErr.Kind != application.KubeExecErrTimeout {
		t.Fatalf("expected timeout classification, got %T: %v", err, err)
	}
}
