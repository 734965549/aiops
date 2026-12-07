package application

import (
	"context"
	"fmt"

	"github.com/734965549/aiops/internal/audit/domain"
)

// ChainVerifyResult 链校验结果。
type ChainVerifyResult struct {
	Scanned  int                 `json:"scanned"`
	Verified int                 `json:"verified"`
	FirstSeq int64               `json:"first_seq"`
	LastSeq  int64               `json:"last_seq"`
	Breaks   []domain.ChainBreak `json:"breaks"`
	Truncated bool               `json:"truncated"`
	// HeadTruncated 标记首扫描行 prev_hash 非空：链前缀已不在库
	// （保留清理或篡改——二者不可区分，见 ops/audit-contract.md §8 诚实登记）。
	HeadTruncated bool `json:"head_truncated"`
}

// ChainScanner 校验扫描端口（仓储实现）。
type ChainScanner interface {
	ListChained(ctx context.Context, afterSeq int64, limit int) ([]domain.OperationAudit, error)
}

// VerifyChain 顺序扫描链式审计并重算哈希（批次 N3b）。
// 规则：prev_hash 必须等于前一条 entry_hash（链首前条为空串）；
// entry_hash 必须等于按规范重算值。maxEntries<=0 表示全量。
func VerifyChain(ctx context.Context, scanner ChainScanner, maxEntries int) (*ChainVerifyResult, error) {
	result := &ChainVerifyResult{Breaks: []domain.ChainBreak{}}
	prevHash := ""
	var afterSeq int64
	const batch = 500
	for {
		if maxEntries > 0 && result.Scanned >= maxEntries {
			result.Truncated = true
			break
		}
		limit := batch
		if maxEntries > 0 && result.Scanned+limit > maxEntries {
			limit = maxEntries - result.Scanned
		}
		rows, err := scanner.ListChained(ctx, afterSeq, limit)
		if err != nil {
			return nil, err
		}
		if len(rows) == 0 {
			break
		}
		for _, row := range rows {
			result.Scanned++
			if result.FirstSeq == 0 {
				result.FirstSeq = row.ChainSeq
				// 链头语义：首扫描行无法验证 prev_hash 连续性（前缀可能已被保留清理移除）。
				// prev_hash 非空标记 head_truncated 供人工研判；连续性校验从第二行起生效，
				// entry_hash 自一致性对全部行生效（存量内容的篡改证据不弱化）。
				if row.PrevHash != "" {
					result.HeadTruncated = true
				}
				prevHash = row.EntryHash
				result.LastSeq = row.ChainSeq
				if !domain.VerifyChainLink(row.ResourceType, row.ResourceID, row.Action,
					row.UserID, row.Payload, row.CreatedAt, row.PrevHash, row.EntryHash) {
					result.Breaks = append(result.Breaks, domain.ChainBreak{
						AuditID: row.ID, Reason: fmt.Sprintf("entry_hash mismatch at chain_seq %d", row.ChainSeq),
					})
				} else {
					result.Verified++
				}
				afterSeq = row.ChainSeq
				continue
			}
			result.LastSeq = row.ChainSeq
			if row.PrevHash != prevHash {
				result.Breaks = append(result.Breaks, domain.ChainBreak{
					AuditID: row.ID, Reason: fmt.Sprintf("prev_hash mismatch at chain_seq %d", row.ChainSeq),
				})
			} else if !domain.VerifyChainLink(row.ResourceType, row.ResourceID, row.Action,
				row.UserID, row.Payload, row.CreatedAt, row.PrevHash, row.EntryHash) {
				result.Breaks = append(result.Breaks, domain.ChainBreak{
					AuditID: row.ID, Reason: fmt.Sprintf("entry_hash mismatch at chain_seq %d", row.ChainSeq),
				})
			} else {
				result.Verified++
			}
			prevHash = row.EntryHash
			afterSeq = row.ChainSeq
		}
		if len(rows) < limit {
			break
		}
	}
	return result, nil
}
