package domain

import "strings"

// 链式证据验证器（第二层自动织网质量收口，adr-huawei-native-first-sync §4.1.2 候选立项）。
//
// 现状缺口：字段匹配验证器只覆盖「单条边两端资源之间的 label/结构引用」，当关联
// 证据跨越中间资源时（最典型：ECS 经 EIP 绑定带宽——ECS 的 private_ip 与 EIP 的
// private_ip 精确匹配，EIP 的 bandwidth_id 精确匹配带宽 cloud_resource_id），单跳
// 验证器无法背书，模型正确推断的 ECS→bandwidth depends_on 只能封顶 T0 hypothesis。
//
// 本验证器补上链式确定性证据：两条精确命中在同账号同 Region 的中间 EIP 上联合成立
// 即视为 verified。与字段匹配验证器同一定位：只消费 CMDB 当前快照，不读模型输出，
// 证据可由 CMDB 状态随时重放（EvidenceRefs 为空，Reason 说明规则）。

type WeaveChainEvidenceValidator struct{}

func (WeaveChainEvidenceValidator) Name() string { return "chain_evidence" }

func (v WeaveChainEvidenceValidator) Check(input WeaveValidationContext) WeaveVerdict {
	verdict := WeaveVerdict{Validator: v.Name(), Strength: WeaveVerdictNone}
	if input.Proposal.RelationType != RelationDependsOn {
		verdict.Reason = "no chain rule for relation type"
		return verdict
	}
	source, target := input.Source, input.Target
	if source == nil || target == nil {
		verdict.Reason = "endpoint resource missing"
		return verdict
	}
	if source.SyncStatus == SyncStatusStale || target.SyncStatus == SyncStatusStale {
		verdict.Reason = "endpoint stale"
		return verdict
	}
	if source.IntegrationAccountID == "" || source.IntegrationAccountID != target.IntegrationAccountID ||
		source.Region == "" || source.Region != target.Region {
		verdict.Reason = "cross account or region"
		return verdict
	}
	sourceType := strings.ToLower(strings.TrimSpace(source.CloudResourceType))
	targetType := strings.ToLower(strings.TrimSpace(target.CloudResourceType))
	if sourceType != "ecs" || targetType != "bandwidth" {
		verdict.Reason = "no chain rule for resource types"
		return verdict
	}
	targetCloudID := strings.TrimSpace(target.CloudResourceID)
	if targetCloudID == "" {
		verdict.Reason = "target cloud resource id missing"
		return verdict
	}
	sourceIPs := weaveResourcePrivateIPs(source)
	if len(sourceIPs) == 0 {
		verdict.Reason = "source private ip missing"
		return verdict
	}
	for i := range input.RelatedResources {
		eip := &input.RelatedResources[i]
		if strings.ToLower(strings.TrimSpace(eip.CloudResourceType)) != "eip" {
			continue
		}
		if eip.SyncStatus == SyncStatusStale {
			continue
		}
		if eip.IntegrationAccountID != source.IntegrationAccountID || eip.Region != source.Region {
			continue
		}
		if strings.TrimSpace(eip.Labels["bandwidth_id"]) != targetCloudID {
			continue
		}
		for eipIP := range weaveResourcePrivateIPs(eip) {
			if sourceIPs[eipIP] {
				verdict.Strength = WeaveVerdictVerified
				verdict.Reason = "eip private_ip+bandwidth_id chain match"
				return verdict
			}
		}
	}
	verdict.Reason = "no chain evidence"
	return verdict
}

// weaveResourcePrivateIPs 提取资源私网 IP 集合：优先一等字段 PrivateIP，同时读取
// labels.private_ip（DCS 等存在逗号分隔多 IP 形态），按逗号/空白拆分去空。
func weaveResourcePrivateIPs(res *Resource) map[string]bool {
	out := map[string]bool{}
	if res == nil {
		return out
	}
	collect := func(raw string) {
		for _, part := range strings.FieldsFunc(raw, func(r rune) bool {
			switch r {
			case ',', ';', ' ', '\t', '\n', '\r':
				return true
			}
			return false
		}) {
			if ip := strings.TrimSpace(part); ip != "" {
				out[ip] = true
			}
		}
	}
	collect(res.PrivateIP)
	if res.Labels != nil {
		collect(res.Labels["private_ip"])
	}
	return out
}
