package application

import (
	"context"

	"github.com/734965549/aiops/internal/alert/domain"
	"github.com/734965549/aiops/pkg/logger"
)

// AlertRecoveryHook 告警恢复后置钩子；实现必须快速返回，通常只入队补记作业。
// 人工 recover 与外部 resolved 共用同一语义：补记只记录恢复后的指标/状态，
// 不伪造已经消失的数据库现场。
type AlertRecoveryHook interface {
	OnAlertRecovered(ctx context.Context, alert *domain.Alert)
}

// notifyAlertRecoveryHooks best-effort 触发恢复钩子；任何钩子 panic 都不影响状态流转。
func notifyAlertRecoveryHooks(ctx context.Context, hooks []AlertRecoveryHook, alert *domain.Alert) {
	for _, hook := range hooks {
		func() {
			defer func() {
				if r := recover(); r != nil {
					logger.From(ctx).Error("alert recovery hook panicked",
						logger.String("alert_id", alert.ID), logger.Any("panic", r))
				}
			}()
			hook.OnAlertRecovered(ctx, alert)
		}()
	}
}
