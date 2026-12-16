package main

import (
	aiapp "github.com/734965549/aiops/internal/ai/application"
	aiexec "github.com/734965549/aiops/internal/ai/infrastructure/execution"
	airunbook "github.com/734965549/aiops/internal/ai/infrastructure/runbook"
	execapp "github.com/734965549/aiops/internal/execution/application"
	rbapp "github.com/734965549/aiops/internal/runbook/application"
	"github.com/734965549/aiops/pkg/config"
	"github.com/734965549/aiops/pkg/logger"
)

// wireAIExecutionTools 装配 Agent Loop 的 Runbook 目录与执行计划提议能力（批次 L5h，规模纪律同 wireAIObservabilityTools）。
//
//   - runbooks.list 只读目录恒装配（RBAC app:runbooks:read 在工具执行器内校验）；
//   - execution.tasks.propose 仅 ai.execution_propose_enabled（默认 true）时装配——
//     未装配时工具对模型不可见、桥接层不可达，是紧急停用开关；
//   - 提议经 Execution TaskService 以当前用户身份创建待确认任务，不经任何系统身份。
func wireAIExecutionTools(chat *aiapp.ChatService, rbSvc *rbapp.TemplateService, execSvc *execapp.TaskService, cfg config.AIConfig) {
	if chat == nil || rbSvc == nil {
		return
	}
	chat.SetRunbookCatalog(airunbook.NewCatalogAdapter(rbSvc))
	if execSvc == nil || !cfg.ExecutionProposeEnabledValue() {
		logger.L().Info("ai execution proposal tool disabled")
		return
	}
	chat.SetExecutionProposer(aiexec.NewProposalAdapter(execSvc, rbSvc))
	logger.L().Info("ai execution proposal tool enabled")
}
