package domain

import (
	"errors"
	"time"
)

// ErrReleaseObservationNotFound 表示发版事件尚无观测快照。
var ErrReleaseObservationNotFound = errors.New("release observation not found")

// 发版观测快照（发版链路自动排查扩容）：把发版事件发生时/发生后工作负载与 Pod 的
// 真实健康状态、K8s 事件、容器日志、镜像元数据落库，供 AI 诊断与页面追溯使用。
// 安全边界：只保存 status 摘要、截断首行事件与脱敏后的容器日志；不保存环境变量/Secret/ConfigMap。

const (
	ObservationHealthHealthy  = "healthy"
	ObservationHealthDegraded = "degraded"
	ObservationHealthFailed   = "failed"
	ObservationHealthUnknown  = "unknown"
)

// ReleaseObservation 是一个发版事件的观测快照（每个事件一行，幂等更新）。
type ReleaseObservation struct {
	ObservationID        string                    `json:"observation_id"`
	EventID              string                    `json:"event_id"`
	IntegrationAccountID string                    `json:"integration_account_id"`
	CloudClusterID       string                    `json:"cloud_cluster_id"`
	Namespace            string                    `json:"namespace"`
	WorkloadKind         string                    `json:"workload_kind"`
	WorkloadName         string                    `json:"workload_name"`
	ObservedAt           time.Time                 `json:"observed_at"`
	HealthStatus         string                    `json:"health_status"`
	Summary              ReleaseObservationSummary `json:"summary"`
	Events               []ReleaseObservedEvent    `json:"events"`
	Logs                 []ReleaseObservedLog      `json:"logs"`
	Images               []ReleaseImageMetadata    `json:"images"`
	EventsStatus         string                    `json:"events_status"`
	LogsStatus           string                    `json:"logs_status"`
	ImagesStatus         string                    `json:"images_status"`
	CreatedAt            time.Time                 `json:"created_at"`
	UpdatedAt            time.Time                 `json:"updated_at"`
}

// ReleaseObservationSummary 工作负载与 Pod 健康摘要。
type ReleaseObservationSummary struct {
	Desired      int32                      `json:"desired"`
	Ready        int32                      `json:"ready"`
	Updated      int32                      `json:"updated,omitempty"`
	Unavailable  int32                      `json:"unavailable,omitempty"`
	FailedReason string                     `json:"failed_reason,omitempty"`
	Conditions   []ReleaseObservedCondition `json:"conditions,omitempty"`
	Pods         []ReleaseObservedPod       `json:"pods,omitempty"`
}

// ReleaseObservedCondition 工作负载 status.conditions 摘要。
type ReleaseObservedCondition struct {
	Type    string `json:"type"`
	Status  string `json:"status"`
	Reason  string `json:"reason,omitempty"`
	Message string `json:"message,omitempty"`
}

// ReleaseObservedPod 是 Pod 级健康摘要。
type ReleaseObservedPod struct {
	Name         string                     `json:"name"`
	Phase        string                     `json:"phase,omitempty"`
	NodeName     string                     `json:"node_name,omitempty"`
	Ready        bool                       `json:"ready"`
	RestartCount int32                      `json:"restart_count"`
	Containers   []ReleaseObservedContainer `json:"containers,omitempty"`
}

// ReleaseObservedContainer 是容器状态摘要。
type ReleaseObservedContainer struct {
	Name           string                     `json:"name"`
	Ready          bool                       `json:"ready"`
	RestartCount   int32                      `json:"restart_count"`
	WaitingReason  string                     `json:"waiting_reason,omitempty"`
	WaitingMessage string                     `json:"waiting_message,omitempty"`
	Terminated     *ReleaseObservedTerminated `json:"terminated,omitempty"`
	LastTerminated *ReleaseObservedTerminated `json:"last_terminated,omitempty"`
}

// ReleaseObservedTerminated 是容器终止状态（exitCode 是崩溃根因核心信号）。
type ReleaseObservedTerminated struct {
	ExitCode   int32      `json:"exit_code"`
	Reason     string     `json:"reason,omitempty"`
	Message    string     `json:"message,omitempty"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
}

// ReleaseObservedEvent 是归属到工作负载/Pod 的 K8s 事件摘要。
type ReleaseObservedEvent struct {
	Type          string `json:"type"`
	Reason        string `json:"reason"`
	Message       string `json:"message,omitempty"`
	InvolvedKind  string `json:"involved_kind"`
	InvolvedName  string `json:"involved_name"`
	Count         int32  `json:"count"`
	FirstSeenUnix int64  `json:"first_seen_unix,omitempty"`
	LastSeenUnix  int64  `json:"last_seen_unix,omitempty"`
}

// ReleaseObservedLog 是一段脱敏、截断后的容器日志。
type ReleaseObservedLog struct {
	Pod       string `json:"pod"`
	Container string `json:"container,omitempty"`
	Previous  bool   `json:"previous"`
	Truncated bool   `json:"truncated,omitempty"`
	Content   string `json:"content"`
}

// ReleaseImageMetadata 是 SWR 镜像 tag 元数据（tag 覆盖/构建时间/digest/大小）。
type ReleaseImageMetadata struct {
	Image          string     `json:"image"`
	Found          bool       `json:"found"`
	Reason         string     `json:"reason,omitempty"`
	Registry       string     `json:"registry,omitempty"`
	Namespace      string     `json:"namespace,omitempty"`
	Repository     string     `json:"repository,omitempty"`
	Tag            string     `json:"tag,omitempty"`
	Digest         string     `json:"digest,omitempty"`
	SizeBytes      int64      `json:"size_bytes,omitempty"`
	TagUpdatedAt   *time.Time `json:"tag_updated_at,omitempty"`
	TagCreatedAt   *time.Time `json:"tag_created_at,omitempty"`
	ImageCreated   *time.Time `json:"image_created,omitempty"`
	CheckedAt      time.Time  `json:"checked_at"`
	TagOverwritten bool       `json:"tag_overwritten,omitempty"`
}

// EvaluateReleaseObservationHealth 由工作负载与 Pod 摘要确定性判定健康状态。
// 规则：
//   - failed：工作负载有失败 condition，或 Pod 进入 CrashLoopBackOff/ImagePull 等崩溃等待，
//     或未就绪 Pod 存在非零退出码/失败阶段；
//   - degraded：副本未全部就绪、Pod 未就绪、存在重启或容器等待；
//   - healthy：期望副本全部就绪且无异常信号；
//   - unknown：没有任何工作负载/Pod 信息。
func EvaluateReleaseObservationHealth(summary ReleaseObservationSummary) string {
	if summary.Desired == 0 && len(summary.Pods) == 0 && summary.FailedReason == "" {
		return ObservationHealthUnknown
	}
	if summary.FailedReason != "" {
		return ObservationHealthFailed
	}
	for _, pod := range summary.Pods {
		if pod.Phase == "Failed" {
			return ObservationHealthFailed
		}
		for _, container := range pod.Containers {
			switch container.WaitingReason {
			case "CrashLoopBackOff", "CreateContainerConfigError", "CreateContainerError",
				"ErrImagePull", "ImagePullBackOff", "InvalidImageName":
				return ObservationHealthFailed
			}
			if !pod.Ready && container.LastTerminated != nil && container.LastTerminated.ExitCode != 0 {
				return ObservationHealthFailed
			}
			if !pod.Ready && container.Terminated != nil && container.Terminated.ExitCode != 0 {
				return ObservationHealthFailed
			}
		}
	}
	degraded := summary.Desired > 0 && summary.Ready < summary.Desired
	if summary.Unavailable > 0 {
		degraded = true
	}
	for _, pod := range summary.Pods {
		if !pod.Ready {
			degraded = true
		}
		if pod.RestartCount > 0 {
			degraded = true
		}
		for _, container := range pod.Containers {
			if container.WaitingReason != "" || container.RestartCount > 0 {
				degraded = true
			}
		}
	}
	if degraded {
		return ObservationHealthDegraded
	}
	return ObservationHealthHealthy
}
