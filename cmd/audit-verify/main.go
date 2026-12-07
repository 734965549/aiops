// Package main 是审计哈希链校验/回填的独立工具（批次 N3b）。
//
// 用法：
//
//	go run ./cmd/audit-verify [-config configs/config.yaml] [-max 100000]
//	go run ./cmd/audit-verify -backfill [-batch 500]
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
	batchSize := flag.Int("batch", 500, "backfill batch size")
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
	os.Exit(runVerify(ctx, repo, *maxEntries))
}

func runVerify(ctx context.Context, repo *auditpg.OperationAuditRepository, maxEntries int) int {
	start := time.Now()
	result, err := auditapp.VerifyChain(ctx, repo, maxEntries)
	if err != nil {
		fmt.Fprintf(os.Stderr, "verify failed: %v\n", err)
		return 1
	}
	fmt.Printf("scanned=%d verified=%d first_seq=%d last_seq=%d truncated=%v elapsed=%s\n",
		result.Scanned, result.Verified, result.FirstSeq, result.LastSeq, result.Truncated, time.Since(start).Round(time.Millisecond))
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
