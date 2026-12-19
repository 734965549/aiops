package domain

import "testing"

func TestTrustLevelForWeaveTierMapping(t *testing.T) {
	// 映射必须与 adr-huawei-native-first-sync §3.2 及契约文档化口径一致：
	// verified→T3 / inferred→T1 / hypothesis→T0，且序关系与信任级语义同构。
	cases := []struct {
		tier  string
		want  string
		valid bool
	}{
		{WeaveTierVerified, TrustT3, true},
		{WeaveTierInferred, TrustT1, true},
		{WeaveTierHypothesis, TrustT0, true},
		{"", "", false},
		{"unknown", "", false},
		{"VERIFIED", "", false}, // 大小写敏感，与项目枚举风格一致
	}
	for _, tc := range cases {
		got, ok := TrustLevelForWeaveTier(tc.tier)
		if ok != tc.valid || got != tc.want {
			t.Fatalf("tier %q: got (%q,%v), want (%q,%v)", tc.tier, got, ok, tc.want, tc.valid)
		}
	}
	if !IsWeaveTier(WeaveTierVerified) || IsWeaveTier("bogus") {
		t.Fatal("IsWeaveTier mismatch")
	}
}

func TestWeaveTierOrderingMatchesTrustRank(t *testing.T) {
	// 消费门禁依赖序关系同构：hypothesis < inferred < verified
	// 必须与 trustRank(T0) < trustRank(T1) < trustRank(T3) 一致。
	levels := []string{}
	for _, tier := range []string{WeaveTierHypothesis, WeaveTierInferred, WeaveTierVerified} {
		level, ok := TrustLevelForWeaveTier(tier)
		if !ok {
			t.Fatalf("tier %q unmappable", tier)
		}
		levels = append(levels, level)
	}
	if !TrustAtLeast(levels[1], levels[0]) || !TrustAtLeast(levels[2], levels[1]) {
		t.Fatalf("ordering broken: %v", levels)
	}
	if TrustAtLeast(levels[0], levels[1]) || TrustAtLeast(levels[1], levels[2]) {
		t.Fatalf("reverse ordering should not hold: %v", levels)
	}
	// 执行/自动化门禁（≥T3）必须恰好覆盖 verified 档且排除 inferred/hypothesis。
	if !TrustAtLeast(levels[2], TrustT3) {
		t.Fatal("verified tier must pass the T3 execution gate")
	}
	if TrustAtLeast(levels[1], TrustT3) || TrustAtLeast(levels[0], TrustT3) {
		t.Fatal("inferred/hypothesis must not pass the T3 execution gate")
	}
}

func TestDefaultTrustForRelationOriginAIWeave(t *testing.T) {
	// 编织边缺省按纯推断兜底（T0），验证器命中后由编织流程显式升级，不得虚高。
	if got := DefaultTrustForRelationOrigin(RelationOriginAIWeave); got != TrustT0 {
		t.Fatalf("ai_weave default trust = %q, want T0", got)
	}
	// 既有渠道默认值不得被影响。
	if got := DefaultTrustForRelationOrigin(RelationOriginCloudSync); got != TrustT3 {
		t.Fatalf("cloud_sync default = %q, want T3", got)
	}
	if got := DefaultTrustForRelationOrigin(RelationOriginManual); got != TrustT4 {
		t.Fatalf("manual default = %q, want T4", got)
	}
	if got := DefaultTrustForRelationOrigin(RelationOriginAIAuto); got != TrustT1 {
		t.Fatalf("ai_auto default = %q, want T1", got)
	}
}

func TestIsValidWeaveConfidence(t *testing.T) {
	valid := []float64{0, 0.5, 1, 0.001, 0.999}
	for _, v := range valid {
		if !IsValidWeaveConfidence(v) {
			t.Fatalf("confidence %v should be valid", v)
		}
	}
	invalid := []float64{-0.001, 1.001, 2, -1}
	for _, v := range invalid {
		if IsValidWeaveConfidence(v) {
			t.Fatalf("confidence %v should be invalid", v)
		}
	}
}
