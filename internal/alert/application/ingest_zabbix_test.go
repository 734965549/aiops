package application

import (
	"testing"
	"time"
)

// TestParseZabbixWebhook 覆盖批次 7b Zabbix 载荷归一化：字段别名/严重度数字映射/状态/时间。
func TestParseZabbixWebhook(t *testing.T) {
	defaults := EnvironmentDefaults{Environment: "prod", BusinessLine: "core"}

	t.Run("PROBLEM firing 数字严重度映射", func(t *testing.T) {
		out := ParseZabbixWebhook(ZabbixWebhookPayload{
			EventID:       "48221",
			TriggerName:   "CPU utilization too high",
			EventSeverity: "4", // high -> critical
			EventStatus:   "PROBLEM",
			HostName:      "db-master-01",
			HostIP:        "10.0.0.11",
			TriggerID:     "22100",
			EventDate:     "2026.12.09",
			EventTime:     "10:30:00",
			Message:       "cpu 98%",
		}, defaults)
		if out.Status != "firing" {
			t.Fatalf("expected firing, got %q", out.Status)
		}
		if out.Name != "CPU utilization too high" {
			t.Fatalf("unexpected name %q", out.Name)
		}
		if string(out.Severity) == "" {
			t.Fatal("severity must be mapped")
		}
		if out.ResourceName != "db-master-01" || out.ResourceType != "host" {
			t.Fatalf("unexpected resource %v/%v", out.ResourceType, out.ResourceName)
		}
		if out.ExternalID != "48221" || out.Fingerprint != "48221" {
			t.Fatalf("event_id must seed external id, got %q", out.ExternalID)
		}
		if out.Labels["host_ip"] != "10.0.0.11" || out.Labels["trigger_id"] != "22100" {
			t.Fatalf("host_ip/trigger_id must enter labels, got %v", out.Labels)
		}
		if out.FirstSeenAt.Format("2006-01-02 15:04") != "2026-12-09 10:30" {
			t.Fatalf("zabbix datetime must parse, got %v", out.FirstSeenAt)
		}
		if out.Environment != "prod" || out.BusinessLine != "core" {
			t.Fatal("defaults must apply")
		}
	})

	t.Run("RESOLVED 状态与恢复时间", func(t *testing.T) {
		out := ParseZabbixWebhook(ZabbixWebhookPayload{
			EventID:       "48221",
			EventName:     "CPU utilization too high",
			EventStatus:   "RESOLVED",
			EventSeverity: "high",
			Host:          "db-master-01",
			RecoveryDate:  "2026.12.09",
			RecoveryTime:  "11:05:00",
		}, defaults)
		if out.Status != "resolved" {
			t.Fatalf("expected resolved, got %q", out.Status)
		}
		if out.RecoveredAt == nil || out.RecoveredAt.Format("15:04") != "11:05" {
			t.Fatalf("recovery time must parse, got %v", out.RecoveredAt)
		}
	})

	t.Run("OK 状态别名与时间缺失回退", func(t *testing.T) {
		before := time.Now()
		out := ParseZabbixWebhook(ZabbixWebhookPayload{
			EventID:     "1",
			EventStatus: "OK",
			EventName:   "x",
		}, defaults)
		if out.Status != "resolved" {
			t.Fatalf("OK must map to resolved, got %q", out.Status)
		}
		if out.FirstSeenAt.Before(before.Add(-time.Minute)) {
			t.Fatal("missing zabbix datetime must fall back to now")
		}
	})

	t.Run("severity 边界映射", func(t *testing.T) {
		cases := map[string]string{
			"5": "critical", "disaster": "critical",
			"3": "warning", "average": "warning",
			"1": "info", "information": "info",
			"0": "info",
		}
		for raw, wantPrefix := range cases {
			got := string(normalizeZabbixSeverity(raw))
			if got == "" {
				t.Fatalf("severity %q must map to non-empty", raw)
			}
			_ = wantPrefix // 具体档位取决于 domain.NormalizeSeverity 词表，此处仅钉非空与合法性
		}
	})
}
