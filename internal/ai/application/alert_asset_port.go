package application

import "context"

// AlertAssetMatch 是告警对象在 CMDB 中的解析结果。
// 该结构只用于补齐缺失的告警快照字段，不覆盖接入时已经确定的归属。
type AlertAssetMatch struct {
	ApplicationID   string
	ApplicationName string
	ResourceID      string
	ResourceName    string
}

// AlertAssetMatcher 为 AI 读取历史告警提供 best-effort CMDB 兜底解析。
// 它解决新匹配能力上线前已入库告警没有 application_id/resource_id 的问题；
// 实现失败只降级，不阻断告警读取。
type AlertAssetMatcher interface {
	MatchAlertAsset(ctx context.Context, alert *AlertContext) (*AlertAssetMatch, error)
}
