package application

import (
	"strings"
	"unicode"
)

// 批次 X9：知识注入检索分词（活体验收驱动）。
// 原实现把整句问题当单一 ILIKE 模式——`%RDS CPU 告警怎么处置？%` 要求文档逐字包含整句，
// 自然语言提问几乎永不命中，注入能力在生产等同死代码。现按检索语义分词：
// ASCII 字母数字/连字符 run（≥2 字符）整词保留；CJK run 生成重叠二元组（bigram）——
// 中文无空格分词，bigram 是无外部分词器依赖的工业惯例近似。OR 语义匹配，上限 8 词防爆查询。
// 诚实边界：无停用词/无词权重，噪声二元组（如"警该"）存在但小语料 top-N 下可接受；
// 真正的语义检索仍属 pgvector 升级切片（契约既有登记）。

const maxInjectionTerms = 8

// extractInjectionTerms 把自由文本拆成检索词集（去重保序，上限 maxInjectionTerms）。
func extractInjectionTerms(query string) []string {
	terms := make([]string, 0, maxInjectionTerms)
	seen := map[string]struct{}{}
	add := func(term string) {
		term = strings.TrimSpace(term)
		if term == "" {
			return
		}
		if _, ok := seen[term]; ok {
			return
		}
		if len(terms) >= maxInjectionTerms {
			return
		}
		seen[term] = struct{}{}
		terms = append(terms, term)
	}
	var ascii strings.Builder
	var cjk []rune
	flushASCII := func() {
		if ascii.Len() >= 2 {
			add(ascii.String())
		}
		ascii.Reset()
	}
	flushCJK := func() {
		// 重叠二元组；2 字 run 的二元组即其本身
		for i := 0; i+2 <= len(cjk); i++ {
			add(string(cjk[i : i+2]))
		}
		cjk = cjk[:0]
	}
	for _, r := range query {
		switch {
		case unicode.Is(unicode.Han, r) || unicode.Is(unicode.Hiragana, r) || unicode.Is(unicode.Katakana, r) || unicode.Is(unicode.Hangul, r):
			flushASCII()
			cjk = append(cjk, r)
		case unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' || r == '_' || r == '.':
			flushCJK()
			ascii.WriteRune(r)
		default:
			flushASCII()
			flushCJK()
		}
	}
	flushASCII()
	flushCJK()
	return terms
}
