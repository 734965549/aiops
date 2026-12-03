package application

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
	// Status 沿用 evidence 状态枚举：ok/error/skipped/permission_denied/unsupported。
	Status string `json:"status"`
	// CoverageLevel 是覆盖度分级（full/partial/missing），由覆盖度评估填充。
	CoverageLevel string `json:"coverage_level,omitempty"`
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
	if out.Status == "" {
		out.Status = incoming.Status
	}
	if out.CoverageLevel == "" {
		out.CoverageLevel = incoming.CoverageLevel
	}
	if out.TrustLevel == "" {
		out.TrustLevel = incoming.TrustLevel
	}
	if out.Payload == nil {
		out.Payload = incoming.Payload
	}
	return out
}

// envelopeFromMetricEvidence 从指标证据结果构建信封（subject 取资源业务 ID）。
func envelopeFromMetricEvidence(ev *MetricEvidenceResult) EvidenceEnvelope {
	if ev == nil {
		return EvidenceEnvelope{}
	}
	return EvidenceEnvelope{
		EvidenceID: ev.EvidenceID, Type: "metrics",
		Subject: firstNonEmptyString(ev.ResourceID, ev.CloudResourceID),
		WindowStart: ev.WindowStart, WindowEnd: ev.WindowEnd,
		Status: ev.Status, Payload: ev,
	}
}

// envelopeFromPostgresEvidence 从 PG 会话证据结果构建信封。
func envelopeFromPostgresEvidence(ev *PostgresEvidenceResult) EvidenceEnvelope {
	if ev == nil {
		return EvidenceEnvelope{}
	}
	return EvidenceEnvelope{
		EvidenceID: ev.EvidenceID, Type: "postgres_activity",
		Subject: firstNonEmptyString(ev.ResourceID, ev.InstanceID),
		WindowStart: ev.WindowStart, WindowEnd: ev.WindowEnd,
		Status: ev.Status, Payload: ev,
	}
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
