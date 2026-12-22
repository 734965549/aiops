package domain

import "testing"

// 链式证据验证器矩阵：ECS 经 EIP 绑定带宽（EIP private_ip 精确命中 ECS 私网 IP +
// EIP bandwidth_id 精确命中带宽 cloud_resource_id）确定性背书 ECS→bandwidth depends_on。
func TestWeaveChainEvidenceValidatorMatrix(t *testing.T) {
	ecs := weaveCloudResource("r-ecs", "ecs", "ecs-001", map[string]string{"private_ip": "10.0.0.5"})
	bw := weaveCloudResource("r-bw", "bandwidth", "bw-001", nil)
	eip := weaveCloudResource("r-eip", "eip", "eip-001", map[string]string{
		"private_ip": "10.0.0.5", "bandwidth_id": "bw-001",
	})
	proposal := WeaveEdgeProposal{SourceResourceID: "r-ecs", TargetResourceID: "r-bw", RelationType: RelationDependsOn}

	hitInput := func(mutate func(src, tgt, bridge *Resource)) WeaveValidationContext {
		srcCopy := *ecs
		srcCopy.Labels = map[string]string{}
		for k, v := range ecs.Labels {
			srcCopy.Labels[k] = v
		}
		tgtCopy := *bw
		bridgeCopy := *eip
		bridgeCopy.Labels = map[string]string{}
		for k, v := range eip.Labels {
			bridgeCopy.Labels[k] = v
		}
		if mutate != nil {
			mutate(&srcCopy, &tgtCopy, &bridgeCopy)
		}
		return WeaveValidationContext{
			Proposal:         proposal,
			Source:           &srcCopy,
			Target:           &tgtCopy,
			RelatedResources: []Resource{bridgeCopy},
		}
	}

	t.Run("chain hit", func(t *testing.T) {
		verdict := WeaveChainEvidenceValidator{}.Check(hitInput(nil))
		if verdict.Strength != WeaveVerdictVerified || verdict.Reason != "eip private_ip+bandwidth_id chain match" {
			t.Fatalf("verdict = %+v, want verified chain match", verdict)
		}
	})
	t.Run("source first-class private ip matches", func(t *testing.T) {
		input := hitInput(func(src, _, _ *Resource) {
			src.Labels = nil
			src.PrivateIP = "10.0.0.5"
		})
		if verdict := (WeaveChainEvidenceValidator{}).Check(input); verdict.Strength != WeaveVerdictVerified {
			t.Fatalf("first-class private_ip should hit, got %+v", verdict)
		}
	})
	t.Run("multi ip source matches second", func(t *testing.T) {
		input := hitInput(func(src, _, _ *Resource) {
			src.Labels["private_ip"] = "192.168.1.9, 10.0.0.5"
		})
		if verdict := (WeaveChainEvidenceValidator{}).Check(input); verdict.Strength != WeaveVerdictVerified {
			t.Fatalf("multi-ip source should hit, got %+v", verdict)
		}
	})

	cases := []struct {
		name   string
		mutate func(src, tgt, bridge *Resource)
		reason string
	}{
		{"wrong relation type", nil, "no chain rule for relation type"},
		{"ip mismatch", func(_, _, bridge *Resource) { bridge.Labels["private_ip"] = "10.0.0.6" }, "no chain evidence"},
		{"bandwidth mismatch", func(_, _, bridge *Resource) { bridge.Labels["bandwidth_id"] = "bw-002" }, "no chain evidence"},
		{"stale eip ignored", func(_, _, bridge *Resource) { bridge.SyncStatus = SyncStatusStale }, "no chain evidence"},
		{"cross region eip ignored", func(_, _, bridge *Resource) { bridge.Region = "cn-east-3" }, "no chain evidence"},
		{"cross account eip ignored", func(_, _, bridge *Resource) { bridge.IntegrationAccountID = "acc-2" }, "no chain evidence"},
		{"stale source", func(src, _, _ *Resource) { src.SyncStatus = SyncStatusStale }, "endpoint stale"},
		{"stale target", func(_, tgt, _ *Resource) { tgt.SyncStatus = SyncStatusStale }, "endpoint stale"},
		{"target cloud id missing", func(_, tgt, _ *Resource) { tgt.CloudResourceID = "" }, "target cloud resource id missing"},
		{"source private ip missing", func(src, _, _ *Resource) { src.Labels["private_ip"] = "" }, "source private ip missing"},
		{"wrong source type", func(src, _, _ *Resource) { src.CloudResourceType = "eip" }, "no chain rule for resource types"},
		{"wrong target type", func(_, tgt, _ *Resource) { tgt.CloudResourceType = "ecs" }, "no chain rule for resource types"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			input := hitInput(tc.mutate)
			if tc.name == "wrong relation type" {
				input.Proposal.RelationType = RelationAttachedTo
			}
			verdict := WeaveChainEvidenceValidator{}.Check(input)
			if verdict.Strength != WeaveVerdictNone {
				t.Fatalf("strength = %q, want none", verdict.Strength)
			}
			if verdict.Reason != tc.reason {
				t.Fatalf("reason = %q, want %q", verdict.Reason, tc.reason)
			}
		})
	}
	t.Run("nil endpoints", func(t *testing.T) {
		input := WeaveValidationContext{Proposal: proposal, RelatedResources: []Resource{*eip}}
		if verdict := (WeaveChainEvidenceValidator{}).Check(input); verdict.Strength != WeaveVerdictNone || verdict.Reason != "endpoint resource missing" {
			t.Fatalf("nil endpoints verdict = %+v", verdict)
		}
	})
	t.Run("cross account or region endpoints", func(t *testing.T) {
		input := hitInput(func(_, tgt, _ *Resource) { tgt.Region = "cn-north-4" })
		if verdict := (WeaveChainEvidenceValidator{}).Check(input); verdict.Strength != WeaveVerdictNone || verdict.Reason != "cross account or region" {
			t.Fatalf("cross region verdict = %+v", verdict)
		}
	})
	t.Run("no related resources", func(t *testing.T) {
		input := WeaveValidationContext{Proposal: proposal, Source: ecs, Target: bw}
		if verdict := (WeaveChainEvidenceValidator{}).Check(input); verdict.Strength != WeaveVerdictNone || verdict.Reason != "no chain evidence" {
			t.Fatalf("empty related verdict = %+v", verdict)
		}
	})
}
