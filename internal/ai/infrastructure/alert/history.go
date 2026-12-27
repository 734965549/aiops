package alert

import (
	"context"
	"sort"
	"strings"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	alertdomain "github.com/734965549/aiops/internal/alert/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/734965549/aiops/pkg/logger"
)

const (
	alertResourceHistoryDefaultLimit = 20
	alertResourceHistoryMaxLimit     = 50
)

var _ aiapp.AlertResourceHistoryReader = (*ReaderAdapter)(nil)

// ListForResourceWindow 读取分析时段内某资源的告警历史，逐条做数据范围校验。
// 资源引用同时兼容 CMDB resource_id 和告警 labels 中的云资源标识；未授权告警静默跳过。
func (a *ReaderAdapter) ListForResourceWindow(ctx context.Context, userID string, q aiapp.AlertResourceHistoryQuery) ([]*aiapp.AlertContext, error) {
	if a == nil || a.alerts == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "alert reader is not configured")
	}
	refs := compactResourceRefs(q.ResourceID, q.CloudResourceID)
	if len(refs) == 0 {
		return []*aiapp.AlertContext{}, nil
	}
	limit := q.Limit
	if limit <= 0 {
		limit = alertResourceHistoryDefaultLimit
	}
	if limit > alertResourceHistoryMaxLimit {
		limit = alertResourceHistoryMaxLimit
	}
	rows, err := a.alerts.List(ctx, alertdomain.AlertFilter{ResourceRefs: refs, Limit: limit * 2})
	if err != nil {
		return nil, apperr.Wrap(err, apperr.CodeInternal, "list resource alert history failed")
	}
	out := make([]*aiapp.AlertContext, 0, limit)
	seen := map[string]bool{}
	for i := range rows {
		row := &rows[i]
		if row.ID == "" || seen[row.ID] || !alertRowOverlapsWindow(row, q.WindowStart, q.WindowEnd) {
			continue
		}
		snapshot := toAlertContext(row)
		if err := a.authorizeScope(ctx, userID, snapshot); err != nil {
			if apperr.CodeOf(err) == apperr.CodePermissionDenied {
				continue
			}
			logger.From(ctx).Warn("resource alert history scope check failed",
				logger.String("alert_id", row.ID), logger.Error(err))
			return nil, err
		}
		a.enrichAssetSnapshot(ctx, snapshot)
		seen[row.ID] = true
		out = append(out, snapshot)
		if len(out) >= limit {
			break
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].FirstSeenAt != out[j].FirstSeenAt {
			return out[i].FirstSeenAt < out[j].FirstSeenAt
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

func compactResourceRefs(values ...string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(values))
	for _, value := range values {
		ref := strings.TrimSpace(value)
		if ref == "" || seen[ref] {
			continue
		}
		seen[ref] = true
		out = append(out, ref)
	}
	return out
}

func alertRowOverlapsWindow(row *alertdomain.Alert, windowStart, windowEnd int64) bool {
	if row == nil {
		return false
	}
	first := row.FirstSeenAt.Unix()
	last := row.LastSeenAt.Unix()
	if windowEnd > 0 && first > windowEnd {
		return false
	}
	if windowStart > 0 {
		if last >= windowStart {
			return true
		}
		if row.RecoveredAt != nil && row.RecoveredAt.Unix() >= windowStart {
			return true
		}
		return false
	}
	return true
}
