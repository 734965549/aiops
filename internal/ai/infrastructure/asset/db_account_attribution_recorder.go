package asset

import (
	"context"
	"time"

	aiapplication "github.com/734965549/aiops/internal/ai/application"
	"github.com/734965549/aiops/internal/asset/domain"
)

// dbAccountAttributionRecorderService 是适配器依赖的最小 asset 用例面。
type dbAccountAttributionRecorderService interface {
	RecordCooccurrence(ctx context.Context, observations []domain.ObservedDBAccountWorkload, observedAt time.Time)
}

// DBAccountAttributionRecorderAdapter 把 AI 侧“账号×工作负载”共现上报适配到 asset 用例。
// 账号名只在采集内存阶段存在——本适配器是账号名离开 AI 模块的唯一通道，
// 去向是 CMDB 登记表候选（人工确认后生效），绝不进入证据/日志/审计明文。
type DBAccountAttributionRecorderAdapter struct {
	svc dbAccountAttributionRecorderService
}

func NewDBAccountAttributionRecorderAdapter(svc dbAccountAttributionRecorderService) *DBAccountAttributionRecorderAdapter {
	return &DBAccountAttributionRecorderAdapter{svc: svc}
}

var _ aiapplication.DBAccountCooccurrenceRecorder = (*DBAccountAttributionRecorderAdapter)(nil)

func (a *DBAccountAttributionRecorderAdapter) RecordDBAccountCooccurrence(ctx context.Context, observations []aiapplication.DBAccountCooccurrence) error {
	if a == nil || a.svc == nil || len(observations) == 0 {
		return nil
	}
	out := make([]domain.ObservedDBAccountWorkload, 0, len(observations))
	for _, obs := range observations {
		out = append(out, domain.ObservedDBAccountWorkload{
			IntegrationAccountID: obs.AccountID, Region: obs.Region, InstanceID: obs.InstanceID,
			AccountName: obs.AccountName, DatabaseName: obs.DatabaseName,
			ClusterName: obs.ClusterName, Namespace: obs.Namespace,
			WorkloadKind: obs.WorkloadKind, WorkloadName: obs.WorkloadName,
		})
	}
	a.svc.RecordCooccurrence(ctx, out, time.Now().UTC())
	return nil
}
