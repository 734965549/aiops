package domain

import "testing"

// 生命周期决策矩阵（W5 ADR 指定验证：decay/冲突单测）。
// 决策是纯函数——矩阵覆盖证据强度×当前档位×冲突标志的全组合关键点。

func lifecycleValidation(strength string) WeavePipelineResult {
	return WeavePipelineResult{Strength: strength}
}

func TestDecideWeaveLifecycleUpgradePath(t *testing.T) {
	cases := []struct {
		name        string
		current     string
		strength    string
		wantTrans   string
		wantTarget  string
		wantReason  string
	}{
		{"hypothesis gains verified evidence", TrustT0, WeaveVerdictVerified, WeaveLifecycleUpgrade, TrustT3, ""},
		{"hypothesis gains indirect evidence", TrustT0, WeaveVerdictIndirect, WeaveLifecycleUpgrade, TrustT1, ""},
		{"inferred gains verified evidence", TrustT1, WeaveVerdictVerified, WeaveLifecycleUpgrade, TrustT3, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := DecideWeaveLifecycle(tc.current, lifecycleValidation(tc.strength), false)
			if got.Transition != tc.wantTrans || got.TargetTrust != tc.wantTarget || got.NegativeReason != tc.wantReason {
				t.Fatalf("got %+v want trans=%s target=%s reason=%q", got, tc.wantTrans, tc.wantTarget, tc.wantReason)
			}
		})
	}
}

func TestDecideWeaveLifecycleDowngradePath(t *testing.T) {
	cases := []struct {
		name       string
		current    string
		strength   string
		wantTarget string
	}{
		// 证据消失直接映射到证据当前支撑的档位——非逐级衰减（评审裁定：
		// 证据层已有瞬态平滑，档位层逐级延迟只会推迟真相）。
		{"verified loses all evidence drops to T0", TrustT3, WeaveVerdictNone, TrustT0},
		{"verified weakens to indirect drops to T1", TrustT3, WeaveVerdictIndirect, TrustT1},
		{"inferred loses evidence drops to T0", TrustT1, WeaveVerdictNone, TrustT0},
		// T2 不属于编织档位（产出只写 T0/T1/T3）；若异常数据出现 T2 编织边，
		// 证据只支撑 T1 时按证据映射降 T1——证据不支撑的档位通胀被重验纠正。
		{"stray T2 corrected down to evidence-backed T1", TrustT2, WeaveVerdictIndirect, TrustT1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := DecideWeaveLifecycle(tc.current, lifecycleValidation(tc.strength), false)
			if got.Transition != WeaveLifecycleDowngrade {
				t.Fatalf("transition = %s want downgrade", got.Transition)
			}
			if got.TargetTrust != tc.wantTarget {
				t.Fatalf("target = %s want %s", got.TargetTrust, tc.wantTarget)
			}
			if got.NegativeReason != ResolutionReasonWeaveEvidenceLost {
				t.Fatalf("negative reason = %q want evidence_lost", got.NegativeReason)
			}
		})
	}
}

func TestDecideWeaveLifecycleStableStates(t *testing.T) {
	cases := []struct {
		name     string
		current  string
		strength string
	}{
		{"verified with verified evidence stable", TrustT3, WeaveVerdictVerified},
		{"inferred with indirect evidence stable", TrustT1, WeaveVerdictIndirect},
		{"hypothesis without evidence stable", TrustT0, WeaveVerdictNone},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := DecideWeaveLifecycle(tc.current, lifecycleValidation(tc.strength), false)
			if got.Transition != WeaveLifecycleNone {
				t.Fatalf("transition = %s want none", got.Transition)
			}
			if got.NegativeReason != "" {
				t.Fatalf("stable state should not produce negative sample, got %q", got.NegativeReason)
			}
		})
	}
}

func TestDecideWeaveLifecycleConflictYieldDominates(t *testing.T) {
	// 冲突让步优先于证据评估：即使自身字段匹配证据仍然命中，
	// 反向权威边的方向矛盾即证伪——manual/cloud_sync 权威更高（ADR §3.2）。
	got := DecideWeaveLifecycle(TrustT3, lifecycleValidation(WeaveVerdictVerified), true)
	if got.Transition != WeaveLifecycleConflictYield {
		t.Fatalf("transition = %s want conflict_yield", got.Transition)
	}
	if got.TargetTrust != TrustT0 {
		t.Fatalf("target = %s want T0", got.TargetTrust)
	}
	if got.NegativeReason != ResolutionReasonWeaveConflictYield {
		t.Fatalf("negative reason = %q want conflict_yield", got.NegativeReason)
	}
}

func TestDecideWeaveLifecycleConflictOnT0NoTransition(t *testing.T) {
	// 已 T0 的边被冲突：无实际换档 → none 且无负样本（稳态不重复计数——
	// occurrence_count 保持"真实降档事件次数"语义可解读）。
	got := DecideWeaveLifecycle(TrustT0, lifecycleValidation(WeaveVerdictNone), true)
	if got.Transition != WeaveLifecycleNone {
		t.Fatalf("transition = %s want none for already-bottom edge", got.Transition)
	}
	if got.NegativeReason != "" {
		t.Fatalf("no-transition conflict should not write negative sample")
	}
}

func TestDecideWeaveLifecycleInvalidCurrentTrustNormalized(t *testing.T) {
	// 损坏/空信任级按 T0 归一不虚高——证据命中只能升档，无证据保持 T0。
	got := DecideWeaveLifecycle("", lifecycleValidation(WeaveVerdictNone), false)
	if got.Transition != WeaveLifecycleNone || got.TargetTrust != TrustT0 {
		t.Fatalf("empty trust with no evidence: got %+v want none/T0", got)
	}
	got = DecideWeaveLifecycle("T9", lifecycleValidation(WeaveVerdictVerified), false)
	if got.Transition != WeaveLifecycleUpgrade || got.TargetTrust != TrustT3 {
		t.Fatalf("corrupt trust with verified evidence: got %+v want upgrade/T3", got)
	}
}

func TestIsReverseConflictAuthorityMatrix(t *testing.T) {
	cases := []struct {
		level string
		want  bool
	}{
		{TrustT4, true},  // 人工确认——最高权威
		{TrustT3, true},  // 基础设施观测——确定性事实
		{TrustT2, false}, // 名称互证——不构成方向裁决权
		{TrustT1, false}, // 单源自报——线索级
		{TrustT0, false}, // 纯推断
		{"", false},      // 非法值无裁决权
		{"garbage", false},
	}
	for _, tc := range cases {
		if got := IsReverseConflictAuthority(tc.level); got != tc.want {
			t.Fatalf("IsReverseConflictAuthority(%q) = %v want %v", tc.level, got, tc.want)
		}
	}
}

func TestWeaveEvidenceTrustMapping(t *testing.T) {
	// 与产出定级同一映射——产出/重验口径一致性的事实源钉扎。
	if got := WeaveEvidenceTrust(WeaveVerdictVerified); got != TrustT3 {
		t.Fatalf("verified → %s want T3", got)
	}
	if got := WeaveEvidenceTrust(WeaveVerdictIndirect); got != TrustT1 {
		t.Fatalf("indirect → %s want T1", got)
	}
	if got := WeaveEvidenceTrust(WeaveVerdictNone); got != TrustT0 {
		t.Fatalf("none → %s want T0", got)
	}
}
