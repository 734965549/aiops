// Package alerttrigger 实现告警 firing -> 巡检策略自动触发（批次 W1a）。
// 匹配维度：账号（alert labels account_id 对齐 scope.account_id）、
// 资源类型（scope.resource_types 空=不限，否则须含 alert.resource_type）、
// 应用（scope.application_ids 空=不限，否则须含 alert.application_id）。
// 批次 W1g 扩展 severity/region 筛选（空=不限）：severity 对齐平台级别
// 小写枚举，region 对齐告警 labels["region"]（无标签视为不匹配非空筛选）；
// 两维只筛触发，采集侧 region 仍由策略账号证据解析固有承载（契约 §6.2）。
package alerttrigger

import (
	"context"
	"strings"
	"sync"
	"time"

	alertdomain "github.com/734965549/aiops/internal/alert/domain"
	"github.com/734965549/aiops/internal/inspection/application"
	"github.com/734965549/aiops/internal/inspection/domain"
	"github.com/734965549/aiops/pkg/logger"
)

// dedupTTL 是同一 (告警,策略) 触发去重窗口：覆盖告警 firing 持续期的
// 重复 webhook 推送。进程内实现——多实例/重启下重复 firing 可能重复触发，
// 巡检只读采集幂等无害，如实登记（契约 §6.7）。
const dedupTTL = time.Hour

// maxConcurrent 限制告警触发巡检的并发执行数：告警风暴下超出并发的
// 触发被跳过并记日志（不排队——排队会掩盖风暴语义且证据时效性流失）。
const maxConcurrent = 2

// Runner 是触发执行端口（生产为 RunService.TriggerRun，测试可替身）。
type Runner interface {
	TriggerRun(ctx context.Context, actor application.Actor, policyID string, trigger domain.TriggerType) (*application.RunDTO, error)
}

type runServiceRunner struct {
	svc *application.RunService
}

func (r runServiceRunner) TriggerRun(ctx context.Context, actor application.Actor, policyID string, trigger domain.TriggerType) (*application.RunDTO, error) {
	return r.svc.TriggerRun(ctx, actor, policyID, trigger)
}

// Hook 告警 firing 钩子。实现 alert 模块 AlertFiringHook 接口——
// best-effort、快速返回：匹配与去重同步完成，真实巡检在受并发约束的
// 后台 goroutine 执行（context.WithoutCancel 保留 trace 链值、脱离请求取消）。
type Hook struct {
	policies domain.PolicyRepository
	runner   Runner
	sem      chan struct{}

	mu  sync.Mutex
	seen map[string]time.Time
}

func NewHook(policies domain.PolicyRepository, runs *application.RunService) *Hook {
	return &Hook{
		policies: policies,
		runner:   runServiceRunner{svc: runs},
		sem:      make(chan struct{}, maxConcurrent),
		seen:     map[string]time.Time{},
	}
}

// NewHookWithRunner 测试用构造：注入执行替身。
func NewHookWithRunner(policies domain.PolicyRepository, runner Runner) *Hook {
	h := NewHook(policies, nil)
	h.runner = runner
	return h
}

func (h *Hook) OnAlertFiring(ctx context.Context, alert *alertdomain.Alert) {
	if h == nil || h.policies == nil || h.runner == nil || alert == nil {
		return
	}
	matched := h.matchPolicies(ctx, alert)
	for _, policy := range matched {
		if !h.claim(alert.ID, policy.PolicyID) {
			continue
		}
		select {
		case h.sem <- struct{}{}:
			policyID := policy.PolicyID
			go func() {
				defer func() { <-h.sem }()
				defer func() {
					if r := recover(); r != nil {
						logger.From(ctx).Error("alert-triggered inspection panicked",
							logger.String("alert_id", alert.ID), logger.String("policy_id", policyID), logger.Any("panic", r))
					}
				}()
				// WithoutCancel 保留 trace/user 链值但脱离请求取消——告警接入
				// 请求返回后巡检仍需完成；链路归因不断裂（项目 context 规则）。
				runCtx := context.WithoutCancel(ctx)
				if _, err := h.runner.TriggerRun(runCtx, application.Actor{UserID: "system-alert-trigger", DisplayName: "告警自动触发"}, policyID, domain.TriggerAlert); err != nil {
					logger.From(runCtx).Warn("alert-triggered inspection failed",
						logger.String("alert_id", alert.ID), logger.String("policy_id", policyID), logger.Error(err))
				}
			}()
		default:
			logger.From(ctx).Warn("alert-triggered inspection skipped: concurrency saturated",
				logger.String("alert_id", alert.ID), logger.String("policy_id", policy.PolicyID))
		}
	}
}

// matchPolicies 按账号/资源类型/应用/severity/region 五维匹配启用策略
//（severity/region 批次 W1g 扩展，空=不限向后兼容）。
func (h *Hook) matchPolicies(ctx context.Context, alert *alertdomain.Alert) []domain.InspectionPolicy {
	enabled := true
	items, err := h.policies.List(ctx, domain.PolicyFilter{Enabled: &enabled, Limit: 200})
	if err != nil {
		logger.From(ctx).Warn("alert-triggered inspection policy list failed", logger.Error(err))
		return nil
	}
	accountID := strings.TrimSpace(alert.Labels["account_id"])
	resourceType := strings.ToLower(strings.TrimSpace(alert.ResourceType))
	applicationID := strings.TrimSpace(alert.ApplicationID)
	severity := strings.ToLower(strings.TrimSpace(string(alert.Severity)))
	region := strings.TrimSpace(alert.Labels["region"])
	out := make([]domain.InspectionPolicy, 0, len(items))
	for _, policy := range items {
		if !policy.Enabled {
			continue
		}
		scope := policy.Scope
		if accountID == "" || !strings.EqualFold(strings.TrimSpace(scope.AccountID), accountID) {
			continue
		}
		if len(scope.ResourceTypes) > 0 && !containsFold(scope.ResourceTypes, resourceType) {
			continue
		}
		if len(scope.ApplicationIDs) > 0 && !containsString(scope.ApplicationIDs, applicationID) {
			continue
		}
		// severity 筛选（W1g）：低级别告警不触发昂贵巡检是核心运营诉求；
		// 空=不限（存量策略语义不变）。
		if len(scope.Severities) > 0 && !containsString(scope.Severities, severity) {
			continue
		}
		// region 筛选（W1g）：只筛触发不扩采集面；告警无 region 标签时
		// 不匹配非空筛选——宁可少触发不可错触发（同 account_id 缺标签口径）。
		if len(scope.Regions) > 0 && !containsString(scope.Regions, region) {
			continue
		}
		out = append(out, policy)
	}
	return out
}

// claim 去重占位：同 (告警,策略) 窗口期内只触发一次。
func (h *Hook) claim(alertID, policyID string) bool {
	key := alertID + "|" + policyID
	now := time.Now()
	h.mu.Lock()
	defer h.mu.Unlock()
	// 顺手清扫过期项，防内存缓增。
	for k, ts := range h.seen {
		if now.Sub(ts) > dedupTTL {
			delete(h.seen, k)
		}
	}
	if ts, ok := h.seen[key]; ok && now.Sub(ts) <= dedupTTL {
		return false
	}
	h.seen[key] = now
	return true
}

func containsFold(list []string, v string) bool {
	for _, item := range list {
		if strings.EqualFold(strings.TrimSpace(item), v) {
			return true
		}
	}
	return false
}

func containsString(list []string, v string) bool {
	for _, item := range list {
		if strings.TrimSpace(item) == v {
			return true
		}
	}
	return false
}
