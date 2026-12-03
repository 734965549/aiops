package application

import (
	"regexp"
	"strings"
)

// 模型调用失败原因透传的安全边界：
// provider 报错可能携带请求 URL（查询串理论上可含密钥）或上游响应片段，
// 进入用户可见回答前必须去掉凭据形态内容并限制长度。
var (
	// apperr 错误链形如 "[UNAVAILABLE] model provider request failed: dial tcp …"，
	// 方括号错误码是平台内部语义，对用户是噪音，统一剥掉。
	chatErrorCodePrefixPattern = regexp.MustCompile(`\[[A-Z_]{3,}\]\s*`)
	chatErrorURLQueryPattern   = regexp.MustCompile(`\?[^\s"')]*`)
	chatErrorSecretPattern     = regexp.MustCompile(`(?i)(bearer\s+|sk-|(?:api[_-]?key|access[_-]?key|secret|token|password)[=:]\s*)[A-Za-z0-9_\-.]+`)
	chatErrorWhitespacePattern = regexp.MustCompile(`\s+`)
)

const chatErrorDetailMaxRunes = 160

// sanitizeModelErrorDetail 把模型调用错误压缩为可展示给用户的一句话原因。
// 只保留错误链文本，剔除 URL 查询串与任何疑似凭据片段；无有效内容时返回空串。
func sanitizeModelErrorDetail(err error) string {
	if err == nil {
		return ""
	}
	text := strings.TrimSpace(err.Error())
	if text == "" {
		return ""
	}
	text = chatErrorCodePrefixPattern.ReplaceAllString(text, "")
	text = chatErrorSecretPattern.ReplaceAllString(text, "$1***")
	text = chatErrorURLQueryPattern.ReplaceAllString(text, "?…")
	text = chatErrorWhitespacePattern.ReplaceAllString(text, " ")
	runes := []rune(text)
	if len(runes) > chatErrorDetailMaxRunes {
		text = string(runes[:chatErrorDetailMaxRunes]) + "…"
	}
	return text
}
