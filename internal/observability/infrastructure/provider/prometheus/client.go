package prometheus

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/observability/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

// Client 是 Prometheus HTTP API 只读客户端（/api/v1/query_range、/api/v1/rules）。
// token 只在 Authorization 头内传递；错误信息不回显 URL 查询串（含 PromQL 之外的敏感参数场景）。
type Client struct {
	httpClient *http.Client
}

func NewClient() *Client {
	return &Client{httpClient: &http.Client{Timeout: 60 * time.Second}}
}

type rangeQueryResponse struct {
	Status string `json:"status"`
	Data   struct {
		ResultType string `json:"resultType"`
		Result     []struct {
			Metric map[string]string `json:"metric"`
			Values [][2]any          `json:"values"`
		} `json:"result"`
	} `json:"data"`
	ErrorType string `json:"errorType"`
	Error     string `json:"error"`
}

// QueryRange 执行 GET /api/v1/query_range 并映射为统一 MetricSeries。
func (c *Client) QueryRange(ctx context.Context, ep Endpoint, expr string, from, to int64, stepSec int) ([]domain.MetricSeries, error) {
	if stepSec <= 0 {
		stepSec = 60
	}
	u := strings.TrimRight(ep.BaseURL, "/") + "/api/v1/query_range"
	params := url.Values{}
	params.Set("query", expr)
	params.Set("start", strconv.FormatInt(from, 10))
	params.Set("end", strconv.FormatInt(to, 10))
	params.Set("step", strconv.Itoa(stepSec))
	var out rangeQueryResponse
	if err := c.get(ctx, ep, u+"?"+params.Encode(), &out); err != nil {
		return nil, err
	}
	if out.Status != "success" {
		return nil, apperr.New(apperr.CodeFailedPrecondition, "prometheus query failed: "+sanitizePromError(out.Error))
	}
	series := make([]domain.MetricSeries, 0, len(out.Data.Result))
	for _, item := range out.Data.Result {
		points := make([]domain.MetricPoint, 0, len(item.Values))
		for _, v := range item.Values {
			ts, ok1 := promTimestamp(v[0])
			val, ok2 := promValue(v[1])
			if !ok1 || !ok2 {
				continue
			}
			points = append(points, domain.MetricPoint{TS: ts, Value: val})
		}
		metricName := item.Metric["__name__"]
		labels := make(map[string]string, len(item.Metric))
		for k, v := range item.Metric {
			if k == "__name__" {
				continue
			}
			labels[k] = v
		}
		series = append(series, domain.MetricSeries{Metric: metricName, Labels: labels, Points: points})
	}
	return series, nil
}

func promTimestamp(v any) (int64, bool) {
	switch t := v.(type) {
	case float64:
		return int64(t), true
	case json.Number:
		n, err := t.Int64()
		return n, err == nil
	}
	return 0, false
}

func promValue(v any) (float64, bool) {
	s, ok := v.(string)
	if !ok {
		return 0, false
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0, false
	}
	return f, true
}

type rulesResponse struct {
	Status string `json:"status"`
	Data   struct {
		Groups []struct {
			Name  string `json:"name"`
			Rules []struct {
				Name        string            `json:"name"`
				State       string            `json:"state"`
				Labels      map[string]string `json:"labels"`
				Annotations map[string]string `json:"annotations"`
				Health      string            `json:"health"`
				Type        string            `json:"type"`
			} `json:"rules"`
		} `json:"groups"`
	} `json:"data"`
}

// ListAlertRules 执行 GET /api/v1/rules?type=alert 并映射为统一 AlertRule。
// Prometheus 规则无原生 ID：RuleID 用 group/name 组合保持稳定性；
// Enabled 恒为 true（已加载即参与评估），运行态 state 不进 Enabled 语义。
func (c *Client) ListAlertRules(ctx context.Context, ep Endpoint, q domain.AlertRuleQuery) ([]domain.AlertRule, error) {
	u := strings.TrimRight(ep.BaseURL, "/") + "/api/v1/rules?type=alert"
	var out rulesResponse
	if err := c.get(ctx, ep, u, &out); err != nil {
		return nil, err
	}
	if out.Status != "success" {
		return nil, apperr.New(apperr.CodeFailedPrecondition, "prometheus rules query failed")
	}
	keyword := strings.ToLower(strings.TrimSpace(q.Keyword))
	rules := make([]domain.AlertRule, 0, 16)
	for _, group := range out.Data.Groups {
		for _, r := range group.Rules {
			if keyword != "" && !strings.Contains(strings.ToLower(r.Name), keyword) {
				continue
			}
			desc := r.Annotations["description"]
			if desc == "" {
				desc = r.Annotations["summary"]
			}
			rules = append(rules, domain.AlertRule{
				RuleID:      group.Name + "/" + r.Name,
				Name:        r.Name,
				Namespace:   group.Name,
				Severity:    r.Labels["severity"],
				Enabled:     true,
				Description: desc,
			})
			if q.Limit > 0 && len(rules) >= q.Limit {
				return rules, nil
			}
		}
	}
	return rules, nil
}

func (c *Client) get(ctx context.Context, ep Endpoint, u string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return apperr.Wrap(err, apperr.CodeInternal, "build prometheus request failed")
	}
	if ep.Token != "" {
		req.Header.Set("Authorization", "Bearer "+ep.Token)
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return apperr.Wrap(err, apperr.CodeUnavailable, "prometheus request failed")
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return apperr.Wrap(err, apperr.CodeUnavailable, "read prometheus response failed")
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return apperr.New(apperr.CodePermissionDenied, "prometheus api token rejected")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return apperr.New(apperr.CodeUnavailable, fmt.Sprintf("prometheus returned status %d", resp.StatusCode))
	}
	if err := json.Unmarshal(body, out); err != nil {
		return apperr.Wrap(err, apperr.CodeUnavailable, "decode prometheus response failed")
	}
	return nil
}

// sanitizePromError 截断 prometheus error 字段（可能含 PromQL 片段，属非敏感但避免过长）。
func sanitizePromError(s string) string {
	if len(s) > 200 {
		return s[:200]
	}
	return s
}
