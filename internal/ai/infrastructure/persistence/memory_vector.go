package persistence

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/ai/domain"
)

// memory_vector.go 批次 14A：pgvector 向量检索持久层。
//
// 三态可用性语义（fail-soft 闭环）：
//   - 列不存在（扩展缺失/迁移降级）→ 向量路径整体禁用，检索回落关键词；
//   - 探测本身失败 → 保守禁用（宁可降级不可误写不存在的列）；
//   - 探测结果进程内缓存一次——列状态运行期不变更（变更需重启+迁移评审）。

// marshalVector float32 切片 → pgvector 文本字面量 [a,b,c]。
// 精度保留 6 位小数——余弦相似度区分度远低于此精度量级。
func marshalVector(v []float32) string {
	var b strings.Builder
	b.WriteByte('[')
	for i, f := range v {
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, "%g", f)
	}
	b.WriteByte(']')
	return b.String()
}

// VectorAvailable 探测 embedding 列存在性（迁移 0098 条件化创建的运行期镜像）。
// 结果缓存一次；探测错误按不可用计（fail-closed 方向：不误写可能不存在的列）。
func (r *MemoryCaseRepository) VectorAvailable(ctx context.Context) bool {
	if r == nil || r.db == nil {
		return false
	}
	r.vectorProbeOnce.Do(func() {
		var count int64
		err := r.db.WithContext(ctx).Raw(
			"SELECT count(*) FROM information_schema.columns WHERE table_name = 'ai_memory_case' AND column_name = 'embedding'").
			Scan(&count).Error
		r.vectorAvailable = err == nil && count > 0
	})
	return r.vectorAvailable
}

// SaveEmbedding 写入单条案例的嵌入向量。列缺失/向量非法即错误——调用方降级不阻塞主链路。
// 原生 Exec 说明：vector 类型无 GORM 标量映射且需 ?::vector 显式转换，无法走 hook 链路；
// updated_at 由参数手动维护（与 embedded_at 同刻——嵌入写即行变更）。
func (r *MemoryCaseRepository) SaveEmbedding(ctx context.Context, caseID, userID string, vector []float32, model string, at time.Time) error {
	if r == nil || r.db == nil {
		return errors.New("ai memory repository is not configured")
	}
	if len(vector) == 0 {
		return errors.New("embedding vector is empty")
	}
	res := r.db.WithContext(ctx).Exec(
		"UPDATE ai_memory_case SET embedding = ?::vector, embedding_model = ?, embedded_at = ?, updated_at = ? WHERE case_id = ? AND user_id = ?",
		marshalVector(vector), strings.TrimSpace(model), at, at, strings.TrimSpace(caseID), strings.TrimSpace(userID))
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return errors.New("ai memory case not found for embedding write")
	}
	return nil
}

// ListUnembedded 扫描待嵌入案例（回填用）：active 且 embedding 为 NULL。
// NULL 判定即幂等游标——成功嵌入的行自然退出扫描集，无需额外状态列。
func (r *MemoryCaseRepository) ListUnembedded(ctx context.Context, limit int) ([]domain.MemoryCase, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("ai memory repository is not configured")
	}
	if limit <= 0 {
		limit = 50
	}
	// embedding IS NULL 在列存在时才合法——调用方须先 VectorAvailable 门控。
	var rows []memoryCaseModel
	err := r.db.WithContext(ctx).
		Where("status = ? AND embedding IS NULL", string(domain.MemoryCaseStatusActive)).
		Order("updated_at ASC").
		Limit(limit).
		Find(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make([]domain.MemoryCase, 0, len(rows))
	for i := range rows {
		c, err := toMemoryCaseDomain(&rows[i])
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, nil
}

// memoryCaseWithDistance 嵌入模型结构体携带距离伪列——
// 单查询对齐行与距离，无并发漂移面。
type memoryCaseWithDistance struct {
	memoryCaseModel
	VectorDistance float64 `gorm:"column:vector_distance"`
}

// SearchByVector 余弦相似度检索：全表暴力扫描（无量纲列无索引——
// 记忆量级下代价可忽略，迁移注释已论证）。user 隔离与 active 门同关键词路径。
func (r *MemoryCaseRepository) SearchByVector(ctx context.Context, userID string, vector []float32, limit int) ([]domain.VectorCaseHit, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("ai memory repository is not configured")
	}
	userID = strings.TrimSpace(userID)
	if userID == "" || len(vector) == 0 {
		return nil, nil
	}
	if limit <= 0 || limit > domain.MemoryCaseMaxMatches {
		limit = domain.MemoryCaseMaxMatches
	}
	var rows []memoryCaseWithDistance
	err := r.db.WithContext(ctx).
		Table("ai_memory_case").
		Select("*, embedding <=> ?::vector AS vector_distance", marshalVector(vector)).
		Where("user_id = ? AND status = ? AND embedding IS NOT NULL", userID, string(domain.MemoryCaseStatusActive)).
		Order("vector_distance ASC").
		Limit(limit).
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make([]domain.VectorCaseHit, 0, len(rows))
	for i := range rows {
		c, err := toMemoryCaseDomain(&rows[i].memoryCaseModel)
		if err != nil {
			return nil, err
		}
		out = append(out, domain.VectorCaseHit{Case: c, Distance: rows[i].VectorDistance})
	}
	return out, nil
}
