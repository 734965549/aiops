package application

import (
	"fmt"

	"github.com/734965549/aiops/internal/execution/domain"
)

func successfulPhaseSummary(steps []domain.Step, phase domain.StepPhase) string {
	success, skipped := 0, 0
	for _, st := range steps {
		stepPhase := st.Phase
		if stepPhase == "" {
			stepPhase = domain.StepPhaseForward
		}
		if stepPhase != phase {
			continue
		}
		switch st.Status {
		case domain.StepSuccess:
			success++
		case domain.StepSkipped:
			skipped++
		}
	}
	if skipped > 0 {
		return fmt.Sprintf("步骤统计：成功 %d，跳过 %d", success, skipped)
	}
	return fmt.Sprintf("步骤统计：成功 %d", success)
}
