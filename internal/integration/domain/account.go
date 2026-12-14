package domain

import "time"

// ProviderType 外部接入 Provider 类型，见 ops/cloud-observability-contract.md §4.1。
type ProviderType string

const (
	ProviderHuaweiCloud ProviderType = "huawei_cloud"
	ProviderSigNoz      ProviderType = "signoz"
	ProviderPrometheus  ProviderType = "prometheus"
	// ProviderLoki 批次 7c：Grafana Loki 日志后端（只读 LogQL 查询）。
	ProviderLoki ProviderType = "loki"
	// ProviderElasticsearch 批次 7d：Elasticsearch/OpenSearch 日志后端（只读 query DSL 搜索）。
	ProviderElasticsearch ProviderType = "elasticsearch"
	// ProviderKubernetes 批次 11：K8s 集群凭据载体（非观测 provider）——
	// 仅服务于 execution 上下文的 pod exec 平台直连，无任何观测能力声明。
	ProviderKubernetes ProviderType = "kubernetes"
	// ProviderPostgreSQL/ProviderMySQL 批次 12：数据库连接凭据载体（非观测 provider）——
	// 仅服务于 execution 上下文 database_readonly 只读 SQL 平台直连。
	ProviderPostgreSQL ProviderType = "postgresql"
	ProviderMySQL      ProviderType = "mysql"
	// ProviderZabbix 批次 F6b：Zabbix 监控系统凭据载体（事件拉取接入）。
	// v1 仅支持 api_token（Zabbix 5.4+ Bearer 认证）；user.login 用户名/口令流程不支持（登记边界）。
	ProviderZabbix ProviderType = "zabbix"
)

func (p ProviderType) IsValid() bool {
	switch p {
	case ProviderHuaweiCloud, ProviderSigNoz, ProviderPrometheus, ProviderLoki, ProviderElasticsearch, ProviderKubernetes,
		ProviderPostgreSQL, ProviderMySQL, ProviderZabbix:
		return true
	default:
		return false
	}
}

// AuthType 凭据认证方式。
type AuthType string

const (
	AuthAKSK     AuthType = "ak_sk"
	AuthAgency   AuthType = "agency"
	AuthAPIToken AuthType = "api_token"
	AuthNone     AuthType = "none"
	// AuthKubeconfig 批次 11：kubeconfig YAML 全文作为凭据材料（Vault 加密存储）。
	AuthKubeconfig AuthType = "kubeconfig"
)

func (a AuthType) IsValid() bool {
	switch a {
	case AuthAKSK, AuthAgency, AuthAPIToken, AuthNone, AuthKubeconfig:
		return true
	default:
		return false
	}
}

// SupportedAuthTypes 返回 provider 支持的 auth_type 列表（与 infrastructure/provider checker 一致）。
func SupportedAuthTypes(provider ProviderType) []AuthType {
	switch provider {
	case ProviderHuaweiCloud:
		return []AuthType{AuthNone, AuthAKSK, AuthAgency}
	case ProviderSigNoz:
		return []AuthType{AuthNone, AuthAPIToken}
	case ProviderPrometheus:
		return []AuthType{AuthNone, AuthAPIToken, AuthAKSK}
	case ProviderLoki:
		// Loki 网关前常挂 basic auth 或 bearer；ak_sk 复用为 username/password 语义见契约 §4.1。
		return []AuthType{AuthNone, AuthAPIToken, AuthAKSK}
	case ProviderElasticsearch:
		// ES/OpenSearch 常见 basic auth（elastic 内置用户或代理）与 ApiKey/Bearer；
		// ak_sk 同 loki 复用为 basic auth 用户名/密码语义，契约 §4.1。
		return []AuthType{AuthNone, AuthAPIToken, AuthAKSK}
	case ProviderKubernetes:
		// kubeconfig 是唯一凭据形态——静态形态（client-cert/token/basic）内嵌其中，
		// exec-plugin 等动态形态 v1 不支持（契约如实登记）。
		return []AuthType{AuthKubeconfig}
	case ProviderPostgreSQL, ProviderMySQL:
		// 数据库口令认证——ak_sk 复用为 username/password 语义（与 loki/ES 同惯例，契约 §4.1）。
		return []AuthType{AuthAKSK}
	case ProviderZabbix:
		// api_token 唯一形态：Zabbix 5.4+ Bearer 认证；user.login 会话流程不支持（契约如实登记）。
		return []AuthType{AuthAPIToken}
	default:
		return nil
	}
}

// SupportsAuthType 判断 provider 是否支持给定 auth_type。
func (p ProviderType) SupportsAuthType(auth AuthType) bool {
	for _, supported := range SupportedAuthTypes(p) {
		if supported == auth {
			return true
		}
	}
	return false
}

// IntegrationAccount 云账号或可观测平台账号配置。
//
// CredentialRefID 仅保存凭据引用 ID，明文凭据不落库到本表。
// ExtraConfig 保存 provider 专属扩展配置（JSON 原始字节，由各 provider 自行解析），
// 例如华为云 sync_mode/resource_group_name/max_resources；禁止存放任何密钥或凭据。
type IntegrationAccount struct {
	AccountID       string
	Name            string
	Provider        ProviderType
	AuthType        AuthType
	Regions         []string
	ProjectID       string
	CredentialRefID string
	Enabled         bool
	Deleted         bool
	OwnerTeam       string
	Description     string
	ExtraConfig     []byte
	CreatedAt       time.Time
	UpdatedAt       time.Time
}
