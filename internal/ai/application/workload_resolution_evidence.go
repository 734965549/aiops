package application

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/734965549/aiops/internal/ai/evidence"
	"github.com/734965549/aiops/pkg/logger"
	"github.com/google/uuid"
)

// workload_resolution 证据类型已迁至 internal/ai/evidence；别名保持迁移期兼容。
const WorkloadResolutionEvidenceSchemaV1 = evidence.WorkloadResolutionEvidenceSchemaV1

type (
	WorkloadResolution               = evidence.WorkloadResolution
	WorkloadResolveClient            = evidence.WorkloadResolveClient
	WorkloadResolveQuery             = evidence.WorkloadResolveQuery
	WorkloadResolutionEvidenceResult = evidence.WorkloadResolutionEvidenceResult
)

// WorkloadResolver 由 asset 上下文适配实现：用采集内存阶段的完整客户端 IP，按“容器/ENI 网段 → Pod IP 时间版本 →
// CCE 节点 → ECS 私网 IP”解析连接来源。实现方负责账号范围隔离；完整 IP 不得进入返回结果、日志或审计。
type WorkloadResolver interface {
	ResolveWorkloads(ctx context.Context, userID string, q WorkloadResolveQuery) (*WorkloadResolutionEvidenceResult, error)
}

func cloneWorkloadResolutionEvidence(in *WorkloadResolutionEvidenceResult) *WorkloadResolutionEvidenceResult {
	if in == nil {
		return nil
	}
	out := *in
	out.Limitations = append([]string(nil), in.Limitations...)
	out.CollectionErrors = append([]string(nil), in.CollectionErrors...)
	out.Resolutions = make([]WorkloadResolution, len(in.Resolutions))
	for i, item := range in.Resolutions {
		out.Resolutions[i] = item
		out.Resolutions[i].Limitations = append([]string(nil), item.Limitations...)
	}
	return &out
}

// capWorkloadResolutionBytes 按字节预算从尾部丢弃解析条目（输入已按诊断优先级排序，尾部价值最低）；计数与 truncated 保留。
func capWorkloadResolutionBytes(in *WorkloadResolutionEvidenceResult, maxBytes int) (*WorkloadResolutionEvidenceResult, error) {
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
	trimmed := cloneWorkloadResolutionEvidence(in)
	trimmed.Truncated = true
	for {
		raw, err = json.Marshal(trimmed)
		if err != nil {
			return nil, err
		}
		if len(raw) <= maxBytes {
			trimmed.RetainedCount = len(trimmed.Resolutions)
			return trimmed, nil
		}
		if len(trimmed.Resolutions) == 0 {
			return nil, errors.New("workload resolution evidence metadata exceeds payload limit")
		}
		trimmed.Resolutions = trimmed.Resolutions[:len(trimmed.Resolutions)-1]
	}
}

// finalizeWorkloadResolutionEvidence 定稿身份解析快照：补元数据、裁剪、fail-closed 落库。
// 与其它独立快照同一语义：只有 ok 且持久化成功的证据才携带 evidence_id 进入诊断；失败只影响本证据。
func finalizeWorkloadResolutionEvidence(ctx context.Context, store PostgresEvidenceStore, query PostgresEvidenceQuery, in *WorkloadResolutionEvidenceResult, sourceEvidenceID string, maxBytes int) *WorkloadResolutionEvidenceResult {
	if in == nil {
		return nil
	}
	out := cloneWorkloadResolutionEvidence(in)
	preparePostgresDimensionMetadata(ctx, &out.TraceID, &out.ResourceID, &out.InstanceID, &out.WindowStart, &out.WindowEnd, &out.CollectedAt, query)
	if out.SchemaVersion == "" {
		out.SchemaVersion = WorkloadResolutionEvidenceSchemaV1
	}
	if out.SourceEvidenceID == "" {
		out.SourceEvidenceID = sourceEvidenceID
	}
	if out.Status == "" {
		out.Status = EvidenceStatusOK
	}
	if out.Status != EvidenceStatusOK {
		out.Resolutions, out.RetainedCount, out.EvidenceID = nil, 0, ""
		return out
	}
	out.EvidenceID = "ev-" + uuid.NewString()
	out.OriginalCount = len(out.Resolutions)
	out.RetainedCount = out.OriginalCount
	capped, err := capWorkloadResolutionBytes(out, maxBytes)
	if err != nil {
		return failWorkloadResolutionEvidence(out, "workload_resolution_snapshot_encode_failed")
	}
	out = capped
	if store == nil {
		return failWorkloadResolutionEvidence(out, "workload_resolution_snapshot_store_disabled")
	}
	if err := store.SavePostgresWorkloadResolution(ctx, query, out); err != nil {
		logger.From(ctx).Warn("workload resolution evidence snapshot persist failed",
			logger.String("evidence_id", out.EvidenceID), logger.Error(err))
		return failWorkloadResolutionEvidence(out, "workload_resolution_snapshot_persist_failed")
	}
	return out
}

func failWorkloadResolutionEvidence(in *WorkloadResolutionEvidenceResult, reason string) *WorkloadResolutionEvidenceResult {
	in.Status, in.Reason = EvidenceStatusError, reason
	in.Resolutions, in.RetainedCount, in.EvidenceID = nil, 0, ""
	return in
}
