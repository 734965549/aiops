package application

import (
	"fmt"
	"strings"
	"testing"

	"github.com/734965549/aiops/internal/asset/domain"
)

// W3 纯函数矩阵：输出解析 / 语义校验 / label 脱敏 / prompt 投影。

func TestParseWeaveModelOutputMatrix(t *testing.T) {
	cases := []struct {
		name      string
		raw       string
		wantEdges int
		wantErr   bool
	}{
		{"valid empty edges", `{"edges":[]}`, 0, false},
		{"valid one edge", `{"edges":[{"source":"a","target":"b","type":"depends_on","confidence":0.5,"reasoning":"x"}]}`, 1, false},
		{"explicit null edges", `{"edges":null}`, 0, false},
		{"bare object no edges key", `{}`, 0, false},
		{"json fenced", "```json\n{\"edges\":[]}\n```", 0, false},
		{"plain fenced", "```\n{\"edges\":[]}\n```", 0, false},
		{"fenced with trailing newline", "```json\n{\"edges\":[]}\n```\n", 0, false},
		{"empty output", ``, 0, true},
		{"whitespace only", `   `, 0, true},
		{"free text rejected", `我认为 ecs-1 依赖 rds-1`, 0, true},
		{"truncated json", `{"edges":[{"source":"a"`, 0, true},
		{"trailing content after object", `{"edges":[]} 补充说明`, 0, true},
		{"second object trailing", `{"edges":[]}{"edges":[]}`, 0, true},
		{"array top level", `[{"source":"a"}]`, 0, true},
		{"edges wrong type", `{"edges":"yes"}`, 0, true},
		{"edge element wrong type", `{"edges":["depends_on"]}`, 0, true},
		{"confidence wrong type", `{"edges":[{"source":"a","target":"b","type":"depends_on","confidence":"high"}]}`, 0, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			edges, err := parseWeaveModelOutput(tc.raw)
			if tc.wantErr && err == nil {
				t.Fatalf("want error, got edges %+v", edges)
			}
			if !tc.wantErr {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if len(edges) != tc.wantEdges {
					t.Fatalf("edges = %d, want %d", len(edges), tc.wantEdges)
				}
			}
		})
	}
}

func TestParseWeaveModelOutputPreservesFields(t *testing.T) {
	edges, err := parseWeaveModelOutput(`{"edges":[{"source":"a","target":"b","type":"routes_to","confidence":0.42,"reasoning":"依据"}]}`)
	if err != nil || len(edges) != 1 {
		t.Fatalf("parse: %v %v", edges, err)
	}
	edge := edges[0]
	if edge.Source != "a" || edge.Target != "b" || edge.Type != "routes_to" || edge.Reasoning != "依据" {
		t.Fatalf("fields not preserved: %+v", edge)
	}
	if edge.Confidence == nil || *edge.Confidence != 0.42 {
		t.Fatalf("confidence not preserved: %+v", edge.Confidence)
	}
	// confidence 缺失为 nil（无置信度语义），不是 0。
	edges, err = parseWeaveModelOutput(`{"edges":[{"source":"a","target":"b","type":"depends_on"}]}`)
	if err != nil || len(edges) != 1 || edges[0].Confidence != nil {
		t.Fatalf("missing confidence should be nil: %+v", edges)
	}
}

func TestValidateWeaveModelEdgeMatrix(t *testing.T) {
	known := map[string]bool{"a": true, "b": true}
	conf := func(v float64) *float64 { return &v }
	cases := []struct {
		name string
		edge WeaveModelEdge
		want string
	}{
		{"valid", WeaveModelEdge{Source: "a", Target: "b", Type: "depends_on"}, ""},
		{"valid all types routes", WeaveModelEdge{Source: "a", Target: "b", Type: "routes_to"}, ""},
		{"valid confidence boundary 0", WeaveModelEdge{Source: "a", Target: "b", Type: "depends_on", Confidence: conf(0)}, ""},
		{"valid confidence boundary 1", WeaveModelEdge{Source: "a", Target: "b", Type: "depends_on", Confidence: conf(1)}, ""},
		{"missing source", WeaveModelEdge{Source: "", Target: "b", Type: "depends_on"}, "missing endpoint"},
		{"missing target", WeaveModelEdge{Source: "a", Target: " ", Type: "depends_on"}, "missing endpoint"},
		{"self loop", WeaveModelEdge{Source: "a", Target: "a", Type: "depends_on"}, "self loop"},
		{"unknown source", WeaveModelEdge{Source: "ghost", Target: "b", Type: "depends_on"}, "unknown resource id"},
		{"unknown target", WeaveModelEdge{Source: "a", Target: "ghost", Type: "depends_on"}, "unknown resource id"},
		{"invalid type", WeaveModelEdge{Source: "a", Target: "b", Type: "teleports_to"}, "invalid relation type"},
		{"empty type", WeaveModelEdge{Source: "a", Target: "b", Type: ""}, "invalid relation type"},
		{"confidence over 1", WeaveModelEdge{Source: "a", Target: "b", Type: "depends_on", Confidence: conf(1.01)}, "confidence out of range"},
		{"confidence negative", WeaveModelEdge{Source: "a", Target: "b", Type: "depends_on", Confidence: conf(-0.1)}, "confidence out of range"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := validateWeaveModelEdge(tc.edge, known); got != tc.want {
				t.Fatalf("validate = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestSanitizeWeavePromptLabels(t *testing.T) {
	labels := map[string]string{
		"vpc_id":          "vpc-1",
		"private_ip":      "10.0.0.1",
		"db_password":     "should-drop",
		"API_KEY":         "should-drop",
		"auth_token_hint": "should-drop",
		"authorization":   "should-drop",
		"credential_ref":  "should-drop",
		"secret_name":     "should-drop",
		"passwd_hint":     "should-drop",
		"tag.app":         "keep",
		"ces_status":      "keep",
		"bandwidth_id":    "keep",
	}
	out := sanitizeWeavePromptLabels(labels)
	for _, dropped := range []string{"db_password", "API_KEY", "auth_token_hint", "authorization", "credential_ref", "secret_name", "passwd_hint"} {
		if _, ok := out[dropped]; ok {
			t.Fatalf("sensitive key %q must be dropped", dropped)
		}
	}
	for _, kept := range []string{"vpc_id", "private_ip", "tag.app", "ces_status", "bandwidth_id"} {
		if out[kept] != labels[kept] {
			t.Fatalf("non-sensitive key %q must be kept", kept)
		}
	}
	// 输入不被修改。
	if _, ok := labels["db_password"]; !ok {
		t.Fatal("input labels must not be mutated")
	}
	if sanitizeWeavePromptLabels(nil) != nil {
		t.Fatal("nil labels should stay nil")
	}
}

func TestBuildWeaveUserPromptProjection(t *testing.T) {
	resources := []domain.Resource{
		weaveTestCloudResource("ecs-1", "acc-1", "cn-north-4", "ecs", "c1", map[string]string{"vpc_id": "v1", "db_secret": "x"}),
	}
	edges := []domain.ResourceRelation{
		{SourceResourceID: "ecs-1", TargetResourceID: "vpc-1", RelationType: "located_in", Origin: "manual"},
	}
	candidates := []domain.DependencyCandidate{
		{SourceResourceID: "ecs-1", TargetResourceID: "rds-1", RelationType: "depends_on", SourceTypes: []string{"client_ip_exact_match"}},
	}
	prompt := buildWeaveUserPrompt(resources, edges, candidates, nil)
	if !strings.Contains(prompt, `"id":"ecs-1"`) || !strings.Contains(prompt, `"vpc_id":"v1"`) {
		t.Fatalf("resource projection missing: %s", prompt)
	}
	if !strings.Contains(prompt, `"cloud_id":"c1"`) {
		t.Fatalf("cloud_id missing from projection (W-fix-3 grounding): %s", prompt)
	}
	if strings.Contains(prompt, "ambiguous_names") {
		t.Fatal("ambiguous_names must be omitted when empty")
	}
	if strings.Contains(prompt, "db_secret") {
		t.Fatal("sensitive label leaked into prompt")
	}
	if !strings.Contains(prompt, `"origin":"manual"`) {
		t.Fatalf("existing edge projection missing: %s", prompt)
	}
	if !strings.Contains(prompt, "client_ip_exact_match") {
		t.Fatalf("evidence candidate projection missing: %s", prompt)
	}
}

func TestPartitionWeaveBatchesDeterminism(t *testing.T) {
	// 同输入乱序两次，分区输出必须完全一致（可重放前提）。
	build := func() []domain.Resource {
		return []domain.Resource{
			weaveTestCloudResource("r3", "acc-1", "cn-north-4", "ecs", "c3", nil),
			weaveTestCloudResource("r1", "acc-1", "cn-north-4", "ecs", "c1", nil),
			weaveTestCloudResource("r2", "acc-2", "cn-north-4", "ecs", "c2", nil),
			weaveTestCloudResource("r4", "acc-1", "cn-east-3", "ecs", "c4", nil),
		}
	}
	first := partitionWeaveBatches(build(), nil, 1)
	second := partitionWeaveBatches(build(), nil, 1)
	if len(first) != len(second) || len(first) != 4 {
		t.Fatalf("batch count = %d/%d, want 4/4", len(first), len(second))
	}
	for i := range first {
		if first[i].accountID != second[i].accountID || first[i].region != second[i].region ||
			first[i].resources[0].ID != second[i].resources[0].ID {
			t.Fatalf("partition not deterministic at %d", i)
		}
	}
	// batch_size=1 每资源一批；分区内顺序为亲和遍历序（W-fix-2）。
	northBatches := 0
	for _, batch := range first {
		if batch.accountID == "acc-1" && batch.region == "cn-north-4" {
			northBatches++
		}
	}
	if northBatches != 2 {
		t.Fatalf("acc-1/cn-north-4 should have 2 chunks (r1,r3), got %d", northBatches)
	}
}

func TestStripWeaveJSONFence(t *testing.T) {
	if got := stripWeaveJSONFence("{\"edges\":[]}"); got != "{\"edges\":[]}" {
		t.Fatalf("non-fenced input must pass through: %q", got)
	}
	if got := stripWeaveJSONFence("```json\n{\"a\":1}\n```"); got != "{\"a\":1}" {
		t.Fatalf("fenced input not stripped: %q", got)
	}
	// 只有开头围栏没有闭合——不是合法围栏包装，原样返回（JSON 解析会失败）。
	if got := stripWeaveJSONFence("```json\n{\"a\":1}"); got != "```json\n{\"a\":1}" {
		t.Fatalf("unclosed fence must pass through: %q", got)
	}
}

// ===== W-fix-2 亲和切批矩阵 =====

func weaveAffResource(id, name, resType, cloudID string, labels map[string]string) domain.Resource {
	return domain.Resource{
		ID: id, ApplicationID: "app-1", Name: name, ResourceType: resType,
		Source: domain.ResourceSourceCloudSync, IntegrationAccountID: "acc-1",
		Region: "cn-south-1", CloudResourceType: resType, CloudResourceID: cloudID,
		SyncStatus: domain.SyncStatusActive, Labels: labels,
	}
}

func weaveOrderPositions(ordered []domain.Resource) map[string]int {
	out := make(map[string]int, len(ordered))
	for i, res := range ordered {
		out[res.ID] = i
	}
	return out
}

func weaveAbsDiff(a, b int) int {
	if a > b {
		return a - b
	}
	return b - a
}

func TestOrderWeaveMembersByAffinitySignals(t *testing.T) {
	const ecsUUID = "3093ef14-1111-2222-3333-444455556666"
	// 各信号独立构造——每对只携带被测信号，填充资源无任何关联。
	vpc := weaveAffResource("m-vpc", "vpc-a", "vpc", "vpc-cloud-1", nil)
	rds := weaveAffResource("z-rds", "rds-a", "rds", "rds-cloud-1", map[string]string{"vpc_id": "vpc-cloud-1"})
	ecs := weaveAffResource("m-ecs", "ecs-a", "ecs", ecsUUID, nil)
	evsComposite := weaveAffResource("z-evs", "evs-a", "evs", ecsUUID+"-vda", nil)
	evcA := weaveAffResource("m-evca", "app-a", "ecs", "c-evca", nil)
	evcB := weaveAffResource("z-evcb", "app-b", "rds", "c-evcb", nil)
	webServer := weaveAffResource("m-web", "web01", "ecs", "c-web", nil)
	webVolume := weaveAffResource("z-webvol", "web01-volume-0000", "evs", "c-webvol", nil)
	filler1 := weaveAffResource("a-fill1", "fill1", "dcs", "c-f1", nil)
	filler2 := weaveAffResource("b-fill2", "fill2", "dms", "c-f2", nil)

	members := []domain.Resource{vpc, rds, ecs, evsComposite, evcA, evcB, webServer, webVolume, filler1, filler2}
	candidateIndex := map[string]*domain.DependencyCandidate{
		"k": {SourceResourceID: evcA.ID, TargetResourceID: evcB.ID, RelationType: domain.RelationDependsOn},
	}
	ordered := orderWeaveMembersByAffinity(members, candidateIndex)
	pos := weaveOrderPositions(ordered)

	// 全部成员都在序中且只出现一次。
	if len(ordered) != len(members) {
		t.Fatalf("ordered len = %d, want %d", len(ordered), len(members))
	}
	// 信号一：label 引用对（rds↔vpc）相邻。
	if d := weaveAbsDiff(pos[rds.ID], pos[vpc.ID]); d != 1 {
		t.Fatalf("label reference pair should be adjacent, distance %d", d)
	}
	// 信号二：复合 ID 前缀对（evs↔ecs）相邻。
	if d := weaveAbsDiff(pos[evsComposite.ID], pos[ecs.ID]); d != 1 {
		t.Fatalf("composite id pair should be adjacent, distance %d", d)
	}
	// 信号三：证据候选对相邻。
	if d := weaveAbsDiff(pos[evcA.ID], pos[evcB.ID]); d != 1 {
		t.Fatalf("evidence candidate pair should be adjacent, distance %d", d)
	}
	// 信号四：名称家族对（web01↔web01-volume-0000）相邻。
	if d := weaveAbsDiff(pos[webVolume.ID], pos[webServer.ID]); d != 1 {
		t.Fatalf("name family pair should be adjacent, distance %d", d)
	}
}

func TestOrderWeaveMembersByAffinityWeightPrecedence(t *testing.T) {
	// 同一中心的强邻居先于弱邻居展开（BFS 邻居按权重降序）。
	center := weaveAffResource("a-center", "center", "ecs", "c-center", nil)
	strong := weaveAffResource("z-strong", "strong", "rds", "c-strong", nil)
	weak := weaveAffResource("y-weak", "center-sub", "evs", "c-weak", nil)
	candidateIndex := map[string]*domain.DependencyCandidate{
		"k": {SourceResourceID: center.ID, TargetResourceID: strong.ID, RelationType: domain.RelationDependsOn},
	}
	// center↔strong 证据权重 2；center↔weak 名称家族权重 1（weak 名 center-sub 剥段得 center）。
	ordered := orderWeaveMembersByAffinity([]domain.Resource{center, strong, weak}, candidateIndex)
	pos := weaveOrderPositions(ordered)
	if pos[center.ID] != 0 {
		t.Fatalf("lowest id should seed first, center at %d", pos[center.ID])
	}
	if pos[strong.ID] >= pos[weak.ID] {
		t.Fatalf("strong neighbor should expand before weak: strong=%d weak=%d", pos[strong.ID], pos[weak.ID])
	}
}

func TestOrderWeaveMembersByAffinityDeterminism(t *testing.T) {
	build := func() []domain.Resource {
		return []domain.Resource{
			weaveAffResource("r3", "web01-volume-0000", "evs", "c3", nil),
			weaveAffResource("r1", "web01", "ecs", "c1", nil),
			weaveAffResource("r2", "other", "dcs", "c2", nil),
		}
	}
	first := orderWeaveMembersByAffinity(build(), nil)
	second := orderWeaveMembersByAffinity(build(), nil)
	for i := range first {
		if first[i].ID != second[i].ID {
			t.Fatalf("order not deterministic at %d", i)
		}
	}
	// 名称家族对相邻且 r2 无关联位置不介入两者之间。
	pos := weaveOrderPositions(first)
	if d := weaveAbsDiff(pos["r1"], pos["r3"]); d != 1 {
		t.Fatalf("name family should be adjacent, distance %d", d)
	}
}

func TestPartitionWeaveBatchesAffinityInvariants(t *testing.T) {
	// 批数不变式：分区内 ceil(n/size)——亲和重排不破坏成本纪律。
	members := []domain.Resource{}
	for _, id := range []string{"a", "b", "c", "d", "e"} {
		members = append(members, weaveAffResource(id, id+"-n", "ecs", "c-"+id, nil))
	}
	batches := partitionWeaveBatches(members, nil, 2)
	if len(batches) != 3 {
		t.Fatalf("ceil(5/2) should be 3 batches, got %d", len(batches))
	}
	total := 0
	for _, batch := range batches {
		total += len(batch.resources)
		if len(batch.resources) > 2 {
			t.Fatalf("batch size exceeded")
		}
	}
	if total != 5 {
		t.Fatalf("all members exactly once, got %d", total)
	}
}

func TestPartitionWeaveBatchesNoCrossPartitionAffinity(t *testing.T) {
	// 跨分区同名家族不连结——亲和只在（账号,Region）分区内（验证器背书边界同构）。
	members := []domain.Resource{
		weaveAffResource("r1", "web01", "ecs", "c1", nil),
		func() domain.Resource {
			res := weaveAffResource("r2", "web01-volume-0000", "evs", "c2", nil)
			res.Region = "cn-east-3"
			return res
		}(),
	}
	batches := partitionWeaveBatches(members, nil, 10)
	if len(batches) != 2 {
		t.Fatalf("cross-region resources must stay in own partitions, got %d batches", len(batches))
	}
}

func TestWeaveStripNameSegment(t *testing.T) {
	if got := weaveStripNameSegment("web01-volume-0000"); got != "web01-volume" {
		t.Fatalf("strip one segment: %q", got)
	}
	if got := weaveStripNameSegment("nohyphen"); got != "" {
		t.Fatalf("no hyphen should yield empty: %q", got)
	}
	if got := weaveStripNameSegment("-leading"); got != "" {
		t.Fatalf("leading hyphen strip to empty must yield empty: %q", got)
	}
}

// W-fix-2 prompt 反替代目标纪律钉扎：局部视图语义与拒答反例必须在系统提示词中。
// 编织质量对此高度敏感（W6 错例 3/4 根因之一），措辞被稀释时测试应失败。
func TestWeaveSystemPromptAntiSubstitutionDiscipline(t *testing.T) {
	for _, fragment := range []string{
		"局部视图", "替代目标", "宁可少报",
		"cloud_id", "精确匹配", // 4b：cloud_id 精确匹配优先于名称相似
		"ambiguous_names", "严禁按名称猜测", // 4c：同名歧义纪律
		"不得编造",                                  // 5：reasoning 引用事实必须真实存在于输入
		"类型选择纪律", "引用语义决定", "source 恒为引用标签的持有方", // 4d：类型代数+方向
		"只存在一种关系语义", "不得再以其他类型提议", // 3：pair 单一语义纪律
		"cloud_sync 派生边", // 3：派生覆盖可见性
	} {
		if !strings.Contains(weaveSystemPrompt, fragment) {
			t.Fatalf("system prompt missing anti-substitution fragment %q", fragment)
		}
	}
}

// W6 错例 3/4 复现回归：EVS 卷（id 排尾）与其真实服务器（id 排首）在 id 升序切批下
// 必然分离（错例根因），亲和切批下同批——45 资源 batchSize 40 的真实规模比例场景。
func TestPartitionWeaveBatchesW6RegressionScenario(t *testing.T) {
	const ecsUUID = "3093ef14-1111-2222-3333-444455556666"
	members := []domain.Resource{
		weaveAffResource("a-ecs", "pvmom-ecs-s07qe", "ecs", ecsUUID, nil),
		weaveAffResource("z-vol", "pvmom-ecs-s07qe-volume-0000", "evs", ecsUUID+"-vda", nil),
	}
	for i := 1; i <= 43; i++ {
		id := "f" + strings.Repeat("0", 2-len(fmt.Sprintf("%d", i))) + fmt.Sprintf("%d", i)
		members = append(members, weaveAffResource(id, id+"-n", "dcs", "cloud-"+id, nil))
	}
	batches := partitionWeaveBatches(members, nil, 40)
	if len(batches) != 2 {
		t.Fatalf("45 resources at size 40 should be 2 batches, got %d", len(batches))
	}
	// 定位对端各自批次——必须同批（id 升序切批下 a-ecs 在批 0、z-vol 在批 1 必然分离）。
	batchOf := func(resourceID string) int {
		for i, batch := range batches {
			for _, res := range batch.resources {
				if res.ID == resourceID {
					return i
				}
			}
		}
		return -1
	}
	ecsBatch, volBatch := batchOf("a-ecs"), batchOf("z-vol")
	if ecsBatch != volBatch {
		t.Fatalf("affinity batching must co-batch volume with its server: ecs in batch %d, volume in batch %d", ecsBatch, volBatch)
	}
}

// ---- W-fix-3：同名歧义 grounding ----

func TestWeavePartitionNameCountsAndAmbiguity(t *testing.T) {
	named := func(id, account, region, name string) domain.Resource {
		res := weaveTestCloudResource(id, account, region, "bandwidth", "cloud-"+id, nil)
		res.Name = name
		return res
	}
	mkBatch := func(account, region string, resources ...domain.Resource) weaveBatch {
		return weaveBatch{accountID: account, region: region, resources: resources}
	}

	t.Run("同分区同名→列入歧义清单", func(t *testing.T) {
		batches := []weaveBatch{
			mkBatch("acc-1", "cn-south-1",
				named("bw-1", "acc-1", "cn-south-1", "shared-bw"),
				named("bw-2", "acc-1", "cn-south-1", "shared-bw"),
				named("bw-3", "acc-1", "cn-south-1", "unique-bw"),
			),
		}
		counts := weavePartitionNameCounts(batches)
		got := weaveBatchAmbiguousNames(batches[0], counts["acc-1\x00cn-south-1"])
		if len(got) != 1 || got[0] != "shared-bw" {
			t.Fatalf("expected [shared-bw], got %v", got)
		}
	})

	t.Run("跨分区同名不构成歧义", func(t *testing.T) {
		// 歧义是分区（账号+Region）级事实：不同账号下同名资源互不干扰。
		batches := []weaveBatch{
			mkBatch("acc-1", "cn-south-1", named("bw-1", "acc-1", "cn-south-1", "shared-bw")),
			mkBatch("acc-2", "cn-south-1", named("bw-2", "acc-2", "cn-south-1", "shared-bw")),
		}
		counts := weavePartitionNameCounts(batches)
		for i, key := range []string{"acc-1\x00cn-south-1", "acc-2\x00cn-south-1"} {
			if got := weaveBatchAmbiguousNames(batches[i], counts[key]); len(got) != 0 {
				t.Fatalf("partition %s: expected no ambiguity, got %v", key, got)
			}
		}
	})

	t.Run("批内唯一但分区同名→仍列入（错例 2 关键语义）", func(t *testing.T) {
		// 错例 2 场景形态：另一条同名带宽在别的批——批内看名字唯一，
		// 但模型按名称选择仍然不安全，必须被告知其歧义性。
		b1 := mkBatch("acc-1", "cn-south-1", named("bw-1", "acc-1", "cn-south-1", "shared-bw"))
		b2 := mkBatch("acc-1", "cn-south-1", named("bw-2", "acc-1", "cn-south-1", "shared-bw"))
		counts := weavePartitionNameCounts([]weaveBatch{b1, b2})
		for i, b := range []weaveBatch{b1, b2} {
			got := weaveBatchAmbiguousNames(b, counts["acc-1\x00cn-south-1"])
			if len(got) != 1 || got[0] != "shared-bw" {
				t.Fatalf("batch %d: expected [shared-bw], got %v", i, got)
			}
		}
	})

	t.Run("确定性升序输出", func(t *testing.T) {
		b := mkBatch("acc-1", "cn-south-1",
			named("bw-1", "acc-1", "cn-south-1", "zz-dup"),
			named("bw-2", "acc-1", "cn-south-1", "zz-dup"),
			named("bw-3", "acc-1", "cn-south-1", "aa-dup"),
			named("bw-4", "acc-1", "cn-south-1", "aa-dup"),
		)
		counts := weavePartitionNameCounts([]weaveBatch{b})
		got := weaveBatchAmbiguousNames(b, counts["acc-1\x00cn-south-1"])
		if len(got) != 2 || got[0] != "aa-dup" || got[1] != "zz-dup" {
			t.Fatalf("expected sorted [aa-dup zz-dup], got %v", got)
		}
	})

	t.Run("空名不计入统计", func(t *testing.T) {
		empty := named("bw-1", "acc-1", "cn-south-1", "")
		empty2 := named("bw-2", "acc-1", "cn-south-1", "")
		b := mkBatch("acc-1", "cn-south-1", empty, empty2)
		counts := weavePartitionNameCounts([]weaveBatch{b})
		if got := weaveBatchAmbiguousNames(b, counts["acc-1\x00cn-south-1"]); len(got) != 0 {
			t.Fatalf("empty names must not count, got %v", got)
		}
	})
}

func TestWeavePromptW6ErrorCase2Regression(t *testing.T) {
	// W6 错例 2 复现：EIP 的 bandwidth_id 标签指向带宽 A，但库中存在同名带宽 B。
	// 修复前模型看不到 cloud_id，只能按名称瞎猜（0.78 高置信错选）；
	// 修复后投影必须同时给出两个 grounding 事实：
	//   ① 两条带宽各自的 cloud_id——模型可精确匹配 bandwidth_id 值；
	//   ② ambiguous_names 含共享名称——模型被警告不得仅凭名称定位。
	mkBandwidth := func(id, cloudID string) domain.Resource {
		res := weaveTestCloudResource(id, "acc-1", "cn-south-1", "bandwidth", cloudID, nil)
		res.Name = "shared-bandwidth"
		return res
	}
	bwCorrect := mkBandwidth("bw-a", "a335d97f-1111-2222-3333-444444444444")
	bwWrong := mkBandwidth("bw-b", "28b7fdf8-1111-2222-3333-444444444444")
	eip := weaveTestCloudResource("eip-1", "acc-1", "cn-south-1", "eip", "eip-cloud-1",
		map[string]string{"bandwidth_id": "a335d97f-1111-2222-3333-444444444444"})
	eip.Name = "eip-116.63.69.4"

	resources := []domain.Resource{eip, bwCorrect, bwWrong}
	batches := []weaveBatch{{accountID: "acc-1", region: "cn-south-1", resources: resources}}
	counts := weavePartitionNameCounts(batches)
	ambiguous := weaveBatchAmbiguousNames(batches[0], counts["acc-1\x00cn-south-1"])

	prompt := buildWeaveUserPrompt(resources, nil, nil, ambiguous)

	// ① 两条带宽的 cloud_id 都必须在投影中——精确匹配的证据链完整。
	for _, cloudID := range []string{"a335d97f-1111-2222-3333-444444444444", "28b7fdf8-1111-2222-3333-444444444444"} {
		if !strings.Contains(prompt, `"cloud_id":"`+cloudID+`"`) {
			t.Fatalf("bandwidth cloud_id %s missing from projection: %s", cloudID, prompt)
		}
	}
	// bandwidth_id 标签值与正确带宽 cloud_id 文本相同——模型可直接字符串匹配。
	if !strings.Contains(prompt, `"bandwidth_id":"a335d97f-1111-2222-3333-444444444444"`) {
		t.Fatalf("eip bandwidth_id label missing: %s", prompt)
	}
	// ② 共享名称必须出现在歧义清单。
	if !strings.Contains(prompt, `"ambiguous_names":["shared-bandwidth"]`) {
		t.Fatalf("ambiguous_names missing shared-bandwidth: %s", prompt)
	}
}

func TestBuildWeaveUserPromptAmbiguousNamesOmittedWhenUnambiguous(t *testing.T) {
	resources := []domain.Resource{
		weaveTestCloudResource("ecs-1", "acc-1", "cn-south-1", "ecs", "c1", nil),
	}
	prompt := buildWeaveUserPrompt(resources, nil, nil, nil)
	if strings.Contains(prompt, "ambiguous_names") {
		t.Fatal("unambiguous input must not carry ambiguous_names section")
	}
}
