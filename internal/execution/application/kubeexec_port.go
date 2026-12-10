package application

import (
	"context"
	"crypto/tls"
)

// kubeexec_port.go 批次 11：kubernetes_pod 平台直连执行的应用层端口。
// 实现位于 internal/execution/infrastructure/kubeexec（手写 WebSocket exec 协议）。
// 与 cloudrun_port 同范式——端口类型全在本层定义，infrastructure 实现并直接复用这些类型。

// KubeClusterCredentials kubeconfig 解析后的集群连接材料。
// 凭据明文（token/password/私钥经 TLSConfig）仅内存瞬态，禁止入日志/审计/步骤 output。
type KubeClusterCredentials struct {
	Server           string
	TLSConfig        *tls.Config
	BearerToken      string
	Username         string
	Password         string
	DefaultNamespace string // kubeconfig context 声明的默认 namespace；任务参数 namespace 优先
}

// KubeExecTarget pod exec 目标定位。
type KubeExecTarget struct {
	Namespace string
	Pod       string
	Container string // 空=单容器 pod 由服务端默认；多容器 pod 缺省即失败（fail-closed）
	Argv      []string
}

// KubeExecResult 执行终态。
type KubeExecResult struct {
	ExitCode int
	// ServerMessage 信道 3 Status.message——失败时含 k8s 侧原因（如 OOM/权限）。
	ServerMessage string
}

// KubeExecErrorKind 错误分类——worker 据此写失败语义。
type KubeExecErrorKind string

const (
	KubeExecErrHandshake KubeExecErrorKind = "handshake" // 拨号/握手失败（含 401/403/404）
	KubeExecErrStream    KubeExecErrorKind = "stream"    // 流中途异常（pod 死亡/网络中断）
	KubeExecErrTimeout   KubeExecErrorKind = "timeout"   // ctx 超时主动断开
	KubeExecErrProtocol  KubeExecErrorKind = "protocol"  // 帧协议异常
)

// KubeExecError 分类执行错误。
type KubeExecError struct {
	Kind       KubeExecErrorKind
	StatusCode int // 握手失败时的 HTTP 状态码（0=非 HTTP 层失败）
	Message    string
}

func (e *KubeExecError) Error() string { return e.Message }

// KubeOutputHandler 输出帧回调——stream 为 "stdout"/"stderr"。
// 实现方负责脱敏与落盘；客户端不缓存输出（流式直通）。
type KubeOutputHandler func(stream string, data []byte)

// KubeExecClient pod exec 执行抽象。
// 实现语义：阻塞至流终态/超时/断流；ctx 取消即断连（k8s 无服务端取消语义，
// 断开后命令在 pod 内可能继续运行——孤儿执行如实登记）。
type KubeExecClient interface {
	ExecInPod(ctx context.Context, creds *KubeClusterCredentials, target KubeExecTarget, onOutput KubeOutputHandler) (*KubeExecResult, error)
}

// KubeCredentialResolver 按 integration 账号解析 kubeconfig 连接材料。
// 实现复用 integration 账号/凭据/Vault 链；kubeconfig 明文仅内存瞬态。
type KubeCredentialResolver interface {
	ResolveKubeconfig(ctx context.Context, accountID string) (*KubeClusterCredentials, error)
}
