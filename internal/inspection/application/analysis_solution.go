package application

import "strings"

// 结构化解决方案默认模板：将建议从单句操作升级为
// 步骤 / 风险影响 / 验证方式 / 回滚方案 / 预期效果。
// 规则路径直接使用模板；AI 路径在模型未提供对应字段时以此兜底，
// 模型提供的内容经长度校验后优先采用。

type solutionTemplate struct {
	Steps          []string
	Impact         string
	Verification   string
	Rollback       string
	ExpectedEffect string
}

func structuredSolutionFor(category string) solutionTemplate {
	switch category {
	case "metrics.cpu":
		return solutionTemplate{
			Steps: []string{
				"确认告警窗口 CPU 峰值与持续时长，必要时创建只读诊断任务采集 top/ps 快照定位热点进程或容器",
				"核查同时段流量、发布变更、批处理任务与相邻资源指标，区分容量不足与瞬时负载",
				"评估扩规格、限流或迁移热点负载方案，按变更流程审批实施",
				"实施后持续观察 1 小时与 24 小时 CPU 曲线，确认无反复越限",
			},
			Impact:         "只读诊断无业务影响；扩容/限流/迁移会涉及成本与吞吐权衡，需在变更窗口执行",
			Verification:   "CPU 峰值与原均值恢复到阈值以下（如 <80%），窗口内无新增 CPU 告警",
			Rollback:       "规格与配置变更按变更单回滚到原值，保留变更前监控快照与诊断证据",
			ExpectedEffect: "定位 CPU 负载来源并降低使用率，消除告警反复触发",
		}
	case "metrics.memory":
		return solutionTemplate{
			Steps: []string{
				"确认内存使用率与缓存/堆占用趋势，必要时创建只读诊断任务采集内存摘要与进程占用",
				"排查内存泄漏、大对象缓存与并发突增，核对最近发布与配置变更",
				"评估缓存清理、实例升配或进程治理方案，先灰度验证再推广",
				"实施后观察 1 小时与 24 小时内存曲线及 OOM/重启记录",
			},
			Impact:         "只读诊断无业务影响；清理缓存或重启进程需评估业务抖动与容量冗余",
			Verification:   "内存使用率回落并稳定在阈值以下，无 OOM 或异常重启",
			Rollback:       "缓存/配置调整可恢复到变更前参数；进程治理失败按回滚计划恢复实例",
			ExpectedEffect: "内存水位稳定、泄漏或异常占用得到控制",
		}
	case "metrics.disk":
		return solutionTemplate{
			Steps: []string{
				"确认磁盘使用率与增长来源目录，必要时创建只读诊断任务采集 df/du 摘要",
				"检查日志轮转、临时文件、备份与镜像残留，确认是否可安全清理",
				"执行日志轮转/清理策略调整或扩容方案，按变更流程审批",
				"实施后观察磁盘曲线与日志写入是否正常",
			},
			Impact:         "只读诊断无业务影响；清理文件/调整轮转需确认不影响审计与回溯需求",
			Verification:   "磁盘使用率回落至阈值以下，日志与业务写入无报错",
			Rollback:       "涉及清理阈值/扩容配置的变更按变更单回滚，清理前保留必要快照",
			ExpectedEffect: "磁盘占用恢复安全水位，消除写满风险",
		}
	case "traces.error_rate":
		return solutionTemplate{
			Steps: []string{
				"定位错误 Span 对应服务、操作与下游依赖，核对错误摘要与日志堆栈",
				"关联最近变更与依赖服务状态，区分代码缺陷、依赖故障与流量异常",
				"针对根因修复或熔断降级，按发布/变更流程灰度实施",
				"实施后观察错误率、错误 Span 与用户侧 SLO 恢复情况",
			},
			Impact:         "修复或降级变更可能影响接口行为，需评估兼容性与回滚条件",
			Verification:   "错误 Span 归零或回落到基线，错误率恢复至 SLO 目标内",
			Rollback:       "按发布单回滚到上一个稳定版本，恢复原降级/熔断配置",
			ExpectedEffect: "错误率恢复基线，链路错误不再持续产生",
		}
	case "traces.latency":
		return solutionTemplate{
			Steps: []string{
				"分析慢调用链路与下游依赖延迟，定位耗时最高的 Span/操作",
				"对比历史基线与资源指标，确认是流量、依赖或代码路径导致",
				"评估索引/缓存/连接池/超时与扩容等优化项，按变更流程实施",
				"实施后复测 P95/P99 延迟与慢调用数量",
			},
			Impact:         "性能优化或扩容需评估资源成本与变更风险，避免影响其他调用方",
			Verification:   "P95/P99 延迟回落至基线，慢调用样本明显减少",
			Rollback:       "配置或版本变更按变更单回滚，恢复原限流/超时参数",
			ExpectedEffect: "调用延迟恢复基线，消除慢调用隐患",
		}
	case "logs.error_burst":
		return solutionTemplate{
			Steps: []string{
				"在源日志系统查看 error 堆栈与高频错误模式，定位首个异常时间点",
				"关联最近变更、依赖服务与资源指标，判断影响范围",
				"针对根因修复或限制错误扩散，按变更流程实施",
				"实施后观察错误日志计数与业务指标恢复情况",
			},
			Impact:         "修复变更需评估兼容性与发布窗口；日志级别调整不能掩盖真实错误",
			Verification:   "窗口内错误日志计数回落到基线，无新增错误模式",
			Rollback:       "按发布单回滚变更，恢复原日志与告警配置",
			ExpectedEffect: "错误日志突发消除，异常不再持续放大",
		}
	case "metrics.cpu_trend", "metrics.memory_trend", "metrics.disk_trend":
		metric := strings.TrimSuffix(category, "_trend")
		metric = strings.TrimPrefix(metric, "metrics.")
		label := map[string]string{"cpu": "CPU", "memory": "内存", "disk": "磁盘"}[metric]
		if label == "" {
			label = "资源"
		}
		return solutionTemplate{
			Steps: []string{
				"复核 7 天" + label + "曲线、峰谷时段与阈值越限片段，确认趋势是否与业务增长一致",
				"排查热点进程/慢查询/缓存或日志增长来源，必要时创建只读诊断任务取证",
				"评估扩容、规格升级、负载治理或容量规划方案，按变更流程审批实施",
				"实施后连续观察 7 天斜率、峰值与阈值越限是否回落",
			},
			Impact:         "扩容/规格升级涉及成本与变更窗口；负载治理需评估业务峰谷与依赖方影响",
			Verification:   "7 天窗口斜率回落、越限片段消失、预测不再接近容量上限",
			Rollback:       "规格与配置变更按变更单回滚到原值，保留变更前 7 天曲线快照",
			ExpectedEffect: "消除持续攀升/周期性越限趋势，资源水位回到安全区间",
		}
	default:
		return solutionTemplate{
			Steps: []string{
				"结合证据链复核异常时间线与影响范围，确认可验证的根因假设",
				"按只读方式补充必要诊断信息，避免直接改动生产配置",
				"形成可执行方案并按变更流程审批实施",
				"实施后观察相关指标与告警是否恢复",
			},
			Impact:         "需评估变更对业务与相邻资源的影响，优先在变更窗口执行",
			Verification:   "相关指标与告警恢复到基线，异常不再重复出现",
			Rollback:       "按变更单回滚到变更前状态，保留证据快照用于复盘",
			ExpectedEffect: "证实并消除异常，降低重复告警与运维风险",
		}
	}
}

// applySolutionTemplate 为建议草稿补齐结构化字段（不覆盖已有非空值）。
func applySolutionTemplate(draft *RecommendationDraft, category string) {
	if draft == nil {
		return
	}
	tpl := structuredSolutionFor(category)
	if len(draft.Steps) == 0 {
		draft.Steps = append([]string(nil), tpl.Steps...)
	}
	if strings.TrimSpace(draft.Impact) == "" {
		draft.Impact = tpl.Impact
	}
	if strings.TrimSpace(draft.Verification) == "" {
		draft.Verification = tpl.Verification
	}
	if strings.TrimSpace(draft.Rollback) == "" {
		draft.Rollback = tpl.Rollback
	}
	if strings.TrimSpace(draft.ExpectedEffect) == "" {
		draft.ExpectedEffect = tpl.ExpectedEffect
	}
}
