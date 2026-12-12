# W4 收官：设计依赖项评估决策记录

> 日期：2026-12-07。批次 W4a/W4b/W4c/W4e 已实施落地（各批 commit 附验证记录）。本文登记 W4 范围内**评估后确认为设计依赖、不宜在缺乏上游决策时实施**的四组缺口，含证据、推理与重估触发条件。模式同 `docs/execution-agent-evolution-evaluation.md`。

## 1. 告警/仪表盘列表数据范围过滤 —— ~~暂缓~~ **已解除（批次 2，2026-12-09 用户决策）**

**事实**：
- `MatchedScopes` 在授权链已贯通（alert/asset 路由授权响应均携带），但全平台**没有任何模块消费它做对象级过滤**——grep 全仓无过滤调用点。
- 数据范围类型为 all/department/team/custom（`internal/identity/domain/access_control.go`），属组织维度；告警/资源的归属维度是 application/resource/account——**两套维度之间的映射语义从未定义**（部门范围如何映射到"哪些应用的告警"？custom 范围配置结构无 application_ids 之类载体）。
- 告警路由的 `SkipDataScope` 现状不是"漏实现"，而是"语义不存在所以无从实现"。

**推理**：在映射语义未定义前实施过滤必然产生错误语义（要么过严漏告警，要么过宽形同虚设），且需平台级统一设计而非告警单模块擅自解释。这与动态菜单同属"需先与后端权限模型联动设计"类别。

**重估触发条件**：identity 模块完成数据范围→业务维度映射设计（决策记录形式），或出现明确的多团队隔离生产需求。

**解除登记（2026-12-09，批次 2）**：用户在全缺口重估路线图中选择解除暂缓，三项设计决策已确认：
(1) 映射语义沿用资产先例——team 范围→归属账号 `owner_team` 派生（`labels.account_id` 直连 + `resource_id` 经 asset_resource 兜底），无归属信息严格不可见；
(2) v1 仅 team/all 在列表过滤生效，department/region/tag/custom 登记为组织维度预留；
(3) 覆盖面告警列表 + Dashboard 告警派生块。
已落地：AlertFilter.OwnerTeams + 持久层派生 SQL、AlertService.List 严格过滤、Dashboard 三服务装饰器收窄（AIFocus 缓存键含范围指纹防泄露）、应用层/装饰器单测 13 例、`scripts/e2e-datascope-alerts.ps1`。
后续切片：告警详情对象级收窄、执行任务/变更事件过滤、§10.6.4 labels 载体与账号归属载体的口径统一评估。

## 2. 动态菜单 —— 暂缓（计划自身定性）

计划文档原文即为"需先与后端权限码联动设计"。菜单树与权限码的派生关系、菜单元数据归属（前端路由表 vs 后端下发）均无决策。无新证据，维持暂缓。

**重估触发条件**：权限码治理设计启动（权限码目录化是前置）。

## 3. CMDB 演进四项（负样本统计 / trace attributes 证据 / decay worker / 服务身份自动降级）—— 暂缓（ADR 未评审）

**事实**：`docs/adr-cmdb-trust-provenance.md` 状态为**提议中**——"本文决策评审通过前不改变现有接口语义"。四项全部属于该 ADR 迁移顺序表步骤 4/6 的实施内容：
- 自动降级机制 = 决策 6 承诺（步骤 4）
- trace `db.system`/`server.address` 证据 = 迁移步骤 6，依赖 SigNoz trace 属性扩展
- decay worker 与负样本统计支撑 T 级判定所需的数据基础（决策 1/2）

**推理**：在未评审的 ADR 上抢跑实施会产生与最终决策冲突的接口/迁移，违背项目自身的决策程序。这不是工作量问题而是顺序问题。

**重估触发条件**：ADR 评审通过、迁移顺序表步骤 2（origin/trust_level/evidence_refs 字段迁移）启动。

## 4. 结论

W4 波次可实施项已全部落地：Dashboard 降级可区分（W4a）、审计 IP/UA 回填与 CSV 语义（W4b）、静默到期恢复（W4c）、回放门禁（W4e）。设计依赖项不是"未完成"，而是**按其性质正确定位在上游设计阶段**——与计划"后续波次在前序批次完成后展开细化"的表述一致。


---

## 解除登记：动态菜单（批次 3，2026-12）

**决策**：用户选择"全部重新评估实现所有暂缓项"，权限码目录化+动态菜单落地。

- 后端新增 `GET /api/identity/me/permissions`：当前用户有效权限码全集（去重排序）。
- 前端菜单项声明模块主读权限码（`web/src/layouts/navigation.ts`），`BasicLayout` 按权限过滤，空组整组隐藏。
- **已确认的边界**：
  - 菜单过滤只是导航层；直接 URL 访问不做前端路由加固，API/路由 RBAC 仍是权威控制。
  - 权限会话级加载（bootstrap/登录），权限变更下次登录生效。
  - 加载失败 fail-open 全量显示（导航层不影响真实鉴权）。
  - `/ai-assistant` 映射 `app:ai:chat`（使用型权限）而非 read 权限；`/executions/resources` 映射 `app:executions:agents:manage`（管理面）；`/system` 聚合页以落地页 `/system/ai-config` 的主读权限 `app:ai.providers:read` 近似——单码映射在聚合页的粒度边界已登记台账。

---

## 解除登记：CMDB 演进四项（批次 W9/X5 收官复核，批次 Y1 登记）

§3 原判"暂缓（ADR 未评审）"的四项，经批次 W9/X5 实施后全部落地，ADR 迁移顺序表已逐项翻正（`docs/adr-cmdb-trust-provenance.md` 顶部状态表）：

- **服务身份自动降级**（原决策 6/步骤 4）：T3 边级门槛 + `EvaluateTriggeredCandidate` 重判 + 窗口化降级策略落地（`internal/asset/application/service_identity_automation.go`）。
- **trace `db.system`/`server.address` 证据**（原步骤 6）：批次 X5 落地——SigNoz 属性列查询扩展 + 周期扫描 worker（`trace_scan_worker`，config-gated 默认关）+ 双端确定性解析；hostname 形式 server.address 与华为 APM 属性查询为契约登记边界。
- **decay worker**：`candidate_expiry_worker.go` 候选过期 worker 落地。
- **负样本统计**：`resolution_negative.go` 落地，支撑 T 级判定数据基础。

原"重估触发条件"（ADR 评审通过、步骤 2 启动）已满足且超额完成至步骤 6；步骤 7–9（诊断归属锚定工作负载）按证据完备性主线推进，部分实施状态见 ADR 状态表。
