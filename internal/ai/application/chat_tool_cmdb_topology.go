package application

import (
	"context"
	"strings"
	"unicode/utf8"

	"github.com/734965549/aiops/internal/ai/domain"
	"github.com/734965549/aiops/pkg/logger"
)

// cmdb.topology.get：CMDB 资源关系拓扑自由查询（只读）。
// 与 topology.get（服务调用拓扑）区分：本工具读取 CMDB 手工/云同步/织网 T1+ 资源关系，
// 数据范围由 asset 用例层按当前用户对象级校验，不绕过权限。

type chatCMDBTopologyParams struct {
	ResourceID        string `json:"resource_id"`
	CloudResourceID   string `json:"cloud_resource_id"`
	AccountID         string `json:"account_id"`
	Region            string `json:"region"`
	CloudResourceType string `json:"cloud_resource_type"`
	ApplicationID     string `json:"application_id"`
	MaxNodes          int    `json:"max_nodes"`
	MaxEdges          int    `json:"max_edges"`
}

const (
	cmdbToolDefaultMaxNodes = 20
	cmdbToolDefaultMaxEdges = 30
	cmdbToolMaxNodes        = 50
	cmdbToolMaxEdges        = 100
)

func buildCMDBTopologyQuery(resource *AssetContext, raw map[string]any) (CMDBTopologyQuery, string, string) {
	params := chatCMDBTopologyParams{}
	if _, err := decodeToolParams(raw, &params); err != nil {
		return CMDBTopologyQuery{}, chatObservationStatusInvalidArgument, "invalid cmdb.topology.get params"
	}
	query := CMDBTopologyQuery{
		ResourceID:        strings.TrimSpace(params.ResourceID),
		CloudResourceID:   strings.TrimSpace(params.CloudResourceID),
		AccountID:         strings.TrimSpace(params.AccountID),
		Region:            strings.TrimSpace(params.Region),
		CloudResourceType: strings.ToLower(strings.TrimSpace(params.CloudResourceType)),
		ApplicationID:     strings.TrimSpace(params.ApplicationID),
		MaxNodes:          params.MaxNodes,
		MaxEdges:          params.MaxEdges,
	}
	if resource != nil {
		if query.ResourceID == "" {
			query.ResourceID = strings.TrimSpace(resource.ResourceID)
		}
		if query.CloudResourceID == "" {
			query.CloudResourceID = strings.TrimSpace(resource.CloudResourceID)
		}
		if query.AccountID == "" {
			query.AccountID = strings.TrimSpace(resource.AccountID)
		}
		if query.Region == "" {
			query.Region = strings.TrimSpace(resource.Region)
		}
		if query.CloudResourceType == "" {
			query.CloudResourceType = strings.ToLower(strings.TrimSpace(resource.CloudResourceType))
		}
		if query.ApplicationID == "" && !strings.HasPrefix(strings.TrimSpace(resource.ApplicationID), "cloud-") {
			query.ApplicationID = strings.TrimSpace(resource.ApplicationID)
		}
	}
	if strings.HasPrefix(query.ApplicationID, "cloud-") {
		query.ApplicationID = ""
	}
	if query.ResourceID == "" && query.ApplicationID == "" && (query.CloudResourceID == "" || query.AccountID == "") {
		return CMDBTopologyQuery{}, "skipped", "no_resource_anchor"
	}
	for _, field := range []string{query.ResourceID, query.CloudResourceID, query.AccountID, query.Region, query.CloudResourceType, query.ApplicationID} {
		if utf8.RuneCountInString(field) > chatMetricMaxIdentityRunes {
			return CMDBTopologyQuery{}, chatObservationStatusInvalidArgument, "cmdb topology query field is too long"
		}
	}
	if query.MaxNodes <= 0 {
		query.MaxNodes = cmdbToolDefaultMaxNodes
	}
	if query.MaxNodes > cmdbToolMaxNodes {
		query.MaxNodes = cmdbToolMaxNodes
	}
	if query.MaxEdges <= 0 {
		query.MaxEdges = cmdbToolDefaultMaxEdges
	}
	if query.MaxEdges > cmdbToolMaxEdges {
		query.MaxEdges = cmdbToolMaxEdges
	}
	return query, "", ""
}

// refreshCMDBTopologyObservation 读取 CMDB 资源关系拓扑并写入观测。
func (s *ChatService) refreshCMDBTopologyObservation(ctx context.Context, userID string, session *domain.Session, data *chatContextData, params map[string]any) bool {
	obs := s.checkTool(ctx, userID, chatToolCMDBTopologyGet)
	if !obs.Allowed {
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	if s.cmdbTopology == nil {
		obs.Status = "skipped"
		obs.Reason = "cmdb topology reader is not configured"
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	query, status, reason := buildCMDBTopologyQuery(data.Resource, params)
	if status != "" {
		obs.Status = status
		obs.Reason = reason
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	result, err := s.cmdbTopology.Get(ctx, userID, query)
	if err != nil {
		logger.From(ctx).Warn("ai chat cmdb topology query failed", logger.Error(err))
		obs.Status = EvidenceStatusError
		obs.Reason = "cmdb topology query failed"
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	if result == nil {
		obs.Status = EvidenceStatusError
		obs.Reason = "empty cmdb topology result"
		s.appendToolResult(ctx, userID, session.SessionID, "", data, obs)
		return false
	}
	result = finalizeCMDBTopologyEvidence(ctx, s.cmdbTopologyStore, query, result, s.evidencePayloadMaxBytes)
	if result.EvidenceID != "" {
		appendEvidenceEnvelope(data, EvidenceEnvelope{
			EvidenceID: result.EvidenceID, Type: EvidenceTypeCMDBTopology,
			Subject: result.AnchorResourceID, Status: result.Status,
			Purpose: EvidenceTypeCMDBTopology, Payload: result, CollectedAt: result.CollectedAt,
		})
	}
	built := buildScenarioCMDBTopologyObservation(result)
	built.ToolCode = chatToolCMDBTopologyGet
	built.Allowed = true
	built.Mode = obs.Mode
	s.appendToolResult(ctx, userID, session.SessionID, "", data, built)
	return built.Status == EvidenceStatusOK
}
