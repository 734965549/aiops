// Package change 把变更模块的查询能力适配为 AI 诊断变更证据端口（批次 W10a）。
package change

import (
	"context"
	"strings"
	"time"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	changeapp "github.com/734965549/aiops/internal/change/application"
	changedomain "github.com/734965549/aiops/internal/change/domain"
)

// changeLister 是适配器依赖的最小变更查询面。
type changeLister interface {
	List(ctx context.Context, filter changeapp.Filter) ([]changedomain.Change, int64, error)
}

// RecentChangesAdapter 把变更模块 List 适配为诊断证据采集。
// 窗口过滤在适配器内存完成（单应用变更量低，Filter 无时间维度——
// 不为诊断专用查询扩散变更模块持久化接口；量级变化时再下沉）。
type RecentChangesAdapter struct {
	changes changeLister
	now     func() time.Time
}

func NewRecentChangesAdapter(changes changeLister) *RecentChangesAdapter {
	return &RecentChangesAdapter{changes: changes, now: time.Now}
}

func (a *RecentChangesAdapter) CollectRecentChanges(ctx context.Context, userID string, q aiapp.RecentChangesQuery) (*aiapp.RecentChangesResult, error) {
	out := &aiapp.RecentChangesResult{
		ApplicationID: strings.TrimSpace(q.ApplicationID),
		WindowStart:   q.WindowStart, WindowEnd: q.WindowEnd,
		CollectedAt: a.now().Unix(), Items: []aiapp.RecentChangeItem{},
	}
	if a == nil || a.changes == nil {
		out.Status = aiapp.EvidenceStatusSkipped
		out.Reason = "change evidence source not configured"
		return out, nil
	}
	if out.ApplicationID == "" {
		out.Status = aiapp.EvidenceStatusSkipped
		out.Reason = "alert has no application association"
		return out, nil
	}
	if q.WindowEnd <= q.WindowStart {
		out.Status = aiapp.EvidenceStatusSkipped
		out.Reason = "invalid evidence window"
		return out, nil
	}
	limit := q.Limit
	if limit <= 0 {
		limit = 20
	}
	// 宽查后内存过滤：拉取该应用最近变更（上限 200 防爆内存），按窗口与状态筛选。
	rows, _, err := a.changes.List(ctx, changeapp.Filter{ApplicationID: out.ApplicationID, Limit: 200})
	if err != nil {
		out.Status = aiapp.EvidenceStatusError
		out.Reason = "change list query failed"
		return out, nil
	}
	matched := make([]aiapp.RecentChangeItem, 0, limit)
	for i := range rows {
		ch := &rows[i]
		if !changeOverlapsWindow(ch, q.WindowStart, q.WindowEnd) {
			continue
		}
		item := aiapp.RecentChangeItem{
			ChangeID: ch.ChangeID, Title: ch.Title, ChangeType: string(ch.ChangeType),
			RiskLevel: ch.RiskLevel, Status: string(ch.Status), Version: ch.Version,
		}
		if ch.ScheduledAt != nil {
			item.ScheduledAt = ch.ScheduledAt.Unix()
		}
		if ch.FinishedAt != nil {
			item.FinishedAt = ch.FinishedAt.Unix()
		}
		matched = append(matched, item)
	}
	if len(matched) > limit {
		out.Truncated = true
		matched = matched[:limit]
	}
	out.Items = matched
	out.Status = aiapp.EvidenceStatusOK
	return out, nil
}

// changeOverlapsWindow 变更与证据窗口重叠判定：
// draft/cancelled 永远排除（未发生或未执行的变更不构成诊断证据）；
// 其余按"任一关键时间落入窗口"判定——finished_at（实际发生）优先语义，
// scheduled_at/created_at 兜底（进行中的变更可能尚未 finish）。
func changeOverlapsWindow(ch *changedomain.Change, start, end int64) bool {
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
	// 进行中的活跃变更（releasing/verifying/approved/scheduled）：只要创建不晚于窗口末端即相关——
	// 窗口前启动、告警时仍在执行的变更是强嫌疑对象。
	if isActiveChangeStatus(ch.Status) && ch.CreatedAt.Unix() <= end {
		return true
	}
	return inWindow(ch.CreatedAt.Unix())
}

func isActiveChangeStatus(status changedomain.Status) bool {
	switch status {
	case changedomain.StatusApproved, changedomain.StatusScheduled, changedomain.StatusReleasing, changedomain.StatusVerifying:
		return true
	default:
		return false
	}
}

var _ aiapp.RecentChangesPort = (*RecentChangesAdapter)(nil)
