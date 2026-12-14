# Dashboard 首页驾驶舱契约

本文档定义 Dashboard 只读聚合接口、降级语义和前端行为。Dashboard 不拥有 Alert、Execution、Asset 或 Runbook 业务数据，也不提供写操作。

## 1. 当前实现状态

| 能力 | 状态 | 边界 |
| --- | --- | --- |
| 跨模块摘要 | 已落地 | 告警、执行、资产、Runbook 和活跃告警提示 |
| 单项容错 | 已落地 | 单项失败降级为 0/空，其他项继续 |
| 降级可观测性 | 已落地（2026-12-06，W4a） | 响应 `degraded` 数组列出查询失败区块；降级块计数为 0 但语义是"数据不可用"，前端渲染 `—`+降级提示 |
| 首页展示与跳转 | 已落地 | 指标卡、Runbook 推荐、最近执行、版本与 readiness |
| 数据范围过滤 | 已落地（批次 2 告警派生块；批次 Z4b 执行块） | 告警/执行计数与列表按 owner_team 派生链收窄，口径见 §3.7；资产/Runbook/变更/事件不过滤（协作对象设计决策，§3.7） |
| 健康评分（批次 W6） | 已落地 | `health_score`/`score_degraded` 确定性规则评分，口径见 §3.6 |
| 资源使用趋势（批次 W6 收尾；L4b 扩展三指标） | 已落地 | `GET /api/dashboard/resource-trends` 活跃告警 Top3 资源 cpu/mem/disk 趋势，口径见 §5 |
| AI 今日重点风险（批次 W6） | 已落地 | `GET /api/dashboard/ai-focus` 类型 b 结构化摘要+TTL 缓存+全链路降级，口径见 §4 |
| 近期变更/事件区块（批次 W6） | 已落地 | `recent_changes`/`recent_incidents` 各上限 5 条，创建倒序 |
| 专用 E2E/前端测试 | 已提供 | `scripts/e2e-dashboard.ps1` + `metricCardsLogic.spec.ts` degraded 语义 Vitest（均 2026-12-07 落地；脚本已静态校验，执行记录留 dev 验收） |
| 全局维度筛选（批次 L4c，adr-global-context-switcher） | 已落地 | `summary`/`ai-focus`/`resource-trends` 支持 `business_line/environment/cluster` 查询参数；分块适用矩阵见 §3.8；`ai-focus` 缓存键含维度指纹 |

## 2. 接口

`GET /api/dashboard/summary`

- 鉴权：Bearer + `app:dashboard:read`。
- migration：`0013_dashboard_permission`。
- 未登录返回 401，权限不足返回 403。
- 响应采用统一 `code/message/trace_id/data` 封装。
- 可选查询参数 `business_line`/`environment`/`cluster`（批次 L4c，精确匹配 trim 后非空值；全部缺省语义与无参数完全一致）。维度是用户主动的视图收窄，与 owner_team 数据范围正交叠加（先权限后筛选）；分块适用矩阵见 §3.8。`/api/dashboard/ai-focus` 与 `/api/dashboard/resource-trends` 同参。

## 3. 响应模型

```json
{
  "code": "OK",
  "message": "ok",
  "trace_id": "abc123",
  "data": {
    "alerts": {
      "active_total": 12,
      "p0": 1,
      "p1": 3
    },
    "executions": {
      "pending_confirm": 2,
      "recent": []
    },
    "assets": {
      "applications": 5,
      "resources": 20
    },
    "runbooks": {
      "total": 4,
      "enabled": 3
    },
    "processing_alerts": []
  }
}
```

### 3.1 `alerts`

| 字段 | 语义 |
| --- | --- |
| `active_total` | `active_only=true` 的告警数，只排除 closed |
| `p0` | 同 active 范围内 severity=p0 |
| `p1` | 同 active 范围内 severity=p1 |

recovered 和 silenced 不是 closed，因此仍可能属于 active 统计。

### 3.2 `executions`

| 字段 | 语义 |
| --- | --- |
| `pending_confirm` | 当前 pending_confirm 任务数 |
| `recent` | 最近最多 10 条任务，按 created_at DESC，含当前状态和结果，不限成功任务 |

### 3.3 `assets`

| 字段 | 语义 |
| --- | --- |
| `applications` | asset_application 注册总量 |
| `resources` | asset_resource 注册总量 |

资产注册总量不做数据范围过滤（注册表是平台级协作对象，见 §3.7 设计决策）；告警与执行计数自批次 2/Z4b 起按当前用户数据范围收窄，不能解释为全平台口径。

### 3.4 `runbooks`

| 字段 | 语义 |
| --- | --- |
| `total` | 模板总数 |
| `enabled` | enabled=true 的模板数 |

推荐模板不直接包含在 summary 中，前端另调 Runbook 推荐接口。

### 3.5 `processing_alerts`

最多 5 条提示，按 last_seen_at DESC，包含：

- new
- acknowledged
- processing

因此该字段并不只包含 status=processing，前端“处理中告警”是工作流展示名称，不能按单一状态过滤理解。

### 3.1 降级语义（2026-12-06，W4a）

响应 `data.degraded` 为字符串数组，列出本次聚合中查询失败的区块名：`alerts` / `executions` / `assets` / `runbooks` / `processing_alerts`。健康时为空数组。**语义**：降级块的计数/列表字段为 0/空，但这不是真实 0——前端必须依据 `degraded` 渲染"数据不可用"降级态（指标卡显示 `—` 与降级提示），不得展示为数字 0。块内多次失败只登记一次；单块失败不影响其他块返回真实数据。

### 3.7 数据范围口径（批次 2 / Z4b / G3）

Dashboard 聚合在静态 RBAC（`app:dashboard:read`）之上叠加读侧数据范围收窄：

- **告警派生块（批次 2）**：`alerts` 三个计数、`processing_alerts` 提示列表按 owner_team 派生链收窄（`labels.account_id` 直连 + `asset_resource` 兜底，与 alert-contract §8.1 同一谓词）。仅非 team 类型范围用户告警块严格返回 0/空；all/无范围用户不收窄。
- **执行派生块（批次 Z4b，批次 G3 调整）**：`executions.pending_confirm` 计数与 `executions.recent` 列表按执行模块同一谓词收窄——**非告警来源（source_type <> 'alert'）全员可见 OR 本人创建 OR（source_type=alert 且来源告警在 owner_team 派生链内）**（ops/execution-contract.md §5.2）。G3 决策：手动/AI 会话/巡检来源任务无告警归属载体，跨人协作面不收窄；仅告警派生任务按团队链收窄。无 team 范围用户保留"非告警来源 OR 本人创建"两腿——本人创建的执行仍然计数可见（创建者腿是归属事实而非团队派生）。
- **不过滤的块（协作对象设计决策）**：`assets` 注册总量、`runbooks` 模板计数、`recent_changes`/`recent_incidents` 不做数据范围过滤。变更/事件/工单是跨团队协作文书，其 `target_id` 是自由文本、无归属账号载体，过滤语义不存在（W4 评估原判）；若未来登记归属载体（如变更单关联资产账号），再按同一派生链扩展。
- **AI 今日重点（ai-focus）**：输入摘要走同一收窄读口；TTL 缓存键自批次 Z4b 起按 userID+teams 联合指纹隔离——执行可见性含创建者腿，同 team 不同用户可见集不同，绝不共享缓存（防泄露）。
- 范围解析失败 fail-closed：整个 summary/ai-focus 请求报错而非返回未收窄数据。

## 4. 容错与降级

SummaryService 对各统计块分别读取：

- 单项失败时，该项数值为 0或列表为空。
- 其他统计项继续返回。
- `executions.recent` 和 `processing_alerts` 始终可返回空数组。

2026-12-06（W4a）起响应携带 `degraded` 数组（语义见 §3.1）：降级块计数/列表为 0/空但语义是"数据不可用"，前端必须按 `degraded` 渲染降级态而非数字 0。响应仍没有逐块 error/reason 明细字段；客户端不得把空推荐解释为没有任何 Runbook。

前端额外行为：

- summary 整体请求失败：摘要置空，指标显示 `—`，最近执行和推荐为空；当前无专门错误 Alert。
- 单条推荐失败：忽略该告警，保留其他推荐组。
- `/version` 或 `/readyz` 失败：健康信息显示未探测，不直接影响 summary 已返回内容。

## 5. 前端聚合与跳转

首页并行请求 summary、version 和 readiness：

1. 指标卡：活跃告警、P0、P1、待确认执行、注册资源、平台状态；可跳转 /alerts、/executions、/assets。
2. Runbook 推荐：取 `processing_alerts` 前 3 条，每条并发请求推荐接口，每组最多展示 3 个模板；最近 Runbook 执行最多 5 条。
3. 最近执行结果：跳转 `/executions?task_id=<id>`。
4. ReadinessPanel：展示版本、环境、运行时长和各检查项 ok/down/degraded。
5. 刷新按钮重新加载 summary 和健康信息。

`/version` 与 `/readyz` 是独立系统接口，其 liveness/readiness 语义见 `ops/health-contract.md`，不属于 summary DTO。

## 6. 权限与数据范围

Dashboard 使用 `AuthorizeStatic`，仅要求 `app:dashboard:read`。viewer 角色具有该只读权限。

当前没有对象级数据范围过滤。即使 Alert、Asset 或 AI 的某些专用调用点有数据范围校验，也不能推断 Dashboard 聚合计数使用同一过滤规则。

## 7. 验证覆盖

现有测试：

- `summary_service_test.go`：正常聚合，以及 Alert 块失败时其他块继续。
- Handler：未登录、权限不足、成功响应。
- `e2e-identity-access.ps1`：viewer 能调用一次 summary，但不逐项断言字段。

当前没有：

- ~~专用 Dashboard E2E~~（2026-12-07 起 `scripts/e2e-dashboard.ps1`：聚合形状、degraded 数组语义、processing_alerts 形状）。
- processing_alerts 状态与排序、全部统计块失败的端到端验收。
- ~~前端 Vitest 降级测试~~（2026-12-07 起 `metricCardsLogic.spec.ts` 覆盖 degraded 数组语义：降级块渲染 — 而非 0、跨块独立、readiness 卡永不降级）；推荐数量与页面跳转交互测试仍未覆盖。

后续验收应分别记录 API 字段、单项降级、推荐组装、Readiness 和 UI 结果，不能用一次 200 响应代替完整 Dashboard 验收。

### 3.6 健康评分模型（2026-12-08，批次 W6）

`data.health_score` 为 0-100 整数，**确定性规则**（不使用 AI、不臆造容量/拓扑指标），输入全部为平台内实时计数：

| 输入 | 扣分规则 | 合计上限 |
| --- | --- | --- |
| 活跃 P0 告警 | 每条 -15 | -45 |
| 活跃 P1 告警 | 每条 -8 | -24 |
| 其它活跃告警（p2/p3/info） | 每条 -2 | -10 |
| 开放中事件（open/mitigating） | 每个 -10 | -20 |

- 起评 100，下限 0（扣分合计封顶 99，不会负分；上限规则改动必须同步本节与 `health_score.go`）。
- `score_degraded=true` 时 `health_score=-1`：任一评分输入块查询失败即"不可评"——与真实低分严格可区分，前端必须渲染降级态而非低分。
- 活跃告警口径：`new`/`acknowledged`/`processing` 状态；事件严重度暂不分级扣分（v1 口径，细分列后续项）。
- `recent_changes` / `recent_incidents`：各上限 5 条、创建时间倒序摘要（id/title/status/risk 或 severity）；查询失败记入 `degraded`（块名 `changes`/`incidents`），前端渲染降级态。


## 3.8 全局维度筛选适用矩阵（批次 L4c，adr-global-context-switcher 决策 1.4/3）

维度参数对各区块的适用性是**静态矩阵**（后端按矩阵过滤可过滤者，前端按矩阵显式标注不适用者）：

| 区块 | business_line | environment | cluster |
| --- | --- | --- | --- |
| 告警计数/处理中提示 | 原生过滤（ingestion label） | 原生过滤 | **不适用**（无锚点） |
| 执行计数/最近执行 | **不适用** | 过滤（介体语义近似值，见 `ops/execution-contract.md`） | **不适用** |
| 资产计数 | 应用锚点精确匹配 | 同左 | 同左 |
| Runbook 计数 | **不适用** | **不适用** | **不适用** |
| 近期变更 | 快照字段过滤（migration 0111） | 同左 | 同左 |
| 近期事件 | **不适用**（无维度锚点） | **不适用** | **不适用** |
| 健康评分 | 告警输入收窄，事件扣分项不收窄（部分适用，前端如实标注） | 同左 | **不适用** |
| AI 重点风险输入 | 同健康评分（部分适用） | 同左 | **不适用** |
| 资源使用趋势 | 告警压力输入过滤 | 同左 | **不适用** |

- 「不适用」语义：该维度激活时区块**不按该维度收窄**，前端 `DimensionScopeNote` 显式标注；禁止静默不筛也禁止伪造过滤。
- 资产计数实现：`List` 全量内存匹配（CMDB 量级数十至数百，与 dimension-options 同一量级假设）；资源计数经应用锚点派生，无归属应用的资源不参与维度计数。
- `ai-focus` 10 分钟缓存键 = 数据范围指纹 + 维度指纹（§4.2 W11 预留在本批次提前落地）；不同维度视图用户绝不共享摘要。
- 进程内存缓存按副本独立，维度纳入后命中率下降属预期。


## 4. AI 今日重点风险（2026-12-08，批次 W6）

`GET /api/dashboard/ai-focus`（权限 `app:dashboard:read`）返回类型 b 模型生成的重点风险建议。

### 4.1 证据链口径

- 模型输入**仅为平台内实时可查证事实**：活跃 P0/P1 告警计数与 P0 告警名（上限 5 条）、开放中事件标题+严重度（上限 5）、待确认执行计数、发布中/验证中变更标题+状态+风险级（上限 5）。
- 系统提示词强制"只依据输入事实推理、不得臆造"，rationale 必须引用具体输入事实。
- **输出为建议性内容，不构成事实证据**；不进入证据链、不作为审计事实。

### 4.2 响应模型

```json
{
  "items": [{"title": "...", "severity": "high|medium|low", "rationale": "...", "suggested_action": "...", "link": "/alerts"}],
  "generated_at": "...", "degraded": false, "reason": "", "cached": false
}
```

- `items` 上限 3 条，空标题丢弃，非法 severity 归一 `medium`；模型输出宽容解析（提取首个 JSON 对象）。
- `degraded=true` 时 `items` 必为空且语义是"不可用"而非"无风险"——`reason` 区分：`no_enabled_chat_model` / `input_collection_failed` / `model_call_failed` / `output_parse_failed` / `service_disabled`。端点恒 200 降级不失败（服务未装配时才 503）。
- **TTL 缓存 10 分钟**（进程内存，成功结果才缓存，降级结果不缓存逐次重试）；`cached=true` 标识缓存命中。W11 数据范围落地后缓存键须纳入数据范围维度（已登记）。

### 4.3 留待后续

业务线/环境/集群筛选（需执行/变更/事件模块过滤器扩展，与 W11 数据范围对齐）仍为 W6 后续切片。

## 5. 资源使用趋势（2026-12-08，批次 W6 收尾；2026-12-14 批次 L4b 扩展为三指标）

`GET /api/dashboard/resource-trends`（权限 `app:dashboard:read`）返回活跃告警压力 Top 3 资源的 cpu/mem/disk 使用率趋势（6h 窗口）。

### 5.1 口径

- **资源选择**：扫描最近 100 条活跃告警按 `resource_id` 计数取 Top 3（同计数按资源 ID 字典序，排序确定性）；无 `resource_id` 的告警不参与；**无活跃告警时 `resources` 为空——语义"无资源压力"，与降级严格区分**。
- **指标链路**：复用资产资源指标封装（W7b `QueryResourceMetrics`）——继承指标目录映射/观测账号解析/证据持久化/审计链，Dashboard 不绕过。批次 L4b 起响应承载 `cpu_util/mem_util/disk_util` 三代表指标（资产层单次调用本就按目录全量查询，W6 的"只取 cpu_util 控制查询成本"登记实为只省响应体体积不省查询——本次如实更正口径）。目录缺该指标的型别（如 rds 无 disk_util）对应 series 条目**缺席而非降级**——缺席是"该型别无此指标目录"事实，降级是"应有但查询失败"，两者严格区分。
- **响应形状（批次 L4b 起，替代 W6 扁平 points/latest_value/unit）**：每资源 `series` 数组按 cpu→mem→disk 目录固定序给出 `{metric, display, unit, degraded, reason?, points, latest_value}`；`degraded=true` 的单指标条目 `points` 为空。
- **降级语义**：整体不可用降级为空列表（告警扫描失败/端口未装配）；每资源独立降级 `degraded=true` + `reason`（`no_integration_binding`/`unmapped_resource_type`/`query_failed`——查询级失败时 series 为空数组）不阻塞其它资源；资源级未降级时单指标降级只影响对应 series 条目。fake 环境继承观测层 fake provider 语义。
- `active_alerts` 字段标注该资源活跃告警数，供前端排序透明度。
