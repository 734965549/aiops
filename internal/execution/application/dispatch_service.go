package application

import (
	"context"
	"fmt"
	"strings"
	"sync"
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
	// leaseMaxLifetime 批次 J3：租约自 created_at 起算的最大生存期（续租上限），默认 24h。
	leaseMaxLifetime time.Duration
	now              func() time.Time
	// inspectionWriter 为可选的巡检建议回写端口；nil 时跳过回写。
	inspectionWriter InspectionResultWriter
	// finishHook 为可选的执行终态事件出口（通知订阅等）；nil 时跳过。
	finishHook ExecutionFinishHook
	// timelineWriter 为可选的告警时间线回写端口；nil 时跳过。
	timelineWriter AlertTimelineWriter
	// taskMu 任务级条纹互斥（批次 13 DAG 并行化）——并行分支同时落账时
	// 串行化 settle 临界区，保证终态推导基于一致快照且终态钩子 exactly-once。
	// 固定 64 槽哈希分条：内存有界，同任务串行、跨任务并行。
	taskMu [64]sync.Mutex
}

// lockTask 取任务分条锁——所有步骤落账/租约簿记的同一任务写串行点。
func (s *DispatchService) lockTask(taskID string) *sync.Mutex {
	h := 0
	for _, c := range []byte(taskID) {
		h = (h*31 + int(c)) & 0x7fffffff
	}
	return &s.taskMu[h%len(s.taskMu)]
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
		leaseTTL: time.Duration(leaseTTLSeconds) * time.Second, leaseMaxLifetime: 24 * time.Hour, now: time.Now,
	}
}

// SetLeaseMaxLifetime 装配层注入租约最大生存期（批次 J3）；<=0 保持默认 24h。
func (s *DispatchService) SetLeaseMaxLifetime(d time.Duration) {
	if s == nil || d <= 0 {
		return
	}
	s.leaseMaxLifetime = d
}

type LeaseTaskResult struct {
	LeaseID string `json:"lease_id,omitempty"`
	TaskID  string `json:"task_id,omitempty"`
	StepID  string `json:"step_id,omitempty"`
	// ExpiresAt/LeaseTTLSeconds 批次 J3 下发，agent 据此安排续租节奏；旧 agent 忽略不影响兼容。
	ExpiresAt       int64         `json:"expires_at,omitempty"`
	LeaseTTLSeconds int           `json:"lease_ttl_seconds,omitempty"`
	Command         *LeaseCommand `json:"command,omitempty"`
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

// Lease agent 租约派发（批次 13 DAG 并行化重写）。
// 步骤驱动发现+依赖门控+CAS 认领的三层语义：
//   - 发现：存在本介体 pending 步骤的可调度任务集（跨介体任务并行分支各自可发现）；
//   - 门控：domain.ExecutableSteps 依赖满足+fail-fast 门+相位隔离；
//   - 认领：MarkRunningCAS pending→running 是并行去重唯一命门——
//     lease 行先于 CAS 插入，竞争失败时将 lease 补偿释放（叶子数据无残渣风险），
//     步骤状态绝不出现"running 无 lease"的不可追踪窗口。
func (s *DispatchService) Lease(ctx context.Context, agent *domain.ExecutionAgent) (*LeaseTaskResult, error) {
	if s == nil || s.tasks == nil || agent == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "dispatch service is not enabled")
	}
	if !agent.Status.CanLease() || agent.Disabled {
		return nil, apperr.New(apperr.CodeFailedPrecondition, "execution agent is not available")
	}
	candidates, err := s.tasks.FindTasksWithStepsOnMedium(ctx, agent.MediumID, domain.StepPending, 20)
	if err != nil {
		return nil, wrapExecError(err, "find dispatchable task failed")
	}
	for i := range candidates {
		result, claimed, lerr := s.tryLeaseExecutableStep(ctx, agent, &candidates[i])
		if lerr != nil {
			return nil, lerr
		}
		if claimed {
			return result, nil
		}
	}
	return &LeaseTaskResult{}, nil
}

// tryLeaseExecutableStep 单任务内尝试认领一个本介体可执行步骤。
// 返回 claimed=false 表示无可认领步骤（全部被他介体/他 worker 持有或依赖未满足）。
func (s *DispatchService) tryLeaseExecutableStep(ctx context.Context, agent *domain.ExecutionAgent, task *domain.Task) (*LeaseTaskResult, bool, error) {
	// 状态在发现查询与处理之间可能漂移——belt-and-braces 复核。
	if !domain.CanExecute(task.Status) && task.Status != domain.StatusRunning &&
		task.Status != domain.StatusRollbackRunning {
		return nil, false, nil
	}
	steps, err := s.steps.ListByTaskID(ctx, task.ID)
	if err != nil {
		return nil, false, wrapExecError(err, "list execution steps failed")
	}
	phase := taskStepPhase(task)
	// 批次 L5f：并发度已满的任务在快照级直接跳过，避免 agent 每次轮询都预插+补偿释放 lease 行；
	// 并发竞争下的原子兜底在 claimStep（带上限 CAS）。
	for _, step := range domain.ExecutableStepsWithin(steps, phase, task.MaxParallel) {
		if step.MediumID != agent.MediumID {
			continue
		}
		result, claimed, cerr := s.claimStepForAgent(ctx, agent, task, step)
		if cerr != nil {
			return nil, false, cerr
		}
		if claimed {
			return result, true, nil
		}
	}
	return nil, false, nil
}

// claimStepForAgent 认领单步骤的完整簿记：只读准备（spec/argv）→ lease 预插 →
// CAS 认领（失败补偿释放 lease）→ 任务级簿记（首次启动流转/信息字段）→ 审计时间线。
func (s *DispatchService) claimStepForAgent(ctx context.Context, agent *domain.ExecutionAgent, task *domain.Task, step domain.Step) (*LeaseTaskResult, bool, error) {
	// 批次 13：任务级互斥——CAS 认领与任务簿记同临界区，
	// 与并行 settle 的终态写互斥（防止簿记覆盖终态行的撕裂窗口）。
	mu := s.lockTask(task.ID)
	mu.Lock()
	defer mu.Unlock()
	spec, err := loadEnabledCommandSpec(ctx, s.specs, step.CommandSpecID)
	if err != nil {
		return nil, false, wrapExecError(err, "load command spec failed")
	}
	argv, err := BuildCommandArgv(step.CommandTemplate, step.Arguments)
	if err != nil {
		return nil, false, err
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
		return nil, false, wrapExecError(err, "create execution lease failed")
	}
	claimed, err := claimStep(ctx, s.steps, task, step.ID, now)
	if err != nil {
		return nil, false, wrapExecError(err, "claim execution step failed")
	}
	if !claimed {
		// 竞争落败（他 agent/worker 先认领，或并发度已满）——补偿释放预插 lease，调用方继续尝试下一步。
		lease.Status = domain.LeaseReleased
		lease.ReleasedAt = &now
		lease.UpdatedAt = now
		_ = s.leases.Update(ctx, lease)
		return nil, false, nil
	}

	// rollback_running 本身即运行态（批次 8）——非首次启动，不做 pending_execute→running 流转。
	firstStart := task.Status != domain.StatusRunning && task.Status != domain.StatusRollbackRunning
	if firstStart {
		to, transErr := domain.TransitionExecute(task.Status)
		if transErr != nil {
			return nil, false, wrapExecError(transErr, "mark task leased failed")
		}
		task.Status = to
	}
	// dispatch_status/agent_id/lease_id 在 DAG 并行下为信息字段（批次 13）——
	// 多租约并行持有任务时记录最近一次，调度正确性不依赖其值。
	task.DispatchStatus = domain.DispatchLeased
	task.AgentID = agent.AgentID
	task.LeaseID = leaseID
	if task.StartedAt == nil {
		task.StartedAt = &now
	}
	task.UpdatedAt = now
	if err := s.tasks.Update(ctx, task); err != nil {
		return nil, false, wrapExecError(err, "mark task leased failed")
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
		ExpiresAt: lease.ExpiresAt.Unix(), LeaseTTLSeconds: int(s.leaseTTL.Seconds()),
		Command: &LeaseCommand{
			Argv: argv, TimeoutSeconds: spec.TimeoutSeconds, WorkingDir: step.WorkingDir, Env: map[string]any{},
		},
	}, true, nil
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
		Sequence: in.Sequence, Attempt: step.EffectiveAttempt(),
		Content: content, Truncated: in.Truncated, Redacted: redacted,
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
	// 批次 13：任务级互斥——并行分支同时落账时串行化，
	// 终态推导基于一致快照（drain 计数/失败门判定不撕裂），终态钩子 exactly-once。
	mu := s.lockTask(task.ID)
	mu.Lock()
	defer mu.Unlock()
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

	// 批次 13 drain 语义重写：终态不由本步骤成败直接推导，而由相位全景推导——
	// 并行分支在途时单步失败不立即终态化（drain 其在途兄弟），
	// 全部在途落账且无新增可执行（依赖门+fail-fast 门双重封锁）后才终态。
	rollbackPhase := task.Status == domain.StatusRollbackRunning
	phase := taskStepPhase(task)
	terminal := false
	allSuccess := false
	var allSteps []domain.Step
	if steps, listErr := s.steps.ListByTaskID(ctx, task.ID); listErr == nil {
		// 批次 L5e：条件跳过必须先于终态推导落账（级联跳过可能使相位就此收尾）；
		// 落账失败整体失败而不吞——调度门对条件步骤 fail-closed，重试落账会重新推导补齐。
		steps, skipErr := s.persistConditionSkips(ctx, task, steps, phase)
		if skipErr != nil {
			return false, skipErr
		}
		allSteps = steps
		terminal, allSuccess = domain.PhaseTerminalState(steps, phase)
	} else {
		// 步骤列表读取失败——保守不终态化（orchestrating），下次落账再评。
		terminal = false
	}
	orchestrating := !terminal
	task.UpdatedAt = now
	if orchestrating {
		task.DispatchStatus = domain.DispatchPending
	} else {
		task.FinishedAt = &now
		task.DispatchStatus = domain.DispatchDispatched
		task.ResultSummary = strings.TrimSpace(in.resultSummary)
		// 失败文案取相位内首个未容忍的失败步骤——drain 场景下落账步骤可能并非失败源；
		// 被 continue_on_fail 容忍的失败不是任务失败源。
		failedMsg := step.ErrorMessage
		if !allSuccess {
			for _, st := range allSteps {
				if st.Phase == "" {
					st.Phase = domain.StepPhaseForward
				}
				if st.Phase == phase && st.Status == domain.StepFailed && !st.ContinueOnFail {
					failedMsg = st.ErrorMessage
					break
				}
			}
		}
		if tolerated := len(domain.ToleratedFailures(allSteps, phase)); allSuccess && tolerated > 0 {
			// 容忍的失败仍须如实呈现：任务判成功，但摘要与时间线带出容忍计数。
			task.ResultSummary = fmt.Sprintf("%s（%d 个步骤失败已按 continue_on_fail 容忍）", successfulPhaseSummary(allSteps, phase), tolerated)
			in.timelineMeta = mergeMeta(in.timelineMeta, map[string]any{"tolerated_failed_steps": tolerated})
		}
		if rollbackPhase {
			// 回滚相位终态：全成功 rolled_back；任一失败 rollback_failed（人工介入语义）。
			if allSuccess {
				task.Status = domain.StatusRolledBack
			} else {
				task.Status = domain.StatusRollbackFailed
				task.ErrorMessage = failedMsg
			}
		} else if allSuccess {
			task.Status = domain.StatusSuccess
		} else {
			task.Status = domain.StatusFailed
			task.ErrorMessage = failedMsg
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
		out = append(out, logEntryDTO(row))
	}
	return out, nil
}

func logEntryDTO(row domain.LogStreamEntry) LogEntryDTO {
	return LogEntryDTO{
		LogID: row.LogID, Stream: row.Stream, Sequence: row.Sequence, Attempt: max(row.Attempt, 1),
		Content: row.Content, Truncated: row.Truncated, Redacted: row.Redacted,
		ObservedAt: row.ObservedAt.Unix(),
	}
}

// StreamLogs 以轮询游标循环推送任务步骤日志增量（W2a）。
// 无 DB 通知机制，1s 间隔重查 sequence 游标后的新行；任务到达终态
// （success/failed/cancelled）且日志排空后返回。ctx 取消（客户端断开）
// 即刻退出。emit 串行调用，写错误终止流。
func (s *DispatchService) StreamLogs(ctx context.Context, taskID, stepID string, emit func(LogEntryDTO) error) error {
	if s == nil || s.logs == nil {
		return apperr.New(apperr.CodeUnavailable, "dispatch service is not enabled")
	}
	// 已推送集合按 log_id 去重（批次 L5d 修复）：此前以"sequence 单调游标"去重，
	// 但 sequence 是 per-stream 计数（stdout/stderr 各自从 1 起）且重试会开启新轮次——
	// 游标会静默丢弃后到的低序号行（如 stdout 已推到 10 后到达的 stderr 第 4 行、
	// 重试新轮次的前几行）。log_id 全局唯一，集合去重与序号语义无关。
	seen := map[string]struct{}{}
	for {
		rows, err := s.logs.ListByTaskStep(ctx, taskID, stepID)
		if err != nil {
			return wrapExecError(err, "stream execution logs failed")
		}
		for _, row := range rows {
			if _, dup := seen[row.LogID]; dup {
				continue
			}
			seen[row.LogID] = struct{}{}
			if err := emit(logEntryDTO(row)); err != nil {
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
	LogID    string `json:"log_id"`
	Stream   string `json:"stream"`
	Sequence int    `json:"sequence"`
	// Attempt 步骤执行轮次（批次 L5d）：重试后同一步骤的日志按轮次区分，历史轮次保留。
	Attempt    int    `json:"attempt"`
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
