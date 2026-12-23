package alert

import (
	"context"
	"strings"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	alertdomain "github.com/734965549/aiops/internal/alert/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/734965549/aiops/pkg/logger"
)

var _ aiapp.AlertClusterReader = (*ReaderAdapter)(nil)

// ListForCluster 按同应用/同资源锚点读取窗口内告警候选，并逐条做数据范围校验。
// 查询候选先按 last_seen 排序截断，再按窗口过滤；未授权告警静默跳过，不泄露存在性。
func (a *ReaderAdapter) ListForCluster(ctx context.Context, userID string, q aiapp.AlertClusterReaderQuery) ([]*aiapp.AlertContext, error) {
	if a == nil || a.alerts == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "alert reader is not configured")
	}
	limit := q.Limit
	if limit <= 0 {
		limit = aiapp.AlertClusterDefaultMaxAlerts
	}
	if limit > aiapp.AlertClusterMaxAlerts {
		limit = aiapp.AlertClusterMaxAlerts
	}
	out := make([]*aiapp.AlertContext, 0, 8)
	seen := map[string]bool{}
	load := func(filter alertdomain.AlertFilter) error {
		if len(out) >= limit {
			return nil
		}
		filter.Limit = limit * 2 // 预取放宽，窗口过滤与数据范围跳过后再截断
		if filter.Limit > 400 {
			filter.Limit = 400
		}
		rows, err := a.alerts.List(ctx, filter)
		if err != nil {
			return apperr.Wrap(err, apperr.CodeInternal, "list cluster alerts failed")
		}
		for i := range rows {
			row := &rows[i]
			if row.ID == "" || seen[row.ID] || !rowWithinClusterWindow(row, q) {
				continue
			}
			snapshot := toAlertContext(row)
			if err := a.authorizeScope(ctx, userID, snapshot); err != nil {
				if apperr.CodeOf(err) == apperr.CodePermissionDenied {
					continue
				}
				logger.From(ctx).Warn("alert cluster scope check failed",
					logger.String("alert_id", row.ID), logger.Error(err))
				return err
			}
			a.enrichAssetSnapshot(ctx, snapshot)
			seen[row.ID] = true
			out = append(out, snapshot)
			if len(out) >= limit {
				break
			}
		}
		return nil
	}
	appID := strings.TrimSpace(q.ApplicationID)
	resourceID := strings.TrimSpace(q.ResourceID)
	if appID != "" {
		if err := load(alertdomain.AlertFilter{ApplicationID: appID}); err != nil {
			return nil, err
		}
	}
	if resourceID != "" && len(out) < limit {
		if err := load(alertdomain.AlertFilter{ResourceID: resourceID}); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func rowWithinClusterWindow(row *alertdomain.Alert, q aiapp.AlertClusterReaderQuery) bool {
	if row == nil {
		return false
	}
	first := row.FirstSeenAt.Unix()
	last := row.LastSeenAt.Unix()
	if q.WindowEnd > 0 && first > q.WindowEnd {
		return false
	}
	if q.WindowStart > 0 {
		if last >= q.WindowStart {
			return true
		}
		if row.RecoveredAt != nil && row.RecoveredAt.Unix() >= q.WindowStart {
			return true
		}
		return false
	}
	return true
}
