# migrations 模块说明（粤语版）

## 呢个目录做咩

`migrations` 系数据库结构嘅「装修图纸」。代码需要边啲表、边啲字段、边啲索引，都用 SQL 记录低。新环境启动时，可以按图纸自动装修数据库。

## 自研 runner 执行模式

生产 / 预发环境必须由 DBA 或发布流水线在部署 API 前显式执行本仓库自研 runner（`cmd/migrate` 二进制或 `go run ./cmd/migrate -config <path>`）。`AIOPS_DATABASE__AUTO_MIGRATE=false` 时 API 启动不会自动跑 SQL，只读取迁移状态供 `/readyz` 判断。

当前 `*.up.sql` 迁移顺序如下，runner 会按版本号自动执行并维护 `schema_migrations` 账本：

```text
0001_init_identity.up.sql
0002_seed_admin_permissions.up.sql
0003_external_identity.up.sql
0004_user_provisioning_permissions.up.sql
0005_user_role_source.up.sql
0006_auth_audit.up.sql
0007_init_alert.up.sql
0008_init_asset.up.sql
0009_init_audit.up.sql
0010_ai_analyze_permission.up.sql
0011_init_execution.up.sql
0012_init_runbook.up.sql
0013_dashboard_permission.up.sql
0014_init_asset_match_rule.up.sql
0015_identity_access_control_management.up.sql
0016_seed_default_admin_user.up.sql
0017_repair_default_admin_superset.up.sql
0018_init_integration.up.sql
0019_init_observability.up.sql
0020_init_inspection.up.sql
0022_init_execution_agent.up.sql
0023_asset_cloud_sync.up.sql
0024_integration_account_extra_config.up.sql
0025_asset_resource_labels.up.sql
0026_asset_cloud_sync_region_key.up.sql
0027_asset_sync_batch_message_text.up.sql
0028_asset_sync_batch_running_mutex.up.sql
0029_huawei_legacy_accounts_native_sync_mode.up.sql
0030_asset_sync_batch_fencing_token.up.sql
0031_asset_sync_batch_summary.up.sql
0032_cleanup_legacy_cloud_application_ids.up.sql
0033_asset_sync_batch_triggered_by.up.sql
0034_huawei_ces_vpc_subtype_split.up.sql
0035_cloud_application_id_rune_truncation.up.sql
0036_cloud_application_name_include_account.up.sql
0037_fix_huawei_ces_application_ids.up.sql
0038_cloud_application_name_normalize.up.sql
0039_cleanup_orphaned_application_refs.up.sql
0040_application_ref_integrity_view.up.sql
0041_legacy_app_id_convergence_guard.up.sql
0042_backfill_orphaned_app_refs_and_guard.up.sql
0043_fix_orphaned_alert_app_refs.up.sql
0044_lock_default_admin_account.up.sql
0045_inspection_policy_deleted_scope_cleanup.up.sql
0046_alert_source_pull.up.sql
0047_alert_source_pull_state.up.sql
0048_ai_provider.up.sql
0049_ai_session.up.sql
0050_ai_session_message_idempotency.up.sql
0051_ai_memory_case.up.sql
0052_ai_knowledge_item.up.sql
0053_ai_session_share.up.sql
0054_ai_memory_manage_permission.up.sql
0055_ai_alert_rules_tool_permission.up.sql
0056_ai_discovery_tools_permission.up.sql
0057_ai_provider_reasoning_effort.up.sql
0058_asset_resource_relation.up.sql
0059_ai_chat_image_input.up.sql
0060_obs_evidence_snapshot.up.sql
0061_postgres_history_tool.up.sql
0062_ai_rule_health_tool_permission.up.sql
0063_ai_rds_backup_tool_permission.up.sql
0064_ai_provider_context_window.up.sql
0065_ai_provider_max_output_tokens.up.sql
```

说明：

- `*.up.sql` 是真实建表、建索引、种子数据和权限数据。
- `schema_migrations` 是 `/readyz` 判断数据库是否追平当前版本的账本，由自研 runner 维护；如果业务 SQL 已执行但账本没写，应用会认为 migration pending。
- 开发 / 测试阶段可以按版本顺序重复跑同一批迁移脚本，但每条 `*.up.sql` 都必须做到幂等或顺序重跑安全。注意 `0032_cleanup_legacy_cloud_application_ids.up.sql` 是破坏性清理脚本（删除旧格式应用及关联数据），不是数据搬迁；该迁移从未在任何共享环境执行过，当前精确匹配版本为开发期最终版，所有数据库须从零重建，不得基于曾执行过旧版 0032 的数据库升级；后续修复走 `0037_fix_huawei_ces_application_ids.up.sql` 及后续版本。
- 禁止在生产或预发环境手工 `psql -f migrations/*.up.sql`、手工执行 `manual_schema_migrations.sql`，或手工写入 / 修改 `schema_migrations`。
- `*.down.sql` 只作为人工回滚参考，不由应用自动执行。
- `0016_seed_default_admin_user.up.sql` 是 DBA 初始化入口账号兜底：创建/重置 `admin/admin123`，并把 `admin` 角色绑定到当前全部权限、数据范围和 AI 工具权限。只执行 `0001/0002` 不算完整初始化。
- 当前仓库未包含 `0021` 文件；runner 会按实际文件名顺序执行到 `0065`，唔好自己补一条空账本记录。
- `0049_ai_session.up.sql` 创建 AI 运维助手会话/消息表并种子 `app:ai:chat`、`app:ai:chat:feedback` 权限（绑定 `admin`）；AI 助手页依赖该迁移。
- `0058_asset_resource_relation.up.sql` 创建 CMDB 手工资源关系表，复用 `app:assets:read/write`；拓扑页与关系 API 依赖该迁移。
- `0059_ai_chat_image_input.up.sql` 新增 `ai_session_message.images_json`（用户消息附图）与 `ai_provider.vision_enabled`（视觉模型开关，默认 false）；AI 助手图片输入依赖该迁移，契约见 `ops/ai-contract.md` §10.20。
- `0060_obs_evidence_snapshot.up.sql` 扩展 `obs_evidence_ref`：新增 CES 定稿 `payload`、SHA-256、查询参数、资源与业务窗口、采集时间、状态、schema version 及截断元数据；历史行保持 summary-only，`payload` 不伪造为空对象。
- `0061_postgres_history_tool.up.sql` 种子 `postgres.activity.query`（read_only）并绑定 admin，用于 RDS for PostgreSQL 历史会话、等待事件和 Top SQL 只读诊断。
- `0062_ai_rule_health_tool_permission.up.sql` 种子 `alert.rules.health`（read_only）并绑定 admin，用于按规则批量取历史曲线做阈值体检；无表结构变更。
- `0063_ai_rds_backup_tool_permission.up.sql` 种子 `rds.backup.query`（read_only）并绑定 admin，用于 RDS 备份策略窗口与最近备份记录只读查询；无表结构变更。
- `0064_ai_provider_context_window.up.sql` / `0065_ai_provider_max_output_tokens.up.sql` 为 `ai_provider` 新增 `context_window_tokens` 与 `max_output_tokens`（默认 0=未配置，回退全局预算）；AI 对话/分析的 Prompt 输入裁剪与输出上限依赖这两个字段，契约见 `ops/ai-contract.md` §10.22。
- Integration、Observability、Inspection 同 Execution Agent 点样串到主链路，睇 `docs/AI运维平台整体流程与调用关系.md`。

执行命令：

```bash
# 生产 / 预发推荐使用已构建的自研 runner 二进制
./migrate -config /path/to/config.yaml

# 源码方式等价执行
go run ./cmd/migrate -config /path/to/config.yaml

# 本地联调也可使用 Makefile 封装
make migrate
make migrate-up
```

执行后检查：

```sql
SELECT version, name, applied_at
FROM public.schema_migrations
ORDER BY version;
```

## 调用关系

```text
make migrate / go run ./cmd/migrate
  -> bootstrap.Migrate
  -> database.RunMigrations(ctx, db, MigrateOptions{Dir})
  -> 读取 migrations/*.up.sql
  -> 写入 schema_migrations
  -> PostgreSQL 建表/建索引
```

**仅当 `database.auto_migrate=true` 时**，`bootstrap.Init`（`cmd/api` 启动路径）才会在连接 PostgreSQL 后调用同一 `RunMigrations`。
默认值为 `false`：生产 / 预发由 DBA 或发布流水线显式执行自研 runner；本地联调可使用 `make migrate` / `make migrate-up` 显式建表，避免 API 启动时隐式迁移。

受控 dev/test 可临时开启 `auto_migrate`（例如叠加 `deployments/docker-compose.dev.yml`），与 `make migrate` **二选一**。

平台禁止与 golang-migrate 混用，详见 `ops/migration-contract.md`。

回滚文件：

```text
*.down.sql
  -> 描述点样撤销对应 up migration
```

## 入参

| 入参 | 说明 |
| --- | --- |
| migration 目录 | SQL 文件所在目录 |
| `*.up.sql` | 正向迁移，例如建表 |
| `*.down.sql` | 反向迁移，例如删表 |
| PostgreSQL 连接 | 执行 SQL 嘅目标数据库 |

## 出参

| 输出 | 说明 |
| --- | --- |
| 数据库表结构 | 例如 `iam_*`、`alert_*`、`asset_*`、`exec_*`、`integration_*`、`obs_evidence_ref`、`inspection_*`、`schema_migrations` |
| migration 版本记录 | 防止同一条 SQL 重复执行 |
| error | SQL 错、权限不足、连接断开等 |

## 通俗比喻

数据库 migration 就似装修施工记录：今日装咗门，听日铺咗地板，每一步都有编号。以后换地方开分店，只要照住记录施工，就可以装修出同一间铺。
- `0066_obs_evidence_link`：证据-主体关联表（P0-3，design §5.1）
- `0067_ai_evidence_collect_job`：告警触发证据采集作业表（P1-2，design §6.3）
- `0068_evidence_retention_output`：证据 payload 清理元数据与 `ai_analysis_output` 分析输出独立留存（P1-3）
- `0069_asset_application_observability_service_names`：应用观测 `service.name` 别名，供 AI 应用日志依赖+别名解析
- `0070_asset_dependency_candidate`：服务-数据库依赖候选表（Slice 3）
- `0071_asset_service_identity_candidate`：服务身份候选表（Slice 4）
- `0072_service_identity_ai_automation`：服务身份 AI 自动判定批次表（Slice 5）
- `0073_asset_trust_verification`：资产可信度分层（`verified`/未验证别名层/应用 `origin`/候选验证快照）
- `0074_asset_trust_level`：CMDB 可信度分级（adr-cmdb-trust-provenance 决策 2）：关系 `trust_level/evidence_refs/decided_by/automation_batch_id/verified_at`，资源 `trust_level`；存量 AI 自动边回溯回填 `origin=ai_auto`+T2，云同步边/资源 T3
- `0075_inspection_recommendation_execution_loop`：巡检建议-执行闭环（recommendation.task_id/execution_status/execution_finished_at）
- `0076_runbook_step_command_spec`：Runbook 步骤命令规格/介体选择器（command_spec_id/medium_selector）
- `0077_init_notification`：通知模块三表（channel/template/message）+ notifications 权限种子（0021 为永久跳过版本号，不得补写）
- `0078_inspection_policy_notify`：巡检策略建议通知绑定三字段（notify_enabled/channel/template）
- `0079_audit_operation_hash_chain`：审计哈希链（chain_seq/prev_hash/entry_hash）+ `app:audits:verify` 种子；存量行由 `cmd/audit-verify -backfill` 补链
- `0080_knowledge_base`：知识库文档与不可变版本快照两表 + knowledge 三权限种子
- `0081_ticket_module`：工单模块四表（ticket/participant/comment/link）+ tickets 三权限种子
- `0082_incident_module`：事件管理三表（incident/event/link）+ incidents 三权限种子
- `0083_approval_engine`：审批引擎两表（request/step）+ approvals 三权限种子
- `0084_change_module`：变更管理两表（change_request/change_event）+ changes 两权限种子
- `0085_change_release_steps`：变更发布步骤编排表（change_release_step）
- `0086_change_ai_risk`：变更 AI 风险分析字段（ai_risk_analysis/ai_risk_analyzed_at）
- `0087_todo_center`：待办中心 `app:todos:read` 权限种子（无表结构变更）
- `0088_knowledge_enhancement`：知识库分类表 kb_category + 文档 category/有效性反馈计数（W8a）
- `0089_resolution_negative_sample`：解析负样本统计表（W9a）
- `0090_resource_private_ip`：资产私网 IP 一等字段 + 存量 labels 回填 + 非空部分索引（W9c-1）
- `0091_root_cause_confirmation`：AI 根因人工确认表（W10c）
- `0092_ticket_attachment`：工单附件元数据表（X4，文件本体本地磁盘）
- `0093_execution_rollback_phase`：执行回滚编排（批次 8）：exec_step.phase 区分 forward/rollback，回滚步骤逆序物化追加进同一任务
- `0094_medium_integration_account`：cloud_run_command 介体 integration 账号绑定（批次 9，平台直连 worker 经账号解 AK/SK 调华为 COC）
- `0095_agent_token_rotation`：Agent Token TTL+主动轮换+吊销列表（批次 10，exec_agent_token 表，旧 token_hash 仅作回滚安全网）
- `0096_cross_medium_dag`：跨介体 DAG 编排（批次 13）：exec_step.medium_id 步骤级介体绑定 + 任务级跨介体依赖
- `0097_runbook_step_depends_on`：Runbook 模板级步骤依赖声明（批次 13，元素为同模板内 step_order，展开时重映射为物化步骤 ID）
- `0098_ai_memory_embedding`：AI 记忆 pgvector 向量列（批次 14A，可选路径——pgvector 扩展不可用时迁移降级不阻塞）
- `0099_asset_pod_ip_version`：Pod IP 时间版本清单（证据完备性 P1-2，CCE Kubernetes API 观测缓存，按 pod_ip+时间命中工作负载）
- `0100_asset_service_workload_binding`：service.name ↔ 工作负载机器观测绑定（证据完备性 P1-3，SigNoz k8sattributes 资源属性观测缓存，与人工别名分开存放，按工作负载反查服务名）
- `0101_ai_diagnostic_tools_permission`：证据完备性 P1-5 定点补查六工具权限种子（postgres.session.lifecycle/postgres.db_log.query/workload.resolve/trace.query/logs.query/changes.query，全部 read_only 仅绑 admin）
- `0102_ai_p16_tools_permission`：证据完备性 P1-6 两工具权限种子（app.metrics.query/rds.parameters.query，read_only 仅绑 admin）
- `0103_asset_db_account_attribution`：数据库账号归属登记表（证据完备性 P1-7）：candidate/confirmed/rejected 状态机 + is_shared + 核实痕迹；共现 upsert 不回写人工状态；无权限种子（复用 assets read/write）
- `0104_ai_gap_probe_result`：证据缺口周期探测结果表（证据完备性 P2-1）：(probe_type, target_key) upsert 保界，status ok/gap/unknown/error 四态（探测失败如实记 error）；权限种子 `app:ai:evidence-gaps:read` 仅绑 admin
- `0105_asset_db_direct_credential`：数据库只读直连凭据登记表（证据完备性 P2-2）：(integration_account_id, instance_id) 唯一 upsert 幂等；口令 AES-GCM 加密（Integration CredentialVault 密钥环），API 只回 has_credential 不回掩码；last_collected_at 兼作每实例频率闸门
- `0106`–`0110`：AI provider 探测结果/MFA/AI 只读工具权限种子（详见 `ops/migration-contract.md`）
- `0111_dimension_context_fields`：全局维度上下文字段（批次 L4c）：`asset_application.business_line/cluster`、`change_request` 三维度快照，存量回填 `unknown`
- `0112_execution_approval_id`：高风险审批门禁（批次 L5c）：`exec_task.approval_id`
- `0113_execution_step_retry_continue_on_fail`：失败容忍与手动重试（批次 L5d）：`runbook_step/exec_step.continue_on_fail`、`exec_step.attempt`、`exec_log_stream.attempt`
- `0114_execution_step_condition`：条件表达式（批次 L5e）：`runbook_step/exec_step.condition_expr`（JSONB，列名避开 SQL 关键字 CONDITION）；`skipped` 步骤状态无约束迁移
- `0115_execution_max_parallel`：任务级并发度上限（批次 L5f）：`runbook_template/exec_task.max_parallel`（0=不限）
- `0116_ai_runbooks_list_permission`：AI Runbook 目录只读工具权限种子（批次 L5h）：`runbooks.list` read_only 仅绑 admin，无表结构变更
- `0117_asset_db_direct_credential_id_width`：数据库只读直连凭据业务 ID 列宽修复：`asset_db_direct_credential.credential_id` 放宽到 `VARCHAR(64)`，匹配应用层 `dbcred-<uuid>` 生成格式
- `0118_repair_admin_superset`：内置 admin 授权超集修复：当前全部权限、数据范围、AI 工具权限幂等补齐绑定；只修授权漂移，不解锁/重置用户，不修改非 admin 角色
- `0119`–`0130`：AI 拓扑编织、巡检建议关联、资源证据与 AI 工具权限种子等增量（详见 `ops/migration-contract.md`）
- `0131_change_release_event`：发版事件表 + 工作负载状态表 + 采集租约/新鲜度表（操作契约 `ops/change-contract.md` §7，无新权限种子）
- `0132_change_release_observation`：发版观测快照表（工作负载/Pod 健康、K8s 事件、脱敏容器日志、SWR 镜像 tag 元数据；操作契约 `ops/change-contract.md` §7.2，无新权限种子）

完整版本表与语义以 `ops/migration-contract.md` 为准。
