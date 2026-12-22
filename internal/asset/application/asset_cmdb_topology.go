package application

import (
	"context"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/asset/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

// CMDB 拓扑证据读取面（AI 诊断第三段）：以告警资源/应用为锚点，返回一跳
// 资源关系与云同步派生关系，供 AI 诊断按信任级消费。与拓扑展示页不同，
// 这里保留边的溯源字段（evidence_refs/ai_run_id/confidence/reasoning_summary）。
const (
	CMDBTopologyDefaultMaxNodes = 20
	CMDBTopologyDefaultMaxEdges = 30
	cmdbTopologyHardMaxNodes    = 50
	cmdbTopologyHardMaxEdges    = 100

	CMDBTopologyEvidenceStatusOK                  = "ok"
	CMDBTopologyEvidenceStatusUnregistered        = "unregistered"
	CMDBTopologyEvidenceStatusAmbiguous           = "ambiguous"
	CMDBTopologyEvidenceStatusNoAnchor            = "no_anchor"
	CMDBTopologyEvidenceStatusApplicationNotFound = "application_not_found"
	CMDBTopologyEvidenceStatusNoResources         = "no_resources"
)

type CMDBTopologyEvidenceQuery struct {
	ResourceID        string
	CloudResourceID   string
	AccountID         string
	Region            string
	CloudResourceType string
	ApplicationID     string
	MaxNodes          int
	MaxEdges          int
}

type CMDBTopologyEvidenceNode struct {
	ResourceID        string `json:"resource_id"`
	Name              string `json:"name"`
	ApplicationID     string `json:"application_id,omitempty"`
	ApplicationName   string `json:"application_name,omitempty"`
	ResourceType      string `json:"resource_type,omitempty"`
	CloudResourceType string `json:"cloud_resource_type,omitempty"`
	CloudResourceID   string `json:"cloud_resource_id,omitempty"`
	Region            string `json:"region,omitempty"`
	SyncStatus        string `json:"sync_status,omitempty"`
	Source            string `json:"source,omitempty"`
	TrustLevel        string `json:"trust_level,omitempty"`
	Anchor            bool   `json:"anchor,omitempty"`
}

type CMDBTopologyEvidenceEdge struct {
	EdgeID           string   `json:"edge_id"`
	SourceResourceID string   `json:"source_resource_id"`
	SourceName       string   `json:"source_name"`
	TargetResourceID string   `json:"target_resource_id"`
	TargetName       string   `json:"target_name"`
	RelationType     string   `json:"relation_type"`
	Origin           string   `json:"origin"`
	TrustLevel       string   `json:"trust_level"`
	EvidenceRefs     []string `json:"evidence_refs,omitempty"`
	AIRunID          string   `json:"ai_run_id,omitempty"`
	Confidence       *float64 `json:"confidence,omitempty"`
	ReasoningSummary string   `json:"reasoning_summary,omitempty"`
}

type CMDBTopologyEvidenceResult struct {
	Status                  string                     `json:"status"`
	Reason                  string                     `json:"reason,omitempty"`
	AnchorResourceID        string                     `json:"anchor_resource_id,omitempty"`
	AnchorApplicationID     string                     `json:"anchor_application_id,omitempty"`
	Nodes                   []CMDBTopologyEvidenceNode `json:"nodes"`
	Edges                   []CMDBTopologyEvidenceEdge `json:"edges"`
	Truncated               bool                       `json:"truncated"`
	Limitations             []string                   `json:"limitations,omitempty"`
	ExcludedHypothesisEdges int                        `json:"excluded_hypothesis_edges,omitempty"`
	GeneratedAt             int64                      `json:"generated_at"`
}

type cmdbTopologyAnchor struct {
	resource        *domain.Resource
	applicationID   string
	seedIDs         []string
	status          string
	limitations     []string
	deniedResources int
}

// GetCMDBTopologyEvidence 读取锚点资源的一跳 CMDB 拓扑证据。
// 消费门禁与 observability 依赖解析同口径：T0 hypothesis 边不入证据，
// T1+ 边保留并携带 trust_level 供 Prompt 按可信度措辞；对象级数据范围逐资源校验。
func (s *AssetService) GetCMDBTopologyEvidence(ctx context.Context, userID string, q CMDBTopologyEvidenceQuery) (*CMDBTopologyEvidenceResult, error) {
	if s == nil || s.resources == nil || s.apps == nil || s.relations == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "asset service is not enabled")
	}
	q.ResourceID = strings.TrimSpace(q.ResourceID)
	q.CloudResourceID = strings.TrimSpace(q.CloudResourceID)
	q.AccountID = strings.TrimSpace(q.AccountID)
	q.Region = strings.TrimSpace(q.Region)
	q.CloudResourceType = strings.ToLower(strings.TrimSpace(q.CloudResourceType))
	q.ApplicationID = strings.TrimSpace(q.ApplicationID)
	maxNodes, maxEdges := normalizeCMDBTopologyLimits(q.MaxNodes, q.MaxEdges)

	out := &CMDBTopologyEvidenceResult{
		Status:      CMDBTopologyEvidenceStatusOK,
		Nodes:       []CMDBTopologyEvidenceNode{},
		Edges:       []CMDBTopologyEvidenceEdge{},
		GeneratedAt: time.Now().UTC().Unix(),
	}
	anchor, err := s.resolveCMDBTopologyAnchor(ctx, userID, q)
	if err != nil {
		return nil, err
	}
	out.Limitations = append(out.Limitations, anchor.limitations...)
	if anchor.status != "" {
		out.Status, out.Reason = anchor.status, anchor.status
		out.AnchorResourceID = anchor.resourceIDOrEmpty()
		out.AnchorApplicationID = anchor.applicationID
		return out, nil
	}
	if anchor.resource != nil {
		out.AnchorResourceID = anchor.resource.ID
		out.AnchorApplicationID = anchor.resource.ApplicationID
	} else {
		out.AnchorApplicationID = anchor.applicationID
	}

	rows, err := s.resources.ListAll(ctx)
	if err != nil {
		return nil, wrapAssetError(err, "list topology resources failed")
	}
	resourceByID := make(map[string]domain.Resource, len(rows)+len(anchor.seedIDs))
	for _, row := range rows {
		resourceByID[row.ID] = row
	}
	for _, id := range anchor.seedIDs {
		if _, ok := resourceByID[id]; ok {
			continue
		}
		row, loadErr := s.resources.GetByID(ctx, id)
		if loadErr != nil {
			if errors.Is(loadErr, domain.ErrNotFound) {
				continue
			}
			return nil, wrapAssetError(loadErr, "load topology anchor resource failed")
		}
		resourceByID[id] = *row
		rows = append(rows, *row)
	}
	derived := deriveCloudRelations(rows)
	persisted, err := s.relations.ListByResourceIDs(ctx, anchor.seedIDs)
	if err != nil {
		return nil, wrapAssetError(err, "list resource relations failed")
	}
	sort.SliceStable(persisted, func(i, j int) bool {
		ri, rj := cmdbRelationAuthorityRank(persisted[i]), cmdbRelationAuthorityRank(persisted[j])
		if ri != rj {
			return ri < rj
		}
		if !persisted[i].CreatedAt.Equal(persisted[j].CreatedAt) {
			return persisted[i].CreatedAt.Before(persisted[j].CreatedAt)
		}
		return persisted[i].ID < persisted[j].ID
	})
	candidates := make([]domain.ResourceRelation, 0, len(persisted)+len(derived.relations))
	seenEdge := make(map[string]struct{}, len(persisted)+len(derived.relations))
	appendCandidate := func(relation domain.ResourceRelation) {
		if !cmdbEdgeTouchesSeeds(relation, anchor.seedIDs) {
			return
		}
		trust := relation.TrustLevel
		if !domain.IsTrustLevel(trust) {
			trust = domain.DefaultTrustForRelationOrigin(relation.Origin)
		}
		if trust == domain.TrustT0 {
			out.ExcludedHypothesisEdges++
			return
		}
		key := relation.SourceResourceID + "|" + relation.TargetResourceID + "|" + relation.RelationType
		if _, exists := seenEdge[key]; exists {
			return
		}
		seenEdge[key] = struct{}{}
		relation.TrustLevel = trust
		candidates = append(candidates, relation)
	}
	for _, relation := range persisted {
		appendCandidate(relation)
	}
	for _, relation := range derived.relations {
		appendCandidate(relation)
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		ki := candidates[i].SourceResourceID + "|" + candidates[i].TargetResourceID + "|" + candidates[i].RelationType
		kj := candidates[j].SourceResourceID + "|" + candidates[j].TargetResourceID + "|" + candidates[j].RelationType
		return ki < kj
	})

	included := make(map[string]bool, maxNodes)
	orderedIDs := make([]string, 0, maxNodes)
	denied := map[string]bool{}
	missing := 0
	var scopeErr error
	addNode := func(id string) bool {
		if included[id] {
			return true
		}
		if len(orderedIDs) >= maxNodes {
			out.Truncated = true
			return false
		}
		row, ok := resourceByID[id]
		if !ok {
			loaded, loadErr := s.resources.GetByID(ctx, id)
			if loadErr != nil {
				if errors.Is(loadErr, domain.ErrNotFound) {
					missing++
					return false
				}
				scopeErr = wrapAssetError(loadErr, "load topology resource failed")
				return false
			}
			row = *loaded
			resourceByID[id] = row
		}
		if err := s.authorizeResourceAccess(ctx, userID, &row); err != nil {
			if apperr.CodeOf(err) == apperr.CodePermissionDenied {
				denied[id] = true
				return false
			}
			scopeErr = err
			return false
		}
		included[id] = true
		orderedIDs = append(orderedIDs, id)
		return true
	}
	anchorSet := make(map[string]bool, len(anchor.seedIDs))
	for _, id := range anchor.seedIDs {
		anchorSet[id] = true
		if !addNode(id) {
			out.Truncated = true
			break
		}
	}

	appNames := map[string]string{}
	appDenied := false
	appName := func(appID string) string {
		if appID == "" || appDenied {
			return ""
		}
		if name, ok := appNames[appID]; ok {
			return name
		}
		app, appErr := s.apps.GetByID(ctx, appID)
		if appErr != nil {
			if apperr.CodeOf(appErr) == apperr.CodePermissionDenied {
				appDenied = true
				return ""
			}
			return ""
		}
		appNames[appID] = app.Name
		return app.Name
	}

	edges := make([]CMDBTopologyEvidenceEdge, 0, maxEdges)
	for _, relation := range candidates {
		if len(edges) >= maxEdges {
			out.Truncated = true
			break
		}
		if !addNode(relation.SourceResourceID) || !addNode(relation.TargetResourceID) {
			continue
		}
		source, target := resourceByID[relation.SourceResourceID], resourceByID[relation.TargetResourceID]
		trust := relation.TrustLevel
		if !domain.IsTrustLevel(trust) {
			trust = domain.DefaultTrustForRelationOrigin(relation.Origin)
		}
		edges = append(edges, CMDBTopologyEvidenceEdge{
			EdgeID:           relation.ID,
			SourceResourceID: source.ID,
			SourceName:       topologyResourceName(source),
			TargetResourceID: target.ID,
			TargetName:       topologyResourceName(target),
			RelationType:     relation.RelationType,
			Origin:           relation.Origin,
			TrustLevel:       trust,
			EvidenceRefs:     append([]string(nil), relation.EvidenceRefs...),
			AIRunID:          relation.AIRunID,
			Confidence:       relation.Confidence,
			ReasoningSummary: relation.ReasoningSummary,
		})
	}
	nodes := make([]CMDBTopologyEvidenceNode, 0, len(orderedIDs))
	stalePresent := false
	if scopeErr != nil {
		return nil, scopeErr
	}
	for _, id := range orderedIDs {
		row := resourceByID[id]
		if row.SyncStatus == domain.SyncStatusStale {
			stalePresent = true
		}
		trust := row.TrustLevel
		if !domain.IsTrustLevel(trust) {
			trust = domain.DefaultTrustForResourceSource(row.Source, row.Verified)
		}
		nodes = append(nodes, CMDBTopologyEvidenceNode{
			ResourceID: row.ID, Name: topologyResourceName(row),
			ApplicationID: row.ApplicationID, ApplicationName: appName(row.ApplicationID),
			ResourceType: row.ResourceType, CloudResourceType: row.CloudResourceType,
			CloudResourceID: row.CloudResourceID, Region: row.Region,
			SyncStatus: row.SyncStatus, Source: row.Source, TrustLevel: trust,
			Anchor: anchorSet[id],
		})
	}
	out.Nodes, out.Edges = nodes, edges
	if len(edges) == 0 {
		out.Limitations = append(out.Limitations, "cmdb_relation_missing")
	}
	if out.ExcludedHypothesisEdges > 0 {
		out.Limitations = append(out.Limitations, "cmdb_topology_hypothesis_excluded")
	}
	if len(denied) > 0 {
		out.Limitations = append(out.Limitations, "cmdb_topology_some_resources_skipped_by_data_scope")
	}
	if missing > 0 {
		out.Limitations = append(out.Limitations, "cmdb_topology_reference_incomplete")
	}
	if stalePresent {
		out.Limitations = append(out.Limitations, "cmdb_topology_stale_resources_present")
	}
	if out.Truncated {
		out.Limitations = append(out.Limitations, "cmdb_topology_truncated")
	}
	return out, nil
}

func normalizeCMDBTopologyLimits(maxNodes, maxEdges int) (int, int) {
	if maxNodes <= 0 {
		maxNodes = CMDBTopologyDefaultMaxNodes
	}
	if maxNodes > cmdbTopologyHardMaxNodes {
		maxNodes = cmdbTopologyHardMaxNodes
	}
	if maxEdges <= 0 {
		maxEdges = CMDBTopologyDefaultMaxEdges
	}
	if maxEdges > cmdbTopologyHardMaxEdges {
		maxEdges = cmdbTopologyHardMaxEdges
	}
	return maxNodes, maxEdges
}

func cmdbRelationAuthorityRank(relation domain.ResourceRelation) int {
	switch relation.Origin {
	case domain.RelationOriginManual:
		return 0
	case domain.RelationOriginCloudSync:
		return 1
	case domain.RelationOriginAIAuto:
		return 2
	case domain.RelationOriginInferred:
		return 3
	case domain.RelationOriginAIWeave:
		return 4
	default:
		return 5
	}
}

func cmdbEdgeTouchesSeeds(relation domain.ResourceRelation, seedIDs []string) bool {
	for _, id := range seedIDs {
		if relation.SourceResourceID == id || relation.TargetResourceID == id {
			return true
		}
	}
	return false
}

func (a cmdbTopologyAnchor) resourceIDOrEmpty() string {
	if a.resource == nil {
		return ""
	}
	return a.resource.ID
}

func (s *AssetService) resolveCMDBTopologyAnchor(ctx context.Context, userID string, q CMDBTopologyEvidenceQuery) (*cmdbTopologyAnchor, error) {
	out := &cmdbTopologyAnchor{}
	cloudResourceID := q.CloudResourceID
	if q.ResourceID != "" {
		row, err := s.resources.GetByID(ctx, q.ResourceID)
		if err == nil {
			if err := s.authorizeResourceAccess(ctx, userID, row); err != nil {
				return nil, err
			}
			out.resource = row
			out.seedIDs = []string{row.ID}
			return out, nil
		}
		if !errors.Is(err, domain.ErrNotFound) {
			return nil, wrapAssetError(err, "load topology anchor resource failed")
		}
		if cloudResourceID == "" {
			cloudResourceID = q.ResourceID
		}
	}
	cloudStatus := ""
	if cloudResourceID != "" && q.AccountID != "" {
		rows, err := s.resources.ListByCloudResourceID(ctx, cloudResourceID)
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
		switch len(matches) {
		case 0:
			cloudStatus = CMDBTopologyEvidenceStatusUnregistered
			out.limitations = append(out.limitations, "cmdb_resource_unregistered")
		case 1:
			if err := s.authorizeResourceAccess(ctx, userID, &matches[0]); err != nil {
				return nil, err
			}
			out.resource = &matches[0]
			out.seedIDs = []string{matches[0].ID}
			return out, nil
		default:
			cloudStatus = CMDBTopologyEvidenceStatusAmbiguous
			out.limitations = append(out.limitations, "cmdb_resource_ambiguous")
		}
	}
	appID := q.ApplicationID
	if appID != "" && !strings.HasPrefix(appID, "cloud-") {
		app, err := s.apps.GetByID(ctx, appID)
		if err != nil {
			if errors.Is(err, domain.ErrNotFound) {
				out.limitations = append(out.limitations, "cmdb_application_not_found")
				out.status = firstNonEmptyAssetStatus(cloudStatus, CMDBTopologyEvidenceStatusApplicationNotFound)
				return out, nil
			}
			return nil, wrapAssetError(err, "load topology anchor application failed")
		}
		rows, err := s.resources.ListByApplicationID(ctx, app.ID)
		if err != nil {
			return nil, wrapAssetError(err, "list application resources failed")
		}
		denied := 0
		seedIDs := make([]string, 0, len(rows))
		for i := range rows {
			if err := s.authorizeResourceAccess(ctx, userID, &rows[i]); err != nil {
				if apperr.CodeOf(err) == apperr.CodePermissionDenied {
					denied++
					continue
				}
				return nil, err
			}
			seedIDs = append(seedIDs, rows[i].ID)
		}
		sort.Strings(seedIDs)
		if denied > 0 {
			out.deniedResources = denied
			out.limitations = append(out.limitations, "cmdb_topology_some_resources_skipped_by_data_scope")
		}
		if len(seedIDs) == 0 {
			out.status = firstNonEmptyAssetStatus(cloudStatus, CMDBTopologyEvidenceStatusNoResources)
			out.limitations = append(out.limitations, "cmdb_application_no_resources")
			return out, nil
		}
		out.applicationID = app.ID
		out.seedIDs = seedIDs
		return out, nil
	}
	if cloudStatus != "" {
		out.status = cloudStatus
		return out, nil
	}
	out.status = CMDBTopologyEvidenceStatusNoAnchor
	out.limitations = append(out.limitations, "cmdb_topology_anchor_missing")
	return out, nil
}

func firstNonEmptyAssetStatus(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}
