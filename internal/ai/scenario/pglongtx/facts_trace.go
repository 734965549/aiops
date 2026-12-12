package pglongtx

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/ai/engine"
	"github.com/734965549/aiops/internal/ai/evidence"
)

// maxTraceFacts 限制进入模型输入的调用链事实条数。
const maxTraceFacts = 3

// traceFacts 为命中本实例的 db span 生成平台确定性事实（锚点 /spans/{i}，P1-4b）。
// 措辞硬约束：
//   - 命中依据只说“server.address 私网 IP 字面量内存匹配”，IP 原文绝不进入事实文本；
//   - 身份强度如实区分：k8s 资源属性锚定（基础设施事实）与仅 service.name 自报匹配；
//   - 平台不采集 db.statement，SQL 事实仍由 PostgreSQL 证据家族承担。
func traceFacts(trace *evidence.TraceEvidenceResult) []engine.Fact {
	if trace == nil || trace.Status != evidence.EvidenceStatusOK || trace.EvidenceID == "" {
		return nil
	}
	facts := make([]engine.Fact, 0, maxTraceFacts)
	for i, span := range trace.Spans {
		if len(facts) >= maxTraceFacts {
			break
		}
		facts = append(facts, engine.Fact{
			Kind:        "call_chain_trace",
			Statement:   traceSpanStatement(span),
			EvidenceIDs: []string{trace.EvidenceID},
			Pointer:     fmt.Sprintf("/spans/%d", i),
		})
	}
	return facts
}

func traceSpanStatement(span evidence.TraceDBSpan) string {
	parts := []string{"调用链命中本实例数据库调用"}
	if span.Service != "" {
		parts = append(parts, "服务 "+span.Service)
	}
	if span.Operation != "" {
		parts = append(parts, "db 操作 "+span.Operation)
	}
	if span.StartUnix > 0 {
		parts = append(parts, "span 时间 "+time.Unix(span.StartUnix, 0).UTC().Format(time.RFC3339))
	}
	if span.DurationMS > 0 {
		parts = append(parts, "耗时 "+strconv.Itoa(span.DurationMS)+"ms")
	}
	if span.DBName != "" {
		parts = append(parts, "数据库 "+span.DBName)
	}
	if span.TraceID != "" {
		parts = append(parts, "Trace ID "+span.TraceID)
	}
	if span.Entry != nil {
		entry := "链路入口 " + fallbackText(span.Entry.Service, "未知服务") + " " + fallbackText(span.Entry.Operation, "未知操作")
		parts = append(parts, entry)
	}
	if span.LongestChild != nil {
		child := "最长子 span " + fallbackText(span.LongestChild.Service, "未知服务") + " " + fallbackText(span.LongestChild.Operation, "未知操作")
		if span.LongestChild.DurationMS > 0 {
			child += " 耗时 " + strconv.Itoa(span.LongestChild.DurationMS) + "ms"
		}
		parts = append(parts, child)
	}
	parts = append(parts, traceCorroborationStatement(span))
	parts = append(parts, "平台不采集 db.statement，SQL 内容以 PostgreSQL 证据为准")
	return strings.Join(parts, "；")
}

// traceCorroborationStatement 如实标注命中身份强度与匹配方式（design §6.4/§6.5）。
func traceCorroborationStatement(span evidence.TraceDBSpan) string {
	basis := "命中依据为 server.address 私网 IP 字面量内存匹配（坐标不展示）"
	switch span.Corroboration {
	case evidence.TraceCorroborationK8sAttributes:
		who := span.SourceWorkload
		if span.SourceNamespace != "" && who != "" {
			who = span.SourceNamespace + "/" + who
		}
		if who != "" {
			return "归属工作负载 " + who + " 经 k8s 资源属性锚定（基础设施事实，不依赖自报 service.name）；" + basis
		}
		return "经 k8s 资源属性锚定检索（基础设施事实，不依赖自报 service.name）；" + basis
	default:
		return "身份仅依赖自报 service.name 匹配，强度弱于 k8s 锚定；" + basis
	}
}
