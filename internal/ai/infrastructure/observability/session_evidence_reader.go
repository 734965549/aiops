package observability

import (
	"context"
	"encoding/json"
	"strings"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	aievidence "github.com/734965549/aiops/internal/ai/evidence"
	obsapp "github.com/734965549/aiops/internal/observability/application"
	obsdomain "github.com/734965549/aiops/internal/observability/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/734965549/aiops/pkg/logger"
)

type evidenceLinkLister interface {
	ListBySubject(ctx context.Context, subjectType, subjectID string) ([]*obsdomain.EvidenceLink, error)
}

type authorizedEvidenceLoader interface {
	LoadEvidenceForInternalReuse(ctx context.Context, actor obsapp.Actor, evidenceID string) (*obsapp.EvidenceDetail, error)
}

// SessionEvidenceReader 从 observability 证据账本读回 AI 会话证据。
// 只读 obs_evidence_link 已关联到该 ai_session 的证据；每条仍走账号级数据范围校验。
type SessionEvidenceReader struct {
	links  evidenceLinkLister
	loader authorizedEvidenceLoader
}

func NewSessionEvidenceReader(links evidenceLinkLister, loader authorizedEvidenceLoader) *SessionEvidenceReader {
	return &SessionEvidenceReader{links: links, loader: loader}
}

var _ aiapp.SessionEvidenceReader = (*SessionEvidenceReader)(nil)

func (r *SessionEvidenceReader) ListBySession(ctx context.Context, userID, sessionID string, limit int) (*aiapp.SessionEvidenceReuseResult, error) {
	out := &aiapp.SessionEvidenceReuseResult{}
	if r == nil || r.links == nil || r.loader == nil {
		return out, nil
	}
	if limit <= 0 {
		limit = 32
	}
	links, err := r.links.ListBySubject(ctx, "ai_session", strings.TrimSpace(sessionID))
	if err != nil {
		return nil, apperr.Wrap(err, apperr.CodeInternal, "list session evidence links failed")
	}
	seen := map[string]bool{}
	// 关联仓储按插入顺序返回；现场族证据 TTL 短且 v2 独立快照数量多，
	// 复用窗口必须优先保留最新关联，否则旧证据会把新维度快照挤出读取上限。
	for i := len(links) - 1; i >= 0; i-- {
		link := links[i]
		if link == nil || seen[link.EvidenceID] {
			continue
		}
		seen[link.EvidenceID] = true
		if len(out.Envelopes) >= limit {
			out.Skipped++
			continue
		}
		detail, err := r.loader.LoadEvidenceForInternalReuse(ctx, obsapp.Actor{UserID: userID}, link.EvidenceID)
		if err != nil {
			out.Skipped++
			logger.From(ctx).Warn("session evidence reuse skipped",
				logger.String("evidence_id", link.EvidenceID), logger.Error(err))
			continue
		}
		envs, ok := envelopesFromEvidenceDetail(detail)
		if !ok {
			out.Skipped++
			continue
		}
		out.Envelopes = append(out.Envelopes, envs...)
	}
	return out, nil
}

func envelopesFromEvidenceDetail(detail *obsapp.EvidenceDetail) ([]aiapp.EvidenceEnvelope, bool) {
	if detail == nil || detail.EvidenceID == "" || len(detail.Payload) == 0 {
		return nil, false
	}
	payload, ok := decodeEvidencePayload(detail)
	if !ok {
		return nil, false
	}
	ids := []string{detail.EvidenceID}
	purpose := ""
	// 指标 payload 内每条序列有独立 evidence_id，但快照账本只持久化主证据行。
	// 读回时展开这些逻辑 ID，使模型复用序列级引用仍能通过本轮证据校验。
	if metric, ok := payload.(*aiapp.MetricEvidenceResult); ok && metric != nil {
		purpose = strings.TrimSpace(metric.Purpose)
		if purpose == "" {
			purpose = inferReusedMetricPurpose(metric)
		}
		for _, item := range metric.Metrics {
			if item.EvidenceID != "" && item.EvidenceID != detail.EvidenceID {
				ids = append(ids, item.EvidenceID)
			}
		}
	}
	out := make([]aiapp.EvidenceEnvelope, 0, len(ids))
	for _, id := range ids {
		out = append(out, aiapp.EvidenceEnvelope{
			EvidenceID: id, Type: detail.EvidenceType, Purpose: purpose,
			Subject: detail.ResourceID, WindowStart: detail.WindowStart, WindowEnd: detail.WindowEnd,
			CollectedAt: detail.CollectedAt, Status: detail.Status, Payload: payload,
		})
	}
	return out, true
}

// inferReusedMetricPurpose 兼容历史快照（未持久化 Purpose）：按周期画像窗口/周期与
// 伴随指标无阈值特征推断用途，避免会话复用轮次把已采到的证据误报为缺失。
func inferReusedMetricPurpose(metric *aiapp.MetricEvidenceResult) string {
	if metric == nil {
		return ""
	}
	if metric.Period >= 3600 && metric.WindowEnd-metric.WindowStart >= 7*24*3600 {
		return "metric_periodicity"
	}
	if len(metric.Metrics) == 0 {
		return ""
	}
	for _, item := range metric.Metrics {
		if item.Threshold != nil || strings.TrimSpace(item.Operator) != "" {
			return ""
		}
	}
	if metric.Period > 0 && metric.Period < 3600 {
		return "resource_saturation"
	}
	return ""
}

func decodeEvidencePayload(detail *obsapp.EvidenceDetail) (any, bool) {
	decode := func(target any) (any, bool) {
		if err := json.Unmarshal(detail.Payload, target); err != nil {
			return nil, false
		}
		return target, true
	}
	switch detail.EvidenceType {
	case "metrics":
		return decode(&aiapp.MetricEvidenceResult{})
	case "alert_snapshot":
		return decode(&aiapp.AlertSnapshotEvidenceResult{})
	case "postgres_activity":
		return decode(&aiapp.PostgresEvidenceResult{})
	case "postgres_lock":
		return decode(&aiapp.PostgresLockEvidenceResult{})
	case "postgres_top_sql":
		return decode(&aiapp.PostgresTopSQLEvidenceResult{})
	case "postgres_wait_events":
		return decode(&aiapp.PostgresWaitEventEvidenceResult{})
	case "postgres_db_log":
		return decode(&aiapp.PostgresDBLogEvidenceResult{})
	case "workload_resolution":
		return decode(&aiapp.WorkloadResolutionEvidenceResult{})
	case "application_log":
		return decode(&aiapp.ApplicationLogEvidenceResult{})
	case "trace":
		return decode(&aiapp.TraceEvidenceResult{})
	case "k8s_workload_events":
		return decode(&aiapp.K8sWorkloadEventsResult{})
	case "postgres_held_locks":
		return decode(&aiapp.PostgresHeldLocksEvidenceResult{})
	case aiapp.EvidenceTypeCMDBTopology:
		return decode(&aiapp.CMDBTopologyResult{})
	case aiapp.EvidenceTypeELBBackendHealth:
		return decode(&aievidence.ELBBackendHealthResult{})
	default:
		return nil, false
	}
}
