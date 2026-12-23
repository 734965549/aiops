package huawei

import (
	"encoding/json"
	"sort"
	"strings"
)

// LTSStreamConfig 是多流配置中的一条日志流绑定。
type LTSStreamConfig struct {
	LogGroupID  string `json:"lts_log_group_id"`
	LogStreamID string `json:"lts_log_stream_id"`
	ServiceName string `json:"lts_service_name"`
}

// LTSConfig 是华为账号 extra_config 中的 LTS 日志接入配置。
// 平台 LogQuery 无 region/log_group 概念；单流使用主字段，多流使用 lts_streams：
//
//	{"lts_log_group_id":"...","lts_log_stream_id":"...","lts_service_name":"order-api",
//	 "lts_streams":[{"lts_log_group_id":"...","lts_log_stream_id":"...","lts_service_name":"pay-api"}]}
//
// lts_service_name 配置后作为该流的服务名语义；查询传入 service 时只查询匹配的流
// （未配置服务名的流仅允许作为单流兼容路径），不匹配显式报错而不是静默查错流。
type LTSConfig struct {
	LogGroupID  string            `json:"lts_log_group_id"`
	LogStreamID string            `json:"lts_log_stream_id"`
	ServiceName string            `json:"lts_service_name"`
	Streams     []LTSStreamConfig `json:"lts_streams"`
	// AutoDiscover 控制未配置显式日志流时是否通过 LTS ListLogGroups/ListLogStreams
	// 自动发现账号可见日志组/流并按 service 匹配。nil 默认启用；显式 false 关闭
	// 并保持缺少显式配置时失败/跳过语义。
	AutoDiscover *bool `json:"lts_auto_discover,omitempty"`
}

// LTSStream 是解析后的有效日志流绑定。
type LTSStream struct {
	LogGroupID  string
	LogStreamID string
	ServiceName string
}

// StreamList 返回去重后的有效日志流列表（主字段优先，随后追加多流配置）。
func (c LTSConfig) StreamList() []LTSStream {
	out := []LTSStream{}
	seen := map[string]bool{}
	add := func(groupID, streamID, serviceName string) {
		groupID = strings.TrimSpace(groupID)
		streamID = strings.TrimSpace(streamID)
		if groupID == "" || streamID == "" {
			return
		}
		key := groupID + "|" + streamID
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, LTSStream{LogGroupID: groupID, LogStreamID: streamID, ServiceName: strings.TrimSpace(serviceName)})
	}
	add(c.LogGroupID, c.LogStreamID, c.ServiceName)
	for _, s := range c.Streams {
		add(s.LogGroupID, s.LogStreamID, s.ServiceName)
	}
	// 保持确定性顺序：按服务名/流 ID 排序（主字段流如配置服务名也按序，调用方不依赖配置顺序）。
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].ServiceName != out[j].ServiceName {
			return out[i].ServiceName < out[j].ServiceName
		}
		if out[i].LogGroupID != out[j].LogGroupID {
			return out[i].LogGroupID < out[j].LogGroupID
		}
		return out[i].LogStreamID < out[j].LogStreamID
	})
	return out
}

// Configured 表示至少配置了一组完整的日志组/日志流 ID。
func (c LTSConfig) Configured() bool {
	return len(c.StreamList()) > 0
}

// AutoDiscoveryEnabled 表示未配置显式流时允许 IAM 自动发现日志组/流；默认启用。
func (c LTSConfig) AutoDiscoveryEnabled() bool {
	return c.AutoDiscover == nil || *c.AutoDiscover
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
	for i := range cfg.Streams {
		cfg.Streams[i].LogGroupID = strings.TrimSpace(cfg.Streams[i].LogGroupID)
		cfg.Streams[i].LogStreamID = strings.TrimSpace(cfg.Streams[i].LogStreamID)
		cfg.Streams[i].ServiceName = strings.TrimSpace(cfg.Streams[i].ServiceName)
	}
	return cfg
}
