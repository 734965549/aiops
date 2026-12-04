package huawei

import "encoding/json"

// APMConfig 是华为账号 extra_config 中的 APM 链路/拓扑接入配置。
// 华为 APM 使用数字 ID 体系（应用 biz_id / 环境 env_id），平台无法推导，
// 必须由用户从 APM 控制台获取后配置：
//
//	{"apm_business_id":162,"apm_env_id":42}
//
// apm_business_id 同时用于 x-business-id 头与 biz_id  Body 字段；
// apm_env_id 仅拓扑查询需要（env 拓扑以环境为边界）。
type APMConfig struct {
	BusinessID int64 `json:"apm_business_id"`
	EnvID      int64 `json:"apm_env_id"`
}

// Configured 表示链路查询所需的应用 ID 已配置。
func (c APMConfig) Configured() bool {
	return c.BusinessID > 0
}

// TopologyConfigured 表示拓扑查询所需的应用+环境 ID 均已配置。
func (c APMConfig) TopologyConfigured() bool {
	return c.BusinessID > 0 && c.EnvID > 0
}

// ParseAPMConfig 解析 extra_config；非法 JSON/缺字段返回零值。
func ParseAPMConfig(raw []byte) APMConfig {
	cfg := APMConfig{}
	if len(raw) == 0 {
		return cfg
	}
	_ = json.Unmarshal(raw, &cfg)
	return cfg
}
