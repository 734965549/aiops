package domain

// AI 拓扑编织验证器管道（adr-huawei-native-first-sync §3.3，W2）。
//
// 验证器是确定性证据检查器的有序管道：AI 提出的每条边依次过检，命中确定性
// 证据即升 verified 并记录证据引用。管道产出的是升/降级依据而非边本身——
// 边的创建/冲突让步/decay 是编织 worker（W3）职责，本包只含纯函数：
// 同输入同输出、不访问外部状态、不依赖时钟与 IO。新增验证器 = 新增一个
// 实现 WeaveValidator 的纯函数检查器并注册进管道，不动框架。

// 验证结论强度。语义对齐编织信任级（trust.go 映射）：
// verified→可升 T3；indirect→支撑 inferred（T1）的间接证据存在；none→无独立证据。
const (
	// WeaveVerdictNone 未找到任何支撑证据。注意这不是反证——
	// 缺失证据不证明边不存在，只表示验证器无法为其背书。
	WeaveVerdictNone = "none"
	// WeaveVerdictIndirect 有真实观测但归 attribution 较弱（如名称级会话证据），
	// 不足以证明关系存在；支撑 inferred 档而非 verified。
	WeaveVerdictIndirect = "indirect"
	// WeaveVerdictVerified 有确定性/强证据直接证明该边（labels 精确引用、
	// IP 精确匹配会话、trace server.address 双端解析）。
	WeaveVerdictVerified = "verified"
)

// WeaveEdgeProposal 是 AI 提出的待验证边（仅坐标，不含 AI 推理内容——
// 验证器只评估确定性事实，不读模型输出，防止自证）。
type WeaveEdgeProposal struct {
	SourceResourceID string
	TargetResourceID string
	RelationType     string
}

// WeaveValidationContext 是验证器的全部事实输入，由调用方（编织 worker）装配。
// 纯数据载体：装配侧的 IO 与查询不进入验证器，保证管道可单测、可重放。
type WeaveValidationContext struct {
	Proposal WeaveEdgeProposal
	// Source/Target 是边两端资源的当前 CMDB 快照（含 labels 与云坐标）；nil 表示未知。
	Source *Resource
	Target *Resource
	// DependencyCandidate 是同方向 depends_on 候选的观测聚合（会话/trace 证据链产物），
	// 由调用方按 (source,target,depends_on) 预取；无观测或非 depends_on 边为 nil。
	DependencyCandidate *DependencyCandidate
	// RelatedResources 是当前可见资源的全量快照视图，供链式证据验证器读取中间资源
	// （如 ECS 经 EIP 绑定带宽的多跳证据）；nil/空时链式验证器安全返回 none。
	RelatedResources []Resource
}

// WeaveVerdict 是单个验证器的结论。
type WeaveVerdict struct {
	// Validator 产出该结论的验证器稳定名（审计/decay 解释归因）。
	Validator string
	Strength  string
	// EvidenceRefs 是可回放 obs 证据快照 ID 列表；字段匹配等以 CMDB 当前状态为
	// 证据的验证无快照可引，为空——其验证可由 CMDB 状态随时重放，理由记入 Reason。
	EvidenceRefs []string
	// Reason 机器可读的短说明（如 "label vpc_id exact match"），供审计与人审。
	Reason string
}

// WeaveValidator 是确定性证据检查器。实现必须纯函数：不读时钟、不做 IO、
// 不依赖可变全局状态；结论只由输入决定。
type WeaveValidator interface {
	Name() string
	Check(input WeaveValidationContext) WeaveVerdict
}

// WeavePipelineResult 是管道聚合结论。
type WeavePipelineResult struct {
	// Strength 全管道最强结论（verified > indirect > none）。
	Strength string
	// EvidenceRefs 最强档全部命中验证器的证据引用合并（去重、上限 10 条，与边存储口径一致）。
	EvidenceRefs []string
	// Verdicts 各验证器原始结论（按管道顺序），供审计与 decay 解释。
	Verdicts []WeaveVerdict
}

// weaveVerdictRank 强度排序，越大越强。
func weaveVerdictRank(strength string) int {
	switch strength {
	case WeaveVerdictVerified:
		return 2
	case WeaveVerdictIndirect:
		return 1
	default:
		return 0
	}
}

// RunWeaveValidators 按序运行管道并聚合最强结论。全部验证器都会执行——
// 纯函数成本可忽略，多源命中合并使证据更丰富；顺序只决定 Verdicts 的输出次序。
func RunWeaveValidators(input WeaveValidationContext, validators []WeaveValidator) WeavePipelineResult {
	result := WeavePipelineResult{Strength: WeaveVerdictNone, Verdicts: []WeaveVerdict{}}
	bestRank := 0
	for _, validator := range validators {
		if validator == nil {
			continue
		}
		verdict := validator.Check(input)
		if verdict.Validator == "" {
			verdict.Validator = validator.Name()
		}
		if weaveVerdictRank(verdict.Strength) == 0 && verdict.Strength != WeaveVerdictNone {
			// 非法强度按 none 归一，防止验证器实现错误污染聚合。
			verdict.Strength = WeaveVerdictNone
		}
		result.Verdicts = append(result.Verdicts, verdict)
		rank := weaveVerdictRank(verdict.Strength)
		if rank > bestRank {
			bestRank = rank
			result.Strength = verdict.Strength
			result.EvidenceRefs = nil
		}
		if rank == bestRank && rank > 0 {
			result.EvidenceRefs = mergeWeaveEvidenceRefs(result.EvidenceRefs, verdict.EvidenceRefs)
		}
	}
	return result
}

// mergeWeaveEvidenceRefs 合并证据引用：去重、保序、上限 10 条（与边存储口径一致）。
func mergeWeaveEvidenceRefs(base, extra []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, ref := range append(append([]string(nil), base...), extra...) {
		if ref == "" || seen[ref] {
			continue
		}
		seen[ref] = true
		out = append(out, ref)
		if len(out) >= 10 {
			break
		}
	}
	return out
}

// DefaultWeaveValidators 返回 W2 标准管道：字段匹配（labels 精确引用）→
// 链式证据（ECS-EIP-bandwidth 多跳确定性证据）→ 会话证据（postgres_activity 链）→
// trace 证据（SigNoz span 链）。K8s 归属验证器待 K 系列落地后注册（adr §3.3 第 4 项）。
func DefaultWeaveValidators() []WeaveValidator {
	return []WeaveValidator{
		WeaveFieldMatchValidator{},
		WeaveChainEvidenceValidator{},
		WeavePostgresSessionValidator{},
		WeaveTraceEvidenceValidator{},
	}
}
