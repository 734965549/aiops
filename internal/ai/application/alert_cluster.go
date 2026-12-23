package application

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/734965549/aiops/pkg/logger"
)

// 多告警聚合与爆炸半径分析（2026-12-23）。
//
// 目标：从锚定告警出发，按同应用/同资源/关键标签聚合窗口内相关告警，
// 输出确定性根因候选与基于 CMDB T1+ 拓扑的爆炸半径（最多 2 跳）。
// 本服务不做模型推断，全部字段均可由告警字段与已物化拓扑复核。

const (
	AlertClusterDefaultWindowMinutes = 60
	AlertClusterMaxWindowMinutes     = 1440
	AlertClusterDefaultMaxAlerts     = 50
	AlertClusterMaxAlerts            = 200
	alertClusterBlastMaxDepth        = 2
	alertClusterMaxNodes             = 50
	alertClusterMaxEdges             = 100
)

// AlertClusterInput 请求参数。
type AlertClusterInput struct {
	AlertID       string
	WindowMinutes int
	MaxAlerts     int
}

// AlertClusterReaderQuery 相关告警候选查询条件（由 AlertReader 适配器实现）。
type AlertClusterReaderQuery struct {
	ApplicationID string
	ResourceID    string
	WindowStart   int64
	WindowEnd     int64
	Limit         int
}

// AlertClusterReader 由告警读取适配器额外实现：按应用/资源锚点读取窗口内告警候选。
// 实现必须按当前用户数据范围逐条过滤；不能返回未授权告警。
type AlertClusterReader interface {
	ListForCluster(ctx context.Context, userID string, q AlertClusterReaderQuery) ([]*AlertContext, error)
}

// AlertClusterAlert 是聚合结果中的告警摘要。
type AlertClusterAlert struct {
	AlertID         string `json:"alert_id"`
	Name            string `json:"name"`
	Severity        string `json:"severity"`
	Status          string `json:"status"`
	ApplicationID   string `json:"application_id,omitempty"`
	ApplicationName string `json:"application_name,omitempty"`
	ResourceID      string `json:"resource_id,omitempty"`
	ResourceName    string `json:"resource_name,omitempty"`
	ResourceType    string `json:"resource_type,omitempty"`
	OccurrenceCount int    `json:"occurrence_count"`
	FirstSeenAt     int64  `json:"first_seen_at"`
	LastSeenAt      int64  `json:"last_seen_at"`
	RecoveredAt     int64  `json:"recovered_at,omitempty"`
	IsAnchor        bool   `json:"is_anchor,omitempty"`
}

// AlertClusterGroup 是按共同维度聚合的告警组。
type AlertClusterGroup struct {
	GroupKey       string   `json:"group_key"`
	Reason         string   `json:"reason"`
	AlertIDs       []string `json:"alert_ids"`
	ResourceIDs    []string `json:"resource_ids,omitempty"`
	ApplicationIDs []string `json:"application_ids,omitempty"`
}

// AlertClusterRootCauseCandidate 是确定性根因候选（非模型结论）。
type AlertClusterRootCauseCandidate struct {
	Code        string   `json:"code"`
	Statement   string   `json:"statement"`
	Confidence  string   `json:"confidence"`
	Basis       []string `json:"basis"`
	AlertIDs    []string `json:"alert_ids,omitempty"`
	ResourceIDs []string `json:"resource_ids,omitempty"`
}

// AlertClusterBlastNode 是爆炸半径中的一个资源节点。
type AlertClusterBlastNode struct {
	ResourceID      string   `json:"resource_id"`
	Name            string   `json:"name,omitempty"`
	ResourceType    string   `json:"resource_type,omitempty"`
	CloudResourceID string   `json:"cloud_resource_id,omitempty"`
	ApplicationID   string   `json:"application_id,omitempty"`
	ApplicationName string   `json:"application_name,omitempty"`
	TrustLevel      string   `json:"trust_level,omitempty"`
	Depth           int      `json:"depth"`
	Relation        string   `json:"relation"`
	AlertIDs        []string `json:"alert_ids,omitempty"`
}

// AlertClusterBlastEdge 是爆炸半径子图的拓扑边。
type AlertClusterBlastEdge struct {
	SourceResourceID string `json:"source_resource_id"`
	SourceName       string `json:"source_name,omitempty"`
	TargetResourceID string `json:"target_resource_id"`
	TargetName       string `json:"target_name,omitempty"`
	RelationType     string `json:"relation_type"`
	Origin           string `json:"origin,omitempty"`
	TrustLevel       string `json:"trust_level,omitempty"`
}

// AlertClusterBlastRadius 是拓扑爆炸半径。
type AlertClusterBlastRadius struct {
	AnchorResourceID string                  `json:"anchor_resource_id,omitempty"`
	Status           string                  `json:"status"`
	Reason           string                  `json:"reason,omitempty"`
	Nodes            []AlertClusterBlastNode `json:"nodes"`
	Edges            []AlertClusterBlastEdge `json:"edges"`
	TotalNodes       int                     `json:"total_nodes"`
	TotalEdges       int                     `json:"total_edges"`
	Truncated        bool                    `json:"truncated"`
	Limitations      []string                `json:"limitations,omitempty"`
}

// AlertClusterTimelineEvent 是聚合时间线条目。
type AlertClusterTimelineEvent struct {
	TS       int64  `json:"ts"`
	Event    string `json:"event"`
	AlertID  string `json:"alert_id"`
	Name     string `json:"name,omitempty"`
	Severity string `json:"severity,omitempty"`
}

// AlertClusterResult 是多告警聚合与爆炸半径结果。
type AlertClusterResult struct {
	AnchorAlertID       string                           `json:"anchor_alert_id"`
	WindowMinutes       int                              `json:"window_minutes"`
	WindowStart         int64                            `json:"window_start"`
	WindowEnd           int64                            `json:"window_end"`
	Summary             string                           `json:"summary"`
	Alerts              []AlertClusterAlert              `json:"alerts"`
	Groups              []AlertClusterGroup              `json:"groups"`
	RootCauseCandidates []AlertClusterRootCauseCandidate `json:"root_cause_candidates"`
	BlastRadius         AlertClusterBlastRadius          `json:"blast_radius"`
	Timeline            []AlertClusterTimelineEvent      `json:"timeline"`
	Limitations         []string                         `json:"limitations,omitempty"`
}

// AlertClusterService 聚合相关告警并计算拓扑爆炸半径。
type AlertClusterService struct {
	alerts   AlertReader
	topology CMDBTopologyPort
	now      func() time.Time
}

func NewAlertClusterService(alerts AlertReader, topology CMDBTopologyPort) *AlertClusterService {
	return &AlertClusterService{alerts: alerts, topology: topology, now: time.Now}
}

// AnalyzeCluster 从锚定告警出发做窗口内聚合分析。
func (s *AlertClusterService) AnalyzeCluster(ctx context.Context, userID string, in AlertClusterInput) (*AlertClusterResult, error) {
	if s == nil || s.alerts == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "alert cluster service is not enabled")
	}
	alertID := strings.TrimSpace(in.AlertID)
	if alertID == "" {
		return nil, apperr.New(apperr.CodeInvalidArgument, "alert_id is required")
	}
	window := in.WindowMinutes
	if window <= 0 {
		window = AlertClusterDefaultWindowMinutes
	}
	if window > AlertClusterMaxWindowMinutes {
		return nil, apperr.Newf(apperr.CodeInvalidArgument, "window_minutes must be <= %d", AlertClusterMaxWindowMinutes)
	}
	maxAlerts := in.MaxAlerts
	if maxAlerts <= 0 {
		maxAlerts = AlertClusterDefaultMaxAlerts
	}
	if maxAlerts > AlertClusterMaxAlerts {
		maxAlerts = AlertClusterMaxAlerts
	}
	anchor, err := s.alerts.GetForAnalysis(ctx, userID, alertID)
	if err != nil {
		return nil, err
	}
	now := s.now().UTC()
	windowEnd := now.Unix()
	windowStart := windowEnd - int64(window)*60

	limitations := make([]string, 0, 4)
	alerts := []*AlertContext{anchor}
	if reader, ok := s.alerts.(AlertClusterReader); ok {
		candidates, listErr := reader.ListForCluster(ctx, userID, AlertClusterReaderQuery{
			ApplicationID: strings.TrimSpace(anchor.ApplicationID),
			ResourceID:    strings.TrimSpace(anchor.ResourceID),
			WindowStart:   windowStart, WindowEnd: windowEnd, Limit: maxAlerts,
		})
		if listErr != nil {
			logger.From(ctx).Warn("alert cluster related alert query failed", logger.String("alert_id", alertID), logger.Error(listErr))
			limitations = append(limitations, "related_alert_query_failed")
		} else {
			seen := map[string]bool{anchor.ID: true}
			for _, candidate := range candidates {
				if candidate == nil || candidate.ID == "" || seen[candidate.ID] {
					continue
				}
				seen[candidate.ID] = true
				alerts = append(alerts, candidate)
				if len(alerts) >= maxAlerts {
					limitations = append(limitations, fmt.Sprintf("alerts_truncated_at_%d", maxAlerts))
					break
				}
			}
		}
	} else {
		limitations = append(limitations, "alert_cluster_reader_not_configured")
	}
	if strings.TrimSpace(anchor.ApplicationID) == "" && strings.TrimSpace(anchor.ResourceID) == "" {
		limitations = append(limitations, "anchor_has_no_application_or_resource; cluster limited to anchor alert")
	}
	sortClusterAlerts(alerts, anchor.ID)
	outAlerts := make([]AlertClusterAlert, 0, len(alerts))
	for _, a := range alerts {
		outAlerts = append(outAlerts, toClusterAlert(a, a.ID == anchor.ID))
	}
	groups := buildClusterGroups(alerts)
	candidates := buildClusterRootCauseCandidates(alerts, groups, anchor)
	blast := s.buildBlastRadius(ctx, userID, anchor, alerts)
	limitations = append(limitations, blast.Limitations...)
	timeline := buildClusterTimeline(alerts)
	summary := fmt.Sprintf("窗口 %d 分钟内聚合 %d 条相关告警（锚定 %s）；根因候选 %d 项；拓扑爆炸半径覆盖 %d 个节点",
		window, len(alerts), anchor.Name, len(candidates), len(blast.Nodes))
	return &AlertClusterResult{
		AnchorAlertID: anchor.ID, WindowMinutes: window,
		WindowStart: windowStart, WindowEnd: windowEnd, Summary: summary,
		Alerts: outAlerts, Groups: groups, RootCauseCandidates: candidates,
		BlastRadius: blast, Timeline: timeline, Limitations: dedupeStrings(limitations),
	}, nil
}

func toClusterAlert(a *AlertContext, anchor bool) AlertClusterAlert {
	if a == nil {
		return AlertClusterAlert{}
	}
	return AlertClusterAlert{
		AlertID: a.ID, Name: a.Name, Severity: a.Severity, Status: a.Status,
		ApplicationID: a.ApplicationID, ApplicationName: a.ApplicationName,
		ResourceID: a.ResourceID, ResourceName: a.ResourceName, ResourceType: a.ResourceType,
		OccurrenceCount: a.OccurrenceCount, FirstSeenAt: a.FirstSeenAt, LastSeenAt: a.LastSeenAt,
		RecoveredAt: a.RecoveredAt, IsAnchor: anchor,
	}
}

func sortClusterAlerts(alerts []*AlertContext, anchorID string) {
	sort.SliceStable(alerts, func(i, j int) bool {
		ai := alerts[i] != nil && alerts[i].ID == anchorID
		aj := alerts[j] != nil && alerts[j].ID == anchorID
		if ai != aj {
			return ai
		}
		if alerts[i].FirstSeenAt != alerts[j].FirstSeenAt {
			return alerts[i].FirstSeenAt < alerts[j].FirstSeenAt
		}
		return alerts[i].ID < alerts[j].ID
	})
}

// clusterLabelKeys 是允许用于跨告警聚合的非敏感拓扑/实例标签键。
var clusterLabelKeys = []string{
	"instance_id", "cluster_id", "vpc_id", "subnet_id", "node", "host",
	"server_id", "volume_id", "db_instance_id", "resource_group",
}

func buildClusterGroups(alerts []*AlertContext) []AlertClusterGroup {
	type bucket struct {
		key       string
		reason    string
		alertIDs  []string
		resources []string
		apps      []string
	}
	buckets := map[string]*bucket{}
	add := func(key, reason, alertID, appID, resourceID string) {
		b := buckets[key]
		if b == nil {
			b = &bucket{key: key, reason: reason}
			buckets[key] = b
		}
		b.alertIDs = appendUnique(b.alertIDs, alertID)
		if appID != "" {
			b.apps = appendUnique(b.apps, appID)
		}
		if resourceID != "" {
			b.resources = appendUnique(b.resources, resourceID)
		}
	}
	for _, a := range alerts {
		if a == nil || a.ID == "" {
			continue
		}
		if app := strings.TrimSpace(a.ApplicationID); app != "" {
			add("application:"+app, "同应用告警汇聚", a.ID, app, a.ResourceID)
		}
		if res := strings.TrimSpace(a.ResourceID); res != "" {
			add("resource:"+res, "同资源告警汇聚", a.ID, a.ApplicationID, res)
		}
		if name := strings.TrimSpace(a.Name); name != "" {
			add("alert_name:"+name, "同名告警规则/指标", a.ID, a.ApplicationID, a.ResourceID)
		}
		for _, key := range clusterLabelKeys {
			value := strings.TrimSpace(a.Labels[key])
			if value == "" || len(value) > 128 {
				continue
			}
			add("label:"+key+"="+value, "共享标签 "+key+"="+value, a.ID, a.ApplicationID, a.ResourceID)
		}
	}
	keys := make([]string, 0, len(buckets))
	for key, b := range buckets {
		if len(b.alertIDs) >= 2 { // 单告警组不作为聚合组输出
			keys = append(keys, key)
		}
	}
	sort.Slice(keys, func(i, j int) bool {
		pi, pj := clusterGroupPriority(keys[i]), clusterGroupPriority(keys[j])
		if pi != pj {
			return pi < pj
		}
		return keys[i] < keys[j]
	})
	out := make([]AlertClusterGroup, 0, len(keys))
	for _, key := range keys {
		b := buckets[key]
		out = append(out, AlertClusterGroup{
			GroupKey: b.key, Reason: b.reason, AlertIDs: b.alertIDs,
			ResourceIDs: b.resources, ApplicationIDs: b.apps,
		})
		if len(out) >= 20 {
			break
		}
	}
	return out
}

func clusterGroupPriority(key string) int {
	switch {
	case strings.HasPrefix(key, "application:"):
		return 1
	case strings.HasPrefix(key, "resource:"):
		return 2
	case strings.HasPrefix(key, "alert_name:"):
		return 3
	case strings.HasPrefix(key, "label:"):
		return 4
	default:
		return 5
	}
}

func buildClusterRootCauseCandidates(alerts []*AlertContext, groups []AlertClusterGroup, anchor *AlertContext) []AlertClusterRootCauseCandidate {
	candidates := make([]AlertClusterRootCauseCandidate, 0, 5)
	groupIndex := map[string]AlertClusterGroup{}
	for _, g := range groups {
		groupIndex[g.GroupKey] = g
	}
	for _, key := range sortedGroupKeys(groupIndex, []string{"resource:", "application:", "alert_name:"}) {
		g := groupIndex[key]
		switch {
		case strings.HasPrefix(key, "resource:"):
			resourceID := strings.TrimPrefix(key, "resource:")
			candidates = append(candidates, AlertClusterRootCauseCandidate{
				Code: "shared_resource_scope", Confidence: "medium",
				Statement: fmt.Sprintf("多条告警汇聚在同一资源 %s 上，优先排查该资源的性能/容量或配置异常", resourceID),
				Basis:     []string{"same_resource", "deterministic_grouping"},
				AlertIDs:  append([]string(nil), g.AlertIDs...), ResourceIDs: append([]string(nil), g.ResourceIDs...),
			})
		case strings.HasPrefix(key, "application:"):
			appID := strings.TrimPrefix(key, "application:")
			candidates = append(candidates, AlertClusterRootCauseCandidate{
				Code: "shared_application_scope", Confidence: "medium",
				Statement: fmt.Sprintf("多条告警汇聚在同一应用 %s 下，可能为应用级发布、流量或公共依赖引起", appID),
				Basis:     []string{"same_application", "deterministic_grouping"},
				AlertIDs:  append([]string(nil), g.AlertIDs...), ResourceIDs: append([]string(nil), g.ResourceIDs...),
			})
		case strings.HasPrefix(key, "alert_name:"):
			name := strings.TrimPrefix(key, "alert_name:")
			candidates = append(candidates, AlertClusterRootCauseCandidate{
				Code: "shared_rule_scope", Confidence: "low",
				Statement: fmt.Sprintf("多条告警来自同名规则/指标 %s，需结合资源与拓扑区分共性根因与单点故障", name),
				Basis:     []string{"same_alert_name", "deterministic_grouping"},
				AlertIDs:  append([]string(nil), g.AlertIDs...), ResourceIDs: append([]string(nil), g.ResourceIDs...),
			})
		}
	}
	if len(alerts) >= 2 {
		for _, g := range groups {
			if strings.HasPrefix(g.GroupKey, "label:") {
				candidates = append(candidates, AlertClusterRootCauseCandidate{
					Code: "shared_label_scope", Confidence: "low",
					Statement: fmt.Sprintf("多条告警共享标签维度（%s），可能存在共同宿主/网络/存储依赖", g.Reason),
					Basis:     []string{"shared_label", "deterministic_grouping"},
					AlertIDs:  append([]string(nil), g.AlertIDs...), ResourceIDs: append([]string(nil), g.ResourceIDs...),
				})
				break
			}
		}
	}
	if len(alerts) < 2 {
		anchorDesc := "锚定告警"
		if anchor != nil && anchor.Name != "" {
			anchorDesc = anchor.Name
		}
		candidates = append(candidates, AlertClusterRootCauseCandidate{
			Code: "single_alert_scope", Confidence: "low",
			Statement: fmt.Sprintf("窗口内未发现可关联的其他告警，建议以 %s 单告警证据链为准继续排查", anchorDesc),
			Basis:     []string{"single_alert_window"},
			AlertIDs:  []string{anchor.ID},
		})
	} else if len(candidates) == 0 {
		ids := make([]string, 0, len(alerts))
		for _, a := range alerts {
			if a != nil && a.ID != "" {
				ids = append(ids, a.ID)
			}
		}
		candidates = append(candidates, AlertClusterRootCauseCandidate{
			Code: "weakly_related_scope", Confidence: "low",
			Statement: "窗口内多条告警未发现共同应用/资源/关键标签/规则，聚合关联较弱，可能为独立事件，请分别验证证据链",
			Basis:     []string{"no_shared_dimension", "deterministic_grouping"},
			AlertIDs:  ids,
		})
	}
	return candidates
}

func sortedGroupKeys(index map[string]AlertClusterGroup, prefixes []string) []string {
	keys := make([]string, 0, len(index))
	for key := range index {
		for _, prefix := range prefixes {
			if strings.HasPrefix(key, prefix) {
				keys = append(keys, key)
				break
			}
		}
	}
	sort.Strings(keys)
	return keys
}

func (s *AlertClusterService) buildBlastRadius(ctx context.Context, userID string, anchor *AlertContext, alerts []*AlertContext) AlertClusterBlastRadius {
	blast := AlertClusterBlastRadius{
		AnchorResourceID: strings.TrimSpace(anchor.ResourceID),
		Status:           "skipped", Nodes: []AlertClusterBlastNode{}, Edges: []AlertClusterBlastEdge{},
		Limitations: []string{},
	}
	anchorNode := AlertClusterBlastNode{
		ResourceID: anchor.ResourceID, Name: anchor.ResourceName, ResourceType: anchor.ResourceType,
		ApplicationID: anchor.ApplicationID, ApplicationName: anchor.ApplicationName,
		Depth: 0, Relation: "anchor", AlertIDs: []string{anchor.ID},
	}
	if s == nil || s.topology == nil {
		blast.Status = "skipped"
		blast.Reason = "cmdb_topology_port_not_configured"
		blast.Limitations = append(blast.Limitations, "cmdb_topology_port_not_configured")
		if anchor.ResourceID != "" {
			blast.Nodes = append(blast.Nodes, anchorNode)
		}
		return blast
	}
	query := CMDBTopologyQuery{
		ResourceID:        strings.TrimSpace(anchor.ResourceID),
		CloudResourceID:   strings.TrimSpace(anchor.Labels["cloud_resource_id"]),
		AccountID:         strings.TrimSpace(anchor.Labels["account_id"]),
		Region:            strings.TrimSpace(anchor.Labels["region"]),
		CloudResourceType: strings.ToLower(strings.TrimSpace(anchor.ResourceType)),
		ApplicationID:     strings.TrimSpace(anchor.ApplicationID),
		MaxNodes:          alertClusterMaxNodes, MaxEdges: alertClusterMaxEdges,
	}
	if query.ResourceID == "" && query.ApplicationID == "" && (query.CloudResourceID == "" || query.AccountID == "") {
		blast.Status = "skipped"
		blast.Reason = "no_resource_or_application_anchor"
		blast.Limitations = append(blast.Limitations, "no_resource_or_application_anchor")
		return blast
	}
	result, err := s.topology.Get(ctx, userID, query)
	if err != nil {
		logger.From(ctx).Warn("alert cluster topology query failed", logger.String("alert_id", anchor.ID), logger.Error(err))
		blast.Status = "error"
		blast.Reason = "topology_query_failed"
		blast.Limitations = append(blast.Limitations, "topology_query_failed")
		if anchor.ResourceID != "" {
			blast.Nodes = append(blast.Nodes, anchorNode)
		}
		return blast
	}
	if result == nil {
		blast.Status = "error"
		blast.Reason = "empty_topology_result"
		blast.Limitations = append(blast.Limitations, "empty_topology_result")
		return blast
	}
	blast.Status = result.Status
	blast.Reason = result.Reason
	blast.TotalNodes = len(result.Nodes)
	blast.TotalEdges = len(result.Edges)
	blast.Truncated = result.Truncated
	blast.Limitations = append(blast.Limitations, result.Limitations...)
	if result.ExcludedHypothesisEdges > 0 {
		blast.Limitations = append(blast.Limitations,
			fmt.Sprintf("excluded_hypothesis_edges=%d (T0 假设边不进入爆炸半径)", result.ExcludedHypothesisEdges))
	}
	if result.Status != EvidenceStatusOK {
		if result.Reason != "" {
			blast.Limitations = append(blast.Limitations, "topology_status="+result.Status)
		}
		if anchor.ResourceID != "" {
			blast.Nodes = append(blast.Nodes, anchorNode)
		}
		return blast
	}
	if result.AnchorResourceID != "" {
		blast.AnchorResourceID = result.AnchorResourceID
	}
	nodes, edges, limitation, truncated := computeBlastSubgraph(anchor, blast, result, alerts)
	blast.Nodes, blast.Edges = nodes, edges
	blast.Truncated = blast.Truncated || truncated
	if limitation != "" {
		blast.Limitations = append(blast.Limitations, limitation)
	}
	return blast
}

type blastNeighbor struct {
	id   string
	edge CMDBTopologyEdge
}

func computeBlastSubgraph(anchor *AlertContext, blast AlertClusterBlastRadius, result *CMDBTopologyResult, alerts []*AlertContext) ([]AlertClusterBlastNode, []AlertClusterBlastEdge, string, bool) {
	nodeByID := make(map[string]CMDBTopologyNode, len(result.Nodes))
	for _, n := range result.Nodes {
		if n.ResourceID != "" {
			nodeByID[n.ResourceID] = n
		}
	}
	adj := map[string][]blastNeighbor{}
	for _, e := range result.Edges {
		if e.SourceResourceID == "" || e.TargetResourceID == "" {
			continue
		}
		adj[e.SourceResourceID] = append(adj[e.SourceResourceID], blastNeighbor{id: e.TargetResourceID, edge: e})
		adj[e.TargetResourceID] = append(adj[e.TargetResourceID], blastNeighbor{id: e.SourceResourceID, edge: e})
	}
	start := blast.AnchorResourceID
	if start == "" {
		start = strings.TrimSpace(anchor.ResourceID)
	}
	if _, ok := nodeByID[start]; start == "" || !ok {
		// 锚点节点不在返回子图中：退化为告警匹配节点 + 全部返回节点上下文（明确标注局限）。
		over := len(result.Nodes) > alertClusterMaxNodes || len(result.Edges) > alertClusterMaxEdges
		return fallbackBlastNodes(anchor, result, alerts), fallbackBlastEdges(result.Edges), "anchor_resource_not_in_topology_graph", over
	}
	alertIDsByResource := map[string][]string{}
	alertIDsByCloudID := map[string][]string{}
	for _, a := range alerts {
		if a == nil || a.ID == "" {
			continue
		}
		if a.ResourceID != "" {
			alertIDsByResource[a.ResourceID] = appendUnique(alertIDsByResource[a.ResourceID], a.ID)
		}
		if cloudID := strings.TrimSpace(a.Labels["cloud_resource_id"]); cloudID != "" {
			alertIDsByCloudID[cloudID] = appendUnique(alertIDsByCloudID[cloudID], a.ID)
		}
	}
	depth := map[string]int{start: 0}
	queue := []string{start}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		if depth[cur] >= alertClusterBlastMaxDepth {
			continue
		}
		for _, nb := range adj[cur] {
			if _, seen := depth[nb.id]; seen {
				continue
			}
			if _, ok := nodeByID[nb.id]; !ok {
				continue
			}
			depth[nb.id] = depth[cur] + 1
			queue = append(queue, nb.id)
		}
	}
	nodes := make([]AlertClusterBlastNode, 0, len(depth))
	for id, d := range depth {
		n := nodeByID[id]
		ids := append([]string(nil), alertIDsByResource[id]...)
		if n.CloudResourceID != "" {
			ids = appendUniqueAll(ids, alertIDsByCloudID[n.CloudResourceID])
		}
		relation := "neighbor"
		if d == 0 {
			relation = "anchor"
		}
		// 锚点节点即使不在 nodes 映射也使用告警上下文补齐展示信息。
		name := n.Name
		if name == "" && id == anchor.ResourceID {
			name = anchor.ResourceName
		}
		resourceType := n.ResourceType
		if resourceType == "" && id == anchor.ResourceID {
			resourceType = anchor.ResourceType
		}
		nodes = append(nodes, AlertClusterBlastNode{
			ResourceID: id, Name: name, ResourceType: resourceType, CloudResourceID: n.CloudResourceID,
			ApplicationID: n.ApplicationID, ApplicationName: n.ApplicationName, TrustLevel: n.TrustLevel,
			Depth: d, Relation: relation, AlertIDs: ids,
		})
	}
	sort.Slice(nodes, func(i, j int) bool {
		if nodes[i].Depth != nodes[j].Depth {
			return nodes[i].Depth < nodes[j].Depth
		}
		return nodes[i].ResourceID < nodes[j].ResourceID
	})
	if len(nodes) > alertClusterMaxNodes {
		nodes = nodes[:alertClusterMaxNodes]
	}
	kept := make(map[string]bool, len(nodes))
	for _, n := range nodes {
		kept[n.ResourceID] = true
	}
	edges := make([]AlertClusterBlastEdge, 0, len(result.Edges))
	for _, e := range result.Edges {
		if !kept[e.SourceResourceID] || !kept[e.TargetResourceID] {
			continue
		}
		edges = append(edges, AlertClusterBlastEdge{
			SourceResourceID: e.SourceResourceID, SourceName: e.SourceName,
			TargetResourceID: e.TargetResourceID, TargetName: e.TargetName,
			RelationType: e.RelationType, Origin: e.Origin, TrustLevel: e.TrustLevel,
		})
		if len(edges) >= alertClusterMaxEdges {
			break
		}
	}
	over := len(depth) > alertClusterMaxNodes || len(result.Edges) > alertClusterMaxEdges
	return nodes, edges, "", over
}

func fallbackBlastNodes(anchor *AlertContext, result *CMDBTopologyResult, alerts []*AlertContext) []AlertClusterBlastNode {
	alertByResource := map[string][]string{}
	for _, a := range alerts {
		if a != nil && a.ID != "" && a.ResourceID != "" {
			alertByResource[a.ResourceID] = appendUnique(alertByResource[a.ResourceID], a.ID)
		}
	}
	nodes := make([]AlertClusterBlastNode, 0, minInt(len(result.Nodes), alertClusterMaxNodes))
	if anchor != nil && anchor.ResourceID != "" {
		nodes = append(nodes, AlertClusterBlastNode{
			ResourceID: anchor.ResourceID, Name: anchor.ResourceName, ResourceType: anchor.ResourceType,
			ApplicationID: anchor.ApplicationID, ApplicationName: anchor.ApplicationName,
			Depth: 0, Relation: "anchor", AlertIDs: []string{anchor.ID},
		})
	}
	for _, n := range result.Nodes {
		if n.ResourceID == "" || n.ResourceID == anchor.ResourceID {
			continue
		}
		if len(nodes) >= alertClusterMaxNodes {
			break
		}
		nodes = append(nodes, AlertClusterBlastNode{
			ResourceID: n.ResourceID, Name: n.Name, ResourceType: n.ResourceType,
			CloudResourceID: n.CloudResourceID, ApplicationID: n.ApplicationID,
			ApplicationName: n.ApplicationName, TrustLevel: n.TrustLevel,
			Depth: 1, Relation: "context", AlertIDs: alertByResource[n.ResourceID],
		})
	}
	return nodes
}

func fallbackBlastEdges(edges []CMDBTopologyEdge) []AlertClusterBlastEdge {
	out := make([]AlertClusterBlastEdge, 0, minInt(len(edges), alertClusterMaxEdges))
	for _, e := range edges {
		out = append(out, AlertClusterBlastEdge{
			SourceResourceID: e.SourceResourceID, SourceName: e.SourceName,
			TargetResourceID: e.TargetResourceID, TargetName: e.TargetName,
			RelationType: e.RelationType, Origin: e.Origin, TrustLevel: e.TrustLevel,
		})
		if len(out) >= alertClusterMaxEdges {
			break
		}
	}
	return out
}

func buildClusterTimeline(alerts []*AlertContext) []AlertClusterTimelineEvent {
	out := make([]AlertClusterTimelineEvent, 0, len(alerts)*2)
	for _, a := range alerts {
		if a == nil || a.ID == "" {
			continue
		}
		if a.FirstSeenAt > 0 {
			out = append(out, AlertClusterTimelineEvent{TS: a.FirstSeenAt, Event: "first_seen", AlertID: a.ID, Name: a.Name, Severity: a.Severity})
		}
		if a.LastSeenAt > 0 && a.LastSeenAt != a.FirstSeenAt {
			out = append(out, AlertClusterTimelineEvent{TS: a.LastSeenAt, Event: "last_seen", AlertID: a.ID, Name: a.Name, Severity: a.Severity})
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].TS != out[j].TS {
			return out[i].TS < out[j].TS
		}
		if out[i].AlertID != out[j].AlertID {
			return out[i].AlertID < out[j].AlertID
		}
		return out[i].Event < out[j].Event
	})
	if len(out) > 100 {
		out = out[:100]
	}
	return out
}

func appendUnique(list []string, value string) []string {
	value = strings.TrimSpace(value)
	if value == "" {
		return list
	}
	for _, existing := range list {
		if existing == value {
			return list
		}
	}
	return append(list, value)
}

func appendUniqueAll(list []string, values []string) []string {
	for _, v := range values {
		list = appendUnique(list, v)
	}
	return list
}

func dedupeStrings(list []string) []string {
	out := make([]string, 0, len(list))
	seen := map[string]bool{}
	for _, item := range list {
		item = strings.TrimSpace(item)
		if item == "" || seen[item] {
			continue
		}
		seen[item] = true
		out = append(out, item)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
