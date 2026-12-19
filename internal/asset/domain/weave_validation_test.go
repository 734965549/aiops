package domain

import (
	"strings"
	"testing"
)

// ============ 管道框架矩阵 ============

type stubValidator struct {
	name     string
	strength string
	refs     []string
}

func (s stubValidator) Name() string { return s.name }
func (s stubValidator) Check(WeaveValidationContext) WeaveVerdict {
	return WeaveVerdict{Validator: s.name, Strength: s.strength, EvidenceRefs: s.refs}
}

func TestRunWeaveValidatorsAggregationMatrix(t *testing.T) {
	input := WeaveValidationContext{Proposal: WeaveEdgeProposal{SourceResourceID: "a", TargetResourceID: "b", RelationType: RelationDependsOn}}
	cases := []struct {
		name         string
		validators   []WeaveValidator
		wantStrength string
		wantRefs     []string
	}{
		{"empty pipeline", nil, WeaveVerdictNone, nil},
		{"all none", []WeaveValidator{stubValidator{"v1", WeaveVerdictNone, nil}, stubValidator{"v2", WeaveVerdictNone, nil}}, WeaveVerdictNone, nil},
		{"indirect beats none", []WeaveValidator{stubValidator{"v1", WeaveVerdictNone, nil}, stubValidator{"v2", WeaveVerdictIndirect, []string{"e1"}}}, WeaveVerdictIndirect, []string{"e1"}},
		{"verified beats indirect", []WeaveValidator{stubValidator{"v1", WeaveVerdictIndirect, []string{"e1"}}, stubValidator{"v2", WeaveVerdictVerified, []string{"e2"}}}, WeaveVerdictVerified, []string{"e2"}},
		{"verified beats indirect regardless of order", []WeaveValidator{stubValidator{"v1", WeaveVerdictVerified, []string{"e2"}}, stubValidator{"v2", WeaveVerdictIndirect, []string{"e1"}}}, WeaveVerdictVerified, []string{"e2"}},
		{"multiple verified merge evidence", []WeaveValidator{stubValidator{"v1", WeaveVerdictVerified, []string{"e1", "e2"}}, stubValidator{"v2", WeaveVerdictVerified, []string{"e2", "e3"}}}, WeaveVerdictVerified, []string{"e1", "e2", "e3"}},
		{"indirect evidence dropped when verified wins", []WeaveValidator{stubValidator{"v1", WeaveVerdictIndirect, []string{"ix"}}, stubValidator{"v2", WeaveVerdictVerified, []string{"vx"}}}, WeaveVerdictVerified, []string{"vx"}},
		{"invalid strength normalized to none", []WeaveValidator{stubValidator{"v1", "bogus", nil}}, WeaveVerdictNone, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			result := RunWeaveValidators(input, tc.validators)
			if result.Strength != tc.wantStrength {
				t.Fatalf("strength = %q, want %q", result.Strength, tc.wantStrength)
			}
			if strings.Join(result.EvidenceRefs, ",") != strings.Join(tc.wantRefs, ",") {
				t.Fatalf("refs = %v, want %v", result.EvidenceRefs, tc.wantRefs)
			}
		})
	}
}

func TestRunWeaveValidatorsNilSkippedAndVerdictsOrdered(t *testing.T) {
	input := WeaveValidationContext{}
	validators := []WeaveValidator{nil, stubValidator{"first", WeaveVerdictNone, nil}, stubValidator{"second", WeaveVerdictVerified, nil}}
	result := RunWeaveValidators(input, validators)
	if len(result.Verdicts) != 2 || result.Verdicts[0].Validator != "first" || result.Verdicts[1].Validator != "second" {
		t.Fatalf("verdicts order/count wrong: %+v", result.Verdicts)
	}
	if result.Strength != WeaveVerdictVerified {
		t.Fatalf("strength = %q", result.Strength)
	}
}

func TestMergeWeaveEvidenceRefsCapsAtTen(t *testing.T) {
	many := []string{}
	for i := 0; i < 15; i++ {
		many = append(many, string(rune('a'+i)))
	}
	out := mergeWeaveEvidenceRefs(many[:8], many[7:])
	if len(out) != 10 {
		t.Fatalf("should cap at 10, got %d", len(out))
	}
}

// ============ 字段匹配验证器矩阵 ============

func weaveCloudResource(id, cloudType, cloudID string, labels map[string]string) *Resource {
	return &Resource{
		ID: id, Source: ResourceSourceCloudSync,
		IntegrationAccountID: "acc-1", Region: "cn-south-1",
		CloudResourceType: cloudType, CloudResourceID: cloudID,
		SyncStatus: SyncStatusActive, Labels: labels,
	}
}

func TestWeaveFieldMatchValidatorMatrix(t *testing.T) {
	ecs := weaveCloudResource("r-ecs", "ecs", "ecs-001", map[string]string{"vpc_id": "vpc-001"})
	vpc := weaveCloudResource("r-vpc", "vpc", "vpc-001", nil)
	elb := weaveCloudResource("r-elb", "elb", "elb-001", map[string]string{"member_instance_ids": "ecs-002,ecs-001 , ecs-003"})
	cce := weaveCloudResource("r-cce", "cce", "cce-001", map[string]string{"node_instance_ids": "ecs-001"})
	evs := weaveCloudResource("r-evs", "evs", "evs-001", map[string]string{"attached_to": "ecs-001"})
	peering := weaveCloudResource("r-peer", "peering", "peer-001", map[string]string{"request_vpc_id": "vpc-001", "accept_vpc_id": "vpc-002"})
	vpc2 := weaveCloudResource("r-vpc2", "vpc", "vpc-002", nil)

	cases := []struct {
		name         string
		source       *Resource
		target       *Resource
		relationType string
		wantStrength string
		wantReason   string
	}{
		{"ecs located_in vpc direct hit", ecs, vpc, RelationLocatedIn, WeaveVerdictVerified, "label vpc_id exact match"},
		{"elb routes_to ecs multi hit middle", elb, ecs, RelationRoutesTo, WeaveVerdictVerified, "label member_instance_ids exact match"},
		{"cce depends_on ecs node hit", cce, ecs, RelationDependsOn, WeaveVerdictVerified, "label node_instance_ids exact match"},
		{"evs attached_to ecs hit", evs, ecs, RelationAttachedTo, WeaveVerdictVerified, "label attached_to exact match"},
		{"reverse peering: vpc routes_to peering hit", vpc, peering, RelationRoutesTo, WeaveVerdictVerified, "reverse label request_vpc_id exact match"},
		{"reverse peering accept direction: peering routes_to vpc2 hit", peering, vpc2, RelationRoutesTo, WeaveVerdictVerified, "label accept_vpc_id exact match"},
		{"wrong direction no hit", vpc, ecs, RelationLocatedIn, WeaveVerdictNone, ""},
		{"wrong relation type no hit", ecs, vpc, RelationDependsOn, WeaveVerdictNone, ""},
		{"source type not in rule no hit", vpc, vpc2, RelationRoutesTo, WeaveVerdictNone, ""},
		{"reverse wrong orientation no hit", peering, vpc, RelationRoutesTo, WeaveVerdictNone, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			input := WeaveValidationContext{
				Proposal: WeaveEdgeProposal{SourceResourceID: tc.source.ID, TargetResourceID: tc.target.ID, RelationType: tc.relationType},
				Source:   tc.source, Target: tc.target,
			}
			verdict := WeaveFieldMatchValidator{}.Check(input)
			if verdict.Strength != tc.wantStrength {
				t.Fatalf("strength = %q, want %q (reason %q)", verdict.Strength, tc.wantStrength, verdict.Reason)
			}
			if tc.wantReason != "" && verdict.Reason != tc.wantReason {
				t.Fatalf("reason = %q, want %q", verdict.Reason, tc.wantReason)
			}
			if verdict.Strength == WeaveVerdictVerified && len(verdict.EvidenceRefs) != 0 {
				t.Fatalf("field match carries no obs evidence refs, got %v", verdict.EvidenceRefs)
			}
		})
	}
}

func TestWeaveFieldMatchValidatorBoundaries(t *testing.T) {
	ecs := weaveCloudResource("r-ecs", "ecs", "ecs-001", map[string]string{"vpc_id": "vpc-001"})
	vpc := weaveCloudResource("r-vpc", "vpc", "vpc-001", nil)
	proposal := WeaveEdgeProposal{SourceResourceID: "r-ecs", TargetResourceID: "r-vpc", RelationType: RelationLocatedIn}

	cases := []struct {
		name   string
		mutate func(src, tgt *Resource)
		reason string
	}{
		{"cross account rejected", func(s, t *Resource) { t.IntegrationAccountID = "acc-2" }, "cross account or region"},
		{"cross region rejected", func(s, t *Resource) { t.Region = "cn-north-4" }, "cross account or region"},
		{"empty account rejected", func(s, t *Resource) { s.IntegrationAccountID = ""; t.IntegrationAccountID = "" }, "cross account or region"},
		{"missing target cloud id", func(s, t *Resource) { t.CloudResourceID = "" }, "target cloud resource id missing"},
		{"substring does not match", func(s, t *Resource) { t.CloudResourceID = "vpc-0019" }, "no label reference"},
		{"prefix does not match", func(s, t *Resource) { t.CloudResourceID = "vpc-00" }, "no label reference"},
		{"empty label no hit", func(s, t *Resource) { s.Labels["vpc_id"] = "" }, "no label reference"},
		{"nil labels no hit", func(s, t *Resource) { s.Labels = nil }, "no label reference"},
		{"stale source not endorsed", func(s, t *Resource) { s.SyncStatus = SyncStatusStale }, "endpoint stale"},
		{"stale target not endorsed", func(s, t *Resource) { t.SyncStatus = SyncStatusStale }, "endpoint stale"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srcCopy := *ecs
			tgtCopy := *vpc
			labelsCopy := map[string]string{}
			for k, v := range ecs.Labels {
				labelsCopy[k] = v
			}
			srcCopy.Labels = labelsCopy
			tc.mutate(&srcCopy, &tgtCopy)
			input := WeaveValidationContext{Proposal: proposal, Source: &srcCopy, Target: &tgtCopy}
			verdict := WeaveFieldMatchValidator{}.Check(input)
			if verdict.Strength != WeaveVerdictNone {
				t.Fatalf("strength = %q, want none", verdict.Strength)
			}
			if verdict.Reason != tc.reason {
				t.Fatalf("reason = %q, want %q", verdict.Reason, tc.reason)
			}
		})
	}
}

func TestWeaveFieldMatchValidatorNilEndpoints(t *testing.T) {
	input := WeaveValidationContext{Proposal: WeaveEdgeProposal{SourceResourceID: "a", TargetResourceID: "b", RelationType: RelationLocatedIn}}
	if verdict := (WeaveFieldMatchValidator{}).Check(input); verdict.Strength != WeaveVerdictNone || verdict.Reason != "endpoint resource missing" {
		t.Fatalf("nil endpoints: %+v", verdict)
	}
}

// ============ 会话/trace 证据验证器矩阵 ============

func weaveDependsOnInput(candidate *DependencyCandidate) WeaveValidationContext {
	return WeaveValidationContext{
		Proposal:            WeaveEdgeProposal{SourceResourceID: "r-src", TargetResourceID: "r-tgt", RelationType: RelationDependsOn},
		DependencyCandidate: candidate,
	}
}

func weaveCandidate(status string, sourceTypes ...string) *DependencyCandidate {
	return &DependencyCandidate{
		SourceResourceID: "r-src", TargetResourceID: "r-tgt", RelationType: RelationDependsOn,
		Status: status, SourceTypes: sourceTypes,
		EvidenceRefs: []DependencyEvidenceRef{{EvidenceID: "ev-1"}, {EvidenceID: "ev-2"}},
	}
}

func TestWeavePostgresSessionValidatorMatrix(t *testing.T) {
	cases := []struct {
		name         string
		candidate    *DependencyCandidate
		relationType string
		wantStrength string
		wantRefs     int
	}{
		{"t3 client ip hit verified", weaveCandidate(DependencyCandidateStatusProposed, DependencySourceClientIPExactMatch), RelationDependsOn, WeaveVerdictVerified, 2},
		{"confirmed candidate with t3 verified", weaveCandidate(DependencyCandidateStatusConfirmed, DependencySourceClientIPExactMatch), RelationDependsOn, WeaveVerdictVerified, 2},
		{"mixed t3 and name grade verified", weaveCandidate(DependencyCandidateStatusProposed, DependencySourcePostgresApplicationName, DependencySourceClientIPExactMatch), RelationDependsOn, WeaveVerdictVerified, 2},
		{"name grade only indirect", weaveCandidate(DependencyCandidateStatusProposed, DependencySourcePostgresApplicationName), RelationDependsOn, WeaveVerdictIndirect, 2},
		{"name grade resource and alias indirect", weaveCandidate(DependencyCandidateStatusProposed, DependencySourcePostgresResourceName, DependencySourcePostgresServiceAlias), RelationDependsOn, WeaveVerdictIndirect, 2},
		{"rejected candidate none", weaveCandidate(DependencyCandidateStatusRejected, DependencySourceClientIPExactMatch), RelationDependsOn, WeaveVerdictNone, 0},
		{"expired candidate none", weaveCandidate(DependencyCandidateStatusExpired, DependencySourceClientIPExactMatch), RelationDependsOn, WeaveVerdictNone, 0},
		{"nil candidate none", nil, RelationDependsOn, WeaveVerdictNone, 0},
		{"non depends_on none", weaveCandidate(DependencyCandidateStatusProposed, DependencySourceClientIPExactMatch), RelationAttachedTo, WeaveVerdictNone, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			input := weaveDependsOnInput(tc.candidate)
			input.Proposal.RelationType = tc.relationType
			verdict := WeavePostgresSessionValidator{}.Check(input)
			if verdict.Strength != tc.wantStrength {
				t.Fatalf("strength = %q, want %q", verdict.Strength, tc.wantStrength)
			}
			if len(verdict.EvidenceRefs) != tc.wantRefs {
				t.Fatalf("refs count = %d, want %d", len(verdict.EvidenceRefs), tc.wantRefs)
			}
		})
	}
}

func TestWeaveEvidenceValidatorsWrongPairNone(t *testing.T) {
	// 防御：worker 预取错位时验证器不得误背书。
	candidate := weaveCandidate(DependencyCandidateStatusProposed, DependencySourceClientIPExactMatch, DependencySourceTraceServerAddress)
	input := weaveDependsOnInput(candidate)
	input.Proposal.TargetResourceID = "r-other"
	for _, v := range []WeaveValidator{WeavePostgresSessionValidator{}, WeaveTraceEvidenceValidator{}} {
		if verdict := v.Check(input); verdict.Strength != WeaveVerdictNone {
			t.Fatalf("%s wrong pair should be none, got %q", v.Name(), verdict.Strength)
		}
	}
}

func TestWeaveEvidenceValidatorsStaleEndpointNone(t *testing.T) {
	// T3 证据齐全但端点 stale 时不得背书（decay 链依赖此守卫）。
	candidate := weaveCandidate(DependencyCandidateStatusProposed, DependencySourceClientIPExactMatch, DependencySourceTraceServerAddress)
	staleSource := weaveCloudResource("r-src", "ecs", "ecs-001", nil)
	staleSource.SyncStatus = SyncStatusStale
	input := weaveDependsOnInput(candidate)
	input.Source = staleSource
	for _, v := range []WeaveValidator{WeavePostgresSessionValidator{}, WeaveTraceEvidenceValidator{}} {
		if verdict := v.Check(input); verdict.Strength != WeaveVerdictNone {
			t.Fatalf("%s stale endpoint should be none, got %q", v.Name(), verdict.Strength)
		}
	}
}

func TestWeaveTraceEvidenceValidatorMatrix(t *testing.T) {
	cases := []struct {
		name         string
		candidate    *DependencyCandidate
		wantStrength string
	}{
		{"trace hit verified", weaveCandidate(DependencyCandidateStatusProposed, DependencySourceTraceServerAddress), WeaveVerdictVerified},
		{"session only no trace none", weaveCandidate(DependencyCandidateStatusProposed, DependencySourceClientIPExactMatch), WeaveVerdictNone},
		{"name grade no trace none", weaveCandidate(DependencyCandidateStatusProposed, DependencySourcePostgresApplicationName), WeaveVerdictNone},
		{"rejected none", weaveCandidate(DependencyCandidateStatusRejected, DependencySourceTraceServerAddress), WeaveVerdictNone},
		{"nil candidate none", nil, WeaveVerdictNone},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			verdict := WeaveTraceEvidenceValidator{}.Check(weaveDependsOnInput(tc.candidate))
			if verdict.Strength != tc.wantStrength {
				t.Fatalf("strength = %q, want %q", verdict.Strength, tc.wantStrength)
			}
		})
	}
}

// ============ 管道集成场景 ============

func TestDefaultWeavePipelineIntegrationScenarios(t *testing.T) {
	ecs := weaveCloudResource("r-ecs", "ecs", "ecs-001", map[string]string{"vpc_id": "vpc-001"})
	vpc := weaveCloudResource("r-vpc", "vpc", "vpc-001", nil)

	// 场景 1：字段匹配命中——无候选证据也 verified。
	input := WeaveValidationContext{
		Proposal: WeaveEdgeProposal{SourceResourceID: "r-ecs", TargetResourceID: "r-vpc", RelationType: RelationLocatedIn},
		Source:   ecs, Target: vpc,
	}
	result := RunWeaveValidators(input, DefaultWeaveValidators())
	if result.Strength != WeaveVerdictVerified {
		t.Fatalf("scenario1 strength = %q", result.Strength)
	}
	if len(result.Verdicts) != 3 {
		t.Fatalf("default pipeline should have 3 validators, got %d", len(result.Verdicts))
	}

	// 场景 2：无字段命中、仅名称级会话证据——inferred 支撑（indirect）。
	input = WeaveValidationContext{
		Proposal:            WeaveEdgeProposal{SourceResourceID: "r-src", TargetResourceID: "r-tgt", RelationType: RelationDependsOn},
		DependencyCandidate: weaveCandidate(DependencyCandidateStatusProposed, DependencySourcePostgresApplicationName),
	}
	result = RunWeaveValidators(input, DefaultWeaveValidators())
	if result.Strength != WeaveVerdictIndirect {
		t.Fatalf("scenario2 strength = %q, want indirect", result.Strength)
	}

	// 场景 3：会话+trace 双链命中——verified 且证据合并。
	input = WeaveValidationContext{
		Proposal:            WeaveEdgeProposal{SourceResourceID: "r-src", TargetResourceID: "r-tgt", RelationType: RelationDependsOn},
		DependencyCandidate: weaveCandidate(DependencyCandidateStatusProposed, DependencySourceClientIPExactMatch, DependencySourceTraceServerAddress),
	}
	result = RunWeaveValidators(input, DefaultWeaveValidators())
	if result.Strength != WeaveVerdictVerified {
		t.Fatalf("scenario3 strength = %q", result.Strength)
	}
	if len(result.EvidenceRefs) != 2 {
		t.Fatalf("scenario3 merged refs = %v", result.EvidenceRefs)
	}

	// 场景 4：无任何输入——none（不臆造）。
	result = RunWeaveValidators(WeaveValidationContext{Proposal: WeaveEdgeProposal{SourceResourceID: "x", TargetResourceID: "y", RelationType: RelationDependsOn}}, DefaultWeaveValidators())
	if result.Strength != WeaveVerdictNone {
		t.Fatalf("scenario4 strength = %q", result.Strength)
	}
}

// W-fix-1 结构前缀规则矩阵：EVS 复合 cloud_resource_id（<ecsID>-<device> /
// <ecsID>-volume-<volumeID>）是确定性挂载证据，升 verified；边界形态逐一钉扎。
func TestWeaveFieldMatchValidatorIDPrefixMatrix(t *testing.T) {
	const ecsUUID = "3093ef14-1111-2222-3333-444455556666"
	const otherUUID = "8a962b47-0000-0000-0000-000000000000"
	ecs := weaveCloudResource("r-ecs", "ecs", ecsUUID, nil)
	evsFormatA := weaveCloudResource("r-evs-a", "evs", ecsUUID+"-vda", nil)
	evsFormatB := weaveCloudResource("r-evs-b", "evs", ecsUUID+"-volume-0b1f5e88-9999-aaaa-bbbb-ccccddddeeee", nil)
	evsPlainUUID := weaveCloudResource("r-evs-plain", "evs", "5eda3d75-5555-6666-7777-888899990000", nil)
	evsNamed := weaveCloudResource("r-evs-named", "evs", "pvmom-ecs-prod-46d1k-volume-0000", nil)
	evsWrongServer := weaveCloudResource("r-evs-wrong", "evs", otherUUID+"-vdb", nil)
	ecsOther := weaveCloudResource("r-ecs-other", "ecs", otherUUID, nil)

	cases := []struct {
		name         string
		source       *Resource
		target       *Resource
		relationType string
		wantStrength string
	}{
		{"format A server-device hit", evsFormatA, ecs, RelationAttachedTo, WeaveVerdictVerified},
		{"format B server-volume-volid hit", evsFormatB, ecs, RelationAttachedTo, WeaveVerdictVerified},
		{"plain uuid evs no hit", evsPlainUUID, ecs, RelationAttachedTo, WeaveVerdictNone},
		{"server-name style volume name no hit", evsNamed, ecs, RelationAttachedTo, WeaveVerdictNone},
		{"composite of other server no hit", evsWrongServer, ecs, RelationAttachedTo, WeaveVerdictNone},
		{"composite hit correct server among two", evsWrongServer, ecsOther, RelationAttachedTo, WeaveVerdictVerified},
		{"wrong relation type depends_on no hit", evsFormatA, ecs, RelationDependsOn, WeaveVerdictNone},
		{"reverse direction ecs to evs no hit", ecs, evsFormatA, RelationAttachedTo, WeaveVerdictNone},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			input := WeaveValidationContext{
				Proposal: WeaveEdgeProposal{SourceResourceID: tc.source.ID, TargetResourceID: tc.target.ID, RelationType: tc.relationType},
				Source:   tc.source, Target: tc.target,
			}
			verdict := WeaveFieldMatchValidator{}.Check(input)
			if verdict.Strength != tc.wantStrength {
				t.Fatalf("strength = %q, want %q (reason %q)", verdict.Strength, tc.wantStrength, verdict.Reason)
			}
			if tc.wantStrength == WeaveVerdictVerified && verdict.Reason != "cloud id structure prefix match" {
				t.Fatalf("reason = %q, want prefix match", verdict.Reason)
			}
		})
	}

	// 共享守卫对前缀路径同样生效（廉价钉扎防回归）：stale 端点不背书。
	t.Run("stale endpoint no hit even with composite id", func(t *testing.T) {
		staleEVS := weaveCloudResource("r-evs-stale", "evs", ecsUUID+"-vda", nil)
		staleEVS.SyncStatus = SyncStatusStale
		input := WeaveValidationContext{
			Proposal: WeaveEdgeProposal{SourceResourceID: staleEVS.ID, TargetResourceID: ecs.ID, RelationType: RelationAttachedTo},
			Source:   staleEVS, Target: ecs,
		}
		if verdict := (WeaveFieldMatchValidator{}).Check(input); verdict.Strength != WeaveVerdictNone {
			t.Fatalf("stale endpoint must not endorse, got %q", verdict.Strength)
		}
	})
	// 跨分区不背书。
	t.Run("cross region no hit even with composite id", func(t *testing.T) {
		ecsOtherRegion := weaveCloudResource("r-ecs-r2", "ecs", ecsUUID, nil)
		ecsOtherRegion.Region = "cn-east-3"
		input := WeaveValidationContext{
			Proposal: WeaveEdgeProposal{SourceResourceID: evsFormatA.ID, TargetResourceID: ecsOtherRegion.ID, RelationType: RelationAttachedTo},
			Source:   evsFormatA, Target: ecsOtherRegion,
		}
		if verdict := (WeaveFieldMatchValidator{}).Check(input); verdict.Strength != WeaveVerdictNone {
			t.Fatalf("cross region must not endorse, got %q", verdict.Strength)
		}
	})
}

// MatchCloudIDPrefix 纯函数边界矩阵。
func TestMatchCloudIDPrefixBoundaries(t *testing.T) {
	const uuid36 = "3093ef14-1111-2222-3333-444455556666"
	cases := []struct {
		name   string
		source string
		target string
		want   bool
	}{
		{"format A hit", uuid36 + "-vda", uuid36, true},
		{"format B hit", uuid36 + "-volume-0b1f5e88-aaaa-bbbb-cccc-ddddeeeeffff", uuid36, true},
		{"exact equality no hit", uuid36, uuid36, false},
		{"trailing hyphen empty suffix no hit", uuid36 + "-", uuid36, false},
		{"missing hyphen boundary no hit", uuid36 + "xvda", uuid36, false},
		{"truncated target under 32 no hit", uuid36 + "-vda", uuid36[:20], false},
		{"truncated target over 32 boundary misaligned no hit", uuid36 + "-vda", uuid36[:33], false},
		{"short target no hit", "abc-device-long-enough-to-pass-length-check-xxxxx", "abc", false},
		{"empty source no hit", "", uuid36, false},
		{"empty target no hit", uuid36 + "-vda", "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := MatchCloudIDPrefix(tc.source, tc.target); got != tc.want {
				t.Fatalf("MatchCloudIDPrefix(%q, %q) = %v, want %v", tc.source, tc.target, got, tc.want)
			}
		})
	}
}
