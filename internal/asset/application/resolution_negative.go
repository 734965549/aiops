package application

// 解析负样本记录与查询（批次 W9a）。
//
// 设计口径：
//   - 负样本记录是 best-effort 统计旁路：记录失败只写日志不阻断候选发现主流程
//     （统计缺失可接受，候选丢失不可接受）。
//   - "人工关系已存在"跳过不算负样本——那是幂等设计内行为而非登记缺口。
//   - observed_key 只承载名称类对象（application_name/cloud_resource_id/evidence_id），
//     IP/用户名/SQL 永不进入（ADR 非目标）。

import (
	"context"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/asset/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/734965549/aiops/pkg/logger"
)

// SetResolutionNegativeRepository 装配负样本仓储；nil 表示关闭统计旁路。
func (s *DependencyCandidateService) SetResolutionNegativeRepository(repo domain.ResolutionNegativeSampleRepository) {
	if s != nil {
		s.negatives = repo
	}
}

// recordNegative 记录一条解析负样本（聚合 upsert）；任何失败只记日志。
func (s *DependencyCandidateService) recordNegative(
	ctx context.Context,
	input PostgresDependencyEvidenceInput,
	reasonCode, observedKey, detail string,
	observedAt time.Time,
) {
	if s == nil || s.negatives == nil {
		return
	}
	sample := &domain.ResolutionNegativeSample{
		SampleID:             s.newID(),
		Kind:                 domain.ResolutionNegativeKindDependency,
		ReasonCode:           reasonCode,
		ObservedKey:          strings.TrimSpace(observedKey),
		IntegrationAccountID: input.AccountID,
		Region:               input.Region,
		CloudResourceID:      input.CloudResourceID,
		Detail:               detail,
		LastEvidenceID:       input.EvidenceID,
		FirstSeenAt:          observedAt,
		LastSeenAt:           observedAt,
	}
	if err := s.negatives.Upsert(ctx, sample); err != nil {
		logger.From(ctx).Warn("resolution negative sample upsert failed",
			logger.String("reason_code", reasonCode),
			logger.Error(err))
	}
}

// ListResolutionNegativeSamples 负样本分页查询（运维统计视图）。
func (s *DependencyCandidateService) ListResolutionNegativeSamples(ctx context.Context, filter domain.ResolutionNegativeFilter) ([]domain.ResolutionNegativeSample, int64, error) {
	if s == nil || s.negatives == nil {
		return nil, 0, apperr.New(apperr.CodeUnavailable, "resolution negative statistics is not enabled")
	}
	if filter.Limit <= 0 || filter.Limit > 200 {
		filter.Limit = 50
	}
	items, err := s.negatives.List(ctx, filter)
	if err != nil {
		return nil, 0, wrapAssetError(err, "list resolution negative samples failed")
	}
	total, err := s.negatives.Count(ctx, filter)
	if err != nil {
		return nil, 0, wrapAssetError(err, "count resolution negative samples failed")
	}
	return items, total, nil
}

// ResolutionNegativeStats 聚合统计视图：按原因分组计数。
func (s *DependencyCandidateService) ResolutionNegativeStats(ctx context.Context, kind string) (*domain.ResolutionNegativeStats, error) {
	if s == nil || s.negatives == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "resolution negative statistics is not enabled")
	}
	// kind 空默认 dependency（W9a 原始语义）；weave_edge 是 W5 编织质量反馈视图。
	kind = strings.TrimSpace(kind)
	if kind == "" {
		kind = domain.ResolutionNegativeKindDependency
	}
	if kind != domain.ResolutionNegativeKindDependency && kind != domain.ResolutionNegativeKindWeaveEdge {
		return nil, apperr.New(apperr.CodeInvalidArgument, "invalid kind")
	}
	stats, err := s.negatives.Stats(ctx, kind)
	if err != nil {
		return nil, wrapAssetError(err, "load resolution negative stats failed")
	}
	return stats, nil
}
