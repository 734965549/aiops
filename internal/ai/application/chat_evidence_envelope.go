package application

import "strings"

// EvidenceEnvelope 是编排层统一证据信封（adr-ai-diagnosis-engine-v2 决策 2）。
// 场景专用字段（Evidence/ResourceEvidence/Postgres）的承载能力逐步迁移到信封集合；
// 类型化 payload 原样保留在 Payload 中（PG 结果类型不改内部实现），
// 校验、回放、证据抽屉只认信封元数据。
type EvidenceEnvelope struct {
	EvidenceID string `json:"evidence_id"`
	// Type 是证据类型（metrics/postgres_activity/alarm_snapshot/...），
	// 与工具注册表 EvidenceType 及前端渲染组件注册键对齐。
	Type string `json:"type"`
	// Subject 是证据主体：资源业务 ID、告警 ID 或实例标识。
	Subject string `json:"subject,omitempty"`
	// Window 是证据覆盖的时间窗口（Unix 秒）；0 表示无窗口语义。
	WindowStart int64 `json:"window_start,omitempty"`
	WindowEnd   int64 `json:"window_end,omitempty"`
	// CollectedAt 是证据采集完成时间（Unix 秒），供会话级复用做新鲜度/TTL 判定。
	CollectedAt int64 `json:"collected_at,omitempty"`
	// Status 沿用 evidence 状态枚举：ok/error/skipped/permission_denied/unsupported。
	Status string `json:"status"`
	// CoverageLevel 是覆盖度分级（full/partial/missing），由覆盖度评估填充。
	CoverageLevel string `json:"coverage_level,omitempty"`
	// Purpose 区分同类型证据的角色：alert_metric（告警主指标）/resource_saturation
	// （伴随饱和度）等；同类型多份证据只有靠用途才能被读取方正确选择。
	Purpose string `json:"purpose,omitempty"`
	// TrustLevel 承接 CMDB 可信度分级（adr-cmdb-trust-provenance）；
	// 基础设施直采证据为空，模型输入中携带时按级别措辞。
	TrustLevel string `json:"trust_level,omitempty"`
	// Payload 是类型化证据载荷（*MetricEvidenceResult/*PostgresEvidenceResult 等）；
	// 不进 JSON——信封本身可序列化，payload 由 payload_ref/存储层承接。
	Payload any `json:"-"`
}

// evidenceItems 返回上下文的信封集合（nil 安全）。
func evidenceItems(data *chatContextData) []EvidenceEnvelope {
	if data == nil {
		return nil
	}
	return data.EvidenceItems
}

// appendEvidenceEnvelope 向上下文追加证据信封；重复 evidence_id 时合并升级——
// 观测汇聚点先登记元数据信封，生产点随后携带 payload 与 subject/window 到达，
// 合并保证信封最终持有最完整的信息且同一证据只有一条记录。
func appendEvidenceEnvelope(data *chatContextData, env EvidenceEnvelope) {
	if data == nil || env.Type == "" {
		return
	}
	if env.EvidenceID != "" {
		for i, existing := range data.EvidenceItems {
			if existing.EvidenceID == env.EvidenceID {
				data.EvidenceItems[i] = mergeEvidenceEnvelope(existing, env)
				return
			}
		}
	}
	data.EvidenceItems = append(data.EvidenceItems, env)
}

// mergeEvidenceEnvelope 合并同一证据的两条信封记录：非空字段以后到者补充先到者，
// payload 一旦设置不覆盖（生产点的类型化 payload 优先保留）。
func mergeEvidenceEnvelope(existing, incoming EvidenceEnvelope) EvidenceEnvelope {
	out := existing
	if out.Type == "" {
		out.Type = incoming.Type
	}
	if out.Subject == "" {
		out.Subject = incoming.Subject
	}
	if out.WindowStart == 0 {
		out.WindowStart = incoming.WindowStart
	}
	if out.WindowEnd == 0 {
		out.WindowEnd = incoming.WindowEnd
	}
	if out.CollectedAt == 0 {
		out.CollectedAt = incoming.CollectedAt
	}
	if out.Status == "" {
		out.Status = incoming.Status
	}
	if out.CoverageLevel == "" {
		out.CoverageLevel = incoming.CoverageLevel
	}
	if out.Purpose == "" {
		out.Purpose = incoming.Purpose
	}
	if out.TrustLevel == "" {
		out.TrustLevel = incoming.TrustLevel
	}
	if out.Payload == nil {
		out.Payload = incoming.Payload
	}
	return out
}

// envelopesFromMetricEvidence 从指标证据结果构建信封集合。聚合视图会把多条
// 独立快照合并进同一个 MetricEvidenceResult；信封必须按原始快照 evidence_id
// 分组，而不是机械地每序列一条。这样有两个关键语义：
//   - 常规逐指标快照仍是一序列一信封，不会把其他伴随序列误锚到该证据；
//   - 一次 CES 查询返回多序列（如 disk_usedPercent 按 mount_point 拆分）时，
//     这些序列共享同一个已持久化快照，必须留在同一信封 payload 中，/metrics/{i}
//     才能指向真实快照里的序列位置。
func envelopesFromMetricEvidence(ev *MetricEvidenceResult, purpose ...string) []EvidenceEnvelope {
	if ev == nil {
		return nil
	}
	envPurpose := ""
	if len(purpose) > 0 {
		envPurpose = purpose[0]
	}
	out := []EvidenceEnvelope{}
	appendEnv := func(id, purpose string, payload *MetricEvidenceResult) {
		if id == "" {
			return
		}
		out = append(out, EvidenceEnvelope{
			EvidenceID: id, Type: "metrics", Purpose: purpose,
			Subject:     payload.ResourceID, // 只用 CMDB 业务 ID；云资源 ID 不产生 asset_resource 关联
			WindowStart: payload.WindowStart, WindowEnd: payload.WindowEnd, CollectedAt: payload.CollectedAt,
			Status: payload.Status, Payload: payload,
		})
	}
	appendEnv(ev.EvidenceID, envPurpose, ev)
	emitted := map[string]struct{}{}
	if ev.EvidenceID != "" {
		emitted[ev.EvidenceID] = struct{}{}
	}
	for i := range ev.Metrics {
		id := strings.TrimSpace(ev.Metrics[i].EvidenceID)
		if id == "" {
			continue
		}
		if _, ok := emitted[id]; ok {
			continue
		}
		emitted[id] = struct{}{}
		scoped := *ev
		scoped.Metrics = make([]MetricEvidence, 0, 1)
		metricPurpose := envPurpose
		for j := range ev.Metrics {
			if ev.Metrics[j].EvidenceID != id {
				continue
			}
			if isProcessMetricName(ev.Metrics[j].Metric) {
				metricPurpose = EvidencePurposeProcessMetrics
			}
			scoped.Metrics = append(scoped.Metrics, ev.Metrics[j])
		}
		appendEnv(id, metricPurpose, &scoped)
	}
	return out
}

func isProcessMetricName(metric string) bool {
	metric = strings.ToLower(strings.TrimSpace(metric))
	return strings.HasPrefix(metric, "proc_") &&
		(strings.HasSuffix(metric, "_cpu") || strings.HasSuffix(metric, "_mem"))
}

// envelopesFromPostgresEvidence 从 PG 会话证据结果构建信封集合：activity 主证据
// 与 lock/Top SQL/等待事件/db_log/application_log 子证据各自独立成信封（adr 决策 2 独立快照语义），
// 校验/回放/抽屉不再需要理解 PG payload 的内部结构。
func envelopesFromPostgresEvidence(ev *PostgresEvidenceResult) []EvidenceEnvelope {
	if ev == nil {
		return nil
	}
	out := []EvidenceEnvelope{}
	subject := ev.ResourceID // 与迁移前 anchors 口径一致：只用业务资源 ID
	if ev.EvidenceID != "" {
		out = append(out, EvidenceEnvelope{
			EvidenceID: ev.EvidenceID, Type: "postgres_activity", Subject: subject,
			WindowStart: ev.WindowStart, WindowEnd: ev.WindowEnd, CollectedAt: ev.CollectedAt,
			Status: ev.Status, Payload: ev,
		})
	}
	if lock := ev.LockEvidence; lock != nil && lock.EvidenceID != "" {
		out = append(out, EvidenceEnvelope{
			EvidenceID: lock.EvidenceID, Type: "postgres_lock",
			Subject:     firstNonEmptyString(lock.ResourceID, subject),
			WindowStart: lock.WindowStart, WindowEnd: lock.WindowEnd, CollectedAt: lock.CollectedAt,
			Status: lock.Status, Payload: lock,
		})
	}
	if topSQL := ev.TopSQLEvidence; topSQL != nil && topSQL.EvidenceID != "" {
		out = append(out, EvidenceEnvelope{
			EvidenceID: topSQL.EvidenceID, Type: "postgres_top_sql",
			Subject:     firstNonEmptyString(topSQL.ResourceID, subject),
			WindowStart: topSQL.WindowStart, WindowEnd: topSQL.WindowEnd, CollectedAt: topSQL.CollectedAt,
			Status: topSQL.Status, Payload: topSQL,
		})
	}
	if waitEvents := ev.WaitEventEvidence; waitEvents != nil && waitEvents.EvidenceID != "" {
		out = append(out, EvidenceEnvelope{
			EvidenceID: waitEvents.EvidenceID, Type: "postgres_wait_events",
			Subject:     firstNonEmptyString(waitEvents.ResourceID, subject),
			WindowStart: waitEvents.WindowStart, WindowEnd: waitEvents.WindowEnd, CollectedAt: waitEvents.CollectedAt,
			Status: waitEvents.Status, Payload: waitEvents,
		})
	}
	if dbLog := ev.DBLogEvidence; dbLog != nil && dbLog.EvidenceID != "" {
		out = append(out, EvidenceEnvelope{
			EvidenceID: dbLog.EvidenceID, Type: "postgres_db_log",
			Subject:     firstNonEmptyString(dbLog.ResourceID, subject),
			WindowStart: dbLog.WindowStart, WindowEnd: dbLog.WindowEnd, CollectedAt: dbLog.CollectedAt,
			Status: dbLog.Status, Payload: dbLog,
		})
	}
	if workload := ev.WorkloadResolutionEvidence; workload != nil && workload.EvidenceID != "" {
		out = append(out, EvidenceEnvelope{
			EvidenceID: workload.EvidenceID, Type: "workload_resolution",
			Subject:     firstNonEmptyString(workload.ResourceID, subject),
			WindowStart: workload.WindowStart, WindowEnd: workload.WindowEnd, CollectedAt: workload.CollectedAt,
			Status: workload.Status, Payload: workload,
		})
	}
	if appLog := ev.ApplicationLogEvidence; appLog != nil && appLog.EvidenceID != "" {
		out = append(out, EvidenceEnvelope{
			EvidenceID: appLog.EvidenceID, Type: "application_log",
			Subject:     firstNonEmptyString(appLog.ResourceID, subject),
			WindowStart: appLog.WindowStart, WindowEnd: appLog.WindowEnd, CollectedAt: appLog.CollectedAt,
			Status: appLog.Status, Payload: appLog,
		})
	}
	if trace := ev.TraceEvidence; trace != nil && trace.EvidenceID != "" {
		out = append(out, EvidenceEnvelope{
			EvidenceID: trace.EvidenceID, Type: "trace",
			Subject:     firstNonEmptyString(trace.ResourceID, subject),
			WindowStart: trace.WindowStart, WindowEnd: trace.WindowEnd, CollectedAt: trace.CollectedAt,
			Status: trace.Status, Payload: trace,
		})
	}
	if k8sEvents := ev.K8sWorkloadEventsEvidence; k8sEvents != nil && k8sEvents.EvidenceID != "" {
		out = append(out, EvidenceEnvelope{
			EvidenceID: k8sEvents.EvidenceID, Type: "k8s_workload_events",
			Subject:     firstNonEmptyString(k8sEvents.ResourceID, subject),
			WindowStart: k8sEvents.WindowStart, WindowEnd: k8sEvents.WindowEnd, CollectedAt: k8sEvents.CollectedAt,
			Status: k8sEvents.Status, Payload: k8sEvents,
		})
	}
	return out
}

// firstNonEmptyString 返回第一个非空字符串。
func firstNonEmptyString(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

// 证据用途常量：同类型多份证据的区分维度。
const (
	EvidencePurposeAlertMetric        = "alert_metric"
	EvidencePurposeResourceSaturation = "resource_saturation"
)

// payloadByTypePurpose 在信封集合中按类型与用途找类型化 payload；
// 多条匹配时取第一条（生产点每类用途只会产生一份主证据）。
func payloadByTypePurpose(data *chatContextData, envType, purpose string) any {
	if data == nil {
		return nil
	}
	for _, env := range data.EvidenceItems {
		if env.Type != envType || env.Payload == nil {
			continue
		}
		if purpose != "" && env.Purpose != purpose {
			continue
		}
		return env.Payload
	}
	return nil
}

// 迁移期兼容约定：信封是证据的权威载体（校验/审计/关联只认信封），
// 但诊断/事实/模板等 payload 读取方在字段删除前的过渡期允许回退遗留字段——
// 生产路径信封总是存在，回退只为未同步信封的测试夹具服务；
// 场景专用字段删除时本回退一并移除。

// alertMetricEvidence 返回告警主指标证据（迁移期替代 data.Evidence 读取）。
func alertMetricEvidence(data *chatContextData) *MetricEvidenceResult {
	if payload, ok := payloadByTypePurpose(data, "metrics", EvidencePurposeAlertMetric).(*MetricEvidenceResult); ok {
		return payload
	}
	if data != nil {
		return data.Evidence
	}
	return nil
}

// resourceSaturationEvidence 返回伴随饱和度聚合视图。生产路径的
// data.ResourceEvidence 才是完整聚合视图；信封 payload 已按原始快照裁剪，
// 若优先取第一张信封会把其他伴随/进程序列从降级回答与窗口推导中静默丢掉。
// 会话复用或未填充聚合字段时，信封仍作为兼容回退。
func resourceSaturationEvidence(data *chatContextData) *MetricEvidenceResult {
	if data != nil && data.ResourceEvidence != nil {
		return data.ResourceEvidence
	}
	if payload, ok := payloadByTypePurpose(data, "metrics", EvidencePurposeResourceSaturation).(*MetricEvidenceResult); ok {
		return payload
	}
	return nil
}

// postgresEvidencePayload 返回 PG 会话证据（替代 data.Postgres）。
// 生产路径每轮只有一份 activity；会话复用可能同时读回多次补采，chat_session_evidence
// 会先把最新现场写入 data.Postgres，因此这里优先使用该显式选择，envelope 查找仅作兼容回退。
func postgresEvidencePayload(data *chatContextData) *PostgresEvidenceResult {
	if data != nil && data.Postgres != nil {
		return data.Postgres
	}
	if payload, ok := payloadByTypePurpose(data, "postgres_activity", "").(*PostgresEvidenceResult); ok {
		return payload
	}
	return nil
}
