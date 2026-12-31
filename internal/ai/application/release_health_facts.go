package application

import (
	"fmt"
	"strings"
	"time"
)

// 发版链路确定性诊断事实（优先级 4）：
// 把"发版事件 → 工作负载/Pod 健康 → K8s 事件 → 容器日志 → SWR 镜像元数据"串成可核验事实，
// 并给出时间相关线索（不把相关性说成已证实因果）。数据源：
//   1) recent_changes 证据中的发版观测快照（健康/事件/日志/镜像元数据）；
//   2) k8s_workload_events 独立证据中的 Pod 健康与 Warning 事件（即使无发版事件也生效）。

const (
	releaseHealthMaxItems      = 2
	releaseHealthMaxPodsListed = 2
	releaseHealthMaxEventsList = 3
	releaseHealthMaxLogsListed = 2
	releaseHealthMaxImagesList = 2
	releaseHealthMessageMaxLen = 160
	releaseHealthLogLineMaxLen = 240
)

// buildReleaseHealthFacts 从证据信封中提取发版观测与 K8s 工作负载健康事实。
func buildReleaseHealthFacts(data *chatContextData, loc *time.Location) []ChatDiagnosisFact {
	if data == nil {
		return nil
	}
	if loc == nil {
		loc = time.UTC
	}
	out := make([]ChatDiagnosisFact, 0, 8)
	seen := map[string]bool{}
	add := func(evidenceID, pointer, statement string) {
		statement = strings.TrimSpace(statement)
		if statement == "" {
			return
		}
		key := evidenceID + "|" + statement
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, ChatDiagnosisFact{Statement: statement, EvidenceID: evidenceID, Pointer: pointer})
	}
	for _, env := range evidenceItems(data) {
		if env.Status != EvidenceStatusOK || env.EvidenceID == "" {
			continue
		}
		switch payload := env.Payload.(type) {
		case *RecentChangesResult:
			appendRecentChangesObservationFacts(&out, seen, env.EvidenceID, payload, loc)
		case RecentChangesResult:
			appendRecentChangesObservationFacts(&out, seen, env.EvidenceID, &payload, loc)
		case *K8sWorkloadEventsResult:
			appendK8sWorkloadHealthFacts(env.EvidenceID, payload, loc, add)
		case K8sWorkloadEventsResult:
			appendK8sWorkloadHealthFacts(env.EvidenceID, &payload, loc, add)
		}
	}
	// 部分路径 K8s 证据未进信封集合（如 analyze 直接挂 Postgres 证据），补扫一次。
	if data.Postgres != nil && data.Postgres.K8sWorkloadEventsEvidence != nil {
		ev := data.Postgres.K8sWorkloadEventsEvidence
		if ev.Status == EvidenceStatusOK && ev.EvidenceID != "" {
			appendK8sWorkloadHealthFacts(ev.EvidenceID, ev, loc, add)
		}
	}
	return out
}

func appendRecentChangesObservationFacts(out *[]ChatDiagnosisFact, seen map[string]bool, evidenceID string, result *RecentChangesResult, loc *time.Location) {
	if result == nil {
		return
	}
	listed := 0
	for i := range result.Items {
		item := &result.Items[i]
		if item.Observation == nil || listed >= releaseHealthMaxItems {
			continue
		}
		listed++
		pointer := fmt.Sprintf("/items/%d/observation", i)
		for _, statement := range releaseObservationStatements(item, loc) {
			key := evidenceID + "|" + statement
			if seen[key] {
				continue
			}
			seen[key] = true
			*out = append(*out, ChatDiagnosisFact{Statement: statement, EvidenceID: evidenceID, Pointer: pointer})
		}
	}
}

func releaseObservationStatements(item *RecentChangeItem, loc *time.Location) []string {
	obs := item.Observation
	if obs == nil {
		return nil
	}
	statements := make([]string, 0, 5)
	label := strings.TrimSpace(item.ServiceName)
	if label == "" {
		label = strings.TrimSpace(item.Title)
	}
	healthText := releaseHealthLabel(obs.HealthStatus)
	parts := []string{fmt.Sprintf("发版观测：%s（%s）于 %s 开始，事件状态 %s，工作负载健康 %s",
		firstNonEmptyString(label, "未知服务"), firstNonEmptyString(item.Kind, "release"),
		EvidenceLocalTime(item.StartedAt, loc), firstNonEmptyString(item.Status, "unknown"), healthText)}
	if obs.Desired > 0 || obs.Ready > 0 || obs.Unavailable > 0 {
		parts = append(parts, fmt.Sprintf("副本 desired=%d ready=%d unavailable=%d", obs.Desired, obs.Ready, obs.Unavailable))
	}
	if obs.FailedReason != "" {
		parts = append(parts, "失败原因 "+obs.FailedReason)
	}
	statements = append(statements, strings.Join(parts, "；"))
	if podStatement := releasePodHealthStatement(obs.Pods); podStatement != "" {
		statements = append(statements, podStatement)
	}
	if eventStatement := releaseK8sEventStatement(obs.Events); eventStatement != "" {
		statements = append(statements, eventStatement)
	}
	if logStatement := releaseContainerLogStatement(obs.Logs); logStatement != "" {
		statements = append(statements, logStatement)
	}
	if imageStatement := releaseImageMetadataStatement(obs.Images, item.StartedAt, loc); imageStatement != "" {
		statements = append(statements, imageStatement)
	}
	if obs.HealthStatus == "failed" || obs.HealthStatus == "degraded" {
		statements = append(statements, fmt.Sprintf(
			"规则线索：该工作负载在发版后出现异常（健康 %s，观测于 %s）；这是时间相关线索而非已证实因果，优先核对新版本镜像入口/启动命令/配置与容器日志",
			healthText, EvidenceLocalTime(obs.ObservedAt, loc)))
	}
	return statements
}

func releaseHealthLabel(status string) string {
	switch status {
	case "healthy":
		return "healthy（健康）"
	case "degraded":
		return "degraded（降级：未全部就绪/存在重启）"
	case "failed":
		return "failed（失败：崩溃/未就绪/工作负载失败）"
	default:
		return "unknown（无足够健康数据）"
	}
}

func releasePodHealthStatement(pods []ReleaseObservationPod) string {
	if len(pods) == 0 {
		return ""
	}
	readyCount := 0
	restarts := int32(0)
	for i := range pods {
		if pods[i].Ready {
			readyCount++
		}
		restarts += pods[i].RestartCount
	}
	details := make([]string, 0, releaseHealthMaxPodsListed)
	listed := 0
	for i := range pods {
		pod := &pods[i]
		if pod.Ready && pod.RestartCount == 0 && !releasePodHasWaiting(pod) {
			continue
		}
		if listed >= releaseHealthMaxPodsListed {
			break
		}
		listed++
		parts := []string{fmt.Sprintf("Pod %s", pod.Name)}
		if pod.Phase != "" {
			parts = append(parts, "phase "+pod.Phase)
		}
		if !pod.Ready {
			parts = append(parts, "未就绪")
		}
		if pod.RestartCount > 0 {
			parts = append(parts, fmt.Sprintf("重启 %d 次", pod.RestartCount))
		}
		for j := range pod.Containers {
			container := &pod.Containers[j]
			if container.WaitingReason != "" {
				parts = append(parts, fmt.Sprintf("容器 %s 等待 %s", container.Name, container.WaitingReason))
			}
			if container.LastExitCode != nil {
				parts = append(parts, fmt.Sprintf("容器 %s 上次终止 exit=%d %s %s", container.Name,
					*container.LastExitCode, container.LastExitReason, truncateReleaseFactText(container.LastExitMessage)))
			} else if container.ExitCode != nil {
				parts = append(parts, fmt.Sprintf("容器 %s 终止 exit=%d %s %s", container.Name,
					*container.ExitCode, container.ExitReason, truncateReleaseFactText(container.ExitMessage)))
			}
		}
		details = append(details, strings.Join(parts, "，"))
	}
	summary := fmt.Sprintf("Pod 健康：ready %d/%d，重启合计 %d", readyCount, len(pods), restarts)
	if len(details) == 0 {
		return summary
	}
	return summary + "；异常 Pod：" + strings.Join(details, "；")
}

func releasePodHasWaiting(pod *ReleaseObservationPod) bool {
	for i := range pod.Containers {
		if pod.Containers[i].WaitingReason != "" {
			return true
		}
	}
	return false
}

func releaseK8sEventStatement(events []ReleaseObservationEvent) string {
	if len(events) == 0 {
		return ""
	}
	parts := make([]string, 0, releaseHealthMaxEventsList)
	for i := range events {
		if i >= releaseHealthMaxEventsList {
			break
		}
		ev := events[i]
		parts = append(parts, fmt.Sprintf("%s %s ×%d（%s/%s）：%s",
			ev.Type, ev.Reason, ev.Count, ev.InvolvedKind, ev.InvolvedName, truncateReleaseFactText(ev.Message)))
	}
	return "K8s 事件（归属该工作负载）：" + strings.Join(parts, "；")
}

func releaseContainerLogStatement(logs []ReleaseObservationLog) string {
	parts := make([]string, 0, releaseHealthMaxLogsListed)
	for i := range logs {
		if len(parts) >= releaseHealthMaxLogsListed {
			break
		}
		entry := logs[i]
		line := lastNonEmptyLogLine(entry.Content)
		if line == "" {
			continue
		}
		variant := "当前"
		if entry.Previous {
			variant = "previous"
		}
		container := entry.Container
		if container == "" {
			container = "default"
		}
		parts = append(parts, fmt.Sprintf("%s/%s(%s)：%s", entry.Pod, container, variant, truncateReleaseFactTextLen(line, releaseHealthLogLineMaxLen)))
	}
	if len(parts) == 0 {
		return ""
	}
	return "容器日志摘录：" + strings.Join(parts, "；")
}

func lastNonEmptyLogLine(content string) string {
	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if trimmed := strings.TrimSpace(lines[i]); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func releaseImageMetadataStatement(images []ReleaseObservationImage, releaseStartedAt int64, loc *time.Location) string {
	parts := make([]string, 0, releaseHealthMaxImagesList)
	for i := range images {
		if len(parts) >= releaseHealthMaxImagesList {
			break
		}
		img := images[i]
		if !img.Found {
			parts = append(parts, fmt.Sprintf("%s 元数据未获取（%s）", firstNonEmptyString(img.Tag, img.Image), firstNonEmptyString(img.Reason, "not_found")))
			continue
		}
		detail := fmt.Sprintf("%s 已找到，digest=%s", firstNonEmptyString(img.Tag, img.Image), firstNonEmptyString(img.Digest, "未知"))
		if img.SizeBytes > 0 {
			detail += fmt.Sprintf("，大小 %d 字节", img.SizeBytes)
		}
		if img.TagUpdatedAt > 0 {
			detail += "，tag 更新时间 " + EvidenceLocalTime(img.TagUpdatedAt, loc)
			if releaseStartedAt > 0 {
				if diffMin := (releaseStartedAt - img.TagUpdatedAt) / 60; diffMin >= -60 && diffMin <= 24*60 {
					detail += fmt.Sprintf("（距发版约 %d 分钟前）", diffMin)
				}
			}
		}
		if img.TagOverwritten {
			detail += "，tag 疑似被覆盖（更新时间明显晚于创建时间）"
		}
		parts = append(parts, detail)
	}
	if len(parts) == 0 {
		return ""
	}
	return "镜像元数据（SWR）：" + strings.Join(parts, "；")
}

func appendK8sWorkloadHealthFacts(evidenceID string, result *K8sWorkloadEventsResult, loc *time.Location, add func(evidenceID, pointer, statement string)) {
	if result == nil {
		return
	}
	for i := range result.Workloads {
		section := &result.Workloads[i]
		if len(section.Pods) == 0 && len(section.Events) == 0 {
			continue
		}
		pointer := fmt.Sprintf("/workloads/%d", i)
		label := fmt.Sprintf("%s/%s/%s", section.Namespace, section.WorkloadKind, section.WorkloadName)
		if len(section.Pods) > 0 {
			readyCount := 0
			restarts := int32(0)
			anomalies := make([]string, 0, 2)
			for j := range section.Pods {
				pod := &section.Pods[j]
				if pod.Ready {
					readyCount++
				}
				restarts += pod.RestartCount
				if len(anomalies) >= 2 || (pod.Ready && pod.RestartCount == 0 && !k8sPodWaiting(pod)) {
					continue
				}
				anomalies = append(anomalies, k8sPodAnomalyText(pod))
			}
			statement := fmt.Sprintf("工作负载 %s 当前 Pod 健康：ready %d/%d，重启合计 %d", label, readyCount, len(section.Pods), restarts)
			if len(anomalies) > 0 {
				statement += "；" + strings.Join(anomalies, "；")
			}
			add(evidenceID, pointer+"/pods", statement)
		}
		warnings := make([]string, 0, releaseHealthMaxEventsList)
		for j := range section.Events {
			event := section.Events[j]
			if event.Type != "Warning" || len(warnings) >= releaseHealthMaxEventsList {
				continue
			}
			warnings = append(warnings, fmt.Sprintf("%s ×%d（%s/%s）：%s",
				event.Reason, event.Count, event.InvolvedKind, event.InvolvedName, truncateReleaseFactText(event.Message)))
		}
		if len(warnings) > 0 {
			add(evidenceID, pointer+"/events", fmt.Sprintf("工作负载 %s 的 K8s Warning 事件：%s", label, strings.Join(warnings, "；")))
		}
	}
}

func k8sPodWaiting(pod *K8sPodHealth) bool {
	for i := range pod.Containers {
		if pod.Containers[i].WaitingReason != "" {
			return true
		}
	}
	return false
}

func k8sPodAnomalyText(pod *K8sPodHealth) string {
	parts := []string{fmt.Sprintf("Pod %s", pod.Name)}
	if pod.Phase != "" {
		parts = append(parts, "phase "+pod.Phase)
	}
	if !pod.Ready {
		parts = append(parts, "未就绪")
	}
	if pod.RestartCount > 0 {
		parts = append(parts, fmt.Sprintf("重启 %d 次", pod.RestartCount))
	}
	for i := range pod.Containers {
		container := &pod.Containers[i]
		if container.WaitingReason != "" {
			parts = append(parts, fmt.Sprintf("容器 %s 等待 %s", container.Name, container.WaitingReason))
		}
		if container.LastExitCode != nil {
			parts = append(parts, fmt.Sprintf("容器 %s 上次终止 exit=%d %s %s",
				container.Name, *container.LastExitCode, container.LastTerminatedReason, truncateReleaseFactText(container.LastMessage)))
		} else if container.TerminatedExitCode != nil {
			parts = append(parts, fmt.Sprintf("容器 %s 终止 exit=%d %s",
				container.Name, *container.TerminatedExitCode, container.TerminatedReason))
		}
	}
	return strings.Join(parts, "，")
}

func truncateReleaseFactText(value string) string {
	return truncateReleaseFactTextLen(value, releaseHealthMessageMaxLen)
}

func truncateReleaseFactTextLen(value string, max int) string {
	value = strings.TrimSpace(strings.ReplaceAll(value, "\n", " "))
	if max <= 0 || len(value) <= max {
		return value
	}
	return value[:max] + "…"
}
