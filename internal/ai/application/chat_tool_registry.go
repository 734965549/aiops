package application

import (
	"context"

	"github.com/734965549/aiops/internal/ai/domain"
)

// chatToolExecutor 是 Agent 循环内只读工具的执行器（adr-ai-diagnosis-engine-v2 决策 3）。
// 执行器封装权限校验（checkTool）、取数与观测追加；返回 true 表示本轮执行成功。
// params 为模型申请参数，缺省回退告警推导的工具可在内部忽略。
type chatToolExecutor func(s *ChatService, ctx context.Context, userID string, session *domain.Session, data *chatContextData, params map[string]any) bool

// chatToolSpec 是一份只读工具注册规格。阶段 1 为行为不变的机械重构：
// 规格字段先承载执行器与产出证据类型；参数 JSON Schema 在阶段 3 生成原生
// tools 定义时补全，权限码沿用各执行器内部 checkTool 的既有映射。
type chatToolSpec struct {
	Code string
	// EvidenceType 是该工具产出的证据类型（evidence envelope type 的雏形）。
	EvidenceType string
	Execute      chatToolExecutor
}

// chatToolRegistry 是循环内只读工具的注册表：循环只做"查注册表 -> 调用执行器"，
// 新增只读工具在此登记即可，不再修改 chat_loop.go（adr 决策 3 验收标准）。
// 执行类工具（execution.tasks.propose 等）永不出现在此表。
// buildChatToolRegistry 构造注册表。不作为包级变量缓存：执行器方法经
// appendToolResult 回路会与包初始化形成静态依赖环；9 项小表按调用构造的
// 成本可忽略，且循环每轮查找次数有限。
func buildChatToolRegistry() map[string]chatToolSpec {
	return map[string]chatToolSpec{
		chatToolAlarmAnalyze: {
			Code:         chatToolAlarmAnalyze,
			EvidenceType: "alarm_snapshot",
			Execute: func(s *ChatService, ctx context.Context, userID string, session *domain.Session, data *chatContextData, _ map[string]any) bool {
				return s.refreshAlertObservation(ctx, userID, session, data)
			},
		},
		chatToolMetricsQuery: {
			Code:         chatToolMetricsQuery,
			EvidenceType: "metrics",
			Execute: func(s *ChatService, ctx context.Context, userID string, session *domain.Session, data *chatContextData, params map[string]any) bool {
				return s.refreshMetricObservation(ctx, userID, session, data, params)
			},
		},
		chatToolPostgresActivity: {
			Code:         chatToolPostgresActivity,
			EvidenceType: "postgres_activity",
			Execute: func(s *ChatService, ctx context.Context, userID string, session *domain.Session, data *chatContextData, params map[string]any) bool {
				return s.refreshPostgresObservation(ctx, userID, session, data, params)
			},
		},
		chatToolAlertRulesList: {
			Code:         chatToolAlertRulesList,
			EvidenceType: "alert_rules",
			Execute: func(s *ChatService, ctx context.Context, userID string, session *domain.Session, data *chatContextData, params map[string]any) bool {
				return s.refreshAlertRulesObservation(ctx, userID, session, data, params)
			},
		},
		chatToolAlertRulesHealth: {
			Code:         chatToolAlertRulesHealth,
			EvidenceType: "alert_rules_health",
			Execute: func(s *ChatService, ctx context.Context, userID string, session *domain.Session, data *chatContextData, params map[string]any) bool {
				return s.refreshRuleHealthObservation(ctx, userID, session, data, params)
			},
		},
		chatToolRDSBackupQuery: {
			Code:         chatToolRDSBackupQuery,
			EvidenceType: "rds_backup",
			Execute: func(s *ChatService, ctx context.Context, userID string, session *domain.Session, data *chatContextData, params map[string]any) bool {
				return s.refreshRDSBackupObservation(ctx, userID, session, data, params)
			},
		},
		chatToolAccountsList: {
			Code:         chatToolAccountsList,
			EvidenceType: "accounts",
			Execute: func(s *ChatService, ctx context.Context, userID string, session *domain.Session, data *chatContextData, _ map[string]any) bool {
				return s.refreshAccountsObservation(ctx, userID, session, data)
			},
		},
		chatToolResourceAnalyze: {
			Code:         chatToolResourceAnalyze,
			EvidenceType: "resource_context",
			Execute: func(s *ChatService, ctx context.Context, userID string, session *domain.Session, data *chatContextData, _ map[string]any) bool {
				return s.refreshResourceObservation(ctx, userID, session, data)
			},
		},
		chatToolResourcesList: {
			Code:         chatToolResourcesList,
			EvidenceType: "resources",
			Execute: func(s *ChatService, ctx context.Context, userID string, session *domain.Session, data *chatContextData, params map[string]any) bool {
				return s.refreshResourcesObservation(ctx, userID, session, data, params)
			},
		},
		chatToolAssetsGet: {
			Code:         chatToolAssetsGet,
			EvidenceType: "asset_detail",
			Execute: func(s *ChatService, ctx context.Context, userID string, session *domain.Session, data *chatContextData, params map[string]any) bool {
				return s.refreshAssetsGetObservation(ctx, userID, session, data, params)
			},
		},
		chatToolChangesList: {
			Code:         chatToolChangesList,
			EvidenceType: "change_list",
			Execute: func(s *ChatService, ctx context.Context, userID string, session *domain.Session, data *chatContextData, params map[string]any) bool {
				return s.refreshChangesListObservation(ctx, userID, session, data, params)
			},
		},
		chatToolLogsSearch: {
			Code:         chatToolLogsSearch,
			EvidenceType: "log_search",
			Execute: func(s *ChatService, ctx context.Context, userID string, session *domain.Session, data *chatContextData, params map[string]any) bool {
				return s.refreshLogSearchObservation(ctx, userID, session, data, params)
			},
		},
		chatToolTracesSearch: {
			Code:         chatToolTracesSearch,
			EvidenceType: "trace_search",
			Execute: func(s *ChatService, ctx context.Context, userID string, session *domain.Session, data *chatContextData, params map[string]any) bool {
				return s.refreshTraceSearchObservation(ctx, userID, session, data, params)
			},
		},
		chatToolTopologyGet: {
			Code:         chatToolTopologyGet,
			EvidenceType: "topology",
			Execute: func(s *ChatService, ctx context.Context, userID string, session *domain.Session, data *chatContextData, params map[string]any) bool {
				return s.refreshTopologyGetObservation(ctx, userID, session, data, params)
			},
		},
		chatToolSessionLifecycle: {
			Code:         chatToolSessionLifecycle,
			EvidenceType: "postgres_activity",
			Execute: func(s *ChatService, ctx context.Context, userID string, session *domain.Session, data *chatContextData, params map[string]any) bool {
				return s.refreshSessionLifecycleObservation(ctx, userID, session, data, params)
			},
		},
		chatToolDBLogQuery: {
			Code:         chatToolDBLogQuery,
			EvidenceType: "postgres_db_log",
			Execute: func(s *ChatService, ctx context.Context, userID string, session *domain.Session, data *chatContextData, params map[string]any) bool {
				return s.refreshDBLogQueryObservation(ctx, userID, session, data, params)
			},
		},
		chatToolWorkloadResolve: {
			Code:         chatToolWorkloadResolve,
			EvidenceType: "workload_resolution",
			Execute: func(s *ChatService, ctx context.Context, userID string, session *domain.Session, data *chatContextData, params map[string]any) bool {
				return s.refreshWorkloadResolveObservation(ctx, userID, session, data, params)
			},
		},
		chatToolTraceQuery: {
			Code:         chatToolTraceQuery,
			EvidenceType: "trace",
			Execute: func(s *ChatService, ctx context.Context, userID string, session *domain.Session, data *chatContextData, params map[string]any) bool {
				return s.refreshTraceQueryObservation(ctx, userID, session, data, params)
			},
		},
		chatToolLogsQuery: {
			Code:         chatToolLogsQuery,
			EvidenceType: "application_log",
			Execute: func(s *ChatService, ctx context.Context, userID string, session *domain.Session, data *chatContextData, params map[string]any) bool {
				return s.refreshLogsQueryObservation(ctx, userID, session, data, params)
			},
		},
		chatToolChangesQuery: {
			Code:         chatToolChangesQuery,
			EvidenceType: "recent_changes",
			Execute: func(s *ChatService, ctx context.Context, userID string, session *domain.Session, data *chatContextData, params map[string]any) bool {
				return s.refreshChangesQueryObservation(ctx, userID, session, data, params)
			},
		},
		chatToolRDSParametersQuery: {
			Code:         chatToolRDSParametersQuery,
			EvidenceType: "rds_parameters",
			Execute: func(s *ChatService, ctx context.Context, userID string, session *domain.Session, data *chatContextData, params map[string]any) bool {
				return s.refreshRDSParametersObservation(ctx, userID, session, data, params)
			},
		},
		chatToolAppMetricsQuery: {
			Code:         chatToolAppMetricsQuery,
			EvidenceType: "application_metrics",
			Execute: func(s *ChatService, ctx context.Context, userID string, session *domain.Session, data *chatContextData, params map[string]any) bool {
				return s.refreshAppMetricsObservation(ctx, userID, session, data, params)
			},
		},
	}
}

// lookupChatTool 按编码查注册表；未登记时循环按既有白名单逻辑拒绝。
func lookupChatTool(code string) (chatToolSpec, bool) {
	spec, ok := buildChatToolRegistry()[code]
	return spec, ok
}
