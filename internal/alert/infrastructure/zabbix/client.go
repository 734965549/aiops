// Package zabbix 实现 Zabbix API 事件拉取（批次 F6b，ops/alert-contract.md Zabbix 拉取节）。
//
// 关键设计决策（如实登记与计划的偏差）：计划字面为 problem.get 轮询，
// 但 problem.get 的 time_from/time_till 按**问题创建时刻**过滤——游标推进后，
// 长寿命问题的后续恢复事件永远落在窗口外（恢复丢失不可接受）。
// 因此实现采用 event.get（object=0 trigger 事件）：每次状态变迁都是独立事件
// （value=1 问题发生 / value=0 恢复），各有单调时钟，时间游标天然覆盖两类变迁。
package zabbix

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Client Zabbix JSON-RPC 客户端（api_token Bearer 认证，Zabbix 5.4+）。
// Token 只在 Authorization 头内使用，禁止落日志/响应/审计。
type Client struct {
	baseURL    string
	token      string
	httpClient *http.Client
}

// NewClient 构造客户端；baseURL 为 Zabbix 前端根（如 http://zabbix.example.com），
// api_jsonrpc.php 路径由客户端拼接。
func NewClient(baseURL, token string, httpClient *http.Client) *Client {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 15 * time.Second}
	}
	return &Client{
		baseURL:    strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		token:      strings.TrimSpace(token),
		httpClient: httpClient,
	}
}

type rpcRequest struct {
	JSONRPC string         `json:"jsonrpc"`
	Method  string         `json:"method"`
	Params  map[string]any `json:"params"`
	ID      int            `json:"id"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	Result  json.RawMessage `json:"result"`
	Error   *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    string `json:"data"`
	} `json:"error"`
	ID int `json:"id"`
}

// call 执行一次 JSON-RPC 调用；API 级错误（权限/参数）显式返回错误，不吞掉。
func (c *Client) call(ctx context.Context, method string, params map[string]any, out any) error {
	if c == nil || c.baseURL == "" {
		return fmt.Errorf("zabbix client is not configured")
	}
	body, err := json.Marshal(rpcRequest{JSONRPC: "2.0", Method: method, Params: params, ID: 1})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/api_jsonrpc.php", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json-rpc")
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("zabbix api http status %d", resp.StatusCode)
	}
	var envelope rpcResponse
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return fmt.Errorf("zabbix api response parse failed")
	}
	if envelope.Error != nil {
		// 错误文本不含 token（Zabbix 不回显凭据），但 data 可能含输入参数摘录——
		// 只透传 code/message，data 进 debug 级都不必（无敏感 scenario，保守不外泄）。
		return fmt.Errorf("zabbix api error %d: %s", envelope.Error.Code, envelope.Error.Message)
	}
	if out != nil && len(envelope.Result) > 0 {
		if err := json.Unmarshal(envelope.Result, out); err != nil {
			return fmt.Errorf("zabbix api result decode failed")
		}
	}
	return nil
}

// Event Zabbix event.get 返回的 trigger 事件（object=0/source=0）。
type Event struct {
	EventID  string `json:"eventid"`
	ObjectID string `json:"objectid"` // trigger id
	Clock    string `json:"clock"`    // unix 秒字符串
	Value    string `json:"value"`    // "1"=problem / "0"=ok
	Name     string `json:"name"`
	Severity string `json:"severity"` // "0".."5"
	NS       string `json:"ns"`
	Hosts    []struct {
		HostID string `json:"hostid"`
		Name   string `json:"name"`
	} `json:"hosts"`
	// 恢复事件自身的 correlation/closing 语义 v1 不展开（登记边界）。
}

// GetTriggerEvents 拉取时间窗内 trigger 事件（半开区间 [timeFrom, timeTill]）。
// sortfield eventid 升序保证确定性；limit 单次硬顶防巨窗拖垮——
// 调用方按窗口推进语义循环调用或接受截断标记。
func (c *Client) GetTriggerEvents(ctx context.Context, timeFrom, timeTill int64, limit int) ([]Event, error) {
	params := map[string]any{
		"object":      0, // trigger 对象事件
		"source":      0, // trigger 事件源
		"time_from":   timeFrom,
		"time_till":   timeTill,
		"sortfield":   []string{"eventid"},
		"sortorder":   "ASC",
		"selectHosts": "extend",
	}
	if limit > 0 {
		params["limit"] = limit
	}
	var events []Event
	if err := c.call(ctx, "event.get", params, &events); err != nil {
		return nil, err
	}
	return events, nil
}
