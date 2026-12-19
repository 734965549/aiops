package domain

import "strings"

// 字段匹配验证器（adr-huawei-native-first-sync §3.3 第 1 项，W2）。
//
// 用 CloudRelationRules 同一套确定性规则对单条提议边做命中判定：
// 源资源 labels 中的 vpc_id/subnet_id/node_instance_ids/member_instance_ids 等
// 精确引用目标资源云坐标时，边被确定性证明。native-first 让这些字段首轮即齐，
// 本验证器命中率是直接受益面。
//
// 只产出 verified / none：字段引用要么精确命中要么不命中，无中间态。
// 同 VPC 邻接等弱信号刻意不计入 indirect—— VPC 内任意两点皆邻接，
// 无区分度的"证据"会让 inferred 档通胀失效（W2 评审结论）。

type WeaveFieldMatchValidator struct{}

func (WeaveFieldMatchValidator) Name() string { return "field_match" }

func (v WeaveFieldMatchValidator) Check(input WeaveValidationContext) WeaveVerdict {
	verdict := WeaveVerdict{Validator: v.Name(), Strength: WeaveVerdictNone}
	source, target := input.Source, input.Target
	if source == nil || target == nil {
		verdict.Reason = "endpoint resource missing"
		return verdict
	}
	// stale 端点不背书：资源已从云端消失，其 labels 只是最后同步时刻的冻结快照，
	// 用冻结快照"验证"会让边永远无法随 decay 降级（证据链：资源删除→stale→
	// 验证器不再命中→worker 降级）。stale 标记的保守准确性由同步门控（契约 §13.1）保证。
	if source.SyncStatus == SyncStatusStale || target.SyncStatus == SyncStatusStale {
		verdict.Reason = "endpoint stale"
		return verdict
	}
	// 契约边界：引用解析只在同账号同 Region 内进行，不跨账号/Region 猜边。
	if source.IntegrationAccountID == "" || source.IntegrationAccountID != target.IntegrationAccountID ||
		source.Region == "" || source.Region != target.Region {
		verdict.Reason = "cross account or region"
		return verdict
	}
	if target.CloudResourceID == "" {
		verdict.Reason = "target cloud resource id missing"
		return verdict
	}
	targetType := strings.ToLower(strings.TrimSpace(target.CloudResourceType))

	for _, rule := range CloudRelationRules {
		if rule.RelationType != input.Proposal.RelationType {
			continue
		}
		if rule.Reverse {
			// reverse 规则的派生方向是 目标→源：提议边 (X→Y) 命中当且仅当
			// X 是规则 targetType、Y（规则意义上的 source）的 label 引用 X 的云资源 ID。
			if strings.ToLower(strings.TrimSpace(source.CloudResourceType)) != rule.TargetType {
				continue
			}
			if strings.TrimSpace(source.CloudResourceID) == "" {
				continue
			}
			if weaveLabelReferences(target, source, rule) {
				verdict.Strength = WeaveVerdictVerified
				verdict.Reason = "reverse label " + rule.LabelKey + " exact match"
				return verdict
			}
			continue
		}
		if rule.TargetType != targetType {
			continue
		}
		if weaveLabelReferences(source, target, rule) {
			verdict.Strength = WeaveVerdictVerified
			verdict.Reason = "label " + rule.LabelKey + " exact match"
			return verdict
		}
	}
	// 结构前缀规则（W-fix-1）：证据在源资源自身 cloud_resource_id 的复合结构，
	// 不在任何 label——EVS「<服务器ID>-<盘符>」/「<服务器ID>-volume-<卷ID>」格式。
	// 只评正向（attached_to 语义方向即 EVS→ECS，反向提议是语义颠倒不背书）。
	sourceType := strings.ToLower(strings.TrimSpace(source.CloudResourceType))
	for _, rule := range CloudIDPrefixRules {
		if rule.RelationType != input.Proposal.RelationType {
			continue
		}
		if rule.SourceType != sourceType || rule.TargetType != targetType {
			continue
		}
		if MatchCloudIDPrefix(source.CloudResourceID, target.CloudResourceID) {
			verdict.Strength = WeaveVerdictVerified
			verdict.Reason = "cloud id structure prefix match"
			return verdict
		}
	}
	if verdict.Reason == "" {
		verdict.Reason = "no label reference"
	}
	return verdict
}

// weaveLabelReferences 判定 labelHolder 的规则 label 是否精确引用 referee 的云资源 ID。
// labelHolder 必须是规则登记的源类型；多引用清单逐值精确匹配（不做模糊/包含匹配）。
func weaveLabelReferences(labelHolder, referee *Resource, rule CloudRelationRule) bool {
	holderType := strings.ToLower(strings.TrimSpace(labelHolder.CloudResourceType))
	if _, ok := rule.SourceTypes[holderType]; !ok {
		return false
	}
	raw := strings.TrimSpace(labelHolder.Labels[rule.LabelKey])
	if raw == "" {
		return false
	}
	reference := strings.TrimSpace(referee.CloudResourceID)
	if rule.Multi {
		for _, value := range SplitCloudReferenceList(raw) {
			if value == reference {
				return true
			}
		}
		return false
	}
	return raw == reference
}
