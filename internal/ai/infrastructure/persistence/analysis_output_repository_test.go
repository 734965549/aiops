package persistence

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/ai/domain"
	"github.com/734965549/aiops/pkg/config"
	"github.com/734965549/aiops/pkg/database"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

func TestAnalysisOutputRepositorySaveAndPurge(t *testing.T) {
	db := openAnalysisOutputTestPostgres(t)
	repo := NewAnalysisOutputRepository(db)
	ctx := context.Background()
	runID := "run-" + uuid.NewString()
	outputID := "ao-" + uuid.NewString()
	t.Cleanup(func() { _ = db.Exec("DELETE FROM ai_analysis_output WHERE run_id = ?", runID).Error })
	raw := json.RawMessage(`{"summary":"model"}`)
	final := json.RawMessage(`{"summary":"final"}`)
	out := &domain.AnalysisOutput{
		OutputID: outputID, RunType: domain.AnalysisOutputRunAnalyzeAlert, RunID: runID,
		UserID: "u1", AlertID: "alert-1", ProviderID: "p1", Model: "m1", PromptVersion: "v1",
		Status: "success", RawOutput: raw, RawOutputHash: "raw-hash", FinalAnswer: final,
		FinalAnswerHash: "final-hash", Validation: json.RawMessage(`{"status":"passed"}`),
		EvidenceRefs: json.RawMessage(`[{"evidence_id":"ev-1","status":"ok"}]`), OutputBytes: len(raw) + len(final),
	}
	if err := repo.Save(ctx, out); err != nil {
		t.Fatalf("save: %v", err)
	}
	duplicate := *out
	duplicate.OutputID = "ao-" + uuid.NewString()
	if err := repo.Save(ctx, &duplicate); err != nil {
		t.Fatalf("duplicate save should be idempotent: %v", err)
	}
	var count int64
	if err := db.Table("ai_analysis_output").Where("run_type = ? AND run_id = ?", domain.AnalysisOutputRunAnalyzeAlert, runID).Count(&count).Error; err != nil || count != 1 {
		t.Fatalf("count=%d err=%v", count, err)
	}
	size, err := repo.ContentBytes(ctx)
	if err != nil || size <= 0 {
		t.Fatalf("content bytes=%d err=%v", size, err)
	}
	candidates, err := repo.ListOldestOutputs(ctx, 10)
	if err != nil || len(candidates) == 0 {
		t.Fatalf("candidates=%+v err=%v", candidates, err)
	}
	purged, err := repo.PurgeOutputs(ctx, []string{outputID}, "storage_budget", time.Now().UTC())
	if err != nil || purged != 1 {
		t.Fatalf("purged=%d err=%v", purged, err)
	}
	var row struct {
		RawOutput         []byte
		FinalAnswer       []byte
		OutputPurgedAt    *time.Time
		OutputPurgeReason string
		RawOutputHash     string
	}
	if err := db.Table("ai_analysis_output").Select("raw_output, final_answer, output_purged_at, output_purge_reason, raw_output_hash").Where("output_id = ?", outputID).Scan(&row).Error; err != nil {
		t.Fatalf("scan purged row: %v", err)
	}
	if len(row.RawOutput) != 0 || len(row.FinalAnswer) != 0 || row.OutputPurgedAt == nil || row.OutputPurgeReason != "storage_budget" || row.RawOutputHash == "" {
		t.Fatalf("unexpected purged row: %+v", row)
	}
}

func openAnalysisOutputTestPostgres(t *testing.T) *gorm.DB {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping postgres analysis output repository test in short mode")
	}
	cfg := config.DatabaseConfig{
		Host:     analysisOutputTestEnv("AIOPS_TEST_DATABASE_HOST", "127.0.0.1"),
		Port:     analysisOutputTestPort(t, analysisOutputTestEnv("AIOPS_TEST_DATABASE_PORT", "5432")),
		User:     analysisOutputTestEnv("AIOPS_TEST_DATABASE_USER", "aiops"),
		Password: analysisOutputTestEnv("AIOPS_TEST_DATABASE_PASSWORD", "aiops"),
		Name:     analysisOutputTestEnv("AIOPS_TEST_DATABASE_NAME", "aiops"), SSLMode: "disable",
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	db, err := database.NewPostgres(ctx, cfg, "Asia/Shanghai")
	if err != nil {
		if os.Getenv("AIOPS_TEST_REQUIRE_PG") == "1" {
			t.Fatalf("postgres required but unavailable: %v", err)
		}
		t.Skipf("postgres unavailable: %v", err)
	}
	t.Cleanup(func() { _ = database.ClosePostgres(db) })
	if err := database.RunMigrations(ctx, db, database.MigrateOptions{Dir: filepath.Join(analysisOutputRepoRoot(t), "migrations")}); err != nil {
		t.Fatalf("run migrations: %v", err)
	}
	return db
}

func analysisOutputRepoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("go.mod not found")
		}
		dir = parent
	}
}

func analysisOutputTestEnv(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func analysisOutputTestPort(t *testing.T, raw string) int {
	t.Helper()
	var port int
	if _, err := fmt.Sscanf(raw, "%d", &port); err != nil || port <= 0 {
		return 5432
	}
	return port
}
