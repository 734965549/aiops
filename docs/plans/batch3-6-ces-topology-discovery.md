# 批次 3.6 细化子计划：CES 拓扑自动发现（ELB/CCE 增强 + 关系发现）

> 范围来源：`docs/huawei-ces-sync-backlog.md` 缺口 2 + 待办 1/2；总计划"3.6 CES 拓扑自动发现（需真实云账号验收）"。

## 现状关键事实

- hybrid 增强对 ELB/CCE **空跑**：`mapELBLoadBalancer`/`mapCCECluster` 不产出任何 Labels，enrichedCount 不增
- CMDB 拓扑派生已落地但只吃已验证 label 字段（vpc_id/subnet_id/attached_to/bandwidth_id/peering）
- 铁律：**不按名称、IP 或同 VPC 猜边**；无法唯一解析时显式计数
- EVS 增强匹配键不成立（disk_name 真实格式与卷名无交集），backlog 标注"修复方向待定、不在当时范围"

## 切片设计

### 3.6a ELB/CCE 增强 label 修复（前置基础）
- ELB：`mapELBLoadBalancer` 产出已验证字段（vip_address/vpc_id/type/provisioning_status 等，以 SDK 真实响应结构为准）
- CCE：`mapCCECluster` 产出已验证字段（cluster_type/version/vpc_id/subnet_id/status/endpoint 等）
- enrichedCount 恢复计数语义；测试用 SDK 真实形状 fixture
- 验收边界：字段集以 SDK model 实际存在字段为准，未经真实云账号验证的在 backlog 如实登记

### 3.6b ELB 关系自动发现（listener/pool/member 链）
- ELB listener/pool/member 原生 API client（若 SDK 覆盖）+ 资源入库或关系边派生
- 边方向：ELB → listener → pool → member(ECS)；member 关联键必须来自 pool member 的实例 ID 字段（已验证），不猜 IP
- 关系写入走既有 cloud_sync 边派生机制或显式 relation 表（设计决策点②）
- 端点无法唯一解析时显式计数（沿用既有口径）

### 3.6c CCE 关系自动发现（Ingress → Service → Pod）
- 同 3.6b 模式；K8s 对象链需 CCE API 权限与字段验证
- **风险**：CCE K8s API 需要 kubeconfig 或集群内访问，华为 CCE API 是否直接暴露 Ingress/Service/Pod 待验证——若不可行降级为 cluster/node 级关系并如实登记

### 3.6d Inspection evidence 拓扑接入（待办 2）
- 巡检证据采集接入 CMDB 拓扑上下文（应用→资源→云关系链）
- 体量视 3.6a-c 消耗决定，可降级为后续批次

## 关键决策点（待用户确认）

1. **EVS 匹配键修复是否纳入本批**：backlog 标注修复方向待定（需改用真实 disk_name 格式或 volume_id 维度）。纳入则增加不确定性调研；不纳入则维持现状登记
2. **关系存储语义**：沿用查询时实时派生（现状 cloud_sync 边模式）vs 同步时物化 `asset_resource_relation` 行。前者无迁移、逻辑集中；后者查询快但引入一致性维护
3. **3.6d 巡检证据接入是否本批必做**：体量较大，建议按 a-c 消耗决定或降级后续

## 诚实边界（契约/backlog 登记）

- 全部增强与关系发现**无真实云账号验证**——单测基于 SDK 响应 fixture，dev 环境实测为最终验收
- 华为 SDK 对 ELB listener/pool/member 与 CCE K8s 对象的 API 覆盖度未验证，实施中若缺失如实降级
- 不猜边铁律不变：任何无法唯一解析的端点显式计数而非省略或臆造

## 验证

- 每片：mapper/ enrichment/派生单测（fixture 驱动）+ 全量 go test/build + 架构检查
- backlog 与契约同步更新增强字段汇总表


## 执行结果登记（2026-12-05）

- 3.6a/3.6b/3.6c 已落地并提交（mapper 修复、ELB member 链、CCE node 链降级方案）。
- **3.6d 初降级后已于 3.7d 完成前置解锁并实施**（finding Detail 拓扑上下文摘要）；原降级说明：：调研发现巡检证据链仍是半脚手架（`executeRun` 中 service 取 ApplicationIDs[0]、region 硬编码 cn-north-4、证据按服务名而非资源 ID 绑定），拓扑接入需先修复范围解析与资源绑定机制，体量超出本批剩余容量。降级至 3.7 之后独立排期，前置依赖：证据范围解析真实化 + 资源绑定机制。
