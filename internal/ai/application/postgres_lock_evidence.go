package application

import (
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"strings"

	aievidence "github.com/734965549/aiops/internal/ai/evidence"
	"github.com/google/uuid"
)

const (
	postgresLockCollectionSource          = "rds_history_sessions.blocked_process_id"
	postgresLockModeObjectLimitation      = "lock_mode_object_not_returned_by_rds_history_api"
	postgresLockSourceTruncatedLimitation = "source_activity_truncated"
	postgresLockPartialChainLimitation    = "partial_blocking_chain"
)

// derivePostgresLockEvidence 把 RDS 历史会话中的 blocked_process_id 数组
// 规范化为独立 postgres_lock 证据。派生只使用已脱敏会话字段，不引入 SQL 原文、
// 用户名或完整客户端地址；RDS API 不返回 pg_locks 锁模式/对象时按 limitation 明示。
func derivePostgresLockEvidence(activity *PostgresEvidenceResult) *PostgresLockEvidenceResult {
	if activity == nil || activity.Status != EvidenceStatusOK {
		return nil
	}
	lock := &PostgresLockEvidenceResult{
		Status:           EvidenceStatusOK,
		EvidenceID:       "ev-" + uuid.NewString(),
		SchemaVersion:    PostgresLockEvidenceSchemaV1,
		Provider:         activity.Provider,
		TraceID:          activity.TraceID,
		ProjectID:        activity.ProjectID,
		ResourceID:       activity.ResourceID,
		InstanceID:       activity.InstanceID,
		WindowStart:      activity.WindowStart,
		WindowEnd:        activity.WindowEnd,
		CollectedAt:      activity.CollectedAt,
		SourceEvidenceID: activity.EvidenceID,
		CollectionSource: postgresLockCollectionSource,
		Limitations:      []string{postgresLockModeObjectLimitation},
	}
	for _, limitation := range activity.Limitations {
		lock.Limitations = appendUniqueString(lock.Limitations, limitation)
	}
	if activity.Truncated {
		// 源 activity 快照因平台限额裁剪不代表 lock payload 本身被裁剪；
		// 该事实只作为派生 limitation 留证，truncated/reason 仍描述 lock 自身的 payload 裁剪。
		lock.Limitations = appendUniqueString(lock.Limitations, postgresLockSourceTruncatedLimitation)
	}

	sessionsByPID := make(map[int32]PostgresSession, len(activity.Sessions))
	for _, session := range activity.Sessions {
		if _, exists := sessionsByPID[session.SessionID]; !exists {
			sessionsByPID[session.SessionID] = session
		}
	}
	edges := make([]PostgresLockEdge, 0)
	seenEdges := map[string]struct{}{}
	invalidReported := false
	lockWaitWithoutBlocker := false
	for _, session := range activity.Sessions {
		raw := strings.TrimSpace(session.BlockedProcessID)
		blockingPIDs, valid := parsePostgresBlockingPIDs(raw)
		if raw != "" && !valid && !invalidReported {
			lock.CollectionErrors = append(lock.CollectionErrors, "lock_edges:invalid_blocked_process_id")
			invalidReported = true
		}
		if postgresSessionHasLockWait(session) && len(blockingPIDs) == 0 {
			lockWaitWithoutBlocker = true
		}
		for _, blockingPID := range blockingPIDs {
			edge := buildPostgresLockEdge(session, sessionsByPID, blockingPID)
			key := strconv.Itoa(int(edge.Blocked.PID)) + ":" + strconv.Itoa(int(edge.Blocking.PID)) + ":" + edge.SampleTime
			if _, exists := seenEdges[key]; exists {
				continue
			}
			seenEdges[key] = struct{}{}
			edges = append(edges, edge)
		}
	}
	sort.SliceStable(edges, func(i, j int) bool {
		if edges[i].SampleTime != edges[j].SampleTime {
			leftTS, leftOK := aievidence.ParsePostgresSampleTimeUnix(edges[i].SampleTime)
			rightTS, rightOK := aievidence.ParsePostgresSampleTimeUnix(edges[j].SampleTime)
			if leftOK && rightOK && leftTS != rightTS {
				return leftTS > rightTS
			}
			if leftOK != rightOK {
				return leftOK
			}
			return edges[i].SampleTime > edges[j].SampleTime
		}
		if edges[i].Blocked.PID != edges[j].Blocked.PID {
			return edges[i].Blocked.PID < edges[j].Blocked.PID
		}
		return edges[i].Blocking.PID < edges[j].Blocking.PID
	})
	lock.Edges = edges
	if lockWaitWithoutBlocker {
		if len(edges) == 0 {
			lock.MissingEvidence = appendMissingEvidence(lock.MissingEvidence, "postgres_lock")
		} else {
			lock.Limitations = appendUniqueString(lock.Limitations, postgresLockPartialChainLimitation)
		}
	}
	lock.OriginalCount = len(edges)
	lock.RetainedCount = len(edges)
	return lock
}

func buildPostgresLockEdge(blocked PostgresSession, sessionsByPID map[int32]PostgresSession, blockingPID int32) PostgresLockEdge {
	blocking, captured := sessionsByPID[blockingPID]
	blockingParty := postgresLockParty(blocking, captured)
	blockingParty.PID = blockingPID
	return PostgresLockEdge{
		SampleTime:   blocked.SampleTime,
		DatabaseName: blocked.DatabaseName,
		Blocked:      postgresLockParty(blocked, true),
		Blocking:     blockingParty,
	}
}

func postgresLockParty(session PostgresSession, captured bool) PostgresLockParty {
	party := PostgresLockParty{PID: session.SessionID, Captured: captured}
	if !captured {
		return party
	}
	party.SessionStatus = session.SessionStatus
	party.WaitEventType = session.WaitEventType
	party.WaitEventName = session.WaitEventName
	party.AppName = session.AppName
	party.QueryID = session.QueryID
	return party
}

// parsePostgresBlockingPIDs 保持 application 内既有调用点兼容；
// 权威实现已下沉到 internal/ai/evidence，场景包与锁证据派生共用同一语义。
func parsePostgresBlockingPIDs(raw string) (pids []int32, valid bool) {
	return aievidence.ParsePostgresBlockingPIDs(raw)
}

func clonePostgresLockEvidence(evidence *PostgresLockEvidenceResult) *PostgresLockEvidenceResult {
	if evidence == nil {
		return nil
	}
	out := *evidence
	out.Limitations = append([]string(nil), evidence.Limitations...)
	out.MissingEvidence = append([]string(nil), evidence.MissingEvidence...)
	out.CollectionErrors = append([]string(nil), evidence.CollectionErrors...)
	out.Edges = append([]PostgresLockEdge(nil), evidence.Edges...)
	return &out
}

func capPostgresLockEvidenceBytes(evidence *PostgresLockEvidenceResult, maxBytes int) (*PostgresLockEvidenceResult, error) {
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
	trimmed := clonePostgresLockEvidence(evidence)
	trimmed.Truncated = true
	trimmed.Reason = "truncated"
	for {
		raw, err = json.Marshal(trimmed)
		if err != nil {
			return nil, err
		}
		if len(raw) <= maxBytes {
			return trimmed, nil
		}
		if len(trimmed.Edges) == 0 {
			return nil, errors.New("postgres lock evidence metadata exceeds payload limit")
		}
		trimmed.Edges = trimmed.Edges[:len(trimmed.Edges)-1]
		trimmed.RetainedCount = len(trimmed.Edges)
	}
}

type postgresEvidenceAnchor struct {
	ID         string
	Status     string
	ResourceID string
}

// postgresEvidenceAnchors 返回本次活动/锁/Top SQL/等待事件/数据库与应用日志证据的全部审计、校验和关联锚点。
func postgresEvidenceAnchors(evidence *PostgresEvidenceResult) []postgresEvidenceAnchor {
	if evidence == nil {
		return nil
	}
	out := make([]postgresEvidenceAnchor, 0, 2)
	if id := strings.TrimSpace(evidence.EvidenceID); id != "" {
		out = append(out, postgresEvidenceAnchor{ID: id, Status: evidence.Status, ResourceID: evidence.ResourceID})
	}
	if evidence.LockEvidence != nil {
		if id := strings.TrimSpace(evidence.LockEvidence.EvidenceID); id != "" {
			resourceID := evidence.LockEvidence.ResourceID
			if resourceID == "" {
				resourceID = evidence.ResourceID
			}
			out = append(out, postgresEvidenceAnchor{ID: id, Status: evidence.LockEvidence.Status, ResourceID: resourceID})
		}
	}
	if evidence.TopSQLEvidence != nil {
		if id := strings.TrimSpace(evidence.TopSQLEvidence.EvidenceID); id != "" {
			resourceID := evidence.TopSQLEvidence.ResourceID
			if resourceID == "" {
				resourceID = evidence.ResourceID
			}
			out = append(out, postgresEvidenceAnchor{ID: id, Status: evidence.TopSQLEvidence.Status, ResourceID: resourceID})
		}
	}
	if evidence.WaitEventEvidence != nil {
		if id := strings.TrimSpace(evidence.WaitEventEvidence.EvidenceID); id != "" {
			resourceID := evidence.WaitEventEvidence.ResourceID
			if resourceID == "" {
				resourceID = evidence.ResourceID
			}
			out = append(out, postgresEvidenceAnchor{ID: id, Status: evidence.WaitEventEvidence.Status, ResourceID: resourceID})
		}
	}
	if evidence.DBLogEvidence != nil {
		if id := strings.TrimSpace(evidence.DBLogEvidence.EvidenceID); id != "" {
			resourceID := evidence.DBLogEvidence.ResourceID
			if resourceID == "" {
				resourceID = evidence.ResourceID
			}
			out = append(out, postgresEvidenceAnchor{ID: id, Status: evidence.DBLogEvidence.Status, ResourceID: resourceID})
		}
	}
	if evidence.WorkloadResolutionEvidence != nil {
		if id := strings.TrimSpace(evidence.WorkloadResolutionEvidence.EvidenceID); id != "" {
			resourceID := evidence.WorkloadResolutionEvidence.ResourceID
			if resourceID == "" {
				resourceID = evidence.ResourceID
			}
			out = append(out, postgresEvidenceAnchor{ID: id, Status: evidence.WorkloadResolutionEvidence.Status, ResourceID: resourceID})
		}
	}
	if evidence.ApplicationLogEvidence != nil {
		if id := strings.TrimSpace(evidence.ApplicationLogEvidence.EvidenceID); id != "" {
			resourceID := evidence.ApplicationLogEvidence.ResourceID
			if resourceID == "" {
				resourceID = evidence.ResourceID
			}
			out = append(out, postgresEvidenceAnchor{ID: id, Status: evidence.ApplicationLogEvidence.Status, ResourceID: resourceID})
		}
	}
	if evidence.TraceEvidence != nil {
		if id := strings.TrimSpace(evidence.TraceEvidence.EvidenceID); id != "" {
			resourceID := evidence.TraceEvidence.ResourceID
			if resourceID == "" {
				resourceID = evidence.ResourceID
			}
			out = append(out, postgresEvidenceAnchor{ID: id, Status: evidence.TraceEvidence.Status, ResourceID: resourceID})
		}
	}
	if evidence.K8sWorkloadEventsEvidence != nil {
		if id := strings.TrimSpace(evidence.K8sWorkloadEventsEvidence.EvidenceID); id != "" {
			resourceID := evidence.K8sWorkloadEventsEvidence.ResourceID
			if resourceID == "" {
				resourceID = evidence.ResourceID
			}
			out = append(out, postgresEvidenceAnchor{ID: id, Status: evidence.K8sWorkloadEventsEvidence.Status, ResourceID: resourceID})
		}
	}
	return out
}
