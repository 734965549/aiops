package application

import (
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
	prompt := buildWeaveUserPrompt(resources, edges, candidates)
	if !strings.Contains(prompt, `"id":"ecs-1"`) || !strings.Contains(prompt, `"vpc_id":"v1"`) {
		t.Fatalf("resource projection missing: %s", prompt)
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
	first := partitionWeaveBatches(build(), 1)
	second := partitionWeaveBatches(build(), 1)
	if len(first) != len(second) || len(first) != 4 {
		t.Fatalf("batch count = %d/%d, want 4/4", len(first), len(second))
	}
	for i := range first {
		if first[i].accountID != second[i].accountID || first[i].region != second[i].region ||
			first[i].resources[0].ID != second[i].resources[0].ID {
			t.Fatalf("partition not deterministic at %d", i)
		}
	}
	// batch_size=1 每资源一批；同分区内按 id 升序。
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
