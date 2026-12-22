# 华为云原生 API 优先资产发现与 AI 拓扑编织架构决策记录 (ADR)

> 状态：**已定稿 v2，N1–N3、W1–W6 全部落地**（2026-12-18 起草并按用户评审意见修订，同日用户指示开工；2026-12-19 发现层反转三切片 + 编织基座三切片 + 消费端门禁 + 生命周期纠偏闭环完成；2026-12-19 W6 现场验收完成——203 live 真实编织 verified 11/11 全对、hypothesis 幻觉率 21.1% 未达质量目标，周期编织维持默认关闭，质量 backlog 见 §4.1）。决策来源：用户明确方向——"华为云上每一种资源都要独立获取，再引入 AI 的自动思考把这些关系编织成网络拓扑，否则永远凑不齐"。
> 已确认的用户决策：(1) `native` 扶正为新默认模式；(2) 先出设计文档评审后再动代码；(3) **AI 编织采用信任分层自治**——AI 持续自动编织、边按证据强度分级全部入图、下游按信任级消费；(4) 实施排期——发现层先行，AI 编织紧随，两者设计均在本文。
> v1→v2 修订要点：v1 把 AI 编织压为"候选提议+人工确认为主"的配角，违背用户原意；v2 改为 **AI 是拓扑编织的主力引擎，确定性规则从"生产者"降级为"验证器"**，安全性由消费端信任级门禁保证而非生成端压制。
> 本文修订 `docs/adr-huawei-ces-sync.md` 的决策 1/2（CES 资源分组为权威同步范围、`ces` 为默认模式），被修订部分以本文为准；未修订部分（租约/fencing、批量 upsert、审计、批次状态机等）继续有效。
> 关联文档：K8s 集群内盘点立项 `docs/adr-k8s-native-inventory.md`（已立项待实施）、信任分层 `docs/adr-cmdb-trust-provenance.md`、现行稳定契约 `ops/huawei-ces-sync-contract.md`。
> **2026-12-20 增补**：native 发现覆盖面已从本文设计基线的 16 类扩展为 29 类（新增 SFS Turbo/GaussDB 系列/DDS/CSS/DDM/MRS/VPN/DNS/CloudTable/ER/SMN），并修复 OBS ListBuckets 调用方式双 bug。本文 §1/§2 中的 16 类数字保留为决策时点事实；当前权威类型清单、EP 矩阵与边界以 `ops/huawei-ces-sync-contract.md` §5.1/§8.3/§12 为准。

## 0. 目标与非目标

**目标**：

1. 资产发现完整性不再依赖用户在 CES 控制台手工维护资源分组——账号下真实存在的资源，平台按服务逐一调原生 List API 直接盘点。
2. 权限缺失/查询失败**显式可见**（逐类型失败进批次摘要），而不是静默缺类。
3. 同步出的资源自带丰富 labels（私网 IP、VPC/子网、规格、CCE 网络元数据、节点/成员关系），无需第二阶段增强即可获得 hybrid 级别的数据质量。
4. **AI 作为主力引擎持续自动编织网络拓扑**——手写规则覆盖不全的关系由 AI 推理补齐，边按证据强度分级全部入图；这是与发现层反转并列的一级目标，设计见 §3。
5. 发现模型与厂商无关化：逐服务枚举是多云可移植模式，CES 资源分组是华为专有概念，不应再作为平台资产完整性的默认语义底座。

**非目标（本轮明确不做）**：

- 不删除 `ces`/`hybrid` 模式代码——它们保留为显式可选项，契约语义不变。
- 不改指标/告警链路——`QueryMetrics`、告警记录拉取、告警规则查询永远走 CES，与 `sync_mode` 无关，本次不涉及。
- 不做 K8s 集群内对象盘点——该范围属于已立项的 `adr-k8s-native-inventory.md`（K0–K5 切片），本文只在 §3.4 登记衔接关系。
- AI 编织的实现不在发现层切片（N 系列）内——按用户确认的排期，发现层先行落地，编织紧随其后作为第二批实施（W 系列切片，设计已在 §3 固化，不再另行立项评审）。
- 不引入第二家云厂商——native-first 的模式设计为可移植，但本轮只做华为云。

## 1. 现状事实（2026-12-18 源码核对）

| 事实 | 证据 |
| --- | --- |
| `sync_mode` 默认值为 `ces`；`native` 仅遍历 `legacyNativeResourceTypes = [ecs, cce, rds, elb]` 四类 | `observability/application/sync_mode_config.go`、`provider/huawei/adapter.go` |
| 原生 List 客户端实际已建 **16 类**：ecs/cce/rds/elb/evs/obs/nat/vpcep/cbr/vpc/eip/bandwidth/subnet/peering/dcs/dms，多数带 offset/marker 分页 | `provider/huawei/resource_dispatch.go`（`supportedCloudResourceTypes`） |
| `native` 路径已有逐类型治理骨架：单类失败记 `failed_scopes` 并跳过、成功类型（含 0 资源）计入 `SuccessfulTypes` 参与逐类型 stale、全局 `limit` + `remaining+1` 截断探测、全类失败才报错 | `adapter.go listAllResourcesNative` |
| CES-only labels（`namespace`/`dim_name`/`ces_status`/`ces_event_status`/`resource_group_*`/`tag.*`）仅 ces/hybrid 路径产出；native 路径不产出 | `huawei-ces-sync-backlog.md` 阶段 2 |
| hybrid 增强与 native 发现**复用同一批原生客户端**；CCE 增强已产出 `cluster_type/version/flavor/az/vpc_id/subnet_id` + 网络元数据 + `node_instance_ids` | `elb_cce_client.go`、`cce_network_labels.go`、`cce_nodes.go` |
| 企业项目过滤（`enterprise_project_id`）仅 CES 路径实现；原生客户端均未实现 EP 过滤 | `ces_resource_client.go`、`sync_mode_config.go` |
| 无原生客户端的类型：`sfs`（legacy SYS.SFS，统一 SDK 仅覆盖 sfsturbo 产品线）、`apm`（无匹配键）、`ces` 自身 | `huawei-ces-sync-backlog.md` 缺口 3 |
| 资产 upsert 唯一键为 `(integration_account_id, cloud_resource_type, cloud_resource_id, region)`；CCE 的 `ProviderRef` 在两条路径下都是 cluster uid，殊途同归可互相覆盖同一条资产行 | 迁移 0026、`mapCCECluster`/`mapCESResource` |
| labels 每次同步**整体覆盖**（不保留上一轮残留） | `updateCloudSync`，backlog 阶段 2 |
| Asset 层通用逐类型回退路径 `defaultCloudResourceTypes` 也是旧 4 类 | `asset/application/sync_service.go` |
| 指标查询/告警拉取/告警规则链路独立于 `sync_mode`，恒走 CES | `adapter.go QueryMetrics/PullAlarmRecords` |
| 前端账号表单支持 `ces/hybrid/native` 三选一；批次详情抽屉渲染 summary 全字段 | `web/src/views/integrations/components/HuaweiExtraConfigForm.vue`、`SyncBatchDetailDrawer.vue` |
| 2026-12-09 活体验收：hybrid 增强链跑通（enriched=1182），但 **CCE 因账号 CES 无 SYS.CCE 监控数据未产出**——正是本 ADR 要消除的结构性缺陷的实证 | `huawei-ces-sync-backlog.md` 缺口 3 活体验收更新 |

### 1.1 原决策前提已经变化

`adr-huawei-ces-sync` 决策 1/2 当年弃用 native 主路径的理由：(a) 实测"CES 总览 1614 个资源、平台只同步到几十个"；(b) 完整性取决于账号被授予多少服务的只读权限，"无法用单一权限口径保证数量完整"；(c) 大量类型没有原生客户端。

逐条复核：

- (a) 是**权限欠配**的症状，不是 native 模型的内在缺陷。当时缺的是失败可见性——调不通的类型静默消失。如今逐类型失败记录/批次摘要/_partial_ 语义已经建成，"少授权一个服务"会显式出现在 `failed_scopes`/`query_failed_types` 里，运维可见、可追责、可补齐授权。
- (b) "单一权限口径"目标本身值得重新审视：它把完整性外包给用户在 CES 控制台的**手工分组维护**——资源不进组就永远不可见，这才是真正的静默缺失，且无药可救（平台甚至不知道自己不知道什么）。两害相权，"权限缺失但显式可见"优于"分组缺失且不可见"。
- (c) 已不成立：16 类客户端已建且被 hybrid 增强路径生产性使用。

## 2. 决策

### 决策 1：`native` 扩展为全类型并扶正为默认模式

- `native` 路径的类型集合从旧 4 类扩展为 `supportedCloudResourceTypes` 全量 16 类；`legacyNativeResourceTypes` 退役。
- `huawei_cloud + auth_type=ak_sk` 且未显式配置 `sync_mode` 的账号，默认模式从 `ces` 翻转为 `native`。
- `ces`/`hybrid`/`native` 三模式全部保留、语义不变；依赖 CES 分组口径的存量账号可在升级前显式钉住 `sync_mode=ces`（见 §6 迁移步骤）。
- `auth_type=none` 的 fake 路径不变。

**动因**：见 §1.1；用户的全局只读授权场景下，native 模式的完整性强于任何 CES 分组口径，且不需要用户在云监控控制台做任何手工维护。

### 决策 2：逐类型完整性作为权威 stale 口径（沿用并加强现有机制）

native 模式下，类型 T 在 region R 权威（允许执行逐类型 stale）当且仅当：

1. T 的 List API 在 R 分页**完整拉取到底**（无错误、未触及预算截断）；
2. 该类型全部资源转换成功（无 mapper 丢弃）；
3. 该类型本轮无 upsert 失败。

否则保守保持 active。这与现行契约 §13.1 的逐类型门控完全同构，不是新机制，是把 native 路径提升到与 CES 相同的纪律标准。

**预算模型调整**：现状是所有类型共享一个全局 `max_resources` 预算，大类型会饿死小类型。改为**逐类型独立预算**（默认每类型每 region 2000 条，可配置，硬顶沿用 `MaxConfiguredResources` 量级另行评审），外加全局总量保险丝；被预算截断的类型显式标记 `max_resources_reached` 且不计入 `SuccessfulTypes`（与现行截断语义一致）。

**实施前置审计**（切片 N1）：逐客户端核对分页完整性——ECS/RDS/DCS/DMS/CBR/VPCEP 为 offset 分页、NAT/ELB/EIP 系为 marker 分页、OBS 为账号级单调用按 Location 过滤、CCE `ListClusters` 无分页参数（单调用全量，需核实响应无截断字段）；任何无法证明"拉到底"的客户端必须补截断探测或如实标记不完整。

### 决策 3：CES 在资产面的角色重定位为"可选观测增强"，不回流分组依赖

- 指标、告警记录、告警规则：不变，恒走 CES（与 sync_mode 无关的现状保持）。
- 资产发现：native 模式**不引入**任何 CES 资源分组依赖——不为补齐 sfs/apm 等无客户端类型而回流分组口径，这些类型如实登记为覆盖缺口（§4），有需要的账号钉 `hybrid` 模式。
- CES 观测增强（`ces_status`/告警状态/`tag.*` 写回 native 发现的资产 labels）列为独立后续切片（N4）：best-effort，失败只置 partial，**且按键值空间合并而非整体覆盖**，避免与 native labels 互相覆盖。该切片未落地前，native 模式资产不带 `ces_status`/`tag.*`，如实登记。

### 决策 4：base 即富化——hybrid 两阶段结构在 native 模式下自然消解

hybrid 之所以需要"CES 薄发现 + 原生 API 二次增强"，是因为 CES 返回的数据薄。native 模式下 base payload 就是原生 API 全量响应，`private_ip/flavor/vpc_id/az/subnet_id/cluster_type/container_network_mode/node_instance_ids/member_instance_ids` 等 labels 在发现阶段一次产出，无需第二阶段。直接收益：

- 同步延迟与 API 调用量下降（每资源少一轮 list）；
- 拓扑确定性派生（L0）所需的全部字段首轮即有，`routes_to`/`depends_on` 边不再需要等增强回写；
- 增强失败导致 partial 的一类故障面消失。

### 决策 5：AI 是拓扑编织的主力引擎，规则从"生产者"降级为"验证器"，安全靠消费端信任级门禁

用户方向"引入 AI 自动思考编织拓扑"按**原意**采纳：手写规则覆盖不全（"永远凑不齐"）是规则路线的结构性死结，AI 持续推理是补齐覆盖度的唯一途径。采纳的关键架构转折——**安全与覆盖度不是生成端的零和**：

- AI 持续运行、全量推理、**产出的边全部入图**，不在生成端设"人工确认才能入图"的闸；
- 每条边按证据强度自动分级（`verified`/`inferred`/`hypothesis`），信任级与证据引用随边持久化；
- **消费端按信任级门禁**：执行/自动化只消费 `verified`；诊断/根因可用 `verified+inferred`（展示出处）；拓扑可视化展示全部并区分渲染；
- 确定性规则不退场而是**改角色**：从边的生产者变为验证器——AI 提出的边若被确定性证据命中即升 `verified`；证据消失则沿信任级衰减（复用 `adr-cmdb-trust-provenance` 的 decay/负样本/回滚机制）。

设计全文见 §3。纪律底线不变：凭据不进 Prompt、AI 调用全审计、任何 AI 边可回滚；执行链路对非 verified 边的门禁**不可配置关闭**。

### 决策 6：与 K8s 原生盘点的边界

集群**内**对象（namespace/workload/service）盘点走已立项的 `adr-k8s-native-inventory.md`（kubeconfig 通道，K0–K5），不在本 ADR 范围。本 ADR 落地后，CCE 集群级资产（`cloud_sync` 来源）数据质量提升，恰好为 K5 切片"集群账号 ↔ CCE 集群资源关联"提供更好的锚点（`vpc_id`/`node_instance_ids` 等字段首轮即有）。

## 3. AI 拓扑编织引擎设计（W 系列切片的实施依据）

### §3.1 总体架构

```text
周期编织 worker（默认关闭，可手动触发）
  输入：全量资产+labels（native-first 后首轮即富）、既有边、证据源
  推理：AI 按批次推理资源间关系（依赖/归属/路由/部署位置）
  产出：边全部入图，按证据强度分级持久化

        AI 提出边 ──> 验证器管道 ──> 命中确定性证据？ ──是──> verified
                          │                            否
                          │              有间接证据？ ──是──> inferred
                          │                            否
                          └──────────────────────────────> hypothesis

  消费端门禁：
    执行/自动化     只消费 verified（不可配置关闭）
    诊断/根因       verified + inferred，展示出处与信任级
    拓扑可视化      全部，按信任级区分渲染（实线/虚线/浅色+角标）
```

### §3.2 信任级语义（精确口径）

| 信任级 | 定义 | 典型证据 | 可驱动 |
| --- | --- | --- | --- |
| `verified` | 有确定性/强证据支撑的关系 | 云字段精确匹配（IP/vpc/subnet/member/node id）、postgres 会话证据、trace 双端解析命中 | 执行、诊断、展示 |
| `inferred` | AI 推理+间接证据，未达确定性 | 命名规律、网段包含、指标时序相关性、同告警共现、端口可达性 | 诊断（带出处）、展示 |
| `hypothesis` | AI 纯推断，无独立证据 | 拓扑结构先验、类型搭配常识（如"service 后面通常有 database"） | 仅展示 |

既有 `origin=manual`（人工）与 `origin=cloud_sync`（确定性派生）边视同 verified 级且权威更高：AI 不得删除/反转这两类边，冲突时 AI 边让步并在 decay 中衰减。0072 起 AI 自动判定确认的服务身份边维持现状（`origin=manual` 语义见 `cloud-observability-contract` §5.5.8 已知偏差登记），不在本设计改动范围。

### §3.3 验证器管道（规则的"生产者→验证器"转型）

验证器是确定性证据检查器的有序管道，AI 提出的每条边依次过检：

1. **字段匹配验证器**：labels 中的 IP/vpc_id/subnet_id/node_instance_ids/member_instance_ids 等做精确匹配——native-first 让这些字段首轮即齐（决策 4），验证器命中率是直接受益面；
2. **会话证据验证器**：复用 `postgres_activity` 精确证据链（已有）；
3. **trace 证据验证器**：复用 SigNoz span 双端确定性解析（X5/P1-7 已有）；
4. **K8s 归属验证器**：K8s 盘点落地后（K 系列），workload→node→ECS→集群链衔接。

管道产出的是**升/降级依据而非边本身**：命中即升 `verified` 并记录证据引用；后续周期证据消失，按 `adr-cmdb-trust-provenance` 既有 decay/负样本统计机制降级。新增验证器 = 新增一个纯函数检查器，不动管道框架。

### §3.4 边模型与持久化

复用现有关系边表（`Origin/TrustLevel/EvidenceRefs` 已存在，见 K8s ADR §1 现状表），增量字段（如需迁移则独立评审）：`confidence`（0–1）、`trust_tier`（verified/inferred/hypothesis，区别于既有 TrustLevel 语义需对齐评审）、`reasoning_summary`（AI 推理摘要，≤200 字，供人审与 decay 解释）、`ai_run_id`（产出该边的编织批次）。`origin` 新增 `ai_weave`。实施前先核对现有 schema 能复用多少，禁止重复造一套边表。

### §3.5 数据治理与成本纪律

- 凭据、敏感 label（现有 `cesTagSensitiveKeyPattern` 同口径 key 过滤）、secret 类字段**不进 Prompt**；Prompt 只含资产类型/名称/脱敏 labels/证据摘要（**2026-12-19 W-fix-3 增补**：投影另含 `cloud_id` 与 `ambiguous_names` 歧义清单——cloud_id 非凭据且其值早已随 labels 引用进 prompt，属 grounding 补全而非泄漏面扩大）；
- 编织批次全审计（输入规模、模型、token 消耗、产出边数分级统计）；
- 分批推理+单批对象数上限+周期开关（默认关闭，手动触发先行），防止大清单下成本不可控；
- 推理输出必须结构化（边列表+证据引用+置信度），自由文本不落库；解析失败的批次如实记录为失败，不部分入库。

### §3.6 与 K8s 盘点的衔接

K 系列（kubeconfig 集群内盘点）落地后，其 `located_in`/`routes_to` 确定性边直接是 verified 层资产；AI 编织负责把 K8s workload 与云资源（CCE 集群/节点 ECS/ELB/RDS）之间的**跨层关系**织起来——这正是手写规则最覆盖不全、AI 价值最大的区域。

## 4. 覆盖缺口与如实边界

| 缺口 | 影响 | 处置 |
| --- | --- | --- |
| `sfs`（legacy）无原生客户端 | 钉 hybrid 才能发现；native 模式不覆盖 | 如实登记；sfsturbo 客户端另行评审 |
| `apm`/`ces` namespace 无原生盘点意义 | 同上 | 如实登记 |
| 原生客户端未实现企业项目过滤 | 按 EP 隔离视图的账号会失去该维度（EP 仍作为 label 携带，但不能作为查询过滤） | N2 如实登记；逐类型 EP 过滤能力矩阵列为 N4+ 后续 |
| 升级时未显式配置 `sync_mode` 的存量账号行为翻转 | 从 CES 分组口径切到 native 口径 | §6 迁移步骤：升级前钉住模式；release note 醒目标注 |
| 模式切换后 CES-only labels 消失 | `ces_status`/`tag.*`/`resource_group_*` 在 native 首轮同步后被整体覆盖掉 | 如实登记；**N4a 已落地**（2026-12-19）——`ces_overlay=true` opt-in 恢复通道，未开启时缺口保留；覆盖范围以 CES 资源组可见性为上界 |
| 16 类 × 多 region 的 API 调用量与限流 | 同步时长增加；华为 API 有频控 | N1 补 429 退避重试审计（CES 路径已有 `callCESWithRetry`，原生路径需对齐）；逐类型顺序执行+ region 并行度现状不变 |
| 无真实云账号全类型验收环境 | 除 ecs/cce/rds/elb 外的类型只有 fixture 验证 | 每个切片如实标注验证状态，live 验收清单见 §5 |
| AI 幻觉边入图 | hypothesis/inferred 边可能是错的 | 信任级与出处全程可见、执行门禁硬性隔离、decay+负样本统计持续纠偏、边可回滚；**接受"图里可能有错边"为前提**，靠分层消费控制爆炸半径，这是本设计的有意识取舍 |
| AI 编织成本与数据面 | 大清单下 token 消耗、Prompt 数据泄漏面 | §3.5 分批+上限+默认关闭+审计；凭据/敏感 label 不进 Prompt |
| AI 边与人工/确定性边冲突 | 语义矛盾（如 AI 说 A→B、人工说 B→A） | manual/cloud_sync 权威更高，AI 边让步衰减，冲突记录可审计 |

### §4.1 W6 验收暴露的质量 backlog（2026-12-19 登记，周期编织开启的前置修复项）

203 live 真实编织人审发现 hypothesis 档幻觉率 21.1%（8/38 可证伪错误），不满足质量目标。根因归类为三类，按修复优先级登记——**三项修复完成并复验前，周期编织维持默认关闭**（2026-12-19 复验后三项修复目标通过，但暴露关系类型/方向纪律缺陷，新增 W-fix-4 候选，周期编织仍维持默认关闭，见 §4.1.1；**2026-12-19 W-fix-4 已修复**——派生覆盖注入+pair 级权威覆盖强制+类型选择代数，待复验）：

| # | 根因 | 证据 | 修复方向 |
| --- | --- | --- | --- |
| W-fix-1 | **验证器缺口**——EVS `cloud_resource_id` 实为 `<ecs_cloud_id>-<device>` 后缀形式（云侧确定性挂载证据），但未进 `CloudRelationRules`（**已修复** 2026-12-19：label 规则表无法表达"源资源自身 ID 结构证据"，新增平行权威定义 `CloudIDPrefixRules` + `MatchCloudIDPrefix`——服务器 UUID 全前缀+`-` 边界+尾部非空，覆盖格式 A「<服务器ID>-<盘符>」与格式 B「<服务器ID>-volume-<卷ID>」；字段匹配验证器与查询期派生双消费方同表消费，生命周期重验管道自动继承——存量正确 T0 边在部署后下轮生命周期即升 T3，无需人工干预。评审裁定：①不加 reverse——`attached_to` 语义方向即 EVS→ECS，反向提议是语义颠倒不背书；②目标 ID <32 字符不匹配——短 ID 不具备结构证据的熵；③纯 UUID/纯卷名非复合形态静默跳过且不计 unresolved，不污染统计；④错配"阻止"是被动语义——错边拿不到证据维持 T0 随 decay 处理，无主动拒绝机制） | 人审 15 条"可证正确"中 8 条靠此前缀关系人工确认；补规则可将这批正确 T0 直升 T3，且错配会被规则拒绝而非静默入图 | 规则表补 EVS device 后缀挂载规则（含 reverse），验证器纯函数矩阵扩展——**落地偏差如实登记**：未加 reverse（语义方向评审结论，见左）；domain 矩阵 11 用例 + `MatchCloudIDPrefix` 边界 10 用例 + 派生层 2 场景全绿。**203 复验（2026-12-19，部署 `5dc58a36`）通过**：生命周期首轮审计 `scanned=49/upgraded=8/downgraded=0/conflict_yielded=0`，旧 run 的 T3 11→19、T0 38→30；8/8 正确复合 ID 边升 T3，7 条错配维持 T0；新 run 615 条 EVS→ECS verified 全前缀匹配 |
| W-fix-2 | **切批缺陷**——按资源 id 升序每 40 条切批，8 条错边的真实目标全部落在其他批；模型在批内找不到真目标时退而选批内相似目标，违反"证据不足宁可少报"（**已修复** 2026-12-19：①切批改**亲和遍历序切片**——分区内按确定性亲和信号建无向图，BFS 遍历序让连通簇相邻后按 batchSize 切片；三层信号：权重 3 云字段证据（CloudRelationRules/CloudIDPrefixRules 同表——验证器同源证据）、权重 2 观测证据候选对（证据对切散后会从两批 prompt 同时消失，同一缺陷类一并修复）、权重 1 名称家族连字符前缀链；②prompt 第 6 条强化为局部视图反替代目标语义+具体拒答反例。关键评审裁定：选**排序后定长切片**而非装箱——批数与利用率不变（成本纪律不动），分裂只发生在簇边缘；③如实登记**边界对齐残余**：定长切缝恰好落在关联对中间的概率为 1/batchSize（40 规模下关联对同批率约 97.5%），残余场景由 prompt 纪律兜底——两部分互为设计组合而非冗余 | 错例 3：真实 ECS `pvmom-ecs-s07qe` 存在但在批 41，EVS 在批 0；错例 4：真实 ECS `gf-ops-uxheh` 存在却选了批内 `gf-ops-8w9vc` | 切批改分区亲和分组（同 VPC/同节点/名称前缀聚类优先同批）；prompt 强化"批内无证据时必须少报"指令并补拒答样例——**落地扩展如实登记**：亲和信号超出 ADR 列举范围（补复合 ID 前缀与证据候选对——前者是 W-fix-1 同源证据、后者修复证据对跨批消失的同缺陷类泄漏）；验证：序邻接矩阵 4 信号+权重优先级+确定性、分区不变式（ceil 批数/不跨分区/全成员恰一次）、**W6 错例 3/4 复现回归**（45 资源 size 40 构造——id 升序必然分离的对端在亲和切批下同批）、prompt 纪律钉扎。**203 复验（2026-12-19，run `a7cf1cbf-d172-4807-ae7e-393496fea60d`）通过**：新 run 48 批（批数不变）、零 EVS→ECS T0/错配，615 条 EVS→ECS verified 全部目标为 ID 前缀持有者；旧 run 7 条错边保留 T0 未被升档 |
| W-fix-3 | **模型幻觉/grounding 不足**——同名实体误选 + reasoning 编造不存在的标签事实（**已修复** 2026-12-19：根因重定性——错例 2 本质是 **grounding 结构缺陷**而非纯模型能力：EIP labels 中 `bandwidth_id` 值模型可见，但投影不含任何资源的 `cloud_resource_id`，引用值→具体资源的映射信息被系统性扣留，模型被迫在信息不全下猜测并虚报置信度。修复三件套：①投影补 `cloud_id` 字段——数据治理评审：云资源 ID 非凭据，且其值早已随 labels 引用（vpc_id/bandwidth_id 等就是其他资源的云 id）进入 prompt，补全不扩大泄漏面只补齐关联能力，§3.5 投影枚举为最小化列举而非禁止；②`ambiguous_names` 歧义清单——分区（账号+Region）级统计同名资源，**裁剪前对全量批次计算**（歧义是世界事实非编织范围事实），批内唯一但分区同名仍警告（错例 2 精确形态）；③prompt 纪律 4b/4c——cloud_id 精确匹配优先于名称相似、同名资源无精确证据严禁按名猜测，rule 5 补"引用标签值/cloud_id 必须与输入一致，不得编造"） | 错例 2：EIP `bandwidth_id=a335d97f…` 指向一条同名带宽，DB 两条同名，模型按名称误选另一条（0.78 高置信）；错例 1：编造"同节点组"——EVS 节点标签 `8a962b47…` ≠ ECS `8a9636ba…` | prompt 注入"同名歧义实体清单"反 grounding；reasoning 引用标签须存在于输入投影的校验思路评审——**评审结论：不实现服务端校验**（裁决理由：ⓐ信任管道已上界损伤——验证器独立验证证据不读 reasoning，编造文本无法抬升档位，错边仍封顶 T0 随 decay 处置；ⓑ自由中文文本的引用提取误报面大——资源名本身形似随机hex如 `pvmom-ecs-prod-46d1k`，合法引用与编造难以机械区分；ⓒ收益仅为审计可读性而 reasoning 非信任输入；prompt 层禁令是比例相称措施）；同名实体场景是 W-fix-1 补规则后的主要残留风险。**验证矩阵**：歧义统计纯函数 5 场景（同分区/跨分区隔离/批内唯一分区同名/确定性升序/空名）+ 错例 2 复现回归（双同名带宽+EIP 标签，投影双 cloud_id+歧义清单同时到达）+ 管道级接线测试（batchSize=1 跨批同名 prompt 断言）+ 裁剪前统计语义钉扎 + prompt 纪律钉扎扩展；mock provider 升级 cloud_id 精确匹配作集成证明；成本影响：每资源 +约40字节投影 ≈ 单轮 +2~3% tokens，可接受。**203 复验（2026-12-19）目标命中通过**：新 run 210 条 EIP→bandwidth（153 T3 + 57 T0）全部 `bandwidth_id` 精确等于目标 `cloud_resource_id`，0 条按名错选；255 条 reasoning 全扫 UUID/IP 引用 0 条编造事实。新增残留：57 条写成 `depends_on`（应为 `attached_to`、与派生边并存），3 条 bandwidth→ECS 方向倒置，见 §4.1.1 |
| W-fix-4（复验新增候选） | **关系类型/方向纪律**——2026-12-19 复验新暴露：57 条 EIP→bandwidth 使用 `depends_on`（`bandwidth_id` 精确匹配目标、目标正确本应 `attached_to`，且与查询期派生 `attached_to` 并存渲染）；3 条 bandwidth→ECS `attached_to` 方向倒置（底层 ECS–EIP–bandwidth 链存在）（**已修复** 2026-12-19：根因重定性——类型错配不是孤立的 prompt 措辞问题，而是**派生覆盖对模型不可见**的结构性后果：复验 813/813 verified 全部与查询期派生同 triple，模型把产出预算消耗在复述确定性规则上，类型噪音是复述劳动的伴生品。修复拆两面：**4b 派生覆盖注入+pair 级权威覆盖强制**（架构面）——executeRun 一次性计算 `deriveCloudRelations` 派生覆盖，双消费：①注入 `existing_edges` 投影（origin=cloud_sync，同 triple 去重），模型看见确定性覆盖停止复述；②persist 层 pair 级强制——同 (source,target) 对已被权威覆盖（派生全部/manual/T3+持久化边，限四种可提议类型，contains 等结构归属维度豁免）时任何异型提议按 `already_present` 抑制不持久化，**服务端机械杀死冗余通道不依赖模型守纪律**；轮内 verified 持久化即扩展覆盖集（批内同对次序语义）。**4a 类型选择代数**（prompt 面）——rule 4d：labels 引用精确命中时类型由引用语义决定（vpc_id/subnet_id→located_in、bandwidth_id/attached_to→attached_to、member_instance_ids→routes_to、node_instance_ids→depends_on），source 恒为引用标签持有方；rule 3 扩展 pair 单一关系语义纪律+派生覆盖可见性声明） | 严格类型化边错误 60/255 = 23.5%（57 类型错配 + 3 方向倒置）；目标/事实层可证伪错误 0/255 = 0.0% | prompt 增补关系类型映射/方向纪律（或验证器归一化评审）并补拒答/类型样例后再复验——**评审裁定与落地偏差如实登记**：①**验证器归一化（改写类型）否决**——验证器只产证据不改写模型输出，且类型错配的 pair 按构造已被派生以正确类型覆盖，正确处置是抑制冗余而非改写收留；②**verified 计数语义永久迁移**——凡字段匹配可 verified 的边恒为派生副本（验证器与派生同表，W-fix-1 后的构造性事实），4b 后 verified 编织边只剩会话/trace 证据升档的真实增量路径，未来轮次 verified 计数趋零是**预期而非退化**，契约已登记；③`already_present` 语义扩展——不再仅指精确 triple 重提，归并为"权威图已覆盖该关系未持久化"的统一系统响应（精确重提/同对覆盖/轮内扩展三通道）；④方向倒置**不做**pair 覆盖（方向敏感的键设计）——倒置边属 prompt 纪律面，留 T0 随 decay 处置；⑤执行消费侧盘点结论：execution 模块零 TrustLevel 引用——执行门禁是设计预留非现役消费者，4b 不触动任何现役链路。验证矩阵：复验 57 案例回归（派生覆盖对异型提议抑制）+813 复述通道关闭钉扎+manual/T3 覆盖/T0 豁免/contains 豁免/方向倒置不覆盖 6 场景+批内同对次序+投影注入接线+投影去重（813 存量形态单条）+prompt 钉扎扩展；既有全链路测试重写为新三态语义（派生抑制/会话证据 verified/纯 hypothesis）；e2e 脚本断言形状级存活，verified 级 live 覆盖按设计转移至单测/集成矩阵（脚本头部注释如实登记）；**203 复验（2026-12-19，run `4e1e3ec4-be5b-4035-b90d-3e4390dd9733`）通过**：48/48 批 success、859,340 tokens（较 W6 -5.06%）、verified 0 / inferred 0 / hypothesis 11、already_present 1、dropped_invalid 0；verified=0 符合语义迁移预期，already_present 抑制通道实测触发；新 11 条全部 ECS→bandwidth `depends_on` 且均由唯一 EIP(private_ip+bandwidth_id) 链证明，严格类型化错误 0/11=0.0%（基线 23.5%）、无新增 EIP→bandwidth `depends_on` 或 bandwidth→ECS 倒置；按用户决策保留旧 run `a7cf1cbf`（57+3 旧噪音留待 decay） |

典型错例归档（人审原始记录，含 reasoning 要点）：

1. `EVS pvmom-ecs-prod-46d1k-volume-0000 → ECS pvmom-ecs-prod-6kf22`（T0，0.62）：真实目标 `pvmom-ecs-prod-46d1k` 存在且 cloud_id=EVS 前缀 `3093ef14…`，模型称"同节点组"但节点标签不符（W-fix-1/3 复合）。
2. `EIP 116.63.69.4 → bandwidth 28b7fdf8…`（T0，0.78）：同名带宽误选（W-fix-3）。
3. `EVS pvmom-ecs-s07qe-volume-0000 → ECS pvmom-ecs-psd6s`（T0，0.6）：真实目标在批 41、EVS 在批 0（W-fix-2 教科书案例）。
4. `PVC EVS pvc-658f76a0… → ECS gf-ops-8w9vc`（T0，0.55）：真实 ECS 为 `gf-ops-uxheh`（cloud_id=EVS 前缀 `5eda3d75…`）（W-fix-1/2 复合）。

正向结论同样如实登记：verified 档 11/11 全对证明**字段匹配验证器 pipeline 的升档判据本身可靠**——问题集中在"证据无法进批/规则未覆盖时模型自由发挥"的 hypothesis 档。W-fix-1/2 是把正确推断升入可信档、把残缺场景从模型手中收走的主要杠杆。

### §4.1.1 复验新基线（2026-12-19，203 live，部署 `5dc58a36`）

- **运行**：run `a7cf1cbf-d172-4807-ae7e-393496fea60d` success，deepseek/`deepseek-v4.1-flash`，1886 资源 48/48 批零失败零截断，**923,472 tokens / 约 19 分钟**（较 W6 905,171 **+2.02%**，符合投影增厚预期），dropped_invalid 2、conflict_yield 0、already_present 0。
- **分级与人审基线**：verified **813** / inferred **0** / hypothesis **255**；verified **813/813 = 100%** 独立确定性复核通过（EVS prefix 615 + EIP bandwidth_id 153 + ELB member_instance_ids 45），且 **813 条全部与查询期派生同 triple，显示层去重后不新增可见 verified 边**（模型在复述确定性规则）。hypothesis 255 全量人审：目标/事实层可证伪错误 **0/255 = 0.0%**（基线 21.1%）；确定性证据可证正确 187（EIP→ECS private_ip 177 + ECS→bandwidth 链 10）、合理推断未证实 11（RDS→RDS 4、DMS→DMS 2、ELB→ECS 1、ECS→RDS 1、bandwidth→ECS 3）、**严格类型化边错误 57（EIP→bandwidth 写成 `depends_on`）= 22.4%**（含方向倒置 3 条为 60/255 = 23.5%）。
- **专项**：EIP→bandwidth 全量 210 条 label/cloud_id 精确一致（0 错选，W-fix-3 达标）；新 run 无 EVS→ECS hypothesis/错目标（0，W-fix-2 达标）；reasoning 引用标签事实无编造（全量 255 扫描 0 命中）。
- **新发现（W-fix-4 候选）**：57 条 EIP→bandwidth 使用 `depends_on` 与查询期 `attached_to` 派生边并存渲染（同 source/target 两个类型，严格 typed-edge 错误）；3 条 bandwidth→ECS `attached_to` 方向倒置（底层 ECS–EIP–bandwidth 链存在）。两者均留 T0 未升档，需关系类型/方向纪律修复（prompt 映射表或验证器归一化评审）后再评估周期开启。
- **成本**：6h 周期（4 轮/日）≈3.69M tokens/日；默认 20 批上限约 384.8k/轮 ≈1.54M/日；货币单价取决于合同，平台侧无单价。
- **处置**：**周期编织维持默认关闭**；新增 W-fix-4 backlog；临时 `weave_enabled=true`/`weave_lifecycle_enabled=true`/`weave_lifecycle_interval_seconds=60`/`weave_max_batches_per_run=60` 已还原默认，`/readyz` ready（0121/0121），203 工作区 clean。

### §4.1.2 W-fix-4 复验新基线（2026-12-19，203 live，部署 `53bc0de`）

- **运行**：run `4e1e3ec4-be5b-4035-b90d-3e4390dd9733` success，deepseek/`deepseek-v4.1-flash`，1886 资源 48/48 批零失败零截断，**859,340 tokens / 约 13 分 39 秒**（较 W6 905,171 **-5.06%**；较 a7cf 923,472 -6.94%），verified **0** / inferred **0** / hypothesis **11**，dropped_invalid 0、conflict_yield 0、already_present **1**。
- **读数符合预期**：`verified=0` 为 verified 计数语义迁移后的正面证据（字段匹配可 verified 边恒为派生副本叠加 4b 派生覆盖注入，模型不再复述）；`already_present=1` 证明 pair 级权威覆盖抑制通道实际触发；无新增 EIP→bandwidth `depends_on`、无 bandwidth→ECS 方向倒置。
- **新增 11 条 hypothesis 全量核对**：全部为 ECS→bandwidth `depends_on`，与旧 run 无 pair/triple 重叠；每条均由唯一 EIP（`private_ip` 精确匹配 ECS + `bandwidth_id` 精确匹配带宽 `cloud_resource_id`）链证明，严格类型化错误 **0/11 = 0.0%**（基线 23.5%）。
- **新观察（验证器缺口候选，未立项，agent 复验分析增量）**：11 条 ECS→bandwidth 边的证据实为**确定性链式证据**（EIP `private_ip` 精确匹配 ECS + `bandwidth_id` 精确匹配带宽双命中、两跳联合），但现有验证器只覆盖单跳 label 引用，链式推断封顶 T0——多跳链式验证规则是潜在质量提升面（这批 T0 可升 T3），立项与否随周期编织评审一并决策。
- **边界**：按用户决策保留旧 run `a7cf1cbf` 不 rollback（旧 255 T0 与 813 redundant T3 仍在库，57+3 旧噪音留待 decay）；因此本轮新产出仅 11 条增量边（旧 T0 已在 `existing_edges` 投影中抑制复述）。203 当前 `ai_weave` 总数 1128（T3=832、T0=296：旧 W6 49 + a7cf 1068 + 本次 11）；临时 `weave_max_batches_per_run=60` 已还原默认，`/readyz` ready（0121/0121），203 工作区 clean。

### §4.1.3 第二层自动织网收口（2026-12-22，周期窗口轮转 + 链式证据验证器）

- **周期批次窗口轮转（migration 0125）**：解决 `max_batches_per_run` 截断时每轮只取确定性切批前缀、尾部批次永远得不到编织机会的问题——周期触发且截断时记录 `batch_offset`，下一轮从 `(batch_offset + completed + failed) % batch_count` 环形选取窗口；手动触发保持前缀且不推进周期游标，未截断轮次偏移归零。203 live 两连续周期批次实测 `offset=0 → 1`（`batch_count=49, completed=1, capped=48`，预算 1 批/轮），单轮成本上限不变而全量计划批次可轮转覆盖。
- **链式证据验证器**：`WeaveChainEvidenceValidator` 落位默认管道（字段匹配之后、会话/trace 之前）；ECS→bandwidth `depends_on` 经同账号同 Region 中间 EIP（`private_ip` 精确命中 ECS 私网 IP + `bandwidth_id` 精确命中带宽 `cloud_resource_id`）联合证明即 verified/T3，stale 端点/EIP 不背书。203 live 生命周期轮次将 12 条活跃 ECS→bandwidth 链式 T0 升 T3；同时因历史资源 stale，按契约撤回 692 条 T3 边的背书（`weave_edge_evidence_lost` 负样本），验证器未误伤非 stale 正确边。
- **后续处置（2026-12-22 用户确认）**：①旧批次清理按决策执行 rollback：`a7cf1cbf`（`edges_deleted=1068`）与 `6e4fd9c9`（`edges_deleted=49`）均回滚留痕并写 `rollback` 审计，保留最新 `4e1e3ec4` 的 11 条增量边；②203 常驻 `docker-compose.env.yml` 开启 `AIOPS_ASSET__WEAVE_ENABLED=true`（21600s/6h、`WEAVE_MAX_BATCHES_PER_RUN=20` 窗口轮转）与 `AIOPS_ASSET__WEAVE_LIFECYCLE_ENABLED=true`（3600s/1h），api 重启后两个 worker 启动日志确认、env 持久生效；③仓库默认 `configs/config.example.yaml` 仍保持默认 false（契约不变），203 dev 仓库 clean（HEAD `8eac501`），重启后 `/readyz` migration 子项因 repo clean 挂载回落显示 0121/0121，但运行镜像为 `0f1cfd4-layer2`、数据库 schema_migrations 已应用至 0125。

## 5. 切片计划

**第一批：发现层反转（N 系列）**

| 切片 | 内容 | 契约/文档 | 验证 |
| --- | --- | --- | --- |
| N0 | 本 ADR 评审定稿 | 本文 + `ops/huawei-ces-sync-contract.md` 增加"native-first 过渡"章节占位 | 文档评审 |
| N1 | 逐客户端分页/截断/重试审计与补齐；`ResourceClient` 返回结构改造为逐类型结果（含 complete/truncated 标记），不再扁平合并（**已落地** 2026-12-19：逐类型 `ListTypeResources` 接口 + 16 类客户端分页/截断/重试重写 + 共享退避核心） | 无 | 每客户端 fixture 分页测试（`resource_client_pagination_test.go`，httptest 注入） |
| N2 | native 全类型化：类型循环扩展、逐类型独立预算、stale 门控对齐 §13.1 标准、批次 summary 增加逐类型明细；`defaultCloudResourceTypes` 对齐（**已落地** 2026-12-19；`type_results` 持久化贯通在 N3 补齐——asset 层 scope DTO 转换曾丢字段） | 契约 §8.3/§13.1 修订 | 单测 + PG 集成测试；native 模式批次摘要形状测试 |
| N3 | 默认值翻转（`ParseSyncModeConfig`）+ 前端默认值/文案 + 迁移 runbook + README/验收清单更新（**已落地** 2026-12-19：解析器/新账号落库/前端表单翻转，`per_type_budget` 入校验白名单，`gap_remediation` 文案适配，真实账号对账脚本默认钉 ces） | 契约 §4/§5/§11/§15/§22 修订、`huawei-ces-sync-runbook.md` §7 增补 | 模式解析单测矩阵 + 全量 go test/vitest/web build；e2e 回归留 dev（本机 Docker 环境边界） |
| N4 | CES 观测增强（`ces_status`/告警/`tag.*` 按键值合并且不覆盖 native labels）+ 逐类型 EP 过滤能力矩阵。实施拆分为两子切片：**N4a 观测增强覆盖已落地** 2026-12-19：`ces_overlay` opt-in 开关（默认关闭——native-first 账号可能刻意无 CES 资源组读权限，默认开启会造成每轮无谓重试与失败噪音）；native 逐类型发现完成后追加一轮 CES 分组发现，白名单键空间（`ces_status`/`ces_event_status`/`resource_group_*`/`enterprise_project_id`/`tag.*`）fill-if-absent 合并，EP 碰撞以 native 为准、`namespace`/`dim_name` 不转移；EVS 复用 H1 别名键匹配代数（与 hybrid 方向对称、键对相同命中等价）；best-effort——覆盖失败只登记 `ces_overlay_error` 不污染 native 权威（`successful_types`/stale 语义不受影响）；观测三键逐 scope 透传批次 DTO。**覆盖范围上界如实登记**：合并可见性以 CES 资源组为限，不在任何被枚举组内的资源无法合并——决策 3 拒绝让"发现"依赖资源组，但观测增强的可见性天然继承该约束。**N4b 逐类型 EP 过滤矩阵已落地** 2026-12-19：`ListTypeResources` 接口 EP 穿线；9 类型服务端过滤（ELB 数组形态）+ rds/dcs 客户端过滤（预算按命中行计额、翻页按原始页推进如实登记）+ cce/subnet/peering/vpcep EP 透明登记 + obs 未实现登记；统一语义——EP 配置在所有原生列举路径一致生效，hybrid 增强通道不应用（详情查找非发现口径） | 契约 §10 新增章节 + §11 配置表 + §5.2 权限扩展 | `adapter_ces_overlay_test.go` 6 项（索引 first-wins/匹配键别名/合并纪律白名单/端到端/opt-in 钉扎/失败降级权威不污染）+ 配置解析矩阵 + 批次 DTO 透传测试；**203 live 已验收 2026-12-19**（部署 `44490bf8`）：N4a `ces_overlay_matched=1142`（命中率 66.94% active，组外不命中属预期）、EVS 别名键挂载态命中 80.5% live 实证、6607 键值增量全白名单零覆盖、stale 零波动、opt-in 三键不出现钉扎实证；N4b 主验收 EP `6035cceb-…`——eip/vpc/bandwidth 全为该 EP、rds/dcs 客户端过滤同口径、EP 透明类型零收缩、口径外 stale 属契约预期、清空还原与基线完全一致、无 EP 配置负路径零回归。**三个如实边界**（非缺陷）：①CES 覆盖×EP 过滤交互未定性——EP 期间 matched=0 无法区分"小 EP 资源本不在组"（合理）与"CES 分组查询×EP 参数交互缺陷"（该账号 hybrid 时代从未配 EP，组合从未 live 验证），跟进诊断留首个真实 EP 部署；②EVS 挂载态未命中 19.5% 属 H1/X14 已知 device label 完备率限制域；③ecs/evs/rds/dcs mapper 不产 EP label 使过滤逐条核对不可行——响应字段本携带 EP（RESP_YES），mapper 补 EP label 成有据小额 backlog 候选未立项 |

**N4b 侦查存档（2026-12-19，实施输入）**：逐类型 EP 过滤能力矩阵（ vendored SDK `huaweicloud-sdk-go-v3@v0.1.201` 实测，请求参数=服务端过滤能力，响应字段=客户端过滤能力）：

| 类型 | 服务端参数 | 响应 EP 字段 | 实施路径 |
| --- | --- | --- | --- |
| ecs / evs / elb / vpc / eip / bandwidth / nat / cbr / dms(kafka) | ✅ | ✅ | 服务端过滤（请求注入 `enterprise_project_id`，预算经济正确） |
| rds / dcs | ❌ | ✅ | 客户端过滤（mapper 补 EP label + 列后过滤；逐类型预算按过滤前原始行计额——语义如实登记） |
| cce / subnet / peering / vpcep | ❌ | ❌ | **EP 透明**：华为云 EP 模型不覆盖网络拓扑对象（VPC 本身有 EP 但子网/对等/终端节点无独立 EP），无过滤概念可言，如实登记非缺口 |
| obs | 独立 SDK | — | 桶为账号级全局资源，待实施时单独核实 EP 语义 |

关键设计事实：①过滤语义——`enterprise_project_id` 配置值 verbatim 透传（含 `all_granted_eps`），空值不传参（向后兼容现状）；②EP 透明类型仍须照常同步（拓扑 located_in 派生依赖 vpc/subnet），过滤只作用 EP 作用域类型；③`ListTypeResources` 接口需 EP 穿线（签名扩展），服务端过滤类型逐方法注入请求，rds/dcs 走客户端路径；④native mapper 当前仅 vpc/eip/bandwidth 产 EP label，客户端路径类型需补映射。

**第二批：AI 编织引擎（W 系列，紧随 N3 后启动，按用户确认排期）**

| 切片 | 内容 | 契约/文档 | 验证 |
| --- | --- | --- | --- |
| W1 | 边模型核对与迁移：核对现有 `Origin/TrustLevel/EvidenceRefs` schema 复用度，补 `confidence/trust_tier/reasoning_summary/ai_run_id`（增量迁移）（**已落地** 2026-12-19：migration 0119；评审关键结论——`trust_tier` **不新增平行列**，按 verified→T3/inferred→T1/hypothesis→T0 映射复用 `trust_level`，序关系与既有消费门禁同构；`confidence` 可空列区分非编织边与合法 0 值；`ai_run_id` 不复用 `automation_batch_id` 避免多态批次引用） | `asset-dependency-candidate-discovery.md` §13 评审结论、迁移契约 0119 行、cloud-obs 契约 §5.5、trust ADR 澄清注记 | PG 集成测试（`relation_repository_test.go` 编织字段往返/截断/T0 兜底——**环境债已清偿** 2026-12-19：203 独立 `aiops_test` 库实跑非 skip，含 W5 新增的 `TestWeaveRunRepositoryMarkRolledBack`/`TestResourceRelationRepositoryLifecycleMethods` 全 PASS）+ 迁移内容单测 + 服务层编织通道单测 |
| W2 | 验证器管道框架 + 字段匹配/会话/trace 三个验证器接入（复用既有证据链）（**已落地** 2026-12-19：domain 纯函数层 `weave_validation.go` 框架 + 三验证器；`CloudRelationRules` 规则表从 application 迁到 domain 共享——拓扑批量派生与单边验证同一权威定义。关键设计裁定：字段匹配只产 verified/none，同 VPC 邻接等无区分度弱信号刻意不计入 indirect 防档位通胀；会话验证器名称级证据（postgres_session_*）计 indirect——真实观测+名称归因正是 inferred 语义原型；stale 端点不背书，否则冻结快照/过期证据会让边无法随 decay 降级；验证器不读模型输出防自证） | 无 | 验证器纯函数单测矩阵（`weave_validation_test.go` 50+ 用例：管道聚合/multi-reverse 规则/跨账号区域边界/子串误匹配防护/候选状态机/错误装配防御） |
| W3 | 编织 worker：周期+手动触发、分批推理、结构化输出解析、分级持久化、审计、成本上限（**已落地** 2026-12-19：migration 0120 `asset_topology_weave_run` 批次审计实体；`TopologyWeaveService` 装配→分区切块→推理→解析→W2 管道定级→分级持久化全链路；手动触发 API 不随 config 门控（Q5：默认关闭仅指周期）。关键设计裁定：①两级失败语义——结构性解析失败整批不入库（ADR"不部分入库"），语义性非法（批外 id/自环/越界 confidence）单条丢弃计 dropped_invalid 量化幻觉噪声；②冲突判定走内存索引预检+DB 唯一索引竞态兜底双保险，ai_weave 重复提议不重写（原批次归属不变，重验证属 W5）；③只编织 cloud_sync active 资源按（账号,Region）分区——与验证器背书边界同构，跨切块关系不可发现如实登记；④`asset.weave_*` 五项配置承载成本纪律，batches_capped 是上限生效的可审计证据；⑤main.go 装配按 wire_* 模式迁出（同步服务装配一并提取——文件原已 799/800 贴顶）） | `ops/ai-contract.md` §10.32 编织章节（数据治理/成本纪律/输出纪律/审计口径/v1 范围登记）+ cloud-obs 契约 §5.5.6 端点表 + 迁移契约 0120 行 | fake LLM 全链路单测（`topology_weave_test.go` 9 场景：双档定级/解析失败原子性/让步与重复计数/幻觉丢弃/会话证据升级/成本上限/分区排除/并发守卫/无模型拒绝 + `topology_weave_prompt_test.go` 60+ 纯函数矩阵）+ HTTP handler 测试 + mock provider 编织场景动态边 + `scripts/e2e-topology-weave.ps1`（live 验证留 dev——本机 Docker 环境边界同 N3） |
| W4 | 消费端门禁：执行链路硬隔离非 verified、诊断读取 verified+inferred 带出处、拓扑页信任级区分渲染与筛选（**已落地** 2026-12-19。关键评审发现：①执行链路门禁**无需新代码**——matcher 归属 ≥T3 门槛在 trust ADR 决策 3 已硬编码落地且 Execution 模块本身不读拓扑边，拓扑影响执行的唯一链路是归属→runbook→执行目标，W4 补编织边四场景门禁矩阵测试钉扎（verified 驱动归属/inferred 仅候选/hypothesis 双通道排除/空级别兜底 T0）；②诊断链路存在**真实违规**——观测候选解析注释声称"T1+ 可用"但对 T0 无实际过滤，W3 后 hypothesis 边漏进日志查询候选（每候选真实消耗后端查询预算），已修为 T0 排除+`cmdb_dependency_hypothesis_excluded` limitation 如实登记、T0 不计"依赖存在"；③拓扑画布原 T0/T1/T2 统一红色虚线不区分档位，升级为三档区分渲染：verified 实线按 origin 着色（手工蓝/云派生青/AI 紫——出处可见）、inferred 琥珀虚线、hypothesis 灰细虚线低透明最弱渲染（Q6），单一"隐藏未验证"开关替换为镜像消费门禁的三档视角筛选（全部/诊断视角/执行视角——筛选器本身就是信任模型教学），纯函数抽 `topologyTrust.ts` 可测） | `ops/execution-contract.md` §3.8 拓扑信任门禁节 + `ops/ai-contract.md` limitation 登记 + cloud-obs 契约画布渲染段 dated 修订 + web API README | 门禁单测（matcher 4 场景 + 观测解析 2 场景）+ 前端 vitest `topologyTrust.spec.ts` 18 用例；全量 go test 零失败 + 前端 587/587 + vue-tsc/build 通过 |
| W5 | 生命周期：decay 接入既有 worker、负样本统计、冲突让步规则、回滚（**已落地** 2026-12-19：migration 0121 批次回滚标记列；`TopologyWeaveLifecycleService`+worker 证据重验升降档；`weave_edge` 负样本 kind 扩展复用解析负样本机制；反向权威冲突让步；`POST .../weave-runs/:run_id/rollback` 批次回滚。关键评审裁定：①**直接映射非逐级衰减**——每轮重验输出是当前证据强度的事实陈述，证据层（候选数日宽限）已提供瞬态平滑，档位层逐级延迟只会推迟真相；②**重验证对称升档**——hypothesis 获观测证据可升 verified，正确推断被擢升的正反馈使图自愈；③冲突权威按信任级而非 origin——≥T3 反向边即证伪（manual T4/精确证据 T3），T1/T2 不具裁决权，编织边互不为权威防双双湮灭；④负样本只在真实换档时写——occurrence 保持"真实降档事件"语义，稳态不重复计数；⑤回滚幂等不重刷首次留痕——首次回滚才是有意义的审计事件；⑥**评审新发现**：verified 编织边与字段匹配派生同源同数据（同规则表同输入）——显示层按 manual 持久化 > cloud_sync 派生 > 其他持久化权威序去重，否则拓扑双倍渲染同一事实；⑦回滚 UI 未建——编织批次管理前端面整体缺失，实验阶段运维经 API 操作，W6 现场验收后再定界面必要性） | trust ADR 决策 8 增补 + `ops/ai-contract.md` §10.32 生命周期小节 + cloud-obs 契约端点表/渲染去重段 + 迁移契约 0121 行 + web API README | decay/冲突单测（domain 决策矩阵 20+ 用例 + 服务全链路 11 场景：stale 衰减/证据升级/名称级 inferred/候选过期传导/人工反向让步/低信任不裁决/防互相湮灭/稳态不重复计数/空扫描/非编织边不触碰）+ 回滚服务 4 场景 + HTTP 端点全链路 + 显示层去重 3 场景；全量 go test 零失败 |
| W6 | live 验收：真实环境编织一轮，抽样人审边质量，登记准确率基线（**已验收** 2026-12-19，203 live，部署 `ea9e53c` migration 0121/0121）。**真实编织**：run `6e4fd9c9-3b9d-4f6a-8afc-bbf9882daa6d` success，deepseek/`deepseek-v4.1-flash`，1886 资源 48/48 批零失败零截断，产出 verified 11 / inferred 0 / hypothesis 38，dropped_invalid 0，**905,171 tokens / 约 26 分钟**。**准确率基线**（全量 49 条人审，超 ≥20 门槛）：verified **11/11 = 100%**（EVS attached_to 5 + EIP bandwidth_id 4 + ELB member_instance_ids 2，逐条 labels 精确匹配复核）；inferred 0 条 N/A；hypothesis 38 条——确定性证据可证正确 15、合理推断未证实 6、无法判定 9、**可证伪错误/幻觉 8 = 21.1%**（典型错例与根因见 §4.1）。**生命周期三路径 fixture 实测**：升档 T0→T1（名称级会话候选出现）、冲突让步 T3→T0（人工反向 T4 边）、stale 降档 T3→T0，负样本两 reason 各 1 条聚合、每换档轮恰一条 `weave_lifecycle` 汇总审计。**e2e 全绿**：`e2e-topology-weave.ps1` 含回滚段（`edges_deleted=49`、重复回滚幂等、拓扑清零）；批次计数不变式成立。**拓扑渲染人工检查全过**：三档视觉/视角筛选/信任级列/派生去重实机截图确认。**成本基线**：1886 资源单轮 ≈90.5 万 tokens，6h 周期（4 轮/日）≈ 3.62M tokens/日，默认 20 批上限 ≈1.51M tokens/日；货币单价取决于合同，平台侧无单价。**质量结论：T0 幻觉率 21.1% 不满足质量目标 → 周期编织维持默认关闭**，先修 §4.1 三项 backlog 再评估开启。**如实边界**：①真实账号仅 `cn-south-1` 单分区，跨分区 live 未以真实数据覆盖（由 e2e 双账号分区运行与 `partitionWeaveBatches` 单测背书）；②proposal-time 冲突让步未自然触发（库中无既有人工边，由单测 + W5 生命周期 fixture 让步背书）；③生命周期三路径以 fixture 注入验证（真实云资源不可删），fixture 已清理、2 条负样本与 3 条审计保留作 live 证据 | 验收清单 2.3.15/2.3.16/2.6.9 回填 + `documentation-review.md` 批次 W6 登记 | 203 live 全阶段验收记录（2026-12-19）：PG 集成测试实跑清偿环境债 + mock e2e 全绿 + 真实华为云编织一轮 + 全量人审 + 生命周期/渲染/回滚实机验证 |

依赖顺序：N0 → N1 → N2 → N3 →（W1 → W2 → W3 → W4 → W5 → W6）；N4 与 W 系列可并行排期。原 v1 的 N5/N6 已被新架构吸收——确定性派生扩展改由 W2 验证器框架承载，不再是独立切片。

## 6. 迁移与回退

**升级迁移步骤（写给发布 runbook）**：

1. 升级前：需要保留 CES 分组口径的账号，在 `extra_config` 显式写入 `"sync_mode": "ces"`（或 `hybrid`）。未写入的账号升级后将按 native 口径同步。
2. 升级后首轮 native 同步：同 `(type, cloud_resource_id, region)` 的资产行被 native 数据整体覆盖（labels 含原生字段、不再含 CES-only 字段）；CES 时代发现但 native 无客户端的类型（sfs 等）**不会**被误标 stale——它们不在 native 的 `SuccessfulTypes` 里，逐类型门控天然保守。
3. 观察首批次摘要的 `failed_scopes`/`query_failed_types`：哪个类型失败就补哪个服务的只读授权，这是 native-first 的核心运维范式。

**回退**：纯配置级——账号 `extra_config` 写回 `sync_mode=ces`/`hybrid` 即恢复原口径；无数据迁移、无不可逆操作。stale 门控在两条路径下都保守，切换过程不会产生误删（stale 本身也可被下一轮成功同步复活）。

**默认值翻转的替代方案（备查，不推荐）**：只对"新创建"账号默认 native、存量账号保持 ces——配置解析层无法区分"未设置"与"想要 ces"，需要迁移脚本显式回填，成本高于 runbook 通知，且本项目处于预发布阶段、存量部署即本环境，故不采用。

## 7. 契约改动清单（实施时逐项落实）

- `ops/huawei-ces-sync-contract.md`：§4 模式分层表修订（native 定位从"兼容旧模式"改为"默认完整性口径"）、§5 权限要求重写（逐服务只读清单成为主口径、CES 只读降级为增强/监控面）、§8.3 native 章节全量改写、§11 配置建议默认值修订、§13.1 补逐类型预算语义。
- `ops/cloud-observability-contract.md` §5.5：批次 summary 字段增减对齐。
- `docs/huawei-ces-sync-runbook.md`：增加升级迁移章节（§6 内容落地）。
- `docs/huawei-ces-sync-backlog.md`：缺口 3 关联条目更新。
- `README.md` 资产模块行、`docs/acceptance-checklist.md` 验收项同步。
- `web/src/api/README.md` 如 summary 字段有增减则同步。

## 8. 用户决策记录与待确认设计点

**已确认（2026-12-18 评审）**：

| # | 决策 | 结果 |
| --- | --- | --- |
| D1 | 发现模式切换 | `native` 扶正为新默认 |
| D2 | AI 编织自治程度 | **信任分层**：AI 持续自动编织、边全部入图分三级、执行只消费 verified、诊断可用 inferred |
| D3 | 实施排期 | 发现层先行（N 系列），编织紧随（W 系列），两者设计均在本文档固化 |

**待确认（未确认前按推荐默认推进）**：

| # | 问题 | 推荐默认 |
| --- | --- | --- |
| Q1 | 逐类型预算默认值 | 每类型每 region 2000 条，全局保险丝 20000/region；可配置 |
| Q2 | 默认值翻转时机 | 随 N3 同版本直接翻转 + runbook 醒目通告（不采用"仅新账号"替代方案，见 §6 末） |
| Q3 | sfs/apm 等无客户端类型 | 如实登记缺口，不回流 CES 分组补丁；需要者钉 hybrid |
| Q4 | CES 观测增强（N4）排期 | 建议随 W 系列并行排期，不阻塞发现层闭环 |
| Q5 | 编织 worker 默认周期 | 默认关闭，手动触发先行；稳定后再开周期（建议 6h，与资产同步错峰） |
| Q6 | hypothesis 边是否在拓扑页默认展示 | 默认展示但最弱渲染+可一键隐藏；让用户能直观感受 AI 编织覆盖面是核心诉求 |
