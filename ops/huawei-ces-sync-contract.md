# 华为云 CES 资源同步稳定契约

> 本文档定义华为云 CES 资源分组同步的稳定接口、状态机、权限与运维契约（WHAT）。本次 CES 同步相关 Go 代码注释中的 `§X` 引用指向本文档对应章节；非 CES 同步注释（如资产仓储分页）请使用完整引用指明所属文档，避免误跳。若与设计背景或 backlog 文档冲突，以本文档为准。
>
> 相关文档：
> - 架构决策（WHY）：[../docs/adr-huawei-ces-sync.md](../docs/adr-huawei-ces-sync.md)
> - 发布升级步骤：[../docs/huawei-ces-sync-runbook.md](../docs/huawei-ces-sync-runbook.md)
> - 已知缺口与待办：[../docs/huawei-ces-sync-backlog.md](../docs/huawei-ces-sync-backlog.md)
> - 迁移契约：[migration-contract.md](migration-contract.md)
> - 可观测总契约：[cloud-observability-contract.md](cloud-observability-contract.md)

## §3 最小心智模型

主流程：**先发现，再入库，再增强，再 stale，最后 finalize。**

对应到系统里就是：

1. **发现**：从 CES 资源分组拿到本轮应该同步的资源清单。
2. **入库**：把可识别资源写入 `asset_resource`，形成基础事实。
3. **增强**：在 `hybrid` 模式下，用原生云服务 API 补充详情 labels。
4. **stale**：把本轮不再属于权威范围、且没有失败/截断风险的旧资源标记为 `stale`。
5. **finalize**：写完批次终态、计数、审计与可观测摘要。

### §3.1 常见状态解释表

### §3.2 快速理解版

主流程：**先发现，再入库，再增强，再 stale，最后 finalize。**

1. **发现**：从 CES 资源分组拿到本轮应该同步的资源清单。
2. **入库**：把可识别资源写入 `asset_resource`，形成基础事实。
3. **增强**：在 `hybrid` 模式下，用原生云服务 API 补充详情 labels。
4. **stale**：把本轮不再属于权威范围、且没有失败/截断风险的旧资源标记为 `stale`。
5. **finalize**：写完批次终态、计数、审计与可观测摘要。

### §3.3 开发实现版

代码注释中的 `§X` 引用只应指向**主契约中的稳定章节**，不要再引用索引页、历史拆分页或会频繁重排的临时附录。

建议代码中优先使用以下稳定章节：

- §3 最小心智模型
- §4 产品分层与同步模式
- §5 权限要求
- §6 华为 CES API 路径
- §8 同步流程
- §9 CES 资源到平台资源的映射
- §11 配置建议
- §13 错误处理
- §14 审计与日志
- §15 前端对接契约
- §18 风险与注意事项
- §21 已知增强缺口

章节编号尽量保持稳定，新增内容优先追加到末尾或预留区间，避免未来注释漂移。

- 新增稳定规则优先放入既有稳定章节，不要插入会打散引用的中间编号。
- 历史章节、迁移说明、待办和索引页都不应作为 `§X` 注释入口。
- 如果某个规则必须单独引用，优先新增稳定锚点，而不是重用旧的临时编号。

### §3.4 运维 / 前端版

运维与前端更适合直接读稳定摘要，不需要追所有实现细节：

- 配置：见 §11
- 终态与审计：见 §14
- 批次展示：见 §15.3
- 风险与已知缺口：见 §18、§21

### §3.5 summary 字段分层

`summary` 只按四类理解：展示、对账、门控、诊断。新增字段先归类，再决定是否进入主契约正文。

- 展示字段：`sync_mode`、`resource_group_name`、`resource_group_id`、`projects`、`regions`、`summary.scopes[]`
- 对账字段：`raw_fetched_count`、`mapped_count`、`unique_discovered_count`、`persisted_count`、`duplicate_count`、`persist_failed_count`、`discovered_count`、`enriched_count`、`enrichment_failed_count`、`resource_group_count`、`dimension_group_count`、`ces_total`
- 门控字段：`max_resources_reached`、`product_names_empty`、`query_failed_types`、`conversion_failed_types`、`enrichment_failed_types`、`enrichment_stage_error`、`writeback_failed_count`、`scope_incomplete`、`group_coverage_mismatches`
- 诊断字段：`failed_scopes`、`partial_reason`、`partial_reasons`、`enrichment_warnings`、`config_mode_fallback`

约束：

- 对账字段用于验收、测试和批次归档，不应由前端重新计算同义字段。
- 门控字段用于决定是否允许 stale / finalize / partial 判定，不能把 message 当作协议字段再解析一遍。
- 诊断字段用于排障，不作为业务判断的唯一来源。
- 展示字段仅用于 UI 说明和检索辅助，不能承载新的业务语义。
- `partial`、`stale`、`fallback whitelist` 的判定必须由实现层单点产生，前端 / 审计 / 报表只消费结果，不允许复算。
- `partial` 的单点来源优先级：`failed_scopes` / `enrichment_failed_types` / `enrichment_stage_error` / `writeback_failed_count` / `product_names_empty` / `config_mode_fallback`，禁止仅凭 `message` 推导。
- `stale` 的单点来源是权威发现路径的成功集合与租约校验结果，禁止用 `native` / `fake` / `generic` / fallback whitelist 的输出反向标记。
- `max_resources` 只表示 raw row budget，不是 unique 资源数上限。

### §3.6 状态机

```text
running
  ├─ 基础发现成功且无 required failure → success
  ├─ 基础发现成功，但部分 scope / 增强 / 回写失败 → partial
  ├─ 前置失败 / 鉴权失败 / 租约丢失 / 上下文取消 → failed
  └─ 兜底白名单 / max_resources / 其他退化信号 → 至少 partial
```

| 状态 | 一句话解释 | 典型含义 |
| --- | --- | --- |
| `running` | 同步正在进行中 | 任务已创建，后台还在跑，可能在续租 |
| `success` | 基础发现完成且没有必须失败的增强 | 资源入库完成，结果可视为当前口径 |
| `partial` | 基础结果已落地，但有部分 scope / 增强 / 回写失败 | 需要看 `failed_scopes`、`enrichment_failed_types`、`enrichment_warnings` |
| `failed` | 本批次未能完成或无法保证结果可信 | 通常是前置校验、鉴权、租约、上下文取消等问题 |

### §3.6 稳定引用与防漂移规则

代码注释中的 `§X` 引用只应指向**主契约中的稳定章节**，不要再引用索引页、历史拆分页或会频繁重排的临时附录。

建议代码中优先使用以下稳定章节：

- §3 最小心智模型
- §4 产品分层与同步模式
- §5 权限要求
- §6 华为 CES API 路径
- §8 同步流程
- §9 CES 资源到平台资源的映射
- §11 配置建议
- §13 错误处理
- §14 审计与日志
- §15 前端对接契约
- §18 风险与注意事项
- §21 已知增强缺口

章节编号尽量保持稳定，新增内容优先追加到末尾或预留区间，避免未来注释漂移。

- 新增稳定规则优先放入既有稳定章节，不要插入会打散引用的中间编号。
- 历史章节、迁移说明、待办和索引页都不应作为 `§X` 注释入口。
- 如果某个规则必须单独引用，优先新增稳定锚点，而不是重用旧的临时编号。

## §4 产品分层与同步模式

三层能力：

| 层级 | 同步模式 | 目标 | 权限 | 结果 |
| --- | --- | --- | --- | --- |
| P0/P1 | `native` | 原生 API 逐类型全量发现 29 类资源，base 即富化（私网 IP/规格/VPC 等首轮即有） | 逐服务只读清单（§5.1） | 逐类型完整权威，数量与云侧一致 |
| P0/P1 可选 | `ces` | 指定资源分组下看到多少，平台同步多少 | `CES ReadOnlyAccess` | 资源数量与指定分组一致 |
| P2 | `hybrid` | 先按指定资源分组发现，再用原生云服务 API 补详情 | CES 只读 + 按需云服务只读 | 补充 IP、规格、VPC 等 |
| P3 | `native`/`hybrid` + topology/inspection | 结合原生 API、CES、日志、链路做拓扑、巡检 | 按能力逐项授权 | 拓扑、配置巡检、根因候选 |

同步模式定义：

| 模式 | 定位 | 行为 | 是否推荐 |
| --- | --- | --- | --- |
| `native` | 默认模式（native-first，见 `docs/adr-huawei-native-first-sync.md` 决策 1） | 逐类型调用 29 类原生云服务 List API 全量发现，分页拉到底、逐类型独立预算（`per_type_budget`，默认 2000/类型/region）+ 全局保险丝（`max_resources`）；base payload 即原生全量响应，无需二次增强；截断/部分失败类型如实登记 `type_results` 且不做反向 stale | 推荐，P0/P1 默认 |
| `ces` | 分组口径可选模式 | 只依赖 CES 资源分组/资源列表发现指定分组下资源，不调用 ECS/RDS/ELB/EVS/VPC 等原生 List API 作为入库前置条件 | 仅授予 CES 只读权限或需分组口径对账时显式钉住 |
| `hybrid` | 增强模式 | 先执行 `ces` 指定分组发现并入库，再对已发现资源按类型调用原生 API 增强详情；**任一增强失败都将批次统一标记为 `partial`**，但不影响基础资源入库 | 分组口径 + 详情增强时显式钉住 |

> AI 诊断身份链（`docs/adr-cmdb-trust-provenance.md` 决策 7）依赖 ECS（含 CCE 节点）私网 IP 入库：native 模式 base 即含私网 IP，无需额外配置；`ces` 模式 CES 是指标面不含私网 IP，需升级 `hybrid` 或 `native`；`hybrid` 模式下节点 ECS 必须位于所选 CES 资源分组 scope 内，否则采集时 IP 关联无法命中。
>
> **CCE 集群网络元数据（2026-12-11，证据完备性 P1-1）**：`ListClusters` 响应里已携带的 spec 在资源映射时写入集群资源 labels（无额外 API 调用、无新表，随同步整体覆盖）：`cce_category`（CCE/Turbo）、`container_network_mode`（`overlay_l2`/`vpc-router`/`eni`）、`container_cidrs`（容器网段，逗号分隔，≤20 个，优先 `cidrs`、退化到已废弃的 `cidr`）、`eni_subnet_ids`（Turbo 容器网卡子网 ID）、`eni_subnet_cidrs`（仅官方标注“废弃中”的 `eniSubnetCIDR` 存在时记录；Turbo 子网 CIDR 需 VPC 子网查询才完整，未接入，ENI 模式的精确归属依赖 P1-2 的 Pod IP 清单）；与既有 `vpc_id/subnet_id/node_instance_ids/node_fetch_incomplete` 同级。**本切片之前同步的集群资源没有这些 labels，需要重新同步一次后才可用于分类**（缺失时诊断记缺口码 `cce_network_metadata_missing`）。AI 诊断按这些 labels 把会话客户端 IP 分类为 `pod_ip/node_ip/ecs_ip/unknown`（`internal/ai/evidence/client_ip_classification.go`）：命中容器/ENI 网段为 Pod IP，命中 CCE 节点 ECS 私网 IP 为节点 IP（`overlay_l2` 模式附带 `overlay_snat_node_only`——容器隧道网络访问集群外地址通常经节点源地址转换，来源只能到节点级；是否实际转换需按集群实测，前置 E7，**本分类只按网络模式做提示、未实测**），其余 ECS 私网 IP 为 ECS IP。多个集群的网段同时命中（隧道网络网段可重叠）时标 ambiguous，不选择集群。

默认策略：

```text
huawei_cloud + auth_type=ak_sk:
  default sync_mode = native（native-first N3 翻转，2026-12-18 起；
    存量依赖 CES 分组口径的账号需在 extra_config 显式钉住 sync_mode=ces/hybrid，
    迁移步骤见 docs/huawei-ces-sync-runbook.md 升级迁移章节）

huawei_cloud + auth_type=none:
  fake provider, only for CI/E2E

huawei_cloud + auth_type=agency:
  first phase unsupported; later reuse ces/hybrid/native semantics
```

## §5 权限要求

### §5.1 native 主口径权限（默认模式）

native-first（ADR 决策 1）后，默认 `native` 模式的资产发现**不依赖任何 CES 权限**，主口径是按服务授予只读权限——覆盖哪些服务就枚举哪些类型，未授权类型如实记入批次 `type_results`（`query_failed`）与 `type_attention`，不阻塞其他类型：

```text
ECS ReadOnlyAccess       # ecs
CCE ReadOnlyAccess       # cce
RDS ReadOnlyAccess       # rds
ELB ReadOnlyAccess       # elb
EVS ReadOnlyAccess       # evs
VPC ReadOnlyAccess       # vpc / subnet / peering / eip / bandwidth
DCS ReadOnlyAccess       # dcs
DMS ReadOnlyAccess       # dms（kafka + rocketmq 双子服务独立容错）
OBS ReadOnlyAccess       # obs（账号级 ListBuckets 按 Location 过滤）
NAT ReadOnlyAccess       # nat
VPCEP ReadOnlyAccess     # vpcep
CBR ReadOnlyAccess       # cbr
SFS Turbo ReadOnlyAccess # sfsturbo
GaussDB ReadOnlyAccess   # gaussdb_mysql / gaussdb_opengauss
GeminiDB ReadOnlyAccess  # gaussdb_nosql
DDS ReadOnlyAccess       # dds
CSS ReadOnlyAccess       # css
DDM ReadOnlyAccess       # ddm
MRS ReadOnlyAccess       # mrs
VPN ReadOnlyAccess       # vpn（vpn.gateway + vpn.connection 子查询）
DNS ReadOnlyAccess       # dns（public/private zone 子查询）
CloudTable ReadOnlyAccess # cloudtable
ER ReadOnlyAccess        # er
SMN ReadOnlyAccess       # smn
```

以上新增服务行表达只读能力口径；华为 IAM 系统策略的精确名称/细粒度 action 以当前 IAM 控制台与官方文档为准。运维范式：首轮同步后观察批次摘要的 `query_failed_types`/`type_attention`，**哪个类型失败就补哪个服务的只读授权**，下一轮自动补齐。无原生客户端的类型（`sfs`/`apm`）属覆盖缺口，授权也无法枚举，见 `docs/huawei-ces-sync-backlog.md` 缺口 3。

### §5.2 CES 口径权限（ces/hybrid 模式与监控面）

以下两类场景仍需 CES 只读权限（`CES ReadOnlyAccess` 表示平台侧所需的 CES 只读能力口径；实际授权时按华为云 IAM / 细粒度授权体系选择对应策略，如 `CES ReadOnlyAccessPolicy` / `CESServiceReadOnlyPolicy`，以官方说明为准：<https://support.huaweicloud.com/intl/en-us/productdesc-ces/ces_07_0009.html>）：

1. **资产发现钉住 `ces`/`hybrid` 的账号、或 native 模式开启 `ces_overlay` 的账号**：读取资源分组、分组下资源列表；`hybrid` 的详情增强另需 §5.1 对应服务只读权限（增强不是入库前置条件，缺失时仍能用 CES 返回的 namespace、dimension、resource_name 同步基础资产）。
2. **指标/告警/告警规则监控面**：恒走 CES，与 sync_mode 无关——即使纯 native 账号，需要指标与告警能力时仍应授予 CES 只读。

### §5.3 多项目与多区域

华为云 `project_id` 通常与区域相关。平台账号模型处理：

- 单区域账号：现有 `project_id` + `regions[0]` 即可。
- 多区域账号：通过 `region_projects` 表达 `region -> project_id` 映射。
- 企业项目：CES 资源分组支持 `enterprise_project_id` / `all_granted_eps`。

`region_projects` 已落地（放入 `extra_config` JSON，无需 DB 迁移）。`SyncModeConfig` 新增 `RegionProjects` 字段与 `ResolveProjectID(region, fallback)` 方法；`adapter.go` 在 `queryMetricsCES`/`listResourcesReal`/`listAllResourcesReal` 三处均按当前 region 解析 project_id，未命中回落 `Account.ProjectID`，保证旧的单 project_id 账号零行为变化。解析阶段过滤空 region/project_id、大小写不敏感去重。

资源组同样支持按 region 解析：`RegionProject` 可选填 `resource_group_id` / `resource_group_name`，`SyncModeConfig` 提供 `ResolveResourceGroupID(region)` / `ResolveResourceGroupName(region)`，`listAllResourcesCES` 按当前 region 选用对应资源组，未命中或对应项为空时回落全局 `ResourceGroupID` / `ResourceGroupName`。资源组是 project 作用域的，多区域账号需为每个 region 指定对应 `resource_group_id`。

**多区域正确性收口（2026-12-21）**：

1. **`region_projects` 后端校验**：创建/更新时校验映射 `region` 必须属于账号生效区域集合（大小写不敏感）；悬空映射拒绝写入。区域集合或 provider 变更而未显式更新 `extra_config` 时，按新生效区域对存量配置再校验——移除区域后残留的悬空映射在此被拦截，操作者须在同一请求内一致更新 `regions` 与 `extra_config`。
2. **`project_id_source` 摘要暴露**：`summary.scopes[]` 每 scope 携带 `project_id_source`（`explicit`=region_projects 命中 / `fallback`=回落账号顶层 project_id）。多区域账号缺失映射时 fallback 通常意味着跨 project 查不到资源，必须在摘要显式可见；成功 scope（adapter 产出）与失败 scope（planned 补齐）口径一致。
3. **DNS public zone canonical region**：见 §8.3 扩展类型口径。
4. **区域移除资产生命周期**：批次 finalize 阶段把 `region` 不在账号当前配置集合内的 active 云同步行统一标 stale（lease 保护 + `last_synced_at < batch.StartedAt` 防交错，与逐 scope stale 同一姿势）。配置事实独立于扫描成败，不因部分 region 失败而跳过；`regions` 为空时保守不动作（无法区分"全部移除"与配置异常）。移除区域后该区域资产不再永久残留 active，无需数据迁移——下一轮同步自愈。
5. **连接探测逐 region**：AKSK 探测逐个配置 region 用 `region_projects` 解析后的 project_id 独立执行 CES ListMetrics 只读探测；agency 探测逐 region IAM endpoint 执行 assume_agency 换 token。聚合规则：全部区域通过 → `ok`，部分通过 → `degraded`，全部失败 → `failed`；多区域或失败场景逐区域明细编码进 `message`（`region: outcome` 分号分隔，脱敏）；单区域保持旧消息形状（成功 `ok`，失败为脱敏详情）。`iam_endpoint` 显式覆盖时只探测该端点。
6. **账号级数据权限多区域语义**：AI 证据采集、告警账号绑定、观测证据查看三处账号级授权与资产同步同一参照——`owner_team` 与账号每个 region 逐一校验，任一 region 越权即拒绝（证据/告警按账号整体扇出，部分命中即放行会越出用户数据范围）。`ListCloudResourcesForAgent` 保证授权范围与查询过滤严格一致：指定 `region` 时只校验该区域并按其过滤（部分区域用户的逃生口）；未指定时逐一校验账号全部配置区域、任一越权即 403，并把查询显式收敛到账号配置区域集合——已移除区域的残留行不会随无过滤查询返回。


## §6 华为 CES API 路径

Go SDK 中可用的 CES v2 资源分组相关接口：

```text
ListResourceGroups
  GET /v2/{project_id}/resource-groups

ShowResourceGroup
  GET /v2/{project_id}/resource-groups/{group_id}

ListResourceGroupsServicesResources
  GET /v2/{project_id}/resource-groups/{group_id}/services/{service}/resources
```

核心字段：

- `ListResourceGroupsResponse.count`
- `resource_groups[].group_id`
- `resource_groups[].group_name`
- `resource_groups[].resource_statistics.total`
- `ShowResourceGroupResponse.product_names`
- `ListResourceGroupsServicesResourcesResponse.count`
- `resources[].resource_name`
- `resources[].dimensions[]`
- `resources[].status`
- `resources[].event_status`
- `resources[].enterprise_project_id`
- `resources[].tags`

`product_names` 格式示例：

```text
SYS.ECS,instance_id;SYS.EVS,disk_name;SYS.RDS,rds_cluster_id
```

解析为 `{ service, dim_name }` 对，再按 `service + dim_name` 查询该资源组下资源列表。

## §7.2 Asset Sync 专用分页端口

当前 `AssetDiscoveryPort.ListResources` 经 `QueryService.normalizeAssetQuery`，`limit` 最大 500，适合前端或 Agent 工具的交互查询，不适合全量同步。

Asset Sync 使用专用内部端口，不受 `limit <= 500` 限制。端口分两层：

- 观测层 `CloudFullSyncPort`（`internal/observability/application`）：provider 侧全量同步端口，`ListAllResources` 返回资源列表与同步摘要；华为云 adapter 实现该端口。
- 资产层 `CloudDiscoveryPort`（`internal/asset/application`）：asset SyncService 依赖的发现端口，含 `ListResources`（交互式）与 `ListAllResources`（全量），由 `DiscoveryAdapter` 适配观测层 QueryService。

要求：

- 不受 `limit <= 500` 限制。
- 内部按 CES API 分页读取。
- 仍要有 `max_resources` 防护，默认建议 20,000，避免异常配置导致无限扫描。该上限按 region 独立计额，多区域账号实际可同步 `区域数 × max_resources`。
- 返回同步摘要，写入 batch message 或扩展字段。

## §8 同步流程

### §8.1 `ces` 分组口径同步流程

```text
POST /api/assets/sync
  -> Auth + app:assets:write
  -> SyncService.TriggerSync
  -> Resolve integration account
  -> sync_mode = ces
  -> Resolve AK/SK
  -> for each region/project:
       1. 创建或加载 cloud application
       2. 调用 CES ListResourceGroups
       3. 选择目标资源组
       4. 调用 ShowResourceGroup
       5. 解析 product_names
       6. 对每个 service/dim_name 调用 ListResourceGroupsServicesResources
       7. 分页收集资源
       8. map CES resource -> CloudResource
       9. upsert asset_resource
      10. 对成功 scope 执行 stale 标记
  -> 更新 asset_sync_batch
  -> 写审计
```

### §8.2 `hybrid` 增强同步流程

`hybrid` 严格拆分为两阶段，保证「增强失败不影响基础入库」：

```text
POST /api/assets/sync
  阶段一（发现 + 基础落库）：
    -> provider ListAllResources (sync_mode=hybrid) 仅走 CES 资源分组全量发现
    -> 返回基础资源（只含 CES labels）与 discovery summary
    -> SyncService 按 chunk upsert 基础资源（UpsertCloudSyncBatchWithLease，带租约）
  阶段二（增强 + 带租约回写，仅基础 upsert 成功后）：
    -> SyncService 调用 CloudEnrichmentPort.EnrichAllResources
    -> provider 按 cloud_resource_type 分组，对已授权类型调用原生 API 补充详情
    -> 按 ProviderRef 匹配原生资源，合并 labels（不覆盖已有 CES label）
    -> 返回增强 summary 与实际合并了 label 的资源子集（Enriched）
    -> SyncService 将 Enriched 转为 CloudSyncLabelPatch，通过 PatchCloudSyncLabelsBatchWithLease 带租约回写
       （只更新本轮已 upsert 的 active 资源 labels 列，不影响 created/updated 计数）
    -> enrichment 失败：记录 warning + EnrichmentFailedTypes，不回滚 CES 资源入库
    -> batch message 写入 enrichment summary
```

`hybrid` 的成功标准是 CES 基础资源完整入库；原生 API 增强只影响详情丰富度，不影响资源发现完整性。增强失败分两类：

| 分类 | 触发条件 | 影响 | scope 命名 |
| --- | --- | --- | --- |
| **required enrichment failure** | 整个类型原生 API 调用失败、增强阶段致命错误（端口不可用等）、label 回写失败 | 批次终态 `partial`，记入 `enrichment_failed_types` | 大类名（`dms`、`ecs` 等） |
| **best-effort warning** | DMS 单一子服务失败、VPC `subnet_count` 统计失败 | 不影响批次状态，记入 `enrichment_warnings` | 细粒度（`dms.kafka`、`dms.rocketmq`、`vpc.subnet_count`） |

`success` 仅表示基础发现完整且无 required enrichment failure。`enrichment_warnings` 非空时批次仍可为 `success`，表示增强数据部分缺失但不影响资源发现完整性。增强阶段整体失败或 label 回写失败只置 `partial` 并分别记录 `EnrichmentStageError` / `WritebackFailedCount`，不递增 `EnrichmentFailedCount`（保持 `enrichment_failed_count == len(enrichment_failed_types)` 不变式），不影响基础计数与 stale 门控；租约丢失属于致命错误，立即中止整批同步。

**装配错误防护**：`sync_mode=hybrid` 但 `CloudEnrichmentPort` 未注入（装配遗漏）时，SyncService 不静默成功，而是将批次置 `partial` 并在 `enrichment_stage_error` 记录 `hybrid enrichment port not injected (assembly error)`；基础资源仍按阶段一结果入库，不回滚，不递增 `EnrichmentFailedCount`（与增强阶段失败一致，保持 `enrichment_failed_count == len(enrichment_failed_types)` 不变式）。非 hybrid 模式（`ces`/`native`/`fake`）下端口未注入仍静默跳过增强。

不变式：`enrichment_failed_count == len(enrichment_failed_types)`；`enrichment_warnings` 独立于 `enrichment_failed_types`，不参与 partial 判定。

增强内部按子服务/可选字段独立处理：

- **DMS**：Kafka 与 RocketMQ 是独立子服务，任一失败不阻断另一个；单个子服务失败记为 best-effort warning（scope `dms.kafka` 或 `dms.rocketmq`），两者都失败才记为 required enrichment failure（scope `dms`，进 `enrichment_failed_types`）。部分成功时返回已收集结果。
- **VPC**：`subnet_count` 为可选增强；子网统计失败时 VPC 仍正常返回，仅缺少 `subnet_count` label，记为 best-effort warning（scope `vpc.subnet_count`），不影响批次状态。

**批次 X9–X16 活体验收补登（2026-12-09，六轮实测校准事实）**：

- `QueryService.EnrichAllResources` 必须将解析出的账号快照回填 `q.Account`——增强端口签名携带 q 而非 pctx，adapter 凭快照解析凭证/项目/区域（X9 修复前增强确定性必败）。
- EVS 匹配键：`/dev/` 前缀归一化是真实命中前提（EVS API device=`/dev/vda` vs CES disk_name=`服务器ID-vda`）；双键（格式 A/B）+归一化经实测覆盖全部真实数据，dev=0/y（device 缺失）假设已证伪不做补救。
- 诊断日志字段：`huawei hybrid enrichment stats` 对 EVS 未命中带 `server_present_count/server_absent_count` 全量分箱与 `present_samples`（含 dev=x/y）；OBS 错误带 `error_type/error_text`（非 ObsError 形态兜底）与 `obs_status/obs_code/obs_message`（双态 errors.As）。
- 实测基线（cn-south-1 账号）：enriched≈1182、EVS 命中 84%、ELB routes_to 拓扑边产出；OBS 因华为服务端 500 InternalError 稳定 failed（平台语义正确，外部依赖）；CCE 取决于账号 CES 是否有 SYS.CCE 监控数据。

### §8.3 `native` 全类型同步流程（native-first N2 重写）

`native` 模式按原生 API 逐类型独立枚举，不依赖任何 CES 资源分组：

```text
sync_mode=native
  -> 逐类型调用原生 List API（29 类全集）
  -> 逐类型独立预算 + 全局总量保险丝
  -> 逐类型 complete 判定执行 upsert/stale
```

**类型循环**：`listAllResourcesNative` 遍历全部 29 类（`ecs/cce/rds/elb/evs/vpc/dcs/dms/eip/bandwidth/subnet/peering/obs/nat/vpcep/cbr/sfsturbo/gaussdb_mysql/gaussdb_nosql/gaussdb_opengauss/dds/css/ddm/mrs/vpn/dns/cloudtable/er/smn`），逐类型独立枚举互不影响。单类 List API 失败（权限欠配、服务未开通等）记入 `failed_scopes` 与 `query_failed_types` **显式可见**并跳过，不影响其他类型；全部类型均无产出且无成功类型时才返回错误。权限欠配不再是静默缺类——运维可直接从批次摘要看到并补齐授权。

**预算模型**（ADR 决策 2，Q1）：

- **逐类型独立预算** `per_type_budget`：每类型每 region 默认 2000 条（可配置，硬顶 20000）。大类型不再饿死小类型——任一类型超预算只截断该类型，其余类型照常完整枚举。
- **全局总量保险丝** `max_resources`：单 region 全部类型合计原始行上限，默认 20000（沿用既有配置项与默认值）。按实际产出计额（0 资源类型不耗保险丝）；保险丝耗尽后剩余类型本轮不再扫描，逐类型明细登记 `not_scanned`。

**逐类型完整性判定**：每类型分页拉取后按 NativeTypeResult 判定三态——

| 状态 | 含义 | 资源入库 | 参与逐类型 stale |
| --- | --- | --- | --- |
| `complete` | 分页拉到底、无子服务失败、未触及预算 | 是 | **是**（计入 `successful_types`） |
| `truncated` | 触及逐类型预算或被保险丝压缩截断 | 是（裁剪后） | 否（云端可能仍有更多资源） |
| `partial` | 部分子服务/子查询失败（如 `dms.kafka`、`vpn.gateway`、`dns.private` 失败但另一子查询成功） | 是（已枚举部分） | 否（枚举不完整） |
| `query_failed` | List API 失败 | 无 | 否 |
| `not_scanned` | 全局保险丝耗尽未扫描 | 无 | 否（本轮状态未知） |

**逐类型明细**：全部 29 类的状态与裁剪后发现数登记 `summary.type_results`（含 `not_scanned`），批次 message 以 `type_attention=type:status,...` 列出非 complete 类型。`truncated`/`partial` 类型资源有效可入库，但均不计入 `successful_types`。

**与 CES 路径的关系**：`native` 不承诺与任何 CES 资源分组数量一致，不做资源组维度对账。base payload 即原生 API 全量响应，`private_ip/flavor/vpc_id/az/member_instance_ids/node_instance_ids` 等 labels 在发现阶段一次产出，无需 hybrid 式第二阶段增强（ADR 决策 4）。EVS/VPC/DCS/DMS 等类型的详情增强仅 `hybrid` 模式需要。

**扩展类型关键口径（2026-12-20）**：

- `obs`：`ListBuckets` 不发送 `MaxKeys`（用户真机实测华为侧对 `max-keys=100` 稳定 500），必须发送 `QueryLocation=true`；个别桶 Location 仍为空时逐桶 `GetBucketLocation` 兜底，再按桶归属 region 过滤。
- `sfsturbo`/`gaussdb_mysql`/`gaussdb_nosql`/`gaussdb_opengauss`/`dds`/`css`/`ddm`/`cloudtable` 的 List 请求无 EP 参数，按响应 EP 字段客户端过滤；`mrs`/`vpn`/`dns`/`er`/`smn` 按请求参数服务端过滤，矩阵见 §12。
- `css` 分页 offset 是从 1 开始的位置值，首页必须省略 offset（`offset=0` 会被服务端拒绝）；`mrs` 的 `pageSize/currentPage` 为字符串且资产清单固定 `clusterState=existing`，不采集已删除/历史集群。
- `sfsturbo` **不携带 `limit` 请求参数**（2026-12-20 live 实证）：文档声明 `limit` 取值 0~2000、缺省 1000，但真实账号网关对显式 `limit=1000` 稳定返回 `APIGW.0106 Invalid query parameter: limit, too large`（HTTP 400）；不传 `limit` 时接口正常（用户真机探针已验证）。因此请求省略 `limit`（服务端按缺省页大小返回），首页同时省略 `offset`（与已验证探针形状一致）；翻页终止改用响应 `count` 总数 + 空页双保险，不依赖短页判定。
- `vpn` 合并 VPN 网关与连接两类对象，warning scope 分别为 `vpn.gateway`/`vpn.connection`；`dns` 合并公网与内网 zone，warning scope 分别为 `dns.public`/`dns.private`。
- DNS public zone 是华为云账号级全局资源（任意区域 endpoint 返回同一集合）。**多区域收口已落地（2026-12-21）**：仅在规范区域入账——规范区域取账号配置区域按字典序（大小写不敏感）最小者，与配置顺序无关、跨批次稳定；非规范区域的 dns 扫描整体跳过公网子查询（含 API 调用本身），只扫描区域属性的内网 zone。跳过不算子查询失败，不污染各区域 dns 类型 complete 语义（stale 门控权威不受影响）。已实现侧效果：修复前已入库的多 region 副本，在下一轮同步中因不再出现在非规范区域扫描结果内而被逐类型 stale 门控自动标 stale，无需数据迁移。adhoc 单区域扫描（扫描区域不在账号配置区域集合内）保持全量历史行为。注意：内网 zone 按区域入账基于"内网 zone 是区域属性资源（VPC 关联）"的语义判定，未经真实双区域账号实证，列入双区域 live 验证观察项。

**覆盖缺口如实登记**（ADR 决策 3/§4）：`sfs`（legacy SYS.SFS；`sfsturbo` 已作为独立产品线接入，legacy SFS 仍无统一 SDK 客户端）与 `apm`（无匹配键，且 cn-south-1 实测 endpoint/API 可用性未确认）无原生客户端，native 模式不枚举这两类，需要者显式钉 `hybrid`。native 首轮同步后，CES-only labels（`ces_status`/`ces_event_status`/`tag.*`/`resource_group_id`/`resource_group_name`/`enterprise_project_id`）默认不再出现在资产 labels 中——N4a 已落地：`ces_overlay=true` 可按键值空间合并恢复（§10），未开启时缺口如实保留；`namespace`/`dim_name` 由原生映射产出（非 CES 维度）。CES 时代发现的 sfs/apm 旧资产**不会**被误标 stale：它们不在 native 类型集合内，逐类型门控天然保守。

### §8.4 资源组选择策略

同步范围限定为“指定 CES 资源分组下资源”。**不提供“选择 total 最大的资源组”这类静默回退**——单个业务分组不是全量，静默当成全量会造成资产缺失与误标 stale。

选择顺序：

1. 如果请求或账号配置指定 `resource_group_id`，使用该分组（仍经 `ShowResourceGroup` 校验存在）。
2. 如果指定 `resource_group_name`（且不是默认候选名），按名称精确匹配（大小写不敏感）。**任何名称未命中均直接失败**，不回退到其他分组。
3. 未指定 `resource_group_name`，或指定的名称本身是默认候选名（`全部资源` / `All resources` / `All Resources`）时，依次尝试默认候选名精确匹配。
4. 默认候选名均未命中时进入**聚合口径**：按该 project/region 下**全部资源组的并集**发现资源，`resource_group_selection=all_groups`。

**关于默认候选名**：CES 不存在系统内置的“全部资源”分组，用户通常按业务线自建分组（生产ecs / EVS生产 / ELB生产 / obs生产 / 大数据 / …）。因此默认候选名表达的是“**全量意图**”，而不是“必须存在一个叫这个名字的分组”：

- 候选名精确命中某个真实分组时，按单组口径处理（`resource_group_selection=default_name`）。
- 候选名未命中时，**进入聚合口径**（`resource_group_selection=all_groups`），而不是直接失败。硬失败会让除自建同名分组外的账号全部无法全量同步，与前端“留空 = 全部资源”的占位语义冲突。

**聚合口径语义**：

| 项 | 口径 |
| --- | --- |
| 资源范围 | 该 project/region 下全部 CES 资源组的并集 |
| `product_names` | 逐组解析（各组 `product_names` 不同，不能只解析一次） |
| `resource_level` | 逐组解析：product 级按 `product_names` 构造 (组, 产品+维度) 工作项；dimension 级按服务枚举构造 (组, 服务) 工作项（见 §8.5.1） |
| 资源去重 | 跨组按唯一键 `(cloud_resource_type, cloud_resource_id, region)` 去重，同一资源命中多组只入库一次 |
| `max_resources` | 原始行预算在**全部资源组之间共享**，不因组数增加而放大（见 §11） |
| `resource_group_id` | 空（无单一分组），`resource_group_name` 固定为 `全部资源` |
| `resource_group_count` | 本轮实际覆盖的资源组数量（含 dimension 级） |
| `dimension_group_count` | 本轮覆盖的 dimension 级资源组数量（顶层 summary 为各 scope 求和）；存在 dimension 组时 message 追加 `dimension_groups=<N>` |
| 单组失败 | 该组跳过并记入 `failed_scopes`，其余组继续；`scope_incomplete=true` |
| dimension 组对账不符 | 组声明 total 大于实际拉取数且差值不可解释 → `scope_incomplete=true` + `group_coverage_mismatch=<组名>`（见 §8.5.1） |
| 全部组不可解析 | 批次失败，返回 `no CES resource group could be resolved in region ...` |

**聚合口径的 stale 门控**：并集并非 CES 的权威全量口径（资源可能未归入任何分组），因此：

- 禁止区域级反向 stale，只对“本 region 查询成功且未失败”的类型逐类型标记（按 region 精确判定）；dimension 组某服务完整查询成功（未失败、未截断）后，对应类型计入 `SuccessfulTypes` 参与逐类型 stale，失败/截断类型按 §13.1 剔除；
- `Summary.ResourceLevel` 仅当**全部组均为 product 级且零跳过**时为 `product`；含 dimension 组或有组跳过时不为 `product`；
- `scope_incomplete=true`（有资源组被跳过、层级未知或 dimension 组对账不符）→ 该 region **禁止任何 stale 标记**，未覆盖资源可能仍存在于云端，误标 stale 会造成资产“消失”。

**错误可操作性**：未命中错误除保留 `no CES resource group matched` 前缀外，还必须带上本次尝试的口径与云端实际存在的资源组，便于运维判断是“名称写错”还是“该 project/region 下没有资源组”：

| 场景 | 错误内容 |
| --- | --- |
| 指定 `resource_group_id` 未命中 | `no CES resource group matched (specified_id="rg-xxx"); available groups: 名称(rg-yyy), ...` |
| 指定 `resource_group_name` 未命中 | `no CES resource group matched (specified_name="名称"); available groups: ...` |
| 该 project/region 无任何资源组 | `no CES resource group matched (no groups listed); no resource group exists in this project/region; create one in the CES console or set resource_group_id explicitly` |
| 聚合口径下所有资源组都不可解析 | `no CES resource group could be resolved in region cn-south-1: ...` |

约束：

- `available groups` 最多列出 10 个（名称 + ID），超出部分以 `(+N more)` 折叠，避免批次 `message` 过长。
- 只输出资源组名称与 ID，**不含任何凭据或资源明细**。
- 生产环境推荐显式填写 `resource_group_id`，以获得确定的同步范围与可用的反向 stale 语义。
- 批次 `message` 在聚合口径下额外输出 `resource_groups=<数量>`，便于确认本轮实际扫了几个分组；存在 dimension 组时追加 `dimension_groups=<N>`，dimension 组对账不符时追加 `group_coverage_mismatch=<组名,...>`。

### §8.5 product_names 解析

`ShowResourceGroupResponse.product_names` 解析规则：

```text
SYS.ECS,instance_id;SYS.EVS,disk_name
```

转为：

```json
[
  { "service": "SYS.ECS", "dim_name": "instance_id" },
  { "service": "SYS.EVS", "dim_name": "disk_name" }
]
```

要求：

- 去重。
- 忽略空项。
- service 统一保留大写原值用于 CES 查询。
- CES `product_names` 单项只含单个首层维度名称（`服务命名空间,首层维度名称`）；同一 service 多维度须拆成多个 product 项（以 `;` 分隔），不支持单项多 dim。解析时若遇单项多 dim，按单项单 dim 拆成多个 `cesProduct` 分别查询，并输出 warn 日志标记异常格式。
  - **拆分策略说明**：对 `SYS.VPC` 等聚合 namespace，不同 `dim_name` 映射不同 `cloud_resource_type`（见 §9.3），拆分是必需且正确的。对其他 namespace，拆分属防御性兜底；官方 `ListResourceGroupsServicesResources` 的 `dim_name` 参数支持逗号多维度联合查询（"多维度用`,`分隔"），拆分为多次单维度查询在语义上不等价，但 CES `product_names` 正常格式单项只含单个 dim，拆分仅在异常格式时触发。
- **`resource_level` 响应字段**：官方 `ShowResourceGroup` API 的 `resource_level` 是**响应字段**（非查询参数），取值 `product`（云产品）或 `dimension`（子维度），见 https://support.huaweicloud.com/api-ces/ShowResourceGroup.html 。`product_names` 仅在 `resource_level=product` 时有意义（"创建资源层级为云产品时的云产品名称"）。SDK `huaweicloud-sdk-go-v3 v0.1.201` 的 `ShowResourceGroupResponse.ResourceLevel` 已暴露该字段（`Value()` 返回字符串）。代码从 Show 响应读取 `resource_level` 并传递到 `CESResourceDiscoverySummary.ResourceLevel` -> `CloudSyncSummary.ResourceLevel`，并按层级分流发现路径：
  - `resource_level=product`：按 `product_names`（为空时走 §8.5 兜底白名单）构造 (组, 产品+维度) 工作项，查询带 `dim_name`。仅该层级且 `product_names` 非空时 scope 才是权威范围，允许反向 stale（见 §13.1）。
  - `resource_level=dimension`：`product_names` 为空、无产品级语义，按**已知 namespace 服务枚举**构造 (组, 服务) 工作项（`cesNamespaceMappings` 全部 key，含 `SYS.RDS_MYSQL_CLUSTER`；查询**不带** `dim_name`，由服务端返回组内该服务全量资源），映射时按资源实际 `dimensions[]` 推导维度（见 §8.5.1、§9.2）。dimension 组**不是权威 scope**：不得触发区域级反向 stale，只按成功查询的类型逐类型 stale；不置 `product_names_empty`、不因层级记 `failed_scopes`；组级覆盖对账见 §8.5.1。
  - 未知/空层级：无法判定应按产品语义还是维度语义发现，直接返回 `FAILED_PRECONDITION`（单组口径）或记 `failed_scopes` + `scope_incomplete`（聚合口径），不静默回退。
- 平台 `cloud_resource_type` 使用映射表归一化为小写类型。
- `namespace` 的权威性分层：
  - `resource_level=product` 且 `product_names` 非空时，`ShowResourceGroup` 返回的 namespace/dim_name 组合是**权威 scope**，可用于反向 stale。
  - `product_names` 为空时，`fallbackCESProducts` 只是**兜底白名单**；它不完整，且仅允许已证实的维度进入同步范围。
  - `SYS.VPC` 是聚合 namespace，其 `dim_name` 决定最终平台类型；其余 namespace 不因 `dim_name` 改变平台类型。
- 如果 `product_names` 为空，使用内置 CES namespace 白名单兜底，但该白名单不完整且部分维度可能错误；它只能用于有限发现与兼容展示，**不能作为权威 scope，也不得用于反向 stale**。batch message 必须记录 `product_names_empty=true`，且批次至少标记 `partial`，提示同步可能不完整，见 §13.1。前端批次页必须对该标志做显著风险提示，推荐展示“兜底发现，可能不完整”。
- 兜底白名单只能用于兼容展示，不得提升为权威 scope，不得触发反向 stale，批次必须至少 `partial`。代码里建议用 `isFallbackWhitelistScope()` / `isAuthoritativeCESScope()` 显式区分，避免把 fallback 误当正常流程。

### §8.5.1 dimension 级资源组的发现、映射与对账

dimension 级资源组（按子维度/业务线建组，`product_names` 为空）自 2026-11-10 起正式支持，方案与验收依据见 [华为云 CES dimension 级资源组支持方案](../docs/huawei-ces-dimension-group-support-plan.md)。核心规则：

**发现（服务枚举）**：

- 对 dimension 组，按已知 namespace 集合（`cesNamespaceMappings` 的全部 key，含 `SYS.RDS_MYSQL_CLUSTER`）逐服务构造 `(组, 服务)` 工作项，查询**不带** `dim_name`——`ListResourceGroupsServicesResources` 的 `service` 是**路径参数必传**（漏传返回 404「API does not exist」），`dim_name` 可省略，省略即返回该组该服务的全量资源。
- 不使用 `fallbackCESProducts` 的固定维度：dimension 组资源自带实际维度，无需猜测；`product_names_empty` 兜底语义与 dimension 路径完全无关（dimension 组**不置位**该标志）。
- 不开放任意未知 namespace 自动探测：仅枚举白名单内的服务；组内属于未知 namespace（如 `SYS.GAUSSDB`）的服务不会被查询。
- 调用量：`16 服务 × dimension 组数` 次服务级查询（含分页），全部走既有退避重试；`max_resources` 原始行预算在全部工作项（product + dimension）之间共享，不因组数放大（见 §11）。

**映射（资源实际维度 + 优选维度规范化）**：

- `labels.dim_name` = 资源实际返回的 `dimensions[]` 维度名（按返回顺序 join），`resolveNamespaceMappingByDim` 用实际维度解析（`SYS.VPC` 子类型因此自动正确拆分）。
- **主维度规范化**：直接取“首个非空维度”会导致同一物理资源在不同层级组得到不同 `ProviderRef`（例如 ELB 在 product 组用 `loadbalancer_id`，在 dimension 组可能返回 `lbaas_instance_id`）。因此引入**每服务优选维度表**（初始值 = `fallbackCESProducts` 中该服务的维度，如 ECS→`instance_id`、EVS→`disk_name`、ELB→`loadbalancer_id`、OBS→`bucket_name`）：资源实际维度中包含优选维度时优先取它，缺失时才回落首个非空维度。目标：同一资源无论来自 product 组还是 dimension 组，`ResourceID` / `ProviderRef` 一致，唯一键 `(cloud_resource_type, cloud_resource_id, region)` 去重生效（见 §9.2/§9.4）。
- `invalid_resource_count` / `unknown_namespace_count` / `conversion_failed_types` 等既有计数语义不变；跨组去重键不变，§9.5 三条恒等式不变（`duplicate_count` 可能因跨组命中上升，属正常折损）。

**组级覆盖对账（不可妥协）**：

- 逐组比对声明的 `resource_statistics.total` 与该组实际拉取行数，provider 层输出逐组 Warn 日志（组名、声明 total、实际发现、差值）。
- dimension 组的服务枚举白名单未必覆盖组内全部服务；当声明 total 大于实际拉取数时，差值无法被既有计数解释（`invalid` / `duplicate` / `unknown_namespace` 都是已拉取资源的子集），**必须置 `scope_incomplete=true`**（该 region 禁止任何 stale），并在摘要与 message 给出可操作提示 `group_coverage_mismatch=<组名>`，不允许静默当作全覆盖。
- `max_resources` 截断（`MaxResourcesReached=true`）时各组拉取数天然偏小，由截断门控统一禁 stale，不重复判定对账。
- 长期解法：把新 namespace 补入映射表/枚举白名单；不开放任意 namespace 自动探测。

### §8.6 分页策略
`ListResourceGroupsServicesResources` 分页参数：`offset`、`limit`。

```text
page_limit = 100
offset = 0
while offset < count:
    request offset/page_limit
    append resources
    if returned < page_limit: break
    offset += page_limit
```

停止条件：当前 service/dim_name 资源取完；已从云端接收的原始行数（`raw_fetched_count`，含重复和无效资源）达到 `max_resources`；context cancelled；CES 返回不可恢复错误。

失败策略：

- 单个 `service/dim_name` 失败，不应导致整个账号同步立刻失败。
- 记录 `failed_count++` 和 scope message。
- 只有所有 scope 都失败且没有任何资源 upsert 时，批次状态为 `failed`。
- 部分成功时，批次状态为 `partial`。

## §9 CES 资源到平台资源的映射

### §9.1 CloudResource 映射

| 平台字段 | 来源 | 说明 |
| --- | --- | --- |
| `ResourceID` | `ces:{region}:{namespace}:{primary_dim_value}` | 平台内临时资源 ID |
| `Name` | `resource_name` 或主维度值 | 控制台显示名优先 |
| `Type` | namespace 映射 | 例如 `SYS.ECS -> ecs` |
| `Region` | account region | 当前查询区域 |
| `Status` | `status` / `event_status` | 优先 `status`（指标告警状态），`event_status`（事件告警状态）兜底；仅 CloudResource 临时字段，不直接落库 |
| `ProviderRef` | 主维度值 | 后续指标查询用 |
| `Labels.namespace` | service | 例如 `SYS.ECS` |
| `Labels.dim_name` | dim_name | 例如 `instance_id` |
| `Labels.enterprise_project_id` | response field | 可选 |
| `Labels.resource_group_id` | selected group | 便于追溯 |
| `Labels.resource_group_name` | selected group | 便于排查 |
| `Labels.ces_status` | `status` | CES 指标告警状态（health/unhealthy/no_alarm_rule），原始值不复用 fallback |
| `Labels.ces_event_status` | `event_status` | CES 事件告警状态，原始值不复用 fallback |
| `Labels.tag.<key>` | `tags` JSON 字符串解析 | CES 资源标签，前缀 `tag.` 防碰撞；单资源上限 20 个，key 截断 128、value 截断 256；命中敏感 pattern（secret/token/password/passwd/pwd/key/authorization/credential，大小写不敏感）的 tag key 直接丢弃不落库 |

### §9.2 主维度选择

主维度值用于 `cloud_resource_id` 和 `ProviderRef`。选择顺序：

1. 优先使用请求中的 `dim_name` 对应的 dimension value。
2. 如果没有匹配，使用第一个非空 dimension value。
3. 如果仍为空，使用 `resource_name`。
4. 如果都为空，丢弃该资源并记录 `invalid_resource_count`。

**dimension 路径（查询不带 `dim_name`，见 §8.5.1）**：

1. 按每服务**优选维度表**（初始值 = `fallbackCESProducts` 中该服务的维度）匹配资源实际 `dimensions[]`：命中则取优选维度的 value。
2. 未命中优选维度时，使用第一个非空实际 dimension value。
3. 仍为空则回落 `resource_name`；都为空丢弃并记 `invalid_resource_count`。
4. `labels.dim_name` 记录资源实际维度名（返回顺序 join），`namespace` 保留原始 namespace，便于追溯。

优选维度规范化的目的：同一物理资源无论来自 product 组还是 dimension 组，`ResourceID` / `ProviderRef` 一致（例如 ELB 的 `loadbalancer_id` 优先于 `lbaas_instance_id`），跨组去重才能生效。

### §9.3 namespace 映射表

| CES namespace | 平台 `cloud_resource_type` | 平台 `resource_type` | 说明 |
| --- | --- | --- | --- |
| `SYS.ECS` | `ecs` | `host` | 弹性云服务器 |
| `SYS.EVS` | `evs` | `storage` | 云硬盘 |
| `SYS.VPC`（`dim_name=publicip_id`） | `eip` | `network` | 弹性公网 IP |
| `SYS.VPC`（`dim_name=bandwidth_id`） | `bandwidth` | `network` | 共享带宽 |
| `SYS.VPC`（`dim_name=subnet_id`） | `subnet` | `network` | 子网 |
| `SYS.VPC`（`dim_name=peering_id`） | `peering` | `network` | VPC 对等连接 |
| `SYS.VPC`（`dim_name=vpc_id` 或未知 dim） | `vpc` | `network` | VPC 实体（兜底） |
| `SYS.ELB` | `elb` | `service` | 弹性负载均衡 |
| `SYS.RDS` | `rds` | `database` | 关系型数据库（单机/主备） |
| `SYS.RDS_MYSQL_CLUSTER` | `rds` | `database` | RDS for MySQL 集群版实例（维度 `rds_cluster_id`+`rds_instance_id`，见 https://support.huaweicloud.com/usermanual-rds-mysql/rds_06_0001.html ） |
| `SYS.OBS` | `obs` | `storage` | 对象存储 |
| `SYS.DCS` | `dcs` | `middleware` | 分布式缓存 |
| `SYS.DMS` | `dms` | `middleware` | 分布式消息 |
| `SYS.CCE` | `cce` | `service` | 容器集群 |
| `SYS.CBR` | `cbr` | `backup` | 云备份 |
| `SYS.VPCEP` | `vpcep` | `network` | VPC 终端节点 |
| `SYS.NAT` | `nat` | `network` | NAT 网关 |
| `SYS.SFS` | `sfs` | `storage` | 弹性文件服务 |
| `SYS.APM` | `apm` | `service` | 应用性能管理 |
| `SYS.CES` | `ces` | `monitor` | 可用性监控等 CES 自身资源 |

native-only 类型（不来自 CES namespace，直接由原生 List API 枚举）的资产分类映射：

| 平台 `cloud_resource_type` | 平台 `resource_type` | 说明 |
| --- | --- | --- |
| `sfsturbo` | `storage` | SFS Turbo 文件系统（不同于 legacy `SYS.SFS`） |
| `gaussdb_mysql` / `gaussdb_nosql` / `gaussdb_opengauss` / `dds` / `cloudtable` | `database` | GaussDB/DDS/CloudTable 数据存储实例 |
| `css` / `ddm` / `mrs` / `smn` | `middleware` | 搜索、数据库中间件、大数据平台、消息通知 |
| `vpn` / `dns` / `er` | `network` | VPN 网关/连接、DNS zone、企业路由器 |

未知 namespace：

- `cloud_resource_type = lower(namespace without SYS. prefix)`
- `resource_type = service`
- `Labels.namespace` 必须保留原始 namespace
- batch summary 中记录 `unknown_namespace_count`

> **SYS.VPC 拆分说明**：CES `SYS.VPC` 是网络资源聚合 namespace，其主维度按 `dim_name` 拆分为 `publicip_id`/`bandwidth_id`/`subnet_id`/`peering_id`/`vpc_id`（参考 https://support.huaweicloud.com/eu/usermanual-ces/en-us_topic_0202622212.html ），并非单一 VPC 实体。映射由 `resolveNamespaceMappingByDim(namespace, dimName)` 按 `dim_name` 分派：`publicip_id->eip`、`bandwidth_id->bandwidth`、`subnet_id->subnet`、`peering_id->peering`、`vpc_id` 及未知 dim 兜底为 `vpc`。映射逻辑见 `ces_resource_mapper.go`。迁移 `0034` 已把存量 `cloud_resource_type='vpc'`（`labels.namespace='SYS.VPC'`）的行按 `labels.dim_name` 回填为对应子类型；native VPC 实体（无 namespace label）保持 `vpc` 不受影响。
>
> **区域差异注意**：`SYS.VPC` 的 `publicip_id` / `bandwidth_id` / `subnet_id` 视为已确认可兜底的维度；`vpc_id` 与 `peering_id` 只在 `product_names` 显式包含且资源组返回这些维度时才查询，不纳入兜底白名单。若后续要把它们升级为兜底维度，必须补充对应区域的真实 CES 响应证据。

### §9.4 asset_resource 字段

复用迁移 `0023` 的字段：

```text
source = cloud_sync
integration_account_id = account_id
cloud_resource_id = primary_dim_value
cloud_resource_type = mapped type
region = account region
sync_status = active / stale
last_synced_at = now
sync_batch_id = batch_id（最近成功同步批次；只有整个批次成功完成后，才更新到资源上）
```

唯一约束使用部分唯一索引（迁移 `0026`）：

```text
(integration_account_id, cloud_resource_type, cloud_resource_id, region) WHERE source='cloud_sync' AND cloud_resource_id<>''
```

`SYS.VPC` 多 `dim_name` scope 的区分已由 §9.3 的子类型拆分落地：不同 dim 映射为不同 `cloud_resource_type`（eip/bandwidth/subnet/peering/vpc），上述 4 列唯一键即可区分，无需额外纳入 `namespace`/`dim_name` 列。

### §9.5 同步计数对账公式

批次摘要计数满足以下恒等式，用于验收对账与测试 mock 构造：

```text
raw_fetched_count        = mapped_count + invalid_resource_count
mapped_count             = unique_discovered_count + duplicate_count
unique_discovered_count  = persisted_count + persist_failed_count
```

字段语义：

- `raw_fetched_count`：**本轮预算内实际进入后续处理链路的原始行数**。它只统计已经被当前 `max_resources` 预算接住、并进入映射/去重/落库流水线的原始行，不表示“云端总返回数”，也不表示“远端接口实际吐出的总行数”。实现上，它对应 `listResourcesForProduct` 按 `remaining` 截断后返回的条目数；`RawFetchedCount += len(pageResources)` 只在这些已纳入预算的行上累加。被 `max_resources` 裁掉的尾部行一律不计入任何计数，仅由 `max_resources_reached` 标志体现。`max_resources` 预算就是按这个字段消耗的，而不是按去重后的 unique 资源数：`remaining = max_resources - raw_fetched_count`；重复资源和无效资源同样会消耗预算，确保超大重复/异常返回不会绕开 `max_resources` 保护持续翻页，见 §7.2/§8.6。
- `mapped_count`：映射成功（含重复）的资源数。
- `invalid_resource_count`：无法转换为资产的非法资源数（缺主维度/格式不合规）。
- `unique_discovered_count`：按唯一键（见 §9.4）去重后进入待写入集合的资源数；`Discovered` 与之同义，保留以兼容既有字段语义。
- `duplicate_count`：同一批次内按唯一键去重折损的资源数。
- `persisted_count`：本批实际成功写入 `asset_resource.sync_status=active` 的行数。
- `persist_failed_count`：进入待写入集合（`unique_discovered_count`）但未能成功落库的资源数。含两类：asset 层 `buildCloudResourceBatch` 因缺 `type`/`id` 转换失败（provider 漏网进入 `result.Resources` 的非法资源），以及批量 upsert 回退逐条后仍失败的资源（见 §13.1/§13.3）。两者均计入本字段，以保证恒等式 `unique_discovered_count = persisted_count + persist_failed_count` 成立；asset 层转换失败的类型同步进入 `persistFailedTypes`，按 §13.1 保守门控禁止 stale。

## §10 native 模式 CES 观测增强覆盖（ces_overlay，N4a）

`sync_mode=native` 下资产行默认不携带 CES 观测键（`ces_status`/`ces_event_status`/`tag.*`/`resource_group_*`）。账号 `extra_config` 显式开启 `ces_overlay=true` 后，native 逐类型发现完成后追加一轮 CES 分组发现，把 CES 观测键**按键值空间合并**回 native 行 labels。

### §10.1 语义契约

1. **opt-in，默认关闭**：native-first 账号可能刻意不授予 CES 资源组读权限，默认开启会造成每轮同步无谓重试与失败噪音。开启前确认账号已授予 §5.2 的 CES 只读权限。
2. **按键值空间合并，非整体覆盖**：仅合并白名单键空间——`ces_status`、`ces_event_status`、`resource_group_id`、`resource_group_name`、`enterprise_project_id`、`tag.<key>`；统一 **fill-if-absent**，不覆盖 native 已有键（唯一可能碰撞的 `enterprise_project_id` 以 native 为准）。`namespace`/`dim_name` 是 CES 内部元数据、不在丢失登记清单，**不转移**；CES 行其余键一律不转移。
3. **best-effort 降级**：覆盖发现失败（权限缺失/接口错误）只登记 `summary.ces_overlay_error`，native 资源、labels 与 stale 权威（`successful_types`/`type_results`）不受任何污染——覆盖是增强不是权威（ADR 决策 3 的"观测增强"角色边界）。
4. **覆盖范围上界**：匹配合并的可见性以 CES 资源组为限——不在任何被枚举资源组内的资源无法合并。这是资源组中心 API 的结构性约束：决策 3 拒绝让**发现**依赖资源组，但观测增强的可见性天然继承该约束。组选择复用 ces 模式同一解析链（显式组 → 默认候选 → `all_groups` 并集，含 `region_projects` 逐 region 回落）。
5. **匹配键代数**：按 `(cloud_resource_type, ProviderRef)` 命中；`evs` 追加 H1 真实格式别名键（`服务器ID-盘符`/`服务器ID-volume-卷ID`，`/dev/` 前缀归一化）——与 hybrid 增强同一匹配代数、方向对称。同一资源跨多组重复时 first-wins：重复行的 `ces_status`/`tag.*` 同源一致，`resource_group_*` 归属固有二义（一个资源确属多组），任一组均为真实归属，如实接受。
6. **预算**：覆盖轮独立使用 `max_resources` 行预算（与 ces 模式同口径）；触及预算置 `ces_overlay_truncated=true`——合并覆盖不完整，未命中行不携带 CES 观测键，如实登记。

### §10.2 观测字段

summary 新增三键（仅 `ces_overlay=true` 时填充），逐 scope 透传至 `summary.scopes[]`，批次顶层聚合口径：`ces_overlay_matched` 求和、`ces_overlay_error` 取首个非空、`ces_overlay_truncated` 任一真即真。

| 字段 | 说明 |
| --- | --- |
| `ces_overlay_matched` | 本轮合并进 native 行的资源数；为 0 且 `ces_overlay_error` 为空表示覆盖通道通畅但无资源命中（常见于资源组为空或组内无 native 类型资源） |
| `ces_overlay_error` | 覆盖发现失败原因（如权限缺失）；非空时 `ces_overlay_matched` 恒为 0 |
| `ces_overlay_truncated` | 覆盖轮触及行预算，合并覆盖不完整 |

**运维读数口径**：`ces_overlay_matched` 明显小于资产规模时，先核对资源组覆盖（多数资源不在组内属预期，非缺陷）；`ces_overlay_error` 持续非空时应补 CES 只读授权或关闭开关。

## §11 配置建议

账号扩展配置（写入 `extra_config` JSON）：

```json
{
  "sync_mode": "native",
  "per_type_budget": 2000,
  "max_resources": 20000,
  "ces_overlay": true,
  "region_projects": [
    { "region": "cn-south-1", "project_id": "xxx" },
    { "region": "cn-north-4", "project_id": "yyy" }
  ]
}
```

（`ces_overlay` 按需开启——需要 `ces_status`/告警状态/`tag.*` 写回资产 labels 时显式置 true，见 §10；不需要可省略。）

钉住 `ces`/`hybrid` 分组口径的账号示例：

```json
{
  "sync_mode": "ces",
  "resource_group_name": "全部资源",
  "resource_group_id": "",
  "enterprise_project_id": "all_granted_eps",
  "max_resources": 20000,
  "region_projects": [
    { "region": "cn-south-1", "project_id": "xxx", "resource_group_id": "rg-south", "resource_group_name": "南方全量" },
    { "region": "cn-north-4", "project_id": "yyy", "resource_group_id": "rg-north", "resource_group_name": "北方全量" }
  ]
}
```

字段说明：

| 字段 | 默认值 | 说明 |
| --- | --- | --- |
| `sync_mode` | `native` | `native` 为默认完整性口径（native-first N3 翻转，ADR 决策 1）；`ces`/`hybrid` 为分组口径可选模式，需显式钉住；非法值回落默认 `native` 并置 `config_mode_fallback=true` |
| `per_type_budget` | `2000` | 仅 native 模式消费：逐类型独立预算（每类型每 region 最多枚举条数），大类型不再饿死小类型；硬顶 `20000`。触及预算的类型标记 `truncated`、不计入 `successful_types` |
| `resource_group_name` | 空（占位提示 `全部资源`） | 仅 ces/hybrid 模式消费。前端仅把 `全部资源` 作为占位提示，留空提交即“未指定”；后端按 §8.4 step 3 依次尝试默认候选名 `全部资源` / `All resources` / `All Resources`，显式填写后按名称精确匹配，未命中即失败、不回退候选名。作为未命中 region 时的全局回落值 |
| `resource_group_id` | 空 | 仅 ces/hybrid 模式消费。指定后优先使用，生产推荐；若未配置 region 专属资源组，顶层值作为该 region 的回落值 |
| `enterprise_project_id` | 空 | 可选，支持 `all_granted_eps`；ces/hybrid 分组查询与 native 原生列举路径（N4b 起，按 §12 能力矩阵逐类型生效）均消费；`ces_overlay=true` 时覆盖轮复用同一值 |
| `ces_overlay` | `false` | 仅 native 模式消费（N4a）：true 时 native 发现后追加一轮 CES 分组发现，把 CES 观测键按键值空间合并回资产 labels；best-effort，失败只登记 `ces_overlay_error`。语义与观测字段见 §10 |
| `max_resources` | `20000` | 单区域单次同步保护上限（按 region 独立计额，多区域为 区域数 × max_resources）。native 模式下角色为全局总量保险丝：单 region 全部类型合计原始行上限 |
| `region_projects` | 空 | region → project_id 映射数组；adapter 按当前 region 选用对应 project_id，未命中回落账号 `project_id`。每项可选填 `resource_group_id` / `resource_group_name`（仅 ces/hybrid 消费），按 region 选用对应资源组，未命中或为空时回落全局值。已落地（放 `extra_config`，无 DB 迁移） |

## §12 逐类型 EP 过滤能力矩阵（N4b）

账号 `extra_config.enterprise_project_id` 配置后，**所有原生列举路径**（native 同步逐类型枚举与资产发现查询）一致应用 EP 过滤；配置为空时平台不追加过滤参数/不做客户端过滤（向后兼容），但云服务 API 自身的默认可见口径仍然适用（见 `mrs`/`dns` 行 caveat）；`all_granted_eps` verbatim 透传，是否被服务接受以各 API 为准。hybrid 增强通道不应用过滤——它是对已发现资源的详情查找而非发现口径，过滤只会丢匹配键。

### §12.1 能力矩阵（vendored SDK 实测）

| 类型 | 机制 | 说明 |
| --- | --- | --- |
| ecs / evs / vpc / eip / bandwidth / nat / cbr / dms(kafka+rocketmq) / smn | **服务端过滤** | 请求注入 `enterprise_project_id` 参数；预算经济正确——过滤在云端完成，分页/截断语义不受污染 |
| elb / er / vpn(gateway+connection) | **服务端过滤（数组形态）** | API 以 `*[]string` 承载，单值包装注入 |
| mrs / dns(public+private) | **服务端过滤（带默认口径 caveat）** | 请求注入 EP 参数（MRS 参数名为 camelCase `enterpriseProjectId`）。华为文档登记该参数默认值为 `0`（默认企业项目）：平台空配置只是不追加参数，不能改变服务端默认可见范围；跨 EP 账号需显式配置具体 EP。`all_granted_eps` 在这两个 API 文档中未明确声明，verbatim 透传但未经真实云账号验收 |
| rds / dcs / sfsturbo / gaussdb_mysql / gaussdb_nosql / gaussdb_opengauss / dds / css / ddm / cloudtable | **客户端过滤** | SDK 请求无 EP 参数（响应项携带 EP 字段；CloudTable 字段名为 `eps_id`，CSS 为 `enterpriseProjectId`）：列后按精确匹配过滤。**预算经济如实登记**——逐类型预算按命中行计额，但翻页扫描按服务端原始页推进，EP 外资源占比高的账号该类型扫描变慢；无 EP 字段的资源在过滤口径下不可见 |
| cce / subnet / peering / vpcep | **EP 透明（不过滤）** | 华为云 EP 模型不覆盖这些对象（VPC 本身有 EP 归属，但子网/对等连接/终端节点/CCE 集群节点无独立 EP 字段）——无过滤概念可言，照常全量同步（拓扑 `located_in` 派生依赖 vpc/subnet），如实登记非缺口 |
| obs | **未实现** | 独立 SDK 仅见响应 `epid` 头，ListBuckets 无 EP 过滤参数面；桶为账号级全局资源，如实登记待 live 核实后另行决策 |

### §12.2 语义契约

1. **配置 verbatim 透传**：空值=平台不追加过滤（客户端过滤路径下也不过滤）；`all_granted_eps` 在声明支持该值的 API 上表示跨全部已授权 EP，在未声明支持的 API 上仅按 verbatim 透传、以服务端接受结果为准；具体 EP id=精确匹配（`0` 为默认 EP 的合法过滤值）。
2. **stale 语义不受污染**：EP 过滤是发现口径的一部分——过滤后未出现的资源对平台而言"不存在"，不参与任何 stale 判定；**切换/变更 EP 配置等价于变更同步口径**——收窄 EP 会使口径外存量资产在下一轮被逐类型 stale（口径内类型的正常语义，非缺陷），运维变更 EP 配置前须知悉。
3. **与服务端 IAM 过滤叠加**：若账号 IAM 本身按 EP 授权，服务端天然只返回可见资源；配置过滤在其上进一步收窄，两者不冲突。
4. **`enterprise_project_id` label**：`vpc`/`eip`/`bandwidth` 与新增 EP 归属资源在响应携带时原生映射产出该 label（CloudTable 的 `eps_id` 归一化为 `enterprise_project_id`）；不作为过滤正确性依赖（过滤直接读响应字段非 label）。

## §13 错误处理

本章统一描述错误、部分失败、截断与 stale 门控；细分规则只作为内部锚点保留，代码注释优先引用本章而非子节。

| 场景 | 批次状态 | 处理 |
| --- | --- | --- |
| AK/SK 缺失 | `failed` | 返回 `FAILED_PRECONDITION` |
| project_id 缺失 | `failed` | 返回 `INVALID_ARGUMENT` |
| region 缺失 | `failed` | 返回 `INVALID_ARGUMENT` |
| CES 鉴权失败 | `failed` | 脱敏为 `provider authentication failed` |
| 找不到资源组 | `failed` | message 写 project/region，不写敏感信息 |
| 某 namespace 查询失败 | `partial` | 其他 namespace 继续 |
| 部分资源无主维度 | `partial` | 计入 invalid_resource_count |
| 达到 max_resources | `partial` | message 写 `max_resources_reached=true` |
| `product_names` 为空（兜底白名单） | `partial` | message 写 `product_names_empty=true`，提示同步可能不完整，见 §8.5/§13 |
| context cancelled | `failed` | 可重试 |

### §13.1 stale 标记门控

本节只定义 stale 允许条件；实现里不要把 message 文本当协议字段再解析一遍。

stale 标记按类型逐项判断，只有同时满足以下三项的类型才允许执行 stale；否则该类型旧资产保持 active：

1. **provider 查询完整**：该类型在 `SuccessfulTypes` 中。同一资源类型可能由多个 `service+dim_name` scope 组成（例如 `SYS.ELB/loadbalancer_id` 与 `SYS.ELB/l7policy_id` 均映射到 `elb`），只要任一 scope 查询失败，该类型即记入 `QueryFailedTypes` 并从 `SuccessfulTypes` 剔除——只有该类型的**所有 scope 都成功**才留在 `SuccessfulTypes` 中。
2. **资源转换完整**：该类型不在 `ConversionFailedTypes` 中（无 `mapCESResource` 因缺主维度而丢弃）。
3. **全部资源成功持久化**：该类型本轮无 upsert 失败。

达到 `max_resources` 的 region 禁止 stale 的口径按路径区分（native-first N2 细化）：

- **CES/hybrid 路径**：混合类型行截断无法判别受影响类型，整 region 禁止 stale（清空成功类型集合）——行为不变。
- **native 路径**（`type_results` 存在即判别）：逐类型独立枚举使截断成为**类型级事件**——被截断/部分失败/未扫描类型本就不在 `successful_types` 中（天然保守），其余 complete 类型的逐类型 stale **不受影响**，不再套用"整 region 清空"保守。逐类型判定按单 region 精确计算（`eligibleRegionTypes`），不使用跨 region 累积快照。

`ces`/`hybrid`/`native` 路径均填充 `SuccessfulTypes`：native 遍历全量 29 类，仅 `complete`（分页拉到底、无子服务失败、未触及逐类型预算）的类型计入 `successful_types`（即使返回 0 条资源），因此某类资源全部消失时旧记录可被标记 stale；`truncated`/`partial`/`query_failed`/`not_scanned` 类型均不计入。仅 `auth_type=none` 的 fake 路径不填充 `SuccessfulTypes`，此时回退到本轮成功入库类型，仍排除存在 upsert 失败的类型。通用（非 CES）同步路径同样遵循“全部资源成功持久化才执行 stale”。`QueryFailedTypes` 会写入批次 message（`query_failed_types=...`）用于排查。

**fake 路径 sync_mode 标记（P1 修正）**：`auth_type=none` 的 fake 路径 adapter 显式返回 `sync_mode="fake"`，不填充 `SuccessfulTypes`。SyncService 对未显式声明 `sync_mode` 的 summary **防御性按 `fake`（非权威）处理，不再回落到 `ces`**，避免覆盖面有限的路径被误当作权威 scope 触发反向 stale（误把未在本轮返回的旧资产标记 stale）。真实 `ces`/`hybrid`/`native` 路径均由 adapter 显式设置 `sync_mode`。

**CES/hybrid 权威 scope 反向 stale 标记**：`ces`/`hybrid` 的资源组在 `resource_level=product` 且 `product_names` 非空时，`product_names` 完整定义了资源组内的类型集合，是权威 scope。对 account+region 调用 `MarkStaleByAccountRegionExceptTypes`，把该 scope 下所有 `active` 的 cloud_sync 资源（排除当前批次）标记为 `stale`，但跳过不确定类型 `exceptTypes = QueryFailedTypes ∪ ConversionFailedTypes ∪ persistFailedTypes`。这样：

- 查询成功且本轮 0 资源的类型 → 旧资产 stale（与逐类型语义一致）；
- 从资源组移除的类型（不在 scope，也不在 exceptTypes）→ 旧资产 stale（修复点）；
- 查询失败/转换失败/持久化失败的类型 → 保持 active（保守，与逐类型一致）。

**dimension 级资源组的 stale 门控**：dimension 组按服务枚举 + 资源实际维度发现（见 §8.5.1），**不是权威 scope**：

- 显式指定 dimension 组（单组口径，`specified_id`/`specified_name`/`default_name`）→ 发现成功后走逐类型 stale，**不做**区域级反向 stale（`Summary.ResourceLevel=dimension` 时禁止 `MarkStaleByAccountRegionExceptTypes`）；
- 聚合口径含 dimension 组 → 沿用聚合口径门控（仅逐类型 stale，见下）；
- dimension 组**不再**因层级被记入 `failed_scopes`，也**不置位** `product_names_empty`；仅真实失败（`ShowResourceGroup` 失败、服务查询失败）才记入 `failed_scopes`；
- dimension 组覆盖对账不符（`group_coverage_mismatches` 非空 → `scope_incomplete=true`）→ 该 region **禁止任何 stale 标记**，包括逐类型 stale。

`native`/通用/fake 路径 scope 非权威，仍用逐类型标记，不反向标记。

**聚合口径（`resource_group_selection=all_groups`）的 stale 门控**：聚合口径覆盖全部资源组的并集，但并集仍不是 CES 的权威全量口径——资源可能未归入任何分组，因此：

- **禁止区域级反向 stale**（不做 `MarkStaleByAccountRegionExceptTypes`）。未归入任何资源组的资源永远不会出现在本轮结果里，区域级反向标记会把它们误标 stale 而“消失”。
- 只走**逐类型 stale**：本 region 查询成功（`SuccessfulTypes`）、且未发生转换失败/持久化失败的类型才允许标记。该判定按 **region 精确计算**，不使用跨 region 累积的快照。dimension 组某服务完整查询成功（未失败、未截断）后，对应类型计入 `SuccessfulTypes` 参与逐类型 stale；失败/截断类型按上文门控剔除。
- `scope_incomplete=true`（有资源组被跳过、`resource_level` 未知，或 dimension 组覆盖对账不符，见 §8.5.1）→ 该 region **禁止任何 stale 标记**，包括逐类型 stale。

见 §8.4。

**`product_names` 为空时的批次状态**：回落到内置兜底白名单（见 §8.5），该白名单不完整。此场景批次至少标记 `partial`，batch message 含 `product_names_empty=true (fallback whitelist used, sync may be incomplete)`。

**截断探测（P1 修正）**：

- **CES/hybrid 权威路径**：`remaining` 按 `raw_fetched_count`（已从云端接收的原始行数）计算：`remaining = max_resources - raw_fetched_count`。`listResourcesForProduct` 翻页拉取时，一旦 `len(out) >= remaining`（当前产品已达到剩余原始行数配额上限）即置 `truncated=true` 并提前退出翻页。`discoverCESResources` 收到 `truncated=true` 时无条件置 `MaxResourcesReached=true` 并 `break`，被截断类型**不计入** `SuccessfulTypes`；SyncService 整 region 跳过 stale。该判断提前于 `raw_fetched_count >= maxResources`，覆盖"单产品自身超过上限但全部 conversion failed 或全部重复导致 `raw_fetched_count` 未达上限"的边界。仅当某产品资源数恰好等于 `remaining` 且远端确无更多数据（`remoteExhausted=true`、无后续产品）时才视为完整扫描，不标记截断。
- **native 路径**（native-first N2 重写）：截断探测内置于逐类型客户端——客户端按 `budget+1` 拉取，超出 budget 即判定 `truncated` 并裁剪到 budget。逐类型预算独立（`per_type_budget`，默认 2000/类型/region），实际 budget 为 `min(per_type_budget, 全局保险丝剩余)`。类型被截断时置 `MaxResourcesReached=true`（驱动批次 partial 终态），资源裁剪后照常入库，但该类型不计入 `successful_types`；**其余类型的逐类型 stale 不受影响**（与 CES 整 region 跳过语义区分，见上文）。全局保险丝耗尽后剩余类型登记 `not_scanned` 且同样不计入。因截断/部分失败产出了资源不算“全部类型失败”，不会触发空结果错误。
- 例：`per_type_budget=1`、云端 2 台 ECS → 客户端探测 2 条 > budget 1 → `ecs` 标 `truncated` 裁至 1 条入库、不入 `successful_types`；`rds` 等其他类型照常 complete 并参与逐类型 stale。
- **通用（非华为）路径**：`AssetDiscoveryPort.ListResources` 返回签名扩展为 `(resources, hasMore, err)`，`AssetDiscoveryResult` 增加 `HasMore` 字段。provider 请求 `limit+1` 探测截断。SyncService 通用路径在 upsert 完成后若 `result.HasMore=true` 则跳过该类型 stale。资源仍正常入库，仅不标记 stale。
- 例：`max_resources=1`、云端 2 台 ECS → 请求 2、返回 2 → `2>1` → `MaxResourcesReached=true`、`ecs` 不入 `SuccessfulTypes`，整 region 跳过 stale。

### §13.2 账号配置快照冻结（批次一致性）

本节只强调“触发时冻结一次，批次内不重读”；更细的调用链约束不再在文档中重复展开。

`TriggerSync` 触发时通过 `ResolveSyncAccount` 解析一次完整账号快照（`SyncAccountSnapshot` 现含 `ProjectID`/`AuthType`/`CredentialRefID`/`Capabilities`/`ExtraConfig`），冻结后贯穿整个后台批次：

- `runSync` → `syncCloudFullSync` 用冻结快照构造 `obsdomain.AccountSnapshot`，每个 region 调用 `ListAllResources` 时设 `q.Account`（`AssetFullSyncQuery.Account`，`json:"-"` 不进 evidence hash）。
- `QueryService.resolveFullSyncEntry`：`q.Account` 非 nil 时跳过 `ResolveAccount` 的 DB 重读，直接用冻结快照构造 `ProviderContext`，仍做能力校验与 `providers.Get`；为 nil 时回退 `resolveEntry`，保持交互式/旧调用方行为不变。
- `Adapter.listAllResourcesReal` 从 `pctx.Account` 读取的 `ExtraConfig`/`ProjectID` 即冻结值，保证所有 region 用同一套 `sync_mode`/`resource_group`/`project_id`。

**凭据处理**：`ResolveAKSK` 按 `accountID` 经 `GetByAccountID` 重新加载并解密（非按 `CredentialRefID`），因此冻结快照不缓存明文凭据。同账号 AK/SK 密文轮换在 30 分钟窗口内仍可能跨 region 不一致——这是有意的安全取舍（最小化明文凭据内存驻留时间），可接受。冻结的是“用哪个账号”，而非“账号当前密文”。

**未覆盖范围**：通用回退路径 `syncGeneric`（用于不支持 `CloudFullSyncPort` 的 provider，华为云不走此路径）仍每 region 重读 `AssetDiscoveryQuery`。该路径用与交互式共享的 `domain.AssetDiscoveryQuery`，加冻结字段语义混乱，暂不纳入；华为云全量同步路径已完整冻结。

### §13.3 批量 upsert 与 chunk 租约校验（20,000 资源性能）

本节只定义批量写入与租约校验的边界；性能细节与 fallback 只保留一个落点，不再在其他章节重复。

新增 `ResourceRepository.UpsertCloudSyncBatchWithLease(ctx, resources []*Resource, batchID, fencingToken) (created, updated int, err error)`，按固定 chunk（500，与 `ListResources` 的 `Limit:500` 对齐）批量写入：

- 每个 chunk 仅一次事务、一次 `SELECT ... FOR UPDATE` 租约校验（复用 `checkSyncLeaseOwnedForUpdate`）+ 一次原生 `INSERT ... ON CONFLICT DO UPDATE`，推断迁移 `0026` 的部分唯一索引 `(integration_account_id, cloud_resource_type, cloud_resource_id, region) WHERE source='cloud_sync' AND cloud_resource_id<>''`。
- 通过 `RETURNING (xmax = 0) AS inserted` 精确区分新增/更新计数，保留 `batch.CreatedCount/UpdatedCount` 语义；`DO UPDATE` 字段集合与 `updateCloudSync` 完全一致（不含 `sync_batch_id`/`created_at`/`resource_id`/`source`）。
- 直写 SQL 绕过 GORM 钩子，故显式维护 `created_at`/`updated_at`。
- `syncCloudFullSync`/`syncGeneric` 按固定 500 chunk 循环调用 `upsertCloudResourcesWithFallback`（先批量 upsert，非租约丢失失败时回退逐条）；20,000 资源约 40 个 chunk、40 次事务。
- **失败隔离回退**：批量 upsert 失败（非租约丢失）时，对该 chunk 回退逐条 `UpsertCloudSyncWithLease`，定位坏资源并计入 `persistFailedTypes`，保证 §13.1 stale 门控的失败隔离能力不退化；租约丢失则立即终止整批同步。
- 参数上限校验：chunk=500、列数=19，单语句参数量 9,500，远低于 PostgreSQL 65,535 参数上限。

## §14 审计与日志

### 当前代码实现（2026-11-23 复核）

当前审计统一使用 `resource_type=asset_sync_batch`、`action=sync`：

| 场景 | 写入时机与 payload | 当前边界 |
| --- | --- | --- |
| 批次终态 | success/partial/failed finalize 后写入，payload 含 account/provider/status/regions、基础计数和部分同步摘要 | 没有独立 `sync_started`/`sync_finished` action，也不包含完整嵌套 summary/scopes |
| 内联 reap | 下一次同账号 TriggerSync 先清理过期 running，payload 增加 `event=reap_expired_running` 与 reaped_count | actor 为当次请求用户；没有独立 `sync_reaped` action |

migration 0033 增加了 `triggered_by` 列，但当前 TriggerSync 没有给该字段赋值，因此不能据此还原原操作者。当前也没有装配 `SyncService.StartReaper()` 周期后台 reaper；过期 running 批次只通过下一次同账号 TriggerSync 内联清理，无人再次触发时不保证自动自愈。

早期文档中的“三个独立 action、完整 summary/scopes 审计载荷、actor 固定取 triggered_by、60 秒全账号后台 reaper”均为**尚未完整落地的目标**，不能作为当前验收通过结论。

### 早期目标载荷（未完整落地）

以下 JSON 与字段说明仅是早期目标示例，**不是当前实际审计输出**。当前终态 payload 只含 account/provider/status/regions、created/updated/stale/failed 计数，以及有摘要时的 sync_mode、resource_group、projects、ces_total、discovered_count、unknown_namespace_count、invalid_resource_count、max_resources_reached；不包含 triggered_by、fencing_token、完整嵌套 summary 或 scopes。

```json
{
  "account_id": "acc_xxx",
  "provider": "huawei_cloud",
  "status": "success",
  "sync_mode": "ces",
  "regions": ["cn-south-1"],
  "resource_group": "全部资源",
  "fencing_token": "550e8400-e29b-41d4-a716-446655440000",
  "triggered_by": "usr_xxx",
  "created_count": 1000,
  "updated_count": 614,
  "stale_count": 0,
  "failed_count": 0,
  "ces_total": 1614,
  "discovered_count": 1614,
  "unknown_namespace_count": 0,
  "invalid_resource_count": 0,
  "max_resources_reached": false,
  "summary": {
    "sync_mode": "ces",
    "ces_total": 1614,
    "raw_fetched_count": 1614,
    "mapped_count": 1614,
    "unique_discovered_count": 1614,
    "persisted_count": 1614,
    "duplicate_count": 0,
    "persist_failed_count": 0,
    "discovered_count": 1614,
    "failed_scopes": [],
    "enriched_count": 0,
    "enrichment_failed_count": 0,
    "enrichment_warnings": [],
    "unknown_namespace_count": 0,
    "invalid_resource_count": 0,
    "max_resources_reached": false,
    "product_names_empty": false,
    "scopes": [ { "region": "cn-south-1", "ces_total": 1614, "persisted_count": 1614 } ]
  }
}
```

早期目标曾要求顶层保留 triggered_by/fencing_token 和常用计数，并以嵌套 summary/scopes 写入全部对账字段。当前代码尚未达到该目标；需要完整对账时应读取批次详情 `summary`，不能把审计 payload 当作等价的完整副本。

`partial_reason` / `partial_reasons` 的语义必须明确：`partial_reason` 是首要可读原因，`partial_reasons` 是全部可读原因；两者都只保证去重与稳定输出，不保证严重性排序。机器判断应优先使用结构化门控字段，而不是解析 `message` 文本。

日志要求：

- 使用 `logger.From(ctx)`。
- 不记录 AK/SK。
- 不记录 Authorization header。
- 华为云原始错误只写脱敏 code/status。
- 每个 region/project/resource_group/namespace 的数量可以记录。

上下文与审计链路要求：

- 异步同步不得直接使用 `context.Background()` 作为业务写入、续租、终态 finalize 的基础 context。
- 后台任务应从触发请求 context 派生一个“保留 trace/user/logger values、移除请求取消”的 detached context（Go 1.21+ 可用 `context.WithoutCancel(ctx)`），再叠加进程级 shutdown/硬超时控制。
- `RenewLease`、upsert/stale 写入、前置失败批次落库、终态 finalize 与审计 recorder 都必须使用携带 trace/user logger 的 context。
- 短超时 finalize context 只能在 detached context 上派生，禁止从 `context.Background()` 直接派生。
- `hybrid` 模式必须先持久化 CES 基础资产，再执行原生增强；增强失败仅影响 `summary.enrichment_failed_types` 和批次 `partial` 状态，不得影响基础资产落库结果。
- `hybrid` 的权威性只来自 CES 基础发现层，原生增强层只补充 labels/详情，不能改变基础发现的资源集合与 stale 结论。
- 当前终态审计在 finalize 后写入并统一使用 `action=sync`；审计失败记 Warn，不回滚批次终态。
- 前置校验失败且已创建 running batch 时，当前会完成 failed 终态和 `action=sync` 审计，避免批次继续卡 running。
- 早期目标中的 `sync_started` 即时审计、按 `triggered_by` 归因和后台 reaper 仍需补实现及对应测试。

## §15 前端对接契约

本章只定义前端需要展示和提交的稳定契约：表单字段、批次摘要、资源列表与 labels。实现细节与门控结论不在本章重复展开。

### §15.1 `/integrations` 接入表单

华为云接入账号表单在 `provider=huawei_cloud` 时暴露资源同步相关配置，统一写入 `extra_config`。前端不得把这些字段平铺为独立顶层字段。

| 表单项 | 写入字段 | 默认值 | 说明 |
| --- | --- | --- | --- |
| 同步模式 | `extra_config.sync_mode` | `native` | 可选 `native` / `ces` / `hybrid`；`native` 为默认完整性口径（推荐） |
| 逐类型预算 | `extra_config.per_type_budget` | `2000` | 仅 native 消费：每类型每 region 最多枚举条数；触及预算的类型标记 `truncated`，不做反向 stale |
| 资源组名称 | `extra_config.resource_group_name` | 空（占位提示 `全部资源`） | 仅 ces/hybrid 消费。留空时后端按 §8.4 step 3 依次尝试默认候选名；显式填写则精确匹配，未命中即失败。填写 `resource_group_id` 时名称仅用于展示 |
| 资源组 ID | `extra_config.resource_group_id` | 空 | 仅 ces/hybrid 消费。指定后后端优先使用该分组；生产推荐显式填写 |
| 企业项目 ID | `extra_config.enterprise_project_id` | 空 | 可选，支持 `all_granted_eps`；仅 ces/hybrid 消费 |
| 最大同步资源数 | `extra_config.max_resources` | `20000` | 单区域单次同步保护上限（按 region 独立计额）；native 模式下为全局总量保险丝 |
| 区域项目映射 | `extra_config.region_projects` | 空数组 | 每项为 `{ region, project_id, resource_group_id?, resource_group_name? }` |

表单行为要求：

- 新建 `huawei_cloud + ak_sk` 账号时，`sync_mode` 默认展示为 `native`，并标记为推荐。
- 编辑账号时回显后端返回的 `extra_config`；字段为空时使用前端默认展示值，但提交时只写用户实际确认的配置。
- 更新账号时如果用户没有修改凭据，不传 `credential`。
- `credential` 只允许写入，不允许从 `extra_config`、本地状态或表单回显中保存 AK/SK、Token、密码等敏感值。
- `region_projects` 中的 `region` 必须属于账号 `regions`；空 `region` / 空 `project_id` 不提交。**后端同样强制校验归属（2026-12-21）**：悬空映射拒绝写入；移除区域而未同步清理映射时更新会被拒绝，须在同一请求内一致更新 `regions` 与 `extra_config`。
- 如果配置了多个 `regions` 且缺少对应 `region_projects`，前端应提示“未配置的区域将回落使用账号 project_id”（摘要中对应 scope 显式标记 `project_id_source=fallback`）。

### §15.2 同步模式文案

| sync_mode | 推荐文案 | 风险提示 |
| --- | --- | --- |
| `native` | 原生云资产同步（推荐）：逐类型调用原生 API 全量发现，私网 IP/规格等详情首轮即有 | 需要按服务授予只读权限（§5.1）；未授权类型记入 `type_results` 不阻塞其他类型；逐类型预算截断的类型不做反向 stale |
| `ces` | CES 资源分组同步：按指定 CES 资源分组同步，适合仅授予 CES 只读权限或需要分组口径对账 | 资源详情较少（指标面不含私网 IP）；显式组未命中失败，默认候选名未命中时可进入全部资源组并集，聚合口径不等于未分组资源全量 |
| `hybrid` | 混合同步：先按指定资源分组发现，再按资源类型补充原生云服务详情 | 需要更多云服务只读权限；增强失败不影响基础资源入库 |

### §15.3 触发同步与批次展示

本节只保留批次列表与详情页需要的展示口径，具体计数语义以 `summary` 为准。

```text
字段语义图

trigger / input
  -> sync_mode = ces | hybrid | native | fake | generic
  -> discovery result / adapter summary
  -> structure gates: partial_reason(s), stale gate, fallback whitelist
  -> batch state: success | partial | failed
  -> UI: message = human-readable summary only
        summary = authoritative machine-readable contract
```

- `status` 使用状态 Tag 展示，至少区分 `running` / `success` / `partial` / `failed`。
- `created_count`、`updated_count`、`stale_count`、`failed_count` 直接展示为批次数量摘要。
- `message` 只保留面向人的排障摘要，建议控制为一到两句，不再堆叠完整调试上下文；详情排查应优先看 `summary`、`partial_reasons`、`failed_scopes`、`enrichment_*` 等结构化字段。
- `partial` 不等同于失败；页面应提示“部分资源或增强信息失败，基础同步结果以批次 summary 为准”。
- `native` 模式是默认完整性口径：逐类型原生 API 全量发现 29 类，`type_results`（`type`/`status`/`discovered`）逐类型登记枚举结果（`complete`/`truncated`/`partial`/`query_failed`/`not_scanned`），非 complete 类型压缩进 message 的 `type_attention=` 键；逐类型预算截断（`truncated`）不阻塞其他类型的权威 stale。native 不承诺与 CES 控制台分组视图数量一致（枚举口径不同）。
- `fake` 模式只用于 CI/E2E 或本地替身，不代表真实云侧语义；它的输出只能用于测试，不得反向驱动 stale 或对账结论。
- `generic` 是跨云/通用发现语义，强调“适配器返回什么就同步什么”，不承诺 CES 资源分组完整性，也不应与 `ces`/`hybrid` 混为一谈。
- 语义归类上，`ces`/`hybrid` 共享同一权威发现链路，`hybrid` 只是 `ces` 基础发现后的增强分支；`native` 是独立的原生 API 权威发现链路，`fake` / `generic` 都不能覆盖或改写真实路径结果。同一 `(type, cloud_resource_id, region)` 资产行在模式切换后由新模式数据整体覆盖（labels 随模式口径变化），切换过程 stale 门控在两条路径下都保守，不会产生误删。
- `SyncBatch` DTO/API 已提供正式 `summary` 对象（`ces_total`、`discovered_count`、`failed_scopes`、`enriched_count`、`enrichment_failed_count`、`enrichment_failed_types`、`enrichment_warnings`、`enrichment_stage_error`、`writeback_failed_count`、`resource_group_count`、`dimension_group_count`、`group_coverage_mismatches`、`scope_incomplete` 等）；`enrichment_failed_count` 是可执行对账字段，始终等于去重后的 `enrichment_failed_types` 长度（不变式：`enrichment_failed_count == len(enrichment_failed_types)`）。`enrichment_warnings` 记录 best-effort 增强缺失（如 `dms.kafka`、`dms.rocketmq`、`vpc.subnet_count`），不影响批次状态，独立于 `enrichment_failed_types`。增强阶段整体致命错误由 `enrichment_stage_error`（字符串）记录，label 回写失败由 `writeback_failed_count` 记录，两者均驱动 `partial` 判定但不递增 `enrichment_failed_count`。
- `dimension_group_count` 为本轮覆盖的 dimension 级资源组数（按服务枚举 + 资源实际维度发现，见 §8.5.1；顶层为各 scope 求和）。批次诊断应展示信号标签 `Dimension groups = N 个（按资源实际维度发现）`。
- `group_coverage_mismatches` 非空表示对应 dimension 组声明总数大于实际发现且差值不可解释（组内未知 namespace 服务未被枚举），此时 `scope_incomplete=true`、该 region 不标记 stale；前端需显著提示覆盖缺口。全组成功后批次状态由 `partial` 变为 `success` 属预期改善，不是回归。
- 现有 `Scope incomplete` / `Failed scopes` 标签语义不变；dimension 组不再产生“维度组被跳过”类 `failed_scopes` 提示（`failed_scopes` 为空时不得出现该提示）。
- `message` 仅保留人类可读的排障说明，建议持续收敛到最小必要信息，不应作为半结构化协议。
- `config_mode_fallback=true` 表示本次同步曾因 `sync_mode` 配置非法而回落到默认模式（native）；它本身不是错误，但应被视为至少部分退化信号。该字段应优先体现在 `partial_reasons` 中，前端和运维不要单独解析 `message` 才判断是否发生 fallback。
- 多区域同步时，前端排查“哪个 region 失败/用了哪个 project/group”必须读取 `summary.scopes[]`，不要依赖顶层 `regions`/`projects`/`resource_group_name`（它们是兼容聚合字段，会丢失归属关系）。每 scope 的 `project_id_source`（`explicit`/`fallback`）标识 project_id 解析来源：`fallback` 表示该区域缺失 `region_projects` 映射、回落顶层 project_id，多区域场景下通常意味着跨 project 查不到资源，应显著提示。
- 多区域账号的连通性测试是逐 region 聚合结果：`ok`=全部区域通过，`degraded`=部分区域通过，`failed`=全部失败；多区域或失败场景 `message` 携带 `region: outcome` 逐区域明细（脱敏），前端应完整展示而非仅按顶层 status 提示。

### §15.4 `/assets` 资源列表与详情

资源列表首期至少保持云同步字段可见或可筛选：

- `source`、`integration_account_id`、`cloud_resource_type`、`cloud_resource_id`、`region`、`sync_status`、`last_synced_at`、`sync_batch_id`

展示要求：

- 未知 namespace 映射出的 `cloud_resource_type` 应原样展示，不要在前端丢弃或强制归为“未知”。
- 建议增加 `cloud_resource_type`、`region`、`sync_status` 筛选；如果后端暂未提供筛选参数，前端不要做跨页假筛选。
- `sync_status=stale` 应有明显标识，避免用户误以为是当前云端仍存在的资源。
- `sync_batch_id` 表示最近成功同步批次；只有整个批次成功完成后，才更新到资源上。

### §15.5 labels 展示契约

本节只定义 labels 如何展示，不定义 labels 如何生成；生成规则归入同步与映射章节。

后端 `asset_resource.labels` 已落库，资源 DTO 已暴露 `labels` 字段：

- CES 基础字段（仅 `ces`/`hybrid` 模式产出）：`namespace`、`dim_name`、`resource_group_id`、`resource_group_name`、`enterprise_project_id`、`ces_status`、`ces_event_status`、`tag.<key>`；`native` 模式资产默认不带这些 CES-only 字段（N4a 落地后可用 `ces_overlay=true` 恢复，见 §8.3/§10），其 `namespace`/`dim_name` 等键由原生映射产出。
- ECS/RDS/DCS/DMS/EIP/带宽/子网/对等连接等已生效增强字段按实际返回展示，例如 `private_ip`、`flavor`、`vpc_id`、`az`、`engine`、`capacity_gb`、`spec_code`、`public_ip`、`size_mbps`、`cidr`、`gateway_ip`；EVS（H1 已修复）`volume_type/size_gb/attached_to/device`、OBS（H2）`bucket_type/created_at`、NAT/VPCEP/CBR（H3）`spec/router_id/service_type/vault_name` 等详情增强已生效；legacy SFS/APM 仍仅 CES 基础 labels（如实保留缺口）。全部增强字段未经真实云账号验收，留 dev 实测。
- labels 中的未知 key 应以只读键值形式展示，不能丢弃。
- 敏感字段即使后端误返回，前端也不得明文展示，需按敏感 key 名称进行兜底掩码。

### §15.6 API README 同步要求

实现前端能力时需同步更新 `web/src/api/README.md`：

- `Integration` 章节说明 `extra_config` 字段与凭据不回显规则。
- `Asset` 章节说明同步批次 message、资源云同步字段、labels 暴露状态。
- 如果 `web/src/api/asset.ts` 新增 `labels` 类型，README 必须同步注明该字段来源与展示约束。

## §18 风险与注意事项

本章只保留运维与验收层面的风险提示；错误处理、门控与前端展示规则分别以 §13、§15 为准。

- CES 控制台总数可能按当前 region、企业项目、资源分组过滤变化；验收必须记录这些过滤条件。
- `product_names` 为空时，全量发现依赖内置 namespace 白名单，可能漏资源；需要在 batch message 中暴露。
- CES 资源维度可能不是稳定的云资源 ID，映射时必须保留 namespace 和 dim_name，避免跨类型冲突。
- `asset_resource` 唯一约束已由迁移 `0026` 补齐为含 `region` 的部分唯一索引（见 §9.4），可区分多区域同类型同云 ID 资源。
- `asset_sync_batch` 已由迁移 `0030` 增加 `fencing_token`；续租必须按 `batch_id + fencing_token` 校验所有权，upsert/stale 写入前也必须确认仍持有 running 且未过期租约。
- `asset_sync_batch` 由迁移 `0033` 增加 `triggered_by` 列，但当前 TriggerSync 未写入；内联 reap 使用 `action=sync` 且 actor 为当次请求用户（见 §14）。
- `/api/assets/sync` 已改为异步任务：立即返回 running batch，后台 goroutine 执行同步并续租。
- CES API rate limit 需要退避重试；重试仍失败时标记 partial，不要阻塞其他 namespace。
- 涉及数据库迁移时，执行方式以 `migration-contract.md` 为准：生产 / 预发必须通过自研 runner（`cmd/migrate`）显式执行，禁止手工 `psql` 或手工写入 `schema_migrations`。

### §18.1 P1：同账号并发同步互斥（已解决）

通过迁移 `0028_asset_sync_batch_running_mutex` + `0030_asset_sync_batch_fencing_token` + `0033_asset_sync_batch_triggered_by`（不依赖 Redis）实现：

- `asset_sync_batch` 新增 `lease_expires_at` 列；建部分唯一索引 `(integration_account_id) WHERE status='running'`，确保每个账号同一时刻只有一个 running 批次。
- `asset_sync_batch` 新增 `fencing_token` 列；后台任务持有 token，`RenewLease` 必须按 `batch_id + fencing_token + status=running + lease_expires_at 未过期` 续租（过期不可复活，只能由 `ReapExpiredRunning` 回收），upsert/stale 前必须校验 `batch_id + fencing_token + status=running + lease_expires_at 未过期`。确认租约丢失时立即取消旧任务，禁止继续写入。
- `asset_sync_batch` 新增 `triggered_by` 列（迁移 `0033`）；`TriggerSync` 创建 running 批次时写入。
- `TriggerSync` 在 `Create` 前先 `ReapExpiredRunning(accountID, now)` 清理本账号过期 running 批次，并写入 `action=sync`、`event=reap_expired_running` 的审计；actor 当前为当次请求用户。随后插入带 5 分钟租约的 running 批次，但当前未写入 `triggered_by`。
- 当前没有创建 running 批次后的独立 `sync_started` 即时审计；终态和前置失败统一写 `action=sync`。
- 已有 running 批次时 `Create` 触发唯一冲突 → 映射为 `ALREADY_EXISTS`（HTTP 409，`message=sync already in progress for this account`）。
- **异步生命周期**：`runCtx` 先从请求 context 派生 detached context（保留 values、移除请求取消），再受进程级 `shutdownCtx` 与 30 分钟硬超时控制。后台 goroutine 每 60 秒通过 `RenewLease` 续租，把 `lease_expires_at` 推进到 `now+5min`。续租、前置失败处理、终态写入与审计都必须使用该链路 context 派生的短超时 context。即便 `runCtx` 取消，也要用保留 trace/user/logger 的 detached finalize context 尝试落终态。
- 终态 `Update` / `finishBatchFailedDetached` 把 `lease_expires_at` 清空，释放槽位。
- **当前仅有内联 reap**：过期 running 批次在下一次同账号 TriggerSync 时清理。早期所述 `StartReaper()` 每 60 秒全账号后台清理当前未装配，`triggered_by` 也未在 TriggerSync 写入；发布验收不得把“无人再次触发也能自动自愈”或“reap actor 为原操作者”列为已落地。
- 契约：见 `cloud-observability-contract.md` §5.5.1 与 §8 审计动作、`migration-contract.md` `0028`/`0030`/`0033`。

### §18.2 验收检查清单

以下检查项用于评审与回归验收，目标是确认实现层已经把三类关键边界单点化：

- `partial` 是否只由终态聚合逻辑落定，且 `message` 仅作展示，不参与推导。
- `stale` 是否只在权威发现路径上执行，并且会被租约/ fencing token 严格拦住。
- `fallback whitelist` 是否始终走降级路径，不会被当作权威 scope，也不会反向标记 stale。
- `hybrid` 是否始终是“CES 基础发现 + 原生增强”，增强失败不影响基础入库与权威口径。
- `native` / `fake` / `generic` 是否都被隔离在兼容或测试语义内，不会覆盖 `ces` 结果。
- `summary.scopes[]` 是否是多区域排障的唯一归属来源，而不是顶层聚合字段。
- `message` 是否已收敛为短文本，避免继续承担半结构化协议职责。

## §21 已知增强缺口

`sync_mode=hybrid` 下部分资源类型的详情增强存在已知缺口，**不影响** `sync_mode=ces` 的资源发现完整性（CES 基础资源仍正常入库）。完整缺口清单与修复方向见《华为云 CES 同步已知缺口与待办》([../docs/huawei-ces-sync-backlog.md](../docs/huawei-ces-sync-backlog.md))，主要包括：

- **EVS**（H1 已修复，2026-12）：CES `disk_name` 实际格式为「服务器ID-盘符」或「服务器ID-volume-卷ID」；hybrid 增强按原生卷 `attached_to`+`device`/`volume_id` 注册真实格式别名键命中（`evsNativeAliasKeys`），`volume_type/size_gb/attached_to/device` 等详情增强生效。未经真实云账号验收，留 dev 实测。
- **OBS**（H2 已修复，2026-12；ListBuckets 双 bug 2026-12-20 修复）：原生增强已落地——`huaweicloud-sdk-go-obs` 独立 SDK，endpoint 走 OBS 域名；ListBuckets 账号级接口不发送 `MaxKeys`、强制 `QueryLocation=true`，Location 缺失时逐桶 `GetBucketLocation` 兜底，再按 `bucket.Location==region` 过滤归属唯一；增强字段 `bucket_type/created_at`（存储类别/版本控制列举接口不可见，未虚构）；`ProviderRef`=桶名与 CES `bucket_name` 直接对齐。调用方式修正依据用户真实账号实测（81 桶：cn-south-1=79/cn-north-4=1/cn-southwest-2=1），平台端到端同步仍留 dev 复验。
- **ELB / CCE**：原生映射不产出 label，hybrid 增强为空跑。
- **CBR/NAT/VPCEP**（H3 已修复，2026-12）：原生增强已落地——NAT（`spec/status/router_id/internal_network_id/admin_state_up/created_at`，ProviderRef=网关 id 对齐 `nat_gateway_id`）、VPCEP（`service_type/status/vpc_id/created_at`，对齐 `vpcep_id`）、CBR（`vault_name/description/protected_resource_count`，存储库 id 对齐 `instance_id` 为语义假设）。**legacy SFS/APM 如实保留缺口**：`sfsturbo` 已作为独立产品线接入 native，但统一 SDK 仍无 legacy SFS 客户端；APM 无 CES 兜底维度匹配键不成立，且 cn-south-1 endpoint/API 可用性未确认。均未经真实云账号验收，留 dev 实测。
- **VPC（已修复）**：`SYS.VPC` 按 `dim_name` 拆分子类型后，EIP/带宽/子网/对等连接增强已生效。

## §22 native-first 实施记录（N1–N3 已落地，2026-12-19）

> `docs/adr-huawei-native-first-sync.md`（已定稿 v2）发现层切片 N1/N2/N3 已全部落地，
> 稳定契约口径已并入对应章节，本节仅作实施记录与索引，不作为注释引用入口。

落地内容与稳定章节归属：

1. **默认值翻转**（N3）：`sync_mode` 默认值已从 `ces` 翻转为 `native`——配置解析器、新账号创建落库（空 `extra_config` 显式写 `native`）、前端表单默认值与文案同步翻转。稳定口径见 §4/§11/§15；迁移与回退步骤见 `docs/huawei-ces-sync-runbook.md` 升级迁移章节。
2. **native 全类型化**（N2 + 2026-12-20 扩展）：29 类原生客户端逐类型枚举、逐类型独立预算 + 全局保险丝、逐类型明细 `type_results`/`type_attention`。稳定口径见 §8.3。
3. **逐类型 stale 权威**（N2）：`complete` 判定三要件与类型级截断语义。稳定口径见 §13.1。逐类型客户端分页/截断/重试经 httptest fixture 测试背书（`resource_client_pagination_test.go`）。
4. **CES 角色重定位**：指标、告警记录、告警规则链路不变恒走 CES（§5.2）；资产面 CES 分组口径降级为 `ces`/`hybrid` 显式可选模式。
5. **覆盖缺口**：`sfs`/`apm` 无原生客户端（如实保留）；CES-only labels 缺席缺口已由 N4a 覆盖增强恢复通道覆盖，见 §8.3/§10 与 §15.5；逐类型 EP 过滤矩阵（N4b）与 AI 拓扑编织（W 系列）排期见 ADR §5。
6. **CES 观测增强覆盖**（N4a，2026-12-19 落地）：`ces_overlay=true` opt-in 开关；native 发现后追加 CES 分组发现轮，白名单键空间 fill-if-absent 合并；EVS 别名键匹配代数与 hybrid 对称；失败只登记 `ces_overlay_error` 不污染 native 权威。稳定口径见 §10；测试背书 `adapter_ces_overlay_test.go`（索引/匹配键/合并纪律/端到端/opt-in 钉扎/失败降级 6 项）与批次 DTO 透传测试。
7. **资源覆盖扩展**（2026-12-20 落地）：新增 `sfsturbo`、`gaussdb_mysql`、`gaussdb_nosql`、`gaussdb_opengauss`、`dds`、`css`、`ddm`、`mrs`、`vpn`、`dns`、`cloudtable`、`er`、`smn` 13 类 native 客户端；修复 OBS `ListBuckets` 的 `MaxKeys`/`QueryLocation` 双 bug。稳定口径见 §5.1/§8.3/§12；fixture 背书 `resource_client_expansion_test.go` 与 `resource_ep_filter_test.go`。**首轮 live 验收（2026-12-20，批次 sync-1230da44）**：28/29 类 complete，OBS 79 桶与真机一致，新类型入库量逐项符合账号现状；暴露并修复 3 项第一层问题（sfsturbo 显式 `limit` 被网关拒绝改为省略 + `count` 翻页、DCS 多 IP `private_ip` 列溢出/不刷新改首 IP 投影 + 四路径刷新、eip/bandwidth/subnet/peering 误分类改 `network`），**2026-12-21 live 复验通过**（部署 `0871adb`，批次 `sync-1b62f016` success）：29/29 类 complete、discovered=persisted=1962、failed=0、stale 零波动，三项修复逐项实证，明细见 `docs/huawei-ces-sync-backlog.md` §2A。
