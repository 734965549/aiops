// Package application 实现 Asset 用例：注册表 CRUD 与 Alert §9.1 标签匹配。
package application

import (
	"context"
	"sort"
	"strings"

	"github.com/734965549/aiops/internal/asset/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/google/uuid"
)

// Actor 操作者。
type Actor struct {
	UserID      string
	DisplayName string
}

// AssetService 管理应用与资源注册表。
type AssetService struct {
	apps           domain.ApplicationRepository
	resources      domain.ResourceRepository
	relations      domain.ResourceRelationRepository
	rules          domain.MatchRuleRepository
	refChecker     ApplicationReferenceChecker
	deleteExecutor ApplicationDeleteExecutor
	audit          AuditRecorder
	// authz / accountScopes 用于 AI 资源读取与发现的对象级数据范围校验；nil 时相关能力 fail-closed。
	authz         AuthorizationPort
	accountScopes AccountScopePort
	// metricsQuery 资源指标查询端口（批次 W7b，可选——nil 时指标端点 503 降级）。
	metricsQuery ResourceMetricsQueryPort
	// logsQuery/logsAccounts 资源日志查询端口（批次 W7d，可选——nil 时日志端点 503 降级）。
	logsQuery    ResourceLogsQueryPort
	logsAccounts LogsAccountPort
}

// SetMetricsQueryPort 注入资源指标查询端口（装配层可选依赖）。
func (s *AssetService) SetMetricsQueryPort(port ResourceMetricsQueryPort) {
	s.metricsQuery = port
}

// SetLogsQueryPorts 注入资源日志查询端口对（装配层可选依赖）。
func (s *AssetService) SetLogsQueryPorts(query ResourceLogsQueryPort, accounts LogsAccountPort) {
	s.logsQuery = query
	s.logsAccounts = accounts
}

// NewAssetService 构造资产管理服务。
// deleteExecutor 用于 DeleteApplication 单事务删除；refChecker 在无 executor 时回退使用。
func NewAssetService(apps domain.ApplicationRepository, resources domain.ResourceRepository, rules domain.MatchRuleRepository, refChecker ApplicationReferenceChecker, deleteExecutor ApplicationDeleteExecutor, audit AuditRecorder, relations domain.ResourceRelationRepository) *AssetService {
	if audit == nil {
		audit = NoopAuditRecorder{}
	}
	return &AssetService{
		apps: apps, resources: resources, rules: rules, relations: relations,
		refChecker: refChecker, deleteExecutor: deleteExecutor, audit: audit,
	}
}

type CreateApplicationInput struct {
	ID                        string
	Name                      string
	Environment               string
	Namespace                 string
	BusinessLine              string
	Cluster                   string
	Description               string
	ObservabilityServiceNames []string
}

type CreateResourceInput struct {
	ID            string
	ApplicationID string
	Name          string
	ResourceType  string
	Namespace     string
	Pod           string
	Node          string
	Instance      string
}

type UpdateApplicationInput struct {
	Name                      string
	Environment               string
	Namespace                 string
	BusinessLine              string
	Cluster                   string
	Description               string
	ObservabilityServiceNames []string
}

type UpdateResourceInput struct {
	Name         string
	ResourceType string
	Namespace    string
	Pod          string
	Node         string
	Instance     string
}

const (
	assetDefaultPage     = 1
	assetDefaultPageSize = 20
	assetMaxPageSize     = 100
)

// ListApplicationsQuery 应用列表分页查询参数（page 从 1 开始，PageSize 默认 20、最大 100）。
// BusinessLine/Environment/Cluster 全局维度过滤（adr-global-context-switcher）；空不下发。
type ListApplicationsQuery struct {
	Page         int
	PageSize     int
	BusinessLine string
	Environment  string
	Cluster      string
}

// ListResourcesQuery 资源列表分页查询参数（page 从 1 开始，PageSize 默认 20、最大 100）。
// 排序与筛选参数原样下传，由持久层做字段白名单与 SQL 转义。
type ListResourcesQuery struct {
	Page              int
	PageSize          int
	CloudResourceType string
	Region            string
	SyncStatus        string
	Keyword           string
	Source            string
	SortBy            string
	SortOrder         string
}

type ApplicationDTO struct {
	ID                        string   `json:"id"`
	Name                      string   `json:"name"`
	Environment               string   `json:"environment,omitempty"`
	Namespace                 string   `json:"namespace,omitempty"`
	BusinessLine              string   `json:"business_line,omitempty"`
	Cluster                   string   `json:"cluster,omitempty"`
	Description               string   `json:"description,omitempty"`
	ObservabilityServiceNames []string `json:"observability_service_names,omitempty"`
	UnverifiedServiceNames    []string `json:"unverified_service_names,omitempty"`
	Origin                    string   `json:"origin,omitempty"`
	CreatedAt                 int64    `json:"created_at"`
	UpdatedAt                 int64    `json:"updated_at"`
}

// ResourceFilterOptionsDTO 资源筛选字典。前端只把它当候选值，最终过滤仍走服务端精确匹配。
type ResourceFilterOptionsDTO struct {
	CloudResourceTypes []string `json:"cloud_resource_types"`
	Regions            []string `json:"regions"`
}

type ResourceDTO struct {
	ID                   string            `json:"id"`
	ApplicationID        string            `json:"application_id"`
	Name                 string            `json:"name,omitempty"`
	ResourceType         string            `json:"resource_type,omitempty"`
	Namespace            string            `json:"namespace,omitempty"`
	Pod                  string            `json:"pod,omitempty"`
	Node                 string            `json:"node,omitempty"`
	Instance             string            `json:"instance,omitempty"`
	Source               string            `json:"source,omitempty"`
	Verified             bool              `json:"verified"`
	VerificationSource   string            `json:"verification_source,omitempty"`
	RelationCount        int64             `json:"relation_count"`
	IntegrationAccountID string            `json:"integration_account_id,omitempty"`
	CloudResourceID      string            `json:"cloud_resource_id,omitempty"`
	CloudResourceType    string            `json:"cloud_resource_type,omitempty"`
	Region               string            `json:"region,omitempty"`
	SyncStatus           string            `json:"sync_status,omitempty"`
	LastSyncedAt         int64             `json:"last_synced_at,omitempty"`
	SyncBatchID          string            `json:"sync_batch_id,omitempty"`
	Labels               map[string]string `json:"labels"`
	CreatedAt            int64             `json:"created_at"`
	UpdatedAt            int64             `json:"updated_at"`
}

func (s *AssetService) ListApplications(ctx context.Context, q ListApplicationsQuery) ([]ApplicationDTO, int64, error) {
	if s == nil || s.apps == nil {
		return nil, 0, apperr.New(apperr.CodeUnavailable, "asset service is not enabled")
	}
	page, pageSize := normalizeAssetPage(q.Page, q.PageSize)
	rows, total, err := s.apps.ListPaged(ctx, domain.ApplicationFilter{
		BusinessLine: strings.TrimSpace(q.BusinessLine),
		Environment:  strings.TrimSpace(q.Environment),
		Cluster:      strings.TrimSpace(q.Cluster),
		Limit:        pageSize,
		Offset:       (page - 1) * pageSize,
	})
	if err != nil {
		return nil, 0, wrapAssetError(err, "list applications failed")
	}
	out := make([]ApplicationDTO, 0, len(rows))
	for _, row := range rows {
		out = append(out, toApplicationDTO(row))
	}
	return out, total, nil
}

// DimensionOptionsDTO 全局维度字典（adr-global-context-switcher 决策 1.1）：
// 从已登记应用 distinct 派生，顶栏切换器的候选值来源。空字符串值不下发。
// 注意 v1 诚实边界：只含应用锚点上出现过的值，告警 ingestion label 中
// 独有的 environment/business_line 不在字典内（契约如实登记）。
type DimensionOptionsDTO struct {
	BusinessLines []string `json:"business_lines"`
	Environments  []string `json:"environments"`
	Clusters      []string `json:"clusters"`
}

// DimensionOptions 从应用注册表派生维度字典（CMDB 量级为数十至数百，List 全量内存 distinct 诚实且足够）。
func (s *AssetService) DimensionOptions(ctx context.Context) (*DimensionOptionsDTO, error) {
	if s == nil || s.apps == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "asset service is not enabled")
	}
	apps, err := s.apps.List(ctx)
	if err != nil {
		return nil, wrapAssetError(err, "list applications failed")
	}
	lines := map[string]struct{}{}
	envs := map[string]struct{}{}
	clusters := map[string]struct{}{}
	for _, app := range apps {
		if v := strings.TrimSpace(app.BusinessLine); v != "" {
			lines[v] = struct{}{}
		}
		if v := strings.TrimSpace(app.Environment); v != "" {
			envs[v] = struct{}{}
		}
		if v := strings.TrimSpace(app.Cluster); v != "" {
			clusters[v] = struct{}{}
		}
	}
	return &DimensionOptionsDTO{
		BusinessLines: sortedKeys(lines),
		Environments:  sortedKeys(envs),
		Clusters:      sortedKeys(clusters),
	}, nil
}

func sortedKeys(set map[string]struct{}) []string {
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// GetApplication 按业务 ID 查询应用详情（批次 W1d，契约 §5.5.4 收口）：
// 详情与列表项同构，下拉回显/跨页定位不再依赖"当前页恰好包含目标"。
func (s *AssetService) GetApplication(ctx context.Context, id string) (*ApplicationDTO, error) {
	if s == nil || s.apps == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "asset service is not enabled")
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, apperr.New(apperr.CodeInvalidArgument, "id is required")
	}
	app, err := s.apps.GetByID(ctx, id)
	if err != nil {
		return nil, wrapAssetError(err, "load application failed")
	}
	dto := toApplicationDTO(*app)
	return &dto, nil
}

func (s *AssetService) CreateApplication(ctx context.Context, actor Actor, in CreateApplicationInput) (*ApplicationDTO, error) {
	if s == nil || s.apps == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "asset service is not enabled")
	}
	id := strings.TrimSpace(in.ID)
	if id == "" {
		id = uuid.NewString()
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return nil, apperr.New(apperr.CodeInvalidArgument, "name is required")
	}
	serviceNames, err := validateObservabilityServiceNames(in.ObservabilityServiceNames)
	if err != nil {
		return nil, err
	}
	app := &domain.Application{
		ID:                        id,
		Name:                      name,
		Environment:               strings.TrimSpace(in.Environment),
		Namespace:                 strings.TrimSpace(in.Namespace),
		BusinessLine:              strings.TrimSpace(in.BusinessLine),
		Cluster:                   strings.TrimSpace(in.Cluster),
		Description:               strings.TrimSpace(in.Description),
		ObservabilityServiceNames: serviceNames,
		Origin:                    domain.ApplicationOriginManual,
	}
	if err := s.apps.Create(ctx, app); err != nil {
		return nil, wrapAssetError(err, "create application failed")
	}
	s.recordAudit(ctx, "application", app.ID, actor.UserID, AuditCreateApplication, map[string]any{
		"name": app.Name, "environment": app.Environment, "result": "success",
	})
	dto := toApplicationDTO(*app)
	return &dto, nil
}

func (s *AssetService) UpdateApplication(ctx context.Context, id string, actor Actor, in UpdateApplicationInput) (*ApplicationDTO, error) {
	if s == nil || s.apps == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "asset service is not enabled")
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, apperr.New(apperr.CodeInvalidArgument, "id is required")
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return nil, apperr.New(apperr.CodeInvalidArgument, "name is required")
	}
	app, err := s.apps.GetByID(ctx, id)
	if err != nil {
		return nil, wrapAssetError(err, "load application failed")
	}
	serviceNames, err := validateObservabilityServiceNames(in.ObservabilityServiceNames)
	if err != nil {
		return nil, err
	}
	app.Name = name
	app.Environment = strings.TrimSpace(in.Environment)
	app.Namespace = strings.TrimSpace(in.Namespace)
	app.BusinessLine = strings.TrimSpace(in.BusinessLine)
	app.Cluster = strings.TrimSpace(in.Cluster)
	app.Description = strings.TrimSpace(in.Description)
	app.ObservabilityServiceNames = serviceNames
	if err := s.apps.Update(ctx, app); err != nil {
		return nil, wrapAssetError(err, "update application failed")
	}
	s.recordAudit(ctx, "application", app.ID, actor.UserID, AuditUpdateApplication, map[string]any{
		"name": app.Name, "environment": app.Environment, "result": "success",
	})
	dto := toApplicationDTO(*app)
	return &dto, nil
}

func (s *AssetService) DeleteApplication(ctx context.Context, id string, actor Actor) error {
	if s == nil || s.apps == nil || s.resources == nil {
		return apperr.New(apperr.CodeUnavailable, "asset service is not enabled")
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return apperr.New(apperr.CodeInvalidArgument, "id is required")
	}
	if s.deleteExecutor != nil {
		if err := s.deleteExecutor.DeleteApplicationAtomic(ctx, id); err != nil {
			return wrapAssetError(err, "delete application failed")
		}
		s.recordAudit(ctx, "application", id, actor.UserID, AuditDeleteApplication, map[string]any{"result": "success"})
		return nil
	}
	return s.deleteApplicationLegacy(ctx, id, actor)
}

func (s *AssetService) deleteApplicationLegacy(ctx context.Context, id string, actor Actor) error {
	if _, err := s.apps.GetByID(ctx, id); err != nil {
		return wrapAssetError(err, "load application failed")
	}
	n, err := s.resources.CountByApplicationID(ctx, id)
	if err != nil {
		return wrapAssetError(err, "count application resources failed")
	}
	if n > 0 {
		return apperr.Newf(apperr.CodeFailedPrecondition, "应用下存在 %d 个资源，请先删除资源或使用级联删除", n)
	}
	if s.rules != nil {
		rn, err := s.rules.CountByApplicationID(ctx, id)
		if err != nil {
			return wrapAssetError(err, "count application match rules failed")
		}
		if rn > 0 {
			return apperr.Newf(apperr.CodeFailedPrecondition, "应用下存在 %d 条匹配规则，请先删除这些规则或使用级联删除", rn)
		}
	}
	if s.refChecker != nil {
		// 与 executor 路径语义一致：告警/巡检策略不阻塞删除，解除关联并移出 scope。
		if _, err := s.refChecker.DetachAllAlertReferences(ctx, id); err != nil {
			return wrapAssetError(err, "detach alert references failed")
		}
		if _, err := s.refChecker.ScrubInspectionPolicyScopes(ctx, id); err != nil {
			return wrapAssetError(err, "scrub inspection policy scopes failed")
		}
	}
	if err := s.apps.Delete(ctx, id); err != nil {
		return wrapAssetError(err, "delete application failed")
	}
	s.recordAudit(ctx, "application", id, actor.UserID, AuditDeleteApplication, map[string]any{"result": "success"})
	return nil
}

func (s *AssetService) ListResources(ctx context.Context, applicationID string, q ListResourcesQuery) ([]ResourceDTO, int64, error) {
	if s == nil || s.resources == nil {
		return nil, 0, apperr.New(apperr.CodeUnavailable, "asset service is not enabled")
	}
	applicationID = strings.TrimSpace(applicationID)
	if applicationID == "" {
		return nil, 0, apperr.New(apperr.CodeInvalidArgument, "application_id is required")
	}
	page, pageSize := normalizeAssetPage(q.Page, q.PageSize)
	rows, total, err := s.resources.ListByApplicationIDPaged(ctx, applicationID, domain.ResourceFilter{
		CloudResourceType: strings.TrimSpace(q.CloudResourceType),
		Region:            strings.TrimSpace(q.Region),
		SyncStatus:        strings.TrimSpace(q.SyncStatus),
		Keyword:           strings.TrimSpace(q.Keyword),
		Source:            strings.TrimSpace(q.Source),
		SortBy:            strings.TrimSpace(q.SortBy),
		SortOrder:         strings.TrimSpace(q.SortOrder),
		Limit:             pageSize,
		Offset:            (page - 1) * pageSize,
	})
	if err != nil {
		return nil, 0, wrapAssetError(err, "list resources failed")
	}
	out := make([]ResourceDTO, 0, len(rows))
	for _, row := range rows {
		out = append(out, toResourceDTO(row))
	}
	s.populateRelationCounts(ctx, out)
	return out, total, nil
}

// populateRelationCounts 批量统计当前页资源的关系数；失败时降级为 0，不阻断列表。
func (s *AssetService) populateRelationCounts(ctx context.Context, rows []ResourceDTO) {
	if s.relations == nil || len(rows) == 0 {
		return
	}
	ids := make([]string, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.ID)
	}
	relations, err := s.relations.ListByResourceIDs(ctx, ids)
	if err != nil {
		return
	}
	counts := map[string]int64{}
	for _, rel := range relations {
		counts[rel.SourceResourceID]++
		if rel.TargetResourceID != rel.SourceResourceID {
			counts[rel.TargetResourceID]++
		}
	}
	for i := range rows {
		rows[i].RelationCount = counts[rows[i].ID]
	}
}

// ListResourceFilterOptions 返回当前应用下可选的云类型/Region 字典。
func (s *AssetService) ListResourceFilterOptions(ctx context.Context, applicationID string) (*ResourceFilterOptionsDTO, error) {
	if s == nil || s.resources == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "asset service is not enabled")
	}
	applicationID = strings.TrimSpace(applicationID)
	if applicationID == "" {
		return nil, apperr.New(apperr.CodeInvalidArgument, "application_id is required")
	}
	opts, err := s.resources.ListFilterOptions(ctx, applicationID)
	if err != nil {
		return nil, wrapAssetError(err, "list resource filter options failed")
	}
	if opts.CloudResourceTypes == nil {
		opts.CloudResourceTypes = []string{}
	}
	if opts.Regions == nil {
		opts.Regions = []string{}
	}
	return &ResourceFilterOptionsDTO{
		CloudResourceTypes: opts.CloudResourceTypes,
		Regions:            opts.Regions,
	}, nil
}

// GetResource 按业务 ID 查询资源详情（批次 W1d）：relation_count 与列表口径一致
// （含双向计数），前端详情页无需为计数再发拓扑查询。
func (s *AssetService) GetResource(ctx context.Context, id string) (*ResourceDTO, error) {
	if s == nil || s.resources == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "asset service is not enabled")
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, apperr.New(apperr.CodeInvalidArgument, "id is required")
	}
	res, err := s.resources.GetByID(ctx, id)
	if err != nil {
		return nil, wrapAssetError(err, "load resource failed")
	}
	rows := []ResourceDTO{toResourceDTO(*res)}
	s.populateRelationCounts(ctx, rows)
	return &rows[0], nil
}

func (s *AssetService) CreateResource(ctx context.Context, actor Actor, in CreateResourceInput) (*ResourceDTO, error) {
	if s == nil || s.resources == nil || s.apps == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "asset service is not enabled")
	}
	appID := strings.TrimSpace(in.ApplicationID)
	if appID == "" {
		return nil, apperr.New(apperr.CodeInvalidArgument, "application_id is required")
	}
	exists, err := s.apps.ExistsByID(ctx, appID)
	if err != nil {
		return nil, wrapAssetError(err, "check application failed")
	}
	if !exists {
		return nil, apperr.New(apperr.CodeNotFound, "application not found")
	}
	id := strings.TrimSpace(in.ID)
	if id == "" {
		id = uuid.NewString()
	}
	res := &domain.Resource{
		ID:            id,
		ApplicationID: appID,
		Name:          strings.TrimSpace(in.Name),
		ResourceType:  strings.TrimSpace(in.ResourceType),
		Namespace:     strings.TrimSpace(in.Namespace),
		Pod:           strings.TrimSpace(in.Pod),
		Node:          strings.TrimSpace(in.Node),
		Instance:      strings.TrimSpace(in.Instance),
		// 手工登记即人工作证；身份登记产物的未验证语义由登记事务显式覆盖。
		Verified:           true,
		VerificationSource: domain.VerificationSourceManual,
	}
	if err := s.resources.Create(ctx, res); err != nil {
		return nil, wrapAssetError(err, "create resource failed")
	}
	s.recordAudit(ctx, "resource", res.ID, actor.UserID, AuditCreateResource, map[string]any{
		"application_id": res.ApplicationID, "name": res.Name,
		"resource_type": res.ResourceType, "result": "success",
	})
	dto := toResourceDTO(*res)
	return &dto, nil
}

func (s *AssetService) UpdateResource(ctx context.Context, id string, actor Actor, in UpdateResourceInput) (*ResourceDTO, error) {
	if s == nil || s.resources == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "asset service is not enabled")
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, apperr.New(apperr.CodeInvalidArgument, "id is required")
	}
	res, err := s.resources.GetByID(ctx, id)
	if err != nil {
		return nil, wrapAssetError(err, "load resource failed")
	}
	res.Name = strings.TrimSpace(in.Name)
	res.ResourceType = strings.TrimSpace(in.ResourceType)
	res.Namespace = strings.TrimSpace(in.Namespace)
	res.Pod = strings.TrimSpace(in.Pod)
	res.Node = strings.TrimSpace(in.Node)
	res.Instance = strings.TrimSpace(in.Instance)
	if err := s.resources.Update(ctx, res); err != nil {
		return nil, wrapAssetError(err, "update resource failed")
	}
	s.recordAudit(ctx, "resource", res.ID, actor.UserID, AuditUpdateResource, map[string]any{
		"application_id": res.ApplicationID, "name": res.Name, "result": "success",
	})
	dto := toResourceDTO(*res)
	return &dto, nil
}

func (s *AssetService) DeleteResource(ctx context.Context, id string, actor Actor) error {
	if s == nil || s.resources == nil {
		return apperr.New(apperr.CodeUnavailable, "asset service is not enabled")
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return apperr.New(apperr.CodeInvalidArgument, "id is required")
	}
	res, err := s.resources.GetByID(ctx, id)
	if err != nil {
		return wrapAssetError(err, "load resource failed")
	}
	if s.relations != nil {
		count, err := s.relations.CountByResourceID(ctx, id)
		if err != nil {
			return wrapAssetError(err, "count resource relations failed")
		}
		if count > 0 {
			return apperr.Newf(apperr.CodeFailedPrecondition, "资源「%s」存在 %d 条拓扑关系，请先在删除向导中查看并处理这些关系", res.Name, count)
		}
	}
	if s.rules != nil {
		rn, err := s.rules.CountByResourceID(ctx, id)
		if err != nil {
			return wrapAssetError(err, "count resource match rules failed")
		}
		if rn > 0 {
			return apperr.Newf(apperr.CodeFailedPrecondition, "资源存在 %d 条匹配规则，请先删除这些规则", rn)
		}
	}
	if err := s.resources.Delete(ctx, id); err != nil {
		return wrapAssetError(err, "delete resource failed")
	}
	s.recordAudit(ctx, "resource", id, actor.UserID, AuditDeleteResource, map[string]any{"result": "success"})
	return nil
}

func (s *AssetService) recordAudit(ctx context.Context, resourceType, resourceID, userID string, action AuditAction, payload map[string]any) {
	if s == nil || s.audit == nil {
		return
	}
	if payload == nil {
		payload = map[string]any{}
	}
	_ = s.audit.Record(ctx, AuditRecord{
		ResourceType: resourceType,
		ResourceID:   resourceID,
		Action:       action,
		UserID:       userID,
		Payload:      payload,
	})
}

func normalizeAssetPage(page, pageSize int) (int, int) {
	if page <= 0 {
		page = assetDefaultPage
	}
	if pageSize <= 0 {
		pageSize = assetDefaultPageSize
	}
	if pageSize > assetMaxPageSize {
		pageSize = assetMaxPageSize
	}
	return page, pageSize
}

func wrapAssetError(err error, op string) error {
	if err == nil {
		return nil
	}
	mapped := apperr.MapSentinels(err, "asset operation failed",
		apperr.Sentinel{Err: domain.ErrNotFound, Code: apperr.CodeNotFound},
		apperr.Sentinel{Err: domain.ErrAlreadyExists, Code: apperr.CodeAlreadyExists},
		apperr.Sentinel{Err: domain.ErrHasResources, Code: apperr.CodeFailedPrecondition},
		apperr.Sentinel{Err: domain.ErrHasMatchRules, Code: apperr.CodeFailedPrecondition},
	)
	if apperr.FromError(mapped).Code != apperr.CodeInternal {
		return mapped
	}
	return apperr.Wrap(err, apperr.CodeInternal, op)
}

func toApplicationDTO(a domain.Application) ApplicationDTO {
	return ApplicationDTO{
		ID:                        a.ID,
		Name:                      a.Name,
		Environment:               a.Environment,
		Namespace:                 a.Namespace,
		BusinessLine:              a.BusinessLine,
		Cluster:                   a.Cluster,
		Description:               a.Description,
		ObservabilityServiceNames: append([]string(nil), a.ObservabilityServiceNames...),
		UnverifiedServiceNames:    append([]string(nil), a.UnverifiedServiceNames...),
		Origin:                    a.Origin,
		CreatedAt:                 a.CreatedAt.Unix(),
		UpdatedAt:                 a.UpdatedAt.Unix(),
	}
}

func validateObservabilityServiceNames(values []string) ([]string, error) {
	if len(values) > 20 {
		return nil, apperr.New(apperr.CodeInvalidArgument, "observability_service_names supports at most 20 entries")
	}
	normalized := domain.NormalizeObservabilityServiceNames(values)
	for _, value := range normalized {
		if !domain.ValidObservabilityServiceName(value) {
			return nil, apperr.New(apperr.CodeInvalidArgument, "observability service name is empty or too long")
		}
	}
	return normalized, nil
}

func toResourceDTO(r domain.Resource) ResourceDTO {
	dto := ResourceDTO{
		ID:                   r.ID,
		ApplicationID:        r.ApplicationID,
		Name:                 r.Name,
		ResourceType:         r.ResourceType,
		Namespace:            r.Namespace,
		Pod:                  r.Pod,
		Node:                 r.Node,
		Instance:             r.Instance,
		Source:               r.Source,
		Verified:             r.Verified,
		VerificationSource:   r.VerificationSource,
		IntegrationAccountID: r.IntegrationAccountID,
		CloudResourceID:      r.CloudResourceID,
		CloudResourceType:    r.CloudResourceType,
		Region:               r.Region,
		SyncStatus:           r.SyncStatus,
		SyncBatchID:          r.SyncBatchID,
		Labels:               ensureResourceLabels(r.Labels),
		CreatedAt:            r.CreatedAt.Unix(),
		UpdatedAt:            r.UpdatedAt.Unix(),
	}
	if r.LastSyncedAt != nil {
		dto.LastSyncedAt = r.LastSyncedAt.Unix()
	}
	if dto.Source == "" {
		dto.Source = domain.ResourceSourceManual
	}
	return dto
}

func ensureResourceLabels(labels map[string]string) map[string]string {
	if labels == nil {
		return map[string]string{}
	}
	return labels
}

func labelValue(labels map[string]string, key string) string {
	if len(labels) == 0 {
		return ""
	}
	return strings.TrimSpace(labels[key])
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
