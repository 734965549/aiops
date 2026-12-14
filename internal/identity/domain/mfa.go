package domain

import (
	"context"
	"time"
)

// MFA 状态（契约 ops/auth-contract.md §10.2）：pending/enabled 两段式。
type MFAStatus string

const (
	MFAStatusPending MFAStatus = "pending"
	MFAStatusEnabled MFAStatus = "enabled"
)

// UserMFA 用户 MFA 聚合（TOTP 秘密以密文存储，解密只发生在应用层校验路径）。
type UserMFA struct {
	UserID             string
	Status             MFAStatus
	TOTPSecretEncrypted []byte
	EnabledAt          *time.Time
	CreatedAt          time.Time
	UpdatedAt          time.Time
}

// MFABackupCode 一次性备份码（只存 SHA-256 哈希）。
type MFABackupCode struct {
	UserID    string
	CodeHash  string
	UsedAt    *time.Time
	CreatedAt time.Time
}

// UserMFARepository MFA 状态仓储端口。
type UserMFARepository interface {
	// GetByUserID 读取用户 MFA 行；未 enrollment 返回 (nil, nil)。
	GetByUserID(ctx context.Context, userID string) (*UserMFA, error)
	// Upsert enrollment/重 enroll：覆盖秘密并置回 pending。
	UpsertPending(ctx context.Context, mfa *UserMFA) error
	// MarkEnabled pending→enabled 并记录 enabled_at；行不存在或非 pending 返回错误。
	MarkEnabled(ctx context.Context, userID string, enabledAt time.Time) error
	// DeleteByUserID 清空 MFA 行（disable/管理员重置共用）。
	DeleteByUserID(ctx context.Context, userID string) error
	// ReplaceBackupCodes 事务内清空并写入新一批哈希。
	ReplaceBackupCodes(ctx context.Context, userID string, hashes []string) error
	// ConsumeBackupCode 匹配未消费哈希并原子标记 used_at；无匹配返回 false。
	ConsumeBackupCode(ctx context.Context, userID, codeHash string, usedAt time.Time) (bool, error)
	// CountUnusedBackupCodes 剩余未消费备份码数。
	CountUnusedBackupCodes(ctx context.Context, userID string) (int, error)
	// DeleteBackupCodes 清空用户全部备份码（disable/重置共用）。
	DeleteBackupCodes(ctx context.Context, userID string) error
}
