// cmd/agent 独立执行代理：在目标介体（jumpbox/target_host）上注册到控制面，
// 轮询租约并本地执行受控命令。安全模型见 ops/execution-agent-contract.md §6。
package main

import (
	"context"
	"flag"
	"log"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/734965549/aiops/internal/agentruntime"
)

func main() {
	var (
		serverURL         = flag.String("server", envOr("AIOPS_SERVER", "http://127.0.0.1:8080"), "控制面 API 地址")
		agentID           = flag.String("agent-id", envOr("AIOPS_AGENT_ID", ""), "代理 ID（留空由服务端生成并持久化到 token 文件）")
		mediumID          = flag.String("medium-id", envOr("AIOPS_AGENT_MEDIUM_ID", ""), "介体 ID（首次注册必填）")
		registerToken     = flag.String("register-token", envOr("AIOPS_AGENT_REGISTER_TOKEN", ""), "静态注册令牌（亦可用环境变量）")
		tokenFile         = flag.String("token-file", envOr("AIOPS_AGENT_TOKEN_FILE", "agent-token.json"), "token 持久化文件（0600）")
		version           = flag.String("version", "0.1.0", "代理版本号")
		capabilities      = flag.String("capabilities", "linux.command.readonly", "能力标签（逗号分隔）")
		heartbeatInterval = flag.Duration("heartbeat-interval", 15*time.Second, "心跳间隔")
		leaseInterval     = flag.Duration("lease-interval", 5*time.Second, "租约轮询间隔")
		dryRun            = flag.Bool("dry-run", false, "演练模式：不真实执行命令，回报模拟结果")
		allowedWorkDirs   = flag.String("allowed-workdirs", "", "允许的工作目录白名单（逗号分隔；空=仅允许命令未指定目录）")
	)
	flag.Parse()

	logger := log.New(os.Stdout, "[agent] ", log.LstdFlags)
	cfg := agentruntime.Config{
		ServerURL:         *serverURL,
		AgentID:           *agentID,
		MediumID:          *mediumID,
		RegisterToken:     *registerToken,
		TokenFile:         *tokenFile,
		Version:           *version,
		Capabilities:      splitCSV(*capabilities),
		HeartbeatInterval: *heartbeatInterval,
		LeaseInterval:     *leaseInterval,
		DryRun:            *dryRun,
		AllowedWorkDirs:   splitCSV(*allowedWorkDirs),
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	agent := agentruntime.NewAgent(cfg, logger)
	if err := agent.Run(ctx); err != nil {
		logger.Fatalf("fatal: %v", err)
	}
	logger.Printf("shutdown complete")
}

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func splitCSV(raw string) []string {
	out := []string{}
	for _, part := range strings.Split(raw, ",") {
		if v := strings.TrimSpace(part); v != "" {
			out = append(out, v)
		}
	}
	return out
}
