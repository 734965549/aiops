package application

import (
	"context"
	"errors"
	"path"
	"strings"

	"github.com/734965549/aiops/internal/asset/domain"
)

// MatchInput Alert 接入时用于匹配 application_id / resource_id 的标签快照。
type MatchInput struct {
	SourceType      string
	ApplicationName string
	ResourceName    string
	ResourceType    string
	Environment     string
	Labels          map[string]string
}

// MatchResult 匹配结果；未匹配时 ID 为空，Alert 仍保存告警。
// Name 字段是写入告警快照用的显示名，不参与匹配键。
type MatchResult struct {
	ApplicationID   string
	ResourceID      string
	ApplicationName string
	ResourceName    string
}

// MatcherService 按用户配置规则与 §9.1 默认规则匹配已注册应用与资源。
type MatcherService struct {
	apps      domain.ApplicationRepository
	resources domain.ResourceRepository
	rules     domain.MatchRuleRepository
	relations domain.ResourceRelationRepository
}

// NewMatcherService 构造匹配服务。relations 为可选依赖；传入后云资源告警可通过
// CMDB 手工 depends_on 反向边推断业务应用归属。
func NewMatcherService(apps domain.ApplicationRepository, resources domain.ResourceRepository, rules domain.MatchRuleRepository, relations ...domain.ResourceRelationRepository) *MatcherService {
	svc := &MatcherService{apps: apps, resources: resources, rules: rules}
	if len(relations) > 0 {
		svc.relations = relations[0]
	}
	return svc
}

// Match 尝试将告警标签关联到 Asset 注册表；失败返回空结果，不报错。
func (s *MatcherService) Match(ctx context.Context, in MatchInput) (MatchResult, error) {
	if s == nil || s.apps == nil {
		return MatchResult{}, nil
	}
	out, matchedByRule := s.matchByRules(ctx, in)
	if !matchedByRule {
		var err error
		out, err = s.matchDefault(ctx, in)
		if err != nil {
			return MatchResult{}, err
		}
	}
	// 云资源坐标是精确事实，不与 application_name 默认匹配冲突：
	// 默认匹配已命中的应用优先；云资源只补齐准确 resource_id，并在应用仍未知时
	// 通过唯一反向 depends_on 推断业务应用。
	if cloud := s.matchCloudResource(ctx, in); cloud.ResourceID != "" {
		if out.ResourceID == "" {
			out.ResourceID = cloud.ResourceID
			out.ResourceName = cloud.ResourceName
		}
		if out.ApplicationID == "" {
			out.ApplicationID = cloud.ApplicationID
			out.ApplicationName = cloud.ApplicationName
		}
	}
	return out, nil
}

func (s *MatcherService) matchByRules(ctx context.Context, in MatchInput) (MatchResult, bool) {
	if s == nil || s.rules == nil {
		return MatchResult{}, false
	}
	rows, err := s.rules.ListEnabledByPriority(ctx)
	if err != nil || len(rows) == 0 {
		return MatchResult{}, false
	}
	sourceType := strings.TrimSpace(in.SourceType)
	for _, rule := range rows {
		if !ruleMatchesSource(rule, sourceType) {
			continue
		}
		labelVal := labelValue(in.Labels, rule.LabelKey)
		if labelVal == "" || !matchLabelPattern(rule.LabelValuePattern, labelVal) {
			continue
		}
		out := MatchResult{ApplicationID: rule.ApplicationID}
		if app, err := s.apps.GetByID(ctx, rule.ApplicationID); err == nil && app != nil {
			out.ApplicationName = app.Name
		}
		if rule.TargetType == domain.TargetResource && strings.TrimSpace(rule.ResourceID) != "" {
			out.ResourceID = rule.ResourceID
			if s.resources != nil {
				if resource, err := s.resources.GetByID(ctx, rule.ResourceID); err == nil && resource != nil {
					out.ResourceName = resource.Name
				}
			}
		}
		return out, true
	}
	return MatchResult{}, false
}

func (s *MatcherService) matchDefault(ctx context.Context, in MatchInput) (MatchResult, error) {
	appName := firstNonEmpty(
		in.ApplicationName,
		labelValue(in.Labels, "service"),
		labelValue(in.Labels, "app"),
		labelValue(in.Labels, "application"),
	)
	if appName == "" {
		return MatchResult{}, nil
	}
	app, err := s.apps.FindByNameEnv(ctx, appName, in.Environment)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return MatchResult{}, nil
		}
		return MatchResult{}, wrapAssetError(err, "match application failed")
	}
	out := MatchResult{ApplicationID: app.ID, ApplicationName: app.Name}
	if s.resources == nil {
		return out, nil
	}
	res, err := s.resources.FindBestMatch(ctx, domain.ResourceMatchQuery{
		ApplicationID: app.ID,
		Name:          in.ResourceName,
		ResourceType:  in.ResourceType,
		Namespace:     labelValue(in.Labels, "namespace"),
		Pod:           labelValue(in.Labels, "pod"),
		Node:          labelValue(in.Labels, "node"),
		Instance:      firstNonEmpty(labelValue(in.Labels, "instance"), in.ResourceName),
	})
	if err == nil && res != nil {
		out.ResourceID = res.ID
		out.ResourceName = res.Name
	}
	return out, nil
}

// matchCloudResource 用 CES/云告警标签中的稳定坐标精确解析 CMDB 云同步资源。
// cloud_resource_id/account_id 必填；region 出现时必须精确匹配。resource_type 只用于
// 同账号同 region 出现 ID 冲突时收窄候选，因为 CES namespace 类型可能比 CMDB 维度类型粗。
// 多候选或无候选都返回空，绝不默认第一条。
func (s *MatcherService) matchCloudResource(ctx context.Context, in MatchInput) MatchResult {
	if s == nil || s.resources == nil {
		return MatchResult{}
	}
	cloudID := strings.TrimSpace(labelValue(in.Labels, "cloud_resource_id"))
	accountID := strings.TrimSpace(labelValue(in.Labels, "account_id"))
	if cloudID == "" || accountID == "" {
		return MatchResult{}
	}
	rows, err := s.resources.ListByCloudResourceID(ctx, cloudID)
	if err != nil {
		return MatchResult{}
	}
	if len(rows) == 0 {
		if labelKey := cloudResourceLabelFallbackKey(in); labelKey != "" {
			rows, err = s.resources.ListActiveByCloudLabel(ctx, labelKey, cloudID)
			if err != nil {
				return MatchResult{}
			}
		}
	}
	if len(rows) == 0 {
		return MatchResult{}
	}
	region := strings.TrimSpace(labelValue(in.Labels, "region"))
	resourceType := strings.ToLower(strings.TrimSpace(firstNonEmpty(in.ResourceType, labelValue(in.Labels, "resource_type"))))
	matches := make([]domain.Resource, 0, len(rows))
	for _, row := range rows {
		if row.IntegrationAccountID != accountID {
			continue
		}
		if region != "" && row.Region != region {
			continue
		}
		matches = append(matches, row)
	}
	// SYS.VPC 这类 namespace 在 CMDB 中会按维度细分为 eip/subnet/vpc 等类型；
	// 类型只在 ID 冲突时作为收窄条件。唯一候选即使类型比告警粒度更细，也接受
	// cloud_resource_id+account+region 这个更强的稳定坐标。
	if len(matches) > 1 && resourceType != "" {
		typed := make([]domain.Resource, 0, len(matches))
		for _, row := range matches {
			if strings.EqualFold(strings.TrimSpace(row.CloudResourceType), resourceType) {
				typed = append(typed, row)
			}
		}
		if len(typed) > 0 {
			matches = typed
		}
	}
	if len(matches) != 1 {
		return MatchResult{}
	}
	resource := matches[0]
	out := MatchResult{ResourceID: resource.ID, ResourceName: resource.Name}
	if app := s.resolveCloudResourceApplication(ctx, resource); app != nil {
		out.ApplicationID = app.ID
		out.ApplicationName = app.Name
	}
	return out
}

// cloudResourceLabelFallbackKey 返回 cloud_resource_id 直查未命中时可按 labels
// 稳定键兜底查询的键名。CES SYS.EVS 事件告警的 cloud_resource_id 是卷 volume_id，
// 而 CMDB 云同步行以卷名/磁盘名作为 cloud_resource_id，volume_id 保存在
// labels.volume_id——两者口径不同，需按标签键精确兜底且只接受 active 行。
func cloudResourceLabelFallbackKey(in MatchInput) string {
	resourceType := strings.ToLower(strings.TrimSpace(firstNonEmpty(in.ResourceType, labelValue(in.Labels, "resource_type"))))
	if resourceType != "evs" {
		return ""
	}
	return "volume_id"
}

// resolveCloudResourceApplication 推断云资源的业务应用归属。
// 优先使用资源自身的非 cloud-* 应用；云同步资源通常挂在账号容器应用下，此时只沿
// target=该资源 的 depends_on 反向边找上游业务应用。全部上游必须收敛到同一个
// 非 cloud-* 应用才可归属；多个业务应用共享 RDS 时不猜测。
// adr-cmdb-trust-provenance 决策 3：只有 ≥T3 的边（人工确认 T4 / 基础设施观测 T3）
// 参与权威归属；AI 自动产物与名称类证据（T1/T2）不得写入告警权威应用字段。
func (s *MatcherService) resolveCloudResourceApplication(ctx context.Context, resource domain.Resource) *domain.Application {
	if s == nil || s.apps == nil {
		return nil
	}
	if resource.ApplicationID != "" && !strings.HasPrefix(resource.ApplicationID, "cloud-") {
		if app, err := s.apps.GetByID(ctx, resource.ApplicationID); err == nil && app != nil && !strings.HasPrefix(app.ID, "cloud-") {
			return app
		}
	}
	if s.relations == nil {
		return nil
	}
	relations, err := s.relations.ListByResourceIDs(ctx, []string{resource.ID})
	if err != nil || len(relations) == 0 {
		return nil
	}
	seenSource := map[string]bool{}
	appIDs := map[string]bool{}
	orderedAppIDs := []string{}
	for _, rel := range relations {
		if rel.RelationType != domain.RelationDependsOn || rel.TargetResourceID != resource.ID || seenSource[rel.SourceResourceID] {
			continue
		}
		if !domain.TrustAtLeast(effectiveRelationTrustLevel(rel), domain.TrustT3) {
			continue
		}
		seenSource[rel.SourceResourceID] = true
		source, loadErr := s.resources.GetByID(ctx, rel.SourceResourceID)
		if loadErr != nil || source == nil {
			continue
		}
		appID := strings.TrimSpace(source.ApplicationID)
		if appID == "" || strings.HasPrefix(appID, "cloud-") || appIDs[appID] {
			continue
		}
		appIDs[appID] = true
		orderedAppIDs = append(orderedAppIDs, appID)
	}
	if len(orderedAppIDs) != 1 {
		return nil
	}
	app, err := s.apps.GetByID(ctx, orderedAppIDs[0])
	if err != nil || app == nil || strings.HasPrefix(app.ID, "cloud-") {
		return nil
	}
	return app
}

func ruleMatchesSource(rule domain.MatchRule, sourceType string) bool {
	if rule.SourceType == domain.MatchSourceAll || string(rule.SourceType) == "" {
		return true
	}
	return strings.EqualFold(string(rule.SourceType), sourceType)
}

func matchLabelPattern(pattern, value string) bool {
	pattern = strings.TrimSpace(pattern)
	value = strings.TrimSpace(value)
	if pattern == "" || value == "" {
		return false
	}
	if pattern == "*" {
		return true
	}
	matched, err := path.Match(pattern, value)
	return err == nil && matched
}

// effectiveRelationTrustLevel 归一化关系可信度：空/非法级别按 origin 推导，
// 与持久层 normalizeRelationTrustLevel 口径一致，保证测试内存构造与库内数据行为相同。
func effectiveRelationTrustLevel(rel domain.ResourceRelation) string {
	if domain.IsTrustLevel(rel.TrustLevel) {
		return rel.TrustLevel
	}
	return domain.DefaultTrustForRelationOrigin(rel.Origin)
}

// CandidateApplication 是 T1/T2 边推导的候选归属（adr-cmdb-trust-provenance 决策 3）：
// 只用于告警详情"归属待确认"展示，绝不写入告警权威应用字段。
type CandidateApplication struct {
	ApplicationID   string
	ApplicationName string
	TrustLevel      string // 产生该候选的最高边级别（T1 或 T2）
}

// ResolveCandidateApplication 沿 target=该资源 的 T1/T2 depends_on 反向边推导候选归属。
// 与权威归属同一收敛规则：全部低信任上游必须指向同一个非 cloud-* 应用，否则放弃不猜测；
// 资源已有权威归属（自身非 cloud 应用或 ≥T3 边可归属）时无候选语义，返回 nil。
func (s *MatcherService) ResolveCandidateApplication(ctx context.Context, resourceID string) *CandidateApplication {
	if s == nil || s.apps == nil || s.relations == nil || s.resources == nil {
		return nil
	}
	resource, err := s.resources.GetByID(ctx, strings.TrimSpace(resourceID))
	if err != nil || resource == nil {
		return nil
	}
	// 已有权威归属时不存在"候选"语义。
	if s.resolveCloudResourceApplication(ctx, *resource) != nil {
		return nil
	}
	relations, err := s.relations.ListByResourceIDs(ctx, []string{resource.ID})
	if err != nil || len(relations) == 0 {
		return nil
	}
	seenSource := map[string]bool{}
	appIDs := map[string]string{} // appID -> 最高边级别
	orderedAppIDs := []string{}
	trustRank := map[string]int{"T0": 0, "T1": 1, "T2": 2}
	for _, rel := range relations {
		if rel.RelationType != domain.RelationDependsOn || rel.TargetResourceID != resource.ID || seenSource[rel.SourceResourceID] {
			continue
		}
		level := effectiveRelationTrustLevel(rel)
		// 候选通道只看 T1/T2 边；≥T3 已在上面的权威归属中处理，T0 不构成任何归属线索。
		if level != domain.TrustT1 && level != domain.TrustT2 {
			continue
		}
		seenSource[rel.SourceResourceID] = true
		source, loadErr := s.resources.GetByID(ctx, rel.SourceResourceID)
		if loadErr != nil || source == nil {
			continue
		}
		appID := strings.TrimSpace(source.ApplicationID)
		if appID == "" || strings.HasPrefix(appID, "cloud-") {
			continue
		}
		if existing, ok := appIDs[appID]; !ok || trustRank[level] > trustRank[existing] {
			appIDs[appID] = level
		}
		if !containsString(orderedAppIDs, appID) {
			orderedAppIDs = append(orderedAppIDs, appID)
		}
	}
	// 与权威归属一致：多个业务应用共享资源时拒绝猜测。
	if len(orderedAppIDs) != 1 {
		return nil
	}
	app, err := s.apps.GetByID(ctx, orderedAppIDs[0])
	if err != nil || app == nil {
		return nil
	}
	return &CandidateApplication{ApplicationID: app.ID, ApplicationName: app.Name, TrustLevel: appIDs[orderedAppIDs[0]]}
}
