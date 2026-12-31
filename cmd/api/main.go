// Package main 是 aiops-api 的入口。
//
// 启动流程：
//  1. 通过 bootstrap.Init 准备配置、日志、PG、Redis。
//  2. 装配各限界上下文（仓储 -> 应用服务 -> HTTP handler -> 路由注册器）。
//  3. 创建 Gin 引擎并启动 HTTP 服务，捕获信号优雅退出。
package main

import (
	"context"
	"flag"
	"os"
	"os/signal"
	"syscall"
	"time"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	aialert "github.com/734965549/aiops/internal/ai/infrastructure/alert"
	aiasset "github.com/734965549/aiops/internal/ai/infrastructure/asset"
	aiaudit "github.com/734965549/aiops/internal/ai/infrastructure/audit"
	aicred "github.com/734965549/aiops/internal/ai/infrastructure/credential"
	aiidentity "github.com/734965549/aiops/internal/ai/infrastructure/identity"
	aiintegration "github.com/734965549/aiops/internal/ai/infrastructure/integration"
	aiobs "github.com/734965549/aiops/internal/ai/infrastructure/observability"
	aipg "github.com/734965549/aiops/internal/ai/infrastructure/persistence"
	aihttp "github.com/734965549/aiops/internal/ai/interfaces/http"
	"github.com/734965549/aiops/internal/ai/toolgateway"
	alertapp "github.com/734965549/aiops/internal/alert/application"
	alertasset "github.com/734965549/aiops/internal/alert/infrastructure/asset"
	alertaudit "github.com/734965549/aiops/internal/alert/infrastructure/audit"
	alertidentity "github.com/734965549/aiops/internal/alert/infrastructure/identity"
	alertpg "github.com/734965549/aiops/internal/alert/infrastructure/persistence"
	alerthttp "github.com/734965549/aiops/internal/alert/interfaces/http"
	approvalhttp "github.com/734965549/aiops/internal/approval/interfaces/http"
	assetapp "github.com/734965549/aiops/internal/asset/application"
	assetaudit "github.com/734965549/aiops/internal/asset/infrastructure/audit"
	assetauthz "github.com/734965549/aiops/internal/asset/infrastructure/authz"
	assetinteg "github.com/734965549/aiops/internal/asset/infrastructure/integration"
	assetobs "github.com/734965549/aiops/internal/asset/infrastructure/observability"
	assetobsmetrics "github.com/734965549/aiops/internal/asset/infrastructure/obsmetrics"
	assetpg "github.com/734965549/aiops/internal/asset/infrastructure/persistence"
	assethttp "github.com/734965549/aiops/internal/asset/interfaces/http"
	auditpg "github.com/734965549/aiops/internal/audit/infrastructure/persistence"
	audithttp "github.com/734965549/aiops/internal/audit/interfaces/http"
	"github.com/734965549/aiops/internal/bootstrap"
	changehttp "github.com/734965549/aiops/internal/change/interfaces/http"
	dashhttp "github.com/734965549/aiops/internal/dashboard/interfaces/http"
	execalert "github.com/734965549/aiops/internal/execution/infrastructure/alert"
	execaudit "github.com/734965549/aiops/internal/execution/infrastructure/audit"
	execpg "github.com/734965549/aiops/internal/execution/infrastructure/persistence"
	exechttp "github.com/734965549/aiops/internal/execution/interfaces/http"
	identityapp "github.com/734965549/aiops/internal/identity/application"
	identityaudit "github.com/734965549/aiops/internal/identity/infrastructure/audit"
	identityidp "github.com/734965549/aiops/internal/identity/infrastructure/identityprovider"
	identityldapsession "github.com/734965549/aiops/internal/identity/infrastructure/ldapsession"
	identityoauthstate "github.com/734965549/aiops/internal/identity/infrastructure/oauthstate"
	identitypg "github.com/734965549/aiops/internal/identity/infrastructure/persistence"
	identityhttp "github.com/734965549/aiops/internal/identity/interfaces/http"
	incidenthttp "github.com/734965549/aiops/internal/incident/interfaces/http"
	inspectionhttp "github.com/734965549/aiops/internal/inspection/interfaces/http"
	integapp "github.com/734965549/aiops/internal/integration/application"
	integrationdomain "github.com/734965549/aiops/internal/integration/domain"
	integaudit "github.com/734965549/aiops/internal/integration/infrastructure/audit"
	integcred "github.com/734965549/aiops/internal/integration/infrastructure/credential"
	integpg "github.com/734965549/aiops/internal/integration/infrastructure/persistence"
	integprovider "github.com/734965549/aiops/internal/integration/infrastructure/provider"
	integhttp "github.com/734965549/aiops/internal/integration/interfaces/http"
	knowledgehttp "github.com/734965549/aiops/internal/knowledge/interfaces/http"
	notifhttp "github.com/734965549/aiops/internal/notification/interfaces/http"
	obsapp "github.com/734965549/aiops/internal/observability/application"
	obsaudit "github.com/734965549/aiops/internal/observability/infrastructure/audit"
	obsidentity "github.com/734965549/aiops/internal/observability/infrastructure/identity"
	obsinteg "github.com/734965549/aiops/internal/observability/infrastructure/integration"
	obspg "github.com/734965549/aiops/internal/observability/infrastructure/persistence"
	huaweiobs "github.com/734965549/aiops/internal/observability/infrastructure/provider/huawei"
	signozobs "github.com/734965549/aiops/internal/observability/infrastructure/provider/signoz"
	obshttp "github.com/734965549/aiops/internal/observability/interfaces/http"
	rbapp "github.com/734965549/aiops/internal/runbook/application"
	rbalert "github.com/734965549/aiops/internal/runbook/infrastructure/alert"
	rbaudit "github.com/734965549/aiops/internal/runbook/infrastructure/audit"
	rbexec "github.com/734965549/aiops/internal/runbook/infrastructure/execution"
	rbpg "github.com/734965549/aiops/internal/runbook/infrastructure/persistence"
	rbhttp "github.com/734965549/aiops/internal/runbook/interfaces/http"
	"github.com/734965549/aiops/internal/server"
	tickethttp "github.com/734965549/aiops/internal/ticket/interfaces/http"
	todohttp "github.com/734965549/aiops/internal/todo/interfaces/http"
	"github.com/734965549/aiops/internal/version"
	"github.com/734965549/aiops/pkg/auth"
	"github.com/734965549/aiops/pkg/config"
	"github.com/734965549/aiops/pkg/logger"
)

func main() {
	configPath := flag.String("config", "", "path to config file (default: ./configs/config.yaml)")
	migrate := flag.Bool("migrate", false, "run database migrations and exit")
	flag.Parse()

	// -migrate 模式：仅执行数据库迁移后退出，供生产部署流水线在 API 启动前显式调用。
	// docker-compose.prod.yml 推荐方式 A 即使用此模式。
	if *migrate {
		// 先加载配置以获取迁移超时时间，避免创建无超时 context。
		cfg, cfgErr := config.Load(*configPath)
		if cfgErr != nil {
			logger.ReportError("migrate failed", cfgErr)
			os.Exit(1)
		}
		timeout := time.Duration(cfg.Database.MigrateTimeoutS) * time.Second
		if timeout <= 0 {
			timeout = 5 * time.Minute
		}
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		if err := bootstrap.Migrate(ctx, *configPath); err != nil {
			logger.ReportError("migrate failed", err)
			os.Exit(1)
		}
		return
	}

	bootTimeout := 30 * time.Second
	if cfg, err := config.Load(*configPath); err == nil && cfg.App.BootstrapTimeoutS > 0 {
		bootTimeout = time.Duration(cfg.App.BootstrapTimeoutS) * time.Second
	}
	bootCtx, bootCancel := context.WithTimeout(context.Background(), bootTimeout)
	defer bootCancel()

	app, err := bootstrap.Init(bootCtx, *configPath)
	if err != nil {
		logger.ReportError("bootstrap failed", err)
		os.Exit(1)
	}
	defer app.Close()

	telemetryProvider, err := initTelemetry(bootCtx, app.Cfg.Telemetry, version.Get().Version)
	if err != nil {
		logger.ReportError("telemetry init failed", err)
		os.Exit(1)
	}
	startedAt := time.Now()

	logger.L().Info("aiops-api starting",
		logger.String("version", version.Get().Version),
		logger.String("commit", version.Get().Commit),
		logger.String("build_at", version.Get().BuildAt),
	)
	// SSE 对话回合可能持续到 turn_budget_s；服务端超时过短会在模型返回前截断响应。
	requiredServerTimeout := int(app.Cfg.AI.TurnBudgetTimeout().Seconds()) + 60
	for _, item := range []struct {
		key   string
		value int
	}{
		{"server.read_timeout_s", app.Cfg.Server.ReadTimeoutS},
		{"server.write_timeout_s", app.Cfg.Server.WriteTimeoutS},
	} {
		if item.value > 0 && item.value < requiredServerTimeout {
			logger.L().Warn("server timeout is shorter than AI turn budget + 60s; SSE may be truncated",
				logger.String("config_key", item.key),
				logger.Int("configured_s", item.value),
				logger.Int("required_s", requiredServerTimeout),
			)
		}
	}

	// ---- 装配 JWT / Authenticator ----
	jwtMgr, err := auth.NewJWTManager(auth.Options{
		Secret:     app.Cfg.Auth.JWTSecret,
		Issuer:     app.Cfg.Auth.JWTIssuer,
		AccessTTL:  app.Cfg.Auth.AccessTTL(),
		RefreshTTL: app.Cfg.Auth.RefreshTTL(),
	})
	if err != nil {
		logger.L().Fatal("init jwt manager failed", logger.Error(err))
	}
	authenticator := auth.NewJWTAuthenticator(jwtMgr)

	// ---- 装配 Identity 限界上下文 ----
	userRepo := identitypg.NewUserRepository(app.DB)
	externalIDRepo := identitypg.NewExternalIdentityRepository(app.DB)
	authAuditRepo := identitypg.NewAuthAuditRepository(app.DB)
	accessRepo := identitypg.NewAccessControlRepository(app.DB, app.Redis, app.Cfg.Auth.GrantCacheTTL())
	userSvc := identityapp.NewUserService(userRepo)
	if app.Redis == nil {
		if app.Cfg.Redis.Required {
			logger.L().Fatal("redis is required but unavailable; refresh token rotation needs session store")
		}
		logger.L().Warn("redis unavailable: refresh token rotation disabled (dev only, never use in prod)")
	}
	var refreshStore auth.RefreshTokenStore = auth.NoopRefreshTokenStore{}
	if app.Redis != nil {
		refreshStore = auth.NewRedisRefreshTokenStore(app.Redis)
	}
	identityProviders, err := identityidp.BuildRegistryFromConfig(app.Cfg.App.Env, app.Cfg.Identity.Providers)
	if err != nil {
		logger.L().Fatal("build identity providers failed", logger.Error(err))
	}
	var ldapBrowseStore identityldapsession.Store = identityldapsession.NewMemoryStore()
	var oauthStateStore identityoauthstate.Store = identityoauthstate.NewMemoryStore()
	if app.Redis != nil {
		ldapBrowseStore = identityldapsession.NewRedisStore(app.Redis)
		oauthStateStore = identityoauthstate.NewRedisStore(app.Redis)
	}
	authSvc := identityapp.NewAuthService(userRepo, jwtMgr, refreshStore, accessRepo, externalIDRepo, identityProviders, ldapBrowseStore, oauthStateStore, app.Cfg.App.Env)
	loginLimiter := auth.NewLoginAttemptLimiter(auth.LoginRateLimitConfig{
		Enabled:                       app.Cfg.Auth.LoginRateLimit.Enabled,
		IPRequestsPerWindow:           app.Cfg.Auth.LoginRateLimit.IPRequestsPerWindow,
		IPWindowS:                     app.Cfg.Auth.LoginRateLimit.IPWindowS,
		IPFailuresBeforeLockout:       app.Cfg.Auth.LoginRateLimit.IPFailuresBeforeLockout,
		UsernameFailuresBeforeLockout: app.Cfg.Auth.LoginRateLimit.UsernameFailuresBeforeLockout,
		LockoutS:                      app.Cfg.Auth.LoginRateLimit.LockoutS,
	}, app.Redis)
	loginIPAllowlist, err := auth.NewIPAllowlist(app.Cfg.Auth.LoginIPAllowlist)
	if err != nil {
		logger.L().Fatal("init login ip allowlist failed", logger.Error(err))
	}
	accessSvc := identityapp.NewAccessControlService(accessRepo, userRepo, nil)
	authorizationSvc := identityapp.NewAuthorizationService(accessRepo)
	authAuditSvc := identityapp.NewAuthAuditService(authAuditRepo)
	if err := authSvc.EnsureBootstrapUser(
		bootCtx,
		app.Cfg.Auth.BootstrapUsername,
		app.Cfg.Auth.BootstrapPassword,
		app.Cfg.Auth.BootstrapDisplayName,
	); err != nil {
		logger.L().Fatal("ensure bootstrap user failed", logger.Error(err))
	}
	if err := accessSvc.EnsureBootstrapUserRoleByUsername(bootCtx, userRepo, app.Cfg.Auth.BootstrapUsername, "admin"); err != nil {
		logger.L().Fatal("ensure bootstrap admin role failed", logger.Error(err))
	}

	// ---- 凭据加密（AI provider 密钥复用 Integration credential vault）----
	// 批次 N5b：keyring 多版本解密——ring 版本键字符串转 int，空环等价单版本。
	integKeyring := parseIntKeyring(app.Cfg.Integration.CredentialEncryptionKeyring)
	integVault, err := integcred.NewVaultWithKeyring(
		app.Cfg.Integration.CredentialEncryptionKey,
		app.Cfg.Integration.CredentialEncryptionKeyVersion,
		integKeyring,
	)
	if err != nil {
		logger.L().Fatal("init integration credential vault failed", logger.Error(err))
	}
	aiSecretCipher := aicred.NewSecretCipher(
		func(material map[string]string) ([]byte, error) {
			ciphertext, _, err := integVault.Encrypt(integrationdomain.CredentialMaterial(material))
			return ciphertext, err
		},
		func(ciphertext []byte) (map[string]string, error) {
			material, err := integVault.Decrypt(ciphertext)
			if err != nil {
				return nil, err
			}
			return map[string]string(material), nil
		},
	)

	// ---- 装配 AI 工具网关 ----
	outboundPolicy := toolgateway.OutboundPolicy{
		AllowedHosts:  app.Cfg.AI.OutboundAllowedHosts,
		AllowLoopback: app.Cfg.AI.OutboundAllowLoopback || app.Cfg.App.Env == "dev",
		// 私有地址放行不随 dev 隐式开启——仅 compose E2E 等封闭网络经显式配置启用。
		AllowPrivate: app.Cfg.AI.OutboundAllowPrivate,
	}
	providerRegistry := toolgateway.NewProviderRegistryWithPolicy(outboundPolicy)
	providerRegistry.RegisterExecutor(toolgateway.NewHTTPToolExecutor(toolgateway.ProviderTypeA, "/v1/tools/invoke"))
	// base_url 语义为「含版本段的根地址」（如 OpenAI 的 /v1、方舟的 /api/v3），
	// 执行器只追加 /chat/completions。
	chatExecutor := toolgateway.NewChatCompletionExecutor(toolgateway.ProviderTypeB, "/chat/completions")
	chatExecutor.SetStreamIdleTimeout(app.Cfg.AI.StreamIdleTimeout())
	chatExecutor.SetDefaultMaxOutputTokens(app.Cfg.AI.ChatMaxOutputTokensLimit())
	providerRegistry.RegisterExecutor(chatExecutor)
	providerRegistry.RegisterExecutor(toolgateway.NewInternalServiceExecutor(toolgateway.ProviderTypeC, "/api/tool/invoke"))

	providerSvc := aiapp.NewProviderService(aipg.NewProviderRepository(app.DB), providerRegistry, aiSecretCipher)
	if err := providerSvc.Bootstrap(bootCtx, providerSeeds(app.Cfg.AI.Providers)); err != nil {
		logger.L().Fatal("bootstrap ai providers failed", logger.Error(err))
	}

	aiGateway := toolgateway.NewGateway(authorizationSvc, providerRegistry)
	alertRepo := alertpg.NewAlertRepository(app.DB)

	// ---- 装配 Audit 限界上下文（Alert §9.4 操作审计）----
	auditRepo := auditpg.NewOperationAuditRepository(app.DB)
	auditSvc := assembleAuditService(auditRepo)
	auditRetentionWorker := newAuditRetentionWorker(app, auditRepo, auditSvc)
	auditHandler := audithttp.NewHandler(auditSvc)
	alertAuditRecorder := alertaudit.NewRecorder(auditSvc)
	assetAuditRecorder := assetaudit.NewRecorder(auditSvc)
	aiAuditRecorder := aiaudit.NewRecorder(auditSvc)
	identityAuditRecorder := identityaudit.NewRecorder(auditSvc)
	authAuditSvc.WithForwarder(identityaudit.NewAuthForwarder(auditSvc))

	alertReader := aialert.NewReaderAdapter(alertRepo, aiidentity.NewAlertScopeAuthorizer(authorizationSvc))
	analyzeSvc := aiapp.NewAnalyzeService(alertReader, aiGateway, "", aiAuditRecorder)
	analyzeSvc.SetProviderResolver(providerRegistry)
	analysisOutputRepo := aipg.NewAnalysisOutputRepository(app.DB)
	analysisOutputSvc := aiapp.NewAnalysisOutputService(analysisOutputRepo, app.Cfg.AI.AnalysisOutputLimit())
	analyzeSvc.SetAnalysisOutputs(analysisOutputSvc)
	aiHandler := aihttp.NewHandler(aiGateway, providerSvc, authorizationSvc, analyzeSvc, aiAuditRecorder)
	aiHandler.SetRCConfirmations(wireRCConfirmations(app.DB, alertReader, aiAuditRecorder))

	accessSvc = identityapp.NewAccessControlService(accessRepo, userRepo, identityAuditRecorder)
	wireMFA(app.DB, integVault, auditSvc, authSvc)
	identityHandler := identityhttp.NewHandler(userSvc, authSvc, accessSvc, authorizationSvc, loginLimiter, authAuditSvc, loginIPAllowlist)
	identityHandler.SetAuthCookieConfig(identityhttp.AuthCookieConfig{
		Secure:     app.Cfg.Auth.CookieSecure,
		Domain:     app.Cfg.Auth.CookieDomain,
		AccessTTL:  app.Cfg.Auth.AccessTTL(),
		RefreshTTL: app.Cfg.Auth.RefreshTTL(),
	})

	// ---- 装配 Asset 限界上下文（Alert §9.1 标签匹配）----
	assetAppRepo := assetpg.NewApplicationRepository(app.DB)
	assetResRepo := assetpg.NewResourceRepository(app.DB)
	assetRelationRepo := assetpg.NewResourceRelationRepository(app.DB)
	assetRuleRepo := assetpg.NewMatchRuleRepository(app.DB)
	assetMatcherSvc := assetapp.NewMatcherService(assetAppRepo, assetResRepo, assetRuleRepo, assetRelationRepo)
	// AI 读时兜底：新匹配能力上线前入库的历史告警，在通过告警数据范围校验后
	// 仍可按同一 CMDB 规则补齐 application/resource 归属；失败只降级不阻断分析。
	alertReader.SetAssetMatcher(aiasset.NewAlertAssetMatcherAdapter(assetMatcherSvc))
	assetRefChecker := assetpg.NewApplicationReferenceChecker(app.DB)
	assetDeleteExecutor := assetpg.NewApplicationDeleteExecutor(app.DB)
	assetSvc := assetapp.NewAssetService(assetAppRepo, assetResRepo, assetRuleRepo, assetRefChecker, assetDeleteExecutor, assetAuditRecorder, assetRelationRepo)
	assetRuleSvc := assetapp.NewMatchRuleService(assetRuleRepo, assetAppRepo, assetResRepo, assetAuditRecorder)
	assetTopologySvc := assetapp.NewTopologyService(assetAppRepo, assetResRepo, assetRelationRepo, assetAuditRecorder)
	assetDependencyCandidateRepo := assetpg.NewDependencyCandidateRepository(app.DB)
	assetDependencyCandidateSvc := assetapp.NewDependencyCandidateService(assetAppRepo, assetResRepo, assetRelationRepo, assetDependencyCandidateRepo, assetAuditRecorder, assetTopologySvc)
	assetServiceIdentityRepo := assetpg.NewServiceIdentityCandidateRepository(app.DB)
	assetDependencyCandidateSvc.SetServiceIdentityCandidateRepository(assetServiceIdentityRepo)
	// 批次 W9a：解析负样本统计旁路（best-effort，不阻断候选发现）。
	assetDependencyCandidateSvc.SetResolutionNegativeRepository(assetpg.NewResolutionNegativeRepository(app.DB))
	assetServiceIdentityExecutor := assetpg.NewServiceIdentityRegistrationExecutor(app.DB)
	assetServiceIdentitySvc := assetapp.NewServiceIdentityCandidateService(assetAppRepo, assetResRepo, assetServiceIdentityRepo, assetServiceIdentityExecutor, assetAuditRecorder, assetDependencyCandidateSvc)

	// ---- 装配 Alert 限界上下文（告警中心 Phase 1：接入/去重/状态流转）----
	alertEventRepo := alertpg.NewAlertEventRepository(app.DB)
	alertSourceRepo := alertpg.NewAlertSourceRepository(app.DB)
	alertSilenceRepo := alertpg.NewAlertSilenceRepository(app.DB)
	alertSvc := alertapp.NewAlertService(alertRepo, alertEventRepo, alertSilenceRepo, alertAuditRecorder)
	alertSvc.SetCandidateAttributor(alertasset.NewCandidateAttributorAdapter(assetMatcherSvc))
	assetMatcher := alertasset.NewMatcherAdapter(assetMatcherSvc)
	alertAssetBackfillSvc := alertapp.NewAlertAssetBackfillService(alertRepo, assetMatcher, alertAuditRecorder)
	idemStore := buildAlertIdemStore(app)
	ingestSvc := alertapp.NewIngestService(alertRepo, alertEventRepo, alertSourceRepo, assetMatcher, idemStore, alertAuditRecorder)
	sourceSvc := alertapp.NewSourceService(alertSourceRepo, alertAuditRecorder)
	alertHandler := alerthttp.NewHandler(alertSvc, sourceSvc)
	alertIngestHandler := alerthttp.NewIngestHandler(ingestSvc)

	// ---- 装配 Execution 限界上下文（告警处置执行任务）----
	execTaskRepo := execpg.NewTaskRepository(app.DB)
	execStepRepo := execpg.NewStepRepository(app.DB)
	execMediumRepo := execpg.NewMediumRepository(app.DB)
	execCommandSpecRepo := execpg.NewCommandSpecRepository(app.DB)
	execAgentRepo := execpg.NewAgentRepository(app.DB)
	execLeaseRepo := execpg.NewLeaseRepository(app.DB)
	execLogRepo := execpg.NewLogStreamRepository(app.DB)
	execAlertAdapter := execalert.NewAdapter(alertRepo, alertSvc)
	execAuditRecorder := execaudit.NewRecorder(auditSvc)

	// ---- 装配 Runbook 限界上下文（预案模板化处置）----
	rbTemplateRepo := rbpg.NewTemplateRepository(app.DB)
	rbStepRepo := rbpg.NewStepRepository(app.DB)
	rbAuditRecorder := rbaudit.NewRecorder(auditSvc)
	rbAlertAdapter := rbalert.NewAdapter(alertRepo)
	rbSvc := rbapp.NewTemplateService(rbTemplateRepo, rbStepRepo, rbAlertAdapter, rbAuditRecorder)
	rbHandler := rbhttp.NewHandler(rbSvc)
	rbExecutionAdapter := rbexec.NewAdapter(rbSvc)

	// 执行上下文服务/handler 装配已抽至 wire_execution.go（main.go 规模治理）。
	execWiring := wireExecutionServices(app.DB, app.Cfg.Execution, app.Cfg.App.Env,
		execTaskRepo, execStepRepo, execMediumRepo, execCommandSpecRepo, execAgentRepo, execLeaseRepo, execLogRepo,
		execAlertAdapter, execAuditRecorder, rbExecutionAdapter, authorizationSvc)
	execSvc := execWiring.taskService
	execDispatchSvc := execWiring.dispatchSvc
	execHandler := execWiring.handler
	execAgentHandler := execWiring.agentHandler

	dashboardHandler := wireDashboard(app, alertRepo, execTaskRepo, assetAppRepo, assetResRepo, rbTemplateRepo, providerRegistry, assetSvc, authorizationSvc)

	// ---- 装配 Integration 限界上下文（云账号/观测平台接入）----
	integAccountRepo := integpg.NewAccountRepository(app.DB)
	integCredentialRepo := integpg.NewCredentialRepository(app.DB)
	integCapabilityRepo := integpg.NewCapabilityRepository(app.DB)
	integCheckRepo := integpg.NewCheckResultRepository(app.DB)
	integUOW := integpg.NewUnitOfWork(app.DB)
	integAuditRecorder := integaudit.NewRecorder(auditSvc)
	integAccountSvc := integapp.NewAccountService(
		integAccountRepo, integCredentialRepo, integCapabilityRepo, integCheckRepo,
		integVault, integprovider.AllCheckers(), integAuditRecorder, integUOW,
	)
	integHandler := integhttp.NewHandler(integAccountSvc)

	// ---- 装配 Observability 限界上下文 ----
	// huawei_cloud：ak_sk 指标经 integration credential repo + vault 解密后走真实 CES；
	// 其余 huawei 能力与 signoz/prometheus 仍为 fake，供无云密钥环境联调。
	obsEvidenceRepo := obspg.NewEvidenceRepository(app.DB)
	obsAccountAdapter := obsinteg.NewAccountAdapter(integAccountRepo, integCapabilityRepo)
	obsAuditRecorder := obsaudit.NewRecorder(auditSvc)
	huaweiObsCreds := huaweiobs.NewCredentialProvider(integCredentialRepo, integVault)
	obsProviderRegistry := assembleObsProviderRegistry(huaweiObsCreds, integCredentialRepo, integVault)
	// 执行模块后台 worker：单实例默认启用，多实例部署形态由配置显式收敛。
	execLifecycleWorker, execCloudRunWorker, execKubeExecWorker, execDBExecWorker := assembleExecutionWorkers(app.Cfg.Execution, execDispatchSvc,
		execAgentRepo, execLeaseRepo, execTaskRepo, execStepRepo, execMediumRepo, execTaskRepo,
		integAccountRepo, integCredentialRepo, integVault, execAuditRecorder)

	obsQuerySvc := obsapp.NewQueryService(obsAccountAdapter, obsProviderRegistry, obsEvidenceRepo, obsAuditRecorder)
	// 证据详情查询（P0-2）：RBAC 之外按证据所属账号做对象级数据范围校验。
	obsEvidenceAccess := obsidentity.NewEvidenceAccessAuthorizer(authorizationSvc)
	obsEvidenceDetailSvc := obsapp.NewEvidenceDetailService(
		obsEvidenceRepo,
		obsAccountAdapter,
		obsEvidenceAccess,
		obsAuditRecorder,
	)
	// 按主体反查证据（回放导航元数据，design §5.7）。
	obsEvidenceLinkRepo := obspg.NewEvidenceLinkRepository(app.DB)
	obsEvidenceDetailSvc.SetEvidenceLinks(obsEvidenceLinkRepo)
	obsHandler := obshttp.NewHandler(obsQuerySvc, obsEvidenceDetailSvc)
	// 证据-主体关联（P0-3，design §5.1）：供 AI 对话/分析链路把支撑证据挂到 alert/ai_session。
	obsEvidenceLinkSvc := obsapp.NewEvidenceLinkService(obsEvidenceRepo, obsEvidenceLinkRepo)

	// 服务身份第二证据组合验证器：SigNoz 精确 service.name（主）+ CMDB 云资源名交叉（备）。
	// 人工登记/手动验证/AI 自动通道共用同一证据口径，避免多条链路验证标准分叉。
	assetServiceIdentityVerifier := assetapp.NewCompositeServiceIdentityVerifier(
		aiasset.NewServiceIdentitySigNozVerifier(integAccountRepo, obsQuerySvc),
		assetapp.NewServiceIdentityCMDBVerifier(assetResRepo),
	)
	assetServiceIdentitySvc.SetVerifier(assetServiceIdentityVerifier)
	assetServiceIdentitySvc.SetPromotionExecutor(assetpg.NewServiceIdentityPromotionExecutor(app.DB))
	assetServiceIdentitySvc.SetInventoryScanner(aiasset.NewServiceInventorySigNozScanner(integAccountRepo, signozobs.NewEndpointResolver(integCredentialRepo, integVault)))

	// Slice 5：双 provider 判定 + 组合第二证据；自动登记仍复用 Slice 4 事务。
	// 显式配置 service_identity_automation_enabled=false 时不装配自动通道，人工登记与既有 API 保持可用。
	assetServiceIdentityAutomationSvc := wireServiceIdentityAutomation(app, providerRegistry, assetServiceIdentityRepo, assetServiceIdentitySvc, assetServiceIdentityVerifier, assetAuditRecorder, assetDependencyCandidateSvc)
	assetTopologyWeaveSvc := wireTopologyWeave(app, providerRegistry, assetResRepo, assetRelationRepo, assetDependencyCandidateRepo, assetAuditRecorder)
	assetTopologyWeaveSettingsSvc := wireTopologyWeaveSettings(app, assetAuditRecorder)

	// 证据 payload 留存治理：到期/超容量只清 payload，保留审计最小元数据（design §5.7）。
	evidenceRetentionSvc := obsapp.NewEvidenceRetentionService(obsEvidenceRepo, obsAuditRecorder, obsapp.EvidenceRetentionPolicy{
		Retention: app.Cfg.AI.EvidencePayloadRetention(), BudgetBytes: app.Cfg.AI.EvidenceStorageBudget(),
	})
	analysisOutputRetentionSvc := aiapp.NewAnalysisOutputRetentionService(
		analysisOutputRepo, aiAuditRecorder, app.Cfg.AI.AnalysisOutputRetention(), app.Cfg.AI.AnalysisOutputStorageBudget(),
	)

	// AnalyzeService 早于 Observability 构造，用 setter 注入只读指标证据端口。
	aiAccountAccess := aiidentity.NewAccountAccessAuthorizer(authorizationSvc)
	aiEvidenceCollector := aiobs.NewCollectorAdapter(
		obsQuerySvc,
		obsAccountAdapter,
		aiAccountAccess,
		app.Cfg.AI.EvidenceTimeout(),
	)
	analyzeSvc.SetMetricEvidence(aiEvidenceCollector)
	aiEvidenceSnapshots := aiobs.NewSnapshotStore(obsEvidenceRepo)
	// 证据驱动的依赖候选发现：仅在 postgres_activity 快照成功落库后做 best-effort 观测；
	// 观测失败只降级记录日志，不改变证据保存或 AI 分析结果。
	aiEvidenceSnapshots.SetPostgresEvidenceObserver(aiasset.NewPostgresDependencyObserverAdapter(assetDependencyCandidateSvc))
	analyzeSvc.SetEvidenceSnapshots(aiEvidenceSnapshots, app.Cfg.AI.EvidencePayloadLimit())
	analyzeSvc.SetTimezone(app.Cfg.App.Timezone)
	analyzeSvc.SetEvidenceChainBudget(app.Cfg.AI.EvidenceChainTimeout())
	// 规则体检 MVP：告警规则只读查询走同一账号数据范围预检。
	aiRulesCollector := aiobs.NewAlertRulesCollector(
		obsQuerySvc,
		obsAccountAdapter,
		aiAccountAccess,
		app.Cfg.AI.EvidenceTimeout(),
	)

	// ---- 装配 AI 运维助手（会话 + 对话编排，流程图 §16）----
	// 对话复用工具网关做权限校验、告警读取做快照、观测取数做指标证据，
	// 回答只写入 ai_session_message，不产生任何执行动作。
	aiSessionRepo := aipg.NewSessionRepository(app.DB)
	aiChatSvc := aiapp.NewChatService(
		aiSessionRepo,
		alertReader,
		aiGateway,
		providerRegistry,
		aiEvidenceCollector,
		aiAuditRecorder,
	)
	if aiTurnLock, lockErr := aipg.NewSessionTurnLock(app.DB); lockErr != nil {
		logger.L().Warn("ai session turn lock unavailable, chat runs without serialization", logger.Error(lockErr))
	} else {
		aiChatSvc.SetSessionTurnLock(aiTurnLock)
	}
	aiChatSvc.SetEvidenceSnapshots(aiEvidenceSnapshots, app.Cfg.AI.EvidencePayloadLimit())
	wireProcessMetricsEvidence(app.Cfg, obsQuerySvc, obsAccountAdapter, aiAccountAccess, analyzeSvc, aiChatSvc)
	aiChatSvc.SetAnalysisOutputs(analysisOutputSvc)
	rdsHistoryClient := huaweiobs.NewRDSHistoryClient()
	aiPostgresCollector := aiobs.NewPostgresCollector(
		obsAccountAdapter,
		huaweiObsCreds,
		rdsHistoryClient,
		huaweiobs.NewRDSLogClient(),
		aiAccountAccess,
		app.Cfg.AI.PostgresEvidenceTimeout(),
	)
	// 应用日志证据（Slice 2）：厂商中立采集，经 observability QueryService 路由到
	// signoz/未来 lts 等日志后端；未配置日志账号时证据缺席，由覆盖度如实表达。
	aiPostgresCollector.SetHistoryRowLimit(app.Cfg.AI.PostgresEvidenceRowsLimit())
	aiPostgresCollector.SetDBLogRowLimit(app.Cfg.AI.PostgresDBLogRowsLimit())
	aiPostgresCollector.SetRDSLTSLogReader(huaweiobs.NewLTSClient())
	aiAppLogCollector := aiobs.NewApplicationLogCollector(obsAccountAdapter, obsQuerySvc, aiAccountAccess, app.Cfg.AI.ApplicationLogEvidenceTimeout())
	aiPostgresCollector.SetApplicationLogEvidence(aiAppLogCollector)
	// 调用链证据（证据完备性 P1-4b）：厂商中立 trace 采集 + RDS 实例私网坐标内存解析。
	// 坐标只用于 server.address 内存命中，绝不持久化/落日志/下推查询；未配置 traces
	// 能力账号或坐标解析失败时证据如实缺席/降级，不影响会话与日志主链路。
	aiTraceCollector := aiobs.NewTraceCollector(
		obsAccountAdapter,
		obsQuerySvc,
		aiAccountAccess,
		aiobs.NewTraceInstanceCoordinateResolver(obsAccountAdapter, huaweiObsCreds, rdsHistoryClient),
		app.Cfg.AI.TraceEvidenceTimeout(),
	)
	aiPostgresCollector.SetTraceEvidence(aiTraceCollector)
	// K8s 工作负载事件/rollout 证据（change_events K8s 侧切片，装配见 wire_k8s_events.go）。
	aiPostgresCollector.SetK8sWorkloadEvents(newK8sWorkloadEventsCollector(obsAccountAdapter, huaweiObsCreds, assetResRepo, aiAccountAccess, app.Cfg.Asset.PodInventoryEndpointTemplate))
	// P1-5 定点补查工具端口（design §7.2）：RDS 定向重查由 postgres 采集器实现，
	// trace.query/logs.query 复用同一厂商中立采集器；工具权限/数据范围/参数溯源三重校验在循环内。
	aiChatSvc.SetDiagnosticToolPorts(aiPostgresCollector, aiTraceCollector, aiAppLogCollector)
	aiServiceResolver := aiasset.NewServiceResolverAdapter(assetSvc)
	aiPostgresCollector.SetApplicationLogServiceResolver(aiServiceResolver)
	aiChatSvc.SetApplicationLogServiceResolver(aiServiceResolver)
	aiCMDBTopology := wireScenarioResourceEvidence(app, aiChatSvc, analyzeSvc, assetSvc, assetResRepo, obsAccountAdapter, huaweiObsCreds, aiAccountAccess)
	wireAlertClusterService(aiChatSvc, aiHandler, alertReader, aiCMDBTopology)
	aiPostgresCollector.SetSessionIPMatcher(aiasset.NewSessionIPMatcherAdapter(assetResRepo))
	serviceBinding := newServiceBindingWiring(app, integAccountRepo, integCredentialRepo, integVault)
	podInventory := newPodInventoryWiring(app, obsAccountAdapter, assetResRepo, huaweiObsCreds)
	podInventory.attachResolver(aiPostgresCollector, assetResRepo, serviceBinding.bindings)
	aiNetworkDepRecorder := aiasset.NewNetworkDependencyRecorderAdapter(assetDependencyCandidateSvc)
	aiChatSvc.SetNetworkDependencyRecorder(aiNetworkDepRecorder)
	assetDBAccountAttributionSvc := wireAIEvidenceP16P17(app, aiChatSvc, analyzeSvc, aiPostgresCollector, obsAccountAdapter, obsQuerySvc, aiAccountAccess, huaweiObsCreds, assetAuditRecorder, assetDependencyCandidateSvc) // P1-6/P1-7 证据端口
	analyzeSvc.SetNetworkDependencyRecorder(aiNetworkDepRecorder)
	aiChatSvc.SetPostgresEvidence(aiPostgresCollector, aiEvidenceSnapshots, app.Cfg.AI.EvidencePayloadLimit())
	analyzeSvc.SetPostgresEvidence(aiPostgresCollector, aiEvidenceSnapshots, app.Cfg.AI.EvidencePayloadLimit())
	analyzeSvc.SetEvidenceLinks(obsEvidenceLinkSvc)
	aiChatSvc.SetEvidenceLinks(obsEvidenceLinkSvc)

	// ---- 告警触发证据采集（P1-2，design §6.3）----
	// firing 入队幂等 + 频率限制；真实采集由后台 worker 异步执行，不阻塞告警接入。
	evidenceCollectSvc := aiapp.NewEvidenceCollectService(
		aipg.NewEvidenceCollectJobRepository(app.DB),
		aiPostgresCollector,
		aiEvidenceSnapshots,
		obsEvidenceLinkSvc,
		app.Cfg.AI.EvidencePayloadLimit(),
		0, // 冷却期默认 15min
	)
	evidenceCollectSvc.SetMetricEvidence(aiEvidenceCollector, aiEvidenceSnapshots)
	firingEvidenceHook := aialert.NewFiringEvidenceHook(evidenceCollectSvc)
	ingestSvc.AddFiringHook(firingEvidenceHook)
	ingestSvc.AddRecoveryHook(firingEvidenceHook)
	alertSvc.AddRecoveryHook(firingEvidenceHook)
	aiChatSvc.SetRDSBackups(aiobs.NewRDSBackupCollector(
		obsAccountAdapter,
		huaweiObsCreds,
		huaweiobs.NewRDSBackupClient(),
		aiAccountAccess,
		app.Cfg.AI.EvidenceTimeout(),
	))
	aiChatSvc.SetAlertRules(aiRulesCollector)
	// 上下文不足修复：账号发现 + 资源上下文 + 云资源发现（ops/ai-contract.md §10.12.1）。
	aiChatSvc.SetAccounts(aiintegration.NewAccountDiscovery(
		integAccountSvc, aiAccountAccess, app.Cfg.AI.EvidenceTimeout(),
	))
	aiChatSvc.SetAssets(aiasset.NewReaderAdapter(assetSvc))
	aiResourceDiscovery := aiasset.NewDiscoveryAdapter(
		assetSvc, obsAccountAdapter, aiAccountAccess, app.Cfg.AI.EvidenceTimeout(),
	)
	aiChatSvc.SetResources(aiResourceDiscovery)
	// 批次 J5a：CMDB 资产详情读取（assets.get），数据范围由 asset 应用层对象级完成。
	aiChatSvc.SetAssetDetails(aiasset.NewDetailAdapter(assetSvc, app.Cfg.AI.EvidenceTimeout()))
	// 批次 J5c/J5d：观测类自由查询工具（logs/traces/topology）集中装配，数据范围与 metrics.query 同一姿势。
	wireAIObservabilityTools(aiChatSvc, analyzeSvc, aiAppLogCollector, aiTraceCollector, aiServiceResolver, obsQuerySvc, obsAccountAdapter, aiAccountAccess, app.Cfg.AI.EvidenceTimeout())
	wireAIExecutionTools(aiChatSvc, rbSvc, execSvc, app.Cfg.AI) // 批次 L5h：runbooks.list + execution.tasks.propose
	// 批量规则体检：按规则关联资源批量取历史曲线；云产品级规则无实例维度时，
	// 复用资源发现按 namespace 兜底抽样（不再直接 no_resource_scope）。
	aiRuleHealthCollector := aiobs.NewRuleHealthCollector(
		obsQuerySvc,
		obsQuerySvc,
		obsAccountAdapter,
		aiAccountAccess,
		aiResourceDiscovery,
		app.Cfg.AI.EvidenceTimeout(),
	)
	aiChatSvc.SetRuleHealth(aiRuleHealthCollector)
	aiChatSvc.SetTurnBudget(app.Cfg.AI.TurnBudgetTimeout())
	aiChatSvc.SetEvidenceChainBudget(app.Cfg.AI.EvidenceChainTimeout())
	aiChatSvc.SetPromptTokenBudget(app.Cfg.AI.ChatPromptTokenBudgetLimit())
	aiChatSvc.SetMaxOutputTokens(app.Cfg.AI.ChatMaxOutputTokensLimit())
	aiChatSvc.SetTimezone(app.Cfg.App.Timezone)
	// 诊断引擎场景包注册（独立装配文件，见 ai_scenarios.go）。
	registerAIScenarios()
	// 相似案例记忆+知识沉淀装配提取至 wireAIMemoryKnowledge（规模纪律）；
	// 记忆管理（§10.19）：管理员检索案例并手动停用/启用；回答检索仍按归属用户隔离。
	aiMemorySvc, aiKnowledgeHandler, aiMemoryHandler := wireAIMemoryKnowledge(app, app.Cfg.AI, alertReader, aiAuditRecorder, providerRegistry, aiChatSvc, analyzeSvc)
	aiChatHandler := aihttp.NewChatHandler(aiChatSvc)

	// 证据缺口治理（证据完备性 P2-1，闭环 C）：聚合视图只读；探测 worker 默认关闭，装配见 wire_gap_probe.go。
	evidenceGaps := wireEvidenceGaps(app, analysisOutputRepo, integAccountRepo, integCredentialRepo, integVault, obsAccountAdapter, assetResRepo, huaweiObsCreds, providerRegistry, execSvc, aiAuditRecorder)

	// CES 告警拉取装配提取至 wireAlertSync（规模纪律，同 wireAIMemoryKnowledge 先例）。
	alertSyncSvc := wireAlertSync(app, alertSourceRepo, ingestSvc, sourceSvc, alertSvc, alertHandler, alertAuditRecorder, obsQuerySvc, authorizationSvc, integAccountSvc, integAccountRepo, integCredentialRepo, integVault)

	assetSyncBatchRepo := assetpg.NewSyncBatchRepository(app.DB)
	assetDiscoveryAdapter := assetobs.NewDiscoveryAdapter(obsQuerySvc)
	assetIntegAdapter := assetinteg.NewAccountAdapter(integAccountRepo, integCapabilityRepo)
	// AI 资源读取/发现的对象级数据范围与指标取数同口径。
	assetSvc.SetDataScope(assetauthz.NewAdapter(authorizationSvc), assetIntegAdapter)
	// 批次 W7b：资源指标查询端口（继承观测模块账号解析/证据/审计链）。
	assetSvc.SetMetricsQueryPort(assetobsmetrics.NewAdapter(obsQuerySvc))
	assetSvc.SetLogsQueryPorts(assetobsmetrics.NewAdapter(obsQuerySvc), assetIntegAdapter)
	// 注入进程级 context 与数据范围授权端口，使用单一强制依赖构造器完成装配。
	rootCtx, rootCancel := context.WithCancel(context.Background())
	if auditRetentionWorker != nil {
		auditRetentionWorker.Start(rootCtx, app.Cfg.Audit.RetentionScanInterval())
		logger.L().Info("audit retention worker started", logger.Int("retention_days", app.Cfg.Audit.RetentionDays))
	}
	defer rootCancel()
	assetSyncSvc := wireAssetSyncService(assetAppRepo, assetResRepo, assetSyncBatchRepo, assetDiscoveryAdapter, assetIntegAdapter, assetAuditRecorder, authorizationSvc, rootCtx)
	// 批次 W9b：依赖候选 decay worker——proposed 长期未观测自动 expired（lifecycle 轻量模式，默认关闭）。
	assetapp.StartCandidateExpiryWorker(rootCtx, assetDependencyCandidateRepo, assetAuditRecorder, app.Cfg.Asset.CandidateExpiryDays, time.Duration(app.Cfg.Asset.CandidateExpiryScanIntervalS)*time.Second)
	startTopologyWeaveWorker(rootCtx, app.Cfg.Asset, assetTopologyWeaveSvc, assetTopologyWeaveSettingsSvc)
	startTopologyWeaveLifecycleWorker(rootCtx, app.Cfg.Asset, assetResRepo, assetRelationRepo, assetDependencyCandidateRepo, assetpg.NewResolutionNegativeRepository(app.DB), assetAuditRecorder, assetTopologyWeaveSettingsSvc)
	// 批次 X5b：trace 依赖证据扫描（adr 步骤 6）——config-gated 默认关闭，判定在 helper 内。
	wireTraceDependencyScan(rootCtx, app.Cfg.Asset, obsAccountAdapter, obsProviderRegistry, obsEvidenceRepo, obsAuditRecorder, assetDependencyCandidateSvc)
	podInventory.Start(rootCtx, app)
	serviceBinding.Start(rootCtx, app)
	alertAssetBackfillSvc.Start(rootCtx, 10*time.Minute)
	evidenceGaps.probe.Start(rootCtx, app)
	assetHandler := assethttp.NewHandler(assetSvc, assetRuleSvc, assetSyncSvc, assetTopologySvc, assetDependencyCandidateSvc)
	assetHandler.SetServiceIdentityCandidateService(assetServiceIdentitySvc)
	assetHandler.SetDBAccountAttributionService(assetDBAccountAttributionSvc)
	assetHandler.SetServiceIdentityAutomationService(assetServiceIdentityAutomationSvc)
	assetHandler.SetTopologyWeaveService(assetTopologyWeaveSvc)
	assetHandler.SetTopologyWeaveSettingsService(assetTopologyWeaveSettingsSvc)

	// 数据库只读直连（证据完备性 P2-2）：凭据登记管理面始终装配；
	// 采集链/诊断回流仅 ai.postgres_direct_enabled=true 时注入（默认关闭）。
	wirePostgresDirect(app, integVault, obsEvidenceRepo, obsEvidenceDetailSvc, evidenceCollectSvc, aiChatSvc, analyzeSvc, assetHandler)

	var alertSyncWorker *alertapp.AlertSyncWorker
	if app.Cfg.AlertSync.WorkerEnabled {
		alertSyncWorker = alertapp.NewAlertSyncWorker(alertSourceRepo, alertSyncSvc, app.Cfg.AlertSync.ScanInterval())
		alertSyncWorker.Start(rootCtx)
		logger.L().Info("alert sync worker started",
			logger.String("owner_id", alertSyncInstanceID()),
			logger.Int("scan_interval_s", int(app.Cfg.AlertSync.ScanInterval().Seconds())),
		)
	}

	// W4c：静默到期自动恢复 worker——单实例默认启用，显式配置 false 关闭。
	var silenceExpiryWorker *alertapp.SilenceExpiryWorker
	if app.Cfg.AlertSilence.WorkerEnabled {
		silenceExpiryWorker = alertapp.NewSilenceExpiryWorker(alertSvc, app.Cfg.AlertSilence.ScanInterval())
		silenceExpiryWorker.Start(rootCtx)
		logger.L().Info("silence expiry worker started",
			logger.Int("scan_interval_s", int(app.Cfg.AlertSilence.ScanInterval().Seconds())))
	}

	evidenceCollectWorker := aiapp.NewEvidenceCollectWorker(evidenceCollectSvc, 0, 0, 0)
	evidenceCollectWorker.Start(rootCtx)
	logger.L().Info("evidence collect worker started")
	evidenceRetentionWorker := obsapp.NewEvidenceRetentionWorker(evidenceRetentionSvc, app.Cfg.AI.RetentionCleanupInterval())
	evidenceRetentionWorker.Start(rootCtx)
	analysisOutputRetentionWorker := aiapp.NewAnalysisOutputRetentionWorker(analysisOutputRetentionSvc, app.Cfg.AI.RetentionCleanupInterval())
	analysisOutputRetentionWorker.Start(rootCtx)
	// 批次 14A：嵌入回填循环——向量禁用时零成本空转，启用时补扫 NULL 游标。
	go aiapp.StartEmbeddingBackfillLoop(rootCtx, aiMemorySvc, 10*time.Minute)
	logger.L().Info("retention cleanup workers started",
		logger.Int("cleanup_interval_s", int(app.Cfg.AI.RetentionCleanupInterval().Seconds())),
		logger.Int("evidence_retention_days", int(app.Cfg.AI.EvidencePayloadRetention().Hours()/24)),
		logger.Int64("evidence_budget_bytes", app.Cfg.AI.EvidenceStorageBudget()),
	)

	// ---- 装配 Inspection 限界上下文（巡检策略/运行/发现/建议 + 证据链分析）----
	notifSvc, notifHandler := assembleNotification(app.DB, auditSvc)
	notifRetryWorker := assembleNotificationRetryWorker(app.Cfg, notifSvc, app.DB, rootCtx)
	execFinishNotifier := wireNotificationEventSubscriptions(app.Cfg, notifSvc, app.DB, ingestSvc, alertSvc)
	knowledgeHandler, knowledgeDocSvc := wireKnowledge(app, auditSvc, aiChatSvc)
	inspectionHandler, inspectionScheduler, inspectionRunSvc := wireInspection(app, auditSvc, obsQuerySvc, assetAppRepo, integAccountRepo,
		notifSvc, execSvc, execDispatchSvc, ingestSvc, assetResRepo, assetRelationRepo, providerRegistry, execFinishNotifier, rootCtx, rbSvc, knowledgeDocSvc)
	startExecutionWorkers(rootCtx, app.Cfg.Execution, execLifecycleWorker, execCloudRunWorker, execKubeExecWorker, execDBExecWorker)

	ticketHandler, ticketSvc := wireTicket(app, auditSvc, providerRegistry, notifSvc)
	// 批次 G1 数据范围：工单列表/详情/写动作按"无 alert 链接全员可见 OR 本人相关 OR 告警派生链"收窄；
	// 与 alert/execution 同一适配器实例（接口结构化满足）。
	ticketSvc.SetOwnerTeamScopeResolver(alertidentity.NewOwnerTeamScopeResolver(authorizationSvc))
	approvalHandler, approvalSvc := wireApproval(app, auditSvc)
	wireExecutionApproval(execSvc, approvalSvc)
	changeHandler, changeSvc, releaseEventSvc := wireChangeWithReleaseEvents(app, auditSvc, approvalSvc, execSvc, alertRepo, providerRegistry, assetSvc, podInventory, rootCtx)
	wireCodeArtsReleaseEnrichment(rootCtx, app, releaseEventSvc, integAccountRepo, integCredentialRepo, integVault)
	setInspectionChangeEvidence(inspectionRunSvc, changeSvc)
	wireAIEvidenceAugmentations(aiChatSvc, analyzeSvc, changeSvc, releaseEventSvc, assetAppRepo, assetResRepo, assetRelationRepo, authorizationSvc, obsEvidenceLinkRepo, obsEvidenceDetailSvc, app.Cfg.AI.EvidenceTimeout())
	aiRegistrar := aihttp.NewRegistrar(aiHandler, aiChatHandler, aiKnowledgeHandler, aiMemoryHandler, authorizationSvc)
	aiRegistrar.SetEvidenceGapHandler(evidenceGaps.handler)
	registrars := []server.RouteRegistrar{
		identityhttp.NewRegistrar(identityHandler, authorizationSvc),
		aiRegistrar,
		assethttp.NewRegistrar(assetHandler, authorizationSvc),
		audithttp.NewRegistrar(auditHandler, authorizationSvc),
		alerthttp.NewRegistrar(alertHandler, alertIngestHandler, authorizationSvc),
		exechttp.NewRegistrar(execHandler, execAgentHandler, authorizationSvc),
		rbhttp.NewRegistrar(rbHandler, authorizationSvc),
		dashhttp.NewRegistrar(dashboardHandler, authorizationSvc),
		integhttp.NewRegistrar(integHandler, authorizationSvc),
		obshttp.NewRegistrar(obsHandler, authorizationSvc),
		inspectionhttp.NewRegistrar(inspectionHandler, authorizationSvc),
		notifhttp.NewRegistrar(notifHandler, authorizationSvc),
		knowledgehttp.NewRegistrar(knowledgeHandler, authorizationSvc),
		tickethttp.NewRegistrar(ticketHandler, authorizationSvc),
		todohttp.NewRegistrar(wireTodo(approvalSvc, execSvc, alertSvc, ticketSvc), authorizationSvc),
		incidenthttp.NewRegistrar(wireIncident(app, auditSvc, alertEventRepo, knowledgeDocSvc), authorizationSvc),
		approvalhttp.NewRegistrar(approvalHandler, authorizationSvc),
		changehttp.NewRegistrar(changeHandler, authorizationSvc),
	}

	engine := server.NewEngine(server.Options{
		Cfg:           app.Cfg,
		DB:            app.DB,
		Redis:         app.Redis,
		MigrationDir:  app.MigrationDir,
		Authenticator: authenticator,
		Registrars:    registrars,
		StartedAt:     startedAt,
	})

	srv := server.New(app.Cfg.Server, engine)

	// 启动 server（后台 goroutine），主 goroutine 监听信号。
	errCh := make(chan error, 1)
	go func() { errCh <- srv.Run() }()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)

	select {
	case s := <-sigCh:
		logger.L().Info("signal received, shutting down", logger.String("signal", s.String()))
	case err := <-errCh:
		if err != nil {
			logger.L().Error("http server exited with error", logger.Error(err))
		}
	}

	// 1. 取消进程级 context：在途后台同步 goroutine 收到 runCtx 取消，
	//    discovery 循环退出，finalize 用独立短 ctx 落终态。
	rootCancel()
	// 2. 停止接收新 HTTP 请求并处理在途请求。
	shutdownTimeout := time.Duration(app.Cfg.Server.ShutdownTimeoutS) * time.Second
	if shutdownTimeout <= 0 {
		shutdownTimeout = 10 * time.Second
	}
	httpShutdownCtx, cancelHTTP := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancelHTTP()
	if err := srv.Shutdown(httpShutdownCtx); err != nil {
		logger.L().Error("server shutdown error", logger.Error(err))
	}
	// 3. 后台同步等待使用独立预算，避免 HTTP drain 吃掉 finalize 时间。
	syncShutdownCtx, cancelSync := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancelSync()
	if !assetSyncSvc.WaitContext(syncShutdownCtx) {
		logger.L().Warn("asset sync shutdown wait timed out")
	}
	if evidenceCollectWorker != nil && !evidenceCollectWorker.WaitContext(syncShutdownCtx) {
		logger.L().Warn("evidence collect worker shutdown wait timeout")
	}
	if evidenceRetentionWorker != nil && !evidenceRetentionWorker.WaitContext(syncShutdownCtx) {
		logger.L().Warn("evidence retention worker shutdown wait timeout")
	}
	if analysisOutputRetentionWorker != nil && !analysisOutputRetentionWorker.WaitContext(syncShutdownCtx) {
		logger.L().Warn("analysis output retention worker shutdown wait timeout")
	}
	if silenceExpiryWorker != nil && !silenceExpiryWorker.WaitContext(syncShutdownCtx) {
		logger.L().Warn("silence expiry worker shutdown wait timed out")
	}
	if alertSyncWorker != nil && !alertSyncWorker.WaitContext(syncShutdownCtx) {
		logger.L().Warn("alert sync worker shutdown wait timed out")
	}
	if auditRetentionWorker != nil && !auditRetentionWorker.WaitContext(syncShutdownCtx) {
		logger.L().Warn("audit retention worker shutdown timeout")
	}
	if inspectionScheduler != nil && !inspectionScheduler.WaitContext(syncShutdownCtx) {
		logger.L().Warn("inspection scheduler shutdown wait timed out")
	}
	if notifRetryWorker != nil && !notifRetryWorker.WaitContext(syncShutdownCtx) {
		logger.L().Warn("notification retry worker shutdown wait timed out")
	}
	// kubeexec 在途执行 goroutine 持有 WebSocket 流——rootCtx 取消级联断流后，
	// 等待终态落账完成（断流即失败语义，budget 不适用）；cloudrun/lifecycle
	// 无在途持有态，维持既有取消语义不挂等待。
	if execKubeExecWorker != nil {
		execKubeExecWorker.WaitContext(syncShutdownCtx)
	}
	if execDBExecWorker != nil {
		execDBExecWorker.WaitContext(syncShutdownCtx)
	}
	// 批次 14B：span 排空在全部落账后（终态不丢）；复用 syncShutdownCtx 残余预算。
	shutdownTelemetry(syncShutdownCtx, telemetryProvider)
	logger.L().Info("aiops-api stopped")
}
