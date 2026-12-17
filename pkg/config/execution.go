package config

import (
	"fmt"
	"strings"
	"time"
)

// ExecutionConfig Execution 模块运行参数（含执行代理）。
type ExecutionConfig struct {
	AgentRegisterToken string `mapstructure:"agent_register_token"`
	LeaseTTLSeconds    int    `mapstructure:"lease_ttl_seconds"`
	// LeaseMaxLifetimeSeconds 批次 J3：租约自 created_at 起算的最大生存期（续租上限），
	// 防止心跳正常但命令卡死的 agent 无限持约挤占崩溃恢复语义；默认 86400（24h）。
	LeaseMaxLifetimeSeconds int `mapstructure:"lease_max_lifetime_seconds"`
	// AgentOfflineAfterSeconds 心跳超时判定 offline 的阈值（生命周期 worker）。
	AgentOfflineAfterSeconds int `mapstructure:"agent_offline_after_seconds"`
	// LifecycleWorkerEnabled 心跳超时/租约回收 worker 开关；Load 默认 true（单实例开箱可用），显式 false 关闭。
	LifecycleWorkerEnabled bool `mapstructure:"lifecycle_worker_enabled"`
	// LifecycleScanIntervalSeconds worker 扫描间隔。
	LifecycleScanIntervalSeconds int `mapstructure:"lifecycle_scan_interval_seconds"`
	// CloudRunWorkerEnabled 批次 9：cloud_run_command 平台直连 worker 开关；
	// Load 默认 true（单实例开箱可用），显式 false 关闭。
	CloudRunWorkerEnabled bool `mapstructure:"cloudrun_worker_enabled"`
	// CloudRunScanIntervalSeconds cloudrun worker 扫描间隔。
	CloudRunScanIntervalSeconds int `mapstructure:"cloudrun_scan_interval_seconds"`
	// KubeExecWorkerEnabled kubernetes_pod 平台直连 worker 开关（批次 11；Load 默认 true，显式 false 关闭）。
	KubeExecWorkerEnabled bool `mapstructure:"kubeexec_worker_enabled"`
	// KubeExecScanIntervalSeconds kubeexec worker 扫描间隔。
	KubeExecScanIntervalSeconds int `mapstructure:"kubeexec_scan_interval_seconds"`
	// DBExecWorkerEnabled database_readonly 平台直连 worker 开关（批次 12；Load 默认 true，显式 false 关闭）。
	DBExecWorkerEnabled bool `mapstructure:"dbexec_worker_enabled"`
	// DBExecScanIntervalSeconds dbexec worker 扫描间隔。
	DBExecScanIntervalSeconds int `mapstructure:"dbexec_scan_interval_seconds"`
}

var weakAgentRegisterTokens = []string{
	"dev-agent-register-token",
	"agent-register-token",
	"changeme",
	"change-me",
	"secret",
	"password",
}

func validateExecutionConfig(cfg ExecutionConfig, env string) error {
	if env != "prod" {
		return nil
	}
	return ValidateAgentRegisterToken(cfg.AgentRegisterToken, env)
}

// ValidateAgentRegisterToken 校验执行代理注册令牌；prod 必填且须达到与 JWT 相近的熵要求。
func ValidateAgentRegisterToken(token, env string) error {
	token = strings.TrimSpace(token)
	if token == "" {
		if env == "prod" {
			return fmt.Errorf("execution.agent_register_token must be set in prod")
		}
		return nil
	}
	if env == "dev" || env == "test" {
		return nil
	}
	normalized := strings.ToLower(token)
	for _, weak := range weakAgentRegisterTokens {
		if normalized == strings.ToLower(weak) {
			return fmt.Errorf("execution.agent_register_token is a known weak or placeholder value (env=%q)", env)
		}
	}
	if len(token) < minJWTSecretLenNonDev {
		return fmt.Errorf("execution.agent_register_token too short (>=32 bytes required for env=%q)", env)
	}
	if uniqueRunes(token) < minJWTSecretUnique {
		return fmt.Errorf("execution.agent_register_token lacks character diversity (env=%q)", env)
	}
	if maxRepeatRun(token) > maxJWTSecretRepeatRun {
		return fmt.Errorf("execution.agent_register_token contains excessive repeated characters (env=%q)", env)
	}
	entropy := shannonEntropy(token)
	classes := countCharClasses(token)
	if classes < 3 && entropy < minJWTSecretEntropy+0.7 {
		return fmt.Errorf("execution.agent_register_token must include more character classes or higher entropy (env=%q)", env)
	}
	if entropy < minJWTSecretEntropy {
		return fmt.Errorf("execution.agent_register_token entropy too low (env=%q)", env)
	}
	return nil
}

func (c ExecutionConfig) LeaseTTLSecondsOrDefault() int {
	if c.LeaseTTLSeconds <= 0 {
		return 300
	}
	return c.LeaseTTLSeconds
}

// LeaseMaxLifetime 租约最大生存期；默认 24 小时。
func (c ExecutionConfig) LeaseMaxLifetime() time.Duration {
	if c.LeaseMaxLifetimeSeconds <= 0 {
		return 24 * time.Hour
	}
	return time.Duration(c.LeaseMaxLifetimeSeconds) * time.Second
}

// AgentOfflineAfter 心跳超时阈值；默认 180 秒。
func (c ExecutionConfig) AgentOfflineAfter() time.Duration {
	if c.AgentOfflineAfterSeconds <= 0 {
		return 180 * time.Second
	}
	return time.Duration(c.AgentOfflineAfterSeconds) * time.Second
}

// LifecycleScanInterval worker 扫描间隔；默认 60 秒。
func (c ExecutionConfig) LifecycleScanInterval() time.Duration {
	if c.LifecycleScanIntervalSeconds <= 0 {
		return 60 * time.Second
	}
	return time.Duration(c.LifecycleScanIntervalSeconds) * time.Second
}

// CloudRunScanInterval cloudrun worker 扫描间隔；默认 15 秒。
func (c ExecutionConfig) CloudRunScanInterval() time.Duration {
	if c.CloudRunScanIntervalSeconds <= 0 {
		return 15 * time.Second
	}
	return time.Duration(c.CloudRunScanIntervalSeconds) * time.Second
}

// KubeExecScanInterval kubeexec worker 扫描间隔；默认 15 秒。
func (c ExecutionConfig) KubeExecScanInterval() time.Duration {
	if c.KubeExecScanIntervalSeconds <= 0 {
		return 15 * time.Second
	}
	return time.Duration(c.KubeExecScanIntervalSeconds) * time.Second
}

// DBExecScanInterval dbexec worker 扫描间隔；默认 15 秒。
func (c ExecutionConfig) DBExecScanInterval() time.Duration {
	if c.DBExecScanIntervalSeconds <= 0 {
		return 15 * time.Second
	}
	return time.Duration(c.DBExecScanIntervalSeconds) * time.Second
}

func (c ExecutionConfig) AgentRegisterTokenOrDefault(env string) string {
	if c.AgentRegisterToken != "" {
		return c.AgentRegisterToken
	}
	if env == "dev" || env == "test" {
		return "dev-agent-register-token"
	}
	return ""
}
