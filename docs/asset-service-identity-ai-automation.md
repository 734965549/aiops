# 服务身份 AI 自动判定与自动登记设计（Slice 5）

> 状态：已实现（AI 自动建资产 + 低风险依赖边自动确认，相当于 §5 的第二、三阶段同时开启；仍保留人工兜底）

> **2026-12 复核：实现与本文存在以下差异（按源码核对，处理方案见 [adr-cmdb-trust-provenance.md](adr-cmdb-trust-provenance.md)，提议中）。**
>
> 1. **第二证据已改为组合验证器。** §7 写的“当前采用 SigNoz 精确 `service.name`”已过时：实际组合了 SigNoz 精确 `service.name` 与 CMDB `cloud_sync` 资源名匹配，后者按小写且 `-`/`_` 等价归一。但批次 `policy.second_evidence` 仍固定记录 `signoz_service_name`。
> 2. **依赖边并非双独立证据。** 自动确认依赖边时，第二证据只证明服务名存在，不证明该服务依赖目标 RDS；边本身仍是 PG 单源证据，与 §3 不符。
> 3. **自动产物与人工事实不可区分。** 自动确认的边写为 `origin=manual`；告警归属与 AI 日志解析无法区分人工事实与 AI 产物。
> 4. **§5 的自动降级/停用未实现**：没有按模型失败率、校验失败率或回滚率自动降级的机制，只有配置开关。
> 5. **只触发一次。** 自动判定只在观测次数首次跨过阈值时异步触发一次；当时第二证据未就绪（例如 SigNoz 未接入）的候选会停留在 `manual_required`，不会自动重判。
> 6. **独立性有限。** SigNoz `service.name` 由应用自身的 OTel 配置声明，CMDB 资源名匹配属于名称巧合，两者与 PG `application_name` 都属于“名称类”证据，只能互相印证，不能证明网络来源。双模型一致只能降低模型的随机误判，不能弥补输入证据本身的不足。
> 7. **处理方向（2026-12-11 提议）**：第二证据应来自平台自有观测而非名称——客户端 IP 精确命中 ECS/Pod 时间版本得到工作负载、`k8sattributes` 生成的 `service.name` ↔ 工作负载绑定、trace db span；见 [adr-cmdb-trust-provenance.md](adr-cmdb-trust-provenance.md) 决策 7 与 `docs/ai-diagnosis-evidence-completeness.md` §5。
> 前置：`docs/asset-service-identity-discovery.md`（Slice 4，已实现）
> 目标：把“候选 → 建资产”和“候选 → 确认依赖边”两个人工决策点，升级为证据约束下的 AI 自动判定；不推翻 Slice 4 的候选、审计和人工兜底链路。

## 1. 核心原则

AI 只做**判定**，不自由生成资产事实，不直接写权威拓扑。输入必须是结构化证据，输出必须通过固定 JSON schema 校验；未通过校验、证据引用不一致或策略不允许时，一律不自动执行。

## 2. 双模型一致性判定

对每个服务身份候选或依赖候选，将同一份结构化证据分别送两个不同厂商或 provider 的模型：

- `application_name`
- 目标 RDS 资源 ID/名称及云坐标
- database 名称、会话数
- `evidence_id` 列表、最近观测时间、观测次数
- 独立第二证据源结果（SigNoz `service.name`/trace 拓扑或云监控指标）

模型输出固定为：

```json
{
  "decision": "accept|reject|uncertain",
  "confidence": 0.0,
  "reason": "简短可审计理由",
  "cited_evidence_ids": ["evidence-id"]
}
```

自动执行的最低门槛：

1. 两个模型均 `accept`；
2. 两者置信度均达到策略阈值；
3. `cited_evidence_ids` 非空，且全部存在于该候选已存证据中；
4. schema、枚举值和数值范围全部合法；
5. 策略开关、限速和资源类型白名单允许。

任一模型 `reject/uncertain`、引用证据不存在、输出非法或两家结论不一致，都不自动执行，保留在人工队列并记录判定结果。

## 3. 双源证据要求

PostgreSQL `application_name` 可由客户端任意填写，单源证据不足以支撑全自动建资产。

- **自动建资产**：必须双模型一致 + 双独立证据一致；
- **只有单源证据**：最多自动生成候选并预填登记表单，仍由人提交；
- **自动确认依赖边**：比建资产更保守，只对双模型 + 双独立证据全一致、且策略判定低风险的边开放；错误归属会直接影响告警归属，宁可缺失。

`cloud-*` 容器应用永远不得进入自动通道。

## 4. 自动执行与回滚

自动登记仍复用 Slice 4 的登记事务，但必须额外写入：

- `auto_created` / `auto_registered` 标记；
- 判定批次 ID、provider 结果摘要、一致性结果、策略版本；
- 引用的 evidence_id 列表和审计 ID。

自动创建的资产、别名和自动确认的依赖边必须支持按判定批次一键回滚。回滚只撤销自动产物，不删除人工后续修改；冲突时进入人工处理。

## 5. 灰度策略

1. 第一阶段：AI 自动判定 + 自动预填表单，人点提交；
2. 第二阶段：低风险身份自动建资产，依赖边仍人工确认；
3. 第三阶段：满足双模型 + 双证据 + 低风险的依赖边自动确认。

每一阶段都必须有全量审计、限速、异常自动停用和人工接管入口。模型失败率、schema 失败率、证据引用失败率或回滚率超过阈值时自动降级到上一阶段。

## 6. 成本与预过滤

每个候选至少两次模型调用，因此先使用确定性规则过滤明显低价值候选，例如：空白/极短身份、重复次数过低、会话数过低、明显客户端工具名、已超过观测静默期的身份。规则只能用于“不送模型/进入人工”，不能单独用于自动接受。

## 7. 当前实现策略

- 自动通道默认启用，可用 `ai.service_identity_automation_enabled=false` 紧急停用；人工登记不受开关影响。
- 最小观测次数默认 `2`，双模型各自最低置信度默认 `0.8`，可分别通过 `ai.service_identity_automation_min_observation_count` 与 `ai.service_identity_automation_min_confidence` 调整。
- 独立第二证据当前采用 SigNoz 精确 `service.name`；未匹配或查询异常时不调用模型，直接进入人工队列。
- 双模型取两个已启用、可 chat 的 provider；少于两个可用 provider、任一模型失败、schema/引用非法、reject/uncertain 或引用集合不一致时均不自动执行。
- 自动建资产只创建独立 `service` 资源与新应用；不会把未知身份自动合并进已有应用。自动资源写入 `labels.auto_created=true` 与 `labels.automation=service_identity_ai`。
- 依赖边自动确认比资产更保守：只处理自动登记回放生成的高置信 PG 边，且该边全部 evidence_id 必须被两个 accept 判断共同引用；不满足时保持 proposed 人工确认。
- 每次判定写入 `asset_service_identity_automation_batch`（migration 0072），保存脱敏输入摘要、双模型结果、校验失败、自动产物和回滚元数据，不保存 SQL、数据库用户名、客户端 IP 或 provider 凭据。
- 回滚只撤销仍保持自动产物原貌的应用、资源、自动创建依赖边和依赖候选；用户后续改名、追加资源/别名、移除自动标记或新增人工关系时拒绝一键回滚并转人工。

## 8. 实现落点

1. migration `0072_service_identity_ai_automation` 创建判定批次表；
2. `internal/ai/infrastructure/asset` 提供双 provider 编排与 SigNoz 精确 `service.name` 验证；
3. `internal/asset/application/service_identity_automation.go` 执行规则预过滤、schema/引用校验、一致性决策、自动登记和低风险依赖边自动确认；
4. 候选观测达到配置次数后异步触发自动判定；也保留 `POST /auto-evaluate` 作为人工显式重试入口；
5. `POST /service-identity-automation-batches/:batch_id/rollback` 在单事务内回滚自动产物；
6. 前端拓扑“服务身份”Tab 显示 AI 判定批次，并提供显式 AI 判定与自动登记回滚入口。

