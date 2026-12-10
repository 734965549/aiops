package application

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/ai/domain"
	"github.com/734965549/aiops/internal/ai/toolgateway"
	"github.com/734965549/aiops/pkg/logger"
)

// memory_vector.go 批次 14A：记忆检索的 pgvector 向量增强（可选能力）。
//
// 设计语义（契约 ops/ai-contract.md 同步登记）：
//   - 向量是纯增强路径：扩展缺失/模型未配/嵌入失败/维度错配全部降级关键词，
//     记忆主链路（沉淀+结构化检索）任何情况下不受影响；
//   - 嵌入文本 = summary + keywords + recommendations 拼接（确定性内容）；
//   - 混合检索 = 结构化召回 ∪ 向量召回按 case_id 去重——结构化 rank 优先，
//     向量距离作同 rank 内次序与纯向量命中（关键词未召回）的次序依据；
//   - 嵌入供应商复用类型 b 链（OpenAI 兼容 /embeddings），模型独立配置。

var (
	errEmbedNoProvider        = errors.New("no enabled type-b provider for embedding")
	errEmbedDimensionMismatch = errors.New("embedding dimension mismatch with configured dimension")
)

// MemoryVectorStore 是向量能力的持久层端口（persistence.MemoryCaseRepository 实现）。
// VectorAvailable 为运行期探测（列缺失即整体禁用）；其余方法仅在可用时被调用。
type MemoryVectorStore interface {
	VectorAvailable(ctx context.Context) bool
	SaveEmbedding(ctx context.Context, caseID, userID string, vector []float32, model string, at time.Time) error
	SearchByVector(ctx context.Context, userID string, vector []float32, limit int) ([]domain.VectorCaseHit, error)
	ListUnembedded(ctx context.Context, limit int) ([]domain.MemoryCase, error)
}

// SetVectorSearch 注入向量增强能力（装配层调用；不调用=纯关键词路径）。
// provider 为空时复用类型 b 首选解析（ChatProviderID 语义）。
func (s *MemoryService) SetVectorSearch(embedder toolgateway.EmbedClient, providerID, model string, dimension int) {
	if s == nil || embedder == nil || strings.TrimSpace(model) == "" {
		return
	}
	if dimension <= 0 {
		dimension = 1536
	}
	s.embedder = embedder
	s.embedProviderID = strings.TrimSpace(providerID)
	s.embedModel = strings.TrimSpace(model)
	s.embedDimension = dimension
}

// vectorStore 类型断言取向量仓储能力——fake/旧实现不满足时禁用（fail-soft）。
func (s *MemoryService) vectorStore() (MemoryVectorStore, bool) {
	if s == nil || s.repo == nil {
		return nil, false
	}
	vs, ok := s.repo.(MemoryVectorStore)
	return vs, ok
}

// vectorEnabled 向量路径总门：配置+仓储能力+列探测三重齐备。
func (s *MemoryService) vectorEnabled(ctx context.Context) (MemoryVectorStore, bool) {
	if s.embedder == nil || s.embedModel == "" {
		return nil, false
	}
	vs, ok := s.vectorStore()
	if !ok || !vs.VectorAvailable(ctx) {
		return nil, false
	}
	return vs, true
}

// memoryEmbeddingText 嵌入文本构造——与检索查询文本同域（问题描述空间）。
func memoryEmbeddingText(c domain.MemoryCase) string {
	parts := []string{c.Summary, c.Keywords, strings.Join(c.Recommendations, " ")}
	return strings.TrimSpace(strings.Join(parts, "\n"))
}

// embedText 单次嵌入调用——维度校验在此闭环（错配即弃用该次结果）。
func (s *MemoryService) embedText(ctx context.Context, text string) ([]float32, error) {
	providerID := s.embedProviderID
	if providerID == "" {
		resolver, ok := s.embedder.(interface{ ChatProviderID() (string, bool) })
		if !ok {
			return nil, errEmbedNoProvider
		}
		id, found := resolver.ChatProviderID()
		if !found {
			return nil, errEmbedNoProvider
		}
		providerID = id
	}
	result, err := s.embedder.Embed(ctx, providerID, s.embedModel, text)
	if err != nil {
		return nil, err
	}
	if len(result.Vector) != s.embedDimension {
		return nil, errEmbedDimensionMismatch
	}
	return result.Vector, nil
}

// embedCaseBestEffort 写路径嵌入：失败仅记日志——嵌入可后补（回填扫描 NULL 即游标），
// 案例本体已沉淀即主链路成功。
func (s *MemoryService) embedCaseBestEffort(ctx context.Context, c domain.MemoryCase) {
	vs, ok := s.vectorEnabled(ctx)
	if !ok {
		return
	}
	vector, err := s.embedText(ctx, memoryEmbeddingText(c))
	if err != nil {
		logger.From(ctx).Warn("ai memory embedding write degraded",
			logger.String("case_id", c.CaseID), logger.Error(err))
		return
	}
	if err := vs.SaveEmbedding(ctx, c.CaseID, c.UserID, vector, s.embedModel, s.now()); err != nil {
		logger.From(ctx).Warn("ai memory embedding persist degraded",
			logger.String("case_id", c.CaseID), logger.Error(err))
	}
}

// vectorMergeHybrid 混合检索合并：结构化结果优先保序，
// 纯向量命中按距离升序补足到上限——向量召回扩展（关键词未命中但语义相近）
// 是向量增强的核心价值，排序保守（不插队结构化高优先级命中）。
func vectorMergeHybrid(structured []domain.MemoryCase, hits []domain.VectorCaseHit, limit int) []domain.MemoryCase {
	if limit <= 0 {
		limit = domain.MemoryCaseMaxMatches
	}
	seen := map[string]bool{}
	out := make([]domain.MemoryCase, 0, limit)
	for _, c := range structured {
		if len(out) >= limit {
			return out
		}
		seen[c.CaseID] = true
		out = append(out, c)
	}
	for _, h := range hits {
		if len(out) >= limit {
			return out
		}
		if seen[h.Case.CaseID] {
			continue
		}
		seen[h.Case.CaseID] = true
		out = append(out, h.Case)
	}
	return out
}

// vectorRecall 向量召回通道：嵌入查询文本+向量检索。任一环节失败返回 nil——
// 调用方按无向量增强处理（关键词结果兜底），错误不向上传播。
func (s *MemoryService) vectorRecall(ctx context.Context, vs MemoryVectorStore, in MemorySearchInput) []domain.VectorCaseHit {
	queryText := strings.TrimSpace(strings.Join([]string{
		in.Keywords, alertName(in.Alert), in.Context.ResourceType,
	}, " "))
	if queryText == "" {
		return nil
	}
	vector, err := s.embedText(ctx, queryText)
	if err != nil {
		logger.From(ctx).Warn("ai memory vector query embedding degraded", logger.Error(err))
		return nil
	}
	hits, err := vs.SearchByVector(ctx, strings.TrimSpace(in.UserID), vector, domain.MemoryCaseMaxMatches)
	if err != nil {
		logger.From(ctx).Warn("ai memory vector search degraded", logger.Error(err))
		return nil
	}
	return hits
}

// BackfillEmbeddings 回填未嵌入案例（启动后后台执行一次+周期补充由装配层驱动）。
// NULL 游标幂等——重复执行安全；单条失败跳过不阻塞批次；返回本轮嵌入条数。
func (s *MemoryService) BackfillEmbeddings(ctx context.Context, batch int) int {
	vs, ok := s.vectorEnabled(ctx)
	if !ok {
		return 0
	}
	if batch <= 0 {
		batch = 20
	}
	cases, err := vs.ListUnembedded(ctx, batch)
	if err != nil {
		logger.From(ctx).Warn("ai memory backfill scan degraded", logger.Error(err))
		return 0
	}
	embedded := 0
	for _, c := range cases {
		if ctx.Err() != nil {
			break
		}
		vector, err := s.embedText(ctx, memoryEmbeddingText(c))
		if err != nil {
			// 嵌入供应商故障时整批后续大概率同失败——中断节约配额。
			logger.From(ctx).Warn("ai memory backfill embed degraded", logger.Error(err))
			break
		}
		if err := vs.SaveEmbedding(ctx, c.CaseID, c.UserID, vector, s.embedModel, s.now()); err != nil {
			logger.From(ctx).Warn("ai memory backfill persist degraded",
				logger.String("case_id", c.CaseID), logger.Error(err))
			continue
		}
		embedded++
	}
	return embedded
}

// StartEmbeddingBackfillLoop 周期回填驱动（装配层以 goroutine 启动）。
// 启动即执行一轮（覆盖停机期间未嵌入存量），其后按 interval 补扫；
// 向量路径整体禁用时直接返回不占资源。间隔默认 10 分钟——
// 嵌入是幂等补齐动作，频率无新鲜度语义（写路径同步嵌入已覆盖增量）。
func StartEmbeddingBackfillLoop(ctx context.Context, svc *MemoryService, interval time.Duration) {
	if svc == nil {
		return
	}
	if interval <= 0 {
		interval = 10 * time.Minute
	}
	// 首轮即时执行——向量禁用（无配置/无列）时内部零成本返回。
	svc.BackfillEmbeddings(ctx, 50)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			svc.BackfillEmbeddings(ctx, 50)
		}
	}
}
