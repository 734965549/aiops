package main

import (
	alertapp "github.com/734965549/aiops/internal/alert/application"
	alertdomain "github.com/734965549/aiops/internal/alert/domain"
	alertidentity "github.com/734965549/aiops/internal/alert/infrastructure/identity"
	alertinteg "github.com/734965549/aiops/internal/alert/infrastructure/integration"
	alertobs "github.com/734965549/aiops/internal/alert/infrastructure/observability"
	alertpg "github.com/734965549/aiops/internal/alert/infrastructure/persistence"
	alerthttp "github.com/734965549/aiops/internal/alert/interfaces/http"
	"github.com/734965549/aiops/internal/bootstrap"
	identityapp "github.com/734965549/aiops/internal/identity/application"
	integapp "github.com/734965549/aiops/internal/integration/application"
	obsapp "github.com/734965549/aiops/internal/observability/application"
)

// wireAlertSync 装配 CES 告警拉取（Alert 端口 -> Observability 适配 -> 共享租约）。
// 从 main.go 抽离以控制装配入口文件规模（规模纪律，同 wireAIMemoryKnowledge 先例）。
func wireAlertSync(
	app *bootstrap.App,
	alertSourceRepo alertdomain.AlertSourceRepository,
	ingestSvc *alertapp.IngestService,
	sourceSvc *alertapp.SourceService,
	alertSvc *alertapp.AlertService,
	alertHandler *alerthttp.Handler,
	alertAuditRecorder alertapp.AuditRecorder,
	obsQuerySvc *obsapp.QueryService,
	authorizationSvc *identityapp.AuthorizationService,
	integAccountSvc *integapp.AccountService,
) *alertapp.AlertSyncService {
	alertSyncLeaseRepo := alertpg.NewAlertSyncLeaseRepository(app.DB)
	sourceSvc.SetAccountReader(alertinteg.NewAccountReader(integAccountSvc))
	sourceSvc.SetAccountAccessChecker(alertidentity.NewAccountAccessChecker(authorizationSvc))
	alertSvc.SetOwnerTeamScopeResolver(alertidentity.NewOwnerTeamScopeResolver(authorizationSvc))
	sourceSvc.SetLeaseStore(alertSyncLeaseRepo)
	sourceSvc.SetAllowFakeAccounts(app.Cfg.App.Env != "prod")
	syncSvc := alertapp.NewAlertSyncService(
		alertSourceRepo,
		alertobs.NewPullAdapter(obsQuerySvc),
		ingestSvc,
		alertSyncLeaseRepo,
		sourceSvc,
		alertAuditRecorder,
		alertSyncInstanceID(),
	)
	alertHandler.SetSyncService(syncSvc)
	return syncSvc
}
