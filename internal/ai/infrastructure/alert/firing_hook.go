package alert

import (
	"context"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	alertdomain "github.com/734965549/aiops/internal/alert/domain"
	"github.com/734965549/aiops/pkg/logger"
)

// FiringEvidenceHook 告警 firing -> 证据采集入队适配器（P1-2，design §6.3）。
// 把 alert 上下文实体转换为 AI 告警上下文后入队；入队本身只做一次幂等插入
// 与频率检查，真实采集由后台 worker 异步执行，不阻塞告警接入。
type FiringEvidenceHook struct {
	collect *aiapp.EvidenceCollectService
}

func NewFiringEvidenceHook(collect *aiapp.EvidenceCollectService) *FiringEvidenceHook {
	return &FiringEvidenceHook{collect: collect}
}

func (h *FiringEvidenceHook) OnAlertFiring(ctx context.Context, alert *alertdomain.Alert) {
	if h == nil || h.collect == nil || alert == nil {
		return
	}
	annotations := make(map[string]any, len(alert.Annotations))
	for key, value := range alert.Annotations {
		annotations[key] = value
	}
	enqueued := h.collect.EnqueueAlertTrigger(ctx, &aiapp.AlertContext{
		ID:              alert.ID,
		Name:            alert.Name,
		Severity:        string(alert.Severity),
		Status:          string(alert.Status),
		RuleName:        alert.RuleName,
		ApplicationID:   alert.ApplicationID,
		ApplicationName: alert.ApplicationName,
		ResourceID:      alert.ResourceID,
		ResourceName:    alert.ResourceName,
		ResourceType:    alert.ResourceType,
		OccurrenceCount: alert.OccurrenceCount,
		LifecycleSeq:    alert.LifecycleSeq,
		FirstSeenAt:     alert.FirstSeenAt.Unix(),
		LastSeenAt:      alert.LastSeenAt.Unix(),
		Labels:          alert.Labels,
		Annotations:     annotations,
	})
	if enqueued {
		logger.From(ctx).Info("evidence collect enqueued",
			logger.String("alert_id", alert.ID),
			logger.Int("lifecycle_seq", alert.LifecycleSeq),
			logger.Int("occurrence_count", alert.OccurrenceCount))
	}
}

func (h *FiringEvidenceHook) OnAlertRecovered(ctx context.Context, alert *alertdomain.Alert) {
	if h == nil || h.collect == nil || alert == nil {
		return
	}
	annotations := make(map[string]any, len(alert.Annotations))
	for key, value := range alert.Annotations {
		annotations[key] = value
	}
	recoveredAt := int64(0)
	if alert.RecoveredAt != nil {
		recoveredAt = alert.RecoveredAt.Unix()
	}
	if h.collect.EnqueueRecovery(ctx, &aiapp.AlertContext{
		ID: alert.ID, Name: alert.Name, Severity: string(alert.Severity), Status: string(alert.Status),
		RuleName: alert.RuleName, ApplicationID: alert.ApplicationID, ApplicationName: alert.ApplicationName,
		ResourceID: alert.ResourceID, ResourceName: alert.ResourceName, ResourceType: alert.ResourceType,
		OccurrenceCount: alert.OccurrenceCount, LifecycleSeq: alert.LifecycleSeq,
		FirstSeenAt: alert.FirstSeenAt.Unix(), LastSeenAt: alert.LastSeenAt.Unix(), RecoveredAt: recoveredAt,
		Labels: alert.Labels, Annotations: annotations,
	}) {
		logger.From(ctx).Info("recovery evidence collect enqueued", logger.String("alert_id", alert.ID))
	}
}
