// Package change 把变更模块的查询能力适配为 AI 诊断变更证据端口（批次 W10a；步骤 13 扩展）。
package change

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	changeapp "github.com/734965549/aiops/internal/change/application"
	changedomain "github.com/734965549/aiops/internal/change/domain"
)

// changeLister 是适配器依赖的最小变更查询面。
type changeLister interface {
	List(ctx context.Context, filter changeapp.Filter) ([]changedomain.Change, int64, error)
}

// releaseEventLister 是发版事件查询面（步骤 13：变更证据第二数据源）。
type releaseEventLister interface {
	ListReleaseEvents(ctx context.Context, filter changeapp.ReleaseEventFilter) (*changeapp.ReleaseEventListResult, error)
}

// RecentChangesAdapter 把变更模块 List + 发版事件适配为诊断证据采集（步骤 13）：
// 关联分级（same_application/same_resource/dependency/time_only）、按 change_id 合并、
// 逐条数据范围过滤、查询失败与零结果区分。
type RecentChangesAdapter struct {
	changes         changeLister
	releases        releaseEventLister
	observations    releaseObservationReader
	contextResolver aiapp.RecentChangesContextResolver
	releaseResolver aiapp.RecentChangesReleaseResolver
	scopeAuthorizer aiapp.ChangeScopeAuthorizer
	now             func() time.Time
}

func NewRecentChangesAdapter(changes changeLister) *RecentChangesAdapter {
	return &RecentChangesAdapter{changes: changes, now: time.Now}
}

// SetReleaseEvents 注入发版事件查询（步骤 13）；未注入时仅返回变更单。
func (a *RecentChangesAdapter) SetReleaseEvents(lister releaseEventLister) {
	if a != nil {
		a.releases = lister
	}
}

// SetReleaseObservations 注入发版观测快照读取（发版链路自动排查：健康/事件/日志/镜像元数据）。
func (a *RecentChangesAdapter) SetReleaseObservations(reader releaseObservationReader) {
	if a != nil {
		a.observations = reader
	}
}

// SetContextResolver 注入告警应用/资源/上下游上下文解析（步骤 13）。
func (a *RecentChangesAdapter) SetContextResolver(resolver aiapp.RecentChangesContextResolver) {
	if a != nil {
		a.contextResolver = resolver
	}
}

// SetReleaseResolver 注入发版服务名→资源/应用与 depends_on 关系解析（步骤 13）。
func (a *RecentChangesAdapter) SetReleaseResolver(resolver aiapp.RecentChangesReleaseResolver) {
	if a != nil {
		a.releaseResolver = resolver
	}
}

// SetScopeAuthorizer 注入逐条数据范围校验（步骤 13）；未注入时保持放行（仅限测试装配）。
func (a *RecentChangesAdapter) SetScopeAuthorizer(authorizer aiapp.ChangeScopeAuthorizer) {
	if a != nil {
		a.scopeAuthorizer = authorizer
	}
}

var _ aiapp.RecentChangesPort = (*RecentChangesAdapter)(nil)

const (
	recentChangesTimeOnlyMax = 10
	recentChangesBroadLimit  = 500
)

// CollectRecentChanges 采集变更源证据（步骤 13）。
func (a *RecentChangesAdapter) CollectRecentChanges(ctx context.Context, userID string, q aiapp.RecentChangesQuery) (*aiapp.RecentChangesResult, error) {
	out := &aiapp.RecentChangesResult{
		ApplicationID: strings.TrimSpace(q.ApplicationID),
		WindowStart:   q.WindowStart, WindowEnd: q.WindowEnd,
		CollectedAt: a.now().Unix(), Items: []aiapp.RecentChangeItem{},
	}
	if a == nil || a.changes == nil {
		out.Status = aiapp.EvidenceStatusSkipped
		out.Reason = "change evidence source not configured"
		return out, nil
	}
	if q.WindowEnd <= q.WindowStart {
		out.Status = aiapp.EvidenceStatusSkipped
		out.Reason = "invalid evidence window"
		return out, nil
	}
	limit := q.Limit
	if limit <= 0 {
		limit = 20
	}
	ctxInfo := &aiapp.RecentChangesContext{
		ApplicationID: strings.TrimSpace(q.ApplicationID),
		ResourceID:    strings.TrimSpace(q.ResourceID),
		Environment:   strings.TrimSpace(q.Environment),
	}
	if a.contextResolver != nil && (ctxInfo.ApplicationID != "" || ctxInfo.ResourceID != "") {
		resolved, err := a.contextResolver.ResolveRecentChangesContext(ctx, ctxInfo.ApplicationID, ctxInfo.ResourceID)
		if err != nil {
			out.Status = aiapp.EvidenceStatusError
			out.Reason = "change context resolve failed"
			return out, nil
		}
		if resolved != nil {
			if resolved.ApplicationID != "" {
				ctxInfo.ApplicationID = resolved.ApplicationID
			}
			if resolved.ApplicationName != "" {
				ctxInfo.ApplicationName = resolved.ApplicationName
			}
			if resolved.Environment != "" {
				ctxInfo.Environment = resolved.Environment
			}
			if resolved.ResourceID != "" {
				ctxInfo.ResourceID = resolved.ResourceID
			}
			ctxInfo.ResourceName = resolved.ResourceName
			ctxInfo.RelatedApplicationIDs = resolved.RelatedApplicationIDs
			ctxInfo.RelatedApplicationNames = resolved.RelatedApplicationNames
		}
	}
	if ctxInfo.ApplicationID != "" {
		out.ApplicationID = ctxInfo.ApplicationID
	}
	if ctxInfo.ApplicationID == "" && ctxInfo.ResourceID == "" && ctxInfo.Environment == "" {
		out.Status = aiapp.EvidenceStatusSkipped
		out.Reason = "alert has no application association"
		return out, nil
	}
	toTime := time.Unix(q.WindowEnd, 0).UTC()
	fromTime := time.Unix(q.WindowStart, 0).UTC()
	// 变更单：取窗口右端之前仍可能相关的记录（ActiveTo=end，排除未来记录），窗口/状态在内存精确判定。
	rows, _, err := a.changes.List(ctx, changeapp.Filter{ActiveTo: toTime, Limit: recentChangesBroadLimit})
	if err != nil {
		out.Status = aiapp.EvidenceStatusError
		out.Reason = "change list query failed"
		return out, nil
	}
	var releaseRows []changedomain.ReleaseEvent
	if a.releases != nil {
		result, relErr := a.releases.ListReleaseEvents(ctx, changeapp.ReleaseEventFilter{
			StartedFrom: &fromTime, StartedTo: &toTime, Limit: recentChangesBroadLimit,
		})
		if relErr != nil {
			out.Status = aiapp.EvidenceStatusError
			out.Reason = "release event query failed"
			return out, nil
		}
		if result != nil {
			releaseRows = result.Items
			out.ReleaseStale = result.Stale
			if result.LastSuccessAt != nil {
				out.ReleaseLastSuccessAt = result.LastSuccessAt.Unix()
			}
		}
	}
	obsByEvent := loadReleaseObservations(ctx, a.observations, releaseRows)
	related := map[string]bool{}
	for _, id := range ctxInfo.RelatedApplicationIDs {
		if trimmed := strings.TrimSpace(id); trimmed != "" {
			related[trimmed] = true
		}
	}
	items := make([]aiapp.RecentChangeItem, 0, len(rows)+len(releaseRows))
	changeIndex := map[string]int{}
	for i := range rows {
		ch := &rows[i]
		if !changeOverlapsWindow(ch, q.WindowStart, q.WindowEnd) {
			continue
		}
		association, relatedAppID, relatedAppName := classifyChangeOrder(ch, ctxInfo, related)
		if association == "" {
			continue
		}
		allowed, scopeErr := a.allowed(ctx, userID, aiapp.ChangeScopeRef{
			OwnerID: ch.OwnerID,
			Tags:    nonEmptyTags(ch.Environment, ch.Cluster, ch.BusinessLine, ch.ApplicationID, ch.ApplicationName),
		})
		if scopeErr != nil {
			out.Status = aiapp.EvidenceStatusError
			out.Reason = "change scope check failed"
			return out, nil
		}
		if !allowed {
			continue
		}
		item := aiapp.RecentChangeItem{
			ChangeID: ch.ChangeID, Title: ch.Title, ChangeType: string(ch.ChangeType),
			RiskLevel: ch.RiskLevel, Status: string(ch.Status), Version: ch.Version,
			Source: aiapp.ChangeSourceChangeOrder, Association: association,
			Environment: ch.Environment, RelatedApplicationID: relatedAppID,
			RelatedApplicationName: relatedAppName,
		}
		if ch.ScheduledAt != nil {
			item.ScheduledAt = ch.ScheduledAt.Unix()
		}
		if ch.FinishedAt != nil {
			item.FinishedAt = ch.FinishedAt.Unix()
		}
		changeIndex[ch.ChangeID] = len(items)
		items = append(items, item)
	}
	timeOnly := make([]aiapp.RecentChangeItem, 0)
	for i := range releaseRows {
		ev := &releaseRows[i]
		if !releaseStartsInWindow(ev, q.WindowStart, q.WindowEnd) {
			continue
		}
		association, relatedAppID, relatedAppName, ok := a.classifyReleaseEvent(ctx, ev, ctxInfo, related)
		if !ok {
			continue
		}
		allowed, scopeErr := a.allowed(ctx, userID, aiapp.ChangeScopeRef{
			Tags: nonEmptyTags(ev.Environment, ev.ClusterID, ev.Namespace, ev.ServiceName, ev.ApplicationID),
		})
		if scopeErr != nil {
			out.Status = aiapp.EvidenceStatusError
			out.Reason = "change scope check failed"
			return out, nil
		}
		if !allowed {
			continue
		}
		item := releaseEventItem(ev, association, relatedAppID, relatedAppName)
		item.Observation = mapReleaseObservationItem(obsByEvent[ev.EventID])
		if ev.ChangeID != "" {
			if idx, exists := changeIndex[ev.ChangeID]; exists {
				// 同一次发布两边都有：按 change_id 合并，不重复列出。
				existing := &items[idx]
				existing.Source = aiapp.ChangeSourceChangeOrder + "+" + aiapp.ChangeSourceReleaseEvent
				if existing.ServiceName == "" {
					existing.ServiceName = ev.ServiceName
				}
				if existing.Environment == "" {
					existing.Environment = ev.Environment
				}
				if existing.OperatorName == "" {
					existing.OperatorName = ev.OperatorName
				}
				existing.ImagesBefore = append([]string(nil), ev.ImagesBefore...)
				existing.ImagesAfter = append([]string(nil), ev.ImagesAfter...)
				if existing.Observation == nil {
					existing.Observation = mapReleaseObservationItem(obsByEvent[ev.EventID])
				}
				if existing.StartedAt == 0 {
					existing.StartedAt = ev.StartedAt.Unix()
				}
				if existing.Association == "" || existing.Association == aiapp.ChangeAssociationTimeOnly {
					existing.Association = association
					if relatedAppID != "" {
						existing.RelatedApplicationID = relatedAppID
						existing.RelatedApplicationName = relatedAppName
					}
				}
				continue
			}
		}
		if association == aiapp.ChangeAssociationTimeOnly {
			if len(timeOnly) >= recentChangesTimeOnlyMax {
				continue
			}
			timeOnly = append(timeOnly, item)
			continue
		}
		items = append(items, item)
	}
	items = append(items, timeOnly...)
	sort.SliceStable(items, func(i, j int) bool {
		return recentChangeSortTime(items[i]) > recentChangeSortTime(items[j])
	})
	if len(items) > limit {
		out.Truncated = true
		items = items[:limit]
	}
	out.Items = items
	out.Status = aiapp.EvidenceStatusOK
	if out.ReleaseStale {
		out.Notes = append(out.Notes, "发版数据可能不完整：最近一次成功同步已过期，不得表述为“没有发版”")
	}
	if len(timeOnly) > 0 {
		out.Notes = append(out.Notes, fmt.Sprintf("time_only 发版 %d 条仅为时间接近，回答必须写明“未确认是否相关”", len(timeOnly)))
	}
	return out, nil
}

func (a *RecentChangesAdapter) allowed(ctx context.Context, userID string, ref aiapp.ChangeScopeRef) (bool, error) {
	if a == nil || a.scopeAuthorizer == nil {
		return true, nil
	}
	return a.scopeAuthorizer.AuthorizeChangeScope(ctx, userID, ref)
}

func classifyChangeOrder(ch *changedomain.Change, ctxInfo *aiapp.RecentChangesContext, related map[string]bool) (association, relatedAppID, relatedAppName string) {
	if ch == nil || ctxInfo == nil || ch.Status == changedomain.StatusDraft || ch.Status == changedomain.StatusCancelled {
		return "", "", ""
	}
	if ctxInfo.ApplicationID != "" && ch.ApplicationID == ctxInfo.ApplicationID {
		return aiapp.ChangeAssociationSameApplication, "", ""
	}
	if ctxInfo.ResourceID != "" && changeReferencesResource(ch.ResourceIDs, ctxInfo.ResourceID) {
		return aiapp.ChangeAssociationSameResource, "", ""
	}
	if ch.ApplicationID != "" && related[ch.ApplicationID] {
		return aiapp.ChangeAssociationDependency, ch.ApplicationID, relatedApplicationName(ctxInfo, ch.ApplicationID, ch.ApplicationName)
	}
	return "", "", ""
}

func (a *RecentChangesAdapter) classifyReleaseEvent(ctx context.Context, ev *changedomain.ReleaseEvent, ctxInfo *aiapp.RecentChangesContext, related map[string]bool) (association, relatedAppID, relatedAppName string, ok bool) {
	if ev == nil || ctxInfo == nil {
		return "", "", "", false
	}
	var service *aiapp.RecentChangesReleaseService
	if a.releaseResolver != nil && strings.TrimSpace(ev.ServiceName) != "" {
		service, _ = a.releaseResolver.ResolveReleaseService(ctx, ev.ServiceName, ev.Namespace, ev.ClusterID)
	}
	if service != nil {
		if ctxInfo.ResourceID != "" && service.ResourceID == ctxInfo.ResourceID {
			return aiapp.ChangeAssociationSameResource, "", "", true
		}
		if ctxInfo.ApplicationID != "" && service.ApplicationID == ctxInfo.ApplicationID {
			return aiapp.ChangeAssociationSameApplication, "", "", true
		}
		if service.ApplicationID != "" && related[service.ApplicationID] {
			return aiapp.ChangeAssociationDependency, service.ApplicationID, relatedApplicationName(ctxInfo, service.ApplicationID, service.ApplicationName), true
		}
		if ctxInfo.ResourceID != "" && service.ResourceID != "" && a.releaseResolver != nil {
			if depends, err := a.releaseResolver.ReleaseDependsOnResource(ctx, service.ResourceID, ctxInfo.ResourceID); err == nil && depends {
				return aiapp.ChangeAssociationDependency, service.ApplicationID, relatedApplicationName(ctxInfo, service.ApplicationID, service.ApplicationName), true
			}
		}
	}
	if ev.ApplicationID != "" {
		if ctxInfo.ApplicationID != "" && ev.ApplicationID == ctxInfo.ApplicationID {
			return aiapp.ChangeAssociationSameApplication, "", "", true
		}
		if related[ev.ApplicationID] {
			return aiapp.ChangeAssociationDependency, ev.ApplicationID, relatedApplicationName(ctxInfo, ev.ApplicationID, ""), true
		}
	}
	if ctxInfo.ResourceName != "" && (ev.ServiceName == ctxInfo.ResourceName || ev.WorkloadName == ctxInfo.ResourceName) {
		return aiapp.ChangeAssociationSameResource, "", "", true
	}
	// time_only：只包含同环境发版（环境缺失不猜测同环境）。
	if env := strings.TrimSpace(ctxInfo.Environment); env != "" && strings.EqualFold(env, strings.TrimSpace(ev.Environment)) {
		return aiapp.ChangeAssociationTimeOnly, "", "", true
	}
	return "", "", "", false
}

func relatedApplicationName(ctxInfo *aiapp.RecentChangesContext, appID, fallback string) string {
	if ctxInfo != nil && ctxInfo.RelatedApplicationNames != nil {
		if name := strings.TrimSpace(ctxInfo.RelatedApplicationNames[appID]); name != "" {
			return name
		}
	}
	return strings.TrimSpace(fallback)
}

func nonEmptyTags(values ...string) []string {
	out := make([]string, 0, len(values))
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func changeReferencesResource(resourceIDs, resourceID string) bool {
	resourceID = strings.TrimSpace(resourceID)
	if resourceID == "" {
		return false
	}
	for _, part := range strings.Split(resourceIDs, ",") {
		if strings.TrimSpace(part) == resourceID {
			return true
		}
	}
	return false
}

func releaseStartsInWindow(ev *changedomain.ReleaseEvent, start, end int64) bool {
	if ev == nil {
		return false
	}
	started := ev.StartedAt.Unix()
	return started >= start && started <= end
}

func releaseEventItem(ev *changedomain.ReleaseEvent, association, relatedAppID, relatedAppName string) aiapp.RecentChangeItem {
	item := aiapp.RecentChangeItem{
		EventID: ev.EventID, ChangeID: ev.ChangeID, Title: ev.ServiceName + " " + releaseKindLabel(ev.Kind),
		ChangeType: aiapp.ChangeSourceReleaseEvent, Status: string(ev.Status), Version: versionFromImages(ev.ImagesAfter),
		Source: aiapp.ChangeSourceReleaseEvent, Association: association, ServiceName: ev.ServiceName,
		Environment: ev.Environment, Kind: string(ev.Kind), OperatorName: ev.OperatorName,
		RelatedApplicationID: relatedAppID, RelatedApplicationName: relatedAppName,
		ImagesBefore: append([]string(nil), ev.ImagesBefore...), ImagesAfter: append([]string(nil), ev.ImagesAfter...),
		StartedAt: ev.StartedAt.Unix(),
	}
	item.ScheduledAt = ev.StartedAt.Unix()
	if ev.FinishedAt != nil {
		item.FinishedAt = ev.FinishedAt.Unix()
	}
	return item
}

func releaseKindLabel(kind changedomain.ReleaseKind) string {
	switch kind {
	case changedomain.ReleaseKindRollback:
		return "回滚"
	case changedomain.ReleaseKindRestart:
		return "重启"
	case changedomain.ReleaseKindConfig:
		return "配置变更"
	default:
		return "发版"
	}
}

func versionFromImages(images []string) string {
	tags := make([]string, 0, len(images))
	for _, image := range images {
		image = strings.TrimSpace(image)
		if image == "" {
			continue
		}
		tag := image
		if idx := strings.LastIndex(image, "/"); idx >= 0 {
			tag = image[idx+1:]
		}
		if idx := strings.LastIndex(tag, ":"); idx >= 0 && idx+1 < len(tag) {
			tag = tag[idx+1:]
		}
		tags = append(tags, tag)
		if len(tags) >= 2 {
			break
		}
	}
	return strings.Join(tags, ",")
}

func recentChangeSortTime(item aiapp.RecentChangeItem) int64 {
	if item.FinishedAt > 0 {
		return item.FinishedAt
	}
	if item.StartedAt > 0 {
		return item.StartedAt
	}
	if item.ScheduledAt > 0 {
		return item.ScheduledAt
	}
	return 0
}

// changeOverlapsWindow 变更与证据窗口重叠判定（步骤 13 保持既有口径）：
// draft/cancelled 永远排除；finished_at/scheduled_at/created_at 任一落入窗口即命中；
// 进行中的活跃变更只要创建不晚于窗口末端即命中。
func changeOverlapsWindow(ch *changedomain.Change, start, end int64) bool {
	if ch == nil {
		return false
	}
	switch ch.Status {
	case changedomain.StatusDraft, changedomain.StatusCancelled:
		return false
	}
	inWindow := func(ts int64) bool { return ts >= start && ts <= end }
	if ch.FinishedAt != nil && inWindow(ch.FinishedAt.Unix()) {
		return true
	}
	if ch.ScheduledAt != nil && inWindow(ch.ScheduledAt.Unix()) {
		return true
	}
	if isActiveChangeStatus(ch.Status) && ch.CreatedAt.Unix() <= end {
		return true
	}
	return inWindow(ch.CreatedAt.Unix())
}

func isActiveChangeStatus(status changedomain.Status) bool {
	switch status {
	case changedomain.StatusApproved, changedomain.StatusScheduled, changedomain.StatusReleasing, changedomain.StatusVerifying:
		return true
	default:
		return false
	}
}
