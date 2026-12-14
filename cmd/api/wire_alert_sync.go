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
	alertzabbix "github.com/734965549/aiops/internal/alert/infrastructure/zabbix"
	integdomain "github.com/734965549/aiops/internal/integration/domain"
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
	integAccountRepo integdomain.AccountRepository,
	integCredentialRepo integdomain.CredentialRepository,
	integVault integdomain.CredentialVault,
) *alertapp.AlertSyncService {
	alertSyncLeaseRepo := alertpg.NewAlertSyncLeaseRepository(app.DB)
	sourceSvc.SetAccountReader(alertinteg.NewAccountReader(integAccountSvc))
	sourceSvc.SetAccountAccessChecker(alertidentity.NewAccountAccessChecker(authorizationSvc))
	alertSvc.SetOwnerTeamScopeResolver(alertidentity.NewOwnerTeamScopeResolver(authorizationSvc))
	sourceSvc.SetLeaseStore(alertSyncLeaseRepo)
	sourceSvc.SetAllowFakeAccounts(app.Cfg.App.Env != "prod")
	// 批次 F6b：拉取分派——zabbix provider 账号走 event.get 适配器，其余回落 CES。
	pullPort := alertapp.AlertPullPort(alertobs.NewPullAdapter(obsQuerySvc))
	if integAccountRepo != nil && integCredentialRepo != nil && integVault != nil {
		zbxResolver := alertzabbix.NewEndpointResolver(integCredentialRepo, integVault)
		pullPort = alertzabbix.NewCompositeAdapter(integAccountRepo, alertzabbix.NewPullAdapter(zbxResolver, nil), pullPort)
	}
	syncSvc := alertapp.NewAlertSyncService(
		alertSourceRepo,
		pullPort,
		ingestSvc,
		alertSyncLeaseRepo,
		sourceSvc,
		alertAuditRecorder,
		alertSyncInstanceID(),
	)
	alertHandler.SetSyncService(syncSvc)
	return syncSvc
}
