package application

import (
	"context"
	"errors"
	"strings"

	"github.com/734965549/aiops/internal/asset/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

// 批次 J5a：AI assets.get 工具的资产详情读取用例（ops/ai-contract.md §10.12.1）。
// 数据范围与 resource.analyze（GetResourceForAnalysis）同一姿势：
// 账号关联资源对象级校验，手工资源/应用无账号归属全员可读（与管理 UI 口径一致）。

// AgentAssetDetailQuery assets.get 查询：asset_id 精确或 keyword 模糊二选一。
type AgentAssetDetailQuery struct {
	AssetID string
	Keyword string
	Limit   int
}

// AgentAssetDetail 面向 AI 的脱敏资产详情（不含 labels 原文）。
type AgentAssetDetail struct {
	AssetType       string
	AssetID         string
	Name            string
	Environment     string
	Namespace       string
	Description     string
	Origin          string
	ServiceNames    []string
	ResourceCount   int
	ResourceType    string
	ApplicationID   string
	ApplicationName string
	Source          string
	Verified        bool
	VerifySource    string
	TrustLevel      string
	CloudType       string
	CloudID         string
	Region          string
	AccountID       string
	SyncStatus      string
}

// keywordFetchOverhead 关键词模式超额拉取倍数：范围过滤剔除后尽量凑足 limit。
const keywordFetchOverhead = 3

// GetAssetDetailsForAgent 读取 CMDB 资产详情。
// asset_id 模式：资源优先（业务 ID 全库唯一），未命中回退应用；范围拒绝返回 PERMISSION_DENIED。
// keyword 模式：应用+资源合并，范围被拒对象剔除而非报错；应用排前、各自名称字典序。
func (s *AssetService) GetAssetDetailsForAgent(ctx context.Context, userID string, q AgentAssetDetailQuery) ([]AgentAssetDetail, error) {
	if s == nil || s.resources == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "asset service is not enabled")
	}
	if id := strings.TrimSpace(q.AssetID); id != "" {
		return s.getAssetDetailByID(ctx, userID, id)
	}
	return s.searchAssetDetails(ctx, userID, strings.TrimSpace(q.Keyword), q.Limit)
}

func (s *AssetService) getAssetDetailByID(ctx context.Context, userID, id string) ([]AgentAssetDetail, error) {
	resource, err := s.resources.GetByID(ctx, id)
	switch {
	case err == nil && resource != nil:
		if err := s.authorizeResourceAccess(ctx, userID, resource); err != nil {
			return nil, err
		}
		item := resourceToAgentDetail(resource)
		item.ApplicationName = s.lookupApplicationName(ctx, resource.ApplicationID)
		return []AgentAssetDetail{item}, nil
	case err != nil && !errors.Is(err, domain.ErrNotFound):
		return nil, wrapAssetError(err, "load resource failed")
	}
	app, err := s.apps.GetByID(ctx, id)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return []AgentAssetDetail{}, nil
		}
		return nil, wrapAssetError(err, "load application failed")
	}
	if app == nil {
		return []AgentAssetDetail{}, nil
	}
	return []AgentAssetDetail{s.applicationToAgentDetail(ctx, app)}, nil
}

func (s *AssetService) searchAssetDetails(ctx context.Context, userID, keyword string, limit int) ([]AgentAssetDetail, error) {
	if keyword == "" {
		return nil, apperr.New(apperr.CodeInvalidArgument, "keyword is required")
	}
	if limit <= 0 {
		limit = 5
	}
	fetch := limit * keywordFetchOverhead
	apps, err := s.apps.SearchByKeyword(ctx, keyword, limit)
	if err != nil {
		return nil, wrapAssetError(err, "search applications failed")
	}
	resources, err := s.resources.SearchByKeyword(ctx, keyword, fetch)
	if err != nil {
		return nil, wrapAssetError(err, "search resources failed")
	}
	out := make([]AgentAssetDetail, 0, limit)
	for i := range apps {
		if len(out) >= limit {
			break
		}
		out = append(out, s.applicationToAgentDetail(ctx, &apps[i]))
	}
	for i := range resources {
		if len(out) >= limit {
			break
		}
		if err := s.authorizeResourceAccess(ctx, userID, &resources[i]); err != nil {
			continue // 范围拒绝剔除而非报错（keyword 模式清单语义）
		}
		item := resourceToAgentDetail(&resources[i])
		item.ApplicationName = s.lookupApplicationName(ctx, resources[i].ApplicationID)
		out = append(out, item)
	}
	return out, nil
}

func (s *AssetService) applicationToAgentDetail(ctx context.Context, app *domain.Application) AgentAssetDetail {
	item := AgentAssetDetail{
		AssetType: "application", AssetID: app.ID, Name: app.Name,
		Environment: app.Environment, Namespace: app.Namespace, Description: app.Description,
		Origin: app.Origin, ServiceNames: append([]string(nil), app.ObservabilityServiceNames...),
		Verified: true, // 应用无验证状态概念；已验证别名层即人工/证据 corroborate 产物
	}
	if s.resources != nil {
		if count, err := s.resources.CountByApplicationID(ctx, app.ID); err == nil {
			item.ResourceCount = int(count)
		}
	}
	return item
}

func resourceToAgentDetail(resource *domain.Resource) AgentAssetDetail {
	return AgentAssetDetail{
		AssetType: "resource", AssetID: resource.ID, Name: resource.Name,
		Namespace: resource.Namespace, ResourceType: resource.ResourceType,
		ApplicationID: resource.ApplicationID,
		Source:        resource.Source, Verified: resource.Verified,
		VerifySource: resource.VerificationSource, TrustLevel: resource.TrustLevel,
		CloudType: resource.CloudResourceType, CloudID: resource.CloudResourceID,
		Region: resource.Region, AccountID: resource.IntegrationAccountID,
		SyncStatus: resource.SyncStatus,
	}
}

func (s *AssetService) lookupApplicationName(ctx context.Context, applicationID string) string {
	if s.apps == nil || strings.TrimSpace(applicationID) == "" {
		return ""
	}
	app, err := s.apps.GetByID(ctx, applicationID)
	if err != nil || app == nil {
		return ""
	}
	return app.Name
}
