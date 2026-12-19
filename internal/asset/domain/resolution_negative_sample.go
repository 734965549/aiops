package domain

import (
	"context"
	"strings"
	"time"
)

// 解析负样本（批次 W9a）：依赖/身份解析失败的原因持久化与聚合统计，
// 帮助运维发现 CMDB 登记缺口（缺失的 RDS、未登记别名、应用内无可归属资源等）。
//
// 隐私口径：observed_key 只承载"名称类"对象（application_name / cloud_resource_id），
// 完整客户端 IP、数据库用户名、SQL 原文永不进入本表（ADR 非目标）。

const (
	ResolutionNegativeKindDependency = "dependency"

	// ResolutionNegativeKindWeaveEdge 编织边生命周期负样本（adr-huawei-native-first-sync W5）：
	// 边被证据/权威反向证伪的聚合统计——编织质量（幻觉率）的反馈信号。
	ResolutionNegativeKindWeaveEdge = "weave_edge"

	// ResolutionReasonWeaveConflictYield 同对反向 ≥T3 权威边（manual/cloud_sync 语义矛盾）
	// 证伪编织边——最硬的负样本：模型推断被确定性事实直接反驳。
	ResolutionReasonWeaveConflictYield = "weave_edge_conflict_yield"
	// ResolutionReasonWeaveEvidenceLost 证据支撑减弱导致降档（verified/inferred 失守）。
	// 注意：资源删除等世界变化也会引起此类降档——聚合解读由运维判断，
	// 突发集中出现通常指向编织质量或验证器口径问题。
	ResolutionReasonWeaveEvidenceLost = "weave_edge_evidence_lost"

	// 目标 RDS 在 CMDB 中无唯一匹配（不存在/多行/stale）——运维需同步或登记该 RDS。
	ResolutionReasonTargetResourceNotFound = "target_resource_not_found"
	// 证据上下文缺失（account/region/cloud_resource_id 不全）——采集侧问题。
	ResolutionReasonEvidenceContextIncomplete = "evidence_context_incomplete"
	// 源名称未解析：精确资源名/已验证别名/未验证别名/应用名全部未命中。
	// 注意：此类名称同时会生成服务身份候选（既有机制），此处记录用于依赖解析统计完整性。
	ResolutionReasonSourceNameUnresolved = "source_name_unresolved"
	// 多个同名活跃资源命中——名称登记冲突，需运维消歧。
	ResolutionReasonSourceResourceAmbiguous = "source_resource_ambiguous"
	// 应用唯一命中但应用内无可用源资源——需在该应用下登记资源。
	ResolutionReasonSourceAppNoEligibleResource = "source_app_no_eligible_resource"
	// 解析结果与目标相同（自依赖）——通常为登记错误。
	ResolutionReasonSelfDependency = "self_dependency"
)

func IsResolutionNegativeReason(value string) bool {
	switch value {
	case ResolutionReasonTargetResourceNotFound,
		ResolutionReasonEvidenceContextIncomplete,
		ResolutionReasonSourceNameUnresolved,
		ResolutionReasonSourceResourceAmbiguous,
		ResolutionReasonSourceAppNoEligibleResource,
		ResolutionReasonSelfDependency,
		ResolutionReasonWeaveConflictYield,
		ResolutionReasonWeaveEvidenceLost:
		return true
	default:
		return false
	}
}

// ResolutionNegativeSample 聚合行：同一（kind/reason/observed_key/cloud_resource_id）只存一行，计数递增。
type ResolutionNegativeSample struct {
	SampleID             string    `json:"sample_id"`
	Kind                 string    `json:"kind"`
	ReasonCode           string    `json:"reason_code"`
	ObservedKey          string    `json:"observed_key"`
	IntegrationAccountID string    `json:"integration_account_id"`
	Region               string    `json:"region"`
	CloudResourceID      string    `json:"cloud_resource_id"`
	Detail               string    `json:"detail"`
	LastEvidenceID       string    `json:"last_evidence_id"`
	OccurrenceCount      int       `json:"occurrence_count"`
	FirstSeenAt          time.Time `json:"first_seen_at"`
	LastSeenAt           time.Time `json:"last_seen_at"`
	CreatedAt            time.Time `json:"created_at"`
	UpdatedAt            time.Time `json:"updated_at"`
}

func (s *ResolutionNegativeSample) Validate() error {
	if s == nil {
		return ErrInvalidArgument
	}
	if s.Kind != ResolutionNegativeKindDependency && s.Kind != ResolutionNegativeKindWeaveEdge {
		return ErrInvalidArgument
	}
	if !IsResolutionNegativeReason(s.ReasonCode) {
		return ErrInvalidArgument
	}
	if len(strings.TrimSpace(s.ObservedKey)) > 255 || len(s.Detail) > 512 {
		return ErrInvalidArgument
	}
	return nil
}

// ResolutionNegativeFilter 查询过滤。
type ResolutionNegativeFilter struct {
	Kind       string
	ReasonCode string
	Limit      int
	Offset     int
}

// ResolutionNegativeStats 聚合统计视图：按原因计数（行数与出现次数两个维度——
// 行数=涉及多少个不同对象，出现次数=实际观测到多少次失败）。
type ResolutionNegativeStats struct {
	TotalOccurrences int                             `json:"total_occurrences"`
	TotalSamples     int                             `json:"total_samples"`
	ByReason         []ResolutionNegativeReasonCount `json:"by_reason"`
}

type ResolutionNegativeReasonCount struct {
	ReasonCode  string `json:"reason_code"`
	Samples     int    `json:"samples"`
	Occurrences int    `json:"occurrences"`
}

// ResolutionNegativeSampleRepository 负样本仓储。
type ResolutionNegativeSampleRepository interface {
	// Upsert 原子递增：存在同键行则 occurrence_count+1 并刷新 last_seen/last_evidence，否则创建。
	Upsert(ctx context.Context, sample *ResolutionNegativeSample) error
	List(ctx context.Context, filter ResolutionNegativeFilter) ([]ResolutionNegativeSample, error)
	Count(ctx context.Context, filter ResolutionNegativeFilter) (int64, error)
	Stats(ctx context.Context, kind string) (*ResolutionNegativeStats, error)
}
