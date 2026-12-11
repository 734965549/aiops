package asset

import (
	"context"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	assetapp "github.com/734965549/aiops/internal/asset/application"
)

// PostgresDependencyObserverAdapter 把 AI PostgreSQL 脱敏证据事实转换给 Asset 候选发现用例。
type PostgresDependencyObserverAdapter struct {
	service *assetapp.DependencyCandidateService
}

func NewPostgresDependencyObserverAdapter(service *assetapp.DependencyCandidateService) *PostgresDependencyObserverAdapter {
	return &PostgresDependencyObserverAdapter{service: service}
}

func (a *PostgresDependencyObserverAdapter) ObservePostgresEvidence(ctx context.Context, query aiapp.PostgresEvidenceQuery, evidence *aiapp.PostgresEvidenceResult) error {
	if a == nil || a.service == nil || evidence == nil {
		return nil
	}
	sessions := make([]assetapp.PostgresDependencySession, 0, len(evidence.AnalysisSessions()))
	for _, session := range evidence.AnalysisSessions() {
		sessions = append(sessions, assetapp.PostgresDependencySession{
			AppName: session.AppName, DatabaseName: session.DatabaseName, ClientSubnet: session.ClientAddress,
		})
	}
	_, err := a.service.RecordPostgresEvidence(ctx, assetapp.PostgresDependencyEvidenceInput{
		EvidenceID: evidence.EvidenceID, AccountID: query.AccountID, Region: query.Region,
		CloudResourceID: query.InstanceID, CollectedAt: evidence.CollectedAt, Sessions: sessions,
	})
	return err
}

var _ aiapp.PostgresEvidenceObserver = (*PostgresDependencyObserverAdapter)(nil)
