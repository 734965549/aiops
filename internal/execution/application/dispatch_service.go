package application

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/execution/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/734965549/aiops/pkg/logger"
	"github.com/google/uuid"
)

// DispatchService 代理任务领取、日志与结果回传。
type DispatchService struct {
	tasks    domain.AgentTaskRepository
	steps    domain.StepRepository
	leases   domain.LeaseRepository
	logs     domain.LogStreamRepository
	specs    domain.CommandSpecRepository
	media    domain.MediumRepository
	audit    AuditRecorder
	leaseTTL time.Duration
	now      func() time.Time
	// inspectionWriter 为可选的巡检建议回写端口；nil 时跳过回写。
	inspectionWriter InspectionResultWriter
	// finishHook 为可选的执行终态事件出口（通知订阅等）；nil 时跳过。
	finishHook ExecutionFinishHook
	// timelineWriter 为可选的告警时间线回写端口；nil 时跳过。
	timelineWriter AlertTimelineWriter
}

// SetInspectionResultWriter 注入巡检建议执行终态回写端口（装配层接线）。
func (s *DispatchService) SetInspectionResultWriter(w InspectionResultWriter) {
	if s == nil {
		return
	}
	s.inspectionWriter = w
}

// SetFinishHook 注入执行终态事件出口（装配层接线）；nil 时跳过。
func (s *DispatchService) SetFinishHook(hook ExecutionFinishHook) {
	if s == nil {
		return
	}
	s.finishHook = hook
}

// SetAlertTimelineWriter 注入告警时间线回写端口（装配层接线）；nil 时跳过。
func (s *DispatchService) SetAlertTimelineWriter(w AlertTimelineWriter) {
	if s == nil {
		return
	}
	s.timelineWriter = w
}

func NewDispatchService(
	tasks domain.AgentTaskRepository,
	steps domain.StepRepository,
	leases domain.LeaseRepository,
	logs domain.LogStreamRepository,
	specs domain.CommandSpecRepository,
	media domain.MediumRepository,
	audit AuditRecorder,
	leaseTTLSeconds int,
) *DispatchService {
	if audit == nil {
		audit = NoopAuditRecorder{}
	}
	if leaseTTLSeconds <= 0 {
		leaseTTLSeconds = 300
	}
	return &DispatchService{
		tasks: tasks, steps: steps, leases: leases, logs: logs,
		specs: specs, media: media, audit: audit,
		leaseTTL: time.Duration(leaseTTLSeconds) * time.Second, now: time.Now,
	}
}

type LeaseTaskResult struct {
	LeaseID string        `json:"lease_id,omitempty"`
	TaskID  string        `json:"task_id,omitempty"`
	StepID  string        `json:"step_id,omitempty"`
	Command *LeaseCommand `json:"command,omitempty"`
}

type LeaseCommand struct {
	Argv           []string       `json:"argv"`
	TimeoutSeconds int            `json:"timeout_seconds"`
	WorkingDir     string         `json:"working_dir"`
	Env            map[string]any `json:"env"`
}

type RedactionDTO struct {
	Patterns []string `json:"patterns,omitempty"`
}

type AppendLogInput struct {
	LeaseID    string
	StepID     string
	Stream     string
	Sequence   int
	Content    string
	Truncated  bool
	ObservedAt int64
}

type ReportResultInput struct {
	LeaseID       string
	StepID        string
	Status        string
	ExitCode      int
	ResultSummary string
	StartedAt     int64
	FinishedAt    int64
}

func (s *DispatchService) Lease(ctx context.Context, agent *domain.ExecutionAgent) (*LeaseTaskResult, error) {
	if s == nil || s.tasks == nil || agent == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "dispatch service is not enabled")
	}
	if !agent.Status.CanLease() || agent.Disabled {
		return nil, apperr.New(apperr.CodeFailedPrecondition, "execution agent is not available")
	}
	task, err := s.tasks.FindDispatchableTask(ctx, agent.MediumID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return &LeaseTaskResult{}, nil
		}
		return nil, wrapExecError(err, "find dispatchable task failed")
	}
	executable := domain.CanExecute(task.Status) || task.Status == domain.StatusRunning ||
		task.Status == domain.StatusRollbackRunning
	if !executable || task.DispatchStatus != domain.DispatchPending {
		return &LeaseTaskResult{}, nil
	}
	steps, err := s.steps.ListByTaskID(ctx, task.ID)
	if err != nil {
		return nil, wrapExecError(err, "list execution steps failed")
	}
	if len(steps) == 0 {
		return nil, apperr.New(apperr.CodeInvalidArgument, "execution task has no steps")
	}
	step, found := selectExecutableStep(steps, task.Status)
	if !found {
		return &LeaseTaskResult{}, nil
	}
	spec, err := loadEnabledCommandSpec(ctx, s.specs, step.CommandSpecID)
	if err != nil {
		return nil, wrapExecError(err, "load command spec failed")
	}
	argv, err := BuildCommandArgv(step.CommandTemplate, step.Arguments)
	if err != nil {
		return nil, err
	}

	now := s.now()
	leaseID := "lease-" + uuid.NewString()
	lease := &domain.ExecutionLease{
		LeaseID: leaseID, TaskID: task.ID, StepID: step.ID,
		AgentID: agent.AgentID, MediumID: agent.MediumID,
		Status: domain.LeaseActive, ExpiresAt: now.Add(s.leaseTTL),
		CreatedAt: now, UpdatedAt: now,
	}
	if err := s.leases.Create(ctx, lease); err != nil {
		return nil, wrapExecError(err, "create execution lease failed")
	}

	// rollback_running 本身即运行态（批次 8）——非首次启动，不做 pending_execute→running 流转。
	firstStart := task.Status != domain.StatusRunning && task.Status != domain.StatusRollbackRunning
	if firstStart {
		to, transErr := domain.TransitionExecute(task.Status)
		if transErr != nil {
			return nil, wrapExecError(transErr, "mark task leased failed")
		}
		task.Status = to
	}
	task.DispatchStatus = domain.DispatchLeased
	task.AgentID = agent.AgentID
	task.LeaseID = leaseID
	if task.StartedAt == nil {
		task.StartedAt = &now
	}
	task.UpdatedAt = now
	if err := s.tasks.Update(ctx, task); err != nil {
		return nil, wrapExecError(err, "mark task leased failed")
	}

	step.Status = domain.StepRunning
	step.StartedAt = &now
	step.UpdatedAt = now
	if err := s.steps.Update(ctx, &step); err != nil {
		return nil, wrapExecError(err, "mark step running failed")
	}

	if firstStart && task.SourceType == domain.SourceAlert && task.SourceID != "" {
		s.recordTimeline(ctx, "execution_started", task.SourceID, task.ID, func() error {
			return s.timelineWriter.RecordExecutionStarted(ctx, task.SourceID, Actor{UserID: "agent:" + agent.AgentID}, task.ID, map[string]any{
				"execution_id":   task.ID,
				"operation_type": string(task.OperationType),
				"agent_id":       agent.AgentID,
				"lease_id":       leaseID,
			})
		})
	}

	agent.RunningTasks++
	if agent.FreeSlots > 0 {
		agent.FreeSlots--
	}
	agent.UpdatedAt = now
	_ = s.audit.Record(ctx, AuditRecord{
		ResourceType: "execution", ResourceID: task.ID, Action: AuditDispatch, UserID: "",
		Payload: map[string]any{
			"task_id": task.ID, "step_id": step.ID, "lease_id": leaseID,
			"agent_id": agent.AgentID, "medium_id": agent.MediumID, "command_spec_id": spec.CommandSpecID,
		},
	})

	return &LeaseTaskResult{
		LeaseID: leaseID, TaskID: task.ID, StepID: step.ID,
		Command: &LeaseCommand{
			Argv: argv, TimeoutSeconds: spec.TimeoutSeconds, WorkingDir: step.WorkingDir, Env: map[string]any{},
		},
	}, nil
}

func (s *DispatchService) AppendLog(ctx context.Context, agent *domain.ExecutionAgent, taskID string, in AppendLogInput) error {
	if s == nil || s.logs == nil || agent == nil {
		return apperr.New(apperr.CodeUnavailable, "dispatch service is not enabled")
	}
	lease, step, err := s.validateLease(ctx, agent, taskID, in.LeaseID, in.StepID)
	if err != nil {
		return err
	}
	spec, err := s.specs.GetByID(ctx, step.CommandSpecID)
	if err != nil {
		return wrapExecError(err, "load command spec failed")
	}
	content, redacted := RedactOutput(in.Content, step.OutputRedaction)
	if spec != nil {
		if c2, r2 := RedactOutput(content, spec.OutputRedaction); r2 {
			content, redacted = c2, true
		}
	}
	observedAt := s.now()
	if in.ObservedAt > 0 {
		observedAt = time.Unix(in.ObservedAt, 0)
	}
	entry := &domain.LogStreamEntry{
		LogID: "log-" + uuid.NewString(), LeaseID: lease.LeaseID, TaskID: taskID,
		StepID: in.StepID, AgentID: agent.AgentID, Stream: strings.ToLower(strings.TrimSpace(in.Stream)),
		Sequence: in.Sequence, Content: content, Truncated: in.Truncated, Redacted: redacted,
		ObservedAt: observedAt, CreatedAt: s.now(), UpdatedAt: s.now(),
	}
	if err := s.logs.Create(ctx, entry); err != nil {
		return wrapExecError(err, "append execution log failed")
	}
	_ = s.audit.Record(ctx, AuditRecord{
		ResourceType: "execution", ResourceID: taskID, Action: AuditAgentLog, UserID: "",
		Payload: map[string]any{"lease_id": lease.LeaseID, "step_id": in.StepID, "stream": entry.Stream, "sequence": in.Sequence},
	})
	return nil
}

func (s *DispatchService) ReportResult(ctx context.Context, agent *domain.ExecutionAgent, taskID string, in ReportResultInput) (*TaskDetailDTO, error) {
	if s == nil || s.tasks == nil || s.steps == nil || agent == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "dispatch service is not enabled")
	}
	task, err := s.tasks.GetByID(ctx, taskID)
	if err != nil {
		return nil, wrapExecError(err, "load execution task failed")
	}
	if task.Status.IsTerminal() {
		return buildTaskDetail(ctx, s.tasks, s.steps, taskID)
	}
	lease, step, err := s.validateLease(ctx, agent, taskID, in.LeaseID, in.StepID)
	if err != nil {
		return nil, err
	}
	spec, _ := s.specs.GetByID(ctx, step.CommandSpecID)

	now := s.now()
	success := strings.EqualFold(strings.TrimSpace(in.Status), "success")
	if spec != nil && len(spec.AllowedExitCodes) > 0 {
		allowed := false
		for _, code := range spec.AllowedExitCodes {
			if code == in.ExitCode {
				allowed = true
				break
			}
		}
		if !allowed {
			success = false
		}
	} else if in.ExitCode != 0 {
		success = false
	}

	errorMessage := strings.TrimSpace(in.ResultSummary)
	if errorMessage == "" {
		errorMessage = "agent execution failed"
	}
	// lease 释放与审计与是否编排中无关，orchestrating 返回值此处不需要。
	_, err = s.settleStepResult(ctx, task, &step, stepSettlement{
		success:       success,
		output:        map[string]any{"exit_code": in.ExitCode, "result_summary": in.ResultSummary},
		errorMessage:  errorMessage,
		resultSummary: in.ResultSummary,
		actorLabel:    "agent:" + agent.AgentID,
		timelineMeta: map[string]any{
			"exit_code": in.ExitCode,
			"agent_id":  agent.AgentID,
		},
	})
	if err != nil {
		return nil, err
	}

	lease.Status = domain.LeaseReleased
	lease.ReleasedAt = &now
	lease.UpdatedAt = now
	_ = s.leases.Update(ctx, lease)

	_ = s.audit.Record(ctx, AuditRecord{
		ResourceType: "execution", ResourceID: taskID, Action: AuditAgentResult, UserID: "",
		Payload: map[string]any{
			"lease_id": lease.LeaseID, "step_id": step.ID, "exit_code": in.ExitCode,
			"status": string(task.Status), "agent_id": agent.AgentID,
		},
	})
	return buildTaskDetail(ctx, s.tasks, s.steps, taskID)
}

// stepSettlement 步骤结果落账输入（批次 9）：agent 回执与 cloudrun 轮询殊途同归。
// errorMessage 由调用方按自身语义填充默认值；timelineMeta 为 alert 时间线
// execution_finished 的调用方附加字段（agent_id/exit_code 或 vendor_execution）。
type stepSettlement struct {
	success       bool
	output        map[string]any
	errorMessage  string
	resultSummary string
	actorLabel    string
	timelineMeta  map[string]any
}

// settleStepResult 步骤终态落账+相位感知剩余统计+任务终态推导+终态钩子（批次 9 提取）。
// 返回 orchestrating=true 表示仍有后续步骤待编排（dispatch 回 pending，任务未终态）。
// 钩子（inspection 回写/finish hook/alert 时间线）仅终态触发，全部为 best-effort。
func (s *DispatchService) settleStepResult(ctx context.Context, task *domain.Task, step *domain.Step, in stepSettlement) (bool, error) {
	now := s.now()
	step.FinishedAt = &now
	step.UpdatedAt = now
	if in.success {
		step.Status = domain.StepSuccess
		step.Output = in.output
	} else {
		step.Status = domain.StepFailed
		step.ErrorMessage = strings.TrimSpace(in.errorMessage)
		// 失败分支合并持久化 output（批次 12 修复潜伏缺陷）：
		// agent 路径本就传 exit_code 输出、adapter 路径携带 error_kind/swept
		// 等失败侧簿记——原实现静默丢弃致审计信号丢失。nil 时不动既有值
		// （launch 期 vendor_execution 簿记不得被抹除）。
		if in.output != nil {
			merged := cloneMap(step.Output)
			if merged == nil {
				merged = map[string]any{}
			}
			for k, v := range in.output {
				merged[k] = v
			}
			step.Output = merged
		}
	}
	if err := s.steps.Update(ctx, step); err != nil {
		return false, wrapExecError(err, "update execution step result failed")
	}

	remaining := 0
	rollbackPhase := task.Status == domain.StatusRollbackRunning
	if allSteps, listErr := s.steps.ListByTaskID(ctx, task.ID); listErr == nil {
		remaining = countPhaseRemaining(allSteps, rollbackPhase)
	}
	orchestrating := in.success && remaining > 0
	task.UpdatedAt = now
	if orchestrating {
		task.DispatchStatus = domain.DispatchPending
	} else {
		task.FinishedAt = &now
		task.DispatchStatus = domain.DispatchDispatched
		task.ResultSummary = strings.TrimSpace(in.resultSummary)
		if rollbackPhase {
			// 回滚相位终态：全成功 rolled_back；任一失败 rollback_failed（人工介入语义）。
			if in.success {
				task.Status = domain.StatusRolledBack
			} else {
				task.Status = domain.StatusRollbackFailed
				task.ErrorMessage = step.ErrorMessage
			}
		} else if in.success {
			task.Status = domain.StatusSuccess
		} else {
			task.Status = domain.StatusFailed
			task.ErrorMessage = step.ErrorMessage
		}
	}
	if err := s.tasks.Update(ctx, task); err != nil {
		return false, wrapExecError(err, "update execution task result failed")
	}

	if !orchestrating {
		writebackInspectionResult(ctx, s.inspectionWriter, task)
		notifyExecutionFinished(ctx, s.finishHook, task)
		if task.SourceType == domain.SourceAlert && task.SourceID != "" {
			s.recordTimeline(ctx, "execution_finished", task.SourceID, task.ID, func() error {
				meta := map[string]any{
					"execution_id": task.ID,
					"status":       string(task.Status),
					"step_id":      step.ID,
				}
				for k, v := range in.timelineMeta {
					meta[k] = v
				}
				return s.timelineWriter.RecordExecutionFinished(ctx, task.SourceID, Actor{UserID: in.actorLabel}, task.ID, meta)
			})
		}
	}
	return orchestrating, nil
}

// recordTimeline 告警时间线 best-effort 回写：失败仅记 warn，不影响主流程。
func (s *DispatchService) recordTimeline(ctx context.Context, eventType, alertID, taskID string, record func() error) {
	if s == nil || s.timelineWriter == nil {
		return
	}
	if err := record(); err != nil {
		logger.From(ctx).Warn("execution timeline write failed",
			logger.String("event_type", eventType),
			logger.String("task_id", taskID),
			logger.String("alert_id", alertID),
			logger.Error(err),
		)
	}
}

func (s *DispatchService) ListLogs(ctx context.Context, taskID, stepID string) ([]LogEntryDTO, error) {
	if s == nil || s.logs == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "dispatch service is not enabled")
	}
	rows, err := s.logs.ListByTaskStep(ctx, taskID, stepID)
	if err != nil {
		return nil, wrapExecError(err, "list execution logs failed")
	}
	out := make([]LogEntryDTO, 0, len(rows))
	for _, row := range rows {
		out = append(out, LogEntryDTO{
			LogID: row.LogID, Stream: row.Stream, Sequence: row.Sequence,
			Content: row.Content, Truncated: row.Truncated, Redacted: row.Redacted,
			ObservedAt: row.ObservedAt.Unix(),
		})
	}
	return out, nil
}

// StreamLogs 以轮询游标循环推送任务步骤日志增量（W2a）。
// 无 DB 通知机制，1s 间隔重查 sequence 游标后的新行；任务到达终态
// （success/failed/cancelled）且日志排空后返回。ctx 取消（客户端断开）
// 即刻退出。emit 串行调用，写错误终止流。
func (s *DispatchService) StreamLogs(ctx context.Context, taskID, stepID string, emit func(LogEntryDTO) error) error {
	if s == nil || s.logs == nil {
		return apperr.New(apperr.CodeUnavailable, "dispatch service is not enabled")
	}
	cursor := -1
	for {
		rows, err := s.logs.ListByTaskStep(ctx, taskID, stepID)
		if err != nil {
			return wrapExecError(err, "stream execution logs failed")
		}
		for _, row := range rows {
			if row.Sequence <= cursor {
				continue
			}
			cursor = row.Sequence
			if err := emit(LogEntryDTO{
				LogID: row.LogID, Stream: row.Stream, Sequence: row.Sequence,
				Content: row.Content, Truncated: row.Truncated, Redacted: row.Redacted,
				ObservedAt: row.ObservedAt.Unix(),
			}); err != nil {
				return err
			}
		}
		// 终态排空检测：任务终态且本轮无新增行即收尾——
		// agent 日志在任务终态前完成上报（AppendLog 先于终态回写）。
		terminal := false
		if task, err := s.tasks.GetByID(ctx, taskID); err == nil && task != nil {
			switch task.Status {
			case domain.StatusSuccess, domain.StatusFailed, domain.StatusCancelled,
				domain.StatusRolledBack, domain.StatusRollbackFailed:
				terminal = true
			}
		}
		if terminal {
			return nil
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(time.Second):
		}
	}
}

type LogEntryDTO struct {
	LogID      string `json:"log_id"`
	Stream     string `json:"stream"`
	Sequence   int    `json:"sequence"`
	Content    string `json:"content"`
	Truncated  bool   `json:"truncated"`
	Redacted   bool   `json:"redacted"`
	ObservedAt int64  `json:"observed_at"`
}

func (s *DispatchService) validateLease(ctx context.Context, agent *domain.ExecutionAgent, taskID, leaseID, stepID string) (*domain.ExecutionLease, domain.Step, error) {
	if strings.TrimSpace(agent.AgentID) == "" {
		return nil, domain.Step{}, apperr.New(apperr.CodeUnauthenticated, "missing agent identity")
	}
	lease, err := s.leases.GetByID(ctx, leaseID)
	if err != nil {
		return nil, domain.Step{}, wrapExecError(err, "load execution lease failed")
	}
	if lease.AgentID != agent.AgentID || lease.TaskID != taskID {
		return nil, domain.Step{}, apperr.New(apperr.CodePermissionDenied, "lease does not belong to agent")
	}
	if lease.Status != domain.LeaseActive || s.now().After(lease.ExpiresAt) {
		return nil, domain.Step{}, apperr.New(apperr.CodeFailedPrecondition, "execution lease is not active")
	}
	steps, err := s.steps.ListByTaskID(ctx, taskID)
	if err != nil {
		return nil, domain.Step{}, wrapExecError(err, "list execution steps failed")
	}
	for _, st := range steps {
		if st.ID == stepID {
			return lease, st, nil
		}
	}
	return nil, domain.Step{}, apperr.New(apperr.CodeNotFound, "execution step not found")
}

func buildTaskDetail(ctx context.Context, tasks domain.TaskRepository, steps domain.StepRepository, taskID string) (*TaskDetailDTO, error) {
	task, err := tasks.GetByID(ctx, taskID)
	if err != nil {
		return nil, wrapExecError(err, "load execution task failed")
	}
	stepDTOs := []StepDTO{}
	if steps != nil {
		rows, listErr := steps.ListByTaskID(ctx, taskID)
		if listErr == nil {
			stepDTOs = make([]StepDTO, 0, len(rows))
			for _, st := range rows {
				stepDTOs = append(stepDTOs, ToStepDTO(st))
			}
		}
	}
	return &TaskDetailDTO{Task: ToTaskDTO(*task), Steps: stepDTOs}, nil
}

// selectExecutableStep 相位感知选取下一个可执行步骤（批次 9 提取，agent lease 与
// cloudrun worker 共用）：回滚运行中仅调度 rollback 相位 pending 步骤，正向执行只取
// forward 步骤。fail-fast 遗留的 forward pending 步骤在回滚相位天然不可调度，
// 无需 skipped 状态（契约如实登记）。
func selectExecutableStep(steps []domain.Step, taskStatus domain.TaskStatus) (domain.Step, bool) {
	wantPhase := domain.StepPhaseForward
	if taskStatus == domain.StatusRollbackRunning {
		wantPhase = domain.StepPhaseRollback
	}
	for _, st := range steps {
		phase := st.Phase
		if phase == "" {
			phase = domain.StepPhaseForward
		}
		if st.Status == domain.StepPending && phase == wantPhase {
			return st, true
		}
	}
	return domain.Step{}, false
}

// countPhaseRemaining 统计当前相位剩余 pending/running 步骤数（批次 9 提取）：
// 回滚相位只统计 rollback 步骤剩余——fail-fast 遗留的 forward pending
// 不应让回滚永远"编排中"。
func countPhaseRemaining(steps []domain.Step, rollbackPhase bool) int {
	remaining := 0
	for _, st := range steps {
		phase := st.Phase
		if phase == "" {
			phase = domain.StepPhaseForward
		}
		if rollbackPhase && phase != domain.StepPhaseRollback {
			continue
		}
		if st.Status == domain.StepPending || st.Status == domain.StepRunning {
			remaining++
		}
	}
	return remaining
}
