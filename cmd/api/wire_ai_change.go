package main

import (
	"time"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	aiasset "github.com/734965549/aiops/internal/ai/infrastructure/asset"
	aichange "github.com/734965549/aiops/internal/ai/infrastructure/change"
	aiidentity "github.com/734965549/aiops/internal/ai/infrastructure/identity"
	aiobs "github.com/734965549/aiops/internal/ai/infrastructure/observability"
	assetdomain "github.com/734965549/aiops/internal/asset/domain"
	changeapp "github.com/734965549/aiops/internal/change/application"
	obsapp "github.com/734965549/aiops/internal/observability/application"
	obspg "github.com/734965549/aiops/internal/observability/infrastructure/persistence"
)

// wireAIEvidenceAugmentations 装配 AI 证据增强端口：
// W10a 变更源采集与 W10d 会话级证据复用读路，chat/analyze 按各自语义注入。
func wireAIEvidenceAugmentations(aiChatSvc *aiapp.ChatService, analyzeSvc *aiapp.AnalyzeService,
	changeSvc *changeapp.Service, releaseEventSvc *changeapp.ReleaseEventService,
	assetAppRepo assetdomain.ApplicationRepository, assetResRepo assetdomain.ResourceRepository,
	assetRelationRepo assetdomain.ResourceRelationRepository, authzChecker aiidentity.AuthorizationChecker,
	obsEvidenceLinkRepo *obspg.EvidenceLinkRepository, obsEvidenceDetailSvc *obsapp.EvidenceDetailService, evidenceTimeout time.Duration) {
	adapter := aichange.NewRecentChangesAdapter(changeSvc)
	// 步骤 13：发版事件双源、上下游/资源关联解析、逐条数据范围过滤。
	relevance := aiasset.NewChangeRelevanceAdapter(assetAppRepo, assetResRepo, assetRelationRepo)
	scope := aiidentity.NewChangeScopeAuthorizer(authzChecker)
	adapter.SetReleaseEvents(releaseEventSvc)
	adapter.SetReleaseObservations(releaseEventSvc)
	adapter.SetContextResolver(relevance)
	adapter.SetReleaseResolver(relevance)
	adapter.SetScopeAuthorizer(scope)
	aiChatSvc.SetRecentChanges(adapter)
	analyzeSvc.SetRecentChanges(adapter)
	// 批次 J5b/步骤 13：变更浏览（changes.list）含发版事件与逐条数据范围过滤。
	listAdapter := aichange.NewListAdapter(changeSvc, evidenceTimeout)
	listAdapter.SetReleaseEvents(releaseEventSvc)
	listAdapter.SetReleaseObservations(releaseEventSvc)
	listAdapter.SetScopeAuthorizer(scope)
	aiChatSvc.SetChangeList(listAdapter)
	aiChatSvc.SetSessionEvidenceReader(aiobs.NewSessionEvidenceReader(obsEvidenceLinkRepo, obsEvidenceDetailSvc))
}
