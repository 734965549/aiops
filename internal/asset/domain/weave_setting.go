package domain

import (
	"context"
	"time"
)

// DefaultWeaveSettingID 是运行时编织开关的单行业务标识（全局唯一设置行）。
const DefaultWeaveSettingID = "default"

// WeaveRuntimeSetting 是 AI 拓扑编织两路周期 worker 的运行时开关持久化记录。
//
// 部署配置 asset.weave_enabled / weave_lifecycle_enabled 默认开启并作为部署级上限；
// 前端拓扑页可关闭或重新开启，选择持久化到本表（无行时按部署配置默认值生效）。
type WeaveRuntimeSetting struct {
	SettingID        string
	WeaveEnabled     bool
	LifecycleEnabled bool
	UpdatedBy        string
	CreatedAt        time.Time
	UpdatedAt        time.Time
}

// WeaveRuntimeSettingRepository 运行时编织开关持久化接口。
type WeaveRuntimeSettingRepository interface {
	// Get 读取运行时开关；无记录返回 ErrNotFound（调用方回退部署配置）。
	Get(ctx context.Context) (*WeaveRuntimeSetting, error)
	// Upsert 按 setting_id 幂等写入运行时开关。
	Upsert(ctx context.Context, setting *WeaveRuntimeSetting) error
}
