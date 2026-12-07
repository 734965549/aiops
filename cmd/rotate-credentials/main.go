// Package main 是凭据密钥轮换的离线重加密工具（批次 N5b）。
//
// 用途：密钥轮换过渡期，把 integration_credential_ref 中旧版本密文批量重加密为当前版本。
// 用法：
//
//	AIOPS_ROTATE_KEYRING='1=old-key-one,2=old-key-two' go run ./cmd/rotate-credentials -config configs/config.yaml
//
// 语义：
//   - 目标密钥/版本来自配置 integration.credential_encryption_key/_version（轮换后的新值）；
//   - 旧版本解密密钥经环境变量 AIOPS_ROTATE_KEYRING 提供（version=key 逗号分隔），
//     不入配置文件、不入命令行参数（避免进程列表/历史泄露）；
//   - 已是当前版本的行跳过；逐行事务更新——任一行解密/写入失败即中止，
//     已重加密的行本身合法（幂等，可重跑继续），不产生半密文状态；
//   - 全程不回显明文凭据，日志只输出行计数与版本号。
package main

import (
	"context"
	"time"
	"flag"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/734965549/aiops/pkg/config"
	"github.com/734965549/aiops/pkg/database"
	"github.com/734965549/aiops/pkg/logger"
	integcred "github.com/734965549/aiops/internal/integration/infrastructure/credential"
	"gorm.io/gorm"
)

type credentialRow struct {
	ID         int64  `gorm:"column:id"`
	AccountID  string `gorm:"column:account_id"`
	Ciphertext []byte `gorm:"column:ciphertext"`
}

func (credentialRow) TableName() string { return "integration_credential_ref" }

func main() {
	configPath := flag.String("config", "", "path to config file (default: ./configs/config.yaml)")
	dryRun := flag.Bool("dry-run", false, "scan and report versions without re-encrypting")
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

	keyring, err := parseKeyringEnv(os.Getenv("AIOPS_ROTATE_KEYRING"))
	if err != nil {
		fmt.Fprintf(os.Stderr, "parse AIOPS_ROTATE_KEYRING: %v\n", err)
		os.Exit(1)
	}
	vault, err := integcred.NewVaultWithKeyring(
		cfg.Integration.CredentialEncryptionKey,
		cfg.Integration.CredentialEncryptionKeyVersion,
		keyring,
	)
	if err != nil {
		fmt.Fprintf(os.Stderr, "init vault: %v\n", err)
		os.Exit(1)
	}

	ctx := context.Background()
	db, err := database.NewPostgres(ctx, cfg.Database, cfg.App.Timezone)
	if err != nil {
		fmt.Fprintf(os.Stderr, "init postgres: %v\n", err)
		os.Exit(1)
	}
	defer func() { _ = database.ClosePostgres(db) }()

	os.Exit(run(ctx, db, vault, byte(cfg.Integration.CredentialEncryptionKeyVersion), *dryRun))
}

func run(ctx context.Context, db *gorm.DB, vault *integcred.Vault, currentVersion byte, dryRun bool) int {
	var rows []credentialRow
	if err := db.WithContext(ctx).Order("id ASC").Find(&rows).Error; err != nil {
		fmt.Fprintf(os.Stderr, "scan credentials: %v\n", err)
		return 1
	}
	rotated, skipped, already := 0, 0, 0
	for _, row := range rows {
		if len(row.Ciphertext) == 0 {
			skipped++
			continue
		}
		version := row.Ciphertext[0]
		if version == currentVersion {
			already++
			continue
		}
		if dryRun {
			fmt.Printf("would rotate row id=%d account=%s version %d -> %d\n", row.ID, row.AccountID, version, currentVersion)
			rotated++
			continue
		}
		material, err := vault.Decrypt(row.Ciphertext)
		if err != nil {
			fmt.Fprintf(os.Stderr, "decrypt row id=%d (version %d) failed: %v — aborting, rerun is safe\n", row.ID, version, err)
			return 2
		}
		newCipher, fingerprint, err := vault.Encrypt(material)
		if err != nil {
			fmt.Fprintf(os.Stderr, "encrypt row id=%d failed: %v\n", row.ID, err)
			return 2
		}
		err = db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			return tx.Exec("UPDATE integration_credential_ref SET ciphertext = ?, fingerprint = ?, updated_at = ? WHERE id = ?",
				newCipher, fingerprint, time.Now(), row.ID).Error
		})
		if err != nil {
			fmt.Fprintf(os.Stderr, "write row id=%d failed: %v — aborting, rerun is safe\n", row.ID, err)
			return 2
		}
		rotated++
		fmt.Printf("rotated row id=%d version %d -> %d\n", row.ID, version, currentVersion)
	}
	fmt.Printf("done: total=%d rotated=%d already_current=%d skipped_empty=%d dry_run=%v\n",
		len(rows), rotated, already, skipped, dryRun)
	return 0
}

// parseKeyringEnv 解析 "1=key-one,2=key-two" 形式的环境变量。
func parseKeyringEnv(raw string) (map[int]string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	out := map[int]string{}
	for _, part := range strings.Split(raw, ",") {
		kv := strings.SplitN(strings.TrimSpace(part), "=", 2)
		if len(kv) != 2 {
			return nil, fmt.Errorf("invalid keyring entry %q (want version=key)", part)
		}
		version, err := strconv.Atoi(strings.TrimSpace(kv[0]))
		if err != nil || version <= 0 || version > 255 {
			return nil, fmt.Errorf("invalid keyring version %q", kv[0])
		}
		if strings.TrimSpace(kv[1]) == "" {
			return nil, fmt.Errorf("keyring version %d has empty key", version)
		}
		out[version] = kv[1]
	}
	return out, nil
}
