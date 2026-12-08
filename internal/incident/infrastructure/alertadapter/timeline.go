// Package alertadapter 适配告警时间线读取到 alert 模块事件仓储（批次 W3b）。
// 跨上下文经 application 端口——incident 不直接 import alert 的持久化细节，
// 仅依赖 alert 域仓储接口（同一进程内模块化单体先例）。
package alertadapter

import (
	"context"

	alertdomain "github.com/734965549/aiops/internal/alert/domain"
	"github.com/734965549/aiops/internal/incident/application"
)

type TimelineReader struct {
	events alertdomain.AlertEventRepository
}

func NewTimelineReader(events alertdomain.AlertEventRepository) *TimelineReader {
	return &TimelineReader{events: events}
}

func (r *TimelineReader) ListAlertEvents(ctx context.Context, alertID string) ([]application.AlertTimelineEntry, error) {
	if r == nil || r.events == nil {
		return nil, nil
	}
	rows, err := r.events.ListByAlertID(ctx, alertID)
	if err != nil {
		return nil, err
	}
	out := make([]application.AlertTimelineEntry, 0, len(rows))
	for _, e := range rows {
		out = append(out, application.AlertTimelineEntry{
			AlertID: e.AlertID, EventType: string(e.EventType), Message: e.Message, CreatedAt: e.CreatedAt,
		})
	}
	return out, nil
}
