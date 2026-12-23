// Package change 把变更模块的只读查询适配为巡检上下文变更证据端口。
package change

import (
	"context"
	"strings"

	changeapp "github.com/734965549/aiops/internal/change/application"
	changedomain "github.com/734965549/aiops/internal/change/domain"
	inspectionapp "github.com/734965549/aiops/internal/inspection/application"
)

type changeLister interface {
	List(ctx context.Context, filter changeapp.Filter) ([]changedomain.Change, int64, error)
}

// Adapter 实现 inspection.application.ChangeEvidencePort。
type Adapter struct {
	changes changeLister
}

func NewAdapter(changes changeLister) *Adapter {
	return &Adapter{changes: changes}
}

var _ inspectionapp.ChangeEvidencePort = (*Adapter)(nil)

// RecentChanges 读取应用在 [from,to] 窗口内相关变更；draft/cancelled 排除，
// 与 AI 诊断变更证据口径一致（任一关键时间落入窗口或活跃变更跨窗口）。
func (a *Adapter) RecentChanges(ctx context.Context, applicationID string, from, to int64) ([]inspectionapp.ChangeEvidenceItem, error) {
	if a == nil || a.changes == nil {
		return nil, nil
	}
	appID := strings.TrimSpace(applicationID)
	if appID == "" || to <= from {
		return nil, nil
	}
	const maxScan = 200
	rows, _, err := a.changes.List(ctx, changeapp.Filter{ApplicationID: appID, Limit: maxScan})
	if err != nil {
		return nil, err
	}
	out := make([]inspectionapp.ChangeEvidenceItem, 0, 10)
	for i := range rows {
		ch := &rows[i]
		if !overlapsWindow(ch, from, to) {
			continue
		}
		item := inspectionapp.ChangeEvidenceItem{
			ChangeID: ch.ChangeID, Title: ch.Title, ChangeType: string(ch.ChangeType),
			RiskLevel: ch.RiskLevel, Status: string(ch.Status),
		}
		if ch.ScheduledAt != nil {
			item.ScheduledAt = ch.ScheduledAt.Unix()
		}
		if ch.FinishedAt != nil {
			item.FinishedAt = ch.FinishedAt.Unix()
		}
		out = append(out, item)
		if len(out) >= 20 {
			break
		}
	}
	return out, nil
}

func overlapsWindow(ch *changedomain.Change, start, end int64) bool {
	if ch == nil {
		return false
	}
	switch ch.Status {
	case changedomain.StatusDraft, changedomain.StatusCancelled:
		return false
	}
	inWindow := func(ts int64) bool { return ts >= start && ts <= end }
	if ch.FinishedAt != nil && inWindow(ch.FinishedAt.Unix()) {
		return true
	}
	if ch.ScheduledAt != nil && inWindow(ch.ScheduledAt.Unix()) {
		return true
	}
	switch ch.Status {
	case changedomain.StatusApproved, changedomain.StatusScheduled, changedomain.StatusReleasing, changedomain.StatusVerifying:
		if ch.CreatedAt.Unix() <= end {
			return true
		}
	}
	return inWindow(ch.CreatedAt.Unix())
}
