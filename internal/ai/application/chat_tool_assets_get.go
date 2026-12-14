package application

import (
	"context"
	"fmt"

	"github.com/734965549/aiops/internal/ai/domain"
	"github.com/734965549/aiops/pkg/logger"
)

// 批次 J5a：assets.get 对话工具——CMDB 应用/资源详情读取（含非云资源）。
// 契约 ops/ai-contract.md §10.12.1；数据范围与 resource.analyze 同一姿势，
// 脱敏边界一致（labels 原文不进入模型输入）。

// refreshAssetsGetObservation 按 asset_id/keyword 读取 CMDB 资产详情。
func (s *ChatService) refreshAssetsGetObservation(ctx context.Context, userID string, session *domain.Session, data *chatContextData, params map[string]any) bool {
	obs := s.checkTool(ctx, userID, chatToolAssetsGet)
	if !obs.Allowed {
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	if s.assetDetails == nil {
		obs.Status = "skipped"
		obs.Reason = "asset detail reader is not configured"
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	query, status, reason := buildAssetsGetQuery(params)
	if status != "" {
		obs.Status = status
		obs.Reason = reason
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	result, err := s.assetDetails.Get(ctx, userID, query)
	if err != nil {
		logger.From(ctx).Warn("ai chat asset detail query failed", logger.Error(err))
		obs.Status = EvidenceStatusError
		obs.Reason = "asset detail query failed"
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	if result == nil {
		obs.Status = EvidenceStatusError
		obs.Reason = "empty asset detail result"
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	obs.Status = result.Status
	if obs.Status == "" {
		obs.Status = EvidenceStatusOK
	}
	obs.Reason = result.Reason
	if obs.Status != EvidenceStatusOK {
		obs.Summary = "资产详情查询 " + obs.Status
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	if len(result.Assets) == 0 {
		obs.Summary = "CMDB 资产无命中"
	} else {
		obs.Summary = fmt.Sprintf("CMDB 资产详情 %d 条", len(result.Assets))
	}
	obs.Data = map[string]any{"assets": result.Assets}
	if query.AssetID != "" {
		obs.Data["asset_id"] = query.AssetID
	} else {
		obs.Data["keyword"] = query.Keyword
		obs.Data["limit"] = query.Limit
	}
	s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
	return true
}
