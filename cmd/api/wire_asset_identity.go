package main

import (
	"context"

	aiasset "github.com/734965549/aiops/internal/ai/infrastructure/asset"
	"github.com/734965549/aiops/internal/ai/toolgateway"
	assetapp "github.com/734965549/aiops/internal/asset/application"
	assetaudit "github.com/734965549/aiops/internal/asset/infrastructure/audit"
	assetpg "github.com/734965549/aiops/internal/asset/infrastructure/persistence"
	"github.com/734965549/aiops/internal/bootstrap"
	"github.com/734965549/aiops/pkg/logger"
)

// wireServiceIdentityAutomation 装配 Slice 5 服务身份 AI 自动登记通道（自 main.go 提取以守住行数预算，装配语义不变）。
// 双 provider 判定 + 组合第二证据；自动登记仍复用 Slice 4 事务。
// 显式配置 service_identity_automation_enabled=false 时返回 nil，人工登记与既有 API 保持可用。
func wireServiceIdentityAutomation(
	app *bootstrap.App,
	providerRegistry *toolgateway.ProviderRegistry,
	identityRepo *assetpg.ServiceIdentityCandidateRepository,
	identitySvc *assetapp.ServiceIdentityCandidateService,
	verifier *assetapp.CompositeServiceIdentityVerifier,
	auditRecorder *assetaudit.Recorder,
	candidateSvc *assetapp.DependencyCandidateService,
) *assetapp.ServiceIdentityAutomationService {
	if !app.Cfg.AI.ServiceIdentityAutomationEnabledValue() {
		return nil
	}
	automationRepo := assetpg.NewServiceIdentityAutomationRepository(app.DB)
	automationSvc := assetapp.NewServiceIdentityAutomationService(
		identityRepo,
		automationRepo,
		identitySvc,
		verifier,
		aiasset.NewServiceIdentityDualJudgeAdapter(providerRegistry),
		assetpg.NewServiceIdentityAutomationRollbackExecutor(app.DB),
		auditRecorder,
	)
	automationSvc.SetPolicy(app.Cfg.AI.ServiceIdentityAutomationMinObserved(), app.Cfg.AI.ServiceIdentityAutomationConfidence())
	candidateSvc.SetServiceIdentityAutomationMinObserved(app.Cfg.AI.ServiceIdentityAutomationMinObserved())
	trigger := func(ctx context.Context, identityID string) {
		if _, err := automationSvc.EvaluateTriggeredCandidate(ctx, identityID); err != nil {
			logger.From(ctx).Warn("service identity automation failed", logger.String("identity_id", identityID), logger.Error(err))
		}
	}
	candidateSvc.SetServiceIdentityAutomationTrigger(trigger)
	identitySvc.SetAutomationTrigger(trigger)
	return automationSvc
}
