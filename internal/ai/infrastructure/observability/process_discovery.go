package observability

import (
	"context"
	"strings"
	"time"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	obsapp "github.com/734965549/aiops/internal/observability/application"
	apperr "github.com/734965549/aiops/pkg/errors"
)

// 进程发现适配（批次 X6，W10b）：复用 CollectorAdapter 的账号解析与数据权限预检链。
// 发现失败按业务降级以 Status 表达，只有端口未装配才返回 error。

// ProcessDiscoverer observability 进程发现能力（obsapp.QueryService 实现）。
type ProcessDiscoverer interface {
	DiscoverProcesses(ctx context.Context, actor obsapp.Actor, accountID, provider, instanceID, region, projectID string) (*obsapp.ProcessDiscoveryResult, error)
}

// ProcessDiscoveryAdapter 实现 aiapp.ProcessDiscoveryEvidencePort。
type ProcessDiscoveryAdapter struct {
	discoverer    ProcessDiscoverer
	accounts      AccountResolver
	accountAccess aiapp.AccountAccessAuthorizer
	timeout       time.Duration
}

func NewProcessDiscoveryAdapter(
	discoverer ProcessDiscoverer,
	accounts AccountResolver,
	accountAccess aiapp.AccountAccessAuthorizer,
	timeout time.Duration,
) *ProcessDiscoveryAdapter {
	if timeout <= 0 {
		timeout = defaultEvidenceTimeout
	}
	return &ProcessDiscoveryAdapter{
		discoverer:    discoverer,
		accounts:      accounts,
		accountAccess: accountAccess,
		timeout:       timeout,
	}
}

var _ aiapp.ProcessDiscoveryEvidencePort = (*ProcessDiscoveryAdapter)(nil)

func (a *ProcessDiscoveryAdapter) DiscoverProcesses(ctx context.Context, userID string, q aiapp.ProcessDiscoveryQuery) (*aiapp.ProcessDiscoveryEvidence, error) {
	if a == nil || a.discoverer == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "ai process discovery adapter is not configured")
	}
	q.AccountID = strings.TrimSpace(q.AccountID)
	q.Region = strings.TrimSpace(q.Region)
	q.InstanceID = strings.TrimSpace(q.InstanceID)
	if q.AccountID == "" || q.Region == "" || q.InstanceID == "" {
		return &aiapp.ProcessDiscoveryEvidence{Status: aiapp.EvidenceStatusSkipped, Reason: "incomplete_query"}, nil
	}
	if a.accounts == nil {
		return &aiapp.ProcessDiscoveryEvidence{Status: aiapp.EvidenceStatusError, Reason: "account_resolver_unavailable"}, nil
	}
	snapshot, err := a.accounts.ResolveAccount(ctx, q.AccountID)
	if err != nil || snapshot == nil {
		return &aiapp.ProcessDiscoveryEvidence{Status: aiapp.EvidenceStatusError, Reason: "integration account not found"}, nil
	}
	if strings.EqualFold(strings.TrimSpace(snapshot.AuthType), "agency") {
		return &aiapp.ProcessDiscoveryEvidence{Status: aiapp.EvidenceStatusUnsupported, Reason: "agency auth does not support process discovery"}, nil
	}
	if a.accountAccess != nil && strings.TrimSpace(userID) != "" {
		ref := aiapp.AccountRef{
			AccountID: snapshot.AccountID,
			OwnerTeam: snapshot.OwnerTeam,
			Regions:   append([]string(nil), snapshot.Regions...),
		}
		if err := a.accountAccess.Authorize(ctx, userID, ref); err != nil {
			return &aiapp.ProcessDiscoveryEvidence{Status: aiapp.EvidenceStatusPermissionDenied, Reason: "no access to integration account"}, nil
		}
	}
	queryCtx, cancel := context.WithTimeout(ctx, a.timeout)
	defer cancel()
	result, err := a.discoverer.DiscoverProcesses(queryCtx, obsapp.Actor{UserID: userID}, q.AccountID, "", q.InstanceID, q.Region, q.ProjectID)
	if err != nil {
		if apperr.CodeOf(err) == apperr.CodeFailedPrecondition {
			return &aiapp.ProcessDiscoveryEvidence{Status: aiapp.EvidenceStatusUnsupported, Reason: "provider does not support process discovery"}, nil
		}
		return &aiapp.ProcessDiscoveryEvidence{Status: aiapp.EvidenceStatusError, Reason: "process_discovery_failed"}, nil
	}
	out := &aiapp.ProcessDiscoveryEvidence{Status: aiapp.EvidenceStatusOK, Processes: []aiapp.ProcessEvidenceItem{}}
	for _, proc := range result.Processes {
		out.Processes = append(out.Processes, aiapp.ProcessEvidenceItem{
			Hash:       proc.Hash,
			ProcessKey: proc.ProcessKey,
			Resolved:   proc.Resolved,
			Aspects:    append([]string(nil), proc.Aspects...),
		})
	}
	return out, nil
}
