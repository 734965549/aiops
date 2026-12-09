package application

// RAG-lite 正文分片检索（批次 W8b）。
//
// 设计口径（入 ops/knowledge-contract.md）：
//   - 无向量检索——pgvector/embedding 按计划推迟 W13；本实现是确定性关键字分片匹配。
//   - 分片在查询时内存中进行，不落库：文档体量小（运维文档 KB 级），避免引入分片存储与一致性维护。
//   - 分片策略：优先按 markdown 标题（# 开头行）切分保持语义完整；超过 maxShardChars 的段落
//     硬切并保留 overlap 窗口，避免关键上下文在边界丢失。
//   - 打分确定性：统计分片内关键字各词项的大小写不敏感出现次数求和；并列按分片在文档中的位置靠前优先。
//   - 每文档取最优一个分片注入——保持文档多样性，避免单文档垄断 prompt 预算。

import (
	"context"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/734965549/aiops/internal/knowledge/domain"
)

const (
	// excerptShardChars 分片目标字符数：足够覆盖一个完整处置小节，又不致挤占 prompt 预算。
	excerptShardChars = 600
	// excerptOverlapChars 硬切时的重叠窗口。
	excerptOverlapChars = 80
)

// DocumentExcerpt 文档最优正文分片视图（批次 W8b）。
type DocumentExcerpt struct {
	DocumentID string   `json:"document_id"`
	Title      string   `json:"title"`
	Summary    string   `json:"summary"`
	Tags       []string `json:"tags"`
	Excerpt    string   `json:"excerpt"` // 最优分片原文（≤excerptShardChars）；正文为空时退化为摘要
	Score      int      `json:"score"`   // 关键字命中次数（可解释性——调用方/调试可见排序依据）
}

// shardMarkdown 将 markdown 正文切分为有界分片。
// 优先按标题边界聚合小节；单段落超限则硬切并保留重叠。
func shardMarkdown(content string, maxShardChars int) []string {
	content = strings.TrimSpace(content)
	if content == "" {
		return nil
	}
	if maxShardChars <= 0 {
		maxShardChars = excerptShardChars
	}
	sections := splitByHeadings(content)
	out := make([]string, 0, len(sections))
	var buf strings.Builder
	flush := func() {
		if buf.Len() > 0 {
			out = append(out, strings.TrimSpace(buf.String()))
			buf.Reset()
		}
	}
	for _, section := range sections {
		sectionRunes := utf8.RuneCountInString(section)
		if sectionRunes > maxShardChars {
			flush()
			out = append(out, hardSplit(section, maxShardChars, excerptOverlapChars)...)
			continue
		}
		if utf8.RuneCountInString(buf.String())+sectionRunes+1 > maxShardChars {
			flush()
		}
		if buf.Len() > 0 {
			buf.WriteString("\n")
		}
		buf.WriteString(section)
	}
	flush()
	return out
}

// splitByHeadings 按 markdown 标题行切分正文（标题行归属其后的段落）。
func splitByHeadings(content string) []string {
	lines := strings.Split(content, "\n")
	sections := make([]string, 0, 8)
	var cur strings.Builder
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "#") && cur.Len() > 0 {
			sections = append(sections, cur.String())
			cur.Reset()
		}
		cur.WriteString(line + "\n")
	}
	if cur.Len() > 0 {
		sections = append(sections, cur.String())
	}
	return sections
}

// hardSplit 超长文本硬切（按 rune 计量，中文等多字节字符不按字节腰斩），相邻分片保留 overlap 字符重叠。
func hardSplit(text string, maxChars, overlap int) []string {
	runes := []rune(text)
	if len(runes) <= maxChars {
		return []string{strings.TrimSpace(text)}
	}
	out := make([]string, 0, len(runes)/maxChars+1)
	step := maxChars - overlap
	if step <= 0 {
		step = maxChars
	}
	for start := 0; start < len(runes); start += step {
		end := start + maxChars
		if end >= len(runes) {
			out = append(out, strings.TrimSpace(string(runes[start:])))
			break
		}
		out = append(out, strings.TrimSpace(string(runes[start:end])))
	}
	return out
}

// keywordTerms 提取关键字词项：按空白与常见标点切分，过滤单字符噪声。
func keywordTerms(keyword string) []string {
	parts := strings.FieldsFunc(keyword, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsPunct(r) || unicode.IsSymbol(r)
	})
	out := make([]string, 0, len(parts))
	seen := map[string]struct{}{}
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if len([]rune(p)) < 2 {
			continue
		}
		lower := strings.ToLower(p)
		if _, ok := seen[lower]; ok {
			continue
		}
		seen[lower] = struct{}{}
		out = append(out, lower)
	}
	return out
}

// scoreShard 统计分片中全部词项的大小写不敏感命中次数。
func scoreShard(shard string, terms []string) int {
	if len(terms) == 0 {
		return 0
	}
	lower := strings.ToLower(shard)
	score := 0
	for _, term := range terms {
		score += strings.Count(lower, term)
	}
	return score
}

// bestExcerpt 取文档正文最优分片；正文无命中时退化第一分片，正文为空退化为摘要。
func bestExcerpt(contentMD, summary string, terms []string) (string, int) {
	shards := shardMarkdown(contentMD, excerptShardChars)
	if len(shards) == 0 {
		return strings.TrimSpace(summary), 0
	}
	best, bestScore, bestIdx := shards[0], scoreShard(shards[0], terms), 0
	for i := 1; i < len(shards); i++ {
		if sc := scoreShard(shards[i], terms); sc > bestScore {
			best, bestScore, bestIdx = shards[i], sc, i
		}
	}
	_ = bestIdx // 位置并列规则已由顺序扫描天然保证（严格大于才替换）
	return best, bestScore
}

// SearchPublishedExcerpts RAG-lite 检索（批次 W8b）：
// published 文档 ILIKE 预筛取候选，逐文档正文分片打分取最优分片，按命中数降序返回。
// 与 SearchPublishedForInjection 的区别：后者只回摘要，本方法回正文最优分片供注入。
func (s *DocumentService) SearchPublishedExcerpts(ctx context.Context, keyword string, limit int) ([]DocumentExcerpt, error) {
	if s == nil || s.docs == nil {
		return nil, nil
	}
	if limit <= 0 || limit > 10 {
		limit = 3
	}
	keyword = strings.TrimSpace(keyword)
	if keyword == "" {
		return nil, nil
	}
	// 候选池宽于返回上限——预筛文档可能正文命中弱，宽池保证高分分片不漏。
	candidateLimit := limit * 3
	if candidateLimit > 30 {
		candidateLimit = 30
	}
	// 批次 X10：预筛分词化——X9 只改了 SearchPublishedForInjection，而 AI 注入实际走本方法，
	// 整句单模式预筛仍 0 命中（活体验收三轮发现）。分词 OR 语义与打分词项统一复用 extractInjectionTerms；
	// 无有效词（纯符号/单字符）回退单模式整串，保持短关键字行为不变。
	filter := domain.DocumentFilter{Status: string(domain.StatusPublished), Limit: candidateLimit}
	if terms := extractInjectionTerms(keyword); len(terms) > 0 {
		filter.Keywords = terms
	} else {
		filter.Keyword = keyword
	}
	docs, err := s.docs.List(ctx, filter)
	if err != nil {
		return nil, err
	}
	terms := extractInjectionTerms(keyword)
	if len(terms) == 0 {
		terms = keywordTerms(keyword)
	}
	out := make([]DocumentExcerpt, 0, len(docs))
	for i := range docs {
		excerpt, score := bestExcerpt(docs[i].ContentMD, docs[i].Summary, terms)
		if excerpt == "" {
			continue
		}
		out = append(out, DocumentExcerpt{
			DocumentID: docs[i].DocumentID, Title: docs[i].Title,
			Summary: docs[i].Summary, Tags: docs[i].Tags,
			Excerpt: excerpt, Score: score,
		})
	}
	// 确定性排序：命中数降序，并列按文档 ID 字典序（可重现）。
	for i := 0; i < len(out); i++ {
		for j := i + 1; j < len(out); j++ {
			if out[j].Score > out[i].Score ||
				(out[j].Score == out[i].Score && out[j].DocumentID < out[i].DocumentID) {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}
