package dbexec

import (
	"fmt"
	"strings"
	"unicode"
)

// Dialect 标识目标数据库方言——只影响位置参数形态与语句白名单细节。
type Dialect string

const (
	DialectPostgreSQL Dialect = "postgresql"
	DialectMySQL      Dialect = "mysql"
)

// Query 是编译产物：SQL 文本只含位置参数占位，值经驱动绑定——
// arguments 的任何字节都不会出现在 Text 中，注入在构造上不可能。
type Query struct {
	Text   string
	Values []any
	Names  []string // 与 Values 对齐的占位名，供审计/调试（值本身不得入日志）
}

// allowedFirstTokens 是 UX 层早期拒绝白名单，不承担安全语义——
// 真正的只读强制由数据库原生 READ ONLY 事务在内核级完成。
var allowedFirstTokens = map[string]bool{
	"SELECT": true, "WITH": true, "EXPLAIN": true, "TABLE": true, "VALUES": true,
	"SHOW": true, "DESCRIBE": true, "DESC": true,
}

// Compile 把含 {name} 命名占位的 SQL 模板编译为位置参数形式。
//
// 规则（测试钉扎）：
//   - 单/双引号字符串与注释内的 {name} 不替换（它们在 SQL 里本就不是参数位）。
//   - 占位名必须匹配 [a-zA-Z_][a-zA-Z0-9_]*；模板引用的每个占位必须在 arguments 中存在。
//   - arguments 中未被模板引用的键报错——宁可严格拒绝，避免模板漂移后静默漏参。
//   - 语句内分号（字符串/注释外）一律拒绝；末尾单个分号宽容剥离。
//   - 首有效 token 必须在只读白名单内（早期拒绝，非安全边界）。
//
// 已知边界：postgres dollar-quoted 字面量内的 {name} 会被误替换（见 doc.go）。
func Compile(template string, arguments map[string]any, dialect Dialect) (*Query, error) {
	if dialect != DialectPostgreSQL && dialect != DialectMySQL {
		return nil, fmt.Errorf("unsupported dialect %q", dialect)
	}
	if strings.TrimSpace(template) == "" {
		return nil, fmt.Errorf("sql template is empty")
	}

	if err := validateFirstToken(template); err != nil {
		return nil, err
	}

	body, err := stripTrailingSemicolon(template)
	if err != nil {
		return nil, err
	}

	var out strings.Builder
	out.Grow(len(body) + 16)
	var values []any
	var names []string
	used := map[string]bool{}

	pos := 0
	i := 0
	n := len(body)
	for i < n {
		c := body[i]
		switch {
		case c == '\'':
			end := scanQuoted(body, i, '\'', dialect == DialectMySQL)
			out.WriteString(body[pos:end])
			i = end
			pos = end
		case c == '"':
			end := scanQuoted(body, i, '"', dialect == DialectMySQL)
			out.WriteString(body[pos:end])
			i = end
			pos = end
		case c == '-' && i+1 < n && body[i+1] == '-':
			end := scanLineComment(body, i)
			out.WriteString(body[pos:end])
			i = end
			pos = end
		case c == '/' && i+1 < n && body[i+1] == '*':
			end := scanBlockComment(body, i)
			out.WriteString(body[pos:end])
			i = end
			pos = end
		case c == ';':
			return nil, fmt.Errorf("multiple statements are not allowed")
		case c == '{':
			end := strings.IndexByte(body[i:], '}')
			if end < 0 {
				return nil, fmt.Errorf("unclosed placeholder at byte %d", i)
			}
			end += i
			name := body[i+1 : end]
			if !validPlaceholderName(name) {
				return nil, fmt.Errorf("invalid placeholder name %q", name)
			}
			value, ok := arguments[name]
			if !ok {
				return nil, fmt.Errorf("argument %q is required by template but missing", name)
			}
			out.WriteString(body[pos:i])
			values = append(values, value)
			names = append(names, name)
			used[name] = true
			if dialect == DialectPostgreSQL {
				fmt.Fprintf(&out, "$%d", len(values))
			} else {
				out.WriteByte('?')
			}
			i = end + 1
			pos = i
		default:
			i++
		}
	}
	out.WriteString(body[pos:])

	for key := range arguments {
		if !used[key] {
			return nil, fmt.Errorf("argument %q is not referenced by template", key)
		}
	}
	return &Query{Text: out.String(), Values: values, Names: names}, nil
}

// scanQuoted 返回从 start（开引号）起的引号串结束位置（闭引号后一字节）。
// SQL 标准转义是双写引号；mysql 默认模式下反斜杠也是转义符。
// 边界误判的后果恒为 fail-closed：占位漏替换只会语义破损，值永不入 SQL 文本。
func scanQuoted(s string, start int, quote byte, backslashEscapes bool) int {
	i := start + 1
	for i < len(s) {
		if backslashEscapes && s[i] == '\\' {
			i += 2
			continue
		}
		if s[i] == quote {
			if i+1 < len(s) && s[i+1] == quote {
				i += 2
				continue
			}
			return i + 1
		}
		i++
	}
	return len(s)
}

func scanLineComment(s string, start int) int {
	i := start + 2
	for i < len(s) && s[i] != '\n' {
		i++
	}
	return i
}

func scanBlockComment(s string, start int) int {
	i := start + 2
	for i+1 < len(s) {
		if s[i] == '*' && s[i+1] == '/' {
			return i + 2
		}
		i++
	}
	return len(s)
}

func validPlaceholderName(name string) bool {
	if name == "" {
		return false
	}
	for i, r := range name {
		switch {
		case r == '_' || unicode.IsLetter(r):
		case unicode.IsDigit(r) && i > 0:
		default:
			return false
		}
	}
	return true
}

// validateFirstToken 跳过前导空白与注释后检查首个关键字。
func validateFirstToken(template string) error {
	i := 0
	for i < len(template) {
		switch {
		case unicode.IsSpace(rune(template[i])):
			i++
		case template[i] == '-' && i+1 < len(template) && template[i+1] == '-':
			i = scanLineComment(template, i)
		case template[i] == '/' && i+1 < len(template) && template[i+1] == '*':
			i = scanBlockComment(template, i)
		default:
			goto tokenStart
		}
	}
	return fmt.Errorf("sql template has no statement")
tokenStart:
	end := i
	for end < len(template) && unicode.IsLetter(rune(template[end])) {
		end++
	}
	token := strings.ToUpper(template[i:end])
	if token == "" {
		return fmt.Errorf("sql statement must start with a keyword")
	}
	if !allowedFirstTokens[token] {
		return fmt.Errorf("statement %q is not allowed: only read-only query statements are accepted", token)
	}
	return nil
}

// stripTrailingSemicolon 宽容剥离末尾单个分号；其余分号留给主扫描报错。
func stripTrailingSemicolon(template string) (string, error) {
	trimmed := strings.TrimRightFunc(template, unicode.IsSpace)
	if strings.HasSuffix(trimmed, ";") {
		return trimmed[:len(trimmed)-1], nil
	}
	return template, nil
}
