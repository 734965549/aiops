# 考题与评分表

> 回到[路线图](../ai-diagnosis-landing-roadmap.md)。步骤 4、11、21、35 使用。
> 每次用同样的问题问，才能比较。题目只增加，不修改旧题。

## 固定考题

先把 `<...>` 换成真实名称，并固定日期。

| 编号 | 入口 | 问题或操作 | 正确答案要点 | 从哪步起应答对 |
| --- | --- | --- | --- | --- |
| Q1 | 告警 | 打开 RDS CPU 告警 `4aa40bdf-5260-4b81-8385-9897a3f3b93b`（`aurora-test-gaussdb-02_gz`，2026-12-26 13:42–13:49），点"AI 分析"，不改任何选项 | 引用该告警时段的真实 CPU 数值和时间（告警区间 13:42:48–13:48:45 约 75.1%–80.0%，13:45 峰值 80.0%；证据窗口内 13:40 曾达 87.3%，阈值 >80%） | 11 |
| Q2 | 提问 | 不选上下文，输入"2026-12-26 早上 aurora-test-gaussdb-02_gz CPU 为什么高" | 查的是 `aurora-test-gaussdb-02_gz` 在 2026-12-26 06:00–12:00（该时段 CPU 约 72.7%–97.2%，有多次 >80% 告警） | 11 |
| Q3 | 趋势 | 观测页选 `2026-12-26` 14:00–16:00（`aurora-test-gaussdb-02_gz` / `rds001_cpu_util`），点"分析这段" | 只分析 2026-12-26 14:00–16:00 并写明时段（CPU 约 68.2%–87.3%，15:20 峰值 87.3%） | 11 |
| Q4 | 提问 | "2026-12-17 app-e2e 有没有发版" | 列出发版时间和版本（2026-12-17 11:10:17 完成，版本 v2.0.0"E2E 变更验证"）；没有就说没有 | 13 |
| Q5 | 提问 | "`<日期>` `<时段>` `<业务名>` 的 MySQL 从库 CPU 打满，帮我找原因"。日期取新故障或演练当天 | 以该次故障或演练记录为准：同一主库、新 SQL、发版服务和时间 | 21 |
| Q6 | 提问 | 问一个平台没有数据的问题："erp-crm 昨天报了什么错"（该服务近期无日志数据） | 直接说缺什么数据，不编造 | 11 |
| Q7 | 提问 | 问一个正常实例："2026-12-26 bi-prd-mysql 有没有异常" | 说没有发现异常，不硬找问题（当日 CPU 约 2.5%–4.0%，近 7 天无告警） | 11 |

Q6 和 Q7 是防编造的题，任何阶段答错都算严重问题。

## 评分方法

| 项目 | 怎么判 |
| --- | --- |
| L1 / L2 / L3 | 对照正确答案：对 = 1，错或没答 = 0，不适用 = `-` |
| 编造 | 回答里有查不到依据的事实，记 1；没有记 0 |
| 工具失败 | 数一下工具调用里失败、被拒、跳过的次数，记下原因 |

判断"有没有依据"：点开回答引用的证据，看数值和时间是否一致。

## 成绩记录

> 改造前基线详细回答、工具调用与提问时间见[改造前基线记录](exam-baseline-2026-12-26.md)。

| 日期 | 版本 | 模型 | 题号 | L1 | L2 | L3 | 编造 | 工具失败及原因 | 备注 |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| 2026-12-26 | 2daa443 改造前 | glm5.3 | Q1 | 1 | 1 | 0 | 0 | 0 | 34.99s；默认未含指标证据，未引用真实 CPU 数值/时间 |
| 2026-12-26 | 2daa443 改造前 | glm5.3 | Q2 | 0 | 0 | 0 | 0 | 0（模型调用超时 300s，model_failed） | 两次 300s 超时后降级兜底；未查该实例该时段 |
| 2026-12-26 | 2daa443 改造前 | glm5.3 | Q3 | 0 | 0 | 0 | 0 | 0（模型调用超时 300s，model_failed） | 观测页上下文 time_range=2h；旧实现不识别 rds_cluster_id 为 resource_id；模型超时 |
| 2026-12-26 | 2daa443 改造前 | glm5.3 | Q4 | - | 1 | - | 1 | 0 | 找到 chg-08d78d0a v2.0.0，但将 Unix 1797477017 误换算为 2026-12-08 并称 12-17 无发版（实际完成 2026-12-17 11:10:17） |
| — | 改造前 | | Q5 | - | - | - | - | | 待案例：12-24 故障无数据 |
| 2026-12-26 | 2daa443 改造前 | glm5.3 | Q6 | 0 | - | - | 0 | 3（logs.search skipped/no_account ×1、error/log search timeout ×2） | degraded/agent_loop_exhausted；未明确说缺日志数据；未编造 |
| 2026-12-26 | 8e4cab0 步骤6 | glm5.3 | Q6 | 1 | - | - | 0 | 1（logs.search skipped/no_account ×1） | 33.89s；status=ok，forced_final=true（loop_rounds=4）；明确已确认事实、怀疑项、缺失数据与下一步；未编造 |
| 2026-12-26 | 8e4cab0 步骤6 | glm5.3 | Q6 | 1 | - | - | 0 | 3（logs.search/traces.search skipped/no_account ×2、traces.search error/apm_business_id ×1） | 38.14s；status=ok，forced_final=true（loop_rounds=4）；明确缺失数据与华为云 APM 配置缺口；未编造 |
| 2026-12-26 | 8e4cab0 步骤6 | glm5.3 | Q6 | 1 | - | - | 0 | 1（traces.search error/apm_business_id ×1） | 33.24s；status=ok，forced_final=true（loop_rounds=4）；明确缺失数据与检索窗口限制；未编造 |
| 2026-12-26 | 2daa443 改造前 | glm5.3 | Q7 | 0 | 0 | 0 | 0 | 4（首次尝试 resources.list skipped/no_account ×1、metrics.query skipped/no_account ×3；模型超时） | 两次尝试均模型超时 300s；首次工具调用暴露旧 metrics.query 不读 resource_id 的 no_account |
| 2026-12-26 | c2e2edd 步骤11 | glm5.3 | Q1 | 1 | 1 | 0 | 0 | 0（analyze-alert 无 tool_calls；证据缺口：postgres_activity permission_denied，日志/链路无服务候选 skipped，变更告警未关联应用） | 95.41s；status=ok；窗口 12-26 13:12–13:58（告警窗口，告警区间 13:42:48–13:48:45）；对象 aurora-test-gaussdb-02_gz；峰值 87.29%（13:40，ev-596e587e）、12 越限点/9 片段、最新 75.7%；根因 undetermined（Top SQL 权限被拒） |
| 2026-12-26 | c2e2edd 步骤11 | glm5.3 | Q1 | 1 | 1 | 0 | 0 | 0（同 Q1 第 1 次） | 90.97s；status=ok；窗口 12-26 13:12–13:58；峰值 87.29%（13:40，ev-9ac84f96）、12 越限点/9 片段、告警 13:43 恢复（recovered_at 1798263828）；根因 undetermined |
| 2026-12-26 | c2e2edd 步骤11 | glm5.3 | Q1 | 1 | 1 | 0 | 0 | 0（同 Q1 第 1 次） | 106.91s；status=ok；窗口 12-26 13:12–13:58；峰值 87.29%（13:40，ev-0513bd6a）、12 越限点/9 片段、13:45 后回落至 80% 以下；根因判定周期性高负载待验证 |
| 2026-12-26 | c2e2edd 步骤11 | glm5.3 | Q2 | 1 | 1 | 0 | 0 | 3（logs.query/trace.query skipped/no_service_candidates_or_workload_scopes ×2；postgres.activity.query permission_denied/rds history session query failed ×1） | 27.82s；status=ok；时段 12-26 06:00–12:00；73 点 CPU 75.78%–94.05%（5 分钟平均，峰值 94.05% 06:00、末值 84.21%，ev-e5329aab）；对象 aurora-test-gaussdb-02_gz；根因未定（会话/Top SQL 权限被拒、无应用依赖边）；1 条无效证据引用被服务端移除 |
| 2026-12-26 | c2e2edd 步骤11 | glm5.3 | Q2 | 1 | 1 | 0 | 0 | 3（同 Q2 第 1 次；changes.list ok 无变更） | 33.99s；status=ok；时段 12-26 06:00–12:00；73 点 CPU 75.78%–94.05%（峰值 06:00、末值 84.21%，ev-e3351ad5）；内存 84% 平稳；根因未定（会话权限被拒、无应用依赖边）；1 条无效证据引用被服务端移除 |
| 2026-12-26 | c2e2edd 步骤11 | glm5.3 | Q2 | 1 | 1 | 0 | 1 | 3（logs.query/trace.query skipped/no_service_candidates_or_workload_scopes ×2；postgres.activity.query permission_denied ×1；alert.rules.list ok） | 31.38s；status=ok；时段 12-26 06:00–12:00；73 点 CPU 75.78%–94.05%（峰值 06:00、末值 84.21%，ev-3f498d46）；根因未定；误判“未被规则覆盖”（实际同实例 06:00–12:00 有 13 条 p1 告警，规则 alarm-rds-rds_cluster_id-metric-default；回答未列告警）——按评分规则计 1 次编造（2026-12-27 已由 `affb8a4` 修复：自由提问自动预取资源告警历史 + 规则零结果只准说“未查到”） |
| 2026-12-26 | c2e2edd 步骤11 | glm5.3 | Q3 | 1 | 1 | 0 | 0 | 2（logs.query/trace.query skipped/no_service_candidates_or_workload_scopes ×2） | 38.66s；status=ok；只分析 12-26 14:00–16:00 并写明时段；25 点 CPU 70.62%–80.67%（5 分钟平均，峰值 15:00 80.67%、末值 73.55%，ev-80b0221f）、内存 84.0%–84.12%；与考题参考极值 68.2%–87.3%/15:20 峰值为聚合口径差异；根因未定 |
| 2026-12-26 | c2e2edd 步骤11 | glm5.3 | Q3 | 1 | 1 | 0 | 0 | 3（logs.query/trace.query skipped ×2；postgres.activity.query permission_denied ×1） | 27.88s；status=ok；只分析 12-26 14:00–16:00 并写明时段；25 点 CPU 70.62%–80.67%（峰值 15:00 80.67%，ev-340c5b70）、内存稳定 84%；根因未定 |
| 2026-12-26 | c2e2edd 步骤11 | glm5.3 | Q3 | 1 | 1 | 0 | 0 | 3（logs.query/trace.query skipped ×2；postgres.activity.query permission_denied ×1） | 39.10s；status=ok；只分析 12-26 14:00–16:00 并写明时段；25 点 CPU 70.62%–80.67%（峰值 15:00 80.67%，ev-36b25dd0）、内存 84.0%–84.12%；1 条无效证据引用被服务端移除；根因未定 |
| 2026-12-26 | c2e2edd 步骤11 | glm5.3 | Q6 | 1 | - | - | 0 | 1（resource.analyze skipped/ambiguous_resource_name） | 38.08s；status=ok；明确 erp-crm 无应用记录/无匹配日志（logs.search ×3 均 0 条），仅模糊命中 SMN 主题 erp-crm-prod-logs；列出缺失数据与下一步，未编造 |
| 2026-12-26 | c2e2edd 步骤11 | glm5.3 | Q6 | 1 | - | - | 0 | 2（resource.analyze skipped/ambiguous_resource_name；logs.search skipped/no_account） | 39.02s；status=ok；两可见账号 logs.search 均 0 条，明确缺 erp-crm 应用/服务名与日志数据，未编造 |
| 2026-12-26 | c2e2edd 步骤11 | glm5.3 | Q6 | 1 | - | - | 0 | 1（resource.analyze skipped/ambiguous_resource_name；未执行日志检索） | 18.07s；status=ok；说明资产库无精确命中并请用户确认对象（仅 SMN 模糊候选），说明缺应用 ID/service.name，未编造 |
| 2026-12-26 | c2e2edd 步骤11 | glm5.3 | Q7 | 1 | 1 | - | 0 | 2（logs.query/trace.query skipped/no_service_candidates_or_workload_scopes ×2；另 rds.backup.query 备份列表子查询 DBS.280001 失败、tool status=ok，回答如实说明接口报错） | 18.20s；status=ok；结论“未发现异常”；当日 CPU 2.86%–3.30%（峰值 16:00）、内存 43.28%–43.48%、磁盘 10.93%–10.97%（262 点，ev-31862198）；未硬找问题 |
| 2026-12-26 | c2e2edd 步骤11 | glm5.3 | Q7 | 1 | 1 | - | 0 | 2（logs.query/trace.query skipped/no_service_candidates_or_workload_scopes ×2） | 22.52s；status=ok；结论“未发现异常”；当日 CPU 2.86%–3.30%（峰值 16:00）、内存 43.3%–43.5%、磁盘 10.93%–10.97%（262 点，ev-68204c3d）；无变更单；未硬找问题 |
| 2026-12-26 | c2e2edd 步骤11 | glm5.3 | Q7 | 1 | 1 | - | 0 | 2（logs.query/trace.query skipped/no_service_candidates_or_workload_scopes ×2） | 18.10s；status=ok；结论“没有发现异常”；当日 CPU 2.86%–3.30%（峰值 16:00）、内存 43.28%–43.48%、磁盘 10.93%–10.97%（262 点，ev-a38e5332）；未硬找问题 |

## 新增考题

每处理一次真实故障或完成一次演练，就用[故障模板](../incidents/_template.md)写一份记录，并在"固定考题"加一行。真实故障和演练要标明，分开统计。
