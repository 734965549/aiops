package observability

import (
	"context"
	"errors"
	"strings"
	"time"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	obsapp "github.com/734965549/aiops/internal/observability/application"
	obsdomain "github.com/734965549/aiops/internal/observability/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

// 批次 J5d：traces.search / topology.get 适配器。
// 账号解析 + agency 排除 + 对象级授权 + 超时收敛的四段式与 CollectorAdapter 同出一辙，
// 输出白名单化：span attributes（server.address IP 边界）与 node labels 结构上不进入 AI 侧。

// TracesSearcher 是 traces.search 依赖的最小查询面。
type TracesSearcher interface {
	QueryTraces(ctx context.Context, actor obsapp.Actor, q obsdomain.TraceQuery) (*obsapp.TraceQueryResult, error)
}

// TopologyQuerier 是 topology.get 依赖的最小查询面。
type TopologyQuerier interface {
	QueryTopology(ctx context.Context, actor obsapp.Actor, q obsdomain.TopologyQuery) (*obsapp.TopologyQueryResult, error)
}

// topology 体积硬顶（契约 §10.12.1：节点 50 / 边 100）。
const (
	topologyMaxNodes = 50
	topologyMaxEdges = 100
)

type TraceSearchAdapter struct {
	queries       TracesSearcher
	accounts      AccountResolver
	accountAccess aiapp.AccountAccessAuthorizer
	timeout       time.Duration
}

func NewTraceSearchAdapter(queries TracesSearcher, accounts AccountResolver, accountAccess aiapp.AccountAccessAuthorizer, timeout time.Duration) *TraceSearchAdapter {
	if timeout <= 0 {
		timeout = defaultEvidenceTimeout
	}
	return &TraceSearchAdapter{queries: queries, accounts: accounts, accountAccess: accountAccess, timeout: timeout}
}

var _ aiapp.TraceSearchPort = (*TraceSearchAdapter)(nil)

type TopologyGetAdapter struct {
	queries       TopologyQuerier
	accounts      AccountResolver
	accountAccess aiapp.AccountAccessAuthorizer
	timeout       time.Duration
}

func NewTopologyGetAdapter(queries TopologyQuerier, accounts AccountResolver, accountAccess aiapp.AccountAccessAuthorizer, timeout time.Duration) *TopologyGetAdapter {
	if timeout <= 0 {
		timeout = defaultEvidenceTimeout
	}
	return &TopologyGetAdapter{queries: queries, accounts: accounts, accountAccess: accountAccess, timeout: timeout}
}

var _ aiapp.TopologyGetPort = (*TopologyGetAdapter)(nil)

// authorizeAccount 两工具共通的账号解析 + agency 排除 + 对象级授权预检。
// 返回空串表示通过；否则为降级观测的 status（reason 经 out 参数回填）。
func authorizeAccount(ctx context.Context, userID, accountID string, accounts AccountResolver, access aiapp.AccountAccessAuthorizer, unsupportedReason string) (status, reason string) {
	if accounts == nil {
		return aiapp.EvidenceStatusError, "account_resolver_unavailable"
	}
	snapshot, err := accounts.ResolveAccount(ctx, accountID)
	if err != nil {
		return aiapp.EvidenceStatusError, evidenceErrorReason(err, "resolve integration account failed")
	}
	if snapshot == nil {
		return aiapp.EvidenceStatusError, "integration account not found"
	}
	if strings.EqualFold(strings.TrimSpace(snapshot.AuthType), "agency") {
		return aiapp.EvidenceStatusUnsupported, unsupportedReason
	}
	if access != nil && strings.TrimSpace(userID) != "" {
		ref := aiapp.AccountRef{
			AccountID: snapshot.AccountID,
			OwnerTeam: snapshot.OwnerTeam,
			Regions:   append([]string(nil), snapshot.Regions...),
		}
		if err := access.Authorize(ctx, userID, ref); err != nil {
			return aiapp.EvidenceStatusPermissionDenied, "no access to integration account for evidence"
		}
	}
	return "", ""
}

func (a *TraceSearchAdapter) Search(ctx context.Context, userID string, q aiapp.TraceSearchQuery) (*aiapp.TraceSearchResult, error) {
	if a == nil || a.queries == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "ai trace search adapter is not configured")
	}
	q.AccountID = strings.TrimSpace(q.AccountID)
	if q.AccountID == "" {
		return &aiapp.TraceSearchResult{Status: aiapp.EvidenceStatusSkipped, Reason: "no_account"}, nil
	}
	if status, reason := authorizeAccount(ctx, userID, q.AccountID, a.accounts, a.accountAccess, "agency auth does not support trace search"); status != "" {
		return &aiapp.TraceSearchResult{Status: status, Reason: reason}, nil
	}
	from, to := q.From, q.To
	if from <= 0 || to <= from {
		minutes := q.Minutes
		if minutes <= 0 {
			minutes = 60
		}
		now := time.Now().Unix()
		from, to = now-int64(minutes)*60, now
	}
	queryCtx, cancel := context.WithTimeout(ctx, a.timeout)
	defer cancel()
	result, err := a.queries.QueryTraces(queryCtx, obsapp.Actor{UserID: userID}, obsdomain.TraceQuery{
		AccountID: q.AccountID,
		Service:   strings.TrimSpace(q.Service),
		Operation: strings.TrimSpace(q.Operation),
		TraceID:   strings.TrimSpace(q.TraceID),
		ErrorOnly: q.ErrorOnly,
		// MinLatencyMS 传递模型过滤意图；IncludeSpanAttributes 恒 false——
		// attributes 的 server.address IP 不得进入 AI 侧（契约边界）。
		MinLatencyMS: q.MinLatencyMS,
		From:         from,
		To:           to,
		Limit:        q.Limit,
	})
	if err != nil {
		reason := evidenceErrorReason(err, "trace search failed")
		if errors.Is(queryCtx.Err(), context.DeadlineExceeded) {
			reason = "trace search timeout"
		}
		return &aiapp.TraceSearchResult{Status: aiapp.EvidenceStatusError, Reason: reason}, nil
	}
	out := &aiapp.TraceSearchResult{
		Status: aiapp.EvidenceStatusOK, EvidenceID: result.EvidenceID,
		Spans: make([]aiapp.TraceSearchSpan, 0, len(result.Spans)),
	}
	for _, span := range result.Spans {
		out.Spans = append(out.Spans, aiapp.TraceSearchSpan{
			TraceID: span.TraceID, SpanID: span.SpanID, ParentSpanID: span.ParentSpanID,
			Service: span.Service, Operation: span.Operation, StartTime: span.StartTime,
			DurationMS: span.DurationMS, Status: span.Status, Error: span.Error,
			ErrorSummary: span.ErrorSummary,
		})
	}
	return out, nil
}

func (a *TopologyGetAdapter) Get(ctx context.Context, userID string, q aiapp.TopologyGetQuery) (*aiapp.TopologyGetResult, error) {
	if a == nil || a.queries == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "ai topology adapter is not configured")
	}
	q.AccountID = strings.TrimSpace(q.AccountID)
	if q.AccountID == "" {
		return &aiapp.TopologyGetResult{Status: aiapp.EvidenceStatusSkipped, Reason: "no_account"}, nil
	}
	if status, reason := authorizeAccount(ctx, userID, q.AccountID, a.accounts, a.accountAccess, "agency auth does not support topology query"); status != "" {
		return &aiapp.TopologyGetResult{Status: status, Reason: reason}, nil
	}
	from, to := q.From, q.To
	if from <= 0 || to <= from {
		minutes := q.Minutes
		if minutes <= 0 {
			minutes = 60
		}
		now := time.Now().Unix()
		from, to = now-int64(minutes)*60, now
	}
	queryCtx, cancel := context.WithTimeout(ctx, a.timeout)
	defer cancel()
	result, err := a.queries.QueryTopology(queryCtx, obsapp.Actor{UserID: userID}, obsdomain.TopologyQuery{
		AccountID:     q.AccountID,
		ApplicationID: strings.TrimSpace(q.ApplicationID),
		From:          from,
		To:            to,
	})
	if err != nil {
		reason := evidenceErrorReason(err, "topology query failed")
		if errors.Is(queryCtx.Err(), context.DeadlineExceeded) {
			reason = "topology query timeout"
		}
		return &aiapp.TopologyGetResult{Status: aiapp.EvidenceStatusError, Reason: reason}, nil
	}
	out := &aiapp.TopologyGetResult{Status: aiapp.EvidenceStatusOK, EvidenceID: result.EvidenceID}
	nodes := result.Topology.Nodes
	edges := result.Topology.Edges
	if len(nodes) > topologyMaxNodes {
		nodes = nodes[:topologyMaxNodes]
		out.Truncated = true
	}
	if len(edges) > topologyMaxEdges {
		edges = edges[:topologyMaxEdges]
		out.Truncated = true
	}
	out.Nodes = make([]aiapp.TopologyGetNode, 0, len(nodes))
	for _, node := range nodes {
		out.Nodes = append(out.Nodes, aiapp.TopologyGetNode{
			NodeID: node.NodeID, Name: node.Name, Type: node.Type,
			ErrorRate: node.ErrorRate, P95MS: node.P95MS,
		})
	}
	out.Edges = make([]aiapp.TopologyGetEdge, 0, len(edges))
	for _, edge := range edges {
		out.Edges = append(out.Edges, aiapp.TopologyGetEdge{
			From: edge.From, To: edge.To, CallCount: edge.CallCount, ErrorRate: edge.ErrorRate,
		})
	}
	return out, nil
}
