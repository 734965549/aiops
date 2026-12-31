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
	// 步骤 14.1：RDS 只读实例 → 主库（primary_instance_id 取 related_instance type=replica_of 的 ID）。
	// 主库不在资产内时沿用既有未解析计数，不猜边。
	{LabelKey: "primary_instance_id", TargetType: "rds", RelationType: RelationDependsOn, SourceTypes: cloudRelationSourceTypes("rds")},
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

// CloudIDPrefixRule 是结构性 ID 前缀派生规则（adr-huawei-native-first-sync §4.1 W-fix-1）。
//
// 与 label 引用规则的差异：证据不在任何 label 中，而在源资源自身 cloud_resource_id
// 的复合结构里——EVS 的 cloud_resource_id 存在两种云侧真实复合格式
// （格式 A「<服务器ID>-<盘符>」、格式 B「<服务器ID>-volume-<卷ID>」，与 CES disk_name
// 真实格式同源，见 observability huawei evs_alias_keys.go 的活体验收结论）。
// 服务器 UUID 全前缀 + "-" 边界构成确定性挂载证据，强于名称相似性、等同于 attached_to label。
//
// 与 label 规则同一权威地位：拓扑批量派生与编织字段匹配验证器都必须消费本表，
// 否则同一事实在两条链路判定不一致。
type CloudIDPrefixRule struct {
	SourceType   string
	TargetType   string
	RelationType string
}

// CloudIDPrefixRules 是已登记的结构前缀派生规则全集。
var CloudIDPrefixRules = []CloudIDPrefixRule{
	{SourceType: "evs", TargetType: "ecs", RelationType: RelationAttachedTo},
}

// MatchCloudIDPrefix 判定 sourceCloudID 是否以 targetCloudID 全前缀 + "-" 边界开头
// 且尾部非空（盘符或 volume-<卷ID> 段）。
//
// 边界纪律（与 label 精确匹配同构的防误匹配设计）：
//   - 必须全前缀命中后紧跟 "-"——子串/截断前缀不算（UUID 含连字符，盲切会错位）；
//   - 尾部不能为空（source == target+"-" 的病态形态不算证据）；
//   - target 短于 32 字符不匹配——华为云实例 ID 是 36 字符 UUID，过短的 ID
//     不具备作为结构证据的熵，防短 ID 意外命中（如 target="a"、source="a-x"）。
func MatchCloudIDPrefix(sourceCloudID, targetCloudID string) bool {
	sourceCloudID = strings.TrimSpace(sourceCloudID)
	targetCloudID = strings.TrimSpace(targetCloudID)
	if len(targetCloudID) < 32 {
		return false
	}
	if len(sourceCloudID) <= len(targetCloudID)+1 {
		return false
	}
	return strings.HasPrefix(sourceCloudID, targetCloudID+"-")
}

// CloudIDPrefixCandidates 提取复合 cloud_resource_id 的候选目标前缀（MatchCloudIDPrefix
// 的逆向扫描侧）：每个位置 ≥32 的连字符前的子串都是候选。华为实例 UUID 为 36 字符，
// 复合格式的边界连字符在 36 位；纯 UUID 的连字符在 8/12/16/20 位不产生候选，
// 因此纯 UUID 卷 ID 天然零候选。拓扑批量派生与编织亲和分组（W-fix-2）共用本函数，
// 与 MatchCloudIDPrefix 的边界语义必须保持一致——修改任一处时同步评审另一处。
func CloudIDPrefixCandidates(cloudResourceID string) []string {
	out := []string{}
	for i := 32; i < len(cloudResourceID); i++ {
		if cloudResourceID[i] == '-' {
			out = append(out, cloudResourceID[:i])
		}
	}
	return out
}
