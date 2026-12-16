# 长尾缺口逐项评审（批次 L5g，分析交付物）

> 状态：**用户已决策 3 项（2026-12-15）**：#8 执行导出——**暂缓**（先不管）；#5 AI `propose`——**开放**（已实施，批次 L5h，契约 `ops/ai-contract.md` §10.12.3）；#9 原生 K8s 盘点——**立项**（`docs/adr-k8s-native-inventory.md`）。其余各项仍按本文建议维持。以下正文为决策前的评审原文，各项末尾登记决策结果。（原状态：待用户逐项决策，本文只给事实与建议，不含实施。）来源：执行中心评审（`docs/execution-center-review.md`）决策登记的同批要求——
> 对"mTLS / 熔断 / 多云 Adapter / Vault / 执行类 AI 工具 / SFS-APM / sqlcommenter / 归档导出 / K8s 深度"九项长尾缺口逐项评审。
>
> 调研方法：需求文档 × 源码 × 契约 × 既有评估文档四方核对（2026-12-15）。每项给出：现状事实（附证据位置）、缺口性质、选项、推荐与重估触发条件。
> 评审原则沿用项目宪章——AI 只建议、真实动作走 Execution 闭环；外部系统经适配器接入；不为"看起来完整"而堆没有需求驱动的基础设施。

## 总览

| # | 缺口 | 现状一句话 | 性质 | 推荐 | 需要用户决策 |
| --- | --- | --- | --- | --- | --- |
| 1 | Agent mTLS | Bearer token + TTL/轮换/吊销已落地，mTLS 评估后有意暂缓 | 有意暂缓 | 维持暂缓 | 否（触发条件未达成） |
| 2 | 熔断 | 无熔断组件；入口限流/超时/降级已有 | 缺口（无需求驱动） | 维持超时+降级，观测到下游抖动再做适配器边界装饰器 | 否 |
| 3 | 多云 Adapter | 执行/同步/观测的云厂商能力仅华为；端口命名绑定华为 | 范围缺口 | 暂缓具体云；第二家云立项时先泛化端口 | 视是否有第二家云需求 |
| 4 | 外部 Vault/KMS | AES-GCM keyring + 离线轮换工具；`external_ref` 仅预留 | 有意不做 | 维持，待合规触发 | 否 |
| 5 | 执行类 AI 工具 | `execution.tasks.dispatch/command.run` deny；仅 `execution.propose` 生成待确认动作 | 有意安全姿态 | ~~维持 deny~~ **决策：开放 `propose`**（dispatch/command.run 仍 deny） | ~~是~~ 已决策并实施（L5h） |
| 6 | SFS / APM | SFS legacy 无 SDK 客户端；APM 无资源语义 | 数据面缺口 + 登记口径问题 | SFS 按需；APM 重新定性为非资源类型 | 否 |
| 7 | sqlcommenter | 仅设计登记（P2-3），无后端实现，依赖应用改造 | 依赖外部改造 | 维持，先探测应用侧是否已开启 | 否 |
| 8 | 执行归档导出 | 全量落库；审计已有服务端 CSV 导出；执行无导出 | 真缺口（非功能） | 复用审计导出模式做小工程 | ~~是~~ **决策：暂缓（先不管）**，保留本文方案与触发条件 |
| 9 | K8s 深度 | 执行侧 pod exec 已有；资产侧无 namespace/workload 模型 | 范围缺口 | 先回填 CCE→application.cluster，原生盘点独立立项 | ~~是~~ **决策：立项**，立项文档 `docs/adr-k8s-native-inventory.md`（复用 kubeconfig 账号链 + 纯 REST，不引入 client-go） |

## 1. Agent mTLS

- **现状**：Bearer Agent Token；token 文件 0600；`public_key` 字段已持久化但不参与鉴权（前向兼容）。批次 10 落地 token TTL（30 天）+ 心跳内主动轮换 + 吊销列表（`execution-agent-contract.md` §4.4）。
- **评估**：`docs/execution-agent-evolution-evaluation.md` W2c——mTLS 边际收益受限（主机入侵同样泄露私钥，除非 TPM/HSM），成本含 CA 签发/轮换、CSR bootstrap、Windows 开发摩擦。轮换基建投产后 token 窃取重放残余风险已大幅收窄。
- **推荐**：**维持暂缓**。重估触发条件不变：agent 规模超过单管理员可手工轮换阈值（~20 台）或合规要求双向身份验证。若触发，路径是"自建 CA + 以注册令牌做一次性 CSR bootstrap，`public_key` 字段转为证书指纹绑定"，不需要推翻现有 token 模型（两者可并存过渡）。

## 2. 熔断

- **现状**：`grep` 全仓无熔断实现。已有的相关防护：入口 per-IP 限流（`server.rate_limit`）、登录限流、provider/worker 调用的 `ctx` 超时、AI 链路 `degraded` 标记与降级回答、adapter worker 提交失败 `maxSubmitAttempts=3` 后判步骤失败、Observability fake/真实 provider 回退。技术架构文档明示"熔断组件未落地"。
- **缺口性质**：无需求驱动——当前没有"下游抖动拖垮 API/worker"的实测事故登记。
- **选项**：A 在适配器边界加通用装饰器（滑动窗口失败率 → open → half-open，`pkg/` 共享，provider registry/COC client/LLM provider 注入）；B 维持超时+降级。
- **推荐**：**B**。若观测到下游抖动导致 goroutine/连接堆积再做 A；设计要点先登记：按"集成账号+能力"粒度而非全局熔断，open 状态必须走 `degraded`/缺失证据的诚实语义而非静默空结果。

## 3. 多云 Adapter

- **现状**：`cloud_run_command` 仅华为 COC（`internal/execution/infrastructure/cloudrun`，凭据解析端口 `CloudCredentialResolver.ResolveHuaweiCloud` 名称即绑定华为）；资产同步与云观测（CES/LTS/APM）仅华为；其余观测后端（SigNoz/Prometheus/Loki/ES/Zabbix）为开源通用。需求文档"多云统一治理"为业务目标。
- **既有评估**：W2d 已给出顺序建议 cloud_run_command →（AWS SSM / 阿里云助手每厂商独立适配器 + 凭据委托链）。
- **选项**：A 立项第二家云（先泛化端口 `ResolveCloudCredential(provider)` 与 `CloudRunClient` 的厂商无关请求形状，再写具体适配器）；B 维持。
- **推荐**：**B，但登记前置**：第二家云立项的第一步必须是端口泛化重构（小、纯结构），不应在华为命名端口上叠第二个实现。触发：出现具体第二家云账号接入需求。需要用户确认是否存在该需求。

## 4. 外部 Vault / KMS

- **现状**：Integration 凭据 AES-GCM + `credential_encryption_keyring` 多版本解密 + 离线重加密工具 `cmd/rotate-credentials`（批次 N5b）；`store_type=external_ref` 与 `integration_credential_ref.external_ref` 为**预留模型**，写入路径固定 `local_encrypted`，无外部 Secret Manager 实现（`ops/cloud-observability-contract.md` 凭据 Vault 段，批次 N5b 登记）。
- **选项**：A KMS 信封加密（数据密钥由 KMS 包裹，主密钥不进配置）；B Vault KV 运行期拉取（凭据不落库）；C 维持。
- **推荐**：**C**。触发：合规要求密钥不落库/集中轮换审计。实施路径若触发：先把凭据读取收敛为 `Resolver` 接口（本地加密为默认实现），`external_ref` 走 B；A 作为 B 之前的低成本折中。同类敏感面（provider api_key、LDAP 密码、DB 直连口令）目前各自复用同一 Vault，收敛点已存在。

## 5. 执行类 AI 工具

- **评估时现状（批次 L5h 前）**：AI 工具权限 `execution.tasks.dispatch` 与 `execution.command.run` 为 **deny**（`ops/ai-contract.md` 工具权限表该行与"AI 不能直接执行、分发或调度任何任务"条款）；`execution.tasks.propose` 权限仅用于回答生成后的 action 权限校验，**不是**可被模型调用的 Loop 工具——业务出口是回答 `actions` 里的 `execution.propose`，前端以 `source_type=ai_conversation` 创建任务落 `pending_confirm`/`pending_approval`（`ops/ai-contract.md` 当时登记的推迟决策：不把 `execution.tasks.propose` 注册为可执行内置工具，也不允许模型在 Agent Loop 中调用）。
- **安全姿态**：宪章"AI 负责分析/建议/生成计划，真实执行必须进入 Execution 模块"。L5c 之后 high/critical 任务还叠加审批门禁与四眼守卫，L5d 的重试也要求 CONFIRM。
- **选项**：A 维持 deny/只经 `execution.propose`；B 把 `execution.tasks.propose` 注册为 Agent Loop 工具（模型直接创建**待确认**任务，权限继承当前用户）。
- **推荐**：**A**。B 的风险已因 L5c 下降（高风险必审批），但仍会让模型在多轮推理中自行产出写类工作项，需要先评估：幂等键、每会话创建配额、"模型自称低风险"的风险字段不可信（风险必须平台派生，现已如此）、审计 `tool_invoke` 载荷。**需用户决策**是否在 L5c/L5d 稳定运行一个观察期后再评估 B。

> **决策结果（2026-12-15）：开放（选 B）。** 已于批次 L5h 实施：独立提议注册表（恰好 1 个工具）、闭集 Schema、`app:executions:create` 二次校验、`ai_conversation` 来源恒 `pending_confirm`、回合/会话配额与复用、`execution_propose` 审计、`ai.execution_propose_enabled` 紧急停用开关；为让提议可用另新增只读 `runbooks.list`（迁移 0116）。详见 `ops/ai-contract.md` §10.12.3。上文列出的评估项落地对应：幂等键→会话内同模板复用+配额；"模型自称低风险"→风险参数被闭集 Schema 拒绝、平台派生；审计 `tool_invoke` 载荷→独立 `execution_propose` 审计；残余风险（提示词注入诱导调用）→见契约遗留边界。

## 6. SFS / APM（华为资产增强）

- **现状**（`docs/huawei-ces-sync-backlog.md` 缺口 3）：NAT/VPCEP/CBR 已落地；**SFS**——统一 SDK 仅覆盖 SFS Turbo，CES `SYS.SFS`（legacy SFS，dim `share_id`）无对应客户端；**APM**——CES `SYS.APM` 无兜底维度（`preferredCESDimension` 为空），hybrid 匹配键不成立，apm/v1 SDK 已用于 span/拓扑查询。
- **性质**：APM 本质是**观测能力而非资源类型**，把它登记为"资产增强缺口"是口径问题——不存在"被盘点的 APM 资源"。SFS 是真实资产类型缺口，影响面仅限使用 legacy SFS 的账号。
- **推荐**：APM **重新登记为非目标**（在 backlog/契约中改口径，避免永久挂账）；SFS 按需（遇到真实账号使用 legacy SFS 且需要资产关系时，REST 直连 `sfs/v2` 补列举，成本小，但需真实账号验收）。

## 7. sqlcommenter `traceparent` 精确关联

- **现状**：仅设计登记 P2-3（`docs/ai-diagnosis-evidence-completeness.md` §12），"需应用侧开启"；仓库无后端实现。目前慢 SQL/长事务与 trace 的关联依赖 `application_name`、Query ID 与服务名候选推断（有 limitation 如实呈现）。
- **价值与前置**：精确关联要求应用 ORM/驱动注入 `/*traceparent='00-…'*/` 注释，平台侧只是解析方。若应用没开，平台做了也没有数据。
- **推荐**：**维持**。建议下一步是低成本探测而非实现：在证据缺口探测 worker（P2-1）里加一项"SigNoz/PG 活动快照中是否出现 sqlcommenter 注释"的只读探测，数据说明有应用已开启时再立项解析器；这样立项由数据驱动。

## 8. 执行结果归档导出

- **现状**：任务/步骤/日志全量持久化（DB），无 TTL；终态后只读。审计中心已有服务端全量 CSV 导出（批次 F6a，替代浏览器端 1000 条硬顶）与保留 worker（N3，`audit.retention_days`）。执行侧**无**导出与归档保留——工程需求 §4.5.2"执行结果归档"当前仅满足"可追溯保存"，不满足"可导出/可归档"。
- **选项**：A 复用审计导出模式：`GET /api/executions/tasks/export`（流式 CSV/NDJSON，复用列表过滤与数据范围谓词，日志已服务端脱敏、导出再记审计 `execution/export`）；B 终态保留 worker + 对象存储归档（依赖对象存储，工单附件本地存储 v1 是先例但非对象存储）。
- **推荐**：**A 先行**（小工程，模式现成，主要成本是数据范围谓词复用与导出上限/超时治理）；B 在 DB 体量成为实测压力时再评估。**需用户决策**是否立项。

> **决策结果（2026-12-15）：暂缓（先不管）。** 本节方案与触发条件保留，不排期。

## 9. K8s 深度

- **现状**：执行侧 `kubernetes_pod` 介体有平台直连只读 exec（批次 11，WebSocket exec，RBAC 收敛见契约）；资产侧仅经华为 CCE 同步到**集群级**资源（`mapCCECluster`），**无** namespace/pod/deployment/service 资源模型；L4c 的 `asset_application.cluster` 为手工维护字段，已登记"K8s 集成落地前无自动来源"。需求 §4.4.2 要求"Kubernetes 集群、命名空间、Pod、Deployment、Service 管理"。
- **选项**：A 新增 K8s 集成 provider（kubeconfig/ServiceAccount → client-go 列举 → `asset_resource` 扩类型 + 关系派生）——独立子项目（client-go 依赖面、凭据生命周期、RBAC 只读收敛、与观测拓扑联动）；B 小步：用已有 CCE 同步把集群名/ID 回填 `asset_application.cluster`（闭合 L4c 登记的"无自动来源"）；C 维持。
- **推荐**：**先 B，A 独立立项评估**。B 无新依赖、只扩现有同步；A 与"执行类 K8s 写操作"无关，纯资产/拓扑，可作为只读基础设施先落地。**需用户决策**原生 K8s 盘点是否立项及优先级。

> **决策结果（2026-12-15）：立项。** 立项文档 `docs/adr-k8s-native-inventory.md`。调研修正了本节选项 A 的实现假设：仓库已具备 Integration `kubernetes+kubeconfig` 账号凭据链（kubeexec）、纯 REST 只读客户端范式（CCE 客户端）与周期观测范式（Pod IP 清单），因此**不引入 client-go**，v1 走 kubeconfig 账号通道；切片 K0–K5（K6 后续）见 ADR §5，设计点待确认项见 ADR §6（均有推荐默认）。

## 优先级与决策状态（2026-12-15 更新）

1. **已决策并落地/立项**：#5 开放 `propose`（已实施，L5h）；#9 原生 K8s 盘点立项（`docs/adr-k8s-native-inventory.md`，待实施，设计点待确认项见其 §6）。
2. **已决策暂缓**：#8 执行导出（先不管，保留方案）。
3. **仍待决策**：#3 第二家云是否有真实需求；#9-B 的"集群字段回填"已并入 K8s 立项的 K5（cluster 候选采纳）。
4. **可直接按建议关闭/改口径**：#6 APM 改非目标、#1/#2/#4/#7 维持暂缓并保留触发条件。

## 本批新发现的同类问题（作为评审输入，非长尾项）

L5d 调查中发现 GORM `Create` 对 `default:true` 标签的 bool 字段会把 Go 零值 `false` 静默替换为 `true`。execution（command spec / medium）与 runbook（template）已修复并钉扎；
**同模式仍存在于**：`alert_source`、`ai_provider`、`integration_account`、`inspection_policy`、`asset_match_rule`、`asset_db_direct_credential`、`knowledge_category` 的 `enabled` 列（均为 `column:enabled;not null;default:true`）。
这七处是否真有"创建时显式传 false"的调用路径需逐模块核对（有则创建即启用，与 L5b 同类的安全后果），**建议作为独立批次逐模块审计+去 default 标签+钉扎测试**。
