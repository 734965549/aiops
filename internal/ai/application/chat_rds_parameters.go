package application

import (
	"context"
	"fmt"
	"strings"

	"github.com/734965549/aiops/internal/ai/domain"
	"github.com/734965549/aiops/pkg/logger"
)

// rds.parameters.query 工具执行器（证据完备性 P1-6，design §7.2）：
// 查询实例当前生效的参数配置（白名单内），证据按独立快照 fail-closed 落库后进模型。
// 参数溯源：实例坐标与备份查询同一推导口径（告警标签/资源上下文回退）；
// 参数名只能取白名单，非白名单请求直接 invalid_argument，不下发端口。

type chatRDSParametersParams struct {
	AccountID  string   `json:"account_id"`
	Region     string   `json:"region"`
	ProjectID  string   `json:"project_id"`
	InstanceID string   `json:"instance_id"`
	Names      []string `json:"names"`
}

// buildRDSParametersQuery 解析参数查询输入：坐标推导与 rds.backup.query 同一口径，
// names 逐项白名单校验——只要出现非白名单名即整体拒绝（防止模型编造参数名）。
func buildRDSParametersQuery(alert *AlertContext, resource *AssetContext, raw map[string]any, timezone string) (RDSParametersQuery, string, string) {
	params := chatRDSParametersParams{}
	if _, err := decodeToolParams(raw, &params); err != nil {
		return RDSParametersQuery{}, chatObservationStatusInvalidArgument, "invalid rds.parameters.query params"
	}
	query := RDSParametersQuery{
		AccountID:  strings.TrimSpace(params.AccountID),
		Region:     strings.TrimSpace(params.Region),
		ProjectID:  strings.TrimSpace(params.ProjectID),
		InstanceID: strings.TrimSpace(params.InstanceID),
		Timezone:   strings.TrimSpace(timezone),
	}
	for _, name := range params.Names {
		trimmed := strings.TrimSpace(name)
		if trimmed == "" {
			continue
		}
		if !RDSParametersWhitelisted(trimmed) {
			return RDSParametersQuery{}, chatObservationStatusInvalidArgument, "parameter name not in whitelist: " + trimmed
		}
		query.Names = append(query.Names, trimmed)
	}
	var labels map[string]string
	if alert != nil {
		labels = alert.Labels
	}
	if query.AccountID == "" {
		query.AccountID = strings.TrimSpace(labels["account_id"])
	}
	if query.AccountID == "" && resource != nil {
		query.AccountID = strings.TrimSpace(resource.AccountID)
	}
	if query.Region == "" {
		query.Region = strings.TrimSpace(labels["region"])
	}
	if query.Region == "" && resource != nil {
		query.Region = strings.TrimSpace(resource.Region)
	}
	if query.ProjectID == "" {
		query.ProjectID = strings.TrimSpace(labels["project_id"])
	}
	if query.ProjectID == "" && resource != nil && resource.Labels != nil {
		query.ProjectID = strings.TrimSpace(resource.Labels["project_id"])
	}
	if query.InstanceID == "" {
		for _, key := range []string{"rds_instance_id", "rds_cluster_id", "cloud_resource_id"} {
			if value := strings.TrimSpace(labels[key]); value != "" {
				query.InstanceID = value
				break
			}
		}
	}
	if query.InstanceID == "" && resource != nil {
		for _, key := range []string{"rds_instance_id", "rds_cluster_id"} {
			if resource.Labels != nil {
				if value := strings.TrimSpace(resource.Labels[key]); value != "" {
					query.InstanceID = value
					break
				}
			}
		}
		if query.InstanceID == "" {
			query.InstanceID = strings.TrimSpace(resource.CloudResourceID)
		}
	}
	if query.AccountID == "" {
		return query, EvidenceStatusSkipped, "no_account"
	}
	if query.Region == "" {
		return query, EvidenceStatusSkipped, "no_region"
	}
	if query.InstanceID == "" {
		return query, EvidenceStatusSkipped, "no_instance_id"
	}
	if !rdsBackupInstanceIDPattern.MatchString(query.InstanceID) {
		return query, chatObservationStatusInvalidArgument, "invalid rds parameters instance_id"
	}
	return query, "", ""
}

// refreshRDSParametersObservation 查询实例参数配置并把证据快照送入诊断上下文。
func (s *ChatService) refreshRDSParametersObservation(ctx context.Context, userID string, session *domain.Session, data *chatContextData, raw map[string]any) bool {
	obs := s.checkTool(ctx, userID, chatToolRDSParametersQuery)
	if !obs.Allowed {
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	if s.rdsParameters == nil {
		obs.Status = EvidenceStatusSkipped
		obs.Reason = "rds parameters collector is not configured"
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	query, status, reason := buildRDSParametersQuery(data.Alert, data.Resource, raw, s.timezone)
	if status != "" {
		obs.Status = status
		obs.Reason = reason
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	result, err := s.rdsParameters.Query(ctx, userID, query)
	if err != nil {
		logger.From(ctx).Warn("ai rds parameters query failed", logger.Error(err))
		obs.Status = EvidenceStatusError
		obs.Reason = "rds parameters query failed"
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	if result == nil {
		obs.Status = EvidenceStatusError
		obs.Reason = "empty rds parameters result"
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	// 证据定稿：补齐资源坐标元数据、签发 evidence_id 并 fail-closed 落库。
	evidenceQuery, skip := derivePostgresEvidenceQuery(data.Alert, data.Resource)
	if skip != "" {
		evidenceQuery = PostgresEvidenceQuery{
			AccountID: query.AccountID, Region: query.Region,
			ProjectID: query.ProjectID, InstanceID: query.InstanceID,
		}
	}
	result = finalizeRDSParametersEvidence(ctx, s.postgresStore, evidenceQuery, result, s.postgresPayloadMaxBytes)
	obs.Status = result.Status
	obs.Reason = result.Reason
	obs.EvidenceID = result.EvidenceID
	obs.Summary = rdsParametersSummary(result)
	obs.Data = map[string]any{
		"status": result.Status, "reason": result.Reason, "evidence_id": result.EvidenceID,
		"schema_version": result.SchemaVersion, "instance_id": result.InstanceID,
		"collected_at": result.CollectedAt,
		"requested_names": result.RequestedNames, "missing_names": result.MissingNames,
		"parameters": result.Parameters, "limitations": result.Limitations,
		"time_note": "参数值是查询时刻实例当前生效配置；log_disconnections/log_min_duration_statement/idle_in_transaction_session_timeout 等真实值是判断会话断开与超时行为的一手证据，未返回不得臆造默认值。",
	}
	s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
	if result.EvidenceID != "" {
		appendEvidenceEnvelope(data, EvidenceEnvelope{
			EvidenceID: result.EvidenceID, Type: "rds_parameters", Status: result.Status,
			Subject: result.ResourceID, WindowStart: result.WindowStart, WindowEnd: result.WindowEnd,
			CollectedAt: result.CollectedAt, Payload: result, Purpose: "rds_parameters_query",
		})
	}
	return obs.Status == EvidenceStatusOK
}

func rdsParametersSummary(result *RDSParametersEvidenceResult) string {
	if result == nil {
		return "RDS 参数证据为空"
	}
	if result.Status != EvidenceStatusOK {
		return fmt.Sprintf("RDS 参数证据 %s（%s）", result.Status, result.Reason)
	}
	missing := ""
	if len(result.MissingNames) > 0 {
		missing = fmt.Sprintf("，%d 项未返回", len(result.MissingNames))
	}
	return fmt.Sprintf("RDS 参数证据 ok（实例 %s，命中参数 %d 项%s）",
		result.InstanceID, len(result.Parameters), missing)
}
