package observability

import (
	"context"
	"strings"
	"time"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	"github.com/734965549/aiops/internal/ai/evidence"
	obsapp "github.com/734965549/aiops/internal/observability/application"
	obsdomain "github.com/734965549/aiops/internal/observability/domain"
	huawei "github.com/734965549/aiops/internal/observability/infrastructure/provider/huawei"
	apperr "github.com/734965549/aiops/pkg/errors"
)

// RDS 实例参数采集（证据完备性 P1-6，design L3/§7.2）：
// 复用现有云账号查询实例当前生效的参数配置（只读 ShowInstanceConfiguration）。
// 查询语义：Names 为空时取白名单全集；实例未返回的参数记入 missing_names 如实呈现，
// 不臆造默认值（参数真实值是判断会话断开/超时行为的一手证据）。
const (
	defaultRDSParametersTimeout   = 15 * time.Second
	rdsParametersCollectionSource = "huawei_rds_instance_configuration"
)

// RDSParametersCollector 实现 aiapp.RDSParametersPort。
type RDSParametersCollector struct {
	accounts      AccountResolver
	credentials   AKSKResolver
	parameters    huawei.RDSParametersClient
	accountAccess aiapp.AccountAccessAuthorizer
	timeout       time.Duration
	now           func() time.Time
}

func NewRDSParametersCollector(accounts AccountResolver, credentials AKSKResolver, parameters huawei.RDSParametersClient, accountAccess aiapp.AccountAccessAuthorizer, timeout time.Duration) *RDSParametersCollector {
	if parameters == nil {
		parameters = huawei.NewRDSParametersClient()
	}
	if timeout <= 0 {
		timeout = defaultRDSParametersTimeout
	}
	return &RDSParametersCollector{
		accounts: accounts, credentials: credentials, parameters: parameters,
		accountAccess: accountAccess, timeout: timeout, now: time.Now,
	}
}

var _ aiapp.RDSParametersPort = (*RDSParametersCollector)(nil)

func degradedRDSParameters(status, reason string, q aiapp.RDSParametersQuery) *aiapp.RDSParametersEvidenceResult {
	return &aiapp.RDSParametersEvidenceResult{
		Status: status, Reason: reason,
		SchemaVersion: aiapp.RDSParametersEvidenceSchemaV1,
		ProjectID: q.ProjectID, InstanceID: q.InstanceID,
		RequestedNames:   append([]string(nil), q.Names...),
		CollectionSource: rdsParametersCollectionSource,
		CollectedAt:      time.Now().Unix(),
	}
}

func (c *RDSParametersCollector) Query(ctx context.Context, userID string, q aiapp.RDSParametersQuery) (*aiapp.RDSParametersEvidenceResult, error) {
	if c == nil || c.accounts == nil || c.credentials == nil || c.parameters == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "rds parameters collector is not configured")
	}
	q.AccountID = strings.TrimSpace(q.AccountID)
	q.Region = strings.TrimSpace(q.Region)
	q.InstanceID = strings.TrimSpace(q.InstanceID)
	q.ProjectID = strings.TrimSpace(q.ProjectID)
	names := normalizeRDSParameterNames(q.Names)
	if len(names) == 0 {
		return degradedRDSParameters(aiapp.EvidenceStatusError, "invalid_argument: no whitelisted parameter names requested", q), nil
	}
	q.Names = names
	if q.AccountID == "" {
		return degradedRDSParameters(aiapp.EvidenceStatusSkipped, "no_account", q), nil
	}
	if q.Region == "" {
		return degradedRDSParameters(aiapp.EvidenceStatusSkipped, "no_region", q), nil
	}
	if q.InstanceID == "" {
		return degradedRDSParameters(aiapp.EvidenceStatusSkipped, "no_instance_id", q), nil
	}
	snapshot, err := c.accounts.ResolveAccount(ctx, q.AccountID)
	if err != nil {
		return degradedRDSParameters(aiapp.EvidenceStatusError, evidenceErrorReason(err, "resolve integration account failed"), q), nil
	}
	if snapshot == nil {
		return degradedRDSParameters(aiapp.EvidenceStatusError, "integration account not found", q), nil
	}
	if !strings.EqualFold(strings.TrimSpace(snapshot.AuthType), "ak_sk") {
		return degradedRDSParameters(aiapp.EvidenceStatusUnsupported, "rds parameters query requires ak_sk auth", q), nil
	}
	if c.accountAccess != nil && strings.TrimSpace(userID) != "" {
		ref := aiapp.AccountRef{
			AccountID: snapshot.AccountID, OwnerTeam: snapshot.OwnerTeam,
			Regions: append([]string(nil), snapshot.Regions...),
		}
		if err := c.accountAccess.Authorize(ctx, userID, ref); err != nil {
			return degradedRDSParameters(aiapp.EvidenceStatusPermissionDenied, "no access to integration account for rds parameters", q), nil
		}
	}
	q.ProjectID = resolveRDSParametersProjectID(snapshot, q)
	if q.ProjectID == "" {
		return degradedRDSParameters(aiapp.EvidenceStatusError, "project_id is required", q), nil
	}
	cred, err := c.credentials.ResolveAKSK(ctx, *snapshot)
	if err != nil {
		return degradedRDSParameters(aiapp.EvidenceStatusError, evidenceErrorReason(err, "resolve huawei credential failed"), q), nil
	}
	now := time.Now()
	if c.now != nil {
		now = c.now()
	}
	out := &aiapp.RDSParametersEvidenceResult{
		Status: aiapp.EvidenceStatusOK, Provider: snapshot.Provider,
		SchemaVersion: aiapp.RDSParametersEvidenceSchemaV1,
		ProjectID: q.ProjectID, InstanceID: q.InstanceID,
		RequestedNames:   append([]string(nil), q.Names...),
		CollectionSource: rdsParametersCollectionSource,
		CollectedAt:      now.Unix(),
	}
	queryCtx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	params, err := c.parameters.ShowInstanceConfiguration(queryCtx, cred, q.ProjectID, q.Region, q.InstanceID)
	if err != nil {
		status := aiapp.EvidenceStatusError
		if strings.Contains(strings.ToLower(err.Error()), "permission denied") {
			status = aiapp.EvidenceStatusPermissionDenied
		}
		return degradedRDSParameters(status, evidenceErrorReason(err, "rds instance configuration query failed"), q), nil
	}
	byName := map[string]aiapp.RDSParameterValue{}
	for _, p := range params {
		name := strings.TrimSpace(p.Name)
		if name == "" {
			continue
		}
		byName[strings.ToLower(name)] = aiapp.RDSParameterValue{
			Name: name, Value: p.Value,
			RestartRequired: p.RestartRequired, Readonly: p.Readonly,
			ValueRange: strings.TrimSpace(p.ValueRange),
			Type:      p.Type.Value(),
			Description: truncateStringRunes(strings.TrimSpace(p.Description), 400),
		}
	}
	for _, name := range q.Names {
		if value, ok := byName[strings.ToLower(name)]; ok {
			out.Parameters = append(out.Parameters, value)
		} else {
			out.MissingNames = append(out.MissingNames, name)
		}
	}
	if len(out.Parameters) == 0 {
		out.Limitations = append(out.Limitations, "instance configuration did not include any requested parameter; engine may not expose them via API")
	} else if len(out.MissingNames) > 0 {
		out.Limitations = append(out.Limitations, "some requested parameters absent from instance configuration response")
	}
	return out, nil
}

// resolveRDSParametersProjectID 与备份查询同一口径：查询参数优先，
// 否则按账号 sync_mode 配置的区域项目映射回退。
func resolveRDSParametersProjectID(snapshot *obsdomain.AccountSnapshot, q aiapp.RDSParametersQuery) string {
	if q.ProjectID != "" {
		return q.ProjectID
	}
	cfg := obsapp.ParseSyncModeConfig(snapshot.ExtraConfig)
	return strings.TrimSpace(cfg.ResolveProjectID(q.Region, strings.TrimSpace(snapshot.ProjectID)))
}

// truncateStringRunes 截断超长描述字段（参数证据体量小，防御性截断）。
func truncateStringRunes(value string, limit int) string {
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	return string(runes[:limit])
}

// normalizeRDSParameterNames 白名单过滤 + 去重 + 排序稳定；非白名单项直接丢弃
//（执行器层已对非白名单请求报 invalid_argument，这里是端口侧防御）。
func normalizeRDSParameterNames(names []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(names))
	if len(names) == 0 {
		for _, name := range evidence.RDSParametersWhitelist {
			out = append(out, name)
		}
		return out
	}
	for _, raw := range names {
		name := strings.ToLower(strings.TrimSpace(raw))
		if name == "" || seen[name] || !evidence.RDSParametersWhitelisted(name) {
			continue
		}
		seen[name] = true
		out = append(out, name)
	}
	return out
}
