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
	case RelationOriginAIWeave:
		// 编织边缺省按纯推断兜底（hypothesis 档）；验证器管道命中证据后
		// 由编织流程显式升级，不得依赖默认值虚高。
		return TrustT0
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

// AI 拓扑编织信任级（adr-huawei-native-first-sync §3.2）。
// 三档是面向消费门禁的粗粒度语义，**不新增平行存储列**，按以下文档化映射
// 复用 trust_level（评审结论见 docs/asset-dependency-candidate-discovery.md §13）：
//
//	verified   → T3：确定性证据证明关系真实存在（云字段精确匹配/会话证据/trace 双端解析），
//	             与既有 T3"基础设施观测证明连接或关系真实存在"语义完全同构；
//	inferred   → T1：AI 推理 + 间接证据（命名规律/网段包含/指标相关性/共现），未达确定性。
//	             与既有依赖边定级实践一致——DependencyEdgeTrustLevel 对无边级证据的候选即定 T1，
//	             消费语义相同：线索级，可进诊断上下文，不可自动归属；
//	hypothesis → T0：纯模型推断无独立证据，与 T0"模型推断不构成证据"逐字同构。
//
// 序关系同构：trustRank(T0) < trustRank(T1) < trustRank(T3) ⇔ hypothesis < inferred < verified，
// 既有消费端按 trust_level 阈值（≥T3 自动归属/执行门禁）无需感知新体系即天然正确。
// 档位内的细粒度区分由 confidence（0–1）承载，不靠拆分 T 级。
const (
	WeaveTierVerified   = "verified"
	WeaveTierInferred   = "inferred"
	WeaveTierHypothesis = "hypothesis"
)

// TrustLevelForWeaveTier 把编织信任级映射为持久化的 trust_level；
// 编织流程写边时必须使用显式级别而非依赖 origin 默认推导。
func TrustLevelForWeaveTier(tier string) (string, bool) {
	switch tier {
	case WeaveTierVerified:
		return TrustT3, true
	case WeaveTierInferred:
		return TrustT1, true
	case WeaveTierHypothesis:
		return TrustT0, true
	default:
		return "", false
	}
}

// IsWeaveTier 校验编织信任级取值合法。
func IsWeaveTier(tier string) bool {
	_, ok := TrustLevelForWeaveTier(tier)
	return ok
}

// IsValidWeaveConfidence 校验 AI 自报置信度在 [0,1] 闭区间（adr §3.4）。
func IsValidWeaveConfidence(value float64) bool {
	return value >= 0 && value <= 1
}
