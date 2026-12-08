package application

// 批次 W8b RAG-lite 分片检索测试。

import (
	"context"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/734965549/aiops/internal/knowledge/domain"
)

func TestShardMarkdownByHeadings(t *testing.T) {
	// 三个小节各自约 300 字符：两两无法同片（600 上限），验证标题边界切分而非按字符腰斩。
	section := strings.Repeat("数据库连接池耗尽处置步骤说明。", 20)
	content := "# 概述\n" + section + "\n\n# 步骤\n" + section + "\n\n# 验证\n" + section
	shards := shardMarkdown(content, 600)
	if len(shards) != 3 {
		t.Fatalf("expected 3 heading-boundary shards, got %d", len(shards))
	}
	for i, shard := range shards {
		if utf8.RuneCountInString(shard) > 600 {
			t.Fatalf("shard %d exceeds bound: %d chars", i, utf8.RuneCountInString(shard))
		}
	}
	if !strings.HasPrefix(strings.TrimSpace(shards[1]), "# 步骤") {
		t.Fatalf("shard 1 should start at heading boundary, got %q", shards[1][:20])
	}
}

func TestShardMarkdownSmallSectionsMerge(t *testing.T) {
	// 小节总体未超限时应合并为单分片——避免碎屑分片浪费 prompt 预算。
	content := "# 概述\n简短。\n\n# 步骤\n简短。"
	shards := shardMarkdown(content, 600)
	if len(shards) != 1 {
		t.Fatalf("small sections should merge into one shard, got %d", len(shards))
	}
}

func TestShardMarkdownSmallDocSingleShard(t *testing.T) {
	shards := shardMarkdown("简短正文。", 600)
	if len(shards) != 1 {
		t.Fatalf("expected single shard, got %d", len(shards))
	}
}

func TestShardMarkdownOversizedSectionHardSplit(t *testing.T) {
	long := strings.Repeat("数据库连接池耗尽排查步骤详细说明。", 60) // 远超 600 字符
	shards := shardMarkdown(long, 600)
	if len(shards) < 2 {
		t.Fatalf("oversized section should hard-split, got %d shards", len(shards))
	}
	for i, shard := range shards {
		if utf8.RuneCountInString(shard) > 600 {
			t.Fatalf("shard %d exceeds bound: %d chars", i, utf8.RuneCountInString(shard))
		}
	}
	// 重叠窗口：相邻分片应有内容衔接（非首分片开头应在前一分片尾部出现）
	if len(shards) >= 2 {
		r0 := []rune(shards[0])
		tail := string(r0[len(r0)-40:])
		if !strings.Contains(shards[1], tail[:20]) {
			t.Fatal("adjacent shards should overlap for context continuity")
		}
	}
}

func TestShardMarkdownEmptyContent(t *testing.T) {
	if shards := shardMarkdown("  ", 600); shards != nil {
		t.Fatalf("empty content should yield nil, got %v", shards)
	}
}

func TestKeywordTermsFiltersNoise(t *testing.T) {
	terms := keywordTerms("MySQL 连接池, 耗尽!")
	found := map[string]bool{}
	for _, term := range terms {
		found[term] = true
	}
	if !found["mysql"] || !found["连接池"] || !found["耗尽"] {
		t.Fatalf("expected normalized terms, got %v", terms)
	}
	for _, term := range terms {
		if len([]rune(term)) < 2 {
			t.Fatalf("single-char noise should be filtered: %q", term)
		}
	}
}

func TestScoreShardCountsOccurrences(t *testing.T) {
	score := scoreShard("mysql 连接池 mysql 连接池", []string{"mysql", "连接池"})
	if score != 4 {
		t.Fatalf("expected 4 hits, got %d", score)
	}
	if scoreShard("无关内容", []string{"mysql"}) != 0 {
		t.Fatal("unrelated shard should score 0")
	}
}

func TestBestExcerptPicksHighestScoringShard(t *testing.T) {
	content := "# 概述\n一般性介绍。\n\n# 处置\nmysql 连接池耗尽时 mysql 重启。\n\n# 其它\n无关内容。"
	excerpt, score := bestExcerpt(content, "", keywordTerms("mysql"))
	if !strings.Contains(excerpt, "连接池耗尽") {
		t.Fatalf("should pick the mysql-dense shard, got %q", excerpt)
	}
	if score < 2 {
		t.Fatalf("expected score >= 2, got %d", score)
	}
}

func TestBestExcerptEmptyContentFallsBackToSummary(t *testing.T) {
	excerpt, score := bestExcerpt("", "摘要兜底", keywordTerms("mysql"))
	if excerpt != "摘要兜底" || score != 0 {
		t.Fatalf("expected summary fallback, got %q score %d", excerpt, score)
	}
}

func TestSearchPublishedExcerptsRanksByScore(t *testing.T) {
	docs := newMemDocRepo()
	svc := NewDocumentService(docs, newMemVersionRepo(), nil)
	actor := Actor{UserID: "u-1"}
	// 强命中文档
	strong, err := svc.Create(context.Background(), actor, DocumentInput{
		Title: "mysql 处置手册", ContentMD: "# 处置\nmysql mysql mysql 连接池。",
	})
	if err != nil {
		t.Fatalf("create strong: %v", err)
	}
	// 弱命中文档
	weak, err := svc.Create(context.Background(), actor, DocumentInput{
		Title: "mysql 简介", ContentMD: "# 介绍\nmysql 是数据库。",
	})
	if err != nil {
		t.Fatalf("create weak: %v", err)
	}
	for _, doc := range []*domain.Document{strong, weak} {
		if _, err := svc.TransitionStatus(context.Background(), actor, doc.DocumentID, domain.StatusPublished); err != nil {
			t.Fatalf("publish: %v", err)
		}
	}
	excerpts, err := svc.SearchPublishedExcerpts(context.Background(), "mysql", 3)
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(excerpts) != 2 {
		t.Fatalf("expected 2 excerpts, got %d", len(excerpts))
	}
	if excerpts[0].DocumentID != strong.DocumentID {
		t.Fatalf("strong doc should rank first, got %s", excerpts[0].DocumentID)
	}
	if excerpts[0].Score <= excerpts[1].Score {
		t.Fatalf("scores should be descending: %v vs %v", excerpts[0].Score, excerpts[1].Score)
	}
}

func TestSearchPublishedExcerptsDraftsExcluded(t *testing.T) {
	docs := newMemDocRepo()
	svc := NewDocumentService(docs, newMemVersionRepo(), nil)
	if _, err := svc.Create(context.Background(), Actor{UserID: "u-1"}, DocumentInput{
		Title: "mysql 草稿", ContentMD: "mysql mysql",
	}); err != nil {
		t.Fatalf("create: %v", err)
	}
	excerpts, err := svc.SearchPublishedExcerpts(context.Background(), "mysql", 3)
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(excerpts) != 0 {
		t.Fatalf("draft documents must never enter injection retrieval, got %d", len(excerpts))
	}
}

func TestSearchPublishedExcerptsEmptyKeyword(t *testing.T) {
	docs := newMemDocRepo()
	svc := NewDocumentService(docs, newMemVersionRepo(), nil)
	out, err := svc.SearchPublishedExcerpts(context.Background(), "  ", 3)
	if err != nil || out != nil {
		t.Fatalf("empty keyword should yield nil, got %v err %v", out, err)
	}
}

func TestSearchPublishedExcerptsLimitRespected(t *testing.T) {
	docs := newMemDocRepo()
	svc := NewDocumentService(docs, newMemVersionRepo(), nil)
	actor := Actor{UserID: "u-1"}
	for i := 0; i < 5; i++ {
		doc, err := svc.Create(context.Background(), actor, DocumentInput{
			Title: "mysql 文档", ContentMD: "mysql 内容",
		})
		if err != nil {
			t.Fatalf("create: %v", err)
		}
		if _, err := svc.TransitionStatus(context.Background(), actor, doc.DocumentID, domain.StatusPublished); err != nil {
			t.Fatalf("publish: %v", err)
		}
	}
	out, err := svc.SearchPublishedExcerpts(context.Background(), "mysql", 2)
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(out) != 2 {
		t.Fatalf("limit 2 should cap results, got %d", len(out))
	}
}
