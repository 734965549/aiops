package application

import (
	"context"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/asset/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/734965549/aiops/pkg/logger"
)

// 数据库只读直连凭据登记用例（证据完备性 P2-2，design §6.4/§11）。
// 口令加密经注入的加解密端口（装配层接 Integration CredentialVault）；
// 明文只在内存短暂存在，不进日志/审计/响应。测试连通由注入的 Prober 执行，
// 结果分类码不泄露底层错误原文。

// DBDirectSecretCipher 口令加解密端口（装配层注入 Integration Vault 适配）。
type DBDirectSecretCipher interface {
	Encrypt(plaintext string) ([]byte, error)
	Decrypt(ciphertext []byte) (string, error)
}

// DBDirectProbeResult 连通测试分类结果；detail 只放分类码级别的说明。
type DBDirectProbeResult struct {
	Status string
	Detail string
}

const (
	DBDirectProbeOK               = "ok"
	DBDirectProbeOKWithWarnings   = "ok_with_warnings"
	DBDirectProbeConnectFailed    = "connect_failed"
	DBDirectProbeAuthFailed       = "auth_failed"
	DBDirectProbeReadOnlyDegraded = "readonly_degraded"
)

// DBDirectProber 连通测试端口：实现方按分类码返回，不得回传原始错误文案。
type DBDirectProber interface {
	Probe(ctx context.Context, host string, port int, dbname, username, password string) DBDirectProbeResult
}

// DBDirectCredentialService 凭据登记用例服务。
type DBDirectCredentialService struct {
	credentials domain.DBDirectCredentialRepository
	cipher      DBDirectSecretCipher
	prober      DBDirectProber
	audit       AuditRecorder
	now         func() time.Time
}

func NewDBDirectCredentialService(credentials domain.DBDirectCredentialRepository, cipher DBDirectSecretCipher, audit AuditRecorder) *DBDirectCredentialService {
	if audit == nil {
		audit = NoopAuditRecorder{}
	}
	return &DBDirectCredentialService{credentials: credentials, cipher: cipher, audit: audit, now: time.Now}
}

// SetProber 注入连通测试器；nil 时测试接口按不可用降级。
func (s *DBDirectCredentialService) SetProber(prober DBDirectProber) {
	if s != nil {
		s.prober = prober
	}
}

// DBDirectCredentialInput 是登记/更新输入；Password 空串表示保留原口令（更新语义）。
type DBDirectCredentialInput struct {
	IntegrationAccountID string
	Region               string
	InstanceID           string
	ResourceID           string
	Host                 string
	Port                 int
	DBName               string
	Username             string
	Password             string
	Enabled              bool
	Note                 string
}

func validateDBDirectCredentialInput(input DBDirectCredentialInput, requirePassword bool) error {
	if strings.TrimSpace(input.IntegrationAccountID) == "" || strings.TrimSpace(input.InstanceID) == "" {
		return apperr.New(apperr.CodeInvalidArgument, "integration_account_id and instance_id are required")
	}
	if strings.TrimSpace(input.Host) == "" || strings.TrimSpace(input.DBName) == "" || strings.TrimSpace(input.Username) == "" {
		return apperr.New(apperr.CodeInvalidArgument, "host, dbname and username are required")
	}
	if input.Port <= 0 || input.Port > 65535 {
		return apperr.New(apperr.CodeInvalidArgument, "port must be in 1-65535")
	}
	if len(strings.TrimSpace(input.Host)) > 253 || len(strings.TrimSpace(input.DBName)) > 128 || len(strings.TrimSpace(input.Username)) > 128 {
		return apperr.New(apperr.CodeInvalidArgument, "host/dbname/username too long")
	}
	if len(input.Note) > 512 {
		return apperr.New(apperr.CodeInvalidArgument, "note too long")
	}
	if requirePassword && input.Password == "" {
		return apperr.New(apperr.CodeInvalidArgument, "password is required for initial registration")
	}
	return nil
}

// UpsertCredential 登记/更新直连凭据（按实例唯一键幂等）；写审计。
// 审计载荷只含坐标元数据，口令/密文绝不进入。
func (s *DBDirectCredentialService) UpsertCredential(ctx context.Context, input DBDirectCredentialInput, operatorID string) (*domain.DBDirectCredential, error) {
	if s == nil || s.credentials == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "db direct credential service is not configured")
	}
	existing, err := s.credentials.FindByInstanceIncludingDisabled(ctx, input.IntegrationAccountID, input.InstanceID)
	if err != nil {
		return nil, wrapAssetError(err, "load db direct credential failed")
	}
	if err := validateDBDirectCredentialInput(input, existing == nil); err != nil {
		return nil, err
	}
	var ciphertext []byte
	if input.Password != "" {
		if s.cipher == nil {
			return nil, apperr.New(apperr.CodeUnavailable, "credential cipher is not configured")
		}
		encrypted, err := s.cipher.Encrypt(input.Password)
		if err != nil {
			return nil, wrapAssetError(err, "encrypt db direct credential failed")
		}
		ciphertext = encrypted
	}
	credentialID := ""
	if existing != nil {
		credentialID = existing.CredentialID
	}
	credential := domain.DBDirectCredential{
		CredentialID:         credentialID,
		IntegrationAccountID: strings.TrimSpace(input.IntegrationAccountID),
		Region:               strings.TrimSpace(input.Region),
		InstanceID:           strings.TrimSpace(input.InstanceID),
		ResourceID:           strings.TrimSpace(input.ResourceID),
		Host:                 strings.TrimSpace(input.Host),
		Port:                 input.Port,
		DBName:               strings.TrimSpace(input.DBName),
		Username:             strings.TrimSpace(input.Username),
		Enabled:              input.Enabled,
		Note:                 strings.TrimSpace(input.Note),
	}
	if err := s.credentials.Upsert(ctx, credential, ciphertext, s.now().UTC()); err != nil {
		return nil, wrapAssetError(err, "upsert db direct credential failed")
	}
	action := AuditRegisterDBDirectCredential
	if existing != nil {
		action = AuditUpdateDBDirectCredential
	}
	_ = s.audit.Record(ctx, AuditRecord{
		ResourceType: "db_direct_credential", ResourceID: strings.TrimSpace(input.InstanceID),
		Action: action, UserID: operatorID,
		Payload: map[string]any{
			"instance_id": input.InstanceID, "host": input.Host, "port": input.Port,
			"dbname": input.DBName, "username": input.Username, "enabled": input.Enabled,
			"password_updated": input.Password != "",
		},
	})
	saved, err := s.credentials.FindByInstanceIncludingDisabled(ctx, input.IntegrationAccountID, input.InstanceID)
	if err != nil {
		return nil, wrapAssetError(err, "reload db direct credential failed")
	}
	if saved == nil {
		return nil, apperr.New(apperr.CodeInternal, "reload db direct credential failed")
	}
	return saved, nil
}

// DeleteCredential 删除登记；写审计。
func (s *DBDirectCredentialService) DeleteCredential(ctx context.Context, credentialID, operatorID string) error {
	if s == nil || s.credentials == nil {
		return apperr.New(apperr.CodeUnavailable, "db direct credential service is not configured")
	}
	if strings.TrimSpace(credentialID) == "" {
		return apperr.New(apperr.CodeInvalidArgument, "credential_id is required")
	}
	deleted, err := s.credentials.Delete(ctx, credentialID)
	if err != nil {
		return wrapAssetError(err, "delete db direct credential failed")
	}
	if !deleted {
		return apperr.New(apperr.CodeNotFound, "db direct credential not found")
	}
	_ = s.audit.Record(ctx, AuditRecord{
		ResourceType: "db_direct_credential", ResourceID: credentialID,
		Action: AuditDeleteDBDirectCredential, UserID: operatorID,
	})
	return nil
}

// TestConnection 连通测试：解密口令只在内存短暂存在；结果写回登记行；写审计。
// 测试失败不是系统错误——分类状态经响应返回，API 仍 200。
func (s *DBDirectCredentialService) TestConnection(ctx context.Context, credentialID, operatorID string) (DBDirectProbeResult, error) {
	if s == nil || s.credentials == nil {
		return DBDirectProbeResult{}, apperr.New(apperr.CodeUnavailable, "db direct credential service is not configured")
	}
	if s.prober == nil {
		return DBDirectProbeResult{}, apperr.New(apperr.CodeUnavailable, "db direct prober is not configured")
	}
	credential, err := s.credentials.GetByID(ctx, credentialID)
	if err != nil {
		return DBDirectProbeResult{}, wrapAssetError(err, "load db direct credential failed")
	}
	if credential == nil {
		return DBDirectProbeResult{}, apperr.New(apperr.CodeNotFound, "db direct credential not found")
	}
	ciphertext, err := s.credentials.GetCiphertext(ctx, credentialID)
	if err != nil {
		return DBDirectProbeResult{}, wrapAssetError(err, "load db direct credential secret failed")
	}
	if len(ciphertext) == 0 {
		return DBDirectProbeResult{}, apperr.New(apperr.CodeFailedPrecondition, "db direct credential has no password registered")
	}
	password, err := s.cipher.Decrypt(ciphertext)
	if err != nil {
		return DBDirectProbeResult{}, wrapAssetError(err, "decrypt db direct credential failed")
	}
	result := s.prober.Probe(ctx, credential.Host, credential.Port, credential.DBName, credential.Username, password)
	password = ""
	if markErr := s.credentials.MarkVerified(ctx, credentialID, result.Status, s.now().UTC()); markErr != nil {
		logger.From(ctx).Warn("db direct credential mark verified failed", logger.Error(markErr))
	}
	_ = s.audit.Record(ctx, AuditRecord{
		ResourceType: "db_direct_credential", ResourceID: credentialID,
		Action: AuditTestDBDirectCredential, UserID: operatorID,
		Payload: map[string]any{"instance_id": credential.InstanceID, "status": result.Status},
	})
	return result, nil
}

// ListCredentials 分页查询（不含密文）。
func (s *DBDirectCredentialService) ListCredentials(ctx context.Context, filter domain.DBDirectCredentialFilter) ([]domain.DBDirectCredential, int64, error) {
	if s == nil || s.credentials == nil {
		return nil, 0, nil
	}
	return s.credentials.List(ctx, filter)
}

// GetCredential 按业务 ID 读取（不含密文）。
func (s *DBDirectCredentialService) GetCredential(ctx context.Context, credentialID string) (*domain.DBDirectCredential, error) {
	if s == nil || s.credentials == nil {
		return nil, nil
	}
	return s.credentials.GetByID(ctx, credentialID)
}

// HasCredential 判断实例是否已登记启用中的凭据（含口令）——覆盖度缺口判定用。
func (s *DBDirectCredentialService) HasCredential(ctx context.Context, integrationAccountID, instanceID string) bool {
	if s == nil || s.credentials == nil {
		return false
	}
	credential, err := s.credentials.FindByInstance(ctx, integrationAccountID, instanceID)
	if err != nil || credential == nil {
		return false
	}
	ciphertext, err := s.credentials.GetCiphertext(ctx, credential.CredentialID)
	return err == nil && len(ciphertext) > 0
}
