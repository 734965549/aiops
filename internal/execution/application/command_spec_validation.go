package application

import (
	"regexp"
	"strings"

	"github.com/734965549/aiops/internal/execution/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

// 批次 L5b 受控脚本库管理面：authoring-time fail-fast 校验。
// 设计原则（ops/execution-agent-contract.md §3.2）：所有运行期必然失败的形态
// 在创建/更新期即拒绝——坏正则不得流入运行期脱敏链，未声明占位符不得流入渲染链，
// 模板静态文本与运行期 BuildCommandArgv 使用同一 shell 元字符闭集。

var (
	commandSpecIDPattern = regexp.MustCompile(`^[a-z][a-z0-9_]{2,63}$`)
	placeholderPattern   = regexp.MustCompile(`\{([A-Za-z_][A-Za-z0-9_]*)\}`)
)

// validSpecMediumTypes 介体类型闭集（与 domain.MediumType 五值一致）。
var validSpecMediumTypes = map[string]struct{}{
	"jumpbox":           {},
	"target_host":       {},
	"kubernetes_pod":    {},
	"cloud_run_command": {},
	"database_readonly": {},
}

func validateCommandSpecIDFormat(id string) bool {
	return commandSpecIDPattern.MatchString(id)
}

// validateSpecMediumTypes 校验介体类型列表为非空闭集子集，返回规范化切片。
func validateSpecMediumTypes(raw []string) ([]string, error) {
	if len(raw) == 0 {
		return nil, apperr.New(apperr.CodeInvalidArgument, "medium_types must be a non-empty subset of supported medium types")
	}
	out := make([]string, 0, len(raw))
	seen := map[string]struct{}{}
	for _, item := range raw {
		v := strings.ToLower(strings.TrimSpace(item))
		if _, ok := validSpecMediumTypes[v]; !ok {
			return nil, apperr.Newf(apperr.CodeInvalidArgument, "medium_types contains unsupported type %q", item)
		}
		if _, dup := seen[v]; dup {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	return out, nil
}

// validateTemplateClosure 校验模板与参数 schema 的闭集一致性：
// 全部 {placeholder} 引用必须在 argument_schema.properties 中声明；
// 剔除合法占位符引用后，静态文本不得含 shell 元字符（与运行期 BuildCommandArgv 同一闭集），
// 不得残留零散花括号（运行期必然 unresolved placeholder 失败）。
func validateTemplateClosure(template string, schema map[string]any) error {
	props, _ := schema["properties"].(map[string]any)
	refs := placeholderPattern.FindAllStringSubmatch(template, -1)
	for _, ref := range refs {
		if _, ok := props[ref[1]]; !ok {
			return apperr.Newf(apperr.CodeInvalidArgument,
				"command_template placeholder {%s} is not declared in argument_schema.properties", ref[1])
		}
	}
	stripped := placeholderPattern.ReplaceAllString(template, "")
	if strings.ContainsAny(stripped, "{}") {
		return apperr.New(apperr.CodeInvalidArgument,
			"command_template contains stray braces outside valid placeholders (would fail at render time)")
	}
	if shellMetaPattern.MatchString(stripped) {
		return apperr.New(apperr.CodeInvalidArgument,
			"command_template static text contains forbidden shell metacharacters")
	}
	return nil
}

// validateArgumentSchemaShape 校验参数 schema 结构（authoring 期结构校验，
// 运行期 validateParameterSchema/validateStringPatterns 负责值校验）：
// type 缺省或 "object"；properties 每个值必须是 object；required 引用必须存在于 properties；
// string 属性的 pattern 必须可编译（坏正则不得流入运行期）。
func validateArgumentSchemaShape(schema map[string]any) error {
	if len(schema) == 0 {
		return nil
	}
	if rawType, ok := schema["type"].(string); ok {
		if strings.ToLower(strings.TrimSpace(rawType)) != "object" {
			return apperr.New(apperr.CodeInvalidArgument, "argument_schema type must be object")
		}
	}
	props, _ := schema["properties"].(map[string]any)
	for key, rawProp := range props {
		propSchema, ok := rawProp.(map[string]any)
		if !ok {
			return apperr.Newf(apperr.CodeInvalidArgument, "argument_schema.properties.%s must be an object", key)
		}
		if pattern, ok := propSchema["pattern"].(string); ok && strings.TrimSpace(pattern) != "" {
			if _, err := regexp.Compile(pattern); err != nil {
				return apperr.Newf(apperr.CodeInvalidArgument, "argument_schema.properties.%s has uncompilable pattern", key)
			}
		}
	}
	for _, key := range requiredKeys(schema["required"]) {
		if _, ok := props[key]; !ok {
			return apperr.Newf(apperr.CodeInvalidArgument, "argument_schema required key %q is not declared in properties", key)
		}
	}
	return nil
}

// validateRedactionPatterns 校验脱敏正则全部可编译（authoring 期编译校验——
// 坏正则不得流入运行期脱敏链）。
func validateRedactionPatterns(redaction map[string]any) error {
	for _, p := range redactionPatterns(redaction) {
		if _, err := regexp.Compile(p); err != nil {
			return apperr.Newf(apperr.CodeInvalidArgument, "output_redaction pattern %q does not compile", p)
		}
	}
	return nil
}

// validateSpecCoreFields 创建/更新共用的核心字段校验（不含 id）。
func validateSpecCoreFields(name, commandTemplate string, timeoutSeconds int, exitCodes []int, requiredCaps []string) error {
	if strings.TrimSpace(name) == "" || len(strings.TrimSpace(name)) > 128 {
		return apperr.New(apperr.CodeInvalidArgument, "name is required and must be at most 128 characters")
	}
	tlen := len(strings.TrimSpace(commandTemplate))
	if tlen < 1 || tlen > 4096 {
		return apperr.New(apperr.CodeInvalidArgument, "command_template is required and must be at most 4096 characters")
	}
	if timeoutSeconds < 1 || timeoutSeconds > 86400 {
		return apperr.New(apperr.CodeInvalidArgument, "timeout_seconds must be between 1 and 86400")
	}
	for _, code := range exitCodes {
		if code < 0 || code > 255 {
			return apperr.New(apperr.CodeInvalidArgument, "allowed_exit_codes elements must be integers between 0 and 255")
		}
	}
	for _, cap := range requiredCaps {
		v := strings.TrimSpace(cap)
		if v == "" || len(v) > 64 {
			return apperr.New(apperr.CodeInvalidArgument, "required_caps elements must be non-empty strings of at most 64 characters")
		}
	}
	return nil
}

func validateSpecRiskLevel(raw string) (domain.RiskLevel, error) {
	risk := domain.RiskLevel(strings.ToLower(strings.TrimSpace(raw)))
	if !risk.IsValid() {
		return "", apperr.New(apperr.CodeInvalidArgument, "risk_level is required and must be one of low/medium/high/critical")
	}
	return risk, nil
}

func validateSpecActionType(raw string) (string, error) {
	v := strings.ToLower(strings.TrimSpace(raw))
	if v == "" {
		return "diagnose", nil
	}
	if v != "diagnose" && v != "remediate" {
		return "", apperr.New(apperr.CodeInvalidArgument, "action_type must be diagnose or remediate")
	}
	return v, nil
}
