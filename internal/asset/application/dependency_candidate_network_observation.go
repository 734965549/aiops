package application

import (
	"context"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/asset/domain"
	"github.com/734965549/aiops/pkg/logger"
)

// ObservedNetworkDependencyInput 是一次基础设施层网络依赖观测（adr-cmdb-trust-provenance 决策 4）。
// 采集器内存阶段 IP 精确匹配命中后上报；只携带资源业务 ID 与证据坐标，不含完整 IP。
type ObservedNetworkDependencyInput struct {
	SourceResourceID      string // IP 匹配命中的资源（如 ECS）
	TargetCloudResourceID string // RDS 实例的云厂商稳定 ID
	AccountID             string
	Region                string
	EvidenceID            string // 产生本观测的证据快照 ID（postgres_activity）
	ObservedAt            int64  // Unix 秒
	SessionCount          int
}

// RecordObservedNetworkDependency 把 IP 精确匹配观测转为 T3 源类型的依赖候选。
// 幂等：已存在的候选只合并证据源类型与证据引用；手工边已存在、目标不唯一、stale 均跳过。
// 写入的是 proposed 候选而非权威关系——权威确认仍走人工或自动通道 T3+双模型门槛。
func (s *DependencyCandidateService) RecordObservedNetworkDependency(ctx context.Context, input ObservedNetworkDependencyInput) (created bool, err error) {
	if s == nil || s.resources == nil || s.relations == nil || s.candidates == nil {
		return false, nil
	}
	sourceID := strings.TrimSpace(input.SourceResourceID)
	evidenceID := strings.TrimSpace(input.EvidenceID)
	if sourceID == "" || evidenceID == "" || strings.TrimSpace(input.TargetCloudResourceID) == "" {
		return false, nil
	}
	source, err := s.resources.GetByID(ctx, sourceID)
	if err != nil || source == nil {
		if err != nil && !isDependencyCandidateNotFound(err) {
			logger.From(ctx).Warn("load network dependency source resource failed", logger.String("resource_id", sourceID), logger.Error(err))
		}
		return false, nil
	}
	if source.SyncStatus == domain.SyncStatusStale {
		return false, nil
	}
	target, ok, err := s.resolveObservedNetworkTarget(ctx, input)
	if err != nil {
		return false, wrapAssetError(err, "resolve network dependency target failed")
	}
	if !ok || target.ID == source.ID {
		return false, nil
	}
	exists, err := s.manualDependencyExists(ctx, source.ID, target.ID)
	if err != nil {
		logger.From(ctx).Warn("check network dependency manual edge failed", logger.String("target_resource_id", target.ID), logger.Error(err))
		return false, nil
	}
	if exists {
		// 手工边（T4）已覆盖该依赖，无需候选。
		return false, nil
	}
	observedAt := time.Unix(input.ObservedAt, 0).UTC()
	if input.ObservedAt <= 0 {
		observedAt = s.now().UTC()
	}
	resolution := &dependencySourceResolution{
		resource: *source, sourceType: domain.DependencySourceClientIPExactMatch, baseConfidence: domain.DependencyConfidenceHigh,
	}
	ref := domain.DependencyEvidenceRef{
		EvidenceID: evidenceID, EvidenceType: "postgres_activity", ObservedAt: input.ObservedAt,
		SessionCount: input.SessionCount,
	}
	return s.upsertPostgresCandidate(ctx, resolution, target.ID, ref, observedAt)
}

// resolveObservedNetworkTarget 按云坐标唯一解析 RDS 目标资源；不唯一或缺失返回 false。
func (s *DependencyCandidateService) resolveObservedNetworkTarget(ctx context.Context, input ObservedNetworkDependencyInput) (*domain.Resource, bool, error) {
	rows, err := s.resources.ListByCloudResourceID(ctx, strings.TrimSpace(input.TargetCloudResourceID))
	if err != nil {
		return nil, false, err
	}
	matches := make([]domain.Resource, 0, len(rows))
	for _, row := range rows {
		if row.IntegrationAccountID != strings.TrimSpace(input.AccountID) || row.Region != strings.TrimSpace(input.Region) {
			continue
		}
		if !strings.EqualFold(strings.TrimSpace(row.CloudResourceType), "rds") {
			continue
		}
		if row.SyncStatus == domain.SyncStatusStale {
			continue
		}
		matches = append(matches, row)
	}
	if len(matches) != 1 {
		return nil, false, nil
	}
	return &matches[0], true, nil
}
