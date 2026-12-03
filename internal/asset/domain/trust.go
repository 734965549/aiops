package domain

// CMDB 可信度分级（adr-cmdb-trust-provenance 决策 1）：
// 级别按"证据能否被识别对象自行声明"划分，与获取渠道成本无关。
const (
	// TrustT4 人工确认：拓扑页确认或运维显式登记核实，权威事实。
	TrustT4 = "T4"
	// TrustT3 基础设施观测：云同步已验证字段、客户端 IP 精确命中、trace server.address；
	// 连接或关系在网络/平台层面真实存在。
	TrustT3 = "T3"
	// TrustT2 名称互证：两个不同声明渠道的名称一致；不能证明网络来源。
	TrustT2 = "T2"
	// TrustT1 单源自报：仅客户端自报或未验证身份登记，只是线索。
	TrustT1 = "T1"
	// TrustT0 模型推断：不构成证据，只能作为排序与解释附注。
	TrustT0 = "T0"
)

// trustRank 把级别映射为可比较的数值，越大越可信。
func trustRank(level string) (int, bool) {
	switch level {
	case TrustT4:
		return 4, true
	case TrustT3:
		return 3, true
	case TrustT2:
		return 2, true
	case TrustT1:
		return 1, true
	case TrustT0:
		return 0, true
	default:
		return 0, false
	}
}

// IsTrustLevel 校验级别取值合法。
func IsTrustLevel(level string) bool {
	_, ok := trustRank(level)
	return ok
}

// TrustAtLeast 表示 level 达到 min 要求的最低可信度；任一非法时返回 false。
func TrustAtLeast(level, min string) bool {
	lr, lok := trustRank(level)
	mr, mok := trustRank(min)
	return lok && mok && lr >= mr
}

// DefaultTrustForRelationOrigin 是按写入渠道推导的关系默认级别；
// 自动/推断通道的实际级别由判定逻辑按证据定级，此处只兜底人工与云同步。
func DefaultTrustForRelationOrigin(origin string) string {
	switch origin {
	case RelationOriginCloudSync:
		return TrustT3
	case RelationOriginAIAuto, RelationOriginInferred:
		return TrustT1
	default:
		return TrustT4
	}
}

// DefaultTrustForResourceSource 是按资源来源推导的默认级别（adr-cmdb-trust-provenance 决策 2）。
func DefaultTrustForResourceSource(source string, verified bool) string {
	switch source {
	case ResourceSourceCloudSync:
		return TrustT3
	case ResourceSourceIdentityRegistration:
		if verified {
			return TrustT2
		}
		return TrustT1
	default:
		return TrustT4
	}
}
