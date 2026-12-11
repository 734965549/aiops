package domain

import (
	"context"
	"strings"
	"time"
)

// Pod IP 时间版本清单（证据完备性 P1-2，design §5.3）。
//
// 一行 = 某 Pod 在某个 IP 上存活的一段时间：IP 变化或 Pod 消失即关闭旧版本、不覆盖旧区间，
// 诊断按“pod_ip + 会话时间”命中版本得到工作负载；同一时刻命中多行视为歧义。
// 数据来自 CCE Kubernetes API 的周期观测，属基础设施资产属性（与 ECS 私网 IP 同类）。

// PodIPVersion 是一段 Pod IP 存活区间。DeletedAt 为空表示开放（最近一次观测仍存在）。
type PodIPVersion struct {
	VersionID            string
	IntegrationAccountID string
	ClusterResourceID    string // CMDB 中 CCE 集群资源的业务 ID
	CloudClusterID       string // CCE 集群云 ID
	Namespace            string
	PodName              string
	PodUID               string
	PodIP                string
	NodeName             string
	WorkloadKind         string // Deployment/StatefulSet/DaemonSet/Job/Pod（无控制器）
	WorkloadName         string
	FirstSeenAt          time.Time
	LastSeenAt           time.Time
	DeletedAt            *time.Time
	CreatedAt            time.Time
	UpdatedAt            time.Time
}

// ObservedPod 是一次 Kubernetes 列表观测里的一个 Pod（已解析控制器归属）。
type ObservedPod struct {
	Namespace    string
	Name         string
	UID          string
	IP           string
	NodeName     string
	Phase        string
	HostNetwork  bool
	WorkloadKind string
	WorkloadName string
	// StartedAt 是 Pod 启动时间（status.startTime，缺失时为 creationTimestamp）；零值表示未知。
	StartedAt time.Time
}

// holdsPodIP 判断观测到的 Pod 是否真实占用独立 Pod IP：
// hostNetwork Pod 的 podIP 是节点 IP（映射到工作负载会把整台节点的流量误归属）；
// Succeeded/Failed 的 Pod 已释放 IP，IP 可能很快被复用；无 IP 或无 UID 的 Pod 无法建立版本。
func (p ObservedPod) holdsPodIP() bool {
	if p.HostNetwork || strings.TrimSpace(p.UID) == "" || strings.TrimSpace(p.IP) == "" {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(p.Phase)) {
	case "succeeded", "failed":
		return false
	}
	return true
}

// PodVersionPlan 是一次观测对开放版本的变更计划（纯数据，仓储负责事务落库）。
type PodVersionPlan struct {
	Insert []PodIPVersion // 新版本（新 Pod 或 IP 变化）
	Touch  []PodIPVersion // 仍存活的开放版本：刷新 last_seen_at 与元数据
	Close  []PodIPVersion // 消失/换 IP 的开放版本：写 deleted_at
}

// ReconcilePodVersions 根据本次观测与当前开放版本计算变更计划。
//
//   - 同 UID 同 IP：touch（last_seen_at=observedAt，刷新节点/工作负载元数据）；
//   - 同 UID 不同 IP：关闭旧版本并插入新版本；
//   - 开放版本不在本次观测里：关闭（deleted_at=observedAt）；
//   - 新 Pod：插入，first_seen_at 取 min(observedAt, StartedAt)（IP 在 Pod 启动时已分配）。
func ReconcilePodVersions(base PodIPVersion, open []PodIPVersion, observed []ObservedPod, observedAt time.Time, newID func() string) PodVersionPlan {
	openByUID := make(map[string]PodIPVersion, len(open))
	for _, version := range open {
		openByUID[version.PodUID] = version
	}
	plan := PodVersionPlan{}
	present := make(map[string]struct{}, len(observed))
	for _, pod := range observed {
		if !pod.holdsPodIP() {
			continue
		}
		uid := strings.TrimSpace(pod.UID)
		ip := strings.TrimSpace(pod.IP)
		present[uid] = struct{}{}
		current, exists := openByUID[uid]
		if exists && current.PodIP == ip {
			current.LastSeenAt = observedAt
			current.NodeName, current.WorkloadKind, current.WorkloadName = pod.NodeName, pod.WorkloadKind, pod.WorkloadName
			plan.Touch = append(plan.Touch, current)
			continue
		}
		if exists {
			closed := current
			at := observedAt
			closed.DeletedAt = &at
			plan.Close = append(plan.Close, closed)
		}
		first := observedAt
		if !pod.StartedAt.IsZero() && pod.StartedAt.Before(first) {
			first = pod.StartedAt
		}
		version := base
		version.VersionID = newID()
		version.Namespace, version.PodName, version.PodUID, version.PodIP = pod.Namespace, pod.Name, uid, ip
		version.NodeName, version.WorkloadKind, version.WorkloadName = pod.NodeName, pod.WorkloadKind, pod.WorkloadName
		version.FirstSeenAt, version.LastSeenAt, version.DeletedAt = first, observedAt, nil
		plan.Insert = append(plan.Insert, version)
	}
	for _, version := range open {
		if _, ok := present[version.PodUID]; ok {
			continue
		}
		closed := version
		at := observedAt
		closed.DeletedAt = &at
		plan.Close = append(plan.Close, closed)
	}
	return plan
}

// PodVersionReconcileResult 是一次集群观测落库的计数。
type PodVersionReconcileResult struct {
	Inserted int
	Touched  int
	Closed   int
}

// PodIPVersionRepository 是 Pod IP 时间版本清单持久化接口。
type PodIPVersionRepository interface {
	// ReconcileCluster 在同一事务内锁定该集群的开放版本，按 ReconcilePodVersions 计划落库。
	ReconcileCluster(ctx context.Context, base PodIPVersion, observed []ObservedPod, observedAt time.Time) (PodVersionReconcileResult, error)
	// FindByIPAt 返回账号内在时刻 at 覆盖 podIP 的版本：first_seen_at-slack ≤ at ≤ 结束时间+slack，
	// 结束时间为 deleted_at，开放版本取 last_seen_at。返回多行即歧义，由调用方判定。
	FindByIPAt(ctx context.Context, integrationAccountID, podIP string, at time.Time, slack time.Duration) ([]PodIPVersion, error)
	// LatestObservedAt 返回账号内最近一次观测时间（任意版本 last_seen_at/deleted_at 的最大值），用于识别清单空档。
	LatestObservedAt(ctx context.Context, integrationAccountID string) (time.Time, bool, error)
	// PurgeBefore 删除结束时间早于 cutoff 的已关闭版本，返回删除行数。
	PurgeBefore(ctx context.Context, cutoff time.Time) (int64, error)
}
