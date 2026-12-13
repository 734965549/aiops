package application

import "context"

// 数据库账号归属共现上报端口（证据完备性 P1-7，design §5.5）。
// 安全边界：账号名只在采集内存阶段、哈希之前使用——共现观测在内存中生成后上报
// CMDB 登记表（candidate 候选，人工确认后生效）；证据链路仍只留 user_hash，
// 账号名绝不进入证据 payload/日志/审计明文。

// DBAccountCooccurrence 是一次“数据库账号×工作负载”共现观测（内存阶段产物）。
type DBAccountCooccurrence struct {
	AccountID     string // integration 账号
	Region        string
	InstanceID    string
	AccountName   string // 数据库账号名（内存阶段，哈希前）
	DatabaseName  string
	ClusterName   string
	Namespace     string
	WorkloadKind  string
	WorkloadName  string
}

// DBAccountCooccurrenceRecorder 是共现候选上报端口，由 asset 适配器实现。
// 实现必须幂等（按身份键 upsert 计数）；best-effort——失败不得阻断证据采集。
type DBAccountCooccurrenceRecorder interface {
	RecordDBAccountCooccurrence(ctx context.Context, observations []DBAccountCooccurrence) error
}
