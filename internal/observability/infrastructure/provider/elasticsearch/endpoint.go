package elasticsearch

import (
	"context"
	"strings"

	integdomain "github.com/734965549/aiops/internal/integration/domain"
	"github.com/734965549/aiops/internal/observability/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

// Endpoint 是 Elasticsearch 连接端点。APIKey/Token/Password 只在请求头内使用，
// 禁止落日志/证据/响应。
type Endpoint struct {
	BaseURL  string
	Index    string
	APIKey   string
	Token    string
	Username string
	Password string
}

// DefaultIndex 是未配置 credential.index 时的默认索引模式（决策：避免 * 全索引误扫）。
const DefaultIndex = "logs-*"

// EndpointResolver 通过 integration_credential_ref 与 Vault 解密 ES 连接信息。
// 材料口径与 integration checker 一致；语义见包文档。
type EndpointResolver struct {
	credentials integdomain.CredentialRepository
	vault       integdomain.CredentialVault
}

func NewEndpointResolver(credentials integdomain.CredentialRepository, vault integdomain.CredentialVault) *EndpointResolver {
	return &EndpointResolver{credentials: credentials, vault: vault}
}

// Resolve 解析账号的 ES 连接端点。无任何凭证引用时返回空 Endpoint 且无错误，
// 由调用方决定是否回退 fake scaffold；引用存在但材料不完整时按配置错误显式失败。
func (r *EndpointResolver) Resolve(ctx context.Context, account domain.AccountSnapshot) (Endpoint, bool, error) {
	if r == nil || r.credentials == nil || r.vault == nil {
		return Endpoint{}, false, apperr.New(apperr.CodeUnavailable, "elasticsearch endpoint resolver is not configured")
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
		return Endpoint{}, false, apperr.Wrap(err, apperr.CodeInternal, "load elasticsearch credential ref failed")
	}
	if ref == nil || len(ref.Ciphertext) == 0 {
		return Endpoint{}, false, nil
	}
	material, err := r.vault.Decrypt(ref.Ciphertext)
	if err != nil {
		return Endpoint{}, false, apperr.Wrap(err, apperr.CodeInternal, "decrypt elasticsearch credential failed")
	}
	baseURL := strings.TrimSpace(material["base_url"])
	if baseURL == "" {
		return Endpoint{}, false, apperr.New(apperr.CodeFailedPrecondition, "elasticsearch base_url is required in credential material")
	}
	token := strings.TrimSpace(material["api_token"])
	if token == "" {
		token = strings.TrimSpace(material["access_token"])
	}
	index := strings.TrimSpace(material["index"])
	if index == "" {
		index = DefaultIndex
	}
	ep := Endpoint{
		BaseURL:  baseURL,
		Index:    index,
		APIKey:   strings.TrimSpace(material["api_key"]),
		Token:    token,
		Username: strings.TrimSpace(material["access_key"]),
		Password: material["secret_key"],
	}
	return ep, true, nil
}
