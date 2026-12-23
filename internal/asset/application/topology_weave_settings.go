package application

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/asset/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/734965549/aiops/pkg/logger"
)

// 运行时织网开关服务（2026-12-22）。
//
// 部署配置 asset.weave_enabled / asset.weave_lifecycle_enabled 默认开启并作为部署级上限：
// 显式 false 时前端不能打开；配置为 true 时前端可关闭/重新开启，选择持久化到
// asset_topology_weave_setting（无行时按部署配置默认值生效）。
// worker 每轮 tick 通过 WeaveEnabled/LifecycleEnabled 读取生效值，实现免重启即时关闭。

const (
	defaultWeaveIntervalSeconds          = 21600
	defaultWeaveLifecycleIntervalSeconds = 3600
)

// TopologyWeaveSettingsConfig 部署配置层输入。
type TopologyWeaveSettingsConfig struct {
	WeaveEnabled             bool
	LifecycleEnabled         bool
	WeaveIntervalSeconds     int
	LifecycleIntervalSeconds int
}

// TopologyWeaveSettingsView 运行时开关对外视图；生效值已合并部署配置上限。
type TopologyWeaveSettingsView struct {
	WeaveEnabled             bool
	LifecycleEnabled         bool
	ConfigWeaveEnabled       bool
	ConfigLifecycleEnabled   bool
	WeaveIntervalSeconds     int
	LifecycleIntervalSeconds int
	UpdatedBy                string
	UpdatedAt                *time.Time
}

// TopologyWeaveSettingsInput 开关更新输入；nil 表示保持当前值。
type TopologyWeaveSettingsInput struct {
	WeaveEnabled     *bool
	LifecycleEnabled *bool
}

// TopologyWeaveSettingsService 运行时开关用例编排。
type TopologyWeaveSettingsService struct {
	repo  domain.WeaveRuntimeSettingRepository
	audit AuditRecorder
	cfg   TopologyWeaveSettingsConfig
}

func NewTopologyWeaveSettingsService(repo domain.WeaveRuntimeSettingRepository, audit AuditRecorder, cfg TopologyWeaveSettingsConfig) *TopologyWeaveSettingsService {
	if audit == nil {
		audit = NoopAuditRecorder{}
	}
	if cfg.WeaveIntervalSeconds <= 0 {
		cfg.WeaveIntervalSeconds = defaultWeaveIntervalSeconds
	}
	if cfg.LifecycleIntervalSeconds <= 0 {
		cfg.LifecycleIntervalSeconds = defaultWeaveLifecycleIntervalSeconds
	}
	return &TopologyWeaveSettingsService{repo: repo, audit: audit, cfg: cfg}
}

// Get 返回运行时开关真实视图（生效值 = 部署配置 && 持久化行值）。
func (s *TopologyWeaveSettingsService) Get(ctx context.Context) (*TopologyWeaveSettingsView, error) {
	if s == nil || s.repo == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "topology weave settings service is not configured")
	}
	setting, err := s.repo.Get(ctx)
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return nil, wrapAssetError(err, "load topology weave settings failed")
	}
	view := &TopologyWeaveSettingsView{
		WeaveEnabled:             s.cfg.WeaveEnabled,
		LifecycleEnabled:         s.cfg.LifecycleEnabled,
		ConfigWeaveEnabled:       s.cfg.WeaveEnabled,
		ConfigLifecycleEnabled:   s.cfg.LifecycleEnabled,
		WeaveIntervalSeconds:     s.cfg.WeaveIntervalSeconds,
		LifecycleIntervalSeconds: s.cfg.LifecycleIntervalSeconds,
	}
	if setting != nil {
		view.WeaveEnabled = s.cfg.WeaveEnabled && setting.WeaveEnabled
		view.LifecycleEnabled = s.cfg.LifecycleEnabled && setting.LifecycleEnabled
		view.UpdatedBy = setting.UpdatedBy
		updated := setting.UpdatedAt
		view.UpdatedAt = &updated
	}
	return view, nil
}

// Update 更新运行时开关并写审计；部署配置显式 false 的开关不可被前端打开。
func (s *TopologyWeaveSettingsService) Update(ctx context.Context, actor Actor, input TopologyWeaveSettingsInput) (*TopologyWeaveSettingsView, error) {
	if s == nil || s.repo == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "topology weave settings service is not configured")
	}
	if input.WeaveEnabled == nil && input.LifecycleEnabled == nil {
		return nil, apperr.New(apperr.CodeInvalidArgument, "at least one of weave_enabled or lifecycle_enabled is required")
	}
	current, err := s.repo.Get(ctx)
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return nil, wrapAssetError(err, "load topology weave settings failed")
	}
	desiredWeave := s.cfg.WeaveEnabled
	desiredLifecycle := s.cfg.LifecycleEnabled
	if current != nil {
		desiredWeave = current.WeaveEnabled
		desiredLifecycle = current.LifecycleEnabled
	}
	if input.WeaveEnabled != nil {
		if *input.WeaveEnabled && !s.cfg.WeaveEnabled {
			return nil, apperr.New(apperr.CodeFailedPrecondition, "topology weave periodic worker is disabled by deployment config")
		}
		desiredWeave = *input.WeaveEnabled
	}
	if input.LifecycleEnabled != nil {
		if *input.LifecycleEnabled && !s.cfg.LifecycleEnabled {
			return nil, apperr.New(apperr.CodeFailedPrecondition, "topology weave lifecycle worker is disabled by deployment config")
		}
		desiredLifecycle = *input.LifecycleEnabled
	}
	setting := &domain.WeaveRuntimeSetting{
		SettingID:        domain.DefaultWeaveSettingID,
		WeaveEnabled:     desiredWeave,
		LifecycleEnabled: desiredLifecycle,
		UpdatedBy:        strings.TrimSpace(actor.UserID),
	}
	if err := s.repo.Upsert(ctx, setting); err != nil {
		return nil, wrapAssetError(err, "save topology weave settings failed")
	}
	_ = s.audit.Record(ctx, AuditRecord{
		ResourceType: "topology_weave_settings",
		ResourceID:   domain.DefaultWeaveSettingID,
		Action:       AuditUpdateWeaveSettings,
		UserID:       actor.UserID,
		Payload: map[string]any{
			"weave_enabled":     desiredWeave,
			"lifecycle_enabled": desiredLifecycle,
		},
	})
	return s.Get(ctx)
}

// WeaveEnabled 报告周期织网当前是否生效；读取失败按关闭处理（模型成本 fail-closed）。
func (s *TopologyWeaveSettingsService) WeaveEnabled(ctx context.Context) bool {
	if s == nil {
		return false
	}
	view, err := s.Get(ctx)
	if err != nil {
		logger.From(ctx).Warn("topology weave settings load failed, skip periodic weave round", logger.Error(err))
		return false
	}
	return view.WeaveEnabled
}

// LifecycleEnabled 报告生命周期重验当前是否生效；读取失败按关闭处理。
func (s *TopologyWeaveSettingsService) LifecycleEnabled(ctx context.Context) bool {
	if s == nil {
		return false
	}
	view, err := s.Get(ctx)
	if err != nil {
		logger.From(ctx).Warn("topology weave settings load failed, skip lifecycle round", logger.Error(err))
		return false
	}
	return view.LifecycleEnabled
}
