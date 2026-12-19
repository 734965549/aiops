package domain

import "strings"

// 云资源标签确定性关系规则（批次 3.6/adr-huawei-native-first-sync §3.3 共享）。
//
// 本表是云字段派生关系的唯一权威定义，服务两个消费方：
//   - 拓扑查询侧批量派生（application/topology_cloud.go：全量扫描生成查询期 cloud_sync 边）；
//   - 编织字段匹配验证器（weave_validator_field_match.go：对单条 AI 提议边做命中判定）。
//
// 规则语义：源类型资源 labels[labelKey] 引用目标类型云资源 ID 时，
// 确定性推出 source -[relationType]-> target 边（reverse 时方向翻转）。
// 引用解析只在同账号同 Region 内进行（契约：不跨账号/Region 猜边）。

// CloudRelationRule 是一条标签引用派生规则。
type CloudRelationRule struct {
	LabelKey     string
	TargetType   string
	RelationType string
	Reverse      bool
	SourceTypes  map[string]struct{}
	// Multi 表示 label 值为逗号分隔的多引用清单（如 ELB member_instance_ids），逐值解析。
	Multi bool
}

// CloudRelationRules 是已登记的确定性派生规则全集。
var CloudRelationRules = []CloudRelationRule{
	{LabelKey: "vpc_id", TargetType: "vpc", RelationType: RelationLocatedIn, SourceTypes: cloudRelationSourceTypes("ecs", "rds", "dcs", "dms", "subnet", "elb", "cce")},
	{LabelKey: "subnet_id", TargetType: "subnet", RelationType: RelationLocatedIn, SourceTypes: cloudRelationSourceTypes("rds", "cce")},
	// 批次 3.6b：ELB → ECS member 边（member_instance_ids 为同步侧已验证采集，InstanceId 非空才入库）。
	{LabelKey: "member_instance_ids", TargetType: "ecs", RelationType: RelationRoutesTo, Multi: true, SourceTypes: cloudRelationSourceTypes("elb")},
	// 批次 3.6c：CCE → ECS node 边（node_instance_ids 为 Status.ServerId 已验证采集）。
	{LabelKey: "node_instance_ids", TargetType: "ecs", RelationType: RelationDependsOn, Multi: true, SourceTypes: cloudRelationSourceTypes("cce")},
	{LabelKey: "attached_to", TargetType: "ecs", RelationType: RelationAttachedTo, SourceTypes: cloudRelationSourceTypes("evs")},
	{LabelKey: "bandwidth_id", TargetType: "bandwidth", RelationType: RelationAttachedTo, SourceTypes: cloudRelationSourceTypes("eip")},
	{LabelKey: "request_vpc_id", TargetType: "vpc", RelationType: RelationRoutesTo, Reverse: true, SourceTypes: cloudRelationSourceTypes("peering")},
	{LabelKey: "accept_vpc_id", TargetType: "vpc", RelationType: RelationRoutesTo, SourceTypes: cloudRelationSourceTypes("peering")},
}

func cloudRelationSourceTypes(values ...string) map[string]struct{} {
	out := make(map[string]struct{}, len(values))
	for _, value := range values {
		out[value] = struct{}{}
	}
	return out
}

// SplitCloudReferenceList 拆分逗号分隔的多引用 label 值（去空白、去重、保序）。
func SplitCloudReferenceList(raw string) []string {
	out := []string{}
	seen := map[string]struct{}{}
	for _, part := range strings.Split(raw, ",") {
		v := strings.TrimSpace(part)
		if v == "" {
			continue
		}
		if _, ok := seen[v]; ok {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	return out
}
