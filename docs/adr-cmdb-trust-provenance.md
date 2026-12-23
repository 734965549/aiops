# CMDB 事实来源与可信度分级架构决策记录 (ADR)

> 状态：**部分实施**（2026-12 更新）。本文记录“证据驱动自动补全 CMDB，再把 CMDB 喂给 AI 诊断”这条链路的可信度设计。现状与已知偏差以 `ops/cloud-observability-contract.md` §5.5.7/§5.5.8 与三份 Slice 设计文档顶部的复核说明为准。
>
> **迁移步骤实施状态**（批次 W9 核查）：
>
> | 步骤 | 状态 | 备注 |
> | --- | --- | --- |
> | 1 文档与契约口径统一 | 已完成 | — |
> | 2 origin/trust_level/evidence_refs 字段 | 已完成 | 存量 ai_auto 回填已迁移 |
> | 3 告警归属与 AI 上下文按级别消费 | 已完成 | 见契约 §5.5.8 修复标注（2026-12-03） |
> | 4 自动判定门槛修正与重判、自动降级（决策 6） | 已完成 | T3 边级门槛 + EvaluateTriggeredCandidate 重判 + 窗口化降级策略 |
> | 5 私网 IP 一等字段 + 采集时 IP 精确关联（决策 4） | 已完成 | 关联链 2026-12-03 落地；一等列+索引批次 W9c-1（migration 0090）补齐；ces 模式采集缺口为设计内边界（需 hybrid/native） |
> | 6 trace db.system/server.address 依赖证据 | 已完成（批次 X5，2026-12-08） | SigNoz 属性列查询扩展 + 周期扫描 worker（config-gated 默认关）+ 双端确定性解析 + T3 候选链复用；hostname 形式 server.address 与华为 APM 属性查询为契约登记边界 |
> | 7–9 诊断归属锚定工作负载（决策 7） | 部分实施（2026-12-13） | 步骤 7（P1-1 集群网络元数据/IP 分类）、步骤 8（P1-2 Pod IP 清单与 `workload_resolution`）、步骤 9 前半（P1-3 service.name↔工作负载绑定与自报名比对）已落地；数据库账号归属登记与候选（P1-7）已落地：migration 0103 `asset_db_account_attribution` + 内存阶段共现候选（哈希前）+ 确认/拒绝/登记 API；trace 扫描源端 k8sattributes 绑定锚定（别名退回）与目标端 RDS 域名 DNS 解析已落地；外部前置 E7/E8/E9/E13 未实测，如实登记于设计文档 |
>
> 关联：`docs/asset-dependency-candidate-discovery.md`（Slice 3）、`docs/asset-service-identity-discovery.md`（Slice 4/0073）、`docs/asset-service-identity-ai-automation.md`（Slice 5）、[adr-ai-diagnosis-engine-v2.md](adr-ai-diagnosis-engine-v2.md)。

## 0. 背景：自证闭环

目标是正确的：平台自动识别资源与依赖、补全 CMDB，AI 诊断时直接读取链路，不再靠猜。但只有当补进 CMDB 的信息**独立于** AI 要判断的问题时，CMDB 才增加信息量；否则只是把猜测洗成“事实”。

以生产告警中的 `jgcloud-usage` 为例，按当前代码路径（均已对照源码）：

```text
1. 客户端连接串写 application_name=jgcloud-usage          <- 唯一原始证据，客户端自报
2. 收录为服务身份候选
3. 第二证据：SigNoz 有同名 service.name，或云资源同名      <- 同属名称类证据，同样可自行声明
4. 两个模型读取同一份输入，均 accept                        <- 未引入新证据
5. 自动创建名为 jgcloud-usage 的应用与 service 资源
6. 依赖候选按“资源名精确匹配”定为 high                      <- 该资源正是第 5 步用同名创建的
7. 自动确认，写入 depends_on，origin=manual                <- 与人工确认不可区分
8. 告警归属到该应用；AI 读到“人工关系：jgcloud-usage 依赖该 RDS”
9. AI 输出“请 jgcloud-usage 负责团队排查”
```

九步之后，真实证据仍只有第 1 步的一个字符串。链路越完整，错误越像事实。

## 决策 1：证据按“能否被识别对象自行声明”分级

| 级别 | 名称 | 典型来源 | 可证明的内容 |
| --- | --- | --- | --- |
| T4 | 人工确认 | 拓扑页确认、运维显式登记并核实 | 权威事实 |
| T3 | 基础设施观测 | 云同步已验证字段（vpc/subnet/attached_to）、客户端 IP 精确命中 CMDB 实例私网 IP、trace 数据库 span 的 `server.address` | 连接或关系在网络/平台层面真实存在 |
| T2 | 名称互证 | 两个**不同声明渠道**的名称一致（如 PG `application_name` 与 OTel `service.name`） | 名称一致；不能证明网络来源 |
| T1 | 单源自报 | 仅 PG `application_name`、未验证身份登记（`unverified_service_names`） | 只是线索 |
| T0 | 模型推断 | 模型判定、双模型一致 | 不构成证据，只能作为排序与解释 |

规则：

- 名称类证据（T1/T2）只能互相印证，不能升级为 T3；CMDB 云资源同名匹配属于名称巧合，按 T2 计且需与其他渠道同时成立。
- 双模型一致只能降低模型随机误判，不能弥补输入证据不足，因此永远不提升证据级别。
- 由平台自动产物派生的证据不得再作为该产物的佐证（例如自动创建的资源名不得用于给依赖边定 high），否则即形成自证。

> **2026-12-19 澄清性补充（native-first W1 评审）**：上表以身份证据类型举例，对**关系边**场景 T1 的正式语义澄清为"线索级——单源自报、未证实推断或带间接证据但未达确定性证明的关系"（依赖候选自动化实践 `DependencyEdgeTrustLevel` 对无边级证据的候选即定 T1，与此一致）。AI 拓扑编织三档信任级（`adr-huawei-native-first-sync` §3.2）不设平行存储列，映射复用 `trust_level`：`verified→T3`、`inferred→T1`、`hypothesis→T0`；完整评审论证见 `docs/asset-dependency-candidate-discovery.md` §13。决策 5 的"模型判定只记 T0 附注"在编织体系下演进为：验证器管道命中确定性证据后升 T3 的边，写入依据是证据而非模型判定；未命中证据的编织边保持 T0/T1，消费门禁与决策 3 不变。

## 决策 2：CMDB 记录携带来源与可信级别

每条资源、应用别名、拓扑关系都必须能回答“谁、凭什么证据、在什么级别上写入”。建议字段（需新迁移，评审后实施）：

| 对象 | 字段 | 说明 |
| --- | --- | --- |
| `asset_resource_relation` | `origin` 扩展为 `manual` / `cloud_sync` / `ai_auto` / `inferred` | AI 自动判定通道写入的边不再使用 `manual` |
| | `trust_level` | T0–T4 |
| | `evidence_refs` | 支撑该边的证据 ID 列表（与候选表一致，最多 10 条） |
| | `decided_by` / `automation_batch_id` | 人工操作者或自动判定批次 |
| | `verified_at` | 最近一次达到当前级别的时间 |
| `asset_resource` | 沿用 0073 的 `verified/verification_source/verified_at`，补 `trust_level` | 与关系口径统一 |
| 应用别名 | 0073 已分 `observability_service_names`（已验证）与 `unverified_service_names`（未验证） | 保持；验证来源按决策 1 重新定级 |

存量 `origin=manual` 关系：能通过 `asset_service_identity_automation_batch.decision_payload.auto_created_relation_ids` 追溯到的，迁移为 `ai_auto`；其余保持 `manual`。

## 决策 3：消费方按级别使用 CMDB

| 消费方 | 使用规则 |
| --- | --- |
| 告警归属（`MatcherService`） | 只采用 ≥T3 的依赖边自动归属；T1/T2 边只能给出“候选归属”，告警详情显示“归属待确认”，不写入告警的权威应用字段 |
| AI 应用日志候选解析 | 可使用 T1+ 名称发起只读日志查询（查询本身是取证），但证据中记录候选名的级别 |
| AI 诊断上下文 | 每个资产、关系、别名都带 `trust_level` 进入模型输入；Prompt 规则：<T3 的归属只能表述为“未验证/待确认”，不得写“负责团队”“应用 X 导致” |
| 场景建议模板 | 引用实体时按级别生成措辞（如“`application_name` 自报为 xxx 的连接”） |
| 拓扑页 | 按级别区分边样式；AI 自动边可单独筛选与批量回滚 |

## 决策 4：采集时做精确网络身份关联

- 当前客户端地址在落库前被截断为 /24，最强的身份证据在源头丢失。
- 决策：在 `postgres_activity` 等采集器的**内存阶段**，用完整客户端 IP 与 CMDB 中同账号、同 VPC 实例的私网 IP 精确匹配；只持久化匹配结果（命中的资源业务 ID、匹配方式、匹配时间），完整 IP 仍不进入证据 payload、Prompt、日志或审计。
- 命中即形成 T3 证据：“该会话来自资源 R”。若 R 属于已登记业务应用，可直接支撑依赖候选；若 R 是云同步 ECS，可在服务身份登记时作为独立证据。
- 前提与边界：
  - ECS 私网 IP 目前只在 hybrid/native 同步增强时写入 `labels.private_ip`，`ces` 默认模式不具备；需把私网 IP 作为一等字段同步。
  - 容器经节点 SNAT 时只能定位到节点而非工作负载；K8s 同步落地前，容器场景最高定位到节点。
  - 跨 VPC、NAT、代理（如 PgBouncer）场景下客户端 IP 是中间层地址，需将代理识别为独立节点，不得直接归属。

## 决策 5：限定 AI 在 CMDB 补全中的角色

- 身份识别与依赖发现以确定性关联为主（决策 4 的 IP 关联、trace 拓扑、云字段派生）。
- AI 负责：歧义裁决（多个候选时排序并说明理由）、冲突解释、人工审核队列的优先级与摘要、登记表单预填。
- AI 判定结果只记录为 T0 附注，不单独作为写入依据。

## 决策 6：自动判定通道的门槛修正

- 自动确认依赖边需要**边级别**的独立证据（T3，如 IP 关联或 trace span），而不只是“服务名存在”；仅有名称类证据时保持 proposed。
- 自动建资产的“第二证据”按决策 1 定级：至少一条 T3，或两条不同渠道的 T2；单纯 CMDB 同名匹配不再单独满足门槛。
- 触发机制：首次过阈值触发后，若因第二证据缺失进入 `manual_required`，在第二证据源可用（如 SigNoz 账号新接入、服务清单扫描命中）时自动重判，不再只触发一次。
- 补齐自动判定设计 §5 承诺的自动降级：模型失败率、校验失败率、回滚率或人工推翻率超过阈值时自动降回“仅预填”阶段，并写审计。
- 批次记录中的 `policy.second_evidence` 改为记录实际命中的来源与级别。

## 决策 7：诊断归属锚定到工作负载，由平台自有观测串联（已采纳，2026-12-13）

- 背景：长事务告警复盘中，唯一可用的“应用”线索是会话 `application_name`（T1）；OTel `service.name` 同样由应用配置声明。决策 4 的 IP 精确匹配结果只喂依赖候选，未进入本次诊断归属与日志查询；容器场景缺少 Pod 级观测，最高只能定位到节点。
- 决策：
  - 诊断归属的身份锚点为**工作负载**（集群/命名空间/类型/名称），由“客户端 IP 分类 → Pod IP 时间版本清单 / CCE 节点 / ECS → 工作负载”串联得出；`application_name` 与 `service.name` 只用于检索与比对，比对结果（一致/不一致/无自报）作为平台事实输出。
  - Pod IP 时间版本清单来自 CCE Kubernetes API（经 API 网关、IAM 身份、集群级只读 RBAC，不读 secrets/configmaps），按 `pod_ip + sample_time ∈ [first_seen, last_seen]` 匹配，歧义不归属；无歧义命中计 T3。
  - `service.name` ↔ 工作负载绑定取自 otel-collector `k8sattributes` 生成的资源属性，计 T3；若属性由应用自行设置则计 T2。
  - 数据库账号归属登记由 DBA/运维核实后计 T4；平台只生成候选，不自动写入；共用账号不得用于区分工作负载。
  - 归属判断与应用日志/trace 定点查询优先消费 ≥T3 的工作负载解析结果；T1/T2 名称只能作为补充检索候选并在证据中标注级别（决策 3 不变）。
- 非目标澄清：Pod IP 与 ECS 私网 IP 同属基础设施资产属性，可按资产口径持久化；“不持久化完整客户端 IP、数据库用户名”约束的是**证据 payload、Prompt、日志与审计**。数据库账号归属登记（`asset_db_account_attribution`）存账号名属 CMDB 登记事实而非证据：账号名（非密钥标识，不存密码）只在采集内存阶段、哈希之前用于共现候选生成，离开 AI 模块的唯一通道是 CMDB 候选上报适配器；证据链路（snapshot payload/信封/模型输入）仍只保留 `user_hash`。人工登记/确认/拒绝走审计；共用账号（`is_shared`）不得用于区分工作负载。
- 设计与实施切片：[ai-diagnosis-evidence-completeness.md](ai-diagnosis-evidence-completeness.md) §5、§8、§12。

## 决策 8：AI 编织边的生命周期纠偏（已采纳，2026-12-19）

- 背景：[adr-huawei-native-first-sync.md](adr-huawei-native-first-sync.md) W 系列引入 AI 拓扑编织——模型提议的关系边按信任级分层入图（`origin=ai_weave`，verified→T3/inferred→T1/hypothesis→T0 映射见决策 1 澄清注记）。采纳的前提架构是"接受图里可能有错边，靠 decay+负样本统计持续纠偏"——本决策是该前提的机制化。
- 决策：
  - **重验证对称升降档**：生命周期 worker（`weave_lifecycle_enabled`，2026-12-22 起默认开启、前端可运行时关闭）周期性对全部编织边重跑与产出定级**同一验证器管道、同一证据口径**。证据增强则升档（hypothesis 获观测证据可升 verified——正确推断被擢升的正反馈）；证据减弱则**直接降到证据当前支撑的档位**而非逐级衰减——证据层（候选 proposed/expired 的数日宽限）已提供瞬态平滑，档位层逐级延迟只会推迟真相。重验只更新 `trust_level`/`evidence_refs`/`verified_at` 三个"当前真相"字段；`origin`/`confidence`/`reasoning_summary`/`ai_run_id` 产出时事实不可变。
  - **stale 端点不背书**是 decay 链的支点（W2 已就位）：资源删除→stale→验证器不再命中→边自然降档，消费门禁自动失效；stale 复活守卫自动解除。
  - **冲突让步**：同对反向 ≥T3 边（manual T4、云同步/精确证据 T3）存在即方向矛盾证伪——编织边让步降 T0，无论自身证据多强。T1/T2 低信任反向边不具裁决权；编织边互不为权威（同为模型推断，互相证伪会双双湮灭）。显示层同构：同三元组多边按 manual 持久化 > cloud_sync 查询期派生 > 其他持久化的权威序只渲染一条——verified 编织边与字段匹配派生同源同数据，不去重则双倍渲染同一事实。
  - **负样本统计复用解析负样本机制**（`asset_resolution_negative_sample` 扩展 `weave_edge` kind）：`weave_edge_conflict_yield`（权威反向证伪——最硬的幻觉信号）与 `weave_edge_evidence_lost`（证据失守降档）聚合计数。**只在真实换档时写**——稳态重复检测不重复计数，occurrence_count 保持"真实降档事件次数"语义可解读；升级不写（正反馈非质量信号）。注意 evidence_lost 含世界变化（资源删除）与模型错误两种成因，聚合解读归运维。
  - **回滚**：`POST /api/assets/topology/weave-runs/:run_id/rollback` 物理删除该批次产出全部编织边并在批次行留痕（`rolled_back_at/by`，migration 0121）。running 批次拒绝（FAILED_PRECONDITION）；重复回滚幂等且不重刷首次留痕——首次回滚才是有意义的审计事件。回滚不改变历史（批次记录/审计保留），只是消除当前图中的边。
- 边界：生命周期扫描上限 2000 边/轮如实登记（超限截断不做游标续传）；decay 不物理删除边——T0 边以纯推断形态留在图中（决策"接受错边"前提），清理由回滚承担；负样本统计是质量反馈信号，尚未接入自动降级闭环（决策 6 的降级机制针对服务身份通道，编织通道的阈值降级留待运营数据积累后决策）。

## 迁移顺序

| 步骤 | 内容 | 依赖 |
| --- | --- | --- |
| 1 | 文档与契约口径统一（已完成：现状偏差已登记） | — |
| 2 | 关系与资源增加 `origin` / `trust_level` / `evidence_refs` 等字段，存量 AI 自动边回填为 `ai_auto` | 新迁移 |
| 3 | 告警归属与 AI 上下文按级别消费（决策 3） | 步骤 2 |
| 4 | 自动判定门槛修正与重判、自动降级（决策 6） | 步骤 2 |
| 5 | 私网 IP 一等字段同步 + 采集时 IP 精确关联（决策 4） | 云同步改造 |
| 6 | trace `db.system` / `server.address` 依赖证据（Slice 3 §12 第 2 项） | SigNoz trace 属性扩展 |
| 7 | CCE 集群网络元数据 + 客户端 IP 分类 + hybrid 同步启用（决策 7） | 账号 `sync_mode: hybrid` |
| 8 | Pod IP 时间版本清单 + 诊断工作负载解析（决策 7） | CCE 集群级只读 RBAC |
| 9 | `service.name` ↔ 工作负载绑定；数据库账号归属登记与候选（决策 7） | SigNoz `k8sattributes`；步骤 8 |

## 非目标

- 不让模型直接写 CMDB 权威数据；
- 不以模糊匹配、相似度或大小写归一化合并身份；
- 不在证据 payload、Prompt、日志或审计中持久化完整客户端 IP、数据库用户名或 SQL 原文（资产属性与账号归属登记的口径见决策 7）；
- 不覆盖人工确认事实（T4 始终优先）。
