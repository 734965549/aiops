// Package pglongtx 实现 PostgreSQL 长事务诊断场景包（adr 决策 1 首个场景）。
// 阶段 4 迁移进行中：本包先承载匹配规则与证据计划（纯声明式部分），
// 事实推导/根因分类/建议模板从旧引擎 postgres_* 实现逐步迁入；
// 迁完前引擎内既有 PG 分支继续生效，两条路径经回放对比确认等价后删除旧分支。
package pglongtx

import (
	"strings"

	"github.com/734965549/aiops/internal/ai/engine"
)

const (
	scenarioCode = "pglongtx"
	// longTransactionMetric 是 CES RDS 长事务指标代码（与旧引擎判定口径一致，
	// 迁移自 postgres_derive.go postgresLongTransactionMetric）。
	longTransactionMetric = "oldest_transaction_duration"
	matchScore            = 80 // 远高于 generic 的 10，确保命中即胜出
)

// Scenario 实现 engine.Scenario 的 PG 长事务场景。
type Scenario struct{}

// New 构造 pglongtx 场景。
func New() *Scenario { return &Scenario{} }

// Code 返回场景代码。
func (s *Scenario) Code() string { return scenarioCode }

// Match 按指标代码与资源类型打分（迁移自 isPostgresLongTransaction 判定口径）：
// SYS.RDS/long_transaction 指标或 rds 资源类型加分；完全不相关返回 0。
func (s *Scenario) Match(subject engine.DiagnosisSubject) int {
	score := 0
	metric := strings.ToLower(subject.MetricCode)
	if strings.Contains(metric, "sys.rds") && strings.Contains(metric, longTransactionMetric) {
		score += matchScore
	}
	// 标签口径与旧引擎一致：ces_namespace/ces_metric_name 标签判定。
	if subject.Labels != nil {
		ns := strings.ToLower(strings.TrimSpace(subject.Labels["ces_namespace"]))
		m := strings.ToLower(strings.TrimSpace(subject.Labels["metric_name"]))
		if m == "" {
			m = strings.ToLower(strings.TrimSpace(subject.Labels["ces_metric_name"]))
		}
		if ns == "sys.rds" && m == longTransactionMetric {
			score += matchScore
		}
	}
	if strings.EqualFold(subject.ResourceType, "rds") && score > 0 {
		score += 10
	}
	return score
}

// EvidencePlan 返回 PG 长事务证据计划（迁移自旧引擎覆盖度模型的需求分级）。
func (s *Scenario) EvidencePlan(engine.DiagnosisSubject) []engine.EvidenceRequirement {
	return []engine.EvidenceRequirement{
		{Type: "postgres_activity", Required: true, Reason: "会话活动快照是长事务诊断的核心证据"},
		{Type: "postgres_lock", Required: false, Reason: "锁阻塞证据支撑阻塞链分析"},
		{Type: "postgres_db_log", Required: false, Reason: "数据库日志佐证错误与慢查询"},
		{Type: "application_log", Required: false, Reason: "应用日志提供应用侧佐证"},
		{Type: "metrics", Required: false, Reason: "实例级指标反映资源压力"},
	}
}

// DeriveFacts 阶段 4 迁移占位：事实推导在后续切片从 postgres_diagnosis.go 迁入。
func (s *Scenario) DeriveFacts(evidence []engine.Evidence) []engine.Fact { return nil }

// Classify 阶段 4 迁移占位：确定性分类（idle_in_transaction 等）随事实推导迁入。
func (s *Scenario) Classify(facts []engine.Fact) *engine.RootCause { return nil }

// Recommendations 阶段 4 迁移占位：建议模板随分类迁入。
func (s *Scenario) Recommendations(facts []engine.Fact, rootCause *engine.RootCause) []engine.RecommendationItem {
	return nil
}

// PromptAppendix 返回 PG 长事务场景知识段（迁移自旧引擎系统提示词的 PG 规则）。
func (s *Scenario) PromptAppendix() string {
	return "PostgreSQL 长事务诊断约束：idle in transaction 会话是重点关注对象；" +
		"锁阻塞证据只证明 blocked/blocking 会话关系，阻塞链根因需人工复核，不得建议直接终止会话；" +
		"application_name 是连接自报名称，作为应用身份时必须标注为自报并说明可信度。"
}
