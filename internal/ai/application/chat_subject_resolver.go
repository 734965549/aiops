package application

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"github.com/734965549/aiops/internal/ai/domain"
	"github.com/734965549/aiops/pkg/logger"
)

// 步骤 8：从问题里识别资源（不依赖页面上下文自动取证）。
// 只使用问题中明确出现的候选词，经 assets.get 同一资产详情接口按关键词查找（该接口
// 已在对象级完成数据范围过滤），按 完全一致 > 前缀 > 包含 排序；仅唯一完全一致时
// 自动设为分析对象，名称含糊时只列候选、不猜测也不自动取证。
const (
	subjectResolutionUnique             = "unique"
	subjectResolutionMultiple           = "multiple"
	subjectResolutionFuzzy              = "fuzzy"
	subjectResolutionApplication        = "application"
	subjectResolutionNotFound           = "not_found"
	subjectResolutionDenied             = "denied"
	subjectResolutionUnavailable        = "unavailable"
	subjectResolutionNeedsClarification = "needs_clarification"

	subjectMaxCandidateTerms       = 5
	subjectSearchLimit             = 10
	subjectMaxCandidates           = 5
	subjectMaxMetricsPerResource   = 2
	subjectMultiMetricsConcurrency = 3
	subjectTermMaxRunes            = 100
)

// SubjectCandidate 是问题资源识别候选（仅来自数据范围过滤后的资产详情）。
type SubjectCandidate struct {
	AssetID           string `json:"asset_id"`
	Name              string `json:"name,omitempty"`
	CloudResourceID   string `json:"cloud_resource_id,omitempty"`
	CloudResourceType string `json:"cloud_resource_type,omitempty"`
	AccountID         string `json:"account_id,omitempty"`
	Region            string `json:"region,omitempty"`
	Source            string `json:"source,omitempty"`
	Verified          bool   `json:"verified,omitempty"`
	TrustLevel        string `json:"trust_level,omitempty"`
	Match             string `json:"match,omitempty"`
	Analyzed          bool   `json:"analyzed,omitempty"`
	Note              string `json:"note,omitempty"`
}

// SubjectApplication 是问题命中的 CMDB 应用信息（步骤 8 修订：命中应用时返回，不当作没找到）。
type SubjectApplication struct {
	AssetID       string   `json:"asset_id"`
	Name          string   `json:"name,omitempty"`
	Environment   string   `json:"environment,omitempty"`
	Namespace     string   `json:"namespace,omitempty"`
	ServiceNames  []string `json:"observability_service_names,omitempty"`
	ResourceCount int      `json:"resource_count,omitempty"`
	Match         string   `json:"match,omitempty"`
}

// SubjectConflict 记录页面上下文与问题资源冲突时以问题为准的证据。
type SubjectConflict struct {
	PageResourceID     string `json:"page_resource_id"`
	QuestionResourceID string `json:"question_resource_id"`
	QuestionName       string `json:"question_name,omitempty"`
}

// SubjectResolution 是本轮从问题中识别资源的确定性结果，进入 prompt 与审计观测。
type SubjectResolution struct {
	Status        string               `json:"status"`
	QueryTerms    []string             `json:"query_terms,omitempty"`
	Resources     []SubjectCandidate   `json:"resources,omitempty"`
	Applications  []SubjectApplication `json:"applications,omitempty"`
	AnalyzedCount int                  `json:"analyzed_count,omitempty"`
	NotAnalyzed   []SubjectCandidate   `json:"not_analyzed,omitempty"`
	Conflict      *SubjectConflict     `json:"conflict,omitempty"`
	Reason        string               `json:"reason,omitempty"`
	Note          string               `json:"note,omitempty"`
}

func (s *ChatService) resolveQuestionSubject(ctx context.Context, userID, question string) (*SubjectResolution, []AssetDetail, bool) {
	terms := extractSubjectCandidateTerms(question)
	if len(terms) == 0 {
		if isResourceClassQuestion(question) {
			return &SubjectResolution{
				Status: subjectResolutionNeedsClarification,
				Reason: "resource_class_requires_name",
				Note:   "问题指向一类资源但未给出具体名称，请先反问主库名或业务名，不要猜测具体实例。",
			}, nil, true
		}
		return nil, nil, false
	}
	if s.assetDetails == nil {
		return nil, nil, false
	}
	matches := map[string]subjectMatch{}
	appMatches := map[string]subjectMatch{}
	okTerms, deniedTerms, errorTerms := 0, 0, 0
	for _, term := range terms {
		result, err := s.assetDetails.Get(ctx, userID, AssetDetailQuery{Keyword: term, Limit: subjectSearchLimit})
		if err != nil {
			errorTerms++
			logger.From(ctx).Warn("ai subject asset lookup failed", logger.String("term", term), logger.Error(err))
			continue
		}
		if result == nil {
			errorTerms++
			continue
		}
		switch strings.ToLower(strings.TrimSpace(result.Status)) {
		case "", EvidenceStatusOK:
			okTerms++
		case EvidenceStatusPermissionDenied, "denied":
			deniedTerms++
			continue
		default:
			if strings.Contains(strings.ToLower(result.Status), "denied") {
				deniedTerms++
			} else {
				errorTerms++
			}
			continue
		}
		for _, asset := range result.Assets {
			if isSubjectApplicationAsset(asset) {
				rank, label := subjectApplicationMatchRank(asset, term)
				if rank < 0 {
					continue
				}
				key := strings.TrimSpace(asset.AssetID)
				existing, exists := appMatches[key]
				if !exists || rank < existing.rank {
					appMatches[key] = subjectMatch{asset: asset, term: term, rank: rank, match: label}
				}
				continue
			}
			if !isSubjectResourceAsset(asset) {
				continue
			}
			rank, label := subjectMatchRank(asset, term)
			if rank < 0 {
				continue
			}
			key := subjectAssetLookupID(asset)
			if key == "" {
				continue
			}
			existing, exists := matches[key]
			if !exists || rank < existing.rank {
				matches[key] = subjectMatch{asset: asset, term: term, rank: rank, match: label}
			}
		}
	}
	resolution := &SubjectResolution{Status: subjectResolutionNotFound, QueryTerms: terms}
	all := sortedSubjectMatches(matches)
	allApps := sortedSubjectMatches(appMatches)
	if len(all) == 0 {
		if len(allApps) > 0 {
			exactApps := exactSubjectMatches(allApps)
			if len(exactApps) > 0 {
				resolution.Status = subjectResolutionApplication
				resolution.Applications = subjectApplicationsFromMatches(exactApps, subjectMaxCandidates)
				resolution.Note = "命中应用（非具体资源实例）：已返回应用信息，不自动取资源指标；不得说没找到应用。"
				return resolution, nil, true
			}
			resolution.Status = subjectResolutionFuzzy
			resolution.Reason = "ambiguous_resource_name"
			resolution.Applications = subjectApplicationsFromMatches(allApps, subjectMaxCandidates)
			resolution.Note = "名称只能模糊匹配到应用，未自动取证；请列出候选让用户确认具体应用或资源。"
			return resolution, nil, true
		}
		switch {
		case okTerms == 0 && deniedTerms > 0:
			resolution.Status = subjectResolutionDenied
			resolution.Reason = "resource_lookup_denied"
			resolution.Note = "资源匹配查询被数据范围拒绝，回答时说明无法确认对应资源，不得推断其是否存在。"
		case okTerms == 0 && errorTerms > 0:
			resolution.Status = subjectResolutionUnavailable
			resolution.Reason = "resource_lookup_unavailable"
			resolution.Note = "资源匹配查询暂不可用，回答时说明无法确认对应资源。"
		default:
			resolution.Reason = "no_matching_resource"
			resolution.Note = "未找到与问题候选词匹配的资源；回答时说明没有找到对应资源，不要臆造实例名。"
		}
		return resolution, nil, true
	}

	exact := exactSubjectMatches(all)
	exactApps := exactSubjectMatches(allApps)
	multi := subjectRequestsMultiple(question)
	if len(exact) == 0 && len(exactApps) > 0 {
		resolution.Status = subjectResolutionApplication
		resolution.Applications = subjectApplicationsFromMatches(exactApps, subjectMaxCandidates)
		resolution.Note = "命中应用（非具体资源实例）：已返回应用信息，不自动取资源指标；不得说没找到应用。"
		return resolution, nil, true
	}
	switch {
	case len(exact) == 1 && !multi:
		resolution.Status = subjectResolutionUnique
		return resolution, []AssetDetail{exact[0].asset}, true
	case len(exact) > 1 || (len(exact) >= 1 && multi):
		selected := exact
		if len(selected) < 2 && multi && len(all) > 1 {
			selected = all
		}
		if len(selected) == 1 {
			resolution.Status = subjectResolutionUnique
			return resolution, []AssetDetail{selected[0].asset}, true
		}
		resolution.Status = subjectResolutionMultiple
		selectedAssets := make([]AssetDetail, 0, len(selected))
		for _, match := range selected {
			selectedAssets = append(selectedAssets, match.asset)
		}
		return resolution, selectedAssets, true
	default:
		// 没有任何完全一致命中：只有前缀/包含的模糊命中，不自动取证。
		resolution.Status = subjectResolutionFuzzy
		resolution.Reason = "ambiguous_resource_name"
		resolution.Note = "名称只能模糊匹配，未自动取证；请列出候选让用户确认具体资源。"
		for i, match := range all {
			if i >= subjectMaxCandidates {
				break
			}
			resolution.Resources = append(resolution.Resources, subjectCandidateFromAsset(match.asset, match.match))
		}
		if len(allApps) > 0 {
			resolution.Applications = subjectApplicationsFromMatches(allApps, subjectMaxCandidates)
		}
		if len(all) > subjectMaxCandidates {
			resolution.Note += fmt.Sprintf("（共 %d 个候选，仅展示前 %d 个）", len(all), subjectMaxCandidates)
		}
		return resolution, nil, true
	}
}

// gatherQuestionSubject 在无告警上下文的自由提问中执行问题资源识别与自动取证。
// 返回值 handled=true 表示已处理（唯一资源由调用方继续 appendFreeQuestionEvidence；
// 多资源/模糊/未命中/反问场景在本函数内完成观测与提示，调用方不再走页面上下文回退）。
func (s *ChatService) gatherQuestionSubject(ctx context.Context, userID string, session *domain.Session, messageID, question string, data *chatContextData) bool {
	pageResourceID := ""
	if session != nil {
		pageResourceID = strings.TrimSpace(session.Context.ResourceID)
	}
	// 页面已选资源且问题没有点名其他实例（例如“这台 RDS 实例 CPU 为什么高”）：
	// 直接使用页面资源，不进入一类对象反问或候选识别。
	if pageResourceID != "" && len(extractSubjectCandidateTerms(question)) == 0 {
		return false
	}
	resolution, assets, handled := s.resolveQuestionSubject(ctx, userID, question)
	if !handled || resolution == nil {
		return false
	}
	if resolution.Status == subjectResolutionNotFound && questionLooksLikeChangeQuery(question) && pageResourceID == "" {
		// 发版/变更类问题里未登记在 CMDB 的应用名/ID 不应被表述为“没找到”；
		// 不注入 not_found，交由 changes.list 用候选词作为 application_id/keyword 核查。
		return false
	}
	data.SubjectResolution = resolution
	if resolution.Status == subjectResolutionApplication {
		obs := subjectResolutionObservation(*resolution)
		s.appendToolResult(ctx, userID, session.SessionID, messageID, data, obs)
		return true
	}
	if len(assets) == 0 {
		obs := subjectResolutionObservation(*resolution)
		if resolution.Status != subjectResolutionNeedsClarification {
			// 有页面上下文时仍允许页面资源流程继续（问题未命中/模糊不构成冲突）；
			// 观测已记录解析结果，供模型同时看到候选/未找到说明。
			s.appendToolResult(ctx, userID, session.SessionID, messageID, data, obs)
			return pageResourceID == ""
		}
		s.appendToolResult(ctx, userID, session.SessionID, messageID, data, obs)
		return true
	}
	obs := ChatObservation{ToolCode: chatToolResourceAnalyze, Allowed: true, Mode: "read_only"}
	switch resolution.Status {
	case subjectResolutionUnique:
		asset := assets[0]
		loaded := s.loadResourceObservation(ctx, userID, session, messageID, data, subjectAssetLookupID(asset), obs)
		if !loaded || data.Resource == nil {
			// 读取被拒绝/失败时不能把搜索命中的资源信息留在 prompt 中，避免泄露是否存在。
			resolution.Status = subjectResolutionDenied
			resolution.Reason = "resource_load_denied_or_failed"
			resolution.Note = "资源读取被拒绝或不可用，回答时说明无法确认该资源，不得推断其是否存在。"
			resolution.Resources = nil
			return true
		}
		_, matchLabel := subjectMatchRank(asset, resolutionQueryTerm(resolution, asset))
		if matchLabel == "" {
			matchLabel = "exact"
		}
		resolution.Resources = []SubjectCandidate{subjectCandidateFromResource(data.Resource, matchLabel)}
		resolution.AnalyzedCount = 1
		if pageID := pageResourceID; pageID != "" &&
			pageID != strings.TrimSpace(data.Resource.ResourceID) &&
			pageID != strings.TrimSpace(data.Resource.CloudResourceID) {
			resolution.Conflict = &SubjectConflict{
				PageResourceID:     pageID,
				QuestionResourceID: firstNonEmptyValue(data.Resource.ResourceID, data.Resource.CloudResourceID),
				QuestionName:       data.Resource.Name,
			}
			resolution.Note = "页面上下文资源与问题中的资源冲突，已以问题中的资源为准，回答时需说明。"
		}
		return true
	case subjectResolutionMultiple:
		s.gatherMultipleSubjectResources(ctx, userID, session, messageID, data, resolution, assets)
		return true
	default:
		s.appendToolResult(ctx, userID, session.SessionID, messageID, data, obs)
		return true
	}
}

func resolutionQueryTerm(resolution *SubjectResolution, asset AssetDetail) string {
	if resolution == nil {
		return ""
	}
	for _, term := range resolution.QueryTerms {
		if rank, _ := subjectMatchRank(asset, term); rank == 0 {
			return term
		}
	}
	if len(resolution.QueryTerms) > 0 {
		return resolution.QueryTerms[0]
	}
	return ""
}

func subjectResolutionObservation(resolution SubjectResolution) ChatObservation {
	obs := ChatObservation{ToolCode: chatToolResourceAnalyze, Allowed: true, Mode: "read_only"}
	switch resolution.Status {
	case subjectResolutionApplication:
		obs.ToolCode = chatToolAssetsGet
		obs.Status = EvidenceStatusOK
		obs.Summary = fmt.Sprintf("命中应用 %d 个（非资源实例，未自动取指标）", len(resolution.Applications))
	case subjectResolutionDenied:
		obs.Status = "denied"
		obs.Reason = resolution.Reason
		obs.Summary = "资源匹配查询被拒绝，无法确认对应资源"
	case subjectResolutionUnavailable:
		obs.Status = EvidenceStatusSkipped
		obs.Reason = resolution.Reason
		obs.Summary = "资源匹配查询暂不可用"
	case subjectResolutionFuzzy:
		obs.Status = EvidenceStatusSkipped
		obs.Reason = resolution.Reason
		obs.Summary = fmt.Sprintf("资源名称含糊，候选 %d 个（未自动取证）", len(resolution.Resources)+len(resolution.Applications))
	case subjectResolutionNeedsClarification:
		obs.Status = EvidenceStatusSkipped
		obs.Reason = resolution.Reason
		obs.Summary = "问题指向一类资源但未给出具体名称，请先反问主库或业务名"
	default:
		obs.Status = EvidenceStatusSkipped
		obs.Reason = resolution.Reason
		obs.Summary = "未找到与问题候选词匹配的资源"
	}
	if resolution.Reason == "" {
		obs.Reason = resolution.Status
	}
	obs.Data = map[string]any{
		"subject_resolution_status": resolution.Status,
		"query_terms":               resolution.QueryTerms,
	}
	if len(resolution.Resources) > 0 {
		obs.Data["candidates"] = resolution.Resources
	}
	if len(resolution.Applications) > 0 {
		obs.Data["applications"] = resolution.Applications
	}
	if strings.TrimSpace(resolution.Note) != "" {
		obs.Data["note"] = resolution.Note
	}
	return obs
}

// gatherMultipleSubjectResources 处理问题明确指向多个资源的情况：
// 最多处理 5 个资源，每个资源最多 2 个关键指标，全局并发不超过 3，整体受 chain 超时约束。
func (s *ChatService) gatherMultipleSubjectResources(ctx context.Context, userID string, session *domain.Session, messageID string, data *chatContextData, resolution *SubjectResolution, assets []AssetDetail) {
	if resolution == nil {
		return
	}
	if len(assets) > subjectMaxCandidates {
		for _, extra := range assets[subjectMaxCandidates:] {
			candidate := subjectCandidateFromAsset(extra, "")
			candidate.Analyzed = false
			candidate.Note = "超过单次最多处理 5 个资源，未分析"
			resolution.NotAnalyzed = append(resolution.NotAnalyzed, candidate)
		}
		assets = assets[:subjectMaxCandidates]
	}
	metricsObs := s.checkTool(ctx, userID, chatToolMetricsQuery)
	if !metricsObs.Allowed {
		s.appendToolResult(ctx, userID, session.SessionID, messageID, data, metricsObs)
		for _, asset := range assets {
			candidate := subjectCandidateFromAsset(asset, "")
			candidate.Note = "metrics.query 工具权限不足，未取关键指标"
			resolution.NotAnalyzed = append(resolution.NotAnalyzed, candidate)
		}
		return
	}
	type loadedResource struct {
		asset    AssetDetail
		resource *AssetContext
	}
	loaded := make([]loadedResource, 0, len(assets))
	failedLoads := 0
	for _, asset := range assets {
		data.Resource = nil
		baseObs := ChatObservation{ToolCode: chatToolResourceAnalyze, Allowed: true, Mode: "read_only"}
		ok := s.loadResourceObservation(ctx, userID, session, messageID, data, subjectAssetLookupID(asset), baseObs)
		if !ok || data.Resource == nil {
			// 读取失败/无权限时不展示搜索命中的名称，避免泄露是否存在。
			failedLoads++
			continue
		}
		loaded = append(loaded, loadedResource{asset: asset, resource: data.Resource})
	}
	data.Resource = nil
	if len(loaded) == 0 {
		resolution.Resources = nil
		if resolution.Note == "" {
			resolution.Note = "多个候选资源均读取失败，回答时说明无法确认这些资源。"
		}
		return
	}
	if failedLoads > 0 {
		resolution.Note = appendSubjectNote(resolution.Note, "部分候选资源读取失败或无权访问，未分析")
	}

	type metricTask struct {
		resourceIndex int
		query         MetricEvidenceQuery
		result        *MetricEvidenceResult
		observation   *ChatObservation
	}
	tasks := make([]metricTask, 0, len(loaded)*subjectMaxMetricsPerResource)
	sessionCtx := domain.SessionContext{}
	if session != nil {
		sessionCtx = session.Context
	}
	for resourceIndex, item := range loaded {
		queries := deriveFreeQuestionMetricQueriesForContext(item.resource, sessionCtx, data.AnalysisWindow, s.now().Unix())
		if len(queries) > subjectMaxMetricsPerResource {
			queries = queries[:subjectMaxMetricsPerResource]
		}
		for _, query := range queries {
			tasks = append(tasks, metricTask{resourceIndex: resourceIndex, query: query})
		}
	}
	if len(tasks) > 0 {
		chainCtx, cancel := context.WithTimeout(ctx, s.evidenceChainBudgetValue())
		defer cancel()
		sem := make(chan struct{}, subjectMultiMetricsConcurrency)
		var wg sync.WaitGroup
		for i := range tasks {
			wg.Add(1)
			go func(index int) {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()
				obs, result := s.executeMetricObservation(chainCtx, userID, tasks[index].query)
				tasks[index].observation = obs
				tasks[index].result = result
			}(i)
		}
		wg.Wait()
	}
	resources := make([]SubjectCandidate, 0, len(loaded))
	for resourceIndex, item := range loaded {
		started, okCount := 0, 0
		for _, task := range tasks {
			if task.resourceIndex != resourceIndex {
				continue
			}
			started++
			if task.observation == nil {
				continue
			}
			obs := *task.observation
			obs.ToolCode = chatToolMetricsQuery
			obs.Mode = metricsObs.Mode
			prefix := "多资源自动取证："
			if name := firstNonEmptyValue(item.resource.Name, item.resource.CloudResourceID, item.resource.ResourceID); name != "" {
				prefix += name + " "
			}
			obs.Summary = prefix + obs.Summary
			s.appendToolResult(ctx, userID, session.SessionID, messageID, data, obs)
			if task.result != nil {
				for _, env := range envelopesFromMetricEvidence(task.result, EvidencePurposeAlertMetric) {
					appendEvidenceEnvelope(data, env)
				}
				appendMetricEvidenceReferences(data, task.result)
				if task.result.Status == EvidenceStatusOK {
					okCount++
				}
			}
		}
		candidate := subjectCandidateFromResource(item.resource, "")
		candidate.Analyzed = okCount > 0 || started > 0
		if started == 0 {
			candidate.Note = "缺少云坐标或可用指标，未取关键指标"
		}
		resources = append(resources, candidate)
	}
	resolution.Resources = resources
	for _, candidate := range resources {
		if candidate.Analyzed {
			resolution.AnalyzedCount++
		}
	}
	if resolution.Note == "" {
		resolution.Note = "问题指向多个资源：已对前 5 个以内的资源逐个取最多 2 个关键指标，其余候选未分析。"
	}
}

func appendSubjectNote(existing, addition string) string {
	existing = strings.TrimSpace(existing)
	addition = strings.TrimSpace(addition)
	switch {
	case existing == "":
		return addition
	case addition == "":
		return existing
	default:
		return existing + "；" + addition
	}
}
