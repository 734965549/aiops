package application

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/change/domain"
	"github.com/734965549/aiops/pkg/logger"
	"github.com/google/uuid"
)

// 发版观测采集（发版链路自动排查扩容）：
// 在 CCE 发版采集同一轮快照上，为近期发版事件记录工作负载/Pod 健康摘要，
// 并按需补采该命名空间 K8s 事件、容器当前/上一次日志（已脱敏）与 SWR 镜像 tag 元数据。
//
// 设计约束：
//   - 只处理 captureWindow 内开始的发版事件（避免首次回补的历史事件触发日志/事件采集）；
//   - 单目标每轮最多补采 maxEnrichPerTarget 个事件，日志只取异常 Pod 优先、限量容器；
//   - 采集失败只记日志并记录状态（后续轮次重试），不阻断发版事件主链；
//   - 快照/事件/日志均为只读事实；日志在 provider 侧已脱敏并按字节截断。

const (
	releaseObservationCaptureWindow = 30 * time.Minute
	releaseObservationEnrichWindow  = 30 * time.Minute
	releaseObservationMaxEvents     = 20
	releaseObservationMaxEnrich     = 5
	releaseObservationMaxPods       = 10
	releaseObservationMaxLogPods    = 2
	releaseObservationMaxLogCont    = 2
	releaseObservationMaxLogCalls   = 8
	releaseObservationMaxEventsKeep = 30
)

const (
	observationStatusOK            = "ok"
	observationStatusError         = "error"
	observationStatusUnavailable   = "unavailable"
	observationStatusNotApplicable = "skipped"
	observationStatusNoDiagnostic  = "no_source"
)

// ReleaseObservationCollector 发版观测采集编排。
type ReleaseObservationCollector struct {
	events       ReleaseEventRepository
	observations ReleaseObservationRepository
	diagnostics  ReleaseDiagnosticSource
	images       ReleaseImageMetadataSource
	now          func() time.Time
}

func NewReleaseObservationCollector(events ReleaseEventRepository, observations ReleaseObservationRepository) *ReleaseObservationCollector {
	return &ReleaseObservationCollector{events: events, observations: observations, now: time.Now}
}

func (c *ReleaseObservationCollector) SetDiagnostics(source ReleaseDiagnosticSource) {
	c.diagnostics = source
}

func (c *ReleaseObservationCollector) SetImageMetadataSource(source ReleaseImageMetadataSource) {
	c.images = source
}

// CollectForTarget 为一轮集群快照中近期发版事件写入/刷新观测快照。
func (c *ReleaseObservationCollector) CollectForTarget(ctx context.Context, target ReleaseEventTarget, snapshot *ReleaseClusterSnapshot) (int, error) {
	if c == nil || c.events == nil || c.observations == nil || snapshot == nil {
		return 0, nil
	}
	now := c.now().UTC()
	from := now.Add(-releaseObservationCaptureWindow)
	events, _, err := c.events.List(ctx, ReleaseEventFilter{
		ClusterID: target.CloudClusterID, StartedFrom: &from, StartedTo: &now, Limit: 50,
	})
	if err != nil {
		return 0, err
	}
	written, enriched := 0, 0
	for i := range events {
		event := &events[i]
		if !isObservableReleaseEvent(event) {
			continue
		}
		if written >= releaseObservationMaxEvents {
			break
		}
		existing, getErr := c.observations.GetByEventID(ctx, event.EventID)
		if getErr != nil && !errors.Is(getErr, domain.ErrReleaseObservationNotFound) {
			logger.From(ctx).Warn("release observation load failed",
				logger.String("event_id", event.EventID), logger.Error(getErr))
			existing = nil
		}
		mayEnrich := enriched < releaseObservationMaxEnrich && !event.StartedAt.Before(now.Add(-releaseObservationEnrichWindow))
		obs, changed := c.mergeObservation(ctx, target, snapshot, event, existing, now, mayEnrich)
		if !changed {
			continue
		}
		if err := c.observations.Upsert(ctx, obs); err != nil {
			logger.From(ctx).Warn("release observation upsert failed",
				logger.String("event_id", event.EventID), logger.Error(err))
			continue
		}
		written++
		if mayEnrich && (existing == nil || existing.LogsStatus != observationStatusOK || existing.EventsStatus != observationStatusOK || existing.ImagesStatus != observationStatusOK) {
			enriched++
		}
	}
	return written, nil
}

func isObservableReleaseEvent(event *domain.ReleaseEvent) bool {
	if event == nil || event.Origin != domain.ReleaseOriginCCE {
		return false
	}
	return strings.TrimSpace(event.Namespace) != "" && strings.TrimSpace(event.WorkloadKind) != "" && strings.TrimSpace(event.WorkloadName) != ""
}

func (c *ReleaseObservationCollector) mergeObservation(
	ctx context.Context, target ReleaseEventTarget, snapshot *ReleaseClusterSnapshot,
	event *domain.ReleaseEvent, existing *domain.ReleaseObservation, now time.Time, mayEnrich bool,
) (*domain.ReleaseObservation, bool) {
	summary := buildReleaseObservationSummary(snapshot, event)
	health := domain.EvaluateReleaseObservationHealth(summary)
	obs := &domain.ReleaseObservation{
		ObservationID: "obs-" + uuid.NewString(), EventID: event.EventID,
		IntegrationAccountID: target.AccountID, CloudClusterID: target.CloudClusterID,
		Namespace: event.Namespace, WorkloadKind: event.WorkloadKind, WorkloadName: event.WorkloadName,
		ObservedAt: now, HealthStatus: health, Summary: summary,
		Events: []domain.ReleaseObservedEvent{}, Logs: []domain.ReleaseObservedLog{},
		Images: []domain.ReleaseImageMetadata{}, CreatedAt: now, UpdatedAt: now,
	}
	if existing != nil {
		obs.ObservationID = existing.ObservationID
		obs.CreatedAt = existing.CreatedAt
		obs.Events, obs.Logs, obs.Images = existing.Events, existing.Logs, existing.Images
		obs.EventsStatus, obs.LogsStatus, obs.ImagesStatus = existing.EventsStatus, existing.LogsStatus, existing.ImagesStatus
	}
	changed := existing == nil || existing.HealthStatus != health || !sameJSON(existing.Summary, summary)
	if mayEnrich && c.diagnostics != nil {
		if obs.EventsStatus == "" || obs.EventsStatus == observationStatusError {
			if events, ok := c.fetchWorkloadEvents(ctx, target, event, summary); ok {
				obs.Events, obs.EventsStatus = events, observationStatusOK
				changed = true
			}
		}
		if obs.LogsStatus == "" || obs.LogsStatus == observationStatusError {
			if logs, status := c.fetchWorkloadLogs(ctx, target, event.Namespace, summary); status != "" {
				obs.Logs, obs.LogsStatus = logs, status
				changed = true
			}
		}
	}
	if mayEnrich && c.images != nil && len(event.ImagesAfter) > 0 && imagesNeedLookup(obs) {
		if images, err := c.images.LookupImageTags(ctx, target, event.ImagesAfter); err != nil {
			logger.From(ctx).Warn("release image metadata lookup failed",
				logger.String("event_id", event.EventID), logger.Error(err))
			obs.ImagesStatus = observationStatusError
			changed = true
		} else {
			obs.Images, obs.ImagesStatus = images, observationStatusOK
			if imagesAllLookupFailed(images) {
				obs.ImagesStatus = observationStatusError
			}
			changed = true
		}
	}
	if !changed {
		return obs, false
	}
	obs.UpdatedAt = now
	return obs, true
}

// imagesAllLookupFailed 所有镜像都因查询失败（而非明确 not_found/非 SWR）拿不到元数据时，
// 状态标为 error 而非 ok，避免把外部失败伪装成成功。
func imagesAllLookupFailed(images []domain.ReleaseImageMetadata) bool {
	if len(images) == 0 {
		return false
	}
	for _, img := range images {
		if img.Found {
			return false
		}
		if img.Reason != "lookup_failed" && img.Reason != "lookup_unavailable" {
			return false
		}
	}
	return true
}

// imagesNeedLookup 判定是否需要重试 SWR 元数据查询：
// 未查询过/整体失败，或存在 lookup_failed/lookup_unavailable 的条目（单镜像失败不阻断其它镜像，
// 整体状态仍可能是 ok，因此必须按条目标记重试）。
func imagesNeedLookup(obs *domain.ReleaseObservation) bool {
	if obs == nil || obs.ImagesStatus == "" || obs.ImagesStatus == observationStatusError {
		return true
	}
	for _, img := range obs.Images {
		if !img.Found && (img.Reason == "lookup_failed" || img.Reason == "lookup_unavailable") {
			return true
		}
	}
	return false
}

func buildReleaseObservationSummary(snapshot *ReleaseClusterSnapshot, event *domain.ReleaseEvent) domain.ReleaseObservationSummary {
	summary := domain.ReleaseObservationSummary{}
	for i := range snapshot.Workloads {
		wl := &snapshot.Workloads[i]
		if wl.Namespace != event.Namespace || wl.Kind != event.WorkloadKind || wl.Name != event.WorkloadName {
			continue
		}
		summary.Desired, summary.Ready = wl.Desired, wl.Ready
		summary.Updated, summary.Unavailable = wl.Updated, wl.Unavailable
		summary.FailedReason = wl.FailedReason
		for _, cond := range wl.Conditions {
			summary.Conditions = append(summary.Conditions, domain.ReleaseObservedCondition{
				Type: cond.Type, Status: cond.Status, Reason: cond.Reason, Message: cond.Message,
			})
		}
		break
	}
	pods := make([]domain.ReleaseObservedPod, 0)
	for i := range snapshot.Pods {
		pod := &snapshot.Pods[i]
		if pod.Namespace != event.Namespace || pod.WorkloadKind != event.WorkloadKind || pod.WorkloadName != event.WorkloadName {
			continue
		}
		pods = append(pods, observedPodToDomain(pod))
	}
	sort.SliceStable(pods, func(i, j int) bool {
		pi, pj := observedPodAnomalyScore(pods[i]), observedPodAnomalyScore(pods[j])
		if pi != pj {
			return pi > pj
		}
		return pods[i].Name < pods[j].Name
	})
	if len(pods) > releaseObservationMaxPods {
		pods = pods[:releaseObservationMaxPods]
	}
	summary.Pods = pods
	return summary
}

func observedPodToDomain(pod *ObservedPodStatus) domain.ReleaseObservedPod {
	out := domain.ReleaseObservedPod{
		Name: pod.Name, Phase: pod.Phase, NodeName: pod.NodeName,
		Ready: pod.Ready, RestartCount: pod.RestartCount,
	}
	for _, container := range pod.Containers {
		item := domain.ReleaseObservedContainer{
			Name: container.Name, Ready: container.Ready, RestartCount: container.RestartCount,
			WaitingReason: container.WaitingReason, WaitingMessage: container.WaitingMessage,
			Terminated:     observedTerminationToDomain(container.Terminated),
			LastTerminated: observedTerminationToDomain(container.LastTerminated),
		}
		out.Containers = append(out.Containers, item)
	}
	return out
}

func observedTerminationToDomain(in *ObservedTermination) *domain.ReleaseObservedTerminated {
	if in == nil {
		return nil
	}
	return &domain.ReleaseObservedTerminated{
		ExitCode: in.ExitCode, Reason: in.Reason, Message: in.Message, FinishedAt: in.FinishedAt,
	}
}

func observedPodAnomalyScore(pod domain.ReleaseObservedPod) int {
	score := 0
	if !pod.Ready {
		score += 4
	}
	if pod.RestartCount > 0 {
		score += 2
	}
	for _, container := range pod.Containers {
		if container.WaitingReason != "" {
			score += 3
		}
		if container.LastTerminated != nil && container.LastTerminated.ExitCode != 0 {
			score += 2
		}
	}
	return score
}

func (c *ReleaseObservationCollector) fetchWorkloadEvents(ctx context.Context, target ReleaseEventTarget, event *domain.ReleaseEvent, summary domain.ReleaseObservationSummary) ([]domain.ReleaseObservedEvent, bool) {
	events, err := c.diagnostics.FetchNamespaceEvents(ctx, target, event.Namespace)
	if err != nil {
		logger.From(ctx).Warn("release observation namespace events failed",
			logger.String("event_id", event.EventID), logger.Error(err))
		return nil, false
	}
	podNames := map[string]bool{}
	for _, pod := range summary.Pods {
		podNames[pod.Name] = true
	}
	selected := selectWorkloadEvents(events, event.Namespace, event.WorkloadKind, event.WorkloadName, podNames)
	return selected, true
}

// selectWorkloadEvents 过滤与工作负载直接相关的事件：工作负载对象自身、其 Pod、
// 以及命名符合 Owner 链命名惯例（<工作负载名>-<hash>）的 ReplicaSet；Warning 优先、按时间倒序、限量。
func selectWorkloadEvents(events []ObservedK8sEvent, ns, kind, name string, podNames map[string]bool) []domain.ReleaseObservedEvent {
	out := make([]domain.ReleaseObservedEvent, 0)
	for _, event := range events {
		if event.Namespace != ns {
			continue
		}
		relevant := (event.InvolvedKind == kind && event.InvolvedName == name) ||
			(event.InvolvedKind == "Pod" && podNames[event.InvolvedName]) ||
			(event.InvolvedKind == "ReplicaSet" && strings.HasPrefix(event.InvolvedName, name+"-"))
		if !relevant {
			continue
		}
		out = append(out, domain.ReleaseObservedEvent{
			Type: event.Type, Reason: event.Reason, Message: event.Message,
			InvolvedKind: event.InvolvedKind, InvolvedName: event.InvolvedName,
			Count: event.Count, FirstSeenUnix: event.FirstSeenUnix, LastSeenUnix: event.LastSeenUnix,
		})
	}
	sort.SliceStable(out, func(i, j int) bool {
		wi, wj := 0, 0
		if out[i].Type == "Warning" {
			wi = 1
		}
		if out[j].Type == "Warning" {
			wj = 1
		}
		if wi != wj {
			return wi > wj
		}
		return out[i].LastSeenUnix > out[j].LastSeenUnix
	})
	if len(out) > releaseObservationMaxEventsKeep {
		out = out[:releaseObservationMaxEventsKeep]
	}
	return out
}

type releaseLogTarget struct {
	pod       string
	container string
	previous  bool
}

func (c *ReleaseObservationCollector) fetchWorkloadLogs(ctx context.Context, target ReleaseEventTarget, namespace string, summary domain.ReleaseObservationSummary) ([]domain.ReleaseObservedLog, string) {
	targets := selectReleaseLogTargets(summary)
	if len(targets) == 0 {
		return nil, observationStatusNotApplicable
	}
	logs := make([]domain.ReleaseObservedLog, 0, len(targets))
	fetched, unavailable, failed := 0, 0, 0
	for _, item := range targets {
		if fetched >= releaseObservationMaxLogCalls {
			break
		}
		result, err := c.diagnostics.FetchPodLogs(ctx, target, namespace, item.pod, item.container, item.previous)
		fetched++
		if err != nil {
			failed++
			logger.From(ctx).Warn("release observation pod logs failed",
				logger.String("pod", item.pod), logger.String("container", item.container), logger.Error(err))
			continue
		}
		if result == nil || !result.Available || strings.TrimSpace(result.Content) == "" {
			unavailable++
			continue
		}
		logs = append(logs, domain.ReleaseObservedLog{
			Pod: item.pod, Container: item.container, Previous: item.previous,
			Truncated: result.Truncated, Content: result.Content,
		})
	}
	switch {
	case len(logs) > 0:
		return logs, observationStatusOK
	case failed > 0:
		return logs, observationStatusError
	case unavailable > 0:
		return logs, observationStatusUnavailable
	default:
		return logs, observationStatusNotApplicable
	}
}

// selectReleaseLogTargets 异常 Pod 优先、限量选取日志目标；每个容器先取当前日志，
// 有重启/终止痕迹时再取 previous 日志。
func selectReleaseLogTargets(summary domain.ReleaseObservationSummary) []releaseLogTarget {
	targets := make([]releaseLogTarget, 0, 4)
	for _, pod := range summary.Pods {
		if len(targets) >= releaseObservationMaxLogPods {
			break
		}
		if pod.Ready && pod.RestartCount == 0 && !podHasWaiting(pod) {
			continue
		}
		containers := pod.Containers
		if len(containers) == 0 {
			targets = append(targets, releaseLogTarget{pod: pod.Name})
			continue
		}
		for i, container := range containers {
			if i >= releaseObservationMaxLogCont {
				break
			}
			targets = append(targets, releaseLogTarget{pod: pod.Name, container: container.Name})
			if container.RestartCount > 0 || container.LastTerminated != nil || container.Terminated != nil {
				targets = append(targets, releaseLogTarget{pod: pod.Name, container: container.Name, previous: true})
			}
		}
	}
	if len(targets) > 0 {
		return targets
	}
	// 没有异常 Pod 时，发布事件仍取第一个 Pod 当前日志作为发布后启动快照（限量 1 个）。
	if len(summary.Pods) > 0 {
		pod := summary.Pods[0]
		if len(pod.Containers) > 0 {
			return []releaseLogTarget{{pod: pod.Name, container: pod.Containers[0].Name}}
		}
		return []releaseLogTarget{{pod: pod.Name}}
	}
	return targets
}

func podHasWaiting(pod domain.ReleaseObservedPod) bool {
	for _, container := range pod.Containers {
		if container.WaitingReason != "" {
			return true
		}
	}
	return false
}

func sameJSON(a, b any) bool {
	rawA, errA := json.Marshal(a)
	rawB, errB := json.Marshal(b)
	if errA != nil || errB != nil {
		return false
	}
	return string(rawA) == string(rawB)
}
