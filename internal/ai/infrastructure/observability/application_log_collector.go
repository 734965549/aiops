package observability

import (
	"context"
	"fmt"
	"strings"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	obsapp "github.com/734965549/aiops/internal/observability/application"
	obsdomain "github.com/734965549/aiops/internal/observability/domain"
)

// applicationLogMaxEntries 单次证据快照的日志条目上限。
// 与 db log 同一量级，控制快照体积与模型输入预算。
const applicationLogMaxEntries = 100

// LogAccountLister 发现具备日志查询能力的 integration 账号。
// 由装配层桥接 integration/observability 实现；v1 语义：返回全部可用
// 日志后端账号（当前为 signoz 类型），逐一查询合并。
type LogAccountLister interface {
	ListLogAccounts(ctx context.Context) ([]obsdomain.AccountSnapshot, error)
}

// ApplicationLogCollector 应用日志证据采集器：经 observability QueryService
// 走厂商中立 LogSearchPort，不绑定具体后端。
type ApplicationLogCollector struct {
	accounts LogAccountLister
	query    *obsapp.QueryService
}

func NewApplicationLogCollector(accounts LogAccountLister, query *obsapp.QueryService) *ApplicationLogCollector {
	return &ApplicationLogCollector{accounts: accounts, query: query}
}

var _ aiapp.ApplicationLogEvidencePort = (*ApplicationLogCollector)(nil)

func (c *ApplicationLogCollector) CollectApplicationLogs(ctx context.Context, userID string, q aiapp.ApplicationLogCollectQuery) (*aiapp.ApplicationLogEvidenceResult, error) {
	result := &aiapp.ApplicationLogEvidenceResult{
		Status:        aiapp.EvidenceStatusError,
		SchemaVersion: aiapp.ApplicationLogEvidenceSchemaVersion,
		Query: &aiapp.ApplicationLogQueryContext{
			ServiceCandidates: append([]string(nil), q.ServiceCandidates...),
			WindowFrom:        q.From, WindowTo: q.To,
		},
	}
	if c == nil || c.accounts == nil || c.query == nil {
		result.Reason = "application log collector is not configured"
		return result, nil
	}
	if len(q.ServiceCandidates) == 0 {
		result.Status = aiapp.EvidenceStatusSkipped
		result.Reason = "no service candidates derived from alert/sessions"
		return result, nil
	}
	if q.From <= 0 || q.To <= q.From {
		result.Status = aiapp.EvidenceStatusSkipped
		result.Reason = "invalid time window"
		return result, nil
	}
	limit := q.Limit
	if limit <= 0 || limit > applicationLogMaxEntries {
		limit = applicationLogMaxEntries
	}
	accounts, err := c.accounts.ListLogAccounts(ctx)
	if err != nil {
		result.Reason = "list log accounts failed: " + evidenceErrorReason(err, "")
		return result, nil
	}
	if len(accounts) == 0 {
		result.Status = aiapp.EvidenceStatusUnsupported
		result.Reason = "no log-capable integration account configured"
		return result, nil
	}
	entries := []aiapp.ApplicationLogEntry{}
	matched := map[string]bool{}
	for _, account := range accounts {
		select {
		case <-ctx.Done():
			result.CollectionErrors = append(result.CollectionErrors, "context canceled")
			result.Truncated = true
			break
		default:
		}
		result.Query.BackendProvider = account.Provider
		for _, service := range q.ServiceCandidates {
			if len(entries) >= limit {
				break
			}
			service = strings.TrimSpace(service)
			if service == "" {
				continue
			}
			out, err := c.query.SearchLogs(ctx, obsapp.Actor{}, obsdomain.LogQuery{
				AccountID: account.AccountID,
				Service:   service,
				From:      q.From, To: q.To,
				Limit: limit - len(entries),
			})
			if err != nil {
				result.CollectionErrors = append(result.CollectionErrors, fmt.Sprintf("search logs %s/%s failed", account.Provider, service))
				continue
			}
			if out == nil {
				continue
			}
			for _, entry := range out.Entries {
				if len(entries) >= limit {
					result.Truncated = true
					break
				}
				entries = append(entries, mapApplicationLogEntry(entry))
				matched[entry.Service] = true
			}
		}
		if len(entries) >= limit {
			result.Truncated = true
			break
		}
	}
	for service := range matched {
		result.Query.MatchedServices = append(result.Query.MatchedServices, service)
	}
	result.Entries = entries
	result.Total = len(entries)
	if len(result.CollectionErrors) > 0 && len(entries) == 0 {
		result.Reason = "all log queries failed"
		return result, nil
	}
	result.Status = aiapp.EvidenceStatusOK
	// ok 快照由 finalizer 统一 fail-closed 落库，采集器不回写 evidence_id。
	return result, nil
}
