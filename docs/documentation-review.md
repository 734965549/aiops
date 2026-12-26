# 文档与当前实现复核记录

- 最近全量复核：2026-11-24（代码基线 `4b9ad68`）；此后按批次登记机制持续追加（最新批次见文末），头部基线不再逐批更新。
- 复核方式：静态核对代码、路由、前端页面、迁移、测试与 E2E 脚本。各批次登记中“已落地”表示代码路径存在，“有验证覆盖”表示仓库存在对应测试或脚本，均不等于当次运行已通过；运行证据以各批次登记的验证记录为准。

## 1. 复核范围

- 项目入口：`README.md`。
- 后端与共享包：`cmd/`、`internal/`、`pkg/` 及目录级 README。
- 前端：`web/src/api/`、`views/`、`router/`、`stores/`、布局与页面级组件。
- 稳定契约：`ops/*.md`。
- 数据与交付：`migrations/`、`deployments/`、`scripts/`。
- 产品、架构、演示、验收和发布文档：`docs/*.md`。

## 2. 统一状态口径

| 口径 | 含义 |
| --- | --- |
| 已落地 | 对应代码路径、路由或页面存在；完成范围仍需看边界说明 |
| 部分落地 | 主路径存在，但 Provider、自动化、前端或其他子能力尚未完整交付 |
| 规划/未落地 | 只有设计、契约草案或待办，没有可使用的实现路径 |
| 有验证覆盖 | 存在单元测试、前端测试或 E2E 脚本，并注明覆盖范围 |
| 已验证 | 在明确环境和日期实际执行并通过；必须另附执行记录，不能由脚本存在推断 |

fake/mock、真实云账号、可选 worker、后端 API、前端 UI 和独立外部进程必须分别描述，不能用一个“已完成”合并。

## 2.5 诊断引擎 v2 迁移进度登记（2026-12-03）

- 阶段 0-3 已完成：回放设施与双基线、工具注册表、证据信封、新引擎骨架+生产灰度接线
  （`ai.engine_v2_enabled` 默认关，契约附录 C）。
- **阶段 4 已完成**（PG 迁为场景包）：pglongtx 单一实现承载全部场景知识——
  Match/EvidencePlan/DeriveFacts/Classify/Recommendations（接口方法）+
  MissingEvidence/PlatformInferences/UndeterminedHypotheses（导出函数，场景自含类型）。
  关键切片：
  (1) payload 类型中立化 `internal/ai/evidence`（application 别名兼容）；
  (2) 事实/分类/建议/推断/假设/缺失证据全部单一实现，旧引擎薄委托、v2 装配同源；
  (3) 决策 4 核心闭环：事实与分类以权威措辞注入 system prompt；
  (4) v2 诊断附件语义与旧引擎对齐（统计/锚点/缺失证据/推断/假设，
      平台推断先于模型推断的顺序保真）；
  (5) 接口较 adr 草案两处调整（Classify/Recommendations 增加 evidence 参数——
      分类与模板需 payload 结构化字段，决策 1 注明实现时以评审为准）；
  (6) **回放真实性修正**：夹具网关此前拒绝 alarm.analyze 等只读工具导致采集短路，
      legacy 回放从未检验诊断链——修复后 PG 样例三轮 confirmed 分类真实产出，
      基线重新固化；root_cause_code 断言双引擎生效（负向验证门禁有效）。
- 阶段 4 有意保留项：
  摘要/证据行模板（postgresDiagnosisSummary/EvidenceLines 等）属回答整形格式化，
  双引擎共享且无诊断逻辑，留 application；统计派生小函数因应用层整形类型需要
  保留一份（约 20 行，随阶段 6 旧引擎退役自然消亡）；
  引擎内 PG 场景分支最终删除在阶段 6 随旧引擎退役进行。
- 已知灰度边界：进程级指标/变更源采集仍缺席（按设计如实记缺失证据）。
- **批次 3.7b 已完成**（2026-12）：EvidencePlan 驱动采集编排落地——
  伴随资源指标采集由场景计划声明驱动，替代长事务硬编码门；
  `pglongtx`/`hostsat` 场景包导出伴随规格（RDS 4 指标 / ECS cpu/mem/disk 三维度，
  告警主指标自动排除），chat 与 analyze 两路同源分发；
  场景知识归场景包，采集执行机械共享（观测/审计/快照/裁剪语义不变）。
  随场景注册激活修复两个暴露缺陷：casual 闲聊模式不再注入诊断场景提示词附加段；
  测试装配与生产同源（TestMain 注册三场景包），消除场景机制测试空转。
  **批次 4.1 已完成**（2026-12-06，vision 迁移）：native 协议多模态 content parts
  承载图片输入（wire 序列化复用文本协议形状）；引擎 LoopInput.Images 只附着本轮
  user 消息（casual/诊断两路）；useEngineV2 图片排除分支删除，vision 门控保持在
  消息入口（语义不变）；无原生协议 provider 的带图消息仍回退 legacy vision 通道
  （该通道随批次 4.2 内核删除消亡，届时此类 provider 带图按诚实拒绝——契约同步登记）。
  **3.7c 流式增量已完成**（2026-12-06）：native 协议 SSE 流式与文本协议同语义——
  delta 逐字推送、partial/incomplete 中断口径一致，错误分类补齐
  （ABORTED 不产出降级回答、429 限流带恢复提示、调用失败归类 model_failed）。
  **3.7c 逐轮裁剪已完成**（2026-12-05）：native 循环逐轮按输入预算裁剪——
  与文本协议同口径降级顺序（最旧历史整条丢弃→最旧工具结果截断 256 字节+诚实标记），
  tool pairing 只截内容不整条丢；裁到最小仍超限不发送必败请求，prompt_trim_exhausted
  审计可区分；预算与文本协议同源 promptBudgetFor（provider 窗口感知）。
- **阶段 5 已完成**（第二场景：主机资源饱和 hostsat，adr 候选评估默认推荐）：
  (1) **退出条件达成——internal/ai/engine/ 零改动**：场景经现有注册表在装配层
      （main.go/replay runner）接入，场景抽象检验成立；
  (2) 场景知识设计：饱和是状态不是根因——Classify 只确认哪个资源以何种模式饱和
      （cpu/memory/disk_saturation，high），负载驱动因保持未定；DeriveFacts 消费
      富 payload 推导越限幅度+模式事实（持续型/阵发型/多日反复）；建议安全措辞
      （持续型才可容量评估、不得建议重启、变更只生成待确认处置计划）；8 场景测试；
  (3) **生产空转缺口修复**：engineSubjectFromContext 此前未填充 MetricCode/Labels，
      场景 Match 在生产永远 0 分（PG 同样受害）——回放/生产不对称空洞，
      已修复并加 3 个防空洞测试；
  (4) **generic 空转空洞同步修复**：generic.DeriveFacts 此前消费私有薄类型
      MetricPayload，与生产信封真实类型 *evidence.MetricEvidenceResult 不匹配，
      生产 v2 从未推导 generic 事实——已迁移为消费富 payload；
  (5) root_cause_code_v2 新断言字段显式记录能力差：legacy 无主机饱和场景知识
      诚实产出 undetermined（非回归），v2 断言 cpu_saturation；
      负向验证门禁有效；v2 基线按新能力重新固化（行为增强非掩盖回归）。
- 阶段 5 遗留（3.7a 部分收口）：进程级指标/变更源采集未接入（EvidencePlan 已声明为可选，
  缺失时按设计记缺失证据）；ECS 伴随指标采集编排已随批次 3.7b 落地。
  **3.7a 已完成**：hostsat MissingEvidence 导出补齐——与 EvidencePlan 同源推导
  （不维护第二份类型清单），v2 装配回填 hostsat 场景标记并填充缺失证据；
  "缺失证据：…"uncertainties 渲染移出 PG 专属块改为场景通用（统一硬化）。
  进程级/变更源在采集编排接入前恒显式缺失，是有意诚实语义。
- **3.7d 已完成**（巡检证据范围解析真实化，3.6d 前置解锁）：region 取账号登记首个值
  （无登记透传空串按 provider 语义处理）；服务目标只来自 CMDB 已验证观测别名层，
  traces/logs 按服务逐份采集独立归因（上限 8），无已验证别名显式失败 no_verified_service_names
  并记 evidence_scope_gap；analysis 改逐证据评估（多服务不再塌缩）；affected_resources
  真实归因不再伪造 payment-service。e2e-inspection 应用创建带已验证别名走真实路径。
  3.7b 采集编排重构有意迟到至批次 4 后（观察期度量基线保护）；批次 4 待观察期确认。
- **3.6d 已完成**（巡检证据拓扑接入，3.7d 解锁后实施）：finding Detail 附服务归属应用的
  cloud_sync 派生拓扑边摘要（只读已物化边，每发现至多 3 条，无边/无归属原样保留）；
  不改动持久化模型与 DTO 形状，完整拓扑视图仍在资产拓扑页。
- **阶段 6 前半已完成**（新引擎默认开启，观察期开始）：
  (1) `ai.engine_v2_enabled` 改 *bool——nil 缺省启用新引擎，显式 false 回退旧引擎
      （观察期回滚通道，沿用 ServiceIdentityAutomationEnabled 惯例）；
      provider 不支持原生协议/带图片自动走旧引擎的门控不变；
  (2) **校验元数据覆盖缺陷修复**：finalizeAnswer 此前直接覆盖 gen.Validation，
      v2 的 engine/intent/scenario/tool_protocol/evidence_reused 在生产持久化前
      被丢弃——契约附录 C 承诺的审计通道空转；已改合并语义，
      legacy 路径显式补标 engine=legacy/tool_protocol=text；
  (3) v2 三个降级返回点（native 不可用/运行错误/预算耗尽）同步补引擎标记——
      降级行恰是观察期度量最关键数据；
  (4) 观测查询口径：ai_analysis_output.validation jsonb 按 engine 分组对比
      degraded 占比（退出条件：降级率显著低于基线）。观察期度量 SQL：
      ```sql
      SELECT validation->>'engine' AS engine,
             count(*) AS total,
             count(*) FILTER (WHERE validation->>'status' = 'failed') AS validation_failed,
             count(*) FILTER (WHERE validation ? 'degraded_reason'
                              OR validation->>'status' = 'degraded') AS degraded_rows,
             round(100.0 * count(*) FILTER (WHERE validation ? 'degraded_reason'
                     OR validation->>'status' = 'degraded') / count(*), 2) AS degraded_pct
        FROM ai_analysis_output
       WHERE created_at > now() - interval '7 days'
       GROUP BY 1 ORDER BY 1;
      ```
      注：degraded 判据以落库 validation 实际键为准，首轮观察先用该查询
      核对键名分布再固化报表；legacy 行engine=legacy 由平台显式写入。
  (5) 契约附录 C 同步默认值与回滚通道；2 个合并语义回归测试钉住。
- 阶段 6 后半（原计划待观察期确认；**用户决策 2026-12-06 提前实施**，不等观察期）：
  删除旧引擎生成内核与场景专用字段、引擎目录 postgres 字样清查、
  types a/b/c 文本协议执行路径退役评估。按批次 4 切片推进：
  - **批次 4.0 已完成**（2026-12-06，回放门禁基线固化）：删除前验证双通道一致——
    legacy/v2 基线均 2/2 通过、turn 结构相同；baseline.json 冻结为删除后对照基准
    （非活跃门禁）。回放 runner 删除 legacy 对比通道：`-engine` 开关退役，
    RunCase/scriptedChatClient/legacy fixture 端口全删（v2 harness 直驱 engine 内核，
    不经 ChatService——与 legacy 通道的 ChatService 路径覆盖差异随 4.2 内核删除消亡）；
    样例 yaml 文本协议 script 块清除，script_native 转为必填。删除后 v2 输出对
    冻结 legacy 基线比对无回归。
  - **批次 4.2 已完成**（2026-12-07，旧引擎内核删除）：`chat_loop.go` /
    `chat_validation_retry.go` 删除，`generateAnswer` 单路径直驱 v2；
    `ai.engine_v2_enabled` 灰度开关全域退役（service/config/main）。
    切片 4.2a 先把共享取数实现迁出旧循环（commit 5207915）。
    删除过程中修复三个真实缺陷：(1) trust wording 护栏原只接在旧重试链上、
    v2 路径从未生效——重接共享 finalizeAnswer 并补审计字段；
    (2) v2 生成路径从未注入 memory_cases（knowledge appendix 有、memory 丢）——已修复；
    (3) 桥接层未注册/执行类工具无拒绝观测落账——补齐，安全审计面与 legacy 一致。
    审计连续性保障：引擎新增 ToolExecutionRounds/RoundsExhausted，
    `loop_rounds` 口径与 legacy 对齐（单发=0、每轮取数计 1）；轮数耗尽按
    `agent_loop_exhausted` 同码降级、回合时间预算按 `turn_budget_exceeded` 同码、
    裁剪耗尽按 `prompt_budget_exceeded` 同码、空文本按 `model_output_invalid` 同码；
    prompt 遥测字段（estimate/budget/output_limit）v2 同源填充。
    门控精确化：目录内存在但缺原生能力的 provider 在消息入口显式拒绝
    （FAILED_PRECONDITION）；无可用 provider 仍走 §10.17 `model_unavailable` 降级。
    契约变更登记：chat 校验重试退役（自由文本只清洗）、`forced_convergence`/
    `validation_retried`/`validation_retry` 审计键退役、模型风险分级/确认声明/
    insufficient_context 自声明通道退役、通用聊天 knowledge 逐条标注退役
    （postgres 模板 platform_rule 标注存活）、跨轮去重与强制收敛机制退役。
    memory 案例语义演进：v2 案例承载正文摘要、结构化建议数组为空为预期形态。
    测试迁移 28→0：native 脚本 fake（tool:/tools: 指令）+ 流式模拟 + 存储格式种子；
    行为差异均以对齐 v2 语义的新断言钉住，非简单删除。
  - **批次 4.3 已完成**（2026-12-07，文本协议执行路径退役评估——评估登记，不删除）：
    生产消费面盘点结论（证据以源码行为为准）：
    (1) **存活且保留**——两条结构化单发通道不迁移也不删除：
        analyze-alert 经 `ChatCompletionExecutor.Invoke`（toolgateway/chat_completion.go）
        走文本单发 + JSON 信封输出（`parseAnalysis` 结构化解析是其输出契约，
        原生 function calling 对零工具单发无增益）；
        服务身份双判 `service_identity_judge.go:48` 经 `registry.Complete` 文本单发——
        同理为零工具结构化输出场景，保留即正确形态。
    (2) **零消费死面**（编译验证，退役候选，删除决策留待后续批次）：
        `ChatClient.Complete/CompleteStream`（应用层接口方法，v2 后无消费者）、
        `ProviderRegistry.CompleteStream/CompleteVision/CompleteStreamVision`、
        `ChatVisionClient`/`ChatVisionCompleter` 接口（vision 已走 native 多模态）、
        执行器文本流式/vision 实现（chat_client.go，约 150 行）。
        关键事实：native 流式实现（native_completion.go）与文本流式零共享机械——
        删除文本流式不影响 native 路径；chat_stream_retry 测试覆盖的是文本专有重试逻辑。
    (3) 类型 a/c 不是文本协议问题：类型 a/c 为外部编排/自定义通道，经 Invoke 工具接口
        交互，与类型 b 的模型文本补全无涉；评估对象仅为类型 b 执行器
        （同一 ChatCompletionExecutor 实现 Invoke+文本+native 三组方法）。
    (4) 保留决策：`Complete` 文本单发在判定器与 analyze 存活期不删除；
        死面删除（接口裁剪+执行器文本流式/vision）建议与 analyze 结构化输出演进
        一并评估——analyze 若未来迁移自由文本或结构化原生输出，文本通道可整体退役。
  - **批次 4.4 已完成**（2026-12-07，回放门禁验证 + 文档收官）：
    (1) 最终回放验证：活跃 v2 基线与冻结 legacy 基线均 2/2 通过、无回归——
        删除后 v2 行为与删除前 legacy 在录制场景上一致，迁移行为保真闭环；
    (2) 一致性清查：`engine=legacy` 审计标记、灰度开关、forced_convergence/
        validation_retried 审计键全域为零；validation 元数据均为 v2 口径；
        internal/ai/README §8.4 循环约束、契约 §10.16/附录 C、ADR 决策 7 阶段 6
        均已同步为删除后语义；
    (3) 所有权评估结论（批次 4 计划项，评估不盲删）：
        buildDiagnosis/buildPlatformFacts fallback 链仍承载证据稀疏场景的
        诊断抽屉展示（引擎场景包只推导度量类事实，告警快照级平台事实由该链装配）——
        确认为 application 层回答整形职责保留，非迁移桥接死码；
        其中 postgres 分支是 pglongtx 场景推导为空时的纵深兜底，生产极少触发但语义连贯；
        未来与 EvidencePlan 采集编排一并评估是否并入场景包；
        evidence_reuse.go 的 postgres_activity/postgres_lock 条目是证据类型级
        复用资格登记（信封契约标识符），非场景逻辑泄漏；
        postgresDiagnosisSummary/EvidenceLines 模板为回答整形格式化（阶段 4 已登记
        所有权），单引擎后该 justification 持续成立。
    批次 4（旧引擎删除 + 回放门禁）全切片收官。

## 3. 全局基线与模块修正

### 根 README

- 将单一 `✅` 模块表改为“当前实现、前端入口、验证覆盖、完成边界”矩阵。
- 补充 `cmd/ai-orchestrator` 和 `pkg/auth`，更新 Alert、Asset、Execution、AI、Observability、Inspection 职责。
- 修正 AI Provider 配置：空库时从 YAML 播种，之后以数据库为事实源，不再描述为单纯内存注册表。
- 补充前端实际页面、AI 浮层与内存队列、静态菜单和路由仅校验登录的边界。
- 补齐 AI 证据脚本，以及真实 CES、RDS PostgreSQL 历史会话的外部资源前提。
- 增加 `npm test`，避免只构建而不执行现有 Vitest 覆盖。
- 统一默认管理员语义：`0016` 种子后，`0044` 会锁定仍使用已知默认密码的账号；dev/test bootstrap 与生产管理员初始化分开说明。
- 补齐 Audit、CES 资源同步、CES 告警同步等契约索引。
- 将云接入、观测、巡检和 Agent 的“下一阶段新增”旧表述改为当前能力与未完成边界。

### 后端与契约索引

- `internal/README.md`：补齐全部业务上下文职责、输入输出和运行时形态，明确 Asset goroutine、可选 Alert worker、可选 ai-orchestrator 和外部 Execution Agent。
- `ops/README.md`：收录全部 14 份契约，建立契约到代码、前端、迁移和验证证据的映射，明确 fake 与真实验收、规划与已实现章节的区别。

### Identity 模块（第二轮）

- 重写 `internal/identity/README.md`，移除粤语和历史“已验证”结论，补齐认证、外部身份、授权、权限管理、前端、迁移和测试覆盖。
- 更新 `ops/auth-contract.md`：补全 logout、公开路由、refresh 轮换/降级、限流、OAuth state、access token 边界和认证审计语义。
- 更新 `ops/identity-api-contract.md`：补全权限管理范围、数据范围实际调用边界、`attr_subject`、授权 403 响应和审计失败语义。
- 更新前端 API 与验收说明，明确 E2E 只覆盖用户角色主链路，动态菜单和全部权限写接口不能据此标记通过。
- 同步演示与 Compose 文档中的默认管理员前提，避免把完整迁移误解为 admin/admin123 必然可登录。
- ~~登记前端 access/refresh token 写入 localStorage 与项目安全约束的冲突~~ 已于 2026-12-04 修复：浏览器认证迁移至 httpOnly cookie 双通道（`ops/auth-contract.md` §7），前端持久化存储不再落 token。

### Alert 模块（第三轮）

- 新增 `internal/alert/README.md`，说明 Webhook、生命周期、状态机、接入源、CES 拉取、前端、审计、迁移和真实验证覆盖。
- 更新 `ops/alert-contract.md`：手动同步改为已实现；补充当前创建/更新源的 Integration 权限、列表/详情数据范围边界、静默无自动到期 worker、实际审计与迁移。
- 将历史验收记录改为当前 E2E 覆盖，明确转派、静默、备注、通用 Webhook 等不在 `e2e-alert.ps1` 中。
- 更新 `ops/huawei-ces-alert-sync-contract.md`，区分已落地代码、fake E2E 和真实云/多实例剩余验收。
- 修正演示中的告警源字段为 `id/secret`，明确响应不回传明文 Token；同步前端 API 与验收清单。

### Asset / CMDB / 资源拓扑（第四轮）

- 新增 `internal/asset/README.md`，覆盖注册表、匹配规则、云同步、拓扑、资源解析、前端、迁移和验证覆盖。
- 修正拓扑前端文档：独立为 `asset-topology.ts`，手工关系允许跨应用；普通拓扑/解析只有静态 RBAC。
- 统一 CES 默认资源组口径：默认候选名未命中可进入全部资源组并集，显式组未命中失败；同步修正云观测契约、ADR、Runbook 与验收清单。
- 重排验收章节为 2.1–2.7，补充 E2E 真实覆盖及前后端 updated_at 排序差异。
- 将 Sync 数据范围、审计生命周期、triggered_by/后台 reaper、云应用命名四项代码差距写入契约、ADR、Runbook、backlog 和本记录，未将其伪装为文档已完成。（四项均已于 2026-12-04 修复：审计生命周期/triggered_by/周期 reaper、云应用命名、Sync 数据范围。）
- 更新 dimension 支持方案状态，实施前背景与实现后真实账号记录分开表述。

### Runbook 处置预案（第五轮）

- 新增 `internal/runbook/README.md`，说明模板、推荐、Execution 展开、风险、dry-run、前端、审计和验证覆盖。
- 重写 `ops/runbook-contract.md`，区分已落地的模板/推荐/模拟多步任务与未落地的 Command Spec、medium_selector、Runbook→Agent。
- 明确推荐 API 不限制状态，只有创建 Execution 时强制 processing；DELETE 是软停用，更新全量替换步骤，历史任务使用 snapshot。
- 明确 `default_dry_run` 只是元数据，实际 dry-run 由任务请求和步骤支持共同决定。
- 同步前端 API、验收和演示：后端 CRUD 完整，前端仅列表、详情、启停，当前无独立 Runbook 前端 Vitest。

### Execution / Execution Agent（第六轮）

- 新增 `internal/execution/README.md`，说明核心状态机、确认/拒绝、模拟执行、Runbook、Medium/Spec、Agent 协议、前端、审计和验证覆盖。
- 重写 `ops/execution-contract.md`：补齐任务日志、AI/Inspection 来源、confirm=false 拒绝、Agent 同步执行拦截和 adapter 保留边界。
- 重写 `ops/execution-agent-contract.md`：修正 Medium 权限、静态注册令牌、Agent Token、无 mTLS、显式介体、租约响应、日志/结果和实际 E2E 范围。
- 明确 Agent 创建/lease/result 不回写 Alert execution_created/started/finished，不能套用普通模拟任务时间线结论。
- 同步前端 API、验收和演示：Agent 是服务端控制面 + PowerShell fake，不是独立 Agent 产品或完整管理 UI。

### Dashboard 首页驾驶舱（第七轮）

- 新增 `internal/dashboard/README.md` 和 `ops/dashboard-contract.md`，把 Dashboard 从“只有一页聚合摘要”补齐为独立模块与稳定契约。
- 明确聚合字段：active 只排除 closed，recent 最多 10 条，processing_alerts 包含 new/acknowledged/processing 且最多 5 条。
- 明确后端单项失败降级为 0/空且没有 degraded 字段，真实 0 与降级 0 不可区分；前端整体失败显示 `—`，无专门错误 Alert。
- 补充 Runbook 推荐组装、Readiness 独立加载、静态 RBAC 与无数据范围过滤。
- 同步前端 API、验收和演示：当前无专用 Dashboard E2E 或前端 Vitest，Identity E2E 只调用一次摘要。

### Audit 审计中心（第八轮）

- 新增 `internal/audit/README.md`，重写 `ops/audit-contract.md`，补齐写入链路、真实 resource_type/action 目录、精确查询、权限、认证审计和完整性边界。
- 明确前端 Resource/User/Trace 聚合只基于当前页，分类卡与 total 口径不同；CSV 请求 1000 条会被后端截为 100，实际最多导出第一页 100 条。
- 登记资源类型快捷选项与真实写入类型不一致、标准 recorder 不传 IP/UA、服务端无通用 Payload 脱敏、无专用 Audit E2E/前端 Vitest 等差距。
- 明确审计写入不与业务共享统一事务，当前主要调用点为 best-effort；修正 Alert CES“最终状态与审计同事务提交”的旧描述，实际为先提交状态再独立写审计。
- 明确 login/refresh/logout 属于 Identity `iam_auth_audit` 和独立接口，不在 `/api/audits`；无修改/删除 HTTP API 不等于 WORM 或存储级不可篡改。
- 顺带修正 Identity 文档中 Asset Sync 数据范围旧引用，与 Asset 轮次结论对齐；未修改任何业务实现。

### Integration 接入账号（第九轮）

- 重写 `internal/integration/README.md`，移除旧粤语说明，补齐六条路由、五类权限、Provider/auth 矩阵、凭据、事务、extra_config、前端和验证覆盖。
- 更新 `ops/cloud-observability-contract.md` §4/§10/§11：明确列表 keyword、部分更新、软删除清密文、字段级 checker、failed 业务状态、默认 capabilities 和密钥轮换边界。
- ~~明确当前所有 checker 都不访问真实外部服务~~ 2026-12-04 起 signoz/prometheus/华为 AKSK 已真实探测（华为 agency/none、prometheus none 无 base_url 仍为材料校验占位）；capabilities 仍不代表 Adapter 实测通过；失败结果落库后 HTTP 仍可为 200 + OK。
- ~~agency 前端缺字段、失败检查仍显示成功 Toast~~（2026-12-03 已修复）；仍无关键字/检查历史/凭据清空 UI，以及无多版本解密、外部 Secret Manager 和在线重加密流程。
- 明确凭据省略/空对象保留、切 none 不清密文、删除软账号+硬凭据、审计事务外 best-effort；新华为默认 CES 与 0029 历史账号 native 分开。
- 同步根 README、internal/ops 索引、整体调用关系、前端 API、验收和演示；E2E 仅覆盖 none 主路径，未修改业务实现。

### Observability 与证据快照（第十轮）

- 重写 `internal/observability/README.md`，更新云观测契约 §5/§8/§10，明确四个公共查询路由与内部资源/规则/RDS Port 的区别。
- 按 Adapter 重写真实/fake 矩阵：华为 AK/SK 指标、资源/规则、logs（LTS）、traces/topology（APM）有真实路径（后三者配置驱动、待真实账号验收），agency 不降级；SigNoz logs/traces/metrics/topology 与 Prometheus metrics/alert rules 已真实接入（未配置凭证回退 fake），其余能力仍 fake。
- 修正公共指标 project_id 旧示例、拓扑缺失 account_id 和 P99 旧描述；补充真实 CES period/filter 枚举与公共静态 RBAC/无数据范围边界。
- 区分查询 DTO、普通证据摘要与 AI 定稿 payload：普通 Metrics 有查询参数但无 payload；AI 先 collecting，定稿 hash 落库后才进入模型，OK 快照失败 fail-closed。
- 补入 `ai.postgres_activity.v1` 快照、普通证据保存失败与审计 best-effort 的不同语义；~~当前无公共证据详情 API/UI~~（2026-12-07 复核：已落地——`GET /api/observability/evidence/:evidence_id`（数据范围校验 + evidence_get 审计，契约 §5.5）+ 全局 EvidenceDrawer 组件：payload/purged/仅摘要三态展示，AI 回答事实/根因/依据中的 ev-* 引用可点击打开）。
- 明确两个 E2E 都使用 fake/mock：普通查询脚本不是真实云验收，AI 证据脚本验证模型输入与快照 hash，也不是实际 CES 验收。

### Inspection 巡检中心（第十一轮）

- 重写 `internal/inspection/README.md`，更新云观测契约 §6–§8/§10，明确 10 个路由、静态 RBAC、同步手动运行和后端转执行。
- 明确 EvidenceAnalyzer 是固定阈值规则，不是 AI Agent；schedule 无 worker，cancelled 无调用点，notification 和 accepted/dismissed 未落地。
- 登记采集固定最近 1h/cn-north-4/SYS.ECS/空 dimensions，真实华为指标会失败；affected_resources 仍是固定示例，fake E2E 不能代表真实云巡检。
- 明确 Run 通常直接返回终态，全部证据失败也可 HTTP 200 + status=failed；Findings/Recs/终态 Run 同事务，审计 best-effort。
- 明确转执行只允许 agent 且 medium_id 必填，无自动介体；Recommendation 不存 task_id 或完成回写，创建与状态更新非同一事务。
- 修正 E2E 归属：Inspection 脚本只覆盖 fake 主路径，Execution Agent 脚本不经过 Recommendation；前端无转执行入口和 Vitest。

### AI Provider 与工具网关（第十二轮）

- 新增 `internal/ai/README.md`，更新 AI 契约 §3–§8、审计目录、整体调用关系与调用关系图，固定 Provider 生命周期、三类 Executor、出站限制和工具权限边界。
- 明确数据库与当前进程运行时两层事实源，单条加载失败、多实例不广播、upsert 全量覆盖和删除语义；enabled 不是健康状态，保存不做测试连接。
- 修正 api_key 只返回 has_api_key、headers 原样保存/返回、页面编辑清 headers，以及 0048 DB 30000ms 与应用/GORM 300000ms 默认值差异。
- 拆分直接 Provider 转发、告警分析和对话本地工具三条链；对话 8 个内置只读工具补齐 postgres.activity.query，执行类工具不进入 Agent Loop。
- 按代码修正 require_confirm 的 permits_unconfirmed_invoke 豁免、直接调用非 all 数据范围入口 403，以及告警数据范围拒绝 allowed=false。
- 登记 Provider CRUD 无操作审计、直接 tool_invoke 拒绝仍 result=success且字段不足；同步前端、验收、演示和 Inspection 工具种子边界。

### AI 会话与 Agent Loop（第十三轮）

- 扩充 `internal/ai/README.md` 与 AI 契约 §10.1–§10.17，覆盖 10 个会话/消息路由、归属、生命周期、最近 200 条详情和 12 条模型历史。
- 明确用户/助手消息两个事务、取消检查点、client_message_id 重放/冲突/不同内容语义，以及~~无会话级串行锁~~（2026-12-04 已修复：PG advisory lock 会话级串行化，不同 key 并发 409 不静默排队）；degraded/incomplete 同样重放。
- 对齐模型选择、回退和持久化字段：顶层 provider_id 只在无会话模型时锁定，页面需同时传 context；无默认模型才 model_unavailable。
- 明确 Loop 的 8 个工具、4 轮/80000 token/600 秒/单轮 4 个申请、成功组合去重和强制收敛；强制成功可正常回答，不再误写为必然 degraded。
- 修正 execution.tasks.propose：finalize 的权限校验会进入 tool_calls/审计但不创建任务，不能把它当作 Loop 内可执行工具。
- 登记~~归档输入清空、生成中模型未禁用~~（2026-12-03 已修复）、~~详情无通用刷新~~（2026-12-04 已修复：输入区工具栏手动刷新按钮）、重试只重放且本地可能重复、历史重试不可用和多轮展示差距；~~同步前端 90 秒与后端 600 秒预算不一致~~（2026-12-04 已修复：前端超时对齐 660s 预算链）。
- 更新整体与详细调用关系、记忆演进背景、前端 API、验收和演示；三份 AI E2E 的 mock、SKIP、保留数据和部分断言边界已分开。

### AI 记忆与知识沉淀（第十四轮）

- 扩充 `internal/ai/README.md` 与 AI 契约 §10.14/§10.15/§10.19，固定记忆沉淀/降分/检索、知识审核/注入/计数、反馈聚合和管理接口。
- 明确当前唯一记忆来源是 chat 回答 valid；alert_analysis/knowledge_item 只是枚举，没有写入方。降级回答不入记忆，invalid 对不存在案例 no-op，自动反馈变化不写独立 memory 审计。
- 对齐 alert_signature 维度键、keywords、match_rank、80 字引用 label、3 条注入上限和 user/active 隔离。
- 明确知识 active/draft/disabled、5 条/3000 runes 注入、hit/useful、invalid 只评估、auto_disable actor 为空；编辑 active 回 draft 并清空 reviewer但保留计数。
- 修正聚合语义：min_cases 是阈值而非入参上限，聚合取数固定 20 条；大阈值通常 insufficient_cases。生成 ID 为 agg-<application_id>，active 不被覆盖。
- 登记 MemoryManager/KnowledgeManager 当前筛选、分页、展示、二次确认和聚合入参差距，以及 memory/knowledge E2E 的部分覆盖、SKIP、写数据和清理边界。
- 同步根 README、internal/ops 索引、前端 API、验收 9.9/9.10 和演示 8F；未修改业务代码。

## 4. 已确认的实现边界

这些边界应在对应模块文档中保留，不能在后续整理时被简化成“全部完成”。

| 模块 | 当前实现 | 尚未完整交付或需单独验收 |
| --- | --- | --- |
| Identity | 本地/LDAP/OAuth、JWT、RBAC、数据范围、AI 工具权限及管理接口 | 动态菜单已落地（`me/permissions` + 侧栏权限过滤，验收 1.2.10 附证据）；MFA 未落地；数据范围按调用点生效；E2E 不覆盖全部权限写接口；~~前端 Token 持久化与安全约束冲突~~（2026-12-04 已修复，cookie 双通道+CSRF 双提交） |
| Alert | Webhook、状态流转、CES 手动拉取 | 创建/更新所有源均需 Integration 读权限；列表/详情数据范围过滤已落地（批次 2：owner_team 派生链 `labels.account_id` 直连 + `asset_resource` 兜底，all 范围不收窄）；静默到期自动恢复 worker 已于 2026-12-06（W4c）落地（默认关闭需显式启用）；真实账号验收与 fake E2E 分开 |
| Asset | 注册表、匹配规则、异步同步、批次、CMDB 拓扑和关系 | Sync 数据范围、审计生命周期/triggered_by/周期 reaper、云应用命名均已于 2026-12-04 修复；真实云对账与增强缺口单独验收 |
| Runbook | 模板、推荐、模拟路径结构化多步任务；步骤 command_spec_id/medium_selector（0076） | 前端列表/详情/启停/新建/编辑/删除已于 2026-12-07 全部落地（TemplateFormDrawer+StepEditor，表单纯逻辑 vitest 覆盖）；Runbook→Agent 展开已落地 v1（同介体约束）；default_dry_run 不单独触发模拟 |
| Execution | 核心状态机、模拟执行、Agent 服务端控制面、独立 `cmd/agent` 二进制（v1）、Runbook→Agent 跨介体 DAG 编排（批次 13 重写原顺序续约） | mTLS 未落地；Agent Alert 时间线已闭环（批次 3.4）；管理 UI `/executions/resources` 与 SSE 日志流（W2a）已落地；前端拒绝操作已落地（2026-12-07）；批次 10（2026-12-10）：token TTL+主动轮换+吊销落地（契约 §4.4）；批次 8/9/11/12/13：回滚编排、三介体平台直连 Adapter、跨介体 DAG 均已落地（未经真实环境联调），mTLS 仍暂缓 |
| Dashboard | 聚合摘要 API 与页面 | 专用 `e2e-dashboard.ps1` 与 degraded 语义 Vitest（metricCardsLogic.spec.ts）已于 2026-12-07 落地（脚本执行记录留 dev）；降级 0 与真实 0 已于 2026-12-06（W4a）经 `degraded` 数组可区分；告警派生块与执行计数/列表已按数据范围收窄（批次 2/Z4），资产/Runbook/变更/事件计数不过滤为协作对象设计决策（dashboard-contract §3.7） |
| Audit | 操作审计写入与精确分页检索，前端详情、当前页聚合和 CSV | CSV 导出 2026-12-06（W4b）改为分页拉取上限 1000 条并明示截断；标准 recorder IP/UA 同批经 requestmeta context 回填落地；写入多为 best-effort；认证审计独立；专用 `e2e-audit.ps1` 与导出分页 Vitest（useAuditExport.spec.ts）已于 2026-12-07 落地（脚本执行记录留 dev）；无存储级防篡改/保留机制（资源类型快捷选项已于 2026-12-04 对齐契约目录） |
| AI | Provider、直接工具转发、8 个对话只读工具、会话、幂等、SSE、工具循环、记忆/知识、分享、多模态、执行提议、证据诊断 | ~~Provider 无健康/测试连接~~（2026-12-06 W3a 已落地：POST /providers/:id/test 类型 b 最小补全探针，a/c 显式拒绝）；~~页面编辑清 headers~~（2026-12-07 已修复：表单 headers 编辑器显式回传，留空=明确清除）；~~会话详情最近 200 条~~（2026-12-07 已落地：§10.25 向前翻页 before 游标 + limit≤100 + has_more，前端"加载更早消息"按钮）；~~重试只重放~~（2026-12-07 复核：前端已实现降级换键/中断复键分流，契约 §10 前端段已更正）；记忆/知识 E2E 覆盖不全（管理筛选/分页/详情 UI 已于 2026-12-04 补齐）；~~前端消息队列不持久化~~（2026-12-07 已落地：sessionStorage 标签页级持久化 + 刷新自动续发 + 409 重排保护，契约 §10 前端段）；分享 token/审计/404 语义已按代码核对，分享页附图渲染链路已于批次 4.1 vision 迁移顺带闭环（2026-12-06 W3c 定向测试钉住：持久化→toMessageView→分享视图→ChatMessageImages），~~图片链路无 AI E2E~~ **登记部分过时，批次 J6 翻正**（多模态注入链路已有 AI E2E：e2e-ai-agent-loop/e2e-ai-knowledge 均断言图片附件以 multimodal content parts 到达模型；剩余空白仅为分享页浏览器渲染侧，PowerShell harness 覆盖不到，按 UI 层留 dev）；type=c 仅为参考服务（Provider CRUD 审计与直接调用审计三态语义已于 2026-12-03 修复；告警 AI 弹窗诊断展示已于 2026-12-04 接入；归档输入拦截/生成中模型禁用已于 2026-12-03 修复，会话详情手动刷新已于 2026-12-04 接入）；回放评测 CI 门禁与样例扩充已于 2026-12-06（W4e）落地——.github/workflows/ai-replay.yml + ecs-mem-high-001 内存单维饱和样例） |
| Integration | 账号、AES-GCM 凭据、默认能力声明、字段级检查、软删除清密文 | checker 部分真实探测（2026-12-04：signoz/prometheus/华为 AKSK；agency/none 仍占位），capabilities 非实测；~~agency 前端缺字段，failed 仍显示成功 Toast~~（2026-12-03 已修复）；无完整密钥轮换/外部 Vault；E2E 仅 none 主路径 |
| Observability | 四类统一查询、华为部分真实 Adapter、普通证据与 AI 定稿快照 | 华为四类公共查询已全接入（logs LTS、traces/topology APM，均待真实账号验收）；SigNoz 四类公共查询已全接入（topology 为 trace 派生）；公共指标无 project_id；AI 定稿快照证据详情 API/前端抽屉已落地（契约 §5.4.2）；查询与快照 E2E 均为 fake/mock |
| Inspection | 策略、同步规则运行、Finding、Recommendation、后端转执行 | 非 AI Agent；定时 worker（2026-12-04）、运行取消与建议接受/忽略（W1a/b）、建议通知后端（3.5d）与前端策略表单 notify 绑定/编辑能力（2026-12-07，PolicyFormDrawer 抽取）均已落地；真实 scope 采集受限；转执行前端对话框与 task_id/终态回写闭环已落地（2026-12-04）；自动介体选择已落地（N2，medium_id 缺省自动选择无匹配 412）；转执行跨模块事务已经 ctx 事务传播合并（W1c）；AI 优先规则兜底双路径分析已落地（N1）；E2E 仅 fake 主路径 |

## 5. 后续模块文档待处理项

### 5.1 契约和目录 README

- `ops/ai-contract.md`：AI 契约各轮次（Provider/工具网关、会话/Agent Loop、记忆/知识、分享/多模态、浮层/消息排队、RDS 诊断、ai-orchestrator）已按代码修正完毕；后续如改动 AI 行为需按相同口径回补。
- `cmd/api/README.md`：已重写为当前装配口径（11 个 registrar、AI 端口注入、可选 worker、关机顺序与降级分支），bootstrap/server README 同步重写替换早期概念稿；pkg 共享包留待独立轮次。
- `web/src/router/README.md`、`web/src/views/README.md`、`web/src/stores/README.md`：均已重写为实际实现口径（路由表/守卫/静态菜单/深链、页面清单、auth+aiContext 双 store 与跨页语义，替换早期概念稿并补齐 aiContext 登记）。
- `web/src/api/README.md`：拓扑函数归属和跨应用关系已修正；Inspection `getPolicy` 已核对为后端与封装均存在、页面未使用；request/SSE 基础设施已按代码补全（200 非 OK 拒绝、单次刷新重试、两类 409 静默、http 解包、SSEParser/consumeSSE 语义与测试边界）；其余模块继续按轮次复核。

### 5.2 部署、演示和发布

- `deployments/kubernetes.md`：已随 Compose/K8s 轮次修正——手工 SQL/手工账本改为镜像内置 `aiops-migrate` 流水线执行、过时迁移清单移除、镜像已含迁移二进制的描述纠正、Ingress 超时 660s + body-size 10m、Secret 示例补 Execution Agent 注册令牌、安全上下文补 seccomp/runAsNonRoot。
- Kubernetes 示例的 Execution Agent 注册令牌、SSE/Ingress 超时和安全配置已核对修正（见上条）。
- `docs/release-checklist.md`：已随发布清单轮次修正——go test 补 `-race -count=1` 与 `make test` 一致、前端静态目录改为 `static/`（`assets/` 与 SPA 路由冲突）、示例迁移号 0047→0062、§6 E2E 表更正 e2e-asset 覆盖边界并补扩展脚本指引。
- `docs/demo-flow.md`：文档版本行更新为当前基线 0062；“一键自动化验收”改为主链路 4 脚本并指明扩展脚本索引，go test 同步补 race。Alert 告警源字段与 secret 语义已随前序轮次修正。
- `deployments/README.demo.md`：历史验证结果已标注“迁移基线 0045 时点”，当前基线 0062 需重跑后再对外演示；`deployments/README.md` 的默认管理员前提已随 Identity 轮次修正。
- `scripts/`：统一索引已随 scripts/E2E 轮次补齐（`scripts/README.md`：前置、外部依赖、写数据/清理、SKIP 语义与验收锚点）；逐项覆盖边界仍以验收清单各节为准。

### 5.3 不能只靠文档关闭的实现差距

- ~~分享会话页未复用普通用户消息的图片渲染~~ **已于 2026-12-03 修复**：`SharedSession.vue` 复用 `ChatMessageImages` 渲染用户消息附图（验收 9.16.6 口径已恢复）。图片链路仍无任何 AI E2E，ShareDialog/SharedSession/useChat 图片路径无专项前端测试。
- ~~后端告警分析已有 `diagnosis`，但告警 AI 弹窗类型和展示尚未完整接入~~ **已于 2026-12-04 修复**：诊断四分类展示抽取为共享组件 `web/src/components/DiagnosisSection.vue`（根因/事实/推断/假设，AnswerCard 同一实现），`AnswerEvidenceGaps` 迁入 `web/src/components/` 共享；告警弹窗复用两组件并接入公共证据抽屉（EvidenceDrawer），`AlertAIAnalysisResult.spec.ts` 补 2 个诊断展示用例；验收 1.3.7 与 9.17 前置说明同步。
- ~~Execution Agent 独立进程、管理 UI、自动介体选择、mTLS 和 Runbook→Agent 未实现；Agent 创建/lease/result 不写 Alert 时间线。Inspection 建议转执行入口、动态菜单仍未实现。~~ **批次 X1 标注（2026-12-08）：本行已整体过时**——独立进程/管理 UI/Runbook→Agent/Agent Alert 时间线（批次 3.4）、自动介体选择（N2）、Inspection 转执行入口（2026-12-04）均已落地；mTLS 经评估暂缓（`docs/execution-agent-evolution-evaluation.md`）；动态菜单当时经评估暂缓（`docs/w4-design-gated-evaluation.md`），**后已于 2026-12-13 前落地**（验收 1.2.10：`me/permissions` + 侧栏过滤 + fail-open，e2e 断言已编码）。
- W4 收官（2026-12-07）：告警/仪表盘数据范围过滤、动态菜单、CMDB 演进四项经评估确认为设计依赖项，推理与重估触发条件登记 `docs/w4-design-gated-evaluation.md`；可实施项 W4a/W4b/W4c/W4e 均已落地。
- ~~前端 `stores/auth.ts` 将 access/refresh token 写入 localStorage，与项目“不将 Token 写入前端持久化状态”的安全约束冲突，需独立安全整改。~~ 已于 2026-12-04 修复：认证迁移 httpOnly cookie（`aiops_access`/`aiops_refresh`）+ CSRF 双提交校验，Bearer 通道保留供脚本/API 客户端；前端仅存非敏感用户快照并以 `/me` 探测恢复会话。
- ~~Asset Sync 未按早期契约接入 owner_team/region 数据范围，批次列表和详情也未完整隔离；AI 资源读取的独立校验不能替代该缺口。~~ **已于 2026-12-04 修复**（批次 X1 补标）：触发逐一校验 owner_team 与全部 region（fail-closed），批次详情按账号范围校验、列表按可访问 owner_team 集合过滤（契约 §5.5.1/§5.5.2 边界说明与 `sync_scope_test.go` 专项覆盖）。
- ~~Asset Sync 审计仍统一 `action=sync`，缺少独立生命周期 action 和完整 summary/scopes 载荷；`triggered_by` 未写入，周期后台 reaper 未装配~~ **已于 2026-12-04 修复**：`sync_started/sync_finished/sync_reaped` 独立 action（finished 载荷嵌入与批次行一致的嵌套 summary/scopes）、TriggerSync 写入 triggered_by、reap actor 还原原操作者、周期 reaper（默认 60s）随 main 装配并纳入关闭等待。
- ~~`ensureCloudApplication` 新建应用名仍为 `<provider>-cloud`~~ **已于 2026-12-04 修复**：新建应用名改为契约格式 `<provider>-cloud-<account_id>`（`cloudApplicationName` 单一实现），`TestSyncService_TriggerSyncCreatesCloudResources` 补命名断言；契约 §5.5 差距项 4、backlog 第 5 节项 4、`internal/asset/README.md` 同步更新。
- ~~Runbook 步骤尚无 command_spec_id/medium_selector，Agent 模式不会展开 Runbook 模板~~（已于 2026-12-05 落地：migration 0076 + 展开/顺序续约编排，同介体约束 v1；跨介体、sk skipped 状态、agent 掉线自动回收仍缺）。
- ~~Audit 前端资源类型快捷选项与真实写入目录不一致~~ **已于 2026-12-04 修复**：快捷选项改按契约 §5 真实写入目录分组生成（`web/src/views/audits/resourceTypes.ts` 单一实现，resourceTypeColor 同步按模块族归一并附 vitest），资源 ID 输入提示同步改为精确匹配口径；聚合只覆盖当前页，CSV 实际最多 100 条；标准 recorder 不传 IP/UA，写入多为 best-effort，不能靠文档将其升级为全量统计、完整客户端审计或强事务保证。
- ~~Integration checker 当前不访问外部服务~~ 已于 2026-12-04 部分修复：signoz/prometheus（buildinfo）/华为 AKSK（CES ListMetrics）真实探测落地，华为 agency/none 与 prometheus none 无 base_url 保持材料校验占位（契约如实登记，真实云手动验收）；capabilities 是默认声明；前端缺 agency 凭据字段且 failed 检查仍显示成功 Toast。Vault 只有当前密钥/版本，外部 Secret Manager、多版本解密和在线重加密未落地。
- ~~Observability 华为真实 traces/topology 未落地~~（**2026-12-04 已接入 APM**：apm_business_id/apm_env_id 数字 ID 经 extra_config 配置，service 过滤显式不支持、拓扑统计留零不臆造、单页不分页如实登记，**未经真实云账号验收**）；~~logs 未落地~~（**2026-12-04 已接入 LTS**：extra_config 配置 lts_log_group_id/log_stream_id 后 AK/SK 账号真实查询，trace_id 本地过滤、level 空值、line_num 启发式时间戳如实登记，**未经真实云账号验收**）；~~SigNoz 拓扑未落地~~（**2026-12-04 已接入**：trace 派生——采样窗口内 1000 span 按父子关系派生服务调用边，application_id 不过滤/截断缺边如实登记，未经实例实测校准）；~~SigNoz 指标未落地~~（**2026-12-04 已接入**：v3 builder time_series 面板 + metrics 数据源，形状按 SigNoz v3 权威定义实现，**未经真实实例实测校准**留现场验收；aggregator 最小诚实口径 avg/max/min/sum、空默认 avg）；~~Prometheus 在线 Adapter 未落地~~（**2026-12-04 部分修复**：metrics query_range 与 alert rules 真实接入，最小诚实 PromQL 映射，未配置凭证回退 fake 语义不变）（SigNoz logs/traces 已于 2026-11-30 真实接入，证据详情 API/抽屉已落地）；公共指标 Handler 未接收 project_id（**2026-12-04 已修复**：请求体可选 project_id 透传至 domain query，spy 测试锁定透传链路）。普通证据与 AI 定稿 payload 不能合并描述，fake/mock E2E 不能替代真实云验收。
- ~~Inspection 定时 worker~~ **已于 2026-12-04 落地**（`inspection.scheduler_enabled` 可选装配默认关闭，cron 窗口 at-most-once + in-flight/仓储行两层防重，写入期校验 cron 表达式）；~~Recommendation 不存 task_id、Execution 完成不回写~~ **已于 2026-12-04 修复**（migration 0075 持久化 task_id/execution_status/execution_finished_at，同步执行与 Agent ReportResult 两条完成路径经端口回写，幂等且 task  mismatch 拒绝）；~~前端转执行未落地~~ **已于 2026-12-04 落地**（发现表格内嵌转执行对话框，介体下拉/风险确认提示/执行终态展示）。仍开放：cancelled 无取消 API、通知、accepted/dismissed、真实 scope 资源映射；~~任务创建与状态更新非事务~~ **已于 2026-12-06 合并**（W1c：`pkg/database` ctx 事务传播机制——编排方事务经 `ContextWithTx`/`TxOrDB` 跨模块传播，execution `CreateWithSteps` 嵌套 SAVEPOINT 加入，artifact UoW 统一驱动，未装配时退化顺序写兜底）。
- AI Provider 无健康检查/测试连接，数据库与运行时无统一事务或跨实例广播；页面普通编辑清 headers。~~Provider CRUD 无操作审计，直接工具调用的 allowed=false 仍记 result=success且缺 reason~~ **已于 2026-12-03 修复**（commit 38b6e7f，本轮复核发现并补登文档）：Provider upsert/delete 写 `provider_upsert/provider_delete` 审计（payload 经 AuditFields 脱敏），直接 tool_invoke 改三态 failure/denied/success 且拒绝原因入 error 字段；ops/audit-contract.md 目录与语义段本轮同步。工具确认豁免、非 all 数据范围入口限制和固定工具目录必须按实际实现展示。
- ~~`deploy-prod.ps1` 与 `verify-post-migration.ps1` 的 `-ExpectedMigrationVersion` 默认值停在 `0067`~~ **已于 2026-12-03 修复**：两脚本缺省动态扫描 `migrations/` 目录最新 `*.up.sql` 版本号（显式传参仍可覆盖，用于校验非最新基线的环境）；发布清单示例同步更新。
- **2026-12 新登记**：AI 诊断链路偏差（追问全量预取、场景分支嵌入引擎、~~降级回答进入历史~~（2026-12-03 已修复，决策 6）、文本 JSON 工具协议等，见 `ops/ai-contract.md` §10.11 与 `docs/adr-ai-diagnosis-engine-v2.md`）；CMDB 自证闭环（~~AI 自动确认边为 `origin=manual`~~、~~依赖边缺边级独立证据~~——2026-12-03 已修复：迁移 0074+自动通道 origin=ai_auto+T3 门槛；~~告警归属不校验 `verified`~~——2026-12-03 消费方治理已落地：告警归属改按 ≥T3 边过滤（MatcherService）、AI 日志候选带 `edge_trust_level`/`service_candidate_trust_levels` 贯通证据链与 Prompt 规则、回答措辞护栏上线（`answer_trust_validation.go`：T1/T2 候选名 × 确定性归属措辞同现时追加不确定性说明 + `trust_wording_violations` 审计计数，不阻断不重试）；拓扑页级别样式/AI 自动边筛选/批量回滚/告警候选归属展示均已落地（2026-12-03），决策 3 消费方治理闭环；见契约 §5.5.8 与 `docs/adr-cmdb-trust-provenance.md`）；~~`/readyz` 公开返回底层错误文本~~ **已于 2026-12-03 修复**：`checks[*].error` 只返回稳定分类码（`config_invalid`/`migration_pending`/`checksum_drift`/`db_unreachable`/`redis_unreachable` 等，枚举见 `ops/health-contract.md`「子项错误分类码」），原始错误写服务端日志；redis details 不再返回 addr/endpoint。~~`server.read/write_timeout_s` 代码默认 15/30 秒低于 AI 回合预算~~ **已于 2026-12-03 修复**：代码默认值提升为 660/660（覆盖 `turn_budget_s` 默认 600s + 60s 余量），显式调低仍只打 warn。
- AI 会话详情仅最近 200 条，用户/助手消息非同一事务；~~后端无会话级串行锁~~ **已于 2026-12-04 修复**（PG `pg_try_advisory_lock` 会话级串行化，锁占用时同 key 保持原 409 语义、不同 key 409 提示刷新）；~~前端归档输入清空、生成中模型未禁用~~ **已于 2026-12-03 修复**（发送前拦截且归档态禁用发送按钮、输入保留；生成中禁用模型切换）；~~详情无通用刷新~~ **已于 2026-12-04 修复**（输入区工具栏手动刷新按钮回读会话详情，生成中禁用）；重试复用旧 key 只重放并可能重复显示，历史重试不可用。~~同步封装 90 秒与默认 600 秒 Loop 预算不一致~~ **已于 2026-12-04 修复**：`CHAT_SYNC_TIMEOUT_MS` 上调为 660 秒，对齐回合预算 600s+60s 余量与 server/nginx 超时链（反代挂起理由在 nginx 660s 对齐后即不成立）；同时修正契约中"重试续等落库"的不实描述——真实语义为已落库重放、处理中 409。
- AI 取数链路三项缺口已于 2026-11-24 修复：资源分组/云产品级规则会在 provider 层展开实例维度并按规则最多 3 个实例抽样（不再只取首实例）；曲线定稿上限提升到 288 点，峰值时刻与破限片段/时长在降采样前按全量序列计算；Agent Loop 预算放宽到 4 轮/80000 token/单轮 4 个申请。小时级 max 聚合仍不能还原原始秒级误报，需模型缩窗复查。
- ~~AI 记忆管理 UI 只传 status/keyword/user_id、limit=100，未使用 application/resource/offset 和分页，详情不展示 session_id~~ **已于 2026-12-04 修复**（补齐 application/resource 筛选、20/50/100 条 offset 分页、详情 session_id）；~~知识 UI 不展示审核/创建元数据，激活/停用无确认，聚合固定 min_cases=3~~ **已于 2026-12-04 修复**（详情弹窗展示审核/创建元数据与完整内容、激活/停用二次确认、min_cases 可配、scope_ref 128 字符与非空校验、offset 分页）。仍开放：自动反馈增减不写独立 memory 审计（后端）；~~记忆 E2E 不查管理列表，knowledge E2E 未覆盖 403、编辑回草稿、自动停用和聚合幂等完整断言~~ **登记过时，批次 J6 翻正**（记忆 E2E 自批次 N6 起直接核对管理列表唯一性/质量分/状态，knowledge E2E 自 N6/X7 起覆盖 viewer 403、编辑回草稿、低效自动停用、聚合幂等——脚本早已演进，登记未跟进；J6 另补齐 9.9.5 跨用户隔离断言）。
- **批次 N1 已完成**（2026-12-07，巡检 AI 化）：巡检分析由固定阈值规则单路径演进为 AI 优先、规则兜底双路径——`inspection.ai_analysis_enabled` 默认启用，启用中的类型 b 模型存在时经 `AnalysisModelPort`（`internal/ai/infrastructure/inspection` 适配器，ProviderRegistry 结构化单发，与服务身份双判同一平台级先例）分析证据摘要；模型缺席/调用失败/输出非法（幻觉 evidence_ref/服务名、越界 risk/confidence、缺失必填字段即整体非法）回退规则路径且行为逐字节不变。执行安全不变量平台派生不信任模型（can_create_execution 按 category 查表、建议风险降级）。run 级 analysis_mode（ai/rule/rule_fallback）进时间线/finish 审计/RunDTO，前端运行表格打标；契约 §6.8 落地，§6 过时描述（region 硬编码、affected_resources 伪造、confidence 规则常量）一并翻正；e2e-inspection 支持 -WithMockAI 验证 AI 路径（mock provider 新增巡检场景分支）。**注意：本复核记录 §5.3 中 memory 自动反馈审计条目已过时**——W3b（2026-12-06）已实现 `memory_review` 自动审计（ops/ai-contract.md 已登记）。
- **批次 N2 已完成**（2026-12-07，自动介体选择）：agent 执行创建 `medium_id` 改可选——缺省时平台自动选择（启用/规格类型/caps/allowed_command_ids 匹配、max_risk_level 不突破、online 未禁用且有空余槽位 agent），确定性排序（健康 online → 空余槽位多 → 创建早），无匹配返回 412 FAILED_PRECONDITION 带逐介体排除原因不做静默降级；预留审计动作 `execution_medium/select` 落地含候选/排除/命中明细；巡检建议转执行共用同一逻辑（handler medium_id 不再 required），前端转执行对话框默认「自动选择（推荐）」；契约 ops/execution-contract.md §5.1 落地。
- **批次 N3 已完成**（2026-12-07，审计防篡改与保留）：`audit_operation` 哈希链（迁移 0079：chain_seq/prev_hash/entry_hash）——写入事务内接续链尾、唯一索引兜底"宁可写入失败也不断链"；canonical JSON 键序固定与键序/时区无关。校验双通道：CLI `cmd/audit-verify`（断点退出码 2）+ `POST /api/audits/verify`（`app:audits:verify` 仅 admin）；存量行由 `-backfill` 幂等补链（非 SQL 迁移——canonical JSON 无法 SQL 复现，契约 §8 登记）。保留 worker：`audit.retention_days` 默认 0 关闭，启用分批删除并写 `audit_retention_cleanup` 链上见证；诚实边界落地——清理使 head_truncated 不可区分计划清理与恶意删前缀、链是篡改证据非防护、WORM/归档导出属后续。契约 ops/audit-contract.md §8 全量重写。
- **批次 N4 已完成**（2026-12-07，知识库模块 v1）：greenfield `internal/knowledge`（DDD 四层）落地——文档 CRUD（markdown）/标签去重/ILIKE 关键字检索/不可变版本快照（更新递增+change_summary）/draft-published-archived 状态机（发布需正文，published/archived 可回退 draft）/迁移 0080 两表+三权限种子（read/write/publish 分离）。AI 注入（N4d）：published 文档**摘要级**注入 system prompt（不含正文控制体积），references 打 `knowledge_document`，审计 `knowledge_docs_used`；与既有知识沉淀（knowledge_item 机器积累）注入段并列互补。前端 `/knowledge` 全量页面（列表/检索/编辑/版本时间线/状态操作）+菜单；契约 ops/knowledge-contract.md 新建；e2e-knowledge.ps1 落地。**诚实边界**：v1 无 pgvector/RAG/自动草稿（契约 §1）；AI 注入端到端模型侧断言依赖 e2e-ai mock 扩展未做（验收清单登记）。
- **批次 N5 已完成**（2026-12-07，Integration 探测补全 + 密钥轮换）：N5a 华为 agency auth_type 落地 IAM `POST /v3/auth/tokens`（assume_agency）真实 HTTP 探测（httptest 验证请求形状；401/403/404 语义如实分类；`security_token`/`iam_endpoint` 材料扩展；实例元数据委托模式与数据面 agency 路径不解锁，契约 §4.5 诚实登记）。N5b 密钥轮换 v1：Vault keyring 多版本解密（`credential_encryption_keyring` 配置）+ `cmd/rotate-credentials` 离线重加密工具（AIOPS_ROTATE_KEYRING 环境变量供旧密钥、逐行事务、失败中止幂等重跑、dry-run）；外部 Vault/KMS 不做，契约 §4.7 登记。
- **批次 N6 已完成**（2026-12-07，记忆/知识 E2E 补齐）：e2e-ai-memory.ps1 扩展列表查询校验（status active/retired 过滤正反断言、user_id 过滤软断言、offset 分页偏移正确性、非法 limit 拒绝）；e2e-ai-knowledge.ps1 扩展权限与质量生命周期（临时 viewer 用户创建/审核 403 拒绝——沿用 e2e-identity-access 惯例 PUT 绑定 viewer 角色、时间戳命名用户留存；独立低效条目命中 5 次注入后 invalid 反馈触发自动停用 disabled 断言）。两脚本 PSParser 语法校验通过；活体运行仍依赖 dev API+type b/mock provider 环境（与既有 E2E 一致的执行前提）。**注意**：脚本中文需 UTF-8 BOM（PS5.1 无 BOM 按 GBK 误读），编辑时已修正保持 BOM。
- **批次 N7 已完成**（2026-12-07，巡检证据 scope 真实化）：metrics 检查按 CMDB 应用关联资源 cloud_resource_id 构造真实维度采集（`ResourceCatalogPort` 新端口 + asset 适配器 ListResources）；namespace 按 resource_types 映射（host→SYS.ECS/database→SYS.RDS，维度键 instance_id/rds_instance_id 派生）；单 check 维度上限 8 防爆；**无维度资源时诚实缺失**——timeline 打 `no_dimension_resources`，不回退 namespace 级聚合伪造证据（行为变化：无应用范围/无 CMDB 资源的策略 metrics 检查不再产证据，契约 §6.9 登记）；维度证据经 dimension_target 归因。environment 不参与采集、多云映射未建，契约如实登记。**A 类七批次全部完成**。
- 这些项目应在文档中标为缺口；是否补代码由后续需求单独确认。

## 6. 逐模块更新队列

每轮只处理一个模块，同时核对后端、前端、契约、权限、审计、迁移和验证证据。

1. 全局基线：根 README、文档复核记录、internal/ops 索引。
2. P0 主链路：Identity（已完成）→ Alert（已完成，CES 审计事务旧描述已修正）→ Asset/CMDB/拓扑（文档已完成，实现差距已登记）→ Runbook（文档已完成，Command Spec 边界已登记）→ Execution/Execution Agent（文档已完成，控制面边界已登记）→ Dashboard（文档已完成，降级边界已登记）→ Audit（文档已完成，聚合/导出与写入边界已登记）。
3. 云与观测：Integration（文档已完成，字段检查/凭据/前端边界已登记）→ Observability/证据快照（文档已完成，真实/fake 与定稿边界已登记）→ Inspection（文档已完成，同步规则/转执行边界已登记）；CES 告警拉取归入 Alert，CES 资源同步归入 Asset。
4. AI：Provider/工具网关（文档已完成）→ 会话/Agent Loop（文档已完成）→ 记忆/知识（文档已完成，反馈/聚合/管理 UI/E2E 覆盖差距已登记）→ 分享/多模态（文档已完成，共享页附图渲染与图片 E2E 缺口已登记）→ 浮层/消息排队（文档已完成，队列快照/不持久化/停止清队与测试差距已登记）→ RDS 诊断（文档已完成，告警弹窗无诊断展示、平台主动采集未实现与真实账号 E2E 边界已登记）→ ai-orchestrator（文档已完成；~~降级无 degraded 标记、不消费 postgres_activity、无部署模板与 E2E~~ **2026-12-08 批次 W1e 全部落地**：degraded 显式标记对齐类型 b、postgres/similar_cases 证据消费、compose/K8s 模板、e2e-ai-orchestrator.ps1 专项 E2E）。AI 模块队列全部完成。
- **批次 W1g 已完成**（2026-12-08，巡检告警触发范围扩展）：scope 新增 `severities`/`regions` 两维触发筛选（JSONB 无迁移，空=不限向后兼容存量策略）；severity 平台小写枚举 Validate 拒收非法值，region 对齐告警 labels 无标签不匹配非空筛选（宁可少触发）；两维只筛触发不扩采集面（采集 region 仍由账号证据承载）；前端策略表单暴露 severity 多选 + region 逗号输入（parseRegionInput/formatRegionInput vitest 覆盖）；契约 §6.7 登记。批次 W1f 同批完成告警快照证据化（ai.alert_snapshot.v1，详见 ai-contract.md facts 注册表）。
- **批次 W2 已完成**（2026-12-08，工单与协同 greenfield `internal/ticket`）：后端 migration 0081 四表+三权限种子、domain 状态机（驳回重开/closed 终态）、application 全用例+九动作审计、GORM OnConflict 幂等、HTTP 11 路由静态 RBAC；W2d AI 摘要（结构化单发不落库，审计不含输出全文）+ 告警详情「创建工单」入口（自包含 CreateTicketDialog，alerts/index.vue 动作可见性抽取 useAlertActionAvailability 回落至基线内 985 行）；前端 `/tickets` 页面落地；W2e e2e-ticket.ps1 + 验收清单章节。契约 ops/ticket-contract.md。诚实边界：附件上传未做（对象存储依赖未建）、AI 处理复盘待 W3 事件联动评估、工单通知联动未做。E2E 脚本 PSParser 语法校验通过，活体执行留 dev（需 API+PG 环境）。
5. 前端公共能力（全部完成）：API/request/SSE（文档已完成；~~request 无专项 Vitest 与 consumeSSE 测试边界~~ 批次 J2 翻正：两项测试批次 1 已落地，登记滞后）→ Router/导航（文档已完成，路由表/守卫/静态菜单/深链清单与 router·views README 重写完成）→ Stores/布局与跨页状态（文档已完成，aiContext 登记、跨页控制器测试边界修正完成）。
6. 工程与交付（全部完成）：cmd/bootstrap/server/version（装配层文档已完成）→ pkg 共享包（文档已完成，8 份 README 重写）→ migrations（文档已完成，SQL 分句边界并入契约）→ Compose/Kubernetes（文档已完成，kubernetes.md 手工账本/迁移清单/Ingress 超时/Agent 令牌与 README.demo 历史口径已修正）→ scripts/E2E（文档已完成，统一索引建立）→ demo/验收/发布清单（文档已完成，release-checklist race/静态目录/迁移号/E2E 边界与 demo-flow 基线已修正；脚本默认迁移版本缺口已登记 §5.3）。

## 7. 全局基线检查记录

- 修改范围：仅 `README.md`、`internal/README.md`、`ops/README.md`、`docs/documentation-review.md`。
- `git diff --check`：通过，无尾随空格或空白错误。
- Markdown 本地链接与代码围栏检查：4 份修改文档均通过，未发现缺失链接目标或未闭合围栏。
- 索引完整性检查：14 份契约均进入根 README 与 ops 索引；19 个默认 E2E 和 2 个带外部前提的可选 E2E 均有入口；`internal` 顶层模块均有说明。
- 本轮为文档修改，未执行 Go 测试、前端构建/Vitest 或业务 E2E；以上结果不构成业务验收通过结论。

## 8. Identity 模块检查记录

- Identity 轮次修改：`internal/identity/README.md`、`ops/auth-contract.md`、`ops/identity-api-contract.md`、`web/src/api/README.md`、`docs/acceptance-checklist.md`、`docs/demo-flow.md`、`deployments/README.md` 及本记录。
- 路由/权限自动比对：当前 37 个公开或授权路由注册（31 个唯一路径）均能在两份 Identity 契约中找到；12 个 Identity 权限码均有契约说明。
- 累计 11 份已修改 Markdown（含全局基线）均通过本地链接与代码围栏检查；`git diff --check` 通过。
- Identity 的单元测试、E2E 覆盖范围来自静态核对，本轮未执行 Go 测试、前端测试或 `e2e-identity-access.ps1`，不记为运行通过。

## 9. Alert 模块检查记录

- Alert 轮次修改：新增 `internal/alert/README.md`，更新 `ops/alert-contract.md`、`ops/huawei-ces-alert-sync-contract.md`、`web/src/api/README.md`、`docs/acceptance-checklist.md`、`docs/demo-flow.md`、`internal/README.md` 及本记录。
- 路由/权限自动比对：19 个 Alert 路由注册（16 个唯一路径）均能在两份 Alert 契约中找到；7 个 Alert 权限码及 `app:integrations:read` 均有说明。
- 累计 14 份已修改 Markdown（含前两轮）均通过尾随空格、代码围栏和本地链接检查；新建 Alert README 也纳入检查。
- Alert 的测试与 E2E 覆盖范围来自静态核对，本轮未执行 Go 测试、前端测试、`e2e-alert.ps1` 或 `e2e-alert-sync.ps1`，不记为运行通过。

## 10. Asset 模块检查记录

- Asset 轮次修改：新增 `internal/asset/README.md`，更新根 README、internal/ops 索引、云观测与 CES 契约、ADR、Runbook、backlog、dimension 方案、前端 API、验收、演示及本记录，共 14 份文档。
- 路由/权限自动比对：21 个 Asset 路由注册（15 个唯一路径）均能在云观测契约中找到；`app:assets:read`、`app:assets:write` 均有说明。应用/资源/匹配规则写接口的路径参数已补齐为代码使用的 `:id`。
- 验收编号检查：Asset 子章节为 2.1、2.2、2.3、2.4、2.5、2.6、2.7，无重复编号。
- Asset 相关 14 份文档均通过尾随空格、代码围栏和本地链接检查；本轮未执行 Go 测试、前端测试或 Asset E2E，不记为运行通过。
- 本轮仅修改文档，未修改 Sync 数据范围、审计、reaper 或云应用命名实现。

## 11. Runbook 模块检查记录

- Runbook 轮次修改：新增 `internal/runbook/README.md`，重写 `ops/runbook-contract.md`，更新前端 API、验收、演示、internal/ops 索引及本记录，共 8 份文档。
- 路由/权限自动比对：6 个 Runbook 路由注册（3 个唯一路径）均能在契约中找到；`app:runbooks:read/create/update/delete` 均有说明。
- Runbook 相关 8 份文档均通过尾随空格、代码围栏和本地链接检查；`git diff --check` 无错误。
- 本轮未执行 Go 测试、前端测试或 `e2e-runbook.ps1`，不记为运行通过；Command Spec 和 Runbook→Agent 仅登记为规划，未修改实现。

## 12. Execution 模块检查记录

- Execution 轮次修改：新增 `internal/execution/README.md`，重写两份 Execution 契约，更新根 README、internal/ops 索引、前端 API、验收、演示及本记录，共 10 份文档。
- 路由/权限自动比对：16 个用户侧与 Agent 路由注册（14 个唯一路径）均能在契约中找到；7 个用户侧权限码均有说明，Agent Token 路由单独标注。
- Execution 相关 10 份文档均通过尾随空格、代码围栏和本地链接检查；`git diff --check` 无错误。
- 本轮未执行 Go 测试、前端测试或 Execution E2E，不记为运行通过；未修改独立 Agent、自动选择、mTLS、Runbook→Agent 或 Agent Alert 时间线实现。

## 13. Dashboard 模块检查记录

- Dashboard 轮次修改：新增 `internal/dashboard/README.md` 和 `ops/dashboard-contract.md`，更新根 README、internal/ops 索引、前端 API、验收、演示及本记录，共 9 份文档。
- 路由/权限自动比对：`GET /api/dashboard/summary` 与 `app:dashboard:read` 均进入独立 Dashboard 契约。
- 契约索引检查：当前 14 份 `ops/*-contract.md` 均进入根 README 与 ops 索引。
- Dashboard 相关 9 份文档均通过尾随空格、代码围栏和本地链接检查；本轮未执行 Go 测试、前端测试或业务 E2E，不记为运行通过。

## 14. Audit 模块检查记录

- Audit 轮次修改：新增 `internal/audit/README.md`，重写 `ops/audit-contract.md`，更新根 README、internal/ops 索引、前端 API、验收、演示及本记录；同步修正 Alert CES 审计事务旧描述和 Identity 的 Asset Sync 数据范围旧引用。
- 路由/权限自动比对：唯一路由 `GET /api/audits`、权限 `app:audits:read`、migration `0009_init_audit` 均进入 Audit 契约；认证审计独立接口和权限另行标注。
- 前端行为比对：精确筛选、当前页聚合、分类卡口径、`NO_TRACE`、CSV 100 条上限和资源类型选项差距均来自页面代码，不把视觉存在等同于全量能力。
- 相关 Markdown 通过尾随空格、代码围栏和本地链接检查；本轮未执行 Go 测试、前端测试或业务 E2E，不记为运行通过，未修改任何业务代码。

## 15. Integration 模块检查记录

- Integration 轮次修改：重写 `internal/integration/README.md`，更新云观测契约 §4/§10/§11、根 README、internal/ops 索引、整体调用关系、前端 API、验收、演示及本记录。
- 路由/权限自动比对：6 个路由注册（3 个唯一路径模式）和 `app:integrations:read/create/update/delete/check` 均进入契约；migration 0018/0024/0029 均有说明。
- 实现行为比对：checker 无网络调用、失败结果 HTTP 语义、capabilities 默认值、凭据保留/清除、事务与审计边界均按代码记录，未把 E2E 的 none 主路径扩大为全 Provider 验证。
- 相关 Markdown 通过尾随空格、代码围栏和本地链接检查；本轮未执行 Go 测试、前端 Vitest 或 Integration E2E，不记为运行通过，未修改任何业务代码。

## 16. Observability 模块检查记录

- Observability 轮次修改：重写 `internal/observability/README.md`，更新云观测契约、演进 Roadmap、根 README、internal/ops 索引、整体调用关系、前端 API、验收、演示及本记录。
- 路由/权限自动比对：4 个公共路由及 `app:observability:read` 均进入契约；内部 resources/alerts/RDS/evidence 不再被误写为公共 HTTP。
- 实现行为比对：Provider 支持矩阵、公共 project_id 绑定、拓扑必填参数、CES 枚举、普通证据与 AI 定稿 fail-closed 均按代码核对；migration 0019/0060/0061/0062 边界已说明。
- 相关 Markdown 通过尾随空格、代码围栏和本地链接检查；本轮未执行 Go 测试、前端 Vitest 或 Observability/AI 证据 E2E，不记为运行通过，未修改任何业务代码。

## 17. Inspection 模块检查记录

- Inspection 轮次修改：重写 `internal/inspection/README.md`，更新云观测契约、演进 Roadmap、根 README、internal/ops 索引、整体调用关系、前端 API、验收、演示及本记录。
- 路由/权限自动比对：10 个路由注册（7 个唯一路径模式）及 inspections read/write、executions:create 均进入契约；getPolicy 后端与前端封装一致。
- 实现行为比对：同步终态、scope 采集限制、规则阈值、Artifact 事务、显式介体、Recommendation 状态和非事务边界均按代码记录；0020/0045 与 AI 工具权限种子边界已说明。
- 相关 Markdown 通过尾随空格、代码围栏和本地链接检查；本轮未执行 Go 测试、前端 Vitest 或 Inspection E2E，不记为运行通过，未修改任何业务代码。

## 18. AI Provider 与工具网关检查记录

- AI Provider/工具网关轮次新增 `internal/ai/README.md`，更新 AI/审计契约、根 README、internal/ops 索引、整体与详细调用关系、前端 API、验收、演示、配置示例注释及本记录；同步修正 Inspection 工具种子表述。
- 路由/权限比对：Provider 三路由、直接 tools/invoke、analyze-alert、chat/models 及 Identity 工具权限管理接口均按当前注册和权限码记录；直接调用的非 all 数据范围入口限制单独标注。
- 实现行为比对：Provider 空库种子、全量 upsert、密钥保留、出站限制、运行时选择与多实例边界，工具确认豁免、8 个本地只读工具和三条调用链均按代码核对。
- 审计与前端比对：Provider CRUD 无操作审计、直接调用拒绝审计语义、Provider headers 清空、ToolConsole 字段和固定工具目录差距均已登记，未把 mock/fake E2E 写成真实模型通过。
- 自动校验通过：14 份相关 Markdown 的尾随空格、代码围栏和本地链接，14 份契约索引，6 个本轮路由、8 个权限码、8 个内置工具及 9.7.1–9.7.16 验收编号均一致；`git diff --check` 无空白错误。
- 本轮未执行 Go 测试、前端 Vitest 或 AI E2E，不记为运行通过，未修改任何业务代码。

## 19. AI 会话与 Agent Loop 检查记录

- AI 会话/Loop 轮次扩充 `internal/ai/README.md`，更新 AI 契约、整体与详细调用关系、记忆演进背景、根 README、internal/ops 索引、前端 API、验收、演示及本记录。
- 路由/权限比对：10 个会话与消息路由及 app:ai:chat、app:ai:chat:feedback 均按当前实现记录；0049 只绑定这两个 chat 权限，不再误写为同时绑定知识/记忆权限。
- 实现行为比对：最近 200 条详情、两个消息事务、幂等重放/冲突、模型回退、8 个 Loop 工具、预算/去重/强制收敛、SSE 取消和最终 answer 竞态均按代码核对。
- 前端与验证比对：归档输入、模型禁用、详情刷新、重试重放、历史重试、多轮展示及~~同步 90 秒预算差距~~（2026-12-04 已修复：对齐 660s 预算链）已登记；三份 E2E 的 mock、SKIP、保留数据和部分断言不再写成完整 UI/真实模型覆盖。
- 证据覆盖比对：CES 规则资源分组展开、RuleHealthCollector 多实例抽样、288 点定稿派生统计与 Loop 预算已于 2026-11-24 补齐；资源分组仍受单次展开 10 条与每规则 3 实例抽样上限约束，小时级聚合仍不能替代原始秒级复查。
- 自动校验通过：12 份相关 Markdown 的尾随空格、代码围栏和本地链接，10 个会话路由、14 份契约索引、8 个 Loop 工具及 9.8.1–9.8.31、9.11.1–9.11.10、9.12.1–9.12.25 验收编号一致；`git diff --check` 无空白错误。
- 本轮未执行 Go 测试、前端 Vitest 或 AI E2E，不记为运行通过，未修改任何业务代码。

## 20. AI 记忆与知识沉淀检查记录

- 记忆/知识轮次扩充 `internal/ai/README.md`，更新 AI 契约 §10.14/§10.15/§10.19、根 README、internal/ops 索引、前端 API、验收 9.9/9.10、演示 8F 及本记录。
- 路由/权限比对：6 个知识管理路由、2 个记忆管理路由及 app:ai:knowledge:manage、app:ai:memory:manage 均按当前实现记录；无授权适配器时路由不注册。
- 实现行为比对：记忆唯一 chat valid 来源、幂等索引、invalid 降分、match_rank、keywords/signature、知识注入上限、hit/useful、invalid 评估、auto_disable、聚合 created/updated/skipped_active/insufficient_cases 均按代码核对。
- 前端与验证比对：MemoryManager/KnowledgeManager 筛选、分页、字段展示、确认和聚合入参差距已登记；两份 E2E 的迁移前置、SKIP、写数据、清理和未覆盖项不再写成完整通过。
- 自动校验通过：相关 Markdown 的尾随空格、代码围栏和本地链接，8 个 memory/knowledge 路由、2 个权限码及 9.9.1–9.9.10、9.10.1–9.10.13 验收编号一致；`git diff --check` 无空白错误。
- 本轮未执行 Go 测试、前端 Vitest 或 AI E2E，不记为运行通过，未修改任何业务代码。

## 21. AI 分享与多模态检查记录

- 分享/多模态轮次扩充 `internal/ai/README.md`（新增 §10 与迁移表 0053 行），更新 AI 契约 §10.18/§10.20、前端 API、验收 9.13/9.16、演示 8G 及本记录。
- 路由/权限比对：4 个分享路由均复用 `app:ai:chat`；owner 校验在 application 层 `loadOwnedSession`，访问分享不校验归属；`SetShares` 未注入时 503，标准装配已注入。无新增迁移权限种子。
- 实现行为比对：token 32 字节 base64url/SHA-256 落库、TTL 1–720h 默认 168、单会话 10 条 active 上限、撤销幂等但每次仍写 `chat_share_revoke` 审计、四类不可用统一 404、会话删除不级联分享记录（无外键）、分享视图最近 200 条且归档可看、路径日志脱敏均按代码核对。
- 多模态比对：normalizeChatImages 规则（3 张/png/jpeg/webp/2MB）、视觉门控在幂等与归档之后落库之前、请求>会话>默认模型回退、OpenAI text+image_url 报文、历史只保留文本、Loop 各轮与强制收敛轮均携带、images_json 与 image_count 审计均按代码核对。
- 前端与验证比对：确认 SharedSession.vue 不渲染附图（验收 9.16.6 原描述不成立，已修正）；图片链路无 AI E2E、ShareDialog/SharedSession/useChat 图片路径无专项 Vitest 已登记；分享 E2E 覆盖创建/访问/撤销/审计，列表/过期/owner/上限由单测覆盖。
- 自动校验通过：本轮修改 Markdown 的尾随空格、代码围栏和本地链接检查通过，4 个分享路由、9.13.1–9.13.9、9.16.1–9.16.7 验收编号一致；`git diff --check` 无空白错误。
- 本轮未执行 Go 测试、前端 Vitest 或 AI E2E，不记为运行通过，未修改任何业务代码。

## 22. AI 浮层与消息排队检查记录

- 浮层/排队轮次扩充 `internal/ai/README.md`（新增 §11），更新 AI 契约 §10.8/§10.9、前端 API、验收 9.8.32/9.8.33、演示 8H 及本记录。
- 实现行为比对：控制器在 BasicLayout provide、浮层与工作台 inject 同一实例、路由切换不销毁但刷新即丢失（不写 localStorage）；排队条目 content/images/context/provider_id/client_message_id 按入队快照冻结；完成 finally 自动 sendNextQueued；stop 清空当前会话队列并中止流；删除会话先清流与队列；归档会话排队逐条尝试逐条失败不整体终止；selectSession 对已加载/生成中/有队列会话直接接管本地状态均按代码核对。
- 入口与上下文比对：顶栏按钮与 `Alt + A`（keydown 挂载/卸载已确认）默认入口、告警详情 askAI 先 syncAlertAIContext 再 openOverlay({selectSession:true})、新建会话携带 alert_id、执行提议与引用导航先关浮层再跳转均按代码核对；上下文字段与写入方以契约 §10.8 为准。
- 前端与验证比对：useChat.spec 仅 1 个并发/排队用例、AIAssistantOverlay.spec 4 个选择器用例、aiContext.spec 6 个上下文用例、QueuedMessageList.spec 仅事件透传；停止清队/队列管理接线/归档排队失败/删除清理/快捷键/窄屏宽度无专项测试已登记。排队为纯前端行为，后端无队列或会话锁。
- 自动校验通过：本轮修改 Markdown 的尾随空格、代码围栏和本地链接检查通过，9.8.1–9.8.33、9.12.1–9.12.25 验收编号一致；`git diff --check` 无空白错误。
- 本轮未执行 Go 测试、前端 Vitest 或 AI E2E，不记为运行通过，未修改任何业务代码。

## 23. AI RDS 诊断检查记录

- RDS 诊断轮次扩充 `internal/ai/README.md`（新增 §12），更新 AI 契约 §10.21、验收 9.17.9、演示 8I 及本记录。
- 双入口与触发比对：Chat gather 自动取数、Loop 显式补采（from/to 成对、limit 0–300）与 analyze-alert 三条路径均先校验 `postgres.activity.query` 工具权限与账号数据范围；触发条件为长事务告警或指标证据已含 `oldest_transaction_duration` 数据，均按代码核对。
- 采集与脱敏比对：`invalid_rds_instance_id` 白名单、7 天窗口、15s 总预算（`ai.postgres_evidence_timeout_ms` 默认 15000）、每页 100/单类 300 分页、total_count=-1 视为 unknown 仍按 truncated、会话主证据失败整体失败而等待事件/Top SQL 失败进 missing_evidence、user_hash/网段/sql_hash/300 runes sql_summary（字面量与注释移除、未闭合截断）均按代码核对。
- 定稿与诊断比对：先落库再进模型、超限截断次序（Top SQL→等待事件→逐条会话）、快照缺失/写库失败 fail-closed 转 error 并清 evidence_id、四类根因分类优先级、最多 6 条会话事实与 3 条匹配 Top SQL、模型输出 diagnosis 被忽略重建、重放保留、JSON 空数组均按代码核对。
- **2026-12-11 P0-2 回写**：本节 limit 0–300、每页 100/单类 300 与“Top SQL→等待事件→逐条会话”截尾是 v1 历史核对结论，已被 `ai.postgres_activity.v2` 取代：有效上限由 `ai.postgres_evidence_row_limit` 控制（默认 2000、RDS 单页最多 1000），生命周期明细压缩后按轮次均衡淘汰 pid，Top SQL/等待事件独立快照不再随 activity 串行丢弃。
- 前端与验证比对：AnswerCard 诊断区块与 AnswerCard.spec 覆盖已确认；~~告警 AI 弹窗不展示 diagnosis~~（2026-12-11 复核：该结论已过时，告警弹窗自 2026-12-04 起复用共享 `DiagnosisSection`/`AnswerEvidenceGaps` 展示完整 diagnosis）；E2E 只清 mock、会话与证据保留、IAM 缺口组合需人工已写入验收前置。
- 自动校验通过：本轮修改 Markdown 的尾随空格、代码围栏和本地链接检查通过，9.17.1–9.17.9 验收编号一致；`git diff --check` 无空白错误。
- 本轮未执行 Go 测试、前端 Vitest 或 AI E2E，不记为运行通过，未修改任何业务代码。

## 24. ai-orchestrator 检查记录

- ai-orchestrator 轮次扩充 `internal/ai/README.md`（新增 §13），更新 AI 契约 §9.4、internal/README 运行时行、验收 9.7.17 及本记录。
- 平台侧比对：类型 c 注册为 `InternalServiceExecutor`（`/api/tool/invoke` + `X-API-Key: Bearer`，1MiB 响应上限、非 2xx UNAVAILABLE、出站校验在平台侧）；`AnalysisProviderID` 优先 b→c→其他，对话只用 b；直接调用与告警分析两条链可达均按代码核对。
- 服务侧比对：6 个环境变量（3 个模型项必填 + ADDR/API_KEY/MODEL_PATH/TIMEOUT_S）、双路径监听与 `/healthz`、X-API-Key 剥离 Bearer 后常数时间比较、仅 `alarm.analyze`、2MiB 请求/4MiB 模型响应上限、429/5xx 重试 2 次、references 合并去重、失败返回 200 保守降级均按代码核对。
- 关键边界登记：~~降级响应**无 `degraded` 字段**，平台不记 `provider_degraded`/审计 partial，与类型 b 语义不同；服务不消费 `postgres_activity`/`similar_cases`；无 compose/K8s 定义、无专项 E2E，Makefile build 只构建 `cmd/api`~~ **2026-12-08 批次 W1e 已全部修复**：降级显式 `degraded=true`（平台记 `provider_degraded`/审计 partial，对齐类型 b）；服务消费 `postgres_activity`/`postgres_lock`/`postgres_top_sql`/`postgres_wait_events`/`postgres_db_log`/`application_log`/`similar_cases`；compose/K8s 模板与 `scripts/e2e-ai-orchestrator.ps1` 落地；Makefile build 纳入编排二进制。长事务 `diagnosis` 始终由平台侧生成并覆盖 summary/recommendations 的边界不变。
- 验证比对：`analysis_test.go` 7 个用例、toolgateway 类型 c 仅 stub 覆盖；验收 9.7.17 登记为手工构建人工验收项。
- 自动校验通过：本轮修改 Markdown 的尾随空格、代码围栏和本地链接检查通过，9.7.1–9.7.17 验收编号一致；`git diff --check` 无空白错误。
- 本轮未执行 Go 测试、前端 Vitest 或 AI E2E，不记为运行通过，未修改任何业务代码。

## 25. 前端 request/SSE 检查记录

- request/SSE 轮次扩充 `web/src/api/README.md`（重写请求与错误处理章节、新增 SSE 章节），更新队列与本记录。
- request.ts 比对：`VITE_API_BASE` 缺省 `/`、默认 30s 超时与单接口覆盖、Bearer 注入、HTTP 200 且 `code==="OK"` 才成功（非 OK 弹错并 reject `ApiHttpError(200, code)`）、401 单次 refresh 重试（`_retry` 防循环，登录/刷新/登出路径排除）、刷新失败登出并带 redirect 跳转、403 warning 与 PERMISSION_DENIED 迁移提示、两类 409 静默（资产同步 in-progress 精确匹配、AI 对话消息冲突）、503/UNAVAILABLE 提示、网络错误兜底、`http<T>` 解包 `data.data` 均按代码核对。
- sse.ts 比对：跨分片缓冲与 CRLF/CR 归一化、空行切帧、多行 data 合并、注释与 id/retry 忽略、flush 兜底、consumeSSE 逐帧回调与 onFrame 抛错取消响应体、read 前 signal 检查、`isAbortError` 兼容 `CanceledError` 均按代码核对；唯一使用方为 `streamChatMessage`。
- 验证边界：~~`request.ts` 无专项 Vitest；`sse.spec.ts` 7 个用例覆盖解析器与取消识别，`consumeSSE` 读取/取消链路由 useChat.spec 间接覆盖~~ **批次 J2 翻正（2026-12-14）**：批次 1（2026-12-09）已落地 `request.spec.ts` 19 例（含 CSRF 自愈重试专项）与 `sse.spec.ts` 12 例（含 consumeSSE 端到端/中断/取消），本行两项缺口当时已关闭但登记未跟进；`asset.spec.ts` 只覆盖批次通知文案，不覆盖同步 409 判断。auth store 的 localStorage Token 差距已于 2026-12-04 修复。
- 自动校验通过：本轮修改 Markdown 的尾随空格、代码围栏和本地链接检查通过；`git diff --check` 无空白错误。
- 本轮未执行前端 Vitest 或构建，不记为运行通过，未修改任何业务代码。

## 26. Router 与导航检查记录

- Router/导航轮次重写 `web/src/router/README.md` 与 `web/src/views/README.md`（替换早期概念稿），更新队列与本记录。
- 路由比对：登录页 + BasicLayout 下 14 个业务路由 + 404 兜底；`/system` 外壳 redirect `/system/ai-config`，`/identity/access-control`、`/identity/ldap-import` 为绝对路径子路由（URL 在 `/identity` 下、渲染在外壳内、借 `activeMenu=/system` 高亮）；`/ai-assistant/shared/:token` 非 public，未登录先登录页；`createWebHistory` 与 `afterEach` 标题拼接均按代码核对。
- 守卫比对：仅校验 token 存在（空时 `loadFromStorage()` 恢复），无 RBAC/菜单权限过滤；已登录访问 `/login` 按 `?redirect`（须以 `/` 开头）回跳；`meta.public` 放行；无 token 带 `redirect=to.fullPath` 去登录页；`request.ts` 经动态 import router 避免循环依赖。
- 导航比对：侧栏 `navigation.ts` 为静态 4 组 12 项，不读角色权限；`BasicLayout` 高亮按 activeMenu → navigationItems 最长前缀匹配 → 当前路径兜底。
- 页面清单比对：views 目录与路由一一对应；深链 `?alert_id=`、`?application_id=`、`?resource_id=`、`?task_id=`、`?tab=match-rules`、`?redirect=` 由各页面读取清理，router 不统一处理；404 页 public 独立渲染。
- 验证边界：路由表与守卫无专项 Vitest，行为靠页面测试与人工验收；`stores/README.md` 缺 `aiContext.ts` 登记留待 Stores/布局轮次。
- 自动校验通过：本轮修改 Markdown 的尾随空格、代码围栏和本地链接检查通过；`git diff --check` 无空白错误。
- 本轮未执行前端 Vitest 或构建，不记为运行通过，未修改任何业务代码。

## 27. Stores 与布局检查记录

- Stores/布局轮次重写 `web/src/stores/README.md`（补齐 aiContext store 登记并细化 auth 语义），更新 AI §11.5、验收 9.8 前置、演示 8H 覆盖说明、队列与本记录。
- auth store 比对：`login` 支持 providerId 走外部身份源、`loginWithOAuthCallback` 补入方法表、`refresh` 无 token 抛错且并发复用 in-flight、`logout` 先清本地再 best-effort 吊销、`loadFromStorage` user 解析失败置 null、`aiops_token/aiops_refresh_token/aiops_user` 持久化键均按代码核对；localStorage Token 差距已于 2026-12-04 修复（cookie 双通道），`aiops_token/aiops_refresh_token` 持久化键已移除。
- aiContext store 比对：current 资源级字段、overlayVisible/overlaySessionPicker、hasResourceContext 将 `execution_id` 视为资源级、summary 摘要、setPageContext trim 转义、setPageBase 同页保留/页基重置、clearResourceContext、openOverlay 显式选择器入口均按代码核对；`aiContext.spec.ts` 6 个用例覆盖。
- 布局与跨页状态比对：App.vue 仅路由出口；BasicLayout onMounted 有 token 才 fetchCurrentUser 刷新用户（失败不阻断）；ChatController 经 provide/inject 跨页共享（Pinia 不承载对话状态）；深链与浮层语义引用 router/ai 章节，不重复登记。
- **修正第 22 轮登记**：`BasicLayout.spec.ts`（commit 4b9ad68 已存在，当时盘点遗漏）4 个用例覆盖跨页共享控制器——路由重挂载不换实例且在途流不被中止、整布局卸载才 abort、跨页队列顺序/置顶/删除与停止清队；AI §11.5、验收 9.8 前置与演示 8H 已同步修正，归档排队失败/删除清理/快捷键仍无专项测试。
- 自动校验通过：本轮修改 Markdown 的尾随空格、代码围栏和本地链接检查通过；`git diff --check` 无空白错误。
- 本轮未执行前端 Vitest 或构建，不记为运行通过，未修改任何业务代码。

## 28. 装配层（cmd/bootstrap/server/version）检查记录

- 装配层轮次重写 `cmd/api/README.md`、`internal/bootstrap/README.md`、`internal/server/README.md`（替换早期概念稿），更新队列与本记录；`internal/version` 无独立 README，由 internal/README 与 `/version` 路由说明覆盖。
- cmd/api 比对：`-config`/`-migrate` 双模式（迁移后退出为生产推荐）、bootstrap 超时缺省 30s、server 超时低于 `turn_budget_s+60` 仅告警；装配顺序（JWT -> Identity（Redis 降级矩阵）-> 凭据 Vault -> AI 网关三执行器 -> Audit 四 recorder -> 各上下文 -> AI 端口 setter 链 -> CES/Asset 同步与可选 worker -> 11 个 registrar）；关机顺序 rootCancel -> HTTP drain -> 独立预算等待同步/worker -> app.Close 均按代码核对。
- bootstrap 比对：Init/Migrate 双入口、auto_migrate 仅 dev/test、Redis required/optional 降级矩阵、迁移超时缺省 5 分钟均按代码核对。
- server 比对：中间件固定顺序含 SecurityHeaders 与可选 RequestBodyLimit（原 README 遗漏）、public/authed 双分组、`/readyz` 五子项语义（config/migration/db 非 OK 阻塞、checksum drift 子项 degraded 且阻塞顶层、redis 按 required 区分 down/degraded）、read_header_timeout 5s 与 max_header_bytes 1MB 缺省均按代码核对。
- 验证比对：`main_test.go` 仅 1 个装配冒烟；`router_test.go` 覆盖中间件与探针；关机顺序与装配降级分支无专项测试，靠模块测试与人工验收。
- 边界决策：pkg 共享包（8 个子包约 3500 行）规模足以独立成轮，本段拆为「装配层」与「pkg」两轮。
- 自动校验通过：本轮修改 Markdown 的尾随空格、代码围栏和本地链接检查通过；`git diff --check` 无空白错误。
- 本轮未执行 Go 测试或构建，不记为运行通过，未修改任何业务代码。

## 29. pkg 共享包检查记录

- pkg 轮次重写 `pkg/README.md` 与 auth/config/database/errors/logger/transport/transport·http/transport·http·middleware 共 8 份 README（替换早期概念稿）；`pagination`（58 行、无测试）并入 pkg 根 README，不单独建文件。
- errors 比对：12 个错误码、`FromError` 未包装转 INTERNAL 固定文案、`CodeOf/MessageOf`、HTTPStatus 映射（`ABORTED`→409、`PAYLOAD_TOO_LARGE`→413、`RESOURCE_EXHAUSTED`→429）按代码核对。
- logger 比对：dev 强制 console 彩色、file 模式 lumberjack 滚动压缩、全局 atomic 单例未初始化为 Nop、`ReportError` 未初始化降级 stderr、字段 helper 清单按代码核对。
- database 比对：NewPostgres `PrepareStmt`/`SkipDefaultTransaction`/5s ping、NewRedis 3s ping、BaseModel 钩子（保留显式 CreatedAt、`db.Exec` 绕过）、23505 映射、GORM 慢查询 200ms、迁移 runner（二进制同级目录优先、checksum 空 backfill/漂移 fail-closed 与 `/readyz` 只读报告分离、TargetVersion 整数截断）均按代码核对。
- **新登记边界**：迁移 SQL 分句仅识别整行 `--` 注释与单引号字符串（含 `''` 转义），块注释或 dollar-quoted 字符串内的分号会导致错误切分——已写入 database README，下一轮 migrations 核对时并入 `ops/migration-contract.md`。
- auth/config/transport 比对：JWT HS256/Claims typ/30s skew/TTL 缺省、bcrypt cost 12、refresh store Redis 键结构与 RevokeAll、登录限流降级、配置优先级与默认值（read/write 660s/body 10MB，2026-12-03 起）、JWT secret 非 dev 强度规则（≥32 字节/≥16 唯一字符/重复 run ≤4/熵 ≥3.8）、CORS 防御过滤、BindJSON 解码前 UTF-8 校验、Trace UUID 归一、RequestLog 分级与脱敏、RequestBodyLimit 经 MaxBytesReader 返回 413、AuthorizeStatic/Dynamic/Required 三入口语义均按代码核对。
- 自动校验通过：本轮修改 Markdown 的尾随空格、代码围栏和本地链接检查通过；`git diff --check` 无空白错误。
- 本轮未执行 Go 测试或构建，不记为运行通过，未修改任何业务代码。

## 30. migrations 检查记录

- migrations 轮次盘点迁移目录并核对 `ops/migration-contract.md`，把 SQL 分句边界补全进契约；`pkg/database/README.md` 同步措辞。
- 目录比对：61 个 `*.up.sql`（0001–0062，缺 `0021` Notification 与验收 0.2 口径一致），**全部有 `*.down.sql` 配对**；`migrations/manual_schema_migrations.sql` 存在且在契约禁止清单内；文件名均匹配 `^(\d{4,})_name.up.sql$`；契约执行顺序清单 61 条与实际文件一一对应。
- 契约声称核对：`make migrate`/`make migrate-up`（Makefile 双目标规则）、compose dev 注入 `AIOPS_DATABASE__AUTO_MIGRATE=true` 且与 make migrate 二选一、迁移超时缺省 300s、`migrate_test.go` 对仓库全部 up.sql 做拆分冒烟、0001/0002 down 清理账本记录、`aiops-migrate` 由 `deployments/Dockerfile` 构建进镜像（部署细节归 Compose/K8s 轮次）、checksum 空 backfill 与漂移 fail-closed 无白名单、`/readyz` 判读指向 health 契约，均与代码/配置一致。
- **补全分句边界**：契约原只写“忽略整行 `--` 注释、单引号内分号不拆、不支持美元引用”；本轮补上**行尾 `--` 注释与块注释 `/* */` 内的分号同样会被误当分隔符**（剔除仅对整行注释生效），并给出迁移编写约束（含分号说明一律写成整行注释）。扫描确认现有 61 个迁移无风险写法（两处 `--...;` 命中均为整行注释，会被剔除）；`0041`/`0042` 的 `CHECK(n=0)` 守卫即兼容该 splitter 的纯 DML 写法，已在契约标注。
- 命名与规范核对：版本号正则允许 4+ 位递增、上下文前缀约定、业务表时间戳由 Go 维护（`schema_migrations.applied_at` 为唯一 DEFAULT NOW() 例外且 runner 显式传参）均与宪章及 runner 实现一致。
- 自动校验通过：本轮修改 Markdown 的尾随空格、代码围栏和本地链接检查通过；`git diff --check` 无空白错误。
- 本轮未执行迁移或 Go 测试，不记为运行通过，未修改任何业务代码。

## 31. Compose/Kubernetes 检查记录

- Compose/K8s 轮次定向修订 `deployments/kubernetes.md` 与 `deployments/README.demo.md`；`deployments/README.md` 已在前序轮次重写为准确口径，本轮仅复核。
- Compose 比对：主文件（660s 读写超时、AUTO_MIGRATE=false 默认、bootstrap 留空、JWT dev 占位回退、migrations 只读挂载、/readyz 健康检查）、dev 覆盖（auto_migrate=true + admin/admin123 + 挂载 config.example.yaml）、prod（`AIOPS_IMAGE` 必填禁 latest、migrate-first 三方式、PG/Redis 不映射端口、read_only+cap_drop+no-new-privileges、Agent 注册令牌必填、CORS/TTL）、web/host/demo 覆盖（独立前端容器、seccomp 兼容、`!override` 端口隔离）均与文件一致；`scripts/verify-prod-version.ps1` 存在。
- Dockerfile 比对：多阶段构建同时产出 `/app/aiops-api` 与 `/app/aiops-migrate` 并 COPY migrations；tini 转发信号、非 root 运行、内置 HEALTHCHECK /readyz。
- kubernetes.md 修正（§5.2 既有待办逐项关闭）：①「数据库初始化」由“DBA 手工 SQL + 手工维护账本”改为镜像内置 `/app/aiops-migrate` 流水线执行（Job 需单实例连库），删除停在 `0017` 的手工清单与 `manual_schema_migrations.sql` 步骤；②纠正“镜像不含迁移二进制”的过时描述；③两处 Ingress 注解 60s→660s 并补 `proxy-body-size: 10m`（SSE 回合 600s 预算与带图消息体量）；④Secret 示例与生产安全检查补 `AIOPS_EXECUTION__AGENT_REGISTER_TOKEN`（prod Validate 强制）；⑤API Deployment 安全上下文补 `runAsNonRoot` 与 `seccompProfile RuntimeDefault`；⑥排障表与备份措辞改为 runner 口径。
- README.demo.md 修正：验证结果标注为历史时点（迁移基线 `0045`），当前基线 `0062` 需重建后重跑再对外演示；核对 demo seed 仅写 0045 前已存在的表列（0046+ 新增列有默认值，兼容当前 schema）。
- web/Dockerfile 引文与实际文件一致；未部署 Execution Agent 时注册令牌仍须配置的边界已登记。
- 自动校验通过：本轮修改 Markdown 的尾随空格、代码围栏和本地链接检查通过；`git diff --check` 无空白错误。
- 本轮未执行 compose/K8s 部署验证，不记为运行通过，未修改任何业务代码。

## 32. scripts/E2E 检查记录

- scripts/E2E 轮次新建 `scripts/README.md` 统一索引（§5.2 既有待办「scripts 没有统一索引」关闭），更新队列与本记录。
- 盘点比对：22 个 `e2e-*.ps1`（21 个可独立运行 + 1 个共享 fixture `e2e-ai-mock-provider`）与装配层/全局基线记录的「19 个默认 E2E + 2 个带外部前提的可选 E2E」口径一致；生产运维 6 个脚本（deploy-prod/backup/verify-post/verify-prod-version/provision-prod-admin/tools/hash-password）与工程检查 3 项（check_architecture.py/基线 JSON/tests 两个）均已入索引。
- 脚本行为比对：逐个核对头部前置注释与尾部清理段——`e2e-inspection/integration/observability/alert-sync/asset-sync/ai-rules/ai-evidence` 在 finally 清理账号或探针资源；`e2e-alert/asset/runbook/execution/execution-agent*/identity-access` 保留业务数据；`e2e-runbook` 支持独立运行或 `-AlertId` 复用；`-ApiBase`/`API_BASE` 全量支持；SKIP 分支（agent-loop 无告警、ai-memory degraded、ai-mock-provider/ai-stream/postgres-history 必填参数）均已在索引登记。
- 验收锚点比对：21 个可运行脚本与验收清单 §1–§9.17 各节对应关系逐一核实（e2e-ai-evidence 归 §9.2 观测证据账本，不在 AI 助手分节）；覆盖边界仍以验收清单为单一事实源，索引不重复断言。
- 自动校验通过：本轮修改 Markdown 的尾随空格、代码围栏和本地链接检查通过；`git diff --check` 无空白错误。
- 本轮未执行任何 E2E 脚本，不记为运行通过，未修改任何业务代码。

## 33. demo/验收/发布清单检查记录

- 收尾轮次修正 `docs/release-checklist.md` 与 `docs/demo-flow.md`（§5.2 既有待办逐项关闭），更新队列与本记录；工程与交付阶段全部完成。
- release-checklist 修正：①1.1 `go test` 命令补 `-race -count=1` 并标注与 `make test` 一致，消除“无 race”表述与命令不一致；②7.2 静态资源目录 `assets/`→`static/`（`web/vite.config.ts` `build.assetsDir='static'`，避免与 SPA 路由 `/assets` 冲突）；③§9 示例 `-ExpectedMigrationVersion 0047`→`0062`；④§6 E2E 表更正 `e2e-asset` 覆盖边界（不含云同步）并追加扩展脚本段落指向 `scripts/README.md` 与验收清单。既有迁移基线（0062、0021 缺失）、0032/0039/0044、镜像校验与 Agent 令牌条目经复核为准确，未改动。
- demo-flow 修正：文档版本行由“与 migration 0017 同期”改为当前基线 0062；“一键自动化验收”由“全部 E2E 脚本”改为主链路 4 个 + 扩展指引，构建验收命令同步补 race。
- **新登记缺口（§5.3）**：`deploy-prod.ps1` 与 `verify-post-migration.ps1` 的 `-ExpectedMigrationVersion` 默认值停在 `0061`，不显式传参时对 0062 基线校验会失败；本轮只改文档示例并登记，脚本默认值改动待确认。
- 自动校验通过：本轮修改 Markdown 的尾随空格、代码围栏和本地链接检查通过；`git diff --check` 无空白错误。
- 本轮未执行构建、测试或发布脚本，不记为运行通过，未修改任何业务代码。

## 34. 2026-12 全量对照复核记录

- 机械比对（全量）：168 条注册路由对照 ops/docs/README 中 173 处路由引用；代码与迁移种子权限码对照文档；迁移编号与文件名；文档内脚本名、代码路径与相对链接；错误码表；配置默认值对照示例配置。
- 语义抽查：告警/执行/Runbook 状态机、各契约落地状态表、前端能力边界、上限值；非 AI 模块抽查项与代码一致。
- 修正：AI 契约（Prompt 版本 v4/casual.v2、降级原因清单、`model_output_invalid` 命名、inconclusive 口径、预取范围）；Agent Loop ≤4 轮与 9 个内置工具（多文档）；SigNoz logs/traces 真实接入与证据详情 API/抽屉已落地（9 处）；CMDB 三份 Slice 设计与契约 §5.5.7/§5.5.8 的边界冲突；迁移契约 0072 文件名与 0021 跳号状态；`migrations/README.md` 补 0068–0073；告警错误码表 `CONFLICT`→`ALREADY_EXISTS` 并补 `FAILED_PRECONDITION`；调用关系图 Webhook 路径；健康检查 not_ready 口径；发布清单迁移基线与超时预算链；Agent 规则执行状态机补 `cancelled`。
- 新增设计：`docs/adr-ai-diagnosis-engine-v2.md`、`docs/adr-cmdb-trust-provenance.md`、`docs/ai-quality-evaluation.md`（均为提议中）。
- 本轮未执行构建、测试或发布脚本，未修改任何业务代码；工作区中 `web/src/views/ai-assistant/composables/useChat.ts` 的改动不属于本轮。

## 批次 W3 事件管理模块登记（2026-12）

- 新模块 `internal/incident`（greenfield）：事件状态机 `open -> mitigating -> resolved -> postmortem`（终态冻结）；告警升格 `POST /api/incidents/escalate`；根因/处置记录；复盘发布（结构化结论必填）；知识库草稿沉淀（终态冻结豁免，自动 knowledge 关联）；多态关联 `alert/change/execution/ticket/knowledge`；时间线聚合（事件自身 + 关联告警流水合并升序）。
- 迁移 `0082_incident_module`：incident/incident_event/incident_link 三表 + 权限种子 `app:incidents:read/write/escalate`（admin 绑定）。
- 契约：`ops/incident-contract.md` 新建；权限码、状态机、时间线语义以契约为准。
- 前端：`/incidents` 列表 + 详情抽屉（状态流转/根因/处置/复盘/沉淀/关联/时间线）；告警详情操作区新增「升级为事件」入口（`AlertCollaborationActions` 组合工单/事件两个协同入口）。

## 批次 W4a/W4b 审批引擎与变更管理登记（2026-12）

- 新模块 `internal/approval`（平台级）：审批单/审批链步骤快照；状态机 pending->approved/rejected/cancelled；critical 两级链其余单级；DecisionListener 终态订阅端口（对象方解耦推进）；幂等防重复提交。
- 新模块 `internal/change`：变更单状态机 draft/pending_approval/approved/scheduled/releasing/verifying/done/rolled_back/cancelled；审批中冻结（编辑+手动流转拒绝）；发布计划+回滚方案为提交审批前置条件；releasing/verifying 不可直接 cancel 必须先回滚。
- 迁移 `0083_approval_engine`/`0084_change_module`；契约 `ops/approval-contract.md`/`ops/change-contract.md` 新建。
- 审批与执行确认的关系已在契约明确：pending_confirm 管操作确认、审批引擎管授权放行，衔接经变更状态机而非修改执行状态机。

## 批次 W4c-g 变更编排/前端/AI 风险登记（2026-12）

- W4c：`change_release_step` 表（迁移 0085）；编排语义 releasing 首步自动激活、pause_before 暂停点人工 resume（禁跳步）、verifying 前置全量完成校验；runbook 步骤激活即生成 Execution 任务（source_type=change，风险继承——执行闭环不被绕过）。
- W4f：前端 `/changes` 列表+详情抽屉（生命周期/步骤编排/时间线/风险分析）；`/approvals` 审批中心（待我审批/我发起/全部）；高危操作 Modal 确认。
- W4e：AI 风险分析 `POST /api/changes/:id/analyze-risk`——证据链口径（变更事实+同应用回滚率+活跃告警数，缺失标注无数据）；迁移 0086 加 `ai_risk_analysis` 列。
- W4g：`scripts/e2e-change.ps1` 17 项断言覆盖全链路。变更证据反哺 `ai.change_event.v1` 归并 W10 实施（见计划）。

## 批次 W5 审批与待办中心登记（2026-12）

- 新模块 `internal/todo`（纯聚合层，无持久化）：`GET /api/todos/summary`（五类计数+total 角标）与 `GET /api/todos?category=`（归一化条目）；CategorySource 端口由各模块适配器供数（approval/execution/alert/ticket/mine），聚合层不反向耦合。
- 计数语义：待我审批（当前步骤审批人匹配或开放审批）、待确认执行（pending_confirm）、待处理告警（活跃 new/acknowledged）、我的工单（指派给我 open/in_progress）、我发起的审批（informational 不计入角标 total）；单源失败降级 0 不阻塞工作台。
- 权限 `app:todos:read`（迁移 0087）；明细级权限仍由各模块自身接口把关。
- 前端审批中心页顶部待办汇总条（点击跳模块）；迁移版本 0087。

## 批次 W6 Dashboard 增强登记（2026-12，第一波）

- 健康评分模型落地：确定性规则（活跃 P0/P1/其它告警分级扣分 + 开放事件扣分，各项封顶，起评 100 下限 0），口径同步 `ops/dashboard-contract.md` §3.6；`score_degraded=true` 时 `health_score=-1` 语义"不可评"，与真实低分严格可区分。
- `recent_changes`/`recent_incidents` 区块（各上限 5 条创建倒序）；失败记入 `degraded`（块名 `changes`/`incidents`）。
- StatsReader 接口扩展变更/事件读口（infrastructure 以最小端口子集注入，模块边界不反向耦合）。
- 前端：HealthScoreCard（评分+降级态）与 RecentEventsCard（双栏近期变更/事件，点击深链）接入总览页。
- **留待后续波次**：资源使用趋势（observability 指标聚合+fake 降级语义）、业务线/环境/集群筛选（需执行/变更/事件模块过滤器扩展，与 W11 数据范围对齐）——见实施计划 W6 剩余切片。

## 批次 W6 第二波：AI 今日重点风险登记（2026-12）

- `GET /api/dashboard/ai-focus`：类型 b 结构化单发摘要（与变更风险分析同一先例，平台侧不经用户工具网关）；输入仅平台内实时可查证事实（P0/P1 计数与告警名、开放事件、待确认执行、发布中变更），系统提示词强制不得臆造且 rationale 必须引用具体事实。
- 输出为建议性内容不构成事实证据；上限 3 条、空标题丢弃、非法 severity 归一 medium、宽容 JSON 提取。
- 降级语义：`no_enabled_chat_model`/`input_collection_failed`/`model_call_failed`/`output_parse_failed`/`service_disabled` 五类 reason，端点恒 200 降级不失败；TTL 缓存 10 分钟（仅缓存成功结果，W11 数据范围落地后缓存键须纳入范围维度——已登记契约）。
- 前端 AIFocusCard 接入总览页（降级态/空态/缓存标记/依据+建议双行/深链跳转）；架构约束：dashboard 装配提取 `wireDashboard` 至 helpers.go 守住 main.go 800 行上限。
- 8 项 application 测试覆盖 happy path/四类降级/缓存命中/解析归一/Prompt 防臆造。

## 批次 W6 剩余切片排序决策（2026-12）

- **资源使用趋势**切片调整至 W7 之后实施：W7 资源/应用详情页指标 tab 需先建立"按资源解析账号/Provider/指标命名"的 observability 查询封装（计划原文"指标/日志 tab 复用 observability 查询封装"），Dashboard 趋势消费同一封装可避免重复建设与口径分裂。切片保留在 W6 未完成清单中，不移除。
- **业务线/环境/集群筛选**切片维持计划原口径"与 W11 数据范围设计对齐预留"：当前仅 AlertFilter 支持 BusinessLine/Environment 维度，执行/变更/事件过滤器无此维度，跨模块不一致的筛选语义违反证据链诚实原则，待 W11 统一实施。

## 批次 W7a 资源详情页登记（2026-12）

- 新路由 `/assets/resources/:id`（`web/src/views/assets/resource-detail/`）：五 tab——概览（资源字段+标签+应用深链）/告警（`resource_id` 过滤，深链 `/alerts?alert_id=`）/关联资源（应用域关系集前端过滤上下游，对端深链互跳）/关联变更（应用粒度口径 alert 明示）/操作历史（审计 `resource_id` 单参分页查询）。
- 入口：CMDB 资产页资源行操作列新增"详情"按钮；页面全部消费既有只读 API，无新权限点（`app:assets:read` 等沿用）。
- 指标/日志 tab 与应用详情页留待 W7b/W7c：指标 tab 需先建立资源→观测账号/指标命名的查询封装（与 W6 趋势切片同一前置，见排序决策）。

## 批次 W7b 资源指标 tab 登记（2026-12）

- `GET /api/assets/resources/:id/metrics`：资源坐标 -> 指标目录（ecs/rds 华为云 CES 命名，仅含 provider 验证先例）-> observability QueryService 适配（继承证据/审计链不绕过）；整体/单指标两级降级语义入契约。
- 前端 MetricsTab：窗口切换（1h/6h/24h）+ 轻量 SVG sparkline（无新增图表依赖，运维控制台紧凑口径）+ 最新值/区间值 + 每指标降级态。
- 7 项 application 测试覆盖 happy path/两类整体降级/部分降级/非法窗口/rds 目录/端口缺失 fail-closed。
- **W6 趋势切片前置就绪**：资源->观测查询封装已建立（asset ResourceMetricsQueryPort 口径），Dashboard 趋势可复用同一链路实施。

## 批次 W7c 应用详情页登记（2026-12）

- 新路由 `/assets/applications/:id`（`web/src/views/assets/application-detail/`）六 tab：概览（字段+观测服务名/未验证服务名分色）/资源（行深链资源详情）/拓扑（节点/边摘要+深链 `/assets/topology?application_id=` 完整视图，不重复实现图渲染）/告警（`application_id` 过滤+资源列互跳）/变更/操作历史。
- 入口：CMDB 资产页应用行新增"应用详情"图标按钮（IconEye，与既有图标操作列一致）。
- 指标/日志 tab 仍未纳入：应用级 service.name 解析链路（observability_service_names 多候选消歧）需专门设计，与资源级日志 tab 一并留待 W7d；页面全部消费既有只读 API。

## 批次 W7d 资源日志 tab 登记（2026-12）

- `GET /api/assets/resources/:id/logs`：解析链 资源 -> 应用 `observability_service_names`（仅已验证）-> 日志账号枚举（enabled+logs 能力；唯一用之、零个/多个降级——"不唯一绝不猜测"入契约）-> observability SearchLogs（继承证据/审计链）。
- 多服务名（上限 3）逐一查询合并按时间倒序，每条日志标注来源 service 不做归属猜测；超过 3 个 `truncated_services=true` 显式标注；单服务失败降级 `query_failed` 不阻塞。
- 降级 reason 四类：`no_service_name`/`no_logs_capable_account`/`ambiguous_logs_account`/`no_application`；window 非法 400，limit 默认 100 上限 200。
- 前端 LogsTab：窗口切换/关键词过滤/级别分色/服务标签/部分失败横幅；9 项 application 测试覆盖全部降级/合并/截断/限流路径。
- **W7 资源详情页七 tab 全部就绪**（概览/指标/日志/关联资源/关联变更/告警/操作历史——对齐计划原型）。

## 批次 W6 收尾：资源使用趋势登记（2026-12）

- `GET /api/dashboard/resource-trends`：活跃告警 Top 3 资源（确定性排序）CPU 6h 趋势；复用 W7b 资产指标封装不绕过观测证据/审计链；每资源独立降级、无告警为空列表语义"无资源压力"与降级可区分。
- 前端 ResourceTrendsCard：CPU 固定域（0-100）sparkline（百分比语义固定域比自适应更可读）+ 活跃告警数标注 + 80% 高亮 + 深链资源详情。
- 8 项 application 测试覆盖排序/封顶/跳无资源告警/逐资源降级/错误传播/nil 端口。
- W6 可实施切片至此全部落地；筛选切片维持 W11 对齐预留。

## 批次 W8a 知识库增强后端基础登记（2026-12）

- 迁移 0088：`kb_category` 表 + `kb_document` 增加 `category/useful_count/not_useful_count`；种子分类 runbook/postmortem/architecture/troubleshooting。
- 实体类型白名单扩展 `incident/ticket`（事件复盘知识沉淀可按类型互链）；category 引用按 name 解析且必须已启用，不自动创建不猜测。
- 有效性反馈：仅 published 接受（412 语义入契约）、群体计数无用户级去重（诚实声明）、原子累加防并发丢失、写审计。
- 分类管理 W8a 仅创建+列表；改名/停用因破坏按名引用稳定性不开放。
- 12 项新测试覆盖反馈四路径、分类校验四路径、分类 CRUD/重复/非法名、实体类型扩展正反面。
- **修复两个历史缺陷**：(1) 批次 N4 的 domain Document/Version 缺 JSON tag 导致 API 响应 PascalCase，与前端/E2E 期望的 snake_case 契约不符——已按项目惯例补 tag；(2) 批次 W3c 复盘知识沉淀传入 `incident` 类型实体，但白名单仅 `alert/service/application`，`Validate()` 必然拒绝——该路径自交付起实际不可用（模块测试用 fake 端口未暴露），W8a 白名单扩展 `incident/ticket` 后修复。教训：跨模块集成路径需真实仓储级测试或 E2E 常态化运行兜底。

## 批次 W8b/W8d RAG-lite 与复盘深化登记（2026-12）

- **W8b RAG-lite**：published 正文查询时内存分片（标题边界优先/600 rune 上限/80 重叠硬切）+ 关键字命中确定性打分 + 每文档最优分片按得分降序注入 top-3；注入从"仅摘要"升级为"摘要+正文摘录"，体积有界（3×600 rune）。无向量检索诚实声明入契约 §4.1。13 项新测试覆盖标题边界/合并/硬切重叠/rune 计量/词项过滤/打分/排序/draft 排除/空关键字/上限。
- **W8d 复盘深化**：复盘知识草稿自动归类 `postmortem` 分类（0088 种子；W8a 不开放改名/停用故引用稳定——未来开放停用能力时须先修订该交互）。
- rune 计量修复：初版按 len() 字节计致中文 3 字节/字符提前硬切，改 utf8.RuneCountInString 对齐"字符"语义。

## 批次 W8c 知识库前端增强登记（2026-12）

- 知识库列表页：分类筛选下拉/分类列展示/反馈列（published 显示"有用/无用"计数按钮，其它状态显 —）。
- 编辑表单：分类选择支持既有分类下拉或输入新名保存时自动创建（重名冲突由后端 409 兜底）。
- 反馈契约口径前端诚实呈现：不做防重复伪装（群体计数无用户级去重），提交后刷新计数。
- ~~W8 剩余留待~~（**已关闭，批次 Z5**：实体关联前端编辑落地——编辑抽屉类型闭集下拉+行式编辑器，纯逻辑抽 `entityEditor.ts` 附 vitest 4 例；e2e-knowledge.ps1 已扩展覆盖分类创建/列表、反馈计数、实体更新回读、非法类型拒绝）。

## 批次 W9a 解析负样本统计登记（2026-12）

- 迁移 0089 `asset_resolution_negative_sample`：同键聚合行 + 数据库侧原子计数递增（GORM clause.OnConflict 表达，非原生 Exec；updated_at 由 EXCLUDED 显式维护的合规例外已注释）。
- 六类原因码入契约 §5.5.9；插桩覆盖证据上下文缺失/目标未解析/源未解析/自依赖四个跳过点；manual-exists 幂等跳过诚实排除（设计内行为非缺口）。
- best-effort 旁路语义：写失败只记日志不阻断候选发现（专项测试验证）。
- **诚实标注**：`self_dependency` 在常规数据模型下不可达（目标要求 cloud_type=rds 而源资格排除 rds）——插桩仅防御数据腐坏，该路径无法经公开接口测试，已在测试注释与契约中声明。
- 12 项新测试覆盖归因/聚合/去重/统计双维度/分页过滤/旁路故障/时间口径。
- 前端统计视图未做——W9 波次收尾时统一评估（先保证后端口径稳定）。

## 批次 W9b 候选 decay worker 登记（2026-12）

- `asset.candidate_expiry_days` 配置节新增（默认 0=关闭，显式启用惯例与 audit.retention 对齐）；`pkg/config/asset.go` 新文件为 W9c 后续资产级配置预留挂载点。
- 衰减语义：仅 proposed、last_seen_at 早于 cutoff、每轮 200 条、汇总审计（防洪泛）；**expired 非终态**——新观测 upsert 路径自动复活 proposed，与 rejected 人工决策语义严格区分（契约 §5.5.7 同步）。
- 复活插桩覆盖 upsert 两分支（直接命中+并发冲突重取）。
- lifecycle 轻量模式接线（对齐 StartReaper 先例）——main.go 仅 +2 行守住 800 硬上限（当前 798）；无 WaitContext 的合理性已注释（单轮幂等可重入）。
- 身份候选不参与衰减（无 expired 预留值）——契约诚实声明。
- 8 项新测试覆盖过期/新鲜跳过/决策态跳过/禁用/汇总审计/空轮无审计/复活/rejected 不复活。

## 批次 W9c-1 私网 IP 一等字段登记（2026-12）

- 迁移 0090：`asset_resource.private_ip` 列 + 存量 labels 回填 + 部分索引（`WHERE private_ip <> ''`）；绊线推进 0090。
- 持久化边界提取设计：显式值优先/labels 兜底，单边界覆盖全部写入路径——避免 provider mapper 分散改动。
- `ListByPrivateIP` 切列查询（原 JSONB 提取无索引支撑，内存阶段 IP 关联是高频路径）。
- 诚实边界入契约 §5.5.8.1：ces 模式 ECS 私网 IP 缺口仍存（需 hybrid 原生增强）；跨 VPC/NAT/代理不得直接归属（adr 决策 4 边界）。
- W9c-2（内存阶段 IP 精确关联 → T3 证据）随后实施——本切片是其性能前置。

## 批次 W9 核查与 ADR 状态修正登记（2026-12）

- **重要核查发现**：W9c 核心链路（采集内存阶段 IP 精确关联 + T3 证据消费闭环）与 W9d 全部四项（边级 T3 门槛/第二证据定级/重判触发/自动降级）早在 2026-12-03 已随 ff77f56/e867b19 等提交落地，契约 §5.5.8 修复标注已覆盖——前次会话摘要"W9c 未开始"系追踪失误。
- 本会话 W9c-1 补齐其性能前置：private_ip 一等列（migration 0090）+ 持久化边界提取 + 列索引查询；`resource_private_ip_test.go` 7 项单测覆盖提取优先级/空白修剪/ces 空值边界/roundtrip。
- ADR 状态从"提议中"修正为"部分实施"，按迁移步骤表逐项标注：步骤 1-5 已完成，**步骤 6（trace db.system/server.address 证据）是唯一未实施项**——W9e。
- **W9e 实施要点交接**：trace 查询基础设施（signoz QueryTraces/adapter/domain TraceSpan）已存在但**未查询 span attributes**（db.system/server.address 存于 attributes 列，现有固定列查询不含）；且现有 trace 查询"未经真实实例实测校准"（client.go 注释诚实声明）。实施须先扩展属性查询并实测校准，再做服务→资源双端解析与 trace_server_address 候选写入。

## 批次 W9a 统计视图前端补交付登记（2026-12）

- W9a 契约要求"负样本持久化 + 统计视图"，后端两端点先交付但前端缺失——本次补齐：`ResolutionGapsDrawer.vue` 挂载于 CMDB 拓扑页工具栏「解析缺口」入口。
- 视图语义与契约 §5.5.9 对齐：按原因分组的"涉及对象数/失败次数"双重计数 + 运维动作提示 + 负样本明细分页（原因过滤联动）；原因码标签字典改契约时须同步。
- 空态诚实呈现："暂无解析缺口——所有证据都成功解析"（统计为零是健康状态而非数据缺失）。

## 审计资源目录三方对齐登记（2026-12）

- W8 交接登记的审计字典缺口修复：契约 §5 缺 Ticket/Incident/Change/Approval/Knowledge 整模块行及 Asset 证据驱动类型——已按源码逐模块核实动作字符串后补齐（非推测：ticket 10 动作、incident 8、change 9、approval 4、knowledge 前缀惯例 4、asset 证据驱动 2 类型）。
- 前端 `resourceTypes.ts` 字典与测试目录同步新增 7 类型（dependency_candidate/service_identity_candidate/ticket/incident/change/approval/knowledge_document）；测试断言与契约目录精确相等，三方自此联动。
- 诚实边界：契约"典型动作"列为代表性列举非穷尽；knowledge 的 `knowledge/` 前缀惯例与 AI 行 `knowledge_edit/knowledge_review` 入口差异已在表内注明。

## 批次 W10a 变更源证据采集登记（2026-12）

- 契约 §10.26 新增：门控分路（analyze=include_changes 激活既有贯通标志；chat=EvidencePlan 驱动）、24h 右端点闭窗、重叠判定（进行中活跃变更强嫌疑）、零变更阴性发现语义。
- 诚实边界入契约：无快照持久化（CMDB 持久事实非瞬态证据）、无 evidence_id 信封、适配器宽查内存过滤（200 条上限）、应用关联必备。
- wireChange 签名扩展返回 service（对齐 wireApproval/wireKnowledge 先例）；装配集中 helpers.wireChangeEvidence 守 main.go 800 行上限。
- 缺失证据语义转变：recent_changes 通道 ok 即覆盖——hostsat/missing.go 注释已同步更新（进程级指标仍恒缺失，属 W10b）。

## 批次 W10b 进程级指标评估登记（2026-12）

- 华为云官方文档核实：ECS 进程监控走 `AGT.ECS`（`proc_pHashId_cpu/mem/file`，Agent 前提），RDS 托管服务无 Agent 可能——**RDS 进程级证据永久不可行已登记**。
- ECS 三重新不确定均无法 dev 实测：指标名内嵌 md5 哈希须先发现指标族；hash→进程名须经 `ListAgentDimensionInfo` 新端点；自定义进程监控 16 进程上限意味证据阴性≠无高负载进程（语义陷阱）。
- 决策：实施推迟到真实实例可校准（与 W9e 同前置），评估文档化是本切片在当前环境的完成态。契约 §10.25.1 为权威登记点。

## 批次 W10c 根因人工确认通道登记（2026-12）

- migration 0091 `ai_root_cause_confirmation`：alert 维度、快照语义、active/revoked 生命周期、确认人/时间落库。
- 权限复用 `app:ai:chat` 不新增权限码；数据范围经 AlertReader 强制校验。
- 语义边界入契约 §10.25.0：人工确认与证据自动分类（undetermined/suspected/confirmed 状态机）是独立维度，互不回写。
- 审计动作 `rc_confirmation_confirm/revoke` 已当场补登 audit README 与 ops/audit-contract.md AI 行（三方对齐纪律延续）。
- 前端接入：告警 AI 分析弹窗根因确认面板——确认按钮快照当前诊断根因入表单（可修改）、确认记录列表（有效/已撤销+确认人时间）、撤销动作；语义边界提示文案随面板常驻。~~chat 路径未挂面板~~（**已收官 89ecb3f7**：chat 会话级面板挂载落地，快照预取最新带诊断 assistant 消息，契约 §10.25.0 前端段已同步；下文实施要点保留作历史勘察记录）。

  **chat 路径挂载已探明实施要点（下轮可直接实施，无后端改动）**：
  - `ChatSessionView.Context` 已随 GET session 详情回传（chat_service.go:76），含 `alert_id`——历史会话恢复时上下文同样可达，**无需后端补字段**。
  - 前端实施路径：ai-assistant 会话详情加载处已有 session.context；挂载建议**会话级**（非消息级）——`ChatPanel` 或会话头部挂 `RootCauseConfirmPanel`，`alertId = session.context.alert_id`，仅当 `target_type === 'alert'` 或有 alert_id 时渲染。
  - 诊断快照表单数据：chat 回答的 `answer.diagnosis` 在 AnswerCard 消息级——会话级面板无单一"当前诊断"，建议表单预取**最新一条 assistant 消息的 diagnosis.root_cause**（useChat 消息列表尾扫描），或留空让人手填；两口径实施前定夺。
  - `RootCauseConfirmPanel` 组件已存在（web/src/components/）直接复用。

## 批次 W10d 追问取数精细化登记（2026-12）

- 生产错位修复：原实现先 `gatherContext` 全量预取、后才在 v2 内核路由 intent；本轮把 casual/reuse/refresh 判定前置到预取前，refresh 保持原全量证据计划，reuse 不再自动执行账号/指标/PG/资源饱和/recent_changes 预取。
- 会话级证据复用：经 `obs_evidence_link(ai_session)` 反查并读取 `obs_evidence_ref`，沿用证据详情的账号级数据范围校验；内部读路不写 `evidence_get` 用户查阅审计，复用计数/原因聚合进 `chat_message` 与 answer.validation。
- typed payload 反解码：alert_snapshot/metrics/postgres_activity/postgres_lock/postgres_db_log/application_log 进入统一信封；metrics/PG 复用与实时采集共用同形 observation builder，evidence_id 可被回答校验接受。
- 新鲜度落地：`CollectedAt` 贯穿信封与 engine.Evidence；当前状态类证据 5 分钟 TTL 过期不进入复用上下文。无可用证据、payload purge、schema 不支持或权限拒绝导致空集时安全 fallback refresh。
- 诚实边界：`recent_changes` 仍按 W10a 设计不落快照、reuse 轮次不自动重查；resource-only 会话无法从历史证据完整重建资源上下文，模型需要新口径时须显式调用只读工具。未新增 migration（仍为 0091）；main.go 通过 helpers 装配保持 800/800。
- 前置架构修复：`web/src/api/ai.ts` 因 W10c 超 800 行，根因人工确认 API 已拆至 `ai-root-cause.ts`（独立提交 a4e157d）。

## 批次 X1 文档过时修正登记（2026-12-08）

- 本轮为纯文档修正，无代码变更；范围：`ops/README.md`、根 `README.md`、`ops/migration-contract.md`、`ops/cloud-observability-contract.md`、`docs/huawei-ces-sync-backlog.md`、`migrations/README.md`、本文件 §5.3 两行。
- **ops/README.md 契约索引补齐**：ticket/incident/change/approval/knowledge/notification 六模块此前完全未进契约清单与实现对应表（W2-W8 落地后索引未跟进）；逐行翻正 runbook（前端 CRUD/Command Spec/Runbook→Agent 已落地）、execution（独立 Agent/管理 UI/自动介体/Alert 时间线已落地，mTLS/跨介体为评估暂缓）、audit（CSV 1000 分页/哈希链 N3/专用 E2E）、ai（测试连接 W3a/CRUD 审计/向前翻页/根因确认 W10c）、inspection（定时 worker/取消/通知/转执行闭环）、huawei-ces-sync（数据范围/审计生命周期/reaper/命名已修复，增强按 H1-H3 现状）、dashboard（专用 E2E+vitest/degraded 可区分/W6 增强）。
- **根 README.md 模块矩阵补齐**：Asset 行翻正（0074 起 origin=ai_auto/T3 门槛/decay worker/负样本统计已落地，自证偏差表述删除）；Execution 行（前端拒绝操作 2026-12-07 已落地）；Dashboard/Audit 行（专用 E2E 与 vitest）；AI 助手行（向前翻页/降级换键分流）；Inspection 行（N1 AI 双路径/N2 自动介体/W1c 事务合并）；Notification 行（email/slack/加签已落地）；新增 Knowledge/Ticket/Incident/Approval/Change/Todo 六行。云观测现状段翻正四条：巡检定时 worker、证据详情 API/抽屉、独立 agent 程序与管理 UI、Notification 独立上下文。
- **ops/migration-contract.md 登记表补齐 0079-0091**：哈希链/知识库/工单/事件/审批/变更/发布步骤/AI 风险/待办/知识增强/负样本/私网 IP/根因确认共 13 条此前未登记（表止于 0078）；0021 行补注 Notification 已于 0077 落地闭环。
- **ops/cloud-observability-contract.md**：§13 差距说明第 3 条（triggered_by/reaper）补删除线对齐第 2 条格式；§8 审计动作表 asset_sync_batch 行翻正为三独立 action、inspection_run 行补 cancel；§10 e2e-notification 行翻正为已落地；§5.5 增强状态段按 H1（EVS 别名键）/H2（OBS）/H3（NAT/VPCEP/CBR）/3.6a（ELB/CCE）现状重写，保留 SFS/APM 缺口与「未经真实云账号验收」诚实边界。
- **docs/huawei-ces-sync-backlog.md**：增强字段汇总表按 H1-H3 现状重写（EVS/OBS/NAT/VPCEP/CBR 已生效，SFS/APM 保留缺口）；第 1 节后续待办 2（拓扑与资源详情接入巡检证据——3.6d/N7 已落地）与 3（按维度触发巡检——W1a/W1g 已落地）标注完成。
- **本文件 §5.3 两行补标**：Execution Agent/Inspection 转执行行（整体过时，逐项注明落地批次与 mTLS/动态菜单评估暂缓出处）；Asset Sync 数据范围行（2026-12-04 已修复补标）。
- 验证：`git diff --check` 通过；无代码变更故未跑 go test/前端构建。迁移表内容逐条对照 `migrations/*.up.sql` 实际文件核实（表结构、权限种子、无外键与 Go 维护时间戳口径）。

## 批次 X2 工单通知联动登记（2026-12-08）

- ticket 上下文定义 NotificationPort（`notification_port.go`），Notification 实现经装配层适配器接线——方向与 inspection 先例一致，notification 不感知工单业务。
- 事件 v1：创建 `ticket_created`、流转 `ticket_transitioned`、指派 `ticket_assigned`；评论/参与人/关联/编辑不通知（高频低价值，契约 §7 登记边界）。
- **绑定方式决策修正**：计划原拟 `ticket.*` 独立配置段，实施时对齐告警/执行事件既有先例改 `notification.ticket_events_channel_id/template_id`（空=不发送，无独立 enabled 开关——空绑定语义等价）；config.example.yaml 同步补注释。
- **顺带修复真实缺陷**：transition 审计载荷 `from_status` 此前在 `ticket.Status=to` 赋值后读取，from/to 恒相等（审计事实失真）——改变更前捕获；存量审计行不回溯。契约 §7 与验收清单均登记该回归点。
- 测试：`notification_test.go` 7 用例（绑定启用发送/空绑定跳过/无端口跳过/流转 from-to 内容/指派/发送失败不阻断主链路/审计 from_status 准确性）；`go test ./internal/ticket/... ./internal/notification/... ./pkg/config/...` 通过；`python scripts/check_architecture.py` 通过（main.go 保持 800/800 未增长，装配走 helpers）。
- 契约：`ops/ticket-contract.md` §1 缺口移除+§7 新增；`ops/notification-contract.md` 事件目录+配置表补行；验收清单工单节补事件通知检查项。
- 无新增 migration（仍为 0091）、无新增权限码（通知链路复用 notifications 既有权限）。

## 批次 X3 AI 工单处理复盘登记（2026-12-08）

- `POST /api/tickets/:id/ai-postmortem` 落地：复用 W2d 同一 SummaryModelPort（类型 b 模型结构化单发），无新增适配器/权限码/migration。
- 输出 markdown 四段式（事件经过/根因分析/处置过程/改进措施），改进措施限 5 条可执行；输出不落库（与摘要同一易失视图语义）——复盘是否沉淀知识库由人决定，前端「存为知识库草稿」走 knowledge 既有创建链路预填编辑器，符合知识库人工策划原则。
- 输入截断策略：最多最近 30 条评论、单条评论限 300 字符，截断在输入尾部如实标注且审计记 `input_truncated`——不静默丢弃事实。
- 前端复用 ai-assistant `markdownLite` 安全渲染（先转义、无原始 HTML 注入）；预填经 sessionStorage 一次性传递（内容最长约 800 字不宜 URL query），知识库页读取后即清除。
- 测试：`postmortem_test.go` 4 用例（happy path 事实传递+审计不含输出/无模型失败/空输出拒绝/截断标注与条数上限）；`go test ./internal/ticket/...` 通过；`cd web && npm run build`（vue-tsc+vite）通过；架构检查通过（main.go 未触碰）。
- 契约：`ops/ticket-contract.md` API 表+前端入口描述更新；验收清单工单节补 X3 检查项。

## 批次 X4 工单附件本地存储 v1 登记（2026-12-08）

- migration 0092 `ticket_attachment` 元数据表；文件本体本地磁盘（`AttachmentStorage` domain 端口 + infrastructure 本地实现），存储路径 `ticket_id/attachment_id.ext` 不含原始文件名。
- 安全防线：路径逃逸跨平台一致拒绝（绝对路径/开头分隔符/盘符 UNC/`..` 段——Windows 语义下 `/abs` 根相对路径虽不逃逸但语义混淆统一拒绝）；流式限长写入 + `.part` 原子 Rename + 超限半成品清理；下载文件名 RFC 5987 编码。
- 状态机口径：closed 拒绝上传（412）但允许下载（与评论「复盘证据可查阅」一致）；跨工单引用他人附件 ID 一律 404 不泄露存在性。
- 删除权限「uploader 或 write」：路由基线 read + 服务内判定，write 经身份授权链软校验（SkipDataScope 与静态路由同口径），校验异常 fail-closed。
- **设计修正登记**：测试驱动发现两处实现期修正——(1) `apperr.Wrap` 签名误用改为 `Newf`（编译可过但 code 语义错误，静态类型外陷阱）；(2) Windows 下 `filepath.IsAbs("/x")` 为 false 导致平台间行为分叉，加严为跨平台一致拒绝。
- 配置：`ticket.attachment_dir`（默认空=关闭，端点 503 诚实降级；构造失败降级关闭记 Warn 不阻断启动）、`ticket.attachment_max_bytes`（默认 10MB）；config.example.yaml 同步。
- 前端：附件区拆独立组件 `TicketAttachments.vue`（控制详情抽屉规模在 480 行），上传轻量预检 10MB、删除 Modal 确认、下载原生链接（cookie 认证自动携带）。
- 测试：application 8 用例 + storage 6 用例全绿；`go test ./internal/ticket/...` 通过；`cd web && npm run build` 通过；架构检查通过（main.go 保持 800/800，装配走 helpers）。
- 契约：`ops/ticket-contract.md` API 表 + §8 附件存储小节（含单实例/默认关闭/符号链接威胁模型的诚实边界）；migration-contract 与 migrations/README 补 0092。

## 批次 X5 trace server.address 依赖证据登记（2026-12-08，CMDB 可信度 ADR 收官）

- **X5a SigNoz 属性扩展**：`TraceSpan.Attributes` + selectColumns 完整 AttributeKey（type=tag）形态；`IncludeSpanAttributes` 查询开关默认关（常规 trace 浏览不载属性）；fixture 钉住查询形状与行映射；华为 APM 属性查询不支持——扫描自然无命中的静默留空语义（与 APM service 过滤显式失败分层：后台批量链跳过优于逐账号报错），契约如实登记**未经真实实例实测校准**。
- **X5b 扫描链**：方案 A 周期 worker 落地——`asset.trace_scan_enabled` 默认关；observability `TraceScanService`（枚举 traces 账号/属性查询/双非空过滤/扫描批次证据持久化）+ asset `RecordObservedTraceDependency`（serviceName→验证层别名精确解析、IP 字面量→private_ip 唯一命中）+ 装配层类型映射适配器。
- **安全边界单测钉住**：server.address IP 不进证据摘要/审计载荷/日志；hostname 形式 v1 不解析（DNS 时-变性）；跨账号/歧义/stale 一律跳过不猜测。
- **测试驱动发现保真度缺陷并修复**：`fakeResRepo.ListByPrivateIP` 仍按 labels 匹配而真实实现 W9c 起走一等列——fake 失配会导致 scan 链测试假绿；已修正为列语义并注释。
- **X5c 自动判定链**：`trace_server_address` 在 `IsDependencySourceT3` 域模型已登记（W9 前瞻性常量），决策 6 门槛与 decay worker 天然兼容——零额外接线，验证即收官。
- **main.go 行数纪律**：registry 内联调用提取为变量净省 3 行，扫描接线 +2 行，净 -1 行（798/800）。
- 契约：§5.5.10 新增（架构/配置/诚实边界/自动判定联动）；§5.5.7 v1 边界与验收 2.7 注记的「不使用 trace attributes」翻正；ADR 步骤 6 翻正完成——**ADR 迁移步骤表全部收官**；config.example.yaml 补 asset 段（candidate_expiry 此前漏登一并补齐）。

## 批次 X6 进程级指标证据登记（2026-12-08，W10b 实施）

- **实施决策**：官方文档查证后确认两端点形状完整（`ListMetrics` dim 过滤发现 + `ListAgentDimensionInfo` hash 反解），未触发计划降级退出条件；但 dim 过滤逐实例语义/origin_value 格式/时滞一致性三项行为假设**未经真实实例实测**，故 config-gated **默认关闭**（与既有可选能力默认启用相反——未校准能力默认可用违反"未实测前不臆造"纪律）。
- **架构取舍**：发现闭环（凭证+发现+反解）在 observability QueryService 薄暴露；**逐进程序列复用既有 MetricEvidencePort 采集链**——证据持久化/审计/账号数据范围预检零新增代码获得；进程证据与伴随饱和度聚合共享一份模型输入预算，合并后二次裁剪。
- **语义陷阱显式编码**：16 进程上限写入每条观测 `agent_process_cap`（阴性≠无高负载进程）；origin_value 原样呈现不解析（格式未文档化）；未反解降级 hash 标识；top-5 截断保护预算；file 方面首版不采集。
- **RDS 永久边界维持**：托管实例无 agent，非 ECS/缺 instance_id 直接跳过——评估结论的平台边界不变。
- **测试边界诚实登记**：客户端 fixture 钉住文档响应形状；编排测试覆盖逐进程派生/快照独立持久化/上限元数据/topN 截断/非 ECS 跳过；adapter 薄编排未单测（类型安全编译期保证）。
- main.go 799/800（wire 单行调用，adapter 构造入 helpers.go）。

## 批次 X7 测试缺口加固登记（2026-12-08）

- **knowledge E2E 补齐**（e2e-ai-knowledge.ps1）：编辑已生效条目回 draft 且停止注入（随后重新激活恢复流程）；聚合幂等——第二次聚合不得 action=created、同应用 feedback_aggregate 条目不超 1 条。
- **N4 模型侧注入断言落地**：mock `/__debug/last-request` 捕获基建既有——发布含独特标记的知识文档后以含关键字提问（注入是 ILIKE 关键字检索驱动，断言关键字须入问题，否则先天失败——实施中捕获并修正），断言 system prompt 含文档摘要标记。
- **图片链路可行性障碍扫除**：mock chatMessage.Content string→any 兼容多模态数组，joinPrompt 提取 text parts 并以 [image_url] 占位；Register-AiMockProvider 补 vision_enabled=true；E2E 断言带图消息以 content parts（text+image_url）形态到达模型。
- **边界诚实登记**：mock/content 形状改动与 E2E 断言按项目惯例 PSParser 语法校验+登记，活体执行依赖 dev 环境（未在本次会话活体运行）；`Assert-AiAnswerNotDegraded` 对多模态提问的默认场景回答依赖 mock 场景机械，活体执行时若有场景失配需按实调整。

## 批次 X8 活体验收缺陷修复登记（2026-12-08，发布实测反馈驱动）

用户发布 f72e57e 后按活体验收清单实测，反馈 4 类真实缺陷。本批次全部修复并登记系统性发现：

- **ticket 模块哨兵错误翻译层整体缺失（P0 修复）**：`domain.ErrNotFound/ErrInvalidCategory/ErrInvalidTransition/ErrAttachmentNotFound` 等纯哨兵无任何 `MapSentinels` 翻译，**所有**工单 not-found/非法参数路径均 500（不止跨工单附件）。按 alert/asset 惯例实现 `application/errors.go mapError`（变体：已类型化与未识别错误原样透传不被降级），批量应用于 service/attachment/postmortem/summary 四文件全部裸 err 返回点（+40 处）。非法分类 400、不存在 404、非法流转 412（与 e2e-ticket.ps1 既有期望一致）。
- **同型缺口诚实登记（未修）**：incident/change/approval 三模块同样缺翻译层（knowledge 部分覆盖）——同批修复扩大面风险不可控，登记为后续批次候选；e2e-change.ps1/e2e-incident.ps1 使用不存在的 `/api/auth/login` 端点，属独立失修陈旧脚本，非 CSRF 批次破坏。
- **413 链路双点修复**：全局 `server.max_request_body_bytes`（默认 10MB）与附件上限同值——multipart 开销使全局限制**总是先于**附件 cap 触发，且表现形态分两路：(1) ParseMultipartForm 阶段失败被 handler 笼统归 400；(2) 流式读取中段截断经 copyCapped %w 链未识别归 500。现 handler 与 service 双层检测 `*http.MaxBytesError`（+字符串兜底）统一映射 413；中间件 c.Errors 恢复逻辑因 handler 自处理而不再可达，保留无碍。
- **路径逃逸语义对齐契约**：`../../x.log` 此前被 `path.Base` 静默归一化为 `x.log` 仍上传成功（存储本无逃逸——路径由工单/附件 ID 组织不含原始文件名，但契约语义是**拒绝**）。现含 `/` 或 `\` 的文件名一律 400 拒绝。回归测试覆盖正反两向。
- **CSRF 批量适配（22 脚本）**：登录端点双提交校验不可豁免（登录 CSRF 防护语义本身，服务端无法区分脚本与受害者浏览器）。修法：各 Invoke-Api/Invoke-AiApi 在变更方法自动携带**自助铸造**的 cookie+header 一致对（令牌无服务端状态，匹配即过），不依赖会话/预请求。覆盖核查：全部含登录流程的脚本要么自有 helper 已补要么走共享 Invoke-AiApi。
- **PS 编码陷阱（重要教训）**：PS5.1 按 GBK 误读无 BOM 的 UTF-8——中文字节奇偶配对可吃掉结构字符。原文件 Chinese 仅在注释侥幸无碍，插入代码区中文注释后立即破坏解析。**12 个无 BOM 脚本已补 BOM**（BOM 文件 PSParser 全绿）；今后新建/编辑 ps1 必须 utf-8-sig。
- **H1/H2/ELB/CCE 增强"未产出"非缺陷**：EVS/OBS 详情增强与 ELB member/CCE node 采集均仅在 `sync_mode=hybrid` 路径执行（adapter.go 模式分发），ces 模式无产出是设计语义。验收方法论修正：需将接入账号 extra_config `sync_mode` 设为 hybrid 后重新全量同步验证。契约已有登记，验收清单已修正表述。

## 批次 X9 活体验收二轮修复登记（2026-12-08，3de4c22 发布实测反馈驱动）

用户对 X8 修复版再次活体验收，反馈 4 个深层缺陷。本批次全部修复：

- **hybrid 增强必败根因修复（P0）**：`QueryService.EnrichAllResources` 解析出账号快照后未回填 `q.Account`——增强端口签名携带 q 而非 pctx，huawei adapter 硬性要求快照解析凭证/项目/区域，asset 层调用形态（仅 AccountID）下增强确定性失败。修复为一行回填 + 端口级回归测试。此 bug 自 hybrid 切片落地即存在，fixture 测试全部 mock 端口层故未暴露——跨层接缝集成测试缺口教训。
- **multipart 文件名校验死代码（X8 修复不彻底）**：Go multipart 的 `FileHeader.Filename` 已经 filepath.Base 清洗，handler 校验永远看不到分隔符。更深陷阱：`mime.ParseMediaType` 按 RFC 2045 quoted-string 反转义，反斜杠被当转义符吃掉——Windows 风格反斜杠路径被抹平为平名，即使解析原始头也漏检。最终方案：正则**未反转义原始扫描**提取 filename 参数，`attachments_rawfilename_test.go` 钉住正反斜杠/盘符/空格/无引号各形态。
- **知识注入检索分词化（能力缺陷修复）**：N4d 预筛把整句查询当单一 ILIKE 模式——自然语言提问（乃至长告警名）几乎永不命中，注入能力在生产等同死代码。按用户授权决策实施服务端分词：ASCII 词（≥2 字符含连字符）+ CJK 重叠二元组，OR 语义上限 8 词，无有效词回退单模式。诚实边界（无停用词/词权重/语义检索）已在契约 §4.1 登记。脚本侧 N4 提问保留自然语言——分词修复后正是该测的真实路径。
- **CSRF WebSession 重设计（PS 5.1 兼容性）**：X8 的 Headers[Cookie] 方案在 PS 5.1 无效——Invoke-WebRequest 底层 HttpWebRequest 把 Cookie 列为受限头**静默丢弃**（pwsh 7 的 HttpClient 无此限制，用户 pwsh 全绿而 5.1 全红）。重设计为 WebSession + System.Net.Cookie 容器方案（cookie 按请求 URI 宿主关联），本地回显服务器实测 PS 5.1 下 cookie/header 值精确匹配。26 块批量替换 22 脚本，PSParser 全绿。
- **e2e-ai-knowledge.ps1 三处脚本缺陷修复**：编辑步 application_id 改 scope_ref（接口契约）；文档清理 DELETE（路由不存在）改 archived 转移。第三处（N4 取词）经服务端分词修复后无需改脚本。
- **工具链教训登记**：本机 exec 管道/heredoc 会折叠双反斜杠——涉及反斜杠的内容必须经 Python chr(92) 拼接或 raw string，不得依赖 heredoc 保真。

## 批次 X10 活体验收三轮修复登记（2026-12-09，315d669 实测反馈）

- **N4 分词接线缺口修复**：X9 分词只接到 SearchPublishedForInjection，而 AI 注入适配器实际走 SearchPublishedExcerpts（W8b RAG-lite）——预筛仍整句单模式。教训：**同一语义的检索有两个入口时，改造必须追踪到全部生产调用方**。现预筛与打分词项统一 extractInjectionTerms，无有效词回退单模式。
- **EVS 别名 /dev/ 前缀归一化**：EVS API 真实 device 为 /dev/vda 形态，CES disk_name 无前缀——原样拼接键永不匹配（608 条 0 命中实测）。旧 fixture 用无前缀值掩盖真实形态，教训：**fixture 必须用生产真实样本回校**。已补 /dev/sdak 真实形态回归测试。
- **OBS 错误诊断修复**：errors.As 目标为值类型而 SDK 返回 *obs.ObsError——认证语义映射与错误细节全丢，现场仅见笼统 INTERNAL。双修指针/值两态匹配 + obs_status/obs_code/obs_message 脱敏入日志。**残留的 IAM 权限确认属用户环境侧**（obs:bucket:listAllMyBuckets）。
- **ELB routes_to 验收口径澄清**：routes_to/depends_on 是 topology_cloud 查询时派生，不落 asset_resource_relation 表——验收应查 topology API 而非关系表。非缺陷，验收清单口径已修正。
- **CCE 发现缺口登记（环境侧待查）**：SYS.CCE 已在命名空间映射但不在兜底白名单（契约 §8.5 要求证据才能入列）。实测 0 条 cce 而 EVS 标签含 CCE-Cluster-ID——需用户确认账号 CES 资源组 product_names 是否覆盖 SYS.CCE；若不覆盖属数据面配置非代码缺陷，覆盖后 hybrid 增强链（cce_nodes→depends_on 派生）即通路。

## 批次 X11 OBS 错误类型诊断增强 + 三轮验收收官登记（2026-12-09）

- **三轮验收核心收口**：N4 自然语言注入首次通过（分词检索全链路闭环）；EVS 命中 0→496/617（80.4%）；hybrid 增强 enriched=932。H1/H2/ELB 三个历史存量实测翻正。
- **OBS 错误类型诊断**：两轮 obs_* 字段未出现证明错误非 obs.ObsError 形态——error_type（%T）+ error_text（脱敏截断 300 rune）入日志，下轮拿到真实类型后对症映射。
- **CCE 口径决策登记**：实测 CES 对 SYS.CCE 查询成功但 0 行资源（successful_types 含 cce）——非 product_names 覆盖问题。决策：**不盲建 native-only 发现补充**——hybrid 架构语义是增强 CES 已发现类型，native 独立发现是另一张架构切片（发现口径/stale 门控/证据语义全要重设），必须先由用户在 CES 控制台确认该账号资源组是否真有 CCE 监控数据。若 CES 本身无数据，立 native 发现切片须走正式评估而非缺陷修复混入。
- **EVS 剩余 121 条未匹配**：疑似未挂载卷（CES 无 disk_name 维度行属预期）——用户侧抽样即可，非阻塞项。
- **gofmt 历史偏差**：adapter_hybrid.go/ces_process_client_test.go 用户指定下轮单独提交归位，不混功能批次。

## EVS H1 活体验收定案闭环（2026-12-09，七轮验收收官）

- **定案**：596/707 命中（84%）；111 条未命中全量分箱 110 absent + 1 present，present 样本追查后同为残留——磁盘删除/卸载后 CES 保留监控维度而原生已无对应卷。**全部未命中均为数据面残留，EVS 增强链无缺陷闭环。**
- **dev=0/y 假设证伪登记**：device 缺失/反推盘符修复方向经实测不适用，当前双键（格式 A/B）+ /dev/ 归一化已覆盖真实数据，不做补救。
- **遗留口径（设计语义非缺陷）**：SERVER_PRESENT 为服务器粒度判定，无法区分「服务器在但特定盘已删」；X8 批次遗留 active 行因 all_groups 禁用区域级 stale 不自动降级。
- **诊断方法论沉淀**：X12-X15 四轮迭代出「配对分桶+全量聚合计数」模式——固定前 N 采样在稳定遍历顺序下会使关键类别结构性不可见，诊断采样必须分桶或聚合。

## 批次 X18 全量回归修复登记（2026-12-09，30 脚本回归驱动）

- **ai-memory 追问轮注入断链修复（回归唯一真实缺陷）**：W10d 引入的 IntentReuse 路径不重建 data.Alert，MemoryService 签名（alert 名+指标+维度）与关键字退化，追问轮 memory_case 永不注入。修复：injectMemory 按 session.Context.AlertID 经数据范围守卫端口回填（单行读取非证据采集，不违背 reuse 语义）。TestInjectMemoryBackfillsAlertOnReusePath 钉住正反两向。
- **其余 4 失败定性登记（非本计划引入，后续批次候选）**：e2e-ai-rules/evidence/agent-loop 为 12-07/08 引擎 v2 内核与 legacy mock 协议/审计形状漂移；e2e-postgres-history 为已知 Slice 2 application_logs 未实现缺口（脚本预期超前）。
- **回归结论**：21/30 通过，X8–X16 改动零连带回归。

## 批次 1 验收测试缺口补齐登记（2026-12-09，全缺口重估路线图第一批）

- **范围**：验收清单中"未自动化"的测试缺口补齐（用户批准的全量路线图批次 1），为后续对象级数据范围/动态菜单/MFA 等大批次建保护网。引擎 v2 语义对账发现验收清单 9.11 多行是旧文本协议循环的过时描述，已按 §10.16 批次 4.2 语义重写（当时为轮数耗尽直接降级、无跨轮去重、拒绝不耗纠正轮；2026-12-26 步骤 6 已恢复无工具收尾调用）。
- **E6 前端请求层**：新增 `web/src/api/request.spec.ts`（18 测试）——统一响应码 `OK` 判定、401 单次刷新重放、403/503 提示分流、409 特例豁免、`http<T>` 取数形态；扩展 `web/src/api/sse.spec.ts`（12 测试）——`consumeSSE` 事件边界。
- **E5 执行幂等**：`scripts/e2e-execution-agent.ps1` 补终态后重复 result 幂等断言 + 用户侧日志读回脱敏断言（验收 9.5.8/9.5.9 自动化）。
- **E2/E3 记忆与知识**：`e2e-ai-memory.ps1` 钉住质量分数值路径（+1/-2/-2 → -3 ≤ -2 退役）、手动启停幂等（同状态不重复审计）、viewer 403；`e2e-ai-knowledge.ps1` 补聚合幂等（active 不覆盖/非 active 回 draft）、编辑审计、viewer 403。
- **E4 Agent Loop**：`e2e-ai-agent-loop.ps1` 补三类断言——拒绝轮不产生 ai/chat 来源执行任务（9.11.2 执行边界）、单发回答 `loop_rounds=0`（审计口径）、图片多模态链路（mock `/__debug/last-request` 形状断言 + 用户消息落库图片数）。**v2 桥接层无单轮 ≤4 申请硬顶**（仅 system prompt 指令约束）与轮内去重无硬执行，属契约 §10.16.2 实现差距，登记为后续批次候选而非放宽断言。~~差距登记~~ **已于 2026-12-13 关闭（f3a68ee4）**：`engine/loop.go` 硬执行轮内去重与单轮 ≤4 个不同 `tool_code+params` 上限，审计记 `tool_calls_deduped`/`tool_calls_capped`；验收清单 9.11.6/9.11.7 已同步翻正（批次 Z1）。
- **E1 图片前端**：`useChat.spec.ts` 补 5 个图片路径测试（payload 透传/乐观回声/IMAGE_ONLY_PROMPT/空内容不发送/队列串行重发保图）；新增 `ChatMessageImages.spec.ts`（分享页共用渲染组件，容器数+alt 顺序契约）。
- **验证**：vitest 363/363 通过（41 文件）、`go test ./cmd/... ./internal/... ./pkg/...` 全绿、架构基线检查通过、四个 E2E 脚本 PowerShell 语法零错误。E2E 脚本活体验收需 dev 环境（API+Postgres+mock provider）另行执行。

## 批次 2 对象级数据范围过滤实施登记（2026-12-09，路线图第二批）

- **设计决策（用户确认）**：team 范围→归属账号 `owner_team` 派生（`labels.account_id` 直连 + `resource_id` 经 asset_resource 兜底），无归属严格不可见；v1 仅 team/all 生效，department/region/tag/custom 登记为组织维度预留；覆盖面告警列表 + Dashboard 告警派生块。
- **W4 评估过时修正**：原评估称"对象级匹配语义不存在所以无从实现"——实际 `matchSingleDataScope`/`enforceDataScope` 早已存在且资产模块已消费 `ResolveAccessibleOwnerTeams`；真实缺口只是列表/聚合未消费。教训：**暂缓评估文档本身也会过时，解除暂缓前必须重新核对源码**。
- **落地内容**：AlertFilter.OwnerTeams + 持久层双链派生 SQL；AlertService.List 严格过滤（无 team 范围短路空集、解析失败 fail-closed、无端口/无操作者保持接入前行为）；Dashboard 三服务 `scopedStatsReader` 装饰器收窄告警派生查询——**AIFocus TTL 缓存键含范围指纹**（修复跨范围缓存泄露隐患）；执行/变更/事件计数不在本批范围。
- **载体语义张力登记（后续切片候选）**：列表过滤用账号归属派生载体，AI 对象级校验（§10.6.4）用告警自身 labels 载体（team/department/region/tags）——两条链独立 fail-closed 但口径可分歧（账号 owner_team 命中但 labels.team 缺失时列表可见而 AI 分析 403）。已在 ops/alert-contract.md §8.1 与 ops/identity-api-contract.md 运行时边界显式登记，不做"同一隔离能力"混写；统一口径需接入期回填 owner_team 标签或对象校验扩展账号派生，属后续切片评估项。
- **验证**：应用层严格语义单测 6 例 + Dashboard 装饰器/集成单测 7 例全部通过；`scripts/e2e-datascope-alerts.ps1` 新建（DB 幂等种子 team 范围/角色/账号/告警 + API 断言列表收窄、admin 全见、Dashboard 计数收窄），语法零错误，活体验收需 dev 环境执行。
- **覆盖率风险提示**：严格语义下无 `labels.account_id` 且无 `resource_id` 的告警对非 all 用户不可见。dev 库覆盖率统计 SQL（上线前必跑）：`SELECT count(*) FILTER (WHERE labels->>'account_id' <> '') AS with_account, count(*) FILTER (WHERE resource_id <> '') AS with_resource, count(*) AS total FROM alert_alert WHERE status <> 'closed';`——覆盖率过低时需与用户确认接入期回填策略再启用团队范围。
- **剩余切片**：告警详情对象级收窄、执行/变更/事件过滤、§10.6.4 载体统一评估。

- **动态菜单批次（权限码目录化）**：`/system` 聚合页单码映射以落地页 `app:ai.providers:read` 近似——若用户只有 identity/audit 子系统权限而无 providers 读权限，系统设置入口隐藏。后续可升级为"任一子系统权限"多码语义（`permissionAny: string[]`）。`/executions/resources` 映射 manage 而非 read 权限——只读浏览 agent 的运维角色会看到入口缺失，如有实际诉求再加 `app:executions:agents:read` 分层。

- **网关级限流批次（批次 5）**：IP 白名单核对时发现**已完整落地**（`pkg/auth/ip_allowlist.go` + handler 六入口 + cmd 装配），文档过时已修正——真实缺口仅网关限流。已实现：`pkg/transport/http/middleware/rate_limit.go` per-IP 固定窗口（Incr+Expire 与登录限流同构），仅 `/api` 组生效探针豁免，Redis 故障 fail-open（防护设施不拖垮业务面）。已知边界：① 固定窗口在窗口边界有 2x 突发容忍（与登录限流一致，如需精确可升滑动窗口）；② per-IP 维度在 NAT/办公网出口后多用户共享配额——如有真实投诉再评估 per-user 已认证维度；③ 熔断组件仍未落地（ provider 层有超时/降级，入口侧熔断暂无需求驱动）。

- **指标导出批次（批次 6）**：`/metrics` 根路径公开（决策：内网抓取无敏感数据）；HTTP RED 用 `c.FullPath()` 路由模板防基数爆炸（测试钉扎）。**已知边界**：~~① 流式 chat 路径（`streamOnce`）的 AI 调用计量未覆盖~~（**已关闭，批次 Z5**：streamOnce/nativeStreamOnce 与 doChatRequest 同口径按 HTTP 尝试计量 success/failed，客户端中断/父级取消新增 `aborted` 分类不污染 provider 失败率，流终止帧 usage 拆分 prompt/completion 上报）；② token 维度覆盖不全——非流式路径 usage 在 callModel 层解析，批次 6 已接线 total 标签但 prompt/completion 拆分缺失（doChatRequest 经 ReportAICall 恒报 0）；~~全量接入为后续切片~~（**拆分已关闭，批次 G7**：usage 携带 prompt/completion 时按拆分标签上报与流式同口径，仅 total 时回退 total 标签无双计；测试三态钉住——全量拆分/仅 total 回退/无 usage 不计数）；③ 任务取消态（confirm 拒绝）不经 `notifyExecutionFinished` 不计数——语义上成功/失败才是执行结果核心；④ 队列堆积（无独立队列中间层）与缓存命中率（缓存散落各适配器）无采集面，需先建统一缓存抽象。

- **批次 7a（Prometheus 指标复核）**：文档标注"fake scaffold"已过时——adapter/client/promql/endpoint 四层真实实现齐备（Vault 凭证解析→真实 query_range/rules HTTP），fake 仅未配置凭证账号的显式兜底（语义与 signoz 一致，数据带标签可识别）。测试全绿，无需补建。**结论：7a 仅需文档修正，无代码缺口**。剩余真实缺口：7b Zabbix ingest、7c Loki、7d ES、7e SigNoz 指标。

- **批次 7b（Zabbix webhook 接入）**：`/ingest/zabbix/:source_id` 推送形态落地（用户决策：webhook 优于 API 拉取——成本低、实时性好；Zabbix 4.4+ 原生 webhook media type）。复用 ingest 归一化/幂等/鉴权全链路，解析器兼容字段别名+数字严重度+Zabbix 日期格式。已知边界：恢复闭环依赖同一 event_id；API 拉取（problem.get 游标+CES 基建复用）登记为后续候选。

- **批次 7c（Loki 日志适配器）**：全链路新增 provider 类型（此前根本不存在 `loki` 类型）——integration domain 类型/能力矩阵/材料校验、`/ready` 真实探测 checker、observability loki 包（endpoint Vault 解析 + LogQL client + fake 兜底 adapter）、registry 4 参签名扩展、前端表单（ak_sk 动态标签切换 basic auth 语义 + org_id 可选）。**设计决策**：ak_sk 复用为 basic auth 用户名/密码（代理前置部署通行形态，契约登记）；resource_id 走行过滤而非标签假设（Loki 标签体系无标准）；宽选择器性能边界已登记。AI 日志证据采集器按账号遍历自动受益，无需额外交互。

- **批次 7d（Elasticsearch 日志适配器）**：复刻 7c 范式全链路接入。**ES 特有决策**：① token 双键（api_key→原生 ApiKey 头优先，api_token/access_token→Bearer）；② keyword 用 match_phrase 不用 query_string——操作符不解析天然注入免疫（测试钉扎）；③ ECS 双形态解析（点号键 vs 嵌套对象，filebeat/logstash 输出差异）；④ index 默认 logs-* 避免全集群误扫；⑤ service 用 multi_match 三字段折中 text/keyword 类型不确定性。边界登记：message 字段假设、深分页不支持、托管 serverless probe 差异。测试过程发现两处纯断言错误（JSON 转义比较/硬编码 epoch）——实现正确，断言已修正为语义化比较。

- **批次 7e（SigNoz 指标复核）**：与 7a 同型——**无代码缺口，纯文档修正**。原计划假定的"SigNoz 指标 fake scaffold"已过时：client builder query_range v3 查询、adapter 端点接线、2 例专项测试（查询构建/默认与校验）于 2026-12-04 已落地且全绿。产出：契约补 signoz metrics 映射细则脚注（aggregator 四值/键序确定性/step 对齐/未实测如实登记）、架构文档 §354/§628 两处过时标注修正。

- **批次 8（自动回滚编排）**：三项用户决策（步骤级逆序/纯手动+CONFIRM/扩任务状态机）。**关键实现决策**：① RollbackTransactor 接口隔离+类型断言装配，不污染 TaskRepository 精益接口；② 放弃回滚事务删除 pending 回滚步骤（从未执行无证据损失，审计行保留全轨迹）——可重新发起；③ spec 校验失败 fail-closed 整体拒绝（修复后重发），而非降级 advisory——宁可阻断也不让用户误以为部分覆盖；④ firstStart 误判修复（rollback_running 本身即运行态）；⑤ FindDispatchableTask 状态集扩展是调度链关键——漏掉则回滚任务永远租不出去。测试捕获真实 bug：advisory 跳过步骤计入物化序号（step_order 空洞）。边界登记：回滚参数字面 JSON 不引用正向输出、rollback_failed 人工介入终态、一次性回滚、非 agent 不支持、alert 时间线复用 execution_finished 二次事件（failed→rolled_back 真实叙事）、正向 confirm 确认人不被回滚确认覆盖（审计行为准）。
- **批次 9（cloud_run_command 华为 COC 平台直连）**：三项用户决策（平台直连 worker/仅华为云 v1/medium 绑账号+实例参数指定）。**关键实现决策**：① 依赖的 huaweicloud-sdk-go-v3 v0.1.201 已内置 services/coc/v1——官方 SDK 签名免手写；② 跨上下文纪律：execution 不 import observability infrastructure，凭据链（integration repo+vault）与错误映射在 cloudrun 包独立实现同语义版；③ **无 lease 设计**——dispatch 恒 pending+"任务无 running 步骤"为防重提负载不变量，崩溃窗口退化为重提（与 agent 重派同属已登记重复执行语义）；相比 lease 方案免去了 leased 卡死自愈逻辑；④ 编排复用提取——settleStepResult/selectExecutableStep/countPhaseRemaining 从 agent 路径提取共享，钩子链（finish hook 指标/inspection 回写/alert 时间线）天然覆盖 adapter 路径，回滚相位兼容零成本；⑤ COC 实例级无退出码字段——FINISHED 即成功语义钉扎端口契约；⑥ 提交失败重试记账于步骤 output.vendor_execution.attempts，3 次耗尽 fail-fast。模式派生 ExecutionModeForMedium 是创建链关键接线——漏掉则 adapter 任务永不被 worker 拾取且 agent 查询 mode 过滤互不干扰。边界登记：UniAgent 前提、孤儿执行崩溃窗口、增量日志不支持（SSE 恒空）、脚本不主动清理按步骤哈希幂等、华为侧审计一致性人工核验、**未经真实华为云实例实测**（httptest 钉扎语义）。main.go 行数预算：两 worker 装配/启动合并提取 helpers（790/616）。

## 长事务诊断证据完备性复核登记（2026-12-11）

- **触发**：生产告警 `al176481505099249ZEMRLZ3`（`aurora_prd_postgresql_0001`，2026-12-09）分析只能确认空闲长事务分类，缺失 `postgres_lock`/`application_logs`。逐项核对源码后确认主要成因在平台自身。
- **复核时确认的缺陷/缺口（P0-1/P0-2 前）**：场景包把 `blocked_process_id="[]"` 判为锁等待（误报 `postgres_lock`）；会话拉取上限 300 且 32KB 预算下串行淘汰 Top SQL/等待事件并按事务时长截尾，丢失早期轮次与 pid 最早采样；数据库日志每侧 50 条且不按 pid 关联；应用日志不使用 `Keyword`、未配置 LTS 仍计查询失败；IP 精确匹配只喂依赖候选；trace/应用指标/变更/周期画像有能力但长事务诊断不调用；CCE 无 Pod 级观测（`cce_nodes.go` 注释“需 kubeconfig”与华为 API 网关 + IAM 身份调用 K8s API 的能力不符）。
- **设计产出**：新增 `docs/ai-diagnosis-evidence-completeness.md`（判断链 L0–L10、身份锚点改为工作负载、三闭环、前置条件 E1–E21、切片 P0-1~P2-3、回放验收）；`docs/adr-cmdb-trust-provenance.md` 新增决策 7 与迁移步骤 7–9；`docs/AI证据驱动诊断设计.md` §0 登记偏离 6/7。
- **同步登记的文档**：`ops/ai-contract.md` §10.21 与应用日志节、`ops/cloud-observability-contract.md` LTS 脚注/§5.5.8.1/§5.5.10、`ops/huawei-ces-sync-contract.md` 同步模式、`internal/ai/README.md` §12、`internal/observability/README.md`、`docs/acceptance-checklist.md` §9.30、`docs/AI运维平台技术架构设计.md` §4.7.5、`docs/adr-ai-diagnosis-engine-v2.md` 决策 3/待决策、Slice 3/4/5 设计复核块、`docs/ai-quality-evaluation.md`、`docs/demo-flow.md` 8I.2、`docs/cloud-observability-agent-roadmap.md`。
- **顺带修正的过时表述**：架构文档“变更查询未实现/LTS 未实现”、observability README“华为真实日志/链路未实现、SigNoz/Prometheus 为 fake”、roadmap“真实华为账号 logs/traces 返回 unsupported”、AI README“未实现告警触发主动采集”、Slice 3“§12 演进项 1–4 仍未实现”。
- **实施回写（2026-12-11）**：P0-1 阻塞 PID 统一解析与 P0-2 会话生命周期 v2 已落地：Top SQL/等待事件独立快照、轮次均衡裁剪、默认 2000 可配置拉取上限、实例 `time_zone` 规范化/降级 limitation、告警触发采集同步冻结指标证据用于轮次推导；会话复用读路会把独立快照重新挂回 activity。合成回放 `pg-long-tx-lifecycle-v2-001` 已纳入基线，生产 E1/E3 导出仍缺，不能视为完成真实案例验收。
- **状态**：P0-1/P0-2 代码与契约已同步；P0-3 起按设计 §12 切片逐个接入，前置资料按“均可提供”假设，实测后回写设计。
- **P0-3 实施回写（2026-12-11）**：错误/慢日志每侧按 `ai.postgres_db_log_row_limit`（默认 1000、页大小 100）分页拉取，中途失败/超时保留已拉分页并标记 `truncated`；错误日志条目新增宽容解析的 `pid`，`content_summary` 剥离 log_line_prefix（避免 `user@db`/客户端地址进入证据）；定稿阶段按生命周期 Top 10 pid 派生 `session_end_events`，诊断事实 `postgres_session_end`，coverage v1 新增可选项 `session_end`（缺失原因区分日志不可用/`error_log_pid_unparsed`/窗口内无结束日志）；回放新增 `pg-long-tx-session-end-001`。**未经真实 RDS 错误日志样本校准**，E2/E10 到位后回写。
- **P0-4 实施回写（2026-12-11）**：新增场景包确定性派生（`pglongtx/derived_facts.go`）：事务内首条语句判断、idle 起点、轮次摘要事实，同时开启簇/时长上限平台推断（仅已形成分类时追加）；coverage 升级为 `postgres.long_transaction.v2`（`application_cause_required` 组、`application_cause` 汇总、非 ok 项 `gap_code`，闭集 `internal/ai/evidence/gap_codes.go`）；`client_workload_resolution`/`call_chain_trace` 在 P1 前如实标缺；前端 `AnswerEvidenceGaps` 展示缺口码；回放新增 `pg-long-tx-timeline-001`，既有 PG 用例提示词增长（新增事实/覆盖项）已核对。
- **P0-5 实施回写（2026-12-11）**：应用日志证据按 Top 会话时间锚点（±120s 窗口、合并裁剪、单后端 ≤24 次查询）+ 最低级别 `WARN` + 场景关键字白名单（`pglongtx.ApplicationLogSearchHints()`，经 `PostgresEvidenceQuery.app_log_hints` 传入采集器，保持采集器场景无关）检索，`LogQuery.MinSeverity` 内部字段下推 SigNoz 并本地兜底；华为 ak_sk 账号未配置 LTS 两 ID 时查询前跳过并记 `lts_not_configured`（D5/D6 关闭）；无提示的旧调用行为不变。SigNoz `severity_text IN` 过滤键形态未经真实实例校准。
- **P1-1 实施回写（2026-12-11）**：`mapCCECluster` 写入 CCE 集群网络 labels（`cce_category/container_network_mode/container_cidrs/eni_subnet_ids/eni_subnet_cidrs`，取自 ListClusters 已有 spec，无额外 API 调用）；新增纯函数 `evidence.ClassifyClientIP`（Pod/节点/ECS/unknown，隧道网络节点级 `overlay_snat_node_only`，多集群网段重叠 ambiguous）、`evidence.ClusterNetworkFromLabels`、`ClusterNetworkPort` 与 asset 适配器（读云同步集群资源，不调云 API）、`SessionResourceIPMatch` 增 `CloudResourceID/Type`。旧同步数据需重新同步才有网络 labels。未接入诊断主链路（P1-2 的解析器与证据消费）；未经真实 CCE 集群校准（E6/E7）。
- **P1-2a 实施回写（2026-12-11，清单部分）**：迁移 `0099_asset_pod_ip_version`（Pod IP 时间版本，部分唯一索引保证每 Pod 单开放版本）；asset 域 `ReconcilePodVersions` 纯函数（IP 变化开新版本、消失关闭、hostNetwork/完成态/无 IP Pod 不建版本）+ GORM 仓储（行锁事务、批量 touch、`FindByIPAt`/`LatestObservedAt`/`PurgeBefore`）；华为 `CCEKubeClient`（AK/SK 签名只读 pods/replicasets，分页，ownerReferences 上溯 Deployment，强制 https+华为云域名，403→`ErrCCEKubeForbidden`；查询参数必须以 `reflect.Value` 传入 SDK 否则静默丢失）；`PodInventoryService/Worker`（`asset.pod_inventory_*` 门控默认关闭；拉取失败不关闭版本）；cmd 装配适配器；订正 `cce_nodes.go` “需 kubeconfig” 注释（D8）。- **P1-2b 实施回写（2026-12-11，解析与证据部分）**：`workload_resolution` 独立证据（`ai.workload_resolution.v1`，每 pid 一条，完整 IP 不落库，底层错误不入 payload）；`WorkloadResolverAdapter` 顺序为集群网段分类→Pod IP 时间版本（±90s，歧义不归属）→CCE 节点→ECS→未解析，hybrid 就绪探测输出 `sync_mode_ces_no_private_ip`；采集器在会话映射后解析 Top 10 pid；覆盖度 `client_workload_resolution` 改由真实证据驱动（仅工作负载级才 ok）；pglongtx 新增 `postgres_client_workload` 事实；独立快照全链路接入（finalizer/anchor/信封/复用重组/reader/prompt/replay）；回放新增 `pg-long-tx-workload-001`。
**仓储 SQL 在本机无 PostgreSQL 时测试被跳过（部分唯一索引/`GREATEST`/行锁未在真实库验证）；网关 endpoint 与 AK/SK 签名未经真实集群验证（E8）。**

## 批次 Y1 问题点修复登记（2026-12-12，文档驱动完成度复核第一轮）

- **触发**：用户文档更新后的完成度复核（文档×源码双向核对），确认的缺陷级问题点按"先修问题点再推主线"决策修复，主线 P1-5 随后展开。
- **Y1-1 incident/change/approval 哨兵错误翻译层（关闭 X8 同型缺口登记）**：三模块 application 层此前无 `mapError`，not-found/非法参数/非法流转一律穿透为 500。参照 ticket X8 先例每模块新建 `application/errors.go`（ErrNotFound→404、ErrInvalidTransition/ErrAlreadyDecided→412、ErrNotCurrentApprover→403、参数类哨兵→400，已类型化与未识别错误原样透传），service 层 61 处裸 err 返回点全部接线（含直接 repo 返回）；校验语义核实闭环——change/approval 创建更新路径的 `Validate()` 非哨兵错误（`errors.New` 字面量）在调用点直接 `apperr.Wrap` 为 INVALID_ARGUMENT，incident `Validate()` 仅返回哨兵，无穿透路径。每模块补翻译层单测。三份契约（ops/incident|change|approval-contract.md）登记错误语义。全量 `go test ./cmd/... ./internal/... ./pkg/...` 无失败；`check_architecture.py` 通过。
- **Y1-2 e2e-change/e2e-incident 修复重写（关闭 X8 失修脚本登记）**：两脚本自创建起使用不存在的 `/api/auth/login` 且无 CSRF 适配，从未可运行。按 e2e-ticket.ps1 模式重写（Invoke-Api + WebSession CSRF 容器、登录改 `/api/identity/login`、统一封套 code/data），新增 PS 5.1 兼容 `Invoke-ApiExpectError`（不用 SkipHttpErrorCheck），负向用例升级为精确状态码断言并补 Y1-1 回归断言（不存在资源 404、非法流转/冻结 412）。PSParser 语法零错误；**活体执行留 dev 验收**（本机无 Docker/PG，未实测）。
- **Y1-3 文档过时修正**：① `cloud-observability-agent-roadmap.md` 阶段 4/5 翻正——定时巡检 Worker（scheduler.go cron at-most-once）与 AIAnalyzer 双路径、notification 上下文全链路（通道/模板/重试 worker/webhook/企微/钉钉/邮件 sender）、Execution 终态回写 Recommendation（InspectionResultWriter 端口）均早已落地仍标"未落地"；② `w4-design-gated-evaluation.md` 补"解除登记：CMDB 演进四项"（W9/X5 收官：service_identity_automation 窗口化降级、trace_scan_worker X5、candidate_expiry_worker、resolution_negative），原暂缓判定的重估触发条件已满足且超额完成至 ADR 步骤 6；③ 迁移基线声称修正：`release-checklist.md` 0073→0100、`demo-flow.md` 0065→0100、`deployments/README.demo.md` 0067→0100（demo-flow "另需 migration 0060" 为最低版本要求非过时声称，保留）。
- **复核中确认但本轮不修的登记**（用户决策范围外）：e2e-ai-rules/e2e-ai-evidence/e2e-ai-agent-loop 引擎 v2 漂移失败（X18 登记）；gofmt 版本漂移全库 59 个 LF 文件格式差异（非 CI 强制项，fmt-check 仅 Makefile 便利目标）；P1-6 起主线切片按范围决策后述。

## 批次 Y2 证据完备性 P1-5 实施登记（2026-12，文档驱动完成度复核第二轮）

- **触发**：Y1 问题点修复完成后按"先修问题点再推主线"决策推进主线切片 P1-5（证据计划 v2 缺口→工具映射、参数溯源、循环内补查工具、确定性取证链预算），design `docs/ai-diagnosis-evidence-completeness.md` §7.1/§7.2。
- **Y2a 证据计划 v2 与缺口→工具映射**：覆盖度项新增 `gap_tool` 字段（pglongtx 场景声明六项映射，`recent_changes` 覆盖项补齐 D9 语义——声明后 PG 诊断真实开始采集变更证据）；缺口码沿用 `internal/ai/evidence/gap_codes.go` 闭集。回放 8/8 无回归。
- **Y2b 参数溯源校验框架（验收 9.30.8 核心）**：桥接层先于执行校验——`evidence_id` 必须指向本会话证据且类型匹配；pid 必须出现在引用 postgres_activity 证据；时间锚点必须落在证据时间场 ±90s 容差内；工作负载必须来自 workload_resolution 证据；关键字仅限场景白名单；`db_log.query` 单侧窗口 ≤600s。编造证据/证据外参数一律拒绝写审计且不触发数据面调用。15 项单测覆盖接受/拒绝路径。
- **Y2c 六个定点补查只读工具 + migration 0101**：`postgres.session.lifecycle`/`postgres.db_log.query`/`workload.resolve`（RDS 侧）与 `trace.query`/`logs.query`/`changes.query`（应用侧）登记入循环注册表。应用层新增 `PostgresTargetedQueryPort` 窄端口——与全量确定性链同一账号解析/数据范围授权/降级语义，但只执行工具语义所需最小拉取（Collect 提取 `collectWithScope`/`prepareRDSAccess` 共享前导，行为不变重构；activity-only 跳过日志/调用链子链）。`workload.resolve` 服务端重拉会话内存匹配完整 IP（绝不落库），严格按溯源 pid 集合。工具结果独立定稿落库（fail-closed），关联/审计由既有收尾链路承担，覆盖度随信封次轮重估。migration 0101 种子六个 read_only 工具权限绑定 admin。测试：基础设施 6 项 + 执行器 8 项。
- **Y2d 取证链预算与收尾**：`ai.evidence_chain_timeout_s`（默认 90s）约束第 0 轮确定性取证链总耗时——超时按采集器既有 ctx 取消语义如实降级 limitation，审计/观测追加在父 ctx 不丢失，不侵蚀 Agent Loop 的 `turn_budget_s`；3 项单测（截止传递/默认值/到期不阻塞）。契约同步：`ops/ai-contract.md` 新增 §10.28（六工具溯源约束表/执行语义/链预算/显式推迟项）并更新工具白名单与状态枚举（9→15）；验收 9.30.8 扩展为完整细则；回放新增 `pg-long-tx-requery-001` 引擎级合成补查用例（循环机械与证据引用验证，溯源语义由应用层单测覆盖——如实分层），回放 9/9 无基线回归；迁移基线引用 0100→0101（release-checklist/demo-flow/README.demo）；设计文档 §12 P1-5 行与 §14 预算风险行更新落地状态。
- **显式推迟与边界（如实登记）**：`app.metrics.query`/`rds.parameters.query` 数据面未建，推迟 P1-6——覆盖度缺口如实保留不以自由参数工具冒充；`scripts/e2e-ai-rules/evidence/agent-loop` 引擎 v2 漂移失修（X18）修复属后续批次，非 P1-5 验证路径；真实 RDS/SigNoz/CCE 样本与 E 系列外部前置仍未验证（同 P0~P1-4 既有口径）；live E2E 留 dev 验收。
- **验证**：`go test ./cmd/... ./internal/... ./pkg/...` 全绿；回放 9/9 `baseline compare: no regression`；`python scripts/check_architecture.py` 通过（6 个既有例外不变）。

## 批次 Z5 小项补全实施登记（2026-12-13）

- **W10c chat 根因确认面板**：复核发现实现早已落地（89ecb3f7，在 HEAD 祖先链）——会话级挂载、`session.context.alert_id` 驱动、快照预取最新带诊断 assistant 消息；本批补做欠账：模板缩进修正、ai-contract §10.25.0 前端挂载段补登记、本文件 W10c 节"chat 未挂面板"过时声明翻正。无新代码逻辑变更。
- **流式 chat AI 调用计量**（批次 6 边界①关闭）：streamOnce/nativeStreamOnce 命名返回值+defer 计量，与 doChatRequest 同口径按 HTTP 尝试计数（重试各计一次）；**新增 `aborted` 结果分类**——客户端关闭流/父级取消不归入 provider 失败（流式路径用户中断是常态，混入 failed 会污染告警口径）；流终止帧 usage 拆分 prompt/completion 上报 `aiops_ai_tokens_total`（两协议解析器同步扩展）。测试 5 例：成功+usage token 上报、失败按尝试计数、emit 中断分类 aborted 不污染 failed、父级取消分类 aborted、native 流式计量。计数断言经 DefaultGatherer 实现零新依赖（避免 go.mod 扰动）。边界②拆分缺口由批次 G7 关闭（见批次 6 登记行修订）。
- **知识库实体关联编辑**（W8c 留待关闭）：编辑抽屉实体行式编辑器（类型闭集下拉 alert/service/application/incident/ticket 与后端 domain 校验一致、ID 手填+帮助文案、行增删）；纯逻辑抽 `entityEditor.ts`（normalizeEntityRows 剔除空行/rowsFromDocument 防御 null）附 vitest 4 例。后端零改动——API 自始支持 entities 全量替换。
- **e2e-knowledge.ps1 扩展**（W8c 留待关闭）：新增四段——分类创建+列表回读、反馈计数累加（published 约束链路内）、实体更新回读精确匹配、非法实体类型拒绝。静态校验通过；live 执行留 dev 验收。
- **e2e-postgres-history 对齐审查**（Z5 评估项）：逐项比对脚本断言与 P0-5/Z3 后现状——全部断言针对既有项（application_logs/postgres_db_logs 可选级、idle confirmed/lock_wait suspected 分类语义、db_log 回放），Z3 新增的 `postgres_held_locks` 可选项是纯增量不影响包含式断言；**结论：脚本语义仍然对齐，无需修改**；live 执行留 dev。
- **验证**：`go test ./internal/ai/toolgateway/` 全绿（含 5 新例）；vue-tsc 零错误；vitest 知识库 4 例通过；架构检查通过。

## 批次 Z4 数据范围切片实施登记（2026-12-13）

- **范围**：批次 2 数据范围落地的三个后续切片——Z4a 告警详情对象级收窄、Z4b 执行过滤+Dashboard 计数、Z4c §10.6.4 载体分歧评估结论。
- **Z4a 告警详情收窄**：`GET /api/alerts/:alert_id` 在静态 RBAC 上叠加与列表完全相同的 owner_team 派生链对象级判定（`VisibleInOwnerTeams` 持久化方法与列表过滤共用同一 SQL 片段）；**404 先于 403**（与证据详情先例一致的语义分离）；无归属告警对非 all 用户不可见；解析器错误 fail-closed；无操作者/无端口保持接入前行为。应用层 7 个专项单测+HTTP 2 个测试全绿；alert-contract §8.2 与验收清单 1.2.9 已同步。
- **Z4b 执行过滤全链**：执行可见性 = **本人创建 OR（source_type=alert 且来源告警在 owner_team 派生链内）**——列表/详情/计数同一谓词（`applyTaskScopePredicate` 单点实现，`VisibleForUser` 复用）。创建者腿与团队归属无关（strict-empty 用户仍见本人任务，与告警严格空集语义有意的差异）；manual/ai_conversation/inspection 来源无归属载体，team 用户看不到他人创建的非告警来源任务（协作面收窄为有意决策，跨人协作面登记为后续切片）。范围职责抽取为 `task_service_scope.go`（原 task_service.go 达 808 行超硬上限）。应用层 10 个专项单测+HTTP 3 个测试全绿；execution-contract §2/§5.2 已登记。
- **Z4b Dashboard 计数**：scopedStatsReader 扩展 CountTasks/ListTasks 收窄（summary 与 ai-focus 自动继承）；**缓存键修复为 userID+teams 联合指纹**——创建者腿使同 team 不同用户可见集不同，原 team 指纹共享缓存会泄露（批次 2 防泄露口径的必然收紧）；资产/Runbook/变更/事件不过滤的协作对象设计决策写入 dashboard-contract §3.7（批次 2 告警收窄此前未登记契约的漂移一并修复）。
- **Z4c 载体分歧评估**（ai-contract §10.6.4.1）：labels 链（AI 路径多维属性匹配）与账号派生链（列表/详情/执行归属判定）并存合理性登记；labels 载体安全性方向性评估——推送方只能放大自己告警的可见性（噪音注入），无法放大对他人告警的读取，机密性方向不受影响；收敛候选（归属确认后 owner_team 回填 labels.team）登记为后续评估不在本批次实施；写动作收窄应复用账号派生链而非 labels 链的结论登记。
- **边界诚实登记**：告警状态流转与执行写动作仍只有静态 RBAC——写响应携对象字段意味着 team 用户可能经写动作间接读取范围外对象；对象级写收窄为已登记后续切片（alert-contract §8.1、execution-contract §2 均如实登记）。
- **验证**：`go test ./internal/execution/... ./internal/dashboard/... ./internal/alert/...` 全绿；全量后端测试与架构检查通过；**live PostgreSQL 谓词行为验证留 dev**（本地无数据库环境，SQL 与已验证的 alert 谓词逐字同构为当前正确性依据）。

## 批次 Z3 数据库只读直连证据实施登记（2026-12-13，P2-2 落地）

- **范围**：证据完备性 design §6.4/§11——告警触发只读直连采集（持有锁/xid/pg_stat_statements）。迁移 0105 `asset_db_direct_credential` + 凭据登记管理 API + pgx 固定模板采集器 + 告警触发链独立作业 + 诊断回流。安全敏感能力，`ai.postgres_direct_enabled` 默认关闭。
- **凭据登记（asset 上下文）**：`(integration_account_id, instance_id)` 唯一 upsert 幂等；口令 AES-GCM 加密复用 Integration CredentialVault 密钥环（明文只在内存短暂存在）；API 响应只回 `has_credential`——连掩码都不回（掩码是口令派生信息，登记时不存）；省略 password 更新保留原口令（ON CONFLICT 不引用 excluded 密文列）；连通测试走 dbprobe（内核级只读事务 + 角色超标属性告警 ok_with_warnings），测试失败是业务结果 API 仍 200；四类写操作全审计且载荷只含坐标元数据。v1 无前端登记界面（API/运维通道），如实登记。
- **采集器安全姿态**（`internal/ai/infrastructure/postgresdirect`）：三个版本化固定模板（held_locks.v1/xact_xid.v1/pg_stat_statements_by_user.v1）——模型与用户不可指定 SQL，采集输入只有连接坐标；`pgx.ReadOnly` 内核级只读 + 会话 statement_timeout 8s/lock_timeout 2s backstop + 连接 5s/总预算 15s；模板 LIMIT+扫描双层行数封顶 200；按需连接即用即关不驻留池；三模板共享同一只读事务（现场一致性优先）。脱敏：账号/库名 sha256 截断哈希 u:/d: 前缀（与 postgres_history 同口径），对象名白名单形态（标识符≤96 字符）原样保留异常形态 obj: 哈希掩码，SQL 文本与 queryid 不进证据（模板 SELECT 列表即不含）。错误分类码化（timeout/auth_failed/readonly_violation/privilege_or_feature/query_failed）——底层错误文案不出采集器。
- **频率闸门**：`asset_db_direct_credential.last_collected_at` 单条 UPDATE 原子 check-and-set（WHERE 内置 cutoff），凭据粒度而非告警粒度——同实例多告警共享同一频率预算；闸门查询失败 fail-closed 不放行；默认 10 分钟，`postgres_direct_min_interval_s` 硬下限 60s 只允许放宽。
- **触发边界**：仅告警触发取证链（evidence_collect worker `postgres_direct.v1` collector，与 activity 作业同批独立入队）；交互式/Agent Loop/手动触发无直连能力。诊断侧只读已落库证据：chat/analyze 按实例坐标取最新一条走 `LoadEvidenceForInternalReuse` 账号级数据范围校验，范围拒绝/payload 损坏 fail-closed 降级为空视图。
- **降级语义**：未登记凭据 skipped+`db_direct_credential_not_configured`（limitation 不进 collection_errors 噪声）→ 覆盖度缺口码 `db_direct_credential_missing`（闭集第 32 码 + 整改映射 dba/p2/config）；pg_stat_statements 扩展缺席识别 undefined_table/column/feature_not_supported 如实降级 `pg_stat_statements_not_enabled`；功能关闭覆盖度如实 optional_missing。
- **实现偏差登记**：迁移注释原写"API 响应只回 has_credential/掩码"，实现收紧为掩码也不回（登记语义更强），注释已同步修正；prober 未实现版本检查——`unsupported_version` 状态码作为死代码移除，PG14 以下 statements 模板经特征缺席在采集时如实降级（契约口径一致）。
- **验证**：`go test ./cmd/... ./internal/... ./pkg/...` 全绿；新增单测——采集编排 10 例 + 定稿 5 例 + 采集器 10 例（模板只读词边界闭集/脱敏/错误分类/连接串编码）+ 凭据服务 10 例 + handler 4 例 + 回流 loader 6 例 + 触发链集成 5 例；覆盖度 profile 测试扩为 16 项含 postgres_held_locks 可选项断言；`python scripts/check_architecture.py` 通过（维持 6 个既有例外，main.go 未再增长——装配抽 `wire_direct.go`）。真实 RDS 实测校准（E9/E21 外部前置）留 dev，验收 9.32.1–9.32.9 已登记。
- **文档同步**：ops/ai-contract.md §10.31（威胁模型与安全不变量表 + 触发边界 + 管理 API + 降级语义 + 登记边界）；ops/cloud-observability-contract.md 证据族段落登记 `postgres_held_locks`；ops/migration-contract.md 0105 行；migrations/README；验收清单 §9.32；design 切片表 P2-2 翻正 + 状态行推进到 P2-2；基线 0104→0105（demo-flow/release-checklist/README.demo）。
- **后续候选**：真实 dev 环境 RDS 联调（凭据登记→连通测试→告警触发→证据回流全链）；PG14 以下版本兼容实测；前端登记界面评估（当前 API 通道）；`last_collected_at` 闸门与多实例部署的时钟偏移敏感性评估（单实例 UPDATE 原子性已保证，时钟偏移只影响频率口径不影响安全性）。

## 批次 Z2 证据缺口治理实施登记（2026-12-13，P2-1 闭环 C 落地）

- **范围**：证据完备性 design §9 闭环 C——缺口聚合视图 + 周期探测 + 整改清单。迁移 0104 `ai_gap_probe_result`（probe_type/target_key 唯一 upsert 保界，v1 不留探测历史）+ 权限种子 `app:ai:evidence-gaps:read` 仅绑 admin。
- **聚合视图**：`GET /api/ai/evidence-gaps/summary|details`。汇总扫描行数硬顶 2000（created_at 倒序取新）+ capped scan 内存聚合（可单测），超限 `truncated=true` 如实；明细 `jsonb_array_elements` DB 侧分页不经扫描上限；window_hours 默认 168 上限 90 天；只有探测数据无诊断缺口的码也出现在视图（不等告警发生才发现）；排序 p1→p3+告警数降序确定性；只读不写审计。
- **周期探测**：`ai.gap_probe_enabled` 默认 false、`gap_probe_interval_s` 默认 3600；四个探测项全部复用既有数据面——SigNoz k8sattributes（P1-3 扫描器 1h 窗口）/CCE RBAC pods（P1-2 FetchPods）/LTS 配置（纯配置解析）/RDS log_disconnections（P1-6 同一数据面）。四状态机 ok/gap/unknown/error——探测失败记 error、证据不足记 unknown 都不伪装成"无缺口"，只有明确观测到反证才报 ok；目标枚举失败本身产生 `<type>:enumeration` error 行不静默跳过；探测不写审计、upsert 失败计数不阻断。
- **整改清单**：`internal/ai/evidence/gap_remediation.go` 闭集确定性映射（action/category/priority/owner/requires_execution）。**设计张力登记**：design §9 写"AI 汇总生成整改清单"，实现为确定性事实层映射直出（与仓库六工具/覆盖度判定同先例，整改动作本质是平台事实不是模型推断）；AI 自然语言摘要增强未实施、一键转执行未实施（变更类 requires_execution=true 只生成说明，必须走 Execution 人工确认）——两处边界已在 ai-contract §10.30 如实登记。
- **前端**：`/ai-evidence-gaps` 页面（缺口码分组表 + 明细抽屉分页 + truncated 横幅 + 探测未启用态）+ 菜单按权限码过滤；明细告警深链 `/alerts?alert_id=`（告警用抽屉无独立详情路由）。
- **装配规模事件**：main.go 原本恰在 800 行硬上限边缘（800 行），接入缺口治理装配必然超限。按 60 号规则渐进拆分：抽出 `wire_gap_probe.go`（wireEvidenceGaps）+ `wire_alert_sync.go`（wireAlertSync，本无关职责顺带拆出），main.go 回落至上限内，未扩大基线例外。
- **验证**：`go test ./cmd/... ./internal/... ./pkg/...` 全绿；探测服务 13 例 + 聚合服务 13 例 + handler 7 例单测全过；`python scripts/check_architecture.py` 通过（维持 6 个既有例外）；前端 vitest 370/370、vite build 通过。真实环境探测联调（sigops 环境实测四探测项）留 dev，验收 9.31.1–9.31.7 已登记。
- **文档同步**：ops/ai-contract.md §10.30（四探测项判定口径表 + 安全语义 + 边界登记）；ops/migration-contract.md 0104 行；migrations/README；验收清单 §9.31；design 切片表 P2-1 翻正；基线 0103→0104（demo-flow/release-checklist/README.demo）。
- **后续候选**：真实 dev 环境联调四探测项；AI 汇总叙述增强评估；~~`signoz_k8s_attributes` 探测的 scanner 降级跳过语义细化（当前偏 unknown 方向，完整性正确但可能多报）~~（**已实施，批次 G6 2026-12-13**：扫描器降级跳过从"只记日志"升级为随观测返回完整性统计（`ScanServiceWorkloadsWithStats`），探测按统计细分——扫描全灭→error 不再以 unknown 掩饰基础设施故障；覆盖不全时 observed>0 且 bindable=0 只落 unknown 不外溢为 gap；契约见 `ops/ai-contract.md` §10.30 探测语义表）。

## 批次 Z1 文档漂移修复登记（2026-12-13，文档驱动完成度复核第三轮）

- **触发**：用户文档更新后的完成度复核第三轮。前两轮（Y1/Y2）已完成 P1-5 及之前主线；本轮复核确认 P0-1~P0-5、P1-1~P1-7 全部代码落地，同时发现 11 处文档漂移/不一致，按"先修问题点再推主线"决策先行修复（本批次为纯文档变更，无代码改动）。
- **修复明细**：
  1. 验收清单 9.11.6/9.11.7：轮内去重/单轮硬顶"未实现"差距登记翻正为已落地（f3a68ee4 先于本批修复，文档未跟进）；
  2. ops/ai-contract.md 曲线与预算段"跨轮重复申请仍会被去重"残留删除（与 §10.16 跨轮不去重矛盾，批次 4/5 遗漏）；
  3. 根 README Asset 行"trace 级依赖发现（W9e）仍缺"翻正（X5 已收官+P1-7 增强）；
  4. 根 README 证据完备性索引"P0-1/P0-2 已落地"翻正为 P0-1~P1-7；
  5. 根 README K8s"迁移章节仍待修订"删除（Compose/K8s 轮次已修订）；
  6. 根 README 迁移表头 0067→0103 并补 0071–0103 行（精简分组格式）；
  7. ops/README ticket 行"附件上传与工单通知联动未落地"翻正（X2/X4 已落地，迁移引用补 0092）；
  8. demo-flow/release-checklist/README.demo 迁移基线 0101→0103（P1-6/P1-7 落地后未同步）；
  9. 验收清单 9.30 补 9.30.10（P1-6）/9.30.11（P1-7）验收行；
  10. AI证据驱动诊断设计演进节"应用日志/变更证据待实施"翻正（P0-5/W10a/P1-5 已落地）、"人工 confirmed 流程"与 W10c 独立维度语义澄清；
  11. 本文件批次 1 E4 差距登记补标关闭；
  12. ops/execution-agent-contract.md：批次 13 落地日期讹误 2026-12-14→2026-12-10（与 git 历史一致，原登记为未来日期）；自动介体选择行翻正（批次 N2 `selectMediumForSpec` 已落地单步任务/巡检转执行的自动选择）；批次 11/12 kubernetes_pod/database_readonly 平台直连 Adapter 补登记；生命周期 worker 回收重派标注默认关闭；
  13. ops/runbook-contract.md：批次 13 日期讹误同改两处；
  14. ops/cloud-observability-contract.md：integrations 页面 agency 材料字段翻正（`CredentialMaterialFields.vue` 已提供，`security_token`/`iam_endpoint` 仍需 API 如实保留）；凭据密钥版本段翻正（批次 N5b keyring 多版本解密+`cmd/rotate-credentials` 离线重加密已落地）；
  15. docs/execution-agent-evolution-evaluation.md：批次 13 解除日期讹误同改；
  16. 根 README Execution 行：批次 13 跨介体 DAG/三介体直连/回滚/token 轮换补登记，"跨介体暂缓"翻正；
  17. ops/README execution 行：同类翻正（行 53）；
  18. 本文件模块状态表 Execution 行：同类翻正；
  19. docs/AI运维平台技术架构设计.md §4.8：rollback"复用顺序续约编排"改"按逆拓扑序物化（批次 13 DAG 重写）"。
- **收尾扫描登记**：批次 13 落地后"顺序续约编排/同介体约束/跨介体暂缓/2026-12-14 讹误日期"四类残留分散于 7 个文件，本轮以 grep 机械比对收口；再次验证"文档一致性声明不能依赖单轮人工记忆"。
- **方法论登记**：批次 4/5 的"文档一致性闭环"自述已修"轮内/跨轮去重残留措辞"，但本轮仍发现遗漏（ai-contract L840 与验收清单 9.11.6/9.11.7）——文档一致性声明的覆盖半径应以grep 机械比对为准复核，不能依赖单轮人工记忆。
- 验证：`git diff --check` 通过；本轮纯文档变更，未跑 go test/前端构建。

## 批次 A 文档漂移修复登记（2026-12-13，文档驱动完成度复核第四轮）

- **触发**：用户文档更新后的完成度复核第四轮。复核结论：主线证据完备性 P0-1~P0-5、P1-1~P1-7、P2-1、P2-2 全部代码落地（迁移最高 0105），唯一剩余主线切片 P2-3 依赖应用侧 sqlcommenter 改造不可仓库内实施；但 Z1 批次 19 处修复后文档面仍有漂移残留，本轮按"先修漂移再补缺口"决策先行修复（本批次为纯文档变更，无代码改动）。
- **修复明细（19 处计划项 + 3 处同区顺带）**：
  1. 根 README 证据完备性索引行："P2 缺口治理/只读直连待实施"翻正为"P0-1~P2-2 已落地，仅 P2-3 依赖应用侧改造"（Z2/Z3 已收官，README 未跟进）；
  2. 根 README 迁移表头 0103→0105 并补 `0104`（ai_gap_probe_result）/`0105`（asset_db_direct_credential）两行——Z2/Z3 批次只同步了 demo-flow/release-checklist/README.demo 基线，README 迁移表遗漏；
  3. 根 README"9 个对话只读工具"→17 个（9 既有 + P1-5 六定点补查 + P1-6 两工具，ops/ai-contract.md §10.12.1 口径）；
  4. 根 README 前端段"路由守卫只校验登录、侧栏为静态配置"翻正——动态菜单已落地（me/permissions + navigation.ts permission 字段过滤，批次 3），与本文件模块矩阵 Identity 行一致；
  5. 根 README 审计段"CSV 最多 100 条、快捷选项尚有差距"翻正——CSV 分页 1000 条明示截断（W4b）、快捷选项已对齐契约目录（2026-12-04），原表述与本文件 L18 矩阵自相矛盾；
  6. 根 README 待完善表删除"菜单权限"行（已落地）；
  7. 根 README K8s 行"trace 级自动发现仍未落地"翻正——X5 已收官 + P1-7 增强（与 L14 Asset 行一致）；
  8. 根 README 真实日志/链路 Provider 行翻正——华为 LTS/APM 2026-12-04 已接入（配置驱动待真实账号验收）、SigNoz 四类全真实、Prometheus metrics/告警规则真实（与 L22 Observability 行一致）；
  9. 根 README 目录结构补齐——cmd/ 增 agent/ai-replay/audit-verify/rotate-credentials；internal/ 增 agentruntime/approval/change/incident/knowledge/notification/ticket/todo 八模块；
  10. ops/ticket-contract.md §1"附件上传、AI 生成处理复盘未落地"翻正——X3/X4 已落地，原表述与同文档 §7/§8 及 API 表直接矛盾（契约内部矛盾）；
  11. ops/ai-contract.md §10.20.4"SharedSession 未渲染附图"翻正——2026-12-03 已修复（SharedSession.vue 复用 ChatMessageImages，源码核实）；
  12. docs/ai-quality-evaluation.md"聚合视图待 P2-1"翻正为已落地（Z2，含 API 与页面入口）；
  13. docs/AI证据驱动诊断设计.md P1-2 段尾"数据库直连采集仍待实施（P2-2）"翻正——Z3 已落地；
  14. 本文件头部复核口径更新——"最近复核 2026-11-24/基线 4b9ad68"改为全量复核基线 + 批次登记持续追加机制说明，避免头部口径滞留误导；
  15. 验收清单 §0.2"含 0001–0067"→0001–0105；
  16. 验收清单 §1.2.7"当前无到期自动恢复 worker"翻正——W4c SilenceExpiryWorker 已落地（`alert_silence.worker_enabled` 默认 false，silence_expiry.go 源码核实）；
  17. 验收清单 §4.4.2"无拒绝按钮、Agent 创建/管理/日志 UI"翻正——前端拒绝（2026-12-07）、`/executions/resources` 管理 UI、SSE 日志流（W2a）均已落地；同时修复该行四单元格塞入三列表格的格式错位；
  18. 验收清单 §9.7.16"Provider 无测试连接"翻正——W3a 已落地（ProviderManager.vue 测试连接按钮源码核实）；筛选/健康展示仍缺如实保留；
  19. 验收清单 §9.9/§9.10 前置 E2E 覆盖描述按 N6/批次 1/X7 扩展后现状重写——e2e-ai-memory.ps1 已含管理列表 quality_score 钉值/幂等/N6 检索断言，e2e-ai-knowledge.ps1 已含 X7 编辑回草稿/聚合幂等/N6 viewer 403/低效自动停用/案例不足断言，原"不校验 quality_score、未覆盖 403/编辑回草稿/自动停用"等描述整体过时。
  - 顺带修复（同区扫描发现）：验收清单 §4.3.3"当前前端未封装和展示"日志——listTaskLogs 封装与步骤行查看入口已存在；§9.7.12"9 个内置工具"→17 个；§9.7.14"Provider CRUD 只有应用日志、直接调用拒绝仍 success"翻正——provider_upsert/provider_delete 审计与 failure/denied/success 三态 2026-12-03 已落地（handler.Invoke 源码核实）。
- **方法论登记（延续 Z1）**：本轮漂移集中分布于两类——(1) 段落式"边界说明/当前缺口"散文（验收清单前置段、README 能力摘要段），它们不在批次收尾的契约表/索引行扫描半径内；(2) 同文档内部矛盾（README 模块矩阵已翻正但能力摘要段未同步、ticket 契约 §1 与 §7/§8 矛盾）。教训：批次收官的文档同步除契约表与索引行外，必须 grep 该能力关键词在**全部**文档中的残留表述；README 类多段落文档翻正某能力时需全文件检索而非单行替换。
- 验证：`git diff --check` 通过；本轮纯文档变更，未跑 go test/前端构建。

## 批次 B 小项补全登记（2026-12-13，G7 非流式 token 拆分 + G6 探测语义细化）

- **范围**：完成度复核第四轮登记的仓库内可补全缺口 G6/G7（批次 A 文档漂移修复后的首个实施批次）。
- **G7 非流式 token usage prompt/completion 拆分**：`chatResponse.Usage` 增补 `prompt_tokens/completion_tokens` 解析；`callModel` 计量细分——usage 携带拆分时按 `prompt`/`completion` 标签上报（与流式路径 Z5 同口径），仅 total 时回退 `total` 标签，避免拆分缺失时丢失计量或双计。测试三态钉住（`TestNonStreamTokenSplit*`）：全量拆分按标签计数且 total 不双计、仅 total 回退、无 usage 不计数。批次 6 边界②登记行同步修订——原登记"从未接入 tokens 指标"表述不精确（批次 6 已接线 total 标签），真实缺口是拆分维度。
- **G6 signoz_k8s_attributes 探测语义细化**：扫描器新增 `ScanServiceWorkloadsWithStats`——单账号端点解析失败、单数据源扫描失败不再"只记日志"，随观测返回完整性统计（accounts_total/resolved/failed、sources_total/failed）。探测判定细分：
  - 扫描全灭（账号全部解析失败或数据源全部失败）→ **error**，不再以 unknown 掩饰基础设施故障；
  - bindable>0 → ok（反证明确，不受部分失败影响）；
  - observed>0 且 bindable=0 且扫描完整 → gap（结论性缺口）；
  - observed>0 且 bindable=0 但覆盖不全 → **unknown**（未扫到部分可能持有 bindable，覆盖缺口不外溢为数据源缺口——关闭 Z2 登记的"可能多报 gap"限界）；
  - detail 携带完整计数与 `partial_scan` 标记。
  端口签名升级为结构体返回（`GapProbeSigNozScan` 含 `ScanBroken`/`ScanPartial` 判定方法）；探测测试扩展为 10 例钉住全部细分语义；扫描器统计测试钉住账号/数据源两级计数。原 `ScanServiceWorkloads` 签名保留（P1-3 绑定扫描等其他消费方不受影响）。
- 验证：`go test ./internal/ai/... ./cmd/...` 全绿；`python scripts/check_architecture.py` 通过。

## 批次 C 数据范围收口登记（2026-12-13，G1 工单数据范围 + G2 写动作收窄 + G3 非告警来源全员可见）

- **范围**：完成度复核第四轮登记的仓库内缺口 G1/G2/G3——数据范围收口系列。三项共享同一谓词语义体系，按用户批准的 G3 决策（非告警来源执行任务全员可见）对齐实施。
- **G3 非告警来源执行全员可见**：`applyTaskScopePredicate` 调整——`source_type<>'alert'` 不附加过滤（全员可见，跨人协作面有意放开，取代 Z4b"他人不可见"严格语义）；`source_type='alert'` 维持创建者 OR 告警派生链。Dashboard 计数经 scopedStatsReader 共用同一仓储谓词自动同步；缓存键用户级指纹继续必要（告警腿与创建者腿并存，可见性仍用户相关——复核结论：无需变更）。
- **G2 写动作对象级收窄**：**有意的安全收紧**（改变现有行为面——team 用户此前可写范围外对象）。
  - 告警侧：`getMutableAlert` 统一闸门——acknowledge/assign/start-processing/recover/close/silence/unsilence/comments/ai-analysis 九个写动作全部经存在性装载（404）+ owner_team 派生链判定（403）后才进入状态机变更；ai-contract §10.6.4.1 登记的"写路径间接读取"边界关闭；内部链路 `RecordExecutionTimelineEvent`（执行回写时间线）不经闸门（平台内部回调无用户身份语义）。
  - 执行侧：新增 `checkWriteScope`（装载 404 + 判定 403）——confirm/reject（Confirm 入口统一覆盖拒绝分支）/execute/rollback 发起/确认/放弃五个写动作收窄；execute 与 initiate-rollback 复用已有装载点插桩。
  - 单测各 6 例钉住：invisible-denied/visible-pass/404-before-403/hasAll-skip（不触发可见性查询）/reject 与 execute 分项。
- **G1 工单数据范围过滤**：谓词设计对照 Z4b/G3 决策产出后实施——可见 = 无 alert 链接全员可见（对齐 G3：无归属载体的协同对象不收窄）OR 本人相关（creator/assignee/participant/watcher 协同关系腿，工单特有）OR 任一 alert 链接告警在 owner_team 派生链内。**链接即收窄**是有意安全方向（链接后工单承载告警处置细节，不得经工单侧门泄露）。覆盖：列表谓词注入、详情对象级、全部写动作（update/transition/assign/comment/participant/link 六项）、附件四端点（上传/列表/下载/删除）、AI 摘要与复盘（范围闸门先于工单全文取证——不得先取证后拒绝）；remove_participant/remove_link 此前无存在性装载一并补齐（404 先于 403）；todo 待办聚合按操作者本人身份经同一过滤链路。装配：main.go 与 alert/execution 同一 OwnerTeamScopeResolver 适配器实例。
- **测试**：ticket 应用层 9 例（列表注入/hasAll 跳过/无链接全员可见/链接后 stranger 拒绝/创建者与 participant 保有/派生链命中/写动作拒绝/404 先于 403/解析失败 fail-closed/无端口保持 legacy）；ticket 与 execution 谓词 SQL 生成 DryRun 钉值（免真实库，`DisableAutomaticPing`——首次在仓库引入该测试形态）；memRepo 内存版谓词求值实现真实语义（无链接腿+协同关系腿）+ 派生链测试钩子。live PostgreSQL 行为验证留 dev 如实登记（验收 9.33.8）。
- **契约同步**：ticket-contract §1 边界翻正+新增 §9 数据范围小节（谓词设计对照表）；execution-contract §5.2 谓词翻正+§2 边界登记翻正；alert-contract §8.1 写动作边界翻正；ai-contract §10.6.4.1 写动作边界登记关闭标注；验收清单 1.2.9/9.33.2/9.33.4/9.33.6 翻正+9.33.7/9.33.8 新增。
- 验证：`go test ./cmd/... ./internal/... ./pkg/...` 全绿；`python scripts/check_architecture.py` 通过。

## 批次 D 缺口治理增强登记（2026-12-13，G4 直连凭据前端界面 + G5 缺口整改 AI 叙述）

- **范围**：完成度复核第四轮登记的仓库内缺口 G4/G5——证据完备性 P2-1/P2-2 的治理体验增强。后端 API 面（migration 0105 凭据管理、聚合视图）此前已就绪，本批次补前端界面与叙述增强层。
- **G4 直连凭据前端登记界面**：资产页新增"直连凭据"页签（`DbDirectCredentialTab.vue` 自包含组件 + `useDbDirectCredentials` composable）——列表（host:port/dbname+username/has_credential/启用/最近验证分类码/最近采集）、登记编辑表单（接入账号下拉取自启用账号、端口 1-65535 校验）、连通测试（五分类码标签：ok/ok_with_warnings/connect_failed/auth_failed/readonly_degraded，不透原始错误文案）、删除二次确认。**口令只写不回显**为纯逻辑钉值：编辑留空时 payload 不携带 password 字段（后端保留原口令），初次登记必填。vitest 9 例（payload 构造 4 例/校验 2 例/分类码 2 例+兜底）；`web/src/api/README.md` Asset 小节同步。
- **G5 缺口整改 AI 叙述增强**：`GET /api/ai/evidence-gaps/narrative`（鉴权同聚合视图）。
  - 事实/叙述分层：输入仅为聚合视图事实层（缺口码/计数/覆盖项样例/remediation 映射/probe 计数），**不含告警与输出明细标识**（反提示注入边界，user prompt 钉值测试）；确定性整改映射不受叙述降级影响。
  - 反臆造不变量：模型输出引用闭集外 gap_code 条目丢弃；事实非空而全部臆造按 `output_parse_failed` 降级；items ≤5；空叙述条目剔除；overview 2000 字符截尾。
  - 降级五类与 ai-focus 对齐（service_disabled/no_enabled_chat_model/input_collection_failed/model_call_failed/output_parse_failed），端点语义不返回错误；窗口无缺口跳过模型调用返回非降级空叙述（不浪费 token）。
  - 模型通道复用巡检 `AnalysisModelAdapter`（内容无关的类型 b 结构化单发，避免第五份拷贝适配器）；构造器归一化 typed-nil 端口防 panic。
  - 前端：`/ai-evidence-gaps` 顶部叙述卡片——**仅用户点击触发**（契约语义：不落库不缓存每次实时生成）；降级态显式呈现原因中文映射、空态、生成时间与窗口标注、"非事实证据"免责声明显性化；vitest 5 例钉值排序/原因映射/颜色。
- **顺带修复（同区发现的存量 bug）**：`ai-evidence-gaps.ts` 与 `ai-root-cause.ts` 的 5 处接口 URL 缺 `/api` 前缀——nginx compose 配置只反代 `/api/`，两页面自交付起前端实际从未成功加载（后端与 E2E 验证掩盖了前端缺陷）。已统一修正并在 `web/src/api/README.md` 登记前缀约定。教训登记：**前端页面验收必须有一次真实浏览器/联调加载**，纯后端 green 不能证明页面可用。
- **测试**：application 6 例（happy path 含输入边界钉值/臆造丢弃/全臆造降级/降级矩阵 4 类/无缺口跳过模型/条目上限）；handler 3 例（窗口透传/未装配 503/降级穿透 200）。
- **契约同步**：ops/ai-contract.md §10.30"AI 汇总叙述未实施"段翻正为已落地契约（含平台侧单发不经用户工具网关/不计入 ai_tokens_total 用户会话指标链的如实边界）；验收清单 9.31.8/9.32.10 新增。
- 验证：`go test ./cmd/... ./internal/... ./pkg/...` 全绿；`cd web && npm run build` 通过、vitest 388 例全绿；`python scripts/check_architecture.py` 通过。真实模型联调与浏览器加载验证留 dev（本机无 Docker/live 环境，如实登记）。

## 批次 E 证据采集 docker 化 E2E 登记（2026-12-13，G8）

- **范围**：验收 §9.23 注记"docker 化 E2E 待补"的收口——把证据采集 E2E 从"宿主机 go build mock + 手工 dev 栈"形态升级为 compose 一键隔离运行。
- **关键发现并先行修复**：AI 出站策略对私有地址（RFC1918/ULA）的拦截**没有任何配置逃生门**（`isBlockedIP` 无条件拒绝）——compose 内网 mock provider 必然不可达，fixture 注释中"203 compose 网络内 mock"模式在当前策略下实际跑不通。新增 `ai.outbound_allow_private` 显式配置（默认 false，**不随 dev 隐式开启**——与 loopback 的 dev 默认放行有意不同；私有放行不隐含 loopback，link-local/metadata 永不放行）。toolgateway 单测 2 例钉住（放行仅在显式配置时生效 + 不隐含 loopback）；契约 §4.5 与 config.example.yaml 同步。
- **交付**：
  - `deployments/Dockerfile.ai-mock`：mock provider 容器镜像（alpine+tini+非 root，/healthz 健康检查，0.0.0.0:18081）。
  - `deployments/docker-compose.e2e-evidence.yml`：隔离 override（4 层隔离与 demo 同一先例——独立 project `aiops-e2e`/容器名/端口段 5434/6381/8081/18081/镜像标签）；api 注入 `AIOPS_AI__OUTBOUND_ALLOW_PRIVATE=true` 并 depends_on mock 健康；`docker compose config` 合并校验通过（depends_on 三依赖齐全、端口映射正确）。
  - `scripts/e2e-ai-evidence.ps1` 参数化 `-MockBaseUrl`/`-ProviderBaseUrl`（外部托管 mock 时跳过本机 go build 启停；注册地址与调试地址分离——API 容器视角 vs 宿主机视角），缺省行为完全向后兼容。
  - `scripts/e2e-ai-evidence-trigger.ps1`（新增）：告警触发采集链断言——firing webhook（SYS.RDS/oldest_transaction_duration 场景标签）→ 作业入队（collector=postgres_activity.v2，query_params 包装结构 postgres 坐标+metric 查询冻结）→ worker 终结 done → 指标证据经 fake provider 落库 ok 并以 context 关联告警 → 证据详情 API 回放 → 冷却期内重复触发落 frequency_limited skipped 行。
  - `scripts/e2e-evidence-docker.ps1`（新增）：一键编排——daemon 预检、compose up --build、readyz/mock 健康等待、顺序执行两链、finally down -v（`-KeepStack` 保留调试）；失败时自动拉 api 日志尾。
- **ps1 编码钉值**：PowerShell 5.1 对无 BOM 的 UTF-8 文件按 ANSI 误读，含中文注释的脚本会产生令牌流损坏（parse error 实测复现）——本批次三个 ps1 均带 BOM（e2e-ai-evidence.ps1 顺带补齐，与仓库其余 ps1 一致）；语法经 PS Parser 静态验证通过。
- **诚实边界**：本机无 Docker daemon（仅客户端+安装器），live 一键运行未验证、留 dev——已做静态验证：compose config 合并校验、yaml 结构断言、PS 语法解析、mock 工具 go build/vet、出站策略单测。封闭环境 postgres activity 腿断言**如实非 ok**（不伪装通过），真实 RDS 全链验证仍留 dev（9.17 系）。
- 验证：`go test ./cmd/... ./internal/... ./pkg/...` 全绿；`python scripts/check_architecture.py` 通过。

## 批次 F1 文档漂移修复登记（2026-12-13，文档驱动完成度复核第五轮）

- **范围**：第五轮复核实证的 20 处计划内漂移 + 扩展扫描新确认漂移，全部逐条对照源码核实后翻正；仍成立的边界（mTLS 暂缓、真实云未验收、adapter 未经真实联调、9.5.11 审计 E2E 断言缺口等）原样保留。
- **计划内 20 处**：README.md（Dashboard/Ticket 行数据范围、迁移表 0033/0036/0038 行计 5 处，上一会话先行）、ops/README.md（Dashboard/Ticket 行 + AI 行迁移清单补 0098/0101-0102/0104）、本文件 §4 矩阵 Dashboard 行、验收清单 5.4/5A.4/6.5.3/3.4.4/9.3.1/9.3.5-9.3.11/9.3 尾注/9.4 注记/9.5.1/9.5.4/9.5.5/9.5.7-9.5.9/9.5.12/9.5.13/9.5 尾段/9.6 注记/9.7.3/9.7.5、demo-flow 8E.4/8G.7、ai-contract §10.21 实施状态注记/§10.23 直连采集边界/§10.11 场景注册机制条。
- **扩展扫描新确认（计划外）**：
  - ops/cloud-observability-contract.md 6 处——§0 §7 行（medium_id 必填/无自动介体/无跨模块事务，N2/W1c 后过时）、§0 §10 行（e2e-notification 已落地）、§6 intro 真实数据边界（metrics dimensions 已经 N7 真实化，原"固定 SYS.ECS 无维度"与同契约 §6.9 矛盾）、§7 medium_id 必填条、§7 非事务条（W1c 已合并）、§7 前端介体下拉必选（N2 后默认自动选择）。
  - ops/dashboard-contract.md §3.7——执行派生块仍按 Z4b 旧谓词描述，未反映批次 G3"非告警来源全员可见"决策（第 21 处漂移）；标题同步加 G3。
  - ops/execution-contract.md 2 处——§0 adapter 模式"未实现"与 §5 adapter"枚举保留"均与批次 9/11/12 三介体平台直连 Adapter 落地矛盾，翻正并指向 execution-agent-contract.md 专节。
  - docs/documentation-review.md §4 矩阵 3 行——Identity 行动态菜单已落地、Alert 行列表/详情数据范围过滤批次 2 已落地、Inspection 行 N1/N2/W1c 翻正；§5.3 X1 标注尾部补动态菜单后续落地注记。
  - 验收清单 3.4.1（Runbook 新建/编辑/删除 UI 已落地）——修复时还连带印证了 3.4.4 的 spec 登记。
  - demo-flow 8E.2（生成中模型选择器已禁用）、8E.3（重试分流语义）、8E.7（详情翻页/手动刷新/660s 同步预算/多轮按轮渲染四处合一）、8H.7（队列 sessionStorage 持久化）、8.5.6（自动介体/Runbook→Agent/管理前端/真实 Agent/Alert 时间线五处合一）。
- **代码注释顺带修正 1 处**：`internal/execution/application/task_service_scope.go` 的 checkDetailScope 注释仍为 G3 前"只剩创建者腿"旧语义，与 applyTaskScopePredicate 实际两腿谓词矛盾，按 G3 口径更正（仅注释，无行为变更；gofmt clean、go build 通过）。
- **方法论沿袭**：修复 9.5.13 时先行写入"token 吊销"过度声明、复核 AgentsPanel.vue 实际功能后立即自纠为"仅后端 API 前端未暴露"——延续批次 Z1/A 的"修复不过度翻正"纪律。
- **验证**：`git diff --check` 通过（仅既有 autocrlf LF/CRLF 警告，无内容问题）；全部改动文件 markdown 代码围栏配对检查通过；go build 受影响包通过。E2E live 执行留 dev（本机无 Docker daemon）。

## 批次 F2 问题点验证登记（2026-12-13，X18 agent-loop 静态核对 + 9.5 对齐复核）

- **V1 结论：e2e-ai-agent-loop.ps1 与引擎 v2 native 协议现状兼容，无需断言修复**。逐条静态核对记录：
  - X18 失修类型（user prompt observations 解析）在本脚本不存在——证据/rules 两脚本当时从 user prompt JSON 提取观测断言，native 协议下循环内工具结果不再重渲染进 user prompt 故失修；agent-loop 全部断言走协议无关面：API 响应 `tool_calls`/`status`/`answer` 形状、审计 payload（`loop_rounds`/`message_id`/`tool_denied`/`degraded_reason` 字段经源码核实均在产出）。
  - 轮次计数语义对齐源码：引擎 `ToolExecutionRounds` 在模型发起工具调用的每轮递增（含被拒绝调用——拒绝结果同样以 role=tool 消息回传），无工具调用即终答退出。据此核实脚本三处精确断言：deny 场景 loop_rounds=1（首轮申请被拒绝计 1 轮、次轮 mock 见 tool 消息返回终答）、plain 场景 0、infinite 场景恰好 4（`defaultMaxRounds=4`，轮内去重/4 硬顶不触发——每轮单调用且跨轮参数不同，无跨轮去重机制）。
  - 降级码对齐：`RoundsExhausted` 在 chat_engine_v2.go 映射 `agent_loop_exhausted`——**顺带发现 chat_service.go 常量注释自称"v2 不再产出"与实际代码矛盾（真实代码缺陷），已按 Y1 先例修复注释**（无行为变更，go build 通过）。
  - 拒绝原因串对齐：bridge 对未注册工具（含执行类）拒绝 reason 恰为 `tool is not allowed in agent loop`，denied 观测经 appendToolResult 写入 data.ToolCalls 与 tool_invoke 审计，`deniedToolCodes` 按 `!Allowed` 派生 `tool_denied` 审计字段——脚本三处断言链路完整。
  - provenance 校验（P1-5）不影响本脚本：受约束工具仅 postgres.session.lifecycle/workload.resolve/db_log/trace/logs/changes/app.metrics 七个 P1-5/P1-6 定点工具，accounts.list/resources.list/metrics.query 不受约束；infinite 场景的任意时间窗参数不会被溯源拒绝。
  - 图片断言对齐：`/__debug/last-request` 捕获完整 wire，native_wire.go 对带图 user 消息序列化 content parts（text+image_url），与脚本断言形状一致。
  - mock 轮次判定无状态化（role=tool 消息计数）与引擎每调用必回传 tool 消息（含 dedup/cap/拒绝）的 wire 不变量相互自洽。
  - 残余 live-only 风险如实登记：resources.list 执行结果对账号环境依赖、审计分页时序、prompt 预算裁剪边界——均需 live 环境验证，留 dev（本机无 Docker daemon）。PSParser 语法校验通过，脚本 UTF-8 BOM 在位。
- **V2 结论：验收 9.5.8/9.5.9 已在 F1 翻正（脚本确已覆盖日志读取回环+脱敏断言与终态幂等断言）；9.5.11"当前 E2E 未断言"经全脚本扫描确认仍成立**（e2e-execution-agent*.ps1/e2e-runbook.ps1 均无 api/audits 断言），验收清单现状描述准确、无需改动。审计断言补强属测试缺口而非文档漂移，列入后续测试补强候选。
## 批次 F3 前端测试补强登记（2026-12-13，验收 4.4.2 专项 + 页面关键逻辑抽取）

- **范围与手法**：沿用仓库既有「纯逻辑抽取 + Vitest」模式（metricCardsLogic/policyFormLogic 先例），不引入组件挂载测试框架；覆盖验收 4.4.2 点名的 Execution 独立测试缺口及 tickets/incidents/changes/approvals/notifications 关键逻辑、Audit 聚合/NO_TRACE、Dashboard 推荐组装/processing_alerts。
- **Execution 执行中心（验收 4.4.2 首要缺口，此前 executions/ 零测试）**：
  - 新增 `web/src/views/executions/composables/executionTaskLogic.ts`：状态/步骤状态标签与颜色映射（含回滚四态）、告警来源截断标签、批次 13 物化依赖 `#step_order` 翻译（未命中渲染 `#?` 不泄露 UUID）、JSON 摘要截断、`canConfirm/canExecute` 状态门禁、`CONFIRM` 精确匹配校验（大小写敏感，ops/execution-contract.md §5.3）、风险提示文案、AI 上下文组装（execution_id 恒带；alert 来源带 alert_id；resource 目标带 resource_id/type；自由文本 parameters 不进上下文；空任务返回 null 触发清除）。
  - 新增 `logEntryLogic.ts`：W2a SSE 日志流 (sequence, stream) 去重 + 保序归并——重开流整段重放不产生重复行，同 sequence 跨 stream 分行保留。
  - `index.vue`/`TaskLogViewer.vue` 改为引用抽取模块，行为不变（模板 `formatDepends` 改名 `formatDependsForDisplay` 为唯一命名调整）；ok 按钮 disabled 与 before-ok 校验统一走 `isConfirmTextValid`。
- **Dashboard 推荐组装/processing_alerts**：新增 `recommendationLogic.ts`——processing_alerts 取前 3 条（服务端原序，前端不重排）、每告警推荐截断 3 条、空推荐不进组、单条拉取失败跳过不影响其余。测试顺带固定一个隐性改进：旧实现分组顺序依赖 Promise 完成序（不确定），抽取后按目标序确定性渲染（行为微调，对用户严格更优，已在此如实登记）。
- **Audit 当前页聚合/分类卡/NO_TRACE**：新增 `auditAggregation.ts`——资源（type:id 复合键、动作计数、last_time 取 max）、用户（空 user_id 归 SYSTEM——平台内部写入无操作者）、Trace（无 trace_id 归 NO_TRACE 桶、动作序列保序、start_time 取 min）三视图，均按 count 降序；语义边界注释明示仅覆盖当前页。`audits/index.vue` 删约 90 行内联实现改引模块。
- **工单/事件/变更状态机（页面关键逻辑）**：抽取 `ticketStateMachine.ts`/`incidentStateMachine.ts`/`changeStateMachine.ts` 并对照后端域层逐条核验——
  - ticket：前端表与 `internal/ticket/domain/ticket.go` validTransitions **逐条一致**，测试钉住防漂移；
  - incident：后端 `resolved->postmortem` 合法但刻意不进通用流转按钮（复盘须经 publishIncidentPostmortem 专用 API 携带结论文本），抽取时将此不对称写入模块注释并由测试断言 `not.toContain('postmortem')`；新增 `canPublishPostmortem` 门禁（仅 resolved）。
  - change：通用按钮仅覆盖审批后生命周期；draft/pending_approval 的后端合法流转走提交审批/审批引擎专用流（注释如实登记）；`releasing/verifying` 不可直接 cancel 必须先回滚的安全语义由测试钉住；`canDefineReleaseSteps`（draft/approved/scheduled 可编排，releasing 起冻结）一并抽取。
  - 三个 DetailDrawer 改为引用模块，行为不变。
- **approvals/notifications 如实登记**：逐文件核查后确认两页除 CRUD 编排与标签/颜色映射外无独立纯逻辑（审批意见按 UI 文案为可选、无前端校验规则；通知三面板为通道/模板/记录 CRUD）——标签映射测试价值过低不入测，此为范围决策而非遗漏。
- **验证**：`npx vitest run` 52 文件 459 例全绿（新增 5 个 spec 文件 68 例）；`npm run build`（vue-tsc + vite）通过；`python scripts/check_architecture.py --tighten` 已收紧基线（audits/index.vue 等存量文件缩短），架构检查通过（6 个存量例外不变）。纯前端批次，未触 Go 代码。
## 批次 F4 Provider/ToolConsole UI 登记（2026-12-13，验收 9.7.16 缺口闭环）

- **F4a Provider 探测结果持久化（后端）**：迁移 `0106_ai_provider_probe_result` 新增 `last_probe_at/last_probe_ok`（可空 NULL=从未探测）/`last_probe_detail`/`last_probe_latency_ms`；domain/仓储/服务/ handler 全链贯通。关键设计：`UpdateProbeResult` 专用路径——probe 不持有密钥密文，不能走全量 upsert（会覆盖 api_key_encrypted 为空）；持久化失败只降级 Warn 不翻转探测结论；类型 a/c 探测错误不写库（无有效探测发生）。测试：持久化/错误不写库/列表字段透传三例。
- **F4b me/ai-tool-permissions 端点（后端）**：`GET /api/identity/me/ai-tool-permissions`（`identity.profile:read` 与 me/permissions 同级）；`ListUserEffectiveAIToolPermissions` 与授权判定同一数据源（LoadUserGrantContext）按 tool_code 去重排序，deny 条目如实返回。应用层去重/排序/空集测试 + HTTP 端点测试。
- **F4c ProviderManager（前端）**：类型/启用状态客户端筛选（个位数配置项无分页，契约 §8.1 如实登记）；健康状态列四态语义——"未探测"（b 从未测试）/"不支持探测"（a/c 无语义探针，避免误导性"未探测"）/"正常+时延"/"失败+脱敏详情 tooltip"；测试连接成功后刷新列表呈现持久化结果。`providerHealth.ts` + 12 例测试。
- **F4d ToolConsole（前端）**：对象上下文字段 owner_id/dept/team/region/tags 补齐（API 封装与后端 DTO 本已支持，纯 UI 缺口）；确认提示按工具定义动态化——require_confirm 无豁免警示必填/有豁免提示可选/read_only 无需确认/deny 隐藏勾选并说明将被拒绝，切换工具重置勾选；工具目录按 `me/ai-tool-permissions` 角色实授渲染（选项标注模式，deny 如实呈现），保留手填目录外编码调试能力（勾选框常显——无法预知工具模式）。`toolCatalog.ts` + 14 例测试。
- **F4e 契约/验收同步**：ops/ai-contract.md——修 line 147 漂移（"当前没有测试连接…API"与 W3a 矛盾）、**补登 W3a 起一直缺失的 `/providers/:id/test` 端点文档为 §4.6**（含 0106 持久化语义）、§8.1/§8.2 五条翻正、§5 登记实授目录端点；ops/identity-api-contract.md 新增端点专节（deny 如实返回/无第二套权限解释语义）；ops/migration-contract.md 登记 0106 行；验收 9.7.16 翻正（剩余缺口仅为直接 invoke/完整 CRUD/角色绑定专项 E2E，如实保留）。
- **验证**：`go test ./cmd/... ./internal/... ./pkg/...` 全绿（含新增 6 例）；`npm run build`（vue-tsc）通过；`npx vitest run` 54 文件 482 例全绿（新增 26 例）；`check_architecture.py` 通过（6 个存量例外不变）。迁移 guard 测试版本号同步 0106。未做 live 验证（无 Docker daemon），探测持久化的真实库行为留 dev 登记。

## 批次 F5 缺口整改一键转执行登记（2026-12-14，验收 9.31.9 / design §9 闭环 C 收尾）

- **后端转执行链路**：`POST /api/ai/evidence-gaps/remediation-executions`（鉴权 `app:executions:create`，与巡检建议转执行同一先例）。服务 `GapRemediationExecutionService` + 跨上下文窄端口 `GapRemediationExecutionPort` + 适配器 `ai/infrastructure/execution`（复用 inspection 适配器模式）。核心边界：**仅 requires_execution=true 闭集码可转**（当前三个：rds_log_disconnections_off/error_log_pid_unparsed/session_end_log_absent；config 类说明型整改 `failed_precondition` 显式拒绝而非静默创建空壳任务）。
- **诚实边界（设计核心）**：经介体/adapter 能力盘点确认平台**无 RDS 参数修改等云管理面写通道**（cloudrun 是 ECS 实例内 shell、command spec 闭集全是 linux 只读诊断），因此创建的是 **simulated 模式 custom 任务**——跟踪人工变更的确认/审计闭环，不自动执行真实变更；参数明文 `manual_execution=true`/`verification=gap_probe`，整改真实生效以周期探测为准、不以任务终态为准。风险 medium 起步（custom 默认即 medium）创建即 pending_confirm，不跳过人工确认闭环。
- **幂等去重**：`source_type=manual`+`source_id=evidence_gap:{gap_code}` 为锚点，同码未终态任务存在即 409（消息含既有 task_id）；已终态不阻断（缺口重现允许重建）。v1 去重粒度为缺口码聚合粒度，target_keys 纯记录不做格式校验（如实登记边界）。不复用 inspection 源——避免触发巡检建议回写副作用。
- **审计**：`resource_type=ai_evidence_gap`、`action=create_remediation_execution`（payload 含 gap_code/task_id/risk_level/target_keys）。
- **前端**：`/ai-evidence-gaps` 行内"转执行"按钮（仅 requires_execution 行显示）+确认弹窗——弹窗明示"平台无法自动执行/模拟模式跟踪人工变更/探测验证"诚实边界；`remediationExecution.ts` 纯逻辑抽取（可转换性/目标键派生/文案）+ 13 例测试钉住文案不变量；成功跳转 `/executions?task_id=` 直接打开任务详情抽屉。
- **契约/验收同步**：ops/ai-contract.md §10.30 翻正"v1 不做一键转执行"边界并新增转执行小节；验收 9.31.9 新增、节标题翻正；web/src/api/README.md 端点表+过时表述翻正。
- **验证**：`go test ./cmd/... ./internal/... ./pkg/...` 全绿（新增应用层 6 例 + HTTP 4 例）；`npx vitest run` 全绿（新增 13 例）；`npm run build`（vue-tsc）通过。未做 live 验证（无 Docker daemon），simulated 任务创建的真实库行为留 dev 登记。

## 批次 F6a 审计服务端全量导出登记（2026-12-14，验收 5A.3.5 翻正）

- **服务端流式导出**：`GET /api/audits/export`（鉴权 `app:audits:read` 与查询同权）。流式键集分页（`created_at DESC, id DESC` 行值游标，与列表 API 同序；避免 offset 并发写行移），每批 500 行内存有界，**无行数硬顶**——替代 W4b 浏览器端分页拉取（1000 硬顶）实现，前端 `useAuditExport` 重写为 blob 下载（timeout=0，30s 默认超时对全量导出必然误杀）。
- **诚实边界（契约 §6.3 登记）**：超大数据集实际上限是长连接/网关超时，中断只得部分文件；响应头发出后流中段错误无法改状态码——部分与完整在 HTTP 层不可区分，以**完成标记行**（末行 `# export_completed rows=N`，缺失即部分导出）与治理审计交叉自检；导出期间新写入行不保证进入（键集游标语义）；时间列 UTC 格式与浏览器端 locale 差异如实登记。
- **敏感掩码前后端同规**：`password|secret|token|apikey|authorization|jwt|accesskey` 子串 + ak/sk 精确 + 归一化（连字符/下划线/全部空白剔除）——Go 端 `unicode.IsSpace` 与前端 `\s` 精确对齐，测试钉住不 mutation 原对象。
- **治理审计语义变化（契约 §2 翻正）**：导出完成/中断均写 `audit_export`（筛选/实际行数/completed；脱钩 context 写——客户端中断不丢批量外发证据）。旧边界"查询/导出都不写审计"只覆盖浏览器端重复读查询语义，随 W4b 退役失效。
- **范围裁剪登记**：异步导出任务（落盘+事后下载）与断点续传仍属后续迭代；WORM/外部见证存储维持 N3 既有登记不动。
- **验证**：`go test ./cmd/... ./internal/... ./pkg/...` 全绿（audit 新增应用层 8 例+HTTP 2 例）；`npx vitest run` 55 文件 492 例全绿（useAuditExport 重写 6 例）；`npm run build`（vue-tsc）通过；`check_architecture.py` 通过（main.go 净减 1 行至 798——audit 服务装配收拢 `assembleAuditService` 入 helpers.go）。audit csvCell 死代码移除。未做 live 验证（无 Docker daemon）。

## 批次 F6b Zabbix API 拉取接入登记（2026-12-14，验收 1.5 节新增）

- **关键设计决策（与计划字面偏差，如实登记）**：计划表述 problem.get 轮询，但 problem.get 的 time_from/time_till 按**问题创建时刻**过滤——游标推进后长寿命问题恢复事件永落窗口外（恢复丢失不可接受）。实现采用 **event.get**（object=0/source=0 trigger 事件）：每次状态变迁独立事件+单调时钟，时间游标天然覆盖 firing/resolved 两类变迁。契约 §6.4 专项登记偏差与理由。
- **复用而非重造**：租约/游标/轮次审计/手动 sync/后台 worker 全套 CES 编排不变——`IsPullSource` 闭集扩展 zabbix；单合成 scope（region=zabbix）复用 sync_state 机制；状态预归一为 CES 词汇由 alert 层统一映射（单一状态映射点）；组合适配器按账号 provider 分派（zabbix→event.get，其余→CES observability）。
- **集成账号体系**：provider=zabbix 注册（api_token 唯一形态，user.login 会话流程不支持登记边界；能力仅 alerts 不进观测链路）；凭据 base_url+api_token 缺一显式失败；连通性 probe 双跳（apiinfo.version 端点 + event.get 凭据/权限，token 不落失败消息）。
- **拉取语义边界（契约登记）**：新 scope 首轮回溯 3600s；窗口含 1s 重叠幂等吸收；单轮 2000 硬顶触顶游标只推进末条时钟；同秒超 2000 事件病理场景登记；region_filter 对 zabbix 显式拒绝（不静默忽略）；严重度键区间 0..5 与 CES 1..4 按类型独立校验（disaster→p0 默认映射）。
- **测试**：zabbix 包 13 例（客户端 wire/错误/超时边界 + 适配器窗口/转换/触顶/分派）+ probe 5 例 + 源校验 5 例 + 同步编排 2 例。前端表单接线（provider 过滤/region_filter 隐藏/hint 动态化）——纯逻辑仅简单三元映射，按 F3 approvals 先例判断无同等价值抽取对象，闭集对齐由 Go 侧钉住。
- **契约同步**：ops/alert-contract.md §6.3 边界翻正+§6.4 新增+源类型表翻正；ops/cloud-observability-contract.md 兼容矩阵+zabbix 凭据语义+provider 清单补登（顺带补齐 kubernetes/postgresql/mysql 既有缺漏）；验收 1.5 节七行新增。
- **验证**：`go test ./cmd/... ./internal/... ./pkg/...` 全绿；`npm run build`（vue-tsc）通过；`check_architecture.py` 通过（6 例外不变）。无新迁移（复用 0046/0047 拉取基建）。未做 live 验证（无 Docker daemon），真实 Zabbix 实例联调留 dev 登记。

## 批次 F6c 应用日志多后端联邦登记（2026-12-14，验收 1.6 节新增）

- **核心设计——联邦合并边界 = 数据范围指纹组**：v1 单后端语义的存在理由正是证据详情对象级数据范围校验（快照账本 account_id → owner_team/region 校验）不跨账号放大。联邦必须正面解决而非绕过：按 `owner_team+regions(排序)` 指纹分组，仅同组后端合并——组内成员校验语义等价，安全性与 v1 严格等同；跨组后端不查询不合并，`cross_scope_backends_not_federated` 如实披露。严格相等是唯一天然安全的合并条件（含 regions 空与非空差异）；运营侧受益前提是多后端配置一致的 owner_team/regions（典型为均空）。
- **编排**：确定性序（provider/account_id）分组，首个含可查询后端的组为联邦组（组内全不可查回退下一组，与 v1 逐账号探测兼容）；组内全部真实后端逐一查询，条目采集时打 `backend_provider/backend_account_id` 逐条归属；跨后端去重（同秒+同级别+同正文，确定性序先入者优先）；级别过滤/关键字排序/截断从逐后端终态上移为对合并集全局生效——ranked 模式下高信号条目不因后端顺序被挤掉（联邦价值核心）；非 ranked 旧模式按后端序合并全局截断（较弱路径如实登记）。
- **失败隔离语义保持并扩展**：整后端失败不拖垮联邦——有条目则 ok+`some_backends_failed`+逐后端账本标 failed；零条目+任一失败=error（v1"不伪装确定无日志"的联邦扩展）；`query.backends[]` 逐后端账本（provider/account_id/status/entries/queries）供回放审计。
- **主归属**：账本 account_id=确定性序第一个贡献后端（空结果为第一个成功后端），组内校验等价所以任一成员皆可；条目级归属才是精确来源。
- **范围边界如实登记**：联邦只覆盖应用日志；应用指标/调用链采集器仍单后端快照（各自语义不变）。
- **测试**：原 15 例语义兼容迁移+新增 6 例联邦专项（同组合并/跨组拒绝/region 差异拒绝/跨后端去重/失败隔离/组回退）；旧 `SingleBackendDoesNotProbeLaterAccounts` 按 F6c 意图翻正为联邦阳性测试。
- **验证**：`go build`、Go 全量测试、架构检查通过；纯后端变更无前端/迁移影响。未经真实多后端环境联调（无 Docker daemon），现场验收留 dev。

## 批次 J1 文档漂移修复登记（2026-12-14，文档驱动完成度复核第六轮）

- **触发**：用户文档更新后的完成度复核第六轮。复核结论：主线证据完备性 P0-1~P2-2、数据范围收口、F 系列（MFA/Zabbix/联邦/审计导出/Provider UI）全部代码落地；`go build` 与 Go 全量测试本轮实测全绿。但 F4-F6d 批次只同步了一手契约，索引/二手文档面产生新一轮漂移，按"先修问题点再推主线"决策先行修复（本批次为纯文档变更，无代码改动）。
- **修复明细（6 处计划项 + 扩展扫描 8 处新确认）**：
  1. 根 README 模块矩阵 Identity 行"MFA 未落地"翻正（F6d 已全链路落地）；
  2. 迁移基线 0105→0107：README 迁移表头与 `0106`/`0107` 两行补齐；demo-flow L553、release-checklist L24、README.demo L109 同步——**F4/F6d 只更新了 migration-contract，四处基线全部遗漏，与 Z1/A 轮同一复发模式**；
  3. 验收清单 §7 L608"Audit 无专用 E2E"翻正（`e2e-audit.ps1` 2026-12-07 已落地）并更新 CSV 语义为服务端全量导出（F6a）；§8 结论模板 Audit 行同步；
  4. 验收清单 9.1.2"当前不访问外部服务"翻正（checker 真实探测 2026-12-04 起逐批落地）；
  5. ops/cloud-observability-contract.md §4.5  checker 表翻正：标题"全部为字段级 checker"自相矛盾删除；signoz/prometheus 行"不访问外部服务"按 probeSigNozVersion/probePrometheusBuildinfo 代码事实翻正；补登 loki/elasticsearch/zabbix 三行（批次 7c/7d/F6b 真实探测一直未入表）；
  6. 根 README"更多告警源"行补 F6b Zabbix API 拉取；
  7. （扩展）ops/README.md 与 internal/identity/README.md 两处"MFA 未落地"翻正；
  8. （扩展）docs/AI运维平台整体流程与调用关系.md L163"checker 当前不访问外部服务"翻正；
  9. （扩展）根 README Integration 行翻正——agency 仍占位讹误（N5a IAM token 真实探测已落地）、密钥轮换 v1（N5b）未反映；
  10. （扩展）internal/audit/README.md、ops/README.md 两处 CSV 1000 硬顶旧语义翻正为 F6a 服务端流式导出；
  11. （扩展）web/src/api/README.md Audit 节四处严重漂移翻正——`downloadAuditExport`/`exportFilename` 端点表缺失补登、"CSV 浏览器生成实际最多 100 条/无服务端导出或独立导出审计"旧语义、资源类型快捷选项"不一致仅登记"（2026-12-04 已对齐）、"无专用 Audit E2E/前端 Vitest"（均已落地）；
  12. （扩展）internal/integration/README.md Provider 清单与 auth 矩阵补齐 loki/elasticsearch/zabbix（批次 7c/7d/F6b 一直缺位）、checker 形态行与探测测试覆盖行翻正；
  13. （扩展）internal/alert/README.md"Zabbix 没有对应专用拉取 Adapter"翻正（F6b event.get 拉取已落地）；
  14. （扩展）验收清单 5A.4"CSV 100 条上限仍需专项验收"与 ops/audit-contract.md §验证节同类残留翻正为服务端导出语义；
  15. （扩展）根 README Alert 模块行补 Zabbix API 拉取。
- **复发模式登记**：迁移基线漂移（README/demo-flow/release-checklist/README.demo 四处）已是 Z1/A/J1 第三轮复发——凡新增迁移的批次，迁移契约同步外的四处基线必须纳入该批次检查单；本轮起在批次验证纪律中显式登记。
- **验证**：扩展扫描 grep 机械比对——"MFA 未落地"/"不访问外部服务"/"无专用 E2E"/"1000 条硬顶"/未来日期讹误全域清零（documentation-review 历史登记除外）；本轮纯文档变更，未跑 go test/前端构建。

## 批次 J2 登记（2026-12-14）：前端测试边界翻正 + web/src/api/README.md 全面漂移修正

### 背景与范围坍缩

原计划补 `request.ts`/`consumeSSE` 专项 Vitest。复核发现 **`request.spec.ts`（19 例）与 `sse.spec.ts`（12 例）已于批次 1（2026-12-09，commit 7ab9ede4）落地**，覆盖统一响应解包、200 非 OK 拒绝、401 单次刷新重放、403/503 提示、两类 409 静默、CSRF 双提交自愈重试、SSEParser 跨分片/CRLF/多行 data/flush、consumeSSE 端到端/中断/abort——登记滞后而非测试缺口。批次性质由此转为纯文档漂移修正。本轮实测 `npx vitest run` 57 文件 501 例全绿。

### documentation-review.md 翻正（2 处）

- §25 验证边界行：`request.ts 无专项 Vitest`/`sse.spec.ts 7 个用例 consumeSSE 间接覆盖`/`CSRF 自愈重试暂无专项` 三处 strikethrough 翻正，注明批次 1 已落地、登记滞后。
- §6 队列 item 5 同步翻正。

### web/src/api/README.md 翻正（23 处，机械比对核实）

按"逐条 grep 源码核实后翻正"执行，未核实条目不动：

**request/SSE/AI 对话节（7 处）**：request.ts 专项 19 例；sse.spec.ts 12 例构成；SSE 使用方补 execution-resources.ts（W2a）；浮层排队 sessionStorage 持久化（chatQueuePersistence，2026-12-07）；会话交互五项差距（归档输入拦截/生成中禁切模型/详情手动刷新/重试分流）全部翻正；内置只读工具 9 → 17 个（P1-5/P1-6 口径对齐契约 §6）；重试 key 语义翻正为降级换键/中断复键分流。

**AI 配置节（3 处）**：ProviderManager headers 编辑器/测试连接探针/健康列与 ToolConsole 对象字段/动态确认提示（批次 F4/F4d）翻正；工具目录按 me/ai-tool-permissions 角色实授渲染（F4d）；`/tools/invoke` 审计 success/denied/failure 分流 + Provider CRUD 操作审计已落地。

**知识/记忆管理节（2 处）**：KnowledgeManager 审核人/创建者展示、popconfirm、min_cases 入参；MemoryManager 五维筛选/offset 分页/详情 session_id 均翻正。

**Dashboard 节（3 处）**：degraded 数组（W4a）/score_degraded（W6）；owner_team 数据范围收口（批次 2/Z4，ai_focus 缓存键含范围指纹）；独立 E2E + metricCardsLogic Vitest。

**Asset Sync 节（1 处合 3 项）**：数据范围收口、三个独立生命周期审计 action、周期 reaper 装配（sync_reaper.go + cmd/api StartReaper）全部翻正（2026-12-04 落地）。

**Runbook/Execution 节（5 处）**：步骤模型 command_spec_id/medium_selector 与 Runbook→Agent 展开已落地（批次 N）；Runbook 独立 Vitest 三文件；执行拒绝入口（API+UI）落地、通用取消仍无（仅 rollback cancel）；execution-resources.ts 封装日志/Medium/CommandSpec；/executions/resources 管理页落地（租约视图仍无、代理创建走 bootstrap token 自注册）；Agent 任务 execution_created/started/finished 三事件回写已落地（dispatch_service.go）。

**Inspection 节（5 处）**：schedule 调度 worker 装配（scheduler.go，2026-12-04）；run/建议流转通知接线；Run 取消 API+UI；采集口径演进（resource_types→namespace 映射、已验证观测别名层逐服务采集、payment-service 占位 2026-12-05 起废除）；建议转执行封装+页面入口、策略编辑/启停/采纳/忽略、policyFormLogic Vitest。

**Integration 节（1 处）**：agency_name/domain_name 页面配置已落地（CredentialMaterialFields.vue）。

### 核实后维持不变的条目（避免误翻正）

- 本地用户创建/身份源配置/认证审计查询无专门 UI（L87）——核实无 createUser 封装，准确。
- Dashboard 无专门错误 Alert（L113）——核实准确。
- Observability 四公共路由无对象级数据范围（L448）——与契约 §5（L316）一致，准确。
- 拓扑无独立 E2E——核实无 e2e-topology 脚本，准确。
- EVS 详情增强未支持、pending_execute/running 无通用取消、租约视图未做、代理 UI 无手工创建、inspection Run 时间线/通知配置 UI 未做、agent_profile/notification_policy_id 仍只是配置——均核实准确保留。
- AnswerCard allowed=true 非 ok 原因展示缺口（AnswerCard.vue toolTooltip 只对 !allowed 拼 reason）——准确保留。

### 验证

- 全部修改以 python 精确字符串替换执行，每处替换前验证原文唯一命中；关键段落替换后复读确认衔接正确。
- `npx vitest run`：57 文件 501 例全绿（2026-12-14 本轮实测）。

### 方法论教训

Z1 教训复现确认：**"测试缺口"类登记必须在批次验收时同步翻正**，否则登记本身成为新的漂移源。本轮 23 处修正中约半数根因是 2026-12-03~09 各批次落地后未回写 web/src/api/README.md——该文件是前端 API 权威索引，今后凡前端行为/封装/测试边界变更的批次，验收清单应包含"README 对应行已同步"检查项。

## 批次 J3 登记（2026-12-14）：Agent 租约续租 API 闭环（契约先行）

### 契约先行

`ops/execution-agent-contract.md`：新增 §7.2 续租节（语义全量登记），原 7.2/7.3 重编号 7.3/7.4；§7.1 响应补 `expires_at`/`lease_ttl_seconds`；状态表/§8 生命周期/未闭环登记三处"无续租"翻正；§9 审计表补 `lease_renewed`；同文件复核发现的两处漂移一并翻正（"Agent lease/result 不写 Alert execution_started/finished"实际批次 13 前已落地；"Medium/Agent 无管理路由"实际 PATCH update+enable/disable+tokens 管理面已落地）。

### 实现

- **续期语义**：`new_expires_at = min(now + lease_ttl, created_at + lease_max_lifetime)`——续租时刻起算不累加；最大生存期上限 `execution.lease_max_lifetime_seconds`（默认 86400=24h）防卡死 agent 无限持约；最后一次续期截断到上限点（部分续期）。
- **竞态设计（本批次关键）**：双向原子条件守卫——`LeaseRepository.RenewActive`（`status='active' AND expires_at > now` 零行即拒，续租绝不复活已回收租约）+ 对称加固 `ReleaseIfExpired`（worker 回收扫描-更新窗口内被续期的租约零行命中，跳过全部复位簿记，回收绝不覆盖有效续期）。
- **校验口径**：与日志/结果一致（validateLease 复用）——非本人租约 403、非 active/过期 409、上限到达 409（message 含 max lifetime）；成功写 `lease_renewed` 审计（频率对齐心跳审计既有口径）；不推进任务/步骤状态、不回写告警时间线。
- **Agent 侧（internal/agentruntime）**：执行期后台续租协程，节奏 `min(lease_ttl/2, 30s)` 下限 1s、旧服务端缺字段回退 60s；确定性租约丢失（409 FAILED_PRECONDITION）立即 context kill 在途命令并以 failed 尽力回报（不扩大崩溃恢复语义外的重复执行窗口）；瞬时失败不 kill 下一 tick 重试；`IsLeaseLostError` 精确分类。
- **装配**：`cmd/api` SetLeaseMaxLifetime 接线；config.example.yaml 补 `lease_max_lifetime_seconds: 86400`。

### 测试（全部新增，17 例）

- application 6 例：成功续期（仓储推进+审计断言）/异 agent 403/过期 409/上限到达 409/部分截断/竞态回收零行（racyLeaseRepo 模拟扫描-续期竞态，断言回收租约不复活）。
- lifecycle 1 例：扫描快照后被续期的租约 reap 跳过（步骤保持 running、无 lease_expired 审计）。
- agentruntime 4 例：IsLeaseLostError 分类/kill-on-lost/瞬时失败容错重试/续租节奏推导。
- handler 3 例：绑定 400/dispatch 未装配 503/agent_id 不匹配 403。

### 关联翻正

- `internal/execution/README.md` 状态表 7 行 + §5.4/§5.5 翻正（Agent 控制面/日志前端/告警时间线/Medium 管理面/Runbook 展开/状态机拒绝按钮/续租与 worker）。
- 验收清单 9.5.7 续租已落地口径更新。
- `scripts/e2e-execution-agent.ps1` 补续租覆盖：租约响应字段断言/续租 expires_at 不倒退/异 lease_id NOT_FOUND/结果落账后续租 FAILED_PRECONDITION；PSParser 语法校验通过、UTF-8 BOM 保持；活体执行留 dev。

### 验证

- `go build ./...` 通过；`go test ./cmd/... ./internal/... ./pkg/...` 全绿（2026-12-14 本轮）；`go vet` 干净；本批次文件 gofmt 干净（cmd/api/main.go 等处存量 import 序偏差未顺手改）。
- `python scripts/check_architecture.py` 通过（无新增超限文件）。

### 诚实边界

- 续租审计为每租约 ≤30s 一条（执行期），频率口径与既有心跳审计一致；如审计量成为问题应整体评估高频审计采样，不单独对续租破例。
- 混合版本部署（新 agent + 旧服务端）续租 404 按瞬时失败重试，行为退化为 J3 前语义（到期回收），不产生错误 kill。
- lease 行 created_at 由 GORM hook 维护，上限口径依赖该不变式。

## 批次 J4 登记（2026-12-14）：介体维度组合匹配 + 确认时介体覆盖（契约先行）

### 契约先行

`ops/execution-contract.md` §5.1 登记维度组合匹配语义（通配规则+精确命中优先排序+显式路径相干性校验+迁移注意）、§5.3 登记确认时介体覆盖（适用边界/校验/簿记/审计）；`ops/runbook-contract.md` §2 medium_selector 补 region/network_zone 维度与统一匹配语义；`ops/execution-agent-contract.md` §8 "未落地"登记翻正、介质列表契约补 command_spec_id 过滤参数。

### 关键语义决策（登记防再漂移）

- **通配语义**：维度约束为空不过滤；约束非空时介体同名字段为空=通配（维度未标注存量介体保持 J4 前行为），非空必须精确相等。运维为介体补标维度即获得隔离，无停机迁移——这是对"严格相等"替代方案的明确取舍：严格语义会让告警驱动任务（自带 environment）在存量未标注部署中全部 412，属破坏性行为变更。
- **排序**：维度精确命中数多者优先于既有 online/槽位/创建时间次序——显式标注且精确命中的介体优先于通配介体；三路径（自动选择/Runbook selector）统一。
- **确认覆盖不重估风险**：任务风险在创建时分类并向确认人展示，覆盖只改派执行位置；介体 max_risk_level 只需容纳任务既有 risk_level。
- **覆盖边界**：仅 agent 模式、单 forward 步骤、非 Runbook 展开任务——跨介体 DAG 的整体改派语义不成立（批次 13 后步骤介体是路由事实，各有物化）。
- **原子性**：步骤介体（路由事实）+任务介体（簿记面）+状态 CAS 同事务（`UpdateStepMediumAndTransition`，RollbackTransactor 同模式精益端口）；分步写入的崩溃窗口会导致展示介体与实际派发介体背离，不接受。
- **Runbook selector 语义变化如实登记**：environment 从 DB 层严格相等改为统一通配语义（空介体维度不再被误排除）。

### 实现

- 共享维度判定 `medium_dimensions.go`；`selectMediumForSpecWithDimensions`（原方法委托保兼容）；`resolveMediumBySelector` 重写为内存维度匹配+统一排序；`CreateTaskInput` 补 Region/NetworkZone（持久化进 parameters 供确认时相干性校验，避免迁移）；显式 medium_id 路径冲突 412 如实失败。
- 确认覆盖：`ConfirmTaskInput.MediumID`→validateMediumOverride（模式/Runbook/单步/规格兼容/风险容量/维度相干六道闸）→事务端口；审计 `medium_override{from,to,risk_level}`；修复自审发现的 tx 失败 nil 解引用风险。
- 介质列表 `command_spec_id` 规格兼容过滤：MediumService 装配 spec reader，内存过滤+内存分页（total 反映过滤后），供确认页选择器。
- 前端：确认弹窗介体选择器（`canOverrideMediumAtConfirm` 纯逻辑入 composables，默认当前介体，仅在改选时提交 override）；Runbook StepEditor 补 region/network_zone 输入；execution.ts confirm/listExecutionMedia 扩展。
- **规模治理**：`cmd/api/main.go` 本批次 +2 行越 800 硬上限，按 wire_mfa 先例抽 `wire_execution.go` 执行装配块（net -10 行）；`task_service.go` 798 行贴线，Confirm/rejectTask 用例内聚迁 confirm_medium_override.go（716 行）。存量 import 序偏差（wire_mfa.go 等）未顺手改。

### 测试（新增 13 Go 例 + 10 Vitest 例）

- application 12 例：维度判定矩阵 7 用例/通配/混合；自动选择维度排除 412+原因/通配命中/精确优先排序+审计 dimension_exact_hits；显式路径维度冲突 412；Runbook selector region 精确/冲突/zone 通配/environment 通配语义变化；覆盖成功（任务+步骤双写+审计 payload）/维度冲突拒/风险容量拒/非 agent 与 Runbook 拒/无覆盖不触校验；介质列表规格过滤（未装配不可用/兼容判定/内存分页 total）。
- Vitest：`canOverrideMediumAtConfirm` 边界 6 例 + 物化参数读取 3 例 + runbook selector 维度组装 1 例。
- E2E：`e2e-execution-agent.ps1` 补介质兼容过滤断言/显式维度冲突创建拒绝/dev 覆盖 412/合法覆盖任务+步骤介体原子切换断言；PSParser 语法校验通过、BOM 保持；活体执行留 dev。

### 验证

- 前端 57+ 测试文件全量 Vitest、`npm run build`（vue-tsc+vite）通过；Go 全量 `go test ./cmd/... ./internal/... ./pkg/...` 全绿；gofmt 本批次文件干净；`check_architecture.py` 通过（6 存量例外不变）。

### 诚实边界

- 介质规格兼容过滤为内存实现，依赖介体规模是运维小集合（≤500 上限截断）；大规模化需改 DB 层过滤，届时 total 语义不变。
- 确认覆盖不写独立审计动作，并入 confirm 审计 payload（medium_override 字段）——与既有 confirm 审计粒度一致。
- 低风险 agent 任务直达 pending_execute 不经确认页，覆盖能力对其不适用（契约边界内）。
- 巡检转执行/AI 创建入口未传 region/network_zone 约束（入参就绪、调用方未用）；维度数据的资产/告警派生联动是后续批次候选。

## 批次 J5a 登记（2026-12-14）：`assets.get` 只读工具（契约先行）

### 契约先行

`ops/ai-contract.md` §10.12.1 新增 `assets.get` 全量语义（内置只读工具总数 17 -> 18）：asset_id 精确 / keyword 模糊二选一，limit 默认 5 最大 10；返回 CMDB 应用/资源详情（含非云资源），与 `resources.list`（仅 cloud_sync 发现）定位互斥不重叠。

### 数据范围口径（与 resource.analyze 同一姿势）

- 账号关联资源对象级校验（owner_team + region），`authz/accountScopes` 未配置时 fail-closed；
- 手工资源/应用无账号归属，与管理 UI 口径一致全员可读；
- asset_id 模式范围拒绝返回 `permission_denied`；keyword 模式范围被拒对象剔除而非报错（清单语义）。

### 实现要点

- 资产应用层 `GetAssetDetailsForAgent`：asset_id 资源优先（业务 ID 全库唯一）未命中回退应用；keyword 模式应用+资源合并、应用排前、各自名称字典序、keyword 检索字段口径与既有分页查询一致；
- 仓储新增 `SearchByKeyword`（应用/资源各一）：跨全部资源不限定应用/来源（手工资源必须可命中），LIKE 通配符按 `escapeLikePattern` 转义，确定性排序 `name ASC, id ASC`；
- 输出结构白名单化：`AgentAssetDetail` 无 labels/私网 IP 字段，结构上不可能泄露（labels `json:"-"` 边界与私网 IP 不回显约定保持）；
- 迁移 `0108` 种子 `read_only` 工具权限绑 admin；`pkg/database` 迁移守门测试常量同步；
- 登记路径澄清：Agent Loop 白名单真实来源是 `chat_tool_registry.go`（非仅 builtin.go）；`internal/ai/README.md` §4.2 翻正该口径并补 P1-5/P1-6 登记路径说明（存量漂移顺带修复）。

### 验证

- 新增测试：参数校验 1 例（`TestBuildAssetsGetQueryValidation`）、资产用例 6 例（`TestGetAssetDetails*`）、适配器 4 例（`TestDetailAdapter*`）；
- `go build ./...` 通过；Go 全量 102 包退出码 0；`check_architecture.py` 通过（6 个既有例外不变）；`pkg/database` 迁移守门测试同步 0108 后通过。

### 登记翻正

- 迁移基线四处同步 0108：`README.md`、`ops/migration-contract.md`、`docs/release-checklist.md`、`docs/demo-flow.md`；
- `web/src/api/README.md` 工具计数 17 -> 18；验收清单 9.15.1 种子清单 + 新增 9.15.9（assets.get 验收行）。

### 遗留边界（不改语义）

- keyword 模式超额拉取 3 倍再按范围过滤，极端情况下命中数可能少于 limit（清单语义下可接受，契约已登记）；
- `logs.search`、`changes.list`、`cloud.*` 仍在推迟清单（批次 J5b-d 处理）。

## 批次 J5b 登记（2026-12-14）：`changes.list` 只读工具（契约先行）

### 契约先行

`ops/ai-contract.md` §10.12.1 新增 `changes.list` 全量语义（内置只读工具总数 18 -> 19）：自由浏览变更单，参数 application_id/keyword/status/risk_level/change_type/days（默认 7 最大 30）/limit（默认 10 最大 20），区别于 `changes.query` 的证据锚点定点补查（无溯源约束）。顺带修复 J5a 遗漏：白名单枚举段落补 `assets.get`。

### 数据范围"统一口径"的定义（本批次核心决策）

契约推迟原因是"变更类对象仍无统一口径"。调研事实：变更模块 UI/API（`app:changes:read`）本身即**静态 RBAC、无对象级数据范围**——`Change` 实体不携带 owner_team/region/tags 等范围元数据。因此口径定义为**与变更管理 UI 完全同口径**：工具权限即授权边界，不为底层对象发明 UI 都没有的范围语义；未来变更模块引入收口时经同一 Service 层自动继承。契约如实登记该边界，不夸大收口。

### 实现要点

- 变更仓储 `Filter` 扩展 `ActiveFrom/ActiveTo` 活动重叠窗口：`created_at/scheduled_at/finished_at` 任一落入窗口即命中（创建较早但窗口内执行的变更不漏判）；不做状态剔除（draft/cancelled 可见，与 UI 清单口径一致）。
- **SQL 优先级陷阱修复**：OR 组外层括号显式——GORM 多 Where 以 AND 连接但不自动包裹单表达式，不加括号会让 scheduled/finished 条件逃出 status 并列过滤；DryRun 钉值测试锁定该不变量（`TestActiveWindowOverlapGroupedWithParens`）。
- 输出白名单：change_id/title/type/risk/status/应用归属/version/owner_name/关键时间；**不返回** description/发布计划/回滚方案/变更报告/AI 风险分析自由文本（清单语义即摘要，明细深查留 UI）。
- 变更枚举集合在 AI 侧复制字面量（避免 AI application 反向依赖变更域，契约评审同步演进）。
- 装配内聚进 `wireAIEvidenceAugmentations`（main.go 798 行贴线，接线归位既有证据增强函数并传证据超时）。
- 迁移 `0109` 种子 `read_only` 权限绑 admin；守门测试常量同步。

### 验证

- 新增测试：参数校验 1 例（`TestBuildChangeListQueryValidation`）、适配器 3 例（`TestListAdapter*`）、仓储 SQL 钉值 2 例（`TestActiveWindow*`）；
- `go build ./...` 通过；Go 全量测试退出码 0；`check_architecture.py` 通过（6 个既有例外不变）。

### 登记翻正

迁移基线四处同步 0109；`web/src/api/README.md` 计数 18 -> 19；`internal/ai/README.md` builtin 计数 10 -> 11 + 合计 19；验收清单 9.15.1 种子清单 + 新增 9.15.10。

### 遗留边界

- keyword 过滤含 description 匹配（与变更 UI 搜索一致），但输出不回显 description；
- `logs.search`、`cloud.*` 仍在推迟清单（批次 J5c/d 处理）；
- 重叠窗口为仓储层 SQL 过滤，变更量大的租户下窗口扫描成本随数据增长——量级变化时在契约评审中评估索引/物化策略。

## 批次 J5c 登记（2026-12-14）：`logs.search` 只读工具（契约先行）

### 契约先行

`ops/ai-contract.md` §10.12.1 新增 `logs.search` 全量语义（内置只读工具总数 19 -> 20）：自由日志检索，参数 account_id（可回退资源上下文）/service/keyword/trace_id/min_severity/minutes（默认 60 最大 1440）/limit（默认 10 最大 20），区别于 `logs.query` 的工作负载+证据锚点定点补查（无溯源约束）。

### 关键事实与决策

- **权限种子既存**：`logs.search` 自 migration `0002` 起即有 `read_only` 种子并绑定 admin——契约"种子不代表本地实现"的登记对象。本批次只补本地实现，**不需要新迁移**（与 assets.get/changes.list 不同）；契约表格如实标注"0002 既有种子补齐本地实现"。
- **执行路径复用**：经 Observability `QueryService.SearchLogs`（与日志搜索 UI 同一取数路径），按账号 capability 路由真实 provider（华为云 LTS/signoz）；agency 委托认证不支持（与 metrics.query 同口径）。
- **数据范围**：与 `metrics.query` 同一姿势——账号解析 + owner_team/region 对象级授权 + fail-closed。
- **脱敏与体积边界**：`message` 单条截断至 200 字符（rune 口径，`…` 结尾 + `truncated` 标注）；**不返回 labels**；limit 上限 20 即体积硬顶。日志内容是用户数据，提示词明确要求模型引用保持原文口径。

### 实现要点

- 端口 `LogSearchPort` + 适配器 `LogSearchAdapter`（镜像 `CollectorAdapter` 的账号解析/授权/超时三段式）；
- 窗口语义：`minutes` 回看 `[now-minutes, now]`，由适配器换算 unix 时间窗；
- `MinSeverity` 使用 domain 预留的 AI 专用字段（不由公共 HTTP 接口绑定）；
- severity 枚举大写归一化后校验。

### 验证

- 新增测试：参数校验 1 例（`TestBuildLogSearchQueryValidation`）、适配器 4 例（`TestLogSearch*`：截断/窗口换算/范围拒绝/agency/降级）；
- `go build ./...` 通过；Go 全量测试退出码 0；`check_architecture.py` 通过（6 个既有例外不变）。

### 登记翻正

`web/src/api/README.md` 计数 19 -> 20；`internal/ai/README.md` builtin 计数 11 -> 12 + 合计 20；验收清单 9.15.1 种子清单 + 新增 9.15.11；迁移基线不变（无新迁移）。

### 遗留边界

- main.go 797 行逼近 800 硬上限——批次 J5d 接线前必须做装配 consolidation；
- chat_tool_params.go 659 行持续增长（每工具 +60~90 行），J5d 后评估按工具拆分；
- `cloud.*` 系列仍在推迟清单（批次 J5d 处理）。

## 批次 J5d 登记（2026-12-14）：cloud.* 系列关闭（泛化映射 + `traces.search` / `topology.get`）

### 契约先行与核心裁决

`ops/ai-contract.md` §10.12.2 重写关闭推迟。重启前提核对：真实 logs/traces provider 已落地（signoz 日志/链路/拓扑、loki/elasticsearch、prometheus、华为云——原"traces/topology 仍为 fake"登记已过时）；账号数据范围联动已落地。两条件均满足。

**"泛化/别名路由，不另起炉灶"的裁决**：cloud.* 五个规划命名不注册独立工具、也不建别名路由。理由：别名会让同一能力以两个名字进入白名单，轮内去重按 tool_code+params 计算被绕过浪费取数预算，且模型只见提示词教授的专门命名，别名零增量价值。裁决为泛化已实现 + 命名映射登记：

- `cloud.resources.list` → `resources.list`（既有）；`cloud.metrics.query` → `metrics.query`（既有）；`cloud.logs.search` → `logs.search`（J5c）；
- `cloud.traces.query` → 本批次新工具 `traces.search`；`cloud.topology.get` → 本批次新工具 `topology.get`（内置只读工具总数 20 -> 22）。

### 实现要点

- 两工具镜像 J5c 模板：QueryService.QueryTraces/QueryTopology（与观测 UI 同一取数路径），账号解析+agency 排除+对象级授权+超时四段式；共通预检提取 `authorizeAccount` 共享。
- **IP 泄露边界**：`IncludeSpanAttributes` 恒 false、输出结构无 Attributes 字段（编译期保证 server.address 不进 Prompt/日志/审计，adr 决策 4 同口径）；拓扑不返回 node labels。
- 拓扑体积硬顶：节点 50/边 100 截断 + `truncated=true`（导航语义非全量导出）。
- **装配 consolidation**：`wireAIObservabilityTools` 集中装配三观测工具（依赖完全相同），main.go 维持 797 行未突破。
- 迁移 `0110` 双工具种子；守门测试常量同步。

### 验证

- 新增测试：参数校验 2 例（`TestBuildTraceSearchQueryValidation` / `TestBuildTopologyGetQueryValidation`）、适配器 4 例（白名单/窗口/范围拒绝/体积截断）；
- `go build ./...` 通过；Go 全量测试退出码 0；`check_architecture.py` 通过（6 个既有例外不变）。

### 登记翻正

迁移基线四处同步 0110；`web/src/api/README.md` 计数 20 -> 22；`internal/ai/README.md` builtin 计数 12 -> 14 + 合计 22；验收清单 9.15.1 种子清单 + 新增 9.15.12；§6 表格 cloud.* 行加注实现映射。

### 遗留边界

- chat_tool_params.go 754 行、chat_service.go 716 行持续增长——后续批次（J6 之后）若再加工具必须先拆分；
- `execution.tasks.propose` 工具化仍按 §10.12.3 推迟（执行类边界，不在本轮范围）；
- J5 系列至此全部关闭：5 个自由查询工具落地 + cloud.* 裁决归档。

## 批次 J6 登记（2026-12-14）：E2E 覆盖补齐（记忆跨用户 + 工具管理面专项 + 登记翻正）

### 调研结论：缺口大面积坍缩为登记过时

逐条核验脚本现状后确认，原登记的四项缺口中三项已名存实亡：

- **知识 E2E 缺口全部过时**：`e2e-ai-knowledge.ps1` 自批次 N6/X7 起已覆盖 viewer 403（`batch N6: viewer role cannot manage knowledge`）、编辑回草稿（`batch X7: editing an active item reverts it to draft`）、低效自动停用（`batch N6: low-quality item auto-disables`）、聚合幂等（`batch X7: repeated aggregation is idempotent`）——脚本演进后登记从未翻正。
- **记忆管理列表缺口过时**：`e2e-ai-memory.ps1` 自 N6 起直接核对管理列表唯一性/quality_score/status（验收 9.9.1 注记同样过时）。
- **图片链路部分过时**：多模态注入已有 AI E2E（agent-loop 与 knowledge 双脚本断言 content parts 到达模型）；真正剩余空白只有分享页浏览器渲染侧，超出 PowerShell harness 能力，按 UI 层留 dev。

### 实际补齐（两项真实空白）

1. **9.9.5 跨用户隔离**（`e2e-ai-memory.ps1` 插入段）：创建第二用户并绑定 **admin 角色**——viewer 无 `app:ai:chat` 无法提问，且检索按 user_id 收口与角色无关，特权用户零命中是更强验证姿势。断言第二用户同上下文提问零 memory_case 引用；插入点选在案例 active 窗口内（两次 invalid 退役之前），避免退役态使断言平庸化。「日志不含案例摘要」如实标注为运维侧观察项。
2. **9.7.16 工具管理面专项**（新脚本 `e2e-ai-tooling.ps1`，三段）：
   - Provider CRUD 生命周期：创建带密钥→列表 `has_api_key=true` 且无明文泄漏→更新省略 api_key 密钥保留→删除消失；
   - 直接 invoke：`alarm.analyze`（read_only）正路径 allowed=true/mode/provider 回显；`nonexistent.tool` 未绑定拒绝带 reason；`execution.tasks.dispatch`（deny 模式种子）confirmed=true 仍拒绝；缺失 provider NOT_FOUND；审计 success/denied 分行核对；
   - 角色工具绑定：viewer 角色基线备份→绑定 alarm.analyze→PUT 响应/admin GET/viewer 用户 me 端点三处反射→恢复原绑定，finally 安全网兜底恢复。

   关键设计事实：type b 直接 invoke 经 chatExecutor 走 `/chat/completions`（mock 已支持），type a 才走 `/v1/tools/invoke`；`execution.runbook` 种子 allow_confirm=TRUE 意味着允许未确认调用，不能用作确认门拒绝反例——deny 模式种子才是稳定的拒绝反例。

### 验证方式与边界

- 双脚本经 `System.Management.Automation.Language.Parser` 语法解析零错误；UTF-8 BOM 保留（PS 5.1 中文必须）。
- **活体执行留 dev**：脚本需运行中 API + dev 环境 mock，本批次只完成脚本与文档，执行结果待 dev 环境验收后记入。
- 验收清单翻正 4 处（9.9.1 注、9.9.5 行、9.7.16 行、脚本目录 7.2.1 节+memory 注释）。

### J 系列批次至此全部关闭

J1 文档漂移修复、J2 前端测试边界翻正、J3 租约续租 API、J4 介体维度匹配、J5a-d 只读工具系列（内置只读工具 17→22）、J6 E2E 补齐。剩余留 dev 项不变：真实云账号联调、Docker/live 链路、浏览器级 UI 渲染验证。

## 批次 K1 登记（2026-12-14）：第七轮复核文档漂移修复（J5 批次收尾 grep 半径遗漏第四次复发的收口）

### 背景

第七轮全量复核（代码基线 `2eb4e827`）发现 J5 批次收尾的 grep 半径遗漏再次复发：工具计数、引擎 v2 语义、已修复能力、迁移基线、验收清单内部矛盾五类漂移散布在 12 个文档中。本批次为纯文档修复，不改任何代码行为。全部修改以 Python 精确字符串替换执行（每处替换前验证原文唯一命中），完成后做全文档面 grep 复扫清零。

### 修复清单（按类别）

**A. 工具计数与工具链漂移（14 处）**

- `README.md` 模块表：17 个 -> 22 个对话只读工具；「无直接 invoke 专项」-> `e2e-ai-tooling.ps1` 已落地（批次 J6）。
- `docs/AI运维平台调用关系图.md`：mermaid 图「执行 8 个内置只读工具之一」-> 22 个并标注契约出处。
- `docs/AI运维平台整体流程与调用关系.md`：两处 9 个 -> 22 个；「类型 b 模型回答或 tool_requests」-> 原生 tool_calls（批次 4.2 死协议措辞一并清除）。
- `docs/demo-flow.md`：8D.6/8E.6 两处 9 个 -> 22 个。
- `ops/ai-contract.md` 内部自相矛盾四处：§8.2（8 个 + 「仍无直接 `/tools/invoke` E2E」-> 22 个 + J6 专项已落地）；§10 消息流白名单、§10.12 引子工具范围扩展、§10.16.2 白名单表、§10.16.3 提示词描述——均补 J5 泛化观测五工具（`assets.get`/`changes.list`/`logs.search`/`traces.search`/`topology.get`）；§10.12 引子与 §10 状态段的「cloud.* 仍推迟」-> 已经泛化映射裁决关闭（§10.12.2）。
- `docs/AI运维平台技术架构设计.md` 推迟清单同步关闭口径。
- `internal/ai/README.md` §8.4：「白名单固定为 9 个本地只读工具（清单以 `toolgateway/builtin.go` 为准）」-> 22 个 + 循环内清单以 `chat_tool_registry.go` 注册表为准（计数与出处双重漂移，批次 J5a 修 §4.2 时遗漏此节）。
- `docs/ai-assistant-memory-roadmap.md` §10 实施顺序：「日志/变更类工具与 cloud.* 仍推迟」-> 关闭口径。

**B. 引擎 v2「强制收敛」语义漂移（10 处）**

批次 4.2 退役机制的死措辞散布：`docs/AI运维平台整体流程与调用关系.md`（编排形态 + 关键点）、`docs/AI运维平台调用关系图.md`（mermaid + 注记）、`docs/demo-flow.md`（8E.6）、`ops/ai-contract.md` 四处（§10.16 `loop_rounds` 注、§10.20.3 多模态携带范围、§10.22 输出上限作用范围与裁剪重估算时机）、`internal/ai/README.md`（§10 图片流程图）、`docs/ai-quality-evaluation.md` 三处（强制收敛率指标行标注退役、排障日志关键字、agent_loop_exhausted 含义）、`docs/ai-assistant-memory-roadmap.md`（预算行）。统一改为「轮数耗尽未产出最终文本直接 degraded/agent_loop_exhausted」的 v2 口径。

**C. 已修复能力漂移（6 处）**

- 会话级串行锁：`docs/AI运维平台整体流程与调用关系.md`、`internal/ai/README.md` §8.3 两处「没有会话级串行锁」-> 2026-12-04 PG advisory lock 已落地。
- 同步超时：`docs/AI运维平台整体流程与调用关系.md`「90 秒封装与 600 秒预算不一致」、`internal/ai/README.md` §8.6 同述、`web/src/api/README.md` sendChatMessage 行「超时 90s + 重试续等」-> 660 秒对齐 + 真实重试语义（已落库重放/在处理 409）。
- 历史窗口：`docs/AI运维平台整体流程与调用关系.md`、验收 9.8.25、`ops/ai-contract.md` §10.13、`web/src/api/README.md` 归档注记四处「只返回/只含最近 200 条」补 before 游标向前翻页语义（§10.25）。

**D. 迁移基线漂移（2 处）**

验收清单 §0.2（0001–0105 -> 0001–0110）、`deployments/README.demo.md`（0107 -> 0110）。

**E. 验收清单内部矛盾（3 处）**

- §9.9 footer「未覆盖 9.9.5」-> 批次 J6 跨用户隔离断言已覆盖（绑定 admin 角色的第二用户零命中）。
- §9.16 footer「图片链路当前没有 AI E2E」-> 多模态注入已有 API 级 E2E（E7/X7 双脚本 content parts 断言），剩余空白仅分享页浏览器渲染侧与真实视觉模型效果。
- §8 验收结论模板 AI 运维助手行补 `e2e-ai-tooling.ps1`。

**F. `scripts/README.md` 索引缺 10 个脚本**

补登记：`e2e-datascope-alerts.ps1`、`e2e-dashboard.ps1`、`e2e-audit.ps1`、`e2e-notification.ps1`、`e2e-knowledge.ps1`、`e2e-ticket.ps1`、`e2e-incident.ps1`、`e2e-change.ps1`、`e2e-ai-tooling.ps1`、`e2e-ai-orchestrator.ps1`（含迁移前置、外部依赖、清理语义、验收对照，与该表既有行同构）。违反该文件自身「新增 E2E 时同步本表」规约的第四次同类遗漏收口。

### 收尾验证

- 全文档面 grep 复扫：工具计数变体（8/9/17 个）、强制收敛非退役语境、串行锁/90 秒不一致、迁移基线非 0110、cloud.* 推迟、200 条无翻页语境、验收结论模板缺 tooling、scripts 索引覆盖——八类全部清零。
- 写入两处验收注记前回查脚本实证（9.9.5 隔离断言见 `e2e-ai-memory.ps1` L184-226；多模态 content parts 断言见 `e2e-ai-agent-loop.ps1` L222-261 与 `e2e-ai-knowledge.ps1` L378-397），修正了初稿中两处与脚本实际行为不符的表述（第一版误写「J6 补分享接口 images 字段断言」，实际不存在该断言，已更正为 E7/X7 口径）。
- 纯文档批次，无代码改动；`git diff` 逐行核对无越界修改。

### 本批次新发现的实现级缺口（登记后续批次处理，非文档问题）

1. **Prompt 预算裁剪优先级表未覆盖新工具**（`internal/ai/application/chat_prompt_budget.go` L229-237）：优先级表只有原 9 个工具（accounts.list=10 … alarm.analyze=90），P1-5 六工具、P1-6 两工具、J5 五工具全部落入「未知工具最先丢」（priority 0）。诊断取证证据（postgres.session.lifecycle 等）在预算压力下反而最先被裁，与证据完备性目标相悖——需要按诊断价值定级并补契约 §10.22 裁剪顺序表。行为变更，单独切片。
2. **`chat_prompt.go` 强制收敛死分支**：`ForceAnswer` 字段（L118-119）在生产代码中无任何置 true 的调用方（批次 4.2 删除机制时保留了 prompt 构造分支），`chatPromptTask` 的 forceAnswer 分支与「强制收敛轮」注释（L224）为死代码。清理属无行为变更重构，可并入 K2 拆分批次或单独处理。

## 批次 K2 登记（2026-12-14）：`chat_tool_params.go` 按工具域拆分（纯结构移动，无行为变更）

### 背景

批次 J5d 遗留边界登记：`chat_tool_params.go` 754 行逼近 800 硬上限、后续加工具必须先拆分。本批次按工具域完成拆分，落实《模块可维护性》规则的渐进拆分口径。

### 拆分方案（源文件）

- `chat_tool_params.go`（754 -> 62 行）：共享核心——参数边界常量块、namespace/resource_type 正则、`decodeToolParams` 解码助手。常量保留在核心文件的原因：`chatMetricMaxIdentityRunes`/`chatResourceListMaxKeywordRune`/`chatLogSearch*` 等被多个工具域交叉引用，按域复制会制造漂移源。
- `chat_tool_params_metrics.go`（236 行）：`chatMetricParams` + `buildMetricEvidenceQuery`/`mergeMetricQueryFields`/`validateMetricToolQuery`。
- `chat_tool_params_rules.go`（156 行）：`chatAlertRulesParams` + `buildAlertRuleQuery` + 观测体积控制 `capAlertRulesForObservation`/`sanitizeRuleResources`/`sanitizeRuleLabels`。
- `chat_tool_params_discovery.go`（57 行）：resources.list 参数与构造。
- `chat_tool_params_assets.go`（41 行）：assets.get 参数与构造。
- `chat_tool_params_changes.go`（70 行）：changes.list 参数/构造 + 变更枚举集合。
- `chat_tool_params_logs.go`（71 行）：logs.search 参数/构造 + severity 枚举。
- `chat_tool_params_trace_topology.go`（101 行）：traces.search 与 topology.get（共享 minutes/limit 缺省口径，同域聚合）。

### 测试同构拆分

26 个测试函数全数保留（逐文件计数与拆分前 git 版本一致）：

- 按域对齐：`chat_tool_params_{metrics,rules,discovery,assets,changes,logs,trace_topology}_test.go`。
- 错位归位：原文件内混放的 `buildRDSBackupQuery`/`buildRuleHealthQuery`/`deriveResourceCloudSelector` 测试分别迁入新设 `chat_rds_backup_test.go`/`chat_rule_health_test.go`/`evidence_derive_test.go`——三者实现本就不在 params 文件（`chat_rds_backup.go`/`chat_rule_health.go`/`evidence_derive.go`），属历史性错位，随本次同构化一并归位。
- 核心 `chat_tool_params_test.go` 保留共享测试助手（`toolParamsFromJSON`/`resourceContextForTest`）与跨域注册表守门 `TestCanonicalAlertRulesToolCodeRegistered`。

### 验证

- 拆分前后逐块完整性校验：类型块全量消费无残余；手术脚本标记唯一命中 + 严格递增顺序检查。
- `gofmt -l` 全部拆分文件零命中（仓库既存文件的 gofmt 噪音为旧版对齐差异，与本次无关，未触碰）。
- `go test ./internal/ai/application/` 通过；`go build ./...` 通过；`go test ./cmd/... ./internal/... ./pkg/...` 全量无 FAIL。
- `python scripts/check_architecture.py` 通过（6 个既有例外不变；原文件未登记基线，无需 tighten 变更）。
- 最大拆分产物 236 行，回归 400 行目标线以内；`chat_service.go`（716 行）按既定口径本轮不动。

## 批次 K3 登记（2026-12-14）：验收 9.5.11 审计 E2E 断言补强

### 背景

验收 9.5.11（Execution Agent 控制面审计）原为「当前 E2E 未断言」的真实空白：`e2e-execution-agent.ps1` 全文 0 次提及 audits。

### 源码事实核对（断言写死前先行验证）

- 审计动作常量（`internal/execution/application/audit_hook.go`）：`register`/`heartbeat`/`dispatch`/`agent_log`/`agent_result`/`lease_renewed`。
- **资源类型分流**：register/heartbeat 落在 `execution_agent`（resource_id=agent_id）；dispatch/agent_log/agent_result/lease_renewed 落在 `execution`（resource_id=task_id）——断言必须分两个资源类型查询，验收行原文未点明此分层。
- payload 业务摘要：register `{agent_id, medium_id}`；heartbeat `{status, running_tasks}`；dispatch `{task_id, step_id, lease_id, agent_id, medium_id, command_spec_id}`；agent_log `{lease_id, step_id, stream, sequence}`；agent_result `{lease_id, step_id, exit_code, status, agent_id}`；lease_renewed `{lease_id, step_id, agent_id, expires_at}`。
- 六个动作 payload 均无 token 明文、无日志正文、无 `content` 键——负向断言有确定事实基础。

### 脚本变更（`scripts/e2e-execution-agent.ps1` 末尾插入段）

- 六动作存在性断言：register/heartbeat/dispatch/agent_log/agent_result 全覆盖，lease_renewed 顺带断言（脚本本已执行续租）。
- 关键字段断言：dispatch 五字段 + 与租约事实一致性（agent_id/lease_id 匹配）、agent_log 四字段、agent_result exit_code/status/agent_id。
- 负向断言：聚合全部 payload 序列化后检查 agent token 明文、静态注册令牌、敏感串原文（`never-store-me`）、普通 stdout 内容（`/dev/root 40G`）四项缺席；另断言 agent_log payload 不存在 `content` 键（日志正文根本不入审计）。
- 查询消费模式与 `e2e-audit.ps1` 同构（`.items` + payload 字段直读）。

### 验证方式与边界

- `System.Management.Automation.Language.Parser` 语法解析零错误；UTF-8 BOM 保留。
- **live 执行留 dev**：脚本需运行中 API + dev 环境，本机无 Docker daemon，执行结果待 dev 环境验收后记入。
- 验收清单三处同步：9.5.11 行翻正（已编码 + 资源类型分层说明）、推荐脚本覆盖说明补审计段、尾行未覆盖清单移除「审计」并保留 live 实测边界。

## 批次 K4 登记（2026-12-14）：Agent Token 吊销前端暴露

### 背景

验收 9.5.13 登记「token 吊销仅后端 API，前端未暴露」。后端批次 10 已就绪：`GET /api/executions/agents/:agent_id/tokens`（清单永不输出 hash/明文）与 `POST …/tokens/:token_ref_id/revoke`（幂等、响应含 `remaining_active`），权限 `app:executions:agents:manage`。

### 实现

- **API 封装**（`web/src/api/execution-resources.ts`）：`AgentToken`/`RevokeAgentTokenResult` 类型 + `listAgentTokens`/`revokeAgentToken`，与既有 Medium/Agent 封装同构。
- **纯逻辑**（`web/src/views/executions/composables/agentTokenLogic.ts`）：状态映射、`assessRevokeRisk` 吊销风险三级评估、`buildRevokeConfirmContent` 确认文案、`revokeFeedback` 吊销后运维反馈。风险语义要点（契约 §4.4 事实）：服务端不掌握 agent 实际使用哪张凭证，任何 active 吊销都可能命中在用凭证——唯一 active 高危（锁定需删 token 文件重注册）、非唯一 active 中危、superseded 宽限回退被掐断中危、已吊销幂等低危。
- **UI**（AgentsPanel.vue，180→312 行，仍在 400 目标线内）：操作列新增 Token 按钮开弹窗；弹窗展示状态/签发/过期/宽限接替/吊销信息；非 revoked 凭证可吊销，popconfirm 二次确认携带动态风险文案；吊销后按 `remaining_active` 分流 success/warning 反馈并刷新清单；已吊销凭证不再提供吊销入口（幂等语义无操作价值）。

### 验证

- 新增 `agentTokenLogic.spec.ts` 12 例全绿（状态映射/唯一 active 高危/非唯一中危/宽限中危/幂等低危/确认文案/反馈分流/时间格式）。
- `npm run build` 通过；`npx vitest run` 全量 58 文件 523 例全绿（较基线 511 新增 12）。
- `python scripts/check_architecture.py` 通过（6 个既有例外不变）。
- **live 联调留 dev**：吊销真实链路（含审计 `token_revoke` 写法）需运行中环境实测。

### 顺带修复的文档漂移（本批次路径上发现）

- `web/src/api/README.md` 验证边界行：`e2e-execution-agent.ps1`「不检查日志读取/脱敏、审计、幂等」已过时（9.5.8/9.5.9/K3 均已编码）——K1 grep 变体遗漏，本次翻正。
- `ops/execution-agent-contract.md` §10「组件级 Execution 前端 Vitest 仍无」精确化：纯逻辑 spec 早已存在，缺的只是组件渲染级交互测试。
- 验收 9.5.13、契约 §1 表格专门前端行、契约 §10 前端边界同步 token 管理面落地口径。

## 批次 K5 登记（2026-12-14）：`e2e-execution-agent-permission.ps1` 覆盖扩展（viewer 403 矩阵）

### 背景

验收 9.5 节尾部与契约验证段均登记「permission 脚本实际只验证错误注册令牌，不覆盖低权限 Medium/Execution 403」——脚本名与真实覆盖严重不符。

### 源码事实核对（断言写死前先行验证）

- 路由权限映射（`internal/execution/interfaces/http/routes.go`）：Medium create/update/enable/disable 分别挂 `app:executions:media:create`/`update`；Agent 列表/详情/enable/disable/tokens/revoke 统一挂 `app:executions:agents:manage`；任务创建挂 `app:executions:create`。
- viewer 角色种子（migration 0015 起，后续迁移未追加执行写权限）：仅有 `app:executions:read`——403 矩阵有确定事实基础。
- 权限中间件在 handler 之前短路：用不存在的资源 ID 即可稳定触发 403，不依赖数据准备。
- agent 面鉴权链独立（`agent_auth.go`）：用户 JWT 经 agent token 哈希定位必然失败，返回 `UNAUTHENTICATED`——401 断言点。
- 既有 `$deny` 变量创建介质后从不断言（死代码），本次补为显式正向对照。

### 脚本扩展

- 新增 RunId 参数（与主脚本同构）；viewer 用户创建/角色绑定/登录全链路（复用 e2e-ai-knowledge 验证过的模式，适配本脚本裸信封风格）。
- **双向正向对照**：admin 创建介质必须成功、viewer 读任务列表必须成功——排除「403 其实是链路/认证故障」的误判路径。
- **403 矩阵 9 项**：media create/update/disable、agents list、agent disable/enable、tokens list、token revoke、execution create——全部断言 `PERMISSION_DENIED`。
- **agent 面 401**：viewer JWT 调心跳断言 `UNAUTHENTICATED`。
- 未覆盖项如实保留：更高粒度权限组合（部分 media 权限角色）、数据范围维度负向。

### 验证方式与边界

- PSParser 语法解析零错误；UTF-8 BOM 保留；PATCH 方法与 CSRF 携带模式与仓库既有脚本同源。
- **live 执行留 dev**：与 K3 同口径，待 dev 环境实测后记入。
- 文档同步 5 处：验收清单推荐脚本注释、demo-flow 8.5 脚本段（顺带翻正第一脚本已演进的覆盖描述）、execution-agent-contract §11 验证段（顺带翻正「不读日志/不测幂等/不查审计」过时表述）、scripts/README.md 索引行、web/src/api/README.md 验证边界行。

## 批次 K6 登记（2026-12-14）：应用详情页指标/日志 tab（契约先行）

### 契约先行

`ops/cloud-observability-contract.md` 新增两节（先于实现落笔）：

- **应用指标聚合查询**：`GET /api/assets/applications/:application_id/metrics`——v1 诚实范围为**资源指标聚合非 APM RED**（RED 需新建观测查询能力且无真实实例校准先例，登记后续切片）；全部归属资源入行不静默丢弃，逐行降级 `no_integration_binding`/`unmapped_resource_type`、逐指标 `query_failed` 不拖累同行；可查询资源排前的确定性排序，上限 10 行 `truncated_resources` 成本控制（v1 串行，并发化留后续切片）；整体降级仅 `no_resources`，应用不存在 404 而非降级。
- **应用日志查询**：`GET /api/assets/applications/:application_id/logs`——与资源日志共享编排（资源版仅多 resource→app 一跳）；降级差异仅无 `no_application`（404 替代），账号/截断/合并/参数语义全继承。

### 后端实现

- **共享编排提取**（行为不变）：`resource_logs.go` 提取 `queryMergedServiceLogs` + `verifiedServiceNames`（已验证别名边界显式化）；`resource_metrics.go` 提取 `queryResourceMetricsCore` + `resourceMetricsQueryable`。资源级两端点改用共享核心，W7b/W7d 既有测试矩阵原样全绿证行为不变。
- 新增 `application_logs.go`（63 行）/`application_metrics.go`（101 行）：应用级两方法复用共享核心，端口零新增（metricsQuery/logsQuery/logsAccounts 既有注入直用）。
- handler + 路由：`GET /applications/:application_id/metrics|logs` 挂 `app:assets:read`（与资源级同权限）。
- **测试矩阵 19 例全绿**：日志 10 例（happy 多服务合并倒序/三类降级/404 非降级/截断/单服务失败不阻塞/非法窗口/limit 封顶/nil 端口）；指标 9 例（happy 跨类型聚合 ecs3+rds2=5 查询/零资源降级/行级两类降级不静默丢弃/可查询优先排序/10 行截断/单指标失败/404/非法窗口/nil 端口）。

### 前端实现

- `ServiceLogsPanel.vue` 共享面板提取（204 行）：资源/应用日志 tab 交互完全一致仅取数通道不同，loader 注入避免两份 95% 重复漂移；资源 LogsTab 瘦身为 17 行注入壳。轻微措辞调整：`no_service_name` 文案去「归属应用」前缀以适配双语境。
- `assetUtils` 提取指标纯映射 `buildSparkline`/`metricLatestText`/`metricRangeText`/`metricUnitSuffix` + 8 例 vitest；资源 MetricsTab 改用共享（行为不变）。
- `AppMetricsTab.vue`（255 行）：资源卡片行（名称深链资源详情+类型 tag）+ 逐指标紧凑 sparkline/最新值/区间值 + 行级/指标级降级分态 + 截断提示；`AppLogsTab.vue` 14 行注入壳。详情页 tab 序列：概览/资源/指标/日志/拓扑/告警/变更/操作历史。
- API 封装 + 类型（`ApplicationMetricsResult`/`ApplicationLogsResult`/`ServiceLogsData` 共享结构）；api README 表补齐 4 行（含 W7b/W7d 资源级既有遗漏）。

### 验证

- `go test ./cmd/... ./internal/... ./pkg/...` 103 包全绿零 FAIL；`go build ./...` 通过。
- `npm run build`（vue-tsc）通过；`npx vitest run` 58 文件 531 例全绿（较 K4 基线 523 新增 8 例指标纯映射）。
- `python scripts/check_architecture.py` 通过（6 个既存例外不变）。
- **live 观测联调留 dev**：真实 CES/LTS 链路与浏览器级 UI 验收未在本机执行。
- 存量信号如实登记：`web/src/api/asset.ts` 达 707 行（400 目标/800 硬限之间），逼近硬限——后续应按域拆分（applications/resources/sync/credentials），本批次不夹带。

### 顺带修复

- demo-flow 8.5.5 行内「当前 E2E 不检查读取/脱敏」过时（9.5.8 已编码断言）——K5 grep 半径遗漏的行内变体，本次翻正并全文档面扫描清零。

## 批次 L0 登记（2026-12-14）：第八轮全量文档漂移复核与修复（演示/流程散文面漂移的集中收口）

### 背景

K1 第七轮复核收口了工具计数/引擎 v2/迁移基线等"关键词可 grep"类漂移，但本轮（第八轮）以模块为单位的散文逐段核对暴露出更大的漂移面：**demo-flow 8A–8I 演示表格、"整体流程与调用关系"边界散文、模块 README 完成边界表**中大量"当时做不到"的负面陈述（无 worker/必填/不落地/仍 fake）在能力落地后未被翻正——这类散文不包含 Sweep 关键词，逐轮逃逸。本批次为纯文档修复，不改任何代码行为。方法：八类机械比对扫描 + 逐条对源码/验收清单/契约三方核实，Python 精确字符串替换 44 处（每处替换前验证原文唯一命中）+ edit 工具 5 处，完成后全文档面 grep 复扫清零。

### 修复清单（按文档）

**A. `docs/demo-flow.md`（21 处——本轮漂移重灾区）**

- 8A.3「仅做字段校验，不访问云端」-> checker 真实探测已部分落地（signoz/prometheus/华为 AKSK/agency/loki/elasticsearch/zabbix，2026-12-04 起），华为 none 等仍为材料校验占位。
- 8A.6「页面无关键字/agency 凭据字段」-> 关键字筛选与 agency 基本凭据字段已落地（security_token/iam_endpoint 仍需 API）。
- 8B.2「真实日志/链路/拓扑仍 unsupported」-> 华为 LTS/APM 配置后真实（2026-12-04 起）。
- 8B.3「SigNoz metrics/topology 仍 fake；Prometheus 为 fake」-> SigNoz 四类全真实、Prometheus metrics/告警规则真实。
- 8C 巡检节六处：L313「同步规则巡检，不是定时或 AI Agent 巡检」-> 手动同步触发 + N1 AI 双路径 + 定时 worker 已落地默认关闭；8C.3「固定 confidence/uncertainty」-> AI 自评/rules 固定双路径；8C.4「cn-north-4、SYS.ECS、无 dimensions、payment-service 示例」-> region 账号解析/真实 dimensions/已验证别名层真实归因（3.7d/N7）；8C.5「schedule 无 worker、Run 无取消、无接受/忽略/通知/回写、无转执行按钮」-> 全部已落地；8C.6「必须显式 medium_id、不保存 task_id」-> N2 自动选择 + 0075 持久化回写。
- 8D.1「没有掩码值或健康状态」-> 健康状态列与测试连接已落地（W3a/F4c）；8D.3「headers 被清空」-> 表单 headers 编辑器已修（2026-12-07）；8D.7「Provider CRUD 没有操作审计、拒绝也可能 result=success」-> 审计与三态语义已修（2026-12-03）。
- 8F 五处：自动记忆变化审计（W3b）、记忆管理筛选分页、知识详情元数据与二次确认、min_cases 可配（均 2026-12-04）、memory/knowledge 脚本覆盖（N6/X7/批次 1）。
- §9「响应没有 degraded 标记」-> W4a degraded 数组 + health_score=-1 不可评语义。
- §10 审计节四处：CSV 100 条硬顶 -> F6a 服务端流式全量导出；资源类型下拉差距 -> 已按契约目录对齐（2026-12-04）；recorder 不传 IP/UA -> W4b requestmeta 回填；资产行 `sync` -> `sync_started/sync_finished/sync_reaped` 三动作拆分。

**B. `docs/AI运维平台整体流程与调用关系.md`（5 处）**

§5.4/§5.5 巡检链路：固定阈值规则产出 -> N1 AI 优先双路径；固定置信度/payment-service 示例/schedule 未落地 -> 真实归因 + 定时 worker 已落地；采集硬编码 -> region/dimensions 已修；medium_id 必填 -> N2 自动选择；不保存 task_id/非同一事务 -> 0075 持久化 + W1c 单事务。

**C. `ops/execution-agent-contract.md`（5 处——契约文档内部自相矛盾）**

§1 矩阵表「自动介体选择 已落地/Runbook→Agent 已落地」与 §5/§6/§7.1 正文直接矛盾：创建行「必须显式 medium_id」、§5「均必填没有自动选择」、「不走 Runbook 展开也不写 Alert execution_created」、§6「Runbook 引用 Command Spec 属于规划」、§7.1「不展开 Runbook 多步」——全部按 N2/0076/批次 13/批次 3.4 时间线闭环翻正。修复前已核对 `agent_task_create.go` 自动选择路径与 `dispatch_service.go` 租约逐就绪步骤认领语义，避免错改。

**D. 模块 README（8 处）**

- `internal/inspection/README.md`：能力表「无通知/medium_id 必填」、§6 状态集合缺 accepted/dismissed 且「通知仍未落地」、§7「HTTP 绑定层必填」——均与 handler.go L190 N2 注释及 3.5d 通知实现直接矛盾。
- `internal/audit/README.md`：能力表「recorder 当前不传 IP/UA」（W4b）、导出行「最多返回 100 条无全量保证」（F6a）、下拉「待整改实现差距」（2026-12-04 已对齐）。
- `internal/execution/README.md`：「Agent 不写 Alert execution_created」同 C 口径翻正。
- `internal/dashboard/README.md`：能力表与 §5 两处「没有 degraded 字段不可区分」-> W4a；补登健康评分/变更/事件提示三行能力（W6 起已在 DTO 存在但 README 未登记）。

**E. 其他（5 处）**

- `docs/acceptance-checklist.md`：9.7.12 工具计数 17 -> 22（补 J5 五工具出处 §10.12.1）；5.2.2 降级可观测性预期翻正为 W4a 口径。
- `docs/cloud-observability-agent-roadmap.md` 阶段 5：medium_id 必填/无前端入口 -> N2 + CreateExecutionDialog 已落地。
- `deployments/kubernetes.md`：迁移版本写死「当前 0001–0067」-> 去除版本钉死（防再漂移），README.md 对应行「待按当前契约修订」陈旧注记翻正。

### 收尾验证

- 全文档面 grep 复扫三轮：第一轮工具计数/medium_id 必填/固定示例变体清零后，第二轮扩展模式（通知未落地/0001–0067/100 条硬顶/没有 degraded/不保存 task_id）又捕获验收 5.2.2、audit README 能力表、roadmap 三处遗漏并补修，第三轮归零。
- 关键事实均先对源码核实再落笔：medium_id 可选性（`internal/inspection/interfaces/http/handler.go` L190 N2 注释 + `agent_task_create.go` 自动选择）、租约逐就绪步骤认领（`dispatch_service.go` `tryLeaseExecutableStep`/`ExecutableSteps` DAG 感知）、巡检通知发送（`run_service.go`/`recommendation_service.go` notify 调用）、审计导出语义（`web/src/api/audit.ts` timeout=0 流式导出）、Dashboard degraded 数组（`summary_service.go` DTO）。
- 纯文档批次，无代码改动，未运行测试套件。

### 复发模式登记（第八轮方法论结论）

1. **负面陈述散文是最难收口的漂移类型**：「无 worker/必填/仍 fake/不落地」类句子不含稳定关键词，逐轮 Sweep 逃逸；本轮起此类陈述修复时必须带批次出处锚点（如「批次 N2」），便于后续 grep 批次号定位复核。
2. **契约文档也会内部自相矛盾**：execution-agent-contract §1 矩阵表已更新而 §5/§6/§7 正文未同步——矩阵表与正文必须同批改。
3. **demo-flow 与验收清单存在镜像段落**：验收清单各行页脚维护良好，demo-flow 8A–8I 的同内容行却漂移——后续修改验收清单预期列时应同步检查 demo-flow 对应行。

## 批次 L1 登记（2026-12-14）：Prompt 预算裁剪优先级表修复（K1-1 登记缺口，契约先行）

### 背景

批次 K1 登记的实现级缺口第 1 项：`chat_prompt_budget.go` 的 `chatObservationKeepRank` 只覆盖原 9 个工具，P1-5 定点补查六工具、P1-6 两工具、J5 泛化观测五工具全部落入 priority 0（最先被裁）——诊断取证证据在预算压力下反而最先丢失，与证据完备性目标直接相悖。调查发现契约 §10.22 在 P1-6 落地时已写入 `app.metrics.query`/`rds.parameters.query` 的相对顺序但**代码从未同步**，P1-5/J5 十一工具则契约与代码双缺——属"新增工具未同批加入裁剪表"的流程遗漏。

### 契约先行（`ops/ai-contract.md` §10.22）

裁剪顺序表重写为四层分层结构并写明定级原则：**直接诊断证据（遥测/取证）> 关联证据（变更/泛查）> 配置/规则证据 > 上下文 inventory；同类内定点对象级高于泛化搜索**。

- T1 上下文/inventory（最先裁）：accounts.list → assets.get → resource.analyze → workload.resolve → resources.list → topology.get
- T2 配置/规则证据：rds.backup.query → rds.parameters.query → alert.rules.list
- T3 关联与泛化搜索：changes.list → changes.query → traces.search → logs.search
- T4 定点诊断证据（最末裁）：alert.rules.health → trace.query → app.metrics.query → postgres.db_log.query → logs.query → postgres.activity.query → postgres.session.lifecycle → metrics.query → alarm.analyze

两项显式决策：原 9 工具相对顺序不变（稳定性约束）；`app.metrics.query` 较初版文档位置上调至 T4（应用级指标是遥测证据而非配置类，初版插入位置未经定级推敲）。契约同时登记防复发纪律：**新增内置只读工具必须同批加入契约表与代码优先级表**。

### 代码与测试

- `chatObservationKeepRank` 补全 22 工具（10–90 数值保持原 9 工具位次，新工具按层插入间隙），注释标明分层出处与防复发要求。
- `chat_prompt_budget_test.go` 新增两例：
  - `TestChatObservationKeepRankCoversAllRegisteredTools`——遍历 `buildChatToolRegistry()` 断言每个注册只读工具都有非零 rank（**注册表驱动的防复发断言**：后续新增工具不入表即测试失败），并断言注册表总数 22；
  - `TestChatObservationKeepRankTierOrdering`——T1 全部低于 T4、同类定点高于泛查（logs/traces/changes 三对）、原 9 工具相对顺序不变、alarm.analyze 最末。
- 验收清单 9.19.2 补充分层表出处与单测覆盖说明。

### 验证

- `go test ./cmd/... ./internal/... ./pkg/...` 103 包全绿零 FAIL。
- 行为变更面如实登记：仅影响超预算时观测丢弃顺序（原优先丢未知/P1-5/J5 工具观测，现优先丢上下文类）；不超限的会话路径零变化；审计字段与降级语义不变。

## 批次 L2 登记（2026-12-14）：`ForceAnswer` 强制收敛死代码清理（K1-2 登记缺口，无行为变更重构）

### 背景

批次 K1 登记的实现级缺口第 2 项：`chat_prompt.go` 的 `ForceAnswer` 字段是批次 4.2 删除强制收敛机制时的残留——生产代码中无任何置 true 的调用方（唯一构造点 `chat_engine_v2.go` 不设置该字段），`chatPromptTask` 的 forceAnswer 分支与「强制收敛轮」注释为不可达死代码。本轮 grep 复核确认：除定义处外全仓库无引用（含测试）。

### 清理内容（`internal/ai/application/chat_prompt.go` 单文件）

- 删除 `ChatPromptInput.ForceAnswer` 字段及注释；
- `chatPromptTask(forceAnswer bool, mode ...string)` 签名简化为 `chatPromptTask(mode ...string)`，删除不可达的 forceAnswer 分支与「强制收敛轮」注释；
- 调用点 `chatPromptTask(in.ForceAnswer, in.Mode)` 同步简化。

### 验证

- `go build ./internal/ai/...` 通过；`go test ./internal/ai/...` 17 包全绿零 FAIL。
- 无行为变更论证：死分支文本（"取数预算已耗尽…"）自批次 4.2 起从未进入任何生产 prompt，删除前后所有可达路径的 prompt 构造输出逐字节相同；引擎 v2 轮数耗尽语义（degraded/agent_loop_exhausted）由 `chat_engine_v2.go` 独立实现，与本分支无关。
- 文档无需同步：K1 第七轮已清除契约/流程文档的强制收敛语义，死代码本身无对外可见性。

## 批次 L3 登记（2026-12-14）：`web/src/api/asset.ts` 按域拆分（707 行存量债收口，纯结构移动无行为变更）

### 背景

K6/J5d 两批登记的结构债：`asset.ts` 707 行（400 目标/800 硬限之间）持续逼近硬限，且新增资产 API 前必须先拆。本批次按域拆分，无任何 API 语义/URL/类型变化。

### 拆分结果（5 个域文件，遵循 `identity.ts`/`identity-admin.ts` 扁平连字符命名先例，未建目录 index 桶——项目规则禁止空转发层）

- `asset-applications.ts`（约 160 行）：应用注册表 CRUD/删除预检/级联删除 + 批次 K6 应用级指标聚合/日志（`ApplicationResourceMetricsRow` 等跨域类型从 resources 文件 import，与 `asset-topology.ts` 既有跨域引用同构）。
- `asset-resources.ts`（约 200 行）：资源注册表 CRUD/筛选字典/删除预检 + W7b/W7d 资源级指标日志（`ServiceLogsData` 共享类型按主域归属留在此文件）。
- `asset-match-rules.ts`（73 行）：匹配规则 CRUD。
- `asset-sync.ts`（约 220 行）：同步批次类型/展示辅助/触发/轮询/`SyncStillRunningError`/`isAssetSyncInProgressError`。
- `asset-credentials.ts`（56 行）：数据库只读直连凭据四接口。
- `asset.spec.ts` 随内容归属更名 `asset-sync.spec.ts`；`asset.ts` 删除。

### 实施方法与教训（如实登记）

- 拆分用 Python 按 export 块边界程序化提取（吸收前置注释），避免手抄失真；两处被空行分隔的节注释（K6/凭据）首轮吸附错位，已手动归位。
- 导入改写首轮正则在无分号代码风格下跨 import 误匹配——未知符号断言拦截了全部 26 个错误匹配（文件未写入），修正为 `\{[^{}]*\}` 花括号约束后第二轮 27 文件全部正确改写；遗留一处 `import type { type X }` 双重修饰（vue-tsc 捕获）已修。**教训：该代码库无分号风格下做跨行正则改写必须锚定语法边界**。
- 4 个 namespace 导入分别处理：`useCloudSync`（纯 sync 域，仅改路径）、`useDbDirectCredentials`（纯 credentials 域，仅改路径）、`useAssetRegistry`/`useMatchRules`（跨域，转具名导入并去 `assetApi.` 前缀）。
- `useTopologyData.spec.ts` 的 `vi.mock('@/api/asset')` 随导入拆分为 applications/resources 两个模块 mock（vitest 531 例首轮 3 失败的根因，mock 路径不随模块移动自动迁移）。

### 验证

- `npm run build`（vue-tsc + vite）通过；`npx vitest run` 58 文件 531 例全绿；`npx eslint` 触及文件零告警；`python scripts/check_architecture.py` 通过（6 个既存例外不变，无新增超限）。
- `web/src/api/README.md` Asset 节头与两处 `asset.ts` 引用同步更新（项目规则：新增 API 文件必须同步 README）。
- 未改任何 Go 代码，未运行 Go 测试套件。

## 批次 L4c 登记（2026-12-14）：全局维度上下文切换器全切片实施（adr-global-context-switcher 落地，migration 0111）

### 背景与决策

用户决策（L4a）：Dashboard 筛选采用全局顶栏切换器最大范围路径；集群维度采用新建 `cluster` 字段运维手工维护（非放弃）；存量无维度记录迁移期回填 `unknown` 哨兵值——诚实变体：记录不消失、可显式筛选，但不伪造 prod 事实。设计全文见 `docs/adr-global-context-switcher.md`。

### 切片落地清单

- **L4c-1 数据地基**：migration `0111_dimension_context_fields`（`asset_application` +business_line/cluster、`exec_change` +三维度快照列，存量回填 unknown）；application CRUD/DTO/审计全链；change 创建/更新时 `snapshotDimensions` 经 `assetadapter` 从应用拷贝三维（应用不存在时留空不阻塞——变更单可与应用解耦的既有语义不破）；`GET /api/assets/dimension-options` 字典端点（distinct 已登记应用值，空串剔除；如实登记告警 ingestion label 单方值不入字典的边界）。
- **L4c-2 执行/资源过滤**：execution 列表 `environment` 精确匹配（介体语义近似值，契约如实登记）；资源经应用锚点派生（资源列表本就按应用收窄，补的是**应用列表自身**的维度过滤）。
- **L4c-3 切换器前端框架**：`stores/dimensionContext.ts`（pinia + localStorage 个人偏好，setter 内同步持久化——watch 异步刷新会丢写入）；`layouts/components/DimensionSwitcher.vue` 三槽位下拉（字典选项 + 显式「未知/未指定」unknown 选项）；BasicLayout 顶栏接入。
- **L4c-4 应用维护 UI**：资产注册表应用表单 +business_line/cluster 自由文本字段，Create/Update 载荷透传。
- **L4c-5 Dashboard 接入**：`dimensionFilterFromQuery` 解析三参；`dimensionStats` 装饰器复用 scopedStats 同型模式为告警/任务查询注入维度；资产/资源计数走 `List` 全量内存匹配（规避分页截断）；近期变更按快照列过滤；ai-focus 10 分钟缓存键 = 数据范围指纹 + `|dim:` 维度指纹（W11 预留提前落地）；`DimensionScopeNote.vue` 诚实标注组件，分块适用矩阵静态登记契约 §3.8。
- **L4c-6 逐页接入**：alerts（business_line/environment）、executions（environment）、assets、changes（三维——**补齐了后端 handler 缺失的维度查询绑定与 DTO 字段**）接维度 + watch 重载；incidents/inspections 显式「该维度不适用」标注。

### 实施方法与教训（如实登记）

- `apperr.MapSentinels` 转换后错误链断裂：`errors.Is(err, domain.ErrNotFound)` 失效，assetadapter 须按 `apperr.CodeNotFound` 错误码判定 not-found。
- 告警页接入维度后 1003 行超基线 985——按规则就地减重：关闭/静默/转派/备注模态动作（表单状态+校验提交语义）提取为 `useAlertModalActions.ts` composable，页面回落 951 行并 `--tighten` 收紧基线。
- 测试环境两处适配：unplugin-vue-components ArcoResolver 把 `a-select/a-option` 编译为模块直接导入，BasicLayout.spec 的 arco mock 须补 `Select/Option` 导出；alerts 页 setup 引入维度 store 后 spec 须挂 `createPinia()`。
- 迁移版本钉值测试 `TestLatestMigrationVersionMatchesFiles` 随 0111 更新。

### 验证

- `go test ./cmd/... ./internal/... ./pkg/...` 103 包全绿（含新增 dimension_scope/change 维度拷贝/SQL 钉值/DimensionOptions 测试）。
- `cd web && npm run build`（vue-tsc + vite）通过；`npx vitest run` 59 文件 538 例全绿。
- `python scripts/check_architecture.py` 通过（基线收紧后 6 个既存例外）。
- 契约同步：`ops/dashboard-contract.md`（§3.8 适用矩阵 + 查询参数 + 缓存键语义）、`ops/execution-contract.md`（environment 参数语义边界）、`ops/change-contract.md`（维度快照字段）、`ops/cloud-observability-contract.md`（应用字段 + dimension-options 端点）、`ops/migration-contract.md`（基线 0111）。
- 无 Docker/PG 本机环境，live E2E 留 dev 验收。

### 遗留边界（有意/如实登记）

- 业务线为自由文本，无组织/业务线管理模块（留 W11 统一）；字典从已登记应用派生，告警 ingestion label 单方出现的值不进字典（契约已注）。
- incident 无维度锚点、inspection 无维度锚点——两页显式标注不适用，未伪造过滤。
- 集群字段首版靠运维手工维护，K8s 集成落地前无自动来源。

## 批次 L4b 登记（2026-12-14）：资源使用趋势 cpu→cpu+mem+disk 三指标扩展（契约先行）

### 背景

W6 收尾时趋势卡只承载 cpu_util 单指标，登记口径"控制查询成本"。本次核实发现该登记**事实不准**：资产层 `queryResourceMetricsCore` 单次调用本就按目录全量查询（ecs 三指标、rds 两指标），dashboard 层的 cpu 过滤只省响应体体积不省任何观测查询——三指标扩展服务端零新增成本。契约 §5.1 已如实更正。

### 变更

- **契约先行**：`ops/dashboard-contract.md` §5 修订——series 数组形状替代 W6 扁平 points/latest_value/unit；目录缺指标型别（rds 无 disk_util）条目**缺席而非降级**（缺席=无此目录事实，降级=应有但查询失败，严格区分）；成本口径更正。
- **后端**：`ResourceTrend.Series[]`（metric/display/unit/degraded/reason/points/latest_value），按 cpu→mem→disk 目录固定序组装；单指标降级只影响对应条目不拖累资源级；assetmetrics 适配器补拷 unit/reason。
- **前端**：ResourceTrendsCard 改为每资源 3 列迷你网格（标签+最新值+sparkline），单指标降级列内联提示；最新值热点阈值（>=80% 红色）移至 series 条目级。
- **测试**：happy path 改 series 断言；新增 `TestTrendsSeriesAbsentForUncataloguedMetric`（缺席≠降级）、`TestTrendsPerMetricDegradationIsolated`（单指标降级隔离）。

### 验证

- `go test ./cmd/... ./internal/... ./pkg/...` 全绿；`npm run build` 通过；`npx vitest run` 59 文件 538 例全绿；架构检查通过。
- 无 spec/e2e/demo-flow 引用旧扁平形状（已扫描确认），无其他同步面。

## 批次 L5a+ 登记（2026-12-14）：执行中心评审文档事实修正与用户决策登记（纯文档）

### 背景

批次 L5a 产出 `docs/execution-center-review.md`（工程需求 §4.5.2 十二项 × 源码 × 契约三方核对）后留待用户决策。本轮决策复核中发现评审文档自身存在事实漂移，先行修正再登记决策——本文档驱动的实施切片不得在错误事实上立项。

### 事实修正（两处）

1. **审批引擎"规划态未落地"断言过时**：`internal/approval` 自批次 W4a/W5 起完整落地（状态机/DecisionListener/开放与指定审批人/幂等/审批中心 UI），`object_type` 枚举已含 `execution`。真实缺口是 execution 模块零接入（全模块无引用，唯一切入先例 change 模块 `wireChange` 双向衔接）。后果：B2"完整审批服务"成本从"大工程（新限界上下文）"下修为**中等接线工程**，直接改变 B 域决策性价比。
2. **审批引擎无自审守卫（新发现）**：Decide 路径仅校验当前步骤审批人匹配，开放审批步骤中持 `app:approvals:approve` 的申请人本人可批准自己的申请单。任何审批接线若不内置四眼守卫即形同虚设——实施切片 L5c 已将"禁止申请人自审 execution 对象"列为契约级必选项。

### 用户决策登记（2026-12-14）

- 决策域 A：**A1 受控脚本库**（独立权限码仅 admin + 默认 enabled=false + 模板全文入审计；AI 只填参数语义不变）。
- 决策域 B：**B2 审批引擎直接接线**（非初版推荐的 B1 先行）——pending_approval 新状态 + 自动提交 + 回推 + 四眼守卫；B1 制衡语义吸收进守卫。
- 决策域 C：**C2 全量编排**（非初版推荐的 C1 子集）——拆三片实施：L5d=continue_on_fail+手动重试（地基）、L5e=闭集声明式条件表达式+skipped 语义、L5f=任务级并发控制；表达式安全姿态约束（闭集 JSON/永不入命令构造/求值错误可观测不静默）已登记评审文档 §4.3。
- 同批决策：切片 L5g 长尾缺口逐项评审（mTLS/熔断/多云 Adapter/Vault/执行类 AI 工具/SFS-APM/sqlcommenter/归档导出/K8s 深度）。

### 实施切片映射

L5b=A1 脚本库 CRUD（独立）→ L5c=B2 审批接线（独立）→ L5d（C2 地基）→ L5e（依赖 L5d 的 DAG 纯函数重设计成果）→ L5f（调度侧收尾）；L5g 分析交付物可穿插。每片契约先行、独立验证，沿用本文档批次登记机制。

### 验证

- 纯文档批次：修正前对源码逐项复核（`internal/approval/application/service.go` Decide/Submit 全链、`cmd/api/helpers.go` wireChange 装配、`internal/execution/` 全文 grep 零 approval 引用、`internal/approval/domain/approval.go` object_type 枚举）。
- `docs/execution-center-review.md` 头部状态、§1 映射表第 9 行、§3 全节、§4.3/§5 决策汇总已同步修正；文件由 untracked 状态随本批次提交入库。

## 批次 L5b 登记（2026-12-15）：受控脚本库管理面（决策域 A1 落地）+ GORM 零值更新潜伏 Bug 修复

### 背景

用户决策（批次 L5a+）选 A1 受控脚本库路径。实施前置核查中发现两个改变切片形状的事实：

1. **权限种子无需新迁移**：`app:executions:command_specs:create/update/delete` 三码自 migration 0022 即存在且**仅绑 admin**（delete 种子描述原文即"Disable controlled command specifications"）——与 A1 决策完全一致，原计划"迁移 0112 权限种子"取消。
2. **GORM struct 更新零值跳过潜伏 Bug（问题点，阻碍性）**：execution 模块五个仓储 + alert/runbook 两个仓储的全量 `Update` 使用 struct 入参——GORM `callbacks/update.go` 的 `!isZero` 门跳过零值字段，导致 `enabled=false`（介体/规格禁用）、`disabled=false`（agent 重新启用）、`free_slots/running_tasks=0`、alert `silenced_until=nil`（**unsilence/外部恢复/静默到期三路径——P0 主链路元数据腐蚀**）、步骤 `error_message/started_at/finished_at` 清空（L5d 重试复位的必需语义）全部**静默不入 SET 子句**；`updated_at` 自动刷新使 RowsAffected=1 造成成功假象。fake 仓储单测与本地不可跑的 live E2E 均无法暴露——alert 模块既有 map 更新写法证明项目曾局部意识该问题但未全域普查。

### 变更清单

- **零值修复（前置）**：execution 模块 command_spec/medium/agent/task/step/lease/agent_token 七仓储 + alert 主仓储 + runbook 步骤仓储的 `Update` 全部改显式 map 更新（键全量入 SET，`updated_at` 由 GORM AutoUpdateTime 约定自动追加）；全仓扫描确认 `.Updates(struct)` 生产代码清零。
- **回归钉扎**（`zero_value_update_test.go`）：录制型 ConnPool 桩驱动真实 GORM 执行路径（无需数据库，一切环境可跑）——断言零值列入 SET 子句、nil 时间以 NULL 语义入参；含反证钉扎（struct 更新确实跳过零值，若未来 GORM 行为变化测试失败需重估写法）。
- **管理面后端**：`command_spec_validation.go` authoring 闭集校验纯函数（ID 字符集/名称/描述长度/medium_types 闭集/risk/action_type 闭集/timeout/退出码/required_caps 长度；**模板-占位符联动闭集**——全部 `{placeholder}` 必须声明于 argument_schema.properties、剔除合法引用后静态文本不得含 shell 元字符（与运行期 BuildCommandArgv 同一闭集）、不得残留零散花括号；schema 结构校验+属性 pattern 可编译；脱敏正则 authoring 期编译校验）；`command_spec_admin.go` Create（**强制 enabled=false**——启用必须是独立显式动作）/Update（部分更新以**最终生效组合**重跑联动闭集——防单边更新制造运行期必然失败组合；空变更不审计）/SetEnabled（幂等重复不重复审计）；DTO 补 allowed_exit_codes/output_redaction 输出（编辑表单回显依赖）；审计四动作于 `execution_command_spec`（create 含模板全文）。
- **HTTP 路由**：POST create / PATCH update / POST enable（update 权限）/ POST disable（**delete 权限**——disable 即删除语义，与种子描述一致）；无物理删除（规格被历史任务与 Runbook 模板引用，登记为非目标）。
- **前端**：`/executions/resources` Spec 面板从只读说明牌升级为管理面板——状态筛选 + 新建/编辑弹窗（`SpecFormModal.vue` 独立拆分，规模治理）+ 启停 popconfirm（禁用文案如实说明 fail-closed 影响面）；API 封装三函数 + `web/src/api/README.md` 同步。
- **E2E 编码**（live 执行留 dev）：`e2e-execution-agent.ps1` 正向流（创建强制 disabled/闭集拒绝两例/禁用态引用拒绝/PATCH/启停/审计四动作+模板全文断言）；`e2e-execution-agent-permission.ps1` viewer 四写 403 矩阵扩展。
- **契约同步**：`ops/execution-agent-contract.md` §3.2 管理面全表+校验闭集+快照语义（规格更新/禁用不回溯已物化任务）已在切片前置轮次先行落地，本轮补前端行"Spec 只读"过时表述；`ops/audit-contract.md` 资源目录补 execution_command_spec 四动作；`docs/acceptance-checklist.md` 9.5.2 更正 + 新增 9.5.14；`docs/execution-center-review.md` 需求 1 行落地注记 + 实施进度跟踪表。

### 安全不变量（决策原文，实施未突破）

AI/前端仍不能提交自由 shell 串——CRUD 只改变"谁可以定义受控模板"（迁移作者→持权限管理员）；模板静态文本、占位符闭集、参数值闸门与运行期完全一致；`execution.tasks.dispatch` AI 工具权限 deny 不变。

### 验证

- `go test ./cmd/... ./internal/... ./pkg/...` 全绿（含新增管理面应用层 6 例/HTTP 4 例/零值钉扎 5 例；rollback 共享 fake 升级为真实持久化——行为更保真，存量测试不受影响）。
- `cd web && npm run build`（vue-tsc + vite）通过；`npx vitest run` 59 文件 538 例全绿。
- `python scripts/check_architecture.py` 通过；新增 Go/Vue 文件均低于 400 行目标。
- 迁移版本钉值测试不变（本批次无新迁移）；权限种子绑定事实经 migration 0022 全文复核（command_specs 四码唯一出现处，唯 admin 绑定块引用）。
- 无 Docker/PG 本机环境：live E2E（含 CRUD 正向流断言）留 dev 验收。

### 遗留边界（如实登记）

- `command_specs:read` 现状仅绑 admin（migration 0022 种子）——operator/viewer 读规格库是**既有状态**非本批引入；确认页 J4 规格兼容过滤的调用方是任务内嵌 spec_id 而非规格列表，不依赖 operator 持 read 权限；若未来要开放 operator 读面，需独立决策（管理面与读面分离授权）。
- 步骤重试所需的 `error_message/started_at/finished_at` 清零语义已具备持久化能力（零值修复），重试用例本身属切片 L5d。
- alert `silenced_until` 历史腐蚀数据（若有）不自愈——修复防止新腐蚀，存量需运维评估（实际影响有限：status 主状态机始终正确持久化，仅元数据残留）。

## 批次 L5c 登记（2026-12-15）：高风险审批门禁（决策域 B2 落地）+ W4c 变更→执行断链修复

### 背景

用户决策（批次 L5a+）选 B2 真审批接线路径。实施前置核查确认评审文档 L5a+ 修正全部属实，并新发现两个决定性事实：

1. **W4c 变更→执行链断链 bug（问题点，P0 级潜伏）**：`source_type=change` 是变更发布步骤创建执行任务的契约设计值（ops/change-contract.md §65、W4c 登记原文），但 execution `SourceType` 枚举从未包含它——`Create` 校验必拒（`invalid source_type`），且 `activateStep` 以 `if err == nil` 静默吞没错误、无任何日志。即自 W4c 起**变更发布步骤从未成功创建过执行任务，且无人可见**。fake creator 单测与从未 live 的变更 E2E 双重掩盖。豁免语义恰以该值为判别键，断链不除则 B2 无从谈起。
2. **真实仓储 UpdateStatusIf 部分列 diff 缺口**：CAS 更新只持久化固定列集（executed_by/confirmed_by/started_at/confirmed_at/dispatch_status/agent_id/lease_id/medium_id），审批回推取消语义需要的 `finished_at/error_message` 不在其内——若不补键，listener 的 mutator 写入**生产静默丢失**而 fake 仓储（全量持久化）测试全绿，与 L5b 零值 bug 同构。存量调用方（confirm/execute/rollback）未触雷属侥幸。

### 变更清单

- **契约先行**：`ops/execution-contract.md` §3.1.2 审批门禁全语义（high/critical 自动提交 object_type=execution、submit-first 失败语义、pending_approval 全封闭、approved→pending_confirm 不替代 CONFIRM、rejected/cancelled→cancelled、change 豁免、medium 不变）+ 状态机节 + 任务模型 approval_id 字段 + 5.1 创建响应语义；`ops/approval-contract.md` §1 四眼守卫（execution 对象专属——申请人自审 PERMISSION_DENIED；change/ticket 既有行为不变如实登记为复评项）+ §4 衔接重写（原"不修改执行状态机"表述被本批推翻）。
- **迁移 0112**：`exec_task.approval_id VARCHAR(36) NOT NULL DEFAULT ''` + 索引；存量行不回填（旧规则创建不追溯审批）；版本钉值测试 0111→0112；migration-contract 基线登记。
- **领域**：`StatusPendingApproval`（注册进 allTaskStatuses——IsValid/IsTerminal 自动正确：非终态）；`Task.ApprovalID` 字段；**`SourceChange` 补枚举修复断链**（注释如实登记 bug 史）。
- **应用层**（`approval_gate.go`）：`ApprovalSubmitter` 端口 + `approvalRequired`（high/critical 且非 change 且引擎已接线）+ `prepareTaskAdmission`（**submit-first**——审批失败创建整体失败不落库；反向顺序会产生无可推进的滞留任务）+ `OnApprovalDecided` listener（双重陈旧防护：状态必须 pending_approval 且审批单 ID 匹配；approved→pending_confirm、rejected/cancelled→cancelled 并写 finished_at/error_message）+ `recordApprovalSubmitted`。三创建路径（simulated/runbook、agent 直建、Runbook→Agent 展开）全部接线；装配层 `wireExecutionApproval` helper（execution 装配早于 approval，注入在两者齐备后）。
- **四眼守卫**（approval 引擎 Decide）：object_type=execution 时申请人 Decide 任何步骤一律 `PERMISSION_DENIED`——开放审批不再允许自审 execution 对象；对象特化不做静默全域推广。
- **持久层**：taskModel/双向映射/全量 map 更新补 approval_id 三处；**UpdateStatusIf diff 补 finished_at/error_message 键**（修复上述缺口）。
- **change 模块静默吞错可见化**：activateStep 创建失败改 `logger.From(ctx).Warn`——激活语义仍为尽力创建（步骤推进不阻塞），但失败必须可观测。
- **前端**：状态映射补 pending_approval（审批中/purple）+ 筛选项；详情抽屉审批单链接（`/approvals?keyword=` 直达，审批中心页挂载回填筛选词）+ pending_approval 警示条；告警页/AI 助手创建反馈按状态分文案（审批中不再谎称"待确认"）；API 类型补 approval_id 与 source_type 枚举扩 inspection/change。
- **E2E 编码**（live 执行留 dev）：`e2e-execution-agent.ps1` 植入审批流——创建断言 pending_approval+approval_id、审批前 lease 空/CONFIRM 拒绝、**四眼自审 PERMISSION_DENIED 断言**、独立审批身份（admin 角色第二用户，复用 e2e-ai-memory 模式）放行推进 pending_confirm；两处 high 任务全覆盖。其余脚本影响面普查：e2e-execution（restart 恒 medium）/e2e-runbook（种子模板 medium）/e2e-ai-assistant（mock 回答 low）/permission 矩阵（viewer 403 先于准入门）均不受门禁影响。

### 验证

- `go test ./cmd/... ./internal/... ./pkg/...` 全绿——新增 execution 应用层 9 例（自动提交/change 豁免/medium 不触发/提交失败零落库/零接线回落/approved 推进+确认可用/rejected 取消/撤回取消/陈旧事件幂等防护）+ approval 引擎四眼 3 例（开放审批自审拒/指定审批人即申请人仍拒/change 对象行为不变钉扎）。
- `cd web` vue-tsc 通过；`npx vitest run` 59 文件 538 例全绿（状态映射断言扩展）。
- `python scripts/check_architecture.py` 通过（main.go 接线压缩为 helper 调用、alerts 反馈单行化——两文件原居基线顶格）。
- PowerShell 脚本文本解析通过（BOM+LF 编码保持——L5b 教训沿用）。
- 无 Docker/PG 本机环境：live E2E（审批全流）留 dev 验收。

### 遗留边界（如实登记）

- **listener 失败残留窗口**：审批引擎忽略 listener 错误（W4a 既有设计）——回推失败时任务滞留 pending_approval 但审批单已终态，审批侧 approve 审计 + 执行侧状态异常构成可观测信号；补偿查询/ reconcile worker 登记为后续改进项（approval-contract §1 已有"对象方需具备补偿查询能力"原则表述）。
- **孤儿审批单窗口**：submit-first 下任务落库失败遗留 pending 审批单——创建人可经审批中心撤回（其 listener 对不存在任务 no-op 安全）；不自动回收属有意保守（审计链完整优先）。
- **单管理员部署运维后果**：admin 自建 high/critical 任务无法自批（四眼语义必然结果）——逃生舱=申请人撤回审批单取消任务；已登记入 approval-contract §1。
- **change/ticket 自审边界**：开放审批下 change 申请人仍可自审（既有行为，测试钉扎不变）——全域四眼推广待独立复评，不做静默扩张。
- 审批状态展示以任务 DTO approval_id + 审批中心链接满足工程需求 §4.5.3——任务内嵌审批步骤明细（拒绝理由等）属展示增强，后续按需。

## 批次 L5d–L5f 登记（2026-12-15）：编排控制全量落地（决策域 C2）+ 四个存量缺陷修复 + L5g 长尾评审

### 背景

用户决策（批次 L5a+）选 C2 全量编排。本轮按"文档驱动完成度复核"对 `docs/execution-center-review.md` 实施进度表核对：L5b（脚本库）已提交、L5c（审批门禁）在工作区已完成并验证（go test/build 绿），**L5d/L5e/L5f 未开始、L5g 未产出**——本批补全。三片同批交付、契约先行、独立可测，另产出 L5g 评审文档。

### 切片落地清单

- **L5d 失败策略与手动重试**（migration 0113）：模板步骤 `continue_on_fail` 展开物化；被容忍的失败如实保持 `failed` 但不触发 fail-fast、满足下游依赖、**不使任务判 failed**（摘要/时间线/步骤表三处带容忍计数）；failed 任务的未容忍失败正向步骤可经 `POST /api/executions/tasks/:task_id/steps/:step_id/retry` 重试——步骤复位 `pending` 且 `attempt+1`、任务 `failed→running` **同事务**（`StepRetryTransactor`，步骤 CAS `status='failed'`）；日志按 `attempt` 区分、历史轮次保留；权限沿用 confirm，medium+ 必须 CONFIRM；重试前复核命令规格仍启用；审计 `step_retry`。"复活边"刻意不进通用流转表（否则 `CanExecute(failed)` 为真）。
- **L5e 条件表达式与 skipped**（migration 0114）：`pkg/stepcond` 闭集声明式 JSON（all/any/not + 叶子 path/op/value，path 限 `steps.N.status|output.field…`，op 八个，嵌套/节点/字符串上限）——runbook 写入期校验与 execution 运行期求值**共用同一实现**（不镜像语法防漂移）；写入期校验语法 + **仅可引用传递依赖祖先**（legacy 线性链口径与展开层同源）；展开期复核；步骤新终态 `skipped`（依赖计为满足、引用其 output 的条件级联 false）；`ExecutableSteps` 对带条件步骤**自带求值、条件非 true 一律不可执行（fail-closed）**，跳过持久化失败只会推迟可见性、绝不会放行执行，落账接口返回错误供重试；求值不短路、错误可观测（`error_message`+`output.skip_reason`+审计 `step_skipped`）；条件永不进入命令构造；模拟模式不求值。
- **L5f 并发度上限**（migration 0115）：模板 `max_parallel`（0..32）创建任务时快照；调度快照级 `ExecutableStepsWithin` 截取 + 认领原子兜底 `MarkRunningWithCap`（事务内任务行 `FOR UPDATE` 串行化计数+CAS，跨 agent/worker/进程不超发）——修正批次 13 登记的"并行宽度无平台侧限流"边界。
- **前端**：步骤表抽取为 `ExecutionStepsTable.vue`（`index.vue` 762→668 行）呈现依赖/条件/容忍/轮次/跳过原因/并发度上限；`StepRetryAction.vue` 重试入口（medium+ 弹 CONFIRM）；日志查看器多轮分隔；Runbook 编辑器新增失败容忍/条件 JSON/并发度，移动/删除步骤时同步重映射 `depends_on` 与条件序号引用。
- **L5g 长尾评审**：`docs/long-tail-gaps-review.md`——mTLS/熔断/多云/Vault/执行类 AI 工具/SFS-APM/sqlcommenter/归档导出/K8s 深度九项逐项给出现状证据、选项、推荐与重估触发；其中 #5/#8/#9 需用户决策。

### 实施中发现并修复的问题点（如实登记）

1. **GORM `Create` 把 `enabled=false` 静默替换为 `true`（P0 级安全缺陷，L5b 默认禁用控制在真实 PG 上失效）**：模型 `enabled` 列带 `default:true` 标签时，GORM `ConvertToCreateValues` 对零值字段回填 `DefaultValueInterface`。录制 ConnPool 复现：`exec_command_spec` 创建 `Enabled=false` 实际绑定 `enabled=true`——**L5b 声称"创建强制 disabled、启用须显式动作"的受控脚本库，每条新规格落库即启用**（响应 DTO 来自内存对象所以显示 false，fake 仓储单测与未跑通的 live E2E 均不暴露）；介体 `enabled:false` 创建、Runbook 模板创建同理。已移除三个模型的 default 标签（DB 默认值由迁移 DDL 保留，应用层恒显式赋值），`create_default_value_test.go`（execution/runbook 各一）钉扎 + 反证钉扎（若 GORM 行为变化测试失败）；E2E 加回读断言。**同模式仍存在于 7 个其它模型**（`alert_source`/`ai_provider`/`integration_account`/`inspection_policy`/`asset_match_rule`/`asset_db_direct_credential`/`knowledge_category`），未逐模块核对创建路径——已登记入 L5g 文档，建议独立批次审计。
2. **Runbook 模板详情从不回显 `depends_on`**：`ToStepDTO` 声明了字段却漏赋值。后果：前端编辑表单依赖回显为空，"读详情→回传保存"的全量步骤替换把整张依赖图清空，DAG 模板被静默退化成 legacy 线性链改变执行语义且无任何报错。已修复并加往返回归；前端编辑器同步补序号引用重映射（否则修复后"移动/删除步骤"会让引用静默指向别的步骤）。
3. **执行日志 SSE 游标丢行**：`StreamLogs` 以"sequence 单调游标"去重，但 sequence 是 per-stream（stdout/stderr 各自从 1 起）计数且每租约重置——stdout 已推到 10 后到达的 stderr 第 4 行被静默丢弃（REST 列表仍完整所以难发现）。改按 `log_id` 集合去重；前端归并键同步加入 `attempt`。
4. **L5b 的 E2E 脚本 helper 误用**：`e2e-execution-agent.ps1` 末段把 `Invoke-Api`（成功返回 data、失败 throw）当信封使用（`.code`/`.data.*`）——首个负向用例即 throw 中止，正向 `.code -ne "OK"` 恒成立。脚本从未活体执行所以未暴露。已按 helper 语义拆分（负向 `Invoke-ApiExpectFail`、正向读 data），并加回读持久化断言。
5. （预防性）`ReverseTopoOrder` 对不在输入成功集内的依赖会因 `ValidateDAG` 报"未知依赖"——引入 skipped/被容忍失败后，成功步骤的依赖可能是非成功步骤，回滚将无法发起。已裁剪集外依赖并加测试。
6. （同类潜伏）`UpdateStatusIf` 缺 `result_summary` diff 键——重试复活需清空上一轮摘要，沿用 L5c 补 `finished_at/error_message` 的同一教训。

### 设计决策（评审原文未明确，如实登记）

- 被容忍失败**不使任务判 failed**（否则声明形同虚设）；通过摘要/时间线/步骤表标注保证"容忍≠隐藏"。
- **重试授权豁免 fail-fast 门**（`attempt>1` 的 pending 步骤）：否则两条并行分支同时硬失败时，任一单步重试都被另一失败分支的门永久封锁。豁免只放行被重试步骤，下游仍受门约束，直至相位内无未容忍失败。
- 重试仅允许任务 `failed`（相位已 drain）、步骤为未容忍的 failed 正向步骤；不允许在 `running` 期间重试（避免与在途并行分支落账竞态，用户等待 drain 后逐个重试）。
- 重试**不重新触发审批**（审批授权任务计划，重试重放同一计划）；权限复用 `app:executions:confirm` 不新增权限种子（confirm 本就只绑 admin，且重试语义即"再次授权执行"）。
- 条件列名 `condition_expr`（避开 SQL 关键字 CONDITION，裸 DDL 无需引号）。

### 验证

- `go test ./cmd/... ./internal/... ./pkg/...` 全绿；`go vet` 无输出；新增：`pkg/stepcond`（语法拒绝矩阵/求值/错误可观测）、`domain/dag_orchestration_test.go`（容忍/skipped 依赖/重试授权豁免/条件 fail-closed/并发截取/回滚序裁剪）、`application/orchestration_controls_test.go`（agent 回执全链 19 例）、`http/step_retry_handler_test.go`、runbook 编排声明与 `depends_on` 往返回归、两处 `create_default_value_test.go`。
- `cd web && npm run build`（vue-tsc + vite）通过；`npx vitest run` **59 文件 559 例**全绿（较 538 +21）；`python scripts/check_architecture.py` 通过（6 个既存例外不变）。
- 两个 E2E 脚本 PSParser 语法校验 0 错误（BOM 保持）。
- **无 Docker/PG 本机环境**：`MarkRunningWithCap` 行锁语义、`ResetStepAndTransition` 事务 CAS、日志按轮次排序等 PG 路径有集成测试（`orchestration_controls_test.go`，无库自动 skip）与已编码 E2E，**live 验证留 dev**；fake 仓储单测不能证明这些 SQL 行为。

### 遗留边界（如实登记）

- 条件表达式只支持 `steps.N.status/output.field` 引用；不支持跨相位、参数、环境变量引用（有意——闭集）。
- 模拟模式（同步 `execute`）不求值条件、不应用并发度上限（模拟无真实副作用）。
- 重试要求任务已 drain 到 `failed`；`rollback_failed`/`rolled_back` 之后不可重试（人工介入终态）。
- 重试后终态钩子（巡检回写/通知/告警时间线）会再次触发：通知可能出现 failed→success 两条，属如实呈现。
- 终态推导/落账簿记的任务级互斥仍是进程内条纹锁（单进程部署假设不变）；并发度上限认领已走 DB 行锁不依赖该假设。
- 7 个其它模型的 `default:true` Create 零值替换待独立审计（见上）。

## 批次 L5h 登记（2026-12-15）：AI 开放 `execution.tasks.propose`（用户决策）+ 原生 K8s 资产盘点立项 + 执行导出暂缓

### 用户决策（L5g 评审，三项）

- **#8 执行结果导出——先不管**：登记为暂缓，方案与触发条件保留在 `docs/long-tail-gaps-review.md` §8，不排期。
- **#5 AI 开放 `propose` 工具——开放**：本批实施，见下。
- **#9 原生 K8s 资产盘点——立项**：立项文档 `docs/adr-k8s-native-inventory.md`（本批**不含代码实现**），见下。

### #5 实施：模型只能"提议"，不能"执行"

安全姿态不变，边界硬化（契约 `ops/ai-contract.md` §10.12.3，原"推迟"节整体改写并保留决策史）：

- **两个工具**：只读 `runbooks.list`（Runbook 目录，使"提议"可用——模型此前无任何途径得知模板 ID；迁移 `0116` 种子 read_only/admin）+ 唯一写入口 `execution.tasks.propose`。写入口位于**独立的提议注册表**（`buildChatProposalRegistry`，测试钉扎恰好 1 个条目、`dispatch`/`command.run` 在任何注册表不存在），只读注册表的"永不含执行类工具"不变量原样保留。
- **准入门**（Execution 侧一处修改，三条创建链路共用）：`source_type=ai_conversation` 的任务**即使低风险也落 `pending_confirm`**（此前低风险 → `pending_execute` 可直达调度，模型/UI 创建的 AI 任务因此可能跳过 CONFIRM）；high/critical 仍 `pending_approval`。`ai_source_gate_test.go` 钉扎。
- **闭集字段白名单**（用户评审提出的"字段白名单"前置问题）：仅 `runbook_template_id`/`reason`/`parameters(step_id→覆盖)`/`medium_id`/`dry_run`/`name`，**未知键整体拒绝**——`risk_level`/`environment`/`execution_mode`/`source_type`/`command_spec_id`/`arguments` 等任何能影响风险派生与准入的字段都不接受；`parameters` 键必须是模板 step_id、禁保留键、体积≤8KB；`reason`/`name` 折叠单行。只接受 Runbook 模板 + agent 执行族，不接受自由命令。
- **继承用户身份**：工具权限（`require_confirm`）+ 业务 RBAC `app:executions:create` 二次校验（用户无创建权限则模型同样没有）；任务以当前用户身份经 `TaskService.Create` 创建，无系统身份路径。
- **幂等键与 Loop 边界**（评审提出的另两个前置问题）：每回合最多 2 个新提议；同会话同模板未终态任务**复用**；同会话未终态 AI 提议总数≤5；闲聊模式拒绝；提议端口未装配（配置开关）时工具不可见且桥接不可达；会话级回合锁串行同会话回合。
- **审计与可见性**：`tool_invoke` + 新增 `execution_propose`（不含参数值）+ Execution `create_from_runbook`；任务 `parameters._ai_proposal` 保留来源与理由、名称 `[AI 建议]` 前缀、回答追加 `view.execution` 直达确认页并强制 `require_confirm`。
- **紧急停用**：`ai.execution_propose_enabled`（默认 true，显式 false 关闭；`runbooks.list` 不受影响）。
- **提示词**：基础提示词不描述 propose，仅在端口装配且非闲聊时追加「执行计划提议」段（明确"仅当用户明确要求才调用"）；该段是软约束，硬约束是上述 Schema/配额/权限/准入门。

**顺带修复的缺陷**：桥接层 `toolResultContent` 此前不下发 `status`——`allowed=true` 但参数非法/被拒/跳过的调用，模型只看到 `reason`，无法可靠区分"成功"与"业务失败"（对只读工具同样成立）。现在非 ok 状态一律携带 `status`。

**如实登记的残余风险**：提示词注入（日志/告警正文诱导调用）无法靠提示词杜绝，已限定为"至多 2 个/回合、5 个/会话、仍需人确认（高风险先审批）的待办任务，全程可审计"；`reason` 是模型自述不是证据；同模板去重不比较参数；非 admin 角色须管理员显式授予 `app:executions:create` 并绑定两个工具权限；live 模型的真实调用行为留 dev 验证（单测以脚本化 fake 模型覆盖 Loop 全链）。

### #9 立项：调研修正了评审时的实现假设

`docs/adr-k8s-native-inventory.md`：仓库**已具备**立项所需三块地基——Integration `kubernetes+kubeconfig` 账号凭据链（kubeexec，Vault 解密 fail-closed）、纯 REST 只读客户端范式（CCE 客户端，分页/体积硬顶/只读 RBAC）、周期观测范式（`PodInventoryService`）；`go.mod` 无 `k8s.io/*`。因此评审时的"client-go + kubeconfig/ServiceAccount"方案修正为**纯 REST、v1 只走 kubeconfig 账号通道**（CCE IAM 网关通道仍未经真实集群验证 E8，不扩展）。范围：命名空间/节点/Deployment/StatefulSet/DaemonSet/Service（Pod 不实体化）；落 `asset_resource`（`source=k8s_sync`）+ `located_in`/`routes_to` 边；Service ClusterIP **不写** `private_ip`（该列是 IP 精确关联权威入口）；默认关闭的周期 worker；切片 K0–K5（K6 后续）。待用户确认的 5 个设计点在 ADR §6，均有推荐默认。

### 验证

- `go build ./...`、`go vet`、`go test ./cmd/... ./internal/... ./pkg/...`（含新增：`chat_tool_execution_test.go` 19 例、两个适配器测试、`ai_source_gate_test.go`）；`web` build + vitest；`check_architecture.py`；PowerShell 脚本无改动。
- 迁移 `0116` 仅种子权限，版本钉值测试同步；基线同步 `README.md`/`ops/migration-contract.md`/`migrations/README.md`/`docs/release-checklist.md`/`docs/demo-flow.md`/`deployments/README.demo.md`。
- **未验证**：真实模型对 `runbooks.list`/`propose` 的调用质量；真实 PG 下 AI 提议任务的完整确认→执行闭环（`ai_conversation` 来源 + Runbook agent 展开）——留 dev。

## 批次 L5i 登记（2026-12-16）：203 环境首次 live 验收（主链路+执行链+AI mock 链）+ 实测暴露缺陷修复（`93582be7`/`394732c2`/`a8627c4d`）+ 7 模型 `default:true` 清零

### 背景

L5c–L5h 于 2026-12-16 上午以**单批次提交 `911a4faf`** 落库（交接决策"提交怎么拆"就此落定：单批次 + 后续修复独立提交）。同日下午在 203 环境（Docker/PG 可用）进行首次 live 验证（范围为迁移+真库集成测试+主链路与执行链 E2E+真实 agent 联调，知识库/工单/审计防篡改/维度切换器等模块脚本不在本轮范围），暴露并修复两个只有真实 PG/真实 agent 才能暴露的缺陷，产生三个修复提交。本批无新功能切片，登记内容为修复清单、live 验证证据与仍未验证项。203 部署最新 `a8627c4d` 时工作区干净；`readyz=ready`（migration 子项 latest=applied=**0117**）、`healthz=ok`、前端 index/静态资源 200。面向接手人的汇总版见 `docs/handover-2026-12-16.md`（第二版）。

### 变更清单（三个修复提交，均已入库）

- **`93582be7` 修正 L5h 发布后验收脚本与资产时间窗语义偏差**：Pod IP 开放版本按契约固定只覆盖到 `last_seen_at` + PG 持久化测试语义补强；执行编排条件求值时机与日志读回断言修正、依赖等待回归测试；按 L5h `execution.tasks.propose` 语义更新 Agent Loop E2E、mock 注释与工具边界文档（验收清单 9.7.12/9.7.13/9.11.x 同步改写）。
- **`394732c2` 修复执行实测暴露的启停持久化与编排摘要问题**：**移除七类 enabled 模型的 GORM `default:true` 标签**（`alert_source`/`ai_provider`/`integration_account`/`inspection_policy`/`asset_match_rule`/`asset_db_direct_credential`/`knowledge_category`）——L5d 批次登记的"7 个其它模型待独立审计"缺口就此关闭，非测试代码 `default:true` 零命中，各模型补 `PersistsDisabledAsDisabled` INSERT 绑定钉扎；agent 注册后立即心跳再进 lease 轮询（此前启动即 lease 必 412，实测暴露）；容忍失败任务摘要改相位统计口径（simulated/agent 两路径同口径，执行契约同步）；`e2e-execution-agent.ps1` 收尾禁用本 run 创建的可调度资源、override 任务执行到终态；`TestDBExecHappyPathStreamsRowsAndSettles` 竞态修复。
- **`a8627c4d` 修复直连凭据登记列宽与禁用态回读**：**迁移 0117**——`asset_db_direct_credential.credential_id` 由 `varchar(36)` 放宽到 `varchar(64)`；管理面 upsert/回读改用含禁用行的实例查询（采集链仍只消费启用凭据），修复 `enabled=false` 创建后回读为空与重复登记误判；补真实 PG 列宽回归、服务/HTTP 禁用态测试；迁移版本钉扎同步到 0117，基线同步 `migrations/README.md`/`ops/migration-contract.md`/凭据契约。**下一个迁移版本号为 0118。**

### live 验证记录（2026-12-16，203 环境）

**迁移**：0099–0117 全部在真实 PG 应用成功，`latest_version=applied_version=0117`，重复执行幂等；0117 真库复核 `credential_id` 列宽 64、首次登记 `dbcred-<uuid>`（43 字符）正常落库。

**真实 PG 集成测试**（此前因无库全部 skip，首次执行）：

- `internal/execution/infrastructure/persistence/` 20/20 PASS——`MarkRunningWithCap` 精确性（行锁计数不超发）、`ResetStepAndTransition` 事务 CAS、日志 `(attempt,sequence)` 排序、零值更新/创建。
- `internal/asset`：`TestPodIPVersion*` 4/4（时间窗用例修复后）、直连凭据真库回归 PASS；`internal/ai`/`alert`/`observability` persistence PASS；`pkg/database`（迁移升级/checksum drift/版本钉值 0117）PASS。
- `internal/execution/application` `-count=3` 稳定 PASS；`internal/agentruntime` PASS（新初始心跳顺序测试）。

**E2E（官方脚本未改，203 实测）**：

- 主链路 `e2e-alert`/`e2e-asset`/`e2e-runbook`/`e2e-execution` 4/4 PASS。
- `e2e-execution-agent` 两连 PASS：容忍摘要精确断言 `步骤统计：成功 2，跳过 1（1 个步骤失败已按 continue_on_fail 容忍）`；cleanup 后 `media_enabled=0/agents_enabled=0`；override 任务终态 `success`。
- `e2e-execution-agent-permission` PASS（含批次 L5d viewer 重试 403）。
- `e2e-ai-agent-loop`（外部 mock `/v1`）PASS：只读工具、上下文发现、4 轮预算耗尽 `agent_loop_exhausted`、图片消息持久化；`/__debug` 形状断言因外部 mock 按设计跳过。

**真实 `cmd/agent` 联调**：注册后立即心跳，启动不再 412；Runbook 展开 DAG 真实执行——成功 4/跳过 1（`condition_false`）/容忍失败 1，下游照常解锁，任务摘要相位统计口径；真实 `df` stdout/stderr 日志回传（回执文案明确服务端按 `allowed_exit_codes` 判定）；失败→CONFIRM 重试→`attempt=2`→双轮日志 `attempts=[1,2]` 正常。

**L5c 审批 live**：四眼自审拒绝、批准推进 `pending_confirm`、`pending_approval` 不可租约/不可确认、**申请人撤回→任务 `cancelled`**（`approval withdrawn by applicant`）。

**7 模型修复 live 闭环**：6 个支持禁用创建的模型（`alert_source`/`ai_provider`/`integration_account`/`inspection_policy`/`asset_match_rule`/`asset_db_direct_credential`）live 验证 `enabled=false` 创建→GET/DB 均为 false；`asset_db_direct_credential` 全链——禁用创建→列表回读可见（管理面含禁用行）→省略口令二次 upsert 不重复登记且密文保留（56 字节）→启用→删除；`knowledge_category` 创建 API 本无 `enabled` 入参（设计恒启用），tag 移除由录制测试钉扎。

**其他**：SSE `log_id` 去重 live 专项——stdout 高序号先到、stderr 低序号后到仍送达，3 帧各 1 次、`log_id` 唯一无重复；Runbook 模板 `enabled=false` 创建→回读/DB false；headless Chrome 渲染登录页成功（`登录 - AI 运维平台`、用户名/密码表单）。

### live 暴露并已修复的真实缺陷（如实登记）

1. **`credential_id` 列宽 SQLSTATE 22001**（只有真实 PG 能暴露）：应用层生成格式 `dbcred-<uuid>` 为 43 字符，列宽 `varchar(36)` 使首次登记在真实 PG 必败——fake 仓储与录制型测试均不可见。修复：迁移 0117 + 真库回归。
2. **PodIP 时间窗测试语义偏差**：Pod IP 开放版本契约语义为只覆盖到 `last_seen_at`，PG 持久化测试断言口径偏宽，真库执行暴露。修复：`93582be7` 按契约固定并补强测试语义。
3. （启动期/竞态级，同批修复）agent 启动即 lease 必 412——注册后未先心跳；`TestDBExecHappyPathStreamsRowsAndSettles` 竞态。

### 仍未验证 / 交接待办（如实登记，防止误判已验收）

- **真实模型调用 `runbooks.list`/`execution.tasks.propose`**：仅 mock 链路验证（缺参 `invalid_argument` 拒绝面已 live）；真实模型的调用时机克制性、"仅问诊断结论时不创建任务"、合法参数成功创建待确认任务均未观察。生产保持 `ai.execution_propose_enabled=true`（默认值）前需 dev 真实模型观察周期——验收清单 9.15.13 保持未验。
- **前端交互式验收**：仅登录页 headless 渲染；重试按钮、步骤表「已容忍」标注、模板编辑器新字段（失败容忍/条件/并发度）、AI 回答 `view.execution` 跳转均未点验。
- **非 admin 角色矩阵**：`app:executions:create`/`runbooks:create`/`execution.tasks.propose`/`runbooks.list` 现仅绑 admin；角色范围未定，放行/403 矩阵未测（viewer 仅覆盖 403 面，验收清单 9.15.14①③④⑤ 保持未验）。
- **原生 K8s 资产盘点**：零代码；ADR §6 五个设计点待用户决策；K0–K5 未开始，K1 真实集群验证（kind + CCE 各一）为硬门控。
- **多副本水平扩展**：终态推导互斥仍为进程内锁，需分布式锁或单实例部署前提。
- **L5c 既有遗留不变**：审批回推失败无补偿对账（运维兜底=撤回审批单）；admin 自建 high/critical 不能自批（单管理员环境需第二审批身份）。
- **验收清单 48 处 `[ ]` 如实保持未勾**：它们属知识库/工单协同/审计防篡改/维度切换器/资产信任分层/RDS Postgres 证据等模块 live 项，对应脚本（`e2e-knowledge`/`e2e-ticket`/`e2e-incident`/`e2e-change`/`e2e-postgres-history` 等）不在本轮执行范围；本轮回填的是 9.5/9.15/9.32 表内行级证据注解与脚本覆盖/实况注（9.5 表 8 行、9.15.14 行、9.32 证据注、9.5 节脚本覆盖与实况修订注 3 行、9.5.18 行内 PG 真库注，共 14 处）。

## 批次 L6 登记（2026-12-17）：单实例默认可用收口、admin 授权超集修复与 worker 部署形态硬化

### 背景与决策

用户反馈：外部系统已接通且使用 admin 登录，但平台仍表现为"半残疾"——告警不进、巡检不跑、执行直连/回收不派发、通知失败不重试、工单附件 503。根因不是主链路代码缺失，而是两类默认 gate 叠加：①核心后台 worker 历史上默认 false；②后续权限/数据范围/AI 工具权限种子漂移导致内置 admin 并非真实超集。用户同时要求"先上线可用，后续可在前端选择性关闭或用权限限制"。

本轮决策是**单实例模块化单体开箱默认可用，运维可显式收敛**，不是放松执行安全边界：worker 只消费已进入 Execution/Inspection/Alert/Notification 状态机的数据；真实执行任务仍必须经过 RBAC、风险等级、审批、`CONFIRM`、Command Spec 与审计。没有实现"运行时前端总开关"新切片——前端日常收敛继续走既有业务对象启停（告警源、通知通道/模板、巡检策略、执行介体/Command Spec/Agent、AI Provider 等）；worker 开关仍是部署级静态配置，修改后重启生效。

### 变更清单

- **核心 worker 默认值翻正**：`pkg/config` 零配置默认启用告警拉取、静默到期恢复、通知自动重试、巡检定时调度、执行 Agent lifecycle、cloudrun/kubeexec/dbexec 平台直连派发，并补齐扫描间隔/重试参数默认值。显式 YAML/env `false` 仍优先，不会因升级被强行覆盖；启动日志新增 `core worker configuration resolved` 便于核对最终生效值。
- **部署形态**：dev/prod compose 显式注入 8 个 worker 开关且允许宿主环境覆盖；prod compose 挂 `aiops-ticket-attachments` 命名卷，Dockerfile 预建 `/data/ticket-attachments` 并交非 root 运行用户；dev compose 同样挂卷。`AIOPS_TICKET__ATTACHMENT_DIR` 在 prod 使用"未设置才默认"语义，显式置空仍可关闭附件端点。
- **Kubernetes 参考形态修正**：API 多副本显式关闭全部核心 worker；新增单副本 `aiops-worker` Deployment 统一承担后台调度，并使用 `strategy: Recreate` 降低滚动更新双副本并存窗口。文档明确这不是 leader election，不等于 worker 高可用。
- **工单附件 v1 开箱启用**：`config.example.yaml` 本机 dev 默认 `./data/ticket-attachments`，compose 默认 `/data/ticket-attachments`；仍是单实例本地磁盘，多实例一致性/对象存储未承诺，显式空目录仍诚实 503。
- **迁移 `0118_repair_admin_superset`**：幂等把当前已种子 `iam_permission`、`iam_data_scope`、`iam_ai_tool_permission` 全量补齐绑定到内置 admin 角色，吸收历史环境手工授权漂移/部分迁移补跑缺口；不解锁/重置/创建用户，不改非 admin 角色。后续新增权限迁移仍必须显式绑 admin，不能依赖该修复迁移兜底。
- **文档与前端口径**：alert/notification/inspection/execution/ticket/migration 契约、release checklist、验收清单、demo-flow、deployments README/K8s 参考、前端 API README 与巡检表单 hint 同步；修正 release checklist 中"Notification 未交付"的过时表述。
- **测试竞态修复（test-only）**：AI 测试 fake evidence collector/snapshot store 增加互斥；execution 测试 fake task/step repo 改为深拷贝并提供带锁 snapshot，`stepByID` 不再绕过 repo mutex 直接读 rows。这修复的是测试夹具在异步 worker 下的数据竞争，不改生产行为；全量 race 套件首次在本机完整通过。

### 保留边界（不能误读）

- 旧环境如果沿用显式写了 `worker_enabled: false` 的 YAML，升级后仍是 false；这是可配置收敛语义。必须按 release-checklist 3.14 逐项评审或改用 compose env 默认。
- worker 打开不等于外部系统已接通：CES/Zabbix 源、通知通道/模板、巡检策略、集成账号、介质、Command Spec、凭据和 AI Provider 仍需真实配置。
- `ai.postgres_direct_enabled`、`ai.process_metrics_enabled`、asset pod/service/trace scan、`ai.gap_probe_enabled` 等外部依赖或安全敏感能力仍保持显式 opt-in；telemetry/audit retention 也不在本轮默认开启范围。
- 附件仍是本地磁盘 v1；Kubernetes 参考配置不启用附件。多副本共享附件/对象存储是后续切片。
- 权限修复后，已登录前端会话可能需要重新登录才能加载最新菜单权限；后端 API 鉴权仍以服务端实时权限为准。

### 验证

- `go test ./cmd/... ./internal/... ./pkg/...` PASS；`go test ./cmd/... ./internal/... ./pkg/... -race -count=1` PASS（含上述测试夹具竞态修复）。
- `go vet ./...` PASS；`python scripts/check_architecture.py` PASS（main.go 回到 799 行，未新增基线例外）。
- `cd web && npm run build` PASS（vue-tsc + vite）。
- `configs/config.example.yaml`、三个 compose 文件、`deployments/kubernetes.md` 12 个 YAML 块解析通过；dev/prod `docker compose config --quiet` 通过，并验证显式 false/显式空 attachment env 可覆盖默认值。
- `pkg/config` 新增默认 true、YAML 显式 false、env 显式 false 三组钉扎；`pkg/database` 新增 0118 静态迁移钉扎并把 latest 版本钉到 0118。
- ~~**未验证**：本机 Docker daemon 未运行，未做镜像 build、真实 PostgreSQL 0118 迁移、compose 启动、附件实际上传/下载或 worker live 观察；这些必须在 203/dev 环境按 release-checklist 复验。~~（**已收官**，见下方 live 复验记录）下一个迁移版本号为 **0119**。

### live 复验记录（2026-12-17，203 环境，部署 `406d167`）

- **发布与迁移**：备份 `/aiops/backups/pre_406d167_20261217/aiops_full.dump`（14.9MB），回滚标签 `rollback-20261217_1015`；迁移 **0118 应用成功**（pending 1 → applied），幂等复跑 `applied 117 / files 117 up to date`；双镜像重建 + api/web 强制重建后 `readyz=ready`（latest/applied=0118）、`healthz=ok`、前端 200、启动日志无 error。
- **admin 授权超集（迁移 0118 验收）**：`iam_permission` total=80 / admin=80 / **missing=0**；`iam_data_scope` total=1 / admin=1 / missing=0；`iam_ai_tool_permission` total=29 / admin=29 / missing=0。
- **worker 默认启用**：启动日志 `core worker configuration resolved` 8 个开关全部 true；alert sync（30s）/silence expiry（60s）/notification retry（60s，max_attempts=3）/execution agent lifecycle（60s）/cloudrun、kubeexec、dbexec（各 15s）started 日志确认；inspection scheduler 配置解析为 true 但无 started 日志输出（见下方后续修复）。
- **工单附件（含命名卷）**：compose 命名卷 `deployments_aiops-ticket-attachments-dev` 挂载 `/data/ticket-attachments` 生效；实测创建工单 → 上传 42B 附件 → 列表 1 条 → 下载 HTTP 200 且内容 `cmp` 完全一致 → 文件落盘 `<ticket_id>/<attachment_id>.log` → 删除 → 列表 0，全链通过。
- **E2E 回归 8/8 PASS**：`e2e-alert`/`e2e-asset`/`e2e-runbook`/`e2e-execution`/`e2e-ticket`/`e2e-inspection`/`e2e-execution-agent`/`e2e-execution-agent-permission`；套件收尾无残留（media_enabled=0 / agents_enabled=0 / mock_provider=0），附件目录测试文件已删，无 xreg 容器。
- **`e2e-identity-access` 初次失败定位为脚本自身缺陷（既有 bug，非 L6 引入）**：`me/permissions must be sorted ascending` 断言用 PowerShell `Sort-Object`（文化排序）构造期望序，与 API 的 Go `sort.Strings` 字节序不一致（`app:ai:chat` 被排到 `app:ai.analysis:analyze` 前，44 处位置差异）；实测 API 响应正确——80 项、去重、字节序 `sorted=True`。临时副本改 Ordinal 比较后重跑 **PASS**（admin 80 项、viewer 7 项）。
- 复验后 203 收尾状态：`HEAD=406d167`、工作区干净、`readyz=ready 0118/0118`、web 200。

### 后续修复（复验暴露的两项小问题，随本登记提交）

- **`scripts/e2e-identity-access.ps1` 排序断言改 Ordinal**：admin/viewer 两处由 `Sort-Object`（文化排序、跨环境不稳定）改为 `List[string].Sort(StringComparer.Ordinal)`，与 API 字节序对齐；本机实测 Ordinal 序与 Go 字节序一致、原数组不被排序污染（断言非空转）、乱序输入仍可被 `Compare-Object -SyncWindow 0` 检出。同类排查：其余脚本的 `Sort-Object` 均为数值排序或仅展示用途，无同类缺陷。
- **inspection scheduler 补 started 日志**：`cmd/api/helpers.go` 与其他 worker 口径一致输出 `inspection scheduler worker started`（含 scan_interval_s），便于运维确认调度器实际启动；纯日志增强无行为变更。
- 验证：`go build ./...` PASS；修改后脚本 PSParser 解析通过；Ordinal/文化排序行为与断言有效性经本机 PowerShell 实测（如上）。两项修复不改变 203 已验证的运行时语义。

## 批次 L7 登记（2026-12-17）：203 live 验证回填、审计哈希链精度缺陷修复与提议可读性改进

### 背景

用户在 203 环境（`HEAD=b140d91`，真实集成：华为 CES 只读 AK/SK、signoz-prod、真实模型 glm5.3/deepseek）对验收清单 48 处 `[ ]` 做了一轮系统 live 验证，发现并报告 1 个真实缺陷（审计哈希链）、2 个脚本缺陷、1 个文案缺口与 2 个改进建议。本轮据此修复代码/脚本并回填文档；**修复未部署 203**，audit 链修复与复验是后续硬门控（见文末边界）。

### 203 live 验证结果回填（验收清单）

- 48 处 `[ ]` 本轮**勾选 23 处、保留 25 处未勾**（均带逐项证据注）：知识库后端 9/10 勾（余前端实体编辑已由 vitest 4/4 本地复跑补勾，实为 10/10 中 9 项 live + 1 项 vitest）、工单 6/16 勾（状态机/参与人/评论/关联/过滤/鉴权负向）、审计 2/5 勾（篡改/删除检出、backfill 幂等——克隆库实测）、维度切换器 3/8 勾（unknown 哨兵筛选、ai-focus 维度缓存、变更快照不回溯）、资产信任分层 1/8 勾（降级登记与命中登记双向）。
- **保留未勾的 25 处全部带精确证据注**，缺口分四类：①前端交互（顶栏/标注/localStorage/工单页/删除向导/登记弹窗）本轮无浏览器交互；②配置分支需改配置重启（无模型 503、attachment_dir 置空 503、通知 channel、process_metrics、retention 启用）；③外部依赖受阻（SigNoz query_range 500 致 discover-inventory 分支、OBS 华为服务端 500、CCE 零资源）；④子路径未单独实测（POST verify 命中重验证、工单非法 category 400 等）。
- 真实模型 propose 门控实测（203）：克制性 PASS（分析类提问未发起 propose）；显式请求在临时启用兼容介体后成功创建 `pending_confirm` 任务（`f43b4775-…` 保留为证据），duplicate 复用语义正确；**单轮样本不等于"观察一个周期"**，9.15.13 生产门控表述不变。

### 缺陷修复（4 项）

1. **P0 审计哈希链纳秒/微秒精度缺陷**：`ComputeEntryHash` 原用纳秒 `createdAt` 算哈希，PostgreSQL `timestamptz` 只存微秒，读回重算必失配——203 主库 19245/19270 行 `entry_hash mismatch`（仅 25 行纳秒尾数恰好为 0 幸存）。修复：canonical 时间统一 UTC 微秒截断（domain）；写路径落库前截断（repository）；`audit-verify -repair` 重链模式 + 应用层编排 + `RechainRows` 批量写回——**先取证区分"可由精度解释的历史失配"与真实篡改，不可解释失配拒绝静默重链**；契约 `ops/audit-contract.md` §8.1/§8.2 修订 + 新增 §8.5 缺陷与修复语义登记。PG 集成测试（往返精度 + 重链写回）已编写，本机无 PG skip，**必须在 203 或有 PG 环境执行**。
2. **P2 `e2e-knowledge.ps1`**：分类列表断言把 `{items:[...]}` 误当数组遍历，修为读 `.items`（接口/前端本就返回 items 包装，纯脚本缺陷）。
3. **P2 `e2e-ai-knowledge.ps1`**：外部 mock 模式 debug 基址误拼 `/v1`（`.../v1/__debug/last-request` 404），修为剥离 `/v1` 后缀；同类排查其余 AI 脚本无此缺陷。
4. **P3 资产删除阻塞文案**：补资源名（原 `资源存在 1 条拓扑关系…` 缺资源名），单测 `TestAssetService_DeleteResourceBlockedMessageIncludesNameAndCount` 钉住。

### 提议可读性改进（用户建议落地，非缺陷）

- **介体不兼容错误具体化**：`mediumSupportsSpec` 原对类型/能力/白名单/禁用四类失败均返回裸 sentinel，经 `MapSentinels` 泛化后模型只见 `invalid execution argument` 无法自纠（203 实测真实模型因此空耗 invalid_argument 轮次）。现改返回 typed `apperr` 带具体原因（介体类型与允许清单、缺失 capabilities 清单、白名单、禁用状态）；新增 `prefixError` 帮助函数保留 Code 与原因追加上下文（避免 `wrapExecError` 把 typed 错误降级 INTERNAL）；自动介体选择的逐介体排除原因同步使用详细文案。错误码不变（INVALID_ARGUMENT/FAILED_PRECONDITION），execution-contract 无需修订。
- **`runbooks.list` 暴露介体要求**：步骤新增 `medium_requirement`（`medium_type`/`environment`/`region`/`network_zone`/`capabilities`，空 selector 缺省），模型提议前可自判兼容性；system prompt 同步说明自判与按拒绝原因如实告知；`ops/ai-contract.md` §10.12.3 同步登记。目录适配器测试钉住 selector 暴露/空 selector 缺省两态。
- 测试用户清理建议（`viewer_e2e_*`/`matrix_viewer_*` 累计 5 个）未在本轮实施——属 203 数据运维非代码变更。

### 验证

- `go test ./cmd/... ./internal/... ./pkg/...` PASS；`go vet` PASS；`python scripts/check_architecture.py` PASS（6 个既有例外不变，未新增）。
- `cd web && npm run build` PASS（vue-tsc + vite）；`entityEditor.spec.ts` vitest 4/4 PASS（验收清单知识库前端项的钉扎机制）。
- 审计 domain/application 单测 PASS（精度契约、legacy 取证、重链编排）；PG 集成测试本机无 PG 按设计 skip。
- execution 全包测试 PASS（介体错误文案改动无回归）；AI 全包测试 PASS（目录/prompt 改动无回归）。
- 两个 PowerShell 修复脚本 PSParser 语法解析通过（注意 PS 5.1 需显式 UTF-8 读取，无 BOM 文件按 ANSI 读会误报）。

### 保留边界（如实登记）

- **修复未部署 203**：审计写路径修复只防新增行失配；存量 19245 行须按契约 §8.5 流程在 203 执行 `-repair`（建议先克隆库验证修复行为、备份后再动主库），之后 `/api/audits/verify` 与 CLI 复验通过才可勾选验收清单 1348/1349——本轮如实保持未勾。
- 前端交互验收、9.17.13/14（长事务场景+RDS IAM+SigNoz 500）、真实 Zabbix/RDS 直连/通知机器人、并发上限压力、多副本分布式锁、K8s 盘点（零代码待决策）、非 admin 其他角色矩阵、正式发布签字——本轮状态不变，仍不可验收。
- 真实模型 propose 单轮样本不等于观察周期；`ai.execution_propose_enabled=true` 生产门控表述不变。

## 批次 L11 登记（2026-12-17）：SigNoz 扫描查询构造修复 + 脚本断言纠正（203 深度探测驱动）

### 背景

用户 203 深度探测推翻"SigNoz 服务端故障"假设：SigNoz 服务本身健康（version 200、短窗查询全通），500 是**本平台扫描查询构造触发**——`ListServiceCounts` 以 24h 窗口 + stepInterval=86400 做 groupBy 聚合，超出 ClickHouse 资源限制（logs 30m 即 500，traces 6h/step3600 可通）；同时发现第二个缺陷：EE 构建（feature-iam-e2d0a20）聚合 series 数据点字段是 `values` 而非开源 v0.x 的 `points`，成功响应的计数恒解析为 0（服务名靠 labels 幸存，计数全灭）。L1298 因此从外部依赖回到代码侧。

### 修复内容

- **自适应扫描窗口**（`service_inventory_scanner.go`）：每账号×数据源从 24h 起步，遇服务端 5xx 逐次减半（下限 10m），成功窗口内存缓存供后续扫描直接复用（避免每次扫描重复探测失败窗口）；4xx/网络错误不重试（构造问题减半无意义）；降级写 `scan window degraded` warn 如实呈现。窗口语义为 best-effort 覆盖，已登记契约 `ops/cloud-observability-contract.md` §1225。
- **series 解析兼容**（`signoz/client.go`）：`querySeries` 命名类型同时声明 `points`/`values` 字段，`dataPoints()` 访问器 points 优先合并；`ListServiceCounts` 与 `QueryMetrics` 共用——后者同样消费该结构，同一缺陷的潜在影响面一并封闭。
- **5xx 分类助手** `IsServerSideQueryRangeError`：置于错误构造点同包，避免分类逻辑散落。
- **脚本断言纠正**（`e2e-postgres-history.ps1`）：`application_logs` level 断言从 `optional` 改为 `application_cause_required`——v2 profile 权威语义（design §6.5，该组满足应用原因才可能由假设进入推断但不阻断分类）；注意 `postgres_db_logs` 的 `optional` 断言是**正确**的未动。
- 验收清单 L999 文本纠正（optional→application_cause_required）并登记 203 实测证据（v1 schema/掩码/长度/facts 指针/四类候选来源/零命中 limitation 全过）；脚本整体跑通与少数分支未实测，保持未勾选。

### 批次 L11b 追加（2026-12-17）：discover-inventory 提升短路缺陷修复（203 复测暴露）

L11 部署后 203 复测：扫描修复本身通过（`scanned=142`、141 候选、降级窗口 logs 11m15s/traces 12h、缓存后 54.7s→7.6s），但用户精心设计对照实验（登记未验证 `xk-order2` 再扫描）发现第三个缺陷——**`promoted` 恒为 0**：`DiscoverServiceInventory` 先做 `serviceInventoryResolvable` 短路，而已登记未验证身份的别名在 `unverified_service_names`、资源与身份同名，resolvable 一律视为「已解析」，第 190 行提升逻辑不可达。且该端点此前**完全无测试覆盖**——缺陷从批次 X 存活至今。

修复：提升判定前置到 resolvable 短路之前——清单命中本身即独立证据，已登记未验证身份先尝试提升；未命中提升条件（未登记/已验证/执行器未装配）再落入既有解析判定，其余计数语义不变。补测试 4 例（提升命中/已验证计数/未知名建候选/proposed 观测更新不提升），全量 go test PASS。

**203 复测通过（`6f15c969`，2026-12-18）**：登记未验证 `pv-flow` 后扫描 `promoted=1`（`promoted_identity_ids` 含其 ID）、资源 verified/别名迁层/候选 last_verification 快照/审计 promote 齐全；二次扫描正确转入 `already_resolved`（1→2）——状态机闭环成立。**L1298 翻勾，验收清单 46/50**；剩余 4 项全部为真外部依赖（L999/L1000 脚本跑通与 idle 场景分支、L1340 CES 进程监控、L1343 OBS/CCE）。

### 验证

- 新增测试 7 例全过：values/points 双形态计数解析、5xx 分类、自适应窗口减半至成功/缓存复用/下限放弃/4xx 不重试。
- vet/架构检查 PASS；全量 go test 见提交前记录。
- 203 live 复测待部署：`discover-inventory` 应返回 scanned>0（traces 6h 内必有服务），日志可见窗口降级 warn（logs 源）。

### 外部依赖终态确认（本轮探测后）

- L1340：华为 CES 进程监控未配置目标进程（`enableProcesses is empty`），且 X6 代码路径只读 CES `AGT.ECS` 的 proc_<hash>_*——即使 node_exporter 开进程采集也走不通当前路径。解锁需华为云 CES 配置进程监控（外部）或改接 Prometheus 采集（代码工作，留待需求驱动）。
- L1343：华为 OBS 服务端 500 InternalError（有 RequestId 实证）+ CCE 无真实资源，纯外部。
- L999/L1000 剩余分支：idle_in_transaction 场景与超限快照裁剪需特定场景构造。

## 批次 L10 登记（2026-12-17）：第二层配置批次收官——45/50，剩 5 项纯外部依赖

### 窗口 A（无重启）：无模型/空输出 503

ProviderRegistry 为内存 map 运行时读写（禁用 provider 即时生效无需重启）。203 实测：禁用全部类型 b provider 后 AI 摘要/复盘均 503 UNAVAILABLE；临时 mock provider 返回空 content 后两者均 503 empty model response 且失败不产生成功审计；恢复后 200。L1336/L1337 翻勾。

### nginx 修复 live 复验

`b9f41fa1` 重启 web 后：2MB 合法附件经 80 端口 200（修复前 nginx HTML 413），11MB 为后端 JSON PAYLOAD_TOO_LARGE——请求穿透链路正确分层。

### 窗口 B（启用类一次重启）：通知/retention 通过，process_metrics 前置门落空

- **L1339 翻勾**：绑定 webhook channel 后创建/流转/指派各产生一条 notification_message（success，attempts=1），接收器实测 3 次 POST 200。运维发现：接收器放 api 共享 netns 时 API 重启即失效——接收器应放 compose 网络（deployments_aiops-net）。
- **L1352 翻勾（retention 设计内破坏性测试）**：retention_days=8 + archive_dir + scan_interval=60s。第一轮清理 44013 行（40617 legacy 未链化 + 3396 链前缀），三轮见证审计含完整 payload，首轮 89 个 JSONL 归档离线校验 chain intact；终态 verify scanned=verified=17271 breaks=[] head_truncated=true 符合契约 §8.3。透明登记：后两轮 11 行的小归档随旧容器丢失（仍在事前 pg_dump 中），首轮完整。
- **L1340 挂起**：前置门实测指标源无 proc_<hash>_* 进程级序列（两条 ECS 告警真实分析 0 条进程证据）——功能依赖采集侧能力，归外部依赖。
- **重要部署发现**：`docker-compose.dev.yml` 显式设置 `AIOPS_TICKET__ATTACHMENT_DIR` env，优先级高于 YAML——置空 attachment_dir 必须同时覆写 env（用户用临时 compose override 解决）。viper 空 env 忽略语义叠加此层，文档级认知更新。

### 窗口 C（禁用+恢复）：L1338 翻勾

置空后上传/下载均 503 `ticket attachment storage is not configured`（诚实降级）；恢复原配置（md5 校验）后上传 200、readyz ready、链终态保持 head_truncated=true 预期。

### 验收清单终态：45/50

剩余 5 项全部外部依赖：L999/L1000（长事务场景+SigNoz）、L1298（SigNoz query_range 500）、L1340（进程级指标采集）、L1343（华为云 OBS/CCE）——不取决于本平台代码，待外部条件就绪。

## 批次 L9 登记（2026-12-17）：第一层 live 补测 4 项翻勾 + nginx body size 部署缺陷修复

### 背景

203 实机第一层纯 live 补测（未改代码未重启）：L1297 verify 命中提升、L1301 应用删除级联后果、L1303 AI 资产来源标注、L1344 错误语义负路径全部通过翻勾；L1338 附件 live 上传链路各分支通过，但暴露**第五处缺陷——部署层**：`aiops-web` nginx 未设 `client_max_body_size`，默认 1m 把 1-10MB 合法附件提前拦成 HTML 413（后端上限 10MB 根本收不到请求），验收清单推进到 40/50。

### 修复内容

- `deployments/nginx/web.conf` 与 `web/nginx.conf`（K8s）的 `location /api/` 增加 `client_max_body_size 12m`——覆盖后端 10MB 上限 + multipart 开销，超限仍由后端返回 JSON 413 而非 nginx HTML 错误页。上限链核对：全局 RequestBodyLimit 10MB（F-04）、工单附件 DefaultAttachmentMaxBytes 10MB、聊天图片 2MB base64（骑在 JSON 全局限制内）。
- 部署链路确认：compose 下 `docker-compose.web.yml` 以 `:ro` bind-mount `deployments/nginx/web.conf` 覆盖镜像内 K8s 版——203 只需同步代码后重启 web 容器即生效，不必重建镜像。

### 验证

- 配置类改动无单元测试；语法为 nginx 标准指令（http/server/location 上下文均合法，置于 location /api/ 内）。
- 203 live 复测待用户执行：重启 web 后经 80 端口上传 2MB .log 应 200（此前 nginx HTML 413），11MB 仍 413 但为后端 JSON 形态。

## 批次 L8 登记（2026-12-17）：前端交互验收与两项前端缺陷修复（203 实机浏览器操作）

### 背景

203 前端交互验收（用户实机浏览器按 A 维度切换器→B 工单→C 资产信任分层顺序逐项点击）：大部分项通过，同时暴露两项前端缺陷——①顶栏维度字典在应用新建/编辑后不自动刷新（`DimensionSwitcher` 仅 `onMounted` 加载，`loadOptions(force)` 从未被调用）；②服务身份登记弹窗点击「确定」不发请求——根源是 `:before-ok` 误绑定：Arco Modal 的确认前回调是声明 prop `onBeforeOk`（模板须用 `@before-ok` 事件形式），`:before-ok` 传入的是 Arco 未声明的 `beforeOk` attr，回调被静默吞掉；同文件 `:ok-disabled` 也不是 Arco prop（禁用态从未生效），同模式波及 `RelationFormModal`、`ServiceIdentityIgnoreModal` 共三处。

### 验收结果（203 实机）

- **通过翻勾**：1358 Dashboard 收窄+不适用标注、1359 列表随切换器重载+事件/巡检标注、1362 localStorage 持久化+URL 不传播、1335 `/tickets` 全链路（筛选/状态机按钮/解决时间写入与重开清空/指派参与人/关联幂等/评论时间线/告警详情创建工单预填自动关联）、1300 删除向导（关系明细/逐条/批量/清空后继续删除）、1302 资源列表关系数列+未验证标记。验收清单推进到 33/50。
- **缺陷待复测**：1356/1357（字典刷新）、1299（弹窗提交），修复后待 203 复测翻勾。
- 附带观察：AI 复盘前两次遇上游模型服务 503、第三次成功——非页面缺陷；工单 AI 复盘 markdown 渲染无注入、存为知识库草稿跳转预填+sessionStorage 清除均通过（1337 前端部分已验，余无模型/空输出 503 后端配置分支）。

### 修复内容

- **弹窗回调绑定**（三处）：`:before-ok` → `@before-ok`；`:ok-disabled="!canSubmit"` → `:ok-button-props="{ disabled: !canSubmit }"`。核对 Arco 源码确认 `onBeforeOk` 为声明 prop 且支持 Promise 返回值契约（false 阻止关闭），与仓库既有工作弹窗（`CreateTicketDialog` 等）模式对齐。
- **维度字典刷新**：`useAssetRegistry` 应用新建/编辑/删除成功后 `dimensions.loadOptions(true)` 强制刷新；`AssetDeleteWizard` 应用删除/级联删除成功后同样刷新。当前已选维度值即使从字典消失仍保持过滤语义（设计内，不阻断）。
- **回归测试**：新增 `serviceIdentityModals.spec.ts`（4 例）——因 unplugin-vue-components 编译期解析 arco 组件导致运行时 stub 无法拦截，测试直接挂载真实 Arco Modal 断言 `onBeforeOk` prop 契约与 submit 链路（jsdom 补 matchMedia/ResizeObserver polyfill）；`dimensionContext.spec.ts` 扩展 loadOptions 缓存/强制刷新/失败降级 3 例。

### 验证

- 前端 vitest 全量 60 文件 568 测试 PASS；`npm run build`（vue-tsc + vite）PASS；eslint 改动文件 0 error（warning 均为存量格式噪音，HEAD 版本同样存在）；`check_architecture.py` PASS。
- **203 live 复测通过（2026-12-17，`6d4618a2`）**：新建应用后不刷新页面顶栏字典即时更新（编辑集群 recluster→recluster2 同步即时）；登记弹窗必填缺失时确定按钮禁用生效（修复前从未生效）、提交后登记成功创建应用+未验证层资源并生成依赖候选；关系弹窗抽查同样禁用/提交正常。验收清单 1356/1357/1299 翻勾，推进到 36/50；维度切换器模块 8/8 全绿、资产信任分层 4/8。

## 批次 L7b 登记（2026-12-17）：canonical 表示归一化二轮修复（203 修复演练门控暴露）

### 背景

203 按批次 L7 清单执行：部署 `0d9618ff` 成功，克隆库 PG 集成测试两项 PASS，但 `-repair` 干跑**命中门控退出码 3**——`scanned=19793 already_consistent=31 legacy_authentic=19503 unverifiable=259 rewritten=0`，未做任何写回。用户逐条加密复算取证：**259 行全部非篡改**（链 prev_hash 连续性 100%），而是第二处 canonical 缺陷——①`tool_invoke.query` 写时 typed nil map canonical 为 `{}`、JSONB 回读为 `null`（247 行，复算 247/247 命中）；②`sync_finished.summary` 写时 struct 字段序 vs 回读 map 键序（12 行，复算 12/12 命中）。关键推论：该缺陷**持续产生新行**（L7 部署后新写入的此类行仍读回不可验证），绝不能 `-force`，必须先修 canonical 归一化。

### 修复内容

- **`ComputeEntryHash` payload 归一化**：哈希输入前先经 `json.Marshal→Unmarshal` roundtrip 归一化为纯 JSON 值——struct 字段序、typed nil map/slice、int/float64 等内存表示与 JSONB 回读表示归一统；对纯 JSON 幂等（encoding/json float64 最短往返保证）；不可编码 payload 回退原值（不劣于修复前）。爆炸半径封闭于 audit 模块（observability 的同名 CanonicalJSON 是独立实现，不受影响）。
- **取证恢复通用化**：`RecoverLegacyEntryHash` 跨「时间候选 × payload 表示变体」枚举——微秒原值优先（覆盖 L7 部署后、本修复前写入的第二代行），随后纳秒窗口（第一代行），每偏移量变体 0 优先（纯精度解释优先于变体解释，分类保守）；报告新增 `legacy_payload_variant` 单独计数仅靠变体命中的行。
- **写时表示重建器**（`cmd/audit-verify/legacy_variants.go`）：`tool_invoke` typed nil query 复原为 `{}`；`sync_finished.summary` 反序列化回 `*SyncBatchSummaryDTO` 复现字段序。类型感知重建只能放装配层——asset 依赖 audit 写审计，反向依赖成环。
- 契约 `ops/audit-contract.md` §8.5 扩展：第二处缺陷登记、归一化语义、变体取证口径、大整数（>2^53）按 float64 入链的有意语义、不可编码 payload 降级边界。

### 验证

- domain 新增归一化契约测试（typed nil map/slice、struct 指针、int/float64 写读一致；纯 JSON 幂等）与变体取证测试（第二代微秒命中、第一代窗口+变体联合命中、篡改行不命中）PASS。
- cmd 端到端复现测试（`legacy_variants_test.go`）：用真实 `SyncBatchSummaryDTO`（含嵌套 scopes）模拟写时哈希，**重建变体 canonical 与写时字节级相等**，取证命中；非目标 action/形状不产生变体。
- application 变体分类测试：无 rebuilder 时分歧行正确入 unverifiable 中止；注册后命中且 `legacy_payload_variant=1` 单独计数。
- PG 集成测试新增 `TestOperationAuditPayloadRepresentationRoundTrip`（typed nil+struct 真实库往返验证），本机无 PG skip，须 203 克隆库执行。
- `go test ./cmd/... ./internal/... ./pkg/...` 全量 PASS；vet/架构检查 PASS；触及文件 gofmt 干净（chain_verify/handler_test 为存量 CRLF 既有登记，未触碰）。

### 保留边界

- ~~主库修复仍未执行~~（**已收官**，见下方 live 复验记录）。
- 变体覆盖以 203 实测 population 为界：若未来出现新型表示分歧（未命中行），门控会中止——按既有模式扩展重建器，不得直接 `-force`。
- 已归档导出的缺陷行仍不在修复范围（离线只读证据），与首轮口径一致。

### live 复验记录（2026-12-17，203 环境，部署 `d285ab43`）——已收官

- **部署**：备份 `pre_d285ab43_20261217/aiops_full.dump`（15.2MB）+ 回滚标签 `rollback-20261217_1439`；双镜像重建后 `readyz=ready 0118/0118`、`healthz=ok`。
- **克隆库验证**：三个 PG 集成测试全 PASS（精度往返/重链写回/typed nil+struct 表示往返）；`-repair` 干跑 `scanned=19952 already_consistent=173 legacy_authentic=19779 (payload_variant=276) unverifiable=0 rewritten=19952`（1m31s）；复验 `verified=19952 chain intact`；二次 `-repair` 幂等 `rewritten=0`。`payload_variant=276` = 259 历史变体 + 17 条 L7 部署后新写入的第二代分歧行，符合预期。
- **主库修复**：低写入窗口确认后备份 `pre_repair_20261217_1443/aiops_full.dump`；`-repair` `scanned=19955 rewritten=19955 unverifiable=0` RC=0（1m24s）；**三口径复验全过**——CLI `verified=19955/19955 chain intact`、API `scanned=19956 verified=19956 breaks=[]`、无尾部断点无需二次收敛。
- **新一代写入验证**：修复后真实模型对话新写 `tool_invoke`（query=null 分歧形态，chain_seq 19959）即时验证通过（`verified=19962/19962`）——归一化对新行生效。
- **验收清单翻勾**：1348/1349 两项审计核心项已勾选（25+2=27/50）；审计防篡改 5 项中 4 项已勾，余 retention 启用分支（需改配置重启）未验。
- 收尾：克隆库已 drop，`HEAD=d285ab43`、dirty=0、`readyz=ready`、无遗留测试库。

## 批次 W6 登记（2026-12-19）：AI 拓扑编织 live 现场验收（203 实机，adr-huawei-native-first-sync W 系列收官）

### 背景

W1–W5（边模型/验证器/编织 worker/消费端门禁/生命周期）于同日在开发机落地并推送（`ea9e53c`，migration 0119–0121），W6 为切片计划的收官验收：真实环境编织一轮、抽样人审边质量、登记准确率基线。203 从 `6f15c96` 快进到 `ea9e53c`，重建 `aiops-api:dev`/`aiops-web:dev`（保留回滚标签 `rollback-20261219_1325`），启动自动应用 migration 0119/0120/0121，`/readyz` ready。验收期间临时开启 `weave_enabled`/`weave_lifecycle_enabled`（interval 60s）、`weave_max_batches_per_run=60`，验毕全部还原默认并重启，仓库 clean。

### 验收结果（203 live，2026-12-19）

- **PG 集成测试实跑（环境债清偿）**：独立 `aiops_test` 库非 skip 实跑——`TestWeaveRunRepositoryLifecycle`/`MessageTruncation`/`MarkRolledBack`/`TestResourceRelationRepositoryLifecycleMethods` 全 PASS；`internal/asset/{domain,application,interfaces/http}` 单测全 PASS。W1 起登记的"本机 PG 不可用按机制 skip"环境债就此清偿。
- **mock 全链路 e2e 全绿**：`e2e-topology-weave.ps1` 触发→success→分级计数→拓扑可见→回滚 `edges_deleted=49`→重复回滚幂等→拓扑清零。批次计数不变式 `completed+failed+capped==batch_count` 实测成立。如实登记：非空库 1886 真实资源需 49 批超默认 20 上限，脚本首次断言因 capped 失败、调大后全绿——属脚本对非空库的假设非功能缺陷。负样本 stats `?kind=weave_edge` 参数实测有效。
- **真实编织一轮**：真实华为云账号同步 partial（updated 1578，OBS enrichment 华为服务端 500 外部失败，stale=0，active 1886）；编织 run `6e4fd9c9-3b9d-4f6a-8afc-bbf9882daa6d` success——deepseek/`deepseek-v4.1-flash`，1886 资源 48/48 批零失败零截断，**verified 11 / inferred 0 / hypothesis 38**，dropped_invalid 0，**905,171 tokens / 约 26 分钟**。
- **准确率基线（全量 49 条人审）**：verified **11/11 = 100%**（EVS attached_to 5 + EIP bandwidth_id 4 + ELB member_instance_ids 2，逐条 labels 精确匹配复核）；inferred 0 条 N/A；hypothesis 38 条——确定性证据可证正确 15、合理推断未证实 6、无法判定 9、**可证伪错误/幻觉 8 = 21.1%**。四条典型错例与三类根因（验证器缺口/切批缺陷/模型幻觉）已登记 ADR §4.1 质量 backlog。
- **生命周期三路径 fixture 实测**：升档 T0→T1（名称级会话候选，审计 upgraded=1）、人工反向 T4 冲突让步 T3→T0（负样本 `weave_edge_conflict_yield`）、stale 降档 T3→T0（负样本 `weave_edge_evidence_lost`）；每换档轮恰一条 `action=weave_lifecycle` 汇总审计（共 3 条）；fixture 已清理、2 条负样本与 3 条审计保留作 live 证据。真实云资源不可删，故以 fixture 注入验证。
- **拓扑渲染人工检查**：实机画布截图确认三档视觉（AI verified 紫实线/inferred 琥珀虚线/hypothesis 灰细低透明默认展示）、三档视角筛选、列表信任级列、`ai_weave` 与 `cloud_sync` 派生去重单条渲染全正确。
- **成本基线**：1886 资源单轮 ≈90.5 万 tokens；6h 周期（4 轮/日）≈ 3.62M tokens/日；默认 20 批上限约 377k/轮 ≈1.51M/日。货币单价取决于合同，平台侧无单价。

### 质量结论与处置

T0 幻觉率 21.1% 不满足质量目标 → **周期编织维持默认关闭**；ADR §4.1 登记三项 backlog（W-fix-1 EVS device 后缀挂载规则/W-fix-2 分区亲和切批+宁可少报强化/W-fix-3 同名歧义 grounding），修复并复验前不评估开启。正向结论：verified 档 11/11 全对证明字段匹配验证器升档判据本身可靠，问题集中在证据无法进批/规则未覆盖时模型自由发挥的 hypothesis 档。

### 保留边界

- 真实账号仅 `cn-south-1` 单分区，跨分区编织不可发现的 live 语义未以真实数据覆盖（由 e2e 双账号分区运行与 `partitionWeaveBatches` 单测背书）。
- proposal-time 冲突让步未自然触发（库中无既有人工/持久化边），由单测 + W5 生命周期 fixture 让步背书。
- 203 遗留证据：真实编织 49 条 `ai_weave` 边（T3=11、T0=38）、2 条负样本、3 条生命周期审计保留；e2e 两个 fake 账号为 API 软删除状态（脚本正常清理形态）。

## 批次 W-fix 复验登记（2026-12-19）：W-fix-1/2/3 修复后 203 live 复验（adr-huawei-native-first-sync §4.1）

### 背景

W6 质量基线暴露三项 backlog 后，W-fix-1（EVS 复合 `cloud_resource_id` 前缀规则进验证器与查询期派生）、W-fix-2（切批改亲和遍历序切片 + prompt 反替代目标强化）、W-fix-3（投影补 `cloud_id` + `ambiguous_names` 歧义清单 + prompt grounding 纪律）于 2026-12-19 落地推送（`167bce1` → `fcfe31b` → `5dc58a3`）。203 以 git bundle 从 `a951048` 快进到 `5dc58a3`，只重建 `aiops-api:dev`（前端零变化，保留回滚标签 `aiops-api:rollback-20261219_1544`），`/readyz` ready、migration 0121/0121。验收期间临时启用 `weave_enabled=true` / `weave_lifecycle_enabled=true` / `weave_lifecycle_interval_seconds=60` / `weave_max_batches_per_run=60`，验毕全部还原默认并重启，203 仓库 clean。

### 复验结果（203 live，2026-12-19）

- **阶段 1 派生路径零成本首验**：查询期派生 EVS→ECS 复合 ID 边 696 条（SQL 对照）；拓扑 API 截断视图 42 条 `attached_to` 全部 `origin=cloud_sync`、方向 EVS→ECS 且前缀匹配 42/42；抽查 `e2e9bfe5-…-sdr→gf-ops-2rnhn`、`3c5e56db-…-sdb→pvoms-prd-cce-node05_gz` 方向/挂载正确；旧 run 13 条与派生同源边按权威序去重为单条（keyword 视图仅 `cloud_sync`）。
- **阶段 2 存量边升档**：生命周期实跑首轮审计 `topology_weave_lifecycle` `scanned=49 upgraded=8 downgraded=0 conflict_yielded=0`（id 65471）；旧 run 的 8 条正确复合 ID T0 边全部升 T3（8/8），7 条错配（含 `pvmom-ecs-s07qe→psd6s`、`pvc-658f76a0→8w9vc`）维持 T0；`ai_weave` 分布 T3 11→19 / T0 38→30。
- **阶段 3 真实编织一轮**：run `a7cf1cbf-d172-4807-ae7e-393496fea60d` success，deepseek/`deepseek-v4.1-flash`，1886 资源 **48/48 批零失败零截断**，**923,472 tokens / 约 19 分钟**（较 W6 905,171 +2.02%，符合投影增厚预期）；产出 **verified 813 / inferred 0 / hypothesis 255**，dropped_invalid 2、conflict_yield 0、already_present 0；批次计数不变式 `48+0+0=48` 成立。
- **阶段 4 全量人审与专项检查**：
  - verified **813/813 = 100%** 独立确定性复核通过：EVS→ECS prefix 615、EIP→bandwidth `bandwidth_id` 153、ELB→ECS `member_instance_ids` 45。**813 条全部与查询期派生同 triple**，显示层去重后不新增可见 verified 边（模型复述确定性规则）。
  - hypothesis 255 全量核对：目标/事实层可证伪错误 **0/255 = 0.0%**（W6 基线 21.1%）；确定性证据可证正确 187（EIP→ECS `private_ip` 177，其中 8 条同名私网 IP 由 `CCE-Dynamic-Provisioning-Node` 标签/带宽名唯一消歧 + ECS→bandwidth 链 10）；合理推断未证实 11（RDS→RDS replica 4、DMS→DMS broker 2、ELB→ECS 1、ECS→RDS 1、bandwidth→ECS 3）。
  - **新缺陷（严格类型化边口径）**：57 条 EIP→bandwidth 写成 `depends_on`（`bandwidth_id` 精确匹配目标、目标正确，但规则语义应为 `attached_to`，且与查询期 `attached_to` 派生边并存渲染——root 拓扑实测同 pair 两条不同 type 边）；3 条 bandwidth→ECS `attached_to` 方向倒置（底层 ECS–EIP–bandwidth 链存在）。**严格 typed-edge 错误 60/255 = 23.5%**（仅类型错配口径 57/255 = 22.4%）；均已留 T0 未升档，登记 W-fix-4 候选。
  - 错例形态专项：EIP→bandwidth 全量 210 条（153 T3 + 57 T0）`bandwidth_id` 与目标 `cloud_resource_id` 精确一致，**0 按名错选**（W-fix-3 目标命中达标）；新 run 无 EVS→ECS hypothesis/错配，615 条 verified 全为前缀持有者（W-fix-2 达标；旧 run 7 条错边保留 T0）；reasoning 全量 255 条扫描 UUID/IP 引用 0 条不存在于输入投影，抽样 10 条核对无编造标签事实。
- **阶段 5 收尾**：临时配置已移除并还原默认（容器 env 无 `AIOPS_ASSET__WEAVE_*`、worker 未启动），`/readyz` ready（0121/0121）、`/version` commit `5dc58a367ddc7e47b1a656685398349628be6bf0`；203 工作区 clean。成本：+2.02%，6h 周期（4 轮/日）≈3.69M tokens/日，默认 20 批上限约 384.8k/轮 ≈1.54M/日；货币单价取决于合同，平台侧无单价。

### 质量结论与处置

W-fix-1/2/3 修复目标均达成：存量正确 T0 8/8 升档、新 run 零 EVS→ECS 错配、EIP→bandwidth 目标 210/210 精确命中、目标/事实层幻觉率 **0.0%**（基线 21.1%）、verified 813/813 全通过。新暴露关系类型/方向纪律缺陷（57 条 `depends_on` 类型错配 + 3 条方向倒置，严格 typed-edge 23.5%）→ **周期编织维持默认关闭**，ADR §4.1/§4.1.1 登记 **W-fix-4** 候选（prompt 关系类型映射/方向纪律或验证器归一化评审）并留存新基线；修复后复验再评估开启。

### 保留边界

- 真实账号仅 `cn-south-1` 单分区；跨分区语义仍由单测/e2e 双账号背书。
- 旧 run 49 条 `ai_weave` 边保留（阶段 2 依赖），新旧批次混杂但按 `ai_run_id` 区分；旧 run 7 条错配 T0 仍留库（未升档），新 run 无新增错配。
- 2 条 `dropped_invalid` 如实登记未逐条归因；生命周期旧 fixture 2 条负样本/3 条审计保留，加本次升档审计 1 条（共 4 条 lifecycle 审计）。
- 203 当前 `ai_weave` 边总数 1117（T3=832、T0=285：旧 49 + 新 1068）；813 条 verified 与派生同 triple 不新增可见边，实际新增可见候选为 255 条 T0 hypothesis。

## 批次 W-fix-4 复验登记（2026-12-19）：派生覆盖注入 + pair 级权威覆盖强制（203 live）

### 背景

W-fix-1/2/3 复验暴露 57 条 EIP→bandwidth `depends_on` 类型噪音与 3 条 bandwidth→ECS 方向倒置；根因重定性为派生覆盖对模型不可见（813/813 verified 与派生同 triple，模型输出预算消耗在复述确定性规则）。W-fix-4（`53bc0de`）落地派生覆盖注入 + persist 层 pair 级权威覆盖强制 + prompt 类型选择代数；203 只重建 API（回滚标签 `aiops-api:rollback-20261219_1650`），部署 `53bc0de`，`/readyz` ready、migration 0121/0121。

### 复验结果（203 live，2026-12-19）

- **运行**：按用户决策保留旧 run `a7cf1cbf`（不 rollback，任 decay）；临时仅放大 `weave_max_batches_per_run=60`，触发 run `4e1e3ec4-be5b-4035-b90d-3e4390dd9733`：success，deepseek/`deepseek-v4.1-flash`，1886 资源 48/48 批零失败零截断，**859,340 tokens / 约 13 分 39 秒**（较 W6 -5.06%，较 a7cf -6.94%），dropped_invalid 0、conflict_yield 0、**already_present 1**。
- **分级读数**：**verified 0 / inferred 0 / hypothesis 11**。`verified=0` 符合 verified 计数语义迁移——字段匹配可 verified 的边恒为派生副本，4b 覆盖注入后模型停止复述；`already_present=1` 证明 pair 级抑制通道实际触发；无新增 EIP→bandwidth `depends_on`、无 bandwidth→ECS 方向倒置。
- **新增 11 条 hypothesis 全量核对**：全部 `ECS→bandwidth depends_on`，与旧 run 无 pair/triple 重叠；每条均由唯一 EIP（`private_ip`=ECS + `bandwidth_id`=带宽 `cloud_resource_id`）链证明；严格类型化错误 **0/11 = 0.0%**（基线 23.5%）。
- **库存状态（保留旧 run 边界）**：旧 run `a7cf1cbf` 的 1068 条（T3=813/T0=255，含 57+3 旧噪音）继续留库；本轮新增 11 条 T0；203 合计 `ai_weave` 1128（T3=832、T0=296：旧 W6 49 + a7cf 1068 + 本次 11）。因旧 T0 已在 `existing_edges` 中抑制复述，本轮仅产生 11 条增量边，未重测旧 255 条生成行为。
- **配置收尾**：临时 override 移除、API 重启，env 无 `AIOPS_ASSET__WEAVE_*`、worker 未启动，`/readyz` ready（0121/0121）、`/version` commit `53bc0de599715fc5c741d394163768afe8777796`；203 工作区 clean。

### 结论与保留边界

W-fix-4 修复机制在 live 复验通过：verified 复述通道关闭（0）、pair 级抑制通道实测触发（already_present=1）、新增 hypothesis 严格类型化错误 0.0%、成本下降 5.06%。由于保留旧 run，旧 57+3 噪音与旧 255 hypothesis 仍在库且本轮未重测其生成行为；周期编织维持默认关闭，开启评估待后续决策。真实账号仍仅 `cn-south-1` 单分区。

## 批次 N4a 实施登记（2026-12-19）：native 模式 CES 观测增强覆盖（fixture 层，live 留 dev）

### 背景

ADR 缺口表登记：native 首轮同步后 CES-only labels（`ces_status`/`tag.*`/`resource_group_*`）不再出现在资产 labels 中。N4 切片拆分为两子切片实施——N4a 观测增强覆盖（本批次）+ N4b 逐类型 EP 过滤矩阵（未开工）。

### 实施内容

- **架构形状**：内联覆盖（非 hybrid 两阶段回写）——native 逐类型发现在内存中完成后追加一轮 CES 分组发现，合并后一次性落库；覆盖失败不涉事务回滚问题，无需 hybrid 的租约回写机制。
- **opt-in 评审裁定**：`ces_overlay` 默认关闭。native-first 账号可能刻意不授予 CES 资源组读权限，默认开启会造成每轮同步无谓重试超时与失败噪音；开启动作本身构成授权确认。
- **键值空间合并纪律**：白名单制（`ces_status`/`ces_event_status`/`resource_group_id`/`resource_group_name`/`enterprise_project_id`/`tag.*`），fill-if-absent 不覆盖 native 键（EP 碰撞以 native 为准）；`namespace`/`dim_name` 为 CES 内部元数据不在丢失登记清单、不转移。
- **匹配代数**：`(type, ProviderRef)` 命中，EVS 复用 H1 别名键（与 hybrid 方向对称、键对相同命中等价）；跨组重复 first-wins（`resource_group_*` 归属固有二义如实接受）。
- **覆盖范围上界如实登记**：合并可见性以 CES 资源组为限——决策 3 拒绝让"发现"依赖资源组，但观测增强可见性天然继承该约束。
- **失败降级**：覆盖失败只登记 `ces_overlay_error`，`successful_types`/stale 权威不受任何污染（专项钉扎测试）。

### 验证证据

`adapter_ces_overlay_test.go` 6 项全绿（索引 first-wins 去重/匹配键别名矩阵/合并纪律白名单与 EP 碰撞/端到端接线含组选择复用/opt-in 默认关闭钉扎/失败降级权威不污染）；配置解析矩阵（true/false/非布尔噪音）；批次 DTO 透传测试（顶层聚合+逐 scope）。live 验证留 dev 部署——验收清单新增 2.3.10c 行承载。

### 文档同步

契约 `ops/huawei-ces-sync-contract.md` 新增 §10 章（语义契约+观测字段+运维读数口径）、§11 配置表与示例、§5.2 权限扩展、§8.3/§15.5 缺口登记刷新、§22 实施记录；ADR N4 行拆分标注（N4a 已落地/N4b 未开工）+ 缺口表行刷新；验收清单 2.3.10c。

## 批次 N4b 实施登记（2026-12-19）：逐类型 EP 过滤能力矩阵（fixture 层，live 留 dev）

### 背景

ADR 缺口表登记：原生客户端未实现企业项目过滤，依赖 EP 隔离的账号失去该维度。N4b 落地逐类型 EP 过滤能力矩阵——侦查存档（vendored SDK 实测）先行入库后实施。

### 实施内容

- **能力矩阵三档**：服务端过滤 9 类型（ecs/evs/vpc/eip/bandwidth/nat/cbr/dms 双子服务，ELB 为 `*[]string` 数组形态）；客户端过滤 2 类型（rds/dcs——SDK 请求无 EP 参数，响应项携带 EP 字段，列后精确匹配）；EP 透明 4 类型（cce/subnet/peering/vpcep——华为 EP 模型不覆盖，无过滤概念，照常全量同步）；obs 未实现登记（独立 SDK 无过滤参数面）。
- **统一语义裁定**：EP 配置在所有原生列举路径一致生效（native 同步逐类型枚举 + 资产发现查询）——避免双口径解释成本；hybrid 增强通道不应用过滤（详情查找非发现口径，过滤只丢匹配键）。
- **verbatim 透传纪律**：空值不过滤（向后兼容）；`all_granted_eps` 透传/客户端路径等同不过滤；具体 EP id 精确匹配（`0` 为默认 EP 合法值）。
- **客户端过滤预算经济如实登记**：逐类型预算按命中行计额，翻页按服务端原始页推进——EP 外资源占比高的账号该类型扫描变慢；截断语义不受污染（truncated 表示"命中行超预算"）。
- **stale 口径警示入契约**：变更 EP 配置等价于变更同步口径——收窄 EP 会使口径外存量资产下轮被逐类型 stale（预期语义非缺陷）。

### 验证证据

`resource_ep_filter_test.go` 4 项全绿：helper 纯函数矩阵（nil 省略/verbatim/all_granted_eps/数组包装/客户端匹配 6 案例含默认 EP=0）；ecs fixture 参数注入钉扎（配置时携带、空时省略）；ELB 数组形态注入；RDS 客户端过滤行为（混合 EP fixture——过滤命中 3/5、空配置 5/5、all_granted_eps 5/5）。既有分页 fixture 矩阵全量存活（签名扩展后零行为变化）。live 验证留 dev——验收清单 2.3.10d 承载。

### 文档同步

契约新增 §12 章（能力矩阵+语义契约+stale 口径警示）+ §11 表行更新；ADR N4 行 N4b 落地标注；验收清单 2.3.10d。

## 批次 N4 复验登记（2026-12-19）：CES 观测增强 + EP 过滤矩阵 203 live 验收

### 部署与基线

部署 `44490bf89c580cb16f68f26bd35ef4ef368a06c9`（仅重建 API，回滚标签 `aiops-api:rollback-20261219_1935`）。账号先按决策从 hybrid 切 native 并以旧代码跑基线：hybrid 基线 1886 active → native 基线 total 2947 / active 1706 / stale 1241（16 类 type_results，OBS 华为侧 500 系外部故障非平台缺陷）。`/readyz` ready、migration 0121/0121。

### 阶段 1：负路径零回归（通过）

批次 `sync-b6db786a`：逐类型 total/active 与基线完全一致，抽样 3 个 ECS labels 逐键一致；`ces_overlay_*` 三键顶层与 scope 均不出现（opt-in 钉扎实证）；type_results 16 类状态/数量逐项同口径。N4b 全 16 类枚举签名重构的零回归实证成立。

### 阶段 2：N4a CES 观测增强（通过）

批次 `sync-713f2c06`：**`ces_overlay_matched=1142`**、error 空、truncated=false；命中率 1142/1706 active = **66.94%**（组外资源不命中属结构性预期，契约 §10.1-4）。stale 零波动（覆盖纯元数据附加实证）。

- **合并不覆盖实证**：基线缺键 0、非 EP 键被改写 0；6607 个键值增量全部为白名单键；`namespace`/`dim_name` 未转移；eip/vpc/bandwidth 394 条 EP 值与基线一致（native 为准实证）。
- **EVS 别名键 live 实证**：挂载态命中 487/605 = **80.5%**；未挂载 60 条全 0 命中（预期，CES 无维度）。`ces_status` 真实值域为华为口径 `health/no_alarm_rule/unhealthy`（更正清单编写时的 alarm/ok 猜测示例）。
- **tag.***：989 条 active 携带（`tag.CCE-Cluster-ID`/`tag.owner` 等），无敏感键泄漏。

### 阶段 3：N4b EP 过滤 3B 主验收（通过，EP `6035cceb-3140-4dcb-9bc4-ecdbefd5a212`）

批次 `sync-ed086edc`：persisted 285。eip 9/9、vpc 2/2、bandwidth 9/9 均为该 EP（label 可核类型全过）；rds 10/dcs 3 客户端过滤同口径；**EP 透明类型 cce 10/subnet 23/peering 51/vpcep 36 零收缩**；口径外 active 1706→309（新增 stale 1397）逐类型核对属契约 §12.2-2 预期语义；清空 EP 后计数与基线**完全一致还原**。清单文本曾误把 vpc 列入透明类型——实测 vpc 14→2 按 EP 收窄，行为符合契约矩阵（vpc 属服务端过滤），清单错误已在文档修正。

### 三个如实边界（登记，均非 N4 缺陷）

1. **CES 覆盖 × EP 过滤交互未定性**：EP 过滤期间 `ces_overlay_matched=0`（error 空），清空后恢复 1142。设计上覆盖发现 verbatim 透传 EP 参数（口径一致语义正确——EP 外资源本就不入库无需覆盖），但 matched=0 无法区分两种解释：ⓐ该小 EP 的资源本就不在任何资源组（合理——组归属与组织结构相关）；ⓑCES 分组查询 × EP 参数交互存在未实测缺陷。**注意该账号历史上 hybrid 期间从未配置 EP，CES+EP 组合在 live 从未被验证过**。跟进诊断：华为云控制台核查 `6035cceb` EP 资源是否出现在任何资源组——若是则为交互缺陷需修，若否则为语义正确。留待首个真实 EP 过滤部署时定论。
2. **EVS 挂载态未命中 118/605（19.5%）**：H1/X14 已知匹配限制域——卷 attachments 空或缺 device label 时格式 A 别名无法生成。非 N4a 回归（同限制在 hybrid 时代存在），如需提升需另开切片核实 device label 完备率。
3. **ecs/evs/rds/dcs EP label 缺失限制过滤验证**：这些类型 mapper 不产 `enterprise_project_id` label，EP 归属只能靠数量收缩间接验证不能逐条核对。响应字段其实携带 EP（N4b 矩阵 RESP_YES）——**mapper 补 EP label 是有依据的小额 backlog 候选**（提升过滤可验证性+EP 可见性），未立项随后续排期。

### 终态

账号 `{"sync_mode":"native","ces_overlay":true,"max_resources":20000}`（用户决策保留覆盖常态化开启）；EP 已清空；旧 hybrid stale 行 1241 保留在库。203 `HEAD=44490bf8`、clean、ready。**N4 双臂 live 验收通过，N 系列（N1-N4）至此全部闭环**。

## 批次 Z6 K8s 工作负载事件/rollout 证据实施登记（2026-12-19，P1-8 落地）

- **范围**：证据完备性 design §6.4 `change_events` 逻辑需求的 K8s 侧切片——诊断时按需采集工作负载 K8s 事件/rollout 证据（重启/崩溃/OOM/驱逐/扩缩容/发布/回滚）。无新迁移，证据走既有快照管道。P1-6 登记的"K8s 事件/rollout 无采集能力"能力边界至此消解（CI/CD 部分仍保留，E20 未决）。
- **类型拆分决策**：design 表中 `change_events` 是逻辑需求（变更单+K8s 事件+rollout+CI/CD），实施按"一个来源一个类型"拆分——变更单仍由 `recent_changes`（W10a）承担，K8s 事件/rollout 为独立类型 `ai.k8s_workload_events.v1`；覆盖语义 = 两条覆盖项共同回答。与 trace/workload_resolution 同一可选证据语义：独立 ev- 快照、source_evidence_id 指向 activity、fail-closed、失败只让自身转 error。
- **采集链**：`PostgresCollector` 链内 workload resolution 之后派生——仅无歧义 workload 级解析产生 scope（去重上限 2，与日志锚定同一焦点约束），按 (集群,命名空间) 归组共享三接口读取（pods/replicasets/events），不做全集群事件扫描；窗口为告警最后发生时刻前 24h（与 recent_changes 同口径）；`activityOnly` 定点补查模式经提前 return 正确跳过（postgres.session.lifecycle 工具语义不含子链）。告警触发链（evidence_collect worker）与诊断链共享同一 Collect 路径——触发时采集最大化命中短保留期事件，"取到即保留"。
- **归属与降级**：ownerReferences 精确链归属（与 Pod IP 清单同一逻辑），不按名称前缀猜测——同名前缀工作负载不互相污染；跨命名空间事件一律排除。归属三接口任一失败该节 error/forbidden 如实呈现（不把"归属不了"伪装成"窗口内无事发生"），revisions 独立推导保留；RBAC 拒绝映射 `cce_rbac_denied` 缺口码；集群资源行账号归属与查询账号不一致整组失败——绝不跨账号借用凭据（纵深防御）。
- **rollout 推导**：仅 Deployment 类（ReplicaSet `deployment.kubernetes.io/revision` 注解），`desired>0`=active、创建时间落窗=in_window，回滚会重新拉起旧 RS 故 Active 与创建时间独立记录；非 Deployment 记 `rollout_timeline_deployment_only`；措辞保持中性不区分发布与回滚意图。
- **安全口径**：仅 GET、命名空间 RFC 1123 严格校验防路径注入、不读 secrets/configmaps/环境变量；事件 message 客户端侧截断首行 160 字符（probe 详情可能携带冗长响应体）；底层错误文本不进 payload 只留稳定标识。
- **集成面**（本批次补齐的完整链路）：pglongtx EvidencePlan 声明（optional 无补查工具——缺失整改方向在 RBAC/解析链）+ 确定性事实（只表达正事实——Warning 事件与窗内 ReplicaSet 创建，上限 3 条，零事件零 rollout 不占事实预算）+ analyze-alert payload 键 `k8s_workload_events` + chat observation `data.k8s_workload_events_evidence` + 手动补采响应 `k8s_workload_events_evidence_id` + 锚点/引用标签 + 会话级复用按 source_evidence_id 精确挂回 + `clearPostgresEvidenceRecords` 同步清理。
- **实现偏差登记**：初版实现遗漏了 analyze payload 键、分析用户输入构造（`buildAnalysisUserPrompt`）、确定性事实、复用重组挂回、复用解码注册表（`decodeEvidencePayload`）、锚点清单、补采响应字段与清理函数八处集成点（采集/定稿/覆盖度先行完成后未闭环到模型可见面）——复核发现后同批补齐并补测试钉扎；佐证"证据落库 ≠ 证据进入分析"的集成检查必须显式覆盖全部面（payload/prompt/事实/观测/锚点/复用挂回/复用解码/清理）。
- **顺带修复的存量潜伏缺陷（P1-4b 以来）**：`buildEvidencePayloadIndex` 只索引 lock/topSQL/waitEvents/dbLog/appLog 五类子证据，trace/workload_resolution 不在索引内——平台确定性事实携带的 `/spans/{i}`、`/resolutions/{i}` 指针在 `validateStructuredDiagnosisReferences` 恒解析失败，事实被静默剔除（`DroppedStructured` 计数）。该缺陷自 P1-4b/P1-2 即存在，被 SigNoz 未校准（trace 零命中时事实本就不生成）与解析链未实测的环境缺口掩盖；本批次索引补齐三类（含 k8s_workload_events）并以 `TestSubEvidenceFactPointersResolve` 钉扎。同类"单测各自通过、组合链路断裂"的集成盲区提示：证据类切片验收必须包含事实指针端到端存活断言。
- **验证**：`go test ./cmd/... ./internal/... ./pkg/...` 全绿、`go vet` 干净、`go build ./...` 通过、`python scripts/check_architecture.py` 通过（维持 6 个既有例外；main.go 795 行——装配抽 `wire_k8s_events.go`）。新增单测——CCE 客户端（series/legacy 时间戳、revision 注解、命名空间校验、分页）+ evidence 纯逻辑 5 例（归属/窗口重叠/rollout/截断）+ 采集器 10 例（HappyPath/RBAC 映射/pods 失败降级/跨账号拒绝/非 Deployment/去重等）+ scope 派生 3 例 + 覆盖度 5 例 + 定稿 2 例 + 事实推导 5 例 + 复用挂回与清理 2 例；覆盖度 profile 测试扩为 17 项；回放夹具链路扩展（case/engine_runner）+ 新样例 `pg-long-tx-k8s-events-001`（回放 10/10 通过）。真实集群 endpoint/签名/事件保留期/reason 词表未经实测（E8/E9 前置），现场验收留 dev，验收 9.30.12 已登记。
- **文档同步**：`ops/ai-contract.md` 新增"K8s 工作负载事件证据"节（类型边界/采集/归属/降级/覆盖度/未校准项）；`ops/cloud-observability-contract.md` §5.5.14（读取面扩展）+ 证据族段落登记；`docs/ai-diagnosis-evidence-completeness.md` 状态行推进到 P1-8、L9 行翻正、change_events 行实施注记、§6.5 可选项注记、切片表 P1-8 行 + P1-6 行注记；`docs/acceptance-checklist.md` 9.30.12 + 头部状态行；前端证据标签映射同步（`EvidenceDrawer.vue`/`AnswerEvidenceGaps.vue` 补 `k8s_workload_events`，顺带补齐 P1-6/P2-2 以来缺失的 `recent_changes`/`rds_parameters`/`application_metrics`/`metric_periodicity`/`postgres_held_locks` 存量行）；`web` 构建通过。
- **后续候选**：真实集群校准（E8/E9：endpoint 模板、签名接受度、事件保留期时长、reason 词表分布）；`ScalingReplicaSet` 等 Normal 事件的事实化价值评估（当前只 Warning 与 rollout 产事实）；CI/CD 接入待 E20 决策；K8s 原生盘点 K0-K5 立项后与本切片的读取面合并评估。

## AI 排障落地路线图登记（2026-12-25，仅文档，无代码改动）

- **范围**：新增 `docs/ai-diagnosis-landing-roadmap.md`（35 步总表）、`docs/ai-landing/`（七个阶段手册、新增证据检查表、考题与评分表、架构档案模板）、`docs/incidents/`（故障模板与 2026-12-24 MySQL 从库故障记录；该次故障数据已无法取得，仅存档，验收改用新故障或测试环境演练）。
- **核对方式**：基线 `2daa443d` 静态核对，加 4 个临时单测（未入库）。复现了三个问题：工具参数声明与执行器不一致、4 轮取数后无结论、`time_range` 不影响取数。未在 203 用真实模型复测。
- **核对发现的其他差距**：RDS 告警不区分引擎；RDS 主从关系未入库；告警聚合只按同应用或同资源查找；变更证据依赖应用关联；K8s 事件只在 PostgreSQL 链路触发；`include_logs` 不控制采集；告警分析不读知识库；人工确认的根因不进入记忆。
- **同步文档**：`ops/ai-contract.md` §10.12.4、`ops/change-contract.md` §7、`ops/knowledge-contract.md` §4.1 均标注为未实现；验收清单 9.43 全部为"未执行"；记忆演进、质量度量、引擎 ADR、证据完备性、云观测演进和交接文档增加指引。
- **边界**：以上均为计划，不改变任何现有接口和行为。
