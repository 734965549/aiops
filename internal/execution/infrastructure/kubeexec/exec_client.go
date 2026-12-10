package kubeexec

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/execution/application"
	"github.com/gorilla/websocket"
)

// exec_client.go k8s pod exec WebSocket 客户端——v4.channel.k8s.io 信道复用协议。
//
// 协议钉扎（勿退化）：
//   - binary 帧首字节=信道号：0 stdin / 1 stdout / 2 stderr / 3 error-status / 4 resize(v4)
//   - stdin=false 参数声明后服务端不期待信道 0 写入；本实现永不写帧
//   - 命令终止后服务端先发信道 3 Status JSON 再关闭连接
//   - 信道 3 Status：status=Success → exit 0；status=Failure 且 details.causes
//     含 reason=ExitCode → message 为退出码十进制字符串

// Client pod exec 客户端——实现 application.KubeExecClient。
type Client struct{}

var _ application.KubeExecClient = (*Client)(nil)

func NewClient() *Client { return &Client{} }

// ExecInPod 在目标容器执行 argv 并阻塞至终态。
// ctx 取消/超时即断开连接返回 KubeExecErrTimeout——断开后命令在 pod 内
// 仍可能继续运行（k8s exec 无服务端取消语义），如实登记契约。
func (c *Client) ExecInPod(ctx context.Context, creds *application.KubeClusterCredentials, target application.KubeExecTarget, onOutput application.KubeOutputHandler) (*application.KubeExecResult, error) {
	if creds == nil || creds.Server == "" {
		return nil, errors.New("cluster credentials required")
	}
	if target.Namespace == "" || target.Pod == "" || len(target.Argv) == 0 {
		return nil, errors.New("namespace/pod/argv required")
	}
	wsURL, err := buildExecURL(creds.Server, target)
	if err != nil {
		return nil, err
	}

	dialer := &websocket.Dialer{
		TLSClientConfig:  creds.TLSConfig,
		Subprotocols:     []string{"v4.channel.k8s.io"},
		HandshakeTimeout: 15 * time.Second,
	}
	header := http.Header{}
	if creds.BearerToken != "" {
		header.Set("Authorization", "Bearer "+creds.BearerToken)
	} else if creds.Username != "" {
		header.Set("Authorization", "Basic "+basicAuthHeader(creds.Username, creds.Password))
	}

	conn, resp, err := dialer.DialContext(ctx, wsURL, header)
	if err != nil {
		code := 0
		if resp != nil {
			code = resp.StatusCode
		}
		return nil, &application.KubeExecError{Kind: application.KubeExecErrHandshake, StatusCode: code,
			Message: fmt.Sprintf("exec handshake failed: %v (http %d)", err, code)}
	}
	defer conn.Close()

	// ctx 监听：取消即关连——读循环随之解封。
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			_ = conn.WriteControl(websocket.CloseMessage,
				websocket.FormatCloseMessage(websocket.CloseNormalClosure, "context done"), time.Now().Add(time.Second))
			conn.Close()
		case <-done:
		}
	}()

	var statusPayload []byte
	for {
		msgType, payload, readErr := conn.ReadMessage()
		if readErr != nil {
			if ctx.Err() != nil {
				return nil, &application.KubeExecError{Kind: application.KubeExecErrTimeout, Message: "exec stream aborted: " + ctx.Err().Error()}
			}
			// 正常关闭在状态帧之后到达——以状态帧为准结算。
			if statusPayload != nil {
				break
			}
			if websocket.IsCloseError(readErr, websocket.CloseNormalClosure, websocket.CloseGoingAway) {
				return nil, &application.KubeExecError{Kind: application.KubeExecErrStream, Message: "stream closed without terminal status frame"}
			}
			return nil, &application.KubeExecError{Kind: application.KubeExecErrStream, Message: "stream read failed: " + readErr.Error()}
		}
		if msgType != websocket.BinaryMessage || len(payload) == 0 {
			continue
		}
		channel, data := payload[0], payload[1:]
		switch channel {
		case 1:
			if len(data) > 0 && onOutput != nil {
				onOutput("stdout", data)
			}
		case 2:
			if len(data) > 0 && onOutput != nil {
				onOutput("stderr", data)
			}
		case 3:
			statusPayload = append(statusPayload, data...)
		default:
			// 信道 0/4 不消费——stdin 永不分配，resize 无 tty 语义。
		}
	}

	return parseTerminalStatus(statusPayload)
}

// buildExecURL 组装 wss exec 端点——command 逐元素重复参数（argv 语义不经 shell）。
func buildExecURL(server string, target application.KubeExecTarget) (string, error) {
	server = strings.TrimRight(strings.TrimSpace(server), "/")
	if !strings.HasPrefix(server, "https://") && !strings.HasPrefix(server, "http://") {
		return "", fmt.Errorf("unsupported server scheme: %s", server)
	}
	wsBase := "wss://" + strings.TrimPrefix(server, "https://")
	if strings.HasPrefix(server, "http://") {
		wsBase = "ws://" + strings.TrimPrefix(server, "http://")
	}
	u, err := url.Parse(wsBase + "/api/v1/namespaces/" + url.PathEscape(target.Namespace) +
		"/pods/" + url.PathEscape(target.Pod) + "/exec")
	if err != nil {
		return "", fmt.Errorf("build exec url failed: %w", err)
	}
	q := u.Query()
	for _, arg := range target.Argv {
		q.Add("command", arg)
	}
	if target.Container != "" {
		q.Set("container", target.Container)
	}
	q.Set("stdin", "false")
	q.Set("stdout", "true")
	q.Set("stderr", "true")
	q.Set("tty", "false")
	u.RawQuery = q.Encode()
	return u.String(), nil
}

// k8sStatus 信道 3 Status 对象（仅声明消费字段）。
type k8sStatus struct {
	Status  string `json:"status"`
	Message string `json:"message"`
	Reason  string `json:"reason"`
	Details struct {
		Causes []struct {
			Reason  string `json:"reason"`
			Message string `json:"message"`
		} `json:"causes"`
	} `json:"details"`
}

func parseTerminalStatus(payload []byte) (*application.KubeExecResult, error) {
	if len(payload) == 0 {
		return nil, &application.KubeExecError{Kind: application.KubeExecErrProtocol, Message: "terminal status frame empty"}
	}
	var st k8sStatus
	if err := json.Unmarshal(payload, &st); err != nil {
		return nil, &application.KubeExecError{Kind: application.KubeExecErrProtocol, Message: "terminal status decode failed: " + err.Error()}
	}
	if st.Status == "Success" {
		return &application.KubeExecResult{ExitCode: 0, ServerMessage: st.Message}, nil
	}
	exitCode := 1
	for _, cause := range st.Details.Causes {
		if cause.Reason == "ExitCode" {
			if n, err := strconv.Atoi(cause.Message); err == nil {
				exitCode = n
			}
		}
	}
	return &application.KubeExecResult{ExitCode: exitCode, ServerMessage: st.Message}, nil
}

func basicAuthHeader(username, password string) string {
	// RFC 7617：user:pass base64。
	return base64.StdEncoding.EncodeToString([]byte(username + ":" + password))
}
