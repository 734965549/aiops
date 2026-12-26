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

// ListAdapter 实现 aiapp.ChangeListPort（批次 J5b）。
// 数据范围口径与变更管理 UI 一致：静态 RBAC（工具权限即边界）、无对象级过滤——
// Change 实体不携带范围元数据（契约 ops/ai-contract.md §10.12.1 如实登记）。
type ListAdapter struct {
	changes changeLister
	timeout time.Duration
	now     func() time.Time
}

func NewListAdapter(changes changeLister, timeout time.Duration) *ListAdapter {
	if timeout <= 0 {
		timeout = defaultChangeListTimeout
	}
	return &ListAdapter{changes: changes, timeout: timeout, now: time.Now}
}

var _ aiapp.ChangeListPort = (*ListAdapter)(nil)

// List 浏览变更单；业务失败以 Result.Status 表达（与既有只读工具同一降级口径）。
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
	return out, nil
}
