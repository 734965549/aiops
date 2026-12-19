package domain

// 编织边生命周期决策（adr-huawei-native-first-sync W5）——纯函数，不读时钟不做 IO。
//
// 设计要点（评审裁定）：
//  1. 直接映射而非逐级衰减：每轮重验的输出是当前证据强度的事实陈述，
//     目标档位=证据当前支撑的档位。证据层（候选 proposed/expired 的数日宽限）
//     已提供瞬态平滑，档位层再做逐级延迟只会推迟真相。
//  2. 冲突让步优先于证据评估：同对反向 ≥T3 权威边存在时，无论自身证据多强，
//     目标档位都是 T0——manual/cloud_sync 权威更高，方向矛盾即证伪。
//  3. 负样本只在真实换档时写：稳态重复检测（已 T0 的边仍被冲突）不重复计数，
//     occurrence_count 因此保持"实际降档事件次数"语义可解读。

const (
	// WeaveLifecycleNone 档位不变。
	WeaveLifecycleNone = "none"
	// WeaveLifecycleUpgrade 证据增强升档（hypothesis 获证据可升 verified——重验证正反馈）。
	WeaveLifecycleUpgrade = "upgrade"
	// WeaveLifecycleDowngrade 证据支撑减弱降档。
	WeaveLifecycleDowngrade = "downgrade"
	// WeaveLifecycleConflictYield 被同对反向权威边证伪，让步降至 T0。
	WeaveLifecycleConflictYield = "conflict_yield"
)

// WeaveLifecycleDecision 一轮重验的决策输出。
type WeaveLifecycleDecision struct {
	Transition string
	// TargetTrust 目标 trust_level（T0/T1/T3 之一）；none 时等于当前级别归一值。
	TargetTrust string
	// NegativeReason 负样本原因码（domain.ResolutionReasonWeave*）；升级/不变为空。
	NegativeReason string
}

// WeaveEvidenceTrust 验证强度映射证据支撑的 trust_level——与编织产出定级同一映射，
// 保证"产出定级"与"重验定级"口径一致（同一个真相源）。
func WeaveEvidenceTrust(strength string) string {
	switch strength {
	case WeaveVerdictVerified:
		return TrustT3
	case WeaveVerdictIndirect:
		return TrustT1
	default:
		return TrustT0
	}
}

// DecideWeaveLifecycle 纯决策：当前信任级 + 重验结论 + 是否被反向权威边证伪 → 转换类别与目标级别。
//
// reverseConflict 由调用方装配：同 (source,target,type) 反向边存在且 trust ≥T3。
// currentTrust 非法/空按 T0 归一（不虚高——与编织兜底一致）。
func DecideWeaveLifecycle(currentTrust string, validation WeavePipelineResult, reverseConflict bool) WeaveLifecycleDecision {
	current := normalizeLifecycleTrust(currentTrust)
	target := WeaveEvidenceTrust(validation.Strength)
	if reverseConflict {
		target = TrustT0
	}
	currentRank, _ := trustRank(current)
	targetRank, _ := trustRank(target)
	switch {
	case targetRank < currentRank:
		transition := WeaveLifecycleDowngrade
		reason := ResolutionReasonWeaveEvidenceLost
		if reverseConflict {
			transition = WeaveLifecycleConflictYield
			reason = ResolutionReasonWeaveConflictYield
		}
		return WeaveLifecycleDecision{Transition: transition, TargetTrust: target, NegativeReason: reason}
	case targetRank > currentRank:
		return WeaveLifecycleDecision{Transition: WeaveLifecycleUpgrade, TargetTrust: target}
	default:
		return WeaveLifecycleDecision{Transition: WeaveLifecycleNone, TargetTrust: target}
	}
}

// IsReverseConflictAuthority 判定反向边是否具有证伪权威（≥T3——manual T4、云同步/精确证据 T3）。
// inferred/hypothesis 级别的反向猜测不构成证伪——低信任对低信任不产生裁决权。
func IsReverseConflictAuthority(trustLevel string) bool {
	rank, ok := trustRank(trustLevel)
	if !ok {
		return false
	}
	t3, _ := trustRank(TrustT3)
	return rank >= t3
}

func normalizeLifecycleTrust(level string) string {
	if _, ok := trustRank(level); ok {
		return level
	}
	return TrustT0
}
