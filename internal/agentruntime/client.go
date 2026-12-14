// Package agentruntime 独立执行代理（cmd/agent）的运行时：控制面 API client、
// 本地命令执行器与编排循环。安全语义见 ops/execution-agent-contract.md。
package agentruntime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Client 执行控制面 API client。Agent Token 只在内存与 token 文件（0600）持有，
// 不写入日志；所有响应经统一信封 {code,message,trace_id,data} 解包。
type Client struct {
	BaseURL    string
	HTTPClient *http.Client
	AgentID    string
	MediumID   string
	Version    string
	// mu 保护 token——轮换写（心跳循环）与 bearer 读（租约循环）并发。
	mu    sync.RWMutex
	token string
}

type envelope struct {
	Code    string          `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
}

// NewClient 构造 client；baseURL 形如 http://127.0.0.1:8080（不带尾斜杠）。
func NewClient(baseURL, agentID, mediumID, version string) *Client {
	return &Client{
		BaseURL:    strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		HTTPClient: &http.Client{Timeout: 30 * time.Second},
		AgentID:    agentID, MediumID: mediumID, Version: version,
	}
}

// SetAgentToken 线程安全更新 token（批次 10 轮换拾取）。
func (c *Client) SetAgentToken(token string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.token = token
}

func (c *Client) currentToken() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.token
}

func (c *Client) do(ctx context.Context, method, path string, body any, headers map[string]string, out any) error {
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("marshal request failed: %w", err)
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, reader)
	if err != nil {
		return fmt.Errorf("build request failed: %w", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return fmt.Errorf("request failed: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return fmt.Errorf("read response failed: %w", err)
	}
	var env envelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return fmt.Errorf("unexpected response (status %d): %s", resp.StatusCode, truncateString(string(raw), 200))
	}
	if env.Code != "OK" {
		return &APIError{Code: env.Code, Message: env.Message, Status: resp.StatusCode}
	}
	if out != nil && len(env.Data) > 0 {
		if err := json.Unmarshal(env.Data, out); err != nil {
			return fmt.Errorf("decode response data failed: %w", err)
		}
	}
	return nil
}

// APIError 服务端业务错误。
type APIError struct {
	Code    string
	Message string
	Status  int
}

func (e *APIError) Error() string {
	return fmt.Sprintf("api error %s: %s (http %d)", e.Code, e.Message, e.Status)
}

func truncateString(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max] + "..."
}

// RegisterResult 注册响应。
type RegisterResult struct {
	AgentID    string `json:"agent_id"`
	MediumID   string `json:"medium_id"`
	AgentToken string `json:"agent_token"`
	Status     string `json:"status"`
}

// Register 使用静态注册令牌注册；明文 Agent Token 只在此返回一次。
func (c *Client) Register(ctx context.Context, registerToken string, capabilities []string) (*RegisterResult, error) {
	body := map[string]any{
		"agent_id": c.AgentID, "medium_id": c.MediumID,
		"version": c.Version, "capabilities": capabilities,
	}
	var out RegisterResult
	err := c.do(ctx, "POST", "/api/executions/agents/register", body,
		map[string]string{"X-Register-Token": registerToken}, &out)
	if err != nil {
		return nil, err
	}
	if out.AgentID == "" || out.AgentToken == "" {
		return nil, fmt.Errorf("register response missing agent_id or token")
	}
	return &out, nil
}

func (c *Client) bearer() map[string]string {
	return map[string]string{"Authorization": "Bearer " + c.currentToken()}
}

// HeartbeatResponse 心跳响应；rotated_token 明文仅此一次出现（批次 10）。
type HeartbeatResponse struct {
	RotatedToken   string `json:"rotated_token,omitempty"`
	TokenExpiresAt int64  `json:"token_expires_at,omitempty"`
}

// Heartbeat 上报心跳并接收轮换下发。
func (c *Client) Heartbeat(ctx context.Context, runningTasks, freeSlots int) (*HeartbeatResponse, error) {
	body := map[string]any{
		"status": "online", "running_tasks": runningTasks, "free_slots": freeSlots,
		"version": c.Version, "observed_at": time.Now().Unix(),
	}
	path := fmt.Sprintf("/api/executions/agents/%s/heartbeat", c.AgentID)
	var out HeartbeatResponse
	if err := c.do(ctx, "POST", path, body, c.bearer(), &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// LeaseCommand 租约命令。
type LeaseCommand struct {
	Argv           []string       `json:"argv"`
	TimeoutSeconds int            `json:"timeout_seconds"`
	WorkingDir     string         `json:"working_dir"`
	Env            map[string]any `json:"env"`
}

// LeaseResult 租约响应；TaskID 空表示当前无可领取任务。
type LeaseResult struct {
	LeaseID string        `json:"lease_id"`
	TaskID  string        `json:"task_id"`
	StepID  string        `json:"step_id"`
	Command *LeaseCommand `json:"command"`
	// ExpiresAt/LeaseTTLSeconds 批次 J3 服务端下发；缺失（旧服务端）时续租循环回退固定间隔。
	ExpiresAt       int64 `json:"expires_at,omitempty"`
	LeaseTTLSeconds int   `json:"lease_ttl_seconds,omitempty"`
}

// Lease 领取下一个待执行步骤（服务端顺序续约：逐步骤下发）。
func (c *Client) Lease(ctx context.Context) (*LeaseResult, error) {
	path := fmt.Sprintf("/api/executions/agents/%s/lease", c.AgentID)
	var out LeaseResult
	if err := c.do(ctx, "POST", path, map[string]any{}, c.bearer(), &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// RenewLeaseResult 续租响应。
type RenewLeaseResult struct {
	LeaseID         string `json:"lease_id"`
	ExpiresAt       int64  `json:"expires_at"`
	LeaseTTLSeconds int    `json:"lease_ttl_seconds,omitempty"`
}

// RenewLease 续租（批次 J3，契约 §7.2）。409 FAILED_PRECONDITION 为确定性租约丢失。
func (c *Client) RenewLease(ctx context.Context, taskID, leaseID, stepID string) (*RenewLeaseResult, error) {
	body := map[string]any{"lease_id": leaseID, "step_id": stepID}
	path := fmt.Sprintf("/api/executions/agents/%s/tasks/%s/lease/renew", c.AgentID, taskID)
	var out RenewLeaseResult
	if err := c.do(ctx, "POST", path, body, c.bearer(), &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// IsLeaseLostError 判定确定性租约丢失（区别于网络/5xx 瞬时失败）——
// agent 据此立即取消在途命令，不扩大崩溃恢复语义外的重复执行窗口。
func IsLeaseLostError(err error) bool {
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		return apiErr.Code == "FAILED_PRECONDITION"
	}
	return false
}

// AppendLog 回传单条日志（服务端二次脱敏）。
func (c *Client) AppendLog(ctx context.Context, taskID, leaseID, stepID, stream string, sequence int, content string, truncated bool) error {
	body := map[string]any{
		"lease_id": leaseID, "step_id": stepID, "stream": stream,
		"sequence": sequence, "content": content, "truncated": truncated,
		"observed_at": time.Now().Unix(),
	}
	path := fmt.Sprintf("/api/executions/agents/%s/tasks/%s/logs", c.AgentID, taskID)
	return c.do(ctx, "POST", path, body, c.bearer(), nil)
}

// ReportResult 回传执行结果。
func (c *Client) ReportResult(ctx context.Context, taskID, leaseID, stepID, status string, exitCode int, summary string, startedAt, finishedAt time.Time) error {
	body := map[string]any{
		"lease_id": leaseID, "step_id": stepID, "status": status,
		"exit_code": exitCode, "result_summary": summary,
		"started_at": startedAt.Unix(), "finished_at": finishedAt.Unix(),
	}
	path := fmt.Sprintf("/api/executions/agents/%s/tasks/%s/result", c.AgentID, taskID)
	return c.do(ctx, "POST", path, body, c.bearer(), nil)
}
