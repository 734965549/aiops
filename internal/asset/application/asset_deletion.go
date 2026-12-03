package application

import (
	"context"
	"strings"

	apperr "github.com/734965549/aiops/pkg/errors"
)

// ResourceDeletionBlocker 是删除资源前必须处理的一类阻塞项明细。
type ResourceDeletionRelationDTO struct {
	RelationID      string `json:"relation_id"`
	RelationType    string `json:"relation_type"`
	Origin          string `json:"origin"`
	Direction       string `json:"direction"` // outgoing=本资源为源 / incoming=本资源为目标
	PeerResourceID  string `json:"peer_resource_id"`
	PeerResourceName string `json:"peer_resource_name"`
	CreatedAt       int64  `json:"created_at"`
}

type ResourceDeletionPrecheckDTO struct {
	ResourceID     string                         `json:"resource_id"`
	ResourceName   string                         `json:"resource_name"`
	Deletable      bool                           `json:"deletable"`
	Relations      []ResourceDeletionRelationDTO  `json:"relations"`
	MatchRuleCount int64                          `json:"match_rule_count"`
}

// GetResourceDeletionPrecheck 汇总删除资源的阻塞项明细，供前端删除向导展示与操作。
func (s *AssetService) GetResourceDeletionPrecheck(ctx context.Context, id string) (*ResourceDeletionPrecheckDTO, error) {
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
	out := &ResourceDeletionPrecheckDTO{
		ResourceID: res.ID, ResourceName: topologyResourceName(*res), Deletable: true,
		Relations: []ResourceDeletionRelationDTO{},
	}
	if s.relations != nil {
		relations, err := s.relations.ListByResourceIDs(ctx, []string{id})
		if err != nil {
			return nil, wrapAssetError(err, "load resource relations failed")
		}
		peerIDs := make([]string, 0, len(relations))
		for _, rel := range relations {
			peer := rel.TargetResourceID
			if peer == id {
				peer = rel.SourceResourceID
			}
			peerIDs = append(peerIDs, peer)
		}
		peerNames := s.loadResourceNames(ctx, peerIDs)
		for _, rel := range relations {
			direction := "outgoing"
			peer := rel.TargetResourceID
			if rel.TargetResourceID == id {
				direction = "incoming"
				peer = rel.SourceResourceID
			}
			out.Relations = append(out.Relations, ResourceDeletionRelationDTO{
				RelationID: rel.ID, RelationType: rel.RelationType, Origin: rel.Origin,
				Direction: direction, PeerResourceID: peer, PeerResourceName: peerNames[peer],
				CreatedAt: rel.CreatedAt.Unix(),
			})
		}
	}
	if s.rules != nil {
		count, err := s.rules.CountByResourceID(ctx, id)
		if err != nil {
			return nil, wrapAssetError(err, "count resource match rules failed")
		}
		out.MatchRuleCount = count
	}
	if len(out.Relations) > 0 || out.MatchRuleCount > 0 {
		out.Deletable = false
	}
	return out, nil
}

func (s *AssetService) loadResourceNames(ctx context.Context, ids []string) map[string]string {
	out := map[string]string{}
	seen := map[string]bool{}
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		res, err := s.resources.GetByID(ctx, id)
		if err != nil || res == nil {
			continue
		}
		out[id] = topologyResourceName(*res)
	}
	return out
}

// ApplicationDeletionPrecheckDTO 应用删除阻塞项汇总。
type ApplicationDeletionPrecheckDTO struct {
	ApplicationID          string   `json:"application_id"`
	ApplicationName        string   `json:"application_name"`
	Deletable              bool     `json:"deletable"`
	ResourceCount          int64    `json:"resource_count"`
	ResourceNames          []string `json:"resource_names,omitempty"`
	RelationCount          int64    `json:"relation_count"`
	MatchRuleCount         int64    `json:"match_rule_count"`
	OpenAlertCount         int64    `json:"open_alert_count"`
	InspectionPolicyCount  int64    `json:"inspection_policy_count"`
	CascadeRequired        bool     `json:"cascade_required"`
}

// GetApplicationDeletionPrecheck 汇总删除应用的阻塞项与后果；资源/规则/关系级联删除，
// 告警解除关联、巡检策略移出范围——后两者是删除后果，不再阻塞删除。
func (s *AssetService) GetApplicationDeletionPrecheck(ctx context.Context, id string) (*ApplicationDeletionPrecheckDTO, error) {
	if s == nil || s.apps == nil || s.resources == nil {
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
	out := &ApplicationDeletionPrecheckDTO{
		ApplicationID: app.ID, ApplicationName: app.Name, Deletable: true,
		ResourceNames: []string{},
	}
	resources, err := s.resources.ListByApplicationID(ctx, id)
	if err != nil {
		return nil, wrapAssetError(err, "list application resources failed")
	}
	out.ResourceCount = int64(len(resources))
	resourceIDs := make([]string, 0, len(resources))
	for _, res := range resources {
		resourceIDs = append(resourceIDs, res.ID)
		if len(out.ResourceNames) < 20 {
			out.ResourceNames = append(out.ResourceNames, topologyResourceName(res))
		}
	}
	if s.relations != nil && len(resourceIDs) > 0 {
		relations, err := s.relations.ListByResourceIDs(ctx, resourceIDs)
		if err != nil {
			return nil, wrapAssetError(err, "load application resource relations failed")
		}
		out.RelationCount = int64(len(relations))
	}
	if s.rules != nil {
		count, err := s.rules.CountByApplicationID(ctx, id)
		if err != nil {
			return nil, wrapAssetError(err, "count application match rules failed")
		}
		out.MatchRuleCount = count
	}
	if s.refChecker != nil {
		alertCount, err := s.refChecker.CountAlertsByApplicationID(ctx, id)
		if err != nil {
			return nil, wrapAssetError(err, "count application alert references failed")
		}
		out.OpenAlertCount = alertCount
		policyCount, err := s.refChecker.CountInspectionPoliciesByApplicationID(ctx, id)
		if err != nil {
			return nil, wrapAssetError(err, "count application inspection policy references failed")
		}
		out.InspectionPolicyCount = policyCount
	}
	out.CascadeRequired = out.ResourceCount > 0 || out.MatchRuleCount > 0 || out.OpenAlertCount > 0 || out.InspectionPolicyCount > 0
	// 开放告警/巡检策略不再是删除阻塞项：级联删除会解除告警关联、把应用移出策略 scope。
	// 预检保留计数供前端明示后果，由 confirm_text=DELETE 承担确认门槛。
	return out, nil
}

// CascadeDeleteApplicationExecutor 在单事务内完成应用级联删除。
type CascadeDeleteApplicationExecutor interface {
	CascadeDeleteApplicationAtomic(ctx context.Context, applicationID string) (*CascadeDeleteApplicationStats, error)
}

type CascadeDeleteApplicationStats struct {
	RelationsDeleted  int64 `json:"relations_deleted"`
	MatchRulesDeleted int64 `json:"match_rules_deleted"`
	ResourcesDeleted  int64 `json:"resources_deleted"`
	// AlertsDetached 是解除应用关联的告警数（含未关闭）；PoliciesUpdated 是
	// scope 被移除该应用的巡检策略数。两者是删除后果而非阻塞项。
	AlertsDetached  int64 `json:"alerts_detached"`
	PoliciesUpdated int64 `json:"policies_updated"`
}

// CascadeDeleteApplication 级联删除应用：资源关系/匹配规则/资源随应用一并删除，
// 全部告警解除应用关联、巡检策略把应用移出 scope。无硬阻塞项；confirmText 必须为大写 DELETE。
func (s *AssetService) CascadeDeleteApplication(ctx context.Context, id string, actor Actor, confirmText string) (*CascadeDeleteApplicationStats, error) {
	if s == nil || s.apps == nil || s.resources == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "asset service is not enabled")
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, apperr.New(apperr.CodeInvalidArgument, "id is required")
	}
	if strings.TrimSpace(confirmText) != "DELETE" {
		return nil, apperr.New(apperr.CodeInvalidArgument, "confirm_text must be DELETE")
	}
	executor, ok := s.deleteExecutor.(CascadeDeleteApplicationExecutor)
	if !ok || executor == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "cascade delete is not enabled")
	}
	stats, err := executor.CascadeDeleteApplicationAtomic(ctx, id)
	if err != nil {
		return nil, wrapAssetError(err, "cascade delete application failed")
	}
	s.recordAudit(ctx, "application", id, actor.UserID, AuditDeleteApplication, map[string]any{
		"result": "success", "cascade": true,
		"relations_deleted": stats.RelationsDeleted, "match_rules_deleted": stats.MatchRulesDeleted,
		"resources_deleted": stats.ResourcesDeleted, "alerts_detached": stats.AlertsDetached,
		"policies_updated": stats.PoliciesUpdated,
	})
	return stats, nil
}
