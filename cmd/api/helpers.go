package main

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"context"
	aiapp "github.com/734965549/aiops/internal/ai/application"
	aialert "github.com/734965549/aiops/internal/ai/infrastructure/alert"
	aiasset "github.com/734965549/aiops/internal/ai/infrastructure/asset"
	aichange "github.com/734965549/aiops/internal/ai/infrastructure/change"
	aiidentity "github.com/734965549/aiops/internal/ai/infrastructure/identity"
	inspectionai "github.com/734965549/aiops/internal/ai/infrastructure/inspection"
	knowledgeai "github.com/734965549/aiops/internal/ai/infrastructure/knowledge"
	aiobs "github.com/734965549/aiops/internal/ai/infrastructure/observability"
	aipersistence "github.com/734965549/aiops/internal/ai/infrastructure/persistence"
	aipg "github.com/734965549/aiops/internal/ai/infrastructure/persistence"
	aihttp "github.com/734965549/aiops/internal/ai/interfaces/http"
	"github.com/734965549/aiops/internal/ai/toolgateway"
	alertapp "github.com/734965549/aiops/internal/alert/application"
	alertdomain "github.com/734965549/aiops/internal/alert/domain"
	alertidentity "github.com/734965549/aiops/internal/alert/infrastructure/identity"
	alertidem "github.com/734965549/aiops/internal/alert/infrastructure/webhookidempotency"
	approvalapp "github.com/734965549/aiops/internal/approval/application"
	approvalaudit "github.com/734965549/aiops/internal/approval/infrastructure/audit"
	approvalpg "github.com/734965549/aiops/internal/approval/infrastructure/persistence"
	approvalhttp "github.com/734965549/aiops/internal/approval/interfaces/http"
	assetapp "github.com/734965549/aiops/internal/asset/application"
	assetdomain "github.com/734965549/aiops/internal/asset/domain"
	assetpg "github.com/734965549/aiops/internal/asset/infrastructure/persistence"
	auditapp "github.com/734965549/aiops/internal/audit/application"
	auditpg "github.com/734965549/aiops/internal/audit/infrastructure/persistence"
	"github.com/734965549/aiops/internal/bootstrap"
	changeapp "github.com/734965549/aiops/internal/change/application"
	changeai "github.com/734965549/aiops/internal/change/infrastructure/ai"
	changealert "github.com/734965549/aiops/internal/change/infrastructure/alertadapter"
	changeasset "github.com/734965549/aiops/internal/change/infrastructure/assetadapter"
	changeaudit "github.com/734965549/aiops/internal/change/infrastructure/audit"
	changeexec "github.com/734965549/aiops/internal/change/infrastructure/execution"
	changepg "github.com/734965549/aiops/internal/change/infrastructure/persistence"
	changehttp "github.com/734965549/aiops/internal/change/interfaces/http"
	dashapp "github.com/734965549/aiops/internal/dashboard/application"
	dashinfra "github.com/734965549/aiops/internal/dashboard/infrastructure"
	dashaiadapter "github.com/734965549/aiops/internal/dashboard/infrastructure/aiadapter"
	dashassetmetrics "github.com/734965549/aiops/internal/dashboard/infrastructure/assetmetrics"
	dashhttp "github.com/734965549/aiops/internal/dashboard/interfaces/http"
	execapp "github.com/734965549/aiops/internal/execution/application"
	execdomain "github.com/734965549/aiops/internal/execution/domain"
	execcloudrun "github.com/734965549/aiops/internal/execution/infrastructure/cloudrun"
	execdbexec "github.com/734965549/aiops/internal/execution/infrastructure/dbexec"
	execkubeexec "github.com/734965549/aiops/internal/execution/infrastructure/kubeexec"
	identityapp "github.com/734965549/aiops/internal/identity/application"
	incidentapp "github.com/734965549/aiops/internal/incident/application"
	incidentalert "github.com/734965549/aiops/internal/incident/infrastructure/alertadapter"
	incidentaudit "github.com/734965549/aiops/internal/incident/infrastructure/audit"
	incidentkb "github.com/734965549/aiops/internal/incident/infrastructure/knowledgeadapter"
	incidentpg "github.com/734965549/aiops/internal/incident/infrastructure/persistence"
	incidenthttp "github.com/734965549/aiops/internal/incident/interfaces/http"
	inspectionapp "github.com/734965549/aiops/internal/inspection/application"
	inspectionalerttrigger "github.com/734965549/aiops/internal/inspection/infrastructure/alerttrigger"
	inspectionasset "github.com/734965549/aiops/internal/inspection/infrastructure/asset"
	inspectionaudit "github.com/734965549/aiops/internal/inspection/infrastructure/audit"
	inspectionchange "github.com/734965549/aiops/internal/inspection/infrastructure/change"
	inspectionexec "github.com/734965549/aiops/internal/inspection/infrastructure/execution"
	inspectioninteg "github.com/734965549/aiops/internal/inspection/infrastructure/integration"
	inspectionobs "github.com/734965549/aiops/internal/inspection/infrastructure/observability"
	inspectionpg "github.com/734965549/aiops/internal/inspection/infrastructure/persistence"
	inspectionref "github.com/734965549/aiops/internal/inspection/infrastructure/reference"
	inspectionhttp "github.com/734965549/aiops/internal/inspection/interfaces/http"
	integdomain "github.com/734965549/aiops/internal/integration/domain"
	integrationdomain "github.com/734965549/aiops/internal/integration/domain"
	knowledgeapp "github.com/734965549/aiops/internal/knowledge/application"
	knowledgeaudit "github.com/734965549/aiops/internal/knowledge/infrastructure/audit"
	knowledgepg "github.com/734965549/aiops/internal/knowledge/infrastructure/persistence"
	knowledgehttp "github.com/734965549/aiops/internal/knowledge/interfaces/http"
	notifapp "github.com/734965549/aiops/internal/notification/application"
	notifalert "github.com/734965549/aiops/internal/notification/infrastructure/alert"
	notifaudit "github.com/734965549/aiops/internal/notification/infrastructure/audit"
	notifexec "github.com/734965549/aiops/internal/notification/infrastructure/execution"
	notifpersistence "github.com/734965549/aiops/internal/notification/infrastructure/persistence"
	notifhttp "github.com/734965549/aiops/internal/notification/interfaces/http"
	obsapp "github.com/734965549/aiops/internal/observability/application"
	obsaudit "github.com/734965549/aiops/internal/observability/infrastructure/audit"
	obsinteg "github.com/734965549/aiops/internal/observability/infrastructure/integration"
	obspg "github.com/734965549/aiops/internal/observability/infrastructure/persistence"
	obsprovider "github.com/734965549/aiops/internal/observability/infrastructure/provider"
	esobs "github.com/734965549/aiops/internal/observability/infrastructure/provider/elasticsearch"
	huaweiobs "github.com/734965549/aiops/internal/observability/infrastructure/provider/huawei"
	lokiobs "github.com/734965549/aiops/internal/observability/infrastructure/provider/loki"
	promobs "github.com/734965549/aiops/internal/observability/infrastructure/provider/prometheus"
	signozobs "github.com/734965549/aiops/internal/observability/infrastructure/provider/signoz"
	rbapp "github.com/734965549/aiops/internal/runbook/application"
	rbdomain "github.com/734965549/aiops/internal/runbook/domain"
	ticketapp "github.com/734965549/aiops/internal/ticket/application"
	ticketinfra "github.com/734965549/aiops/internal/ticket/infrastructure"
	ticketai "github.com/734965549/aiops/internal/ticket/infrastructure/ai"
	ticketaudit "github.com/734965549/aiops/internal/ticket/infrastructure/audit"
	ticketpg "github.com/734965549/aiops/internal/ticket/infrastructure/persistence"
	tickethttp "github.com/734965549/aiops/internal/ticket/interfaces/http"
	todoapp "github.com/734965549/aiops/internal/todo/application"
	todosources "github.com/734965549/aiops/internal/todo/infrastructure/sources"
	todohttp "github.com/734965549/aiops/internal/todo/interfaces/http"
	"github.com/734965549/aiops/pkg/config"
	"github.com/734965549/aiops/pkg/logger"
	"github.com/734965549/aiops/pkg/telemetry"
	"gorm.io/gorm"
)

func alertSyncInstanceID() string {
	host, _ := os.Hostname()
	return fmt.Sprintf("api:%s:%d", strings.TrimSpace(host), os.Getpid())
}

func providerSeeds(providers []config.AIProviderConfig) []aiapp.ProviderSeed {
	seeds := make([]aiapp.ProviderSeed, 0, len(providers))
	for _, p := range providers {
		seeds = append(seeds, aiapp.ProviderSeed{
			ID:          p.ID,
			Name:        p.Name,
			Type:        p.Type,
			BaseURL:     p.BaseURL,
			Model:       p.Model,
			APIKey:      p.APIKey,
			TimeoutMS:   p.TimeoutMS,
			Headers:     p.Headers,
			Enabled:     p.Enabled,
			Description: p.Description,
		})
	}
	return seeds
}

// assembleNotification 装配 Notification 上下文（批次 3.5）。service 同时暴露给巡检等上下文的端口适配。
func assembleNotification(db *gorm.DB, auditSvc *auditapp.OperationAuditService) (*notifapp.Service, *notifhttp.Handler) {
	svc := notifapp.NewService(
		notifpersistence.NewChannelRepository(db),
		notifpersistence.NewTemplateRepository(db),
		notifpersistence.NewMessageRepository(db),
		notifapp.NewSenderRegistry(nil),
		notifaudit.NewRecorder(auditSvc),
	)
	return svc, notifhttp.NewHandler(svc)
}

// assembleNotificationRetryWorker 装配通知自动重试 worker（波次 2）：单实例默认启用，
// 显式配置 false 关闭。maxAttempts/baseBackoff 无论 worker 是否启用都注入
// service——新建消息的 max_attempts 由此决定，worker 只是消费者；未启用时语义
// 等同 v1 手动重发。
func assembleNotificationRetryWorker(cfg *config.Config, svc *notifapp.Service, db *gorm.DB, rootCtx context.Context) *notifapp.RetryWorker {
	svc.ConfigureRetry(cfg.Notification.MaxAttempts(), cfg.Notification.BaseBackoff())
	if !cfg.Notification.RetryWorkerEnabled {
		return nil
	}
	worker := notifapp.NewRetryWorker(svc, notifpersistence.NewMessageRepository(db),
		cfg.Notification.BaseBackoff(), cfg.Notification.BatchSize())
	worker.Start(rootCtx, cfg.Notification.ScanInterval())
	logger.L().Info("notification retry worker started",
		logger.Int("scan_interval_s", int(cfg.Notification.ScanInterval().Seconds())),
		logger.Int("max_attempts", cfg.Notification.MaxAttempts()))
	return worker
}

// wireNotificationEventSubscriptions 装配告警/执行事件通知订阅（波次 2，全局配置绑定）：
// 通道未配置时订阅器静默跳过。告警噪音控制按告警合并摘要——firing 仅
// OccurrenceCount==1 通知、recovered 经发送记录去重（契约 §4 事件目录）。
// 返回执行终态订阅器供 SetFinishHook 接线（需在 execSvc 装配后完成）。
func wireNotificationEventSubscriptions(cfg *config.Config, notifSvc *notifapp.Service, db *gorm.DB,
	ingestSvc *alertapp.IngestService, alertSvc *alertapp.AlertService) *notifexec.FinishNotifier {
	alertEvtSub := notifalert.NewEventSubscriber(notifSvc, notifpersistence.NewMessageRepository(db),
		cfg.Notification.AlertEventsChannelID, cfg.Notification.AlertEventsTemplateID)
	if alertEvtSub.Enabled() {
		ingestSvc.AddFiringHook(alertEvtSub)
		ingestSvc.AddRecoveryHook(alertEvtSub)
		alertSvc.AddRecoveryHook(alertEvtSub)
		logger.L().Info("alert event notification subscription enabled")
	}
	execFinishNotifier := notifexec.NewFinishNotifier(notifSvc,
		cfg.Notification.ExecutionEventsChannelID, cfg.Notification.ExecutionEventsTemplateID)
	if execFinishNotifier.Enabled() {
		logger.L().Info("execution finish notification subscription enabled")
	}
	return execFinishNotifier
}

// inspectionNotifierAdapter 将巡检通知端口适配到 Notification service（方向：inspection 定义端口，装配层适配）。
type inspectionNotifierAdapter struct {
	svc *notifapp.Service
}

func (a inspectionNotifierAdapter) SendNotification(ctx context.Context, cmd inspectionapp.NotificationSendCommand) error {
	_, err := a.svc.Send(ctx, notifapp.SendCommand{
		ChannelID: cmd.ChannelID, TemplateID: cmd.TemplateID, Vars: cmd.Vars,
		Title: cmd.Title, Content: cmd.Content, SourceType: cmd.SourceType, SourceID: cmd.SourceID,
	})
	return err
}

// inspectionCore 是巡检限界上下文的装配产物（3.7d 抽取：main.go 行数预算）。
type inspectionCore struct {
	policySvc  *inspectionapp.PolicyService
	runSvc     *inspectionapp.RunService
	recSvc     *inspectionapp.RecommendationService
	runRepo    *inspectionpg.RunRepository
	policyRepo *inspectionpg.PolicyRepository
}

// assembleInspectionCore 构建巡检上下文的服务装配；跨模块回写与 worker
// 启动副作用保留在 main.go（依赖 execSvc/rootCtx 的装配顺序约束）。
// analysisModel 为批次 N1 巡检 AI 分析端口，nil 时恒走规则路径。
func assembleInspectionCore(db *gorm.DB, auditSvc *auditapp.OperationAuditService, obsQuerySvc *obsapp.QueryService,
	assetAppRepo assetdomain.ApplicationRepository, integAccountRepo integrationdomain.AccountRepository,
	notifSvc *notifapp.Service, execSvc *execapp.TaskService,
	assetResRepo assetdomain.ResourceRepository, assetRelationRepo assetdomain.ResourceRelationRepository,
	analysisModel inspectionapp.AnalysisModelPort, aiAnalysisEnabled bool,
	runbookSvc *rbapp.TemplateService, knowledgeDocSvc *knowledgeapp.DocumentService) inspectionCore {
	policyRepo := inspectionpg.NewPolicyRepository(db)
	runRepo := inspectionpg.NewRunRepository(db)
	findingRepo := inspectionpg.NewFindingRepository(db)
	recRepo := inspectionpg.NewRecommendationRepository(db)
	artifactUOW := inspectionpg.NewArtifactUnitOfWork(db)
	auditRecorder := inspectionaudit.NewRecorder(auditSvc)
	obsAdapter := inspectionobs.NewQueryAdapter(obsQuerySvc)
	// 批次 N1：规则分析器承载采集与兜底分析，AIAnalyzer 叠加模型路径——
	// 模型缺席/失败/输出非法时回退规则，行为与纯规则装配逐字节一致。
	analyzer := inspectionapp.NewAIAnalyzer(inspectionapp.NewEvidenceAnalyzer(obsAdapter), analysisModel, aiAnalysisEnabled)
	catalog := inspectionasset.NewApplicationCatalogAdapter(assetAppRepo)
	catalog.SetResources(assetResRepo)      // 批次 N7：metrics dimensions 真实化
	catalog.SetRelations(assetRelationRepo) // 同源：T1+ depends_on 依赖来源服务候选
	accountScope := inspectioninteg.NewAccountScopeAdapter(integAccountRepo)
	policySvc := inspectionapp.NewPolicyService(policyRepo, catalog, auditRecorder)
	runSvc := inspectionapp.NewRunService(
		policyRepo, runRepo, findingRepo, recRepo,
		analyzer, auditRecorder, artifactUOW,
		inspectionNotifierAdapter{svc: notifSvc},
		catalog, accountScope,
		inspectionasset.NewTopologyAdapter(assetResRepo, assetRelationRepo),
	)
	runSvc.SetResourceCatalog(catalog) // 批次 N7：维度目标解析
	runSvc.SetServiceResolver(catalog) // 趋势/同源：别名缺失时回退应用名候选
	execAdapter := inspectionexec.NewAdapter(execSvc)
	recSvc := inspectionapp.NewRecommendationService(recRepo, execAdapter, auditRecorder)
	// W1c：转执行写路径事务合并（任务创建+建议状态更新单事务）。
	recSvc.SetArtifactUnitOfWork(artifactUOW)
	// 批次 W1b：accept/dismiss 事件通知（复用策略级 notify 绑定，best-effort）。
	recSvc.SetTransitionNotifier(inspectionNotifierAdapter{svc: notifSvc}, runRepo, policyRepo)
	// 建议关联 Runbook/知识库与效果回写（2026-12-23）：跨上下文经只读适配端口。
	refAdapter := inspectionref.NewAdapter(runbookSvc, knowledgeDocSvc)
	recSvc.SetReferenceValidator(refAdapter)
	recSvc.SetKnowledgeEffectFeedback(refAdapter)
	return inspectionCore{policySvc: policySvc, runSvc: runSvc, recSvc: recSvc, runRepo: runRepo, policyRepo: policyRepo}
}

// wireInspection 装配巡检模块的运行时接线：核心服务、firing 钩子、执行回写、
// HTTP handler 与可选定时调度 worker。从 main.go 迁入（文件规模硬上限），
// 语义与迁入前逐行一致；批次 N1 在此接入巡检 AI 分析模型端口。
func wireInspection(app *bootstrap.App, auditSvc *auditapp.OperationAuditService, obsQuerySvc *obsapp.QueryService,
	assetAppRepo assetdomain.ApplicationRepository, integAccountRepo integrationdomain.AccountRepository,
	notifSvc *notifapp.Service, execSvc *execapp.TaskService, execDispatchSvc *execapp.DispatchService,
	ingestSvc *alertapp.IngestService, assetResRepo assetdomain.ResourceRepository, assetRelationRepo assetdomain.ResourceRelationRepository,
	providerRegistry *toolgateway.ProviderRegistry, execFinishNotifier execapp.ExecutionFinishHook, rootCtx context.Context,
	runbookSvc *rbapp.TemplateService, knowledgeDocSvc *knowledgeapp.DocumentService) (*inspectionhttp.Handler, *inspectionapp.SchedulerWorker, *inspectionapp.RunService) {
	inspectionCore := assembleInspectionCore(app.DB, auditSvc, obsQuerySvc, assetAppRepo, integAccountRepo, notifSvc, execSvc, assetResRepo, assetRelationRepo,
		inspectionai.NewAnalysisModelAdapter(providerRegistry), app.Cfg.Inspection.AIAnalysis(), runbookSvc, knowledgeDocSvc)
	inspectionPolicySvc := inspectionCore.policySvc
	inspectionRunSvc := inspectionCore.runSvc
	inspectionRecSvc := inspectionCore.recSvc
	inspectionRunRepo := inspectionCore.runRepo
	inspectionPolicyRepo := inspectionCore.policyRepo
	// W1a：告警 firing 自动触发巡检（匹配账号/资源类型/应用三维，
	// best-effort 不阻塞告警接入主链路）。
	ingestSvc.AddFiringHook(inspectionalerttrigger.NewHook(inspectionPolicyRepo, inspectionRunSvc))
	// 执行完成回写巡检建议终态（execution -> inspection 单向经端口，避免反向 import）。
	execSvc.SetInspectionResultWriter(inspectionRecSvc)
	execDispatchSvc.SetInspectionResultWriter(inspectionRecSvc)
	execSvc.SetFinishHook(execFinishNotifier)
	execDispatchSvc.SetFinishHook(execFinishNotifier)
	handler := inspectionhttp.NewHandler(inspectionPolicySvc, inspectionRunSvc, inspectionRecSvc)
	// 巡检定时调度 worker：单实例默认启用，显式配置 false 关闭；多实例/水平扩展只保留一个后台 worker 实例（与 alert_sync 口径一致）。
	var scheduler *inspectionapp.SchedulerWorker
	if app.Cfg.Inspection.SchedulerEnabled {
		scheduler = inspectionapp.NewSchedulerWorker(inspectionPolicyRepo, inspectionRunRepo, inspectionRunSvc)
		scheduler.Start(rootCtx, app.Cfg.Inspection.SchedulerScanInterval())
		logger.L().Info("inspection scheduler worker started",
			logger.Int("scan_interval_s", int(app.Cfg.Inspection.SchedulerScanInterval().Seconds())))
	}
	return handler, scheduler, inspectionRunSvc
}

// wireKnowledge 装配知识库模块（批次 N4），并注入 AI 对话检索端口（N4d）。
// 从 main.go 迁入（文件规模硬上限）。

// wireAIMemoryKnowledge 装配相似案例记忆与知识沉淀（阶段 1/2 闭环）：
// 反馈沉淀 + 对话/分析前检索注入；检索失败只降级（memory_status=error）不阻断回答主链路。
// 批次 14A 向量增强——embedding_model 空串时 SetVectorSearch 内部判空无操作
// （纯关键词路径，默认）；pgvector 列缺失时运行期探测禁用，三重 fail-soft 闭环。
func wireAIMemoryKnowledge(app *bootstrap.App, cfg config.AIConfig, alertReader aiapp.AlertReader,
	aiAuditRecorder aiapp.AuditRecorder, providerRegistry *toolgateway.ProviderRegistry,
	aiChatSvc *aiapp.ChatService, analyzeSvc *aiapp.AnalyzeService) (*aiapp.MemoryService, *aihttp.KnowledgeHandler, *aihttp.MemoryHandler) {
	aiMemoryRepo := aipg.NewMemoryCaseRepository(app.DB)
	aiMemorySvc := aiapp.NewMemoryService(aiMemoryRepo, alertReader)
	aiMemorySvc.SetAudit(aiAuditRecorder)
	aiMemorySvc.SetVectorSearch(providerRegistry, "", cfg.EmbeddingModel, cfg.EmbeddingDimensionValue())
	aiChatSvc.SetMemory(aiMemorySvc)
	analyzeSvc.SetMemory(aiMemorySvc)
	// 会话只读分享（§10.18）：token 只存哈希，访问者需登录 + app:ai:chat。
	aiChatSvc.SetShares(aipg.NewSessionShareRepository(app.DB))
	// 知识沉淀（阶段 2）：管理员审核 draft/active/disabled，只有 active 注入回答；
	// 反馈聚合把确认有效的记忆案例转成待审核 draft（不覆盖已 active 条目）。
	aiKnowledgeSvc := aiapp.NewKnowledgeService(aipg.NewKnowledgeItemRepository(app.DB), aiAuditRecorder)
	aiKnowledgeSvc.SetMemorySource(aiMemoryRepo)
	aiChatSvc.SetKnowledge(aiKnowledgeSvc)
	return aiMemorySvc, aihttp.NewKnowledgeHandler(aiKnowledgeSvc), aihttp.NewMemoryHandler(aiMemorySvc)
}

func wireKnowledge(app *bootstrap.App, auditSvc *auditapp.OperationAuditService, aiChatSvc *aiapp.ChatService) (*knowledgehttp.Handler, *knowledgeapp.DocumentService) {
	docRepo := knowledgepg.NewDocumentRepository(app.DB)
	versionRepo := knowledgepg.NewVersionRepository(app.DB)
	svc := knowledgeapp.NewDocumentService(docRepo, versionRepo, knowledgeaudit.NewRecorder(auditSvc))
	// 批次 W8a：注入分类仓储（分类校验/反馈/分类管理生效）。
	svc.SetCategoryRepository(knowledgepg.NewCategoryRepository(app.DB))
	// 批次 N4d：知识库文档注入 AI 对话（published 摘要进 system prompt）。
	if aiChatSvc != nil {
		aiChatSvc.SetKnowledgeDocs(knowledgeai.NewDocSearchAdapter(svc))
	}
	// 批次 W3c：返回 service 供 incident 复盘知识沉淀端口复用（同一进程内模块化单体）。
	return knowledgehttp.NewHandler(svc), svc
}

// buildAlertIdemStore 构建告警 ingest 幂等存储：Redis 可用时用 Redis（多副本去重），
// 否则按 redis.required 决定 fail-closed 或降级进程内内存实现（仅 dev）。
func buildAlertIdemStore(app *bootstrap.App) alertidem.Store {
	if app.Redis != nil {
		// 幂等等待窗口应明显大于 HTTP 写超时，避免慢 ingest 时重放请求提前超时。
		idemMaxWait := max(time.Duration(app.Cfg.Server.WriteTimeoutS)*time.Second+60*time.Second, 90*time.Second)
		return alertidem.NewRedisStore(app.Redis, alertidem.Config{
			DefaultMaxWait: idemMaxWait,
		})
	}
	if app.Cfg.Redis.Required {
		logger.L().Fatal("redis is required for alert webhook ingest idempotency (multi-pod X-Request-ID dedup)")
	}
	logger.L().Warn("redis unavailable: alert webhook idempotency uses in-process memory store (dev only, never use in prod)")
	return alertidem.NewMemoryStore()
}

// wireApproval 装配平台级审批引擎（批次 W4a）；返回 service 供变更/执行订阅终态。
func wireApproval(app *bootstrap.App, auditSvc *auditapp.OperationAuditService) (*approvalhttp.Handler, *approvalapp.Service) {
	repo := approvalpg.NewRepository(app.DB)
	svc := approvalapp.NewService(repo)
	svc.SetAuditRecorder(approvalaudit.NewRecorder(auditSvc))
	return approvalhttp.NewHandler(svc), svc
}

// wireExecutionApproval 批次 L5c 高风险审批门禁接线：execution 提交端口 + listener 回推
// （change 同先例——wireExecutionServices 早于 wireApproval 执行，注入只能在两者齐备后进行）。
func wireExecutionApproval(execSvc *execapp.TaskService, approvalSvc *approvalapp.Service) {
	execSvc.SetApprovalSubmitter(approvalSvc)
	approvalSvc.RegisterListener(execSvc)
}

// wireChange 装配变更与发布管理模块（批次 W4b）。
// 双向衔接：change 经 ApprovalSubmitter 端口提交审批；approval 经 DecisionListener 回推变更状态。
func wireChange(app *bootstrap.App, auditSvc *auditapp.OperationAuditService, approvalSvc *approvalapp.Service,
	execSvc *execapp.TaskService, alertRepo alertdomain.AlertRepository, providerRegistry *toolgateway.ProviderRegistry,
	assetSvc *assetapp.AssetService) (*changehttp.Handler, *changeapp.Service) {
	repo := changepg.NewRepository(app.DB)
	svc := changeapp.NewService(repo)
	svc.SetAuditRecorder(changeaudit.NewRecorder(auditSvc))
	if assetSvc != nil {
		svc.SetApplicationDimensionResolver(changeasset.NewDimensionResolver(assetSvc))
	}
	svc.SetStepRepository(changepg.NewStepRepository(app.DB))
	svc.SetRiskStatsRepository(repo)
	if alertRepo != nil {
		svc.SetAlertRiskPort(changealert.NewRiskPort(alertRepo))
	}
	if execSvc != nil {
		svc.SetExecutionTaskCreator(changeexec.NewAdapter(execSvc))
	}
	if approvalSvc != nil {
		svc.SetApprovalSubmitter(approvalSvc)
		approvalSvc.RegisterListener(svc)
	}
	handler := changehttp.NewHandler(svc)
	if providerRegistry != nil {
		handler.SetRiskAnalysisModel(changeai.NewRiskModelAdapter(providerRegistry))
	}
	return handler, svc
}

// wireAIEvidenceP16P17 装配证据完备性 P1-6/P1-7 端口（main.go 行数预算保护提取）。
// P1-6（design §7.2）：应用指标（连接池/JVM 线程，按 k8s 资源属性过滤）+ RDS 实例参数
// （log_disconnections/超时参数真实值）两个只读工具采集端口。
// P1-7（design §5.5）：数据库账号归属登记链——登记表用例、trace 扫描 k8sattributes
// 绑定锚定、采集内存阶段（哈希前）账号×工作负载共现候选上报；候选人工确认后生效。
func wireAIEvidenceP16P17(
	app *bootstrap.App,
	aiChatSvc *aiapp.ChatService,
	analyzeSvc *aiapp.AnalyzeService,
	aiPostgresCollector *aiobs.PostgresCollector,
	obsAccountAdapter *obsinteg.AccountAdapter,
	obsQuerySvc *obsapp.QueryService,
	aiAccountAccess aiapp.AccountAccessAuthorizer,
	huaweiObsCreds *huaweiobs.CredentialProvider,
	assetAuditRecorder assetapp.AuditRecorder,
	candidateSvc *assetapp.DependencyCandidateService,
) *assetapp.DBAccountAttributionService {
	appMetricsCollector := aiobs.NewApplicationMetricsCollector(
		obsAccountAdapter, obsQuerySvc, aiAccountAccess, app.Cfg.AI.EvidenceTimeout(),
	)
	rdsParametersCollector := aiobs.NewRDSParametersCollector(
		obsAccountAdapter, huaweiObsCreds, huaweiobs.NewRDSParametersClient(), aiAccountAccess, app.Cfg.AI.EvidenceTimeout(),
	)
	aiChatSvc.SetDiagnosticAppMetrics(appMetricsCollector)
	aiChatSvc.SetRDSParameters(rdsParametersCollector)
	if analyzeSvc != nil {
		analyzeSvc.SetApplicationMetrics(appMetricsCollector)
		analyzeSvc.SetRDSParameters(rdsParametersCollector)
	}
	candidateSvc.SetServiceWorkloadBindings(assetpg.NewServiceWorkloadBindingRepository(app.DB))
	svc := assetapp.NewDBAccountAttributionService(assetpg.NewDBAccountAttributionRepository(app.DB), assetAuditRecorder)
	aiPostgresCollector.SetDBAccountCooccurrenceRecorder(aiasset.NewDBAccountAttributionRecorderAdapter(svc))
	return svc
}

// wireAIEvidenceAugmentations 装配 AI 证据增强端口：
// W10a 变更源采集与 W10d 会话级证据复用读路，chat/analyze 按各自语义注入。
func wireAIEvidenceAugmentations(aiChatSvc *aiapp.ChatService, analyzeSvc *aiapp.AnalyzeService, changeSvc *changeapp.Service,
	obsEvidenceLinkRepo *obspg.EvidenceLinkRepository, obsEvidenceDetailSvc *obsapp.EvidenceDetailService, evidenceTimeout time.Duration) {
	adapter := aichange.NewRecentChangesAdapter(changeSvc)
	aiChatSvc.SetRecentChanges(adapter)
	analyzeSvc.SetRecentChanges(adapter)
	// 批次 J5b：变更浏览（changes.list），数据范围与变更管理 UI 同口径。
	aiChatSvc.SetChangeList(aichange.NewListAdapter(changeSvc, evidenceTimeout))
	aiChatSvc.SetSessionEvidenceReader(aiobs.NewSessionEvidenceReader(obsEvidenceLinkRepo, obsEvidenceDetailSvc))
}

// wireAIObservabilityTools 装配 AI 对话的观测类自由查询工具（批次 J5c/J5d）：
// logs.search / traces.search / topology.get 三工具依赖完全相同（查询服务+账号解析+对象级授权+超时），
// 集中装配避免 main.go 行数膨胀；数据范围均与 metrics.query 同一姿势。
func wireAIObservabilityTools(aiChatSvc *aiapp.ChatService, analyzeSvc *aiapp.AnalyzeService,
	appLogs aiapp.ApplicationLogEvidencePort, traces aiapp.TraceEvidencePort, resolver aiapp.ApplicationLogServiceResolver,
	obsQuerySvc *obsapp.QueryService,
	obsAccountAdapter *obsinteg.AccountAdapter, aiAccountAccess *aiidentity.AccountAccessAuthorizer, evidenceTimeout time.Duration) {
	aiChatSvc.SetLogSearch(aiobs.NewLogSearchAdapter(obsQuerySvc, obsAccountAdapter, aiAccountAccess, evidenceTimeout))
	aiChatSvc.SetTraceSearch(aiobs.NewTraceSearchAdapter(obsQuerySvc, obsAccountAdapter, aiAccountAccess, evidenceTimeout))
	topology := aiobs.NewTopologyGetAdapter(obsQuerySvc, obsAccountAdapter, aiAccountAccess, evidenceTimeout)
	aiChatSvc.SetTopologyGet(topology)
	if analyzeSvc != nil {
		analyzeSvc.SetObservationEvidencePorts(appLogs, traces, topology, resolver)
	}
}

// wireRCConfirmations 装配根因人工确认服务（批次 W10c）：仓储+数据范围校验复用 alertReader。
func wireRCConfirmations(db *gorm.DB, alertReader *aialert.ReaderAdapter, audit aiapp.AuditRecorder) *aiapp.RootCauseConfirmationService {
	return aiapp.NewRootCauseConfirmationService(aipersistence.NewRCConfirmationRepository(db), alertReader, audit)
}

// wireTodo 装配待办聚合层（批次 W5）：各模块供数适配器在此注入，聚合层不反向耦合。
func wireTodo(approvalSvc *approvalapp.Service, execSvc *execapp.TaskService, alertSvc *alertapp.AlertService, ticketSvc *ticketapp.Service) *todohttp.Handler {
	svc := todoapp.NewService()
	if approvalSvc != nil {
		svc.RegisterSource(todoapp.CategoryApproval, todosources.NewApprovalSource(approvalSvc))
		svc.RegisterSource(todoapp.CategoryMine, todosources.NewMineApprovalSource(approvalSvc))
	}
	if execSvc != nil {
		svc.RegisterSource(todoapp.CategoryExecution, todosources.NewExecutionSource(execSvc))
	}
	if alertSvc != nil {
		svc.RegisterSource(todoapp.CategoryAlert, todosources.NewAlertSource(alertSvc))
	}
	if ticketSvc != nil {
		svc.RegisterSource(todoapp.CategoryTicket, todosources.NewTicketSource(ticketSvc))
	}
	return todohttp.NewHandler(svc)
}

// wireIncident 装配事件管理模块（批次 W3）。
func wireIncident(app *bootstrap.App, auditSvc *auditapp.OperationAuditService, alertEvents alertdomain.AlertEventRepository, knowledgeDocs *knowledgeapp.DocumentService) *incidenthttp.Handler {
	repo := incidentpg.NewRepository(app.DB)
	svc := incidentapp.NewService(repo)
	svc.SetAuditRecorder(incidentaudit.NewRecorder(auditSvc))
	svc.SetAlertTimelineReader(incidentalert.NewTimelineReader(alertEvents))
	if knowledgeDocs != nil {
		svc.SetKnowledgeDraftCreator(incidentkb.NewDraftCreator(knowledgeDocs))
	}
	return incidenthttp.NewHandler(svc)
}

// ticketNotifierAdapter 将工单通知端口适配到 Notification service（方向：ticket 定义端口，装配层适配；批次 X2）。
type ticketNotifierAdapter struct {
	svc *notifapp.Service
}

func (a ticketNotifierAdapter) SendNotification(ctx context.Context, cmd ticketapp.NotificationSendCommand) error {
	_, err := a.svc.Send(ctx, notifapp.SendCommand{
		ChannelID: cmd.ChannelID, TemplateID: cmd.TemplateID, Vars: cmd.Vars,
		Title: cmd.Title, Content: cmd.Content, SourceType: cmd.SourceType, SourceID: cmd.SourceID,
	})
	return err
}

// wireTicket 装配工单模块（批次 W2）。
func wireTicket(app *bootstrap.App, auditSvc *auditapp.OperationAuditService, providerRegistry *toolgateway.ProviderRegistry, notifSvc *notifapp.Service) (*tickethttp.Handler, *ticketapp.Service) {
	repo := ticketpg.NewRepository(app.DB)
	svc := ticketapp.NewService(repo)
	svc.SetAuditRecorder(ticketaudit.NewRecorder(auditSvc))
	// 批次 X2：工单事件通知（创建/流转/指派）——全局配置绑定通道，空绑定即静默跳过。
	if app.Cfg.Notification.TicketEventsChannelID != "" {
		svc.SetNotifier(ticketNotifierAdapter{svc: notifSvc},
			app.Cfg.Notification.TicketEventsChannelID, app.Cfg.Notification.TicketEventsTemplateID)
		logger.L().Info("ticket event notification binding enabled")
	}
	// 批次 X4：附件本地存储 v1——attachment_dir 空即功能关闭（诚实降级，
	// 端点 503）；构造失败降级关闭并记日志，不阻断进程启动（与功能默认关闭语义一致）。
	if dir := app.Cfg.Ticket.AttachmentDir; dir != "" {
		if storage, err := ticketinfra.NewLocalAttachmentStorage(dir); err != nil {
			logger.L().Warn("ticket attachment storage disabled: init failed", logger.Error(err))
		} else {
			svc.SetAttachmentStorage(storage, app.Cfg.Ticket.AttachmentMaxBytes)
			logger.L().Info("ticket attachment storage enabled (single-instance local disk)")
		}
	}
	handler := tickethttp.NewHandler(svc)
	// 批次 W2d：AI 摘要模型端口（与巡检分析同一先例的结构化单发）。
	handler.SetSummaryModel(ticketai.NewSummaryModelAdapter(providerRegistry))
	return handler, svc
}

// newAuditRetentionWorker 构造审计保留 worker（批次 N3c）：retention_days=0 返回 nil（默认关闭），
// 启用即接受链前缀截断语义（ops/audit-contract.md §8）。
// assembleAuditService 构造操作审计服务并注入链校验/全量导出扫描端口
// （批次 F6a：main.go 规模硬顶纪律，装配细节从 main.go 收拢）。
func assembleAuditService(auditRepo *auditpg.OperationAuditRepository) *auditapp.OperationAuditService {
	svc := auditapp.NewOperationAuditService(auditRepo)
	svc.SetChainScanner(auditRepo)
	svc.SetExportStreamer(auditRepo)
	return svc
}

func newAuditRetentionWorker(app *bootstrap.App, auditRepo *auditpg.OperationAuditRepository, auditSvc *auditapp.OperationAuditService) *auditapp.RetentionWorker {
	if app.Cfg.Audit.RetentionDays <= 0 {
		return nil
	}
	w := auditapp.NewRetentionWorker(auditRepo, auditSvc, app.Cfg.Audit.RetentionDays)
	// 批次 W1c：archive_dir 非空时装配归档导出——删除前先行出库，导出失败 fail-closed。
	if archiver := auditapp.NewArchiver(app.Cfg.Audit.ArchiveDir); archiver != nil {
		w.SetArchiver(archiver)
	}
	return w
}

// parseIntKeyring 把配置中的字符串版本键（"1".."255"）转为 int 键环；非法键忽略（严格起见在 config 校验层拒绝更好，v1 容忍忽略并记日志）。
func parseIntKeyring(in map[string]string) map[int]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[int]string, len(in))
	for k, v := range in {
		n, err := strconv.Atoi(strings.TrimSpace(k))
		if err != nil || n <= 0 || n > 255 {
			logger.L().Warn("integration keyring entry ignored: invalid version", logger.String("version_key", k))
			continue
		}
		out[n] = v
	}
	return out
}

// wireDashboard 装配 Dashboard 聚合与 AI 重点风险（批次 W6：main.go 行数约束提取）。
func wireDashboard(app *bootstrap.App,
	alertRepo alertdomain.AlertRepository,
	execTaskRepo execdomain.TaskRepository,
	assetAppRepo assetdomain.ApplicationRepository,
	assetResRepo assetdomain.ResourceRepository,
	rbTemplateRepo rbdomain.TemplateRepository,
	providerRegistry *toolgateway.ProviderRegistry,
	assetSvc *assetapp.AssetService,
	authorizationSvc *identityapp.AuthorizationService,
) *dashhttp.Handler {
	stats := &dashinfra.RepoStatsReader{
		Alerts: alertRepo, Tasks: execTaskRepo, Apps: assetAppRepo, Resources: assetResRepo, Templates: rbTemplateRepo,
		Changes: changepg.NewRepository(app.DB), Incidents: incidentpg.NewRepository(app.DB),
	}
	// 批次 2：三个服务共享同一范围解析适配器（告警派生块按 owner_team 收窄）。
	scopeResolver := alertidentity.NewOwnerTeamScopeResolver(authorizationSvc)
	summarySvc := dashapp.NewSummaryService(stats)
	summarySvc.SetOwnerTeamScopeResolver(scopeResolver)
	focusSvc := dashapp.NewAIFocusService(stats, dashaiadapter.NewFocusModelAdapter(providerRegistry))
	focusSvc.SetOwnerTeamScopeResolver(scopeResolver)
	trendsSvc := dashapp.NewTrendsService(stats, dashassetmetrics.NewAdapter(assetSvc))
	trendsSvc.SetOwnerTeamScopeResolver(scopeResolver)
	handler := dashhttp.NewHandler(summarySvc)
	handler.SetFocusService(focusSvc)
	handler.SetTrendsService(trendsSvc)
	return handler
}

// traceDependencyScanAdapter 把 observability 扫描服务适配为 asset 扫描端口（批次 X5b）。
// 类型映射是唯一的适配职责——两边观测结构同构但分属各自上下文，不互相 import。
type traceDependencyScanAdapter struct {
	svc *obsapp.TraceScanService
}

func (a traceDependencyScanAdapter) ScanOnce(ctx context.Context, windowSeconds int64, perAccountLimit int) ([]assetapp.ObservedTraceDependencyInput, error) {
	observations, err := a.svc.ScanOnce(ctx, windowSeconds, perAccountLimit)
	if err != nil {
		return nil, err
	}
	out := make([]assetapp.ObservedTraceDependencyInput, 0, len(observations))
	for _, obs := range observations {
		out = append(out, assetapp.ObservedTraceDependencyInput{
			AccountID: obs.AccountID, ServiceName: obs.ServiceName, DBSystem: obs.DBSystem,
			ServerAddress: obs.ServerAddress, ServerPort: obs.ServerPort, DBName: obs.DBName,
			EvidenceID: obs.EvidenceID, ObservedAt: obs.ObservedAt,
			Namespace: obs.Namespace, ClusterName: obs.ClusterName, CloudAccountIDs: obs.CloudAccountIDs,
		})
	}
	return out, nil
}

// wireProcessMetricsEvidence 装配进程级证据采集（批次 X6，W10b，ops/ai-contract.md §10.25.1）。
// config 门控默认关闭：未经真实实例校准的能力不默认可用。开启后 analyze/chat
// 两路同源注入——发现端口复用证据链的账号解析与数据范围预检。
func wireProcessMetricsEvidence(
	cfg *config.Config,
	queries *obsapp.QueryService,
	accounts *obsinteg.AccountAdapter,
	access aiapp.AccountAccessAuthorizer,
	analyzeSvc *aiapp.AnalyzeService,
	chatSvc *aiapp.ChatService,
) {
	enabled := cfg.AI.ProcessMetricsEnabledValue()
	if !enabled {
		return
	}
	adapter := aiobs.NewProcessDiscoveryAdapter(queries, accounts, access, cfg.AI.EvidenceTimeout())
	analyzeSvc.SetProcessMetricsEvidence(adapter, true)
	chatSvc.SetProcessMetricsEvidence(adapter, true)
}

// wireTraceDependencyScan 装配 trace 依赖证据扫描 worker（批次 X5b，adr 步骤 6）。
// config-gated 默认关闭；启用即启动周期扫描——db.system+server.address 双非空 span
// 经双端确定性解析写入 T3 依赖候选。多实例只应单实例启用（契约登记）。
func wireTraceDependencyScan(
	rootCtx context.Context,
	cfg config.AssetConfig,
	accounts *obsinteg.AccountAdapter,
	providers obsapp.ProviderRegistry,
	evidenceRepo *obspg.EvidenceRepository,
	auditRecorder *obsaudit.Recorder,
	candidateSvc *assetapp.DependencyCandidateService,
) {
	if !cfg.TraceScanEnabled {
		return
	}
	scanSvc := obsapp.NewTraceScanService(accounts, providers, evidenceRepo, auditRecorder)
	worker := assetapp.NewTraceDependencyScanWorker(
		traceDependencyScanAdapter{svc: scanSvc}, candidateSvc,
		int64(cfg.TraceScanWindowSeconds), cfg.TraceScanPerAccountLimit,
	)
	interval := time.Duration(cfg.TraceScanIntervalSeconds) * time.Second
	if interval <= 0 {
		interval = 900 * time.Second
	}
	go worker.Start(rootCtx, interval)
	logger.L().Info("trace dependency scan worker started",
		logger.Int("window_seconds", cfg.TraceScanWindowSeconds), logger.Int("interval_seconds", int(interval.Seconds())))
}

// assembleObsProviderRegistry 装配 Observability provider 注册表（批次 7c 起独立成函数，
// 控制 main.go 规模）。各端点解析器共享 integration credential repo + vault；
// 未配置凭证的账号在 adapter 内回退 fake scaffold。
func assembleObsProviderRegistry(huaweiObsCreds *huaweiobs.CredentialProvider, credentialRepo integdomain.CredentialRepository, vault integdomain.CredentialVault) *obsprovider.Registry {
	return obsprovider.DefaultRegistry(
		huaweiObsCreds,
		signozobs.NewEndpointResolver(credentialRepo, vault),
		promobs.NewEndpointResolver(credentialRepo, vault),
		lokiobs.NewEndpointResolver(credentialRepo, vault),
		esobs.NewEndpointResolver(credentialRepo, vault),
	)
}

// assembleExecutionWorkers 执行模块后台 worker 装配（main.go 行数预算保护提取）。
// lifecycle：心跳超时 offline+租约过期回收重派；cloudrun（批次 9）：cloud_run_command
// 平台直连 worker，凭据链走 integration 账号+凭据引用+Vault，adapter 调度查询由
// postgres TaskRepository 实现（与 rollback transactor 同范式，setter 注入）。
// 这些 worker 面向单实例默认启用；多实例/水平扩展必须由部署形态显式收敛为单 worker 实例。
func assembleExecutionWorkers(
	cfg config.ExecutionConfig,
	dispatch *execapp.DispatchService,
	agents execdomain.AgentRepository,
	leases execdomain.LeaseRepository,
	tasks execdomain.TaskRepository,
	steps execdomain.StepRepository,
	mediums execdomain.MediumRepository,
	adapterTasks execdomain.AdapterDispatchRepository,
	accounts integrationdomain.AccountRepository,
	credentials integrationdomain.CredentialRepository,
	vault integrationdomain.CredentialVault,
	audit execapp.AuditRecorder,
) (*execapp.AgentLifecycleWorker, *execapp.CloudRunWorker, *execapp.KubeExecWorker, *execapp.DBExecWorker) {
	var lifecycle *execapp.AgentLifecycleWorker
	if cfg.LifecycleWorkerEnabled {
		lifecycle = execapp.NewAgentLifecycleWorker(
			agents, leases, tasks, steps, audit,
			cfg.AgentOfflineAfter(), cfg.LifecycleScanInterval(),
		)
	}
	var cloudrun *execapp.CloudRunWorker
	if cfg.CloudRunWorkerEnabled {
		resolver := execcloudrun.NewCredentialResolver(accounts, credentials, vault)
		cloudrun = execapp.NewCloudRunWorker(dispatch, mediums, execcloudrun.NewCOCClient(), resolver, audit, cfg.CloudRunScanInterval())
		cloudrun.SetAdapterTasks(adapterTasks)
	}
	var kubeexec *execapp.KubeExecWorker
	if cfg.KubeExecWorkerEnabled {
		resolver := execkubeexec.NewCredentialResolver(accounts, credentials, vault)
		kubeexec = execapp.NewKubeExecWorker(dispatch, mediums, execkubeexec.NewClient(), resolver, audit, cfg.KubeExecScanInterval())
		kubeexec.SetAdapterTasks(adapterTasks)
	}
	var dbexec *execapp.DBExecWorker
	if cfg.DBExecWorkerEnabled {
		resolver := execdbexec.NewCredentialResolver(accounts, credentials, vault)
		dbexec = execapp.NewDBExecWorker(dispatch, mediums, execdbexec.NewClient(), resolver, audit, cfg.DBExecScanInterval())
		dbexec.SetAdapterTasks(adapterTasks)
	}
	return lifecycle, cloudrun, kubeexec, dbexec
}

// startExecutionWorkers 启动执行模块后台 worker 并记录日志（main.go 行数预算保护提取）。
func startExecutionWorkers(ctx context.Context, cfg config.ExecutionConfig, lifecycle *execapp.AgentLifecycleWorker, cloudrun *execapp.CloudRunWorker, kubeexec *execapp.KubeExecWorker, dbexec *execapp.DBExecWorker) {
	if lifecycle != nil {
		lifecycle.Start(ctx)
		logger.L().Info("execution agent lifecycle worker started",
			logger.Int("scan_interval_s", int(cfg.LifecycleScanInterval().Seconds())),
		)
	}
	if cloudrun != nil {
		cloudrun.Start(ctx)
		logger.L().Info("execution cloudrun worker started",
			logger.Int("scan_interval_s", int(cfg.CloudRunScanInterval().Seconds())),
		)
	}
	if kubeexec != nil {
		kubeexec.Start(ctx)
		logger.L().Info("execution kubeexec worker started",
			logger.Int("scan_interval_s", int(cfg.KubeExecScanInterval().Seconds())),
		)
	}
	if dbexec != nil {
		dbexec.Start(ctx)
		logger.L().Info("execution dbexec worker started",
			logger.Int("scan_interval_s", int(cfg.DBExecScanInterval().Seconds())),
		)
	}
}

// initTelemetry 批次 14B：OTel 初始化——必须在任何 span 产生之前调用（全局 provider 注册语义）。
// Enabled=false 返回 (nil, nil)；Shutdown 判空无操作，业务面零路径变化。
func initTelemetry(ctx context.Context, cfg config.TelemetryConfig, version string) (*telemetry.Provider, error) {
	provider, err := telemetry.Init(ctx, cfg, version)
	if err != nil {
		return nil, err
	}
	if provider != nil {
		logger.L().Info("opentelemetry tracing enabled",
			logger.String("endpoint", cfg.EndpointValue()),
			logger.String("service_name", cfg.ServiceNameValue()),
		)
	}
	return provider, nil
}

// shutdownTelemetry span 批处理器排空——须在全部 worker 落账后调用（终态 span 不丢失）。
func shutdownTelemetry(ctx context.Context, provider *telemetry.Provider) {
	if provider == nil {
		return
	}
	if err := provider.Shutdown(ctx); err != nil {
		logger.L().Warn("telemetry shutdown degraded", logger.Error(err))
	}
}

// setInspectionChangeEvidence 注入巡检近期变更证据端口（在变更服务装配后调用）。
func setInspectionChangeEvidence(runSvc *inspectionapp.RunService, changeSvc *changeapp.Service) {
	if runSvc == nil || changeSvc == nil {
		return
	}
	runSvc.SetChangeEvidence(inspectionchange.NewAdapter(changeSvc))
}
