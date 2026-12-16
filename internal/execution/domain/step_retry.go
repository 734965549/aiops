package domain

import (
	"fmt"
	"time"
)

// step_retry.go 批次 L5d：失败步骤手动重试的领域规则（ops/execution-contract.md §3.5）。
//
// 语义：任务 failed（相位已 drain 到终态）后，操作者对某个未容忍的 failed 正向步骤
// 发起重试——步骤复位 pending（attempt+1，输出/错误/时间戳清空，历史轮次日志保留），
// 任务 failed→running 重新进入编排。重试授权（attempt>1 的 pending）豁免 fail-fast 门，
// 因此相位内并行分支同时失败时可逐个重试；其余步骤仍受门约束，直至相位内不再有未容忍失败。
// 这是状态机的"复活"边：刻意不放进 allowedTransitions（否则 CanExecute(failed) 为真，
// 会让 failed 任务被模拟执行/租约发现误认为可执行），由本文件的专用谓词守卫。

// CanRetryTask 任务是否处于允许重试步骤的状态：仅 failed（相位 drain 完毕的终态）。
func CanRetryTask(status TaskStatus) bool { return status == StatusFailed }

// EffectiveAttempt 步骤有效执行轮次（历史行 0 视同 1）。
func (s Step) EffectiveAttempt() int {
	if s.Attempt < 1 {
		return 1
	}
	return s.Attempt
}

// CanRetryStep 步骤是否可重试：正向相位、未容忍的 failed。
// 容忍的失败（continue_on_fail）不使任务失败，下游已按容忍语义推进，重试它无意义且会乱序。
func CanRetryStep(st Step) error {
	if stepPhase(st) != StepPhaseForward {
		return fmt.Errorf("only forward-phase steps can be retried")
	}
	if st.Status != StepFailed {
		return fmt.Errorf("step status %q cannot be retried (only failed)", st.Status)
	}
	if st.ContinueOnFail {
		return fmt.Errorf("step is declared continue_on_fail: its failure is tolerated and does not fail the task")
	}
	return nil
}

// ResetStepForRetry 返回复位后的步骤副本：pending、attempt+1、清空输出/错误/时间戳。
// 历史轮次的证据保留在日志流（按 attempt 区分）与审计 payload（上一轮错误摘要）。
func ResetStepForRetry(st Step, now time.Time) Step {
	st.Status = StepPending
	st.Attempt = st.EffectiveAttempt() + 1
	st.Output = map[string]any{}
	st.ErrorMessage = ""
	st.StartedAt = nil
	st.FinishedAt = nil
	st.UpdatedAt = now
	return st
}
