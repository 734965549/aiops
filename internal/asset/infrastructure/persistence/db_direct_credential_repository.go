package persistence

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/asset/domain"
	"github.com/734965549/aiops/pkg/database"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type dbDirectCredentialModel struct {
	database.BaseModel
	CredentialID         string     `gorm:"column:credential_id;type:varchar(64);not null"`
	IntegrationAccountID string     `gorm:"column:integration_account_id;type:varchar(64);not null"`
	Region               string     `gorm:"column:region;type:varchar(64);not null;default:''"`
	InstanceID           string     `gorm:"column:instance_id;type:varchar(128);not null"`
	ResourceID           string     `gorm:"column:resource_id;type:varchar(36);not null;default:''"`
	Host                 string     `gorm:"column:host;type:varchar(253);not null"`
	Port                 int        `gorm:"column:port;not null"`
	DBName               string     `gorm:"column:dbname;type:varchar(128);not null"`
	Username             string     `gorm:"column:username;type:varchar(128);not null"`
	PasswordCiphertext   []byte     `gorm:"column:password_ciphertext"`
	Enabled              bool       `gorm:"column:enabled;not null"`
	LastVerifiedAt       *time.Time `gorm:"column:last_verified_at"`
	LastVerifyStatus     string     `gorm:"column:last_verify_status;type:varchar(32);not null;default:''"`
	LastCollectedAt      *time.Time `gorm:"column:last_collected_at"`
	Note                 string     `gorm:"column:note;type:varchar(512);not null;default:''"`
}

func (dbDirectCredentialModel) TableName() string { return "asset_db_direct_credential" }

// DBDirectCredentialRepository 是数据库直连凭据登记的 GORM 仓储。
type DBDirectCredentialRepository struct {
	db *gorm.DB
}

func NewDBDirectCredentialRepository(db *gorm.DB) *DBDirectCredentialRepository {
	return &DBDirectCredentialRepository{db: db}
}

var _ domain.DBDirectCredentialRepository = (*DBDirectCredentialRepository)(nil)

func (r *DBDirectCredentialRepository) ready() error {
	if r == nil || r.db == nil {
		return errors.New("db direct credential repository is not configured")
	}
	return nil
}

// Upsert 按实例唯一键幂等登记：冲突更新坐标/启用态/备注；
// ciphertext 非 nil 时一并替换密文，nil 保留原密文（ON CONFLICT 不引用 excluded 密文列）。
func (r *DBDirectCredentialRepository) Upsert(ctx context.Context, credential domain.DBDirectCredential, ciphertext []byte, now time.Time) error {
	if err := r.ready(); err != nil {
		return err
	}
	now = now.UTC()
	row := dbDirectCredentialModel{
		CredentialID:         strings.TrimSpace(credential.CredentialID),
		IntegrationAccountID: strings.TrimSpace(credential.IntegrationAccountID),
		Region:               strings.TrimSpace(credential.Region),
		InstanceID:           strings.TrimSpace(credential.InstanceID),
		ResourceID:           strings.TrimSpace(credential.ResourceID),
		Host:                 strings.TrimSpace(credential.Host),
		Port:                 credential.Port,
		DBName:               strings.TrimSpace(credential.DBName),
		Username:             strings.TrimSpace(credential.Username),
		PasswordCiphertext:   ciphertext,
		Enabled:              credential.Enabled,
		Note:                 strings.TrimSpace(credential.Note),
	}
	if row.CredentialID == "" {
		row.CredentialID = "dbcred-" + uuid.NewString()
	}
	assignments := []string{"region", "resource_id", "host", "port", "dbname", "username", "enabled", "note", "updated_at"}
	if ciphertext != nil {
		assignments = append(assignments, "password_ciphertext")
	}
	row.BaseModel.CreatedAt = now
	row.BaseModel.UpdatedAt = now
	return r.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "integration_account_id"}, {Name: "instance_id"}},
		DoUpdates: clause.AssignmentColumns(assignments),
	}).Create(&row).Error
}

func (r *DBDirectCredentialRepository) GetByID(ctx context.Context, credentialID string) (*domain.DBDirectCredential, error) {
	if err := r.ready(); err != nil {
		return nil, err
	}
	var row dbDirectCredentialModel
	err := r.db.WithContext(ctx).Where("credential_id = ?", strings.TrimSpace(credentialID)).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	out := dbDirectCredentialFromModel(row)
	return &out, nil
}

func (r *DBDirectCredentialRepository) GetCiphertext(ctx context.Context, credentialID string) ([]byte, error) {
	if err := r.ready(); err != nil {
		return nil, err
	}
	var row dbDirectCredentialModel
	err := r.db.WithContext(ctx).Select("password_ciphertext").Where("credential_id = ?", strings.TrimSpace(credentialID)).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return row.PasswordCiphertext, nil
}

func (r *DBDirectCredentialRepository) FindByInstance(ctx context.Context, integrationAccountID, instanceID string) (*domain.DBDirectCredential, error) {
	return r.findByInstance(ctx, integrationAccountID, instanceID, true)
}

func (r *DBDirectCredentialRepository) FindByInstanceIncludingDisabled(ctx context.Context, integrationAccountID, instanceID string) (*domain.DBDirectCredential, error) {
	return r.findByInstance(ctx, integrationAccountID, instanceID, false)
}

func (r *DBDirectCredentialRepository) findByInstance(ctx context.Context, integrationAccountID, instanceID string, enabledOnly bool) (*domain.DBDirectCredential, error) {
	if err := r.ready(); err != nil {
		return nil, err
	}
	query := r.db.WithContext(ctx).
		Where("integration_account_id = ? AND instance_id = ?", strings.TrimSpace(integrationAccountID), strings.TrimSpace(instanceID))
	if enabledOnly {
		query = query.Where("enabled = ?", true)
	}
	var row dbDirectCredentialModel
	err := query.First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	out := dbDirectCredentialFromModel(row)
	return &out, nil
}

func (r *DBDirectCredentialRepository) Delete(ctx context.Context, credentialID string) (bool, error) {
	if err := r.ready(); err != nil {
		return false, err
	}
	result := r.db.WithContext(ctx).Where("credential_id = ?", strings.TrimSpace(credentialID)).Delete(&dbDirectCredentialModel{})
	if result.Error != nil {
		return false, result.Error
	}
	return result.RowsAffected > 0, nil
}

func (r *DBDirectCredentialRepository) List(ctx context.Context, filter domain.DBDirectCredentialFilter) ([]domain.DBDirectCredential, int64, error) {
	if err := r.ready(); err != nil {
		return nil, 0, err
	}
	query := r.db.WithContext(ctx).Model(&dbDirectCredentialModel{})
	if instanceID := strings.TrimSpace(filter.InstanceID); instanceID != "" {
		query = query.Where("instance_id = ?", instanceID)
	}
	if keyword := strings.TrimSpace(filter.Keyword); keyword != "" {
		like := "%" + keyword + "%"
		query = query.Where("instance_id ILIKE ? OR host ILIKE ? OR dbname ILIKE ? OR username ILIKE ?", like, like, like, like)
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	page, pageSize := filter.Page, filter.PageSize
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = 20
	}
	rows := []dbDirectCredentialModel{}
	if err := query.Order("updated_at DESC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&rows).Error; err != nil {
		return nil, 0, err
	}
	out := make([]domain.DBDirectCredential, 0, len(rows))
	for _, row := range rows {
		out = append(out, dbDirectCredentialFromModel(row))
	}
	return out, total, nil
}

func (r *DBDirectCredentialRepository) MarkVerified(ctx context.Context, credentialID, status string, now time.Time) error {
	if err := r.ready(); err != nil {
		return err
	}
	// map 更新绕过 GORM hook（条件写入），故显式维护 updated_at——与归属登记同一取舍。
	now = now.UTC()
	return r.db.WithContext(ctx).Model(&dbDirectCredentialModel{}).
		Where("credential_id = ?", strings.TrimSpace(credentialID)).
		Updates(map[string]any{"last_verified_at": now, "last_verify_status": strings.TrimSpace(status), "updated_at": now}).Error
}

// TryMarkCollected 单条 UPDATE 原子完成频率闸门：
// WHERE 子句内置 cutoff 判定，并发/多实例下也只有一行能抢到采集权。
// map 更新绕过 GORM hook，故显式维护 updated_at。
func (r *DBDirectCredentialRepository) TryMarkCollected(ctx context.Context, credentialID string, cutoff, now time.Time) (bool, error) {
	if err := r.ready(); err != nil {
		return false, err
	}
	now = now.UTC()
	result := r.db.WithContext(ctx).Model(&dbDirectCredentialModel{}).
		Where("credential_id = ? AND (last_collected_at IS NULL OR last_collected_at < ?)", strings.TrimSpace(credentialID), cutoff.UTC()).
		Updates(map[string]any{"last_collected_at": now, "updated_at": now})
	if result.Error != nil {
		return false, result.Error
	}
	return result.RowsAffected > 0, nil
}

func dbDirectCredentialFromModel(row dbDirectCredentialModel) domain.DBDirectCredential {
	return domain.DBDirectCredential{
		CredentialID:         row.CredentialID,
		IntegrationAccountID: row.IntegrationAccountID,
		Region:               row.Region,
		InstanceID:           row.InstanceID,
		ResourceID:           row.ResourceID,
		Host:                 row.Host,
		Port:                 row.Port,
		DBName:               row.DBName,
		Username:             row.Username,
		Enabled:              row.Enabled,
		LastVerifiedAt:       row.LastVerifiedAt,
		LastVerifyStatus:     row.LastVerifyStatus,
		LastCollectedAt:      row.LastCollectedAt,
		Note:                 row.Note,
		HasCredential:        len(row.PasswordCiphertext) > 0,
	}
}
