package main

import (
	"context"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/bootstrap"
	changeapp "github.com/734965549/aiops/internal/change/application"
	changepg "github.com/734965549/aiops/internal/change/infrastructure/persistence"
	integdomain "github.com/734965549/aiops/internal/integration/domain"
	obsdomain "github.com/734965549/aiops/internal/observability/domain"
	huaweiobs "github.com/734965549/aiops/internal/observability/infrastructure/provider/huawei"
	"github.com/734965549/aiops/pkg/logger"
)

// codeArtsPipelineSourceAdapter 把华为云 CodeArts Pipeline 只读客户端适配为 change 端口（步骤 12.3）。
type codeArtsPipelineSourceAdapter struct {
	client      huaweiobs.CodeArtsPipelineClient
	cred        huaweiobs.AKSKCredential
	projectID   string
	region      string
	groupPathID string
}

func (a codeArtsPipelineSourceAdapter) ListPipelineRuns(ctx context.Context, from, to time.Time, serviceNames []string) ([]changeapp.CodeArtsPipelineRun, error) {
	runs, err := a.client.ListPipelineRuns(ctx, a.cred, a.projectID, a.region, a.groupPathID, from, to, serviceNames)
	if err != nil {
		return nil, err
	}
	out := make([]changeapp.CodeArtsPipelineRun, 0, len(runs))
	for _, run := range runs {
		out = append(out, changeapp.CodeArtsPipelineRun{
			PipelineID: run.PipelineID, PipelineName: run.PipelineName, RunID: run.RunID,
			Status: run.Status, OperatorName: run.OperatorName, CommitID: run.CommitID,
			ChangeURL: run.ChangeURL, StartTime: run.StartTime, EndTime: run.EndTime,
			ImageTags: append([]string(nil), run.ImageTags...),
		})
	}
	return out, nil
}

// wireCodeArtsReleaseEnrichment 启动 CodeArts 补全 worker（步骤 12.3，config 门控默认关闭）。
// 凭据复用首个启用的华为云 ak_sk 账号；失败只记日志，不影响发版事件采集主链。
func wireCodeArtsReleaseEnrichment(ctx context.Context, app *bootstrap.App, releaseSvc *changeapp.ReleaseEventService,
	accounts integdomain.AccountRepository, credentials integdomain.CredentialRepository, vault integdomain.CredentialVault) {
	if app == nil || releaseSvc == nil || ctx == nil || !app.Cfg.Change.ReleaseEventsCodeArtsEnabled {
		return
	}
	projectID := strings.TrimSpace(app.Cfg.Change.CodeArtsProjectID)
	if projectID == "" {
		logger.L().Warn("codearts release enrichment skipped: change.codearts_project_id is empty")
		return
	}
	enabled := true
	hwAccounts, err := accounts.List(ctx, integdomain.AccountFilter{Provider: "huawei_cloud", Enabled: &enabled, Limit: 10})
	if err != nil || len(hwAccounts) == 0 {
		logger.L().Warn("codearts release enrichment skipped: no enabled huawei account", logger.Error(err))
		return
	}
	account := hwAccounts[0]
	cred, err := huaweiobs.NewCredentialProvider(credentials, vault).ResolveAKSK(ctx, obsdomain.AccountSnapshot{
		AccountID: account.AccountID, Provider: string(account.Provider), AuthType: string(account.AuthType),
		Regions: account.Regions, ProjectID: account.ProjectID,
		CredentialRefID: account.CredentialRefID, ExtraConfig: account.ExtraConfig,
	})
	if err != nil {
		logger.L().Warn("codearts release enrichment skipped: resolve huawei credential failed", logger.Error(err))
		return
	}
	region := strings.TrimSpace(app.Cfg.Change.CodeArtsRegion)
	if region == "" && len(account.Regions) > 0 {
		region = strings.TrimSpace(account.Regions[0])
	}
	source := codeArtsPipelineSourceAdapter{
		client: huaweiobs.NewCodeArtsPipelineClient(), cred: cred,
		projectID: projectID, region: region, groupPathID: strings.TrimSpace(app.Cfg.Change.CodeArtsGroupPathID),
	}
	enricher := changeapp.NewReleaseEventCodeArtsEnricher(changepg.NewReleaseEventRepository(app.DB), source)
	interval := app.Cfg.Change.CodeArtsEnrichmentInterval()
	go func() {
		enricher.RunOnce(ctx)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				enricher.RunOnce(ctx)
			}
		}
	}()
	logger.L().Info("codearts release enrichment worker started",
		logger.Int("interval_seconds", int(interval.Seconds())), logger.String("project_id", projectID))
}
