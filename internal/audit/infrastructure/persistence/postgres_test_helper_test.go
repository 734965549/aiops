package persistence

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/734965549/aiops/pkg/config"
	"github.com/734965549/aiops/pkg/database"
	"gorm.io/gorm"
)

func openAuditTestPostgres(t *testing.T) *gorm.DB {
	t.Helper()
	root := auditRepoRoot(t)
	if err := os.Chdir(root); err != nil {
		t.Fatalf("chdir repo root: %v", err)
	}

	cfg := config.DatabaseConfig{
		Host:     auditEnvOrDefault("AIOPS_TEST_DATABASE_HOST", "127.0.0.1"),
		Port:     auditEnvIntOrDefault("AIOPS_TEST_DATABASE_PORT", 5432),
		User:     auditEnvOrDefault("AIOPS_TEST_DATABASE_USER", "aiops"),
		Password: auditEnvOrDefault("AIOPS_TEST_DATABASE_PASSWORD", "aiops"),
		Name:     auditEnvOrDefault("AIOPS_TEST_DATABASE_NAME", "aiops"),
		SSLMode:  "disable",
	}

	// 首次迁移空库/远程测试库可能超过 15s，给迁移留足窗口（连接失败本身会快速返回）。
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()

	db, err := database.NewPostgres(ctx, cfg, "Asia/Shanghai")
	if err != nil {
		t.Skipf("postgres unavailable: %v", err)
	}
	t.Cleanup(func() { database.ClosePostgres(db) })

	if err := database.RunMigrations(ctx, db, database.MigrateOptions{Dir: database.ResolveMigrationDir()}); err != nil {
		t.Fatalf("run migrations: %v", err)
	}
	return db
}

func auditRepoRoot(t *testing.T) string {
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

func auditEnvOrDefault(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func auditEnvIntOrDefault(key string, fallback int) int {
	if v := os.Getenv(key); v != "" {
		var n int
		if _, err := fmt.Sscanf(v, "%d", &n); err == nil {
			return n
		}
	}
	return fallback
}
