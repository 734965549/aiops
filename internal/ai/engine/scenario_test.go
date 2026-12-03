package engine

import "testing"

type stubScenario struct {
	code  string
	score int
}

func (s stubScenario) Code() string                                     { return s.code }
func (s stubScenario) Match(DiagnosisSubject) int                       { return s.score }
func (s stubScenario) EvidencePlan(DiagnosisSubject) []EvidenceRequirement { return nil }
func (s stubScenario) DeriveFacts([]Evidence) []Fact                    { return nil }
func (s stubScenario) Classify([]Fact, []Evidence) *RootCause                       { return nil }
func (s stubScenario) Recommendations([]Fact, *RootCause, []Evidence) []RecommendationItem { return nil }
func (s stubScenario) PromptAppendix() string                           { return "" }

func resetRegistry(t *testing.T) {
	t.Helper()
	saved := defaultRegistry.scenarios
	defaultRegistry.scenarios = nil
	t.Cleanup(func() { defaultRegistry.scenarios = saved })
}

func TestSelectScenarioPicksHighestScore(t *testing.T) {
	resetRegistry(t)
	RegisterScenario(stubScenario{code: "generic", score: 10})
	RegisterScenario(stubScenario{code: "pglongtx", score: 80})
	if got := SelectScenario(DiagnosisSubject{}); got.Code() != "pglongtx" {
		t.Fatalf("highest score must win: %s", got.Code())
	}
}

func TestSelectScenarioZeroScoreNeverPicked(t *testing.T) {
	resetRegistry(t)
	RegisterScenario(stubScenario{code: "pglongtx", score: 0})
	RegisterScenario(stubScenario{code: "generic", score: 10})
	if got := SelectScenario(DiagnosisSubject{}); got.Code() != "generic" {
		t.Fatalf("zero score scenario must not be picked: %s", got.Code())
	}
}

func TestSelectScenarioAllZeroReturnsNil(t *testing.T) {
	resetRegistry(t)
	RegisterScenario(stubScenario{code: "pglongtx", score: 0})
	if got := SelectScenario(DiagnosisSubject{}); got != nil {
		t.Fatalf("all zero must return nil: %+v", got)
	}
}

func TestRegisterScenarioDuplicatePanics(t *testing.T) {
	resetRegistry(t)
	RegisterScenario(stubScenario{code: "generic", score: 10})
	defer func() {
		if recover() == nil {
			t.Fatal("duplicate registration must panic")
		}
	}()
	RegisterScenario(stubScenario{code: "generic", score: 20})
}
