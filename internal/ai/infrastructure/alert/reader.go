// Package alert 将 alert 仓储适配为 AI AlertReader port（§9.2）。
package alert

import (
	"context"
	"errors"
	"strings"
	"time"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	alertdomain "github.com/734965549/aiops/internal/alert/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/734965549/aiops/pkg/logger"
)

// ReaderAdapter 实现 AI AlertReader。
//
// 数据范围是告警读取的唯一入口校验点：/api/ai/analyze-alert 与 AI 助手会话
// 都经此处读取告警快照，因此对象级数据范围在这里统一收口（ops/ai-contract.md §10.6.4）。
type ReaderAdapter struct {
	alerts       alertdomain.AlertRepository
	scope        aiapp.AlertScopeAuthorizer
	assetMatcher aiapp.AlertAssetMatcher
}

// NewReaderAdapter 构造适配器；scope 为空时读取按未装配拒绝（fail-closed）。
func NewReaderAdapter(alerts alertdomain.AlertRepository, scope aiapp.AlertScopeAuthorizer) *ReaderAdapter {
	return &ReaderAdapter{alerts: alerts, scope: scope}
}

// SetAssetMatcher 注入历史告警 CMDB 兜底解析能力。可选依赖：
// 未注入或解析失败时仍返回原始告警快照，不让 CMDB 可用性影响 AI 主链路。
func (a *ReaderAdapter) SetAssetMatcher(matcher aiapp.AlertAssetMatcher) {
	if a == nil {
		return
	}
	a.assetMatcher = matcher
}

func (a *ReaderAdapter) GetForAnalysis(ctx context.Context, userID, alertID string) (*aiapp.AlertContext, error) {
	if a == nil || a.alerts == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "alert reader is not configured")
	}
	alert, err := a.alerts.GetByID(ctx, strings.TrimSpace(alertID))
	if err != nil {
		if errors.Is(err, alertdomain.ErrNotFound) {
			return nil, apperr.New(apperr.CodeNotFound, "alert not found")
		}
		return nil, apperr.Wrap(err, apperr.CodeInternal, "load alert failed")
	}
	snapshot := toAlertContext(alert)
	// 先加载对象属性、再做数据范围校验：授权需要对象上下文，拒绝时不返回任何快照字段。
	if err := a.authorizeScope(ctx, userID, snapshot); err != nil {
		return nil, err
	}
	a.enrichAssetSnapshot(ctx, snapshot)
	return snapshot, nil
}

// enrichAssetSnapshot 在数据范围通过后补齐历史告警缺失的 CMDB 归属。
// 已确认的 application_id/resource_id 不被改写；原始云 resource_id 可按稳定坐标替换为 CMDB 内部 ID。
// 解析失败只降级为原始快照，因为告警原文本身已经可读，CMDB enrichment 不是主证据。
func (a *ReaderAdapter) enrichAssetSnapshot(ctx context.Context, snapshot *aiapp.AlertContext) {
	if a == nil || a.assetMatcher == nil || snapshot == nil {
		return
	}
	if snapshot.ApplicationID != "" && snapshot.ResourceID != "" {
		return
	}
	matched, err := a.assetMatcher.MatchAlertAsset(ctx, snapshot)
	if err != nil {
		logger.From(ctx).Warn("alert asset fallback match failed", logger.String("alert_id", snapshot.ID), logger.Error(err))
		return
	}
	if matched == nil {
		return
	}
	if snapshot.ApplicationID == "" && matched.ApplicationID != "" {
		snapshot.ApplicationID = matched.ApplicationID
		if matched.ApplicationName != "" {
			snapshot.ApplicationName = matched.ApplicationName
		}
	} else if snapshot.ApplicationName == "" && matched.ApplicationName != "" {
		snapshot.ApplicationName = matched.ApplicationName
	}
	// 历史 CES 告警的 resource_id 常是云上原始资源 ID，而不是 CMDB 内部 resource_id。
	// 只有当现有值等于 labels.cloud_resource_id（或为空）时，才允许用 CMDB 内部 ID 替换；
	// 其他非空值视为接入期已确认的归属，不在读时改写。
	cloudResourceID := strings.TrimSpace(snapshot.Labels["cloud_resource_id"])
	resourceIsRawCloudID := snapshot.ResourceID == "" || (cloudResourceID != "" && snapshot.ResourceID == cloudResourceID)
	if resourceIsRawCloudID && matched.ResourceID != "" {
		snapshot.ResourceID = matched.ResourceID
		if matched.ResourceName != "" {
			snapshot.ResourceName = matched.ResourceName
		}
	} else if snapshot.ResourceName == "" && matched.ResourceName != "" {
		snapshot.ResourceName = matched.ResourceName
	}
}

// authorizeScope 按告警对象上下文校验当前用户的数据范围。
// 守卫未装配时拒绝读取，避免漏注入后静默放开告警快照。
func (a *ReaderAdapter) authorizeScope(ctx context.Context, userID string, alert *aiapp.AlertContext) error {
	if a.scope == nil {
		return apperr.New(apperr.CodeUnavailable, "alert data scope guard is not configured")
	}
	return a.scope.AuthorizeAlert(ctx, userID, alert)
}

func toAlertContext(alert *alertdomain.Alert) *aiapp.AlertContext {
	labels := alert.Labels
	if labels == nil {
		labels = map[string]string{}
	}
	annotations := map[string]any{}
	for k, v := range alert.Annotations {
		annotations[k] = v
	}
	return &aiapp.AlertContext{
		ID:              alert.ID,
		Name:            alert.Name,
		Summary:         alert.Summary,
		Description:     alert.Description,
		Severity:        string(alert.Severity),
		Status:          string(alert.Status),
		Source:          alert.Source,
		RuleName:        alert.RuleName,
		BusinessLine:    alert.BusinessLine,
		Environment:     alert.Environment,
		ApplicationID:   alert.ApplicationID,
		ApplicationName: alert.ApplicationName,
		ResourceID:      alert.ResourceID,
		ResourceName:    alert.ResourceName,
		ResourceType:    alert.ResourceType,
		OccurrenceCount: alert.OccurrenceCount,
		LifecycleSeq:    alert.LifecycleSeq,
		FirstSeenAt:     alert.FirstSeenAt.Unix(),
		LastSeenAt:      alert.LastSeenAt.Unix(),
		RecoveredAt:     unixOrZero(alert.RecoveredAt),
		Labels:          labels,
		Annotations:     annotations,
		OwnerUserID:     alert.OwnerUserID,
	}
}

func unixOrZero(t *time.Time) int64 {
	if t == nil || t.IsZero() {
		return 0
	}
	return t.Unix()
}
