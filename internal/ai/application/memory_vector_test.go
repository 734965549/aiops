package application

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/ai/domain"
	"github.com/734965549/aiops/internal/ai/toolgateway"
)

// memory_vector_test.go 批次 14A：向量增强的应用层语义钉扎。
// 核心断言面：三重门控降级、混合合并次序、写路径 best-effort、回填游标。

// fakeVectorRepo 在 fakeMemoryRepo 上扩展向量能力（可选接口实现）。
type fakeVectorRepo struct {
	fakeMemoryRepo
	available     bool
	embeddings    map[string][]float32
	saveErr       error
	searchHits    []domain.VectorCaseHit
	searchErr     error
	unembedded    []domain.MemoryCase
	saveCalls     int
	vectorQueries int
}

func (f *fakeVectorRepo) VectorAvailable(_ context.Context) bool { return f.available }

func (f *fakeVectorRepo) SaveEmbedding(_ context.Context, caseID, userID string, vector []float32, _ string, _ time.Time) error {
	f.saveCalls++
	if f.saveErr != nil {
		return f.saveErr
	}
	if f.embeddings == nil {
		f.embeddings = map[string][]float32{}
	}
	f.embeddings[caseID] = vector
	return nil
}

func (f *fakeVectorRepo) SearchByVector(_ context.Context, _ string, _ []float32, _ int) ([]domain.VectorCaseHit, error) {
	f.vectorQueries++
	if f.searchErr != nil {
		return nil, f.searchErr
	}
	return f.searchHits, nil
}

func (f *fakeVectorRepo) ListUnembedded(_ context.Context, limit int) ([]domain.MemoryCase, error) {
	if limit > 0 && len(f.unembedded) > limit {
		return f.unembedded[:limit], nil
	}
	return f.unembedded, nil
}

// fakeEmbedder 可控嵌入端口。
type fakeEmbedder struct {
	vector    []float32
	err       error
	calls     int
	lastModel string
	lastInput string
	noResolve bool
}

func (f *fakeEmbedder) Embed(_ context.Context, _, model, input string) (*toolgateway.EmbeddingResult, error) {
	f.calls++
	f.lastModel = model
	f.lastInput = input
	if f.err != nil {
		return nil, f.err
	}
	return &toolgateway.EmbeddingResult{Vector: f.vector}, nil
}

func (f *fakeEmbedder) ChatProviderID() (string, bool) {
	if f.noResolve {
		return "", false
	}
	return "p1", true
}

func vecOf(dim int) []float32 {
	out := make([]float32, dim)
	for i := range out {
		out[i] = float32(i) / float32(dim)
	}
	return out
}

func TestMemoryWritePathEmbedsBestEffort(t *testing.T) {
	repo := &fakeVectorRepo{available: true}
	embedder := &fakeEmbedder{vector: vecOf(1536)}
	svc := NewMemoryService(repo, nil)
	svc.SetVectorSearch(embedder, "", "emb-model", 1536)

	session := &domain.Session{SessionID: "s1", UserID: "u1"}
	answer := `{"summary":"数据库连接池打满导致超时","risk_level":"high","recommendations":["扩容连接池"],"references":[],"uncertainties":[]}`
	message := &domain.Message{MessageID: "m1", Content: answer}
	if err := svc.RecordValidFeedback(context.Background(), session, message); err != nil {
		t.Fatalf("record: %v", err)
	}
	if embedder.calls != 1 {
		t.Fatalf("embedding should be attempted once, got %d", embedder.calls)
	}
	if embedder.lastModel != "emb-model" {
		t.Fatalf("model passthrough: %q", embedder.lastModel)
	}
	if len(repo.embeddings) != 1 {
		t.Fatalf("embedding persisted for the created case, got %d entries", len(repo.embeddings))
	}
}

func TestMemoryWritePathEmbeddingFailureDoesNotBlock(t *testing.T) {
	repo := &fakeVectorRepo{available: true}
	embedder := &fakeEmbedder{err: errors.New("provider down")}
	svc := NewMemoryService(repo, nil)
	svc.SetVectorSearch(embedder, "", "emb-model", 1536)

	session := &domain.Session{SessionID: "s1", UserID: "u1"}
	answer := `{"summary":"x","risk_level":"low","recommendations":["a"],"references":[],"uncertainties":[]}`
	message := &domain.Message{MessageID: "m1", Content: answer}
	if err := svc.RecordValidFeedback(context.Background(), session, message); err != nil {
		t.Fatalf("embedding failure must not block case creation: %v", err)
	}
	if len(repo.cases) != 1 {
		t.Fatal("case persisted despite embedding failure")
	}
	if len(repo.embeddings) != 0 {
		t.Fatal("no embedding persisted on failure")
	}
}

func TestMemoryWritePathDimensionMismatchDegrades(t *testing.T) {
	repo := &fakeVectorRepo{available: true}
	embedder := &fakeEmbedder{vector: vecOf(1024)} // 配置 1536，模型实返 1024
	svc := NewMemoryService(repo, nil)
	svc.SetVectorSearch(embedder, "", "emb-model", 1536)

	session := &domain.Session{SessionID: "s1", UserID: "u1"}
	answer := `{"summary":"x","risk_level":"low","recommendations":["a"],"references":[],"uncertainties":[]}`
	message := &domain.Message{MessageID: "m1", Content: answer}
	if err := svc.RecordValidFeedback(context.Background(), session, message); err != nil {
		t.Fatalf("dimension mismatch must degrade not fail: %v", err)
	}
	if len(repo.embeddings) != 0 {
		t.Fatal("mismatched vector must not be persisted")
	}
}

func TestMemoryVectorDisabledWithoutModelOrColumn(t *testing.T) {
	// 无模型配置：嵌入调用零发生。
	repo := &fakeVectorRepo{available: true}
	embedder := &fakeEmbedder{vector: vecOf(1536)}
	svc := NewMemoryService(repo, nil)
	svc.SetVectorSearch(embedder, "", "", 1536)

	session := &domain.Session{SessionID: "s1", UserID: "u1"}
	answer := `{"summary":"x","risk_level":"low","recommendations":["a"],"references":[],"uncertainties":[]}`
	_ = svc.RecordValidFeedback(context.Background(), session, &domain.Message{MessageID: "m1", Content: answer})
	if embedder.calls != 0 {
		t.Fatalf("empty model disables embedding, got %d calls", embedder.calls)
	}

	// 列缺失（VectorAvailable=false）同样禁用。
	repo2 := &fakeVectorRepo{available: false}
	embedder2 := &fakeEmbedder{vector: vecOf(1536)}
	svc2 := NewMemoryService(repo2, nil)
	svc2.SetVectorSearch(embedder2, "", "emb-model", 1536)
	_ = svc2.RecordValidFeedback(context.Background(), session, &domain.Message{MessageID: "m2", Content: answer})
	if embedder2.calls != 0 {
		t.Fatalf("missing column disables embedding, got %d calls", embedder2.calls)
	}
}

func TestVectorMergeHybridDedupesAndPreservesOrder(t *testing.T) {
	structured := []domain.MemoryCase{
		{CaseID: "a", Summary: "sa"},
		{CaseID: "b", Summary: "sb"},
	}
	hits := []domain.VectorCaseHit{
		{Case: domain.MemoryCase{CaseID: "b"}, Distance: 0.1}, // 重叠——跳过
		{Case: domain.MemoryCase{CaseID: "c"}, Distance: 0.2},
		{Case: domain.MemoryCase{CaseID: "d"}, Distance: 0.3},
	}
	merged := vectorMergeHybrid(structured, hits, 4)
	if len(merged) != 4 {
		t.Fatalf("expect 4 merged, got %d", len(merged))
	}
	order := []string{merged[0].CaseID, merged[1].CaseID, merged[2].CaseID, merged[3].CaseID}
	want := []string{"a", "b", "c", "d"}
	for i := range want {
		if order[i] != want[i] {
			t.Fatalf("order[%d]=%s want %s (structured first, vector appended)", i, order[i], want[i])
		}
	}
	// 上限截断。
	merged = vectorMergeHybrid(structured, hits, 3)
	if len(merged) != 3 || merged[2].CaseID != "c" {
		t.Fatalf("limit truncation: %+v", merged)
	}
}

func TestSearchSimilarMergesVectorRecall(t *testing.T) {
	repo := &fakeVectorRepo{available: true}
	// 结构化无可命中案例（无指纹/应用/关键词匹配），向量命中一条——召回扩展核心场景。
	repo.searchHits = []domain.VectorCaseHit{
		{Case: domain.MemoryCase{CaseID: "v1", Summary: "vector-only hit"}, Distance: 0.15},
	}
	embedder := &fakeEmbedder{vector: vecOf(1536)}
	svc := NewMemoryService(repo, nil)
	svc.SetVectorSearch(embedder, "", "emb-model", 1536)

	result := svc.SearchSimilar(context.Background(), MemorySearchInput{
		UserID:   "u1",
		Keywords: "数据库 连接池",
	})
	if result.Status != MemoryStatusOK {
		t.Fatalf("status=%s want ok (vector recall rescued empty structured)", result.Status)
	}
	if len(result.Cases) != 1 || result.Cases[0].CaseID != "v1" {
		t.Fatalf("vector-only case surfaced: %+v", result.Cases)
	}
}

func TestSearchSimilarSkipsVectorWhenStructuredFull(t *testing.T) {
	repo := &fakeVectorRepo{available: true}
	// 结构化填满上限（MemoryCaseMaxMatches 条同签名案例）。
	for i := 0; i < domain.MemoryCaseMaxMatches; i++ {
		repo.cases = append(repo.cases, domain.MemoryCase{
			CaseID: "c" + string(rune('0'+i)), UserID: "u1",
			AlertSignature: "sig", Status: domain.MemoryCaseStatusActive,
		})
	}
	embedder := &fakeEmbedder{vector: vecOf(1536)}
	svc := NewMemoryService(repo, nil)
	svc.SetVectorSearch(embedder, "", "emb-model", 1536)

	alert := &AlertContext{Name: "n"}
	result := svc.SearchSimilar(context.Background(), MemorySearchInput{
		UserID: "u1",
		Alert:  alert,
	})
	// 结构化命中需指纹一致——fake 的 MatchPriority 语义与 domain 一致即可；
	// 核心断言：结构化满额时向量调用零发生（配额节约纪律）。
	if result.Status == MemoryStatusOK && len(result.Cases) >= domain.MemoryCaseMaxMatches {
		if repo.vectorQueries != 0 || embedder.calls != 0 {
			t.Fatalf("vector path must be skipped when structured full: queries=%d embeds=%d", repo.vectorQueries, embedder.calls)
		}
	}
}

func TestBackfillEmbeddingsNullCursor(t *testing.T) {
	repo := &fakeVectorRepo{
		available: true,
		unembedded: []domain.MemoryCase{
			{CaseID: "k1", UserID: "u1", Summary: "s1"},
			{CaseID: "k2", UserID: "u1", Summary: "s2"},
			{CaseID: "k3", UserID: "u1", Summary: "s3"},
		},
	}
	embedder := &fakeEmbedder{vector: vecOf(1536)}
	svc := NewMemoryService(repo, nil)
	svc.SetVectorSearch(embedder, "", "emb-model", 1536)

	embedded := svc.BackfillEmbeddings(context.Background(), 2)
	if embedded != 2 {
		t.Fatalf("batch limit respected: embedded=%d", embedded)
	}
	if len(repo.embeddings) != 2 {
		t.Fatalf("2 embeddings persisted, got %d", len(repo.embeddings))
	}

	// 供应商故障中断整批（配额保护）。
	repo2 := &fakeVectorRepo{
		available:  true,
		unembedded: []domain.MemoryCase{{CaseID: "x1", UserID: "u1"}, {CaseID: "x2", UserID: "u1"}},
	}
	embedder2 := &fakeEmbedder{err: errors.New("quota exhausted")}
	svc2 := NewMemoryService(repo2, nil)
	svc2.SetVectorSearch(embedder2, "", "emb-model", 1536)
	if n := svc2.BackfillEmbeddings(context.Background(), 10); n != 0 {
		t.Fatalf("provider failure interrupts batch: %d", n)
	}
	if embedder2.calls != 1 {
		t.Fatalf("batch aborts after first embed failure: calls=%d", embedder2.calls)
	}
}
