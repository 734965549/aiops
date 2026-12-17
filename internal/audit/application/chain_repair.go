package application

import (
	"context"

	"github.com/734965549/aiops/internal/audit/domain"
)

// ChainRepairReport 重链修复报告（audit-verify -repair，2026-12-17）。
type ChainRepairReport struct {
	Scanned int `json:"scanned"`
	// AlreadyConsistent 现行微秒口径已自洽的行数（修复后写入或微秒对齐的 legacy 行）。
	AlreadyConsistent int `json:"already_consistent"`
	// LegacyAuthentic legacy 取证恢复命中行数：断链纯由纳秒/微秒精度缺陷造成，内容可信。
	LegacyAuthentic int `json:"legacy_authentic"`
	// LegacyPayloadVariant 是 LegacyAuthentic 中仅靠写时 payload 表示重建变体才命中的
	// 行数（2026-12-17 二轮修复：typed nil 复原/struct 字段序复原）——这些行叠加了
	// canonical 表示分歧，单独计数便于审计取证口径复盘。
	LegacyPayloadVariant int `json:"legacy_payload_variant"`
	// Unverifiable 既不满足现行口径也未命中 legacy 恢复窗口的行——重链会覆盖其
	// 原始哈希，存在抹除篡改证据的风险；未 force 时中止写回，必须人工研判。
	Unverifiable []string `json:"unverifiable"`
	// Rewritten 实际写回的行数（并发保留清理导致行消失时不计入）。
	Rewritten int `json:"rewritten"`
	// Aborted 为 true 表示存在 Unverifiable 且未指定 force：取证完成但未做任何写回。
	Aborted bool `json:"aborted"`
}

// RechainWriter 重链写回端口（仓储实现）。
type RechainWriter interface {
	RechainRows(ctx context.Context, updates []domain.ChainUpdate) (int, error)
}

// PayloadRebuilder 把回读 payload 重建为写时内存表示的候选变体（取证恢复用）。
// 返回 nil 表示该行不匹配本重建器模式。装配层（cmd/audit-verify）按 action 注册——
// 各重建器以 action 自过滤且相互独立，单行至多命中一个变体，不枚举组合；
// 若未来出现需要组合重建的模式，须先评审变体爆炸半径再扩展。
type PayloadRebuilder func(row domain.OperationAudit) map[string]any

// RepairChain 修复微秒精度缺陷写入的存量链化行（2026-12-17）。
//
// 两阶段：先全量扫描逐行取证（现行口径自洽 / legacy 恢复命中 / 不可验证），
// 同步按库内微秒时间增量重算整条链的新哈希；再分批事务写回。
// 链首行 prev_hash 保留原值（链头锚定语义不因其改变；前缀缺失证据不弱化）。
//
// 重算与写回都是确定性幂等操作：崩溃或并发干扰后可安全重跑。
// 注意：修复应与在线写入错开（维护窗口执行）；若修复期间有新行入链，
// 其 prev_hash 可能仍指向重链前的旧尾哈希——重跑一次修复即可收敛，verify 可确认。
func RepairChain(ctx context.Context, scanner ChainScanner, writer RechainWriter, batchSize int, force bool, rebuilders ...PayloadRebuilder) (*ChainRepairReport, error) {
	if batchSize <= 0 {
		batchSize = 500
	}
	report := &ChainRepairReport{Unverifiable: []string{}}
	updates, err := scanChainForRepair(ctx, scanner, batchSize, report, rebuilders)
	if err != nil {
		return nil, err
	}
	if len(report.Unverifiable) > 0 && !force {
		report.Aborted = true
		return report, nil
	}
	for i := 0; i < len(updates); i += batchSize {
		end := i + batchSize
		if end > len(updates) {
			end = len(updates)
		}
		n, werr := writer.RechainRows(ctx, updates[i:end])
		report.Rewritten += n
		if werr != nil {
			return report, werr
		}
	}
	return report, nil
}

// scanChainForRepair 流式扫描全部链化行，逐行取证分类并增量重算新链。
// 返回需要写回的更新集（已含新哈希不变的行被跳过，控制内存占用）。
func scanChainForRepair(ctx context.Context, scanner ChainScanner, batchSize int, report *ChainRepairReport, rebuilders []PayloadRebuilder) ([]domain.ChainUpdate, error) {
	updates := []domain.ChainUpdate{}
	prevHash := ""
	first := true
	var afterSeq int64
	for {
		rows, err := scanner.ListChained(ctx, afterSeq, batchSize)
		if err != nil {
			return nil, err
		}
		if len(rows) == 0 {
			break
		}
		for _, row := range rows {
			report.Scanned++
			classifyRepairRow(row, report, rebuilders)
			newPrev := row.PrevHash
			if !first {
				newPrev = prevHash
			}
			newEntry := domain.ComputeEntryHash(row.ResourceType, row.ResourceID, row.Action,
				row.UserID, row.Payload, row.CreatedAt, newPrev)
			if newPrev != row.PrevHash || newEntry != row.EntryHash {
				updates = append(updates, domain.ChainUpdate{
					AuditID: row.ID, PrevHash: newPrev, EntryHash: newEntry,
				})
			}
			prevHash = newEntry
			first = false
			afterSeq = row.ChainSeq
		}
		if len(rows) < batchSize {
			break
		}
	}
	return updates, nil
}

// classifyRepairRow 按现行口径与 legacy 取证恢复对单行分类计数。
func classifyRepairRow(row domain.OperationAudit, report *ChainRepairReport, rebuilders []PayloadRebuilder) {
	if domain.VerifyChainLink(row.ResourceType, row.ResourceID, row.Action,
		row.UserID, row.Payload, row.CreatedAt, row.PrevHash, row.EntryHash) {
		report.AlreadyConsistent++
		return
	}
	variants := []map[string]any{row.Payload}
	for _, rebuild := range rebuilders {
		if rebuild == nil {
			continue
		}
		if variant := rebuild(row); variant != nil {
			variants = append(variants, variant)
		}
	}
	if _, variantIdx, ok := domain.RecoverLegacyEntryHash(row.ResourceType, row.ResourceID, row.Action,
		row.UserID, variants, row.CreatedAt, row.PrevHash, row.EntryHash); ok {
		report.LegacyAuthentic++
		if variantIdx > 0 {
			report.LegacyPayloadVariant++
		}
		return
	}
	report.Unverifiable = append(report.Unverifiable, row.ID)
}
