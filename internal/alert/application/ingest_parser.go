package application

import (
	"strings"
	"time"

	"github.com/734965549/aiops/internal/alert/domain"
)

// ParseAlertmanagerWebhook 将 Alertmanager payload 归一化为平台中间结构列表。
func ParseAlertmanagerWebhook(payload AlertmanagerWebhook, defaults EnvironmentDefaults) []NormalizedAlert {
	out := make([]NormalizedAlert, 0, len(payload.Alerts))
	for _, a := range payload.Alerts {
		labels := mergeIngestMaps(payload.CommonLabels, a.Labels)
		annotations := mergeIngestMaps(payload.CommonAnnotations, a.Annotations)
		name := firstNonEmpty(labels["alertname"], "unknown-alert")
		env := firstNonEmpty(labels["env"], labels["environment"], defaults.Environment)
		biz := firstNonEmpty(labels["business_line"], labels["team"], defaults.BusinessLine)
		appName := firstNonEmpty(labels["service"], labels["app"], labels["application"])
		resourceName := firstNonEmpty(labels["instance"], labels["pod"], labels["node"])
		resourceType := ""
		if labels["pod"] != "" {
			resourceType = "pod"
		} else if labels["node"] != "" {
			resourceType = "node"
		} else if labels["instance"] != "" {
			resourceType = "host"
		}
		firstSeen := parseAlertmanagerTime(a.StartsAt, time.Now())
		var recoveredAt *time.Time
		if strings.EqualFold(a.Status, "resolved") || strings.EqualFold(payload.Status, "resolved") {
			t := parseAlertmanagerTime(a.EndsAt, time.Now())
			recoveredAt = &t
		}
		status := "firing"
		if strings.EqualFold(a.Status, "resolved") {
			status = "resolved"
		}
		fp := strings.TrimSpace(a.Fingerprint)
		out = append(out, NormalizedAlert{
			ExternalID:      fp,
			Fingerprint:     fp,
			Status:          status,
			Name:            name,
			Summary:         annotations["summary"],
			Description:     annotations["description"],
			Severity:        domain.NormalizeSeverity(labels["severity"]),
			RuleName:        name,
			BusinessLine:    biz,
			Environment:     env,
			ApplicationName: appName,
			ResourceType:    resourceType,
			ResourceName:    resourceName,
			Labels:          labels,
			Annotations:     annotations,
			FirstSeenAt:     firstSeen,
			RecoveredAt:     recoveredAt,
		})
	}
	return out
}

// ParseGenericWebhook 解析通用 Webhook payload。
func ParseGenericWebhook(payload GenericWebhookPayload, defaults EnvironmentDefaults) NormalizedAlert {
	status := strings.ToLower(strings.TrimSpace(payload.Status))
	if status == "" {
		status = "firing"
	}
	firstSeen := time.Now()
	if payload.StartsAt > 0 {
		firstSeen = time.Unix(payload.StartsAt, 0)
	}
	var recoveredAt *time.Time
	if payload.EndsAt > 0 {
		t := time.Unix(payload.EndsAt, 0)
		recoveredAt = &t
	}
	if status == "resolved" && recoveredAt == nil {
		now := time.Now()
		recoveredAt = &now
	}
	env := firstNonEmpty(payload.Environment, defaults.Environment)
	biz := firstNonEmpty(payload.BusinessLine, defaults.BusinessLine)
	ext := strings.TrimSpace(payload.ExternalID)
	return NormalizedAlert{
		ExternalID:      ext,
		Fingerprint:     ext,
		Status:          status,
		Name:            strings.TrimSpace(payload.Name),
		Summary:         payload.Summary,
		Description:     payload.Description,
		Severity:        domain.NormalizeSeverity(payload.Severity),
		RuleName:        strings.TrimSpace(payload.Name),
		BusinessLine:    biz,
		Environment:     env,
		ApplicationName: payload.ApplicationName,
		ResourceType:    payload.ResourceType,
		ResourceName:    payload.ResourceName,
		Labels:          cloneIngestStringMap(payload.Labels),
		Annotations:     cloneIngestStringMap(payload.Annotations),
		FirstSeenAt:     firstSeen,
		RecoveredAt:     recoveredAt,
	}
}


// ParseZabbixWebhook 解析 Zabbix webhook 载荷（批次 7b）。
// 时间戳优先 EventDate+EventTime（Zabbix 格式 2006.01.02/15:04:05，按接入端本地时区），
// 缺失回退 time.Now()；RESOLVED/OK 状态映射 resolved 并尽量取恢复时间。
func ParseZabbixWebhook(payload ZabbixWebhookPayload, defaults EnvironmentDefaults) NormalizedAlert {
	name := firstNonEmpty(strings.TrimSpace(payload.EventName), strings.TrimSpace(payload.TriggerName), strings.TrimSpace(payload.Subject), "zabbix-event")
	status := "firing"
	rawStatus := strings.ToUpper(strings.TrimSpace(payload.EventStatus))
	if rawStatus == "RESOLVED" || rawStatus == "OK" {
		status = "resolved"
	}
	firstSeen := parseZabbixTime(payload.EventDate, payload.EventTime, time.Now())
	var recoveredAt *time.Time
	if status == "resolved" {
		t := parseZabbixTime(payload.RecoveryDate, payload.RecoveryTime, time.Now())
		recoveredAt = &t
	}
	host := firstNonEmpty(strings.TrimSpace(payload.Host), strings.TrimSpace(payload.HostName))
	labels := cloneIngestStringMap(payload.Labels)
	if payload.TriggerID != "" {
		labels["trigger_id"] = payload.TriggerID
	}
	if payload.HostIP != "" {
		labels["host_ip"] = payload.HostIP
	}
	if rawStatus != "" {
		labels["zabbix_event_status"] = rawStatus
	}
	annotations := cloneIngestStringMap(payload.Annotations)
	if payload.Message != "" {
		annotations["message"] = payload.Message
	}
	ext := strings.TrimSpace(payload.EventID)
	return NormalizedAlert{
		ExternalID:      ext,
		Fingerprint:     ext,
		Status:          status,
		Name:            name,
		Summary:         firstNonEmpty(strings.TrimSpace(payload.Subject), name),
		Description:     payload.Message,
		Severity:        normalizeZabbixSeverity(payload.EventSeverity),
		RuleName:        firstNonEmpty(strings.TrimSpace(payload.TriggerName), name),
		BusinessLine:    firstNonEmpty(payload.BusinessLine, defaults.BusinessLine),
		Environment:     firstNonEmpty(payload.Environment, defaults.Environment),
		ResourceType:    "host",
		ResourceName:    host,
		Labels:          labels,
		Annotations:     annotations,
		FirstSeenAt:     firstSeen,
		RecoveredAt:     recoveredAt,
	}
}

// normalizeZabbixSeverity 兼容文本与 0-5 数字：0 not_classified/1 information/2 warning/3 average/4 high/5 disaster。
func normalizeZabbixSeverity(raw string) domain.AlertSeverity {
	v := strings.ToLower(strings.TrimSpace(raw))
	switch v {
	case "5", "disaster":
		return domain.NormalizeSeverity("critical")
	case "4", "high":
		return domain.NormalizeSeverity("critical")
	case "3", "average":
		return domain.NormalizeSeverity("warning")
	case "2", "warning":
		return domain.NormalizeSeverity("warning")
	case "1", "information", "info":
		return domain.NormalizeSeverity("info")
	case "0", "not_classified", "not classified":
		return domain.NormalizeSeverity("info")
	}
	return domain.NormalizeSeverity(raw)
}

// parseZabbixTime 组合 Zabbix 日期（2006.01.02）与时间（15:04:05）；任一空回退 fallback。
func parseZabbixTime(date, clock string, fallback time.Time) time.Time {
	d := strings.TrimSpace(date)
	c := strings.TrimSpace(clock)
	if d == "" || c == "" {
		return fallback
	}
	if t, err := time.ParseInLocation("2006.01.02 15:04:05", d+" "+c, time.Local); err == nil {
		return t
	}
	return fallback
}

func mergeIngestMaps(base, override map[string]string) map[string]string {
	out := cloneIngestStringMap(base)
	for k, v := range override {
		out[k] = v
	}
	return out
}

func cloneIngestStringMap(in map[string]string) map[string]string {
	if len(in) == 0 {
		return map[string]string{}
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func parseAlertmanagerTime(raw string, fallback time.Time) time.Time {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "0001-01-01T00:00:00Z" {
		return fallback
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t
	}
	return fallback
}
