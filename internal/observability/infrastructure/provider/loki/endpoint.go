package loki

import (
	"context"
	"strings"

	integdomain "github.com/734965549/aiops/internal/integration/domain"
	"github.com/734965549/aiops/internal/observability/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

// Endpoint 是 Loki 连接端点。Token/Password 只在请求头内使用，禁止落日志/证据/响应。
type Endpoint struct {
	BaseURL  string
	Token    string
	Username string
	Password string
	OrgID    string
}

// EndpointResolver 通过 integration_credential_ref 与 Vault 解密 Loki 连接信息。
// 材料口径与 integration checker 一致；语义见包文档。
type EndpointResolver struct {
	credentials integdomain.CredentialRepository
	vault       integdomain.CredentialVault
}

func NewEndpointResolver(credentials integdomain.CredentialRepository, vault integdomain.CredentialVault) *EndpointResolver {
	return &EndpointResolver{credentials: credentials, vault: vault}
}

// Resolve 解析账号的 Loki 连接端点。无任何凭证引用时返回空 Endpoint 且无错误，
// 由调用方决定是否回退 fake scaffold；引用存在但材料不完整时按配置错误显式失败。
func (r *EndpointResolver) Resolve(ctx context.Context, account domain.AccountSnapshot) (Endpoint, bool, error) {
	if r == nil || r.credentials == nil || r.vault == nil {
		return Endpoint{}, false, apperr.New(apperr.CodeUnavailable, "loki endpoint resolver is not configured")
	}
	accountID := strings.TrimSpace(account.AccountID)
	if accountID == "" {
		return Endpoint{}, false, domain.ErrInvalidArgument
	}
	if strings.TrimSpace(account.CredentialRefID) == "" {
		return Endpoint{}, false, nil
	}
	ref, err := r.credentials.GetByAccountID(ctx, accountID)
	if err != nil {
		return Endpoint{}, false, apperr.Wrap(err, apperr.CodeInternal, "load loki credential ref failed")
	}
	if ref == nil || len(ref.Ciphertext) == 0 {
		return Endpoint{}, false, nil
	}
	material, err := r.vault.Decrypt(ref.Ciphertext)
	if err != nil {
		return Endpoint{}, false, apperr.Wrap(err, apperr.CodeInternal, "decrypt loki credential failed")
	}
	baseURL := strings.TrimSpace(material["base_url"])
	if baseURL == "" {
		return Endpoint{}, false, apperr.New(apperr.CodeFailedPrecondition, "loki base_url is required in credential material")
	}
	token := strings.TrimSpace(material["api_token"])
	if token == "" {
		token = strings.TrimSpace(material["access_token"])
	}
	ep := Endpoint{
		BaseURL:  baseURL,
		Token:    token,
		Username: strings.TrimSpace(material["access_key"]),
		Password: material["secret_key"],
		OrgID:    strings.TrimSpace(material["org_id"]),
	}
	return ep, true, nil
}
