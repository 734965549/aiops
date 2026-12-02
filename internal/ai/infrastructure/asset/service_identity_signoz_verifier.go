package asset

import (
	"context"
	"strings"
	"time"

	assetapp "github.com/734965549/aiops/internal/asset/application"
	integdomain "github.com/734965549/aiops/internal/integration/domain"
	obsapp "github.com/734965549/aiops/internal/observability/application"
	obsdomain "github.com/734965549/aiops/internal/observability/domain"
)

// ServiceIdentitySigNozVerifier 用 SigNoz 精确 service.name 日志/trace 数据作为第二独立证据。
type ServiceIdentitySigNozVerifier struct {
	accounts integdomain.AccountRepository
	queries  *obsapp.QueryService
	window   time.Duration
}

func NewServiceIdentitySigNozVerifier(accounts integdomain.AccountRepository, queries *obsapp.QueryService) *ServiceIdentitySigNozVerifier {
	return &ServiceIdentitySigNozVerifier{accounts: accounts, queries: queries, window: 24 * time.Hour}
}

func (v *ServiceIdentitySigNozVerifier) VerifyServiceName(ctx context.Context, identityName string) (*assetapp.ServiceIdentityIndependentEvidence, error) {
	out := &assetapp.ServiceIdentityIndependentEvidence{Source: "signoz_service_name", ServiceName: strings.TrimSpace(identityName)}
	if v == nil || v.accounts == nil || v.queries == nil || out.ServiceName == "" {
		out.Warning = "verifier_not_configured"
		return out, nil
	}
	enabled := true
	accounts, err := v.accounts.List(ctx, integdomain.AccountFilter{Provider: string(integdomain.ProviderSigNoz), Enabled: &enabled, Limit: 20})
	if err != nil {
		out.Warning = "account_lookup_failed"
		return out, err
	}
	if len(accounts) == 0 {
		out.Warning = "signoz_account_missing"
		return out, nil
	}
	now := time.Now().UTC()
	from := now.Add(-v.window).Unix()
	warnings := make([]string, 0)
	for _, account := range accounts {
		result, err := v.queries.SearchLogs(ctx, obsapp.Actor{UserID: "system:service-identity-ai"}, obsdomain.LogQuery{
			AccountID: account.AccountID, Provider: string(integdomain.ProviderSigNoz), Service: out.ServiceName,
			From: from, To: now.Unix(), Limit: 5,
		})
		if err != nil {
			warnings = append(warnings, "query_failed")
			continue
		}
		realCount := 0
		for _, entry := range result.Entries {
			if strings.EqualFold(strings.TrimSpace(entry.Labels["fake"]), "true") {
				continue
			}
			realCount++
		}
		if realCount > 0 {
			out.Matched = true
			out.AccountID = account.AccountID
			out.EvidenceID = result.EvidenceID
			out.EntryCount = realCount
			return out, nil
		}
	}
	if len(warnings) > 0 {
		out.Warning = strings.Join(warnings, ",")
	} else {
		out.Warning = "service_name_not_found"
	}
	return out, nil
}
