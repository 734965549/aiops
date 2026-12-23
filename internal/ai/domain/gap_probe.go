package domain

import (
	"context"
	"encoding/json"
	"time"
)

// 证据缺口探测（证据完备性 P2-1，design §9 闭环 C）。
// 探测结果按 (probe_type, target_key) 每目标一行 upsert 保界：v1 不保留探测历史。

// 探测类型闭集——与探测实现一一对应，不接收外部输入。
const (
	GapProbeTypeSigNozK8sAttributes = "signoz_k8s_attributes"
	GapProbeTypeCCERBACPods         = "cce_rbac_pods"
	GapProbeTypeLTSConfig           = "lts_config"
	GapProbeTypeRDSParameters       = "rds_parameters"
)

// 探测结果状态机：
//   - ok：探测成功且缺口不存在；
//   - gap：探测成功且缺口确认存在（gap_code 非空）；
//   - unknown：证据不足无法判定（如窗口内无观测），不伪装成无缺口；
//   - error：探测本身失败（网络/权限/配置错误），不伪装成无缺口。
const (
	GapProbeStatusOK      = "ok"
	GapProbeStatusGap     = "gap"
	GapProbeStatusUnknown = "unknown"
	GapProbeStatusError   = "error"
)

// GapProbeResult 是一个探测目标最近一次探测的状态。
type GapProbeResult struct {
	ProbeResultID string
	ProbeType     string
	TargetKey     string
	GapCode       string
	Status        string
	Detail        json.RawMessage
	ProbedAt      time.Time
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

// GapProbeResultRepository 探测结果读写端口。
type GapProbeResultRepository interface {
	// Upsert 按 (probe_type, target_key) 幂等写入最新结果。
	Upsert(ctx context.Context, result *GapProbeResult) error
	// ListLatest 读取全部目标的最新结果（行数有界：目标数有限）。
	ListLatest(ctx context.Context) ([]GapProbeResult, error)
	// DeleteExcept 清理指定 probe_type 下不在当前目标集合内的陈旧行（目标移除或探测口径变化）。
	DeleteExcept(ctx context.Context, probeType string, keepTargetKeys []string) error
}
