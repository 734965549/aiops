package application

import (
	"strings"
	"testing"

	"github.com/734965549/aiops/internal/ai/domain"
)

func trustWordingFixture(level string) *chatContextData {
	return withEvidenceEnvelopes(&chatContextData{
		Postgres: &PostgresEvidenceResult{
			Status: EvidenceStatusOK, EvidenceID: "ev-trust-fixture",
			ApplicationLogEvidence: &ApplicationLogEvidenceResult{
				Query: &ApplicationLogQueryContext{
					ServiceCandidates:          []string{"jgcloud-usage"},
					ServiceCandidateTrustLevels: map[string]string{"jgcloud-usage": level},
				},
			},
		},
	})
}

func TestTrustWordingGuardFlagsDeterministicAttribution(t *testing.T) {
	data := trustWordingFixture("T1")
	answer := ChatAnswer{
		Summary:         "连接堆积由应用 jgcloud-usage 导致，建议扩容。",
		Recommendations: []string{"请 jgcloud-usage 负责团队排查长事务"},
	}
	result := &answerValidation{}
	validateTrustWording(&answer, data, result)
	if result.TrustWordingViolations == 0 {
		t.Fatalf("deterministic attribution on T1 name must be flagged: %+v", result)
	}
	if len(answer.Uncertainties) == 0 || !strings.Contains(answer.Uncertainties[len(answer.Uncertainties)-1], "待确认线索") {
		t.Fatalf("uncertainty note must be appended: %+v", answer.Uncertainties)
	}
	if len(result.TrustWordingNames) == 0 || result.TrustWordingNames[0] != "jgcloud-usage:T1" {
		t.Fatalf("audit names must record name:level: %+v", result.TrustWordingNames)
	}
}

func TestTrustWordingGuardAllowsVerifiedLevel(t *testing.T) {
	data := trustWordingFixture("T3")
	answer := ChatAnswer{Summary: "应用 jgcloud-usage 导致连接堆积"}
	result := &answerValidation{}
	validateTrustWording(&answer, data, result)
	if result.TrustWordingViolations != 0 || len(answer.Uncertainties) != 0 {
		t.Fatalf("T3 candidate must not be flagged: %+v %+v", result, answer.Uncertainties)
	}
}

func TestTrustWordingGuardAllowsNeutralMention(t *testing.T) {
	data := trustWordingFixture("T2")
	answer := ChatAnswer{Summary: "候选服务 jgcloud-usage 的日志中没有错误记录"}
	result := &answerValidation{}
	validateTrustWording(&answer, data, result)
	if result.TrustWordingViolations != 0 {
		t.Fatalf("neutral mention without ownership wording must not be flagged: %+v", result)
	}
}

func TestTrustWordingGuardNoTrustContext(t *testing.T) {
	answer := ChatAnswer{Summary: "应用 jgcloud-usage 导致连接堆积"}
	result := &answerValidation{}
	validateTrustWording(&answer, &chatContextData{}, result)
	if result.TrustWordingViolations != 0 {
		t.Fatalf("without trust context nothing can be flagged: %+v", result)
	}
}

func TestTrustWordingGuardIsIdempotent(t *testing.T) {
	data := trustWordingFixture("T1")
	answer := ChatAnswer{Summary: "jgcloud-usage 导致堆积"}
	validateTrustWording(&answer, data, &answerValidation{})
	first := len(answer.Uncertainties)
	validateTrustWording(&answer, data, &answerValidation{})
	if len(answer.Uncertainties) != first {
		t.Fatalf("uncertainty note must not duplicate: %+v", answer.Uncertainties)
	}
}

func TestFinalizeAnswerTrustWordingMerged(t *testing.T) {
	// 批次 4.2 重接线：护栏自 legacy 重试链迁入 finalizeAnswer 共享收尾——
	// 违规计数与名称必须随 validation 元数据持久化（真实路径断言）。
	svc, repo, _, _, _, _ := newChatTestService(t)
	seedChatSession(t, repo, "u-1", domain.SessionContext{})
	session, err := repo.Get(nil, "s-1")
	if err != nil {
		t.Fatalf("load session: %v", err)
	}
	data := trustWordingFixture("T1")
	gen := &chatGeneration{
		Answer: ChatAnswer{Summary: "连接堆积由应用 jgcloud-usage 导致"},
		Status: chatStatusOK, ProviderID: "provider-1",
	}
	svc.finalizeAnswer(t.Context(), "u-1", session, "m-1", data, gen)
	if gen.Validation == nil {
		t.Fatal("validation payload must exist after finalize")
	}
	violations, ok := gen.Validation["trust_wording_violations"].(int)
	if !ok || violations == 0 {
		t.Fatalf("trust violations must merge into validation payload: %+v", gen.Validation)
	}
	if len(gen.Answer.Uncertainties) == 0 || !strings.Contains(gen.Answer.Uncertainties[len(gen.Answer.Uncertainties)-1], "待确认线索") {
		t.Fatalf("uncertainty note must be appended: %+v", gen.Answer.Uncertainties)
	}
}
