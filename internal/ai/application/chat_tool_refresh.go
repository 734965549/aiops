package application

import (
	"context"
	"fmt"
	"strings"

	"github.com/734965549/aiops/internal/ai/domain"
	"github.com/734965549/aiops/pkg/logger"
)

// 循环内只读工具的取数实现（自 chat_loop.go 迁入，批次 4.2a）。
// 这些函数是新旧引擎共享的工具执行 backbone——v2 原生工具注册表
//（chat_tool_registry.go）与 legacy 文本循环共用；legacy 内核删除后
// 由注册表独占持有。

func (s *ChatService) refreshAlertObservation(ctx context.Context, userID string, session *domain.Session, data *chatContextData) bool {
	obs := s.checkTool(ctx, userID, chatToolAlarmAnalyze)
	if !obs.Allowed {
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	alertID := strings.TrimSpace(session.Context.AlertID)
	if alertID == "" || s.alerts == nil {
		obs.Status = "denied"
		obs.Reason = "no alert context"
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	alert, err := s.alerts.GetForAnalysis(ctx, userID, alertID)
	if err != nil {
		obs.Status = "error"
		obs.Reason = "alert_load_failed"
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	data.Alert = alert
	obs.Status = "ok"
	obs.Summary = "已重新读取告警快照"
	s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
	return true
}

// resolveMetricResource 读取 metrics.query 的 resource_id 参数并加载资源上下文。
// 必须走 AssetReader.GetForAnalysis（自带对象级数据范围校验），拒绝时不返回资源信息。
func (s *ChatService) resolveMetricResource(ctx context.Context, userID string, params map[string]any) (*AssetContext, string, string) {
	resourceID, _ := params["resource_id"].(string)
	resourceID = strings.TrimSpace(resourceID)
	if resourceID == "" {
		return nil, "", ""
	}
	if s.assets == nil {
		return nil, EvidenceStatusSkipped, "resource reader is not configured"
	}
	resource, err := s.assets.GetForAnalysis(ctx, userID, resourceID)
	if err != nil {
		status, reason := resourceLoadFailure(err)
		logger.From(ctx).Warn("ai chat metric resource load failed",
			logger.String("resource_id", resourceID),
			logger.String("status", status),
			logger.String("reason", reason),
			logger.Error(err))
		return nil, status, reason
	}
	if resource == nil {
		return nil, EvidenceStatusError, "empty resource context"
	}
	return resource, "", ""
}

// refreshMetricObservation 按模型参数（缺省回退告警推导与当前页面资源上下文）重新采集指标证据。
// resource_id 经 resolveMetricResource 校验数据范围后，优先于告警推导。
func (s *ChatService) refreshMetricObservation(ctx context.Context, userID string, session *domain.Session, data *chatContextData, params map[string]any) bool {
	obs := s.checkTool(ctx, userID, chatToolMetricsQuery)
	if !obs.Allowed {
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	explicitResource, status, reason := s.resolveMetricResource(ctx, userID, params)
	if status != "" {
		obs.Status = status
		obs.Reason = reason
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	query, status, reason := buildMetricEvidenceQueryWithWindow(data.Alert, data.Resource, explicitResource, params, s.now().Unix(), s.analysisWindowFor(session, data))
	if status != "" {
		obs.Status = status
		obs.Reason = reason
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	metricObs, evidence := s.executeMetricObservation(ctx, userID, query)
	if metricObs == nil {
		obs.Status = "skipped"
		obs.Reason = "metric evidence collector is not configured"
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	metricObs.Mode = obs.Mode
	s.appendToolResult(ctx, userID, session.SessionID, "", data, *metricObs)
	if evidence == nil || metricObs.Status != EvidenceStatusOK {
		return false
	}
	data.Evidence = evidence
	if evidence != nil {
		for _, env := range envelopesFromMetricEvidence(evidence, EvidencePurposeAlertMetric) {
			appendEvidenceEnvelope(data, env)
		}
	}
	appendMetricEvidenceReferences(data, evidence)
	return true
}

// refreshAlertRulesObservation 查询告警规则（规则体检）。
func (s *ChatService) refreshAlertRulesObservation(ctx context.Context, userID string, session *domain.Session, data *chatContextData, params map[string]any) bool {
	obs := s.checkTool(ctx, userID, chatToolAlertRulesList)
	if !obs.Allowed {
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	if s.alertRules == nil {
		obs.Status = "skipped"
		obs.Reason = "alert rule query is not configured"
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	query, status, reason := buildAlertRuleQuery(data.Alert, data.Resource, params)
	if status != "" {
		obs.Status = status
		obs.Reason = reason
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	result, err := s.alertRules.List(ctx, userID, query)
	if err != nil {
		logger.From(ctx).Warn("ai chat alert rules query failed", logger.Error(err))
		obs.Status = EvidenceStatusError
		obs.Reason = "alert rules query failed"
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	if result == nil {
		obs.Status = EvidenceStatusError
		obs.Reason = "empty alert rule result"
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	obs.Status = result.Status
	if obs.Status == "" {
		obs.Status = EvidenceStatusOK
	}
	obs.Reason = result.Reason
	obs.EvidenceID = result.EvidenceID
	if obs.Status == EvidenceStatusOK {
		rules := capAlertRulesForObservation(result.Rules)
		if len(rules) == 0 {
			obs.Summary = fmt.Sprintf("未查到告警规则（%s，按当前查询条件）", query.Namespace)
		} else {
			obs.Summary = fmt.Sprintf("告警规则 %d 条（%s）", len(rules), query.Namespace)
		}
		obs.Data = map[string]any{
			"namespace": query.Namespace, "rule_count": len(rules),
			"scope_note": "仅代表本次查询条件（account_id/region/namespace/keyword）范围内结果；rule_count=0/skipped/error 只能表述为“未查到告警规则”，不得推断未被规则覆盖或不存在告警",
			"evidence_id": result.EvidenceID, "rules": rules,
		}
		appendRuleEvidenceReference(data, result.EvidenceID)
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return true
	}
	obs.Summary = "告警规则查询 " + obs.Status
	s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
	return false
}

// refreshAccountsObservation 在循环内重新执行账号发现；未装配时返回 skipped 观测。
func (s *ChatService) refreshAccountsObservation(ctx context.Context, userID string, session *domain.Session, data *chatContextData) bool {
	obs := s.checkTool(ctx, userID, chatToolAccountsList)
	if !obs.Allowed {
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	if s.accounts == nil {
		obs.Status = "skipped"
		obs.Reason = "account discovery is not configured"
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	return s.loadAccountObservation(ctx, userID, session, "", data, obs)
}

// refreshResourceObservation 在循环内重新读取资源上下文；支持可选 resource_id 切换分析资源。
// resource_id 经 AssetReader.GetForAnalysis 读取并做对象级数据范围校验，拒绝时不返回资源信息。
func (s *ChatService) refreshResourceObservation(ctx context.Context, userID string, session *domain.Session, data *chatContextData, raw map[string]any) bool {
	obs := s.checkTool(ctx, userID, chatToolResourceAnalyze)
	if !obs.Allowed {
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	resourceID := strings.TrimSpace(session.Context.ResourceID)
	if len(raw) > 0 {
		params := chatResourceAnalyzeParams{}
		if _, err := decodeToolParams(raw, &params); err != nil {
			obs.Status = chatObservationStatusInvalidArgument
			obs.Reason = "invalid resource.analyze params"
			s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
			return false
		}
		if explicit := strings.TrimSpace(params.ResourceID); explicit != "" {
			if len([]rune(explicit)) > chatMetricMaxIdentityRunes {
				obs.Status = chatObservationStatusInvalidArgument
				obs.Reason = "resource_id is too long"
				s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
				return false
			}
			resourceID = explicit
		}
	}
	if resourceID == "" {
		obs.Status = "skipped"
		obs.Reason = "no_resource"
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	if s.assets == nil {
		obs.Status = "skipped"
		obs.Reason = "resource reader is not configured"
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	return s.loadResourceObservation(ctx, userID, session, "", data, resourceID, obs)
}

// refreshResourcesObservation 按账号发现云同步资源，供模型获取实例维度。
func (s *ChatService) refreshResourcesObservation(ctx context.Context, userID string, session *domain.Session, data *chatContextData, params map[string]any) bool {
	obs := s.checkTool(ctx, userID, chatToolResourcesList)
	if !obs.Allowed {
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	if s.resources == nil {
		obs.Status = "skipped"
		obs.Reason = "resource discovery is not configured"
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	query, status, reason := buildResourceListQuery(data.Resource, params)
	if status != "" {
		obs.Status = status
		obs.Reason = reason
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	result, err := s.resources.List(ctx, userID, query)
	if err != nil {
		logger.From(ctx).Warn("ai chat resource discovery failed", logger.Error(err))
		obs.Status = EvidenceStatusError
		obs.Reason = "resource discovery failed"
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	if result == nil {
		obs.Status = EvidenceStatusError
		obs.Reason = "empty resource list result"
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	obs.Status = result.Status
	if obs.Status == "" {
		obs.Status = EvidenceStatusOK
	}
	obs.Reason = result.Reason
	if obs.Status != EvidenceStatusOK {
		obs.Summary = "资源发现 " + obs.Status
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	resources := make([]ResourceSummary, 0, len(result.Resources))
	for _, item := range result.Resources {
		resources = append(resources, EnrichResourceSummary(item))
	}
	obs.Summary = fmt.Sprintf("云同步资源 %d 个（账号 %s）", len(resources), query.AccountID)
	obs.Data = map[string]any{
		"account_id": query.AccountID, "resource_type": query.ResourceType,
		"region": query.Region, "resource_count": len(resources), "resources": resources,
	}
	s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
	return true
}

// EnrichResourceSummary 用服务端推导结果补齐 namespace/主维度，并清空仅供推导的标签。
// 规则体检在资源发现兜底时复用同一推导口径，保证维度名与 metrics.query 一致。
func EnrichResourceSummary(item ResourceSummary) ResourceSummary {
	selector := deriveResourceCloudSelector(&AssetContext{
		CloudResourceType: item.CloudResourceType,
		CloudResourceID:   item.CloudResourceID,
		Labels:            item.Labels,
	})
	if item.Namespace == "" {
		item.Namespace = selector.Namespace
	}
	if item.DimensionName == "" {
		item.DimensionName = selector.DimensionName
	}
	if item.DimensionValue == "" {
		item.DimensionValue = selector.DimensionValue
	}
	if item.Engine == "" {
		item.Engine = strings.TrimSpace(item.Labels["engine"])
	}
	item.Labels = nil
	return item
}
