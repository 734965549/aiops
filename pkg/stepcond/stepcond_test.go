package stepcond

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func mustJSON(t *testing.T, s string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatalf("bad fixture json: %v", err)
	}
	return m
}

func resolverOf(steps map[int]StepView) Resolver {
	return func(order int) (StepView, bool) {
		v, ok := steps[order]
		return v, ok
	}
}

func evalJSON(t *testing.T, expr string, steps map[int]StepView) (bool, error) {
	t.Helper()
	node, err := Parse(mustJSON(t, expr))
	if err != nil {
		t.Fatalf("parse %s: %v", expr, err)
	}
	return Eval(node, resolverOf(steps))
}

func TestParseAcceptsClosedGrammar(t *testing.T) {
	cases := []string{
		`{"path":"steps.1.status","op":"eq","value":"success"}`,
		`{"path":"steps.2.output.exit_code","op":"eq","value":0}`,
		`{"path":"steps.2.output.exit_code","op":"gte","value":1.5}`,
		`{"path":"steps.2.output.result_summary","op":"contains","value":"ok"}`,
		`{"path":"steps.2.output.flag","op":"exists"}`,
		`{"path":"steps.2.output.a.b.c","op":"eq","value":true}`,
		`{"all":[{"path":"steps.1.status","op":"neq","value":"failed"},{"not":{"path":"steps.2.output.x","op":"exists"}}]}`,
		`{"any":[{"path":"steps.1.status","op":"eq","value":"skipped"},{"path":"steps.3.output.n","op":"lt","value":10}]}`,
	}
	for _, c := range cases {
		if _, err := Parse(mustJSON(t, c)); err != nil {
			t.Fatalf("valid expression rejected: %s: %v", c, err)
		}
	}
}

func TestParseRejectsOutsideClosedGrammar(t *testing.T) {
	deep := `{"path":"steps.1.status","op":"eq","value":"success"}`
	for i := 0; i < MaxDepth; i++ {
		deep = `{"not":` + deep + `}`
	}
	cases := map[string]string{
		"empty":             `{}`,
		"unknown key":       `{"path":"steps.1.status","op":"eq","value":"success","eval":"1+1"}`,
		"unknown op":        `{"path":"steps.1.status","op":"matches","value":"x"}`,
		"regex-like op":     `{"path":"steps.1.output.a","op":"regex","value":".*"}`,
		"missing value":     `{"path":"steps.1.output.a","op":"eq"}`,
		"exists with value": `{"path":"steps.1.output.a","op":"exists","value":1}`,
		"exists on status":  `{"path":"steps.1.status","op":"exists"}`,
		"free path":         `{"path":"os.env.HOME","op":"eq","value":"x"}`,
		"param path":        `{"path":"parameters.name","op":"eq","value":"x"}`,
		"step zero":         `{"path":"steps.0.status","op":"eq","value":"success"}`,
		"step leading zero": `{"path":"steps.01.status","op":"eq","value":"success"}`,
		"step negative":     `{"path":"steps.-1.status","op":"eq","value":"success"}`,
		"status sub path":   `{"path":"steps.1.status.x","op":"eq","value":"success"}`,
		"output no field":   `{"path":"steps.1.output","op":"exists"}`,
		"too deep field":    `{"path":"steps.1.output.a.b.c.d","op":"exists"}`,
		"bad segment":       `{"path":"steps.1.output.a-b","op":"exists"}`,
		"bracket segment":   `{"path":"steps.1.output.a[0]","op":"exists"}`,
		"status bad value":  `{"path":"steps.1.status","op":"eq","value":"running"}`,
		"status lt":         `{"path":"steps.1.status","op":"lt","value":"success"}`,
		"lt string value":   `{"path":"steps.1.output.a","op":"lt","value":"5"}`,
		"contains number":   `{"path":"steps.1.output.a","op":"contains","value":5}`,
		"eq object":         `{"path":"steps.1.output.a","op":"eq","value":{"x":1}}`,
		"eq array":          `{"path":"steps.1.output.a","op":"eq","value":[1]}`,
		"all empty":         `{"all":[]}`,
		"all with sibling":  `{"all":[{"path":"steps.1.status","op":"eq","value":"success"}],"x":1}`,
		"not with sibling":  `{"not":{"path":"steps.1.status","op":"eq","value":"success"},"x":1}`,
		"not array":         `{"not":[{"path":"steps.1.status","op":"eq","value":"success"}]}`,
		"too deep":          deep,
		"long string":       `{"path":"steps.1.output.a","op":"eq","value":"` + strings.Repeat("x", MaxStringLen+1) + `"}`,
	}
	for name, c := range cases {
		if _, err := Parse(mustJSON(t, c)); err == nil {
			t.Fatalf("%s must be rejected: %s", name, c)
		}
	}
}

func TestParseRejectsOversizedExpressions(t *testing.T) {
	leaf := `{"path":"steps.1.status","op":"eq","value":"success"}`
	children := make([]string, 0, MaxChildren+1)
	for i := 0; i <= MaxChildren; i++ {
		children = append(children, leaf)
	}
	if _, err := Parse(mustJSON(t, `{"all":[`+strings.Join(children, ",")+`]}`)); err == nil {
		t.Fatal("child count over limit must be rejected")
	}
	// 总节点数：3 个 any，每个 14 叶子 => 3*14 + 3 + 1 > 32
	any14 := `{"any":[` + strings.Join(children[:14], ",") + `]}`
	if _, err := Parse(mustJSON(t, `{"all":[`+any14+`,`+any14+`,`+any14+`]}`)); err == nil {
		t.Fatal("node count over limit must be rejected")
	}
}

func TestRefsDeduplicatedAscending(t *testing.T) {
	node, err := Parse(mustJSON(t, `{"all":[
		{"path":"steps.3.status","op":"eq","value":"success"},
		{"any":[{"path":"steps.1.output.a","op":"exists"},{"path":"steps.3.output.b","op":"eq","value":1}]},
		{"not":{"path":"steps.2.status","op":"eq","value":"failed"}}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := node.Refs(); !reflect.DeepEqual(got, []int{1, 2, 3}) {
		t.Fatalf("refs = %v", got)
	}
}

func TestEvalStatusAndOutputComparisons(t *testing.T) {
	steps := map[int]StepView{
		1: {Status: StatusSuccess, Output: map[string]any{"exit_code": float64(0), "result_summary": "all good", "tags": []any{"a", "b"}, "nested": map[string]any{"n": float64(7)}}},
		2: {Status: StatusFailed, Output: map[string]any{"exit_code": 2}},
		3: {Status: StatusSkipped},
	}
	cases := []struct {
		expr string
		want bool
	}{
		{`{"path":"steps.1.status","op":"eq","value":"success"}`, true},
		{`{"path":"steps.2.status","op":"neq","value":"success"}`, true},
		{`{"path":"steps.1.output.exit_code","op":"eq","value":0}`, true},
		{`{"path":"steps.2.output.exit_code","op":"eq","value":2}`, true}, // 整型输出与 JSON 数值互通
		{`{"path":"steps.2.output.exit_code","op":"gt","value":1}`, true},
		{`{"path":"steps.2.output.exit_code","op":"lte","value":1}`, false},
		{`{"path":"steps.1.output.result_summary","op":"contains","value":"good"}`, true},
		{`{"path":"steps.1.output.tags","op":"contains","value":"b"}`, true},
		{`{"path":"steps.1.output.tags","op":"contains","value":"z"}`, false},
		{`{"path":"steps.1.output.nested.n","op":"gte","value":7}`, true},
		{`{"path":"steps.1.output.exit_code","op":"eq","value":"0"}`, false}, // 类型不同 eq=false
		{`{"path":"steps.1.output.exit_code","op":"neq","value":"0"}`, true},
		{`{"path":"steps.1.output.missing","op":"exists"}`, false},
		{`{"path":"steps.1.output.exit_code","op":"exists"}`, true},
		{`{"path":"steps.1.output.missing","op":"eq","value":1}`, false}, // 缺席恒 false
		{`{"path":"steps.1.output.missing","op":"neq","value":1}`, false},
		{`{"path":"steps.3.status","op":"eq","value":"skipped"}`, true},
		{`{"path":"steps.3.output.exit_code","op":"eq","value":0}`, false},        // 级联：skipped 输出恒 false
		{`{"path":"steps.3.output.exit_code","op":"exists"}`, false},              // 同上
		{`{"not":{"path":"steps.3.output.exit_code","op":"eq","value":0}}`, true}, // not 反转 false
		{`{"all":[{"path":"steps.1.status","op":"eq","value":"success"},{"path":"steps.2.status","op":"eq","value":"failed"}]}`, true},
		{`{"any":[{"path":"steps.1.status","op":"eq","value":"failed"},{"path":"steps.2.status","op":"eq","value":"failed"}]}`, true},
		{`{"any":[{"path":"steps.1.status","op":"eq","value":"failed"},{"path":"steps.2.status","op":"eq","value":"success"}]}`, false},
	}
	for _, c := range cases {
		got, err := evalJSON(t, c.expr, steps)
		if err != nil {
			t.Fatalf("%s: unexpected eval error: %v", c.expr, err)
		}
		if got != c.want {
			t.Fatalf("%s = %v, want %v", c.expr, got, c.want)
		}
	}
}

func TestEvalErrorsAreSurfacedNotSilent(t *testing.T) {
	steps := map[int]StepView{
		1: {Status: StatusSuccess, Output: map[string]any{"summary": "text", "n": float64(1)}},
		2: {Status: "running"},
	}
	cases := map[string]string{
		"order on string":       `{"path":"steps.1.output.summary","op":"lt","value":5}`,
		"contains on number":    `{"path":"steps.1.output.n","op":"contains","value":"x"}`,
		"unknown step":          `{"path":"steps.9.status","op":"eq","value":"success"}`,
		"reference incomplete":  `{"path":"steps.2.status","op":"eq","value":"success"}`,
		"error inside any/true": `{"any":[{"path":"steps.1.status","op":"eq","value":"success"},{"path":"steps.1.output.summary","op":"gt","value":1}]}`,
		"error inside not":      `{"not":{"path":"steps.1.output.summary","op":"lt","value":5}}`,
	}
	for name, expr := range cases {
		got, err := evalJSON(t, expr, steps)
		if err == nil {
			t.Fatalf("%s must surface an eval error", name)
		}
		if got {
			t.Fatalf("%s: erroring expression must evaluate false", name)
		}
	}
}
