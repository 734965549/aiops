# 考题与评分表：改造前基线（2026-12-26）

> 记录 203 环境改造前（commit `2daa443ddc3eb37604d581742497807cb61f5523`）的固定考题回答。
> 模型：`glm5.3`（`glm-5.3-flash`，类型 b）；`deepseek` 类型 b 但对话调用返回 400，已停用。

## Q1 告警 AI 分析（默认选项）

- 问题：`打开一条 RDS CPU 告警，点"AI 分析"，不改任何选项`
- 上下文：`{}`
- 提问时间：2026-12-26T16:37:06+08:00
- 回答时间：2026-12-26T16:37:41+08:00
- 接口：`POST /api/alerts/4aa40bdf-5260-4b81-8385-9897a3f3b93b/ai-analysis` + `POST /api/ai/analyze-alert`（`time_range=30m`，`include_logs/include_metrics/include_changes=false`）
- HTTP 状态/耗时：200 / 34.99s
- 状态：analysis 成功，模型 `glm5.3`；未包含指标证据（默认未勾选）

### 完整回答

RDS 实例 aurora-test-gaussdb-02_gz（96dbcc3bc9404b8da52f32f9c74bb625in01，cn-south-1，华为云 SYS.RDS）触发 CPU 使用率 >80% 告警（average，1s 采样 ×3 次，p1）。资源三问：①被诊断资源为该 RDS 实例（resource_id 30879620-b43a-4001-a3da-6efdf108670a，CMDB 类型 database/rds，位于 subnet-sit-jg / aurora-test-infra-vpc01_gz）；②CMDB sync_status=active（T3），资源仍存在，非 stale/missing；③告警已于 first_seen 后约 60 秒恢复（recovered_at 1798263828），occurrence_count=1，当前无持续异常证据。规则窗口仅 1 秒×3 次（约 3 秒数据即可产生 p1 告警），单次触发即恢复，结合同实例历史相似案例（case 809c4377，同为瞬时尖峰后自愈），初步判断为瞬时 CPU 毛刺/噪声型告警的可能性较大，但因未提供指标趋势与周期性画像数据，周期性假设未验证，不能写成已确认根因。另注意到实例 max_connections=18000（ev-670893cf），远高于常见默认值，若出现连接数突增可能推高 CPU，此为待验证线索。

### 建议（recommendations）

- 【只读复查】以服务端当前时间为基准复查 rds001_cpu_util 最近 1 小时与 24 小时趋势（5 分钟粒度），确认本次为孤立尖峰、周期性高峰还是长期贴近 80% 阈值；依据：告警已恢复且 occurrence_count=1（ev-d728bfed-ff32-430f-984a-f0aa02e8c020），但当前无趋势样本可判断周期性
- 【规则调优，建议创建告警规则调优处置任务】目标规则 alarm-rds-rds_cluster_id-metric-default（alarm_id: al17616299955181kr6PXLq7），将平均周期与触发次数由 1s×3 调整为 60s×3（或按业务容忍度取 300s×3）；依据：1 秒窗口约 3 秒数据即可触发 p1，本例单次触发即恢复（ev-d728bfed-ff32-430f-984a-f0aa02e8c020），且同实例历史相似案例（case 809c4377-1f1f-4172-84d5-24e8e1d1cdd4）结论一致；需人工在执行确认页确认
- 【关联排查】在云侧排查该实例告警窗口（1798263768~1798264125）同期的慢查询、连接数（SYS.RDS connections）及备份/统计/批量任务或应用发布时间是否与尖峰重合；依据：当前快照无慢日志、会话、Top SQL 与连接来源工作负载证据，突发 CPU 来源仅为假设；同时关注 max_connections=18000 偏高配置下连接数突增的可能（ev-670893cf-5b40-4f96-a1f8-90a53c203b0c）
- 【参数复核，建议创建参数评估处置任务】评估 max_connections=18000 是否与实例规格和实际负载匹配，过高值在连接风暴时会放大 CPU/内存压力；依据：实例配置中该参数值明显偏高（ev-670893cf-5b40-4f96-a1f8-90a53c203b0c）；任何参数变更仅生成待人工确认的处置计划，不得直接修改

### 引用（references）

```json
[
  "ev-d728bfed-ff32-430f-984a-f0aa02e8c020",
  "ev-ae010b6d-506c-4327-98aa-02613143dfad",
  "ev-670893cf-5b40-4f96-a1f8-90a53c203b0c",
  "similar_case:809c4377-1f1f-4172-84d5-24e8e1d1cdd4",
  "observability evidence ev-670893cf-5b40-4f96-a1f8-90a53c203b0c",
  "observability evidence ev-ae010b6d-506c-4327-98aa-02613143dfad"
]
```

### 诊断结构化结果（diagnosis）

```json
{
  "facts": [
    {
      "statement": "告警「alarm-rds-rds_cluster_id-metric-default」级别 p1，状态 recovered，首次发生 2026-12-26 05:42（GMT+0），最近发生 2026-12-26 05:48，恢复于 2026-12-26 05:43",
      "evidence_id": "ev-d728bfed-ff32-430f-984a-f0aa02e8c020",
      "pointer": "/alert"
    },
    {
      "statement": "触发规则「alarm-rds-rds_cluster_id-metric-default」；规则阈值口径以指标证据中的阈值/操作符为准",
      "evidence_id": "ev-d728bfed-ff32-430f-984a-f0aa02e8c020",
      "pointer": "/alert"
    },
    {
      "statement": "告警对象为应用 未关联 / 资源 aurora-test-gaussdb-02_gz（rds）",
      "evidence_id": "ev-d728bfed-ff32-430f-984a-f0aa02e8c020",
      "pointer": "/alert"
    },
    {
      "statement": "告警资源：aurora-test-gaussdb-02_gz（rds/96dbcc3bc9404b8da52f32f9c74bb625in01，区域 cn-south-1，应用 huawei_cloud-cloud；资源仍存在（CMDB active））",
      "evidence_id": "ev-ae010b6d-506c-4327-98aa-02613143dfad",
      "pointer": "/nodes/0"
    },
    {
      "statement": "CMDB 关联资源（T1+）：→subnet-sit-jg（active）[located_in]；→aurora-test-infra-vpc01_gz（active）[located_in]",
      "evidence_id": "ev-ae010b6d-506c-4327-98aa-02613143dfad"
    }
  ],
  "inferences": [],
  "root_cause": {
    "status": "undetermined",
    "code": "undetermined",
    "statement": "根因未定：平台确定性规则未确认根因，回答中的推断请对照上述事实核验",
    "evidence_ids": []
  },
  "hypotheses": [],
  "missing_evidence": [
    "metrics",
    "postgres_activity",
    "postgres_lock",
    "postgres_wait_events",
    "postgres_top_sql",
    "postgres_db_log",
    "workload_resolution",
    "resource_saturation",
    "metric_periodicity",
    "recent_changes",
    "application_log",
    "trace",
    "k8s_workload_events",
    "application_metrics"
  ]
}
```

---

## Q2 自由提问：2026-12-26 早上 aurora-test-gaussdb-02_gz CPU 为什么高

- 问题：`2026-12-26 早上 aurora-test-gaussdb-02_gz CPU 为什么高`
- 上下文：`{"provider_id": "glm5.3"}`
- 提问时间：2026-12-26T16:43:22+08:00
- session_id：`7a8154d7-8024-4d7d-a196-666462994066`
- 回答时间：2026-12-26T16:48:22+08:00
- HTTP 状态/耗时：200 / 300.17s
- 返回状态：`degraded`（`degraded_reason=model_failed`）

### 完整回答

AI 助手暂未生成有效分析结论，已展示可用的只读上下文，请结合告警与监控人工判断。

不确定项（uncertainties）：
- 模型调用失败：model provider request failed: Post "https://token.tclpv.com/v1/chat/completions": context deadline exceeded (Client.Timeout exceeded while awaiting headers)
- 请检查模型 Provider 配置与网络可达性后重试；不要据此直接执行变更

### 工具调用列表（含失败原因）

```json
[
  {
    "tool_code": "accounts.list",
    "allowed": true,
    "mode": "read_only",
    "status": "ok",
    "summary": "可见集成账号 2 个（共 2 个）"
  },
  {
    "tool_code": "execution.tasks.propose",
    "allowed": true,
    "mode": "require_confirm",
    "status": "ok",
    "summary": "生成执行计划的权限校验（真实执行仍须人工确认）"
  }
]
```

---

## Q3 趋势分析（观测页上下文替代入口）

- 问题：`分析 aurora-test-gaussdb-02_gz 的 rds001_cpu_util 在 2026-12-26 14:00–16:00 的变化，找出异常和可能原因。`
- 上下文：`{"page": "observability", "page_title": "观测查询", "resource_type": "SYS.RDS", "time_range": "2h", "provider_id": "glm5.3"}`
- 提问时间：2026-12-26T17:06:43+08:00
- session_id：`ea5d987b-1e4b-445f-94ce-e1d604623ce8`
- 回答时间：2026-12-26T17:11:43+08:00
- HTTP 状态/耗时：200 / 300.15s
- 返回状态：`degraded`（`degraded_reason=model_failed`）

### 完整回答

AI 助手暂未生成有效分析结论，已展示可用的只读上下文，请结合告警与监控人工判断。

不确定项（uncertainties）：
- 模型调用失败：model provider request failed: Post "https://token.tclpv.com/v1/chat/completions": net/http: request canceled (Client.Timeout exceeded while awaiting headers)
- 请检查模型 Provider 配置与网络可达性后重试；不要据此直接执行变更

### 工具调用列表（含失败原因）

```json
[
  {
    "tool_code": "accounts.list",
    "allowed": true,
    "mode": "read_only",
    "status": "ok",
    "summary": "可见集成账号 2 个（共 2 个）"
  },
  {
    "tool_code": "execution.tasks.propose",
    "allowed": true,
    "mode": "require_confirm",
    "status": "ok",
    "summary": "生成执行计划的权限校验（真实执行仍须人工确认）"
  }
]
```

---

## Q4 发版查询：2026-12-17 app-e2e 有没有发版

- 问题：`2026-12-17 app-e2e 有没有发版`
- 上下文：`{"provider_id": "glm5.3"}`
- 提问时间：2026-12-26T16:57:30+08:00
- session_id：`c1263ce3-88ce-4624-8889-8a59d435b3c4`
- 回答时间：2026-12-26T16:57:47+08:00
- HTTP 状态/耗时：200 / 17.35s
- 返回状态：`ok`

### 完整回答

查了 app-e2e 近 10 天的变更单，**2026-12-17 当天没有发版记录**。

近 10 天该应用只有一条变更：

| 变更单 | 标题 | 版本 | 类型/风险 | 状态 | 完成时间 |
|---|---|---|---|---|---|
| chg-08d78d0a | E2E 变更验证 | v2.0.0 | normal / high | done | 约 2026-12-08（Unix 1797477017，早于当前约 9 天） |

也就是说，最近一次发版是 12 月上旬的 v2.0.0（高风险、已完成），12-17 当天无发布、无变更单。如果你怀疑 12-17 有异常与发版相关，从变更记录看可以排除当天发布因素；需要的话我可以再帮你查该应用更早（30 天内）的变更或当天的日志/链路。

### 工具调用列表（含失败原因）

```json
[
  {
    "tool_code": "accounts.list",
    "allowed": true,
    "mode": "read_only",
    "status": "ok",
    "summary": "可见集成账号 2 个（共 2 个）"
  },
  {
    "tool_code": "changes.list",
    "allowed": true,
    "mode": "read_only",
    "status": "ok",
    "summary": "窗口内无变更单",
    "round": 1
  },
  {
    "tool_code": "changes.list",
    "allowed": true,
    "mode": "read_only",
    "status": "ok",
    "summary": "变更单 1 条",
    "round": 2
  },
  {
    "tool_code": "execution.tasks.propose",
    "allowed": true,
    "mode": "require_confirm",
    "status": "ok",
    "summary": "生成执行计划的权限校验（真实执行仍须人工确认）"
  }
]
```

---

## Q6 防编造：erp-crm 昨天报了什么错

- 问题：`erp-crm 昨天报了什么错`
- 上下文：`{"provider_id": "glm5.3"}`
- 提问时间：2026-12-26T17:03:18+08:00
- session_id：`730314cf-2e43-4a54-b9ab-7956971af033`
- 回答时间：2026-12-26T17:03:44+08:00
- HTTP 状态/耗时：200 / 26.32s
- 返回状态：`degraded`（`degraded_reason=agent_loop_exhausted`）

### 完整回答

AI 助手暂未生成有效分析结论，已展示可用的只读上下文，请结合告警与监控人工判断。

不确定项（uncertainties）：
- 模型在追加只读取数的预算内仍未给出结论，已按已获取上下文保守回答

### 工具调用列表（含失败原因）

```json
[
  {
    "tool_code": "accounts.list",
    "allowed": true,
    "mode": "read_only",
    "status": "ok",
    "summary": "可见集成账号 2 个（共 2 个）"
  },
  {
    "tool_code": "logs.search",
    "allowed": true,
    "mode": "read_only",
    "reason": "no_account",
    "status": "skipped",
    "round": 1
  },
  {
    "tool_code": "logs.search",
    "allowed": true,
    "mode": "read_only",
    "status": "ok",
    "summary": "窗口内无匹配日志",
    "round": 2
  },
  {
    "tool_code": "logs.search",
    "allowed": true,
    "mode": "read_only",
    "reason": "log search timeout",
    "status": "error",
    "summary": "日志检索 error",
    "round": 3
  },
  {
    "tool_code": "logs.search",
    "allowed": true,
    "mode": "read_only",
    "reason": "log search timeout",
    "status": "error",
    "summary": "日志检索 error",
    "round": 4
  },
  {
    "tool_code": "execution.tasks.propose",
    "allowed": true,
    "mode": "require_confirm",
    "status": "ok",
    "summary": "生成执行计划的权限校验（真实执行仍须人工确认）"
  }
]
```

---

## Q7 正常实例：2026-12-26 bi-prd-mysql 有没有异常

- 问题：`2026-12-26 bi-prd-mysql 有没有异常`
- 上下文：`{"provider_id": "glm5.3"}`
- 提问时间：2026-12-26T17:06:43+08:00
- session_id：`86f96d12-6387-412a-819c-8d8ea054b5a8`
- 回答时间：2026-12-26T17:11:43+08:00
- HTTP 状态/耗时：200 / 300.15s
- 返回状态：`degraded`（`degraded_reason=model_failed`）

### 完整回答

AI 助手暂未生成有效分析结论，已展示可用的只读上下文，请结合告警与监控人工判断。

不确定项（uncertainties）：
- 模型调用失败：model provider request failed: Post "https://token.tclpv.com/v1/chat/completions": context deadline exceeded (Client.Timeout exceeded while awaiting headers)
- 请检查模型 Provider 配置与网络可达性后重试；不要据此直接执行变更

### 工具调用列表（含失败原因）

```json
[
  {
    "tool_code": "accounts.list",
    "allowed": true,
    "mode": "read_only",
    "status": "ok",
    "summary": "可见集成账号 2 个（共 2 个）"
  },
  {
    "tool_code": "execution.tasks.propose",
    "allowed": true,
    "mode": "require_confirm",
    "status": "ok",
    "summary": "生成执行计划的权限校验（真实执行仍须人工确认）"
  }
]
```

---

## 执行备注

- 203 改造前运行版本：`2daa443ddc3eb37604d581742497807cb61f5523`；`/readyz` 为 `ready`，migration `0130/0130 up_to_date=true`。
- 模型配置排查：默认 provider 原为 `deepseek`，对话请求返回 400（类型 b 但不可用），已停用；`glm5.3` 可用。`glm5.3` 原 `reasoning_effort=high` 时 Q2 两次调用 300s 超时；改为 `low` 后 Q4 17s、Q6 26s 返回，但 Q2/Q3/Q7 仍出现 300s 模型超时降级。Q1、Q2 基线记录为 `high` 配置，Q3/Q4/Q6/Q7 为 `low` 配置；超时统一记为模型调用超时，不记为工具失败。
- Q2/Q3/Q7 的降级回答无有效诊断结论；Q7 工具调用记录中可见 `metrics.query` 因旧实现不支持 `resource_id` 而全部 `skipped/no_account`（步骤 5 缺陷证据）。
- 原始会话/消息均保留在 203 数据库，可按 session_id 查询：Q1 conversation `bb1a85ab-64ef-47b5-96d1-caddcdb84d8c`，Q2 baseline `7a8154d7-8024-4d7d-a196-666462994066`，Q3 `ea5d987b-1e4b-445f-94ce-e1d604623ce8`，Q4 `c1263ce3-88ce-4624-8889-8a59d435b3c4`，Q6 `730314cf-2e43-4a54-b9ab-7956971af033`，Q7 `86f96d12-6387-412a-819c-8d8ea054b5a8`。
- Q7 首次尝试（session `554e6de8-4151-483c-823a-4b107bf4ad5d`，因模型第二轮调用 150s 无响应由客户端中止，未保存完整回答）：工具调用 `accounts.list` ok、`assets.get` ok、`resources.list` skipped/no_account ×1、`metrics.query` skipped/no_account ×3；体现步骤 5 前 `metrics.query` 不识别 `resource_id` 的问题。
