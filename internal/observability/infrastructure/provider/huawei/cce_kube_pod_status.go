package huawei

import (
	"strings"
	"time"
)

// Pod/工作负载健康状态的最小只读视图（发版观测扩容）。
// 只解析 status 中的就绪、重启次数、容器等待/终止原因与 exitCode，不读取 env/Secret/ConfigMap。

// K8sCondition 是 Pod 或工作负载的一条 status condition。
type K8sCondition struct {
	Type    string
	Status  string
	Reason  string
	Message string
}

// K8sTerminatedState 是容器上一次终止的最小事实（exitCode + reason 是崩溃定位的核心信号）。
type K8sTerminatedState struct {
	ExitCode   int32
	Reason     string
	Message    string
	StartedAt  time.Time
	FinishedAt time.Time
}

// K8sContainerStatus 是容器级运行状态摘要。
type K8sContainerStatus struct {
	Name           string
	Ready          bool
	RestartCount   int32
	WaitingReason  string
	WaitingMessage string
	Terminated     *K8sTerminatedState
	LastTerminated *K8sTerminatedState
}

// k8sStatusMessageMaxLen 容器等待/终止消息截断长度（probe 失败等可能携带冗长响应体）。
const k8sStatusMessageMaxLen = 160

// kubeTerminatedJSON 是 K8s containerStatuses[].state.terminated 的响应结构。
type kubeTerminatedJSON struct {
	ExitCode   int32  `json:"exitCode"`
	Reason     string `json:"reason"`
	Message    string `json:"message"`
	StartedAt  string `json:"startedAt"`
	FinishedAt string `json:"finishedAt"`
}

// kubeContainerStatusJSON 是 status.containerStatuses 的最小响应结构。
type kubeContainerStatusJSON struct {
	Name         string `json:"name"`
	ImageID      string `json:"imageID"`
	Ready        bool   `json:"ready"`
	RestartCount int32  `json:"restartCount"`
	State        struct {
		Waiting *struct {
			Reason  string `json:"reason"`
			Message string `json:"message"`
		} `json:"waiting"`
		Terminated *kubeTerminatedJSON `json:"terminated"`
	} `json:"state"`
	LastState struct {
		Terminated *kubeTerminatedJSON `json:"terminated"`
	} `json:"lastState"`
}

type kubeConditionJSON struct {
	Type    string `json:"type"`
	Status  string `json:"status"`
	Reason  string `json:"reason"`
	Message string `json:"message"`
}

func toTerminatedState(in *kubeTerminatedJSON) *K8sTerminatedState {
	if in == nil {
		return nil
	}
	out := &K8sTerminatedState{
		ExitCode:   in.ExitCode,
		Reason:     truncateKubeStatusText(in.Reason),
		Message:    truncateKubeStatusText(in.Message),
		StartedAt:  parseKubeTime(in.StartedAt),
		FinishedAt: parseKubeTime(in.FinishedAt),
	}
	if out.Reason == "" && out.Message == "" && out.ExitCode == 0 {
		// 全空视为没有终止事实，避免 JSON 里的空 terminated 对象制造噪音。
		return nil
	}
	return out
}

func toK8sContainerStatus(in kubeContainerStatusJSON) K8sContainerStatus {
	out := K8sContainerStatus{
		Name:           in.Name,
		Ready:          in.Ready,
		RestartCount:   in.RestartCount,
		Terminated:     toTerminatedState(in.State.Terminated),
		LastTerminated: toTerminatedState(in.LastState.Terminated),
	}
	if in.State.Waiting != nil {
		out.WaitingReason = truncateKubeStatusText(in.State.Waiting.Reason)
		out.WaitingMessage = truncateKubeStatusText(in.State.Waiting.Message)
	}
	return out
}

func toK8sConditions(in []kubeConditionJSON) []K8sCondition {
	if len(in) == 0 {
		return nil
	}
	out := make([]K8sCondition, 0, len(in))
	for _, cond := range in {
		out = append(out, K8sCondition{
			Type:    truncateKubeStatusText(cond.Type),
			Status:  truncateKubeStatusText(cond.Status),
			Reason:  truncateKubeStatusText(cond.Reason),
			Message: truncateKubeStatusText(cond.Message),
		})
	}
	return out
}

func truncateKubeStatusText(value string) string {
	value = strings.TrimSpace(strings.ReplaceAll(value, "\n", " "))
	if len(value) > k8sStatusMessageMaxLen {
		return value[:k8sStatusMessageMaxLen]
	}
	return value
}

// podReadyFromStatus 优先取 Pod Ready condition；缺失时回退为所有容器 ready 且已启动。
func podReadyFromStatus(phase string, conditions []K8sCondition, containers []K8sContainerStatus) bool {
	for _, cond := range conditions {
		if cond.Type == "Ready" {
			return cond.Status == "True"
		}
	}
	if len(containers) == 0 {
		return phase == "Running"
	}
	for _, container := range containers {
		if !container.Ready {
			return false
		}
	}
	return true
}

func containerRestartSum(containers []K8sContainerStatus) int32 {
	var total int32
	for _, container := range containers {
		total += container.RestartCount
	}
	return total
}
