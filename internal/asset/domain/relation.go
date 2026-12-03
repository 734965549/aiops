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
	CountByResourceID(ctx context.Context, resourceID string) (int64, error)
}
