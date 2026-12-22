package application

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/734965549/aiops/internal/alert/domain"
	"github.com/734965549/aiops/pkg/logger"
)

// 历史告警归属持久化回填：Alert 接入/读时兜底之外，后台 worker 按 asset_backfill_at
// 标记逐批扫描缺 application_id/resource_id 的历史告警，复用同一 AssetMatcher 规则
// 解析 CMDB 业务应用与资源并持久化写回告警行；匹配失败/无业务归属时只写尝试标记，
// 不臆造归属，也不重复扫描。

// AssetBackfillLink 是一次回填要写入的告警归属字段（空字段不写）。
type AssetBackfillLink = domain.AssetBackfillLink

// AssetBackfillRepository 是告警归属回填所需的最小仓储面（可选实现，不扩大既有仓储接口）。
type AssetBackfillRepository interface {
	ListMissingAssetLinks(ctx context.Context, limit int) ([]domain.Alert, error)
	UpdateAssetLinks(ctx context.Context, link AssetBackfillLink, checkedAt time.Time) error
}

// AssetBackfillResult 汇总一轮回填扫描结果。
type AssetBackfillResult struct {
	Scanned int
	Matched int
	Updated int
	Marked  int
	Failed  int
}

// AlertAssetBackfillService 历史告警归属持久化回填服务。
type AlertAssetBackfillService struct {
	repo      AssetBackfillRepository
	matcher   AssetMatcher
	audit     AuditRecorder
	now       func() time.Time
	batch     int
	maxBatch  int
	mu        sync.Mutex
	attempted map[string]time.Time
}

func NewAlertAssetBackfillService(repo AssetBackfillRepository, matcher AssetMatcher, audit AuditRecorder) *AlertAssetBackfillService {
	if audit == nil {
		audit = NoopAuditRecorder{}
	}
	return &AlertAssetBackfillService{
		repo: repo, matcher: matcher, audit: audit, now: time.Now,
		batch: 500, maxBatch: 4, attempted: map[string]time.Time{},
	}
}

// RunOnce 扫描一批缺失归属的历史告警并尝试回填。
func (s *AlertAssetBackfillService) RunOnce(ctx context.Context, limit int) (AssetBackfillResult, error) {
	var res AssetBackfillResult
	if s == nil || s.repo == nil || s.matcher == nil {
		return res, nil
	}
	if limit <= 0 {
		limit = s.batch
	}
	rows, err := s.repo.ListMissingAssetLinks(ctx, limit)
	if err != nil {
		return res, err
	}
	res.Scanned = len(rows)
	now := time.Now().UTC()
	if s.now != nil {
		now = s.now().UTC()
	}
	for i := range rows {
		alert := rows[i]
		if s.skipRecentlyAttempted(alert.ID, now) {
			continue
		}
		matched, err := s.matcher.Match(ctx, AssetMatchInput{
			SourceType: alert.Source, ApplicationName: alert.ApplicationName,
			ResourceName: alert.ResourceName, ResourceType: alert.ResourceType,
			Environment: alert.Environment, Labels: alert.Labels,
		})
		if err != nil {
			res.Failed++
			s.forgetAttempted(alert.ID)
			logger.From(ctx).Warn("alert asset backfill match failed",
				logger.String("alert_id", alert.ID), logger.Error(err))
			continue
		}
		link := assetBackfillLinkFor(alert, matched)
		if link.ApplicationID != "" || link.ResourceID != "" || link.ApplicationName != "" || link.ResourceName != "" {
			res.Matched++
		}
		if err := s.repo.UpdateAssetLinks(ctx, link, now); err != nil {
			res.Failed++
			s.forgetAttempted(alert.ID)
			logger.From(ctx).Warn("alert asset backfill persist failed",
				logger.String("alert_id", alert.ID), logger.Error(err))
			continue
		}
		if link.ApplicationID != "" || link.ResourceID != "" || link.ApplicationName != "" || link.ResourceName != "" {
			res.Updated++
		} else {
			res.Marked++
		}
		s.markAttempted(alert.ID, now)
	}
	if res.Updated > 0 || res.Marked > 0 || res.Failed > 0 {
		_ = s.audit.Record(ctx, AuditRecord{
			ResourceType: "alert",
			ResourceID:   "alert_asset_backfill",
			Action:       AuditAssetBackfill,
			UserID:       "system:alert-asset-backfill",
			Payload: map[string]any{
				"scanned": res.Scanned, "matched": res.Matched,
				"updated": res.Updated, "marked": res.Marked, "failed": res.Failed,
			},
		})
	}
	return res, nil
}

func assetBackfillLinkFor(alert domain.Alert, matched AssetMatchResult) AssetBackfillLink {
	link := AssetBackfillLink{AlertID: alert.ID}
	if strings.TrimSpace(alert.ApplicationID) == "" && strings.TrimSpace(matched.ApplicationID) != "" {
		link.ApplicationID = strings.TrimSpace(matched.ApplicationID)
		if name := strings.TrimSpace(matched.ApplicationName); name != "" {
			link.ApplicationName = name
		} else if name := strings.TrimSpace(alert.ApplicationName); name != "" {
			link.ApplicationName = name
		}
	} else if strings.TrimSpace(alert.ApplicationName) == "" && strings.TrimSpace(matched.ApplicationName) != "" {
		link.ApplicationName = strings.TrimSpace(matched.ApplicationName)
	}
	rawCloudID := strings.TrimSpace(alert.Labels["cloud_resource_id"])
	resourceIsRawCloudID := strings.TrimSpace(alert.ResourceID) == "" ||
		(rawCloudID != "" && strings.TrimSpace(alert.ResourceID) == rawCloudID)
	if resourceIsRawCloudID && strings.TrimSpace(matched.ResourceID) != "" {
		link.ResourceID = strings.TrimSpace(matched.ResourceID)
		if name := strings.TrimSpace(matched.ResourceName); name != "" {
			link.ResourceName = name
		}
	} else if strings.TrimSpace(alert.ResourceName) == "" && strings.TrimSpace(matched.ResourceName) != "" {
		link.ResourceName = strings.TrimSpace(matched.ResourceName)
	}
	return link
}

// Start 启动后台回填循环：启动后立即执行一次（受批次上限约束），此后按 interval 周期运行。
func (s *AlertAssetBackfillService) Start(parent context.Context, interval time.Duration) {
	if s == nil || s.repo == nil || s.matcher == nil {
		return
	}
	if interval <= 0 {
		interval = 10 * time.Minute
	}
	go func() {
		run := func() {
			for i := 0; i < s.maxBatch; i++ {
				res, err := s.RunOnce(parent, s.batch)
				if err != nil {
					logger.From(parent).Warn("alert asset backfill round failed", logger.Error(err))
					return
				}
				if res.Scanned < s.batch {
					return
				}
				if parent.Err() != nil {
					return
				}
			}
		}
		run()
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-parent.Done():
				return
			case <-ticker.C:
				run()
			}
		}
	}()
}

func (s *AlertAssetBackfillService) skipRecentlyAttempted(alertID string, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	last, ok := s.attempted[alertID]
	if ok && now.Sub(last) < time.Hour {
		return true
	}
	return false
}

func (s *AlertAssetBackfillService) markAttempted(alertID string, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.attempted[alertID] = now
}

func (s *AlertAssetBackfillService) forgetAttempted(alertID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.attempted, alertID)
}
