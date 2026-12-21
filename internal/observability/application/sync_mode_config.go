package application

import (
	"encoding/json"
	"strings"

	"github.com/734965549/aiops/internal/observability/domain"
)

// 同步模式，见 ops/huawei-ces-sync-contract.md §4。
const (
	SyncModeCES    = "ces"    // 分组口径模式：依赖 CES 资源分组/资源列表发现资源
	SyncModeHybrid = "hybrid" // 增强模式：先 ces 全量发现并入库，再用原生 API 增强详情
	SyncModeNative = "native" // 默认模式：原生 API 逐类型全量发现（native-first，见 ADR 决策 1）
	// SyncModeFake 标识 auth_type=none 的 fake 路径：scope 非权威，不填充 SuccessfulTypes，
	// 不参与权威反向 stale，见 ops/huawei-ces-sync-contract.md §13.1。
	// SyncModeFake 仅测试用途，不作为业务配置模式；业务决策不得依赖 fake。
	SyncModeFake = "fake"
)

const (
	defaultSyncMode = SyncModeNative
	// DefaultRawRowBudget 单区域单次同步的原始行预算，按 region 独立计额，按原始行计数，见 ops/huawei-ces-sync-contract.md §11。
	// native 模式下该预算角色为全局总量保险丝：单 region 全部类型合计原始行上限（Q1=20000/region）。
	DefaultRawRowBudget int = 20000
	// DefaultMaxResources 保持向后兼容，等价于 DefaultRawRowBudget。
	DefaultMaxResources = DefaultRawRowBudget
	// MaxConfiguredResources 允许配置的最大资源数上限，防止用户误配过大值。
	MaxConfiguredResources int = 20000
	// DefaultPerTypeBudget native 模式逐类型独立预算默认值（ADR Q1：每类型每 region 2000 条），
	// 见 docs/adr-huawei-native-first-sync.md 决策 2。
	DefaultPerTypeBudget int = 2000
	// MaxPerTypeBudget 逐类型预算硬顶，防止误配过大值拖垮同步时长。
	MaxPerTypeBudget int = MaxConfiguredResources
	// DefaultCESPageLimit CES SDK 默认分页大小。
	DefaultCESPageLimit int32 = 100
)

// SyncModeConfig 解析自 integration_account.extra_config 的华为云同步配置，
// 见 ops/huawei-ces-sync-contract.md §11。禁止存放密钥或凭据。
type SyncModeConfig struct {
	Mode                string `json:"sync_mode"`
	ResourceGroupName   string `json:"resource_group_name"`
	ResourceGroupID     string `json:"resource_group_id"`
	EnterpriseProjectID string `json:"enterprise_project_id"`
	// RawFetchedCountBudget 表示华为云 CES/资源组接口允许拉取的原始行预算；
	// 它按“原始行数”计额，不是 unique 资源数，重复/无效行同样消耗预算。
	// native 模式下该预算角色为全局总量保险丝（单 region 全部类型合计上限），见 ADR 决策 2。
	RawFetchedCountBudget int `json:"max_resources"`
	// MaxResources 保持旧测试与调用兼容，语义上等同 RawFetchedCountBudget，
	// 仅作为历史别名存在，后续代码应优先使用 RawFetchedCountBudget。
	MaxResources int `json:"-"`
	// PerTypeBudget native 模式逐类型独立预算：每类型每 region 最多枚举条数，
	// 大类型不再饿死小类型；缺省 DefaultPerTypeBudget（2000），硬顶 MaxPerTypeBudget。
	// 仅 native 模式消费；ces/hybrid 路径忽略。见 ADR 决策 2 与契约 §13.1。
	PerTypeBudget  int             `json:"per_type_budget"`
	RegionProjects []RegionProject `json:"region_projects"`
	// CESOverlay native 模式 CES 观测增强开关（N4a）：true 时 native 逐类型发现完成后
	// 追加一轮 CES 分组发现，把 ces_status/ces_event_status/tag.*/resource_group_*/enterprise_project_id
	// 按键值空间合并进 native 行 labels（fill-if-absent，不覆盖既有键）；best-effort，
	// 失败只登记 summary 不影响 native 发现权威。默认关闭（opt-in）——native-first 账号
	// 可能刻意不授予 CES 资源组读权限，默认开启会造成每轮同步无谓重试与失败噪音。
	// 见 docs/adr-huawei-native-first-sync.md N4 与 ops/huawei-ces-sync-contract.md。
	CESOverlay bool `json:"ces_overlay"`
}

type SyncModeConfigDiagnostics struct {
	RawMode                 string
	EffectiveMode           string
	FallbackToDefault       bool
	InvalidSyncMode         string
	ResourceGroupNameSource string
	Warnings                []string
}

// RegionProject 表达 region -> project_id 映射，见 ops/huawei-ces-sync-contract.md §5.3。
// 华为云 project_id 与 region 相关；多区域账号需为每个 region 指定对应 project_id，
// 否则不同区域的 CES 资源可能查不到。
// ResourceGroupID / ResourceGroupName 可选：资源组是 project 作用域的，多区域通常需要
// 不同的资源组 ID/名称；未填则按 region 解析时回落到全局 ResourceGroupID / ResourceGroupName。
type RegionProject struct {
	Region            string `json:"region"`
	ProjectID         string `json:"project_id"`
	ResourceGroupID   string `json:"resource_group_id"`
	ResourceGroupName string `json:"resource_group_name"`
}

// ResolveProjectID 按 region 选择对应 project_id；未命中时回落 fallback（通常是 Account.ProjectID），
// 保证旧的单 project_id 账号零行为变化。region 大小写不敏感。
func (cfg SyncModeConfig) ResolveProjectID(region, fallback string) string {
	projectID, _ := cfg.ResolveProjectIDWithFallback(region, fallback)
	return projectID
}

// ResolveProjectIDWithFallback 返回 project_id 及是否命中 fallback。
func (cfg SyncModeConfig) ResolveProjectIDWithFallback(region, fallback string) (string, bool) {
	region = strings.TrimSpace(region)
	if region == "" {
		return fallback, true
	}
	for _, rp := range cfg.RegionProjects {
		if strings.EqualFold(strings.TrimSpace(rp.Region), region) {
			if pid := strings.TrimSpace(rp.ProjectID); pid != "" {
				return pid, false
			}
		}
	}
	return fallback, true
}

// ResolveResourceGroupID 按 region 选择对应 resource_group_id；未命中或对应项为空时回落
// 全局 ResourceGroupID，保证旧的单资源组账号零行为变化。region 大小写不敏感。
// 资源组是 project 作用域的，多区域账号需为每个 region 指定对应 resource_group_id。
func (cfg SyncModeConfig) ResolveResourceGroupID(region string) string {
	value, _ := cfg.ResolveResourceGroupIDWithFallback(region)
	return value
}

// ResolveResourceGroupIDWithFallback 返回 resource_group_id 及是否命中 fallback。
func (cfg SyncModeConfig) ResolveResourceGroupIDWithFallback(region string) (string, bool) {
	region = strings.TrimSpace(region)
	if region == "" {
		return cfg.ResourceGroupID, true
	}
	for _, rp := range cfg.RegionProjects {
		if strings.EqualFold(strings.TrimSpace(rp.Region), region) {
			if id := strings.TrimSpace(rp.ResourceGroupID); id != "" {
				return id, false
			}
		}
	}
	return cfg.ResourceGroupID, true
}

// ResolveResourceGroupName 按 region 选择对应 resource_group_name；未命中或对应项为空时
// 回落全局 ResourceGroupName。region 大小写不敏感。
func (cfg SyncModeConfig) ResolveResourceGroupName(region string) string {
	value, _ := cfg.ResolveResourceGroupNameWithFallback(region)
	return value
}

// ResolveResourceGroupNameWithFallback 返回 resource_group_name 及是否命中 fallback。
func (cfg SyncModeConfig) ResolveResourceGroupNameWithFallback(region string) (string, bool) {
	region = strings.TrimSpace(region)
	if region == "" {
		return cfg.ResourceGroupName, true
	}
	for _, rp := range cfg.RegionProjects {
		if strings.EqualFold(strings.TrimSpace(rp.Region), region) {
			if name := strings.TrimSpace(rp.ResourceGroupName); name != "" {
				return name, false
			}
		}
	}
	return cfg.ResourceGroupName, true
}

// ParseSyncModeConfig 从 extra_config 原始 JSON 解析华为云同步配置。
// 解析失败或字段缺失时回落到默认值：Mode=native（native-first N3 默认值翻转，见
// docs/adr-huawei-native-first-sync.md 决策 1/Q2）、RawRowBudget=20000、PerTypeBudget=2000；
// resource_group_name 只有在显式写入非占位值时才进入配置，避免把“未指定”或前端占位提示
// 误当成真实值，从而短路后端默认候选回退。未知 Mode 同样回落为默认 native——
// 依赖 CES 分组口径的存量账号应显式钉住 sync_mode=ces/hybrid（迁移步骤见 ADR §6）。
func ParseSyncModeConfig(raw []byte) SyncModeConfig {
	cfg, _ := ParseSyncModeConfigWithDiagnostics(raw)
	return cfg
}

func ParseSyncModeConfigWithDiagnostics(raw []byte) (SyncModeConfig, SyncModeConfigDiagnostics) {
	cfg := SyncModeConfig{
		Mode:                  defaultSyncMode,
		RawFetchedCountBudget: DefaultRawRowBudget,
		MaxResources:          DefaultRawRowBudget,
		PerTypeBudget:         DefaultPerTypeBudget,
	}
	diag := SyncModeConfigDiagnostics{}
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "{}" {
		return cfg, diag
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(trimmed), &parsed); err != nil {
		diag.Warnings = append(diag.Warnings, "sync_mode_config: invalid json, using defaults")
		return cfg, diag
	}
	if _, ok := parsed["sync_mode"]; !ok {
		diag.Warnings = append(diag.Warnings, "sync_mode_config: sync_mode missing, using default native")
	}
	if v, ok := parsed["sync_mode"].(string); ok {
		diag.RawMode = strings.TrimSpace(v)
		switch strings.ToLower(strings.TrimSpace(v)) {
		case SyncModeHybrid:
			cfg.Mode = SyncModeHybrid
		case SyncModeNative:
			cfg.Mode = SyncModeNative
		case SyncModeCES:
			cfg.Mode = SyncModeCES
		case "":
			// 显式空串等同未指定——按默认 native（native-first N3 翻转后与显式钉住的 ces 分离）。
			cfg.Mode = defaultSyncMode
		default:
			cfg.Mode = defaultSyncMode
			diag.FallbackToDefault = true
			diag.InvalidSyncMode = diag.RawMode
			diag.Warnings = append(diag.Warnings, "sync_mode_config: invalid sync_mode, using default native fallback")
		}
		diag.EffectiveMode = cfg.Mode
	}
	if v, ok := parsed["resource_group_name"].(string); ok {
		trimmedName := strings.TrimSpace(v)
		switch trimmedName {
		case "":
			diag.ResourceGroupNameSource = "unspecified"
		case "全部资源", "All resources", "All Resources":
			diag.ResourceGroupNameSource = "placeholder"
		default:
			cfg.ResourceGroupName = trimmedName
			diag.ResourceGroupNameSource = "explicit"
		}
	}
	if v, ok := parsed["resource_group_id"].(string); ok {
		cfg.ResourceGroupID = strings.TrimSpace(v)
	}
	if v, ok := parsed["enterprise_project_id"].(string); ok {
		cfg.EnterpriseProjectID = strings.TrimSpace(v)
	}
	if v, ok := parsed["ces_overlay"].(bool); ok {
		cfg.CESOverlay = v
	}
	if v, ok := parsed["max_resources"].(float64); ok {
		if n := int(v); n > 0 {
			cfg.RawFetchedCountBudget = n
		}
	}
	cfg.MaxResources = cfg.RawFetchedCountBudget
	if v, ok := parsed["per_type_budget"].(float64); ok {
		if n := int(v); n > 0 {
			if n > MaxPerTypeBudget {
				n = MaxPerTypeBudget
			}
			cfg.PerTypeBudget = n
		}
	}
	if arr, ok := parsed["region_projects"].([]any); ok {
		seen := map[string]struct{}{}
		for _, item := range arr {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			region, _ := m["region"].(string)
			pid, _ := m["project_id"].(string)
			region = strings.TrimSpace(region)
			pid = strings.TrimSpace(pid)
			if region == "" || pid == "" {
				continue
			}
			key := strings.ToLower(region)
			if _, dup := seen[key]; dup {
				continue
			}
			seen[key] = struct{}{}
			rgID, _ := m["resource_group_id"].(string)
			rgName, _ := m["resource_group_name"].(string)
			cfg.RegionProjects = append(cfg.RegionProjects, RegionProject{
				Region:            region,
				ProjectID:         pid,
				ResourceGroupID:   strings.TrimSpace(rgID),
				ResourceGroupName: strings.TrimSpace(rgName),
			})
		}
	}
	return cfg, diag
}

func ValidateSyncModeConfig(raw []byte) []string {
	_, diag := ParseSyncModeConfigWithDiagnostics(raw)
	return append([]string(nil), diag.Warnings...)
}

// ResolveSyncScopes 根据账号快照解析计划同步的 scope 列表，包含每个 region 实际使用的
// project_id、sync_mode、resource_group_id/name。不触发云 API，供 sync_started 审计和
// 失败 scope 补齐使用。见 ops/huawei-ces-sync-contract.md §13。
func ResolveSyncScopes(account domain.AccountSnapshot, regions []string) ([]CloudSyncSummary, []string) {
	cfg, diag := ParseSyncModeConfigWithDiagnostics(account.ExtraConfig)
	fallbackProjectID := strings.TrimSpace(account.ProjectID)
	scopes := make([]CloudSyncSummary, 0, len(regions))
	fallbackRegions := make([]string, 0)
	seen := map[string]struct{}{}
	for _, r := range regions {
		region := strings.TrimSpace(r)
		if region == "" {
			continue
		}
		key := strings.ToLower(region)
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		projectID, projectFallback := cfg.ResolveProjectIDWithFallback(region, fallbackProjectID)
		resourceGroupID, rgFallback := cfg.ResolveResourceGroupIDWithFallback(region)
		resourceGroupName, rgnFallback := cfg.ResolveResourceGroupNameWithFallback(region)
		if projectFallback || rgFallback || rgnFallback {
			fallbackRegions = append(fallbackRegions, region)
		}
		projectIDSource := "explicit"
		if projectFallback {
			projectIDSource = "fallback"
		}
		scopes = append(scopes, CloudSyncSummary{
			Region:            region,
			ProjectID:         projectID,
			ProjectIDSource:   projectIDSource,
			SyncMode:          cfg.Mode,
			ResourceGroupID:   resourceGroupID,
			ResourceGroupName: resourceGroupName,
			ResourceGroupSelection: func() string {
				if projectFallback || rgFallback || rgnFallback {
					return "fallback"
				}
				return "explicit"
			}(),
			ConfigModeFallback: diag.FallbackToDefault,
		})
	}
	if len(scopes) == 0 {
		return nil, nil
	}
	return scopes, fallbackRegions
}
