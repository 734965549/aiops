package application

import (
	"context"
	"testing"

	"github.com/734965549/aiops/internal/ai/domain"
)

// 回归：finalizeAnswer 必须合并而非覆盖生成内核的引擎元数据——
// 契约附录 C 承诺 engine/intent/scenario/tool_protocol 写入 answer.validation，
// 观察期按引擎维度对比降级率依赖该通道（曾因直接覆盖在生产丢弃）。
func TestFinalizeAnswerMergesEngineValidationMetadata(t *testing.T) {
	svc, _, _, _, _, _ := newChatTestService(t)
	session := &domain.Session{SessionID: "s-1"}
	data := &chatContextData{}
	gen := &chatGeneration{
		Answer: ChatAnswer{Summary: "结论"},
		Validation: map[string]any{
			"engine": "v2", "tool_protocol": "native", "intent": "refresh", "scenario": "hostsat",
		},
	}
	svc.finalizeAnswer(context.Background(), "u-1", session, "m-1", data, gen)
	if gen.Validation["engine"] != "v2" {
		t.Fatalf("engine metadata must survive finalize: %+v", gen.Validation)
	}
	if gen.Validation["scenario"] != "hostsat" || gen.Validation["intent"] != "refresh" {
		t.Fatalf("scenario/intent must survive finalize: %+v", gen.Validation)
	}
	if gen.Validation["status"] != "passed" {
		t.Fatalf("validation status must be computed: %+v", gen.Validation)
	}
}

func TestFinalizeAnswerTagsLegacyEngineByDefault(t *testing.T) {
	svc, _, _, _, _, _ := newChatTestService(t)
	session := &domain.Session{SessionID: "s-1"}
	data := &chatContextData{}
	gen := &chatGeneration{Answer: ChatAnswer{Summary: "结论"}}
	svc.finalizeAnswer(context.Background(), "u-1", session, "m-1", data, gen)
	if gen.Validation["engine"] != "legacy" {
		t.Fatalf("legacy path must be tagged explicitly: %+v", gen.Validation)
	}
	if gen.Validation["tool_protocol"] != "text" {
		t.Fatalf("legacy protocol must be tagged: %+v", gen.Validation)
	}
}
