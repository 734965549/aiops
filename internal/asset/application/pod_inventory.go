package application

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/asset/domain"
	"github.com/734965549/aiops/pkg/logger"
)

// Pod IP 时间版本清单服务（证据完备性 P1-2，design §5.3/§8）。
//
// 周期观测 CCE 集群的 Pod 列表，把变化沉淀为带时间区间的版本；诊断按“pod_ip + 会话时间”命中工作负载。
// 账号/集群发现与 Kubernetes 访问由装配层适配（asset 不 import observability 基础设施）。

// PodInventoryTarget 是一次观测的目标集群。
type PodInventoryTarget struct {
	AccountID         string
	Region            string
	ClusterResourceID string // CMDB 中 CCE 集群资源的业务 ID
	CloudClusterID    string
}

// PodInventorySource 列出观测目标并读取其 Pod 快照。
// FetchPods 对拒绝访问应返回可被 errors.Is 识别的 ErrPodInventoryForbidden，便于计入 RBAC 缺口。
type PodInventorySource interface {
	ListTargets(ctx context.Context, accountID string) ([]PodInventoryTarget, error)
	FetchPods(ctx context.Context, target PodInventoryTarget) ([]domain.ObservedPod, error)
}

// ErrPodInventoryForbidden 表示 Kubernetes API 拒绝了平台 IAM 身份（缺集群级只读 RBAC 或签名被拒）。
var ErrPodInventoryForbidden = errors.New("pod inventory: cluster access forbidden")

// PodInventoryRunSummary 汇总一轮观测结果。
type PodInventoryRunSummary struct {
	Clusters  int
	Succeeded int
	Forbidden int
	Failed    int
	Inserted  int
	Touched   int
	Closed    int
}

// PodInventoryService 编排观测与保留期清理。
type PodInventoryService struct {
	source    PodInventorySource
	versions  domain.PodIPVersionRepository
	retention time.Duration
	now       func() time.Time
}

func NewPodInventoryService(source PodInventorySource, versions domain.PodIPVersionRepository, retention time.Duration) *PodInventoryService {
	if retention <= 0 {
		retention = 7 * 24 * time.Hour
	}
	return &PodInventoryService{source: source, versions: versions, retention: retention, now: time.Now}
}

// RefreshAll 观测全部目标集群；单集群失败只计数不阻断其它集群。
func (s *PodInventoryService) RefreshAll(ctx context.Context) PodInventoryRunSummary {
	return s.refresh(ctx, "")
}

// RefreshIfStale 在账号最近一次观测早于 maxAge（或从未观测）时刷新该账号全部集群，
// 供诊断在匹配前确保清单足够新；maxAge<=0 总是刷新。返回是否执行了刷新。
func (s *PodInventoryService) RefreshIfStale(ctx context.Context, accountID string, maxAge time.Duration) (bool, PodInventoryRunSummary) {
	accountID = strings.TrimSpace(accountID)
	if s == nil || s.source == nil || s.versions == nil || accountID == "" {
		return false, PodInventoryRunSummary{}
	}
	if maxAge > 0 {
		if latest, ok, err := s.versions.LatestObservedAt(ctx, accountID); err == nil && ok && s.now().Sub(latest) < maxAge {
			return false, PodInventoryRunSummary{}
		}
	}
	return true, s.refresh(ctx, accountID)
}

func (s *PodInventoryService) refresh(ctx context.Context, accountID string) PodInventoryRunSummary {
	summary := PodInventoryRunSummary{}
	if s == nil || s.source == nil || s.versions == nil {
		return summary
	}
	targets, err := s.source.ListTargets(ctx, accountID)
	if err != nil {
		logger.From(ctx).Warn("pod inventory list targets failed", logger.Error(err))
		return summary
	}
	for _, target := range targets {
		if ctx.Err() != nil {
			break
		}
		summary.Clusters++
		observedAt := s.now().UTC()
		pods, fetchErr := s.source.FetchPods(ctx, target)
		if fetchErr != nil {
			// 拉取失败不能被当成“集群里没有 Pod”去关闭全部版本，保持现有版本不变，只计数。
			if errors.Is(fetchErr, ErrPodInventoryForbidden) {
				summary.Forbidden++
			} else {
				summary.Failed++
			}
			logger.From(ctx).Warn("pod inventory fetch failed",
				logger.String("cluster_resource_id", target.ClusterResourceID), logger.Error(fetchErr))
			continue
		}
		result, reconcileErr := s.versions.ReconcileCluster(ctx, domain.PodIPVersion{
			IntegrationAccountID: target.AccountID, ClusterResourceID: target.ClusterResourceID, CloudClusterID: target.CloudClusterID,
		}, pods, observedAt)
		if reconcileErr != nil {
			summary.Failed++
			logger.From(ctx).Warn("pod inventory reconcile failed",
				logger.String("cluster_resource_id", target.ClusterResourceID), logger.Error(reconcileErr))
			continue
		}
		summary.Succeeded++
		summary.Inserted += result.Inserted
		summary.Touched += result.Touched
		summary.Closed += result.Closed
	}
	return summary
}

// Purge 删除超过保留期的版本。
func (s *PodInventoryService) Purge(ctx context.Context) (int64, error) {
	if s == nil || s.versions == nil {
		return 0, nil
	}
	return s.versions.PurgeBefore(ctx, s.now().Add(-s.retention))
}

// PodInventoryWorker 周期观测 worker：config-gated 默认关闭，多实例只应单实例启用。
type PodInventoryWorker struct {
	service *PodInventoryService
}

func NewPodInventoryWorker(service *PodInventoryService) *PodInventoryWorker {
	return &PodInventoryWorker{service: service}
}

// Start 立即观测一轮后按 interval 周期执行；每小时清理一次过期版本。ctx 取消即退出。
func (w *PodInventoryWorker) Start(ctx context.Context, interval time.Duration) {
	if w == nil || w.service == nil || interval <= 0 {
		return
	}
	w.runOnce(ctx)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	lastPurge := time.Now()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			w.runOnce(ctx)
			if time.Since(lastPurge) >= time.Hour {
				lastPurge = time.Now()
				if purged, err := w.service.Purge(ctx); err != nil {
					logger.From(ctx).Warn("pod inventory purge failed", logger.Error(err))
				} else if purged > 0 {
					logger.From(ctx).Info("pod inventory purged expired versions", logger.Int("purged", int(purged)))
				}
			}
		}
	}
}

func (w *PodInventoryWorker) runOnce(ctx context.Context) {
	summary := w.service.RefreshAll(ctx)
	if summary.Clusters == 0 {
		return
	}
	logger.From(ctx).Info("pod inventory cycle done",
		logger.Int("clusters", summary.Clusters), logger.Int("succeeded", summary.Succeeded),
		logger.Int("forbidden", summary.Forbidden), logger.Int("failed", summary.Failed),
		logger.Int("inserted", summary.Inserted), logger.Int("closed", summary.Closed))
}
