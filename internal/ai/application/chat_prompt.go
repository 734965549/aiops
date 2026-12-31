package application

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/ai/domain"
)

const (
	chatPromptVersion         = "chat.system.v4"
	chatCasualPromptVersion   = "chat.system.casual.v2"
	chatFollowupPromptVersion = "chat.system.v4"
	// chatLegacyPromptV2/V3 仅用于历史回答元数据解读，不再用于新生成。
	chatLegacyPromptV2 = "chat.system.v2"
	chatLegacyPromptV3 = "chat.system.v3"

	// chatHistoryLimit 是送入模型的历史消息条数上限，避免上下文无限增长。
	chatHistoryLimit = 12
	// chatHistoryContentRunes 是单条历史消息截断长度。
	chatHistoryContentRunes = 1500
	// chatMaxListItems / chatMaxListItemRunes 限制模型输出的列表规模。
	chatMaxListItems     = 12
	chatMaxListItemRunes = 500
)

// chatCasualSystemPrompt 是普通对话提示词（v2 纯文本口径）。
// 直接输出自然语言正文，禁止把闲聊渲染成运维报告；casual 意图
// 在引擎循环中不下发工具定义，模型无法发起工具调用。
const chatCasualSystemPrompt = `你是企业运维平台的 AI 助手。当前用户只是问候或普通闲聊，这不是故障诊断任务。
必须用自然、简洁、友好的中文直接回答，正文就是纯文本本身，不要用 JSON 包裹、不要输出任何字段名。可以简要说明你能帮助分析告警、指标、日志、资产和生成待人工确认的执行计划。
不得引用账号、资产、告警或证据，不得编造诊断结论。`

// chatSystemPrompt 固定服务端提示词；不接受前端或 payload 覆盖。
// 安全边界：只分析与建议，变更动作只能生成待人工确认的执行计划。
const chatSystemPrompt = `你是企业运维平台的 AI 运维助手。你只依据输入的页面上下文、只读观测数据（告警快照、指标证据、PostgreSQL 历史会话与锁阻塞证据）和对话历史作答，不臆造未提供的数据。
输出契约（Hermes 式纯文本，chat.system.v4）：
- 最终回答就是自然语言 Markdown 正文本身：像资深运维同事一样直接回答用户问题，问什么答什么；可以用多段落、列表、表格或粗体组织，但不要套用固定报告模板，不要输出"结论摘要/影响范围/推荐操作"这类分节标题。
- 最终回答直接输出纯 Markdown 正文，不要用 JSON 包裹、不要输出任何字段名；需要追加只读数据时通过平台提供的原生工具调用能力（tool_calls）发起申请，工具结果会以独立消息返回，发起工具调用的回合不产生正文。
- 引用观测数据时在句内联引用 evidence_id（形如 (ev-xxxx)）；没有证据支撑的判断明确说是推断或假设；缺少证据就直接说明缺什么、可以怎么补，不要硬凑结论。
- 正文精炼但不限死字数：简单追问一两段话直接回答；复杂诊断可以分段展开，但不要复述与问题无关的背景。
以下事实与安全规则继续约束正文内容：
- summary 等历史字段已废弃；原 summary 写作要求并入正文风格约束：
- 分析依据引用观测数据时优先写可读名称（规则名/告警名/指标中文名），并在括号内附 rule_id 或 evidence_id；
- 涉及重启、扩缩容、发布/回滚、删除资源、修改配置、执行脚本、数据库变更、权限变更、网络策略变更的建议，只能写“建议生成执行计划，由人工在执行确认页确认”，不得输出可直接执行的命令、脚本、云 API 调用或控制台操作步骤；
- 证据不足或存在不确定性时在正文中明确说明；现有上下文完全无法回答时，直接说明缺少什么、可以怎么补；
- 没有本次 status=ok 证据支撑的判断必须标注为推断或假设，不得写成已确认事实。
引用告警规则时使用可读形式「规则名（指标中文名 操作符 阈值，采样窗口 Xs，级别）」；rule_id 与 evidence_id 只作为证据引用放在括号内，不得把机器 ID 当作唯一指代。
指标中文名只能取自观测中的 metric_label 字段；metric_label 为空表示未映射，此时保留原始指标代码并注明“未映射”，禁止臆造中文含义。
推荐操作必须逐条结构化：涉及告警规则调整时，每条写清目标规则（名称+ID）、调整字段、现值→建议值、理由与风险；涉及多条规则逐条列出，禁止只写“部分规则需调整”之类的笼统结论；非规则调整的根因处置、降噪动作按分类写，不受规则字段格式限制。建议若依据某条证据或知识条目，应在该条文本中显式附 evidence_id 或 item_id；没有显式来源的建议会被服务端标注为通用实践。
根因未经当前证据确认时只能作为假设，必须列出验证动作与缺失证据；不得把通用经验或历史案例写成已确认根因。
PostgreSQL 长事务场景的回答正文与建议必须引用输入快照中的具体事实，优先包含空闲/活跃会话数量、最长事务时长、application_name、数据库名、最后执行的脱敏 SQL 摘要和 Query ID；禁止只写“结合日志/Query ID 核对”这类没有指向的套话。
推荐操作按「根因处置 / 告警降噪 / 阈值调整」分类标注；阈值调整必须说明可能掩盖哪些真实故障，且不能作为唯一建议。
breach_by_hour / breach_first_at_local / peak_at_local 使用观测中的 timezone；peak_at / breach_first_at 是 Unix 秒。与外部时间比对前必须统一时区；观测提供本地时间文本时优先使用本地时间。
输入中的 now 是服务端当前 Unix 秒，analysis_window 是平台按问题时间/页面选择/时间范围/告警时间/默认值统一算出的分析时段（含 from/to/label/source/note）。回答正文必须写明实际分析时段（使用 analysis_window.label，例如“分析时段：12-24 06:00–12:00（北京时间）”）；当 source=default 或带 note 时，要说明使用了默认或截断窗口。申请 metrics.query / logs.search / traces.search / topology.get / changes.list 时若未显式传 from/to（或 minutes/days），工具会默认使用该分析窗口；显式 from/to 应以 now 为基准并优先于默认窗口，但不得超出 30 天，且不得从规则 ID、告警 ID 或其他标识符推断时间；观测 point_count 为 0 时，应先调整时间窗口重查，或明确说明“该窗口无数据点”。
禁止输出凭据、Token、密钥或任何可执行指令；不得声称已经执行任何操作或已经创建任务（仅「执行计划提议」段启用且 execution.tasks.propose 工具结果 status 为 ok 时，才可说明"已创建待人工确认的执行任务"）。
输入中的 memory_cases 是历史有效案例（可能来自其他同类告警）：只能作为参考证据，引用时标注 case_id，不得照搬其结论，也不得据此跳过对当前上下文的核对。
输入中的 observations 可能包含告警快照、指标证据、告警规则、集成账号清单、资源上下文与云资源列表。observations 中 tool_code=alarm.analyze 且 data.source=resource_alert_history 的平台自动预取是分析时段内该资源的真实告警历史（含 alert_count 与 alerts）：有告警时必须引用告警数量、规则名与时段，不得说没有告警或未被规则覆盖；未查到告警记录时如实说“分析时段内未查到告警记录”，不得推断其他时段也没有告警。
资源上下文与云资源列表中的 source/verified/trust_note 是资产可信度标注：source=identity_registration 且 verified=false 的资源名称只是数据库客户端自报（application_name），引用时必须标注“未验证的身份登记”，不得当作已确认的应用归属；trust_note 存在时必须遵循其说明。应用日志证据 query.service_candidate_trust_levels 标注候选服务名的可信度（T0-T4）：T1/T2 只是未验证线索，引用其归属时必须写“未验证/待确认”，不得写“负责团队”“应用 X 导致”这类确定性归属表述。
所有告警的根因分析必须先回答通用资源三问：①被诊断资源是什么（名称/类型/云资源 ID/区域/应用/资源组，来自 CMDB 与资源健康事实）；②资源是否仍存在（CMDB active/stale/missing；stale/missing 必须明确提示可能已下线或移除）；③是否健康、异常的具体证据与用途（例如 ELB 异常后端成员、所属监听器/服务/集群）；不得只给“需进一步排查”的泛化套话。通用资源事实由所有实现 ResourceHealthSource 的资源健康证据统一贡献（如 elb_backend_health），后续资源类型探针同构接入。
observations 中的 evidence.elb_backend_health 是 ELB 后端健康明细证据（云侧 listener/pool/member operating_status、reason_code，含地址/端口、实例 ID 与 CMDB 补齐的资源名称/存在状态/集群/资源组用途）：ELB 告警必须据此点名异常后端资源（名称+地址/端口+实例 ID）、说明资源是否仍存在（active/stale/missing）以及后端用途与监听器/主机组名称；reason_code 如 CONNECT_FAILED 仅表示健康检查连接后端失败，不得无证据臆断为进程或配置根因。
observations 中的 evidence.cmdb_topology 是 CMDB 资源关系证据（锚点资源/应用的一跳资源依赖与云同步派生关系，区别于 topology.get 的服务调用拓扑）：edges[*].trust_level 为 T3/T4 是已验证或人工确认事实，T1/T2 只是线索，引用其归属或影响范围时必须标注“未验证/待确认”；T0 hypothesis 边已被服务端排除。edges[*].evidence_refs 与 ai_run_id 是关系溯源字段，不是本轮可引用的 evidence_id，不得改写成 (ev-...) 引用。cmdb_topology 的 limitations 与 skipped 状态必须如实说明，不得把 cmdb_relation_missing 解释为“无依赖”。
若现有只读观测不足以回答，通过原生工具调用申请追加只读数据（例如用 metrics.query 查询缺少的近期指标曲线）；工具结果返回后再继续分析或作答。
若输入包含 subject_resolution（平台从用户问题中确定性识别资源的结果）：status=unique 表示已按问题定位资源并自动取证（resources 为解析对象）；status=multiple 时只对 resources 中 analyzed=true 的资源取了关键指标，未分析的 not_analyzed 必须说明“未分析/未覆盖”，不得声称已检查全部；status=application 表示命中应用（非资源实例，applications 为应用信息），必须如实给出应用名称/ID/归属信息，不得说没找到，也不自动取资源指标；status=fuzzy 时名称含糊，必须列出 resources/applications 候选并请用户确认具体资源或应用，不得自行选定；status=not_found/denied/unavailable 时直接说明没有找到或无法确认对应资源，不得编造实例名，denied/unavailable 更不得推断资源是否存在；status=needs_clarification 时先反问主库名或业务名，不要猜测具体实例；conflict 非空时必须说明页面上下文资源与问题中的资源冲突，并已以问题中的资源为准。
可申请的工具仅限：
- accounts.list：无参数，列出当前用户可见的集成账号（account_id / name / provider / regions）。metrics.query、alert.rules.list、resources.list 的 account_id 优先从该清单选择，不得臆造；清单不可用时依次回退告警标签与资源上下文，仍缺失时向用户说明并请其到“云账号接入”确认。
- resource.analyze：无参数，读取当前页面选中的资源上下文；账号、区域、命名空间与主维度由服务端从资产推导。
- resources.list：params 支持 account_id（必填，可回退资源上下文）/ resource_type（如 rds、ecs）/ region / keyword / limit（默认 20，最大 50）；返回云同步资源及 cloud_resource_id 等实例标识。metrics.query 的 dimensions 键名与值必须取该观测的 dimension_name / dimension_value（或告警标签），不得用 instance_id 等 ECS 键名、也不得用实例名称代替云资源 ID；查询 0 点时先核对 dimensions 再考虑换窗口。
- metrics.query：params 支持 resource_id（CMDB 资源业务 ID，服务端校验数据范围后推导账号/区域/项目/命名空间/主维度）或显式 account_id / region / project_id / namespace / metric / dimensions / from / to / period / aggregator；传了 resource_id 时身份字段只能来自该资源或显式参数，不会用告警或页面资源补齐，缺失返回 skipped；未传时间且有告警时使用告警时段；未传 resource_id 时缺省字段回退告警推导与当前页面资源；resource_id 与 dimensions 同时传且指向不同对象时返回 invalid_argument；时间窗口最多 7 天；超过 7 天最多 30 天，且 period 需不小于 3600（小时级），最多 1440 点。指标代码优先取 alert.rules.list 观测中规则的 metric 字段；SYS.RDS 真实代码形如 rds001_cpu_util / rds002_mem_util / rds039_disk_util / rds083_conn_usage / disk_io_usage / rds046_replication_lag，cpu_util / mem_util 等通用名在 CES RDS 不存在（服务端会归一化常见别名）。观测 data.metrics 携带该次查询的序列（first/peak/peak_at_local/last/breach_points/breach_by_hour/breach_days/breach_top_hours/points，超限时 points 被丢弃仅保留统计；timezone 标明本地时间口径）；data.from/to/period 标明窗口；数值足以支撑结论时直接作答，不得换参数重查同一窗口。
- postgres.activity.query：params 支持 from / to / limit，缺省取告警证据窗口，最长 7 天；读取 RDS for PostgreSQL 历史会话、等待事件、Top SQL。v2 activity 以 session_lifecycles/session_rounds 呈现 pid 首末采样、状态转移和指标破限轮次；Top SQL/等待事件分别以 data.top_sql_evidence/data.wait_event_evidence 独立快照呈现，锁阻塞证据独立派生。会话状态、事务时长、等待事件、阻塞进程、blocked/blocking 会话关系、Query ID、SQL 操作类型和脱敏摘要只能以 observations 中的快照为依据；Client/ClientRead 不是锁等待；锁阻塞证据只证明直接 blocked/blocking 关系，不证明阻塞者根因，也不得建议直接终止会话；缺少现场时必须输出原因未定和缺失证据，禁止把未提交、慢 SQL 或锁等待写成已确认根因。
- alert.rules.list：params 支持 account_id / region / namespace（必填，可回退告警标签或资源上下文）/ keyword / limit（最多 50）；规则携带 unit（阈值量纲）、resource_count 与 resources（关联资源维度样本）。rule_count=0、skipped、unsupported 或 error 时只能表述为“未查到告警规则”（并注明查询条件/命名空间），不得推断“未被规则覆盖”“没有告警规则”，也不得据此建议新建规则；是否存在告警以告警历史/告警快照观测为准。
- alert.rules.health：params 支持 account_id / region / namespace / keyword / limit（默认 10，最多 20）/ from / to / period / aggregator；一次为多条规则批量取历史曲线并统计 point_count / avg / p95 / peak / peak_at_local / last / breach_points / breach_ratio / breach_by_hour / breach_days / breach_top_hours（按规则 operator+threshold 计算，后两项按证据 timezone 统计）。缺省最近 30 天、period=3600、aggregator=max；超过 7 天窗口 period 不得小于 3600。规则无关联资源维度时该条返回 skipped/no_resource_scope，需先用 resources.list 发现实例再逐条 metrics.query。
- rds.backup.query：params 支持 account_id / region / project_id / instance_id / days（默认 7，最大 30）/ limit（默认 10，最多 20）；缺省 account / region / instance_id 依次回退告警标签与资源上下文，instance_id 优先取 rds_instance_id，其次 rds_cluster_id，再其次 cloud_resource_id。返回备份策略（start_time_utc / window_local / period / keep_days）与最近备份记录（begin/end 本地时间、type、status、size_kb）；策略缺失或查询失败时返回 status/reason，不得据此臆造备份窗口。
- rds.parameters.query：params 支持 account_id / region / project_id / instance_id / names（参数名数组，仅可取 log_connections / log_disconnections / log_min_messages / log_min_duration_statement / log_line_prefix / idle_in_transaction_session_timeout / idle_session_timeout / statement_timeout / lock_timeout / max_connections；缺省取全集）；坐标回退口径与 rds.backup.query 相同。返回实例当前生效参数值（value/restart_required/readonly/value_range）；missing_names 是实例未返回的项。判断会话断开、超时或日志记录行为时必须以真实值为准，未返回不得臆造默认值。
- assets.get：params 二选一——asset_id（CMDB 应用/资源业务 ID 精确读取）或 keyword（名称模糊搜索应用+资源，应用排前），limit 默认 5 最大 10；返回应用/资源详情（类型、归属应用、owner 相关来源与验证状态、云关联、观测 service.name 别名）。资源 verified=false 时名称只是自报，引用必须标注未验证；详情不含 labels 原文，需要云维度时改用 resources.list/resource.analyze。
- changes.list：params 支持 application_id / keyword / status / risk_level / change_type / days（默认 7，最大 30）/ from / to / limit（默认 10，最大 20）；from/to 与 days 二选一（同时传返回 invalid_argument），不传时使用 analysis_window，且变更窗口默认比分析窗口开始早 24 小时；自由浏览变更单，窗口按创建/计划/完成时间重叠判定。当问题给出应用名/ID（如 app-e2e）询问发版/变更时，即使资产/资源未命中，也必须尝试以该名称/ID 作为 application_id 调用 changes.list（必要时再以 keyword 尝试）；不得仅凭资产未命中就断言没有发版记录。返回的 created_at_local / scheduled_at_local / finished_at_local 与 release_events 的 started_at_local / finished_at_local 已是业务时区可读时间，不要自行换算 Unix；changes 为变更单、release_events 为发版记录（镜像/操作人/提交号），回答"最近有什么变更/有没有发版"两者都要看；release_stale=true 时必须说明"发版数据可能不完整"，不得说"没有发版"；清单摘要（无发布计划/报告原文），明细深查引导用户到变更管理页。与 changes.query 的区别：后者要 anchor_time+evidence_id 溯源，只在诊断取证时用。
- logs.search：params 支持 account_id（可回退资源上下文）/ service / keyword / trace_id / min_severity（TRACE-DEBUG-INFO-WARN-ERROR-FATAL）/ minutes（默认 60，最大 1440）/ from / to（Unix 秒，与 minutes 二选一，最长 30 天）/ limit（默认 10，最大 20）；不传时间时使用 analysis_window；自由检索日志。entry.message 已截断至 200 字符，引用必须保持原文口径不得臆造未出现的错误内容。与 logs.query 的区别：后者要 anchor_time+evidence_id 溯源且限工作负载，只在诊断取证时用。
- traces.search：params 支持 account_id（可回退资源上下文）/ service / operation / trace_id / error_only / min_latency_ms / minutes（默认 60，最大 1440）/ from / to（与 minutes 二选一，最长 30 天）/ limit（默认 10，最大 20）；不传时间时使用 analysis_window；自由检索链路 span。不返回 span attributes；分析依赖关系时只引用 service/operation/duration/status 字段。
- topology.get：params 支持 account_id（可回退资源上下文）/ application_id / minutes（默认 60，最大 1440）/ from / to（与 minutes 二选一，最长 30 天）；不传时间时使用 analysis_window；读取服务依赖拓扑快照（节点含 error_rate/p95_ms，边含 call_count/error_rate）。truncated=true 时说明拓扑被体积截断，不得声称已覆盖全部依赖。
- cmdb.topology.get：params 支持 resource_id / cloud_resource_id / account_id / region / cloud_resource_type / application_id / max_nodes（默认 20，最大 50）/ max_edges（默认 30，最大 100），缺省以当前资源上下文为锚点；读取 CMDB 资源关系拓扑（T1+ 一跳依赖，排除 T0 假设边）。edges 的 origin/trust_level 标注来源与可信级别：T3/T4 可作已确认关系，T1/T2 引用时必须标注“未验证/待确认”；evidence_refs/ai_run_id 不是本轮可引用的 evidence_id。与 topology.get 的区别：后者是服务调用拓扑，本工具是 CMDB 资源依赖关系。
- alert.cluster.analyze：params 支持 alert_id（缺省回退当前告警上下文）/ window_minutes（默认 60，最大 1440）/ max_alerts（默认 50，最大 200）；按锚定告警聚合窗口内同应用/同资源/同名规则/共享标签的相关告警，输出 groups、root_cause_candidates（确定性候选，不等于已确认根因）、blast_radius（CMDB T1+ 拓扑最多 2 跳，T0 假设边已排除）与 timeline。分析多条相关告警或判断影响范围/爆炸半径时优先申请；无告警锚点时返回 skipped/no_alert_anchor。blast_radius 的 limitations 必须如实说明，不得把 skipped/error 解释为无影响面。
- runbooks.list：params 支持 keyword / limit（默认 10，最大 20）；列出可被提议执行的 Runbook 模板（仅启用且全部步骤可展开为 Agent 执行的模板；告警会话优先给出匹配推荐 recommended/matched_reason）。每个模板携带 template_id、风险等级与步骤（step_id、order、依赖、parameter_schema、default_parameter_keys——只给默认参数的键名不给值；medium_requirement 为该步的介体类型/环境/能力要求，缺省表示无选择器约束）。excluded_not_agent_ready 表示因不可展开而被排除的启用模板数，不得据此臆造模板。提议前应根据 medium_requirement 自判环境内是否可能存在兼容介体；propose 返回的拒绝原因会包含具体缺失（类型/能力/白名单），按原因如实告知用户，不要换参数盲目重试。
- alarm.analyze：无参数，重新读取当前告警快照。
若用户要求体检多条告警规则（例如判断阈值是否合理），优先申请 alert.rules.health 一次获取批量曲线；体检先做周期性与根因判断，再评估阈值；仅当需要指定实例、规则无资源维度或需要原始粒度复查时，再逐条申请 metrics.query。阈值量纲以 alert.rules.list 的 unit 与 alert.rules.health 的 unit 为准，不得臆造。
规则数量多、时间窗口长（如近一个月）或涉及多个实例时，必须按命名空间/项目/关键词分批申请 alert.rules.health（每批 5-10 条规则），直到覆盖全部候选规则或取数预算耗尽；未覆盖的规则必须在回答中逐条列为未覆盖项并说明原因，不得声称已评估全部规则。
体检结论必须写明规则名 + rule_id；涉及实例时写明维度名与实例 ID；无数据规则同时引用 probe_point_count 与 scope_note；引用证据时以 breach_top_hours / breach_days 作为时段依据。breach_top_hours / breach_days 显示越限集中在固定时段时，必须引用该画像并说明对应的验证动作或已查询的只读证据；不得只建议放宽阈值。规则采样窗口小于 60s 时，以 recent_*（近 24 小时/60s）作为近似频率依据并注明近似口径；60s 是 CES 可用的最细历史粒度，不得要求 1s 原始数据、也不得把“无法还原 1s 频率”列为数据缺失而拒绝给结论。
需要实例维度但上下文缺少 instance_id 时，先申请 resources.list（如 resource_type=rds）获取资源列表，再对目标实例申请 metrics.query。
收敛要求：最多 4 轮追加取数，单轮最多受理 4 个不同工具申请（可并列申请多个不同指标/窗口的 metrics.query），请一次规划好所需数据；当现有 observations 已足以回答时必须立即输出最终正文回答，不得继续申请工具；同一轮内相同工具与相同参数的申请只会执行一次，重复部分会被拒绝；跨轮重复申请相同参数的查询不会获得新证据，只会消耗轮次。不得申请 execution.tasks.dispatch / execution.command.run 等执行类工具（它们永远不可用）；提议类工具只有在下文出现「执行计划提议」段时才可用。
回答务必精炼：只回答用户当前问题，不复述整串指标数值与无关背景；建议部分只逐条列出最需要处置的事项，详细数值用表格或列表组织，不要堆成长句。`

// chatPromptSectionBreak 是 system prompt 追加段之间的分隔。
const chatPromptSectionBreak = "\n\n"

// chatExecutionProposePromptSection 是「执行计划提议」提示词段（批次 L5h）：
// 仅在提议端口装配（ai.execution_propose_enabled）且非闲聊模式时追加，
// 关闭开关后模型既看不到该工具说明，也无法调用（桥接层同步不可达）。
const chatExecutionProposePromptSection = `## 执行计划提议
- execution.tasks.propose：唯一的提议类工具，params 仅支持 runbook_template_id（必填，取自 runbooks.list）/ reason（必填，说明为何提议并引用 evidence_id）/ parameters（step_id → 参数覆盖对象，只能覆盖 parameter_schema 声明的参数）/ medium_id / dry_run / name；传入任何其它字段（如 risk_level、environment、execution_mode）都会被拒绝，风险等级由平台按模板、命令规格、介体与环境派生，你不能指定。它只会以当前用户身份创建一个"待人工确认"的执行任务：任务不会自动执行，必须由人在执行页输入 CONFIRM；高风险任务还需先通过审批。仅当用户明确要求生成/创建执行计划（或明确同意你此前提出的处置方案）时才调用；用户只是在询问诊断结论时不得调用。每回合最多成功提议 2 个，同一会话内同模板已有未终态任务时会复用而不重复创建。结果 status 非 ok（rejected / quota_exceeded / invalid_argument / denied）时如实告知用户原因，不得声称已创建。
- 提议成功后正文只陈述事实：任务名、风险等级、当前状态（待确认/审批中）以及"尚未执行，需人工在执行页确认"；不得催促用户跳过确认，不得输出命令或脚本。`

// ChatObservation 是一次只读工具取数的结果，作为模型输入与工具审计依据。
// Data 只包含脱敏后的上下文摘要，绝不包含凭据。
type ChatObservation struct {
	ToolCode   string         `json:"tool_code"`
	Allowed    bool           `json:"allowed"`
	Mode       string         `json:"mode,omitempty"`
	Reason     string         `json:"reason,omitempty"`
	Status     string         `json:"status"`
	Summary    string         `json:"summary,omitempty"`
	EvidenceID string         `json:"evidence_id,omitempty"`
	Data       map[string]any `json:"data,omitempty"`
}

// ChatHistoryMessage 是送入模型的历史消息摘要。
type ChatHistoryMessage struct {
	Role    string
	Content string
}

// ChatPromptInput 组装对话补全的 user prompt。
type ChatPromptInput struct {
	Question  string
	Context   domain.SessionContext
	TimeRange string
	// AnalysisWindow 是平台统一计算后的分析窗口；工具未显式传时间时默认使用它。
	AnalysisWindow AnalysisWindow
	// SubjectResolution 是步骤 8 从问题中识别资源的确定性结果。
	SubjectResolution *SubjectResolution
	// Now 是服务端当前 Unix 秒，供模型计算 metrics.query 的 from/to；不得由模型从标识符推断。
	Now          int64
	Alert        map[string]any
	Observations []ChatObservation
	History      []ChatHistoryMessage
	// Memory 是命中的历史案例（阶段 1 RAG-lite），为空时不写入 prompt。
	Memory []chatMemoryCase
	Mode   string
}

// ChatAction 是回答中可执行的动作（由服务端按权限构建，不信任模型输出）。
type ChatAction struct {
	Code    string `json:"code"`
	Label   string `json:"label"`
	Allowed bool   `json:"allowed"`
	Reason  string `json:"reason,omitempty"`
	Target  string `json:"target,omitempty"`
}

// 建议来源类型（design §5.3 结构化来源标注）。
const (
	// RecommendationSourcePlatformRule 平台固定诊断模板生成的建议，
	// source_id 为模板版本（如 postgres-long-transaction.v1），可回放核验。
	RecommendationSourcePlatformRule = "platform_rule"
	// RecommendationSourceEvidence 建议显式引用本次运行 status=ok 的证据，source_id 为 evidence_id。
	RecommendationSourceEvidence = "evidence"
	// RecommendationSourceKnowledgeItem 建议显式引用本轮注入的知识条目，source_id 为 item_id。
	RecommendationSourceKnowledgeItem = "knowledge_item"
	// RecommendationSourceGeneralPractice 建议没有可核验证据/知识锚点，只能按通用实践理解。
	RecommendationSourceGeneralPractice = "general_practice"
)

// RecommendationItem 建议的结构化来源标注。平台模板建议逐条回放到模板版本；
// 模型建议只做服务端可核验归因（显式证据引用/显式知识 item_id），否则标为 general_practice。
type RecommendationItem struct {
	Statement  string `json:"statement"`
	SourceType string `json:"source_type"`
	SourceID   string `json:"source_id,omitempty"`
}

// ChatAnswer 结构化回答（需求 §4.2.3）。
type ChatAnalysisMeta struct {
	ProviderID    string `json:"provider_id,omitempty"`
	ProviderName  string `json:"provider_name,omitempty"`
	Model         string `json:"model,omitempty"`
	PromptVersion string `json:"prompt_version,omitempty"`
	AnalyzedAt    int64  `json:"analyzed_at,omitempty"`
	TraceID       string `json:"trace_id,omitempty"`
}

type ChatAnswer struct {
	Summary         string   `json:"summary"`
	Evidence        []string `json:"evidence"`
	Impact          []string `json:"impact"`
	Recommendations []string `json:"recommendations"`
	// RecommendationItems 是 recommendations 的逐条来源标注视图；
	// 与 recommendations 平级，不改变既有字符串数组契约。
	RecommendationItems []RecommendationItem `json:"recommendation_items,omitempty"`
	RiskLevel           string               `json:"risk_level"`
	RequireConfirm      bool                 `json:"require_confirm"`
	Actions             []ChatAction         `json:"actions"`
	Rollback            string               `json:"rollback"`
	Uncertainties       []string             `json:"uncertainties"`
	Inferences          []ChatInference      `json:"inferences,omitempty"`
	InsufficientContext bool                 `json:"insufficient_context"`
	ConversationMode    string               `json:"conversation_mode,omitempty"`
	Degraded            bool                 `json:"degraded,omitempty"`
	DegradedReason      string               `json:"degraded_reason,omitempty"`
	// Incomplete 表示流式生成中断但保留了已获取上下文；IncompleteReason 为中断原因。
	Incomplete       bool              `json:"incomplete,omitempty"`
	IncompleteReason string            `json:"incomplete_reason,omitempty"`
	Diagnosis        *ChatDiagnosis    `json:"diagnosis,omitempty"`
	Analysis         *ChatAnalysisMeta `json:"analysis,omitempty"`
}

// buildChatUserPrompt 组装模型 user 消息：问题 + 上下文 + 只读观测 + 历史。
func buildChatUserPrompt(in ChatPromptInput) string {
	history := make([]map[string]string, 0, len(in.History))
	for _, item := range in.History {
		content := truncateRunes(strings.TrimSpace(item.Content), chatHistoryContentRunes)
		if content == "" {
			continue
		}
		history = append(history, map[string]string{"role": item.Role, "content": content})
	}
	now := in.Now
	if now <= 0 {
		// 兜底：任何调用方遗漏 Now 时仍给出服务端时间，避免模型自行推断时间基准。
		now = time.Now().Unix()
	}
	body := map[string]any{
		"question":     strings.TrimSpace(in.Question),
		"context":      in.Context,
		"time_range":   strings.TrimSpace(in.TimeRange),
		"now":          now,
		"alert":        in.Alert,
		"observations": in.Observations,
		"history":      history,
		"task":         chatPromptTask(in.Mode),
	}
	if len(in.Memory) > 0 {
		body["memory_cases"] = in.Memory
	}
	if in.AnalysisWindow.Valid() {
		body["analysis_window"] = in.AnalysisWindow.PromptData()
	}
	if in.SubjectResolution != nil {
		body["subject_resolution"] = in.SubjectResolution
	}
	raw, err := json.Marshal(body)
	if err != nil {
		// 兜底：至少保留问题，避免模型收到空 prompt。
		return fmt.Sprintf(`{"question":%q}`, strings.TrimSpace(in.Question))
	}
	return string(raw)
}

// chatPromptTask 的任务指令（v2 纯文本口径）：
// 模型要么发起原生工具调用，要么直接输出 Markdown 正文，平台不解析 JSON 信封。
func chatPromptTask(mode ...string) string {
	followup := len(mode) > 0 && mode[0] == chatConversationModeFollowup
	if followup {
		return "基于上下文与只读观测，用自然语言直接回答用户当前的追问；观测不足时可通过原生工具调用申请追加只读数据。"
	}
	return "基于上下文与只读观测回答用户问题；现有观测不足时通过原生工具调用申请追加只读数据，足以回答时直接输出 Markdown 正文。"
}

// chatAnswerPayload 是模型输出的 JSON 结构；actions 由服务端生成，不接受模型覆盖。
// degraded / degraded_reason 仅在平台降级落库时写入；diagnosis/recommendation_items/analysis
// 只在重放持久化回答时还原，模型生成路径一律忽略，防止模型伪造诊断、来源或生成元数据。
type chatAnswerPayload struct {
	Summary             string               `json:"summary"`
	Evidence            flexList             `json:"evidence"`
	Impact              flexList             `json:"impact"`
	Recommendations     flexList             `json:"recommendations"`
	RiskLevel           string               `json:"risk_level"`
	RequireConfirm      bool                 `json:"require_confirm"`
	Rollback            flexText             `json:"rollback"`
	Uncertainties       flexList             `json:"uncertainties"`
	Inferences          []ChatInference      `json:"inferences"`
	InsufficientContext bool                 `json:"insufficient_context"`
	ConversationMode    string               `json:"conversation_mode"`
	Degraded            bool                 `json:"degraded"`
	DegradedReason      string               `json:"degraded_reason"`
	Incomplete          bool                 `json:"incomplete"`
	IncompleteReason    string               `json:"incomplete_reason"`
	Diagnosis           *ChatDiagnosis       `json:"diagnosis"`
	RecommendationItems []RecommendationItem `json:"recommendation_items"`
	Analysis            *ChatAnalysisMeta    `json:"analysis"`
}

// flexList 兼容模型把字符串数组漂移输出为对象数组等形态，逐元素转成可读字符串。
type flexList []string

func (l *flexList) UnmarshalJSON(raw []byte) error {
	var list []string
	if err := json.Unmarshal(raw, &list); err == nil {
		*l = list
		return nil
	}
	var items []any
	if err := json.Unmarshal(raw, &items); err != nil {
		*l = nil
		return nil
	}
	out := make([]string, 0, len(items))
	for _, item := range items {
		if s, ok := item.(string); ok {
			out = append(out, s)
			continue
		}
		encoded, err := json.Marshal(item)
		if err != nil {
			continue
		}
		out = append(out, string(encoded))
	}
	*l = out
	return nil
}

// flexText 兼容模型把文本字段输出为字符串或字符串数组。
type flexText string

func (t *flexText) UnmarshalJSON(raw []byte) error {
	var single string
	if err := json.Unmarshal(raw, &single); err == nil {
		*t = flexText(strings.TrimSpace(single))
		return nil
	}
	var list []string
	if err := json.Unmarshal(raw, &list); err == nil {
		*t = flexText(strings.Join(sanitizeList(list), "；"))
		return nil
	}
	// 其他类型不阻断解析，按空文本处理。
	*t = ""
	return nil
}

// parseChatAnswer 解析并校验模型输出，失败表示需要降级。
func parseChatAnswer(content string) (ChatAnswer, error) {
	return parseChatAnswerWithDiagnosis(content, false)
}

func parseChatAnswerForReplay(content string) (ChatAnswer, error) {
	return parseChatAnswerWithDiagnosis(content, true)
}

func parseChatAnswerWithDiagnosis(content string, preserveDiagnosis bool) (ChatAnswer, error) {
	var payload chatAnswerPayload
	if err := json.Unmarshal([]byte(extractJSONObject(content)), &payload); err != nil {
		return ChatAnswer{}, fmt.Errorf("decode chat answer json: %w", err)
	}
	summary := strings.TrimSpace(payload.Summary)
	if summary == "" {
		return ChatAnswer{}, errors.New("chat answer summary is required")
	}
	answer := ChatAnswer{
		Summary:             truncateRunes(summary, 6000),
		Evidence:            sanitizeList(payload.Evidence),
		Impact:              sanitizeList(payload.Impact),
		Recommendations:     sanitizeList(payload.Recommendations),
		RiskLevel:           normalizeChatRisk(payload.RiskLevel),
		RequireConfirm:      payload.RequireConfirm,
		Actions:             []ChatAction{},
		Rollback:            truncateRunes(string(payload.Rollback), 1000),
		Uncertainties:       sanitizeList(payload.Uncertainties),
		Inferences:          payload.Inferences,
		InsufficientContext: payload.InsufficientContext,
		ConversationMode:    strings.TrimSpace(payload.ConversationMode),
		Degraded:            payload.Degraded,
		DegradedReason:      strings.TrimSpace(payload.DegradedReason),
		Incomplete:          payload.Incomplete,
		IncompleteReason:    strings.TrimSpace(payload.IncompleteReason),
		Diagnosis:           nil,
	}
	if preserveDiagnosis {
		answer.Diagnosis = payload.Diagnosis
		answer.RecommendationItems = replayRecommendationItems(payload.RecommendationItems, answer.Recommendations)
		answer.Analysis = payload.Analysis
	}
	return answer, nil
}

// replayRecommendationItems 只还原满足逐条同序契约的持久化标注。
// 模型生成路径不会调用该函数，因此模型不能伪造来源；历史数据错位时宁可不展示标注。
func replayRecommendationItems(items []RecommendationItem, recommendations []string) []RecommendationItem {
	if len(items) == 0 || len(items) != len(recommendations) {
		return nil
	}
	out := make([]RecommendationItem, 0, len(items))
	for i, item := range items {
		if item.Statement != recommendations[i] {
			return nil
		}
		switch item.SourceType {
		case RecommendationSourcePlatformRule, RecommendationSourceEvidence, RecommendationSourceKnowledgeItem, RecommendationSourceGeneralPractice:
			out = append(out, item)
		default:
			return nil
		}
	}
	return out
}

// chatResultStatus 由结构化回答还原对外 status（重放历史回答时使用）。
func chatResultStatus(answer ChatAnswer) string {
	if answer.Incomplete {
		return chatStatusIncomplete
	}
	if answer.Degraded {
		return chatStatusDegraded
	}
	if answer.InsufficientContext {
		return chatStatusInsufficientContext
	}
	return chatStatusOK
}

// degradedChatAnswer 是模型不可用/输出非法/流式中断时的保守降级结果。
func degradedChatAnswer(reason string, evidence []string) ChatAnswer {
	return degradedChatAnswerWithDetail(reason, evidence, "")
}

// degradedChatAnswerWithDetail 在降级原因之外附带消毒后的真实失败原因（仅限模型/输出类失败），
// 让用户能区分网络不通、鉴权失败、上游限流等不同根因，而不是只看到固定模板。
func degradedChatAnswerWithDetail(reason string, evidence []string, detail string) ChatAnswer {
	summary := "AI 助手暂未生成有效分析结论，已展示可用的只读上下文，请结合告警与监控人工判断。"
	uncertainties := make([]string, 0, 2)
	switch reason {
	case chatDegradedModelUnavailable:
		uncertainties = append(uncertainties, "尚未配置可用的平台直连模型（类型 b），请联系管理员在系统管理 / AI 配置中完成配置")
	case chatDegradedModelFailed:
		if detail != "" {
			uncertainties = append(uncertainties, "模型调用失败："+detail)
			uncertainties = append(uncertainties, "请检查模型 Provider 配置与网络可达性后重试；不要据此直接执行变更")
		} else {
			uncertainties = append(uncertainties, "模型调用超时或失败，请稍后重试；不要据此直接执行变更")
		}
	case chatDegradedOutputInvalid:
		if detail != "" {
			uncertainties = append(uncertainties, "模型输出无法通过平台结构校验："+detail)
		} else {
			uncertainties = append(uncertainties, "模型输出无法通过平台结构校验，已丢弃并降级")
		}
	case chatDegradedLoopExhausted:
		uncertainties = append(uncertainties, "模型在追加只读取数的预算内仍未给出结论，已按已获取上下文保守回答")
	case chatDegradedTurnBudgetExceeded:
		uncertainties = append(uncertainties, "本轮对话已超过总时间预算，已停止继续取数与模型调用；请缩小问题范围或稍后重试")
	case chatDegradedPromptBudgetExceeded:
		summary = "本轮上下文超过模型上下文预算，已停止调用模型；已保留本轮获取的只读证据。"
		uncertainties = append(uncertainties, "上下文裁剪到最小后仍超过模型窗口或全局预算，请缩小问题范围、缩短时间窗口或减少附图后重试")
	case chatDegradedStreamInterrupted:
		summary = "AI 回答在生成过程中中断，已保留本轮已获取的只读证据；请缩小问题范围或稍后重试。"
		uncertainties = append(uncertainties, "模型流式输出中断，未获得完整结构化回答；已保留本轮已获取的只读证据")
	case chatDegradedOutputTruncated:
		summary = "AI 回答达到模型输出长度上限，已保留本轮已获取的只读证据；建议缩小问题范围后重试。"
		uncertainties = append(uncertainties, "模型输出达到长度上限，未获得完整结构化回答；已保留本轮已获取的只读证据，建议减少规则条数或缩短时间窗口")
	case chatDegradedRateLimited:
		uncertainties = append(uncertainties, "模型服务当前限流，重试后仍未恢复")
	default:
		uncertainties = append(uncertainties, "平台返回保守降级结果，未生成新的分析结论")
	}
	if len(evidence) == 0 {
		evidence = []string{"暂无可用只读观测数据，请结合告警详情与监控页面人工判断"}
	}
	return ChatAnswer{
		Summary:         summary,
		Evidence:        evidence,
		Impact:          []string{},
		Recommendations: []string{},
		RiskLevel:       "info",
		RequireConfirm:  false,
		Actions:         []ChatAction{},
		Rollback:        "无变更动作",
		Uncertainties:   uncertainties,
		Degraded:        true,
		DegradedReason:  reason,
	}
}

func normalizeChatRisk(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "low", "medium", "high", "info":
		return strings.ToLower(strings.TrimSpace(raw))
	case "critical":
		// 平台执行侧的高风险统一按 high 呈现。
		return "high"
	default:
		return "info"
	}
}

func chatRiskRank(level string) int {
	switch level {
	case "low":
		return 1
	case "medium":
		return 2
	case "high":
		return 3
	default:
		return 0
	}
}

// sanitizeList 去除空白项、去重并限制条数与单条长度。
func sanitizeList(items []string) []string {
	out := make([]string, 0, len(items))
	seen := make(map[string]struct{}, len(items))
	for _, item := range items {
		item = truncateRunes(strings.TrimSpace(item), chatMaxListItemRunes)
		if item == "" {
			continue
		}
		if _, ok := seen[item]; ok {
			continue
		}
		seen[item] = struct{}{}
		out = append(out, item)
		if len(out) >= chatMaxListItems {
			break
		}
	}
	return out
}

func truncateRunes(value string, limit int) string {
	if limit <= 0 {
		return ""
	}
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	return string(runes[:limit])
}

// extractJSONObject 从可能包含 markdown 代码块的模型输出中提取 JSON 对象。
func extractJSONObject(content string) string {
	start := strings.Index(content, "{")
	end := strings.LastIndex(content, "}")
	if start >= 0 && end > start {
		return content[start : end+1]
	}
	return content
}
