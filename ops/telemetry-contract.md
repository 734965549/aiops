# 链路追踪契约（OpenTelemetry）

本文档定义批次 14B 落地的平台自观测链路追踪语义。与 `asset.trace_scan`（消费**云平台侧**
OTel span 作 CMDB 依赖证据）无关——本契约覆盖的是平台**自身**的 HTTP/SQL/AI 出站调用插桩。

## 1. 总开关与零行为变化保证

- `telemetry.enabled=false`（**默认**）：SDK 完全不初始化，全局保持 no-op tracer/propagator；
  中间件、GORM、出站插桩点全部走无效 span 分支退化为纳秒级空操作。
  **trace_id 保持既有 UUID 语义不变**——X-Trace-Id 上游继承、响应回写、日志/审计关联全不受影响。
- `telemetry.enabled=true`：初始化 OTLP HTTP exporter + tracer provider，
  trace_id 派生语义变更（见 §2）。

## 2. trace_id 派生语义（启用态）

启用后平台 trace_id **统一派生自 OTel trace ID**（32 位小写 hex，W3C 格式）：

- 响应 `trace_id` 字段、`X-Trace-Id` 响应头、日志 `trace_id`、审计记录——
  四域与链路后端的 trace 使用**同一关联键**，跨系统排障一键跳转，这是本批次的核心价值。
- `traceparent` 请求头（W3C）存在时：span 链接上游 trace，trace_id 即上游 trace——
  跨系统连续链路的标准协议路径。
- **诚实边界**：启用态下 `X-Trace-Id` 入站头不再参与 trace 连续性（UUID 格式与 W3C
  trace-id 不兼容，强转需自定义 IDGenerator——v1 不做，登记为后续候选）。
  仅 `traceparent` 参与跨进程传播。禁用态行为不变（X-Trace-Id 正常继承）。
- span 属性 `aiops.trace_id` 回填同一 trace_id——配置切换期的历史数据检索桥。

## 3. 插桩覆盖面

| 层 | 覆盖 | 机制 |
|---|---|---|
| HTTP 入口 | 全部 API（含 /healthz 等——未做路径豁免，量级可忽略） | Trace 中间件内嵌 span；路由匹配后改写语义名 `METHOD /route/:template`（高基数控制）；5xx 标记 Error 状态 |
| SQL | GORM 全部查询（含迁移 runner 外的业务面） | otelsql 包裹 pgx 驱动注册；**SQL 文本不进 span 属性**（与 SQL 日志同纪律的敏感面控制），错误不跳过 |
| AI 出站 | 类型 b provider 对话/嵌入/探活调用 | otelhttp 包装共享出站 Transport（SSRF 防护拨号在 span 覆盖内） |

**未覆盖（登记后续候选）**：adapter 出站（cloudrun/kubeexec/dbexec 各自持有的 client）、
Redis、agent 长连接通道。排障主链路（API→DB→AI）已闭环，边角按实际需要补齐。

## 4. 导出与后端

- exporter 仅 OTLP HTTP（默认端点 `localhost:4318`）；collector/jaeger/厂商 OTLP 端点均可接入。
- exporter **懒连接**——collector 不可达不阻塞启动与请求面；span 批处理器缓冲，
  恢复后补发（进程退出前 Shutdown 排空，超时 5s 兜底）。
- 采样：`ParentBased(TraceIDRatioBased)`——尊重上游采样决定（分布式一致性），
  根 span 按 `sample_ratio`（默认 1.0 全采；平台量级远低于采样成本阈值，高压部署自行下调）。
- 平台部署面**不含**观测后端：dev compose `profile=observability` 附 jaeger all-in-one
  （UI `localhost:16686`）作联调验证用；生产接运维既有观测栈。

## 5. 配置

```yaml
telemetry:
  enabled: false            # 总开关
  endpoint: "localhost:4318"  # OTLP HTTP 接收端
  insecure: true            # 明文（dev/内网）；生产跨网段 false 走 TLS
  service_name: "aiops-api"
  sample_ratio: 1.0
```

环境变量覆盖沿用 `AIOPS_TELEMETRY__*` 双下划线嵌套约定。

## 6. 依赖与供应链登记

- `go.opentelemetry.io/otel` + `sdk` + `otlptracehttp` v1.48.0——OTel 官方核心，生态标准。
- `go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp` v0.73.0——官方 contrib 出站插桩。
- `github.com/XSAM/otelsql` v0.44.0——社区标准 SQL 驱动级插桩（contrib 未落地 database/sql
  的官方立场见 opentelemetry-go-contrib#5；XSAM 为 contrib maintainer 本人实现）。
  注：检索期曾被误导的 `contrib/.../otelgorm` 模块**不存在于 Go proxy**——
  供应链决策以此实测为准，勿凭文档记忆复活该路径。
- grpc v1.62.1→v1.85.0 间接升级——代码库无 grpc 直接使用面，经全量测试验证无回归。

## 7. 诚实边界与未做项

- 未做真实 collector/jaeger 端到端联调——单测覆盖 span 语义（tracetest 内存导出），
  dev compose profile 为人工联调入径；首次生产启用前须验证 exporter 连通与采样行为。
- 无 span 指标（RED metrics）产出——OTel metrics SDK 未引入，链路后端可自行推导。
-  baggage 传播器已注册但平台业务未使用 baggage 字段——为未来跨服务上下文预留。
