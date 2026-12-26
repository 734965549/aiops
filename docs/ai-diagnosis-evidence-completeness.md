# AI 诊断证据完备性与身份链设计

> **适用范围提醒（2026-12-25）**：本文的证据链以 PostgreSQL 为主，MySQL 没有对应实现；K8s 事件采集目前也只在 PostgreSQL 链路内触发。扩展计划见 [AI 排障落地路线图](ai-diagnosis-landing-roadmap.md)步骤 15～18、23。

> 状态：**P0-1~P0-5、P1-1~P1-8、P2-1、P2-2 代码已落地**（2026-12-13 修订：P1-5 确定性取证链与六定点补查工具、P1-6 应用指标/RDS 参数两工具与周期画像长窗、P1-7 账号归属登记与 trace 扫描锚定于本日落地；e2e-ai-* 脚本经 mock provider native 化修复（X18））。各切片的外部环境实测（E 系列前置）仍未验证，逐切片状态以 §8 切片表为准。P0-3 已交付错误日志可配置全量拉取（`ai.postgres_db_log_row_limit`）、pid 宽容解析与 `session_end_events`，但未经真实 RDS 日志样本校准（E2/E10 待补）。P0-2 已交付 `ai.postgres_activity.v2` 生命周期、轮次均衡保留、Top SQL/等待事件独立快照、可配置拉取上限与实例时区规范化；当前验证为单测 + 合成两轮越限回放，生产告警 E1/E3 真实导出仍待补充。外部前置资料按“均可提供”假设编写（§10），实施时逐项接入，并以前置条件的实测结果修订本文。
> 首个验证场景：华为云 RDS for PostgreSQL `oldest_transaction_duration` 长事务告警（场景包 `internal/ai/scenario/pglongtx`）。
> 关联：[AI证据驱动诊断设计.md](AI证据驱动诊断设计.md)（证据底座）、[adr-cmdb-trust-provenance.md](adr-cmdb-trust-provenance.md)（可信度分级，本文对应决策 7）、[adr-ai-diagnosis-engine-v2.md](adr-ai-diagnosis-engine-v2.md)（场景包与工具注册）、`ops/ai-contract.md`、`ops/cloud-observability-contract.md`。

## 0. 背景与问题

2026-12-09 生产告警「pg告警规则」（`al176481505099249ZEMRLZ3`，实例 `aurora_prd_postgresql_0001`）的 AI 分析只能确认“45/45 条保留会话为空闲长事务”，应用为何未结束事务仍未定，缺失项为 `postgres_lock` 与 `application_logs`。逐项对照源码复核后，“证据不足”的主要成因不是数据不存在，而是平台自身：

| 类别 | 本案表现 | 性质 |
| --- | --- | --- |
| 误报缺口 | `postgres_lock` 被列为缺失，但窗口内没有任何锁等待 | 代码缺陷（§3 D1） |
| 取到又丢 | 只拉 300/550 条会话样本；32KB 预算下 Top SQL（116 条）裁为 0、等待事件整体置空、会话按事务时长截尾为同几个 pid 的末尾重复样本，第一轮越限会话全部丢失；错误日志只取 50/307 条 | 代码缺陷（§3 D2/D3） |
| 有字段不用 | `xact_start` / `query_start` / `state_change` 已采集，但未派生“`SET` 是否为事务首条语句”“何时进入 idle”等事实 | 功能缺口（§3 D4） |
| 有能力不调 | trace 查询、应用指标、变更、指标长窗口周期画像均已有查询能力，但长事务诊断不调用；IP 精确匹配结果只喂依赖候选，不进本次归属与日志查询 | 功能缺口（§3 D5–D7、D9） |
| 根本没取 | 空闲事务持有的锁与是否写入、RDS 参数、Pod→工作负载、数据库账号归属、K8s 事件/发布记录 | 功能空白 |
| 配置缺失 | 华为 LTS 未配置日志组/流，4 次查询全部失败 | 配置缺口 |

同时暴露一个身份问题：唯一可用的“应用”线索是会话 `application_name=jgcloud-usage`，它由客户端在 JDBC 连接串中自行声明、数据库不校验（T1）；OTel `service.name` 同样由应用配置声明。平台自建、自运维的系统，归属必须由平台自有的基础设施观测串联佐证，而不是依赖被诊断对象的自报。

## 1. 设计原则

1. **先有数据，再谈关联。** 每条结论必须回溯到具体采集项；每个采集项按“能力有无 / 是否配置 / 是否交付诊断”三态管理，缺任何一态都要可见。
2. **身份锚点是基础设施事实。** 归属锚定到工作负载（集群/命名空间/类型/名称），由网络与编排层观测得出；`application_name`、`service.name` 都是声明，只用于比对与检索。
3. **取到即保留。** 证据预算按维度独立分配，不得串行整块淘汰；同一对象的重复采样先聚合再裁剪。
4. **往前推。** 每个现场对象都要回答四个问题：开始时做了什么、结束时怎么结束、由谁发起、发起方当时在做什么。
5. **平台取证，AI 规划。** 显而易见的取证链由平台确定性执行；AI 只在分支与歧义处选择工具和顺序。工具全部只读、登记、审计，参数必须引用本次已落库证据中的值；事实由平台生成。
6. **缺口可治理。** 每次未定论都记录结构化缺口码，跨告警汇总为数据源整改清单。
7. **安全边界不变。** 完整客户端 IP 不进入证据、日志、Prompt、审计；SQL 原文不落库；凭据不出 Integration 凭据引用。

## 2. 判断链与信息清单

按依赖顺序排列；上层缺数据，下层无法关联。“现状”为 2026-12-11 源码核对结果，“切片”见 §12。

| 层 | 要回答的问题 | 信息 | 来源 | 现状 | 切片 |
| --- | --- | --- | --- | --- | --- |
| L0 | 对象、时间、严重度 | 告警、CES 指标点 | Alert / CES | 已交付 | — |
| L1 | 哪些会话在跑长事务 | 历史会话（pid、状态、`xact_start`、`query_start`、`state_change`） | RDS `ListHistorySessions` | P0-2 已改为可配置拉取（默认 2000）并按 pid 生命周期保留；仍受云采样、超时与字节预算限制 | P0-2 已落地 |
| L2 | 事务在当前语句之前做了什么 | 同一 pid 最早采样、Top SQL、等待事件 | RDS 历史会话三接口 | P0-2 已交付首末采样、聚合 Top SQL 与等待事件独立快照；P0-4 已接入派生事实（事务内首条语句、idle 起点、轮次） | P0-2 已落地 |
| | | 事务持有的锁、是否已分配 xid、按用户的 `pg_stat_statements` | 只读直连 | 无能力 | P2-2 |
| L3 | 事务如何结束 | 按 pid 与结束时间点关联的错误日志 | RDS `ListErrorLogsNew` | P0-3 已可配置拉取（默认 1000）并按 pid 派生 `session_end_events`；真实 `log_line_prefix` 待校准 | P0-3 已落地 |
| | | `log_disconnections` 等日志参数与超时参数当前值 | RDS 参数查询 API | 无能力 | P1-6 |
| L4 | 连接来自哪里 | 完整客户端 IP（仅内存） | RDS 历史会话 | 已具备 | — |
| | | ECS（CCE 节点）私网 IP | 华为同步 hybrid/native | 默认 ces 模式不写入 | P1-1 |
| | | 集群网络模式与容器网段 | CCE 集群 API | 无能力 | P1-1 |
| | | Pod IP 按时间归属到工作负载 | CCE Kubernetes API | 无能力 | P1-2（**代码已落地**，E8 未验证） |
| L5 | 使用哪个数据库身份 | 数据库账号 → 归属工作负载 | CMDB 登记 | 无数据模型；账号名采集后即哈希 | P1-7 |
| L6 | 哪个入口开启事务、卡在哪个下游 | 同时间窗、目标为本实例、源为该工作负载的 db span 及其 trace | SigNoz traces | P1-4b 已接入诊断（锚点窗口两阶段检索 + 内存 IP 命中 + trace 扩展；真实实例未校准） | P1-4b 已落地 |
| L7 | 应用当时记录了什么 | 按工作负载/Pod、时间锚点、级别、关键字检索的日志 | SigNoz logs / LTS | P0-5 已按时间锚点 + WARN+ + 关键字白名单检索；P1-4a 已落地工作负载锚定检索（k8s 资源属性过滤，先于 service.name 候选）；LTS 未配置前置跳过；LTS 后端不支持下推资源属性过滤为登记边界 | P0-5/P1-4a 已落地 |
| L8 | 连接池与线程状态 | `hikaricp_*` / Druid、`jvm_threads_*` | SigNoz metrics | 查询能力已有，诊断不调用 | P1-6 |
| L9 | 有无发布、重启、变更 | 平台变更单、K8s 事件、Deployment rollout、CI/CD 发布 | Change 模块 / CCE K8s API / CI/CD | 变更单 `recent_changes` 已被长事务场景声明（P1-5）；K8s 事件/rollout 采集已落地（P1-8，未经真实集群校准）；CI/CD 仍无能力 | P1-6/P1-8 |
| L10 | 是否周期性发生 | 同指标 7–30 天历史与本地时段画像 | CES 长窗口 | 能力已有，诊断不调用 | P1-6 |

## 3. 已确认缺陷与缺口

| 编号 | 问题 | 位置 | 影响 | 处理 |
| --- | --- | --- | --- | --- |
| D1 | 场景包 `sessionHasLockWait` 曾把 `blocked_process_id="[]"` 判为锁等待；application 层同名函数经 `parsePostgresBlockingPIDs` 正确解析 | `internal/ai/scenario/pglongtx/classify.go` | 缺失清单误报 `postgres_lock`，与覆盖度 `not_applicable` 矛盾；带 `[]` 的活跃长 SQL 被排除出 `active_long_query` 分类与推断 | **已修复（P0-1）**：解析逻辑下沉到 `internal/ai/evidence` 共用；`[]`/`{}`/`0`/`-1`/畸形值测试已补 |
| D2 | 会话拉取上限曾为 300；v1 `capPostgresEvidenceBytes` 依次淘汰 Top SQL、等待事件，再按事务时长截尾会话 | `postgres_collector.go`、`postgres_evidence_finalizer.go` | 丢失第一轮会话、每个 pid 的最早采样、全部 Top SQL 与等待事件 | **已修复（P0-2）**：会话生命周期聚合 + 维度独立快照 + 轮次均衡裁剪 + 可配置拉取上限（§6.1） |
| D3 | 慢日志/错误日志各只取 50 条，从最新开始 | `postgres_collector.go`（`postgresDBLogMaxRows`） | 关键的事务结束日志被窗口末尾噪声挤掉 | **已修复（P0-3）**：每侧可配置上限（默认 1000）分页拉取，中途失败保留已拉分页，错误日志解析 pid 并派生 `session_end_events`（§6.2） |
| D4 | 已采集的时间字段未派生事实 | `pglongtx` facts / inferences | 无法判断事务内是否执行过其他语句、何时进入 idle | **已修复（P0-4）**：确定性派生事实与推断（§6.3） |
| D5 | 应用日志采集从不设置 `LogQuery.Keyword`，整窗取最新 100 条 | `application_log_collector.go` | 关键日志被 INFO 噪声淹没 | **已修复（P0-5）**：锚点 + 级别 + 关键字白名单检索（§6.4） |
| D6 | 未配置 LTS 的华为账号仍被逐候选查询，失败计入 collection_errors | `application_log_collector.go` | 把“未配置”伪装成“查询失败”，制造噪声 | **已修复（P0-5）**：查询前探测配置，标记 `not_configured` 并计入缺口码 |
| D7 | `matchSessionResources` 的 IP 精确匹配结果只用于 `recordObservedNetworkDependencies` | `postgres_collector.go`、`chat_postgres.go` | 已有的 T3 身份证据不进入本次归属与日志查询 | 按会话挂到生命周期记录，进入身份链（§5） |
| D8（**已订正，P1-2**） | 注释称“CCE 管理 API 不暴露 Pod，需要 kubeconfig” | `internal/observability/infrastructure/provider/huawei/cce_nodes.go` | 误导能力评估：华为支持经 API 网关以 IAM 身份调用 Kubernetes 原生 API，授权走 CCE 命名空间权限（K8s RBAC） | P1-2 实施时订正注释并登记契约 |
| D9 | `pglongtx` 的 `EvidencePlan` 未声明 trace、`recent_changes`；变更采集还要求告警已关联应用 | `internal/ai/scenario/pglongtx/scenario.go`、`recent_changes_collect.go` | 调用链与变更证据从不采集 | 场景计划 v2 声明，并改为按解析出的工作负载查询（§6.4、§7） |

## 4. 目标架构：三个闭环

```text
                       ┌──────────────── 闭环 B：底座持续完善（后台、确定性）────────────────┐
                       │ hybrid 同步(ECS 私网 IP)  CCE 集群网络元数据  Pod IP 时间版本清单      │
                       │ SigNoz service.name↔工作负载绑定  trace 依赖扫描  数据库账号归属登记  │
                       └──────────────────────────────┬──────────────────────────────────────┘
                                                      │ 只读消费
告警 / 对话 ──> 场景证据计划 ──> 闭环 A：诊断时补证据 ──┴─> 覆盖度 v2 ──> 事实 / 推断 / 假设 ──> 回答
                 │              ① 平台确定性取证链（无需模型）
                 │              ② AI 在分支处选择登记工具（参数溯源校验）
                 │
                 └──> 每次诊断的缺口码 ──> 闭环 C：缺口治理（汇总、探测、整改清单）
```

- **闭环 A**：单次诊断内，从现场对象出发沿判断链自动补证据，直到覆盖度满足或预算耗尽。
- **闭环 B**：在告警之外持续维护身份与拓扑底座，使闭环 A 的关联有数据可用。
- **闭环 C**：把“看不见”本身变成可治理对象，推动配置与接入补齐。

## 5. 身份链设计

### 5.1 链路

```text
PG 会话（pid、sample_time、完整客户端 IP〔仅内存〕、数据库账号〔仅内存〕）
  ├─ IP 分类：按会话时刻所属集群的网络模式与网段，判定 pod_ip / node_ip / ecs_ip / unknown
  ├─ pod_ip  ──> Pod IP 时间版本清单（IP + sample_time 落在存活区间）──> Pod ──> 工作负载
  ├─ node_ip ──> CCE 节点（ECS）──> 只能定位到节点；用同节点同时段工作负载 + trace 缩小范围
  ├─ ecs_ip  ──> ECS 资源（决策 4 已有能力）
  ├─ 数据库账号 ──> 账号归属登记 ──> 工作负载 / 应用（共用账号标记为不可区分）
  └─ 工作负载 ──> service.name 绑定 ──> trace / 日志 / 应用指标定点查询

application_name、service.name ──> 只与上述结果比对：consistent / inconsistent / no_self_report / unverified（平台无绑定观测）
```

### 5.2 IP 分类

- 闭环 B 周期采集每个 CCE 集群的网络模式、容器网段、ENI 子网与节点子网（CCE 集群详情接口，IAM 只读即可；字段名以 SDK 为准）。
- 分类规则：IP 落在容器网段或 ENI 子网 → `pod_ip`；落在节点子网且命中 CCE 节点 ECS → `node_ip`；命中非节点 ECS 私网 IP → `ecs_ip`；其余 → `unknown`。
- 容器访问集群外地址时是否做源地址转换取决于网络模式与地址伪装配置（容器隧道网络通常转换为节点 IP；VPC 网络与 CCE Turbo 通常保留容器 IP）。实施时逐集群实测（前置 E7），实测结论作为集群元数据的一部分保存，不按经验猜测。
- 数据库代理、PgBouncer、读写分离代理场景下，客户端 IP 是代理地址：代理登记为独立节点，不得直接归属（ADR 决策 4 既有边界）。

### 5.3 Pod IP 时间版本清单

- 来源：CCE Kubernetes API（经 API 网关、IAM 身份认证；授权为 CCE 集群级只读 RBAC，只读 `pods`、`replicasets`、`deployments`、`statefulsets`、`daemonsets`、`events`，**不读 `secrets`/`configmaps`**）。
- 逻辑模型（新迁移，实施时按序编号）：`cluster_id`、`namespace`、`pod_name`、`pod_uid`、`pod_ip`、`node_name`、`workload_kind`、`workload_name`（经 ownerReferences 解析 ReplicaSet→Deployment）、`first_seen_at`、`last_seen_at`、`deleted_at`，并遵守 BIGSERIAL 主键、业务 ID、Go 维护时间戳等建表约束。
- 采集：按集群周期 list（默认 60s，可配置，受 API 网关流控约束），告警触发采集时追加一次；变更即开新版本，不覆盖旧区间。
- 匹配：`pod_ip` 相等；已关闭版本按 `sample_time ∈ [first_seen_at, deleted_at]`、开放版本按 `sample_time ∈ [first_seen_at, last_seen_at]` 覆盖（调用方可在两侧加观测容差）。`deleted_at` 是首次缺席的观测时刻而非精确释放时刻，因此 IP 复用边界附近可同时命中新旧版本；命中多条或采集存在空档时判为歧义，不归属。开放版本的右端不是“当前时间”：最后一次正向观测之后、下一次正向观测之前不做零容差延伸。
- 保留期默认 7 天，与 RDS 历史会话窗口一致。
- 安全口径：Pod IP 属于基础设施资产属性，与已入库的 ECS `private_ip`（migration 0090）同类；证据 payload 只记录匹配结果（工作负载业务标识、匹配方式、匹配时间），客户端 IP 仍按 /24 脱敏。

### 5.4 工作负载与 service.name 绑定

- 来源：SigNoz 日志/trace 的资源属性，由 otel-collector 的 `k8sattributes` 处理器按连接来源反查 K8s 打标（`k8s.cluster.name`、`k8s.namespace.name`、`k8s.deployment.name`、`k8s.pod.name`、`k8s.pod.ip`）。这些属性由采集基础设施生成，不由应用声明。
- 闭环 B 周期按去重维度查询 `service.name × 工作负载` 组合，形成带 `first_seen/last_seen` 的绑定记录。
- 同一 `service.name` 绑定多个工作负载、或同一工作负载出现多个 `service.name` 时标记歧义，查询时以工作负载属性过滤，不以名称合并。
- 前置：平台通过 SigNoz 属性键接口自动探测上述属性是否存在（闭环 C 探测项），缺失时降级为只按 Pod 名称过滤，并记录缺口码。
- **实施状态（P1-3，2026-12 代码已落地）**：migration 0100 `asset_service_workload_binding` + 周期扫描 worker（`asset.service_binding_scan_enabled` 门控，默认关闭，见 `ops/cloud-observability-contract.md` §5.5.12）；诊断侧在 `workload_resolution` 解析到工作负载后反查绑定并输出四态比对（含无绑定时的 `unverified`）。属性键探测落地为扫描统计信号（`missing_k8s_attributes` 计数）而非独立探测接口；SigNoz 属性键形态**未经真实实例校准**（E13 待实测）。

### 5.5 数据库账号归属登记

- CMDB 新增“数据库账号”登记：RDS 实例、账号名、归属工作负载/应用、是否共用、登记人与核实时间。
- 由 DBA 或运维登记并核实为 T4；平台从“会话账号（内存）+ 已解析工作负载”的共现生成候选，候选人工确认后生效，不自动写入。
- 证据内仍只保留 `user_hash`；映射在采集内存阶段、哈希之前完成。登记表存账号名（非密钥标识），不存密码。该口径对 ADR“不持久化数据库用户名”非目标作出澄清，见 ADR 决策 7。

### 5.6 可信级别

| 链路证据 | 级别 | 说明 |
| --- | --- | --- |
| 客户端 IP 精确命中 ECS / Pod 时间版本（无歧义） | T3 | 网络与编排层事实 |
| 节点 IP 命中 CCE 节点 | T3（节点级） | 只能证明来自该节点，不能证明工作负载 |
| `k8sattributes` 生成的 service.name ↔ 工作负载绑定 | T3 | 采集基础设施反查生成；若属性由应用自行设置则降为 T2 |
| trace db span 的 `server.address` 命中本实例，且源 Pod 为已解析工作负载 | T3 | 调用方埋点观测 |
| 数据库账号归属登记 | T4（已核实）/ 候选 | 共用账号不得用于区分工作负载 |
| `application_name` 与 `service.name` 一致 | T2 | 名称互证，不能升级为 T3 |
| 仅 `application_name` | T1 | 线索，只用于检索与比对 |

自报名比对结果作为平台事实输出：`inconsistent` 意味着配置错误、账号或连接串共用、或中间存在代理，本身就是需要处置的发现。

## 6. 证据模型调整

### 6.1 会话生命周期与维度独立快照

- `postgres_activity` 升级为 `ai.postgres_activity.v2`：以 pid 聚合，每个 pid 一条生命周期记录：`first_seen`、`last_seen`、`xact_start`、`query_start` 序列、`state_change`、最大事务时长、状态迁移序列、去重的 Query ID 与脱敏 SQL 摘要序列、首个与末个采样的完整行、身份链结果（§5）。
- 按“轮次”分段（指标越限片段 × 会话事务区间），每段保留 Top N 生命周期；裁剪顺序：先压缩采样明细，再按轮次均衡淘汰 pid，不得让单一轮次占满预算。
- Top SQL（聚合后）与等待事件拆为独立快照 `postgres_top_sql`、`postgres_wait_events`，各有 `evidence_id` 与独立字节预算，沿用 lock/db_log 独立快照模式。
- 会话拉取上限改为可配置（建议默认 2000），受 `postgres_evidence_timeout_ms` 约束；未拉全时记录 `truncated` 与已覆盖时间范围。
- v1 快照的回放与证据详情保持按 v1 解码。

**P0-2 实施口径（2026-12-11）**：生命周期记录包含 `first_sample/last_sample`、事务/查询/状态时间序列、最大事务时长、状态迁移、去重 Query ID 与脱敏 SQL 摘要；轮次优先由告警指标真实破限片段（前后扩展并合并/裁剪）推导，缺失指标证据时才退化为 `evidence_window_fallback`；指标定稿在 points 降采样前生成紧凑 `breach_episode_windows`，非越限点会关闭当前片段，长窗口降采样或 points 被字节预算裁掉时仍不误退化。事务区间与轮次有重叠的 pid 也会归入该轮，不只依赖采样点命中。实例 `time_zone` 可由 `ListInstances` 取得时，无时区采样时间被规范化为带 offset 的 RFC3339；查询失败保留原文、内部按 UTC 解释并记录 `sample_time_timezone_unresolved_assume_utc`。拉取上限配置键为 `ai.postgres_evidence_row_limit`（默认 2000，RDS 单页最多 1000）；未达到上限但分页/超时未拉全时记录 `truncated` 与已覆盖范围。v2 activity 不嵌入原始 `sessions/wait_events/top_sql`；Top SQL（按 SQL hash/Query ID 聚合）与等待事件有独立 evidence_id 和独立字节预算，维度持久化失败只使该维度 fail-closed 并进入 activity missing_evidence。字节压缩会为首末采样之外的每个保留 pid 至少留下诊断优先级最高的一条状态转移；诊断事实/分类使用该代表状态，避免事务在窗口内结束时被 idle 首/末采样遮蔽，未留证锁信号不得覆盖有直接证据的 idle/active 分类。v1 快照在证据详情、会话复用与回放中按 v1 解码。

### 6.2 数据库日志与 pid 关联

- 错误日志与慢日志上限改为可配置（建议默认 1000），超出时记录截断与覆盖范围。
- 依据 `log_line_prefix`（前置 E10）解析 pid，为 Top 生命周期 pid 生成 `session_end_events`，分类：`client_eof_open_tx`、`connection_reset`、`idle_in_tx_timeout`、`admin_terminate`、`disconnection`（需 `log_disconnections`，可得会话时长）、`unknown`。
- 分类规则确定性实现，只留脱敏首行，`STATEMENT` 级继续不落库（既有口径）。

### 6.3 确定性派生事实

| 事实 | 计算 | 用途 |
| --- | --- | --- |
| 事务内首条语句判断 | `query_start - xact_start` ≈ 0 | 区分“开事务后未执行任何业务语句”与“执行过其他语句” |
| 空闲起点 | `state_change` | 事务在何时转入 idle |
| 轮次 | 指标越限片段与会话事务区间对齐 | 避免只看最后一轮 |
| 同时开启簇 | ≥2 个 pid 在 N 秒内开启事务 | 识别多副本同时触发的批处理或重试 |
| 时长上限 | 多轮事务在相近时长结束（±10%） | 指向客户端超时、连接寿命或任务超时等上限 |
| 结束方式 | §6.2 `session_end_events` | 回答事务如何结束 |
| 自报名比对 | §5.6 | 身份一致性 |

派生结果进入平台事实或推断（带 evidence pointer），不由模型转述生成。

### 6.4 新增与复用的证据类型

| 证据类型 | schema | 来源 | 关键内容 | 安全 |
| --- | --- | --- | --- | --- |
| `workload_resolution` | `ai.workload_resolution.v1` | 采集内存阶段 + Pod/节点/ECS 清单 | 会话 → 工作负载映射、方法、歧义、IP 分类 | 不含完整 IP |
| `trace` | `ai.trace_evidence.v1` | SigNoz traces | 锚点窗口内命中本实例的 db span、所属 trace 的入口与最长子 span | **不采集 `db.statement`**（P1-4b 实施修订：调用链形状足够定位，SQL 以 postgres_activity 摘要口径为准，避免扩大敏感面）；`server.address` 仅内存命中，只持久化命中方式枚举 |
| `application_log`（增强） | `ai.application_log.v1` | SigNoz logs / LTS | 按工作负载/Pod、锚点 ±2 分钟、`WARN` 及以上、场景关键字白名单检索 | 复用既有 mapper |
| `app_metrics` | 复用 `ai.metric_evidence.v1` | SigNoz metrics | 连接池活跃/等待、JVM 线程，指标名白名单 | — |
| `rds_parameters` | `ai.rds_parameters.v1` | RDS 参数查询 | 参数白名单当前值 | 不读取任何口令类参数 |
| `change_events` | `ai.change_events.v1` | 平台变更单 + K8s 事件 + rollout + CI/CD | 锚点前 24h 内与工作负载相关的变更 | 不含镜像仓库凭据（**实施注记 P1-8**：按"一个来源一个类型"拆分落地——变更单由 `recent_changes` 承担、K8s 事件/rollout 由独立类型 `ai.k8s_workload_events.v1` 承担、CI/CD 仍无采集能力待 E20；逻辑覆盖 = 两条覆盖项共同回答） |
| `metric_history` | 复用 `ai.metric_evidence.v1` | CES 长窗口 | 7–30 天越限日与时段画像 | — |
| `postgres_held_locks`（P2） | `ai.postgres_held_locks.v1` | 只读直连固定模板 | 空闲事务持有的关系锁、锁模式、是否分配 xid | 对象名按白名单脱敏 |

### 6.5 覆盖度 profile v2

`postgres.long_transaction.v2` 在 v1 基础上调整：

| 证据 | 级别 | 说明 |
| --- | --- | --- |
| `postgres_activity`（生命周期） | 根因分类必需 | 同 v1 |
| `postgres_lock` | 锁结论必需 | 语义收窄为阻塞边，仅在存在锁等待时适用 |
| `session_end` | 应用原因必需 | 事务如何结束 |
| `client_workload_resolution` | 应用原因必需 | 至少一个 Top pid 达到 T3 |
| `call_chain_trace` | 应用原因必需（二选一） | 与 `application_logs` 至少一项可用 |
| `application_logs` | 应用原因必需（二选一） | 按工作负载检索 |
| `pool_metrics`、`change_events`（实施= `recent_changes` + `k8s_workload_events`）、`metric_history`、`rds_parameters`、`postgres_held_locks` | 可选 | 佐证与排除 |

- 新增级别“应用原因必需”：只有该组满足时，应用侧原因才能由“假设”进入“推断（suspected）”；`confirmed` 仍只确认分类（既有口径不变）。
- 每个非 ok 项必须带缺口码（§9）。

## 7. 闭环 A：诊断时自动补证据

### 7.1 流程

```text
1. 场景证据计划 v2 声明所需证据与缺口→工具映射
2. 平台确定性取证链（不经模型，按依赖顺序）：
   会话生命周期 → 结束事件 → 身份链 → trace / 日志 / 应用指标 → 变更 / 周期 / 参数
3. 覆盖度 v2 评估；仍有缺口且存在分支（多工作负载、节点级歧义、多条候选 trace）时
   进入 Agent Loop，由 AI 选择登记工具补查
4. 每次工具结果定稿落库为证据，写关联与审计，重新评估覆盖度
5. 满足覆盖度或预算耗尽，生成事实 / 推断 / 假设与缺口码
```

确定性链覆盖“显而易见的下一步”，避免把基础取证交给模型的随机性；AI 只处理需要判断的分支。

### 7.2 工具清单与参数溯源

新增内置只读工具（权限种子与 admin 绑定按既有迁移模式；实施时同步 `ops/ai-contract.md` 工具清单）：

| 工具 | 参数 | 参数来源约束 |
| --- | --- | --- |
| `postgres.session.lifecycle` | `evidence_id`、`pids[]`、窗口 | pid 必须出现在本次 activity 证据中 |
| `postgres.db_log.query` | 实例、`pids[]`、时间锚点、±窗口（≤10 分钟） | 锚点必须来自本次证据的时间字段 |
| `workload.resolve` | 实例、`pids[]`、窗口 | 服务端重新拉取对应会话，在内存中完成 IP 匹配，结果落 `workload_resolution` |
| `trace.query` | 工作负载、目标实例、时间锚点 | 工作负载必须来自 `workload_resolution` 证据；目标实例来自告警资源 |
| `logs.query` | 工作负载或 Pod、时间锚点、级别、关键字 | 关键字只能取场景白名单；工作负载同上 |
| `app.metrics.query` | 工作负载、指标、窗口 | 指标名只能取白名单 |
| `changes.query` | 工作负载或集群、窗口 | 窗口为锚点前 24h |
| `rds.parameters.query` | 实例、参数名 | 参数名只能取白名单 |

- 服务端对每个参数校验其来源（evidence_id + pointer），拒绝自由文本与证据外的值，防止模型编造查询条件。
- 完整 IP 不进入证据，因此身份解析只能在采集内存阶段完成：`workload.resolve` 通过重新拉取会话实现，不从脱敏证据反推。
- Agent Loop 预算沿用既有约束（≤4 轮、单轮 ≤4 个申请、80000 token，`ops/ai-contract.md` §10.16）；确定性取证链单独计时，默认上限可配置（建议 90 秒）。

## 8. 闭环 B：底座持续完善

| 后台任务 | 来源 | 周期 | 产出 | 可信级别 | 开关 |
| --- | --- | --- | --- | --- | --- |
| hybrid/native 同步 | 华为 ECS/CCE/RDS 原生 API | 既有同步周期 | ECS（含 CCE 节点）私网 IP | T3 | 账号 `sync_mode: native`（默认，base 即含私网 IP）或 `sync_mode: hybrid` |
| CCE 集群网络元数据 | CCE 集群详情 | 1h | 网络模式、网段、地址伪装实测结论 | T3 | 新增 |
| Pod IP 时间版本清单 | CCE Kubernetes API | 60s + 告警触发 | §5.3 | T3 | 新增，config-gated |
| service.name ↔ 工作负载绑定 | SigNoz 资源属性 | 15min | §5.4 | T3 / T2 | `asset.service_binding_scan_enabled`（单实例，默认关；P1-3 已落地） |
| trace 依赖扫描 | SigNoz db span | 既有 900s | 服务→RDS 依赖候选；源端由按已验证别名解析改为按 `k8sattributes` 锚定工作负载；目标端补充 RDS 域名解析 | T3 | `asset.trace_scan_enabled: true`（单实例） |
| 数据库账号归属候选 | postgres 证据（内存账号名 + 工作负载） | 随证据 | 登记候选 | 候选，人工确认后 T4 | 新增 |

AI 在闭环 B 的角色：歧义排序与解释、名称冲突说明、人工审核队列摘要、登记表单预填；其判断记为 T0，不作为写入依据。自动确认继续遵循 ADR 决策 6 的边级 T3 门槛。

## 9. 闭环 C：缺口治理

- **缺口码**：每个覆盖度非 ok 项带结构化缺口码，例如：
  - 配置类：`lts_not_configured`、`sync_mode_ces_no_private_ip`、`cce_rbac_denied`、`signoz_k8s_attributes_missing`
  - 数据源类：`service_without_otel`、`rds_log_disconnections_off`、`db_account_shared`
  - 拓扑类：`overlay_snat_node_only`、`proxy_in_path`、`pod_inventory_gap`
  - 平台类：`evidence_truncated`、`collector_timeout`
- **汇总**：按缺口码 × 资源/工作负载 × 时间聚合，形成数据源覆盖视图。
- **探测**：周期探测 SigNoz 属性键、CCE RBAC、LTS 配置、RDS 关键参数，探测结果写缺口码，不等告警发生才发现。探测失败归 `collector_failed` 不伪装成数据源缺口；LTS 默认 IAM 自动发现视为已配置；RDS 仅探 PostgreSQL 引擎实例；CCE 429 由客户端退避重试，首轮探测延迟 30s 错开 pod inventory worker；目标枚举收窄后清理陈旧探测行。
- **整改**：AI 汇总生成整改清单与优先级；配置变更由人工执行，RDS 参数调整等变更类动作必须走 Execution 并人工确认。

## 10. 外部前置条件

按“均可提供”假设编写；每项在对应切片开始前实测，结论回写本文。

| 编号 | 前置条件 | 用于 | 验证方式 |
| --- | --- | --- | --- |
| E1 | 本案三份证据详情（`ev-615cf0b3…`、`ev-8c63c412…`、`ev-cc5f9a29…`） | 验证 §0 定量判断、P0 回放基准 | 证据详情接口导出 |
| E2 | RDS 错误日志 15:45–15:58、16:20–16:30，含 pid 1636385/1638079/1638712 | 验证 §6.2 分类与“时长上限”推断 | 控制台导出 |
| E3 | 三个 pid 最早采样（DAS/历史会话） | 验证 §6.3 首条语句判断 | DAS 导出 |
| E4 | 华为账号使用默认 `sync_mode: native` 即可（base 即含私网 IP）；若账号钉住 `ces`/`hybrid`，hybrid 场景需 CCE 节点 ECS 位于所选 CES 资源分组 scope 内（hybrid 只增强分组内资源） | P1-1 | 同步摘要与节点资源出现 private_ip |
| E5 | region 与 project 清单 | P1-1 | — |
| E6 | 各 CCE 集群：ID、版本、网络模式、容器网段、节点子网、承载服务 | P1-1 | 与集群 API 结果比对 |
| E7 | 10.51.12/13/14/15.0/24 等网段性质，及各集群访问 RDS 时的源地址表现 | P1-1 IP 分类 | 测试 Pod 访问 RDS 并查看会话客户端 IP |
| E8 | AK/SK 对应 IAM 用户授予 CCE 集群级只读 RBAC；确认 AK/SK 签名或 IAM Token 可调用 API 网关 K8s 接口 | P1-2 | `GET /api/v1/pods` 实测 |
| E9 | 平台到 RDS、CCE API 网关的网络可达性 | P1-2、P2-2 | 连通性检查 |
| E10 | RDS 引擎版本与参数：`log_connections`、`log_disconnections`、`log_min_messages`、`log_min_duration_statement`、`log_line_prefix`、`idle_in_transaction_session_timeout`、`idle_session_timeout`、`statement_timeout` | P0-3、P1-6 | 参数查询 |
| E11 | 应用与 RDS 之间是否存在代理/PgBouncer/读写分离 | §5.2 | — |
| E12 | 数据库账号 → 归属服务 → 是否共用 | P1-7 | 登记表 |
| E13 | SigNoz 版本；otel-collector 的 `k8sattributes` 配置与提取属性；是否安装 k8s-infra | P1-3 | 属性键探测 |
| E14 | Java 服务的日志资源属性与 JDBC db span 样本（`db.system`、`server.address`、`db.statement`）；确认 `server.address` 是 IP 还是 RDS 域名（当前扫描只解析 IP 字面量） | P1-4、P1-7 | 样本核对 |
| E15 | Java Agent 版本、`OTEL_SERVICE_NAME` 设置方式 | §5.4 定级 | — |
| E16 | 连接池/JVM 指标是否上报 SigNoz 及指标名 | P1-6 | 指标查询 |
| E17 | 本案工作负载：集群/命名空间/Deployment/副本数、技术栈、连接池与超时配置、15:20–16:30 定时任务/发布/重启 | 回放基准 | — |
| E18 | 平台 `configs/config.yaml` 相关项与 API 实例数 | 全部 | — |
| E19 | 已配置 Integration 账号清单（provider/auth_type/能力，不含凭据） | 全部 | 账号列表 |
| E20 | CI/CD 系统与 API | P1-6 | — |
| E21 | 只读数据库账号与直连许可 | P2-2 | 连通性检查 |

## 11. 安全与合规边界

- 完整客户端 IP、数据库账号名只在采集内存阶段使用；证据、日志、Prompt、审计中保持 IP /24 脱敏、账号哈希。
- Pod IP 时间版本清单与 ECS 私网 IP 同属基础设施资产属性，按资产数据权限与保留期治理。
- K8s 访问只授予只读 RBAC，排除 `secrets`/`configmaps`；凭据经 Integration 凭据引用解析，不落日志与审计。
- trace/日志内容按既有脱敏 mapper 处理；trace 证据不采集 `db.statement`（P1-4b 实施修订，见 §6.4），日志原文不进入证据。
- 只读直连（P2）只执行服务端版本化模板，设置连接/语句/锁等待超时与行数上限，只在告警触发时执行，禁止模型指定连接或 SQL。
- 所有新增工具只读，经工具权限、数据范围、参数溯源三重校验并写审计；处置类动作仍只能进入 Execution。

## 12. 实施切片

每个切片独立可验证，按顺序接入；“前置”指 §10 编号。

| 切片 | 内容 | 前置 | 迁移 | 契约同步 | 验证 |
| --- | --- | --- | --- | --- | --- |
| P0-1 | D1：阻塞 PID 解析共用，修正缺失清单与分类（**已落地**） | — | 无 | `ops/ai-contract.md` 缺失证据口径 | `go test ./internal/ai/...` |
| P0-2 | §6.1 会话生命周期 v2、Top SQL/等待事件独立快照、可配置拉取上限（**代码已落地；生产 E1/E3 待补**） | E1、E3 | 无（复用 `obs_evidence_ref`） | `ops/ai-contract.md`、`ops/cloud-observability-contract.md` 证据类型 | 单测 + 合成回放 `pg-long-tx-lifecycle-v2-001`；本案真实证据回放待 E1/E3 |
| P0-3 | §6.2 日志全量拉取与 `session_end_events`（**代码已落地；真实 E2/E10 样本待补**） | E2、E10 | 无 | 同上 | 单测 + 回放 `pg-long-tx-session-end-001`；E2 样本待补 |
| P0-4 | §6.3 派生事实、覆盖度 v2 骨架、缺口码落盘（**已落地**） | P0-2/3 | 无 | `ops/ai-contract.md` coverage | 单测 + 回放 `pg-long-tx-timeline-001` |
| P0-5 | D5/D6：日志锚点 + 级别 + 关键字检索，未配置 LTS 前置跳过（**已落地**） | — | 无 | `ops/cloud-observability-contract.md` | 单测 |
| P1-1 | hybrid 同步启用、CCE 集群网络元数据、IP 分类（**代码已落地**：集群网络 labels、`ClassifyClientIP`、`ClusterNetworkPort`；hybrid 就绪探测在 P1-2 解析器内输出缺口码） | E4–E7、E11 | 视元数据存储而定 | 华为同步契约 | 同步摘要 + 分类单测 |
| P1-2 | Pod IP 时间版本清单、`workload_resolution`、订正 D8 注释（**代码已落地**；PG 仓储测试需真实库、E8 未验证） | E8、E9 | 新表 | Asset/Observability 契约、`migrations/README.md` | 集成测试 + 实测 |
| P1-3 | service.name ↔ 工作负载绑定与属性探测、自报名比对（**代码已落地**：0100 新表 + 扫描 worker + `workload_resolution` 四态比对；SigNoz 属性键形态未经真实实例校准 E13，PG 仓储测试需真实库） | E13、E15 | 0100 新表 | Asset/Observability/AI 契约、`migrations/README.md` | 单测 + 扫描统计 |
| P1-4 | trace 证据、按工作负载的日志检索接入诊断（**P1-4a 日志锚定已落地**；**P1-4b trace 证据已落地 2026-12-13**：两阶段检索/内存 IP 命中/入口与最长子 span 扩展/预算受控/回放 `pg-long-tx-trace-001`；真实 SigNoz 键形态与命中率未校准，E14 前置仍开放） | E14、P1-2/3 | 无 | AI/Observability 契约 | 单测 + 回放 |
| P1-5 | 确定性取证链 + 新工具与参数溯源校验 | P1-4 | **已落地 2026-12（Y2 批次）**：证据计划 v2 缺口→工具映射、参数溯源校验框架（验收 9.30.8）、六个定点补查只读工具 + migration 0101、确定性取证链独立预算 `ai.evidence_chain_timeout_s`（默认 90s） | `ops/ai-contract.md` §10.28 | 单测 + 回放 `pg-long-tx-requery-001`（引擎级合成补查）；`scripts/e2e-ai-*.ps1` 已经 mock provider native 化重写修复（X18，2026-12-13） |
| P1-6 | 应用指标、变更/K8s 事件/CI-CD、周期画像、RDS 参数（**已落地 2026-12-13**：`app.metrics.query`/`rds.parameters.query` 全链路 + migration 0102 + 周期画像 14 天 hourly 长窗（purpose=metric_periodicity）；变更维度评估结论：工作负载维度受变更数据模型限界、CI-CD 无采集能力，如实登记为能力边界；**K8s 事件/rollout 采集后于 P1-8 落地**；E16/E20 外部实测仍开放） | E10、E16、E20 | 无新表 | `ops/ai-contract.md` §10.29 | 单测 |
| P1-7 | 启用 trace 依赖扫描并锚定工作负载；数据库账号归属登记与候选（**已落地 2026-12-13**：migration 0103 `asset_db_account_attribution` + 内存阶段（哈希前）共现候选 + 确认/拒绝/登记 API + 审计；trace 扫描源端 k8sattributes 绑定锚定（别名退回）、目标端 RDS 域名 DNS 解析；复用 `asset.trace_scan_enabled` 门控；E12 外部实测仍开放） | E12 | 0103 新表 | Asset 契约、ADR 状态表 | 单测 |
| P1-8 | K8s 工作负载事件/rollout 证据（change_events K8s 侧切片，**已落地**：CCE 只读客户端三接口扩展 + `ai.k8s_workload_events.v1` 独立证据类型 + 诊断链随 workload_resolution 派生采集 + ownerReferences 精确归属 + ReplicaSet revision rollout 推导 + 覆盖度可选项 + pglongtx 确定性事实；无新迁移——证据走既有快照管道；CI/CD 仍无采集能力（E20 未决）保留为能力边界；真实集群 endpoint/签名/事件保留期未经实测，E8/E9 前置仍开放） | E8、E9 | 无新表 | `ops/ai-contract.md` K8s 工作负载事件证据节、`ops/cloud-observability-contract.md` §5.5.14 | 单测 + httptest |
| P2-1 | 闭环 C 覆盖视图、探测与整改清单（**已落地 2026-12-13**：migration 0104 `ai_gap_probe_result` + 聚合视图两 API + 四探测项 worker（默认关闭）+ 确定性整改映射 + 前端 `/ai-evidence-gaps`；AI 汇总叙述增强与一键转执行未实施，如实登记边界；真实环境探测联调留 dev） | P0-4 | 0104 | `ops/ai-contract.md` §10.30、`web/src/api/README.md` | 前端构建 + 单测 |
| P2-2 | 告警触发只读直连：持有锁、xid、`pg_stat_statements`（**已落地 2026-12-13**：migration 0105 `asset_db_direct_credential` + 凭据登记管理 API + pgx 固定三模板采集器（内核级只读/超时 backstop/行数硬顶/每实例频率闸门）+ 告警触发链独立作业 + 诊断回流与覆盖度可选项 + 缺口码 `db_direct_credential_missing`；`ai.postgres_direct_enabled` 默认关闭；E9/E21 外部实测与真实 RDS 校准留 dev） | E9、E21 | 0105 | `ops/ai-contract.md` §10.31 | 单测 |
| P2-3 | sqlcommenter `traceparent` 精确关联（需应用侧开启） | 应用改造 | 无 | AI 契约 | 回放 |

每个切片完成时同步 `docs/acceptance-checklist.md`，并运行 `python scripts/check_architecture.py`。

## 13. 验收：以本案为回放基准

| 阶段 | 期望输出 |
| --- | --- |
| P0 完成 | 缺失清单不再含 `postgres_lock`；两轮越限的 pid 均出现在生命周期记录中；Top SQL 与等待事件有独立证据；三个 pid 给出 `query_start - xact_start` 与结束方式；出现“同时开启簇”与“时长上限”平台推断（若数据支持） |
| P1 完成 | Top pid 解析到工作负载（T3 或明确的节点级/歧义说明）；自报名比对结果可见；按工作负载取得事务开启时刻的 trace 或日志；应用原因可由假设进入 suspected 并带证据锚点；缺口码列出仍缺的数据源 |
| P2 完成 | 告警触发时的持有锁与 xid 证据可回放；覆盖视图能列出“哪些服务、哪些集群在诊断中不可见” |

## 14. 待决策

- CCE RBAC 的授予范围（集群级只读或按命名空间）。
- Pod IP 时间版本保留期（建议 7 天）。
- 确定性取证链时长预算已按 `ai.evidence_chain_timeout_s` 落地（默认 90 秒，超时如实降级 limitation、不阻塞回答、不侵蚀 Agent Loop 预算）；与 Agent Loop 预算的实际配比是否针对诊断场景单独放宽，仍需真实环境实测调优。
- `postgres_activity` v2/v1 并存策略已按 P0-2 落地：新采集写 v2，历史 v1 只读解码用于详情、会话复用与回放；后续是否设置 v1 读取下线时间仍待决策。
- CI/CD 发布记录接入范围。
- 只读直连的许可范围与触发频率上限。
