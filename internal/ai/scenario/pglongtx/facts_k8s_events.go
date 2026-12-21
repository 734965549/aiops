package pglongtx

import (
	"fmt"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/ai/engine"
	"github.com/734965549/aiops/internal/ai/evidence"
)

// maxK8sEventsFacts 限制进入模型输入的 K8s 事件事实条数。
const maxK8sEventsFacts = 3

// k8sWorkloadEventsFacts 为工作负载的 Warning 事件与窗口内 rollout 生成平台确定性事实
// （锚点 /workloads/{i}，change_events K8s 侧切片）。措辞硬约束：
//   - 只表达正事实：Warning 事件与窗口内 ReplicaSet 创建；"无事件"由覆盖度与缺口表达，不占事实预算；
//   - rollout 由 ReplicaSet 推导——只说"ReplicaSet 创建/活跃变化"，不区分发布与回滚意图，不臆造版本历史；
//   - K8s 事件保留期短：措辞不得暗示窗口外无事发生；
//   - 事件归属经 ownerReferences 精确链，措辞按归属层级（workload/replicaset/pod）如实区分。
func k8sWorkloadEventsFacts(result *evidence.K8sWorkloadEventsResult) []engine.Fact {
	if result == nil || result.Status != evidence.EvidenceStatusOK || result.EvidenceID == "" {
		return nil
	}
	facts := make([]engine.Fact, 0, maxK8sEventsFacts)
	for i, section := range result.Workloads {
		if len(facts) >= maxK8sEventsFacts {
			break
		}
		if section.Status != "ok" {
			continue
		}
		pointer := fmt.Sprintf("/workloads/%d", i)
		if stmt := k8sWarningEventsStatement(section); stmt != "" {
			facts = append(facts, engine.Fact{
				Kind:        "k8s_workload_events",
				Statement:   stmt,
				EvidenceIDs: []string{result.EvidenceID},
				Pointer:     pointer,
			})
		}
		if len(facts) >= maxK8sEventsFacts {
			break
		}
		if stmt := k8sRolloutStatement(section); stmt != "" {
			facts = append(facts, engine.Fact{
				Kind:        "k8s_workload_events",
				Statement:   stmt,
				EvidenceIDs: []string{result.EvidenceID},
				Pointer:     pointer,
			})
		}
	}
	return facts
}

// k8sWarningEventsStatement 汇总一个工作负载的 Warning 事件（最多 2 条代表）。
func k8sWarningEventsStatement(section evidence.K8sWorkloadEventsWorkload) string {
	warnings := make([]evidence.K8sWorkloadEvent, 0, 2)
	warningTotal := 0
	for _, event := range section.Events {
		if event.Type != "Warning" {
			continue
		}
		warningTotal++
		if len(warnings) < 2 {
			warnings = append(warnings, event)
		}
	}
	if warningTotal == 0 {
		return ""
	}
	who := section.Namespace + "/" + section.WorkloadKind + "/" + section.WorkloadName
	parts := []string{fmt.Sprintf("工作负载 %s 在告警前 24h 窗口内有 %d 条 Warning 事件", who, warningTotal)}
	for _, event := range warnings {
		item := event.Reason
		if event.Count > 1 {
			item += fmt.Sprintf("×%d", event.Count)
		}
		if event.LastSeenUnix > 0 {
			item += "（最近 " + time.Unix(event.LastSeenUnix, 0).UTC().Format(time.RFC3339)
			if event.InvolvedKind != "" && event.InvolvedName != "" {
				item += "，" + k8sAttributionText(event) + " " + event.InvolvedName
			}
			item += "）"
		}
		parts = append(parts, item)
	}
	return strings.Join(parts, "：") + "；K8s 事件集群内保留期短，窗口外情况不能据此推断"
}

// k8sAttributionText 如实区分事件挂接层级。
func k8sAttributionText(event evidence.K8sWorkloadEvent) string {
	switch event.Attribution {
	case evidence.K8sEventAttributionPod:
		return "Pod"
	case evidence.K8sEventAttributionReplicaSet:
		return "ReplicaSet"
	default:
		return event.InvolvedKind
	}
}

// k8sRolloutStatement 汇总窗口内的 ReplicaSet 创建活动（rollout 时间线）。
func k8sRolloutStatement(section evidence.K8sWorkloadEventsWorkload) string {
	var inWindow []evidence.K8sRolloutRevision
	for _, rev := range section.Revisions {
		if rev.InWindow {
			inWindow = append(inWindow, rev)
		}
	}
	if len(inWindow) == 0 {
		return ""
	}
	who := section.Namespace + "/" + section.WorkloadKind + "/" + section.WorkloadName
	latest := inWindow[0]
	for _, rev := range inWindow[1:] {
		if rev.CreatedAtUnix > latest.CreatedAtUnix {
			latest = rev
		}
	}
	stmt := fmt.Sprintf("工作负载 %s 在告警前 24h 窗口内有 %d 次 ReplicaSet 创建（rollout 活动）", who, len(inWindow))
	if latest.Revision != "" {
		stmt += "，最新 revision " + latest.Revision
	}
	if latest.CreatedAtUnix > 0 {
		stmt += "（ReplicaSet " + latest.ReplicaSetName + " 创建于 " + time.Unix(latest.CreatedAtUnix, 0).UTC().Format(time.RFC3339) + "）"
	}
	if latest.Active {
		stmt += "，该 revision 当前仍承载副本"
	}
	return stmt + "；由 ReplicaSet 推导，不区分发布与回滚意图"
}
