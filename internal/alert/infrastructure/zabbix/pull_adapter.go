package zabbix

import (
	"context"
	"strconv"
	"strings"
	"time"

	alertapp "github.com/734965549/aiops/internal/alert/application"
	integdomain "github.com/734965549/aiops/internal/integration/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

// 拉取语义（契约 zabbix 拉取节）：
//   - 单合成 scope（region="zabbix"）——Zabbix 无 region/project 维度，
//     游标复用 CES 同一套 (created/updated 窗口 Unix 秒) 机制；
//   - 窗口 [cursor, roundCutoff] 含边界重叠 1s——重复事件由 ingest 幂等吸收（eventid 幂等键）；
//   - 新 scope 首轮回溯 initialLookbackSeconds，不导入全部历史；
//   - 单轮事件数硬顶 roundEventLimit：触顶时游标只推进到末条事件时钟（进度不丢、
//     同秒剩余事件下轮重叠重扫由幂等吸收）——同秒超上限的病理场景登记为边界。

const (
	// zabbixScopeRegion 合成 scope 名——无云 region 语义，仅作游标键与标签来源标识。
	zabbixScopeRegion = "zabbix"
	// initialLookbackSeconds 新 scope 首轮回溯窗口。
	initialLookbackSeconds = 3600
	// roundEventLimit 单轮事件硬顶（防巨窗拖垮拉取轮次）。
	roundEventLimit = 2000
)

// AccountProviderReader 拉取分派所需的账号 provider 查询端口。
type AccountProviderReader interface {
	GetByID(ctx context.Context, accountID string) (*integdomain.IntegrationAccount, error)
}

// EndpointResolver 解析 Zabbix 连接端点（凭据引用+Vault 解密，与 loki 同一范式）。
type EndpointResolver struct {
	credentials integdomain.CredentialRepository
	vault       integdomain.CredentialVault
}

func NewEndpointResolver(credentials integdomain.CredentialRepository, vault integdomain.CredentialVault) *EndpointResolver {
	return &EndpointResolver{credentials: credentials, vault: vault}
}

// Resolve 解析账号的 base_url/api_token；材料不完整按配置错误显式失败（不静默降级）。
func (r *EndpointResolver) Resolve(ctx context.Context, accountID string) (baseURL, token string, err error) {
	if r == nil || r.credentials == nil || r.vault == nil {
		return "", "", apperr.New(apperr.CodeUnavailable, "zabbix endpoint resolver is not configured")
	}
	accountID = strings.TrimSpace(accountID)
	if accountID == "" {
		return "", "", apperr.New(apperr.CodeInvalidArgument, "account_id is required")
	}
	ref, err := r.credentials.GetByAccountID(ctx, accountID)
	if err != nil {
		return "", "", apperr.Wrap(err, apperr.CodeInternal, "load zabbix credential ref failed")
	}
	if ref == nil || len(ref.Ciphertext) == 0 {
		return "", "", apperr.New(apperr.CodeFailedPrecondition, "zabbix account has no credential material")
	}
	material, err := r.vault.Decrypt(ref.Ciphertext)
	if err != nil {
		return "", "", apperr.Wrap(err, apperr.CodeInternal, "decrypt zabbix credential failed")
	}
	baseURL = strings.TrimSpace(material["base_url"])
	token = strings.TrimSpace(material["api_token"])
	if baseURL == "" {
		return "", "", apperr.New(apperr.CodeFailedPrecondition, "zabbix base_url is required in credential material")
	}
	if token == "" {
		return "", "", apperr.New(apperr.CodeFailedPrecondition, "zabbix api_token is required in credential material")
	}
	return baseURL, token, nil
}

// PullAdapter Zabbix 事件拉取适配器（单合成 scope；event.get 时间窗游标）。
type PullAdapter struct {
	resolver   *EndpointResolver
	newClient  func(baseURL, token string) eventGetter
	httpClient func() eventGetter
}

type eventGetter interface {
	GetTriggerEvents(ctx context.Context, timeFrom, timeTill int64, limit int) ([]Event, error)
}

// NewPullAdapter 构造适配器；newClient 可注入 fake（测试），nil 用真实 client。
func NewPullAdapter(resolver *EndpointResolver, newClient func(baseURL, token string) eventGetter) *PullAdapter {
	if newClient == nil {
		newClient = func(baseURL, token string) eventGetter {
			return NewClient(baseURL, token, nil)
		}
	}
	return &PullAdapter{resolver: resolver, newClient: newClient}
}

var _ alertapp.AlertPullPort = (*PullAdapter)(nil)

func (a *PullAdapter) PullAlarms(ctx context.Context, req alertapp.AlertPullRequest) (*alertapp.AlertPullResult, error) {
	if a == nil || a.resolver == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "zabbix pull adapter is not configured")
	}
	baseURL, token, err := a.resolver.Resolve(ctx, req.AccountID)
	if err != nil {
		return nil, err
	}
	cursor := req.Cursors[scopeCursorKey()]
	timeFrom := req.RoundCutoff - initialLookbackSeconds
	if cursor > 0 {
		timeFrom = cursor
	}
	if timeFrom < 0 {
		timeFrom = 0
	}
	client := a.newClient(baseURL, token)
	events, err := client.GetTriggerEvents(ctx, timeFrom, req.RoundCutoff, roundEventLimit)
	if err != nil {
		return &alertapp.AlertPullResult{
			Scopes: []alertapp.PulledScope{{
				Region: zabbixScopeRegion, Complete: false,
				FailureCode: "PULL_FAILED", FailureReason: "zabbix event.get failed",
			}},
		}, nil
	}
	windowEnd := req.RoundCutoff
	complete := true
	if len(events) >= roundEventLimit && len(events) > 0 {
		// 触顶：游标只推进到末条时钟，同秒剩余事件下轮重叠重扫（幂等吸收）。
		if clock := parseClock(events[len(events)-1].Clock); clock > 0 {
			windowEnd = clock
		}
	}
	records := make([]alertapp.PulledAlarm, 0, len(events))
	for _, ev := range events {
		rec, ok := convertEvent(ev)
		if !ok {
			continue
		}
		records = append(records, rec)
	}
	return &alertapp.AlertPullResult{
		Scopes: []alertapp.PulledScope{{
			Region: zabbixScopeRegion, Records: records,
			WindowEnd: windowEnd, Complete: complete,
		}},
	}, nil
}

func scopeCursorKey() string {
	// 与 domain.ScopeKey("zabbix","") 同形——小写 region + "/" + 空 project。
	return zabbixScopeRegion + "/"
}

func parseClock(raw string) int64 {
	v, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	if err != nil {
		return 0
	}
	return v
}

// convertEvent Zabbix trigger 事件 -> 拉取记录。状态预归一为 CES 词汇（alarm/ok），
// 由 alert 层 normalizeAlarms 统一映射 firing/resolved（单一状态映射点）。
func convertEvent(ev Event) (alertapp.PulledAlarm, bool) {
	eventID := strings.TrimSpace(ev.EventID)
	name := strings.TrimSpace(ev.Name)
	clock := parseClock(ev.Clock)
	if eventID == "" || name == "" || clock <= 0 {
		return alertapp.PulledAlarm{}, false
	}
	var status string
	switch strings.TrimSpace(ev.Value) {
	case "1":
		status = "alarm"
	case "0":
		status = "ok"
	default:
		return alertapp.PulledAlarm{}, false
	}
	at := time.Unix(clock, 0).UTC()
	rec := alertapp.PulledAlarm{
		RecordID:   eventID,
		AlarmID:    strings.TrimSpace(ev.ObjectID), // trigger id 作规则维度锚点
		Name:       name,
		Status:     status,
		Level:      strings.TrimSpace(ev.Severity),
		Dimensions: map[string]string{},
	}
	if rec.AlarmID != "" {
		rec.Dimensions["zabbix_trigger_id"] = rec.AlarmID
	}
	if len(ev.Hosts) > 0 {
		rec.ResourceType = "host"
		rec.ResourceID = strings.TrimSpace(ev.Hosts[0].HostID)
		rec.ResourceName = strings.TrimSpace(ev.Hosts[0].Name)
		if rec.ResourceName != "" {
			rec.Dimensions["zabbix_host"] = rec.ResourceName
		}
	}
	if status == "ok" {
		rec.RecoveredAt = &at
	} else {
		rec.FirstSeenAt = &at
		rec.LastAlarmAt = &at
	}
	return rec, true
}

// CompositeAdapter 按账号 provider 分派拉取（zabbix 直走本包适配器，
// 其余回落 CES observability 适配器——单一 Sync 编排入口不变）。
type CompositeAdapter struct {
	accounts AccountProviderReader
	zabbix   alertapp.AlertPullPort
	fallback alertapp.AlertPullPort
}

func NewCompositeAdapter(accounts AccountProviderReader, zabbix, fallback alertapp.AlertPullPort) *CompositeAdapter {
	return &CompositeAdapter{accounts: accounts, zabbix: zabbix, fallback: fallback}
}

var _ alertapp.AlertPullPort = (*CompositeAdapter)(nil)

func (a *CompositeAdapter) PullAlarms(ctx context.Context, req alertapp.AlertPullRequest) (*alertapp.AlertPullResult, error) {
	if a == nil || a.accounts == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "pull dispatch adapter is not configured")
	}
	acc, err := a.accounts.GetByID(ctx, strings.TrimSpace(req.AccountID))
	if err != nil {
		return nil, apperr.Wrap(err, apperr.CodeInternal, "resolve pull account failed")
	}
	if acc != nil && acc.Provider == integdomain.ProviderZabbix {
		if a.zabbix == nil {
			return nil, apperr.New(apperr.CodeUnavailable, "zabbix pull adapter is not configured")
		}
		return a.zabbix.PullAlarms(ctx, req)
	}
	if a.fallback == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "default pull adapter is not configured")
	}
	return a.fallback.PullAlarms(ctx, req)
}
