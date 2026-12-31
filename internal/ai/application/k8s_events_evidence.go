package application

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/734965549/aiops/internal/ai/evidence"
	"github.com/734965549/aiops/pkg/logger"
	"github.com/google/uuid"
)

// K8s 工作负载事件/rollout 证据（证据完备性 design §6.4 change_events 的 K8s 侧切片）。
// 类型定义与归属推导在 internal/ai/evidence；本文件是应用层端口与定稿辅助，
// 与 trace_evidence.go / workload_resolution_evidence.go 同一模式。

const K8sWorkloadEventsSchemaV1 = evidence.K8sWorkloadEventsSchemaV1

type (
	K8sWorkloadEventsScope        = evidence.K8sWorkloadEventsScope
	K8sWorkloadEvent              = evidence.K8sWorkloadEvent
	K8sRolloutRevision            = evidence.K8sRolloutRevision
	K8sPodHealth                  = evidence.K8sPodHealth
	K8sContainerHealth            = evidence.K8sContainerHealth
	K8sWorkloadEventsWorkload     = evidence.K8sWorkloadEventsWorkload
	K8sWorkloadEventsQueryContext = evidence.K8sWorkloadEventsQueryContext
	K8sWorkloadEventsResult       = evidence.K8sWorkloadEventsResult
)

// K8sWorkloadEventsCollectQuery 是一次工作负载事件/rollout 采集的输入。
// 范围必须来自 workload_resolution 证据（服务端派生，不接受自由文本）；
// 窗口语义与 recent_changes 一致：锚点前 24h。
type K8sWorkloadEventsCollectQuery struct {
	AccountID   string
	InstanceID  string
	ResourceID  string
	WindowStart int64
	WindowEnd   int64
	Scopes      []K8sWorkloadEventsScope
}

// K8sWorkloadEventsPort 由 infrastructure/observability 适配实现：
// 经 CCE Kubernetes API 读取命名空间事件/Pod/ReplicaSet，在内存做精确归属推导。
// 实现方负责账号解析、数据范围校验、RBAC 拒绝映射与超时降级；
// 业务失败以 Result.Status/分节状态表达，只有端口本身不可用才返回 error。
type K8sWorkloadEventsPort interface {
	CollectK8sWorkloadEvents(ctx context.Context, userID string, q K8sWorkloadEventsCollectQuery) (*K8sWorkloadEventsResult, error)
}

func cloneK8sWorkloadEventsEvidence(in *K8sWorkloadEventsResult) *K8sWorkloadEventsResult {
	if in == nil {
		return nil
	}
	out := *in
	out.Limitations = append([]string(nil), in.Limitations...)
	out.CollectionErrors = append([]string(nil), in.CollectionErrors...)
	out.Workloads = make([]K8sWorkloadEventsWorkload, len(in.Workloads))
	for i, section := range in.Workloads {
		out.Workloads[i] = section
		out.Workloads[i].Events = append([]K8sWorkloadEvent(nil), section.Events...)
		out.Workloads[i].Revisions = append([]K8sRolloutRevision(nil), section.Revisions...)
		out.Workloads[i].Pods = make([]evidence.K8sPodHealth, len(section.Pods))
		for j := range section.Pods {
			out.Workloads[i].Pods[j] = section.Pods[j]
			out.Workloads[i].Pods[j].Containers = append([]evidence.K8sContainerHealth(nil), section.Pods[j].Containers...)
		}
	}
	if in.Query != nil {
		q := *in.Query
		q.Scopes = append([]K8sWorkloadEventsScope(nil), in.Query.Scopes...)
		out.Query = &q
	}
	return &out
}

// capK8sWorkloadEventsBytes 按字节预算从尾部丢弃工作负载分节（输入按诊断优先级排序，
// 尾部价值最低）；单节内部已在采集时按事件/修订上限预裁剪。
func capK8sWorkloadEventsBytes(in *K8sWorkloadEventsResult, maxBytes int) (*K8sWorkloadEventsResult, error) {
	if in == nil {
		return nil, nil
	}
	if maxBytes <= 0 {
		maxBytes = maxEvidencePayloadBytes
	}
	raw, err := json.Marshal(in)
	if err != nil {
		return nil, err
	}
	if len(raw) <= maxBytes {
		return in, nil
	}
	trimmed := cloneK8sWorkloadEventsEvidence(in)
	trimmed.Truncated = true
	for {
		raw, err = json.Marshal(trimmed)
		if err != nil {
			return nil, err
		}
		if len(raw) <= maxBytes {
			return trimmed, nil
		}
		if len(trimmed.Workloads) == 0 {
			return nil, errors.New("k8s workload events evidence metadata exceeds payload limit")
		}
		trimmed.Workloads = trimmed.Workloads[:len(trimmed.Workloads)-1]
	}
}

// finalizeK8sWorkloadEventsEvidence 定稿工作负载事件快照：补元数据、裁剪、fail-closed 落库。
// 与 trace/workload_resolution 同一可选证据语义：只有 ok 且持久化成功的证据才携带
// evidence_id 进入诊断；失败只影响本证据。
func finalizeK8sWorkloadEventsEvidence(ctx context.Context, store PostgresEvidenceStore, query PostgresEvidenceQuery, in *K8sWorkloadEventsResult, sourceEvidenceID string, maxBytes int) *K8sWorkloadEventsResult {
	if in == nil {
		return nil
	}
	out := cloneK8sWorkloadEventsEvidence(in)
	preparePostgresDimensionMetadata(ctx, &out.TraceID, &out.ResourceID, &out.InstanceID, &out.WindowStart, &out.WindowEnd, &out.CollectedAt, query)
	if out.SchemaVersion == "" {
		out.SchemaVersion = K8sWorkloadEventsSchemaV1
	}
	if out.SourceEvidenceID == "" {
		out.SourceEvidenceID = sourceEvidenceID
	}
	if out.Status != EvidenceStatusOK {
		out.Workloads, out.EvidenceID = nil, ""
		return out
	}
	out.EvidenceID = "ev-" + uuid.NewString()
	capped, err := capK8sWorkloadEventsBytes(out, maxBytes)
	if err != nil {
		return failK8sWorkloadEventsEvidence(out, "k8s_workload_events_snapshot_encode_failed")
	}
	out = capped
	if store == nil {
		return failK8sWorkloadEventsEvidence(out, "k8s_workload_events_snapshot_store_disabled")
	}
	if err := store.SaveK8sWorkloadEvents(ctx, query, out); err != nil {
		logger.From(ctx).Warn("k8s workload events evidence snapshot persist failed",
			logger.String("evidence_id", out.EvidenceID), logger.Error(err))
		return failK8sWorkloadEventsEvidence(out, "k8s_workload_events_snapshot_persist_failed")
	}
	return out
}

func failK8sWorkloadEventsEvidence(in *K8sWorkloadEventsResult, reason string) *K8sWorkloadEventsResult {
	if in == nil {
		return nil
	}
	in.Status, in.Reason = EvidenceStatusError, reason
	in.Workloads, in.EvidenceID = nil, ""
	return in
}
