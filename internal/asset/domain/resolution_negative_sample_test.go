package domain

import "testing"

// 负样本 kind/reason 校验契约（W5 扩展）：weave_edge kind 的合法性与边界。

func TestResolutionNegativeSampleValidateWeaveKind(t *testing.T) {
	valid := &ResolutionNegativeSample{
		Kind: ResolutionNegativeKindWeaveEdge, ReasonCode: ResolutionReasonWeaveConflictYield,
		ObservedKey: "a->b:depends_on",
	}
	if err := valid.Validate(); err != nil {
		t.Fatalf("weave_edge kind should validate: %v", err)
	}
	valid2 := &ResolutionNegativeSample{
		Kind: ResolutionNegativeKindWeaveEdge, ReasonCode: ResolutionReasonWeaveEvidenceLost,
		ObservedKey: "a->b:depends_on",
	}
	if err := valid2.Validate(); err != nil {
		t.Fatalf("evidence_lost reason should validate: %v", err)
	}
	// 既有 dependency kind 不受扩展影响。
	dep := &ResolutionNegativeSample{
		Kind: ResolutionNegativeKindDependency, ReasonCode: ResolutionReasonTargetResourceNotFound,
		ObservedKey: "x",
	}
	if err := dep.Validate(); err != nil {
		t.Fatalf("dependency kind should still validate: %v", err)
	}
	// 非法 kind 仍拒绝。
	bad := &ResolutionNegativeSample{Kind: "bogus", ReasonCode: ResolutionReasonWeaveConflictYield}
	if err := bad.Validate(); err == nil {
		t.Fatalf("bogus kind must be rejected")
	}
	// 非法 reason 仍拒绝。
	badReason := &ResolutionNegativeSample{Kind: ResolutionNegativeKindWeaveEdge, ReasonCode: "bogus_reason"}
	if err := badReason.Validate(); err == nil {
		t.Fatalf("bogus reason must be rejected")
	}
}
