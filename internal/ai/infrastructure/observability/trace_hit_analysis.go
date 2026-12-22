package observability

import (
	"context"
	"fmt"
	"strings"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	"github.com/734965549/aiops/internal/ai/evidence"
	obsapp "github.com/734965549/aiops/internal/observability/application"
	obsdomain "github.com/734965549/aiops/internal/observability/domain"
)

// 命中判定与 trace 扩展（P1-4b）：内存 server.address 命中、跨阶段去重、
// 入口/最长子 span 扩展。坐标安全边界与 trace_collector.go 同一约束。

// consumeSpan 对单条 span 做内存命中判定：RDS 模式要求 db.system 非空且
// server.address 主机为 IP 字面量且命中实例私网 IP；ServiceScope 模式按服务/
// 工作负载查询结果直接接受 span（不要求实例 IP）。域名形式不解析（E14 登记边界），出现即标记。
func (o *traceBackendOutcome) consumeSpan(span obsdomain.TraceSpan, service string, scope *aiapp.ApplicationLogWorkloadScope, ipSet map[string]bool, serviceScope, podScoped bool) {
	dbSystem, address, port := "", "", ""
	if span.Attributes != nil {
		dbSystem = strings.TrimSpace(span.Attributes[obsdomain.TraceAttrDBSystem])
		address = strings.TrimSpace(span.Attributes[obsdomain.TraceAttrServerAddr])
	}
	matchBasis := evidence.TraceMatchPrivateIPLiteral
	if serviceScope {
		matchBasis = evidence.TraceMatchServiceScope
	} else {
		if span.Attributes == nil || dbSystem == "" || address == "" {
			return
		}
		host, p := evidence.SplitServerAddress(address)
		port = p
		if !evidence.IsIPLiteral(host) {
			o.hostnameSeen = true
			return
		}
		if !ipSet[host] {
			return
		}
	}
	corroboration := evidence.TraceCorroborationServiceNameOnly
	namespace, workload, pod := "", "", ""
	if scope != nil {
		corroboration = evidence.TraceCorroborationK8sAttributes
		namespace, workload = scope.Namespace, scope.WorkloadName
		if podScoped {
			pod = scope.PodName
		}
	}
	key := span.TraceID + "/" + span.SpanID
	if idx, exists := o.seen[key]; exists {
		// 同一 span 跨阶段去重：k8s 锚定命中的标注优先于 service_name_only。
		if o.hits[idx].Corroboration != evidence.TraceCorroborationK8sAttributes && corroboration == evidence.TraceCorroborationK8sAttributes {
			o.hits[idx].Corroboration = corroboration
			o.hits[idx].SourceNamespace = namespace
			o.hits[idx].SourceWorkload = workload
		}
		if o.hits[idx].SourcePod == "" && pod != "" {
			o.hits[idx].SourcePod = pod
		}
		return
	}
	dbName := ""
	if span.Attributes != nil {
		dbName = strings.TrimSpace(span.Attributes[obsdomain.TraceAttrDBName])
	}
	hit := aiapp.TraceDBSpan{
		TraceID: span.TraceID, SpanID: span.SpanID,
		Service: span.Service, Operation: span.Operation,
		StartUnix: span.StartTime, DurationMS: span.DurationMS, Error: span.Error,
		DBSystem: dbSystem, DBName: dbName, ServerPort: port,
		ServerAddressMatch: matchBasis,
		Corroboration:      corroboration, SourceNamespace: namespace, SourceWorkload: workload,
		SourcePod: pod,
	}
	if hit.Service == "" && service != "" {
		// 后端按 exact service.name 过滤；响应未投影服务列时可安全回填查询服务名。
		hit.Service = service
	}
	o.seen[key] = len(o.hits)
	o.hits = append(o.hits, hit)
}

// expandHits 对前 N 条命中 span 做 trace 扩展查询，取所属 trace 的入口 span（无父 span）
// 与最长子 span（入口之外时长最长者，回答“卡在哪个下游”）。扩展与扫描共用查询预算。
func (c *TraceCollector) expandHits(ctx context.Context, userID string, account obsdomain.AccountSnapshot, q aiapp.TraceEvidenceCollectQuery, outcome *traceBackendOutcome) {
	for i := range outcome.hits {
		if outcome.expanded >= traceExpansionMaxTraces {
			outcome.expansionBudgetHit = true
			return
		}
		if outcome.queries >= traceMaxQueries {
			outcome.queryBudgetHit = true
			outcome.expansionBudgetHit = true
			return
		}
		if ctx.Err() != nil {
			return
		}
		hit := &outcome.hits[i]
		outcome.queries++
		out, err := c.query.QueryTraces(ctx, obsapp.Actor{UserID: strings.TrimSpace(userID)}, obsdomain.TraceQuery{
			AccountID: account.AccountID, Provider: account.Provider,
			TraceID: hit.TraceID, From: q.From, To: q.To,
			Limit: traceExpansionSpanLimit,
		})
		if err != nil {
			outcome.collectionErrors = append(outcome.collectionErrors, fmt.Sprintf("expand trace %s failed: %s", hit.TraceID, evidenceErrorReason(err, "trace query failed")))
			continue
		}
		if out == nil {
			continue
		}
		outcome.expanded++
		entry, longest := pickTraceEntryAndLongestChild(out.Spans)
		hit.Entry = entry
		hit.LongestChild = longest
	}
}

// pickTraceEntryAndLongestChild 从同一 trace 的 span 集合中选出入口与最长子 span：
// 入口是首个无 parentSpanID 的 span（多个时取最早）；最长子是入口之外时长最长者
// （不剔除 db span 自身——若最长的就是数据库调用，“卡在数据库”本身就是事实）。
func pickTraceEntryAndLongestChild(spans []obsdomain.TraceSpan) (*aiapp.TraceSpanRef, *aiapp.TraceSpanRef) {
	var entry *obsdomain.TraceSpan
	for i := range spans {
		if strings.TrimSpace(spans[i].ParentSpanID) != "" {
			continue
		}
		if entry == nil || spans[i].StartTime < entry.StartTime {
			entry = &spans[i]
		}
	}
	var longest *obsdomain.TraceSpan
	for i := range spans {
		if entry != nil && spans[i].SpanID == entry.SpanID {
			continue
		}
		if longest == nil || spans[i].DurationMS > longest.DurationMS {
			longest = &spans[i]
		}
	}
	return traceSpanRefOf(entry), traceSpanRefOf(longest)
}

func traceSpanRefOf(span *obsdomain.TraceSpan) *aiapp.TraceSpanRef {
	if span == nil {
		return nil
	}
	return &aiapp.TraceSpanRef{
		SpanID: span.SpanID, Service: span.Service, Operation: span.Operation,
		StartUnix: span.StartTime, DurationMS: span.DurationMS, Error: span.Error,
	}
}
