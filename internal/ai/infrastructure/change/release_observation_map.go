package change

import (
	"context"
	"strings"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	changedomain "github.com/734965549/aiops/internal/change/domain"
)

// releaseObservationReader 读取发版观测快照（发版链路诊断证据补全）。
type releaseObservationReader interface {
	ListReleaseObservations(ctx context.Context, eventIDs []string) ([]changedomain.ReleaseObservation, error)
}

const (
	observationMaxPods   = 5
	observationMaxEvents = 8
	observationMaxLogs   = 3
	observationMaxImages = 3
	observationLogCap    = 1200
)

// loadReleaseObservations 批量加载发版观测快照，失败只降级为无观测（不阻断变更证据）。
// 返回按 event_id 索引的结果；nil reader 返回空 map。
func loadReleaseObservations(ctx context.Context, reader releaseObservationReader, rows []changedomain.ReleaseEvent) map[string]*changedomain.ReleaseObservation {
	out := map[string]*changedomain.ReleaseObservation{}
	if reader == nil || len(rows) == 0 {
		return out
	}
	ids := make([]string, 0, len(rows))
	for i := range rows {
		if id := strings.TrimSpace(rows[i].EventID); id != "" {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return out
	}
	observations, err := reader.ListReleaseObservations(ctx, ids)
	if err != nil {
		return out
	}
	for i := range observations {
		obs := observations[i]
		if obs.EventID == "" {
			continue
		}
		copied := obs
		out[obs.EventID] = &copied
	}
	return out
}

// mapReleaseObservationItem 把领域观测快照裁剪为诊断/提示词使用的最小视图。
func mapReleaseObservationItem(obs *changedomain.ReleaseObservation) *aiapp.ReleaseObservationItem {
	if obs == nil {
		return nil
	}
	item := &aiapp.ReleaseObservationItem{
		HealthStatus: obs.HealthStatus, ObservedAt: obs.ObservedAt.Unix(),
		Desired: obs.Summary.Desired, Ready: obs.Summary.Ready, Unavailable: obs.Summary.Unavailable,
		FailedReason: obs.Summary.FailedReason,
	}
	for i := range obs.Summary.Pods {
		if i >= observationMaxPods {
			break
		}
		item.Pods = append(item.Pods, mapObservationPod(&obs.Summary.Pods[i]))
	}
	for i := range obs.Events {
		if i >= observationMaxEvents {
			break
		}
		ev := obs.Events[i]
		item.Events = append(item.Events, aiapp.ReleaseObservationEvent{
			Type: ev.Type, Reason: ev.Reason, Message: ev.Message,
			InvolvedKind: ev.InvolvedKind, InvolvedName: ev.InvolvedName,
			Count: ev.Count, LastSeenUnix: ev.LastSeenUnix,
		})
	}
	for i := range obs.Logs {
		if i >= observationMaxLogs {
			break
		}
		logEntry := obs.Logs[i]
		content := logEntry.Content
		if len(content) > observationLogCap {
			content = content[len(content)-observationLogCap:]
		}
		item.Logs = append(item.Logs, aiapp.ReleaseObservationLog{
			Pod: logEntry.Pod, Container: logEntry.Container,
			Previous: logEntry.Previous, Truncated: logEntry.Truncated || len(logEntry.Content) > observationLogCap,
			Content: content,
		})
	}
	for i := range obs.Images {
		if i >= observationMaxImages {
			break
		}
		img := obs.Images[i]
		entry := aiapp.ReleaseObservationImage{
			Image: img.Image, Found: img.Found, Reason: img.Reason, Tag: img.Tag,
			Digest: img.Digest, SizeBytes: img.SizeBytes, TagOverwritten: img.TagOverwritten,
			CheckedAt: img.CheckedAt.Unix(),
		}
		if img.TagCreatedAt != nil {
			entry.TagCreatedAt = img.TagCreatedAt.Unix()
		}
		if img.TagUpdatedAt != nil {
			entry.TagUpdatedAt = img.TagUpdatedAt.Unix()
		}
		item.Images = append(item.Images, entry)
	}
	return item
}

func mapObservationPod(pod *changedomain.ReleaseObservedPod) aiapp.ReleaseObservationPod {
	out := aiapp.ReleaseObservationPod{
		Name: pod.Name, Phase: pod.Phase, Ready: pod.Ready, RestartCount: pod.RestartCount,
	}
	for i := range pod.Containers {
		container := pod.Containers[i]
		entry := aiapp.ReleaseObservationCont{
			Name: container.Name, Ready: container.Ready, RestartCount: container.RestartCount,
			WaitingReason: container.WaitingReason,
		}
		if container.Terminated != nil {
			code := container.Terminated.ExitCode
			entry.ExitCode = &code
			entry.ExitReason = container.Terminated.Reason
			entry.ExitMessage = container.Terminated.Message
		}
		if container.LastTerminated != nil {
			code := container.LastTerminated.ExitCode
			entry.LastExitCode = &code
			entry.LastExitReason = container.LastTerminated.Reason
			entry.LastExitMessage = container.LastTerminated.Message
		}
		out.Containers = append(out.Containers, entry)
	}
	return out
}
