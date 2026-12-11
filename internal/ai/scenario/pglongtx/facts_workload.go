package pglongtx

import (
	"fmt"
	"strings"

	"github.com/734965549/aiops/internal/ai/engine"
	"github.com/734965549/aiops/internal/ai/evidence"
)

// maxWorkloadFacts 限制进入模型输入的连接来源解析事实条数。
const maxWorkloadFacts = 3

// workloadFacts 为 Top pid 的连接来源解析生成平台确定性事实（锚点 /resolutions/{i}）。
// 解析来自网络/编排层（Pod IP 时间版本、CCE 节点、云同步 ECS），措辞明确区分粒度，
// 不把节点级或未解析结论说成工作负载，也不把它当作应用原因。
func workloadFacts(resolution *evidence.WorkloadResolutionEvidenceResult) []engine.Fact {
	if resolution == nil || resolution.Status != evidence.EvidenceStatusOK || resolution.EvidenceID == "" {
		return nil
	}
	facts := make([]engine.Fact, 0, maxWorkloadFacts)
	for i, item := range resolution.Resolutions {
		if len(facts) >= maxWorkloadFacts {
			break
		}
		facts = append(facts, engine.Fact{
			Kind:        "postgres_client_workload",
			Statement:   workloadStatement(item),
			EvidenceIDs: []string{resolution.EvidenceID},
			Pointer:     fmt.Sprintf("/resolutions/%d", i),
		})
	}
	return facts
}

func workloadStatement(item evidence.WorkloadResolution) string {
	prefix := fmt.Sprintf("会话 %d 的连接来源", item.PID)
	switch {
	case item.Ambiguous:
		return prefix + "命中多个 Pod 版本（IP 复用或时间边界重叠），无法唯一归属，不作为身份结论"
	case item.Granularity == evidence.WorkloadGranularityWorkload:
		parts := []string{prefix + "经 Pod IP 时间版本解析为工作负载 " + workloadName(item)}
		if item.ClusterName != "" {
			parts = append(parts, "集群 "+item.ClusterName)
		}
		if item.PodName != "" {
			parts = append(parts, "Pod "+item.PodName)
		}
		if item.NodeName != "" {
			parts = append(parts, "节点 "+item.NodeName)
		}
		parts = append(parts, "网络与编排层事实（T3），不依赖客户端自报的 application_name；只说明连接从哪个工作负载发起，不确认应用侧原因")
		return strings.Join(parts, "；")
	case item.Granularity == evidence.WorkloadGranularityNode:
		text := prefix + "解析到 CCE 集群 " + fallbackText(item.ClusterName, "未命名") + " 的节点，仅节点级"
		if item.GapCode == evidence.GapOverlaySNATNodeOnly {
			text += "（容器隧道网络访问集群外地址通常经节点源地址转换，无法确认具体工作负载）"
		}
		return text
	case item.Granularity == evidence.WorkloadGranularityResource:
		return prefix + "是云同步的非容器 ECS 资源，没有容器工作负载身份"
	}
	return prefix + "无法解析到任何资源或工作负载（缺口 " + fallbackText(item.GapCode, "未分类") + "）"
}

func workloadName(item evidence.WorkloadResolution) string {
	name := item.WorkloadKind + "/" + item.WorkloadName
	if item.Namespace != "" {
		name = item.Namespace + "/" + name
	}
	return name
}
