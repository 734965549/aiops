package application

import (
	"encoding/json"
	"regexp"
	"strings"

	"github.com/734965549/aiops/internal/asset/domain"
)

// 编织 Prompt 构建（adr-huawei-native-first-sync §3.5，W3）。
//
// 数据治理硬约束（ADR §3.5 与 ops/ai-contract.md 编织章节对齐）：
//   - 凭据、敏感 label 不进 Prompt——key 命中敏感模式的 label 在序列化前剔除；
//   - Prompt 只含资产类型/名称/脱敏 labels/既有边摘要/证据摘要，不含 IP 之外的
//     任何连接信息，不含 SQL、账号凭据、token；
//   - 私网 IP 是一等拓扑关联信号且非凭据（证据链内存阶段同口径），保留在 labels 中。

// weaveSensitiveLabelKeyPattern 命中敏感 label key 即剔除，不进 Prompt。
// 与 cesTagSensitiveKeyPattern（huawei ces_resource_mapper）及前端 sensitiveLabelKeyPattern
// 同口径——三处任一修订需同步评审（W3 评审登记）。
var weaveSensitiveLabelKeyPattern = regexp.MustCompile(`(?i)(secret|token|password|passwd|pwd|key|authorization|credential)`)

// sanitizeWeavePromptLabels 返回剔除敏感 key 后的 labels 副本；输入不修改。
func sanitizeWeavePromptLabels(labels map[string]string) map[string]string {
	if len(labels) == 0 {
		return nil
	}
	out := make(map[string]string, len(labels))
	for key, value := range labels {
		if weaveSensitiveLabelKeyPattern.MatchString(key) {
			continue
		}
		out[key] = value
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// weaveSystemPrompt 编织系统提示词。输出契约与 parseWeaveModelOutput 的校验规则
// 必须保持一致——修改任一处时同步检查另一处（与巡检 prompt/parse 双处同步惯例一致）。
const weaveSystemPrompt = `你是企业 CMDB 的拓扑编织器。输入是同一云账号同一 Region 内的一批云资源（含脱敏标签）、该批资源间已知的既有关系边、以及已观测到的依赖证据候选。你的任务是推断这批资源之间真实存在但尚未记录的拓扑关系。

要求：
1. 只允许引用输入 resources 数组中出现的 resource id 作为边的 source/target，不得臆造不在输入中的资源或 id。
2. relation type 只能是 depends_on（运行时依赖，如 ecs 访问 rds）、routes_to（流量路由，如 elb 转发到 ecs）、attached_to（挂载/附着，如 evs 挂载 ecs）、located_in（部署位置，如 ecs 位于 vpc）之一；注意边方向：source 是依赖/路由/挂载的发出方。
3. 不得重复提议 existing_edges 中已存在的 (source,target,type) 边——无论其 origin 是什么。existing_edges 含 cloud_sync 派生边（由云字段确定性推导的事实）——派生覆盖的关系无需重提。更进一步：同一对 (source,target) 资源只存在一种关系语义，只要该对已被 existing_edges 覆盖（任何类型），就不得再以其他类型提议该对——例如 eip→bandwidth 已有 attached_to 边时，不得再提 depends_on。
4. evidence_candidates 是已观测到的网络/调用证据，命中证据的推断应给出更高 confidence；没有证据的推断基于命名规律、类型搭配与标签引用，confidence 应相应降低。
4d. 类型选择纪律：labels 引用精确命中 cloud_id 时，关系类型由引用语义决定而非自由发挥——vpc_id/subnet_id 用 located_in；bandwidth_id/attached_to 用 attached_to；member_instance_ids 用 routes_to；node_instance_ids 用 depends_on；primary_instance_id 用 depends_on（从库 → 主库）。方向：source 恒为引用标签的持有方（携带该 labels 的资源），不得颠倒——evs 持有 attached_to 指向 ecs，则边是 evs→ecs 而非 ecs→evs。
4b. resources 中每项的 cloud_id 是该资源在云侧的 ID。labels 中 *_id 类标签值（如 vpc_id、bandwidth_id、attached_to）若与批内某资源的 cloud_id 精确相等，该引用关系确定存在——优先使用 cloud_id 精确匹配定位对端，不得仅凭名称相似选择。
4c. ambiguous_names 中的名称在同账号同 Region 内对应多个不同资源。涉及同名资源的边仅凭名称无法定位真实对端——必须有 labels/cloud_id 层面的精确匹配证据才可提议；没有精确证据时不报，严禁按名称猜测其一。
5. 每条边给出 confidence（0 到 1，反映证据与推断依据的充分程度而非语气强弱）与 reasoning（不超过 100 字的中文推断依据，说明用了哪些输入事实；引用标签值或 cloud_id 时必须与输入中出现的一致，不得编造）。
6. 本批只是全量资源的局部视图：某资源的真实对端可能不在本批内，这是正常情况。此时对该资源不报任何边——严禁退而求其次，把边连到批内"名称相似"或"类型搭配相近"的替代目标。反例：evs 卷名为 "web01-volume-0000" 而批内没有名为 "web01" 的 ecs 时，不得把它挂载到 "web02" 或任何其他 ecs，正确做法是干脆不报这条边。证据不足、把握不大时宁可少报；不得为凑数产出无依据的边。self-loop（source 等于 target）禁止。
7. 输出且只输出一个 JSON 对象，不要输出任何其他文字或 markdown 围栏，格式：
{"edges":[{"source":"<resource_id>","target":"<resource_id>","type":"depends_on","confidence":0.8,"reasoning":"依据说明"}]}
8. edges 最多 50 条；没有任何可推断的关系时输出 {"edges":[]}。
9. 不得输出 SQL、凭据、token 或连接串；reasoning 中引用标签值即可。`

// weavePromptResource 喂给模型的资源投影（labels 已脱敏）。
// cloud_id 是 grounding 修复（W-fix-3）：labels 中 *_id 引用值本就是其他资源的
// 云侧 ID——投影不含 cloud_id 时模型无法把引用值映射到具体资源，同名场景只能瞎猜
// （W6 错例 2 根因）。数据治理评审：云资源 ID 不是凭据，且其值早已随 labels 引用
// 进入 prompt——补全投影不扩大泄漏面，只补齐关联能力。
type weavePromptResource struct {
	ID      string            `json:"id"`
	Name    string            `json:"name"`
	Type    string            `json:"type"`
	CloudID string            `json:"cloud_id,omitempty"`
	Labels  map[string]string `json:"labels,omitempty"`
}

// weavePromptEdge 既有边投影（紧凑：模型只需知道哪些关系已存在）。
type weavePromptEdge struct {
	Source string `json:"source"`
	Target string `json:"target"`
	Type   string `json:"type"`
	Origin string `json:"origin"`
}

// weavePromptCandidate 证据候选投影（模型只需要知道哪对资源有观测证据及证据类型）。
type weavePromptCandidate struct {
	Source      string   `json:"source"`
	Target      string   `json:"target"`
	SourceTypes []string `json:"source_types"`
}

type weavePromptInput struct {
	Resources          []weavePromptResource  `json:"resources"`
	ExistingEdges      []weavePromptEdge      `json:"existing_edges"`
	EvidenceCandidates []weavePromptCandidate `json:"evidence_candidates,omitempty"`
	// AmbiguousNames 同账号同 Region 内对应多个资源的名称清单（分区级统计），
	// 仅非空时输出——同名歧义反 grounding（W-fix-3）。
	AmbiguousNames []string `json:"ambiguous_names,omitempty"`
}

// buildWeaveUserPrompt 把一个推理批次的输入序列化为模型 user prompt。
// 输入在装配层已按账号+Region 分区切片；本函数是纯序列化投影， labels 在此脱敏。
func buildWeaveUserPrompt(resources []domain.Resource, existingEdges []domain.ResourceRelation, candidates []domain.DependencyCandidate, ambiguousNames []string) string {
	in := weavePromptInput{
		Resources:     make([]weavePromptResource, 0, len(resources)),
		ExistingEdges: make([]weavePromptEdge, 0, len(existingEdges)),
	}
	for _, res := range resources {
		resType := strings.TrimSpace(res.CloudResourceType)
		if resType == "" {
			resType = strings.TrimSpace(res.ResourceType)
		}
		in.Resources = append(in.Resources, weavePromptResource{
			ID:      res.ID,
			Name:    strings.TrimSpace(res.Name),
			Type:    resType,
			CloudID: strings.TrimSpace(res.CloudResourceID),
			Labels:  sanitizeWeavePromptLabels(res.Labels),
		})
	}
	if len(ambiguousNames) > 0 {
		in.AmbiguousNames = append([]string(nil), ambiguousNames...)
	}
	for _, edge := range existingEdges {
		in.ExistingEdges = append(in.ExistingEdges, weavePromptEdge{
			Source: edge.SourceResourceID, Target: edge.TargetResourceID,
			Type: edge.RelationType, Origin: edge.Origin,
		})
	}
	for _, candidate := range candidates {
		in.EvidenceCandidates = append(in.EvidenceCandidates, weavePromptCandidate{
			Source: candidate.SourceResourceID, Target: candidate.TargetResourceID,
			SourceTypes: append([]string(nil), candidate.SourceTypes...),
		})
	}
	raw, err := json.Marshal(in)
	if err != nil {
		// 输入全是可序列化基础类型，正常不会失败；失败时退化为空输入，
		// 模型输出几乎必然为空边集或非法并触发批次失败如实记录，不伪造输入。
		return "输入序列化失败，请输出 {\"edges\":[]}。"
	}
	return "请推断以下资源批次中尚未记录的拓扑关系并按要求输出 JSON：\n" + string(raw)
}
