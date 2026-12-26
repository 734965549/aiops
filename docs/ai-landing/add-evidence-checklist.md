# 新增证据或工具检查表

> 步骤 16、18、23、24、25 必用。来源：`rds.parameters.query`、ELB 后端健康、`alert.cluster.analyze` 三次实现的实际改动，以及 K8s 事件接入时漏掉 8 处的教训。
> 逐项勾选。用不到的写"不适用"和原因，不要留空。

## 1. 先确认数据真的拿得到

- [ ] 用真实实例调用一次接口，保存一份脱敏后的返回样例，放进测试夹具。
- [ ] 确认所需的云上开关、收费条件、最小只读权限、时间跨度限制和限流。
- [ ] 确认空结果、没开关、没权限三种情况的返回有什么区别。

拿不到就停在这里，在路线图 §6 写明原因，不要先写代码。

## 2. 后端：采集

- [ ] 客户端：`internal/observability/infrastructure/provider/huawei/`，只写只读接口。
- [ ] 数据结构：`internal/ai/evidence/`，带 `schema_version`、窗口、采集时间、是否截断、缺失说明。
- [ ] 端口：`internal/ai/application/`；实现：`internal/ai/infrastructure/observability/`。
- [ ] 采集前校验账号数据范围（`AccountAccessAuthorizer`）。
- [ ] 有独立超时；失败不影响其他证据。
- [ ] 脱敏：SQL 参数、账号、完整客户端 IP、令牌都不落库、不进提示词、不进日志。

## 3. 后端：接进分析（最容易漏）

- [ ] 快照保存：`snapshot_store.go` 或同类文件。保存失败时不把它当作有效证据。
- [ ] 证据信封：`chat_evidence_envelope.go` 或对应的 `envelopesFrom...`。
- [ ] 类型映射：`observationEvidenceType`（`chat_scenario_evidence.go`）。
- [ ] 追问复用：`decodeEvidencePayload`（`session_evidence_reader.go`）和 `applyReusedEvidencePayload`。
- [ ] 证据定位：`buildEvidencePayloadIndex`（`evidence_pointer.go`），否则平台事实会被校验剔除。
- [ ] AI 助手预取：`chat_context.go`。
- [ ] 告警分析：`analyze_service.go` 的 `payload`，以及 `analysis_prompt.go` 的 `analysisPromptExtras` 和 `buildAnalysisUserPrompt`。
- [ ] 场景计划：对应场景的 `EvidencePlan`、`DeriveFacts`、`Classify` 和缺失证据。
- [ ] 缺失证据填充：`chat_engine_facts.go` 的 `fill...ShapingState`；告警分析一侧看 `analyze_scenario_shaping.go`。
- [ ] 留存清理：确认证据随现有保留期清理。
- [ ] 装配：`cmd/api/wire_*.go`，AI 助手和告警分析两边都要注入。

## 4. 后端：如果同时提供工具

- [ ] 注册：`chat_tool_registry.go`。
- [ ] 描述和参数声明：`chat_engine_bridge.go`，步骤 5 的一致性测试会自动检查。
- [ ] 提示词说明：`chat_prompt.go`，写清楚什么时候用、不能用来说明什么。
- [ ] 裁剪优先级：`chatObservationKeepRank`（`chat_prompt_budget.go`）。漏了会最先被裁掉。
- [ ] 需要限制取值来源的参数：`chat_tool_provenance.go`。
- [ ] 权限迁移：参考 `migrations/0130_*`，`read_only`，绑定 admin。其他角色由你决定。
- [ ] 迁移版本断言：`pkg/database/migrate_test.go`。

## 5. 前端

- [ ] 证据名称：`web/src/components/diagnosisPresentation.ts`。
- [ ] 工具名称：`web/src/views/ai-assistant/composables/answerPresentation.ts` 和 `toolReason.ts`，包括失败原因的中文。
- [ ] 证据详情能正常打开，不显示英文机器键。

## 6. 测试

- [ ] 正常、空结果、部分失败、超时、无权限、被截断。
- [ ] 查询失败时，回答不能说成"没有异常"。
- [ ] 脱敏测试：放入手机号、密码、完整 IP，断言结果里找不到。
- [ ] 追问时能复用，换时段后会重新采集。
- [ ] 回放样例至少一个，放入 `testdata/replay/cases/`。

## 7. 文档

- [ ] `ops/ai-contract.md`：证据结构、触发条件、边界。
- [ ] `ops/cloud-observability-contract.md`：新增的云接口和权限。
- [ ] `ops/migration-contract.md`：新迁移。
- [ ] `docs/acceptance-checklist.md`：验收项。
- [ ] 路线图 §5 覆盖表和 §6 进度。
