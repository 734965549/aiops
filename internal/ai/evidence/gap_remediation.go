package evidence

// 缺口码 → 整改动作确定性映射（证据完备性 P2-1，design §9 闭环 C）。
// 映射是平台事实层：闭集内每个码一条，不经模型生成。
// 变更类动作只生成说明，不直接执行——RDS 参数调整等必须走 Execution 人工确认。

// GapRemediation 是一个缺口码的整改建议。
type GapRemediation struct {
	GapCode string `json:"gap_code"`
	// Action 是面向运维的整改动作说明（确定性文案）。
	Action string `json:"action"`
	// Category 是动作类别：config（平台/接入配置）、datasource（数据源侧配置）、
	// topology（网络/编排层）、platform（平台自身，需平台侧修复或重试）。
	Category string `json:"category"`
	// Priority：p1 阻断诊断主链路、必须优先；p2 显著降低诊断质量；p3 边缘增强。
	Priority string `json:"priority"`
	// Owner 是责任方提示：dba / cloud_ops / platform_ops / app_team。
	Owner string `json:"owner"`
	// RequiresExecution 为 true 表示该整改是变更类动作，必须走 Execution 模块人工确认，
	// 本清单只生成说明、不直接执行。
	RequiresExecution bool `json:"requires_execution"`
}

var gapRemediations = map[string]GapRemediation{
	GapLTSNotConfigured: {
		GapCode: GapLTSNotConfigured, Category: "config", Priority: "p1", Owner: "cloud_ops", RequiresExecution: false,
		Action: "在集成账号 extra_config 配置 LTS 日志组/日志流（lts_log_group_id/lts_log_stream_id），或保持默认 lts_auto_discover 启用并授予 IAM LTS 列表权限；显式设置 lts_auto_discover=false 时应用日志证据必然缺席",
	},
	GapSyncModeCESNoPrivateIP: {
		GapCode: GapSyncModeCESNoPrivateIP, Category: "config", Priority: "p2", Owner: "cloud_ops", RequiresExecution: false,
		// native-first（ADR 决策 1）后 native 为默认模式且 ECS 原生清单自带私网 IP；本缺口仍可能在
		// 账号被钉住 ces、或 native ecs 类型同步失败/截断（type_results 非 complete）时触发。
		Action: "确认账号未钉住 sync_mode=ces（native 为默认且 ECS 原生清单含私网 IP）；若已是 native，检查批次 type_results 中 ecs 是否失败/截断并修复权限或预算；hybrid 场景需把 CCE 节点 ECS 纳入 CES 资源分组 scope",
	},
	GapDBDirectCredentialMissing: {
		GapCode: GapDBDirectCredentialMissing, Category: "config", Priority: "p2", Owner: "dba", RequiresExecution: false,
		Action: "在资产管理登记该实例的只读直连凭据（专用只读账号，禁止 superuser/createdb）；未登记时告警现场持有锁/xid/语句统计直连证据缺席",
	},
	GapCCERBACDenied: {
		GapCode: GapCCERBACDenied, Category: "config", Priority: "p1", Owner: "cloud_ops", RequiresExecution: false,
		Action: "为平台 AK/SK 对应 IAM 用户授予 CCE 集群级只读 RBAC（GET /api/v1/pods），排除 secrets/configmaps",
	},
	GapSigNozK8sAttributesAbsent: {
		GapCode: GapSigNozK8sAttributesAbsent, Category: "datasource", Priority: "p1", Owner: "platform_ops", RequiresExecution: false,
		Action: "为 otel-collector 配置 k8sattributes processor（提取 k8s.namespace.name/k8s.deployment.name 等）或安装 k8s-infra，否则 service.name 无法锚定工作负载",
	},
	GapCICDNotConfigured: {
		GapCode: GapCICDNotConfigured, Category: "config", Priority: "p3", Owner: "platform_ops", RequiresExecution: false,
		Action: "接入 CI/CD 系统变更事件源；未接入时发布/构建维度证据缺席",
	},
	GapServiceWithoutOTel: {
		GapCode: GapServiceWithoutOTel, Category: "datasource", Priority: "p2", Owner: "app_team", RequiresExecution: false,
		Action: "为应用接入 OTel（Java Agent 或 SDK）并上报 SigNoz；未接入时无 trace/应用指标证据",
	},
	GapRDSLogDisconnectionsOff: {
		GapCode: GapRDSLogDisconnectionsOff, Category: "datasource", Priority: "p1", Owner: "dba", RequiresExecution: true,
		Action: "调整 RDS 参数 log_disconnections=on（变更类动作，必须经 Execution 人工确认）；关闭时无法核查会话断开记录",
	},
	GapDBAccountShared: {
		GapCode: GapDBAccountShared, Category: "datasource", Priority: "p2", Owner: "dba", RequiresExecution: false,
		Action: "推动应用拆分专用数据库账号并在归属登记表标记 is_shared；共用账号无法区分工作负载行为",
	},
	GapErrorLogPIDUnparsed: {
		GapCode: GapErrorLogPIDUnparsed, Category: "datasource", Priority: "p2", Owner: "dba", RequiresExecution: true,
		Action: "调整 RDS 参数 log_line_prefix 包含 %p（pid）（变更类动作，必须经 Execution 人工确认）；缺失时错误日志无法关联会话",
	},
	GapSessionEndLogAbsent: {
		GapCode: GapSessionEndLogAbsent, Category: "datasource", Priority: "p2", Owner: "dba", RequiresExecution: true,
		Action: "调整 RDS 参数 log_disconnections=on 并确认 log_min_messages 级别覆盖 disconnection 日志（变更类动作，必须经 Execution 人工确认）",
	},
	GapApplicationLogNoEntries: {
		GapCode: GapApplicationLogNoEntries, Category: "datasource", Priority: "p3", Owner: "app_team", RequiresExecution: false,
		Action: "确认应用日志已上报所配置日志后端且级别/关键字过滤不过严；窗口内无日志时不排除应用无异常",
	},
	GapNoServiceCandidates: {
		GapCode: GapNoServiceCandidates, Category: "topology", Priority: "p2", Owner: "platform_ops", RequiresExecution: false,
		Action: "检查 CMDB 应用-资源映射与 service.name 别名登记；无候选时诊断无法定位服务",
	},
	GapLockEdgeMissing: {
		GapCode: GapLockEdgeMissing, Category: "datasource", Priority: "p3", Owner: "platform_ops", RequiresExecution: false,
		Action: "锁边缺失多为采样时阻塞已解除；持续缺失时检查 RDS 历史会话 blocked_process_id 字段可用性",
	},
	GapMetricEvidenceUnavail: {
		GapCode: GapMetricEvidenceUnavail, Category: "platform", Priority: "p2", Owner: "platform_ops", RequiresExecution: false,
		Action: "检查 CES/监控后端可达性与账号指标能力；指标证据缺席时诊断失去告警现场曲线",
	},
	GapResourceMetricsPartial: {
		GapCode: GapResourceMetricsPartial, Category: "datasource", Priority: "p3", Owner: "cloud_ops", RequiresExecution: false,
		Action: "部分伴随资源指标缺失：检查资源分组 scope 与指标上报；partial 不阻断诊断",
	},
	GapResourceMetricsUnavail: {
		GapCode: GapResourceMetricsUnavail, Category: "datasource", Priority: "p2", Owner: "cloud_ops", RequiresExecution: false,
		Action: "伴随资源（CPU/内存/连接/IO）指标不可用：检查资源归属与监控后端",
	},
	GapNoRDSInstance: {
		GapCode: GapNoRDSInstance, Category: "topology", Priority: "p2", Owner: "platform_ops", RequiresExecution: false,
		Action: "告警上下文未关联 RDS 实例：检查资产匹配规则与告警标签 instance 维度",
	},
	GapAlertContextUnavailable: {
		GapCode: GapAlertContextUnavailable, Category: "platform", Priority: "p2", Owner: "platform_ops", RequiresExecution: false,
		Action: "告警上下文读取失败：检查告警-资产关联链路",
	},
	GapPostgresActivityUnavail: {
		GapCode: GapPostgresActivityUnavail, Category: "datasource", Priority: "p1", Owner: "cloud_ops", RequiresExecution: false,
		Action: "RDS 历史会话接口不可用或账号无 rds 能力：检查账号能力授权与 region/project 配置",
	},
	GapWorkloadResolutionUnavail: {
		GapCode: GapWorkloadResolutionUnavail, Category: "topology", Priority: "p2", Owner: "platform_ops", RequiresExecution: false,
		Action: "工作负载解析链不可用：检查 Pod IP 版本清单采集（P1-2 worker）与账号 RBAC",
	},
	GapCallChainTraceUnavail: {
		GapCode: GapCallChainTraceUnavail, Category: "datasource", Priority: "p2", Owner: "app_team", RequiresExecution: false,
		Action: "调用链证据缺席：确认应用 OTel 上报与 traces 能力账号配置",
	},
	GapOverlaySNATNodeOnly: {
		GapCode: GapOverlaySNATNodeOnly, Category: "topology", Priority: "p2", Owner: "cloud_ops", RequiresExecution: false,
		Action: "容器 overlay 网络 SNAT 后只能定位到节点：评估集群网络模式（VPC 路由/underlay）或依赖 service.name 绑定补强",
	},
	GapProxyInPath: {
		GapCode: GapProxyInPath, Category: "topology", Priority: "p2", Owner: "cloud_ops", RequiresExecution: false,
		Action: "应用与 RDS 之间存在代理/PgBouncer/读写分离：登记拓扑事实，直连来源解析在代理边界终止",
	},
	GapPodInventoryGap: {
		GapCode: GapPodInventoryGap, Category: "platform", Priority: "p2", Owner: "platform_ops", RequiresExecution: false,
		Action: "Pod IP 版本清单在会话时间无覆盖：检查 P1-2 采集 worker 运行状态与集群 RBAC",
	},
	GapCCENetworkMetadataMissing: {
		GapCode: GapCCENetworkMetadataMissing, Category: "config", Priority: "p3", Owner: "cloud_ops", RequiresExecution: false,
		Action: "CCE 集群网络元数据未入 CMDB：检查同步模式与集群资源 labels（网络模式/容器网段/节点子网）",
	},
	GapClientIPUnclassified: {
		GapCode: GapClientIPUnclassified, Category: "topology", Priority: "p3", Owner: "platform_ops", RequiresExecution: false,
		Action: "客户端 IP 无法分类：补充网段性质登记（E7 外部前置），未分类时解析置信度受限",
	},
	GapPodIPAmbiguous: {
		GapCode: GapPodIPAmbiguous, Category: "topology", Priority: "p2", Owner: "platform_ops", RequiresExecution: false,
		Action: "同一 Pod IP 在时间窗内映射多个工作负载（IP 复用）：以 service.name 绑定或时间版本清单细化",
	},
	GapEvidenceTruncated: {
		GapCode: GapEvidenceTruncated, Category: "platform", Priority: "p3", Owner: "platform_ops", RequiresExecution: false,
		Action: "证据超预算被截断：评估 evidence_payload_max_bytes/拉取上限；截断事实已如实保留",
	},
	GapCollectorTimeout: {
		GapCode: GapCollectorTimeout, Category: "platform", Priority: "p2", Owner: "platform_ops", RequiresExecution: false,
		Action: "采集超时：检查云后端时延与预算配置（postgres_evidence_timeout_ms 等），超时如实降级不阻塞回答",
	},
	GapCollectorFailed: {
		GapCode: GapCollectorFailed, Category: "platform", Priority: "p2", Owner: "platform_ops", RequiresExecution: false,
		Action: "采集失败：按采集器错误类别排查账号/网络/接口权限",
	},
	GapEvidenceNotCollect: {
		GapCode: GapEvidenceNotCollect, Category: "platform", Priority: "p3", Owner: "platform_ops", RequiresExecution: false,
		Action: "证据未采集（能力缺席或被跳过）：检查采集链配置与场景触发条件",
	},
}

// RemediationForGap 返回缺口码的整改建议；未登记码返回 ok=false（闭集外不出现，防御性保留）。
func RemediationForGap(code string) (GapRemediation, bool) {
	r, ok := gapRemediations[code]
	return r, ok
}

// GapRemediations 返回全部已登记映射（按缺口码排序，供聚合视图与契约文档使用）。
func GapRemediations() []GapRemediation {
	out := make([]GapRemediation, 0, len(gapRemediations))
	for _, code := range KnownGapCodes() {
		if r, ok := gapRemediations[code]; ok {
			out = append(out, r)
		}
	}
	return out
}
