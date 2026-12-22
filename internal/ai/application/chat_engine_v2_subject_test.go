package application

import (
	"testing"

	"github.com/734965549/aiops/internal/ai/engine"
	"github.com/734965549/aiops/internal/ai/scenario/hostsat"
)

// 防空洞回归：engineSubjectFromContext 必须携带场景 Match 依赖的
// MetricCode/Labels——否则场景在生产永远不得分（回放不覆盖此链，
// 曾因缺口导致 PG/主机场景在生产空转）。
func TestEngineSubjectFromContextCarriesMetricCode(t *testing.T) {
	data := &chatContextData{Alert: &AlertContext{
		Name: "cpu-high", ResourceType: "ecs", ResourceName: "ecs-app-01",
		Labels: map[string]string{"ces_namespace": "SYS.ECS", "metric_name": "cpu_util"},
	}}
	subject := engineSubjectFromContext(nil, data)
	if subject.MetricCode != "SYS.ECS/cpu_util" {
		t.Fatalf("metric code must derive from labels: %q", subject.MetricCode)
	}
	if subject.Labels == nil || subject.Labels["ces_namespace"] != "SYS.ECS" {
		t.Fatalf("labels must pass through: %+v", subject.Labels)
	}
	// 端到端判定：主机场景必须真实选中（注册表装配层已接入）。
	if got := hostsat.New().Match(subject); got == 0 {
		t.Fatal("hostsat must match ecs cpu alert in production subject")
	}
}

func TestEngineSubjectFromContextAnnotationFallback(t *testing.T) {
	data := &chatContextData{Alert: &AlertContext{
		Name:        "cpu-high",
		Annotations: map[string]any{"ces_namespace": "SYS.ECS", "metric_name": "cpu_util"},
		Labels:      map[string]string{},
	}}
	subject := engineSubjectFromContext(nil, data)
	if subject.MetricCode != "SYS.ECS/cpu_util" {
		t.Fatalf("annotation fallback must derive metric code: %q", subject.MetricCode)
	}

	// CES 告警同步实际写入 annotations.ces_metric_name；该键缺失会让场景在生产空转。
	data.Alert.Annotations = map[string]any{"ces_namespace": "SYS.ECS", "ces_metric_name": "cpu_util"}
	subject = engineSubjectFromContext(nil, data)
	if subject.MetricCode != "SYS.ECS/cpu_util" {
		t.Fatalf("ces_metric_name annotation fallback must derive metric code: %q", subject.MetricCode)
	}
}

func TestEngineSubjectEmptyWithoutMetricSignals(t *testing.T) {
	data := &chatContextData{Alert: &AlertContext{Name: "x", Labels: map[string]string{}}}
	subject := engineSubjectFromContext(nil, data)
	if subject.MetricCode != "" {
		t.Fatalf("no signals must yield empty metric code: %q", subject.MetricCode)
	}
	// 无指标信号时任何专门场景都不得匹配，只剩 generic 兜底。
	if hostsat.New().Match(subject) != 0 {
		t.Fatal("hostsat must not match signal-less subject")
	}
	_ = engine.DiagnosisSubject{} // 类型引用保持 import
}
