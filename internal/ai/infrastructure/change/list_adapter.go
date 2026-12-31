package change

import (
	"context"
	"strings"
	"time"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	changeapp "github.com/734965549/aiops/internal/change/application"
	apperr "github.com/734965549/aiops/pkg/errors"
)

const defaultChangeListTimeout = 5 * time.Second

// ListAdapter 实现 aiapp.ChangeListPort（批次 J5b；步骤 13 扩展发版事件与逐条数据范围）。
// 静态 RBAC（工具权限）之外按用户数据范围逐条过滤；不可见条目静默过滤，不返回数量。
type ListAdapter struct {
	changes         changeLister
	releases        releaseEventLister
	observations    releaseObservationReader
	scopeAuthorizer aiapp.ChangeScopeAuthorizer
	timeout         time.Duration
	now             func() time.Time
}

func NewListAdapter(changes changeLister, timeout time.Duration) *ListAdapter {
	if timeout <= 0 {
		timeout = defaultChangeListTimeout
	}
	return &ListAdapter{changes: changes, timeout: timeout, now: time.Now}
}

// SetReleaseEvents 注入发版事件查询（步骤 13）。
func (a *ListAdapter) SetReleaseEvents(lister releaseEventLister) {
	if a != nil {
		a.releases = lister
	}
}

// SetReleaseObservations 注入发版观测快照读取（发版链路诊断证据补全）。
func (a *ListAdapter) SetReleaseObservations(reader releaseObservationReader) {
	if a != nil {
		a.observations = reader
	}
}

// SetScopeAuthorizer 注入逐条数据范围校验（步骤 13）；未注入时保持放行（仅限测试装配）。
func (a *ListAdapter) SetScopeAuthorizer(authorizer aiapp.ChangeScopeAuthorizer) {
	if a != nil {
		a.scopeAuthorizer = authorizer
	}
}

var _ aiapp.ChangeListPort = (*ListAdapter)(nil)

// List 浏览变更单与发版事件；业务失败以 Result.Status 表达（与既有只读工具同一降级口径）。
func (a *ListAdapter) List(ctx context.Context, userID string, q aiapp.ChangeListQuery) (*aiapp.ChangeListResult, error) {
	if a == nil || a.changes == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "ai change list reader is not configured")
	}
	limit := q.Limit
	if limit <= 0 {
		limit = 10
	}
	var activeFrom, activeTo time.Time
	if q.From > 0 && q.To > q.From {
		activeFrom = time.Unix(q.From, 0)
		activeTo = time.Unix(q.To, 0)
	} else {
		days := q.Days
		if days <= 0 {
			days = 7
		}
		now := a.now()
		activeFrom = now.Add(-time.Duration(days) * 24 * time.Hour)
		activeTo = now
	}
	queryCtx, cancel := context.WithTimeout(ctx, a.timeout)
	defer cancel()
	rows, _, err := a.changes.List(queryCtx, changeapp.Filter{
		ApplicationID: strings.TrimSpace(q.ApplicationID),
		Keyword:       strings.TrimSpace(q.Keyword),
		Status:        strings.TrimSpace(q.Status),
		RiskLevel:     strings.TrimSpace(q.RiskLevel),
		ChangeType:    strings.TrimSpace(q.ChangeType),
		ActiveFrom:    activeFrom,
		ActiveTo:      activeTo,
		Limit:         limit,
	})
	if err != nil {
		return &aiapp.ChangeListResult{Status: aiapp.EvidenceStatusError, Reason: "change list query failed"}, nil
	}
	out := &aiapp.ChangeListResult{Status: aiapp.EvidenceStatusOK, Changes: make([]aiapp.ChangeListItem, 0, len(rows))}
	for i := range rows {
		ch := &rows[i]
		allowed, scopeErr := a.allowed(queryCtx, userID, aiapp.ChangeScopeRef{
			OwnerID: ch.OwnerID,
			Tags:    nonEmptyTags(ch.Environment, ch.Cluster, ch.BusinessLine, ch.ApplicationID, ch.ApplicationName),
		})
		if scopeErr != nil {
			return &aiapp.ChangeListResult{Status: aiapp.EvidenceStatusError, Reason: "change scope check failed"}, nil
		}
		if !allowed {
			continue
		}
		item := aiapp.ChangeListItem{
			ChangeID: ch.ChangeID, Title: ch.Title, ChangeType: string(ch.ChangeType),
			RiskLevel: ch.RiskLevel, Status: string(ch.Status),
			ApplicationID: ch.ApplicationID, ApplicationName: ch.ApplicationName,
			Version: ch.Version, OwnerName: ch.OwnerName, CreatedAt: ch.CreatedAt.Unix(),
		}
		if ch.ScheduledAt != nil {
			item.ScheduledAt = ch.ScheduledAt.Unix()
		}
		if ch.FinishedAt != nil {
			item.FinishedAt = ch.FinishedAt.Unix()
		}
		out.Changes = append(out.Changes, item)
	}
	if a.releases != nil {
		result, relErr := a.releases.ListReleaseEvents(queryCtx, changeapp.ReleaseEventFilter{
			StartedFrom: &activeFrom, StartedTo: &activeTo, Limit: 200,
		})
		if relErr != nil {
			return &aiapp.ChangeListResult{Status: aiapp.EvidenceStatusError, Reason: "release event query failed"}, nil
		}
		if result != nil {
			out.ReleaseStale = result.Stale
			if result.LastSuccessAt != nil {
				out.ReleaseLastSuccessAt = result.LastSuccessAt.Unix()
			}
			keyword := strings.ToLower(strings.TrimSpace(q.Keyword))
			appID := strings.TrimSpace(q.ApplicationID)
			obsByEvent := loadReleaseObservations(queryCtx, a.observations, result.Items)
			releases := make([]aiapp.ChangeListReleaseItem, 0, len(result.Items))
			for i := range result.Items {
				ev := &result.Items[i]
				if appID != "" && ev.ApplicationID != appID {
					continue
				}
				if keyword != "" &&
					!strings.Contains(strings.ToLower(ev.ServiceName), keyword) &&
					!strings.Contains(strings.ToLower(ev.WorkloadName), keyword) {
					continue
				}
				allowed, scopeErr := a.allowed(queryCtx, userID, aiapp.ChangeScopeRef{
					Tags: nonEmptyTags(ev.Environment, ev.ClusterID, ev.Namespace, ev.ServiceName, ev.ApplicationID),
				})
				if scopeErr != nil {
					return &aiapp.ChangeListResult{Status: aiapp.EvidenceStatusError, Reason: "change scope check failed"}, nil
				}
				if !allowed {
					continue
				}
				item := aiapp.ChangeListReleaseItem{
					EventID: ev.EventID, ServiceName: ev.ServiceName, Environment: ev.Environment,
					ClusterID: ev.ClusterID, Namespace: ev.Namespace, WorkloadKind: ev.WorkloadKind,
					WorkloadName: ev.WorkloadName, Kind: string(ev.Kind), Status: string(ev.Status),
					ImagesBefore: append([]string(nil), ev.ImagesBefore...), ImagesAfter: append([]string(nil), ev.ImagesAfter...),
					OperatorName: ev.OperatorName, CommitID: ev.CommitID, ChangeID: ev.ChangeID,
					Origin: string(ev.Origin), StartedAt: ev.StartedAt.Unix(),
					Observation: mapReleaseObservationItem(obsByEvent[ev.EventID]),
				}
				if ev.FinishedAt != nil {
					item.FinishedAt = ev.FinishedAt.Unix()
				}
				releases = append(releases, item)
				if len(releases) >= limit {
					break
				}
			}
			out.ReleaseEvents = releases
		}
	}
	return out, nil
}

func (a *ListAdapter) allowed(ctx context.Context, userID string, ref aiapp.ChangeScopeRef) (bool, error) {
	if a == nil || a.scopeAuthorizer == nil {
		return true, nil
	}
	return a.scopeAuthorizer.AuthorizeChangeScope(ctx, userID, ref)
}
