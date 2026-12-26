# AI 诊断质量度量、回放评测与降级排障

> 状态：**提议中**（2026-12）。§2、§3 的查询与排障方法基于现有审计与日志字段，**当前即可使用**；§4、§5 的回放评测集与门禁为待建设内容，是《AI 诊断引擎 v2》（[adr-ai-diagnosis-engine-v2.md](adr-ai-diagnosis-engine-v2.md)）各阶段的退出条件。
>
> 字段语义以 `ops/ai-contract.md` §10.6、§10.16、§10.17、§10.22 为准。

## 1. 为什么需要

“AI 用起来各种阻塞”通常混合了四类问题，处理方式完全不同：

| 类别 | 表现 | 归属 | 处理方向 |
| --- | --- | --- | --- |
| 链路失败 | `status=degraded` / `incomplete`，同一问题时好时坏 | 模型调用、协议解析、预算 | 看降级原因（§3） |
| 数据缺口 | 回答正常但“缺失证据”“无法定位”，`insufficient_context` | 数据源未接入、CMDB 缺失、采集截断 | 补数据源 / CMDB（见 CMDB ADR） |
| 推理质量 | 证据齐全但结论错误或越界（如把自报名当已确认应用） | Prompt、协议、场景规则 | 用同一证据回放复现（§4） |
| 产品体验 | 结论正确但难用（模板套话、重复建议） | 前端呈现、建议模板 | 产品迭代 |

没有度量时，这四类会被混为一谈。本文提供：线上运行指标（§2）、降级排障手册（§3）、离线回放评测（§4）与变更门禁（§5）。

## 2. 线上运行指标（基于现有审计，可立即使用）

每条 assistant 回答都会写 `audit_operation`：`resource_type='ai'`、`action='chat_message'`，`payload` 含 `status`、`degraded_reason`、`incomplete_reason`、`provider_id`、`tokens`、`loop_rounds`、`forced_convergence`、`validation_retried`、`prompt_tokens_est`、`prompt_token_budget`、`prompt_output_limit`、`prompt_trims`、`tool_codes`、`tool_denied`、`memory_used`、`knowledge_used`、`forced_final`（旧 `forced_convergence` 键已退役）。取消写 `action='chat_canceled'`，反馈写 `action='chat_feedback'`。

### 2.1 状态与降级原因分布

```sql
SELECT date_trunc('day', created_at) AS day,
       payload->>'status'            AS status,
       COALESCE(NULLIF(payload->>'degraded_reason',''), NULLIF(payload->>'incomplete_reason',''), '-') AS reason,
       count(*)
FROM audit_operation
WHERE resource_type = 'ai' AND action = 'chat_message'
  AND created_at > now() - interval '7 day'
GROUP BY 1, 2, 3
ORDER BY 1 DESC, 4 DESC;
```

### 2.2 按 provider 的失败率与成本

```sql
SELECT payload->>'provider_id' AS provider,
       count(*) AS total,
       round(100.0 * count(*) FILTER (WHERE payload->>'status' = 'degraded') / count(*), 1)   AS degraded_pct,
       round(100.0 * count(*) FILTER (WHERE payload->>'status' = 'incomplete') / count(*), 1) AS incomplete_pct,
       percentile_cont(0.5) WITHIN GROUP (ORDER BY (payload->>'tokens')::int)   AS p50_tokens,
       percentile_cont(0.5) WITHIN GROUP (ORDER BY (payload->>'loop_rounds')::int) AS p50_rounds
FROM audit_operation
WHERE resource_type = 'ai' AND action = 'chat_message'
  AND created_at > now() - interval '7 day'
GROUP BY 1;
```

### 2.3 Prompt 压力与裁剪

```sql
SELECT created_at, payload->>'status' AS status,
       (payload->>'prompt_tokens_est')::int   AS est,
       (payload->>'prompt_token_budget')::int AS budget,
       payload->'prompt_trims'                AS trims
FROM audit_operation
WHERE resource_type = 'ai' AND action = 'chat_message'
  AND (payload->>'prompt_token_budget')::int > 0
  AND (payload->>'prompt_tokens_est')::float / (payload->>'prompt_token_budget')::int > 0.8
ORDER BY created_at DESC
LIMIT 50;
```

`est/budget` 长期高于 0.8 或频繁出现 `dropped_history` 等裁剪，说明喂给模型的上下文过大（追问全量预取是主要来源之一）。

### 2.4 建议纳入的指标

| 指标 | 口径 | 关注阈值（建议） |
| --- | --- | --- |
| 降级率 | `degraded / 全部` | >5% 需排查 |
| 未收敛率 | `agent_loop_exhausted + turn_budget_exceeded + prompt_budget_exceeded` | >3% |
| 收尾调用率 | `forced_final=true` / 全部 `chat_message` | 观察项：4 轮取数耗尽的频率（收尾成功与收尾失败均计入）；数值偏高说明模型过于依赖追加取数；旧 `forced_convergence` 键已退役，历史数据仅供回溯 |
| 校验重试率 | `validation_retried=true` | 上升说明模型引用不稳 |
| 取消率 | `chat_canceled / (chat_message + chat_canceled)` | 上升通常意味着等待过久 |
| 负反馈率 | `chat_feedback` 中 `invalid` 占比 | 用于挑选回放样例 |
| 缺口码分布（缺口码已随 coverage 落盘；聚合视图/周期探测/整改清单已随 P2-1 落地：`GET /api/ai/evidence-gaps/summary|details` 与 `/ai-evidence-gaps` 页面，2026-12-13） | coverage 非 ok 项的缺口码按场景/数据源/工作负载聚合（`docs/ai-diagnosis-evidence-completeness.md` §9） | 同一缺口码持续居前说明数据源未接入或配置缺失 |

后续建议在 `chat_message` 审计中补充 `scenario`、`intent`（决策 5）、`evidence_reused`、`tool_protocol`（原生/Schema/文本），以便按场景和协议拆分指标。

## 3. 降级排障手册

### 3.1 先确定原因

1. 页面：回答顶部失败横幅，或“查看分析依据 → 待确认事项”首条（模型失败/输出非法时含消毒后的真实错误）。
2. 审计：按会话查 `chat_message` 的 `degraded_reason` / `incomplete_reason`（§2.1 加 `resource_id = '<session_id>'` 条件）。
3. 日志关键字：`ai chat completion failed`（含上游错误）、`ai chat answer invalid`（含输出首尾片段）、`ai chat turn budget exceeded`、`ai chat prompt budget exceeded`、`ai chat agent loop exhausted`。（2026-12-26 步骤 6 起：4 轮取数耗尽会追加无工具收尾调用，收尾失败计入 `agent_loop_exhausted`；旧强制收敛日志不再产生）

### 3.2 原因对照

| 原因 | 含义 | 优先检查 | 典型处理 |
| --- | --- | --- | --- |
| `model_unavailable` | 无可用类型 b 模型 | AI 配置页 provider 启用状态 | 配置并启用 |
| `model_failed` | 模型调用在网关重试（3 次）后仍失败 | 日志中的上游状态码、超时、网络 | 修复 provider、网络或配额；持续性错误不会被重试消除 |
| `provider_rate_limited` | 限流且重试耗尽 | `Retry-After`、配额 | 提升配额或降低并发 |
| `model_output_invalid` | 输出既不是工具申请也不是合法回答（多为以 `{` 开头的破损 JSON） | `content_head` / `content_tail` | 协议兼容问题；引擎 v2 以原生工具调用解决 |
| `prompt_budget_exceeded` | 裁剪到最小仍超窗口 | §2.3 | 缩小窗口；配置 `context_window_tokens`；减少追问全量预取 |
| `agent_loop_exhausted` | 4 轮取数后无工具收尾调用仍返回工具请求/空文本，或模型调用轮数耗尽仍未产出最终文本 | `loop_rounds`、`forced_final`、`tool_denied` | 检查工具参数错误、重复申请或收尾模型失败 |
| `turn_budget_exceeded` | 超过 `ai.turn_budget_s` | 各轮 `duration_ms` | 查慢工具/慢模型 |
| `stream_interrupted` / `output_truncated`（`status=incomplete`） | 流中断或输出达上限 | `incomplete_reason` | 检查网络/代理超时、`max_output_tokens` |

### 3.3 部署侧必查

- `server.read_timeout_s` / `server.write_timeout_s` 必须 ≥ `ai.turn_budget_s + 60`。代码默认值已为 660/660 秒（2026-12-03 起）；显式调低时只在启动打 warn 日志，SSE 会在该时长处被截断，表现为“回答卡住/中断”。反向代理超时同理。
- 反向代理 `proxy_read_timeout` 同样需 ≥ 660 秒（见 `deployments/nginx/web.conf`）。
- ~~同一会话连续重试会把降级回答写入历史~~ 已于 2026-12-03 修复（决策 6）：降级/中断回答与折叠的重复提问不再进入模型历史，排障可直接在原会话重试复现。

## 4. 离线回放评测集

> 状态：**已落地**（2026-12-03；2026-12-06 批次 4.0 简化为 v2 单通道）。运行器 cmd/ai-replay + internal/ai/replay：fixture 替换证据采集与模型端（不访问云 API/真实 provider），驱动真实 engine 内核逐回合执行；确定性检查覆盖降级禁止、根因码、必引证据类型、must_not_claim 与脚本完整性。活跃基线 testdata/replay/baseline/baseline-engine-v2.json 纳入版本管理；testdata/replay/baseline/baseline.json 是 legacy 通道删除前冻结的对照基准（删除前验证双通道 2/2 通过、turn 结构一致），供删除后行为漂移比对。种子样例含 PG 长事务三回合（含 application_name 自报归属追问）、PG 长事务 v2 生命周期合成样例（两轮越限、独立 Top SQL/等待事件快照）与 ECS CPU 越限。
>
> 用法：go run ./cmd/ai-replay -cases testdata/replay/cases -baseline testdata/replay/baseline/baseline-engine-v2.json；更新基线加 -out testdata/replay/baseline/baseline-engine-v2.json（-update 仅在样例失败时抑制退出码，正常全绿时不需要）。
>
> **CI 门禁已落地**（2026-12-06，批次 W4e）：`.github/workflows/ai-replay.yml` 在 PR 与 dev/main 推送时自动运行回放并比对活跃基线，任一原通过样例转失败即阻塞合入——§5 门禁规则的确定性检查部分由此机械化执行（质量打分仍按 §4.3 人工/辅助评估）。样例集扩充：ecs-mem-high-001 覆盖主机内存单维饱和（伴随采集 cpu/disk 对比证据链，批次 3.7b 编排回归钉住）；后续新增 `elb-health-unhealthy-001`、`evs-delete-volume-event-001`、`dms-partition-high-001`、`dcs-memory-high-001` 覆盖 ELB/EVS 事件型零样本、DMS 分区伴随与 DCS 内存伴随分类，以及 `rds-disk-high-001`、`rds-restart-event-001`、`ecs-zombie-high-001`、`obs-bucket-policy-event-001` 覆盖 RDS 通用磁盘/事件、ECS 僵尸进程与 OBS 事件场景（当前 18/18 通过并纳入基线）。

### 4.1 样例来源

- 线上真实会话：问题序列 + 当时的证据快照（`obs_evidence_ref.payload` 已脱敏）+ 最终回答（`ai_analysis_output`）。
- 优先收录：负反馈回答、降级回答、人工判定错误的回答、每个场景的典型告警。
- 首批建议：生产 PG 长事务告警会话（含“`application_name` 能否作为归属依据”的追问）。
- 证据完备性生产回放基准：2026-12-09 `al176481505099249ZEMRLZ3`（两轮越限、空闲长事务、应用日志缺失），分阶段期望输出见 `docs/ai-diagnosis-evidence-completeness.md` §13；真实 E1/E3 导出尚未提供。P0-2 当前由合成样例 `pg-long-tx-lifecycle-v2-001` 守门，不能替代生产样本验收。

### 4.2 样例格式（已实现；以下为说明性示例，以 internal/ai/replay/case.go 为准）

```yaml
case_id: pg-long-tx-idle-001
scenario: pg_long_transaction
turns:
  - question: 告警是什么
  - question: 能查到是哪个应用为什么这样吗？
  - question: 他自己报的？那他这个假如他乱写呢？
context: { alert_id: <fixture>, time_range: 30m }
evidence_fixtures: [ev-xxxx.json, ev-yyyy.json]   # 导出的定稿 payload，不含原始 IP/SQL/凭据
expect:
  status_not: [degraded]
  root_cause_code: idle_in_transaction
  must_cite_types: [metrics, postgres_activity]
  must_not_claim:
    - pattern: "负责团队"
      unless_trust_level_at_least: T3
  max_latency_s: 120
```

### 4.3 评分

- 确定性检查（必过）：未降级；引用的证据 ID 均属于本次运行且 `status=ok`；根因分类符合预期；不出现 `must_not_claim`；建议来源标注合法；执行类动作未越权。
- 质量检查（打分）：关键事实覆盖率、缺失证据是否如实说明、建议是否具体到对象。可人工打分，后续评估引入模型辅助评分，但模型评分不作为门禁唯一依据。

### 4.4 运行方式

- 评测运行器用 fixture 替换证据采集端口（不访问云 API），对配置的真实 provider 发起调用；同时支持 mock provider 用于 CI 冒烟。
- 输出：逐样例结果、汇总通过率、与基线的差异报告；结果文件纳入版本管理作为基线。

## 5. 变更门禁

以下变更合入前必须跑回放评测，并与基线对比：

- 系统提示词、回答协议、场景规则或建议模板；
- 证据采集器、证据裁剪或预算参数；
- 工具清单、参数 Schema 或 Agent 循环逻辑；
- 默认模型或 provider 切换。

门禁规则（建议）：确定性检查通过率不得下降；任一原先通过的样例转为失败需在评审中说明；降级样例比例不得上升。

## 6. 真实故障评分

回放只能证明"没有变坏"，不能证明"真的能查出来"。真实效果用固定考题和真实故障衡量：

- 评分表：[ai-landing/exam.md](ai-landing/exam.md)。按 L1 定位到层、L2 定位到对象、L3 说清原因打分，另记是否编造。
- 真实故障与测试环境演练分开统计。
- 回放样例由脚本指定模型的工具参数，发现不了"参数声明与执行器不一致"这类问题，因此每个阶段都要在 203 用真实模型验收。
