package application

import (
	"context"
	"strings"

	"github.com/734965549/aiops/internal/asset/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

// SetDataScope 注入同步数据范围校验能力；未注入时触发/批次读取 fail-closed。
func (s *SyncService) SetDataScope(authz AuthorizationPort, accountScopes AccountScopePort) {
	if s == nil {
		return
	}
	s.authz = authz
	s.accountScopes = accountScopes
}

// checkSyncAccountScope 按账号归属校验数据范围：owner_team 与每个 region 逐一校验，
// 全部命中才放行（任一 region 越权即 403，防止部分命中时同步越出用户数据范围）。
// regions 为空时按仅 owner_team 校验一次。未注入授权端口时 fail-closed。
func (s *SyncService) checkSyncAccountScope(ctx context.Context, userID, ownerTeam string, regions []string) error {
	if s.authz == nil {
		return apperr.New(apperr.CodeUnavailable, "sync data scope guard is not configured")
	}
	ownerTeam = strings.TrimSpace(ownerTeam)
	if len(regions) == 0 {
		return s.authorizeSyncScope(ctx, userID, ownerTeam, "")
	}
	for _, region := range regions {
		if err := s.authorizeSyncScope(ctx, userID, ownerTeam, region); err != nil {
			return err
		}
	}
	return nil
}

// authorizeSyncScope 执行单次 owner_team + region 授权校验。
func (s *SyncService) authorizeSyncScope(ctx context.Context, userID, ownerTeam, region string) error {
	result, err := s.authz.Authorize(ctx, AuthorizationInput{
		UserID: strings.TrimSpace(userID), Resource: "assets", Action: "write",
		ObjectTeam: strings.TrimSpace(ownerTeam), ObjectRegion: strings.TrimSpace(region),
	})
	if err != nil {
		return wrapAssetError(err, "authorize sync account scope failed")
	}
	if result == nil || !result.Allowed {
		return apperr.New(apperr.CodePermissionDenied, "no access to integration account scope")
	}
	return nil
}

// GetBatch 读取单批次详情，并按批次所属账号校验数据范围（owner_team 与账号全部 region 逐一命中）。
func (s *SyncService) GetBatch(ctx context.Context, actor Actor, batchID string) (*SyncBatchDTO, error) {
	if s == nil || s.batches == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "asset sync service is not enabled")
	}
	batchID = strings.TrimSpace(batchID)
	if batchID == "" {
		return nil, apperr.New(apperr.CodeInvalidArgument, "batch_id is required")
	}
	batch, err := s.batches.GetByID(ctx, batchID)
	if err != nil {
		return nil, wrapAssetError(err, "load sync batch failed")
	}
	if err := s.authorizeBatchAccount(ctx, actor.UserID, batch.IntegrationAccountID); err != nil {
		return nil, err
	}
	dto := toSyncBatchDTO(*batch)
	return &dto, nil
}

// authorizeBatchAccount 解析批次所属账号的 owner_team/regions 并逐一校验数据范围。
func (s *SyncService) authorizeBatchAccount(ctx context.Context, userID, accountID string) error {
	if s.accountScopes == nil {
		return apperr.New(apperr.CodeUnavailable, "sync data scope guard is not configured")
	}
	ownerTeam, regions, err := s.accountScopes.ResolveAccountScope(ctx, strings.TrimSpace(accountID))
	if err != nil {
		return wrapAssetError(err, "resolve integration account scope failed")
	}
	return s.checkSyncAccountScope(ctx, userID, ownerTeam, regions)
}

// ListBatches 按数据范围过滤批次列表：仅返回账号 owner_team 在用户可访问集合内的批次。
// 用户无数据范围或含 all 范围时不过滤；仅 region/dept 等粒度范围无法映射到 owner_team 时返回空列表。
func (s *SyncService) ListBatches(ctx context.Context, actor Actor, q ListSyncBatchesQuery) ([]SyncBatchDTO, int64, error) {
	if s == nil || s.batches == nil {
		return nil, 0, apperr.New(apperr.CodeUnavailable, "asset sync service is not enabled")
	}
	if s.authz == nil {
		return nil, 0, apperr.New(apperr.CodeUnavailable, "sync data scope guard is not configured")
	}
	teams, hasAll, err := s.authz.ResolveAccessibleOwnerTeams(ctx, strings.TrimSpace(actor.UserID))
	if err != nil {
		return nil, 0, wrapAssetError(err, "resolve accessible owner teams failed")
	}
	if !hasAll && len(teams) == 0 {
		// 有数据范围但不含 team/all 粒度（如 region-only）：owner_team 维度无可访问集合，直接返回空。
		return []SyncBatchDTO{}, 0, nil
	}
	page, pageSize := normalizeAssetPage(q.Page, q.PageSize)
	filter := domain.SyncBatchFilter{
		IntegrationAccountID: q.IntegrationAccountID,
		Limit:                pageSize,
		Offset:               (page - 1) * pageSize,
	}
	if !hasAll {
		filter.OwnerTeams = teams
	}
	rows, total, err := s.batches.List(ctx, filter)
	if err != nil {
		return nil, 0, wrapAssetError(err, "list sync batches failed")
	}
	out := make([]SyncBatchDTO, 0, len(rows))
	for _, row := range rows {
		out = append(out, toSyncBatchDTO(row))
	}
	return out, total, nil
}
