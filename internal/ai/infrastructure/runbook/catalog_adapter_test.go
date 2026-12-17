package runbook

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	rbapp "github.com/734965549/aiops/internal/runbook/application"
)

type fakeReader struct {
	templates []rbapp.TemplateDTO
	details   map[string]*rbapp.TemplateDetailDTO
	recs      []rbapp.RecommendationDTO
	recErr    error
	recCalls  []string
	listQuery rbapp.TemplateListQuery
}

func (f *fakeReader) List(_ context.Context, q rbapp.TemplateListQuery) ([]rbapp.TemplateDTO, int64, error) {
	f.listQuery = q
	return f.templates, int64(len(f.templates)), nil
}

func (f *fakeReader) GetDetail(_ context.Context, id string) (*rbapp.TemplateDetailDTO, error) {
	if d, ok := f.details[id]; ok {
		return d, nil
	}
	return nil, errors.New("not found")
}

func (f *fakeReader) Recommend(_ context.Context, _ rbapp.Actor, alertID string) ([]rbapp.RecommendationDTO, error) {
	f.recCalls = append(f.recCalls, alertID)
	return f.recs, f.recErr
}

func readyDetail(id, name string) *rbapp.TemplateDetailDTO {
	return &rbapp.TemplateDetailDTO{
		Template: rbapp.TemplateDTO{ID: id, Name: name, Enabled: true, RiskLevel: "medium"},
		Steps: []rbapp.StepDTO{
			{StepID: id + "-s2", StepOrder: 2, Name: "verify", ActionType: "command", CommandSpecID: "cmd_b", RiskLevel: "low", DependsOn: []int{1}},
			{
				StepID: id + "-s1", StepOrder: 1, Name: "clean", ActionType: "command", CommandSpecID: "cmd_a", RiskLevel: "medium",
				ParameterSchema:   map[string]any{"type": "object", "properties": map[string]any{"mount_point": map[string]any{"type": "string"}}},
				DefaultParameters: map[string]any{"mount_point": "/secret-default-value", "token": "do-not-leak"},
			},
		},
	}
}

func newFixture() *fakeReader {
	return &fakeReader{
		templates: []rbapp.TemplateDTO{{ID: "tpl-a"}, {ID: "tpl-b"}, {ID: "tpl-manual"}},
		details: map[string]*rbapp.TemplateDetailDTO{
			"tpl-a": readyDetail("tpl-a", "A"),
			"tpl-b": readyDetail("tpl-b", "B"),
			"tpl-manual": {
				Template: rbapp.TemplateDTO{ID: "tpl-manual", Name: "manual", Enabled: true},
				Steps:    []rbapp.StepDTO{{StepID: "m1", StepOrder: 1, ActionType: "manual"}},
			},
		},
	}
}

func TestCatalogExcludesNonAgentReadyAndDisclosesCount(t *testing.T) {
	reader := newFixture()
	result, err := NewCatalogAdapter(reader).List(context.Background(), "u-1", aiapp.RunbookCatalogQuery{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Templates) != 2 || result.ExcludedNotAgentReady != 1 {
		t.Fatalf("manual-step template must be excluded and counted: %+v", result)
	}
	if !*reader.listQuery.Enabled {
		t.Fatal("catalog must only list enabled templates")
	}
}

func TestCatalogNeverExposesDefaultParameterValues(t *testing.T) {
	result, err := NewCatalogAdapter(newFixture()).List(context.Background(), "u-1", aiapp.RunbookCatalogQuery{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(result)
	for _, leaked := range []string{"secret-default-value", "do-not-leak"} {
		if strings.Contains(string(raw), leaked) {
			t.Fatalf("default parameter values must not reach the model: %s", raw)
		}
	}
	first := result.Templates[0].Steps[0]
	if first.Order != 1 || len(first.DefaultParameterKeys) != 2 || first.DefaultParameterKeys[0] != "mount_point" {
		t.Fatalf("steps must be ordered and expose default parameter names only: %+v", result.Templates[0].Steps)
	}
	if result.Templates[0].Steps[1].DependsOn[0] != 1 {
		t.Fatalf("dependencies must be preserved: %+v", result.Templates[0].Steps[1])
	}
}

// 2026-12-17：steps 暴露介体要求供模型提议前自判兼容性；空 selector 不出现在结果中。
func TestCatalogExposesMediumRequirement(t *testing.T) {
	reader := newFixture()
	// fixture 切片序与 step_order 不一致：Steps[1] 才是 step_order=1 的 s1。
	reader.details["tpl-a"].Steps[1].MediumSelector = &rbapp.MediumSelectorDTO{
		MediumType: "jumpbox", Environment: "prod", Capabilities: []string{"linux.command.readonly"},
	}
	result, err := NewCatalogAdapter(reader).List(context.Background(), "u-1", aiapp.RunbookCatalogQuery{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	var withSel, withoutSel *aiapp.RunbookCandidateStep
	for i := range result.Templates[0].Steps {
		step := &result.Templates[0].Steps[i]
		if step.StepID == "tpl-a-s1" {
			withSel = step
		}
		if step.StepID == "tpl-a-s2" {
			withoutSel = step
		}
	}
	if withSel == nil || withSel.MediumRequirement == nil {
		t.Fatalf("selector step must expose medium requirement: %+v", result.Templates[0].Steps)
	}
	req := withSel.MediumRequirement
	if req.MediumType != "jumpbox" || req.Environment != "prod" || len(req.Capabilities) != 1 || req.Capabilities[0] != "linux.command.readonly" {
		t.Fatalf("medium requirement mismatch: %+v", req)
	}
	if withoutSel == nil || withoutSel.MediumRequirement != nil {
		t.Fatalf("zero selector must stay absent: %+v", withoutSel)
	}
	// 全空 selector 语义上等于无要求，同样不输出。
	reader.details["tpl-a"].Steps[1].MediumSelector = &rbapp.MediumSelectorDTO{}
	again, err := NewCatalogAdapter(reader).List(context.Background(), "u-1", aiapp.RunbookCatalogQuery{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if again.Templates[0].Steps[0].MediumRequirement != nil {
		t.Fatalf("empty selector must not emit medium_requirement: %+v", again.Templates[0].Steps[0].MediumRequirement)
	}
}

func TestCatalogRecommendationsComeFirstAndDegradeOnFailure(t *testing.T) {
	reader := newFixture()
	reader.recs = []rbapp.RecommendationDTO{{TemplateID: "tpl-b", MatchedReason: "告警名匹配"}}
	result, err := NewCatalogAdapter(reader).List(context.Background(), "u-1", aiapp.RunbookCatalogQuery{AlertID: "a1", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if result.Templates[0].TemplateID != "tpl-b" || !result.Templates[0].Recommended || result.Templates[0].MatchedReason != "告警名匹配" {
		t.Fatalf("recommended template must lead: %+v", result.Templates[0])
	}
	if len(reader.recCalls) != 1 || reader.recCalls[0] != "a1" {
		t.Fatalf("recommendation must use the session alert: %v", reader.recCalls)
	}

	broken := newFixture()
	broken.recErr = errors.New("alert not found")
	degraded, err := NewCatalogAdapter(broken).List(context.Background(), "u-1", aiapp.RunbookCatalogQuery{AlertID: "a1", Limit: 10})
	if err != nil || len(degraded.Templates) != 2 || degraded.Templates[0].Recommended {
		t.Fatalf("recommendation failure must degrade to the plain list: %+v %v", degraded, err)
	}
}

func TestCatalogKeywordAlsoFiltersRecommendations(t *testing.T) {
	reader := newFixture()
	reader.templates = []rbapp.TemplateDTO{{ID: "tpl-a"}}
	reader.recs = []rbapp.RecommendationDTO{{TemplateID: "tpl-b", MatchedReason: "x"}}
	result, err := NewCatalogAdapter(reader).List(context.Background(), "u-1", aiapp.RunbookCatalogQuery{AlertID: "a1", Keyword: "A", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Templates) != 1 || result.Templates[0].TemplateID != "tpl-a" {
		t.Fatalf("a recommendation outside the keyword result set must not bypass the filter: %+v", result.Templates)
	}
}

func TestCatalogLimitTruncatesAndCompactsLargeSchemas(t *testing.T) {
	reader := newFixture()
	big := map[string]any{"type": "object", "properties": map[string]any{"a": map[string]any{"description": strings.Repeat("x", 2000)}}}
	reader.details["tpl-a"].Steps[1].ParameterSchema = big
	result, err := NewCatalogAdapter(reader).List(context.Background(), "u-1", aiapp.RunbookCatalogQuery{Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Templates) != 1 || !result.Truncated {
		t.Fatalf("limit must truncate and disclose it: %+v", result)
	}
	schema := result.Templates[0].Steps[0].ParameterSchema
	if schema["truncated"] != true {
		t.Fatalf("oversized schema must be compacted to property names: %+v", schema)
	}
}

func TestCatalogStopsAtByteBudgetAndDiscloses(t *testing.T) {
	reader := &fakeReader{details: map[string]*rbapp.TemplateDetailDTO{}}
	for i := 0; i < 30; i++ {
		id := "tpl-big-" + string(rune('a'+i%26)) + string(rune('a'+i/26))
		detail := readyDetail(id, "big")
		detail.Template.Description = strings.Repeat("长", 200)
		for s := range detail.Steps {
			detail.Steps[s].Name = strings.Repeat("n", 600)
			detail.Steps[s].ParameterSchema = map[string]any{"type": "object", "description": strings.Repeat("d", 700)}
		}
		reader.templates = append(reader.templates, rbapp.TemplateDTO{ID: id})
		reader.details[id] = detail
	}
	result, err := NewCatalogAdapter(reader).List(context.Background(), "u-1", aiapp.RunbookCatalogQuery{Limit: 20})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(result)
	if !result.Truncated || len(result.Templates) == 0 || len(result.Templates) >= 20 || len(raw) > maxCatalogBytes+4096 {
		t.Fatalf("catalog must stop at the byte budget and say so: templates=%d truncated=%v bytes=%d", len(result.Templates), result.Truncated, len(raw))
	}
}
