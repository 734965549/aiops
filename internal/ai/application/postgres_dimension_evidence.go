package application

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/734965549/aiops/pkg/logger"
	httpx "github.com/734965549/aiops/pkg/transport/http"
	"github.com/google/uuid"
)

const (
	postgresTopSQLCollectionSource     = "rds_history_top_sql_api"
	postgresWaitEventsCollectionSource = "rds_history_wait_events_api"
)

func buildPostgresTopSQLEvidence(activity *PostgresEvidenceResult) *PostgresTopSQLEvidenceResult {
	if activity == nil || hasEvidenceMissing(activity.MissingEvidence, "postgres_top_sql") {
		return nil
	}
	limit := len(activity.TopSQL)
	if limit == 0 {
		limit = 1
	}
	rows := aggregatePostgresTopSQL(activity.TopSQL, limit)
	return &PostgresTopSQLEvidenceResult{
		Status: EvidenceStatusOK, SchemaVersion: PostgresTopSQLEvidenceSchemaV1,
		Provider: activity.Provider, TraceID: activity.TraceID, ProjectID: activity.ProjectID,
		ResourceID: activity.ResourceID, InstanceID: activity.InstanceID,
		WindowStart: activity.WindowStart, WindowEnd: activity.WindowEnd, CollectedAt: activity.CollectedAt,
		CollectionSource: postgresTopSQLCollectionSource,
		TotalCount:       activity.TopSQLTotalCount, OriginalCount: len(activity.TopSQL),
		RetainedCount: len(rows), Truncated: postgresDimensionPullTruncated(activity.TopSQLTotalCount, len(activity.TopSQL), activity.PullLimit) || postgresDimensionCollectionFailed(activity.CollectionErrors, "top_sql:"),
		SampleTimeTimezone: activity.SampleTimeTimezone, Limitations: append([]string(nil), activity.Limitations...), TopSQL: rows,
	}
}

func postgresDimensionPullTruncated(total int32, fetched, pullLimit int) bool {
	if total > int32(fetched) {
		return true
	}
	return total < 0 && pullLimit > 0 && fetched >= pullLimit
}

func postgresDimensionCollectionFailed(errors []string, prefix string) bool {
	for _, item := range errors {
		if strings.HasPrefix(item, prefix) {
			return true
		}
	}
	return false
}

func buildPostgresWaitEventEvidence(activity *PostgresEvidenceResult) *PostgresWaitEventEvidenceResult {
	if activity == nil || hasEvidenceMissing(activity.MissingEvidence, "postgres_wait_events") {
		return nil
	}
	rows := append([]PostgresWaitEvent(nil), activity.WaitEvents...)
	return &PostgresWaitEventEvidenceResult{
		Status: EvidenceStatusOK, SchemaVersion: PostgresWaitEventEvidenceSchemaV1,
		Provider: activity.Provider, TraceID: activity.TraceID, ProjectID: activity.ProjectID,
		ResourceID: activity.ResourceID, InstanceID: activity.InstanceID,
		WindowStart: activity.WindowStart, WindowEnd: activity.WindowEnd, CollectedAt: activity.CollectedAt,
		CollectionSource: postgresWaitEventsCollectionSource,
		TotalCount:       activity.WaitEventTotalCount, OriginalCount: len(activity.WaitEvents),
		RetainedCount: len(rows), Truncated: postgresDimensionPullTruncated(activity.WaitEventTotalCount, len(activity.WaitEvents), activity.PullLimit) || postgresDimensionCollectionFailed(activity.CollectionErrors, "wait_events:"),
		SampleTimeTimezone: activity.SampleTimeTimezone, Limitations: append([]string(nil), activity.Limitations...), WaitEvents: rows,
	}
}

func finalizePostgresTopSQLEvidence(ctx context.Context, store PostgresEvidenceStore, query PostgresEvidenceQuery, evidence *PostgresTopSQLEvidenceResult, sourceEvidenceID string, maxBytes int) *PostgresTopSQLEvidenceResult {
	if evidence == nil {
		return nil
	}
	preparePostgresDimensionMetadata(ctx, &evidence.TraceID, &evidence.ResourceID, &evidence.InstanceID, &evidence.WindowStart, &evidence.WindowEnd, &evidence.CollectedAt, query)
	if evidence.SourceEvidenceID == "" {
		evidence.SourceEvidenceID = sourceEvidenceID
	}
	if evidence.Status == "" {
		evidence.Status = EvidenceStatusOK
	}
	if evidence.Status != EvidenceStatusOK {
		evidence.TopSQL = nil
		evidence.RetainedCount = 0
		evidence.EvidenceID = ""
		return evidence
	}
	if evidence.EvidenceID == "" {
		evidence.EvidenceID = "ev-" + uuid.NewString()
	}
	capped, err := capPostgresTopSQLEvidenceBytes(evidence, maxBytes)
	if err != nil {
		return failPostgresTopSQLEvidence(evidence, "postgres_top_sql_snapshot_encode_failed")
	}
	evidence = capped
	if store == nil {
		return failPostgresTopSQLEvidence(evidence, "postgres_top_sql_snapshot_store_disabled")
	}
	if err := store.SavePostgresTopSQL(ctx, query, evidence); err != nil {
		logger.From(ctx).Warn("postgres top sql evidence snapshot persist failed",
			logger.String("evidence_id", evidence.EvidenceID), logger.Error(err))
		return failPostgresTopSQLEvidence(evidence, "postgres_top_sql_snapshot_persist_failed")
	}
	return evidence
}

func finalizePostgresWaitEventEvidence(ctx context.Context, store PostgresEvidenceStore, query PostgresEvidenceQuery, evidence *PostgresWaitEventEvidenceResult, sourceEvidenceID string, maxBytes int) *PostgresWaitEventEvidenceResult {
	if evidence == nil {
		return nil
	}
	preparePostgresDimensionMetadata(ctx, &evidence.TraceID, &evidence.ResourceID, &evidence.InstanceID, &evidence.WindowStart, &evidence.WindowEnd, &evidence.CollectedAt, query)
	if evidence.SourceEvidenceID == "" {
		evidence.SourceEvidenceID = sourceEvidenceID
	}
	if evidence.Status == "" {
		evidence.Status = EvidenceStatusOK
	}
	if evidence.Status != EvidenceStatusOK {
		evidence.WaitEvents = nil
		evidence.RetainedCount = 0
		evidence.EvidenceID = ""
		return evidence
	}
	if evidence.EvidenceID == "" {
		evidence.EvidenceID = "ev-" + uuid.NewString()
	}
	capped, err := capPostgresWaitEventEvidenceBytes(evidence, maxBytes)
	if err != nil {
		return failPostgresWaitEventEvidence(evidence, "postgres_wait_events_snapshot_encode_failed")
	}
	evidence = capped
	if store == nil {
		return failPostgresWaitEventEvidence(evidence, "postgres_wait_events_snapshot_store_disabled")
	}
	if err := store.SavePostgresWaitEvents(ctx, query, evidence); err != nil {
		logger.From(ctx).Warn("postgres wait events evidence snapshot persist failed",
			logger.String("evidence_id", evidence.EvidenceID), logger.Error(err))
		return failPostgresWaitEventEvidence(evidence, "postgres_wait_events_snapshot_persist_failed")
	}
	return evidence
}

func preparePostgresDimensionMetadata(ctx context.Context, traceID, resourceID, instanceID *string, windowStart, windowEnd, collectedAt *int64, query PostgresEvidenceQuery) {
	if *traceID == "" {
		*traceID = httpx.TraceIDFromCtx(ctx)
	}
	if *resourceID == "" {
		*resourceID = query.ResourceID
	}
	if *instanceID == "" {
		*instanceID = query.InstanceID
	}
	if *windowStart == 0 {
		*windowStart = query.From
	}
	if *windowEnd == 0 {
		*windowEnd = query.To
	}
	if *collectedAt == 0 {
		*collectedAt = time.Now().Unix()
	}
}

func capPostgresTopSQLEvidenceBytes(evidence *PostgresTopSQLEvidenceResult, maxBytes int) (*PostgresTopSQLEvidenceResult, error) {
	if evidence == nil {
		return nil, nil
	}
	if maxBytes <= 0 {
		maxBytes = maxEvidencePayloadBytes
	}
	raw, err := json.Marshal(evidence)
	if err != nil {
		return nil, err
	}
	if len(raw) <= maxBytes {
		return evidence, nil
	}
	trimmed := clonePostgresTopSQLEvidence(evidence)
	trimmed.Truncated = true
	trimmed.Reason = "truncated"
	for {
		raw, err = json.Marshal(trimmed)
		if err != nil {
			return nil, err
		}
		if len(raw) <= maxBytes {
			trimmed.RetainedCount = len(trimmed.TopSQL)
			return trimmed, nil
		}
		if len(trimmed.TopSQL) == 0 {
			return nil, errors.New("postgres top sql evidence metadata exceeds payload limit")
		}
		trimmed.TopSQL = trimmed.TopSQL[:len(trimmed.TopSQL)-1]
	}
}

func capPostgresWaitEventEvidenceBytes(evidence *PostgresWaitEventEvidenceResult, maxBytes int) (*PostgresWaitEventEvidenceResult, error) {
	if evidence == nil {
		return nil, nil
	}
	if maxBytes <= 0 {
		maxBytes = maxEvidencePayloadBytes
	}
	raw, err := json.Marshal(evidence)
	if err != nil {
		return nil, err
	}
	if len(raw) <= maxBytes {
		return evidence, nil
	}
	trimmed := clonePostgresWaitEventEvidence(evidence)
	trimmed.Truncated = true
	trimmed.Reason = "truncated"
	for {
		raw, err = json.Marshal(trimmed)
		if err != nil {
			return nil, err
		}
		if len(raw) <= maxBytes {
			trimmed.RetainedCount = len(trimmed.WaitEvents)
			return trimmed, nil
		}
		if len(trimmed.WaitEvents) == 0 {
			return nil, errors.New("postgres wait events evidence metadata exceeds payload limit")
		}
		trimmed.WaitEvents = trimmed.WaitEvents[:len(trimmed.WaitEvents)-1]
	}
}

func clonePostgresTopSQLEvidence(evidence *PostgresTopSQLEvidenceResult) *PostgresTopSQLEvidenceResult {
	if evidence == nil {
		return nil
	}
	out := *evidence
	out.TopSQL = append([]PostgresTopSQL(nil), evidence.TopSQL...)
	out.Limitations = append([]string(nil), evidence.Limitations...)
	return &out
}

func clonePostgresWaitEventEvidence(evidence *PostgresWaitEventEvidenceResult) *PostgresWaitEventEvidenceResult {
	if evidence == nil {
		return nil
	}
	out := *evidence
	out.WaitEvents = append([]PostgresWaitEvent(nil), evidence.WaitEvents...)
	out.Limitations = append([]string(nil), evidence.Limitations...)
	return &out
}

func failPostgresTopSQLEvidence(evidence *PostgresTopSQLEvidenceResult, reason string) *PostgresTopSQLEvidenceResult {
	evidence.Status = EvidenceStatusError
	evidence.Reason = reason
	evidence.TopSQL = nil
	evidence.RetainedCount = 0
	evidence.EvidenceID = ""
	return evidence
}

func failPostgresWaitEventEvidence(evidence *PostgresWaitEventEvidenceResult, reason string) *PostgresWaitEventEvidenceResult {
	evidence.Status = EvidenceStatusError
	evidence.Reason = reason
	evidence.WaitEvents = nil
	evidence.RetainedCount = 0
	evidence.EvidenceID = ""
	return evidence
}

func hasEvidenceMissing(items []string, wanted string) bool {
	for _, item := range items {
		if strings.TrimSpace(item) == wanted {
			return true
		}
	}
	return false
}
