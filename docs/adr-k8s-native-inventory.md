# 原生 Kubernetes 资产盘点立项与架构决策记录 (ADR)

> 状态：**已立项，待实施**（2026-12-15）。决策来源：长尾缺口评审 `docs/long-tail-gaps-review.md` #9——用户对"原生 K8s 盘点是否立项"答复**立项**。
> 本文是立项文档：固定范围与边界、核对源码现状、给出可复用资产与切片计划；**本批不含代码实现**。需要用户确认的设计点集中在 §6，未确认前按各项"推荐默认"推进。

## 0. 目标与非目标

**目标**：满足工程需求 §4.4.2「支持 Kubernetes 集群、命名空间、Pod、Deployment、Service 管理」的**资产盘点**部分——把集群内的命名空间、节点、工作负载（Deployment/StatefulSet/DaemonSet）、Service 作为 CMDB 一等资产只读盘点，带关系边与同步生命周期，并闭合 L4c 登记的"K8s 集成落地前无自动 cluster 维度来源"。

**非目标（v1 明确不做）**：
- 任何 K8s **写操作**（扩缩容、重启、删除、apply）——真实变更仍只能走 Execution 状态机（`kubernetes_pod` 介体现状是只读 exec，不在本项目范围）；
- Pod 实体化——Pod 是瞬时对象，现有 Pod IP 时间版本清单（P1-2）已覆盖"IP→工作负载"诊断需求；工作负载只落 Pod 数量摘要；
- Secret / ConfigMap / 容器环境变量 / 命令 / 卷挂载 / annotation 全文——不读取、不落库、不进 Prompt；
- CRD、Ingress、HPA、PVC、Event、watch 增量同步——后续演进，见 §5 K6；
- 引入 client-go——见决策 3。

## 1. 现状事实（2026-12-15 源码核对）

| 能力 | 现状 | 证据 |
| --- | --- | --- |
| 资产模型 | `Resource` 已有 `resource_type`（自由文本 host/pod/service…）、`Namespace/Pod/Node`、`Source`、`IntegrationAccountID`、`CloudResourceID`、`Labels`、`SyncStatus(active/stale)`、`TrustLevel/Verified`；关系边 `depends_on/attached_to/located_in/routes_to`，带 `Origin/TrustLevel/EvidenceRefs` | `internal/asset/domain/asset.go`、`relation.go` |
| 集群级资产 | 仅经华为 CCE 同步得到**集群级**资源（`mapCCECluster`：cluster_type/version/flavor/vpc/subnet）；无 namespace/workload/service 实体 | `huawei-ces-sync-backlog.md`、`provider/huawei` |
| K8s API 只读客户端 | `CCEKubeClient`：CCE 网关 + IAM AK/SK 签名，GET `pods`/`replicasets`，分页（limit=500、≤40 页）、响应硬顶 32MB、只读 RBAC；**网关 endpoint 形态与签名接受度未经真实集群验证（E8）** | `observability/infrastructure/provider/huawei/cce_kube_client.go` |
| 周期观测范式 | `PodInventoryService`：`PodInventorySource` 端口（ListTargets/FetchPods）+ 版本表 + 保留期，装配层适配，asset 不 import observability 基础设施 | `asset/application/pod_inventory.go` |
| 集群凭据 | Integration 账号已支持 `provider=kubernetes` + `auth_type=kubeconfig`（kubeexec 批次 11）：Vault 解密链 fail-closed、`ParseKubeconfig` 静态形态校验、凭据明文不进日志 | `execution/infrastructure/kubeexec/credential.go`、`kubeconfig.go` |
| 同步生命周期 | `asset_sync_batch` + 账号级 running 互斥租约（0028）、stale reaper、`sync_scope`、批量 upsert chunk 租约校验（adr-huawei-ces-sync 决策 4/5/8） | `asset/application/sync_*.go` |
| 集群维度 | `asset_application.cluster` 自由文本、人工维护（L4c ADR §1.3），注明"待 Kubernetes 集成落地后再议自动采集" | `adr-global-context-switcher.md` §1.3 |
| 无 client-go | `go.mod` 无 `k8s.io/*`；kubeexec 的 WebSocket exec 与 CCE 客户端均为纯 REST/标准库实现 | `go.mod` |

**关键发现**：立项所需的三块地基——**集群凭据链（Integration kubeconfig 账号）**、**只读 REST 客户端范式**、**周期观测+同步生命周期范式**——仓库里都已存在。本项目的新增工作集中在"通用集群读取器 + 工作负载/服务实体映射 + 关系推导 + 展示"，而不是从零接入 K8s。

## 2. 决策

### 决策 1：范围——集群 / 命名空间 / 节点 / Deployment / StatefulSet / DaemonSet / Service

七类实体，`resource_type` 取 `k8s_namespace` / `k8s_node` / `k8s_deployment` / `k8s_statefulset` / `k8s_daemonset` / `k8s_service`（加 `k8s_` 前缀避免与现有 `pod/service` 自由文本语义混淆；`cluster` 以 Integration 账号为锚，不单独建实体）。Pod 不实体化（非目标）。

### 决策 2：接入路径——v1 只走 Integration `kubernetes + kubeconfig` 账号

一个集群 = 一个 Integration 账号（`provider=kubernetes`、`auth_type=kubeconfig`，与 kubeexec 同账号体系，**不新增凭据模型**）。CCE 集群同样可导出 kubeconfig，因此 v1 **不再依赖** 尚未经真实验证的 CCE IAM 网关通道（E8）；既有 Pod IP 清单继续走原通道，互不影响，后续可统一。

### 决策 3：客户端——纯 REST，不引入 client-go

与 kubeexec/CCE 客户端同口径：`net/http` + kubeconfig 提取的 bearer token 或 client 证书 + CA 校验，只发 `GET list`，`limit/continue` 分页，响应体与页数硬顶。理由：client-go 带来庞大的依赖与版本矩阵维护成本，而只读盘点只需 6 个 list 端点；纯 REST 的攻击面与供应链面最小。`ParseKubeconfig` 从 `kubeexec` 抽取为共享包 `pkg/kubeconfig`（asset 不得 import execution 基础设施），行为与测试原样迁移。

### 决策 4：数据落点——复用 `asset_resource`，新同步来源 `k8s_sync`

- `Source=k8s_sync`，`IntegrationAccountID`=集群账号，`CloudResourceID`=`<cluster_account_id>/<kind>/<namespace>/<name>`（以名称而非 `metadata.uid` 为稳定键：重建即换 uid，名称稳定才能保持资产连续性）；
- `Namespace/Node` 一等字段按资源填充；`Labels` 仅保留**白名单**键（`app`、`app.kubernetes.io/*`、`version`、`tier`、`environment` 等，可配置）与摘要（replicas/ready、selector、Service type/ports、镜像仓库域名而非完整镜像串、node 角色/kubelet 版本）；
- **Service ClusterIP 不写 `private_ip` 列**（该列是 IP 精确关联的权威入口，ClusterIP 非主机 IP，写入会制造误关联），放 `labels.cluster_ip` 供展示；
- 关系边（`Origin=cloud_sync` 同构的确定性来源，不进候选流程）：`located_in`（workload/service → namespace → 集群账号锚）、`routes_to`（Service → 选择器命中的工作负载，按 `spec.selector` ⊆ pod template labels 确定性推导）；
- 生命周期复用 sync batch、账号级互斥租约与 stale reaper；应用归属 v1 **不自动绑定**（`ApplicationID` 空，前端有"未归属"视图），按 label（如 `app.kubernetes.io/part-of`）**生成归属候选**，遵循 adr-cmdb-trust-provenance（自动通道不直接写确认态）。

### 决策 5：安全边界（沿用 P1-2 只读纪律并收紧）

- 最小 ClusterRole 文档化：仅 `get/list` on `namespaces、nodes、deployments、statefulsets、daemonsets、services`（及用于数量摘要的 `pods、replicasets`），**无 secrets/configmaps**；
- 只发 GET；不读/不落 env、command、args、volumes、annotation 全文；
- TLS 强制校验：kubeconfig 声明 `insecure-skip-tls-verify` 时**拒绝**（非显式 dev 开关不放行）；`server` 地址做 SSRF 校验（拒绝 loopback/link-local/云元数据地址，除 dev 开关），沿用 kubeexec 现有静态形态校验并补网络层校验；
- 响应硬顶 32MB、页数上限、单集群对象总数上限（超限如实标记 `truncated` 而非静默截断）；
- kubeconfig/token 明文不进日志、审计、错误文案；失败文案不含 server 地址之外的认证材料。

### 决策 6：运行形态——默认关闭的周期 worker + 手动触发

`K8sInventoryService`（与 `PodInventoryService` 同构：`KubeInventorySource` 端口由装配层适配）；配置 `asset.k8s_inventory_enabled`（默认 **false**，多副本只应在单实例启用）与 `asset.k8s_inventory_interval_s`（默认 3600）；同时提供手动触发入口复用资产同步权限与审计口径。

## 3. 与既有设计的衔接 / 冲突登记

- **kubeexec 介体**：独立、不改。盘点是只读资产面，kubeexec 是受控执行面；二者共享 Integration 账号与 `pkg/kubeconfig`，但授权面分离（盘点账号建议绑只读 kubeconfig，exec 账号单独）；
- **全局维度切换器**：`cluster` 维度槽位已预留（L4c）。K8s 盘点落地后，`asset_application.cluster` 可由"应用下 k8s_sync 资源所属集群账号名"派生**候选**，在应用详情提示采纳，**不静默覆盖人工值**；
- **拓扑**：`routes_to/located_in` 边进入既有拓扑展开（`topology_*`），无需新引擎；
- **AI**：`assets.get`/`resources.list` 自然可读新实体（经既有数据范围）；`workload.resolve` 与 `service_workload_binding` 在 K5 对接实体；
- **与 CCE 集群级同步的重叠**：CCE 集群级资源（`cloud_sync/cce`）保持不变；k8s_sync 的 namespace 以下实体通过集群账号与 CCE 集群资源按 `integration account → cloud cluster id` 手工/确定性关联（K5 评估，v1 不强绑）。

## 4. 风险与如实边界

- 无真实集群验证环境：全部实现按 `httptest` fixture 验证；**不得**在文档中声称已通过真实集群验收（同 E8 纪律），live 验收留 dev（建议 kind/minikube + 一个真实 CCE 集群各一轮）；
- 大集群（数万对象）：分页+总量上限+`truncated` 披露，不做 watch；首版接受分钟级延迟；
- 工作负载到 Service 的 `routes_to` 推导基于 label selector，存在"selector 命中但流量实际未到达"的语义偏差，边标注 `Origin` 与证据（selector 文本摘要），UI 不渲染为"已验证调用关系"；
- 自动归属候选质量依赖 label 治理，数据质量问题如实呈现为"未归属"。

## 5. 切片计划

| 切片 | 内容 | 迁移 | 验证 |
| --- | --- | --- | --- |
| K0 | 本 ADR 定稿 + 契约占位（`ops/asset-contract.md` K8s 盘点节：端口、字段、RBAC 清单、边语义、边界登记）；核实 CCE 集群资源名称字段口径 | 无 | 文档评审 |
| K1 | `pkg/kubeconfig` 抽取（行为与测试原样迁移）+ `KubeInventorySource` 端口 + REST 只读读取器（6 个 list 端点、分页/上限/403/超大响应/TLS/SSRF 拒绝） | 无 | httptest 全矩阵、`go test ./pkg/... ./internal/execution/infrastructure/kubeexec` 不回归 |
| K2 | 实体映射（白名单 labels/摘要）+ `K8sInventoryService`（upsert/stale/reaper/关系推导/归属候选）+ 单测 | 可能：`asset_sync_batch.sync_type` 扩展、`resource_type` 索引 | 服务层 fake 仓储 + PG 集成测试（无库 skip） |
| K3 | 默认关闭 worker 装配 + 手动触发 API + 审计 + 契约定稿 + E2E（fake 读取器） | 无 | HTTP 测试、E2E 脚本 PSParser |
| K4 | 前端：资产页 Kubernetes 视图（集群→命名空间→工作负载/Service 树与详情、未归属视图）+ 切换器 cluster 维度接线 + Vitest | 无 | `npm run build` + vitest |
| K5 | 联动：cluster 候选采纳、`workload.resolve`/`service_workload_binding` 对接实体、拓扑与 AI 工具核对 | 视对接而定 | 既有诊断回放不回归 |
| K6（后续，不在 v1） | CRD/Ingress/HPA/PVC、Pod 实体化、watch 增量、多集群并行与限流 | — | 另行评审 |

顺序依赖：K0 → K1 → K2 → K3 →（K4 ∥ K5）；K1 之前不改任何 asset 表结构。

## 6. 待用户确认的设计点（未确认前按推荐默认推进）

| # | 问题 | 推荐默认 |
| --- | --- | --- |
| Q1 | v1 是否只走 kubeconfig 账号通道（CCE IAM 网关通道不扩展） | 是 |
| Q2 | 节点（Node）是否纳入 v1 | 纳入，只读摘要（角色/kubelet 版本/就绪状态）；节点 IP v1 **不写入 `private_ip`**（该列是 IP 精确关联的权威入口，节点 IP 与已同步的 ECS 主机私网 IP 重叠会造成关联歧义，需另行评审），仅放 `labels.node_ip` 供展示 |
| Q3 | 未归属工作负载的处理 | `ApplicationID` 为空 + "未归属"视图 + label 候选，不强制归属 |
| Q4 | 周期 worker 默认间隔与开关名 | `asset.k8s_inventory_enabled=false`、间隔 3600s |
| Q5 | 真实验证环境 | dev 提供一个只读 kubeconfig 的测试集群（kind 即可）；无则全部按 fixture 登记"未经真实集群验收" |
