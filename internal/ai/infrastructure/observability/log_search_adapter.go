package observability

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	obsapp "github.com/734965549/aiops/internal/observability/application"
	obsdomain "github.com/734965549/aiops/internal/observability/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

// logMessageMaxRunes 单条日志 message 截断上限（契约 §10.12.1：200 字符）。
const logMessageMaxRunes = 200

// LogsSearcher 是 logs.search 适配器依赖的最小查询面（obsapp.QueryService 实现）。
type LogsSearcher interface {
	SearchLogs(ctx context.Context, actor obsapp.Actor, q obsdomain.LogQuery) (*obsapp.LogSearchResult, error)
}

// LogSearchAdapter 实现 aiapp.LogSearchPort（批次 J5c）。
// 数据范围与 metrics.query 同一姿势：账号解析 + owner_team/region 对象级授权，
// 授权链路未配置时 fail-closed；业务失败以 Result.Status 降级表达。
type LogSearchAdapter struct {
	queries       LogsSearcher
	accounts      AccountResolver
	accountAccess aiapp.AccountAccessAuthorizer
	timeout       time.Duration
}

func NewLogSearchAdapter(
	queries LogsSearcher,
	accounts AccountResolver,
	accountAccess aiapp.AccountAccessAuthorizer,
	timeout time.Duration,
) *LogSearchAdapter {
	if timeout <= 0 {
		timeout = defaultEvidenceTimeout
	}
	return &LogSearchAdapter{
		queries: queries, accounts: accounts, accountAccess: accountAccess, timeout: timeout,
	}
}

var _ aiapp.LogSearchPort = (*LogSearchAdapter)(nil)

func (a *LogSearchAdapter) Search(ctx context.Context, userID string, q aiapp.LogSearchQuery) (*aiapp.LogSearchResult, error) {
	if a == nil || a.queries == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "ai log search adapter is not configured")
	}
	q.AccountID = strings.TrimSpace(q.AccountID)
	if q.AccountID == "" {
		return &aiapp.LogSearchResult{Status: aiapp.EvidenceStatusSkipped, Reason: "no_account"}, nil
	}
	if a.accounts == nil {
		return &aiapp.LogSearchResult{Status: aiapp.EvidenceStatusError, Reason: "account_resolver_unavailable"}, nil
	}
	snapshot, err := a.accounts.ResolveAccount(ctx, q.AccountID)
	if err != nil {
		return &aiapp.LogSearchResult{Status: aiapp.EvidenceStatusError, Reason: evidenceErrorReason(err, "resolve integration account failed")}, nil
	}
	if snapshot == nil {
		return &aiapp.LogSearchResult{Status: aiapp.EvidenceStatusError, Reason: "integration account not found"}, nil
	}
	if strings.EqualFold(strings.TrimSpace(snapshot.AuthType), "agency") {
		return &aiapp.LogSearchResult{Status: aiapp.EvidenceStatusUnsupported, Reason: "agency auth does not support log search"}, nil
	}
	if a.accountAccess != nil && strings.TrimSpace(userID) != "" {
		ref := aiapp.AccountRef{
			AccountID: snapshot.AccountID,
			OwnerTeam: snapshot.OwnerTeam,
			Regions:   append([]string(nil), snapshot.Regions...),
		}
		if err := a.accountAccess.Authorize(ctx, userID, ref); err != nil {
			return &aiapp.LogSearchResult{Status: aiapp.EvidenceStatusPermissionDenied, Reason: "no access to integration account for evidence"}, nil
		}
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
	result, err := a.queries.SearchLogs(queryCtx, obsapp.Actor{UserID: userID}, obsdomain.LogQuery{
		AccountID: q.AccountID,
		Service:   strings.TrimSpace(q.Service),
		Keyword:   strings.TrimSpace(q.Keyword),
		TraceID:   strings.TrimSpace(q.TraceID),
		// MinSeverity 是 AI 只读证据采集专用字段（domain 注释），本工具同属该口径。
		MinSeverity: strings.ToUpper(strings.TrimSpace(q.MinSeverity)),
		From:        from,
		To:          to,
		Limit:       q.Limit,
	})
	if err != nil {
		reason := evidenceErrorReason(err, "log search failed")
		if errors.Is(queryCtx.Err(), context.DeadlineExceeded) {
			reason = "log search timeout"
		}
		return &aiapp.LogSearchResult{Status: aiapp.EvidenceStatusError, Reason: reason}, nil
	}
	out := &aiapp.LogSearchResult{
		Status: aiapp.EvidenceStatusOK, EvidenceID: result.EvidenceID,
		Entries: make([]aiapp.LogSearchEntry, 0, len(result.Entries)),
	}
	for _, entry := range result.Entries {
		message, truncated := truncateLogMessage(entry.Message)
		out.Entries = append(out.Entries, aiapp.LogSearchEntry{
			Timestamp: entry.Timestamp, Level: entry.Level, Service: entry.Service,
			Message: message, TraceID: entry.TraceID, Truncated: truncated,
		})
	}
	return out, nil
}

// truncateLogMessage 单条日志截断至 200 字符（rune 口径），超出以 … 结尾并标注。
func truncateLogMessage(message string) (string, bool) {
	if utf8.RuneCountInString(message) <= logMessageMaxRunes {
		return message, false
	}
	runes := []rune(message)
	return string(runes[:logMessageMaxRunes]) + "…", true
}
