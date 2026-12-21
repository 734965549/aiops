package observability

import (
	"context"
	"errors"
	"time"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	obsapp "github.com/734965549/aiops/internal/observability/application"
	obsdomain "github.com/734965549/aiops/internal/observability/domain"
	httpx "github.com/734965549/aiops/pkg/transport/http"
)

type postgresDimensionSnapshot struct {
	evidenceID      string
	evidenceType    string
	collector       string
	queryType       string
	provider        string
	traceID         string
	resourceID      string
	cloudResourceID string
	schemaVersion   string
	status          string
	reason          string
	windowStart     int64
	windowEnd       int64
	collectedAt     int64
	originalCount   int
	truncated       bool
	summary         map[string]any
	payload         any
}

func (s *SnapshotStore) SavePostgresTopSQL(ctx context.Context, query aiapp.PostgresEvidenceQuery, evidence *aiapp.PostgresTopSQLEvidenceResult) error {
	if evidence == nil {
		return errors.New("postgres top sql evidence snapshot is nil")
	}
	return s.savePostgresDimensionSnapshot(ctx, query, postgresDimensionSnapshot{
		evidenceID: evidence.EvidenceID, evidenceType: "postgres_top_sql", collector: aiapp.PostgresTopSQLEvidenceSchemaV1,
		queryType: "postgres_top_sql", provider: evidence.Provider, traceID: evidence.TraceID,
		resourceID: evidence.ResourceID, cloudResourceID: evidence.InstanceID, schemaVersion: evidence.SchemaVersion,
		status: evidence.Status, reason: evidence.Reason, windowStart: evidence.WindowStart, windowEnd: evidence.WindowEnd,
		collectedAt: evidence.CollectedAt, originalCount: evidence.OriginalCount, truncated: evidence.Truncated,
		summary: map[string]any{
			"top_sql_count": len(evidence.TopSQL), "total_count": evidence.TotalCount,
			"source_evidence_id": evidence.SourceEvidenceID, "original_count": evidence.OriginalCount,
			"retained_count": evidence.RetainedCount, "truncated": evidence.Truncated,
		},
		payload: evidence,
	})
}

// SaveTraceEvidence 持久化调用链证据快照（ai.trace_evidence.v1，P1-4b）。
// 与其它维度快照同一独立快照语义：fail-closed，未落库不进模型；
// payload 只记录 server.address 命中方式，不含地址原文。
func (s *SnapshotStore) SaveTraceEvidence(ctx context.Context, query aiapp.PostgresEvidenceQuery, evidence *aiapp.TraceEvidenceResult) error {
	if evidence == nil {
		return errors.New("trace evidence snapshot is nil")
	}
	k8sHits, nameOnlyHits := 0, 0
	for _, span := range evidence.Spans {
		if span.Corroboration == aiapp.TraceCorroborationK8sAttributes {
			k8sHits++
		} else {
			nameOnlyHits++
		}
	}
	return s.savePostgresDimensionSnapshot(ctx, query, postgresDimensionSnapshot{
		evidenceID: evidence.EvidenceID, evidenceType: "trace", collector: aiapp.TraceEvidenceSchemaV1,
		queryType: "trace", provider: evidence.Provider, traceID: evidence.TraceID,
		resourceID: evidence.ResourceID, cloudResourceID: evidence.InstanceID, schemaVersion: evidence.SchemaVersion,
		status: evidence.Status, reason: evidence.Reason, windowStart: evidence.WindowStart, windowEnd: evidence.WindowEnd,
		collectedAt: evidence.CollectedAt, originalCount: evidence.OriginalCount, truncated: evidence.Truncated,
		summary: map[string]any{
			"span_count": len(evidence.Spans), "k8s_attribute_hits": k8sHits, "service_name_only_hits": nameOnlyHits,
			"source_evidence_id": evidence.SourceEvidenceID, "original_count": evidence.OriginalCount,
			"retained_count": evidence.RetainedCount, "truncated": evidence.Truncated,
			"limitations": evidence.Limitations, "collection_errors": evidence.CollectionErrors,
		},
		payload: evidence,
	})
}

// SavePostgresWorkloadResolution 持久化连接来源→工作负载解析快照（ai.workload_resolution.v1）。
// 与其它维度快照同一独立快照语义：fail-closed，未落库不进模型；payload 不含完整客户端 IP。
func (s *SnapshotStore) SavePostgresWorkloadResolution(ctx context.Context, query aiapp.PostgresEvidenceQuery, evidence *aiapp.WorkloadResolutionEvidenceResult) error {
	if evidence == nil {
		return errors.New("workload resolution evidence snapshot is nil")
	}
	return s.savePostgresDimensionSnapshot(ctx, query, postgresDimensionSnapshot{
		evidenceID: evidence.EvidenceID, evidenceType: "workload_resolution", collector: aiapp.WorkloadResolutionEvidenceSchemaV1,
		queryType: "workload_resolution", provider: evidence.Provider, traceID: evidence.TraceID,
		resourceID: evidence.ResourceID, cloudResourceID: evidence.InstanceID, schemaVersion: evidence.SchemaVersion,
		status: evidence.Status, reason: evidence.Reason, windowStart: evidence.WindowStart, windowEnd: evidence.WindowEnd,
		collectedAt: evidence.CollectedAt, originalCount: evidence.OriginalCount, truncated: evidence.Truncated,
		summary: map[string]any{
			"resolution_count": len(evidence.Resolutions), "source_evidence_id": evidence.SourceEvidenceID,
			"original_count": evidence.OriginalCount, "retained_count": evidence.RetainedCount,
			"truncated": evidence.Truncated, "limitations": evidence.Limitations,
			"collection_errors": evidence.CollectionErrors, "inventory_observed_at": evidence.InventoryObservedAt,
		},
		payload: evidence,
	})
}

// SaveK8sWorkloadEvents 持久化 K8s 工作负载事件/rollout 快照（ai.k8s_workload_events.v1）。
// 与其它维度快照同一独立快照语义：fail-closed，未落库不进模型；payload 不含完整客户端 IP。
func (s *SnapshotStore) SaveK8sWorkloadEvents(ctx context.Context, query aiapp.PostgresEvidenceQuery, evidence *aiapp.K8sWorkloadEventsResult) error {
	if evidence == nil {
		return errors.New("k8s workload events evidence snapshot is nil")
	}
	eventCount, revisionCount, warningCount := 0, 0, 0
	for _, section := range evidence.Workloads {
		eventCount += len(section.Events)
		revisionCount += len(section.Revisions)
		for _, event := range section.Events {
			if event.Type == "Warning" {
				warningCount++
			}
		}
	}
	return s.savePostgresDimensionSnapshot(ctx, query, postgresDimensionSnapshot{
		evidenceID: evidence.EvidenceID, evidenceType: "k8s_workload_events", collector: aiapp.K8sWorkloadEventsSchemaV1,
		queryType: "k8s_workload_events", provider: evidence.Provider, traceID: evidence.TraceID,
		resourceID: evidence.ResourceID, cloudResourceID: evidence.InstanceID, schemaVersion: evidence.SchemaVersion,
		status: evidence.Status, reason: evidence.Reason, windowStart: evidence.WindowStart, windowEnd: evidence.WindowEnd,
		collectedAt: evidence.CollectedAt, originalCount: eventCount, truncated: evidence.Truncated,
		summary: map[string]any{
			"workload_count": len(evidence.Workloads), "event_count": eventCount, "warning_count": warningCount,
			"revision_count": revisionCount, "source_evidence_id": evidence.SourceEvidenceID,
			"truncated": evidence.Truncated, "limitations": evidence.Limitations,
			"collection_errors": evidence.CollectionErrors,
		},
		payload: evidence,
	})
}

func (s *SnapshotStore) SavePostgresWaitEvents(ctx context.Context, query aiapp.PostgresEvidenceQuery, evidence *aiapp.PostgresWaitEventEvidenceResult) error {
	if evidence == nil {
		return errors.New("postgres wait events evidence snapshot is nil")
	}
	return s.savePostgresDimensionSnapshot(ctx, query, postgresDimensionSnapshot{
		evidenceID: evidence.EvidenceID, evidenceType: "postgres_wait_events", collector: aiapp.PostgresWaitEventEvidenceSchemaV1,
		queryType: "postgres_wait_events", provider: evidence.Provider, traceID: evidence.TraceID,
		resourceID: evidence.ResourceID, cloudResourceID: evidence.InstanceID, schemaVersion: evidence.SchemaVersion,
		status: evidence.Status, reason: evidence.Reason, windowStart: evidence.WindowStart, windowEnd: evidence.WindowEnd,
		collectedAt: evidence.CollectedAt, originalCount: evidence.OriginalCount, truncated: evidence.Truncated,
		summary: map[string]any{
			"wait_event_count": len(evidence.WaitEvents), "total_count": evidence.TotalCount,
			"source_evidence_id": evidence.SourceEvidenceID, "original_count": evidence.OriginalCount,
			"retained_count": evidence.RetainedCount, "truncated": evidence.Truncated,
		},
		payload: evidence,
	})
}

func (s *SnapshotStore) savePostgresDimensionSnapshot(ctx context.Context, query aiapp.PostgresEvidenceQuery, snapshot postgresDimensionSnapshot) error {
	if s == nil || s.repo == nil {
		return errors.New("evidence snapshot repository is not configured")
	}
	if snapshot.traceID == "" {
		snapshot.traceID = httpx.TraceIDFromCtx(ctx)
	}
	payload, err := obsapp.CanonicalJSON(snapshot.payload)
	if err != nil {
		return err
	}
	params := postgresSnapshotQueryParams(query)
	queryHash, err := obsapp.HashQuery(params)
	if err != nil {
		return err
	}
	collectedAt := time.Unix(snapshot.collectedAt, 0).UTC()
	originalCount := snapshot.originalCount
	ref := &obsdomain.EvidenceRef{
		EvidenceID: snapshot.evidenceID, TraceID: snapshot.traceID, AccountID: query.AccountID,
		EvidenceType: snapshot.evidenceType, Provider: snapshot.provider, Collector: snapshot.collector,
		QueryType: snapshot.queryType, QueryHash: queryHash, QueryParams: params,
		ResourceID: snapshot.resourceID, CloudResourceID: snapshot.cloudResourceID,
		WindowStart: evidenceTime(snapshot.windowStart), WindowEnd: evidenceTime(snapshot.windowEnd),
		CollectedAt: &collectedAt, Status: snapshot.status, Reason: truncateEvidenceReason(snapshot.reason),
		Summary: snapshot.summary,
		Payload: payload, PayloadHash: obsapp.HashPayload(payload), SchemaVersion: snapshot.schemaVersion,
		Truncated: snapshot.truncated, OriginalCount: &originalCount,
	}
	return s.repo.SaveSnapshot(ctx, ref)
}

// SaveRDSParameters 持久化 RDS 实例参数证据快照（ai.rds_parameters.v1，P1-6）。
// 与其它维度快照同一独立快照语义：fail-closed，未落库不进模型。
func (s *SnapshotStore) SaveRDSParameters(ctx context.Context, query aiapp.PostgresEvidenceQuery, evidence *aiapp.RDSParametersEvidenceResult) error {
	if evidence == nil {
		return errors.New("rds parameters evidence snapshot is nil")
	}
	return s.savePostgresDimensionSnapshot(ctx, query, postgresDimensionSnapshot{
		evidenceID: evidence.EvidenceID, evidenceType: "rds_parameters", collector: aiapp.RDSParametersEvidenceSchemaV1,
		queryType: "rds_parameters", provider: evidence.Provider, traceID: evidence.TraceID,
		resourceID: evidence.ResourceID, cloudResourceID: evidence.InstanceID, schemaVersion: evidence.SchemaVersion,
		status: evidence.Status, reason: evidence.Reason, windowStart: evidence.WindowStart, windowEnd: evidence.WindowEnd,
		collectedAt: evidence.CollectedAt, originalCount: evidence.OriginalCount, truncated: evidence.Truncated,
		summary: map[string]any{
			"parameter_count": len(evidence.Parameters), "requested_names": evidence.RequestedNames,
			"missing_names": evidence.MissingNames, "original_count": evidence.OriginalCount,
			"retained_count": evidence.RetainedCount, "truncated": evidence.Truncated,
			"limitations": evidence.Limitations, "collection_errors": evidence.CollectionErrors,
		},
		payload: evidence,
	})
}

// SavePostgresHeldLocks 持久化只读直连证据快照（ai.postgres_held_locks.v1，P2-2）。
// 与其它维度快照同一独立快照语义：fail-closed，未落库不进模型；
// payload 只含 u:/d: 前缀哈希与对象名白名单形态——账号名/SQL 文本不进证据。
func (s *SnapshotStore) SavePostgresHeldLocks(ctx context.Context, query aiapp.PostgresEvidenceQuery, evidence *aiapp.PostgresHeldLocksEvidenceResult) error {
	if evidence == nil {
		return errors.New("postgres held locks evidence snapshot is nil")
	}
	return s.savePostgresDimensionSnapshot(ctx, query, postgresDimensionSnapshot{
		evidenceID: evidence.EvidenceID, evidenceType: "postgres_held_locks", collector: aiapp.PostgresHeldLocksSchemaV1,
		queryType: "postgres_held_locks", provider: evidence.Provider, traceID: evidence.TraceID,
		resourceID: evidence.ResourceID, cloudResourceID: evidence.InstanceID, schemaVersion: evidence.SchemaVersion,
		status: evidence.Status, reason: evidence.Reason, windowStart: evidence.WindowStart, windowEnd: evidence.WindowEnd,
		collectedAt: evidence.CollectedAt, originalCount: evidence.OriginalCount, truncated: evidence.Truncated,
		summary: map[string]any{
			"held_lock_count": len(evidence.HeldLocks), "xact_xid_count": len(evidence.XactXIDs),
			"statements_user_count": len(evidence.StatementsByUser), "templates_executed": evidence.TemplatesExecuted,
			"original_count": evidence.OriginalCount, "retained_count": evidence.RetainedCount,
			"truncated": evidence.Truncated, "limitations": evidence.Limitations,
			"collection_errors": evidence.CollectionErrors,
		},
		payload: evidence,
	})
}

// SaveApplicationMetrics 持久化应用指标证据快照（ai.application_metrics.v1，P1-6）。
// 与其它维度快照同一独立快照语义：fail-closed，未落库不进模型。
func (s *SnapshotStore) SaveApplicationMetrics(ctx context.Context, query aiapp.PostgresEvidenceQuery, evidence *aiapp.ApplicationMetricsEvidenceResult) error {
	if evidence == nil {
		return errors.New("application metrics evidence snapshot is nil")
	}
	return s.savePostgresDimensionSnapshot(ctx, query, postgresDimensionSnapshot{
		evidenceID: evidence.EvidenceID, evidenceType: "application_metrics", collector: aiapp.ApplicationMetricsEvidenceSchemaV1,
		queryType: "application_metrics", provider: evidence.Provider, traceID: evidence.TraceID,
		resourceID: evidence.ResourceID, cloudResourceID: evidence.InstanceID, schemaVersion: evidence.SchemaVersion,
		status: evidence.Status, reason: evidence.Reason, windowStart: evidence.WindowStart, windowEnd: evidence.WindowEnd,
		collectedAt: evidence.CollectedAt, originalCount: evidence.OriginalCount, truncated: evidence.Truncated,
		summary: map[string]any{
			"metric": evidence.Metric, "series_count": len(evidence.Series),
			"workload_namespace": evidence.WorkloadNamespace, "workload_name": evidence.WorkloadName,
			"original_count": evidence.OriginalCount, "retained_count": evidence.RetainedCount,
			"truncated": evidence.Truncated, "limitations": evidence.Limitations,
			"collection_errors": evidence.CollectionErrors,
		},
		payload: evidence,
	})
}
