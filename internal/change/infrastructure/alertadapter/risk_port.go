// Package alertadapter 适配 Change 告警风险端口到 Alert 仓储（批次 W4e）。
package alertadapter

import (
	"context"

	alertdomain "github.com/734965549/aiops/internal/alert/domain"
)

type RiskPort struct {
	alerts alertdomain.AlertRepository
}

func NewRiskPort(alerts alertdomain.AlertRepository) *RiskPort {
	return &RiskPort{alerts: alerts}
}

// CountFiringByApplication 统计应用当前 firing 告警数（变更风险输入证据）。
func (p *RiskPort) CountFiringByApplication(ctx context.Context, applicationID string) (int64, error) {
	if p == nil || p.alerts == nil {
		return 0, nil
	}
	// 活跃告警语义：未关闭的 new/acknowledged/processing（平台无 firing 状态——
	// firing 是接入侧概念，平台生命周期以处理状态表达）。
	return p.alerts.Count(ctx, alertdomain.AlertFilter{
		ApplicationID: applicationID,
		Statuses: []alertdomain.AlertStatus{
			alertdomain.StatusNew, alertdomain.StatusAcknowledged, alertdomain.StatusProcessing,
		},
	})
}
