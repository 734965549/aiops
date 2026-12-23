package main

import (
	aiapp "github.com/734965549/aiops/internal/ai/application"
	aiasset "github.com/734965549/aiops/internal/ai/infrastructure/asset"
	aiidentity "github.com/734965549/aiops/internal/ai/infrastructure/identity"
	aiobs "github.com/734965549/aiops/internal/ai/infrastructure/observability"
	assetapp "github.com/734965549/aiops/internal/asset/application"
	assetdomain "github.com/734965549/aiops/internal/asset/domain"
	"github.com/734965549/aiops/internal/bootstrap"
	obsinteg "github.com/734965549/aiops/internal/observability/infrastructure/integration"
	huaweiobs "github.com/734965549/aiops/internal/observability/infrastructure/provider/huawei"
)

// wireScenarioResourceEvidence 装配 CMDB 资源关系与 ELB 后端健康明细证据端口（Chat/Analyze 共用）。
func wireScenarioResourceEvidence(app *bootstrap.App, aiChatSvc *aiapp.ChatService, analyzeSvc *aiapp.AnalyzeService,
	assetSvc *assetapp.AssetService, assetResRepo assetdomain.ResourceRepository,
	obsAccountAdapter *obsinteg.AccountAdapter, huaweiObsCreds *huaweiobs.CredentialProvider,
	aiAccountAccess *aiidentity.AccountAccessAuthorizer) *aiasset.CMDBTopologyAdapter {
	cmdb := aiasset.NewCMDBTopologyAdapter(assetSvc)
	aiChatSvc.SetCMDBTopology(cmdb)
	analyzeSvc.SetCMDBTopology(cmdb)
	elb := aiobs.NewELBBackendHealthCollector(obsAccountAdapter, huaweiObsCreds, huaweiobs.NewELBBackendHealthClient(),
		aiAccountAccess, aiasset.NewELBBackendResourceEnricher(assetResRepo), app.Cfg.AI.EvidenceTimeout())
	aiChatSvc.SetELBBackendHealth(elb)
	analyzeSvc.SetELBBackendHealth(elb)
	return cmdb
}
