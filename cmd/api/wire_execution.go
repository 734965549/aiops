package main

import (
	alertidentity "github.com/734965549/aiops/internal/alert/infrastructure/identity"
	execapp "github.com/734965549/aiops/internal/execution/application"
	execalert "github.com/734965549/aiops/internal/execution/infrastructure/alert"
	execaudit "github.com/734965549/aiops/internal/execution/infrastructure/audit"
	execpg "github.com/734965549/aiops/internal/execution/infrastructure/persistence"
	exechttp "github.com/734965549/aiops/internal/execution/interfaces/http"
	identityapp "github.com/734965549/aiops/internal/identity/application"
	rbexec "github.com/734965549/aiops/internal/runbook/infrastructure/execution"
	"github.com/734965549/aiops/pkg/config"
	"gorm.io/gorm"
)

// executionWiring 执行限界上下文装配产物（main.go 规模治理拆分，wire_mfa 同先例）。
type executionWiring struct {
	taskService  *execapp.TaskService
	dispatchSvc  *execapp.DispatchService
	handler      *exechttp.Handler
	agentHandler *exechttp.AgentHandler
}

// wireExecutionServices 装配执行上下文服务与 HTTP handler。
// 依赖的仓储/适配器由 main 统一构造后经参数传入；本函数只负责用例组合与 setter 注入。
func wireExecutionServices(
	db *gorm.DB,
	cfg config.ExecutionConfig,
	env string,
	execTaskRepo *execpg.TaskRepository,
	execStepRepo *execpg.StepRepository,
	execMediumRepo *execpg.MediumRepository,
	execCommandSpecRepo *execpg.CommandSpecRepository,
	execAgentRepo *execpg.AgentRepository,
	execLeaseRepo *execpg.LeaseRepository,
	execLogRepo *execpg.LogStreamRepository,
	execAlertAdapter *execalert.Adapter,
	execAuditRecorder *execaudit.Recorder,
	rbExecutionAdapter *rbexec.Adapter,
	authorizationSvc *identityapp.AuthorizationService,
) executionWiring {
	execSvc := execapp.NewTaskService(execTaskRepo, execStepRepo, execTaskRepo, execAlertAdapter, execAlertAdapter, execAuditRecorder, rbExecutionAdapter, execMediumRepo, execCommandSpecRepo)
	execSvc.SetMediumOverrideTransactor(execTaskRepo)
	execSvc.SetAgentRepository(execAgentRepo)
	// 批次 Z4b 数据范围：执行列表/详情按"本人创建 OR 告警派生链"收窄；与 alert 同一适配器实例。
	execSvc.SetOwnerTeamScopeResolver(alertidentity.NewOwnerTeamScopeResolver(authorizationSvc))
	execMediumSvc := execapp.NewMediumService(execMediumRepo, execAuditRecorder)
	execMediumSvc.SetCommandSpecReader(execCommandSpecRepo)
	execCommandSpecSvc := execapp.NewCommandSpecService(execCommandSpecRepo, execAuditRecorder)
	execAgentSvc := execapp.NewAgentService(execAgentRepo, execMediumRepo, execpg.NewAgentTokenRepository(db), execAuditRecorder)
	execDispatchSvc := execapp.NewDispatchService(execTaskRepo, execStepRepo, execLeaseRepo, execLogRepo, execCommandSpecRepo, execMediumRepo, execAuditRecorder, cfg.LeaseTTLSecondsOrDefault())
	execDispatchSvc.SetLeaseMaxLifetime(cfg.LeaseMaxLifetime())
	execDispatchSvc.SetAlertTimelineWriter(execAlertAdapter)
	execHandler := exechttp.NewHandler(execSvc, execMediumSvc, execCommandSpecSvc, execDispatchSvc)
	execHandler.SetAgentService(execAgentSvc)
	execAgentHandler := exechttp.NewAgentHandler(execAgentSvc, execDispatchSvc, cfg.AgentRegisterTokenOrDefault(env))
	return executionWiring{
		taskService:  execSvc,
		dispatchSvc:  execDispatchSvc,
		handler:      execHandler,
		agentHandler: execAgentHandler,
	}
}
