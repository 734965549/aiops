package application

import (
	"time"

	"github.com/734965549/aiops/internal/alert/domain"
)

// AlertmanagerWebhook 兼容 Alertmanager 默认 Webhook JSON 结构（§6.1）。
type AlertmanagerWebhook struct {
	Receiver          string              `json:"receiver"`
	Status            string              `json:"status"`
	Alerts            []AlertmanagerAlert `json:"alerts"`
	GroupLabels       map[string]string   `json:"groupLabels"`
	CommonLabels      map[string]string   `json:"commonLabels"`
	CommonAnnotations map[string]string   `json:"commonAnnotations"`
	ExternalURL       string              `json:"externalURL"`
}

// AlertmanagerAlert 单条 alerts[] 元素。
type AlertmanagerAlert struct {
	Status       string            `json:"status"`
	Labels       map[string]string `json:"labels"`
	Annotations  map[string]string `json:"annotations"`
	StartsAt     string            `json:"startsAt"`
	EndsAt       string            `json:"endsAt"`
	GeneratorURL string            `json:"generatorURL"`
	Fingerprint  string            `json:"fingerprint"`
}

// GenericWebhookPayload 通用 Webhook 请求体（§6.2）。
type GenericWebhookPayload struct {
	ExternalID      string            `json:"external_id"`
	Status          string            `json:"status"`
	Name            string            `json:"name"`
	Severity        string            `json:"severity"`
	Summary         string            `json:"summary"`
	Description     string            `json:"description"`
	BusinessLine    string            `json:"business_line"`
	Environment     string            `json:"environment"`
	ApplicationName string            `json:"application_name"`
	ResourceType    string            `json:"resource_type"`
	ResourceName    string            `json:"resource_name"`
	Labels          map[string]string `json:"labels"`
	Annotations     map[string]string `json:"annotations"`
	StartsAt        int64             `json:"starts_at"`
	EndsAt          int64             `json:"ends_at"`
}


// ZabbixWebhookPayload Zabbix webhook media type 推送载荷（批次 7b，§6.3）。
// Zabbix 消息模板用户可定制，本结构覆盖官方/社区模板的通行字段并兼容别名：
// event_name|trigger_name、host|host_name、event_status 支持 PROBLEM/RESOLVED/OK 三种约定，
// event_severity 支持文本与 0-5 数字字符串（0 not_classified…5 disaster）。
type ZabbixWebhookPayload struct {
	EventID        string            `json:"event_id"`
	EventName      string            `json:"event_name"`
	TriggerName    string            `json:"trigger_name"`
	TriggerID      string            `json:"trigger_id"`
	EventSeverity  string            `json:"event_severity"`
	EventStatus    string            `json:"event_status"`
	Host           string            `json:"host"`
	HostName       string            `json:"host_name"`
	HostIP         string            `json:"host_ip"`
	EventDate      string            `json:"event_date"` // 2026.12.09 格式
	EventTime      string            `json:"event_time"` // 10:30:00 格式
	EventAge       string            `json:"event_age"`
	RecoveryDate   string            `json:"recovery_date"`
	RecoveryTime   string            `json:"recovery_time"`
	Message        string            `json:"message"`  // 告警正文（模板自由文本）
	Subject        string            `json:"subject"`  // 告警主题
	BusinessLine   string            `json:"business_line"`
	Environment    string            `json:"environment"`
	Labels         map[string]string `json:"labels"`
	Annotations    map[string]string `json:"annotations"`
}

// EnvironmentDefaults 接入源默认环境/业务线。
type EnvironmentDefaults struct {
	Environment  string
	BusinessLine string
}

// NormalizedAlert 接入归一化后的中间结构，再由 IngestService 写入 domain.Alert。
type NormalizedAlert struct {
	// DedupKey 非空时优先使用（拉取式接入按 source/account/region/project/record_id 组装），
	// 为空时由 IngestService 按契约 §7.1 计算。
	DedupKey        string
	ExternalID      string
	Fingerprint     string
	Status          string // firing / resolved
	Name            string
	Summary         string
	Description     string
	Severity        domain.AlertSeverity
	RuleName        string
	BusinessLine    string
	Environment     string
	ApplicationName string
	ResourceType    string
	ResourceName    string
	Labels          map[string]string
	Annotations     map[string]string
	FirstSeenAt     time.Time
	RecoveredAt     *time.Time
	// CloudTriggerAt 是 CES last_alarm_time，用于区分重复观测与新的云端触发。
	CloudTriggerAt *time.Time
	// SourceStatus 是 CES 原始状态（alarm/ok/ok_manual），写入时间线以区分恢复方式。
	SourceStatus string
}
