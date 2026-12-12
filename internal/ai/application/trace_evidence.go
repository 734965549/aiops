package application

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/734965549/aiops/internal/ai/evidence"
	"github.com/734965549/aiops/pkg/logger"
	"github.com/google/uuid"
)

// trace 证据类型已迁至 internal/ai/evidence；别名保持迁移期兼容。
const (
	TraceEvidenceSchemaV1             = evidence.TraceEvidenceSchemaV1
	TraceCorroborationK8sAttributes   = evidence.TraceCorroborationK8sAttributes
	TraceCorroborationServiceNameOnly = evidence.TraceCorroborationServiceNameOnly
	TraceMatchPrivateIPLiteral        = evidence.TraceMatchPrivateIPLiteral
)

type (
	TraceSpanRef              = evidence.TraceSpanRef
	TraceDBSpan               = evidence.TraceDBSpan
	TraceEvidenceQueryContext = evidence.TraceEvidenceQueryContext
	TraceEvidenceResult       = evidence.TraceEvidenceResult
	TraceEvidenceCollectQuery = evidence.TraceEvidenceCollectQuery
)

// TraceEvidencePort 调用链证据采集端口（证据完备性 P1-4b）。
// 实现负责：实例坐标内存解析、后端账号发现与数据范围校验、厂商查询、
// server.address 内存命中、trace 扩展查询；快照由 finalizer 统一 fail-closed 落库。
type TraceEvidencePort interface {
	CollectTraces(ctx context.Context, userID string, q TraceEvidenceCollectQuery) (*TraceEvidenceResult, error)
}

// TraceInstanceCoordinateResolver 在采集内存阶段解析目标 RDS 实例的私网坐标。
// 返回值只用于 server.address 的内存命中判定：绝不写入证据 payload、日志、Prompt、
// 审计或查询条件（obs_evidence_ref.query_params 会持久化查询口径，IP 下推等同于落库）。
type TraceInstanceCoordinateResolver interface {
	ResolveInstancePrivateIPs(ctx context.Context, q TraceEvidenceCollectQuery) ([]string, error)
}

func cloneTraceEvidence(in *TraceEvidenceResult) *TraceEvidenceResult {
	if in == nil {
		return nil
	}
	out := *in
	out.Limitations = append([]string(nil), in.Limitations...)
	out.CollectionErrors = append([]string(nil), in.CollectionErrors...)
	out.Spans = make([]TraceDBSpan, len(in.Spans))
	for i, span := range in.Spans {
		out.Spans[i] = span
		if span.Entry != nil {
			entry := *span.Entry
			out.Spans[i].Entry = &entry
		}
		if span.LongestChild != nil {
			child := *span.LongestChild
			out.Spans[i].LongestChild = &child
		}
	}
	if in.Query != nil {
		q := *in.Query
		q.ServiceCandidates = append([]string(nil), in.Query.ServiceCandidates...)
		q.WorkloadScopes = append([]ApplicationLogWorkloadScope(nil), in.Query.WorkloadScopes...)
		q.Windows = append([]ApplicationLogWindow(nil), in.Query.Windows...)
		if len(in.Query.ServiceCandidateSources) > 0 {
			q.ServiceCandidateSources = make(map[string]string, len(in.Query.ServiceCandidateSources))
			for name, source := range in.Query.ServiceCandidateSources {
				q.ServiceCandidateSources[name] = source
			}
		}
		out.Query = &q
	}
	return &out
}

// capTraceEvidenceBytes 按字节预算从尾部丢弃 span 条目（输入已按诊断优先级排序，尾部价值最低）；
// 计数与 truncated 保留。事实 pointer 始终以裁剪后 spans 下标为准。
func capTraceEvidenceBytes(in *TraceEvidenceResult, maxBytes int) (*TraceEvidenceResult, error) {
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
	trimmed := cloneTraceEvidence(in)
	trimmed.Truncated = true
	for {
		raw, err = json.Marshal(trimmed)
		if err != nil {
			return nil, err
		}
		if len(raw) <= maxBytes {
			trimmed.RetainedCount = len(trimmed.Spans)
			return trimmed, nil
		}
		if len(trimmed.Spans) == 0 {
			return nil, errors.New("trace evidence metadata exceeds payload limit")
		}
		trimmed.Spans = trimmed.Spans[:len(trimmed.Spans)-1]
	}
}

// finalizeTraceEvidence 定稿调用链证据：补元数据、裁剪并 fail-closed 落库。
// 与 db log/application log 同一可选证据语义：只有 ok 且持久化成功的证据才携带 spans 与
// evidence_id 进入诊断；持久化失败转为 error 并清空条目，不把未落库数据交给模型。
func finalizeTraceEvidence(ctx context.Context, store PostgresEvidenceStore, query PostgresEvidenceQuery, in *TraceEvidenceResult, sourceEvidenceID string, maxBytes int) *TraceEvidenceResult {
	if in == nil {
		return nil
	}
	out := cloneTraceEvidence(in)
	preparePostgresDimensionMetadata(ctx, &out.TraceID, &out.ResourceID, &out.InstanceID, &out.WindowStart, &out.WindowEnd, &out.CollectedAt, query)
	if out.SchemaVersion == "" {
		out.SchemaVersion = TraceEvidenceSchemaV1
	}
	if out.SourceEvidenceID == "" {
		out.SourceEvidenceID = sourceEvidenceID
	}
	if out.Status != EvidenceStatusOK {
		out.Spans, out.RetainedCount, out.EvidenceID = nil, 0, ""
		return out
	}
	out.EvidenceID = "ev-" + uuid.NewString()
	out.OriginalCount = len(out.Spans)
	out.RetainedCount = out.OriginalCount
	capped, err := capTraceEvidenceBytes(out, maxBytes)
	if err != nil {
		return failTraceEvidence(out, "trace_snapshot_encode_failed")
	}
	out = capped
	if store == nil {
		return failTraceEvidence(out, "trace_snapshot_store_disabled")
	}
	if err := store.SaveTraceEvidence(ctx, query, out); err != nil {
		logger.From(ctx).Warn("trace evidence snapshot persist failed",
			logger.String("evidence_id", out.EvidenceID), logger.Error(err))
		return failTraceEvidence(out, "trace_snapshot_persist_failed")
	}
	return out
}

func failTraceEvidence(in *TraceEvidenceResult, reason string) *TraceEvidenceResult {
	in.Status, in.Reason = EvidenceStatusError, reason
	in.Spans, in.RetainedCount, in.EvidenceID = nil, 0, ""
	return in
}
