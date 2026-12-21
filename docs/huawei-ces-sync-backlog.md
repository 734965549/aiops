# 华为云 CES 同步已知缺口与待办

> 本文档记录华为云 CES 资源同步的已落地进度、已知增强缺口与后续待办。大部分缺口仅影响 `sync_mode=hybrid` 的详情增强覆盖面，按需排期；少数缺口（如 `resource_level`/dimension 级资源组，见第 4 节）涉及 CES 发现与 stale 边界，已修复。稳定的接口与状态机定义见《华为云 CES 同步稳定契约》([../ops/huawei-ces-sync-contract.md](../ops/huawei-ces-sync-contract.md))。

> **native-first 状态（2026-12-19，N1–N3 已落地；2026-12-20 扩展至 29 类）**：`docs/adr-huawei-native-first-sync.md` 发现层切片全部完成——`native` 已扶正为默认模式（29 类逐类型原生发现、逐类型独立预算、`type_results` 逐类型明细），`ces`/`hybrid` 保留为显式可选模式。影响本文档口径的关键变化：
>
> - 缺口 3 的 legacy `sfs`/`apm` 从"hybrid 增强缺口"升级为**默认模式的覆盖缺口**（native 无客户端不枚举，需要者钉 `hybrid`）；
> - NAT/VPCEP/CBR 等原为 hybrid 增强修建的客户端，已成为 native 默认路径的发现客户端（H3 投入被 native-first 直接继承）；
> - CES-only labels（`ces_status`/`tag.*`/`resource_group_*`）在 native 模式缺席，属新增如实缺口，由后续 N4 切片（CES 观测增强，按键值合并且不覆盖 native labels）补齐；
> - 迁移与回退步骤见 `huawei-ces-sync-runbook.md` §7。

## 1. 实现进度总览

### 阶段 1：P0/P1 CES-only 资源发现（已落地）

- CES resource client、`ListResourceGroups` 分页、资源组选择策略、`ShowResourceGroup` 解析 `product_names`、`ListResourceGroupsServicesResources` 分页均已实现。
- mapper 和 namespace 映射表已实现（见稳定契约 §9.3）。
- CES `tags` 已解析并持久化为 `tag.<key>` label（数量上限 20、key/value 长度截断、敏感 key 过滤），见 §9.1。
- CES `status`/`event_status` 已写入 `ces_status`/`ces_event_status` label 持久化到 `asset_resource.labels`，见 §9.1/§15.5。
- 全量同步端口 `CloudFullSyncPort.ListAllResources`（观测层）+ `CloudDiscoveryPort.ListAllResources`（资产层）已落地，避免受 `limit <= 500` 限制。
- `SyncService.TriggerSync` 对 `huawei_cloud + ak_sk` 默认走 `sync_mode=ces`。（**2026-12-19 注**：native-first N3 已翻转——默认走 `native`，本行仅记录阶段 1 交付时点的行为。）
- 保留 `auth_type=none` fake 同步。
- 同步批次 message 输出 scope 摘要：`region=cn-south-1 group=全部资源 ces_total=1614 discovered=1614 upserted=1614 failed_scopes=0`。
- 成功 scope 维度从旧路径的固定 `region/resource_type` 调整为 CES 返回的成功 `region/cloud_resource_type`。
- stale 标记只对成功 scope 生效（见稳定契约 §13.1）。
- 前端批次列表保留 message tooltip。
- 批次摘要字段已统一为 `sync_mode / resource_group_name / resource_group_id / projects / regions / ces_total / raw_fetched_count / mapped_count / unique_discovered_count / persisted_count / completed_count / duplicate_count / persist_failed_count / discovered_count / failed_scopes / enriched_count / enrichment_failed_count / enrichment_failed_types / enrichment_warnings / enrichment_stage_error / writeback_failed_count / unknown_namespace_count / invalid_resource_count / max_resources_reached / product_names_empty / query_failed_types / conversion_failed_types / resource_group_count / dimension_group_count / group_coverage_mismatches / scope_incomplete`，旧的 `invalid_count`、`conversion_failed_count`、`resource_group`、`project_id` 等旧命名不再作为新协议字段。

### 阶段 2：P2 Native API enrichment（部分落地）

- 已落地 `sync_mode=hybrid` 路由：先执行 CES 指定资源分组发现，再对 CES 返回的 ECS/CCE/RDS/ELB/EVS/VPC/DCS/DMS 资源按类型调用原生 API 增强（CCE/ELB 原生映射暂不产出 label，见下文缺口 2）。`SYS.VPC` 已按 `dim_name` 拆分为 eip/bandwidth/subnet/peering/vpc 子类型，hybrid 对 EIP/带宽/子网/对等连接增强命中。
- 已落地 ECS label 增强：`private_ip`、`flavor`、`vpc_id`、`az`。
- 已落地 RDS label 增强：`private_ip`、`vpc_id`、`subnet_id`、`flavor`。
- label 合并只新增缺失字段，不覆盖 CES 已有 label；增强失败记录到 `EnrichmentFailedTypes`，批次 message 追加 `enriched=N enrichment_failed=type1,type2`。
- 已落地 label 落库：迁移 `0025` 为 `asset_resource` 增加 `labels JSONB` 列；`domain.Resource` 与 `resourceModel` 增加 `Labels` 字段；`SyncService.upsertCloudResourcesWithFallback` 把 `CloudResource.Labels` 写入 `Resource.Labels`；`updateCloudSync` 每次同步整体覆盖 labels，避免陈旧 label 残留。
- label 持久化已有真实 Postgres 往返测试覆盖（`TestResourceRepository_UpsertCloudSyncLabelsRoundtrip`）。
- CES `namespace/dim_name/resource_group` label 仅在 `sync_mode=ces/hybrid`（默认 ces）路径由 `mapCESResource` 产出；`sync_mode=native` 路径不产出 CES label。排查“DB labels 为空”时优先确认账号 `sync_mode` 与数据是否 `0025` 之前的旧行。
- 已落地 RDS `resource_type` 修正：`mapCloudResourceToAssetFields` 将 `rds` 映射为 `database`，对齐稳定契约 §9.3；`SYS.RDS` 不再被存成 `service`。
- 已落地云资源唯一键加 region：迁移 `0026` 重建 `idx_asset_resource_cloud_key` 为 `(integration_account_id, cloud_resource_type, cloud_resource_id, region)` 部分唯一索引；`CloudResourceKey` 增加 `Region`。Repository 查找键接入（`FindByCloudKey` 的 WHERE 与 `UpsertCloudSync` 构造 key 带 region）已补齐，避免多区域同类型同 ID 互相覆盖。
- 资源 DTO 已暴露 `labels` 字段，前端资源列表与详情已展示 labels。
- 已落地 DCS/DMS 原生增强客户端；EVS 客户端已实现但 hybrid 匹配键不成立（见缺口 4）；VPC 子资源（eip/bandwidth/subnet/peering）客户端与 mapper 已实现且匹配键成立。`supportedCloudResourceTypes` 追加 `evs/vpc/dcs/dms/eip/bandwidth/subnet/peering`；`resource_client.go` 新增 `listEVS/listVPC/listDCS/listDMS/listEIP/listBandwidth/listSubnet/listPeering` 及对应 SDK client。
- 已落地 stale 门控修正（稳定契约 §13.1）：`ConversionFailedTypes`、per-type upsert 失败跟踪、`SuccessfulTypes − ConversionFailedTypes − persistFailedTypes`。
- 已落地同类型多 scope 部分失败修正（稳定契约 §13.1）：`QueryFailedTypes`，任一 scope 失败时把对应类型记入并从 `SuccessfulTypes` 剔除。批次 message 增加 `query_failed_types=...`。
- 已落地 native 兼容路径修正（稳定契约 §8.3）：`listAllResourcesNative` 显式遍历 `legacyNativeResourceTypes`（固定旧 4 类）逐类调用；EVS/VPC/DCS/DMS 详情增强仅 `hybrid` 模式。
- 已落地账号配置快照冻结（稳定契约 §13.2）。
- 已落地批量 upsert + chunk 租约校验（稳定契约 §13.3）。
- 已落地同账号并发同步互斥（稳定契约 §18.1）。
- 已落地 hybrid 两阶段拆分（稳定契约 §8.2）：`listAllResourcesHybrid` 仅做 CES 发现与基础 upsert；增强独立为 `CloudEnrichmentPort.EnrichAllResources`（provider 实现），由 SyncService 在基础落库后调用，并通过 `PatchCloudSyncLabelsBatchWithLease` 带租约回写 labels。增强失败只置 `partial` 并分别记录 `EnrichmentFailedTypes` / `EnrichmentStageError` / `WritebackFailedCount`（不递增 `EnrichmentFailedCount`，保持不变式），不影响基础计数与 stale 门控。

### 阶段 3：P3 Hybrid topology / inspection（部分落地，后续待办）

- `region_projects` 已落地：放入 `extra_config` JSON，无需新增 DB 列。
- 后端 `SyncModeConfig`/adapter/契约已落地；前端接入表单已暴露 `region_projects`/`sync_mode`/`resource_group_name`/`resource_group_id`/`enterprise_project_id`/`max_resources` 等配置项。
- 每个 region 使用对应 project_id 创建 CES client 已落地。
- batch summary 按 region/project 聚合已落地：`SyncBatchSummaryDTO` 新增 `scopes[]`，每个 scope 保留单 `region/project/resource_group` 组合的明细。旧顶层聚合字段保留作兼容；多区域排查必须读取 `scopes[]`。审计 payload 并未同步包含完整 `scopes`，该差距见第 5 节。
- CMDB 拓扑已落地：应用资源归属实时派生，`asset_resource_relation` 支持跨应用手工关系、权限审计和删除保护；根资源 1–3 层链路、完整路径高亮与全景力导向可用。查询时按已验证 `vpc_id` / `subnet_id` / `attached_to` / `bandwidth_id` / Peering 字段派生 `cloud_sync` 边，端点无法唯一解析时显式计数，不使用 fake 观测拓扑或猜测关系冒充 CMDB。

后续待办：

1. ~~扩展云资源自动关系发现~~（已于 2026-12-05 落地 v1，批次 3.6b/3.6c）：
   - ELB：同步侧按 pool 采集 member 的 `InstanceId`（空=非真实设备成员，跳过不猜边）→ `member_instance_ids` label（上限 50/池 100/全局调用预算 100，截断标记 `member_fetch_incomplete`）；查询时派生 ELB `routes_to` ECS 边。
   - CCE：**降级登记**——CCE 管理 API 不暴露 Ingress/Service/Pod（需 kubeconfig 直连 apiserver，另一套凭据模型，未纳入）；落地 cluster→node 链：`Node.Status.ServerId` → `node_instance_ids` label（上限 100/预算 50），派生 CCE `depends_on` ECS 边。
   - 3.6a 顺带接通：ELB/CCE 的 vpc_id/subnet_id 派生边（规则表此前未覆盖 cce，elb vpc 边随 label 落地自动生效）。
   - 全部未经真实云账号验收，留 dev 实测。
2. ~~将拓扑和资源详情接入 Inspection evidence~~（已落地）：拓扑侧 3.6d（2026-12）起 finding Detail 附服务归属应用的 cloud_sync 派生拓扑边摘要（只读已物化边，每发现至多 3 条）；资源侧 N7（2026-12-07）起 metrics 检查按 CMDB 应用关联资源 cloud_resource_id 构造真实维度采集并经 dimension_target 归因；完整拓扑视图仍在资产拓扑页。
3. ~~支持按资源类型、region、应用、告警状态触发巡检策略~~（已落地）：W1a（2026-12-06）起告警 firing 后置钩子自动触发巡检，匹配账号/资源类型/应用三维；W1g（2026-12-08）扩展 severities/regions 两维触发筛选；契约 §6.7 登记。

## 2. 前端状态与后续待办

以下能力后端接口/`extra_config` 已就绪，前端已完成接入账号表单的基础对接，剩余展示能力列入后续前端演进待办：

1. **接入表单已暴露 `extra_config` 配置项**（[../web/src/views/integrations/index.vue](../web/src/views/integrations/index.vue)）：
   - `sync_mode`（ces/hybrid/native 选择器，默认 ces）
   - `resource_group_name`（占位提示“全部资源”，留空提交即未指定；后端按默认候选名回退）
   - `resource_group_id`（可选，指定后优先，未配置 region 专属资源组时作为回落值）
   - `enterprise_project_id`（可选，支持 `all_granted_eps`）
   - `max_resources`（默认 20000，单区域单次同步保护上限；多区域账号按区域独立计额）
   - `region_projects`（region → project_id 映射数组，表单按 `region=xxx,project_id=xxx[,resource_group_id=xxx[,resource_group_name=xxx]]` 每行录入；每项可选填 `resource_group_id` / `resource_group_name` 按 region 解析资源组，空值或未配置时回落全局值）
   - 上述字段写入 `extra_config` JSON；编辑时回显现有配置；未填写新凭据时不提交 `credential`；保留后端返回的未知 `extra_config` key。
2. **资源 labels 已暴露与展示**：
   - 后端 `ResourceDTO` 已返回 `labels` 字段，前端资源列表与详情页已展示 CES `namespace/dim_name/resource_group` 及已生效增强字段（ECS `private_ip/flavor/vpc_id/az`，RDS `private_ip/vpc_id/subnet_id/flavor`，DCS `engine/capacity_gb`，DMS `engine/spec_code`，EIP `public_ip/private_ip/bandwidth_id`，Bandwidth `size_mbps/share_type`，Subnet `cidr/gateway_ip/vpc_id/az` 等）。
   - ~~EVS 当前仅展示 CES 基础 labels~~（已翻正并**活体验收闭环**，2026-12-09）：H1 修复 + X10 `/dev/` 前缀归一化后实测命中 596/707（84%），未命中 111 条全量分箱证实均为已删服务器/已删盘的 CES 残留维度（数据面预期行为非缺陷，定案见 documentation-review EVS H1 闭环登记）。
   - 后续仅需继续优化 labels 分组、排序和批量排查体验，并保持 `web/src/api/README.md` 同步。
3. **同步批次摘要展示**：批次列表 `message` tooltip 已保留；后端 `SyncBatch` DTO/API 已返回正式 `summary` 对象，批次详情页优先读取 `summary` 展示 `ces_total/discovered_count/failed_scopes/enriched_count/enrichment_failed_types`，仅对旧数据保留 `message` 解析兜底。`message` 不再作为新数据的半结构化协议。
4. ~~**OBS 原生增强**~~ **已于 2026-12 修复（批次 H2）**，ListBuckets 调用方式双 bug 于 2026-12-20 再修复：`listOBS`/`mapOBSBucket` 已落地；早期活体验收把 500 归因于华为服务端，2026-12-20 用户真机对照证实平台传 `MaxKeys=100` 会稳定触发 500，且未设 `QueryLocation=true` 时 Location 为空导致 region 过滤误杀。现已改为不传 MaxKeys、强制 QueryLocation，Location 缺失逐桶 `GetBucketLocation` 兜底；真实账号 81 桶分布 cn-south-1=79/cn-north-4=1/cn-southwest-2=1，平台端到端同步待复验。

## 2A. native 资源覆盖扩展（2026-12-20 已落地；2026-12-21 live 复验通过）

用户用平台配置的华为云只读 AK/SK 对真实账号做了 SDK/API 对照（凭据未落盘），确认账号权限足够，主要缺口是平台未注册客户端与 OBS 调用方式 bug。本轮已落地：

- 新增 native 类型 `sfsturbo`、`gaussdb_mysql`、`gaussdb_nosql`、`gaussdb_opengauss`、`dds`、`css`、`ddm`、`mrs`、`vpn`、`dns`、`cloudtable`、`er`、`smn`，native 类型总数 16 → 29。
- 修复 OBS `ListBuckets` 双 bug：不传 `MaxKeys`、强制 `QueryLocation=true`、Location 缺失逐桶兜底。
- 真实账号存在量（用户实测）：SFS Turbo 1、GaussDB MySQL 1、GaussDB NoSQL 1、CSS 3、MRS 3、VPN 1 网关+2 连接、DNS 5 public+33 private、CloudTable 1、ER 1、SMN 111、OBS 81。GaussDB openGauss/DDS/DDM 当前为 0 但接口可用。
- 保留边界：legacy SFS 无统一 SDK 客户端；APM 在 cn-south-1 endpoint/API 可用性未确认；LTS 日志组自动发现未纳入本次资产类型扩展；~~DNS public zone 多区域副本~~（已于 2026-12-21 多区域收口修复，见 §2B）。

**首轮 live 验收（2026-12-20，203 部署 `992b1e9`，批次 `sync-1230da44`，账号 `native`+`ces_overlay=true`）**：

- 29 类全量登记、28 类 complete；`discovered=1960`、`persisted=1957`；active 资产 1706 → 1924；`ces_overlay_matched=1165`（OBS overlay +23）。OBS 修复实证：`obs` 转 complete、79 桶入库与真机 cn-south-1 一致，labels 含 `bucket_type`/`created_at`。13 个新类型入库量与账号现状逐项一致（`gaussdb_mysql=1`/`gaussdb_nosql=1`/`css=3`/`mrs=3`/`vpn=3`/`dns=38`/`cloudtable=1`/`er=1`/`smn=111`；`dds/ddm/gaussdb_opengauss=0` 符合账号现状）；新类型 `resource_type` 全部符合契约 §9.3。
- 暴露 3 个第一层问题，均已修复并 **live 复验通过**（2026-12-21，部署 `0871adb`，批次 `sync-1b62f016` success）：29/29 类 complete、discovered=persisted=1962、failed=0、active 1924→1929、stale 1241 无波动；sfsturbo 入库 `qys-prod-sfs1`；DCS 29/29 active 且 private_ip 列 29/29 为首 IP 投影；eip/bandwidth/subnet/peering 全部 network；Postgres 回归测试在 203 live DB 实测 PASS。非阻塞遗留：历史 stale 行 eip 92/bandwidth 91 仍带旧 service 分类（stale 不被同步触碰，属一次性数据修复候选）：
  1. **`sfsturbo` query_failed**——显式 `limit=1000` 被网关拒绝 `APIGW.0106 too large`（文档宣称 0~2000 与真实行为不符）。修复：请求不携带 `limit`（真机探针已验证形状），首页不携带 `offset`，翻页改用响应 `count` 总数 + 空页双终止。
  2. **DCS 3 条持久化失败**——集群实例 `labels.private_ip` 为逗号分隔多 IP（实测 79/314/411 字符），整串写入 varchar(45) 溢出；且 `private_ip` 一等列在 update/批量 upsert/hybrid patch 三路径从不刷新（存量 11/26 DCS 行列为空即此因）。修复：列投影首 IP（单 token 超宽置空不截断）、labels 保留完整串、四条写入路径全部刷新列。如实登记召回缺口：非首 IP 不能经列等值命中，多 IP 全量匹配（数组列）留待后续架构增强。
  3. **`eip`/`bandwidth`/`subnet`/`peering` 误分类 `service`**（老问题，非本批次引入）——`mapCloudResourceToAssetFields` 缺分支，契约 §9.3 要求 `network`；live 数据 eip=189/bandwidth=191/subnet=23/peering=51 全部误分类。修复后存量行随下一轮同步自动纠正（update 路径重写 `resource_type`），无需迁移。
- 已知边界（未处理）：旧 `gaussdb` 类型资产 1 条 active 不在 29 类白名单内，native 不扫描也不置 stale——属逐类型门控天然保守的预期行为。

## 2B. 多区域正确性收口（2026-12-21 已落地；真实双区域 live 验证未做）

用户多区域分析结论：配置能力（regions 数组 + region_projects）与同步主循环早已具备，但正确性闭环不完整。本轮按建议最小补齐顺序落地了第 1~5 项（第 6 项产品决策留待用户）：

1. **P0 账号级数据权限首 region 缺陷**：AI 证据采集（`ai/infrastructure/identity/account_access.go`）、告警账号绑定（`alert/infrastructure/identity/account_access.go`）、观测证据查看（`observability/infrastructure/identity/evidence_access.go`）三处从只校验 `regions[0]` 改为与资产同步 `checkSyncAccountScope` 同一参照——`owner_team` 与每个 region 逐一校验、任一越权即 403。`ListCloudResourcesForAgent` 授权/过滤一致性：指定 region 单点校验+单点过滤（逃生口）；未指定时逐 region 严格校验且查询收敛到配置区域集合（zombie 行不随无过滤查询返回）；`DiscoveryAdapter` 预检按查询 region 对齐，不阻塞逃生口。
2. **P0 连接探测逐 region**：AKSK 逐 region 用 region_projects 解析后 project_id 独立 CES 探测；agency 逐 region IAM endpoint。聚合：全过 ok / 部分 degraded / 全败 failed，逐区域明细编码进 message（脱敏）。单区域消息形状不变。
3. **P0 DNS public zone canonical**：账号级全局资源只在规范区域（配置区域字典序最小者）入账；非规范区域跳过公网子查询（含 API 调用），不污染 dns 类型 complete 语义；存量副本下轮同步自愈 stale。语义假设如实登记：内网 zone 按区域入账基于"区域属性资源"判定，未经真实双区域实证。
4. **P0 区域移除资产生命周期**：批次 finalize 把 region 不在账号当前配置集合内的 active 云同步行统一标 stale（lease 保护，配置事实独立于扫描成败；regions 为空保守不动作）。移除区域不再永久残留。
5. **P1 region_projects 后端校验**：映射 region 必须属于账号生效区域集合；region/provider 变更未显式更新 extra_config 时对存量配置按新区域再校验（移除区域残留悬空映射被拦截，须同请求一致更新）。`summary.scopes[]` 新增 `project_id_source`（explicit/fallback），成功 scope 与失败 scope（planned 补齐）口径一致。

**双区域集成测试已钉扎**（fixture/集成层）：`TestAdapterNativeMultiRegionProjectIDRouting`（逐 region project 路由 + project_id_source）、`TestAdapterNativeMultiRegionCanonicalHints`（canonical hints 传播）、`TestListDNSNonCanonicalRegionSkipsPublicZones`（公网子查询整体跳过）、`TestSyncService_DualRegionScopesAndIndependentStale`（scopes/独立 stale）、`TestSyncService_DualRegionFailureIsolation`（失败隔离：成功 region stale 照常、失败 region 不 stale、partial、失败 scope 带 planned project 信息）、`TestSyncService_RemovedRegionRowsMarkedStale`（区域移除生命周期）。

**单区域 live 复验（2026-12-21，203 部署 `9ca023fe`）**：连接测试单区域旧消息形状不变（`status=ok`/`message=ok`）；native 同步批次 `sync-145d9273` success——29/29 complete、discovered=persisted=1964、failed=0、stale 1241 无波动、DNS active 38 与基线一致；无 `region_projects` 账号摘要正确暴露 `project_id_source=fallback`。`created=2` 为云端真实变化（ECS/EVS 各 +1）非回归。单区域零回归实证完成。

**未做/留待后续**：

- **真实双区域 live 验证**（验收清单 2.3.11e）：两个真实 region + 两个 project_id 账号端到端跑通，含内网 zone 区域属性假设实证。当前全部结论来自 fixture/集成测试；单区域验收结论不受影响。
- **部分区域用户可用性权衡**（如实登记）：严格逐 region 语义下，只覆盖部分区域的 region 粒度数据范围用户对多区域账号的账号级操作整体 403——这是保守安全的刻意选择；`resources.list` 指定显式 region 是逃生口。若产品需要放宽（如按通过区域过滤证据/账号选择器可见性），属后续产品决策。
- **P1-6 LTS/APM/巡检首 region 默认**、**P1-7 多区域同步规模与超时**（30 分钟硬超时按 region 串行放大的风险）、**P2-8 跨区域拓扑隔离**（跨 region 边不产生，可接受边界或单独立项）、**P2-9 端点模板**（`{service}.{region}.myhuaweicloud.com` 无覆盖表；未开通服务表现为 query_failed 使批次 partial）——均未处理，按用户决策范围外。

## 3. P2 增强缺口（非阻塞，按需）

> 以下缺口不影响 P0/P1 CES 指定资源分组发现与入库，仅影响 `sync_mode=hybrid` 的详情增强覆盖面，按需排期。

### 缺口 1：OBS 原生增强未落地

**已修复（批次 H2，2026-12；调用方式双 bug 2026-12-20 修复）**：引入 `huaweicloud-sdk-go-obs` v3.26.6（发布于 2026-07，满足供应链账期约束）；`obs_client.go` 实现 `listOBS`/`mapOBSBucket`——endpoint 走 OBS 域名（`obs.{region}.myhuaweicloud.com`），ListBuckets 账号级接口不传 `MaxKeys`、强制 `QueryLocation=true`，Location 缺失逐桶 `GetBucketLocation` 兜底，再按 `bucket.Location==region` 过滤保证多区域轮询归属唯一；已验证增强字段 `bucket_type/created_at`（存储类别/版本控制列举接口不可见，未虚构）；`ProviderRef`=桶名与 CES `bucket_name` 直接对齐。`supportedCloudResourceTypes` 追加 `obs`。错误映射覆盖 ObsError 认证/授权语义。fixture 测试 `TestAdapterHybridEnrichmentOBSMatch` 与 OBS 请求形状/缺 Location 兜底回归已落地；真实华为云端到端同步待复验。

### 缺口 2：ELB / CCE 增强实际无效果（已于 2026-12-05 修复，批次 3.6a）

- `resource_mapper.go` `mapELBLoadBalancer` 和 `mapCCECluster` 都不产生 `Labels`。
- `enrichResources` 按 `ProviderRef` 匹配原生资源后，因原生资源 `Labels` 为空，合并循环不写入任何字段，`enrichedCount` 不增加。
- hybrid 模式仍会调用 ELB/CCE 原生 List API，但合并不到任何 label，增强对这些类型是空跑。

**修复内容（批次 3.6a）**：`mapELBLoadBalancer` 产出 `vip_address/vpc_id/vip_subnet_cidr_id/listener_ids/pool_ids`（listener/pool 上限 20，为 3.6b 关系派生备料）；`mapCCECluster` 产出 `cluster_type/version/flavor/az/vpc_id/subnet_id`（vpc/subnet 取自 Spec.HostNetwork 已验证字段）。回归测试 `TestAdapterHybridEnrichmentELBNoLongerNoop` 验证 EnrichedCount 恢复计数；字段集未经真实云账号验收（留 dev）。

### 缺口 3：CBR/SFS/NAT/VPCEP/APM 无原生增强客户端

**部分修复（批次 H3，2026-12）**：NAT/VPCEP/CBR 三类型已落地——

- **NAT**：`nat_client.go` listNAT（nat/v2 ListNatGateways，marker 分页）+ mapNATGateway；已验证 label `spec/status/router_id/internal_network_id/admin_state_up/created_at`；ProviderRef=网关 id 与 CES `nat_gateway_id` 直接对齐。
- **VPCEP**：`vpcep_client.go` listVPCEP（vpcep/v1 ListEndpoints，offset 分页）+ mapVPCEndpoint；已验证 label `service_type/status/vpc_id/created_at`；列举响应无名称字段，Name 回落 id 未虚构。
- **CBR**：`cbr_client.go` listCBR（cbr/v1 ListVault，offset 分页）+ mapCBRVault；已验证 label `vault_name/description/protected_resource_count`；ProviderRef=存储库 id 与 CES `instance_id` 的对齐基于「监控实例即存储库」语义假设。
- fixture 测试 `TestAdapterHybridEnrichmentH3Match` 三类型命中验证；均未经真实云账号验收，留 dev 实测。 **活体验收更新（2026-12-09）**：hybrid 增强链实测跑通（enriched=1182）；ELB `routes_to` 拓扑边经 topology API 验证产出（查询时派生不落关系表）；CCE 因账号 CES 无 SYS.CCE 监控数据未产出，属环境数据面待确认。

**如实保留缺口**：

- **legacy SFS**：`sfsturbo` 已作为独立产品线接入 native；CES `SYS.SFS`（legacy SFS，dim share_id）仍无对应 SDK 客户端，保留缺口。
- **APM**：CES `SYS.APM` 无兜底维度（`preferredCESDimension` 为空），hybrid 匹配键不成立，无论 SDK 覆盖如何增强都无法命中；apm/v1 SDK 已用于 span/拓扑查询（非资源盘点），保留缺口。

> **native-first 影响（2026-12-19）**：native 默认模式同样不覆盖 `sfs`/`apm`（无原生客户端），ADR 决策 3 明确**不**为补齐这两类回流 CES 分组依赖——需要覆盖的账号显式钉 `sync_mode=hybrid`（分组发现 + 原生增强链不受影响）。native 模式下 29 类有客户端的类型逐类型枚举状态可从批次 `scopes[].type_results` 直接观察。

### 缺口 4：EVS hybrid 增强匹配键不成立（P1，已知缺陷）；VPC 已修复

**已修复（批次 H1，2026-12）**：`mapEVSVolume` 补 `device` label（Attachment.Device）；hybrid 增强按 `attached_to+device`/`attached_to+volume+volume_id` 注册 CES disk_name 真实格式别名键（`evsNativeAliasKeys`），不再依赖 ProviderRef 卷显示名。`TestAdapterListAllResourcesHybridEVSRealDimMatch` 翻正为命中断言。**活体验收闭环（2026-12-09）**：经 X10 `/dev/` 归一化后实测 84% 命中，残留全解释为数据面，见上。

- **VPC（已修复）**：`SYS.VPC` 按 `dim_name` 拆分为 `eip`/`bandwidth`/`subnet`/`peering`/`vpc` 子类型，新增原生客户端 `listEIP`/`listBandwidth`（eip/v2 SDK）/`listSubnet`/`listPeering`（vpc/v2 SDK）与 mapper `mapEIP`/`mapBandwidth`/`mapSubnet`/`mapPeering`。`ProviderRef` 对齐 CES 维度值（eip→publicip id、bandwidth→bandwidth id、subnet→subnet id、peering→peering id），`enrichResources` 按 type 分组 + ProviderRef 匹配，hybrid 增强对 EIP/带宽/子网/对等连接命中。`mapVPC`（native VPC 实体）保留不变，对齐 `vpc_id`。测试 `TestAdapterListAllResourcesHybridVPCSubtypeEnrichment` 验证 `EnrichedCount=2`（eip+bandwidth）。

  VPC 子资源增强 label（已生效）：
  - EIP `public_ip/private_ip/bandwidth_id/share_type/status/ip_type`
  - Bandwidth `size_mbps/share_type/charge_mode/status`
  - Subnet `cidr/gateway_ip/vpc_id/az/available_ip_count`
  - Peering `request_vpc_id/accept_vpc_id/status`

- **EVS（修复前原始分析，保留备查——H1 已按此方向修复）**：`mapEVSVolume` 取 `ProviderRef=vol.Name`（卷显示名称），试图对齐 CES `SYS.EVS` 的 `dim_name=disk_name`。但官方定义 `disk_name` 实际格式为「服务器ID-盘符」（如 `6f3a...-vda`）或「服务器ID-volume-卷ID」，并非卷显示名称。参考 <https://support.huaweicloud.com/usermanual-evs/evs_01_0044.html> 。两者无交集，`enrichResources` 永远匹配不到。H1 修复后不再依赖 ProviderRef 卷显示名，改按 `attached_to+device`/`attached_to+volume+volume_id` 别名键命中。

- **影响范围（修复前）**：不影响 `sync_mode=ces` 的资源发现完整性（CES 基础资源仍正常入库）；仅影响 hybrid 模式下 EVS 的 label 详情增强。H1 修复后该影响已消除（未经真实云账号验收，留 dev 实测）。VPC 子资源（eip/bandwidth/subnet/peering）增强已生效。

- **测试**：`TestAdapterListAllResourcesHybridEVSRealDimMatch` 用真实 dim 格式验证 EVS 命中（H1 翻正）；`TestAdapterListAllResourcesHybridVPCSubtypeEnrichment` 验证 VPC 子类型增强命中。

### 已生效增强字段汇总

| 资源类型 | 增强状态 | 增强 label 字段 |
| --- | --- | --- |
| ECS | 已生效 | `private_ip`、`flavor`、`vpc_id`、`az` |
| RDS | 已生效 | `private_ip`、`vpc_id`、`subnet_id`、`flavor` |
| DCS | 已生效 | `instance_name`、`engine`、`engine_version`、`capacity_gb`、`spec_code`、`private_ip`、`az`、`vpc_id`、`charging_mode`、`created_at` |
| DMS（Kafka） | 已生效 | `instance_name`、`engine`、`engine_version`、`spec_code`、`capacity_gb`、`private_ip`、`vpc_id`、`charging_mode`、`created_at` |
| DMS（RocketMQ） | 已生效 | `instance_name`、`engine`、`engine_version`、`spec_code`、`capacity_gb`、`az`、`vpc_id`、`charging_mode`、`created_at` |
| EIP | 已生效 | `public_ip`、`private_ip`、`bandwidth_id`、`share_type`、`status`、`ip_type` |
| Bandwidth | 已生效 | `size_mbps`、`share_type`、`charge_mode`、`status` |
| Subnet | 已生效 | `cidr`、`gateway_ip`、`vpc_id`、`az`、`available_ip_count` |
| Peering | 已生效 | `request_vpc_id`、`accept_vpc_id`、`status` |
| VPC（native 实体） | 已生效 | `ProviderRef=vpc id`，对齐 `dim_name=vpc_id` |
| EVS | 已生效（H1，2026-12） | `volume_type`、`size_gb`、`attached_to`、`device`（`attached_to+device`/`attached_to+volume+volume_id` 别名键命中） |
| ELB | 已生效（3.6a） | `vip_address`、`vpc_id`、`vip_subnet_cidr_id`、`listener_ids`、`pool_ids` |
| CCE | 已生效（3.6a） | `cluster_type`、`version`、`flavor`、`az`、`vpc_id`、`subnet_id` |
| OBS | 已生效（H2，2026-12） | `bucket_type`、`created_at`（存储类别/版本控制列举接口不可见，未虚构） |
| NAT | 已生效（H3，2026-12） | `spec`、`status`、`router_id`、`internal_network_id`、`admin_state_up`、`created_at` |
| VPCEP | 已生效（H3，2026-12） | `service_type`、`status`、`vpc_id`、`created_at` |
| CBR | 已生效（H3，2026-12） | `vault_name`、`description`、`protected_resource_count` |
| legacy SFS | 未落地 | `sfsturbo` 已作为独立产品线接入 native；legacy `SYS.SFS` 无对应客户端，仅 CES 基础信息 |
| APM | 未落地 | CES `SYS.APM` 无兜底维度，匹配键不成立，仅 CES 基础信息 |

> 以上 H1/H2/H3 与 3.6a 增强均经 fixture 测试验证命中，**未经真实云账号验收**（留 dev 实测）。

> 注意：DMS 与 DCS 的 `charging_mode` 数值语义相反（DCS `1=包周期`，Kafka/RocketMQ `0=包周期`），mapper 已分别处理，统一输出 `prepaid/postpaid`。

## 4. CES 发现层待办（非增强类）

### 待办 1：dimension 级资源组支持（已落地，2026-11-10）

- 官方 `ShowResourceGroup` API 的 `resource_level` 是**响应字段**（非查询参数），取值 `product`（云产品）或 `dimension`（子维度），见 https://support.huaweicloud.com/api-ces/ShowResourceGroup.html 。`product_names` 仅在 `resource_level=product` 时有意义。SDK `huaweicloud-sdk-go-v3 v0.1.201` 的 `ShowResourceGroupResponse.ResourceLevel` 已暴露该字段（`Value()` 返回字符串），`OneResourceGroupResp.ResourceLevel` 同样存在。
- **已落地**：代码按 `resource_level` 分流发现路径——product 级按 `product_names` 查询；dimension 级按已知 namespace 服务枚举（`cesNamespaceMappings` 全部 key，查询不带 `dim_name`）+ 资源实际 `dimensions[]` 映射，主维度按每服务优选维度表规范化（与 product 路径 `ProviderRef` 一致，跨组去重生效）。dimension 组不再被跳过、不记 `failed_scopes`、不置 `product_names_empty`、不触发区域级反向 stale（不是权威 scope，只走逐类型 stale）。完整规范见稳定契约 §8.4/§8.5/§8.5.1/§9.2/§13.1，方案与验收依据见 [huawei-ces-dimension-group-support-plan.md](huawei-ces-dimension-group-support-plan.md)。
- **组级覆盖对账**：逐组比对声明 `resource_statistics.total` 与实际拉取数，provider 层输出逐组 Warn 日志；dimension 组声明 total 大于实际拉取且差值不可解释（组内未知 namespace 服务未被枚举）时置 `scope_incomplete=true` 并给出 `group_coverage_mismatch=<组名>`，该 region 禁止任何 stale。
- **摘要新字段**：`dimension_group_count`（各 scope 求和）、`group_coverage_mismatches`；批次 message 追加 `dimension_groups=<N>` 与 `group_coverage_mismatch=<组名,...>`；前端新增 `Dimension groups` / `Coverage mismatch` 信号标签。零数据库迁移。
- **真实现状（实现后）**：真实账号 `acc-50843711-...`（cn-south-1）10 组（6 product + 4 dimension）全部覆盖，dimension 组约 1205 资源正常入库；全组成功时批次由 `partial` 变为 `success` 属预期改善。

## 5. 当前代码与历史契约差距（2026-11-23 复核）

以下项目与第 1–4 节所述主路径并不矛盾，但尚未达到早期契约的完整目标，需要独立排期和验收：

1. ~~**Sync 数据范围未完整接入**~~ **已于 2026-12-04 修复**：TriggerSync 按账号全部 region 逐一做 owner_team 数据范围校验，全部命中才允许触发。
2. ~~**审计生命周期未完整落地**~~ **已于 2026-12-04 修复**：独立 `sync_started/sync_finished/sync_reaped` 动作，终态 payload 含嵌套 summary/scopes。
3. ~~**触发人归因和周期 reaper 未落地**~~ **已于 2026-12-04 修复**：TriggerSync 写入 `triggered_by`；周期后台 reaper 已装配（`cmd/api`），回收过期 running 批次并写 `sync_reaped` 审计，actor 取原批次 triggered_by。
4. ~~**云应用命名仍有运行时差距**~~ **已于 2026-12-04 修复**：`ensureCloudApplication` 新建应用名改为契约格式 `<provider>-cloud-<account_id>`（`cloudApplicationName` 单一实现），与 0036/0038 迁移归一化口径一致；`TestSyncService_TriggerSyncCreatesCloudResources` 已补命名断言。
5. ~~**前后端排序能力不同步**~~ **已于 2026-12-07 修复**：后端排序白名单本已包含 `updated_at`，前端 `SORTABLE_RESOURCE_FIELDS` 补齐该字段（含 vitest 钉住），资源表更新时间列可服务端排序。

上述项目不能只通过修改契约关闭；补实现时应同时更新单元测试、E2E/专项验收、`ops/cloud-observability-contract.md`、`ops/huawei-ces-sync-contract.md` 和本清单。
