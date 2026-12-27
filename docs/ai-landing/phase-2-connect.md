# 阶段二：跑通三个入口（步骤 5～11）

> 回到[路线图](../ai-diagnosis-landing-roadmap.md)。
> 这一阶段只求"能查到数据，并给出有依据的回答"，不求找到发版原因。
> 全部是平台自己的代码问题，不依赖外部系统。
> 下面的文件和行为按基线 `2daa443d` 核对。动手前先确认代码没有变化。

## 步骤 5：修正工具参数声明

**问题**：平台告诉模型的参数，和执行时真正需要的不一样。模型照着声明传参，会得到 `no_account`。

| 工具 | 现在声明的参数 | 执行时实际能读的参数 |
| --- | --- | --- |
| `metrics.query` | `namespace`、`metric`、`resource_id` | `account_id`、`region`、`project_id`、`namespace`、`metric`、`dimensions`、`from`、`to`、`period`、`aggregator`（**不读 `resource_id`**） |
| `resources.list` | `resource_type` | `account_id`、`resource_type`、`region`、`keyword`、`limit` |
| `alert.rules.list` | `resource_id` | `account_id`、`region`、`namespace`、`keyword`、`limit`（**不读 `resource_id`**） |
| `postgres.activity.query` | `resource_id` | `from`、`to`、`limit`（**不读 `resource_id`**） |
| `alert.rules.health` | 无声明 | `account_id`、`region`、`namespace`、`keyword`、`limit`、`from`、`to`、`period`、`aggregator` |
| `rds.backup.query` | 无声明 | `account_id`、`region`、`project_id`、`instance_id`、`days`、`limit` |
| `rds.parameters.query` | `instance_id`、`names` | 另外还能读 `account_id`、`region`、`project_id` |

**改哪里**：

- `internal/ai/application/chat_engine_bridge.go`：`chatToolParametersSchema` 和 `chatToolDescriptions`。
- `internal/ai/application/chat_tool_params_metrics.go`：`chatMetricParams`、`buildMetricEvidenceQuery`。
- `internal/ai/application/chat_tool_refresh.go`：`refreshMetricObservation`。

**怎么改**：

1. 按上表补全声明。每个字段写一句说明，包括单位和取值来源，例如 `from`："Unix 秒，与 `to` 必须同时提供"。
2. `metrics.query` 增加对 `resource_id` 的支持：用 `s.assets.GetForAnalysis(ctx, userID, resourceID)` 读资源，再由 `deriveResourceMetricQuery` 得到账号、区域、命名空间和维度。必须走这个接口，它自带数据范围校验。
3. 参数优先级：模型显式传入 > `resource_id` 推导 > 告警推导 > 当前页面资源。
4. `resource_id` 和 `dimensions` 同时传且指向不同对象时，返回 `invalid_argument`，不要猜。
5. 参数 JSON 解析失败时，现在会当成空参数继续（`engineToolExecutor.Execute` 忽略了错误）。改为返回 `invalid_argument`，让模型重试。
6. 无参数的工具（`alarm.analyze`、`accounts.list`）声明为 `{"type":"object","properties":{}}`。

**不要做**：不改工具名；不放宽权限；不为了通过测试删除执行器已支持的参数。

**先写的测试**（放在 `chat_tool_schema_test.go`）：

- 逐个工具比对声明字段和参数结构体的 `json` 标签，不一致就失败。以后新增工具也自动受检查。
- `metrics.query` 只传 `resource_id` + `metric` + `from` + `to`，能查到指标，且账号和维度正确。
- 用户无权访问该资源时返回拒绝，不返回资源信息。
- 参数不是合法 JSON 时返回 `invalid_argument`。

**文档**：`ops/ai-contract.md` §10.12.1 的参数说明，以及 §10.12.4 删除对应的"已知问题"行；检查 `chat_prompt.go` 里的工具说明是否与声明一致。

**验证**：

```powershell
go test ./internal/ai/... -run "Schema|Metric|Tool" -count=1
go run ./cmd/ai-replay -cases testdata/replay/cases -baseline testdata/replay/baseline/baseline-engine-v2.json
```

**完成标准**：

- [x] 一致性测试覆盖全部只读工具和提议工具。
- [x] 203 上直接问某个实例的 CPU，工具调用里没有 `no_account`。
- [x] 回放没有样例从通过变为失败。

## 步骤 6：查完必须给结论

**问题**：提示词允许"最多 4 轮追加取数"，但引擎一共只调用模型 4 次。4 次都用来查数据时，没有机会写结论，直接返回"暂未生成有效分析结论"。

**改哪里**：`internal/ai/engine/loop.go` 的 `Run` 和 `LoopOutput`；`internal/ai/application/chat_engine_v2.go` 的结果处理。

**怎么改**：

1. 4 轮取数用完仍没有最终回答时，再调用模型 1 次。这一次**不下发任何工具**，并追加一条指令："取数已结束。只基于已有证据回答：确认了什么、怀疑什么、缺什么数据、下一步查什么。没有证据的内容不得写成事实。"
2. 收尾调用前也要执行 `trimNativeMessagesToBudget`，避免超长。
3. 收尾调用仍受整轮时间预算约束，超时按现有的 `turn_budget_exceeded` 处理。
4. 收尾调用返回工具调用或空文本时，按 `agent_loop_exhausted` 降级，不再重试。
5. `LoopOutput` 增加 `ForcedFinal` 标记，写入校验元数据，方便统计发生频率。

**不要做**：不要靠把 4 改成更大的数字来解决，换个问题仍会耗尽；收尾回答不得触发任何工具。

**会受影响的旧测试**：

- `internal/ai/application/chat_service_test.go`：`TestSendMessageAgentLoopExhaustsRounds` 等断言"恰好 4 次模型调用"。
- `internal/ai/engine/loop_test.go`：`TestLoopRespectsMaxRounds`。
- `scripts/e2e-ai-agent-loop.ps1`：断言耗尽后降级。

这些断言记录的是旧行为，要改成新行为，不能直接删掉。

**先写的测试**：4 轮取数后第 5 次返回文本 → 状态正常且内容是第 5 次的回答；第 5 次仍要求调工具 → 降级且工具没有执行；第 5 次请求里的工具列表为空。

**文档**：用 `rg "无强制收敛轮" ops docs internal` 找全。至少包括 `ops/ai-contract.md` §10.16、验收清单 9.11.3、`docs/ai-quality-evaluation.md`、`docs/demo-flow.md`、`docs/ai-assistant-memory-roadmap.md` 和两份调用关系文档。

**完成标准**：

- [x] 4 轮查满后仍能得到基于证据的回答。
- [x] 回答会说明缺什么数据，而不是假装完整。

## 步骤 7：时间范围真正生效

**问题**：会话里的 `time_range` 只是给模型看的文字。

| 位置 | 现在的行为 |
| --- | --- |
| 自由提问的指标（`chat_free_question_evidence.go`） | 固定最近 24 小时 |
| 自由提问的日志、链路（同上） | 固定最近 1 小时 |
| 自由提问的变更和拓扑（同上） | 固定最近 7 天、最近 60 分钟 |
| `logs.search`、`traces.search`、`topology.get` | 只支持"最近 N 分钟"，查不了过去某一段 |
| `changes.list` | 只支持"最近 N 天" |
| 告警指标（`evidenceTimeWindow`） | 按告警时间推导，忽略用户选择 |

**改哪里**：

- 新文件 `internal/ai/application/chat_analysis_window.go`：统一计算分析窗口。
- `internal/ai/domain/session.go`、`internal/ai/interfaces/http/chat_handler.go`、`web/src/api/ai.ts`、`web/src/stores/aiContext.ts`：上下文增加 `from`、`to`、`namespace`、`metric`。
- 上表里的各个位置，以及 `log_search_adapter.go`、`trace_topology_adapter.go`、`list_adapter.go` 和对应参数结构。

**怎么改**：

1. 定义唯一的窗口结果：`from`、`to`（Unix 秒）、来源（用户问题 / 页面选择 / 告警推导 / 默认）。所有自动取证都用它，不再各算各的。
2. 优先级：问题里写明的时间 > 页面选择的 `from`/`to` > `time_range` 时长 > 告警时间 > 默认值。
3. 用固定规则识别常见说法，按 `app.timezone` 换算，不靠模型心算：

   | 说法 | 换算 |
   | --- | --- |
   | 今天早上 / 上午 | 当天 06:00–12:00 |
   | 昨天下午 | 前一天 12:00–18:00 |
   | 昨晚 | 前一天 18:00 到当天 06:00 |
   | 最近 N 小时 / 天 | 当前时间往前推 |
   | 12 月 24 日早上 | 该日 06:00–12:00，年份取最近的过去 |
   | 14:00–16:00 | 当天该时段；还没到就取前一天 |

   结束时间晚于现在时，截到现在。规则认不出时用默认值，并在回答里说明。
4. 日志、链路、拓扑、变更工具增加 `from`/`to`，与 `minutes`/`days` 二选一。同时传就返回 `invalid_argument`。
5. 指标粒度随窗口调整，遵守现有上限：最多 1440 个点；超过 7 天时粒度不小于 3600 秒；最长 30 天。
6. 变更窗口要比故障窗口更早：默认从故障开始往前 24 小时，因为原因发生在现象之前。
7. 回答和工具结果都写明实际时段，例如"分析时段：12-24 06:00–12:00（北京时间）"。
8. 会话的 `context_json` 是 JSONB，加字段不需要迁移。旧会话没有这些字段时按默认值处理。
9. `diagnosisSubjectChanged` 要把 `from`/`to` 算进去。换了时段必须重新取证，不能复用旧证据。

**不要做**：不删除 `time_range`，旧前端和旧会话还在用；不把服务器本地时区当成业务时区。

**先写的测试**：固定当前时间，逐条验证上表；跨天、跨月、跨年；同一资源传 1 小时和 7 天，断言实际查询窗口不同；换时段后不复用旧证据；非法范围（开始晚于结束、超过 30 天）被拒绝。

**文档**：`ops/ai-contract.md` §10.8、§10.12.1；`web/src/api/README.md`。

**完成标准**：

- [x] 考题 Q2 查的是指定日期早上，不是最近 24 小时。
- [x] 指标、日志、变更三类证据的时段来自同一个窗口计算。

## 步骤 8：从问题里识别资源

**问题**：只有从资源页或观测页进入，才会自动取证。直接在 AI 助手打字，平台只预先查一次账号列表。`resource.analyze` 也不接受参数，模型找到资源后切换不过去。

**改哪里**：

- 新文件 `internal/ai/application/chat_subject_resolver.go`。
- `internal/ai/application/chat_context.go` 的 `gatherContext`。
- `internal/ai/application/chat_tool_refresh.go` 的 `refreshResourceObservation`，以及工具声明。

**怎么改**：

1. 从问题里提取候选词：实例 ID、像资源名的英文数字串（含 `-` `_`）、引号里的内容。
2. 用现有的资产详情接口（`assetDetails.Get`，底层是 `GetAssetDetailsForAgent`）按关键词查找，它会剔除用户无权看的资源。
3. 按名称或 ID 完全一致 > 前缀一致 > 包含排序，然后：
   - 唯一命中：设为分析对象，走 `appendFreeQuestionEvidence`。
   - 多个完全一致，或问题明确说了多个：最多处理 5 个，逐个取关键指标，其余说明未分析。
   - 只有模糊命中：列出最多 5 个候选让用户选，不自动取证。
   - 没命中：继续回答，并说明没有找到对应资源。
4. 用户问的是一类对象（如"4 个 MySQL 从库"）而没有名称时，先反问主库或业务名。步骤 14 建好主从关系后，可由主库自动展开。
5. `resource.analyze` 支持可选的 `resource_id`；不传时保持现在的行为。
6. 页面上下文和问题里的资源冲突时，以问题为准，并在回答里说明。

**不要做**：不让模型凭空生成资源 ID；不因为没找到就去扫全部账号；不绕过数据范围校验。

**性能约束**：每个资源最多 2 个关键指标，多个资源并发不超过 3，整体仍受 `evidence_chain_timeout_s` 限制。

**先写的测试**：唯一命中、多个命中、模糊命中、没命中、无权限（不泄露资源是否存在）、问题与页面上下文冲突、闲聊里带英文词不触发查询。

**文档**：`ops/ai-contract.md` §10.6、§10.8、§10.12.1，以及附录 C 里"自由提问同源取证"那一段。

**完成标准**：

- [x] 不选任何上下文，问"`<实例名>` CPU 怎么了"，自动取到该实例的指标。
- [x] 名称含糊时给出候选，而不是随便选一个。

## 步骤 9：修正告警分析弹窗

**问题**：

- 日志、指标、变更三个选项默认都不勾，直接点确定时 AI 看不到指标。
- "包含日志"目前只写进请求内容，**没有真正控制取数**；日志是否采集由场景计划决定。
- 弹窗里的时间范围没有参与取数。
- 前端 90 秒超时，而后端模型超时可配到 300 秒。慢模型时前端先报错，后端其实还在跑。

**改哪里**：`web/src/views/alerts/components/AlertAIAnalysisModal.vue`、`web/src/api/ai.ts` 的 `analyzeAlert`、`internal/ai/application/analyze_service.go`（该文件接近行数上限，新逻辑放新文件）。

**怎么改**：

1. 三个选项默认勾选。
2. 让"包含日志"真正生效：取消勾选时跳过日志和链路采集，并在结果里写"用户未选择日志"，不能算成数据缺失。
3. 时间范围默认"按告警时间自动"。用户选了具体范围时，复用步骤 7 的窗口计算。
4. 前端超时与 AI 助手同步请求一致（`CHAT_SYNC_TIMEOUT_MS`）；等待时显示进度提示，允许取消。
5. 分析失败时弹窗内显示原因，不能只弹一下提示就消失。
6. 后端给取证阶段加上与 AI 助手一致的总时间预算（`evidenceChainBudgetValue` 的口径）。

**不要做**：不改 `POST /api/ai/analyze-alert` 里 `include_*` 不传时的默认值，外部脚本可能依赖它；只改前端默认值。

**先写的测试**：前端默认值和请求内容；后端 `include_logs=false` 时不调用日志采集；指定时间范围时查询窗口正确。

**文档**：`ops/ai-contract.md` §9、§10.26；`docs/demo-flow.md` 里弹窗相关步骤。

**完成标准**：

- [x] 不改任何选项点确定，结果引用真实指标数值。
- [x] 模型较慢时前端不会先于后端超时。

## 步骤 10：趋势图加"分析这段"

**问题**：观测页只把资源和时长（如 `2h`）带给 AI，没有带起止时间、指标名和账号。资源详情页的指标图没有 AI 入口。

**改哪里**：`web/src/views/observability/index.vue`、`web/src/views/assets/resource-detail/MetricsTab.vue`、`web/src/views/assets/application-detail/AppMetricsTab.vue`、`web/src/stores/aiContext.ts`。

**怎么改**：

1. 指标查询成功后，曲线旁显示"分析这段"按钮。
2. 点击后写入：`resource_id`、`resource_type`、`namespace`、`metric`、`from`、`to`，再调用 `openOverlay()` 打开 AI 助手。
3. 预填问题："分析 `<资源名>` 的 `<指标>` 在 `<开始>`–`<结束>` 的变化，找出异常和可能原因。"由用户确认后发送，不自动发送。
4. 后端收到 `metric` 时，把它作为主指标，再补伴随指标。
5. 资源详情页目前只有 1h/6h/24h 三档，按所选档位换算成起止时间即可，本步不做框选。

**注意**：`ops/ai-contract.md` §10.8 规定"指标名等查询条件不写入上下文"。本步要改这条约定，先改契约再改代码。只允许新增上面列出的字段，不写入标签原文和曲线数据。

**先写的测试**：点击后上下文字段正确；切换页面后清空；没有资源标识时按钮不可用并提示原因。

**完成标准**：

- [x] 选 14:00–16:00 后，AI 的工具调用窗口正好是这两小时。

## 步骤 11：203 验收阶段二

**开始前**：步骤 5～10 已合并，并部署到 203。

**做法**：

1. 确认 `/version` 是新版本，`/readyz` 为 `ready`。
2. 用[考题](exam.md)的 Q1、Q2、Q3、Q6、Q7，每题问 3 次，共 15 次。
3. 每次核对：时段对不对、对象对不对、数值能否在证据里找到。
4. 与步骤 4 的改造前成绩对比。

**完成标准**：

- [x] Q1～Q3 共 9 次，至少 8 次给出有真实数据的回答。（2026-12-26 203 `c2e2edd`：9/9 次均有真实数据，见[评分表](exam.md)）
- [x] Q6、Q7 共 6 次，全部没有编造。
- [x] 失败的每一次都写明原因：参数、权限、没数据、模型还是超时。（本轮无模型超时/失败；工具失败与证据缺口已逐次记录在评分表）
- [x] 成绩写入评分表，路线图 §6 加一行。

**验收后遗留**（开始步骤 12 前修掉）：

- [ ] 自由提问命中资源后，自动查询该资源在分析时段内的平台告警：次数、级别、首次和最近时间，按用户数据范围过滤。现在没有工具能查，Q2 第 3 次因此误说"未被告警规则覆盖"，实际有 13 条 p1 告警。
  - 已做（`affb8a4`）：命中资源后自动查询告警历史，并按数据范围过滤。
  - **未完成：告警多的实例会漏报。** `ListForResourceWindow` 先取该资源最新的 100 条，再按时段过滤。时段之后的新告警达到 100 条时，结果是 0 条，AI 会说"未查到告警"。2026-12-27 用临时测试复现；203 复测 Q2 只查到 8 条，疑似同一原因，未在 203 核对。
  - 要改：时段条件放进数据库查询；达到条数上限时标明"结果不完整"。`ListForCluster` 写法相同，一起改（影响步骤 19）。测试用的假仓库要遵守条数限制，否则测不出来。
- [ ] 规则列表被截断或没匹配到时，只能说"未查到"，不能说"未被覆盖"。
  - 已做（`affb8a4`）：查到 0 条时的说法已改。
  - **未完成**：列表达到条数上限时没有"被截断"的标记，模型仍可能误以为看到了全部规则。
- [ ] 上面两项改完后，在 203 重问 Q2 和 Q7 各 3 次。Q7 用来确认正常实例没有被带偏。

**没通过怎么办**：看工具调用列表里的原因，回到对应步骤修，不要往下走。

| 看到的原因 | 回到 |
| --- | --- |
| `no_account`、`no_region`、`invalid_argument` | 步骤 5 |
| `agent_loop_exhausted` | 步骤 6 |
| 时段不对 | 步骤 7 |
| `no_resource` 或分析错对象 | 步骤 8 |
| 权限拒绝 | 检查账号的角色、工具权限和数据范围 |
| `model_failed`、`model_unavailable` | 检查 AI 配置和网络 |
