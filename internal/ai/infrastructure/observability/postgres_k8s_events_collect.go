package observability

import (
	"context"
	"time"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	"github.com/734965549/aiops/internal/ai/evidence"
	"github.com/734965549/aiops/pkg/logger"
)

// K8s 工作负载事件/rollout 证据的链内采集（change_events 的 K8s 侧切片）。
//
// 与应用日志/调用链同一可选证据语义：端口未配置时证据缺席（nil），由覆盖度评估统一表达；
// 无可用工作负载解析时 skipped 并如实记录原因。K8s 事件是瞬态证据——告警触发链与诊断链
// 共用本采集路径，触发时采集能最大化命中集群内短保留期的事件。
//
// 窗口语义与 recent_changes 一致：证据窗口右端（告警最后发生时刻）前 24h。

// k8sEventsLookbackSeconds 是事件/rollout 查询的回看窗口（锚点前 24h）。
const k8sEventsLookbackSeconds = 24 * 3600

// SetK8sWorkloadEvents 注入工作负载事件采集端口（可选依赖）。
func (c *PostgresCollector) SetK8sWorkloadEvents(port aiapp.K8sWorkloadEventsPort) {
	c.k8sEvents = port
}

// deriveK8sWorkloadEventScopes 从连接来源解析证据派生事件采集范围：
// 与日志锚定同一派生口径（只取无歧义的工作负载级解析、去重、限量），
// 但保留集群标识——K8s API 按集群寻址。节点级/资源级/未解析不产生范围。
func deriveK8sWorkloadEventScopes(resolution *aiapp.WorkloadResolutionEvidenceResult) []aiapp.K8sWorkloadEventsScope {
	if resolution == nil || resolution.Status != aiapp.EvidenceStatusOK {
		return nil
	}
	seen := map[string]bool{}
	scopes := make([]aiapp.K8sWorkloadEventsScope, 0, applicationLogMaxWorkloadScopes)
	for _, item := range resolution.Resolutions {
		if len(scopes) >= applicationLogMaxWorkloadScopes {
			break
		}
		if item.Ambiguous || item.Granularity != evidence.WorkloadGranularityWorkload {
			continue
		}
		scope := aiapp.K8sWorkloadEventsScope{
			ClusterResourceID: item.ClusterResourceID,
			Namespace:         item.Namespace,
			WorkloadKind:      item.WorkloadKind,
			WorkloadName:      item.WorkloadName,
			PodName:           item.PodName,
		}
		if scope.ClusterResourceID == "" || scope.Namespace == "" || scope.WorkloadKind == "" || scope.WorkloadName == "" {
			continue
		}
		key := scope.ClusterResourceID + "|" + scope.Label()
		if seen[key] {
			continue
		}
		seen[key] = true
		scopes = append(scopes, scope)
	}
	return scopes
}

// collectK8sWorkloadEvents 采集窗口内工作负载事件/rollout 证据。
// 无可用工作负载范围时 skipped——解析缺失由 workload_resolution 覆盖度统一表达，
// 本证据不重复制造噪音，只如实记录自身状态。
func (c *PostgresCollector) collectK8sWorkloadEvents(ctx context.Context, userID string, q aiapp.PostgresEvidenceQuery, resolution *aiapp.WorkloadResolutionEvidenceResult) *aiapp.K8sWorkloadEventsResult {
	if c.k8sEvents == nil {
		return nil
	}
	scopes := deriveK8sWorkloadEventScopes(resolution)
	if len(scopes) == 0 {
		return &aiapp.K8sWorkloadEventsResult{
			Status: aiapp.EvidenceStatusSkipped, SchemaVersion: aiapp.K8sWorkloadEventsSchemaV1,
			Reason:           "no workload-level resolutions to collect events for",
			CollectionSource: k8sEventsCollectionSource,
		}
	}
	result, err := c.k8sEvents.CollectK8sWorkloadEvents(ctx, userID, aiapp.K8sWorkloadEventsCollectQuery{
		AccountID: q.AccountID, InstanceID: q.InstanceID, ResourceID: q.ResourceID,
		WindowStart: q.To - k8sEventsLookbackSeconds, WindowEnd: q.To,
		Scopes: scopes,
	})
	if err != nil {
		logger.From(ctx).Warn("k8s workload events collection failed", logger.Error(err))
		return &aiapp.K8sWorkloadEventsResult{
			Status: aiapp.EvidenceStatusError, Reason: "k8s workload events collector failed",
			SchemaVersion: aiapp.K8sWorkloadEventsSchemaV1, CollectionSource: k8sEventsCollectionSource,
		}
	}
	if result == nil {
		return nil
	}
	enrichK8sWorkloadEventsMetadata(result, q)
	return result
}

// enrichK8sWorkloadEventsMetadata 回填快照元数据；evidence_id 由 finalizer 统一分配。
func enrichK8sWorkloadEventsMetadata(result *aiapp.K8sWorkloadEventsResult, q aiapp.PostgresEvidenceQuery) {
	if result.SchemaVersion == "" {
		result.SchemaVersion = aiapp.K8sWorkloadEventsSchemaV1
	}
	if result.CollectedAt == 0 {
		result.CollectedAt = time.Now().Unix()
	}
	if result.ResourceID == "" {
		result.ResourceID = q.ResourceID
	}
	if result.InstanceID == "" {
		result.InstanceID = q.InstanceID
	}
	if result.CollectionSource == "" {
		result.CollectionSource = k8sEventsCollectionSource
	}
}
