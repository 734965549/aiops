package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLoadReadsRedisPasswordFromEnv(t *testing.T) {
	t.Setenv("AIOPS_REDIS__ADDR", "10.51.2.220:6379")
	t.Setenv("AIOPS_REDIS__USERNAME", "default")
	t.Setenv("AIOPS_REDIS__PASSWORD", "ubTKSLICMXs=")
	t.Setenv("AIOPS_REDIS__DB", "2")
	t.Setenv("AIOPS_REDIS__REQUIRED", "true")

	c, err := Load("")
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	if c.Redis.Addr != "10.51.2.220:6379" {
		t.Fatalf("unexpected redis addr: %q", c.Redis.Addr)
	}
	if c.Redis.Username != "default" {
		t.Fatalf("unexpected redis username: %q", c.Redis.Username)
	}
	if c.Redis.Password != "ubTKSLICMXs=" {
		t.Fatalf("unexpected redis password: %q", c.Redis.Password)
	}
	if c.Redis.DB != 2 {
		t.Fatalf("unexpected redis db: %d", c.Redis.DB)
	}
	if !c.Redis.Required {
		t.Fatal("expected redis.required from env")
	}
}

func TestConfigValidateAIExample(t *testing.T) {
	c := &Config{
		App:         AppConfig{Env: "dev"},
		Server:      ServerConfig{Port: 8080},
		Database:    DatabaseConfig{Host: "127.0.0.1", Name: "aiops"},
		Auth:        AuthConfig{JWTSecret: DefaultJWTSecretPlaceholder},
		Integration: devIntegrationConfig(),
		AI:          AIConfig{Providers: []AIProviderConfig{{ID: "demo-http-a", Name: "Demo HTTP Provider A", Type: "a", BaseURL: "http://127.0.0.1:9000", APIKey: "demo-api-key", TimeoutMS: 30000, Enabled: true}}},
	}
	if err := c.Validate(); err != nil {
		t.Fatalf("expected validate success, got %v", err)
	}
	if len(c.AI.Providers) != 1 || c.AI.Providers[0].Type != "a" {
		t.Fatalf("unexpected ai config: %+v", c.AI)
	}
}

func TestConfigValidateRejectsBadAIExample(t *testing.T) {
	c := &Config{
		App:      AppConfig{Env: "prod"},
		Server:   ServerConfig{Port: 8080},
		Database: DatabaseConfig{Host: "127.0.0.1", Name: "aiops"},
		Auth:     AuthConfig{JWTSecret: DefaultJWTSecretPlaceholder},
	}
	if err := c.Validate(); err == nil {
		t.Fatalf("expected validate error for prod default jwt secret")
	}
}

func TestConfigValidateRequiresRedisInProd(t *testing.T) {
	c := &Config{
		App:         AppConfig{Env: "prod"},
		Server:      ServerConfig{Port: 8080},
		Database:    DatabaseConfig{Host: "127.0.0.1", Name: "aiops"},
		Redis:       RedisConfig{Required: false},
		Auth:        AuthConfig{JWTSecret: "this-is-a-strong-enough-secret-for-prod-test-32b"},
		Integration: IntegrationConfig{CredentialEncryptionKey: strongCredentialEncryptionKey, CredentialEncryptionKeyVersion: 1},
		CORS:        CORSConfig{AllowOrigins: []string{"https://app.example.com"}},
		Execution:   ExecutionConfig{AgentRegisterToken: strongJWTSecret},
	}
	if err := c.Validate(); err == nil {
		t.Fatalf("expected validate error when redis.required is false in prod")
	}
	c.Redis.Required = true
	if err := c.Validate(); err != nil {
		t.Fatalf("expected validate success with redis.required in prod, got %v", err)
	}
}

func TestConfigValidateRejectsInvalidLoggerConfig(t *testing.T) {
	c := &Config{
		App:         AppConfig{Env: "dev"},
		Server:      ServerConfig{Port: 8080},
		Logger:      LoggerConfig{Level: "fatal", Format: "json"},
		Database:    DatabaseConfig{Host: "127.0.0.1", Name: "aiops"},
		Auth:        AuthConfig{JWTSecret: DefaultJWTSecretPlaceholder},
		Integration: devIntegrationConfig(),
	}
	if err := c.Validate(); err == nil {
		t.Fatal("expected invalid logger level error")
	}

	c.Logger.Level = "info"
	c.Logger.Format = "xml"
	if err := c.Validate(); err == nil {
		t.Fatal("expected invalid logger format error")
	}

	c.Logger.Format = "json"
	c.Logger.Output = "stdot"
	if err := c.Validate(); err == nil {
		t.Fatal("expected invalid logger output error")
	}
}

func TestConfigNormalizeLoginIPAllowlist(t *testing.T) {
	c := &Config{Auth: AuthConfig{LoginIPAllowlist: []string{"192.0.2.1, 198.51.100.0/24"}}}
	c.normalize()
	if len(c.Auth.LoginIPAllowlist) != 2 {
		t.Fatalf("unexpected allowlist: %+v", c.Auth.LoginIPAllowlist)
	}
	if c.Auth.LoginIPAllowlist[0] != "192.0.2.1" || c.Auth.LoginIPAllowlist[1] != "198.51.100.0/24" {
		t.Fatalf("unexpected allowlist values: %+v", c.Auth.LoginIPAllowlist)
	}
}

func TestConfigValidateRejectsInvalidLoginIPAllowlist(t *testing.T) {
	c := &Config{
		App:         AppConfig{Env: "dev"},
		Server:      ServerConfig{Port: 8080},
		Database:    DatabaseConfig{Host: "127.0.0.1", Name: "aiops"},
		Auth:        AuthConfig{JWTSecret: DefaultJWTSecretPlaceholder, LoginIPAllowlist: []string{"not-an-ip"}},
		Integration: devIntegrationConfig(),
	}
	if err := c.Validate(); err == nil {
		t.Fatal("expected invalid login ip allowlist error")
	}
}

func TestLoadReadsCORSOriginsFromEnv(t *testing.T) {
	t.Setenv("AIOPS_APP__ENV", "prod")
	t.Setenv("AIOPS_CORS__ALLOW_ORIGINS", "https://app.example.com,https://admin.example.com")
	t.Setenv("AIOPS_CORS__ALLOW_CREDENTIALS", "true")
	t.Setenv("AIOPS_AUTH__JWT_SECRET", "this-is-a-strong-enough-secret-for-prod-test-32b")
	t.Setenv("AIOPS_INTEGRATION__CREDENTIAL_ENCRYPTION_KEY", strongCredentialEncryptionKey)
	t.Setenv("AIOPS_EXECUTION__AGENT_REGISTER_TOKEN", strongJWTSecret)
	t.Setenv("AIOPS_REDIS__REQUIRED", "true")

	c, err := Load("")
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	if len(c.CORS.AllowOrigins) != 2 {
		t.Fatalf("unexpected cors origins: %+v", c.CORS.AllowOrigins)
	}
	if c.CORS.AllowOrigins[0] != "https://app.example.com" || c.CORS.AllowOrigins[1] != "https://admin.example.com" {
		t.Fatalf("unexpected cors origin values: %+v", c.CORS.AllowOrigins)
	}
	if err := c.Validate(); err != nil {
		t.Fatalf("expected prod validate success with env cors, got %v", err)
	}
}

func TestLoadReadsExecutionRegisterTokenFromEnv(t *testing.T) {
	t.Setenv("AIOPS_EXECUTION__AGENT_REGISTER_TOKEN", strongJWTSecret)

	c, err := Load("")
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	if c.Execution.AgentRegisterToken != strongJWTSecret {
		t.Fatalf("unexpected register token: %q", c.Execution.AgentRegisterToken)
	}
}

func TestLoadEnablesCoreWorkersByDefault(t *testing.T) {
	path := writeTempConfig(t, "app:\n  env: dev\n")
	c, err := Load(path)
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	enabled := map[string]bool{
		"alert_sync.worker_enabled":          c.AlertSync.WorkerEnabled,
		"alert_silence.worker_enabled":       c.AlertSilence.WorkerEnabled,
		"notification.retry_worker_enabled":  c.Notification.RetryWorkerEnabled,
		"inspection.scheduler_enabled":       c.Inspection.SchedulerEnabled,
		"execution.lifecycle_worker_enabled": c.Execution.LifecycleWorkerEnabled,
		"execution.cloudrun_worker_enabled":  c.Execution.CloudRunWorkerEnabled,
		"execution.kubeexec_worker_enabled":  c.Execution.KubeExecWorkerEnabled,
		"execution.dbexec_worker_enabled":    c.Execution.DBExecWorkerEnabled,
		"asset.weave_enabled":                c.Asset.WeaveEnabled,
		"asset.weave_lifecycle_enabled":      c.Asset.WeaveLifecycleEnabled,
	}
	for name, got := range enabled {
		if !got {
			t.Fatalf("%s should default to enabled", name)
		}
	}
}

func TestLoadWorkerEnvOverrideWinsOverDefault(t *testing.T) {
	t.Setenv("AIOPS_EXECUTION__LIFECYCLE_WORKER_ENABLED", "false")
	path := writeTempConfig(t, "app:\n  env: dev\n")
	c, err := Load(path)
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	if c.Execution.LifecycleWorkerEnabled {
		t.Fatal("AIOPS_EXECUTION__LIFECYCLE_WORKER_ENABLED=false should override the package default")
	}
}

func TestLoadExplicitWorkerDisableOverridesDefault(t *testing.T) {
	path := writeTempConfig(t, `app:
  env: dev
alert_sync:
  worker_enabled: false
alert_silence:
  worker_enabled: false
notification:
  retry_worker_enabled: false
inspection:
  scheduler_enabled: false
execution:
  lifecycle_worker_enabled: false
  cloudrun_worker_enabled: false
  kubeexec_worker_enabled: false
  dbexec_worker_enabled: false
asset:
  weave_enabled: false
  weave_lifecycle_enabled: false
`)
	c, err := Load(path)
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	disabled := map[string]bool{
		"alert_sync.worker_enabled":          c.AlertSync.WorkerEnabled,
		"alert_silence.worker_enabled":       c.AlertSilence.WorkerEnabled,
		"notification.retry_worker_enabled":  c.Notification.RetryWorkerEnabled,
		"inspection.scheduler_enabled":       c.Inspection.SchedulerEnabled,
		"execution.lifecycle_worker_enabled": c.Execution.LifecycleWorkerEnabled,
		"execution.cloudrun_worker_enabled":  c.Execution.CloudRunWorkerEnabled,
		"execution.kubeexec_worker_enabled":  c.Execution.KubeExecWorkerEnabled,
		"execution.dbexec_worker_enabled":    c.Execution.DBExecWorkerEnabled,
		"asset.weave_enabled":                c.Asset.WeaveEnabled,
		"asset.weave_lifecycle_enabled":      c.Asset.WeaveLifecycleEnabled,
	}
	for name, got := range disabled {
		if got {
			t.Fatalf("%s explicit false should override default", name)
		}
	}
}

func writeTempConfig(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write temp config: %v", err)
	}
	return path
}

func TestConfigValidateRequiresAgentRegisterTokenInProd(t *testing.T) {
	c := prodConfigFixture()
	c.Execution.AgentRegisterToken = ""
	if err := c.Validate(); err == nil {
		t.Fatal("expected prod validate error for missing agent register token")
	}

	c.Execution.AgentRegisterToken = "dev-agent-register-token"
	if err := c.Validate(); err == nil {
		t.Fatal("expected prod validate error for weak agent register token")
	}

	c.Execution.AgentRegisterToken = strongJWTSecret
	if err := c.Validate(); err != nil {
		t.Fatalf("expected prod validate success, got %v", err)
	}
}

func prodConfigFixture() *Config {
	return &Config{
		App:         AppConfig{Env: "prod"},
		Server:      ServerConfig{Port: 8080},
		Database:    DatabaseConfig{Host: "127.0.0.1", Name: "aiops"},
		Redis:       RedisConfig{Required: true},
		Auth:        AuthConfig{JWTSecret: "this-is-a-strong-enough-secret-for-prod-test-32b"},
		Integration: IntegrationConfig{CredentialEncryptionKey: strongCredentialEncryptionKey, CredentialEncryptionKeyVersion: 1},
		CORS:        CORSConfig{AllowOrigins: []string{"https://app.example.com"}, AllowCredentials: true},
		Execution:   ExecutionConfig{AgentRegisterToken: strongJWTSecret},
	}
}

func TestAIEvidencePayloadLimit(t *testing.T) {
	if got := (AIConfig{}).EvidencePayloadLimit(); got != 32*1024 {
		t.Fatalf("default evidence payload limit = %d", got)
	}
	if got := (AIConfig{EvidencePayloadMaxBytes: 65536}).EvidencePayloadLimit(); got != 65536 {
		t.Fatalf("explicit evidence payload limit = %d", got)
	}
}

func TestAIPostgresEvidenceTimeout(t *testing.T) {
	if got := (AIConfig{}).PostgresEvidenceTimeout(); got != 15*time.Second {
		t.Fatalf("default postgres evidence timeout = %v", got)
	}
	if got := (AIConfig{PostgresEvidenceTimeoutMS: 20000}).PostgresEvidenceTimeout(); got != 20*time.Second {
		t.Fatalf("explicit postgres evidence timeout = %v", got)
	}
}

func TestAIPostgresEvidenceRowsLimit(t *testing.T) {
	if got := (AIConfig{}).PostgresEvidenceRowsLimit(); got != 2000 {
		t.Fatalf("default postgres evidence row limit = %d", got)
	}
	if got := (AIConfig{PostgresEvidenceRowLimit: 5000}).PostgresEvidenceRowsLimit(); got != 5000 {
		t.Fatalf("explicit postgres evidence row limit = %d", got)
	}
}

func TestAIPostgresDBLogRowsLimit(t *testing.T) {
	if got := (AIConfig{}).PostgresDBLogRowsLimit(); got != 1000 {
		t.Fatalf("default postgres db log row limit = %d", got)
	}
	if got := (AIConfig{PostgresDBLogRowLimit: 3000}).PostgresDBLogRowsLimit(); got != 3000 {
		t.Fatalf("explicit postgres db log row limit = %d", got)
	}
}

func TestAIChatPromptTokenBudgetLimit(t *testing.T) {
	if got := (AIConfig{}).ChatPromptTokenBudgetLimit(); got != 32*1024 {
		t.Fatalf("default chat prompt token budget = %d", got)
	}
	if got := (AIConfig{ChatPromptTokenBudget: 65536}).ChatPromptTokenBudgetLimit(); got != 65536 {
		t.Fatalf("explicit chat prompt token budget = %d", got)
	}
}

func TestAIChatMaxOutputTokensLimit(t *testing.T) {
	if got := (AIConfig{}).ChatMaxOutputTokensLimit(); got != 4096 {
		t.Fatalf("default chat max output tokens = %d", got)
	}
	if got := (AIConfig{ChatMaxOutputTokens: 8192}).ChatMaxOutputTokensLimit(); got != 8192 {
		t.Fatalf("explicit chat max output tokens = %d", got)
	}
}

func TestAITurnBudgetTimeout(t *testing.T) {
	if got := (AIConfig{}).TurnBudgetTimeout(); got != 10*time.Minute {
		t.Fatalf("default turn budget = %v", got)
	}
	if got := (AIConfig{TurnBudgetS: 120}).TurnBudgetTimeout(); got != 2*time.Minute {
		t.Fatalf("explicit turn budget = %v", got)
	}
}

func TestAIStreamIdleTimeout(t *testing.T) {
	if got := (AIConfig{}).StreamIdleTimeout(); got != 180*time.Second {
		t.Fatalf("default stream idle timeout = %v", got)
	}
	if got := (AIConfig{StreamIdleTimeoutS: 300}).StreamIdleTimeout(); got != 5*time.Minute {
		t.Fatalf("explicit stream idle timeout = %v", got)
	}
	if got := (AIConfig{StreamIdleTimeoutS: 5}).StreamIdleTimeout(); got != 30*time.Second {
		t.Fatalf("minimum stream idle timeout = %v", got)
	}
}

func TestAIRetentionDefaults(t *testing.T) {
	cfg := AIConfig{}
	if got := cfg.EvidencePayloadRetention(); got != 180*24*time.Hour {
		t.Fatalf("default evidence retention = %v", got)
	}
	if got := cfg.EvidenceStorageBudget(); got != int64(5)<<30 {
		t.Fatalf("default evidence budget = %d", got)
	}
	if got := cfg.AnalysisOutputRetention(); got != 180*24*time.Hour {
		t.Fatalf("default output retention = %v", got)
	}
	if got := cfg.AnalysisOutputStorageBudget(); got != int64(1)<<30 {
		t.Fatalf("default output budget = %d", got)
	}
	if got := cfg.AnalysisOutputLimit(); got != 64*1024 {
		t.Fatalf("default output limit = %d", got)
	}
	if got := cfg.RetentionCleanupInterval(); got != time.Hour {
		t.Fatalf("default cleanup interval = %v", got)
	}

	custom := AIConfig{
		EvidenceRetentionDays: 30, EvidenceStorageBudgetBytes: 1024,
		AnalysisOutputRetentionDays: 60, AnalysisOutputStorageBudgetBytes: 2048,
		AnalysisOutputMaxBytes: 4096, RetentionCleanupIntervalS: 60,
	}
	if custom.EvidencePayloadRetention() != 30*24*time.Hour || custom.EvidenceStorageBudget() != 1024 ||
		custom.AnalysisOutputRetention() != 60*24*time.Hour || custom.AnalysisOutputStorageBudget() != 2048 ||
		custom.AnalysisOutputLimit() != 4096 || custom.RetentionCleanupInterval() != time.Minute {
		t.Fatalf("custom retention config not applied: %+v", custom)
	}
}

func TestAIApplicationLogEvidenceTimeout(t *testing.T) {
	if got := (AIConfig{}).ApplicationLogEvidenceTimeout(); got != 60*time.Second {
		t.Fatalf("default application log evidence timeout = %v", got)
	}
	if got := (AIConfig{ApplicationLogEvidenceTimeoutMS: 45000}).ApplicationLogEvidenceTimeout(); got != 45*time.Second {
		t.Fatalf("configured application log evidence timeout = %v", got)
	}
}

func TestAssetPodInventoryDefaults(t *testing.T) {
	cfg := AssetConfig{}
	if cfg.PodInventoryEnabled || cfg.PodInventoryInterval().Seconds() != 60 || cfg.PodInventoryRetention().Hours() != 168 {
		t.Fatalf("defaults: %+v interval=%v retention=%v", cfg, cfg.PodInventoryInterval(), cfg.PodInventoryRetention())
	}
	cfg = AssetConfig{PodInventoryIntervalSeconds: 30, PodInventoryRetentionDays: 3}
	if cfg.PodInventoryInterval().Seconds() != 30 || cfg.PodInventoryRetention().Hours() != 72 {
		t.Fatalf("explicit: interval=%v retention=%v", cfg.PodInventoryInterval(), cfg.PodInventoryRetention())
	}
}

func TestAssetServiceBindingDefaults(t *testing.T) {
	cfg := AssetConfig{}
	if cfg.ServiceBindingScanEnabled || cfg.ServiceBindingScanInterval().Seconds() != 900 || cfg.ServiceBindingScanWindow().Seconds() != 3600 || cfg.ServiceBindingRetention().Hours() != 336 {
		t.Fatalf("defaults: interval=%v window=%v retention=%v", cfg.ServiceBindingScanInterval(), cfg.ServiceBindingScanWindow(), cfg.ServiceBindingRetention())
	}
	cfg = AssetConfig{ServiceBindingScanIntervalSeconds: 60, ServiceBindingScanWindowSeconds: 120, ServiceBindingRetentionDays: 2}
	if cfg.ServiceBindingScanInterval().Seconds() != 60 || cfg.ServiceBindingScanWindow().Seconds() != 120 || cfg.ServiceBindingRetention().Hours() != 48 {
		t.Fatalf("explicit values")
	}
}
