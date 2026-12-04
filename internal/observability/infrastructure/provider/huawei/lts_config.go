package huawei

import (
	"encoding/json"
	"strings"
)

// LTSConfig 是华为账号 extra_config 中的 LTS 日志接入配置。
// 平台 LogQuery 无 region/log_group 概念，账号粒度固定一组日志流：
//
//	{"lts_log_group_id":"...","lts_log_stream_id":"...","lts_service_name":"order-api"}
//
// lts_service_name 可选：配置后作为该流的服务名语义；
// 查询传入不匹配的 service 时显式报错而不是静默查错流。
type LTSConfig struct {
	LogGroupID  string `json:"lts_log_group_id"`
	LogStreamID string `json:"lts_log_stream_id"`
	ServiceName string `json:"lts_service_name"`
}

// Configured 表示 LTS 接入所需的两个 ID 都已配置。
func (c LTSConfig) Configured() bool {
	return strings.TrimSpace(c.LogGroupID) != "" && strings.TrimSpace(c.LogStreamID) != ""
}

// ParseLTSConfig 解析 extra_config；缺字段/非法 JSON 返回零值（由调用方按业务决定报错口径）。
func ParseLTSConfig(raw []byte) LTSConfig {
	cfg := LTSConfig{}
	if len(raw) == 0 {
		return cfg
	}
	_ = json.Unmarshal(raw, &cfg)
	cfg.LogGroupID = strings.TrimSpace(cfg.LogGroupID)
	cfg.LogStreamID = strings.TrimSpace(cfg.LogStreamID)
	cfg.ServiceName = strings.TrimSpace(cfg.ServiceName)
	return cfg
}
