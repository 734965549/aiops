package application

import (
	"testing"

	"github.com/734965549/aiops/internal/execution/domain"
)

func TestSuccessfulPhaseSummaryCountsOnlyCurrentPhase(t *testing.T) {
	got := successfulPhaseSummary([]domain.Step{
		{ID: "a", Status: domain.StepSuccess},
		{ID: "b", Status: domain.StepSkipped, Phase: domain.StepPhaseForward},
		{ID: "c", Status: domain.StepFailed, ContinueOnFail: true, Phase: domain.StepPhaseForward},
		{ID: "rollback", Status: domain.StepSuccess, Phase: domain.StepPhaseRollback},
	}, domain.StepPhaseForward)
	if got != "步骤统计：成功 1，跳过 1" {
		t.Fatalf("unexpected phase summary: %q", got)
	}
}

func TestSuccessfulPhaseSummaryOmitsZeroSkipped(t *testing.T) {
	got := successfulPhaseSummary([]domain.Step{
		{ID: "a", Status: domain.StepSuccess, Phase: domain.StepPhaseForward},
		{ID: "b", Status: domain.StepFailed, ContinueOnFail: true, Phase: domain.StepPhaseForward},
	}, domain.StepPhaseForward)
	if got != "步骤统计：成功 1" {
		t.Fatalf("unexpected phase summary: %q", got)
	}
}
