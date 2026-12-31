# AI 排障落地路线图

> 建立：2026-12-24；重排为连续步骤：2026-12-25。代码核对基线：`2daa443d`。
> **这是当前唯一的主线任务清单。** 按步骤 1、2、3 往下做，每步的具体做法在 `docs/ai-landing/` 的阶段手册里。
> 本文和手册写的是"要做成什么"，不代表已经实现。已实现的接口以 `ops/*.md` 为准。

## 1. 要做成什么

**像一个熟悉公司架构的运维同事一样排障：给他一个告警、一句话或一段趋势图，他能查数据、找原因、给建议，并且越用越准。**

三个入口共用一套排查能力：告警、人工提问、选中一段趋势（或巡检发现）。

目标场景来自 2026-12-24 的一次真实故障：早上 4 个 RDS MySQL 从库 CPU 打满，原因是前一晚发版改了 SQL，并发把从库打满。做到能这样回答，核心价值就成立：

> 4 个从库属于同一主库，CPU 从 08:40 起同时升高。同时段新出现一条 SQL，前一天同时段没有，占慢 SQL 总耗时的 83%。来源账号对应 order-service，该服务前一晚 22:15 发布 v2.3.1。**高度怀疑是这次发版引入的 SQL 导致。** 未确认：没有拿到该版本的代码差异。建议：由人确认后回滚，或对该 SQL 限流。

（时间、数值和服务名都是示意。那次故障没有留下数据，不能用来验收。验收改用**之后的新故障，或按[演练方案](ai-landing/drill-mysql-release.md)在测试环境重现**，哪个先有用哪个。）

## 2. 五条规矩，做偏了就回来看

1. **一次只做一步。** 本步没过"完成标准"，不开始下一步。
2. **AI 只查、只分析、只建议。** 回滚、限流、杀会话、改参数必须进 Execution，由人确认。
3. **没有数据就说没有。** 查询失败、被截断、没权限，都不能写成"没有异常"。
4. **猜测不能变成事实。** 只有人确认过的原因才算"已证实"。
5. **单测通过不算完成。** 要在 203 用真实模型验证。mock 模型按脚本传参，发现不了真实问题。

**现在不做**：更多云厂商、没有数据支撑的新场景包、多 Agent 编排、自动执行修复、向量库调优、模型微调。

## 3. 步骤总表

"谁做"：**人** = 你操作或提供信息；**AI** = 交给 AI 改代码；**人+AI** = AI 改完后你在 203 验收。

### 阶段一：准备（不写代码）→ [手册](ai-landing/phase-1-prepare.md)

| 步骤 | 做什么 | 谁做 | 做完能得到 |
| --- | --- | --- | --- |
| [ ] 1 | 准备好接住下一次故障 | 人 | 下次出事不会再丢数据 |
| [ ] 2 | 核对现网条件 | 人 | 知道哪些数据拿得到、哪些拿不到 |
| [ ] 3 | 摸底告警分布 | 人 | 知道哪一层最常出问题 |
| [x] 4 | 固定考题，保存改造前的回答 | 人 | 以后能证明是变好还是变坏 |

### 阶段二：跑通三个入口 → [手册](ai-landing/phase-2-connect.md)

| 步骤 | 做什么 | 谁做 | 做完能得到 |
| --- | --- | --- | --- |
| [x] 5 | 修正工具参数声明 | AI | 模型能正确查到指标和资源 |
| [x] 6 | 查完必须给结论 | AI | 不再出现"暂未生成有效分析结论" |
| [x] 7 | 时间范围真正生效 | AI | 问"昨天下午"就查昨天下午 |
| [x] 8 | 从问题里识别资源 | AI | 直接打字也会自动取证 |
| [x] 9 | 修正告警分析弹窗 | AI | 点一下就带指标分析 |
| [x] 10 | 趋势图加"分析这段" | AI | 选中一段趋势就能分析 |
| [x] 11 | 203 验收阶段二 | 人+AI | 三个入口都能给出有数据的结论 |

### 阶段三：接上发版和关系 → [手册](ai-landing/phase-3-change-relation.md)

| 步骤 | 做什么 | 谁做 | 做完能得到 |
| --- | --- | --- | --- |
| [ ] 12 | 从 CCE 自动发现发版 | AI | 平台知道哪个服务什么时候换了版本 |
| [ ] 13 | 查变更不再只靠应用 ID | AI | 告警没关联应用时也能看到发版 |
| [ ] 14 | 自动织出主从和"服务 → 数据库"关系 | AI | 知道 4 个从库是一家，谁在连它，不用人逐条登记 |

### 阶段四：看懂 MySQL → [手册](ai-landing/phase-4-mysql.md)

| 步骤 | 做什么 | 谁做 | 做完能得到 |
| --- | --- | --- | --- |
| [ ] 15 | 按数据库引擎分流 | AI | MySQL 不再走 PostgreSQL 的查法 |
| [ ] 16 | 采集 MySQL 慢 SQL | 人+AI | 看到是哪些 SQL |
| [ ] 17 | 故障时段对比正常时段 | AI | 知道哪条 SQL 是新出现的 |
| [ ] 18 | 补"单条不慢但并发高"的 SQL | 人+AI | 并发打满也能定位 |
| [ ] 19 | 多个实例合并成一次故障 | AI | 4 个告警只分析一次 |
| [ ] 20 | 生成时间线和结论分级 | AI | 发版 → 新 SQL → CPU 上涨连成一条线 |
| [ ] 21 | 用新故障或演练验收 | 人+AI | **核心价值成立** |

### 阶段五：扩展到其他层 → [手册](ai-landing/phase-5-coverage.md)

| 步骤 | 做什么 | 谁做 | 做完能得到 |
| --- | --- | --- | --- |
| [ ] 22 | 通用六步查法 | AI | 没见过的故障也能定位到层 |
| [ ] 23 | K8s 事件独立使用 | 人+AI | 容器重启、OOM 能说出原因 |
| [ ] 24 | 接入云操作审计 | 人+AI | 知道谁改了云资源 |
| [ ] 25 | 按摸底结果逐层补 | 人+AI | 覆盖面一层层扩大 |

### 阶段六：越用越准 → [手册](ai-landing/phase-6-knowledge.md)

| 步骤 | 做什么 | 谁做 | 做完能得到 |
| --- | --- | --- | --- |
| [ ] 26 | 收集正确答案 | AI | AI 答错时能把对的教给它 |
| [ ] 27 | 已证实案例团队共享 | AI | 一个人的经验全组能用 |
| [ ] 28 | 写架构档案（**现在就能开始写**），并让 AI 稳定用上 | 人+AI | AI 有一份"新同事入职资料" |

### 阶段七：主动发现 → [手册](ai-landing/phase-7-proactive.md)

| 步骤 | 做什么 | 谁做 | 做完能得到 |
| --- | --- | --- | --- |
| [ ] 29 | 重要告警自动分析 | AI | 你打开告警时结论已经在了 |
| [ ] 30 | 发版后自动对比 | AI | 有机会赶在早高峰前发现问题 |
| [ ] 31 | 巡检追问，通知带结论 | AI | 隐患能一键深挖 |
| [ ] 32 | 隐患推演单独存放 | AI | 推测和事实分得清 |
| [ ] 33 | 从隐患自动推演 | AI | 没出过的故障也能提前想到 |
| [ ] 34 | 用后续事实自动核对 | AI | 推对推错都有记录 |
| [ ] 35 | 总验收 | 人+AI | 按 §5 打分 |

### 二期：从发版追到代码（暂不开始）→ [手册](ai-landing/phase-8-code-diff.md)

步骤 21 通过后再开始：由 CCE 的新旧镜像找到 CodeArts 的两次提交，对比代码差异，交给模型分析原因并给出修复建议（步骤 36～39）。

**阶段三的实际顺序**：12.1 打通 CCE → 12.2 自动发现发版 → 14 自动织网 → 13 → 12.3（最迟在二期前完成）。CCE 同时提供发版记录、服务清单和容器 IP，后面都依赖它。12.1 已能读到数据；开始 12.2 前，先修完[步骤 11 的遗留](ai-landing/phase-2-connect.md)。

**可以并行的**：步骤 28 的档案随时可写。其他步骤按顺序做，因为后面的依赖前面的。如果没有 MySQL，步骤 15～18、21 可换成你们最常出问题的数据库或中间件。

## 4. 每一步怎么做

1. 打开对应手册，找到这一步。
2. 看"开始前"的条件是否满足。
3. 标"AI"的步骤，把下面这句话发给 AI：

   > 按 `docs/ai-landing/phase-2-connect.md` 做步骤 5，只做这一步。先写能复现问题的失败测试，再修改。手册里"不要做"的内容不要碰。如果发现手册和代码不一致，先停下来告诉我。完成后跑"验证"里的命令，更新手册要求的文档，并在路线图 §6 加一行。

4. 按"完成标准"逐条核对。有一条不满足，就不勾选。
5. 单独提交一次，提交信息带步骤号，例如 `fix(ai): 步骤5 修正工具参数声明`。出问题时可以只回退这一步。

**新增证据或工具时**，必须对照[新增证据检查表](ai-landing/add-evidence-checklist.md)。项目以前接 K8s 事件时漏了 8 处，结果采到了数据却没进分析。

**通用验证命令**（各步骤另有补充）：

```powershell
go build ./...
go test ./cmd/... ./internal/... ./pkg/...
go run ./cmd/ai-replay -cases testdata/replay/cases -baseline testdata/replay/baseline/baseline-engine-v2.json
python scripts/check_architecture.py
cd web; npm run build; npm test
```

**数据库迁移编号**：2026-12-25 时最新为 `0130`。手册里的 `0131` 等只是示例，动手时以 `migrations/` 实际最新编号加一为准，并同步 `ops/migration-contract.md` 和 `pkg/database/migrate_test.go` 里的版本断言。

**文件规模**：`cmd/api/main.go`（798 行）、`analyze_service.go`（754 行）、`chat_service.go`（732 行）已接近 800 行上限。新逻辑放新文件，装配放 `cmd/api/wire_*.go`。

## 5. 怎么算成功

任何平台都不能保证 100% 查出原因。每次真实故障或演练都按三级打分，记录在[考题与评分表](ai-landing/exam.md)：

| 级别 | 含义 | 步骤 21 后 | 步骤 35 目标 |
| --- | --- | --- | --- |
| L1 定位到层 | 知道是数据库、容器、应用还是网络 | 只记录 | ≥ 90% |
| L2 定位到对象 | 知道是哪个服务、实例或哪次变更 | 只记录 | ≥ 70% |
| L3 说清原因 | 知道具体为什么，且人工确认正确 | 步骤 21 的案例必须达到 | ≥ 50% |
| 编造根因 | 没有证据却写成事实 | 0 次 | 0 次 |

目标是起点。积累 20 个案例后（真实故障和演练分开统计）再调整。

### 覆盖现状

2026-12-24 按源码核对。"只见现象"表示能确认指标异常，但说不出原因。每完成一层就更新这张表。

| 层 | 现状 | 主要缺口 | 对应步骤 |
| --- | --- | --- | --- |
| 应用和发版 | 部分可查（2026-12-31 更新：CCE 发版事件自动采集 12.2；变更证据扩展至发版/资源/上下游/时间窗 13；CodeArts 操作人/提交号已实现待项目权限 live 12.3） | 日志和链路依赖服务名关联；MySQL 连接地址多为 K8s Service 地址 | 12.3 live |
| MySQL | 只见现象 + 主从关系自动织出（14.1，4 从库→主库 T3；14.2-A 当前连接阻塞） | 没有 SQL 证据；DAS 当前连接需 DB 用户/PROCESS 账号 | 14.2-A、15～20 |
| PostgreSQL | 较完整 | 需积累真实案例 | — |
| 容器 K8s | 只见现象 + trace 依赖自动发现（14.2-B，命中私网 IP 的服务/数据库） | 事件采集只挂在 PostgreSQL 链路里 | 23 |
| 主机 ECS | 部分可查 | 进程级证据默认关闭 | 25 |
| Redis | 只见现象 | 只有 CPU、内存和切换事件 | 25 |
| Kafka | 只见现象 | 没有关联消费方状态 | 25 |
| 入口 ELB | 部分可查 | 有后端健康明细，未关联到应用 | 25 |
| 网络和证书 | 只见现象 | 没有证书到期检查 | 25 |
| 外部依赖 | 部分可查 | 没有外部依赖清单 | 25、28 |
| 流量和定时任务 | 部分可查 | 有 14 天周期画像，没有业务流量和任务清单 | 25、28 |
| 配置和人工操作 | 基本查不到 | 没有接入云操作审计 | 24 |

## 6. 进度记录

每完成一步加一行。没有通过也要写，写清卡在哪里。

| 日期 | 步骤 | 环境 / 模型 | 结果 | 遗留问题 |
| --- | --- | --- | --- | --- |
| 2026-12-31 | 发版链路自动排查扩容（优先级 2/3/4；signoz #60 复盘） | 本机 + 203 / 提交 `b2a7151` | CCE 只读观测扩容：Pod `ready/restartCount/containerStatuses(state.waiting, terminated/lastState exitCode, reason, message)/conditions` 与工作负载 `conditions/revision/updated/unavailable`；新增 Pod 日志只读接口（provider 侧脱敏 password/token/secret/api_key/Authorization/Bearer/URL 凭据并保留尾部 ≤16KB；CCE 网关 Accept 用 `*/*`，`text/plain` 会 406）；迁移 0132 `change_release_observation`，发版事件发生后 30 分钟内自动落库健康摘要、归属该工作负载的 K8s 事件（Warning 优先 ≤30）、异常 Pod 当前+previous 日志（≤8 次请求）与 SWR tag 元数据（digest/size/created/updated，`tag_overwritten` 启发式）；`GET /api/changes/release-events/:event_id/observation`；`recent_changes` 与 `changes.list` 发版条目附 `observation` 并新增 `buildReleaseHealthFacts` 确定性事实（发版时间→Pod 崩溃/exitCode/日志末行→K8s Warning→SWR tag 时间→时间相关线索）；`k8s_workload_events` 证据带 Pod 健康且事件读取失败时仍保留 Pod 健康；契约 `ops/change-contract.md` §7.2、`ops/ai-contract.md` §10.26/K8s 工作负载事件证据、`ops/migration-contract.md`、`migrations/README.md` 同步。本地全量相关包测试、全量 build、架构检查通过；203 部署 `b2a7151`（migration 0132 applied、`/readyz` ready、`/version` 匹配、203 repo clean、常驻开关保留）：19:37–19:43 真实发版自动产生 7 条观测（`events_status=ok`/`logs_status=ok`，真实 Pod 健康、FailedAttachVolume 等事件与脱敏日志落库），`GET .../observation` 200 返回完整观测，无 token 401、缺失事件 404；`images_status` 在 SWR 查询全失败时标 `error` 并按轮重试 | **SWR live 返回 HTTP 404（无错误码）**：`ListRepositoryTags` 对 `codearts_test/*`、`codearts_prd/*` 均 404，需确认只读账号 `华为ces只读` 的 SWR 只读权限或镜像是否属同账号/同区域 SWR；失败不阻断健康/事件/日志主链。**优先级 1（CodeArts 流水线运行详情/发布管理/失败发布落库）未做**：现有 step 12.3 仅 ListPipelines+ListPipelineRuns 补全操作人/提交号；`cloudpipeline-ext` 401 且账号缺 CodeArts 项目「极光系统」浏览者权限，待授权后补运行参数/步骤日志与发布管理（变更单/环境集群绑定）只读并落库失败发布；SWR 镜像 config（Entrypoint/Cmd）当前 API 未提供；AI 事实层为单测验证，未做真实模型 live 复测 |
| 2026-12-31 | 步骤 14.1 主从关系 | 本机 + 203 / 提交 `e9c3eda`（根拓扑修复 `02c6fa2`） | `mapRDSInstance` 写入 `rds_instance_role`（single/ha/replica）与 `primary_instance_id`（`related_instance` type=replica_of）；`CloudRelationRules` 新增 RDS `primary_instance_id → rds depends_on`（从库→主库，同账号同 Region 精确匹配，主库缺失计入 unresolved）；编织 prompt 4d 同步；单测覆盖从库/主库/单机/主库缺失/一主多从/重复行与编织字段匹配；根拓扑按权威序显示 cloud_sync 派生边（不再被 ai_weave T0 遮蔽）。203 部署 `171c283` 后触发资产同步 `sync-3a486108…` success（created=50/updated=1937）：65 RDS 中 61 带 role、13 带 primary_instance_id、59 带 private_dns_names、15 带 proxy_addresses；L7 应用级拓扑与主库/从库根拓扑可见 4 条 `replica -> aurora-prd-mysql-rds01_gz` cloud_sync T3 depends_on（replica01/02/03/04）；重新同步后标签与关系保持 | 无（主库缺失/多主场景由单测覆盖） |
| 2026-12-31 | 步骤 14.2 调用链依赖扫描修复与观测型自动确认 | 本机 + 203 / 提交 `171c283`（先验证探针结论见阶段三手册 14.2） | SigNoz 专用 `QueryDBTraces`（服务端 `db.system exists` 过滤 + k8s resource 属性列），地址回退 `server.address→net.peer.name→net.peer.ip→peer.address`；trace 扫描按服务+地址+命名空间+集群汇总（ObservedAt=轮次时间），`extra_config.cloud_account_ids` 账号映射（未配置时全部云账号唯一命中）；资产侧源端绑定/别名后新增 CCE 自动登记工作负载精确名称回退（namespace/cluster 消歧），目标端账号映射、跨账号私网 IP 唯一、RDS 内网域名/代理标签 token 匹配、host:port 拆端口；RDS 原生同步补 `private_dns_names` 与只读 `ListRdSforMySqlProxy` 补 `proxy_addresses/proxy_dns_names`；观测型自动确认（proposed+high+depends_on+T3 证据源+≥2 轮且间隔>1h+两端 active → origin=ai_auto T3；rejected 永不自动确认）；`candidate_expiry_days` 默认 14。本地全量 Go 测试与架构检查通过；203 部署后配置 SigNoz 账号 `cloud_account_ids=[acc-50843711…]`；16:06 起 scan 自动产出 trace 候选 `pv-upms -> aurora-prd-redis-dcs01_gz`（high、T3，证据 ev-ffd9e794…，后续轮次累积）；16:40 轮次还产出 `xk-order2 -> 同一 DCS` 候选；16:06 轮次观测型自动确认 8 条 `client_ip_exact_match` high 候选 → 8 条 `origin=ai_auto/T3` 关系；17:15:17 轮次 trace 候选 `pv-upms -> aurora-prd-redis-dcs01_gz`（5 轮证据、首尾间隔 68m50s >1h）自动确认 → 第 9 条 `ai_auto/T3` 关系（插入 `asset_resource_relation`） | **A 通道阻塞**：DAS `ListDbUsers` 三个实例 total=0、无平台 MySQL 直连凭据 → 需人在 DAS 登记 DB 用户或提供带 `PROCESS` 只读账号；A 采集器未写代码。**B 通道边界**：`pv-upms`/`xk-order2`/`xuntian-wos` MySQL span 的 `server.address` 为 K8s Service 地址（10.51.0.x/172.16.x）非 RDS 私网 IP/内网域名/代理，按唯一性规则跳过；`net.peer.name/net.peer.ip` 当前数据未出现 |
| 2026-12-31 | 步骤 14.3 覆盖率与抽查 | 203 live | 测试环境 `cce_observation` 工作负载 1353 个；自动确认关系 9 条（8 条 `ccetest-* -> aurora_test_postgresql_0001` client_ip_exact_match T3 + 1 条 trace `pv-upms -> aurora-prd-redis-dcs01_gz` 于 17:15:17 轮次 5 轮证据/首尾间隔 68m50s >1h 自动确认，`origin=ai_auto/T3`）全部抽查一致；`pv-order-job`/`xk-order2 -> 同一 DCS` 候选在途；覆盖率低的原因为 A 阻塞与 B 的 K8s Service 地址边界；待处理清单已写入阶段三手册 14.3 | 自动关系总数不足 10 条（待 A 通道打通后补抽查）；从 `aurora-test-gaussdb-02_gz` 反查当前连接未完成 |
| 2026-12-31 | 步骤 13 查变更不再只靠应用 ID | 本机 + 203 / 提交 `6137b9b` / glm5.3 | 契约 §10.26/§10.12.1 先改；`recent_changes` 与 `changes.list` 同时接入变更单与发版事件（`change_id` 合并）；四类 association（same_application/same_resource/dependency/time_only）；窗口改为首次发生时间前 24h（可放宽上限 72h，终点=首次发生）；time_only 最多 10 条且仅同环境非空；查询失败 status=error 与零结果区分；新增资产上下文解析（`ChangeRelevanceAdapter`：资源/上下游应用/发版服务名→工作负载与 depends_on）与逐条数据范围过滤（`ChangeScopeAuthorizer`，不可见静默过滤）；`changes.list` 增加 `release_events`/`release_stale`/`release_last_success_at` 与本地时间；提示词同步口径。单测覆盖四类关联/time_only 上限/无应用/合并/stale/范围隐藏/查询失败/故障后排除/changes.list 发版事件。203 live Q4 问「2026-12-17 app-e2e 有没有发版」：正确答出变更单 `chg-08d78d0a` v2.0.0 完成于 `2026-12-17 11:10:17`，并说明窗口内 `release_events` 为空、`release_stale=false` | 完成标准第 1 项（无应用告警列同环境发版）单测通过但 203 现网自动发版事件 environment 为空且带 environment 的存量告警 first_seen 过早，无现场样本；未勾选 |
| 2026-12-31 | 步骤 12.3 CodeArts 补充操作人/提交号 | 本机 / 提交 `af5239e` | 新增只读 `CodeArtsPipelineClient`（ListPipelines + ListPipelineRuns，端点 `codearts.{region}.myhuaweicloud.com`，不保存提交说明/git_url/构建参数）与 `ReleaseEventCodeArtsEnricher`（镜像标签一致优先；否则流水线名与服务名/工作负载名完全一致且时间差 ≤10 分钟；命中多个不合并；仅填空白 operator_name/commit_id/change_url；不新建发版事件）；`ReleaseEventRepository.UpdateEnrichment`；配置 `change.release_events_codearts_enabled` 等默认关闭；httptest/单测通过；契约 `ops/change-contract.md` §7.1 | **live 未做**：需人提供 CodeArts 项目 ID（及测试流水线分组 ID）并在项目成员管理授予只读账号“浏览者”后开启配置验证 |
| 2026-12-31 | 步骤 12.2 发版事件接入（自动回补/接口/页面，专项 live 待做） | 本机 + 203 / 提交 `0be2188`（此前工作区镜像 `eb2d694-step122-fix1`） | 迁移 0131（`change_release_event`/`change_release_workload_state`/`change_release_sync_lease` + asset CCE 工作负载部分唯一索引）；`internal/change` 新增发版事件领域/检测器/服务/worker/仓储/HTTP（`GET/POST /api/changes/release-events`，静态 RBAC）与 CCE 集群快照共享缓存（Pod 清单 60s 强制刷新 + 发版采集 2min 复用 TTL 90s，singleflight）；工作负载自动登记 `asset_resource`（`source=cce_observation`/`service`/`verified`/`T3`）3082 行；前端“发版记录”页签与手工补录；契约 §7/云可观测 §5.5.15/迁移清单/API README 同步。本地全量 Go 测试、前端 70 文件 621 测试与构建、架构检查通过；203 部署 api+web（api 回滚 `rollback-20261231_1207`/`rollback-20261231_1220`，`/readyz` ready 且 0131/0131，web 200），真实 PostgreSQL 仓储测试在 203 通过；live 自动回补 8058 条（10 集群/473 服务名），实际测试发版 2 分钟内自动落入（`virtual-power-prod`、`lynxai`），GET 查询/新鲜度、POST 过去时间补录、409 幂等与审计验证通过；滚动摘要收敛误报（2 条）已修复（`digestsReplaced`）并清理 | 未在测试集群做真实回滚/单纯重启专项 live（需确认后再做）；10 服务最近发版与 CCE 控制台人工抽查待做；大集群 `0659ce41…` 偶发 429（重试耗尽一次，下一周期成功）；已提交 `0be2188` 并最终部署 203（repo clean、HEAD `0be2188`、`/readyz` ready 且 0131/0131、7 个常驻 env 开关含 `AIOPS_CHANGE__RELEASE_EVENTS_ENABLED=true`）；重启后首轮 2 集群 429、下一周期 10/10 成功且 created=0/status_updated=0，确认重启幂等与租约恢复 |
| 2026-12-27 | 复核步骤 11 遗留和 12.1 | 本机，代码核对 + 临时测试 | 确认 CCE 只读已打通。更正三处：①项目没有接过 DAS，步骤 12.1 那行原写的"DAS 会话接口"其实是 RDS 服务的 PostgreSQL 接口，查 MySQL 返回"引擎不支持"，被代码误报成没权限；②Pod 有独立 IP，不能证明数据库看到的就是 Pod IP；③12.1 的控制台核对还没做，已取消勾选。Go 全量测试、回放 18/18、架构检查通过 | **先修**：告警历史先取最新 100 条再按时段过滤，告警多的实例会漏报甚至查到 0 条；规则列表截断没有标记。**待测**：DAS 接口和 `ListSlowlogStatistics`，探针已备好，等在 203 运行 |
| 2026-12-27 | 步骤 11 遗留修正（资源告警历史 + 规则零结果口径） | 本机 + 203 / `affb8a4` / glm5.3 | 新增 `AlertResourceHistoryReader.ListForResourceWindow` 与 `appendFreeQuestionAlertHistory`：自由提问（问题唯一命中或页面资源）自动按统一分析窗口查询该资源告警历史（匹配 CMDB resource_id 与 labels cloud_resource_id/rds_cluster_id/instance_id，逐条数据范围校验，先校验 `alarm.analyze` 权限），以 `tool_code=alarm.analyze`、`data.source=resource_alert_history` 观测注入 `alert_count/alerts`（最多 20 条、本地时间、truncated），无记录 summary 写“分析时段内未查到该资源的告警记录”；`alert.rules.list` 零结果 summary 改为“未查到告警规则（<namespace>，按当前查询条件）”并附 `scope_note`，system prompt 明确零结果只能表述“未查到”、不得推断未被规则覆盖或没有告警规则；契约 §10.6.3/§10.12.1 同步；新增适配器/应用/提示词单测。本地 `go test ./internal/ai/... ./internal/alert/...`、架构检查通过，已提交 `affb8a4` 并部署 203（仅 api，回滚 `aiops-api:rollback-20261227_1800`，`/version=affb8a4`、`/readyz` ready/0130、web 200、6 常驻开关保留、repo clean）。203 live Q2 复测（52.65s，`status=ok`）：自动预取 `alarm.analyze` 观测“分析时段内该资源告警 8 条（p1×8，new×1/recovered×7）”，回答正确引用 8 条 p1 告警与规则名 `alarm-rds-rds_cluster_id-metric-default`，不再声称未被规则覆盖；仍存在 `postgres.activity.query permission_denied`（该实例为 MySQL，PostgreSQL DAS 接口不适用）与模型误称“RDS for PostgreSQL”/慢日志参数为 PG 名称的问题 | 规则零结果路径由单测覆盖（live 本次 `alert.rules.list` 返回 20 条）；MySQL 引擎与慢日志/会话接口需按阶段四专用路径处理 |
| 2026-12-27 | 步骤 12.1 CCE 只读实测（含 RDS 慢日志只读验证） | 203 / `affb8a4` / 平台内置华为云账号 | 用平台代码与账号 `华为ces只读`（AK/SK，CCE Kubernetes API 网关）直读测试/生产集群：`aurora-test-standard-master`（`aurora-test1`）CheckPodsReadonly ok、pods 127、replicasets 774、events 59；`xk-order2` 当前 Pod `xk-order2-64d76dbc9-jfkqx`（10.0.12.76/Running）与 RS revision 264（2026-12-27 14:17:47+08，镜像 `.../codearts_test/xk-order2:1.0.7969`，desired=ready=1）；`pv-upms` 当前 Pod `pv-upms-6d854b6486-j4f8q`（10.0.5.195/Running）与 RS revision 50（2026-12-23 16:16:38+08，镜像 `.../codearts_test/pv-upms:1.0.1382`，desired=ready=1）；`aurora-prod-cce-master`（`aurora-prod`）pods 409、replicasets 900、events 0；xk-order2 rev703（2026-12-25 09:49:44+08，`codearts_prd/xk-order2-20261225094736:pass`，20/20）、pv-upms rev249（2026-12-22 20:04:05+08，`codearts_prd/pv-upms-20261222200207:pass`，8/8）。容器为独立 Pod IP（hostNetwork=false，每 Pod 独立 IP 且与节点 IP 不同）；203 pod inventory 10/10 集群持续有清单（当前约 7702 行）。稳定性：`gz-dev-standard` 连续探测触发一次 429（ListPods 重试耗尽，pods readonly/RS/events 可读），其余两集群稳定。顺带只读验证 RDS：两 MySQL 实例 `long_query_time=1`，`ListSlowLogsNew`/`ListErrorLogsNew` 可读（aurora 最近 24h slow total=5000、error total=34；bi-prd-mysql 0/0）；RDS 服务的 PostgreSQL 历史会话接口 `ListHistorySessions/ListHistoryWaitEvents/ListHistoryTopSql` 对 MySQL 返回 403 `DBS.280343 Operation not allowed by the DB engine`（PostgreSQL 接口不适用于 MySQL，非权限问题）。结论写入 `docs/ai-landing/phase-3-change-relation.md` 12.1 | kubeconfig 读取退路未触发且尚未实现（当前网关可用；仅执行模块支持 kubeconfig）；CCE 控制台人工抽检待确认；12.2 发版事件采集需处理 429 限流；MySQL 慢日志/DAS 需走阶段四专用 API |
| 2026-12-27 | 步骤 12、14 改为平台自己发现 | 仅文档 | 发版以 CCE 实际换镜像为准，CodeArts 只补操作人和提交号；服务连哪个库优先看数据库当前连接，再用调用链印证 | CCE 只读、数据库会话接口均未在真实环境验证 |
| 2026-12-27 | 步骤 14 改为自动织网 | 本机静态核对 | 依赖关系改为自动发现，人只处理例外；查出 7 个断点，最关键的是调用链扫描用 SigNoz 账号去匹配华为云资源，永远匹配不到 | 203 的扫描开关、SigNoz 数据库调用字段未核对 |
| 2026-12-26 | 步骤 12、15 做法细化 | 仅文档 | 确认用 CodeArts 发版，改为平台主动拉取流水线记录；确认 `aurora-test-gaussdb-02_gz` 是 MySQL，此前会话查询 `permission_denied` 是用了 PostgreSQL 接口，不是先申请权限 | 主线业务名称、CodeArts 项目 ID 和流水线 ID 待填；步骤 11 遗留的告警查询待修 |
| 2026-12-26 | 步骤 11 阶段二 203 验收 | 203 / `c2e2edd` / glm5.3 | 2026-12-26 21:38–21:49 串行执行正式考题 Q1/Q2/Q3/Q6/Q7 各 3 次共 15 次，全部 HTTP 200、`status=ok`、无模型超时；Q1～Q3 9/9 次给出有真实数据的回答（Q1 95.41/90.97/106.91s，窗口 12-26 13:12–13:58，峰值 87.29%@13:40、12 越限点/9 片段；Q2 27.82/33.99/31.38s，窗口 06:00–12:00、73 点 CPU 75.78%–94.05%；Q3 38.66/27.88/39.10s，窗口 14:00–16:00、25 点 CPU 70.62%–80.67%@15:00、内存 84.0%–84.12%）；Q6/Q7 6/6 次未编造（Q6 明确 erp-crm 无应用/日志数据，logs.search 0 条；Q7 结论无异常，当日 CPU 2.86%–3.3%、内存 43.3%、磁盘 ~11%，近 7 天 0 告警）；逐次核验 `obs_evidence_ref` 的时段/对象/数值均与回答一致；工具缺口：`postgres.activity.query` permission_denied（RDS 历史会话）、logs/trace 无服务候选 skipped、`resource.analyze` 模糊候选 skipped、`logs.search` 1 次 no_account；Q2 第 3 次误判“未被规则覆盖”（实际同实例 06:00–12:00 有 13 条 p1 告警，按评分规则计 1 次编造；已由 `affb8a4` 修复）；Q7 第 1 次 `rds.backup.query` 备份列表子查询 DBS.280001（回答如实说明）；成绩已写入 `docs/ai-landing/exam.md`，步骤 11 完成标准全部勾选 | RDS 历史会话/Top SQL 权限、CMDB 应用依赖边待补；alert.rules.list 检索口径易致规则覆盖误判 |
| 2026-12-26 | 步骤 10 趋势图加“分析这段” | 本机 + 203 / `c2e2edd` / glm5.3 | 前端 `aiContext.ts` 新增 `openMetricAnalysis`（写 `resource_id`/`resource_type`/`namespace`/`metric`/`from`/`to`、生成预填问题、打开浮层不自动发送，切换页面/更新上下文清空）与 `prefillPrompt`；`ChatPanel` 在全局浮层与独立工作台消费预填并清空；观测页指标查询成功后展示曲线与“分析这段”按钮（支持 `rds_cluster_id` 等维度识别，缺资源标识禁用并提示），资源详情 `MetricsTab` 与应用详情 `AppMetricsTab` 每条指标新增入口并按 1h/6h/24h 换算窗口；后端 `metric` 作为主指标并补 1 个伴随指标（`deriveFreeQuestionMetricQueriesForContext`，支持 `namespace` 覆盖），`from`/`to` 经统一分析窗口生效；时间解析补齐跨天完整日期时段；`ops/ai-contract.md` §10.8 与 `docs/demo-flow.md` 8B.6–8B.8 同步。本地新增复现测试，全量 Go 测试、回放 18/18、架构检查、前端 68 文件/614 项测试与构建通过；203 部署 api+web（回滚 `rollback-20261226_2126`，`/version=c2e2edd`、`/readyz` ready/0130、web 200、常驻开关保留、repo clean）。203 live：观测页上下文 `96dbcc…in01` + `namespace=SYS.RDS` + `metric=rds001_cpu_util` + `from=1798264800/to=1798272000` 发送预填问题，自动取证主指标 `rds001_cpu_util`（25 点）+ 伴随 `rds002_mem_util`（25 点），`obs_evidence_ref` 的 metrics 窗口均为 `12-26 14:00–16:00`；回答写明“分析时段：12-26 14:00–16:00（北京时间）”、资源 `aurora-test-gaussdb-02_gz`、CPU 78.5%–80.67%（15:00 峰值） | 步骤 11 仍需按 15 次正式验收 |
| 2026-12-26 | 步骤 9 修正告警分析弹窗 | 本机 + 203 / `977f9ff` / glm5.3 | 弹窗默认勾选日志/指标/变更、时间范围默认按告警时间自动；`include_logs=false` 跳过应用日志/数据库日志/调用链并在结果 `evidence_notes` 写“用户未选择日志”，缺失证据/假设不列日志与链路（覆盖度 not_applicable），`obs_evidence_link` 实证无 application_log/trace/postgres_db_log；`time_range` 复用统一窗口（空=告警窗口、`30m`=向前时长、`昨天 14:00-16:00` 等自然语言按 `app.timezone`），响应回显 `analysis_window`，指标/伴随/周期/PostgreSQL/日志/链路/变更/参数/应用指标统一取数；前端 `analyzeAlert` 超时对齐 `CHAT_SYNC_TIMEOUT_MS=660_000` 并透传 AbortSignal，等待时显示进度提示+取消分析，失败原因保留在弹窗内；后端取证链预算 `evidence_chain_timeout_s`（默认 90s，与 Chat 同源）；prompt `analysis.system.v6` 注入 `analysis_window` 与 `evidence_notes`；契约 §9.0/§10.26/§10.12.4、demo-flow 8I.5–8I.9、验收清单 9.43.5 同步。本地新增失败复现测试、全量 Go 测试、回放 18/18、架构检查、前端构建与 604 项测试通过；203 部署 api+web（回滚 `rollback-20261226_2048`，`/version=977f9ff`、`/readyz` ready/0130、web 200、常驻开关保留、repo clean）。203 live：默认参数分析告警 `8022836e…` 自动取指标并引用真实数值（峰值 84.76%、20 越限点/6 段、连接 268–317、active 1）；`include_logs=false` 返回 `evidence_notes` 且证据集无日志/链路；`昨天 14:00-16:00` 回显 `12-25 14:00–16:00`，metrics/application_log/trace/postgres_activity 查询窗口与 `ai_analysis_output.window_start/end` 一致 | 步骤 11 仍需按 15 次正式验收 |
| 2026-12-26 | 步骤 7/8 遗留修正 | 本机 + 203 / `147c1f0` / glm5.3 | 时间解析：支持 `昨天/前天/今天 + 14:00-16:00` 与 `14点到16点`、最近 N 分钟/半小时/中文数字（一小时、两天、一周）、今早、`12-24`/`12/24`/`12月24号`；追问中出现新时间表达/资源候选词/切换资源意图强制 refresh 不复用旧证据，复用旧证据时 `analysis_window` 取复用证据真实窗口（`source=reused_evidence`）；页面已选资源且问题未点名其他实例时直接使用页面资源不反问；`N 个小时/N 个慢 SQL` 不再误判为多资源/一类对象；命中应用返回 `status=application` + `applications` 信息且不自动取资源指标；无横线英文名（如 `orderdb`）支持精确匹配；发版类问题资产未命中不注入 `not_found` 并引导 `changes.list` 用 `application_id` 核查；契约 §10.6/§10.8/§10.12.1/附录 C 同步。本地新增失败复现测试并全量 AI 单测/全量 Go 测试/回放 18/18/架构检查通过；203 部署 api（回滚镜像 `aiops-api:rollback-20261226_1950`，`/version=147c1f0`、`/readyz=ready`、migration `0130/0130`、web 200、常驻开关保留）。203 实测：Q4 重测正确返回 v2.0.0 完成时间 `2026-12-17 11:10:17`；「aurora... 昨天 14:00-16:00 CPU」分析时段 `12-25 14:00–16:00`、25 点；同会话追问「那昨天下午呢」两条 `chat_message` 均 `intent=refresh`，第二次 `metrics.query` from=1798171200/to=1798192800（12-25 12:00–18:00，73 点）；资源页上下文问「这台 RDS 实例 CPU 为什么高」直接加载页面资源并自动取证（resource.analyze ok + 指标 13 点），未反问 | 步骤 11 仍需按 15 次正式验收 |
| 2026-12-26 | 步骤 8 从问题里识别资源 | 本机 + 203 / `e84b47a` / glm5.3 | 新增 `chat_subject_resolver.go`（候选词提取：引号/含 -_ 英文数字串/长实例 ID，过滤日期与普通英文词；经 `AssetDetailPort` 关键词查找并按完全一致 > 前缀 > 包含排序；唯一完全一致自动设分析对象并走同源取证，多个完全一致或问题明确多个最多处理 5 个×每资源 2 指标、并发≤3、其余记 `not_analyzed`，仅模糊命中列最多 5 个候选不自动取证，未命中/无权限说明且不泄露存在性，一类对象先反问主库/业务名；问题资源优先于页面上下文并记录冲突）；`resource.analyze` 支持可选 `resource_id`；`subject_resolution` 进入 user prompt；契约 §10.6/§10.8/§10.12.1/附录 C 同步。本地单测、全量 Go 测试、回放 18/18、架构检查通过；203 部署 api（回滚镜像 `aiops-api:rollback-20261226_1903`，`/version=e84b47a`、`/readyz=ready`、migration `0130/0130`、web 200、常驻开关保留）。203 实测：无上下文问「bi-prd-mysql CPU 怎么了」自动执行 `resource.analyze` + 自由提问指标取证（13 点 CPU/内存）并给出 10.11s 正常回答；问「aurora-test 的 CPU 怎么了」命中 10 个候选，仅列前 5 个并请用户确认、未自动取证（`resource.analyze skipped/ambiguous_resource_name`）；问「4 个 MySQL 从库 CPU 怎么样」返回 `resource_class_requires_name` 反问主库/业务组 | 步骤 11 仍需按 15 次正式验收；资源类别反问后模型仍可能自行调用 resources.list 列候选（未自动选实例） |
| 2026-12-26 | 步骤 7 统一分析窗口 | 本机 + 203 / `233f9a5` / glm5.3 | 新增 `chat_analysis_window.go` 统一计算窗口（问题时间 > 页面 from/to > time_range > 告警 > 默认 1h；按 `app.timezone` 解析今天早上/昨天下午/昨晚/最近 N 小时天/日期时段/时间段，截断未来与 30 天上限）；上下文新增 `from/to/namespace/metric`，`diagnosisSubjectChanged` 纳入 from/to；自由提问指标/日志/链路、告警指标与伴随证据统一用窗口，指标粒度随窗口调整；logs.search / traces.search / topology.get / changes.list 支持 from/to 且与 minutes/days 互斥；工具结果写入 `from/to/time_label/time_source/timezone`，变更单补充 `*_local` 北京时间字段（修复 Q4 Unix 换算）、告警事实时区回退 `app.timezone`（修复 Q1 GMT+0）。本地单测、全量 Go 测试、回放 18/18、架构检查、前端构建与 aiContext 测试通过；203 部署 api+web（回滚镜像 `rollback-20261226_1822`，`/version=233f9a5`、`/readyz=ready`、migration `0130/0130`、web 200、常驻开关保留）。203 实测：Q2 回答写明「分析时段：12-26 06:00–12:00（北京时间）」，审计 `metrics.query` from=1798236000/to=1798257600（06:00–12:00，73 点，period=300）；Q4 返回 v2.0.0 完成时间 2026-12-17 11:10:17；Q1 告警事实显示「首次发生 2026-12-26 13:42（GMT+8）」 | 步骤 11 仍需按 15 次正式验收；Q3/Q7 旧超时在步骤 6 已串行复测正常 |
| 2026-12-26 | 步骤 6 203 验收 | 203 / `8e4cab0` / glm5.3 | 仅重建部署 api（回滚镜像 `aiops-api:rollback-20261226_1756`，`/version=8e4cab0`、`/readyz=ready`、migration `0130/0130`、web 200、常驻开关保留）；Q6「erp-crm 昨天报了什么错」串行连问 3 次均 `status=ok`（33.89s / 38.14s / 33.24s），回答均给出已确认事实、怀疑项、缺失数据和下一步，未编造；审计 `chat_message` 三次均 `forced_final=true`、`loop_rounds=4`，步骤 6 两项完成标准勾选。超时排查：Q2/Q3/Q7 逐题串行重测均成功（111.47s / 81.7s / 28.06s，`status=ok`），此前 300s 超时未再复现，判断与并发/长推理有关 | Q6 的 free-question 首轮 `no_account` 跳过与华为云 APM 缺 `apm_business_id` 属步骤 7/8 及账号配置范围；步骤 11 仍需按 15 次正式验收 |
| 2026-12-26 | 步骤 6 强制收尾调用 | 本机，单测 + 回放 | 4 轮取数耗尽后追加一次无工具收尾调用（附收尾指令并先按 prompt 预算裁剪）；收尾成功返回基于已有证据的回答，收尾仍返回工具请求/空文本按 `agent_loop_exhausted` 降级且不执行工具、不重试；`LoopOutput.ForcedFinal` 写入校验元数据 `forced_final=true` 与 `chat_message` 审计；内部 AI 单测、mock 集成测试、回放 18/18、构建、架构检查通过 | 无（203 验收见上行）；步骤 11 统一验收 |
| 2026-12-26 | 步骤 4 改造前基线 | 203 / 2daa443 / glm5.3 | 固定 Q1-Q4、Q6、Q7 与真实对象；保存完整回答、工具调用、时间与评分（详细见 `docs/ai-landing/exam-baseline-2026-12-26.md`） | glm5.3 部分提问 300s 超时；deepseek 400 已停用；待步骤 11 复测对比 |
| 2026-12-26 | 步骤 5 工具参数声明 | 本机 + 203 / `56b4723` / glm5.3 | 参数声明与结构体逐工具一致；`metrics.query` 支持 `resource_id` 推导、越权拒绝与非法 JSON 返回 `invalid_argument`，并修正 `resource_id` 身份隔离（不回退告警/页面）与告警时段推导；回放 18/18；部署 203 后 `/version=56b4723`、`/readyz=ready`、migration `0130/0130`、web 200、常驻开关保留；问“查一下 bi-prd-mysql 的 CPU 使用率，最近 1 小时”返回 `status=ok`，`metrics.query` 为 `status=ok`（无 `no_account`） | 无 |
| 2026-12-25 | 步骤 1 调整 | — | 12-24 故障数据已无法取得，改用新故障或演练验收 | 需确认测试环境是否有 RDS MySQL |
| 2026-12-24 | 差距核查 | 本机，静态核对 + 4 个临时单测 | 复现步骤 5、6、7 的问题 | 未在 203 用真实模型复测 |

## 7. 旧编号对照

2026-12-24 版本用过 M 编号，已停用：

| 旧编号 | 新步骤 | 旧编号 | 新步骤 |
| --- | --- | --- | --- |
| M0-1～M0-4 | 1～4 | M3-1、M3-4 | 12 |
| M1-1～M1-6 | 5～10 | M3-2 | 14 |
| M2-1～M2-5 | 15～18、21 | M3-3 | 13 |
| M3-5、M3-6 | 19、20 | M4-1～M4-5 | 26～28 |
| M5-1～M5-4 | 29～31 | M6-1～M6-6 | 22～25 |
| M6-7～M6-10 | 32～34 | | |
