package observability

import (
	"context"
	"errors"
	"time"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	aievidence "github.com/734965549/aiops/internal/ai/evidence"
	obsapp "github.com/734965549/aiops/internal/observability/application"
	obsdomain "github.com/734965549/aiops/internal/observability/domain"
	"github.com/734965549/aiops/pkg/logger"
	httpx "github.com/734965549/aiops/pkg/transport/http"
)

// SnapshotStore 将 AI 定稿结果写回 Observability 证据账本。
type SnapshotStore struct {
	repo             obsdomain.EvidenceSnapshotRepository
	postgresObserver aiapp.PostgresEvidenceObserver
}

func NewSnapshotStore(repo obsdomain.EvidenceSnapshotRepository) *SnapshotStore {
	return &SnapshotStore{repo: repo}
}

// SetPostgresEvidenceObserver 注册候选发现等证据观测者；观测失败只记录告警，不改变证据保存语义。
func (s *SnapshotStore) SetPostgresEvidenceObserver(observer aiapp.PostgresEvidenceObserver) {
	if s != nil {
		s.postgresObserver = observer
	}
}

var _ aiapp.EvidenceSnapshotStore = (*SnapshotStore)(nil)
var _ aiapp.AlertSnapshotEvidenceStore = (*SnapshotStore)(nil)
var _ aiapp.PostgresEvidenceStore = (*SnapshotStore)(nil)
var _ aiapp.CMDBTopologyEvidenceStore = (*SnapshotStore)(nil)
var _ aiapp.ELBBackendHealthEvidenceStore = (*SnapshotStore)(nil)

func (s *SnapshotStore) Save(ctx context.Context, query aiapp.MetricEvidenceQuery, evidence *aiapp.MetricEvidenceResult) error {
	if s == nil || s.repo == nil {
		return errors.New("evidence snapshot repository is not configured")
	}
	if evidence == nil {
		return errors.New("evidence snapshot is nil")
	}
	payloadEvidence := *evidence
	if payloadEvidence.TraceID == "" {
		payloadEvidence.TraceID = httpx.TraceIDFromCtx(ctx)
	}
	payload, err := obsapp.CanonicalJSON(&payloadEvidence)
	if err != nil {
		return err
	}
	params := snapshotQueryParams(query)
	queryHash, err := obsapp.HashQuery(params)
	if err != nil {
		return err
	}
	collectedAt := time.Unix(evidence.CollectedAt, 0).UTC()
	originalCount := evidence.OriginalCount
	traceID := payloadEvidence.TraceID
	ref := &obsdomain.EvidenceRef{
		EvidenceID: evidence.EvidenceID, TraceID: traceID, AccountID: query.AccountID,
		EvidenceType: "metrics", Provider: evidence.Provider, Collector: obsapp.MetricEvidenceSchemaV1,
		QueryType: "metrics", QueryHash: queryHash, QueryParams: params,
		ResourceID: evidence.ResourceID, CloudResourceID: evidence.CloudResourceID,
		WindowStart: evidenceTime(evidence.WindowStart), WindowEnd: evidenceTime(evidence.WindowEnd),
		CollectedAt: &collectedAt, Status: evidence.Status, Reason: truncateEvidenceReason(evidence.Reason),
		Summary: map[string]any{
			"metric": query.Metric, "namespace": query.Namespace,
			"series_count": len(evidence.Metrics), "point_count": evidence.RetainedCount,
			"original_count": evidence.OriginalCount, "truncated": evidence.Truncated,
		},
		Payload: payload, PayloadHash: obsapp.HashPayload(payload),
		SchemaVersion: evidence.SchemaVersion, Truncated: evidence.Truncated, OriginalCount: &originalCount,
	}
	return s.repo.SaveSnapshot(ctx, ref)
}

// SaveAlertSnapshot 持久化告警快照证据（批次 W1f）。
// 与指标/PG 证据同账本：回放者经证据详情 API/抽屉看到的就是模型当时看到的快照。
func (s *SnapshotStore) SaveAlertSnapshot(ctx context.Context, evidence *aiapp.AlertSnapshotEvidenceResult) error {
	if s == nil || s.repo == nil {
		return errors.New("evidence snapshot repository is not configured")
	}
	if evidence == nil {
		return errors.New("alert snapshot evidence is nil")
	}
	payloadEvidence := *evidence
	if payloadEvidence.TraceID == "" {
		payloadEvidence.TraceID = httpx.TraceIDFromCtx(ctx)
	}
	payload, err := obsapp.CanonicalJSON(&payloadEvidence)
	if err != nil {
		return err
	}
	params := map[string]any{"alert_id": evidence.AlertID}
	queryHash, err := obsapp.HashQuery(params)
	if err != nil {
		return err
	}
	collectedAt := time.Unix(evidence.CollectedAt, 0).UTC()
	severity, _ := evidence.Alert["severity"].(string)
	name, _ := evidence.Alert["name"].(string)
	ref := &obsdomain.EvidenceRef{
		EvidenceID: evidence.EvidenceID, TraceID: payloadEvidence.TraceID,
		// 告警证据无账号归属（告警是平台内数据而非云账号采集）；
		// 数据范围校验由证据详情服务对无账号行回退 RBAC 的既有口径承担。
		EvidenceType: "alert_snapshot", Collector: aiapp.AlertSnapshotEvidenceSchemaV1,
		QueryType: "alert_snapshot", QueryHash: queryHash, QueryParams: params,
		ResourceID:  evidence.ResourceID,
		CollectedAt: &collectedAt, Status: evidence.Status,
		Summary: map[string]any{
			"alert_id": evidence.AlertID, "alert_name": name, "severity": severity,
			"application_id": evidence.ApplicationID, "truncated": evidence.Truncated,
		},
		Payload: payload, PayloadHash: obsapp.HashPayload(payload),
		SchemaVersion: evidence.SchemaVersion, Truncated: evidence.Truncated,
	}
	return s.repo.SaveSnapshot(ctx, ref)
}

// SaveELBBackendHealth 持久化 ELB 后端健康明细证据（ai.elb_backend_health.v1）。
func (s *SnapshotStore) SaveELBBackendHealth(ctx context.Context, query aiapp.ELBBackendHealthQuery, result *aievidence.ELBBackendHealthResult) error {
	if s == nil || s.repo == nil {
		return errors.New("evidence snapshot repository is not configured")
	}
	if result == nil {
		return errors.New("elb backend health evidence snapshot is nil")
	}
	payloadEvidence := *result
	if payloadEvidence.TraceID == "" {
		payloadEvidence.TraceID = httpx.TraceIDFromCtx(ctx)
	}
	payload, err := obsapp.CanonicalJSON(&payloadEvidence)
	if err != nil {
		return err
	}
	params := map[string]any{
		"alert_id": query.AlertID, "resource_id": query.ResourceID,
		"cloud_resource_id": query.CloudResourceID, "account_id": query.AccountID,
		"region": query.Region, "project_id": query.ProjectID, "pool_id": query.PoolID,
	}
	queryHash, err := obsapp.HashQuery(params)
	if err != nil {
		return err
	}
	collectedAt := time.Unix(result.CollectedAt, 0).UTC()
	originalCount := len(result.Backends)
	ref := &obsdomain.EvidenceRef{
		EvidenceID: result.EvidenceID, TraceID: payloadEvidence.TraceID, AccountID: query.AccountID,
		EvidenceType: aiapp.EvidenceTypeELBBackendHealth, Collector: aievidence.ELBBackendHealthSchemaV1,
		QueryType: aiapp.EvidenceTypeELBBackendHealth, QueryHash: queryHash, QueryParams: params,
		ResourceID: result.ResourceID, CloudResourceID: query.CloudResourceID,
		CollectedAt: &collectedAt, Status: result.Status, Reason: truncateEvidenceReason(result.Reason),
		Summary: map[string]any{
			"pool_id": result.PoolID, "pool_name": result.PoolName,
			"member_count": len(result.Backends), "healthy_count": result.HealthyCount,
			"unhealthy_count": result.UnhealthyCount, "no_monitor_count": result.NoMonitorCount,
			"unknown_count": result.UnknownCount, "truncated": result.Truncated,
			"limitations": result.Limitations,
		},
		Payload: payload, PayloadHash: obsapp.HashPayload(payload), SchemaVersion: result.SchemaVersion,
		Truncated: result.Truncated, OriginalCount: &originalCount,
	}
	return s.repo.SaveSnapshot(ctx, ref)
}

// SaveCMDBTopology 持久化 CMDB 拓扑证据快照（ai.cmdb_topology.v1）。
// 与告警快照同一账本：诊断时模型看到的锚点关系图可按 evidence_id 回放。
func (s *SnapshotStore) SaveCMDBTopology(ctx context.Context, query aiapp.CMDBTopologyQuery, evidence *aiapp.CMDBTopologyResult) error {
	if s == nil || s.repo == nil {
		return errors.New("evidence snapshot repository is not configured")
	}
	if evidence == nil {
		return errors.New("cmdb topology evidence snapshot is nil")
	}
	payloadEvidence := *evidence
	if payloadEvidence.TraceID == "" {
		payloadEvidence.TraceID = httpx.TraceIDFromCtx(ctx)
	}
	payload, err := obsapp.CanonicalJSON(&payloadEvidence)
	if err != nil {
		return err
	}
	params := map[string]any{
		"resource_id": query.ResourceID, "cloud_resource_id": query.CloudResourceID,
		"account_id": query.AccountID, "region": query.Region,
		"cloud_resource_type": query.CloudResourceType, "application_id": query.ApplicationID,
	}
	queryHash, err := obsapp.HashQuery(params)
	if err != nil {
		return err
	}
	collectedAt := time.Unix(evidence.CollectedAt, 0).UTC()
	originalCount := len(evidence.Nodes)
	ref := &obsdomain.EvidenceRef{
		EvidenceID: evidence.EvidenceID, TraceID: payloadEvidence.TraceID, AccountID: query.AccountID,
		EvidenceType: aiapp.EvidenceTypeCMDBTopology, Collector: aiapp.CMDBTopologyEvidenceSchemaV1,
		QueryType: aiapp.EvidenceTypeCMDBTopology, QueryHash: queryHash, QueryParams: params,
		ResourceID: evidence.AnchorResourceID, CloudResourceID: query.CloudResourceID,
		CollectedAt: &collectedAt, Status: evidence.Status, Reason: truncateEvidenceReason(evidence.Reason),
		Summary: map[string]any{
			"anchor_resource_id": evidence.AnchorResourceID, "anchor_application_id": evidence.AnchorApplicationID,
			"node_count": len(evidence.Nodes), "edge_count": len(evidence.Edges),
			"excluded_hypothesis_edges": evidence.ExcludedHypothesisEdges,
			"truncated":                 evidence.Truncated, "limitations": evidence.Limitations,
		},
		Payload: payload, PayloadHash: obsapp.HashPayload(payload), SchemaVersion: evidence.SchemaVersion,
		Truncated: evidence.Truncated, OriginalCount: &originalCount,
	}
	return s.repo.SaveSnapshot(ctx, ref)
}

func (s *SnapshotStore) SavePostgres(ctx context.Context, query aiapp.PostgresEvidenceQuery, evidence *aiapp.PostgresEvidenceResult) error {
	if s == nil || s.repo == nil {
		return errors.New("evidence snapshot repository is not configured")
	}
	if evidence == nil {
		return errors.New("postgres evidence snapshot is nil")
	}
	payloadEvidence := *evidence
	if payloadEvidence.TraceID == "" {
		payloadEvidence.TraceID = httpx.TraceIDFromCtx(ctx)
	}
	payload, err := obsapp.CanonicalJSON(&payloadEvidence)
	if err != nil {
		return err
	}
	params := postgresSnapshotQueryParams(query)
	queryHash, err := obsapp.HashQuery(params)
	if err != nil {
		return err
	}
	collectedAt := time.Unix(evidence.CollectedAt, 0).UTC()
	originalCount := evidence.OriginalCount
	collector := evidence.SchemaVersion
	if collector == "" {
		collector = aiapp.PostgresEvidenceSchemaV1
	}
	ref := &obsdomain.EvidenceRef{
		EvidenceID: evidence.EvidenceID, TraceID: payloadEvidence.TraceID, AccountID: query.AccountID,
		EvidenceType: "postgres_activity", Provider: evidence.Provider, Collector: collector,
		QueryType: "postgres_activity", QueryHash: queryHash, QueryParams: params,
		ResourceID: evidence.ResourceID, CloudResourceID: evidence.InstanceID,
		WindowStart: evidenceTime(evidence.WindowStart), WindowEnd: evidenceTime(evidence.WindowEnd),
		CollectedAt: &collectedAt, Status: evidence.Status, Reason: truncateEvidenceReason(evidence.Reason),
		Summary: map[string]any{
			"session_count": evidence.SessionCount(), "wait_event_count": len(evidence.WaitEventEntries()),
			"top_sql_count": len(evidence.TopSQLEntries()), "original_count": evidence.OriginalCount,
			"retained_count": evidence.RetainedCount, "truncated": evidence.Truncated,
			"source_session_sample_count": evidence.SourceSessionSampleCount,
			"session_round_count":         len(evidence.SessionRounds),
			"missing_evidence":            evidence.MissingEvidence, "collection_errors": evidence.CollectionErrors,
		},
		Payload: payload, PayloadHash: obsapp.HashPayload(payload), SchemaVersion: evidence.SchemaVersion,
		Truncated: evidence.Truncated, OriginalCount: &originalCount,
	}
	if err := s.repo.SaveSnapshot(ctx, ref); err != nil {
		return err
	}
	if s.postgresObserver != nil && evidence.Status == aiapp.EvidenceStatusOK {
		if err := s.postgresObserver.ObservePostgresEvidence(ctx, query, evidence); err != nil {
			logger.From(ctx).Warn("postgres dependency candidate observation failed",
				logger.String("evidence_id", evidence.EvidenceID), logger.Error(err))
		}
	}
	return nil
}

func (s *SnapshotStore) SavePostgresLock(ctx context.Context, query aiapp.PostgresEvidenceQuery, evidence *aiapp.PostgresLockEvidenceResult) error {
	if s == nil || s.repo == nil {
		return errors.New("evidence snapshot repository is not configured")
	}
	if evidence == nil {
		return errors.New("postgres lock evidence snapshot is nil")
	}
	payloadEvidence := *evidence
	if payloadEvidence.TraceID == "" {
		payloadEvidence.TraceID = httpx.TraceIDFromCtx(ctx)
	}
	payload, err := obsapp.CanonicalJSON(&payloadEvidence)
	if err != nil {
		return err
	}
	params := postgresSnapshotQueryParams(query)
	queryHash, err := obsapp.HashQuery(params)
	if err != nil {
		return err
	}
	collectedAt := time.Unix(evidence.CollectedAt, 0).UTC()
	originalCount := evidence.OriginalCount
	ref := &obsdomain.EvidenceRef{
		EvidenceID: evidence.EvidenceID, TraceID: payloadEvidence.TraceID, AccountID: query.AccountID,
		EvidenceType: "postgres_lock", Provider: evidence.Provider, Collector: aiapp.PostgresLockEvidenceSchemaV1,
		QueryType: "postgres_lock", QueryHash: queryHash, QueryParams: params,
		ResourceID: evidence.ResourceID, CloudResourceID: evidence.InstanceID,
		WindowStart: evidenceTime(evidence.WindowStart), WindowEnd: evidenceTime(evidence.WindowEnd),
		CollectedAt: &collectedAt, Status: evidence.Status, Reason: truncateEvidenceReason(evidence.Reason),
		Summary: map[string]any{
			"edge_count": len(evidence.Edges), "source_evidence_id": evidence.SourceEvidenceID,
			"original_count": evidence.OriginalCount, "retained_count": evidence.RetainedCount,
			"truncated": evidence.Truncated, "limitations": evidence.Limitations,
			"missing_evidence": evidence.MissingEvidence, "collection_errors": evidence.CollectionErrors,
		},
		Payload: payload, PayloadHash: obsapp.HashPayload(payload), SchemaVersion: evidence.SchemaVersion,
		Truncated: evidence.Truncated, OriginalCount: &originalCount,
	}
	return s.repo.SaveSnapshot(ctx, ref)
}

func (s *SnapshotStore) SavePostgresDBLog(ctx context.Context, query aiapp.PostgresEvidenceQuery, evidence *aiapp.PostgresDBLogEvidenceResult) error {
	if s == nil || s.repo == nil {
		return errors.New("evidence snapshot repository is not configured")
	}
	if evidence == nil {
		return errors.New("postgres db log evidence snapshot is nil")
	}
	payloadEvidence := *evidence
	if payloadEvidence.TraceID == "" {
		payloadEvidence.TraceID = httpx.TraceIDFromCtx(ctx)
	}
	payload, err := obsapp.CanonicalJSON(&payloadEvidence)
	if err != nil {
		return err
	}
	params := postgresSnapshotQueryParams(query)
	queryHash, err := obsapp.HashQuery(params)
	if err != nil {
		return err
	}
	collectedAt := time.Unix(evidence.CollectedAt, 0).UTC()
	originalCount := evidence.OriginalCount
	ref := &obsdomain.EvidenceRef{
		EvidenceID: evidence.EvidenceID, TraceID: payloadEvidence.TraceID, AccountID: query.AccountID,
		EvidenceType: "postgres_db_log", Provider: evidence.Provider, Collector: aiapp.PostgresDBLogEvidenceSchemaV1,
		QueryType: "postgres_db_log", QueryHash: queryHash, QueryParams: params,
		ResourceID: evidence.ResourceID, CloudResourceID: evidence.InstanceID,
		WindowStart: evidenceTime(evidence.WindowStart), WindowEnd: evidenceTime(evidence.WindowEnd),
		CollectedAt: &collectedAt, Status: evidence.Status, Reason: truncateEvidenceReason(evidence.Reason),
		Summary: map[string]any{
			"slow_log_count": len(evidence.SlowLogs), "error_log_count": len(evidence.ErrorLogs),
			"slow_log_total_count": evidence.SlowLogTotalCount, "error_log_total_count": evidence.ErrorLogTotalCount,
			"original_count": evidence.OriginalCount, "retained_count": evidence.RetainedCount,
			"truncated": evidence.Truncated, "limitations": evidence.Limitations,
			"missing_evidence": evidence.MissingEvidence, "collection_errors": evidence.CollectionErrors,
		},
		Payload: payload, PayloadHash: obsapp.HashPayload(payload), SchemaVersion: evidence.SchemaVersion,
		Truncated: evidence.Truncated, OriginalCount: &originalCount,
	}
	return s.repo.SaveSnapshot(ctx, ref)
}

// SaveApplicationLog 持久化应用日志证据快照（ai.application_log.v1）。
// 与 postgres_db_log 同一独立快照语义：fail-closed，未落库不进模型。
func (s *SnapshotStore) SaveApplicationLog(ctx context.Context, query aiapp.PostgresEvidenceQuery, evidence *aiapp.ApplicationLogEvidenceResult) error {
	if s == nil || s.repo == nil {
		return errors.New("evidence snapshot repository is not configured")
	}
	if evidence == nil {
		return errors.New("application log evidence snapshot is nil")
	}
	payloadEvidence := *evidence
	if payloadEvidence.TraceID == "" {
		payloadEvidence.TraceID = httpx.TraceIDFromCtx(ctx)
	}
	payload, err := obsapp.CanonicalJSON(&payloadEvidence)
	if err != nil {
		return err
	}
	params := applicationLogSnapshotQueryParams(query, evidence)
	queryHash, err := obsapp.HashQuery(params)
	if err != nil {
		return err
	}
	collectedAt := time.Unix(evidence.CollectedAt, 0).UTC()
	originalCount := evidence.OriginalCount
	accountID := evidence.AccountID
	if accountID == "" {
		accountID = query.AccountID
	}
	ref := &obsdomain.EvidenceRef{
		EvidenceID: evidence.EvidenceID, TraceID: payloadEvidence.TraceID, AccountID: accountID,
		EvidenceType: "application_log", Provider: evidence.Provider, Collector: aiapp.ApplicationLogEvidenceSchemaVersion,
		QueryType: "application_log", QueryHash: queryHash, QueryParams: params,
		ResourceID: evidence.ResourceID, CloudResourceID: query.InstanceID,
		WindowStart: evidenceTime(evidence.WindowStart), WindowEnd: evidenceTime(evidence.WindowEnd),
		CollectedAt: &collectedAt, Status: evidence.Status, Reason: truncateEvidenceReason(evidence.Reason),
		Summary: map[string]any{
			"entry_count": len(evidence.Entries), "total": evidence.Total,
			"original_count": evidence.OriginalCount, "retained_count": evidence.RetainedCount,
			"truncated": evidence.Truncated, "limitations": evidence.Limitations,
			"collection_errors": evidence.CollectionErrors,
		},
		Payload: payload, PayloadHash: obsapp.HashPayload(payload), SchemaVersion: evidence.SchemaVersion,
		Truncated: evidence.Truncated, OriginalCount: &originalCount,
	}
	return s.repo.SaveSnapshot(ctx, ref)
}

func applicationLogSnapshotQueryParams(query aiapp.PostgresEvidenceQuery, evidence *aiapp.ApplicationLogEvidenceResult) map[string]any {
	params := postgresSnapshotQueryParams(query)
	params["postgres_account_id"] = query.AccountID
	accountID := evidence.AccountID
	if accountID == "" {
		accountID = query.AccountID
	}
	params["account_id"] = accountID
	if evidence.Query != nil {
		params["service_candidates"] = append([]string(nil), evidence.Query.ServiceCandidates...)
		if evidence.Query.Limit > 0 {
			params["log_limit"] = evidence.Query.Limit
		}
	}
	return params
}

func postgresSnapshotQueryParams(query aiapp.PostgresEvidenceQuery) map[string]any {
	return map[string]any{
		"account_id": query.AccountID, "region": query.Region, "project_id": query.ProjectID,
		"instance_id": query.InstanceID, "from": query.From, "to": query.To, "limit": query.Limit,
	}
}

func snapshotQueryParams(query aiapp.MetricEvidenceQuery) map[string]any {
	params := map[string]any{
		"account_id": query.AccountID,
		"region":     query.Region,
		"project_id": query.ProjectID,
		"namespace":  query.Namespace,
		"metric":     query.Metric,
		"dimensions": query.Dimensions,
		"from":       query.From,
		"to":         query.To,
		"period":     query.Period,
		"aggregator": query.Aggregator,
	}
	if query.Threshold != nil {
		params["threshold"] = *query.Threshold
	}
	if query.Operator != "" {
		params["operator"] = query.Operator
	}
	return params
}

func evidenceTime(unix int64) *time.Time {
	if unix <= 0 {
		return nil
	}
	value := time.Unix(unix, 0).UTC()
	return &value
}

func truncateEvidenceReason(reason string) string {
	runes := []rune(reason)
	if len(runes) <= 512 {
		return reason
	}
	return string(runes[:512])
}
