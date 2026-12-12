package config

import "time"

// AssetConfig 资产/CMDB 模块维护 worker 配置（批次 W9b 引入）。
type AssetConfig struct {
	// CandidateExpiryDays 依赖候选 decay 天数：proposed 候选超过该天数未有新观测
	// （last_seen_at 早于 cutoff）自动迁移 expired。0=不启用（默认关闭——状态迁移影响
	// 拓扑审核视图，遵循平台"维护型 worker 显式启用"惯例，与 audit.retention_days 一致）。
	// expired 不是终态：新观测到达时候选自动复活为 proposed（decay 是被动衰减而非决策，
	// 与 rejected 的人工决策语义根本不同——rejected 永不自动恢复）。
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
	// TraceScanPerAccountLimit 单账号单轮 span 查询上限，0 使用默认 200（≤1000）。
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
