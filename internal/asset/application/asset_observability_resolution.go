package application

import (
	"context"
	"errors"
	"strings"

	"github.com/734965549/aiops/internal/asset/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

const (
	observabilityResolutionResolved      = "resolved"
	observabilityResolutionUnregistered  = "unregistered"
	observabilityResolutionAmbiguous     = "ambiguous"
	observabilityResolutionNoDependency  = "no_dependency"
	observabilityResolutionNoCandidates  = "no_candidates"
	maxObservabilityDependencyCandidates = 20
)

// ObservabilityServiceResolutionQuery 用告警/证据中的云资源坐标定位 CMDB 资源，
// 也可直接以告警已命中的业务应用为锚点（ApplicationID）解析服务别名。
type ObservabilityServiceResolutionQuery struct {
	CloudResourceID   string
	AccountID         string
	Region            string
	CloudResourceType string
	ApplicationID     string
}

// ObservabilityServiceCandidate 是一个可精确查询观测后端的 service.name 候选。
type ObservabilityServiceCandidate struct {
	Name            string `json:"name"`
	Source          string `json:"source"`
	ApplicationID   string `json:"application_id,omitempty"`
	ApplicationName string `json:"application_name,omitempty"`
	ResourceID      string `json:"resource_id,omitempty"`
	ResourceName    string `json:"resource_name,omitempty"`
	// EdgeTrustLevel 是产生该候选的依赖边可信度（adr-cmdb-trust-provenance 决策 3）；
	// T1/T2 候选可用于只读取证查询，但证据与 Prompt 中必须标注级别，不得当作已验证归属。
	EdgeTrustLevel string `json:"edge_trust_level,omitempty"`
}

// ObservabilityServiceResolution 是依赖+别名混合解析结果；不唯一或无权限时绝不猜测。
type ObservabilityServiceResolution struct {
	Status          string                          `json:"status"`
	ResourceID      string                          `json:"resource_id,omitempty"`
	CloudResourceID string                          `json:"cloud_resource_id"`
	Candidates      []ObservabilityServiceCandidate `json:"candidates,omitempty"`
	Limitations     []string                        `json:"limitations,omitempty"`
}

// ResolveObservabilityServiceCandidates 以 RDS 等下游资源为锚点，找出手工 depends_on 它的上游资源，
// 再从其归属应用提取显式 observability_service_names、应用名与资源名。输出只供精确 service.name
// 查询使用，不做模糊匹配；来源保留在候选对象上供证据 query_params 审计。
func (s *AssetService) ResolveObservabilityServiceCandidates(ctx context.Context, userID string, q ObservabilityServiceResolutionQuery) (*ObservabilityServiceResolution, error) {
	if s == nil || s.resources == nil || s.apps == nil || s.relations == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "asset service is not enabled")
	}
	q.CloudResourceID = strings.TrimSpace(q.CloudResourceID)
	q.AccountID = strings.TrimSpace(q.AccountID)
	q.Region = strings.TrimSpace(q.Region)
	q.CloudResourceType = strings.ToLower(strings.TrimSpace(q.CloudResourceType))
	q.ApplicationID = strings.TrimSpace(q.ApplicationID)
	hasCloudAnchor := q.CloudResourceID != "" && q.AccountID != ""
	if !hasCloudAnchor && q.ApplicationID == "" {
		return nil, apperr.New(apperr.CodeInvalidArgument, "cloud_resource_id and account_id are required")
	}
	out := &ObservabilityServiceResolution{CloudResourceID: q.CloudResourceID}
	anchorFound := false
	var anchor domain.Resource
	if hasCloudAnchor {
		rows, err := s.resources.ListByCloudResourceID(ctx, q.CloudResourceID)
		if err != nil {
			return nil, wrapAssetError(err, "load cloud resource candidates failed")
		}
		matches := make([]domain.Resource, 0, len(rows))
		for _, row := range rows {
			if row.IntegrationAccountID != q.AccountID {
				continue
			}
			if q.Region != "" && row.Region != q.Region {
				continue
			}
			if q.CloudResourceType != "" && strings.ToLower(row.CloudResourceType) != q.CloudResourceType {
				continue
			}
			matches = append(matches, row)
		}
		if len(matches) == 0 {
			out.Status = observabilityResolutionUnregistered
			out.Limitations = append(out.Limitations, "cmdb_resource_unregistered")
			if q.ApplicationID == "" {
				return out, nil
			}
		} else if len(matches) > 1 {
			out.Status = observabilityResolutionAmbiguous
			out.Limitations = append(out.Limitations, "cmdb_resource_ambiguous")
			if q.ApplicationID == "" {
				return out, nil
			}
		} else {
			anchor = matches[0]
			if err := s.authorizeResourceAccess(ctx, userID, &anchor); err != nil {
				return nil, err
			}
			out.ResourceID = anchor.ID
			anchorFound = true
		}
	}

	relations := []domain.ResourceRelation{}
	if anchorFound {
		loaded, err := s.relations.ListByResourceIDs(ctx, []string{anchor.ID})
		if err != nil {
			return nil, wrapAssetError(err, "load resource relations failed")
		}
		relations = loaded
	}
	dependencyCount := 0
	hypothesisExcludedCount := 0
	deniedCount := 0
	loadFailureCount := 0
	cloudContainerCount := 0
	appAnchorCandidates := 0
	seenSource := map[string]bool{}
	seenCandidate := map[string]bool{}
	addCandidate := func(name, source string, resource domain.Resource, app domain.Application, edgeTrustLevel string) {
		name = strings.TrimSpace(name)
		if name == "" || seenCandidate[name] || len(out.Candidates) >= maxObservabilityDependencyCandidates {
			return
		}
		seenCandidate[name] = true
		out.Candidates = append(out.Candidates, ObservabilityServiceCandidate{
			Name: name, Source: source,
			ApplicationID: app.ID, ApplicationName: app.Name,
			ResourceID: resource.ID, ResourceName: resource.Name,
			EdgeTrustLevel: edgeTrustLevel,
		})
	}

	for _, rel := range relations {
		if rel.RelationType != domain.RelationDependsOn || rel.TargetResourceID != anchor.ID || seenSource[rel.SourceResourceID] {
			continue
		}
		edgeTrustLevel := rel.TrustLevel
		if !domain.IsTrustLevel(edgeTrustLevel) {
			edgeTrustLevel = domain.DefaultTrustForRelationOrigin(rel.Origin)
		}
		// 消费门禁（adr-huawei-native-first-sync W4）：诊断只消费 verified+inferred（T1+），
		// hypothesis（T0）边不产生候选——纯推断边若生成候选会真实消耗后端查询预算，
		// 且把臆测喂进证据链。T0 边不算"依赖存在"（不计 dependencyCount），
		// 排除动作如实登记 limitation 供证据审计。决策 3 其余口径不变：
		// T1+ 边都可用于发起只读日志查询（查询本身是取证），级别随候选记录。
		if edgeTrustLevel == domain.TrustT0 {
			seenSource[rel.SourceResourceID] = true
			hypothesisExcludedCount++
			continue
		}
		seenSource[rel.SourceResourceID] = true
		dependencyCount++
		source, loadErr := s.resources.GetByID(ctx, rel.SourceResourceID)
		if loadErr != nil {
			if !errors.Is(loadErr, domain.ErrNotFound) {
				return nil, wrapAssetError(loadErr, "load dependency resource failed")
			}
			loadFailureCount++
			continue
		}
		if err := s.authorizeResourceAccess(ctx, userID, source); err != nil {
			if apperr.CodeOf(err) == apperr.CodePermissionDenied {
				deniedCount++
				continue
			}
			return nil, err
		}
		app, appErr := s.apps.GetByID(ctx, source.ApplicationID)
		if appErr != nil {
			if !errors.Is(appErr, domain.ErrNotFound) {
				return nil, wrapAssetError(appErr, "load dependency application failed")
			}
			loadFailureCount++
			continue
		}
		// 云同步容器应用只是账号归集，不是业务服务；使用它会制造无意义查询与误导性归属。
		if strings.HasPrefix(app.ID, "cloud-") {
			cloudContainerCount++
			continue
		}
		for _, alias := range domain.NormalizeObservabilityServiceNames(app.ObservabilityServiceNames) {
			addCandidate(alias, "cmdb_alias", *source, *app, edgeTrustLevel)
		}
		addCandidate(app.Name, "cmdb_application", *source, *app, edgeTrustLevel)
		addCandidate(source.Name, "cmdb_resource", *source, *app, edgeTrustLevel)
	}

	if q.ApplicationID != "" {
		app, appErr := s.apps.GetByID(ctx, q.ApplicationID)
		if appErr != nil {
			if !errors.Is(appErr, domain.ErrNotFound) {
				return nil, wrapAssetError(appErr, "load anchored application failed")
			}
			out.Limitations = append(out.Limitations, "cmdb_application_not_found")
		} else if app != nil {
			if strings.HasPrefix(app.ID, "cloud-") {
				cloudContainerCount++
			} else {
				before := len(out.Candidates)
				for _, alias := range domain.NormalizeObservabilityServiceNames(app.ObservabilityServiceNames) {
					addCandidate(alias, "cmdb_alias", domain.Resource{}, *app, "T3")
				}
				addCandidate(app.Name, "cmdb_application", domain.Resource{}, *app, "T2")
				appAnchorCandidates = len(out.Candidates) - before
			}
		}
	}

	if len(out.Candidates) > 0 {
		out.Status = observabilityResolutionResolved
	} else if dependencyCount == 0 {
		out.Status = observabilityResolutionNoDependency
		if !hasCloudAnchor || anchorFound {
			out.Limitations = append(out.Limitations, "cmdb_dependency_missing")
		}
	} else {
		out.Status = observabilityResolutionNoCandidates
		out.Limitations = append(out.Limitations, "cmdb_dependency_no_service_candidates")
	}
	if appAnchorCandidates > 0 && !hasCloudAnchor {
		// 应用锚点路径不依赖资源依赖边，去除上一行的无关依赖缺失提示。
		out.Limitations = removeString(out.Limitations, "cmdb_dependency_missing")
	}
	if deniedCount > 0 {
		out.Limitations = append(out.Limitations, "some_cmdb_dependencies_skipped_by_data_scope")
	}
	if loadFailureCount > 0 {
		out.Limitations = append(out.Limitations, "cmdb_dependency_reference_incomplete")
	}
	if cloudContainerCount > 0 {
		out.Limitations = append(out.Limitations, "cloud_container_applications_ignored")
	}
	if hypothesisExcludedCount > 0 {
		out.Limitations = append(out.Limitations, "cmdb_dependency_hypothesis_excluded")
	}
	if dependencyCount > 0 && len(seenCandidate) >= maxObservabilityDependencyCandidates {
		out.Limitations = append(out.Limitations, "cmdb_service_candidates_truncated")
	}
	return out, nil
}

func removeString(items []string, target string) []string {
	out := items[:0]
	for _, item := range items {
		if item == target {
			continue
		}
		out = append(out, item)
	}
	return out
}
