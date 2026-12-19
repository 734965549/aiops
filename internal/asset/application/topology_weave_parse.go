package application

import (
	"encoding/json"
	"strings"

	"github.com/734965549/aiops/internal/asset/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

// 编织模型输出解析（adr-huawei-native-first-sync §3.5，W3）。
//
// 纪律：推理输出必须结构化（边列表+置信度+推理摘要），自由文本不落库；
// 解析失败的批次如实记录为失败，不部分入库。两级失败语义精确区分：
//   - 结构性失败（JSON 非法/顶层不是对象/edges 不是数组/元素类型错误）
//     → 整个批次失败，一条边都不入；
//   - 语义性非法（未知 resource id/自环/非法 type/confidence 越界/批内重复）
//     → 单条丢弃计 dropped_invalid，同批其余边照常评审——
//     "不部分入库"针对的是截断/变形导致的整体性失真，
//     单条幻觉噪声丢弃是量化在案的审计事实而非静默失真。

// weaveMaxOutputEdges 单次输出受理的边数硬顶（与 prompt 第 8 条对齐）；
// 超出部分按 dropped_invalid 计——模型不守纪律时保护下游评审与持久化。
const weaveMaxOutputEdges = 50

// WeaveModelEdge 模型提议的一条边（结构化输出元素）。
type WeaveModelEdge struct {
	Source     string   `json:"source"`
	Target     string   `json:"target"`
	Type       string   `json:"type"`
	Confidence *float64 `json:"confidence"`
	Reasoning  string   `json:"reasoning"`
}

// weaveModelOutput 顶层输出结构。
type weaveModelOutput struct {
	Edges []WeaveModelEdge `json:"edges"`
}

// parseWeaveModelOutput 解析模型原始文本为结构化边列表。
// 容忍 ```json 围栏（主流模型的常见包装习惯），其余自由文本一律失败；
// 结构性失败返回错误，调用方按批次失败处理。
func parseWeaveModelOutput(raw string) ([]WeaveModelEdge, error) {
	text := strings.TrimSpace(raw)
	if text == "" {
		return nil, apperr.New(apperr.CodeInvalidArgument, "weave model output is empty")
	}
	text = stripWeaveJSONFence(text)
	var output weaveModelOutput
	decoder := json.NewDecoder(strings.NewReader(text))
	if err := decoder.Decode(&output); err != nil {
		return nil, apperr.Wrap(err, apperr.CodeInvalidArgument, "weave model output is not valid JSON")
	}
	// 顶层对象之后还有内容（多对象/尾随文本）= 输出不受控，按结构失败处理。
	if decoder.More() {
		return nil, apperr.New(apperr.CodeInvalidArgument, "weave model output has trailing content after JSON object")
	}
	if output.Edges == nil {
		// 模型输出 {} 或 edges 显式 null：按空边集处理（等价于"没有可推断关系"），
		// 这是合法回答而非结构错误。
		return []WeaveModelEdge{}, nil
	}
	return output.Edges, nil
}

// stripWeaveJSONFence 去除可选的 markdown 代码围栏；无围栏时原样返回。
func stripWeaveJSONFence(text string) string {
	if !strings.HasPrefix(text, "```") {
		return text
	}
	lines := strings.Split(text, "\n")
	if len(lines) < 2 {
		return text
	}
	// 首行 ```json 或 ```；末行 ```。中间内容作为 JSON 文本。
	last := len(lines) - 1
	for last > 0 && strings.TrimSpace(lines[last]) == "" {
		last--
	}
	if strings.TrimSpace(lines[last]) != "```" {
		return text
	}
	return strings.TrimSpace(strings.Join(lines[1:last], "\n"))
}

// validateWeaveModelEdge 单条边的语义校验：返回可机读的丢弃原因，空串表示合法。
// knownResourceIDs 是本批次可见资源集合——引用集合外 id 即幻觉，无论该 id
// 是否恰好是真实存在的其他资源（模型无从得知集合外资源，引用即越权推断）。
func validateWeaveModelEdge(edge WeaveModelEdge, knownResourceIDs map[string]bool) string {
	source := strings.TrimSpace(edge.Source)
	target := strings.TrimSpace(edge.Target)
	if source == "" || target == "" {
		return "missing endpoint"
	}
	if source == target {
		return "self loop"
	}
	if !knownResourceIDs[source] || !knownResourceIDs[target] {
		return "unknown resource id"
	}
	if !domain.IsResourceRelationType(strings.TrimSpace(edge.Type)) {
		return "invalid relation type"
	}
	if edge.Confidence != nil && !domain.IsValidWeaveConfidence(*edge.Confidence) {
		return "confidence out of range"
	}
	return ""
}
