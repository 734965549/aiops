package config

import "time"

// AssetConfig 资产/CMDB 模块维护 worker 配置（批次 W9b 引入）。
type AssetConfig struct {
	// CandidateExpiryDays 依赖候选 decay 天数：proposed 候选超过该天数未有新观测
	// （last_seen_at 早于 cutoff）自动迁移 expired。步骤 14.2 起 config.example 默认 14
	// （0=不启用，可显式关闭）。expired 不是终态：新观测到达时候选自动复活为 proposed
	// （decay 是被动衰减而非决策，与 rejected 的人工决策语义根本不同——rejected 永不自动恢复）。
	CandidateExpiryDays int `mapstructure:"candidate_expiry_days"`
	// CandidateExpiryScanIntervalS expiry worker 扫描间隔秒数，0 使用默认 3600。
	CandidateExpiryScanIntervalS int `mapstructure:"candidate_expiry_scan_interval_s"`
	// TraceScanEnabled trace 依赖证据扫描 worker（批次 X5b，adr 步骤 6）：
	// 默认关闭；多实例部署只应单实例启用。扫描窗口内 db.system+server.address
	// 双非空 span，双端解析命中后写入依赖候选（T3 trace_server_address）。
	TraceScanEnabled bool `mapstructure:"trace_scan_enabled"`
	// TraceScanWindowSeconds 扫描回看窗口秒数，0 使用默认 900。
	TraceScanWindowSeconds int `mapstructure:"trace_scan_window_seconds"`
	// TraceScanIntervalSeconds 扫描间隔秒数，0 使用默认 900（与窗口等长不留空隙）。
	TraceScanIntervalSeconds int `mapstructure:"trace_scan_interval_seconds"`
	// TraceScanPerAccountLimit 单账号单轮 DB span 查询上限，0 使用默认 500（≤1000；
	// 步骤 14.2 起服务端已按 db.system exists 预过滤，仅数据库调用 span 占限额）。
	TraceScanPerAccountLimit int `mapstructure:"trace_scan_per_account_limit"`
	// PodInventoryEnabled Pod IP 时间版本清单 worker（证据完备性 P1-2）：默认关闭；
	// 多实例只应单实例启用。经 CCE Kubernetes API 网关只读 pods/replicasets，需 IAM 用户具备
	// 集群级只读 RBAC；网关 endpoint 与 AK/SK 签名可用性未经真实集群验证（前置 E8）。
	PodInventoryEnabled bool `mapstructure:"pod_inventory_enabled"`
	// PodInventoryIntervalSeconds 观测间隔秒数，0 使用默认 60（受 API 网关流控约束）。
	PodInventoryIntervalSeconds int `mapstructure:"pod_inventory_interval_seconds"`
	// PodInventoryRetentionDays 版本保留天数，0 使用默认 7（与 RDS 历史会话窗口一致）。
	PodInventoryRetentionDays int `mapstructure:"pod_inventory_retention_days"`
	// PodInventoryEndpointTemplate 是 Kubernetes API 网关地址模板（占位符 {cluster_id}/{region}），
	// 空值使用缺省模板；账号 extra_config.cce_kube_endpoint_template 可逐账号覆盖。
	PodInventoryEndpointTemplate string `mapstructure:"pod_inventory_endpoint_template"`
	// ServiceBindingScanEnabled 服务名-工作负载机器观测绑定扫描 worker（证据完备性 P1-3）：默认关闭；
	// 多实例只应单实例启用。从 SigNoz 遥测的 k8s.* 资源属性（OTel Collector k8sattributes 补充）
	// 观测 service.name 运行在哪个工作负载上，写入独立绑定表（不覆盖人工别名）。
	ServiceBindingScanEnabled bool `mapstructure:"service_binding_scan_enabled"`
	// ServiceBindingScanIntervalSeconds 扫描间隔秒数，0 使用默认 900。
	ServiceBindingScanIntervalSeconds int `mapstructure:"service_binding_scan_interval_seconds"`
	// ServiceBindingScanWindowSeconds 单轮扫描回看窗口秒数，0 使用默认 3600。
	ServiceBindingScanWindowSeconds int `mapstructure:"service_binding_scan_window_seconds"`
	// ServiceBindingRetentionDays 绑定保留天数（最近一次观测起算），0 使用默认 14。
	ServiceBindingRetentionDays int `mapstructure:"service_binding_retention_days"`
	// WeaveEnabled AI 拓扑编织周期 worker（adr-huawei-native-first-sync W3）：
	// Load 默认 true（2026-12-22 起），显式 false 作为部署级关闭；本开关只门控周期触发，
	// 手动触发 API 始终可用（前提：有启用中的类型 b provider）。
	// 前端拓扑页可关闭/重新开启（运行时开关持久化于 asset_topology_weave_setting）。
	// 多实例部署只应单实例启用。
	WeaveEnabled bool `mapstructure:"weave_enabled"`
	// WeaveIntervalSeconds 周期触发间隔秒数，0 使用默认 21600（6h，与资产同步错峰）。
	WeaveIntervalSeconds int `mapstructure:"weave_interval_seconds"`
	// WeaveProviderID 钉住编织专用 provider（类型 b）；空则取启用中首个类型 b。
	WeaveProviderID string `mapstructure:"weave_provider_id"`
	// WeaveBatchSize 单批推理的最大资源数，0 使用默认 40——控制单批 prompt 规模。
	WeaveBatchSize int `mapstructure:"weave_batch_size"`
	// WeaveMaxBatchesPerRun 单轮批次硬顶（成本保险丝），0 使用默认 20；
	// 超出部分计 batches_capped 不执行——成本纪律的可审计证据。
	WeaveMaxBatchesPerRun int `mapstructure:"weave_max_batches_per_run"`
	// WeaveLifecycleEnabled 编织边生命周期 worker（W5：重验/升降档/冲突让步/负样本）。
	// Load 默认 true（2026-12-22 起），显式 false 作为部署级关闭；不随 weave_enabled 联动：
	// 编织是模型成本决策，生命周期是维护任务，可在前端独立关闭；关闭期间边不失效
	// 只是档位不跟踪证据漂移（消费门禁仍正确）。
	WeaveLifecycleEnabled bool `mapstructure:"weave_lifecycle_enabled"`
	// WeaveLifecycleIntervalSeconds 生命周期扫描间隔秒数，0 使用默认 3600。
	// 重验无模型调用（验证器纯函数），成本远低于编织推理，可明显快于编织间隔。
	WeaveLifecycleIntervalSeconds int `mapstructure:"weave_lifecycle_interval_seconds"`
}

// ServiceBindingScanInterval 返回绑定扫描间隔。
func (c AssetConfig) ServiceBindingScanInterval() time.Duration {
	if c.ServiceBindingScanIntervalSeconds <= 0 {
		return 15 * time.Minute
	}
	return time.Duration(c.ServiceBindingScanIntervalSeconds) * time.Second
}

// ServiceBindingScanWindow 返回单轮扫描回看窗口。
func (c AssetConfig) ServiceBindingScanWindow() time.Duration {
	if c.ServiceBindingScanWindowSeconds <= 0 {
		return time.Hour
	}
	return time.Duration(c.ServiceBindingScanWindowSeconds) * time.Second
}

// ServiceBindingRetention 返回绑定保留期。
func (c AssetConfig) ServiceBindingRetention() time.Duration {
	if c.ServiceBindingRetentionDays <= 0 {
		return 14 * 24 * time.Hour
	}
	return time.Duration(c.ServiceBindingRetentionDays) * 24 * time.Hour
}

// PodInventoryInterval 返回 Pod 清单观测间隔。
func (c AssetConfig) PodInventoryInterval() time.Duration {
	if c.PodInventoryIntervalSeconds <= 0 {
		return 60 * time.Second
	}
	return time.Duration(c.PodInventoryIntervalSeconds) * time.Second
}

// PodInventoryRetention 返回 Pod 版本保留期。
func (c AssetConfig) PodInventoryRetention() time.Duration {
	if c.PodInventoryRetentionDays <= 0 {
		return 7 * 24 * time.Hour
	}
	return time.Duration(c.PodInventoryRetentionDays) * 24 * time.Hour
}
