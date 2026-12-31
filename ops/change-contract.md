# 变更与发布管理契约

> 模块：`internal/change`（批次 W4b 落地）。变更单是发布动作的统一治理对象：审批、计划、回滚、验证、报告全生命周期留痕。

## 1. 核心语义

- 状态机：

```text
draft -> pending_approval -> approved -> scheduled -> releasing -> verifying -> done
                                        |             |             |
                                        v             v             v
                                     cancelled     rolled_back   rolled_back
```

- `pending_approval -> draft`（审批拒绝/撤回打回，可修改后重新提交）。
- `done / rolled_back / cancelled` 均终态。
- 审批中的变更**冻结**：编辑与手动流转均拒绝（`FAILED_PRECONDITION`）；状态推进只能由审批 listener 完成。
- `releasing/verifying` 不可直接 cancel——必须先回滚（进行中的变更不能凭空消失）。
- 提交审批前置条件：`release_plan` 与 `rollback_plan` 均非空。
- 变更类型：`normal/standard/emergency`；风险等级沿用 `low/medium/high/critical`。
- 错误语义（批次 Y1 起 application 翻译层）：变更不存在 `NOT_FOUND`(404)、非法类型/风险等级 `INVALID_ARGUMENT`(400)、非法状态流转 `FAILED_PRECONDITION`(412)；此前未翻译路径一律 500 的缺陷已修复。

## 2. 权限

| 权限码 | 用途 |
| --- | --- |
| `app:changes:read` | 列表/详情/时间线 |
| `app:changes:write` | 创建/编辑/提交审批/生命周期流转/变更报告 |

审批决定本身走 `app:approvals:approve`（审批引擎契约）。

## 3. 接口

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| GET | `/api/changes` | 分页列表：`status/change_type/risk_level/application_id/keyword/mine=true/business_line/environment/cluster`（后三者为全局维度快照精确匹配，migration 0111） |
| POST | `/api/changes` | 创建变更（draft） |
| GET | `/api/changes/{change_id}` | 详情（含 timeline 事件流） |
| PUT | `/api/changes/{change_id}` | 编辑（仅 draft） |
| POST | `/api/changes/{change_id}/submit-approval` | 提交审批：`{approver_ids?}`，状态进 pending_approval 并绑定 approval_id |
| POST | `/api/changes/{change_id}/transition` | 生命周期流转：`{status, message?}` |
| POST | `/api/changes/{change_id}/report` | 写入变更报告（done/rolled_back 后） |
| POST | `/api/changes/{change_id}/analyze-risk` | AI 风险分析（批次 W4e）：结构化输入单发，结论存 `ai_risk_analysis` |

`scheduled_at` 使用 RFC3339 格式。`resource_ids` 为逗号分隔业务 ID 列表（v1 简建模）。

维度快照字段（`business_line/environment/cluster`，adr-global-context-switcher 决策 1.2）：

- 创建/编辑时从 `application_id` 关联应用**拷贝快照**，不接受请求体手工指定；snapshot 语义——应用后续改维度不回溯历史变更单。
- 无应用可解析或应用自身该维度为空时落哨兵值 `unknown`（存储值永不为空串——空串在任何筛选下不可见等于静默消失）；`unknown` 与真实值同等参与精确匹配，不伪造归属。
- 维度解析的系统级错误使写入失败而非静默写 `unknown`（防腐蚀筛选语义）。

## 3.1 发布步骤编排（批次 W4c）

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| PUT | `/api/changes/{change_id}/steps` | 整体替换步骤定义：`{steps: [{name, batch_label?, pause_before?, runbook_template_id?, target_type?, target_id?, target_name?}]}`；仅 draft/approved/scheduled 可定义 |
| POST | `/api/changes/{change_id}/steps/{step_no}/complete` | 完成当前 active 步骤并推进下一步 |
| POST | `/api/changes/{change_id}/steps/{step_no}/resume` | 人工恢复 pause_before 暂停的步骤（前置步骤必须全部完成，禁止跳步） |

编排语义：

- 进入 `releasing` 时第一步自动激活（pause_before 首步除外，需人工 resume）。
- 携带 `runbook_template_id` 的步骤激活即生成 Execution 任务（`source_type=change`，风险等级继承变更——high/critical 在执行侧强制 `pending_confirm`，执行闭环不被编排绕过）。
- `pause_before` 步骤不会自动激活——灰度观察语义：人工确认前一批次无恙后 resume。
- 进入 `verifying` 的前置条件：存在步骤时须全部 done/skipped。
- 步骤完成/恢复均写事件时间线与审计。

## 4. 审批衔接

- `submit-approval` 经审批引擎创建审批单（object_type=change），审批链长度由风险等级决定。
- 审批终态回推：approved -> `approved`；rejected/cancelled -> `draft`。
- 陈旧事件防护：仅当变更处于 `pending_approval` 且审批单 ID 匹配时才回推。

## 5. 数据模型

表 `change_request` / `change_event`（迁移 0084）。对外只暴露业务 ID `change_id`；timeline 为变更自身事件流（created/submit_approval/approved/scheduled/.../done/rolled_back）。

## 6. AI 风险分析（批次 W4e）

- 输入证据（结构化、可查证，缺失维度如实标注"无数据"，不臆造依赖拓扑/负载指标）：
  - 变更事实：类型/申报风险/应用/版本/关联资源/发布计划/回滚方案/验证清单
  - 同应用历史变更：总数/回滚次数/回滚率（变更模块自有的真实数据）
  - 应用当前活跃告警数（new/acknowledged/processing；平台无 firing 状态，firing 是接入侧概念）
- 模型：类型 b 结构化单发（与工单摘要同一先例，不经用户工具权限网关）。
- 结论存于 `ai_risk_analysis` + `ai_risk_analyzed_at`，写 `risk_analyzed` 事件与审计。
- 可用时机：draft/pending_approval（审批决策前的风险参考）。

## 7. 发版事件接入（步骤 12.2，migration 0131）

- 目的：自动记录"谁在什么时间发了什么版本"，供 AI 排障对齐时间线。
- 与变更单的区别：变更单管审批和流程；发版事件只记录事实，不需要审批，可用 `change_id` 关联。
- 为什么不用变更单补录：`finished_at` 由状态流转写入，不能填写过去的时间；`draft` 又不会被当作诊断证据。
- 数据来源：
  - CCE 工作负载实际更换镜像（第一来源，平台只读采集自动生成；CodeArts 流水线补操作人/提交号留待步骤 12.3）；手工补录用于不在 CCE 上的服务。
  - 自动采集每 2 分钟一轮，配置 `change.release_events_enabled` 默认关闭；多实例只应单实例启用，采集以 `change_release_sync_lease`（`source_id=cce_release_events`）租约防重。与 Pod IP 清单共享同一轮 CCE 集群只读快照（缓存 TTL 90s，避免重复请求触发 429）。
  - 判定：Deployment 换镜像=release（时间取新 ReplicaSet 创建时间）；活跃 revision 切回更旧版本=rollback（时间取发现切换时刻，不取旧 RS 创建时间）；镜像未变但生成新 RS，`kubectl.kubernetes.io/restartedAt` 变化=restart，否则=config；仅扩缩容不发事件；固定标签以运行镜像摘要变化识别 release；首次接入用保留的历史 ReplicaSet 依 revision 回补（时间取 RS 创建时间、终态 success）；StatefulSet/DaemonSet 每轮对比保存的镜像/摘要，变化按观测时刻记 release、无历史回补。状态 running→success（新副本全部就绪写 `finished_at`）/failed（失败 condition），只前进不可回退。
  - 单集群读取失败保留上一轮状态与事件；所有目标成功才推进最近成功时间；超过 10 分钟未成功更新（或从未成功）页面/AI 必须提示数据可能不完整，不能表述为“没有发版”。
  - 自动登记：观测到的工作负载在所属账号的云应用（`cloud-<provider>-<account>`）下幂等 upsert `asset_resource`：`resource_type=service`、`name=工作负载名`、`namespace`、`source=cce_observation`、`cloud_resource_type=cce_workload`、`labels={cluster_id,cluster_resource_id,namespace,workload_kind,workload_name}`、`verified=true`、`verification_source=cce_kube_api`、`trust_level=T3`；不猜测业务应用与环境（环境留空或由人工补录填写）。
- 接口：

| 方法 | 路径 | 权限 | 说明 |
| --- | --- | --- | --- |
| GET | `/api/changes/release-events` | `app:changes:read` | 分页查询：`service_name/environment/cluster_id/namespace/workload_kind/workload_name/application_id/kind/status/origin/started_from/started_to`（时间为 RFC3339，按 `started_at` 过滤）；返回 `items/total/page/page_size` + `last_success_at` + `stale`（>10 分钟或从未成功） |
| POST | `/api/changes/release-events` | `app:changes:write` | 手工补录：`service_name`/`started_at` 必填（RFC3339，支持过去时间），可选 `external_id/application_id/environment/cluster_id/namespace/workload_kind/workload_name/images_before/images_after/kind/started_at/finished_at/status/operator_name/commit_id/change_url/change_id`；`source_id=manual`、`origin=manual`；默认 `kind=release`、`status=success`、`operator_name=当前用户显示名`；写审计 action `create_release_event`；`external_id` 重复返回 `ALREADY_EXISTS`（409） |

- 对象与幂等：`change_release_event` 字段包含 `event_id`（业务唯一）、`source_id+external_id` 联合唯一、应用/服务/环境/集群/命名空间/工作负载、`images_before/images_after`、`kind`、`started_at/finished_at`、`status`、操作人/提交/变更单关联与 `origin`；状态只前进；采集事件按 `source_id+external_id` 幂等，重复采集不产生第二条。
- 数据范围：与变更单静态 RBAC 口径一致（`AuthorizeStatic`，无对象级数据范围；步骤 13 起 AI 侧 `recent_changes` / `changes.list` 按用户数据范围逐条过滤，见 `ops/ai-contract.md` §10.26 / §10.12.1）；后续若引入 owner 元数据再扩展。
- 边界：不接收代码内容、环境变量、Secret/ConfigMap 和密钥；AI 不能触发发版或回滚；不把发版事件自动变成变更单；不依赖流水线判断是否已发版。

### 7.1 CodeArts 补全操作人/提交号/详情链接（步骤 12.3）

- 目的：在步骤 12.2 已识别的 CCE 发版事件上补 `operator_name`、`commit_id`、`change_url`；不改变 CCE 给出的时间、版本、状态、镜像，不新建发版事件（流水线有记录但 CCE 无变化时不生成事件）。
- 数据源：CodeArts Pipeline 只读接口 `ListPipelines`（按项目 + 可选分组 + 服务名模糊查流水线）+ `ListPipelineRuns`（按流水线查窗口内运行记录）。客户端位于 `internal/observability/infrastructure/provider/huawei/codearts_pipeline_client.go`，端点 `codearts.{region}.myhuaweicloud.com`，只读 GET/POST 查询；**不保存**提交说明（build_params.message）、代码仓地址（git_url）与构建参数。
- 权限：在 CodeArts 项目「设置 → 成员管理」授予只读账号「浏览者」角色（IAM 不配置）；凭据复用首个启用华为云 ak_sk 账号。
- 匹配规则：
  1. 流水线产物镜像标签（`ImageTags`）与发版事件 `images_after` 的镜像标签一致 → 合并（不受名称与时间限制）；当前接口未稳定返回产物镜像标签时该通道为空。
  2. 拿不到镜像标签时：流水线名与服务名/工作负载名**完全一致**，且流水线结束时间（缺失取开始时间）与 CCE 发版开始时间相差 ≤10 分钟 → 合并。
  3. 命中多条 → 不合并；候选 0 条 → 跳过。
- 写入：`ReleaseEventRepository.UpdateEnrichment` 只填空白字段（已有值不覆盖），只更新 `updated_at`，由 Go 程序维护；每轮写日志（不逐条审计）。
- 配置（`change.*`，默认关闭）：`release_events_codearts_enabled`、`release_events_codearts_interval_seconds`（默认 300）、`codearts_project_id`、`codearts_region`（空取账号首个 region）、`codearts_group_path_id`（可选；测试流水线分组）。
- 边界：仅补 `operator_name/commit_id/change_url` 三字段；不保存提交说明/仓库地址/构建参数；流水线接口失败只记日志，下轮重试，不阻断 CCE 发版采集；真实 live 需用户提供 CodeArts 项目 ID 与浏览者权限后开启验证。

### 7.2 发版观测快照与发布链路诊断（migration 0132）

- 目的：让"发版后为什么起不来"可被纯 aiops 链路自动定位。此前只落库发版事件和工作负载镜像/状态，查不到 Pod CrashLoop、exitCode、容器日志、K8s Warning 事件与镜像 tag 元数据；本功能在发版事件发生后自动补齐并持久化这些事实。
- 触发时机：复用发版事件采集的同一轮 CCE 集群快照（`change.release_events_enabled` 门控，不新增 worker）；只处理 `started_at` 在近 30 分钟内的发版事件（避免首次历史回补触发大量外部调用）。每集群每轮最多写 20 条观测、最多对 5 个事件做外部补采。
- 写入内容（`change_release_observation`，每个 `event_id` 唯一，JSONB 字段）：
  - `summary`：工作负载 `desired/ready/updated/unavailable/failed_reason/conditions` 与 Pod 健康（`phase/ready/restart_count/containers[].waiting_reason/terminated/last_terminated.exit_code,reason,message`）；
  - `health_status`：确定性判定 `healthy/degraded/failed/unknown`（`CrashLoopBackOff`、未就绪且非零退出码、`Failed` 阶段或工作负载失败 condition 判 `failed`；副本未齐/重启/等待判 `degraded`；全部就绪且无异常判 `healthy`）；
  - `events`：命名空间 K8s 事件中归属该工作负载（工作负载对象自身、其 Pod、`<工作负载名>-` 前缀的 ReplicaSet）的截断首行事件（Warning 优先、上限 30）；
  - `logs`：异常 Pod 优先（最多 2 Pod × 2 容器），读取当前与 previous 日志（最多 8 次请求），provider 侧已脱敏（password/token/secret/api_key/Authorization/Bearer/URL 凭据）并保留尾部 ≤16KB；
  - `images`：`images_after` 中 SWR 镜像的只读 tag 元数据（digest/size/created/updated）；`updated` 比 `created` 晚超过 10 分钟标记 `tag_overwritten=true`（启发式）；非 SWR/无 tag 记录原因不阻断；
  - `events_status/logs_status/images_status`：`ok/error/unavailable/skipped/no_source` 等采集状态，失败下一轮重试，不阻断发版事件主链。
- 观测补采为只读：CCE 只发 GET（`ListNamespaceEvents`、`ListPodLogs`），SWR 只调 `ListRepositoryTags`；不读取 Secret/ConfigMap/环境变量，不下载镜像。
- 接口：`GET /api/changes/release-events/:event_id/observation`（`app:changes:read`）返回该发版事件的观测快照；无观测返回 `NOT_FOUND`(404)。
- AI 证据：`recent_changes` 发版条目附带裁剪后的 `observation` 视图；诊断事实层确定性产出"发版时间 → 工作负载/Pod 健康 → exitCode/日志末行 → K8s Warning 事件 → SWR tag 时间"事实与"时间相关线索"（不表述为已证实因果）；`k8s_workload_events` 独立证据也带 Pod 健康（含事件读取失败时仍保留 Pod 读取成功的健康摘要）。
- 边界：时钟/保留期限制不变（K8s 事件仍为短保留期）；容器日志仅保留脱敏尾部，不保存全量；SWR 镜像 config（Entrypoint/Cmd/arch）当前 API 未提供，不承诺入口校验。**203 live（2026-12-31，`b2a7151`）**：真实发版自动生成 7 条观测，健康/事件/日志状态 `ok`、`GET .../observation` 200、无 token 401、缺失 404；CCE 日志接口 `Accept: text/plain` 会被网关 406，客户端使用 `*/*`；SWR `ListRepositoryTags` 对 `codearts_test/*`/`codearts_prd/*` 返回 HTTP 404 且无错误码（待确认只读账号 SWR 权限或镜像账号归属），全部镜像查询失败时 `images_status=error` 且每轮重试，不阻断健康/事件/日志。
