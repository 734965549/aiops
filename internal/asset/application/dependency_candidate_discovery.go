package application

import (
	"context"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/asset/domain"
)

// PostgresDependencySession 是候选发现所需的脱敏会话事实子集。
type PostgresDependencySession struct {
	AppName      string
	DatabaseName string
	// ClientSubnet 是已脱敏的客户端网段（如 10.51.12.0/24），仅用于身份定位提示。
	ClientSubnet string
}

// PostgresDependencyEvidenceInput 是一份已成功落库的 postgres_activity 快照。
type PostgresDependencyEvidenceInput struct {
	EvidenceID      string
	AccountID       string
	Region          string
	CloudResourceID string
	CollectedAt     int64
	Sessions        []PostgresDependencySession
}

type DependencyObservationResult struct {
	TargetResourceID         string
	CandidatesCreated        int
	CandidatesUpdated        int
	ServiceIdentitiesCreated int
	ServiceIdentitiesUpdated int
	Skipped                  int
}

type postgresSessionGroup struct {
	appName       string
	databaseNames []string
	sessionCount  int
	clientSubnets []string
}

type dependencySourceResolution struct {
	resource       domain.Resource
	sourceType     string
	baseConfidence string
}

// RecordPostgresEvidence 从已落库 PostgreSQL 现场证据生成/更新依赖候选。
// 无法精确解析是正常 skipped，不作为错误；只有 CMDB/仓储访问失败才返回 error。
func (s *DependencyCandidateService) RecordPostgresEvidence(ctx context.Context, input PostgresDependencyEvidenceInput) (*DependencyObservationResult, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	input.EvidenceID = strings.TrimSpace(input.EvidenceID)
	input.AccountID = strings.TrimSpace(input.AccountID)
	input.Region = strings.TrimSpace(input.Region)
	input.CloudResourceID = strings.TrimSpace(input.CloudResourceID)
	result := &DependencyObservationResult{}
	if input.EvidenceID == "" || input.AccountID == "" || input.Region == "" || input.CloudResourceID == "" {
		s.recordNegative(ctx, input, domain.ResolutionReasonEvidenceContextIncomplete, input.EvidenceID, "evidence missing account/region/cloud_resource_id context", observedAtNow(s, input))
		result.Skipped = len(input.Sessions)
		return result, nil
	}
	target, ok, err := s.resolvePostgresTargetResource(ctx, input)
	if err != nil || !ok {
		if err == nil {
			s.recordNegative(ctx, input, domain.ResolutionReasonTargetResourceNotFound, input.CloudResourceID, "target RDS has no unique active CMDB resource row", observedAtNow(s, input))
			result.Skipped = len(input.Sessions)
		}
		return result, err
	}
	result.TargetResourceID = target.ID
	groups := groupPostgresDependencySessions(input.Sessions)
	if len(groups) == 0 {
		return result, nil
	}
	apps, err := s.apps.List(ctx)
	if err != nil {
		return result, wrapAssetError(err, "list applications failed")
	}
	appNames := make([]string, 0, len(groups))
	for _, group := range groups {
		appNames = append(appNames, group.appName)
	}
	exactRows, err := s.resources.ListByExactNames(ctx, appNames)
	if err != nil {
		return result, wrapAssetError(err, "list exact named resources failed")
	}
	appByID := make(map[string]domain.Application, len(apps))
	for _, app := range apps {
		appByID[app.ID] = app
	}
	appResourceCache := map[string][]domain.Resource{}
	resourcesForApp := func(applicationID string) ([]domain.Resource, error) {
		if rows, ok := appResourceCache[applicationID]; ok {
			return rows, nil
		}
		rows, err := s.resources.ListByApplicationID(ctx, applicationID)
		if err != nil {
			return nil, err
		}
		appResourceCache[applicationID] = rows
		return rows, nil
	}
	var errs []error
	observedAt := time.Unix(input.CollectedAt, 0).UTC()
	if input.CollectedAt <= 0 {
		observedAt = s.now().UTC()
	}
	for _, group := range groups {
		resolution, reasonCode, resolveErr := resolvePostgresDependencySource(group.appName, apps, appByID, exactRows, resourcesForApp)
		if resolveErr != nil {
			errs = append(errs, resolveErr)
			continue
		}
		if resolution == nil || resolution.resource.ID == "" {
			// 批次 W9a：解析失败归因持久化（source_name_unresolved 同时生成身份候选——两机制互补：
			// 身份候选追踪"这个名字被观测到"，负样本统计"依赖解析为何失败"）。
			s.recordNegative(ctx, input, reasonCode, group.appName, "dependency source resolution failed", observedAt)
			result.Skipped++
			created, recorded, err := s.upsertServiceIdentityCandidate(ctx, group, target, input.EvidenceID, observedAt)
			if err != nil {
				errs = append(errs, err)
			} else if recorded && created {
				result.ServiceIdentitiesCreated++
			} else if recorded {
				result.ServiceIdentitiesUpdated++
			}
			continue
		}
		if resolution.resource.ID == target.ID {
			s.recordNegative(ctx, input, domain.ResolutionReasonSelfDependency, group.appName, "source resolved to the target resource itself", observedAt)
			result.Skipped++
			continue
		}
		exists, err := s.manualDependencyExists(ctx, resolution.resource.ID, target.ID)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if exists {
			result.Skipped++
			continue
		}
		ref := domain.DependencyEvidenceRef{
			EvidenceID: input.EvidenceID, EvidenceType: "postgres_activity", ObservedAt: observedAt.Unix(),
			ApplicationName: group.appName, DatabaseNames: append([]string(nil), group.databaseNames...),
			SessionCount: group.sessionCount,
		}
		created, err := s.upsertPostgresCandidate(ctx, resolution, target.ID, ref, observedAt)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if created {
			result.CandidatesCreated++
		} else {
			result.CandidatesUpdated++
		}
	}
	return result, errors.Join(errs...)
}

func (s *DependencyCandidateService) resolvePostgresTargetResource(ctx context.Context, input PostgresDependencyEvidenceInput) (*domain.Resource, bool, error) {
	rows, err := s.resources.ListByCloudResourceID(ctx, input.CloudResourceID)
	if err != nil {
		return nil, false, wrapAssetError(err, "load postgres target cloud resource failed")
	}
	matches := make([]domain.Resource, 0, len(rows))
	for _, row := range rows {
		if row.IntegrationAccountID != input.AccountID || row.Region != input.Region {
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

func groupPostgresDependencySessions(sessions []PostgresDependencySession) []postgresSessionGroup {
	byName := map[string]*postgresSessionGroup{}
	order := make([]string, 0)
	for _, session := range sessions {
		appName := strings.TrimSpace(session.AppName)
		if appName == "" {
			continue
		}
		group, ok := byName[appName]
		if !ok {
			group = &postgresSessionGroup{appName: appName}
			byName[appName] = group
			order = append(order, appName)
		}
		group.sessionCount++
		dbName := strings.TrimSpace(session.DatabaseName)
		if dbName != "" && !containsString(group.databaseNames, dbName) {
			group.databaseNames = append(group.databaseNames, dbName)
		}
		subnet := strings.TrimSpace(session.ClientSubnet)
		if subnet != "" && !containsString(group.clientSubnets, subnet) && len(group.clientSubnets) < 10 {
			group.clientSubnets = append(group.clientSubnets, subnet)
		}
	}
	out := make([]postgresSessionGroup, 0, len(order))
	for _, name := range order {
		group := byName[name]
		sort.Strings(group.databaseNames)
		sort.Strings(group.clientSubnets)
		out = append(out, *group)
	}
	return out
}

// resolvePostgresDependencySource 解析源资源；解析失败时返回 reasonCode（批次 W9a 负样本归因）。
func resolvePostgresDependencySource(
	appName string,
	apps []domain.Application,
	appByID map[string]domain.Application,
	exactRows []domain.Resource,
	resourcesForApp func(string) ([]domain.Resource, error),
) (*dependencySourceResolution, string, error) {
	matches := make([]domain.Resource, 0, 2)
	for _, row := range exactRows {
		if row.Name != appName || !isActiveDependencyResource(row) {
			continue
		}
		app, ok := appByID[row.ApplicationID]
		if !ok || !isDependencyBusinessApplication(app) || !isDependencySourceResource(row) {
			continue
		}
		matches = append(matches, row)
	}
	if len(matches) == 1 {
		return &dependencySourceResolution{resource: matches[0], sourceType: domain.DependencySourcePostgresResourceName, baseConfidence: domain.DependencyConfidenceHigh}, "", nil
	}
	if len(matches) > 1 {
		return nil, domain.ResolutionReasonSourceResourceAmbiguous, nil
	}
	if app := findPostgresDependencyApplication(appName, apps, true); app != nil {
		resource, err := selectPostgresDependencyResource(appName, *app, resourcesForApp)
		if err != nil {
			return nil, "", wrapAssetError(err, "list application resources failed")
		}
		if resource != nil {
			return &dependencySourceResolution{resource: *resource, sourceType: domain.DependencySourcePostgresServiceAlias, baseConfidence: domain.DependencyConfidenceHigh}, "", nil
		}
		return nil, domain.ResolutionReasonSourceAppNoEligibleResource, nil
	}
	if app := findPostgresDependencyApplication(appName, apps, false); app != nil {
		resource, err := selectPostgresDependencyResource(appName, *app, resourcesForApp)
		if err != nil {
			return nil, "", wrapAssetError(err, "list application resources failed")
		}
		if resource != nil {
			return &dependencySourceResolution{resource: *resource, sourceType: domain.DependencySourcePostgresApplicationName, baseConfidence: domain.DependencyConfidenceMedium}, "", nil
		}
		return nil, domain.ResolutionReasonSourceAppNoEligibleResource, nil
	}
	return nil, domain.ResolutionReasonSourceNameUnresolved, nil
}

func findPostgresDependencyApplication(appName string, apps []domain.Application, byAlias bool) *domain.Application {
	matches := make([]domain.Application, 0, 2)
	for _, app := range apps {
		if !isDependencyBusinessApplication(app) {
			continue
		}
		if byAlias {
			// 未验证别名同样参与 CMDB 内部解析：登记动作本身确认了身份与资源的归属关系；
			// 未验证语义只约束对外观测后端查询，不影响内部事实解析。
			matched := false
			for _, alias := range domain.NormalizeObservabilityServiceNames(app.ObservabilityServiceNames) {
				if alias == appName {
					matched = true
					break
				}
			}
			if !matched {
				for _, alias := range domain.NormalizeObservabilityServiceNames(app.UnverifiedServiceNames) {
					if alias == appName {
						matched = true
						break
					}
				}
			}
			if !matched {
				continue
			}
		} else if app.Name != appName {
			continue
		}
		matches = append(matches, app)
	}
	if len(matches) != 1 {
		return nil
	}
	return &matches[0]
}

func selectPostgresDependencyResource(appName string, app domain.Application, resourcesForApp func(string) ([]domain.Resource, error)) (*domain.Resource, error) {
	rows, err := resourcesForApp(app.ID)
	if err != nil {
		return nil, err
	}
	eligible := make([]domain.Resource, 0, len(rows))
	exact := make([]domain.Resource, 0, 1)
	for _, row := range rows {
		if row.ApplicationID != app.ID || !isActiveDependencyResource(row) || !isDependencySourceResource(row) {
			continue
		}
		eligible = append(eligible, row)
		if row.Name == appName {
			exact = append(exact, row)
		}
	}
	if len(exact) == 1 {
		return &exact[0], nil
	}
	if len(exact) == 0 && len(eligible) == 1 {
		return &eligible[0], nil
	}
	return nil, nil
}

func isDependencyBusinessApplication(app domain.Application) bool {
	return strings.TrimSpace(app.ID) != "" && !strings.HasPrefix(app.ID, "cloud-")
}

func isActiveDependencyResource(resource domain.Resource) bool {
	return resource.SyncStatus != domain.SyncStatusStale
}

func isDependencySourceResource(resource domain.Resource) bool {
	cloudType := strings.ToLower(strings.TrimSpace(resource.CloudResourceType))
	switch cloudType {
	case "rds", "dcs", "dms", "obs", "evs", "eip", "subnet", "vpc", "bandwidth", "peering", "elb":
		return false
	}
	resourceType := strings.ToLower(strings.TrimSpace(resource.ResourceType))
	switch resourceType {
	case "database", "cache", "middleware", "storage", "network":
		return false
	}
	return true
}

func (s *DependencyCandidateService) manualDependencyExists(ctx context.Context, sourceID, targetID string) (bool, error) {
	relation, err := s.findManualDependencyRelation(ctx, sourceID, targetID)
	if err != nil {
		return false, err
	}
	return relation != nil, nil
}

func (s *DependencyCandidateService) upsertPostgresCandidate(ctx context.Context, resolution *dependencySourceResolution, targetID string, ref domain.DependencyEvidenceRef, observedAt time.Time) (bool, error) {
	existing, err := s.candidates.GetByPair(ctx, resolution.resource.ID, targetID, domain.RelationDependsOn)
	if err != nil && !isDependencyCandidateNotFound(err) {
		return false, wrapAssetError(err, "load dependency candidate failed")
	}
	if existing != nil {
		existing.Observe(ref, resolution.sourceType, resolution.baseConfidence, observedAt)
		reviveExpiredDependencyCandidate(existing)
		if err := s.candidates.Update(ctx, existing); err != nil {
			return false, wrapAssetError(err, "update dependency candidate failed")
		}
		return false, nil
	}
	candidate := &domain.DependencyCandidate{
		ID: s.newID(), SourceResourceID: resolution.resource.ID, TargetResourceID: targetID,
		RelationType: domain.RelationDependsOn, Status: domain.DependencyCandidateStatusProposed,
		Confidence: resolution.baseConfidence, SourceTypes: []string{resolution.sourceType},
	}
	candidate.Observe(ref, resolution.sourceType, resolution.baseConfidence, observedAt)
	if err := s.candidates.Create(ctx, candidate); err != nil {
		if !isDependencyCandidateNotFound(err) && !errors.Is(err, domain.ErrAlreadyExists) {
			return false, wrapAssetError(err, "create dependency candidate failed")
		}
		existing, loadErr := s.candidates.GetByPair(ctx, resolution.resource.ID, targetID, domain.RelationDependsOn)
		if loadErr != nil {
			return false, wrapAssetError(loadErr, "load raced dependency candidate failed")
		}
		existing.Observe(ref, resolution.sourceType, resolution.baseConfidence, observedAt)
		reviveExpiredDependencyCandidate(existing)
		if err := s.candidates.Update(ctx, existing); err != nil {
			return false, wrapAssetError(err, "update raced dependency candidate failed")
		}
		return false, nil
	}
	s.recordCandidateAudit(ctx, candidate.ID, "", AuditProposeDependencyCandidate, map[string]any{
		"source_resource_id": candidate.SourceResourceID, "target_resource_id": candidate.TargetResourceID,
		"confidence": candidate.Confidence, "source_type": resolution.sourceType, "evidence_id": ref.EvidenceID,
		"result": "success",
	})
	return true, nil
}

func containsString(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}
	return false
}

// observedAtNow 证据观测时间取值与 RecordPostgresEvidence 主流程同口径。
func observedAtNow(s *DependencyCandidateService, input PostgresDependencyEvidenceInput) time.Time {
	if input.CollectedAt > 0 {
		return time.Unix(input.CollectedAt, 0).UTC()
	}
	return s.now().UTC()
}

// reviveExpiredDependencyCandidate 复活语义（批次 W9b）：expired 是被动衰减而非决策，
// 新观测到达即恢复 proposed；rejected 不在此列——人工决策永不自动恢复。
func reviveExpiredDependencyCandidate(candidate *domain.DependencyCandidate) {
	if candidate != nil && candidate.Status == domain.DependencyCandidateStatusExpired {
		candidate.Status = domain.DependencyCandidateStatusProposed
	}
}
