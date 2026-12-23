package application

import (
	"fmt"
	"strings"

	"github.com/734965549/aiops/internal/ai/evidence"
)

// buildGenericResourceHealthFacts 是通用“资源是谁/还在不在/是否健康/用途是什么”事实层：
//   - 所有场景的 cmdb_topology 证据统一产出告警资源身份/存在性/归属/关联资源事实；
//   - 任意实现 evidence.ResourceHealthSource 的资源健康证据（当前 elb_backend_health，
//     后续 ECS/RDS/CCE/DCS/DMS/EVS 等云控件探针同构接入）统一产出资源健康事实。
// 新资源类型只需实现 ResourceHealthSource，无需改各场景的 facts 或提示词装配。
func buildGenericResourceHealthFacts(data *chatContextData) []ChatDiagnosisFact {
	if data == nil || len(data.EvidenceItems) == 0 {
		return nil
	}
	out := make([]ChatDiagnosisFact, 0, 6)
	seen := map[string]bool{}
	add := func(fact ChatDiagnosisFact) {
		statement := strings.TrimSpace(fact.Statement)
		if statement == "" {
			return
		}
		key := fact.EvidenceID + "|" + statement
		if seen[key] {
			return
		}
		seen[key] = true
		fact.Statement = statement
		out = append(out, fact)
	}
	for _, env := range data.EvidenceItems {
		if env.Status != EvidenceStatusOK || env.EvidenceID == "" {
			continue
		}
		switch payload := env.Payload.(type) {
		case *CMDBTopologyResult:
			for _, fact := range cmdbResourceHealthFacts(payload, data.Alert, env.EvidenceID) {
				add(fact)
			}
		case CMDBTopologyResult:
			for _, fact := range cmdbResourceHealthFacts(&payload, data.Alert, env.EvidenceID) {
				add(fact)
			}
		}
		if source, ok := env.Payload.(evidence.ResourceHealthSource); ok {
			for _, finding := range source.ResourceHealthFindings() {
				if strings.TrimSpace(finding.Summary) == "" {
					continue
				}
				add(ChatDiagnosisFact{
					Statement:  finding.Summary,
					EvidenceID: env.EvidenceID,
					Pointer:    finding.Pointer,
				})
			}
		}
	}
	return out
}

func cmdbResourceHealthFacts(topology *CMDBTopologyResult, alert *AlertContext, evidenceID string) []ChatDiagnosisFact {
	if topology == nil || topology.Status != EvidenceStatusOK || len(topology.Nodes) == 0 {
		return nil
	}
	anchorIdx := findCMDBAnchorNode(topology.Nodes, alert)
	if anchorIdx < 0 {
		return nil
	}
	anchor := topology.Nodes[anchorIdx]
	existence := strings.ToLower(strings.TrimSpace(anchor.SyncStatus))
	existencePhrase := "CMDB 状态未提供"
	switch existence {
	case "active":
		existencePhrase = "资源仍存在（CMDB active）"
	case "stale":
		existencePhrase = "CMDB 状态 stale（可能已下线或被移除）"
	case "":
		existencePhrase = "资源存在性未在 CMDB 标明"
	default:
		existencePhrase = "CMDB 状态 " + existence
	}
	application := firstNonEmptyString(anchor.ApplicationName, anchor.ApplicationID, "未关联业务应用")
	resourceType := firstNonEmptyString(anchor.CloudResourceType, anchor.ResourceType, "未知类型")
	resourceID := firstNonEmptyString(anchor.CloudResourceID, anchor.ResourceID)
	region := firstNonEmptyString(anchor.Region, "未知区域")
	facts := []ChatDiagnosisFact{{
		Statement: fmt.Sprintf("告警资源：%s（%s/%s，区域 %s，应用 %s；%s）",
			firstNonEmptyString(anchor.Name, anchor.ResourceID, "未命名资源"), resourceType, resourceID, region, application, existencePhrase),
		EvidenceID: evidenceID,
		Pointer:    fmt.Sprintf("/nodes/%d", anchorIdx),
	}}
	if related := cmdbRelatedResourcePhrase(topology, anchor); related != "" {
		facts = append(facts, ChatDiagnosisFact{Statement: related, EvidenceID: evidenceID})
	}
	staleAdded := 0
	for i, node := range topology.Nodes {
		if i == anchorIdx || staleAdded >= evidenceMaxGenericStaleFacts {
			continue
		}
		if strings.ToLower(strings.TrimSpace(node.SyncStatus)) != "stale" {
			continue
		}
		staleAdded++
		facts = append(facts, ChatDiagnosisFact{
			Statement: fmt.Sprintf("关联资源 %s（%s/%s）CMDB 状态 stale（可能已下线或被移除）",
				firstNonEmptyString(node.Name, node.ResourceID), firstNonEmptyString(node.CloudResourceType, node.ResourceType, "未知类型"),
				firstNonEmptyString(node.CloudResourceID, node.ResourceID)),
			EvidenceID: evidenceID,
			Pointer:    fmt.Sprintf("/nodes/%d", i),
		})
	}
	return facts
}

const evidenceMaxGenericStaleFacts = 3

func findCMDBAnchorNode(nodes []CMDBTopologyNode, alert *AlertContext) int {
	for i := range nodes {
		if nodes[i].Anchor {
			return i
		}
	}
	if alert == nil {
		return -1
	}
	resourceID := strings.TrimSpace(alert.ResourceID)
	cloudID := strings.TrimSpace(alert.Labels["cloud_resource_id"])
	for i := range nodes {
		if resourceID != "" && nodes[i].ResourceID == resourceID {
			return i
		}
		if cloudID != "" && nodes[i].CloudResourceID == cloudID {
			return i
		}
	}
	return -1
}

func cmdbRelatedResourcePhrase(topology *CMDBTopologyResult, anchor CMDBTopologyNode) string {
	nodesByID := make(map[string]CMDBTopologyNode, len(topology.Nodes))
	for _, node := range topology.Nodes {
		nodesByID[node.ResourceID] = node
	}
	parts := make([]string, 0, 4)
	seen := map[string]bool{}
	for _, edge := range topology.Edges {
		var otherID, direction string
		switch anchor.ResourceID {
		case edge.SourceResourceID:
			otherID, direction = edge.TargetResourceID, "→"
		case edge.TargetResourceID:
			otherID, direction = edge.SourceResourceID, "←"
		default:
			continue
		}
		other, ok := nodesByID[otherID]
		if !ok || seen[otherID] {
			continue
		}
		seen[otherID] = true
		label := firstNonEmptyString(other.Name, other.ResourceID)
		status := strings.ToLower(strings.TrimSpace(other.SyncStatus))
		if status != "" {
			label += "（" + status + "）"
		}
		parts = append(parts, fmt.Sprintf("%s%s[%s]", direction, label, firstNonEmptyString(edge.RelationType, "关联")))
		if len(parts) >= 4 {
			break
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return "CMDB 关联资源（T1+）：" + strings.Join(parts, "；")
}
