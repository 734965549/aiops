package application

import (
	"context"
	"fmt"

	"github.com/734965549/aiops/pkg/logger"
)

// 批次 W10a：变更源证据采集（诊断时同步查询，非快照持久化证据——
// 变更记录本身是 CMDB 持久事实，采集只是按诊断窗口读取，
// 不存在"当时现场丢失"问题，与指标/会话类瞬态证据性质不同；
// 该取舍与 snapshot 省略如实登记契约）。

// recentChangesLookbackSeconds 变更证据窗口：故障首次发生时间向前 24h（步骤 13）。
// 变更引入的故障通常在变更后数小时内暴露；窗口语义入契约。
const recentChangesLookbackSeconds = 24 * 3600

// recentChangesMaxLookbackSeconds 可放宽的最大回看窗口（步骤 13：最多 72h）。
const recentChangesMaxLookbackSeconds = 72 * 3600

// recentChangesLimit 单证据变更条数上限（prompt 体积控制）。
const recentChangesLimit = 20

// scenarioDeclaresRecentChanges 判定场景 EvidencePlan 是否声明变更证据需求。
func scenarioDeclaresRecentChanges(alert *AlertContext) bool {
	return scenarioDeclaresEvidenceType(alert, "recent_changes")
}

// recentChangesWindow 以故障开始时间（首次发生）为右端点的 24h 窗口（步骤 13）。
// 故障开始之后发生的变更不可能是因，不纳入证据。
func recentChangesWindow(alert *AlertContext) (int64, int64) {
	end := alert.FirstSeenAt
	if end <= 0 {
		end = alert.LastSeenAt
	}
	if end <= 0 {
		return 0, 0
	}
	return end - recentChangesLookbackSeconds, end
}

// collectRecentChanges 采集变更源证据：EvidencePlan 声明驱动、应用关联必备。
// 返回观测（模型输入）与类型化结果（信封 payload）；未声明/无应用关联时
// 返回 nil,nil——缺失证据由 missing 推导按 EvidencePlan 覆盖判定统一呈现，
// 不产生观测噪音。
func collectRecentChanges(
	ctx context.Context,
	port RecentChangesPort,
	userID string,
	alert *AlertContext,
	windows ...AnalysisWindow,
) (*ChatObservation, *RecentChangesResult) {
	if port == nil || alert == nil || !scenarioDeclaresRecentChanges(alert) {
		return nil, nil
	}
	start, end := recentChangesWindow(alert)
	if len(windows) > 0 && windows[0].Valid() {
		changeWindow := analysisChangesWindow(windows[0])
		start, end = changeWindow.From, changeWindow.To
		// 故障开始时间之后的变更不算原因；回看上限 72h。
		if faultStart := alert.FirstSeenAt; faultStart > 0 && end > faultStart {
			end = faultStart
		}
		if maxStart := end - recentChangesMaxLookbackSeconds; start < maxStart {
			start = maxStart
		}
	}
	result, err := port.CollectRecentChanges(ctx, userID, RecentChangesQuery{
		ApplicationID: alert.ApplicationID,
		ResourceID:    alert.ResourceID,
		Environment:   alert.Environment,
		WindowStart:   start, WindowEnd: end, Limit: recentChangesLimit,
	})
	if err != nil {
		logger.From(ctx).Warn("recent changes evidence failed", logger.String("alert_id", alert.ID), logger.Error(err))
		result = &RecentChangesResult{
			Status: EvidenceStatusError, Reason: "evidence_collect_failed",
			ApplicationID: alert.ApplicationID, WindowStart: start, WindowEnd: end,
		}
	}
	obs := buildRecentChangesObservation(alert, result)
	return obs, result
}

// buildRecentChangesObservation 构造变更证据观测——摘要面向模型
// 直接陈述数量与窗口；明细进 Data（prompt 序列化受预算控制）。
func buildRecentChangesObservation(alert *AlertContext, result *RecentChangesResult) *ChatObservation {
	obs := &ChatObservation{
		Allowed:  true,
		ToolCode: "evidence.recent_changes",
		Status:   result.Status,
		Reason:   result.Reason,
		Data: map[string]any{
			"application_id":          result.ApplicationID,
			"window_start":            result.WindowStart,
			"window_end":              result.WindowEnd,
			"change_count":            len(result.Items),
			"truncated":               result.Truncated,
			"release_stale":           result.ReleaseStale,
			"release_last_success_at": result.ReleaseLastSuccessAt,
			"notes":                   result.Notes,
			"association_note":        "association=same_application/same_resource 可作为直接相关的变更；dependency 必须表述为“依赖它的 X 服务发过版”；time_only 仅时间接近，必须在回答中写明“未确认是否相关”",
		},
	}
	if result.Status != EvidenceStatusOK {
		obs.Summary = "变更证据不可用：" + firstNonEmptyString(result.Reason, result.Status)
		return obs
	}
	items := make([]map[string]any, 0, len(result.Items))
	for _, item := range result.Items {
		items = append(items, map[string]any{
			"change_id": item.ChangeID, "title": item.Title, "change_type": item.ChangeType,
			"risk_level": item.RiskLevel, "status": item.Status, "version": item.Version,
			"scheduled_at": item.ScheduledAt, "finished_at": item.FinishedAt,
			"source": item.Source, "association": item.Association, "service_name": item.ServiceName,
			"environment": item.Environment, "kind": item.Kind, "operator_name": item.OperatorName,
			"related_application_id": item.RelatedApplicationID, "related_application_name": item.RelatedApplicationName,
			"images_before": item.ImagesBefore, "images_after": item.ImagesAfter, "started_at": item.StartedAt,
		})
	}
	obs.Data["items"] = items
	if len(result.Items) == 0 {
		obs.Summary = "告警前窗口内未查到相关变更或发版——变更引入假设缺乏支撑"
	} else {
		obs.Summary = fmt.Sprintf("告警前窗口内查到 %d 项相关变更/发版", len(result.Items))
		if result.Truncated {
			obs.Summary += fmt.Sprintf("（已按上限 %d 截断）", recentChangesLimit)
		}
	}
	if result.ReleaseStale {
		obs.Summary += "（发版数据可能不完整：同步已过期，不得表述为“没有发版”）"
	}
	return obs
}

// envelopesFromRecentChanges 从变更证据构建信封。
// Type=recent_changes 与 EvidencePlan 需求类型同源——缺失推导按类型判定覆盖。
func envelopesFromRecentChanges(ev *RecentChangesResult) []EvidenceEnvelope {
	if ev == nil {
		return nil
	}
	return []EvidenceEnvelope{{
		Type:        "recent_changes",
		Subject:     ev.ApplicationID,
		WindowStart: ev.WindowStart,
		WindowEnd:   ev.WindowEnd,
		Status:      ev.Status,
		Purpose:     "recent_changes",
		Payload:     ev,
	}}
}

// appendRecentChangesEvidence 是 chat/analyze 两路共用的装配辅助：
// 采集、观测追加、信封登记一站完成；port 未装配时为 no-op。
func appendRecentChangesEvidence(
	ctx context.Context,
	port RecentChangesPort,
	userID string,
	alert *AlertContext,
	data *chatContextData,
	appendObs func(ChatObservation),
	windows ...AnalysisWindow,
) {
	obs, result := collectRecentChanges(ctx, port, userID, alert, windows...)
	if obs != nil && appendObs != nil {
		appendObs(*obs)
	}
	for _, env := range envelopesFromRecentChanges(result) {
		appendEvidenceEnvelope(data, env)
	}
}
