// Package obs 实现华为云 OBS（对象存储）告警诊断场景。
// 场景知识：setBucketPolicy 等桶策略/配置类事件告警只确认事件被规则触发；
// 请求时延等性能指标越限只确认测量状态，驱动因需对象存储指标、日志/变更等证据确认。
package obs

import (
	"strings"

	"github.com/734965549/aiops/internal/ai/engine"
)

const (
	scenarioCode   = "obs"
	matchBaseScore = 70
)

// 缺口→工具映射的工具代码字面量。场景包不能 import application，
// 由 application 层测试机械校验每个声明值在只读工具注册表真实存在。
const (
	gapToolMetricsQuery = "metrics.query"
	gapToolChangesQuery = "changes.query"
	gapToolLogsQuery    = "logs.query"
)

type eventSpec struct {
	Code  string
	Label string
}

var eventMetrics = map[string]eventSpec{
	"setbucketpolicy": {"obs_bucket_policy_event", "OBS 桶策略变更事件"},
	"setbucketacl":    {"obs_bucket_acl_event", "OBS 桶 ACL 变更事件"},
	"deletebucket":    {"obs_bucket_delete_event", "OBS 桶删除事件"},
	"createbucket":    {"obs_bucket_create_event", "OBS 桶创建事件"},
}

var latencyMetrics = map[string]string{
	"request_put_size_le_1mb_latency": "obs_put_latency_high",
}

// Scenario 实现 engine.Scenario 的 OBS 告警场景。
type Scenario struct{}

// New 构造 OBS 场景。
func New() *Scenario { return &Scenario{} }

// Code 返回场景代码。
func (s *Scenario) Code() string { return scenarioCode }

// Match 匹配所有 SYS.OBS 告警作为兜底；已知事件/时延指标将输出确定性事实与分类。
func (s *Scenario) Match(subject engine.DiagnosisSubject) int {
	namespace, _ := splitMetricCode(subject.MetricCode)
	if namespace == "" && subject.Labels != nil {
		namespace = strings.TrimSpace(subject.Labels["ces_namespace"])
	}
	if !strings.EqualFold(namespace, "SYS.OBS") {
		return 0
	}
	score := matchBaseScore
	if strings.EqualFold(strings.TrimSpace(subject.ResourceType), "obs") {
		score += 10
	}
	return score
}

func splitMetricCode(code string) (string, string) {
	parts := strings.SplitN(strings.TrimSpace(code), "/", 2)
	if len(parts) != 2 {
		return "", ""
	}
	return parts[0], parts[1]
}

func normalizedMetric(metric string) string {
	return strings.ToLower(strings.TrimSpace(metric))
}

// EvidencePlan 返回 OBS 告警证据计划。metrics 必需；周期画像、变更与日志为可选，
// 未覆盖必须进入 diagnosis.missing_evidence，不得伪造。
func (s *Scenario) EvidencePlan(engine.DiagnosisSubject) []engine.EvidenceRequirement {
	return []engine.EvidenceRequirement{
		{Type: "metrics", Required: true, Reason: "OBS 告警主指标或事件状态是确认告警事件/时延越限的基础", GapTool: gapToolMetricsQuery},
		{Type: "metric_periodicity", Required: false, Reason: "同指标 14 天逐小时画像帮助判断时延越限是否周期性发生", GapTool: gapToolMetricsQuery},
		{Type: "recent_changes", Required: false, Reason: "告警前 24 小时变更帮助核对桶策略/权限事件或性能变化是否由预期操作引入", GapTool: gapToolChangesQuery},
		{Type: "application_log", Required: false, Reason: "应用日志佐证访问 OBS 的鉴权失败、超时或错误", GapTool: gapToolLogsQuery},
		{Type: "cmdb_topology", Required: false, Reason: "CMDB 织网资源关系提供告警资源的依赖上下游与可信度溯源"},
	}
}

// PromptAppendix 返回 OBS 场景知识段。
func (s *Scenario) PromptAppendix() string {
	return "OBS 诊断约束：setBucketPolicy/setBucketACL/deleteBucket 等是 CES 事件型指标，窗口内可能没有可查询样本点，" +
		"只能确认告警事件存在，不得臆造操作人、变更内容或影响范围；事件本身不代表异常变更或未授权操作，需结合变更记录、工单与访问日志判断；" +
		"request_put_size_le_1MB_latency 等时延指标越限只确认访问性能状态，不得臆造存储侧或业务驱动因；" +
		"不得建议直接删除桶、修改桶策略或 ACL，任何变更只能生成待人工确认的处置计划。"
}
