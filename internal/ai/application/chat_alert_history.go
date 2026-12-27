package application

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/ai/domain"
	"github.com/734965549/aiops/pkg/logger"
)

const (
	chatAlertHistoryQueryLimit = 50
	chatAlertHistoryShowLimit  = 20
)

// appendFreeQuestionAlertHistory 为自由提问自动预取资源在分析时段内的告警历史。
// 直接读平台告警记录，不依赖模型先想到查规则；查询仍经 alarm.analyze 工具权限与对象数据范围。
func (s *ChatService) appendFreeQuestionAlertHistory(ctx context.Context, userID string, session *domain.Session, messageID string, data *chatContextData) {
	if s == nil || data == nil || data.Resource == nil || s.alerts == nil {
		return
	}
	reader, ok := s.alerts.(AlertResourceHistoryReader)
	if !ok {
		return
	}
	resource := data.Resource
	resourceID := strings.TrimSpace(resource.ResourceID)
	cloudID := strings.TrimSpace(resource.CloudResourceID)
	if resourceID == "" && cloudID == "" {
		return
	}
	window := s.analysisWindowFor(session, data)
	if !window.Valid() {
		return
	}
	obs := s.checkTool(ctx, userID, chatToolAlarmAnalyze)
	if !obs.Allowed {
		s.appendToolResult(ctx, userID, session.SessionID, messageID, data, obs)
		return
	}
	alerts, err := reader.ListForResourceWindow(ctx, userID, AlertResourceHistoryQuery{
		ResourceID: resourceID, CloudResourceID: cloudID,
		WindowStart: window.From, WindowEnd: window.To, Limit: chatAlertHistoryQueryLimit,
	})
	if err != nil {
		logger.From(ctx).Warn("ai free question alert history query failed", logger.Error(err))
		obs.Status = EvidenceStatusError
		obs.Reason = "resource alert history query failed"
		obs.Summary = "资源告警历史查询失败"
		s.appendToolResult(ctx, userID, session.SessionID, messageID, data, obs)
		return
	}
	items := buildAlertHistoryItems(alerts, s.timezone, chatAlertHistoryShowLimit)
	obs.Status = EvidenceStatusOK
	if len(alerts) == 0 {
		obs.Summary = "分析时段内未查到该资源的告警记录"
	} else {
		obs.Summary = fmt.Sprintf("分析时段内该资源告警 %d 条（%s）", len(alerts), summarizeAlertHistory(alerts))
	}
	obs.Data = map[string]any{
		"source":            "resource_alert_history",
		"auto_prefetched":   true,
		"resource_id":       resourceID,
		"resource_name":     strings.TrimSpace(resource.Name),
		"cloud_resource_id": cloudID,
		"alert_count":       len(alerts),
		"alerts":            items,
		"truncated":         len(alerts) > len(items),
	}
	annotateObservationWindow(&obs, window)
	s.appendToolResult(ctx, userID, session.SessionID, messageID, data, obs)
}

func buildAlertHistoryItems(alerts []*AlertContext, timezone string, limit int) []map[string]any {
	if limit <= 0 {
		limit = chatAlertHistoryShowLimit
	}
	loc := EvidenceLocation(timezone)
	format := func(ts int64) string {
		if ts <= 0 {
			return ""
		}
		return time.Unix(ts, 0).In(loc).Format("2006-01-02 15:04:05")
	}
	items := make([]map[string]any, 0, min(len(alerts), limit))
	for _, alert := range alerts {
		if alert == nil {
			continue
		}
		if len(items) >= limit {
			break
		}
		item := map[string]any{
			"alert_id":            alert.ID,
			"name":                alert.Name,
			"rule_name":           alert.RuleName,
			"severity":            alert.Severity,
			"status":              alert.Status,
			"occurrence_count":    alert.OccurrenceCount,
			"first_seen_at":       alert.FirstSeenAt,
			"last_seen_at":        alert.LastSeenAt,
			"first_seen_at_local": format(alert.FirstSeenAt),
			"last_seen_at_local":  format(alert.LastSeenAt),
		}
		if alert.RecoveredAt > 0 {
			item["recovered_at"] = alert.RecoveredAt
			item["recovered_at_local"] = format(alert.RecoveredAt)
		}
		items = append(items, item)
	}
	return items
}

func summarizeAlertHistory(alerts []*AlertContext) string {
	severity := map[string]int{}
	status := map[string]int{}
	for _, alert := range alerts {
		if alert == nil {
			continue
		}
		if alert.Severity != "" {
			severity[alert.Severity]++
		}
		if alert.Status != "" {
			status[alert.Status]++
		}
	}
	parts := make([]string, 0, 2)
	if len(severity) > 0 {
		keys := make([]string, 0, len(severity))
		for key := range severity {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		items := make([]string, 0, len(keys))
		for _, key := range keys {
			items = append(items, fmt.Sprintf("%s×%d", key, severity[key]))
		}
		parts = append(parts, "级别 "+strings.Join(items, "、"))
	}
	if len(status) > 0 {
		keys := make([]string, 0, len(status))
		for key := range status {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		items := make([]string, 0, len(keys))
		for _, key := range keys {
			items = append(items, fmt.Sprintf("%s×%d", key, status[key]))
		}
		parts = append(parts, "状态 "+strings.Join(items, "、"))
	}
	return strings.Join(parts, "，")
}
