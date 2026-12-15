package application

import (
	"context"
	"strings"
	"testing"

	"github.com/734965549/aiops/internal/execution/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

// 批次 L5b 受控脚本库管理面测试：校验闭集、enabled 语义、审计、联动闭集校验。

type fakeSpecStore struct {
	specs map[string]*domain.CommandSpec
}

func newFakeSpecStore() *fakeSpecStore {
	return &fakeSpecStore{specs: map[string]*domain.CommandSpec{}}
}

func (r *fakeSpecStore) Create(_ context.Context, spec *domain.CommandSpec) error {
	if _, ok := r.specs[spec.CommandSpecID]; ok {
		return domain.ErrAlreadyExists
	}
	cp := *spec
	r.specs[spec.CommandSpecID] = &cp
	return nil
}

func (r *fakeSpecStore) Update(_ context.Context, spec *domain.CommandSpec) error {
	if _, ok := r.specs[spec.CommandSpecID]; !ok {
		return domain.ErrNotFound
	}
	cp := *spec
	r.specs[spec.CommandSpecID] = &cp
	return nil
}

func (r *fakeSpecStore) GetByID(_ context.Context, id string) (*domain.CommandSpec, error) {
	if s, ok := r.specs[id]; ok {
		cp := *s
		return &cp, nil
	}
	return nil, domain.ErrNotFound
}

func (r *fakeSpecStore) List(context.Context, *bool, int, int) ([]domain.CommandSpec, error) {
	return nil, nil
}
func (r *fakeSpecStore) Count(context.Context, *bool) (int64, error) { return 0, nil }

func validSpecInput() CreateCommandSpecInput {
	return CreateCommandSpecInput{
		Name:            "检查磁盘",
		MediumTypes:     []string{"jumpbox", "target_host"},
		RiskLevel:       "low",
		CommandTemplate: "df -h {mount_point}",
		ArgumentSchema: map[string]any{
			"type":       "object",
			"properties": map[string]any{"mount_point": map[string]any{"type": "string", "pattern": "^/[A-Za-z0-9_./-]*$"}},
			"required":   []any{"mount_point"},
		},
		TimeoutSeconds:   10,
		AllowedExitCodes: []int{0},
		OutputRedaction:  map[string]any{"patterns": []any{"(?i)password=.*"}},
		RequiredCaps:     []string{"linux.command.readonly"},
		Description:      "Read-only disk usage check",
	}
}

func specAdminFixture() (*CommandSpecService, *fakeSpecStore, *capturingExecAudit) {
	store := newFakeSpecStore()
	audit := &capturingExecAudit{}
	return NewCommandSpecService(store, audit), store, audit
}

func TestCommandSpecCreate_HappyPath_ForcesDisabledAndAudits(t *testing.T) {
	svc, store, audit := specAdminFixture()
	out, err := svc.Create(context.Background(), Actor{UserID: "admin-1"}, validSpecInput())
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if out.Enabled {
		t.Fatalf("create must force enabled=false, got true")
	}
	if !strings.HasPrefix(out.CommandSpecID, "cmd_") || len(out.CommandSpecID) != 12 {
		t.Fatalf("expected generated cmd_<8hex> id, got %q", out.CommandSpecID)
	}
	if out.ActionType != "diagnose" {
		t.Fatalf("expected default action_type diagnose, got %q", out.ActionType)
	}
	persisted, err := store.GetByID(context.Background(), out.CommandSpecID)
	if err != nil {
		t.Fatalf("persisted spec missing: %v", err)
	}
	if persisted.Enabled {
		t.Fatalf("persisted spec must be disabled")
	}
	if len(audit.rows) != 1 || audit.rows[0].Action != AuditCommandSpecCreate {
		t.Fatalf("expected one create audit, got %+v", audit.rows)
	}
	if audit.rows[0].ResourceType != "execution_command_spec" {
		t.Fatalf("unexpected resource type: %q", audit.rows[0].ResourceType)
	}
	if audit.rows[0].Payload["command_template"] != "df -h {mount_point}" {
		t.Fatalf("audit payload must contain full template, got %+v", audit.rows[0].Payload)
	}
}

func TestCommandSpecCreate_ExplicitIDValidation(t *testing.T) {
	svc, _, _ := specAdminFixture()
	in := validSpecInput()
	in.CommandSpecID = "Bad-ID!"
	if _, err := svc.Create(context.Background(), Actor{}, in); err == nil {
		t.Fatalf("expected invalid id rejection")
	}
	in.CommandSpecID = "cmd_custom_valid_01"
	out, err := svc.Create(context.Background(), Actor{}, in)
	if err != nil {
		t.Fatalf("valid explicit id should pass: %v", err)
	}
	if out.CommandSpecID != "cmd_custom_valid_01" {
		t.Fatalf("explicit id not honored: %q", out.CommandSpecID)
	}
	// 冲突拒绝
	if _, err := svc.Create(context.Background(), Actor{}, in); err == nil {
		t.Fatalf("expected duplicate id rejection")
	}
}

func TestCommandSpecCreate_ValidationClosures(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*CreateCommandSpecInput)
	}{
		{"empty medium_types", func(in *CreateCommandSpecInput) { in.MediumTypes = nil }},
		{"unsupported medium type", func(in *CreateCommandSpecInput) { in.MediumTypes = []string{"jumpbox", "ssh_direct"} }},
		{"invalid risk", func(in *CreateCommandSpecInput) { in.RiskLevel = "extreme" }},
		{"missing risk", func(in *CreateCommandSpecInput) { in.RiskLevel = "" }},
		{"bad action_type", func(in *CreateCommandSpecInput) { in.ActionType = "destroy" }},
		{"undeclared placeholder", func(in *CreateCommandSpecInput) {
			in.CommandTemplate = "df -h {mount_point} {extra}"
		}},
		{"stray brace", func(in *CreateCommandSpecInput) { in.CommandTemplate = "echo { broken" }},
		{"shell metachar in static text", func(in *CreateCommandSpecInput) {
			in.CommandTemplate = "df -h {mount_point} | grep root"
		}},
		{"shell metachar dollar", func(in *CreateCommandSpecInput) {
			in.CommandTemplate = "df -h {mount_point}$(whoami)"
		}},
		{"zero timeout", func(in *CreateCommandSpecInput) { in.TimeoutSeconds = 0 }},
		{"huge timeout", func(in *CreateCommandSpecInput) { in.TimeoutSeconds = 86401 }},
		{"exit code out of range", func(in *CreateCommandSpecInput) { in.AllowedExitCodes = []int{0, 256} }},
		{"bad redaction regex", func(in *CreateCommandSpecInput) {
			in.OutputRedaction = map[string]any{"patterns": []any{"([unclosed"}}
		}},
		{"bad schema property pattern", func(in *CreateCommandSpecInput) {
			in.ArgumentSchema = map[string]any{"properties": map[string]any{"mount_point": map[string]any{"type": "string", "pattern": "([bad"}}}
		}},
		{"required key not in properties", func(in *CreateCommandSpecInput) {
			in.ArgumentSchema = map[string]any{"properties": map[string]any{}, "required": []any{"ghost"}}
		}},
		{"schema type not object", func(in *CreateCommandSpecInput) {
			in.ArgumentSchema = map[string]any{"type": "array"}
		}},
		{"empty name", func(in *CreateCommandSpecInput) { in.Name = "  " }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc, _, _ := specAdminFixture()
			in := validSpecInput()
			tc.mutate(&in)
			_, err := svc.Create(context.Background(), Actor{}, in)
			if err == nil {
				t.Fatalf("expected rejection")
			}
			if ae, ok := err.(*apperr.Error); ok && ae.Code != apperr.CodeInvalidArgument {
				t.Fatalf("expected invalid argument code, got %v", ae.Code)
			}
		})
	}
}

func TestCommandSpecCreate_SeedShapesPass(t *testing.T) {
	// 回归钉扎：migration 0022 三个种子规格的形状必须通过新校验闭集——
	// 否则管理面与存量数据自相矛盾。
	svc, _, _ := specAdminFixture()
	seeds := []CreateCommandSpecInput{
		validSpecInput(), // cmd_linux_disk_usage 同形
		{
			Name: "内存摘要", MediumTypes: []string{"jumpbox", "target_host"}, RiskLevel: "low",
			CommandTemplate: "free -m", ArgumentSchema: map[string]any{}, TimeoutSeconds: 10,
		},
		{
			// 反例（非真实种子——真实种子为 uptime/free -m 纯静态命令）：
			// 含管道符的静态文本必须被拒绝（与运行期 BuildCommandArgv 同一闭集）。
			Name: "CPU 摘要", MediumTypes: []string{"jumpbox", "target_host"}, RiskLevel: "low",
			CommandTemplate: "top -bn1 | head -20",
			ArgumentSchema:  map[string]any{}, TimeoutSeconds: 10,
		},
	}
	if _, err := svc.Create(context.Background(), Actor{}, seeds[0]); err != nil {
		t.Fatalf("disk usage shape must pass: %v", err)
	}
	if _, err := svc.Create(context.Background(), Actor{}, seeds[1]); err != nil {
		t.Fatalf("memory shape must pass: %v", err)
	}
	if _, err := svc.Create(context.Background(), Actor{}, seeds[2]); err == nil {
		t.Fatalf("pipe in static text must be rejected")
	}
}

func TestCommandSpecUpdate_PartialAndLinkedClosure(t *testing.T) {
	svc, _, audit := specAdminFixture()
	in := validSpecInput()
	in.CommandSpecID = "cmd_upd"
	if _, err := svc.Create(context.Background(), Actor{}, in); err != nil {
		t.Fatalf("create: %v", err)
	}
	// 单边更新模板为引用新占位符——schema 未同步声明，联动闭集校验必须拒绝。
	newTpl := "df -h {mount_point} {extra}"
	if _, err := svc.Update(context.Background(), Actor{}, "cmd_upd", UpdateCommandSpecInput{CommandTemplate: &newTpl}); err == nil {
		t.Fatalf("expected linked closure rejection for undeclared placeholder")
	}
	// 模板+schema 同步更新则合法。
	newSchema := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"mount_point": map[string]any{"type": "string"},
			"extra":       map[string]any{"type": "string"},
		},
	}
	out, err := svc.Update(context.Background(), Actor{}, "cmd_upd", UpdateCommandSpecInput{
		CommandTemplate: &newTpl, ArgumentSchema: newSchema,
	})
	if err != nil {
		t.Fatalf("joint update must pass: %v", err)
	}
	if out.CommandTemplate != newTpl {
		t.Fatalf("template not updated: %q", out.CommandTemplate)
	}
	// 空变更不审计（create 1 次 + 本次 joint update 1 次 = 2；再空更新不应增加）。
	before := len(audit.rows)
	name := out.Name
	if _, err := svc.Update(context.Background(), Actor{}, "cmd_upd", UpdateCommandSpecInput{Name: &name}); err != nil {
		t.Fatalf("noop update: %v", err)
	}
	if len(audit.rows) != before {
		t.Fatalf("empty update must not audit, rows %d -> %d", before, len(audit.rows))
	}
}

func TestCommandSpecSetEnabled_ToggleAuditAndIdempotent(t *testing.T) {
	svc, store, audit := specAdminFixture()
	in := validSpecInput()
	in.CommandSpecID = "cmd_toggle"
	if _, err := svc.Create(context.Background(), Actor{}, in); err != nil {
		t.Fatalf("create: %v", err)
	}
	out, err := svc.SetEnabled(context.Background(), Actor{UserID: "admin-1"}, "cmd_toggle", true)
	if err != nil {
		t.Fatalf("enable: %v", err)
	}
	if !out.Enabled {
		t.Fatalf("expected enabled")
	}
	persisted, _ := store.GetByID(context.Background(), "cmd_toggle")
	if !persisted.Enabled {
		t.Fatalf("persisted spec must be enabled")
	}
	// 幂等：重复 enable 不重复审计。
	before := len(audit.rows)
	if _, err := svc.SetEnabled(context.Background(), Actor{}, "cmd_toggle", true); err != nil {
		t.Fatalf("idempotent enable: %v", err)
	}
	if len(audit.rows) != before {
		t.Fatalf("idempotent enable must not audit again")
	}
	// disable 语义（delete 权限路径——服务层不区分权限，仅记录动作）。
	out, err = svc.SetEnabled(context.Background(), Actor{}, "cmd_toggle", false)
	if err != nil {
		t.Fatalf("disable: %v", err)
	}
	if out.Enabled {
		t.Fatalf("expected disabled")
	}
	var sawEnable, sawDisable bool
	for _, row := range audit.rows {
		if row.Action == AuditCommandSpecEnable {
			sawEnable = true
		}
		if row.Action == AuditCommandSpecDisable {
			sawDisable = true
		}
	}
	if !sawEnable || !sawDisable {
		t.Fatalf("expected enable+disable audit actions, got %+v", audit.rows)
	}
}
