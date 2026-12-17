// Package main 是审计哈希链校验/回填的独立工具（批次 N3b）。
//
// 用法：
//
//	go run ./cmd/audit-verify [-config configs/config.yaml] [-max 100000]
//	go run ./cmd/audit-verify -backfill [-batch 500]
//	go run ./cmd/audit-verify -repair [-force] [-batch 500]
//	go run ./cmd/audit-verify -archive <dir|file>
//
// -repair 模式（2026-12-17）修复微秒精度缺陷写入的存量链化行：
// 修复前 entry_hash 按纳秒 created_at 计算而 timestamptz 只存微秒，读回重算必失配。
// 本模式先逐行取证（legacy 恢复窗口命中即证明内容未被篡改），再按库内微秒时间重链写回；
// 存在无法取证解释的行时必须人工研判后加 -force 才会写回（退出码 3 中止）。
// 幂等可重跑；建议在低写入窗口执行，修复后运行默认校验确认 chain intact。
//
// -archive 模式（批次 W1c）离线校验保留清理前导出的归档文件：
// 复用 VerifyChain 同一实现，entry_hash 自一致性与 prev_hash 连续性语义不变；
// 归档首行 prev_hash 非空属预期（head_truncated——归档段本就起于链中段）。
//
// 默认模式顺序扫描链式审计条目，重算哈希并检查链连续性，发现断点非零退出；
// -backfill 模式为迁移前存量行（chain_seq IS NULL）按 id 升序补链，幂等可重复执行。
// 存量回填不在 SQL 迁移内执行的原因：canonical JSON 无法在 SQL 中确定性复现
// （见 ops/audit-contract.md §8）。
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"time"

	auditapp "github.com/734965549/aiops/internal/audit/application"
	auditpg "github.com/734965549/aiops/internal/audit/infrastructure/persistence"
	"github.com/734965549/aiops/pkg/config"
	"github.com/734965549/aiops/pkg/database"
	"github.com/734965549/aiops/pkg/logger"
)

func main() {
	configPath := flag.String("config", "", "path to config file (default: ./configs/config.yaml)")
	maxEntries := flag.Int("max", 0, "max entries to scan (0 = full scan)")
	backfill := flag.Bool("backfill", false, "backfill legacy rows into the hash chain")
	repair := flag.Bool("repair", false, "forensically verify and rechain rows written with the nanosecond precision defect")
	force := flag.Bool("force", false, "rechain even when rows fail forensic recovery (manual judgment required)")
	batchSize := flag.Int("batch", 500, "backfill/repair batch size")
	archive := flag.String("archive", "", "verify exported archive (.jsonl file or directory) instead of the database")
	flag.Parse()

	cfg, err := config.Load(*configPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "load config: %v\n", err)
		os.Exit(1)
	}
	if err := logger.Init(logger.Options{
		Level: cfg.Logger.Level, Format: cfg.Logger.Format, Output: cfg.Logger.Output,
		AppEnv: cfg.App.Env, ServiceName: cfg.App.Name, FilePath: cfg.Logger.FilePath,
		MaxSizeMB: cfg.Logger.MaxSizeMB, MaxBackups: cfg.Logger.MaxBackups, MaxAgeDays: cfg.Logger.MaxAgeDays,
	}); err != nil {
		fmt.Fprintf(os.Stderr, "init logger: %v\n", err)
		os.Exit(1)
	}
	defer logger.Sync()

	ctx := context.Background()
	// -archive 模式不连数据库：归档是纯离线证据，校验必须可在无库环境执行。
	if *archive != "" {
		os.Exit(runVerifyArchive(ctx, *archive, *maxEntries))
	}
	db, err := database.NewPostgres(ctx, cfg.Database, cfg.App.Timezone)
	if err != nil {
		fmt.Fprintf(os.Stderr, "init postgres: %v\n", err)
		os.Exit(1)
	}
	defer func() { _ = database.ClosePostgres(db) }()

	repo := auditpg.NewOperationAuditRepository(db)
	if *backfill {
		os.Exit(runBackfill(ctx, repo, *batchSize))
	}
	if *repair {
		os.Exit(runRepair(ctx, repo, *batchSize, *force))
	}
	os.Exit(runVerify(ctx, repo, *maxEntries))
}

func runRepair(ctx context.Context, repo *auditpg.OperationAuditRepository, batchSize int, force bool) int {
	start := time.Now()
	report, err := auditapp.RepairChain(ctx, repo, repo, batchSize, force, legacyPayloadRebuilders()...)
	if err != nil {
		fmt.Fprintf(os.Stderr, "repair failed after rewriting %d rows: %v\n", reportValue(report).Rewritten, err)
		return 1
	}
	fmt.Printf("scanned=%d already_consistent=%d legacy_authentic=%d (payload_variant=%d) unverifiable=%d rewritten=%d elapsed=%s\n",
		report.Scanned, report.AlreadyConsistent, report.LegacyAuthentic, report.LegacyPayloadVariant,
		len(report.Unverifiable), report.Rewritten, time.Since(start).Round(time.Millisecond))
	if len(report.Unverifiable) > 0 {
		fmt.Printf("UNVERIFIABLE rows (%d) - cannot be explained by the precision defect, manual judgment required:\n", len(report.Unverifiable))
		for i, id := range report.Unverifiable {
			if i >= 50 {
				fmt.Printf("  ... and %d more\n", len(report.Unverifiable)-50)
				break
			}
			fmt.Printf("  - %s\n", id)
		}
		if report.Aborted {
			fmt.Println("aborted: no rows rewritten; re-run with -force only after manual review confirms these rows are benign")
			return 3
		}
		fmt.Println("WARNING: unverifiable rows were rehashed under -force; their original hashes are unrecoverable - record this operation externally")
	}
	if report.Rewritten == 0 {
		fmt.Println("chain already consistent, nothing to repair")
		return 0
	}
	fmt.Println("repair complete; run without -repair to verify the chain is intact")
	return 0
}

func reportValue(r *auditapp.ChainRepairReport) *auditapp.ChainRepairReport {
	if r == nil {
		return &auditapp.ChainRepairReport{}
	}
	return r
}

func runVerifyArchive(ctx context.Context, path string, maxEntries int) int {
	scanner, err := auditapp.LoadArchiveScanner(path)
	if err != nil {
		fmt.Fprintf(os.Stderr, "load archive: %v\n", err)
		return 1
	}
	start := time.Now()
	result, verr := auditapp.VerifyChain(ctx, scanner, maxEntries)
	return reportVerify(result, verr, start)
}

func runVerify(ctx context.Context, repo *auditpg.OperationAuditRepository, maxEntries int) int {
	start := time.Now()
	result, err := auditapp.VerifyChain(ctx, repo, maxEntries)
	return reportVerify(result, err, start)
}

func reportVerify(result *auditapp.ChainVerifyResult, err error, start time.Time) int {
	if err != nil {
		fmt.Fprintf(os.Stderr, "verify failed: %v\n", err)
		return 1
	}
	fmt.Printf("scanned=%d verified=%d first_seq=%d last_seq=%d truncated=%v elapsed=%s\n",
		result.Scanned, result.Verified, result.FirstSeq, result.LastSeq, result.Truncated, time.Since(start).Round(time.Millisecond))
	if result.HeadTruncated {
		fmt.Println("note: head_truncated=true (chain prefix absent; planned retention cleanup or tampering - cross-check audit_retention_cleanup witness entries)")
	}
	if len(result.Breaks) > 0 {
		fmt.Printf("BREAKS detected (%d):\n", len(result.Breaks))
		for _, b := range result.Breaks {
			fmt.Printf("  - %s\n", b.String())
		}
		return 2
	}
	fmt.Println("chain intact")
	return 0
}

func runBackfill(ctx context.Context, repo *auditpg.OperationAuditRepository, batchSize int) int {
	if batchSize <= 0 {
		batchSize = 500
	}
	total := 0
	var afterID int64
	for {
		rows, lastID, err := repo.ListUnchained(ctx, afterID, batchSize)
		if err != nil {
			fmt.Fprintf(os.Stderr, "list unchained: %v\n", err)
			return 1
		}
		if len(rows) == 0 {
			break
		}
		ids := make([]string, 0, len(rows))
		for _, row := range rows {
			ids = append(ids, row.ID)
		}
		filled, err := repo.BackfillChain(ctx, ids)
		if err != nil {
			fmt.Fprintf(os.Stderr, "backfill batch at id>%d: %v\n", afterID, err)
			return 1
		}
		total += filled
		afterID = lastID
		fmt.Printf("backfilled batch: +%d (total=%d)\n", filled, total)
		if len(rows) < batchSize {
			break
		}
	}
	fmt.Printf("backfill complete: %d rows chained\n", total)
	return 0
}
