package domain

import (
	"context"
	"time"
)

// 数据库只读直连凭据登记（证据完备性 P2-2，design §6.4/§11）。
// 登记表存连接坐标与加密口令：口令密文只在本表落库，API 响应只回 has_credential；
// 明文只在采集内存阶段经 Vault 解密短暂存在，不进日志/审计/证据/Prompt。
// 消费边界：仅告警触发取证链（ai 上下文经端口读取），交互式/Agent Loop 不暴露。

// DBDirectCredential 是一条数据库直连凭据登记。
type DBDirectCredential struct {
	CredentialID         string     `json:"credential_id"`
	IntegrationAccountID string     `json:"integration_account_id"`
	Region               string     `json:"region,omitempty"`
	InstanceID           string     `json:"instance_id"`
	ResourceID           string     `json:"resource_id,omitempty"`
	Host                 string     `json:"host"`
	Port                 int        `json:"port"`
	DBName               string     `json:"dbname"`
	Username             string     `json:"username"`
	Enabled              bool       `json:"enabled"`
	LastVerifiedAt       *time.Time `json:"last_verified_at,omitempty"`
	LastVerifyStatus     string     `json:"last_verify_status,omitempty"`
	LastCollectedAt      *time.Time `json:"last_collected_at,omitempty"`
	Note                 string     `json:"note,omitempty"`
	// HasCredential 表示已登记口令（密文存在）；口令本身绝不进领域对象与响应。
	HasCredential bool `json:"has_credential"`
}

// DBDirectCredentialFilter 是凭据登记查询过滤器。
type DBDirectCredentialFilter struct {
	InstanceID string
	Keyword    string
	Page       int
	PageSize   int
}

// DBDirectCredentialRepository 是凭据登记仓储端口。
// 密文只经 repository 进出库；领域对象不携带密文（解密是采集端口职责）。
type DBDirectCredentialRepository interface {
	// Upsert 按 (integration_account_id, instance_id) 幂等登记/更新坐标与密文；
	// ciphertext 为 nil 时保留原密文（省略口令更新语义）。
	Upsert(ctx context.Context, credential DBDirectCredential, ciphertext []byte, now time.Time) error
	// GetByID 按业务 ID 读取（不含密文）。
	GetByID(ctx context.Context, credentialID string) (*DBDirectCredential, error)
	// GetCiphertext 按业务 ID 读取密文（仅采集/测试链路使用）。
	GetCiphertext(ctx context.Context, credentialID string) ([]byte, error)
	// FindByInstance 按接入账号+实例坐标读取启用中的登记（采集链路解析用）。
	FindByInstance(ctx context.Context, integrationAccountID, instanceID string) (*DBDirectCredential, error)
	// FindByInstanceIncludingDisabled 按接入账号+实例坐标读取登记且不过滤 enabled；
	// 仅供管理面 upsert 判重/回读使用，采集链路必须使用 FindByInstance。
	FindByInstanceIncludingDisabled(ctx context.Context, integrationAccountID, instanceID string) (*DBDirectCredential, error)
	// Delete 按业务 ID 删除；返回是否命中。
	Delete(ctx context.Context, credentialID string) (bool, error)
	// List 分页查询。
	List(ctx context.Context, filter DBDirectCredentialFilter) ([]DBDirectCredential, int64, error)
	// MarkVerified 记录连通测试结果。
	MarkVerified(ctx context.Context, credentialID, status string, now time.Time) error
	// TryMarkCollected 每实例频率上限的原子 check-and-set：
	// 仅当 last_collected_at 为空或早于 cutoff 时更新为 now 并返回 true；
	// 否则不动返回 false（频率受限）。并发/多实例安全的频率闸门。
	TryMarkCollected(ctx context.Context, credentialID string, cutoff, now time.Time) (bool, error)
}
