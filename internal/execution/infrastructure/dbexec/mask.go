package dbexec

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// 三层类型感知脱敏（用户 2026-12-10 决策：W2d 完整形态）：
//
//  1. 列类型驱动：二进制类型（bytea/blob/binary…）永不输出原文——
//     既防敏感二进制泄漏也防终端控制序列注入，一律 `<binary N bytes>`。
//  2. 列名启发：命中敏感词根的列整列掩码 `****`——无论值是什么。
//  3. 内容模式：字符串值命中已知密钥形态（JWT/PEM/AWS AK）即掩码——
//     误伤方向保守（宁可掩码正常文本，不放过密钥形态）。
//
// 与截断的关系：脱敏先于截断——截断若先于脱敏可能把密钥拦腰切断后
// 逃逸内容模式识别（前缀不完整则正则不命中），顺序不可颠倒。

// sensitiveColumnTokens 命中即整列掩码——小写包含匹配。
var sensitiveColumnTokens = []string{
	"password", "passwd", "secret", "token", "api_key", "apikey",
	"private_key", "privatekey", "credential", "auth_key",
	"access_key", "secret_key", "session_key", "encryption_key",
}

var contentPatterns = []*regexp.Regexp{
	// JWT：header.payload.signature 三段 base64url（header 恒以 eyJ 开头——{" 的 base64）
	regexp.MustCompile(`eyJ[A-Za-z0-9_-]{8,}\.eyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}`),
	// PEM 私钥块头——命中即掩码（不要求完整块，避免跨行截断逃逸）
	regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----`),
	// AWS 访问密钥形态：AKIA/ASIA + 16 位大写数字母
	regexp.MustCompile(`\b(?:AKIA|ASIA)[0-9A-Z]{16}\b`),
}

// binaryTypeNames 按数据库类型名判定（驱动 ColumnType.DatabaseTypeName）。
var binaryTypeNames = map[string]bool{
	// postgres
	"BYTEA": true,
	// mysql
	"BLOB": true, "MEDIUMBLOB": true, "LONGBLOB": true, "TINYBLOB": true,
	"BINARY": true, "VARBINARY": true,
}

// ColumnPlan 是查询级预计算的列脱敏决策——行循环内只做执行不做判定。
type ColumnPlan struct {
	Name   string
	Binary bool // 类型驱动：输出占位而非原文
	Masked bool // 列名启发：恒 `****`
}

// PlanColumns 依据数据库类型名与列名生成每列脱敏计划。
func PlanColumns(names []string, databaseTypeNames []string) []ColumnPlan {
	plans := make([]ColumnPlan, len(names))
	for i, name := range names {
		plans[i].Name = name
		if i < len(databaseTypeNames) && binaryTypeNames[strings.ToUpper(databaseTypeNames[i])] {
			plans[i].Binary = true
		}
		lower := strings.ToLower(name)
		for _, token := range sensitiveColumnTokens {
			if strings.Contains(lower, token) {
				plans[i].Masked = true
				break
			}
		}
	}
	return plans
}

const maskRedacted = "****"

// MaskString 对字符串值执行内容模式层——返回掩码后的值与是否命中。
func MaskString(value string) (string, bool) {
	masked := value
	hit := false
	for _, pattern := range contentPatterns {
		if pattern.MatchString(masked) {
			masked = pattern.ReplaceAllString(masked, maskRedacted)
			hit = true
		}
	}
	return masked, hit
}

// FormatValue 把驱动扫描值转为显示字符串，应用类型/列名/内容三层。
// 返回显示串；二进制与整列掩码的值不进入输出字节预算的真实语义
// （占位符很短），调用方按返回串长度计量即可。
func FormatValue(plan ColumnPlan, raw any) string {
	if raw == nil {
		return "NULL"
	}
	if plan.Masked {
		return maskRedacted
	}
	switch v := raw.(type) {
	case []byte:
		if plan.Binary || !utf8.Valid(v) {
			return binaryPlaceholder(len(v))
		}
		out, _ := MaskString(string(v))
		return out
	case string:
		if !utf8.ValidString(v) {
			return binaryPlaceholder(len(v))
		}
		out, _ := MaskString(v)
		return out
	default:
		// 数值/布尔/时间等——驱动已转 Go 原生类型；fmt 外的地方不做类型派生。
		return formatScalar(raw)
	}
}

func binaryPlaceholder(n int) string {
	return "<binary " + strconv.Itoa(n) + " bytes>"
}

// formatScalar 数值/布尔/时间等非文本类型的显示化——
// 时间走 RFC3339 保证时区语义不丢，其余按驱动原生 fmt 形态。
func formatScalar(raw any) string {
	switch v := raw.(type) {
	case time.Time:
		return v.Format(time.RFC3339Nano)
	default:
		return fmt.Sprintf("%v", raw)
	}
}
