package application

import (
	"context"
	"strings"
)

// 指标证据状态枚举，随 payload.evidence.status 返回给 provider。
const (
	EvidenceStatusOK               = "ok"
	EvidenceStatusError            = "error"
	EvidenceStatusSkipped          = "skipped"
	EvidenceStatusPermissionDenied = "permission_denied"
	EvidenceStatusUnsupported      = "unsupported"
)

// MetricEvidenceQuery 一次只读指标取数请求（provider 无关）。
type MetricEvidenceQuery struct {
	AccountID       string            `json:"account_id"`
	Region          string            `json:"region"`
	ProjectID       string            `json:"project_id,omitempty"`
	Namespace       string            `json:"namespace"`
	Metric          string            `json:"metric"`
	Dimensions      map[string]string `json:"dimensions"`
	From            int64             `json:"from"` // Unix 秒
	To              int64             `json:"to"`   // Unix 秒
	Period          int               `json:"period"`
	Aggregator      string            `json:"aggregator"`
	ResourceID      string            `json:"-"`
	CloudResourceID string            `json:"-"`
	// Threshold / Operator 来自告警结构化条件，用于统计破限点与生成阈值参考线；
	// 缺失时仍可取数，只是不计算 breach_points。
	Threshold *float64 `json:"threshold,omitempty"`
	Operator  string   `json:"operator,omitempty"`
}

// MetricEvidence 单条指标序列的证据摘要。
type MetricEvidence struct {
	Namespace string   `json:"namespace"`
	Metric    string   `json:"metric"`
	Unit      string   `json:"unit"`
	Threshold *float64 `json:"threshold,omitempty"`
	Operator  string   `json:"operator,omitempty"`
	First     *float64 `json:"first,omitempty"`
	Peak      *float64 `json:"peak,omitempty"`
	// PeakAt 是峰值时刻（Unix 秒），基于全量序列计算，降采样后仍保留。
	PeakAt *int64 `json:"peak_at,omitempty"`
	// PeakAtLocal 是峰值时刻的证据时区文本，便于模型直接引用时段。
	PeakAtLocal  string   `json:"peak_at_local,omitempty"`
	Last         *float64 `json:"last,omitempty"`
	BreachPoints int      `json:"breach_points,omitempty"`
	// BreachDurationSeconds / LongestBreachSeconds 是按查询 period 聚合口径推算的累计/最长越限时长，
	// BreachEpisodes 是连续越限片段数；三者只反映 period 粒度下的持续性与频次，不等同原始采样窗口。
	BreachDurationSeconds int64 `json:"breach_duration_seconds,omitempty"`
	LongestBreachSeconds  int64 `json:"longest_breach_seconds,omitempty"`
	BreachEpisodes        int   `json:"breach_episodes,omitempty"`
	// BreachByHour 是按证据时区统计的 24 小时越限点分布，index 0-23 对应本地 0-23 时。
	// BreachTopHours 是越限点最多的小时摘要（最多 3 个小时）。
	BreachByHour   []int  `json:"breach_by_hour,omitempty"`
	BreachTopHours string `json:"breach_top_hours,omitempty"`
	// BreachDays 是出现越限的本地自然日数（同一自然日多次越限只计一次）。
	BreachDays int `json:"breach_days,omitempty"`
	// BreachFirstAt / BreachFirstAtLocal 是首个越限时刻（Unix 秒与证据时区文本）。
	BreachFirstAt      *int64            `json:"breach_first_at,omitempty"`
	BreachFirstAtLocal string            `json:"breach_first_at_local,omitempty"`
	Points             [][2]float64      `json:"points,omitempty"` // [ts 秒, 值]
	Labels             map[string]string `json:"labels,omitempty"`
	EvidenceID         string            `json:"evidence_id,omitempty"`
}

// MetricEvidenceSampling 描述定稿前的降采样口径。
type MetricEvidenceSampling struct {
	Strategy           string `json:"strategy"`
	MaxPointsPerSeries int    `json:"max_points_per_series"`
}

// MetricEvidenceResult 取数结果；status 非 ok 时 Metrics 为空且 Reason 说明原因。
type MetricEvidenceResult struct {
	Status          string `json:"status"`
	Reason          string `json:"reason,omitempty"`
	EvidenceID      string `json:"evidence_id,omitempty"`
	SchemaVersion   string `json:"schema_version,omitempty"`
	Provider        string `json:"provider,omitempty"`
	TraceID         string `json:"trace_id,omitempty"`
	ProjectID       string `json:"project_id,omitempty"`
	ResourceID      string `json:"resource_id,omitempty"`
	CloudResourceID string `json:"cloud_resource_id,omitempty"`
	WindowStart     int64  `json:"window_start,omitempty"`
	WindowEnd       int64  `json:"window_end,omitempty"`
	CollectedAt     int64  `json:"collected_at,omitempty"`
	// Timezone 是本结果中本地时间文本与 breach_by_hour 使用的时区。
	Timezone      string                  `json:"timezone,omitempty"`
	Period        int                     `json:"period,omitempty"`
	Aggregator    string                  `json:"aggregator,omitempty"`
	OriginalCount int                     `json:"original_count"`
	RetainedCount int                     `json:"retained_count"`
	Truncated     bool                    `json:"truncated,omitempty"`
	Sampling      *MetricEvidenceSampling `json:"sampling,omitempty"`
	Metrics       []MetricEvidence        `json:"metrics,omitempty"`
}

// MetricEvidencePort 只读观测取数端口，由 infrastructure/observability 适配。
// 实现方负责账号解析、数据权限、超时与降级：业务失败以 Result.Status 表达，
// 只有端口本身不可用或非法入参才返回 error。
type MetricEvidencePort interface {
	Collect(ctx context.Context, userID string, q MetricEvidenceQuery) (*MetricEvidenceResult, error)
}

// AccountRef 权限校验所需账号摘要（不含凭据）。
type AccountRef struct {
	AccountID string
	OwnerTeam string
	Regions   []string
}

// AccountAccessAuthorizer 校验用户对账号的数据范围。
// 不通过时返回 PERMISSION_DENIED。
type AccountAccessAuthorizer interface {
	Authorize(ctx context.Context, userID string, ref AccountRef) error
}

// EvidenceLinkPort 证据-主体关联写入端口（design §5.1），由 observability
// 模块的 EvidenceLinkService 结构化满足并在装配层注入。
// 关联是回放/导航元数据：实现必须幂等，调用方按 best-effort 使用，
// 失败不得阻断诊断主链路。
type EvidenceLinkPort interface {
	Link(ctx context.Context, evidenceID, subjectType, subjectID, relation string) error
}

// 关联主体/语义常量与 observability application 保持一致；
// 在 AI 侧重复声明以避免跨上下文 import 对面 application 内部细节。
const (
	EvidenceSubjectAlert         = "alert"
	EvidenceSubjectAISession     = "ai_session"
	EvidenceSubjectAIMessage     = "ai_message"
	EvidenceSubjectAnalysisRun   = "analysis_run"
	EvidenceSubjectAssetResource = "asset_resource"

	EvidenceRelationSupporting = "supporting" // 支撑事实/推断/根因
	EvidenceRelationMissing    = "missing"    // 已采集但不可用（error/denied/skipped），是本轮缺口
	EvidenceRelationContext    = "context"    // 为主体提供现场/归属上下文
)

// evidenceSubject 一个证据关联主体。
type evidenceSubject struct {
	Type string
	ID   string
}

// linkEvidenceBestEffort 把本轮证据关联到给定主体（告警/会话/消息/分析运行）。
// 语义规则（design §5.1）：
//   - status=ok 的证据以 supporting 关联——它实际支撑了回答；
//   - 非 ok 但已落库（有 evidence_id）的证据以 missing 关联——它本轮不可用，是覆盖缺口；
//   - 证据携带平台资源标识时，另以 context 关联 asset_resource 主体，供资源视角导航。
//
// 关联是回放/导航元数据：幂等、best-effort，失败不得阻断诊断主链路。
func linkEvidenceBestEffort(ctx context.Context, port EvidenceLinkPort, data *chatContextData, subjects ...evidenceSubject) {
	if port == nil || data == nil {
		return
	}
	supporting := map[string]struct{}{}
	missing := map[string]struct{}{}
	resourceByEvidence := map[string]string{}
	collect := func(id, status, resourceID string) {
		id = strings.TrimSpace(id)
		if id == "" {
			return
		}
		if status == EvidenceStatusOK {
			supporting[id] = struct{}{}
		} else {
			missing[id] = struct{}{}
		}
		if resourceID = strings.TrimSpace(resourceID); resourceID != "" {
			resourceByEvidence[id] = resourceID
		}
	}
	if data.Evidence != nil {
		for _, id := range evidenceIDs(data.Evidence) {
			collect(id, data.Evidence.Status, data.Evidence.ResourceID)
		}
	}
	if data.ResourceEvidence != nil {
		for _, id := range evidenceIDs(data.ResourceEvidence) {
			collect(id, data.ResourceEvidence.Status, data.ResourceEvidence.ResourceID)
		}
	}
	if data.Postgres != nil {
		for _, anchor := range postgresEvidenceAnchors(data.Postgres) {
			collect(anchor.ID, anchor.Status, anchor.ResourceID)
		}
	}
	for _, obs := range data.Observations {
		resourceID, _ := obs.Data["resource_id"].(string)
		collect(obs.EvidenceID, obs.Status, resourceID)
	}
	if len(supporting)+len(missing) == 0 {
		return
	}
	link := func(id, subjectType, subjectID, relation string) {
		// best-effort：关联失败只影响回放/导航，不阻断回答。
		_ = port.Link(ctx, id, subjectType, subjectID, relation)
	}
	for id := range supporting {
		for _, sub := range subjects {
			if sub.ID != "" {
				link(id, sub.Type, sub.ID, EvidenceRelationSupporting)
			}
		}
	}
	for id := range missing {
		for _, sub := range subjects {
			if sub.ID != "" {
				link(id, sub.Type, sub.ID, EvidenceRelationMissing)
			}
		}
	}
	for id, resourceID := range resourceByEvidence {
		link(id, EvidenceSubjectAssetResource, resourceID, EvidenceRelationContext)
	}
}

// evidenceAuditEntries 提取本轮证据的审计锚点（id+status），供回放时
// 按 evidence_id 反查快照并校验 payload_hash（design §5.7：
// 审计记录证据 ID，hash 留存于证据行，回放时 join 校验）。
func evidenceAuditEntries(data *chatContextData) []map[string]string {
	if data == nil {
		return nil
	}
	seen := map[string]struct{}{}
	out := []map[string]string{}
	appendEntry := func(id, status string) {
		id = strings.TrimSpace(id)
		if id == "" {
			return
		}
		if _, ok := seen[id]; ok {
			return
		}
		seen[id] = struct{}{}
		out = append(out, map[string]string{"evidence_id": id, "status": status})
	}
	if data.Evidence != nil {
		for _, id := range evidenceIDs(data.Evidence) {
			appendEntry(id, data.Evidence.Status)
		}
	}
	if data.ResourceEvidence != nil {
		for _, id := range evidenceIDs(data.ResourceEvidence) {
			appendEntry(id, data.ResourceEvidence.Status)
		}
	}
	if data.Postgres != nil {
		for _, anchor := range postgresEvidenceAnchors(data.Postgres) {
			appendEntry(anchor.ID, anchor.Status)
		}
	}
	for _, obs := range data.Observations {
		appendEntry(obs.EvidenceID, obs.Status)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
