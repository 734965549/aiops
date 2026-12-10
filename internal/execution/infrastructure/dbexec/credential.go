package dbexec

import (
	"context"
	"strconv"
	"strings"

	"github.com/734965549/aiops/internal/execution/application"
	integdomain "github.com/734965549/aiops/internal/integration/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

// credential.go 批次 12：integration 账号链数据库凭据解析。
// 与 kubeexec credential.go 同范式——fail-closed 逐环校验，
// 密码明文不进错误文案/日志。

// CredentialResolver 经 integration 账号+凭据引用+Vault 解密链解析数据库连接材料。
type CredentialResolver struct {
	accounts    integdomain.AccountRepository
	credentials integdomain.CredentialRepository
	vault       integdomain.CredentialVault
}

var _ application.DBCredentialResolver = (*CredentialResolver)(nil)

func NewCredentialResolver(
	accounts integdomain.AccountRepository,
	credentials integdomain.CredentialRepository,
	vault integdomain.CredentialVault,
) *CredentialResolver {
	return &CredentialResolver{accounts: accounts, credentials: credentials, vault: vault}
}

// ResolveDatabase fail-closed 链：账号存在未删且 enabled → provider=postgresql/mysql
// → auth_type=ak_sk → 解密材料含 host/database/username/password → 方言派生。
func (r *CredentialResolver) ResolveDatabase(ctx context.Context, accountID string) (*application.DBConnCredential, error) {
	if r == nil || r.accounts == nil || r.credentials == nil || r.vault == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "db credential resolver is not configured")
	}
	accountID = strings.TrimSpace(accountID)
	if accountID == "" {
		return nil, apperr.New(apperr.CodeInvalidArgument, "integration account id is required")
	}
	account, err := r.accounts.GetByID(ctx, accountID)
	if err != nil {
		return nil, apperr.Wrap(err, apperr.CodeInternal, "load integration account failed")
	}
	if account == nil || account.Deleted {
		return nil, apperr.New(apperr.CodeFailedPrecondition, "integration account is not configured")
	}
	var dialect application.DBDialect
	switch account.Provider {
	case integdomain.ProviderPostgreSQL:
		dialect = application.DBDialectPostgreSQL
	case integdomain.ProviderMySQL:
		dialect = application.DBDialectMySQL
	default:
		return nil, apperr.New(apperr.CodeFailedPrecondition, "database_readonly requires a postgresql/mysql integration account")
	}
	if !account.Enabled {
		return nil, apperr.New(apperr.CodeFailedPrecondition, "integration account is disabled")
	}
	if account.AuthType != integdomain.AuthAKSK {
		return nil, apperr.New(apperr.CodeFailedPrecondition, "database provider requires ak_sk auth type (username/password semantics)")
	}
	ref, err := r.credentials.GetByAccountID(ctx, accountID)
	if err != nil {
		return nil, apperr.Wrap(err, apperr.CodeInternal, "load credential reference failed")
	}
	if ref == nil || len(ref.Ciphertext) == 0 {
		return nil, apperr.New(apperr.CodeFailedPrecondition, "credential is not configured")
	}
	material, err := r.vault.Decrypt(ref.Ciphertext)
	if err != nil {
		return nil, apperr.Wrap(err, apperr.CodeInternal, "decrypt database credential failed")
	}

	host := strings.TrimSpace(material["host"])
	database := strings.TrimSpace(material["database"])
	username := strings.TrimSpace(material["access_key"]) // ak_sk 复用为 username/password 语义
	password := material["secret_key"]
	if host == "" || database == "" {
		return nil, apperr.New(apperr.CodeFailedPrecondition, "credential material missing host/database")
	}
	if username == "" || password == "" {
		return nil, apperr.New(apperr.CodeFailedPrecondition, "credential material missing username/password")
	}
	port := 0
	if raw := strings.TrimSpace(material["port"]); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed <= 0 || parsed > 65535 {
			return nil, apperr.New(apperr.CodeFailedPrecondition, "credential material port is invalid")
		}
		port = parsed
	}
	return &application.DBConnCredential{
		Dialect: dialect, Host: host, Port: port, Database: database,
		Username: username, Password: password,
		SSLMode: strings.TrimSpace(material["sslmode"]),
	}, nil
}
