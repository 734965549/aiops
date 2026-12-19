package domain

import (
	"context"
	"time"
)

const (
	RelationDependsOn       = "depends_on"
	RelationAttachedTo      = "attached_to"
	RelationLocatedIn       = "located_in"
	RelationRoutesTo        = "routes_to"
	RelationOriginManual    = "manual"
	RelationOriginCloudSync = "cloud_sync"
	// RelationOriginAIAuto 是 AI 自动判定通道写入的边（adr-cmdb-trust-provenance 决策 2），
	// 与人工确认不再不可区分。
	RelationOriginAIAuto = "ai_auto"
	// RelationOriginInferred 是确定性推断通道（IP 精确关联、trace span 等）写入的边。
	RelationOriginInferred = "inferred"
	// RelationOriginAIWeave 是 AI 拓扑编织 worker 写入的边（adr-huawei-native-first-sync §3）。
	// 编织边按验证器管道结论定级：verified→T3、inferred→T1、hypothesis→T0，
	// 不得覆盖/反转 manual 与 cloud_sync 边（权威更高，冲突时编织边让步衰减）。
	RelationOriginAIWeave = "ai_weave"
)

type ResourceRelation struct {
	ID               string
	SourceResourceID string
	TargetResourceID string
	RelationType     string
	Origin           string
	// TrustLevel 可信度 T0-T4（adr-cmdb-trust-provenance 决策 1/2）；空值按 Origin 推导默认级别。
	TrustLevel string
	// EvidenceRefs 支撑该边的证据 ID 列表（最多 10 条，与候选表口径一致）。
	EvidenceRefs []string
	// DecidedBy 人工操作者；自动通道为空。
	DecidedBy string
	// AutomationBatchID 自动判定批次；人工/云同步为空。
	AutomationBatchID string
	// Confidence 编织边 AI 自报置信度 0–1；nil 表示非编织边（无置信度语义，
	// 与合法的 0 值区分）。三档信任级之外的细粒度排序信号。
	Confidence *float64
	// ReasoningSummary AI 推理摘要（≤200 字符，写库按字符截断兜底），供人审与 decay 解释。
	ReasoningSummary string
	// AIRunID 产出该边的编织批次业务 ID；空串=非编织产物。
	// 不复用 AutomationBatchID——后者绑定服务身份自动判定批次表，编织批次是独立审计实体。
	AIRunID string
	// VerifiedAt 最近一次达到当前级别的时间。
	VerifiedAt *time.Time
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

func IsResourceRelationType(value string) bool {
	switch value {
	case RelationDependsOn, RelationAttachedTo, RelationLocatedIn, RelationRoutesTo:
		return true
	default:
		return false
	}
}

type ResourceRelationRepository interface {
	Create(ctx context.Context, relation *ResourceRelation) error
	GetByID(ctx context.Context, id string) (*ResourceRelation, error)
	Delete(ctx context.Context, id string) error
	ListByResourceIDs(ctx context.Context, resourceIDs []string) ([]ResourceRelation, error)
	// ListByOrigin 按写入渠道分页扫描（adr-huawei-native-first-sync W5 生命周期 worker
	// 扫描 ai_weave 边）；按 id 升序确定性排序，便于重放对比。
	ListByOrigin(ctx context.Context, origin string, limit, offset int) ([]ResourceRelation, error)
	// UpdateTrustAndEvidence 只更新信任级/证据引用/达到时间——生命周期 worker 重验后
	// 升降档的专用写入通道，不触碰 origin/置信度/推理摘要等产出时事实。
	UpdateTrustAndEvidence(ctx context.Context, id, trustLevel string, evidenceRefs []string, verifiedAt *time.Time) error
	// DeleteByAIRunID 删除指定编织批次产出的全部边（W5 批次回滚）；返回删除行数。
	DeleteByAIRunID(ctx context.Context, aiRunID string) (int64, error)
	CountByResourceID(ctx context.Context, resourceID string) (int64, error)
}
