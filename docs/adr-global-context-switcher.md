# 全局业务线/环境/集群切换器架构决策记录 (ADR)

> 状态：**已决策待实施**（2026-12-14，批次 L4a 登记）。本文记录顶栏全局维度切换器的维度模型、语义边界与切片分解。实施前不得把本文内容当作已交付能力写进 `ops/*.md` 契约。
>
> 决策来源：批次 L4a 用户确认点——用户在「Dashboard 本地筛选 / 跨模块完整实施 / 维持 W11 推迟 / 全局顶栏切换器」四个路径中选择**全局顶栏切换器**（信息架构 §3.1 原始设想）。

## 0. 背景与数据模型现状

信息架构要求顶栏承载「当前业务线、环境、集群切换器」，Dashboard 契约（§4.3）将筛选列为 W6 后续切片并注明「需执行/变更/事件模块过滤器扩展，与 W11 数据范围对齐」。批次 W6 复核（documentation-review L706）登记的推迟理由：**跨模块不一致的筛选语义违反证据链诚实原则**——若筛选只作用于部分块而其余块静默不筛，用户会被误导。

2026-12-14 源码级现状核查：

| 维度 | alert | execution | change | incident | asset application |
| --- | --- | --- | --- | --- | --- |
| business_line | 有字段 + 过滤器（label `business_line`/`team` 或源默认值写入） | 无字段 | 无字段 | 无字段 | 无字段 |
| environment | 有字段 + 过滤器 | 有字段（无列表过滤器） | 无字段 | 无字段 | 有字段（prod/staging/dev 自由文本） |
| 集群 | 无 | 无 | 无 | 无 | 无（`namespace` 是 K8s namespace，语义不等价） |

## 决策 1：维度实体化路径（2026-12-14 用户确认后定稿）

### 1.1 业务线——以应用为锚点实体化

- `asset_application` 新增 `business_line` 字段（迁移，可空字符串），应用注册表 CRUD 与前端表单/列表/详情维护；信息架构 §5 的应用档案本就包含「所属业务线」，此字段是补齐既有设计而非新增概念。
- **不做**独立「组织与业务线」管理模块（用户已确认）：业务线为应用上的自由文本维度，下拉字典从已登记应用 distinct 派生。组织实体化留待与 W11 数据范围统一设计时再议（如实登记为边界）。
- 告警 `business_line` 已存在且由接入 label/源默认值写入，**不与应用的 business_line 强行对齐归因**：筛选语义按各模块自身字段过滤。

### 1.2 环境——沿用自由文本，缺失模块以哨兵值补齐

- 沿用 `environment` 自由文本（application/execution/alert 已有事实标准 prod/staging/dev），不建环境管理模块。
- `change` 迁移补 `environment`/`business_line`/`cluster` 三个维度字段：创建/更新时从关联应用（`application_id` 已存在）拷贝，**不接受用户手工指定**（与应用解耦时会失同步；维度锚定应用是诚实来源）。
- **存量记录迁移回填哨兵值 `unknown`**（用户已确认回填默认值路径；选 `unknown` 而非 `prod` 等真实值——回填真实环境值是伪造事实，违反证据链诚实原则；`unknown` 使记录可被显式筛选且不谎称归属）。下拉字典将 `unknown` 显示为「未知/未指定」。
- execution 列表过滤器补 `environment` 参数（字段已存在，仅补过滤）；execution 的 environment 是介体/目标基础设施语义，作为业务环境近似值使用并在契约如实注明。

### 1.3 集群——新建 cluster 字段，人工维护（用户决策）

- `asset_application` 新增 `cluster` 自由文本字段（与 business_line 同路径：迁移+CRUD+注册表维护），数据质量依赖人工维护，如实登记。
- 告警/执行/资源/事件首版**无 cluster 维度**（无一等数据源，见决策 3 矩阵）；待 Kubernetes 集成落地后再议自动采集。

### 1.4 各模块维度语义矩阵（v1 诚实边界）

| 模块 | business_line | environment | cluster |
| --- | --- | --- | --- |
| application | 新增锚点字段（人工维护） | 已有 | 新增锚点字段（人工维护） |
| resource | 经所属应用派生（asset 上下文内 JOIN） | 同左 | 同左 |
| alert | 已有（ingestion label） | 已有（ingestion label） | **不适用 v1**（显式标注） |
| execution | **不适用 v1** | 已有字段补过滤（介体语义近似） | **不适用 v1** |
| change | 新增拷贝字段（写时从应用同步） | 同左 | 同左 |
| incident | **不适用 v1**（无维度锚点，仅 LinkAlert 关联对象不足以定义归属语义） | 同左 | 同左 |
| inspection | **不适用 v1** | 同左 | 同左 |

「不适用」模块在筛选生效时 UI 显式标注「该模块不支持 xx 维度筛选」，禁止静默不筛也禁止伪造过滤（决策 3）。execution business_line/cluster 与 incident/inspection 维度化是登记的后续扩展方向，不在本轮切片。

## 决策 2：切换器语义——视图收窄，非权限机制

- 切换器是用户主动的**视图收窄**（"我现在只看这条线/这个环境"），不是权限边界；权限边界仍由 RBAC + owner_team 数据范围（批次 2）独立保证。两者正交叠加：先数据范围过滤，再切换器维度过滤。
- 状态存前端 pinia + localStorage 持久化（跨页/刷新保持），顶栏全局唯一实例；不写入服务端用户偏好（首版无用户偏好存储，如实登记）。
- 透传约定：列表/聚合 API 新增 `business_line`/`environment` 查询参数，前端各页面在切换器非空时透传；**未接入页面不受切换器影响且必须在接入清单中如实登记**，不得让用户误以为全局已生效。
- 与 Dashboard ai-focus 10 分钟缓存的交互：缓存键必须纳入筛选维度（契约 §4.2 已登记 W11 同类预留，本决策将其提前落地）。

## 决策 3：分块诚实语义

- 有维度字段且已接入的块：真实过滤。
- 无维度字段的块（如业务线之于执行/变更/事件补齐前）：UI 在筛选生效时对该块显式标注「该维度不适用」，**禁止静默不筛也禁止伪造过滤**。
- 无 environment 值的存量记录：筛选时不出现且不视为系统错误，筛选说明文案如实解释。

## 切片分解（实施顺序，每片独立批次；用户确认本轮全部切片连续做完）

| 切片 | 内容 | 依赖 |
| --- | --- | --- |
| L4c-1 数据地基 | migration 0111：`asset_application.business_line/cluster`、`change` 三维拷贝字段（存量回填 `unknown`）；应用 CRUD/契约同步；change 写时拷贝语义与单测 | 无 |
| L4c-2 过滤器补齐 | execution 列表 `environment` 过滤参数；resource 列表经应用派生三维过滤（asset 上下文内 JOIN）；契约同步 | L4c-1 |
| L4c-3 切换器前端框架 | pinia store + localStorage、顶栏切换器 UI（业务线/环境/集群三槽位）、字典派生 API 与 Vitest | L4c-1 |
| L4c-4 前端应用维度维护 | 应用表单/列表/详情的 business_line/cluster 维护 UI（与 L4c-3 可并行） | L4c-1 |
| L4c-5 Dashboard 接入 | summary/resource-trends/ai-focus 三维过滤透传 + ai-focus 缓存键纳维度 + 分块诚实标注 | L4c-2/L4c-3 |
| L4c-6 逐页接入 | alerts（原生）/assets（应用锚点）/executions（environment）/changes（拷贝字段）逐页透传；incident/inspection 页显式「不适用」标注；逐页验收 | L4c-3 |

## 诚实边界（实施全程有效）

- 切换器首版不影响 URL 分享/深链状态的跨用户一致性（localStorage 是个人偏好，分享链接不带维度）——若需要链接携带维度，另行决策。
- 业务线自由文本不可避免出现同义异写（"支付"/"payment"）；字典派生只做精确匹配不做归一，治理归组织实体化切片。
- 多副本部署下切换器无服务端状态，不存在一致性问题；但 ai-focus 缓存按进程内存，维度纳入缓存键后各副本独立缓存，命中率下降属预期。
- 本 ADR 不改变任何现有 API 的默认行为：不带维度参数的请求语义与今天完全一致。

## 关联

- `docs/AI运维平台信息架构.md` §3.1/§5（切换器与应用档案原始设计）
- `ops/dashboard-contract.md` §4.3（筛选切片登记）
- documentation-review 批次 W6（L706 推迟理由）与批次 L4a（本决策登记）
