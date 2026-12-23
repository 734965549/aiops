package application

import (
	"strings"
	"time"
)

// ChatService 依赖注入装配（从 chat_service.go 机械拆分，行为不变）：
// 全部 Set* 方法集中于此，主文件保留构造与用例编排。

// SetEvidenceLinks 注入证据-主体关联端口；未注入时跳过关联写入。
func (s *ChatService) SetEvidenceLinks(port EvidenceLinkPort) {
	s.evidenceLinks = port
}

// SetDiagnosticToolPorts 注入 P1-5 定点补查端口（design §7.2）：
// RDS 定点重查 + 调用链/应用日志采集。未注入的端口对应工具如实降级 skipped。
func (s *ChatService) SetDiagnosticToolPorts(targeted PostgresTargetedQueryPort, traces TraceEvidencePort, appLogs ApplicationLogEvidencePort) {
	s.diagnosticTargeted = targeted
	s.diagnosticTraces = traces
	s.diagnosticAppLogs = appLogs
}

// SetApplicationLogServiceResolver 注入 CMDB 服务候选解析（Chat 首轮自动预采与
// 定点补查共用）；nil 时仅使用告警已关联应用名作为候选。
func (s *ChatService) SetApplicationLogServiceResolver(resolver ApplicationLogServiceResolver) {
	if s != nil {
		s.serviceResolver = resolver
	}
}

// SetRecentChanges 注入变更源证据端口（批次 W10a）；未注入时 recent_changes 证据缺失。
func (s *ChatService) SetRecentChanges(port RecentChangesPort) {
	if s == nil {
		return
	}
	s.recentChanges = port
}

// SetSessionEvidenceReader 注入会话级证据读回端口（批次 W10d）。
func (s *ChatService) SetSessionEvidenceReader(reader SessionEvidenceReader) {
	if s != nil {
		s.sessionEvidence = reader
	}
}

func (s *ChatService) SetPostgresEvidence(port PostgresEvidencePort, store PostgresEvidenceStore, maxBytes int) {
	if s == nil {
		return
	}
	s.postgres = port
	s.postgresStore = store
	s.postgresPayloadMaxBytes = maxBytes
	if cmdbStore, ok := store.(CMDBTopologyEvidenceStore); ok {
		s.cmdbTopologyStore = cmdbStore
	}
	if elbStore, ok := store.(ELBBackendHealthEvidenceStore); ok {
		s.elbBackendHealthStore = elbStore
	}
}

// SetProcessMetricsEvidence 注入进程级证据采集（批次 X6 W10b）；enabled=false 时完全不采集。
func (s *ChatService) SetProcessMetricsEvidence(port ProcessDiscoveryEvidencePort, enabled bool) {
	s.processDiscovery = port
	s.processMetricsEnabled = enabled
}

func (s *ChatService) SetEvidenceSnapshots(store EvidenceSnapshotStore, maxBytes int) {
	if s == nil {
		return
	}
	s.evidenceSnapshots = store
	s.evidencePayloadMaxBytes = maxBytes
	// 批次 W1f：同一存储实例通常同时实现告警快照证据端口；不支持时保持未证据化降级。
	if alertStore, ok := store.(AlertSnapshotEvidenceStore); ok {
		s.alertSnapshotStore = alertStore
	}
	if cmdbStore, ok := store.(CMDBTopologyEvidenceStore); ok {
		s.cmdbTopologyStore = cmdbStore
	}
	if elbStore, ok := store.(ELBBackendHealthEvidenceStore); ok {
		s.elbBackendHealthStore = elbStore
	}
}

// SetCMDBTopology 注入 CMDB 拓扑证据端口（第三段：通用诊断关系证据）。
func (s *ChatService) SetCMDBTopology(port CMDBTopologyPort) {
	if s != nil {
		s.cmdbTopology = port
	}
}

// SetELBBackendHealth 注入 ELB 后端健康明细证据端口（云侧 ELB OpenAPI）。
func (s *ChatService) SetELBBackendHealth(port ELBBackendHealthPort) {
	if s != nil {
		s.elbBackendHealth = port
	}
}

// SetAlertClusterService 注入多告警聚合与爆炸半径只读端口（alert.cluster.analyze）；nil 时工具跳过。
func (s *ChatService) SetAlertClusterService(port AlertClusterPort) {
	if s != nil {
		s.alertCluster = port
	}
}

// SetNetworkDependencyRecorder 注入依赖候选上报端口（可选；adr 决策 4 IP 精确匹配观测）。
func (s *ChatService) SetNetworkDependencyRecorder(recorder NetworkDependencyRecorder) {
	s.networkDeps = recorder
}

// SetAnalysisOutputs 注入回答输出独立留存；nil 表示关闭。
func (s *ChatService) SetAnalysisOutputs(service *AnalysisOutputService) {
	if s == nil {
		return
	}
	s.analysisOutputs = service
}

// SetTurnBudget 设置单次对话（含 Agent Loop）的总时间预算；<=0 时保持默认值。
// SetPostgresDirectEvidenceLoader 注入直连证据回流端口（P2-2）；nil 表示功能关闭。
func (s *ChatService) SetPostgresDirectEvidenceLoader(loader PostgresDirectEvidenceLoader) {
	if s != nil {
		s.postgresDirectLoader = loader
	}
}

// SetEvidenceChainBudget 设置确定性取证链独立总预算；<=0 时保持默认 90s。
func (s *ChatService) SetEvidenceChainBudget(budget time.Duration) {
	if s == nil {
		return
	}
	s.evidenceChainBudget = budget
}

// evidenceChainBudgetValue 返回取证链预算；未注入时使用默认 90s。
func (s *ChatService) evidenceChainBudgetValue() time.Duration {
	if s == nil || s.evidenceChainBudget <= 0 {
		return chatDefaultEvidenceChainBudget
	}
	return s.evidenceChainBudget
}

func (s *ChatService) SetTurnBudget(budget time.Duration) {
	if s == nil || budget <= 0 {
		return
	}
	s.turnBudget = budget
}

// SetPromptTokenBudget 设置单次 prompt 的全局 token 预算；<=0 时保持默认值。
func (s *ChatService) SetPromptTokenBudget(tokens int) {
	if s == nil || tokens <= 0 {
		return
	}
	s.promptTokenBudget = tokens
}

// SetMaxOutputTokens 设置 provider 未配置时的全局输出上限；<=0 时保持默认值。
func (s *ChatService) SetMaxOutputTokens(tokens int) {
	if s == nil || tokens <= 0 {
		return
	}
	s.maxOutputTokens = tokens
}

// SetTimezone 设置证据统计时区（应用配置 app.timezone）；空值回退 UTC。
func (s *ChatService) SetTimezone(timezone string) {
	if s == nil {
		return
	}
	s.timezone = strings.TrimSpace(timezone)
}
