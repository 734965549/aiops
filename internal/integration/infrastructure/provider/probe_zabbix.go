package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/integration/domain"
	"github.com/google/uuid"
)

var zabbixProbeHTTPClient = &http.Client{Timeout: 10 * time.Second}

// ZabbixChecker Zabbix 连通性探测（批次 F6b）。
type ZabbixChecker struct{ baseChecker }

func NewZabbixChecker() *ZabbixChecker {
	return &ZabbixChecker{baseChecker{provider: domain.ProviderZabbix}}
}

func (c *ZabbixChecker) CheckConnectivity(_ context.Context, account domain.IntegrationAccount, material domain.CredentialMaterial) (*domain.ConnectivityCheck, error) {
	if account.AuthType != domain.AuthAPIToken {
		return nil, domain.ErrInvalidAuthType
	}
	if material["api_token"] == "" {
		return nil, domain.ErrCredentialRequired
	}
	baseURL := strings.TrimSpace(material["base_url"])
	if baseURL == "" {
		return nil, domain.ErrCredentialRequired
	}
	return probeZabbixAPI(account, baseURL, strings.TrimSpace(material["api_token"])), nil
}

// probeZabbixAPI 真实调用 apiinfo.version（端点可达性）+ event.get limit=1（认证与
// 数据面权限双重验证）——只验证连通性，不读取业务数据入审计/日志；token 只在请求头。
func probeZabbixAPI(account domain.IntegrationAccount, baseURL, token string) *domain.ConnectivityCheck {
	caps := domain.DefaultCapabilitiesForProvider(domain.ProviderZabbix)
	fail := func(msg string) *domain.ConnectivityCheck {
		return &domain.ConnectivityCheck{
			CheckID: "chk-" + uuid.NewString(), AccountID: account.AccountID,
			Status: domain.ConnectivityFailed, Provider: account.Provider,
			Capabilities: caps, Message: msg, CheckedAt: time.Now(),
		}
	}
	parsed, err := url.Parse(strings.TrimRight(baseURL, "/"))
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return fail("base_url must be a valid http/https URL")
	}
	endpoint := parsed.String() + "/api_jsonrpc.php"
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// 第一跳：apiinfo.version 不需要认证——区分"端点不可达"与"凭据被拒"。
	version, err := zabbixRPCString(ctx, endpoint, "", "apiinfo.version", map[string]any{})
	if err != nil {
		return fail("zabbix endpoint unreachable: " + sanitizeProbeError(err))
	}
	if version == "" {
		return fail("zabbix apiinfo.version probe failed")
	}
	// 第二跳：event.get limit=1——Bearer 认证+读权限真实验证（不记录任何返回内容）。
	if _, err := zabbixRPCString(ctx, endpoint, token, "event.get", map[string]any{"limit": 1, "output": "eventid"}); err != nil {
		return fail("zabbix credential or read permission rejected: " + sanitizeProbeError(err))
	}
	return okCheck(account, caps, "ok")
}

// zabbixRPCString 探测专用的最小 JSON-RPC 调用（返回 result 的字符串化近似，仅作成功性信号）。
func zabbixRPCString(ctx context.Context, endpoint, token, method string, params map[string]any) (string, error) {
	body, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "method": method, "params": params, "id": 1,
	})
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json-rpc")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := zabbixProbeHTTPClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode != http.StatusOK {
		return "", errHTTPStatus(resp.StatusCode)
	}
	var envelope struct {
		Result json.RawMessage `json:"result"`
		Error  *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return "", err
	}
	if envelope.Error != nil {
		return "", errRPC(envelope.Error.Message)
	}
	return string(envelope.Result), nil
}

type probeStatusError int

func (e probeStatusError) Error() string { return "http status " + strconv.Itoa(int(e)) }
func errHTTPStatus(code int) error       { return probeStatusError(code) }

type probeRPCError string

func (e probeRPCError) Error() string { return string(e) }
func errRPC(msg string) error         { return probeRPCError(msg) }
