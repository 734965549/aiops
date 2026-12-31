# 数据库迁移契约

本文档面向平台团队、DBA 与联调方，描述平台的数据库迁移使用方式与责任边界。

## 迁移版本体系

平台只维护一套迁移版本体系：仓库 `migrations/` 目录下的版本化 SQL，以及 `schema_migrations` 表中的已应用版本记录。

| 允许 | 禁止 |
| --- | --- |
| 生产 DBA / 发布流水线在部署 API 之前显式执行自研 runner（`cmd/migrate` 二进制或 `go run ./cmd/migrate -config <path>`） | 手工 `psql -f migrations/*.up.sql`、手工执行 `migrations/manual_schema_migrations.sql`、手工写入或修改 `schema_migrations` |
| dev/test 使用 `make migrate` / `make migrate-up` | [golang-migrate](https://github.com/golang-migrate/migrate) CLI 或库 |
| dev/test 使用 `go run ./cmd/migrate -config <path>` | 任何第三方迁移工具或另一套迁移元数据表 |
| 受控 dev/test 下 `database.auto_migrate=true`（仍调用同一 `RunMigrations` 实现） | PostgreSQL `docker-entrypoint-initdb.d` 与应用启动自动迁移混用 |
| DBA 审批、备份、窗口控制和执行结果确认 | 同一环境对同一库交替使用多种迁移版本体系 |

**禁止混用**：同一数据库实例不得交替使用 golang-migrate（或其它外部工具）、手工 `psql` 与本仓库自研 runner。`schema_migrations` 表结构、版本号语义与幂等逻辑均以本仓库 runner 为准，迁移账本只能由 runner 写入。

## 责任边界

- **生产环境**：数据库初始化和迁移必须由 **DBA** 或发布流水线在部署 API **之前**显式执行，执行入口必须是本仓库自研 runner（`cmd/migrate` 二进制或 `go run ./cmd/migrate -config <path>`）。DBA 负责审批、备份、变更窗口、目标库权限和执行结果确认；runner 负责按版本顺序执行 `migrations/*.up.sql` 并写入 `schema_migrations`。
- **应用启动**：`cmd/api` 默认不执行迁移，只连接数据库并读取迁移状态供 `/readyz` 判读。
- `database.auto_migrate=true` 仅限本地或测试环境临时便利，仍调用同一 `RunMigrations` 实现，**不得**作为生产默认策略。

## 执行顺序与 bootstrap 分工

迁移脚本**必须按版本号顺序**执行，当前依赖关系：

```text
0001_init_identity.up.sql              → 建表（iam_user、iam_role、iam_permission 等）
0002_seed_admin_permissions.up.sql     → 种子 admin 角色、基础权限、数据范围、AI 工具权限
0003_external_identity.up.sql          → iam_external_identity（外部身份绑定）
0004_user_provisioning_permissions.up.sql → 管理员用户预置 / LDAP 导入权限
0016_seed_default_admin_user.up.sql    → 种子默认本地管理员 admin/admin123，并把 admin 角色绑定为当前权限全集
0017_repair_default_admin_superset.up.sql → 修复已应用旧 0016 的环境，重新确保 admin 入口和权限全集
0018_init_integration.up.sql             → Integration 上下文：云账号/观测平台接入、凭据引用、能力声明、连通性检查
0019_init_observability.up.sql           → Observability 上下文：查询证据引用与 app:observability:read 权限
0020_init_inspection.up.sql              → Inspection 上下文：巡检策略、运行、发现、建议
0022_init_execution_agent.up.sql         → Execution Agent：执行介体、代理、Command Spec、租约、日志流
0023_asset_cloud_sync.up.sql             → Asset 上下文：云资源同步字段、同步批次、stale 标记
0024_integration_account_extra_config.up.sql → Integration：integration_account.extra_config（provider 扩展配置，如 huawei sync_mode）
0025_asset_resource_labels.up.sql          → Asset：asset_resource.labels（云同步 CES namespace/dim_name + 原生增强 label）
0026_asset_cloud_sync_region_key.up.sql    → Asset：云资源唯一键加 region，避免多区域同类型同 ID 互相覆盖
0027_asset_sync_batch_message_text.up.sql          → Asset：asset_sync_batch.message 改为 TEXT，修复应用层 2000 rune 截断与 VARCHAR(512) 不一致
0028_asset_sync_batch_running_mutex.up.sql         → Asset：asset_sync_batch.lease_expires_at + running 部分唯一索引（账号级并发互斥，修复并发批次互相标记 stale）
0029_huawei_legacy_accounts_native_sync_mode.up.sql → Integration：历史空配置华为账号回填 sync_mode=native，修复 0024 空配置被解析为 ces 的灰度策略失效
0030_asset_sync_batch_fencing_token.up.sql         → Asset：asset_sync_batch.fencing_token + running 所有权校验索引（防止租约丢失旧任务继续写入）
0031_asset_sync_batch_summary.up.sql               → Asset：asset_sync_batch.summary JSONB 结构化摘要；批次详情页不再把 message 当作半结构化协议解析
0032_cleanup_legacy_cloud_application_ids.up.sql   -> Asset：破坏性 DELETE 脚本，按 application_id = 'cloud-' || trim(account_id) 精确关联 integration_account 删除旧格式 cloud-<account_id> 应用及其关联的 asset_resource/asset_match_rule（不处理 alert_alert/inspection_policy）；覆盖 account_id 含/不含连字符的所有情况；从未在共享环境执行，当前为开发期最终版，所有数据库须从零重建
0033_asset_sync_batch_triggered_by.up.sql           → Asset：asset_sync_batch.triggered_by（触发用户 user_id），reap 崩溃批次时 sync_reaped 审计 actor 取该字段还原原操作者
0034_huawei_ces_vpc_subtype_split.up.sql           → Asset：按 labels->>'dim_name' 把存量 cloud_sync 'vpc' 资源回填为 eip/bandwidth/subnet/peering（CES SYS.VPC 聚合 namespace 拆子类型），未知 dim 保留 vpc；仅 source='cloud_sync' 且 namespace='SYS.VPC'
0035_cloud_application_id_rune_truncation.up.sql    → Asset：按 rune 截取与 sha1 后缀修复 cloud application_id，并同步改写相关引用
0036_cloud_application_name_include_account.up.sql  → Asset：云同步应用名称包含账号信息，避免多账号同名混淆
0037_fix_huawei_ces_application_ids.up.sql         → Asset：修复 Huawei CES legacy/new application_id 并存时的安全合并；先迁移并去重子表引用，再删除旧应用；仅 legacy 存在时安全重命名，only new 时幂等
0038_cloud_application_name_normalize.up.sql       -> Asset：把反向格式云同步应用名 <provider>-<account_id>-cloud 归一化为契约格式 <provider>-cloud-<account_id>，收敛 0036 之后由反向格式代码新建的应用；仅改 name 不改 application_id
0039_cleanup_orphaned_application_refs.up.sql      -> Asset：清理 0032 DELETE 遗留的 alert_alert/inspection_policy 孤儿引用，按 integration_account 计算 old->new 映射改写为新格式；不依赖 has_old（旧应用可能已被 0032 删除）；幂等
0040_application_ref_integrity_view.up.sql          -> Asset：创建持久视图 v_asset_app_ref_integrity，暴露 asset_resource/asset_match_rule/alert_alert/inspection_policy 中指向不存在 asset_application 的孤儿引用；不修改数据，不阻断迁移；幂等（CREATE OR REPLACE VIEW）
0041_legacy_app_id_convergence_guard.up.sql         -> Asset：legacy 应用收敛硬阻断守卫，若 asset_application 中仍存在 cloud-<account_id> 格式 legacy 应用则迁移失败终止；使用 CHECK(n=0) 约束实现，兼容自研 SQL splitter；不修改业务数据
0042_backfill_orphaned_app_refs_and_guard.up.sql     -> Asset：补建 0039 改写后仍被引用但不存在的新格式 cloud application ID 对应的 asset_application 记录（字段与 ensureCloudApplication 一致），并将 v_asset_app_ref_integrity 作为硬验收（CHECK(n=0)），补建后仍有孤儿则迁移失败；幂等（ON CONFLICT DO NOTHING）；依赖 pgcrypto digest()
0043_fix_orphaned_alert_app_refs.up.sql              -> Asset：修复 DeleteApplication 缺失跨上下文引用检查导致的孤儿告警引用（alert_alert.application_id 指向不存在的应用）；将孤儿引用置空并清理 inspection_policy.scope.application_ids 中的孤儿元素；CHECK(n=0) 硬验收确保修复后视图返回 0 行；幂等
0044_lock_default_admin_account.up.sql               -> Identity：锁定 username=admin 且 password_hash 仍为已知 admin123 哈希的默认管理员（status=locked、清空 password_hash），按用户名匹配而非固定种子 user_id，避免 0017 重置密码后旧库非种子 user_id 仍可登录；不覆盖 DBA 已设置的强密码；账号行保留不删除以维持引用完整性；dev/test 由 EnsureBootstrapUser 重新激活，生产 bootstrap 关闭则保持锁定、不可登录，须由 DBA 创建安全管理员；幂等；down 为不可逆 no-op
0045_inspection_policy_deleted_scope_cleanup.up.sql  -> Asset：回填清空已软删除 inspection_policy.scope.application_ids；重建 v_asset_app_ref_integrity 仅检查 deleted=false 策略；与 ApplicationReferenceChecker 及运行时 SoftDelete 契约一致；幂等
0046_alert_source_pull.up.sql                        -> Alert：alert_source 增加 delivery_mode/account_id/pull_config/last_sync_at/last_sync_status/sync_state；新增 alert_source_sync_lease 跨实例源级租约；存量源默认 webhook
0047_alert_source_pull_state.up.sql                  -> Alert：幂等补齐 alert_source.delivery_mode 与 sync_state（不改写已发布的 0046）；时间戳仍由 Go 维护
0048_ai_provider.up.sql                              -> AI：ai_provider（provider_id 唯一、type/base_url/model/api_key_encrypted/headers/timeout_ms/enabled）；凭据仅存 AES-GCM 密文；时间戳由 Go 维护
0049_ai_session.up.sql                               -> AI：ai_session / ai_session_message（会话与消息，session_id / message_id 业务唯一）；种子 app:ai:chat、app:ai:chat:feedback 并绑定 admin；时间戳由 Go 维护
0050_ai_session_message_idempotency.up.sql            -> AI：ai_session_message.client_message_id + (session_id, client_message_id) 部分唯一索引（空串不参与），支撑消息幂等重试；幂等补齐，不改写 0049
0051_ai_memory_case.up.sql                           -> AI：ai_memory_case（相似案例记忆，case_id 业务唯一；(user_id, source_message_id) 部分唯一索引保证反馈幂等；签名/关键词 GIN 索引支撑检索）；时间戳由 Go 维护
0052_ai_knowledge_item.up.sql                         -> AI：ai_knowledge_item（知识沉淀：item_id 业务唯一、scope/scope_ref、draft/active/disabled、hit/useful 计数）；种子 app:ai:knowledge:manage 并绑定 admin；时间戳由 Go 维护
0053_ai_session_share.up.sql                          -> AI：ai_session_share（会话只读分享：share_id 业务唯一、token_hash 唯一、status、expires_at；只存 token 哈希，无新权限种子）；时间戳由 Go 维护
0054_ai_memory_manage_permission.up.sql              -> AI：种子 app:ai:memory:manage 并绑定 admin（记忆管理：检索/手动停用启用，契约 §10.19）；无表结构变更
0055_ai_alert_rules_tool_permission.up.sql           -> AI：种子 AI 工具权限 alert.rules.list 并绑定 admin（规则体检 MVP，契约 §10.12.1）；无表结构变更
0056_ai_discovery_tools_permission.up.sql            -> AI：种子 AI 工具权限 accounts.list / resource.analyze / resources.list 并绑定 admin（上下文发现，契约 §10.12.1）；无表结构变更
0057_ai_provider_reasoning_effort.up.sql             -> AI：ai_provider 增加 reasoning_effort；空串不发送参数，应用层校验 low/high/max
0058_asset_resource_relation.up.sql                  -> Asset：asset_resource_relation（CMDB 手工资源关系）；业务 ID、两端资源、关系类型、来源、唯一索引；时间戳由 Go 维护，无外键，复用 app:assets:read/write
0059_ai_chat_image_input.up.sql                      -> AI：ai_session_message.images_json（用户消息附图 data URL 数组，JSONB 可空）；ai_provider.vision_enabled（类型 b 视觉开关，默认 false）；仅新增列，幂等
0060_obs_evidence_snapshot.up.sql                   -> Observability：obs_evidence_ref 增加 CES 定稿 payload/hash、查询参数、资源/窗口/采集时间、状态与截断元数据；历史行保持 summary-only；仅新增列与索引，幂等
0061_postgres_history_tool.up.sql                   -> AI：种子 postgres.activity.query（read_only）并绑定 admin，用于 RDS for PostgreSQL 历史会话只读诊断；无表结构变更
0062_ai_rule_health_tool_permission.up.sql          -> AI：种子 alert.rules.health（read_only）并绑定 admin，用于按规则批量取历史曲线做阈值体检（契约 §10.12.1）；无表结构变更
0063_ai_rds_backup_tool_permission.up.sql           -> AI：种子 rds.backup.query（read_only）并绑定 admin，用于 RDS 备份策略窗口/保留期与最近备份记录只读查询（契约 §10.12.1）；无表结构变更
0064_ai_provider_context_window.up.sql              -> AI：ai_provider 增加 context_window_tokens（模型上下文窗口；0=未配置，输入预算回退全局 ai.chat_prompt_token_budget）；仅新增列，幂等
0065_ai_provider_max_output_tokens.up.sql           -> AI：ai_provider 增加 max_output_tokens（单次输出上限；0=未配置用全局 ai.chat_max_output_tokens，随请求下发 max_tokens）；仅新增列，幂等
0066_obs_evidence_link.up.sql                       -> Observability：新增 obs_evidence_link 证据-主体关联表（自然键幂等、无数据库外键；P0-3，design §5.1）
0067_ai_evidence_collect_job.up.sql                 -> AI：新增 ai_evidence_collect_job 告警触发采集作业表（dedup_key 唯一幂等 + 冻结查询 + 状态机；P1-2，design §6.3）
0068_evidence_retention_output.up.sql               -> Observability/AI：证据 payload 清理元数据列 + ai_analysis_output 输出独立留存表（P1-3，design §5.7）
0069_asset_application_observability_service_names.up.sql -> Asset/AI：asset_application 增加 observability_service_names JSONB（显式观测 service.name 别名，供 CMDB 依赖+别名解析应用日志候选）
0070_asset_dependency_candidate.up.sql                 -> Asset：asset_dependency_candidate（证据驱动服务-数据库依赖候选：状态/置信度/证据引用/观测计数/确认拒绝元数据；无外键，时间戳由 Go 维护，复用 app:assets:read/write）
0071_asset_service_identity_candidate.up.sql              -> Asset：asset_service_identity_candidate（证据驱动服务身份候选：状态/证据引用/观测计数/登记忽略元数据；无外键，时间戳由 Go 维护）
0072_asset_service_identity_automation.up.sql             -> Asset/AI：asset_service_identity_automation_batch（AI 自动判定批次与回滚元数据）
0073_asset_trust_verification.up.sql                     -> Asset：资产可信度分层（resource.verified/verification_source/verified_at、application.unverified_service_names/origin、identity candidate.last_verification）
0074_asset_trust_level.up.sql                             -> Asset：CMDB 可信度分级（relation.trust_level/evidence_refs/decided_by/automation_batch_id/verified_at、resource.trust_level、存量 AI 自动边回填 ai_auto+T2）
0075_inspection_recommendation_execution_loop.up.sql    -> Inspection：巡检建议-执行闭环（recommendation.task_id/execution_status/execution_finished_at，task_id 部分索引）
0076_runbook_step_command_spec.up.sql                 -> Runbook：步骤命令规格/介体选择器（command_spec_id/medium_selector）
0077_init_notification.up.sql                         -> Notification：notification_channel/template/message 三表 + notifications 权限种子（批次 3.5）
0078_inspection_policy_notify.up.sql                  -> Inspection：inspection_policy 建议通知绑定三字段（notify_enabled/channel/template，批次 3.5d）
```

| 职责 | 0001 / 0002 / 0016 迁移 | 启动期 bootstrap（`cmd/api`） |
| --- | --- | --- |
| 表结构 | ✅ 0001 | — |
| admin 角色及权限集合 | ✅ 0002 | — |
| 默认管理员用户账号 | ✅ 0016（`admin/admin123`），0044 锁定为不可登录 | ✅ `EnsureBootstrapUser`（读 `auth.bootstrap_*` 配置；若账号被 0044 锁定，bootstrap 启用时重新激活并设为配置密码） |
| 用户与 admin 角色绑定 | ✅ 0016 | ✅ `ensureBootstrapAdminRole`（幂等写入 `iam_user_role`） |
| admin 超集授权 | ✅ 0016（绑定所有已存在权限、数据范围、AI 工具权限） | — |

**要点**：

- `0002` 只创建 `admin` 角色及其权限绑定，**不创建用户**。
- `0016` 直接 upsert 默认本地管理员 `admin/admin123` 并绑定 `admin` 角色；如果库中已存在 `admin` 用户，会将其密码重置为 `admin123` 并启用该账号。
- `0016` 会把 `admin` 角色绑定到执行到当前版本时所有已存在的 `iam_permission`、`iam_data_scope`、`iam_ai_tool_permission`，作为 DBA 初始化后的入口超集账号。
- `0017` 是兼容修复迁移：如果某个环境已经应用过早期 `0016`，runner 不会重跑 `0016`，因此必须通过 `0017` 再次补齐默认 admin 和权限全集。
- 启动期 bootstrap 仍保留，用于 dev/test 或旧数据库兼容；生产环境 bootstrap 配置必须留空。`0044` 已把 0016/0017 种入的默认 `admin/admin123` 锁定（status=locked、清空 password_hash），生产环境默认不可登录；API 对外开放前必须由受控 DBA/发布步骤创建安全管理员（参见 `docs/release-checklist.md`）。dev/test 在 bootstrap 启用时由 `EnsureBootstrapUser` 重新激活该账号为配置密码。
- 若只执行 `0001` 而未执行 `0002`，bootstrap 绑定 admin 角色时会因角色不存在而失败。
- 若未执行 `0004`，管理员无法使用域账号导入等 Admin 接口（403）。
- 各 `*.up.sql` 内部使用 `ON CONFLICT` 保证幂等，但**版本顺序不可打乱**（0002 依赖 0001 表结构，0003/0004 依赖 0001/0002）。
- 云同步应用 ID/名称收敛链 `0032 -> 0035 -> 0036 -> 0037 -> 0038 -> 0039 -> 0040 -> 0041 -> 0042 -> 0043` 必须按版本号顺序执行，DBA / 发布脚本不得只按前半段截断执行；`0032` 是破坏性 DELETE（删除旧格式应用及关联资源/规则，不处理 alert_alert/inspection_policy），`0039` 补全清理 0032 遗留的孤儿引用；`0038` 只改 `asset_application.name` 不改 `application_id`，处理的是 `0036` 之后由 `ensureCloudApplication` 代码新建的反向格式应用，必须排在 `0036`/`0037` 之后，建议放最后统一收敛名称；与 ID 类迁移 `0032`/`0035`/`0037` 互不冲突，详见 `docs/huawei-ces-sync-runbook.md` §6。`0040` 创建持久视图 `v_asset_app_ref_integrity` 供引用完整性验收（`SELECT * FROM v_asset_app_ref_integrity` 期望 0 行），不修改数据不阻断迁移；`0041` 是 legacy 应用收敛硬阻断守卫（`CHECK(n=0)` 约束），若 `asset_application` 中仍存在 `cloud-<account_id>` 格式 legacy 应用则迁移终止，不修改业务数据；若 0041 阻断需排查 0032/0037 收敛失败或代码路径仍在创建旧格式应用。`0042` 补建 `0039` 改写后仍被引用但不存在的新格式 cloud application ID 对应的 `asset_application` 记录（字段与 `ensureCloudApplication` 一致），并将 `v_asset_app_ref_integrity` 作为发布硬验收（`CHECK(n=0)` 约束）：补建后若视图仍有孤儿行（如非 cloud 格式引用、或 `integration_account` 已删除的 cloud ID），迁移终止，runner 不记录版本号；若 0042 阻断需排查是否存在非 cloud 格式孤儿引用或账号已删除但仍被引用的情况，修复后重试。`0043` 修复 `DeleteApplication` 历史上仅检查同上下文引用（asset_resource/asset_match_rule）而未检查跨上下文引用（alert_alert/inspection_policy）导致的孤儿告警引用：将 `alert_alert` 中指向不存在应用的 `application_id`/`application_name` 置空，并移除 `inspection_policy.scope.application_ids` 中的孤儿元素，修复后 `CHECK(n=0)` 确保视图返回 0 行；修复后 `DeleteApplication` 已增加 `ApplicationReferenceChecker` 跨上下文引用检查，防止新增孤儿。

## 执行命令

生产 / 预发显式迁移：

```bash
# 推荐：使用镜像内置 aiops-migrate 二进制
/app/aiops-migrate

# 等价：aiops-api -migrate（需覆盖容器 entrypoint）
/app/aiops-api -migrate

# 本地 / CI：使用已构建的自研 runner 二进制
./migrate -config /path/to/config.yaml

# 等价：源码方式执行自研 runner
go run ./cmd/migrate -config /path/to/config.yaml
```

> 禁止在生产或预发环境手工 `psql -f migrations/*.up.sql`、手工执行 `migrations/manual_schema_migrations.sql`，或手工写入 / 修改 `schema_migrations`。迁移账本必须由自研 runner 维护。

本地联调（PostgreSQL 已启动）：

```bash
# 推荐：Makefile 封装
make migrate

# 等价：直接 go run
go run ./cmd/migrate -config configs/config.yaml
```

受控 dev/test 流水线示例：

```bash
go run ./cmd/migrate -config /path/to/config.yaml
# 或先 make build 后由运维脚本在目标环境执行等价迁移步骤
```

容器化 dev 可选覆盖（仍走自研 runner，经 `bootstrap.Init` 触发）：

```bash
docker compose -f deployments/docker-compose.yml -f deployments/docker-compose.dev.yml up -d
```

上述覆盖将 `AIOPS_DATABASE__AUTO_MIGRATE=true` 注入 `api` 服务，与 `make migrate` **二选一**，避免重复执行。

## 远程 RDS / PgBouncer 兼容

部分托管 PostgreSQL（如阿里云 RDS、经 PgBouncer 代理的连接）在 **extended query / prepared statement** 模式下，单条 `Exec` 内嵌多条 SQL 会返回 `SQLSTATE 42601`（`cannot insert multiple commands into a prepared statement`）。

自研 runner 对此的处理：

- 每个 `*.up.sql` 在事务内**按语句逐条**执行（`splitSQLStatements`，该事务会话显式关闭 `PrepareStmt`，兼容 extended query 模式）；
- 语句分隔以分号为准：剔除**整行** `--` 注释，单引号字符串内的分号不拆分（支持 PostgreSQL `''` 转义）。**行尾 `--` 注释或块注释 `/* */` 内的分号不会被剔除**，会被误当作语句分隔符把一条语句切碎——迁移文件必须避免这两类写法（含分号的说明一律写成整行 `--` 注释）；
- 支持美元引用（`$$...$$`、`$tag$...$tag$`）：进入美元引用后，其中的单引号与分号不参与拆分，遇到匹配的闭合标记后恢复按分号拆分，因此 `DO $$ ... $$` / `DO $tag$ ... $tag$` 匿名块可作为单条语句执行；`0041`/`0042` 的 `CHECK(n=0)` 守卫是早期兼容纯 DML splitter 的写法，不构成新迁移的写法限制。

`cmd/migrate` 超时读取 `database.migrate_timeout_s`（默认 300s），远程高延迟库联调时可适当调大。

单元测试：`pkg/database/migrate_test.go`（含对仓库内全部 `*.up.sql` 的拆分冒烟）。

## 回滚原则

- `*.down.sql` 仅作为人工回滚参考。
- 生产回滚应由 DBA 按审批流程显式执行，避免误删数据。
- 自研 runner 当前仅处理 `*.up.sql`；回滚不通过 runner 自动执行。
- `0001_init_identity.down.sql` 末尾会 `DELETE FROM schema_migrations WHERE version IN ('0001','0002')`，便于 dev 环境完整 down 后重新 up。
- `0002_seed_admin_permissions.down.sql` 按 `code` / `tool_code` 删除种子数据，并移除 `schema_migrations` 中 `0002` 记录。

## 命名规则

- 文件名格式：`<version>_<name>.up.sql` / `<version>_<name>.down.sql`
- 版本号建议使用 4 位递增编号：`0001`、`0002`、…
- 同一限界上下文的表名保持一致前缀：`iam_*`、`alert_*`、`asset_*`、`exec_*`、`audit_*`

## schema_migrations 表

自研 runner 启动时自动创建：

| 列 | 说明 |
| --- | --- |
| `version` | 主键，4 位版本号 |
| `name` | 迁移名称 |
| `checksum` | 迁移文件内容的 SHA-256，runner 在应用迁移时写入；用于检测已应用迁移是否被改写（checksum 漂移） |
| `applied_at` | 应用时间 |

**建表规范例外**：平台要求业务表 `created_at` / `updated_at` 由 Go 程序维护、禁止 DB DEFAULT；`schema_migrations.applied_at` 为 runner 内部元数据，表定义保留 `DEFAULT NOW()` 作为兜底，但 runner 在 `INSERT` 时**显式传入** `time.Now()`，与业务表约定区分。

**checksum 漂移检测**：runner 在执行迁移前会比较已应用版本记录的 `checksum` 与当前迁移文件内容的 SHA-256。若不一致，runner 直接报错终止，**任何版本均无白名单绕过**。`checksum` 为空（历史库升级后首次运行）时，runner 自动回填当前文件 hash，不视为漂移。禁止改写已发布迁移文件；确需修复应新增后续迁移版本。

## 已落地迁移

### `0001_init_identity`

Identity 初始化迁移，包含以下表结构：

| 表名 | 说明 |
| --- | --- |
| `iam_user` | 用户主表 |
| `iam_role` | 角色主表 |
| `iam_permission` | 权限主表 |
| `iam_user_role` | 用户角色关联表 |
| `iam_role_permission` | 角色权限关联表 |
| `iam_data_scope` | 数据范围主表 |
| `iam_role_data_scope` | 角色数据范围关联表 |
| `iam_ai_tool_permission` | AI 工具权限主表 |
| `iam_role_ai_tool_permission` | 角色 AI 工具权限关联表 |

该迁移遵循平台建表规范：DB 主键统一为 `BIGSERIAL id`，业务标识独立唯一列，`created_at` / `updated_at` 由 Go 程序维护，不设置 DB 默认值或触发器。

### `0002_seed_admin_permissions`

种子数据迁移，**不负责创建用户**：

| 对象 | 说明 |
| --- | --- |
| `iam_role`（code=`admin`） | 系统内置管理员角色 |
| `iam_permission` | Identity 只读、授权校验、AI provider 管理、AI 工具调用等基础权限 |
| `iam_data_scope`（code=`all-data`） | 全部数据范围 |
| `iam_ai_tool_permission` | 告警分析、指标查询、日志检索、执行预案等工具权限 |
| 关联表 | 将上述权限绑定到 `admin` 角色 |

默认管理员**用户**由 `0016_seed_default_admin_user` 种子；`cmd/api` 启动期 bootstrap 仍保留为 dev/test 兼容链路，见上文「执行顺序与 bootstrap 分工」。

### `0003_external_identity`

| 对象 | 说明 |
| --- | --- |
| `iam_external_identity` | LDAP DN / OIDC `sub` 与平台 `user_id` 的绑定；外部登录仅认此表预置记录 |

### `0004_user_provisioning_permissions`

| 对象 | 说明 |
| --- | --- |
| `iam_permission` | `app:identity.users:create`、`app:identity.external_identities:create` |
| `iam_role_permission` | 将上述权限绑定到 `admin` 角色 |

用于管理员创建本地用户、预置域账号绑定、LDAP 目录浏览与批量导入（前端 `/identity/ldap-import`）。

### `0011_init_execution`

| 对象 | 说明 |
| --- | --- |
| `exec_task` / `exec_step` | 执行任务主表与步骤表 |
| `iam_permission` | `app:executions:read/create/confirm/execute` |
| `iam_role_permission` | 绑定到 `admin` 角色 |

### `0016_seed_default_admin_user`

| 对象 | 说明 |
| --- | --- |
| `iam_user` | upsert 默认本地管理员 `admin/admin123`，密码以 bcrypt hash 存储 |
| `iam_user_role` | 将 `admin` 用户绑定到内置 `admin` 角色 |
| `iam_role_permission` | 将内置 `admin` 角色绑定到所有已存在权限 |
| `iam_role_data_scope` | 将内置 `admin` 角色绑定到所有已存在数据范围 |
| `iam_role_ai_tool_permission` | 将内置 `admin` 角色绑定到所有已存在 AI 工具权限 |

该迁移用于受控初始化和联调兜底。若目标环境已有 `admin` 用户，迁移会将其本地密码重置为 `admin123` 并设为 `active`。DBA 初始化必须按顺序执行到 `0016`，只执行 `0001/0002` 仍不是完整可用系统；生产上线后必须立即改密或禁用默认账号。

### `0017_repair_default_admin_superset`

`0017` 重复执行 `0016` 的最终形态：创建/重置 `admin/admin123`、绑定 `admin` 角色，并把 `admin` 角色绑定到所有已存在权限、数据范围和 AI 工具权限。它用于修复已经记录旧版 `0016` 的数据库；新库按顺序执行时同样幂等。

### `0018_init_integration`

Integration 上下文第一阶段迁移，建表：

- `integration_account`：云账号/观测平台账号（业务 ID `account_id`）
- `integration_credential_ref`：凭据引用（AES 密文或外部 Secret 引用，不存明文）
- `integration_capability`：Provider 能力声明（`metrics` / `logs` / `traces` / `topology` / `alerts` / `assets`）
- `integration_check_result`：连通性检查历史

权限种子：

- `app:integrations:read`
- `app:integrations:create`
- `app:integrations:update`
- `app:integrations:delete`
- `app:integrations:check`

并绑定到 `admin` 角色。API 契约见 `ops/cloud-observability-contract.md` §4。

## P1+ 接入、观测、巡检与执行介体迁移规划

云厂商只读接管、智能体巡检和执行介体属于后续演进能力，落地时仍沿用本仓库自研 runner，不引入第二套迁移工具。建议从 `0018` 开始连续递增，不插队、不改写已发布版本：

| 规划版本 | 建议文件 | 上下文 | 主要对象 | 状态 |
| --- | --- | --- | --- | --- |
| `0018` | `0018_init_integration.up.sql` | Integration | `integration_account`、`integration_credential_ref`、`integration_capability`、`integration_check_result` | 已落地 |
| `0019` | `0019_init_observability.up.sql` | Observability | `obs_evidence_ref`（证据引用）；权限 `app:observability:read` | 已落地（Port + fake provider；拓扑/查询历史表后续递增） |
| `0020` | `0020_init_inspection.up.sql` | Inspection | `inspection_policy`、`inspection_run`、`inspection_finding`、`inspection_recommendation` | 已落地 |
| `0021` | `0021_init_notification.up.sql` | Notification | `notification_channel`、`notification_template`、`notification_delivery` | 未落地：仓库无此文件且 `0022+` 已发布，`0021` 视为跳过的版本号，不得补写（会形成插队）；Notification 已于 `0077` 以新递增版本落地（见 0077 行） |
| `0022` | `0022_init_execution_agent.up.sql` | Execution | `exec_medium`、`exec_agent`、`exec_command_spec`、`exec_lease`、`exec_log_stream` | 已落地（当前仓库未包含 `0021` 文件，手工执行按实际文件顺序） |
| `0023` | `0023_asset_cloud_sync.up.sql` | Asset | `asset_resource` 云同步字段、`asset_sync_batch` | 已落地（资源同步批次与 stale 标记） |
| `0024` | `0024_integration_account_extra_config.up.sql` | Integration | `integration_account.extra_config`（provider 扩展配置，如 huawei sync_mode） | 已落地 |
| `0025` | `0025_asset_resource_labels.up.sql` | Asset | `asset_resource.labels`（CES namespace/dim_name + 原生增强 label） | 已落地 |
| `0026` | `0026_asset_cloud_sync_region_key.up.sql` | Asset | 云资源唯一键加 region（多区域去重） | 已落地 |
| `0027` | `0027_asset_sync_batch_message_text.up.sql` | Asset | `asset_sync_batch.message` 改为 TEXT（修复应用层 2000 rune 与 VARCHAR(512) 不一致） | 已落地 |
| `0028` | `0028_asset_sync_batch_running_mutex.up.sql` | Asset | `asset_sync_batch.lease_expires_at` + 部分唯一索引 `(integration_account_id) WHERE status='running'`（账号级并发互斥，修复并发批次互相标记 stale）；其中清理历史 running 批次用的 `LEFT(...,512)` 为历史兼容截断（沿用 0023 的 `VARCHAR(512)`），当前 message 长度约束以 0027 的 TEXT + 应用层 `sync_service.go` 2000 rune 截断为准 | 已落地 |
| `0029` | `0029_huawei_legacy_accounts_native_sync_mode.up.sql` | Integration | 把仍为空配置 `{}` 的历史华为账号回填 `sync_mode=native`，修复 0024 空配置被解析为 ces 导致升级后立即切 CES 的灰度策略失效；新账号由 `encodeExtraConfigInput` 显式写 ces | 已落地 |
| `0030` | `0030_asset_sync_batch_fencing_token.up.sql` | Asset | `asset_sync_batch.fencing_token` + running 所有权校验索引；续租按 `batch_id + fencing_token` 匹配，写前校验 running 且租约未过期，防止旧任务租约丢失后继续 upsert/stale | 已落地 |
| `0031` | `0031_asset_sync_batch_summary.up.sql` | Asset | `asset_sync_batch.summary` JSONB 结构化摘要；批次详情页不再把 `message` 当作半结构化协议解析 | 已落地 |
| `0032` | `0032_cleanup_legacy_cloud_application_ids.up.sql` | Asset | 破坏性 DELETE 脚本：按 `application_id = 'cloud-' \|\| trim(account_id)` 精确关联 `integration_account` 删除旧格式 `cloud-<account_id>` 应用及其关联的 `asset_resource`/`asset_match_rule`；覆盖 `account_id` 含/不含连字符的所有情况（初版启发式 `NOT LIKE 'cloud-%-%'` 漏判含连字符账号，已修订为精确匹配）；**不处理** `alert_alert`/`inspection_policy` 中的旧格式引用（由 `0039` 补全清理）；`down.sql` 为人工回滚参考，被删除数据无法自动恢复 | 已落地 |
| `0033` | `0033_asset_sync_batch_triggered_by.up.sql` | Asset | `asset_sync_batch.triggered_by`（触发用户 user_id）；`TriggerSync` 创建 running 批次时写入，reap 崩溃批次时 `sync_reaped` 审计 actor 取该字段，避免归因到当次请求用户 | 已落地 |
| `0034` | `0034_huawei_ces_vpc_subtype_split.up.sql` | Asset | 按 `labels->>'dim_name'` 把存量 `cloud_sync` 的 `'vpc'` 资源回填为 `eip`/`bandwidth`/`subnet`/`peering`（CES `SYS.VPC` 聚合 namespace 拆子类型，避免语义混合与 ID 碰撞），未知 dim 保留 `vpc`；仅处理 `source='cloud_sync'` 且 `labels->>'namespace'='SYS.VPC'`，native VPC 实体不受影响 | 已落地 |
| `0035` | `0035_cloud_application_id_rune_truncation.up.sql` | Asset | 按 `application_id` 的 sha1 后缀关联 `integration_account`，把旧实现按字节截取（`id[:17]`）的多字节账号 `cloud-` application_id 无损改写为按字符截取的 rune 版（`left(trim(account_id),17)`，与修复后的 `cloudApplicationID` 及 `0032` 一致）；同步改写 `asset_resource`/`asset_match_rule`/`alert_alert`/`inspection_policy.scope.application_ids`（`inspection_policy` 改写时 `DISTINCT` 去重，避免旧字节版与新 rune 版替换后产生重复 ID，与 `0032`/`0037` 一致）；新旧应用并存时按云资源唯一键合并到新应用并删除旧应用；纯 ASCII 账号字节版=rune 版无改写；依赖 pgcrypto `digest()` | 已落地 |
| `0036` | `0036_cloud_application_name_include_account.up.sql` | Asset | 调整云同步应用名称包含账号信息，避免多账号同名混淆；同步更新历史云同步应用展示与运维排查路径 | 已落地 |
| `0037` | `0037_fix_huawei_ces_application_ids.up.sql` | Asset | 修复 Huawei CES legacy/new application_id 并存时的安全合并：先迁移并去重子表引用（`asset_resource`/`asset_match_rule`/`alert_alert`/`inspection_policy.scope.application_ids`），再删除旧应用；仅 legacy 存在时安全重命名为新格式，only new 时幂等；依赖 pgcrypto `digest()` | 已落地 |
| `0038` | `0038_cloud_application_name_normalize.up.sql` | Asset | 把反向格式云同步应用名 `<provider>-<account_id>-cloud`（`ensureCloudApplication` 代码曾误用）归一化为契约格式 `<provider>-cloud-<account_id>`，收敛 0036 之后由反向格式代码新建的应用；`account_id` 从 `description` 提取（沿用 0036 思路），保证 account_id 含连字符也正确；仅改 `asset_application.name`，不改 `application_id`，不影响匹配键与引用关系；匹配策略为精确比对 `name = provider\|\|'-'||account_id||'-cloud'`（`provider` 取 `split_part(name,'-',1)`，`account_id` 取 `description` 去前缀），不使用 LIKE 模糊排除，避免 account_id 含 `-cloud-` 或以 `-cloud` 结尾时被 `NOT LIKE '%-cloud-%'` 错误漏判；幂等：契约格式不等于反向格式（仅 `account_id='cloud'` 时两者相同，重写为同值无副作用），旧格式 `<provider>-cloud` 缺 account_id 段不命中，仅反向格式精确命中 | 已落地 |
| `0039` | `0039_cleanup_orphaned_application_refs.up.sql` | Asset | 清理 `0032` DELETE 遗留的孤儿引用：按 `integration_account` 计算 `old_app_id -> new_app_id` 映射，把 `alert_alert.application_id` 和 `inspection_policy.scope.application_ids` 中仍残留的旧格式 `cloud-<account_id>` 改写为新格式 `cloud-<prefix>-<hash>`；**不依赖 `has_old`**（旧应用可能已被 `0032` 删除，`0037` 因此跳过这两个表）；幂等：已是新格式或已由 `0037` 处理过的行 WHERE 不匹配；依赖 pgcrypto `digest()`；`down.sql` 为人工回滚参考 | 已落地 |
| `0040` | `0040_application_ref_integrity_view.up.sql` | Asset | 创建持久视图 `v_asset_app_ref_integrity`，暴露 `asset_resource`/`asset_match_rule`/`alert_alert`/`inspection_policy` 中指向不存在 `asset_application` 的孤儿引用；不修改数据，不阻断迁移；幂等（`CREATE OR REPLACE VIEW`）；`down.sql` 为 `DROP VIEW IF EXISTS` | 已落地 |
| `0041` | `0041_legacy_app_id_convergence_guard.up.sql` | Asset | legacy 应用收敛硬阻断守卫：若 `asset_application` 中仍存在 `cloud-<account_id>` 格式 legacy 应用，`CHECK(n=0)` 约束失败导致迁移终止；兼容自研 SQL splitter（纯 DML，无 `$$`）；不修改业务数据；`down.sql` 无操作 | 已落地 |
| `0042` | `0042_backfill_orphaned_app_refs_and_guard.up.sql` | Asset | 补建 `0039` 改写后仍被引用但不存在的新格式 cloud application ID 对应的 `asset_application` 记录（字段与 `ensureCloudApplication` 一致：`name`/`environment`/`description`）；将 `v_asset_app_ref_integrity` 作为发布硬验收（`CHECK(n=0)` 约束），补建后若视图仍有孤儿行则迁移终止；幂等（`ON CONFLICT DO NOTHING`）；依赖 pgcrypto `digest()`；`down.sql` 为人工回滚参考 | 已落地 |
| `0043` | `0043_fix_orphaned_alert_app_refs.up.sql` | Asset | 修复 `DeleteApplication` 缺失跨上下文引用检查导致的孤儿告警引用：将 `alert_alert` 中指向不存在应用的 `application_id`/`application_name` 置空，移除 `inspection_policy.scope.application_ids` 中的孤儿元素；`CHECK(n=0)` 硬验收确保修复后 `v_asset_app_ref_integrity` 返回 0 行；幂等（仅处理孤儿行）；`down.sql` 为人工回滚参考（需从备份恢复原始值） | 已落地 |
| `0044` | `0044_lock_default_admin_account.up.sql` | Identity | 锁定 `username='admin'` 且 `password_hash` 仍为已知 admin123 哈希的默认管理员：`status='locked'`、`password_hash=''`（按用户名匹配，非仅固定种子 `user_id`，避免 0017 重置密码后旧库非种子 user_id 仍可登录）；不覆盖 DBA 已设置的强密码；账号行保留以维持审计/告警/执行记录引用完整性；dev/test 由 `EnsureBootstrapUser` 在 bootstrap 启用时重新激活为配置密码，生产 bootstrap 关闭则保持锁定不可登录，须由 DBA 创建安全管理员；幂等；`down.sql` 为不可逆 no-op（禁止恢复 admin/admin123） | 已落地 |
| `0045` | `0045_inspection_policy_deleted_scope_cleanup.up.sql` | Asset | 与 `ApplicationReferenceChecker` 对齐：回填清空已软删除 `inspection_policy.scope.application_ids`；重建 `v_asset_app_ref_integrity` 仅检查 `deleted=false` 策略；运行时 `SoftDelete` 同步清空 `application_ids`；幂等；`down.sql` 恢复 0040 视图定义（已清空的 scope 需从备份还原） | 已落地 |
| `0046` | `0046_alert_source_pull.up.sql` | Alert | `alert_source` 增加 `delivery_mode`（默认 `webhook`）、`account_id`、`pull_config`、`last_sync_at`、`last_sync_status`、`sync_state`；新增 `alert_source_sync_lease`（`source_id` 唯一、`owner_id`、`lease_until`）作为跨实例源级同步租约；时间戳由 Go 维护；`down.sql` 删除租约表并移除新增字段（人工回滚参考，已导入告警与审计保留） | 已落地 |
| `0047` | `0047_alert_source_pull_state.up.sql` | Alert | 幂等补齐 `alert_source.delivery_mode` 与 `sync_state`（`ADD COLUMN IF NOT EXISTS`）；用于兼容已应用早期 0046 的环境，遵守“不改写已发布迁移”的规则；时间戳仍由 Go 维护；`down.sql` 仅删除这两列（人工回滚参考） | 已落地 |
| `0048` | `0048_ai_provider.up.sql` | AI | 新建 `ai_provider`：`provider_id` 唯一业务标识、`type` / `base_url` / `model` / `api_key_encrypted`（BYTEA 密文）/ `headers` JSONB / `timeout_ms` / `enabled` / `description`；`created_at` / `updated_at` 由 Go 维护、无 DB DEFAULT、无外键；`CREATE TABLE/INDEX IF NOT EXISTS` 幂等；`down.sql` 删除表（人工回滚参考） | 已落地 |
| `0049` | `0049_ai_session.up.sql` | AI | 新建 `ai_session`（`session_id` 唯一、`user_id`、`title`、`context_json`、`status`）与 `ai_session_message`（`message_id` 唯一、`session_id`、`role`、`content`、`tool_calls_json`、`references_json`、`feedback`）；助手消息 `content` 保存结构化回答 JSON；无外键，按 `session_id` 索引与事务保证一致性；种子 `app:ai:chat`、`app:ai:chat:feedback` 并绑定 `admin`；`down.sql` 删除表与权限（人工回滚参考） | 已落地 |
| `0050` | `0050_ai_session_message_idempotency.up.sql` | AI | `ai_session_message` 增加 `client_message_id`（默认空串）与部分唯一索引 `uq_ai_session_message_client (session_id, client_message_id) WHERE client_message_id <> ''`，支撑对话超时重试幂等（契约 §10.6.5）；空串（助手消息、历史数据）不参与唯一约束；`ADD COLUMN IF NOT EXISTS` + `CREATE UNIQUE INDEX IF NOT EXISTS` 幂等，不改写已发布的 `0049`；`down.sql` 删除索引与列（人工回滚参考） | 已落地 |
| `0051` | `0051_ai_memory_case.up.sql` | AI | 新建 `ai_memory_case`（相似案例记忆阶段 1）：`case_id` 业务唯一、`source_type/source_message_id/session_id/user_id`、应用/资源上下文、`alert_signature`、`keywords`、`summary`、`recommendations`、`risk_level`、`quality_score`、`status`；`(user_id, source_message_id)` 部分唯一索引保证反馈幂等；签名索引 + `to_tsvector('simple', keywords)` GIN 索引支撑检索；无外键、时间戳由 Go 维护；`down.sql` 删除表（人工回滚参考） | 已落地 |
| `0052` | `0052_ai_knowledge_item.up.sql` | AI | 新建 `ai_knowledge_item`（知识沉淀阶段 2）：`item_id` 业务唯一、`scope`（global/application/resource_type）+ `scope_ref`、`title`/`content`、`origin`（feedback_aggregate/manual）、`status`（draft/active/disabled）、`hit_count`/`useful_count`、`reviewed_by`/`reviewed_at`、`created_by`；索引 `(status, scope, scope_ref, updated_at)`；种子权限 `app:ai:knowledge:manage` 并绑定 `admin`；无外键、时间戳由 Go 维护；`down.sql` 删除表与权限（人工回滚参考） | 已落地 |
| `0053` | `0053_ai_session_share.up.sql` | AI | 新建 `ai_session_share`（会话只读分享，契约 §10.18）：`share_id` 业务唯一、`session_id`、`owner_user_id`、`token_hash` 唯一（只存 SHA-256）、`status`（active/revoked）、`expires_at`；索引 `(session_id, status)` 与 `(status, expires_at)`；无新权限种子（复用 `app:ai:chat`）、无外键、时间戳由 Go 维护；`down.sql` 删除表（人工回滚参考） | 已落地 |
| `0054` | `0054_ai_memory_manage_permission.up.sql` | AI | 仅种子权限：`app:ai:memory:manage`（记忆管理：列表检索与手动停用/启用，契约 §10.19）并绑定内置 `admin`；无表结构变更；`ON CONFLICT` 幂等；`down.sql` 删除角色绑定与权限（人工回滚参考） | 已落地 |
| `0055` | `0055_ai_alert_rules_tool_permission.up.sql` | AI | 仅种子 AI 工具权限：`alert.rules.list`（read_only，规则体检，契约 §10.12.1）并绑定内置 `admin`；写入 `iam_ai_tool_permission` + `iam_role_ai_tool_permission`；无表结构变更；`ON CONFLICT` 幂等；`down.sql` 删除绑定与权限（人工回滚参考） | 已落地 |
| `0056` | `0056_ai_discovery_tools_permission.up.sql` | AI | 仅种子 AI 工具权限：`accounts.list` / `resource.analyze` / `resources.list`（read_only，上下文发现，契约 §10.12.1）并绑定内置 `admin`；写入 `iam_ai_tool_permission` + `iam_role_ai_tool_permission`；无表结构变更；`ON CONFLICT` 幂等；`down.sql` 删除绑定与权限（人工回滚参考） | 已落地 |
| `0057` | `0057_ai_provider_reasoning_effort.up.sql` | AI | `ai_provider` 增加 `reasoning_effort`；空串不发送参数，`low/high/max` 由应用层校验；`ADD COLUMN IF NOT EXISTS` 幂等 | 已落地 |
| `0058` | `0058_asset_resource_relation.up.sql` | Asset | 新建 `asset_resource_relation`：`relation_id` 业务唯一、源/目标资源业务 ID、`relation_type`、`origin`；唯一约束防止同向同类型重复关系，源/目标索引支持拓扑查询；无外键、时间戳由 Go 维护；复用 `app:assets:read/write`，无新增权限；`down.sql` 删除关系表（人工回滚参考） | 已落地 |
| `0059` | `0059_ai_chat_image_input.up.sql` | AI | `ai_session_message.images_json`（JSONB 可空，用户消息附图 data URL 数组，最多 3 张、单张解码后 ≤2MB）；`ai_provider.vision_enabled`（BOOLEAN NOT NULL DEFAULT FALSE，类型 b 视觉模型开关，未开启时带图消息 400 不落库）；仅新增列、幂等；契约 `ops/ai-contract.md` §10.20；`down.sql` 删除两列（人工回滚参考，删除前需备份附图） | 已落地 |
| `0060` | `0060_obs_evidence_snapshot.up.sql` | Observability | `obs_evidence_ref` 新增 `trace_id/evidence_type/provider/collector/query_params/resource_id/cloud_resource_id/window_start/window_end/collected_at/status/reason/payload/payload_hash/schema_version/truncated/original_count`；历史行仅回填 `evidence_type=query_type`，不伪造 payload；AI 初始状态 `collecting`，定稿后 upsert 快照；`down.sql` 删除新增索引与列（会永久丢失快照，执行前须备份） | 已落地 |
| `0061` | `0061_postgres_history_tool.up.sql` | AI | 种子 `postgres.activity.query`（read_only）并绑定 admin；用于 RDS for PostgreSQL `ListHistorySessions/ListHistoryWaitEvents/ListHistoryTopSqls` 只读诊断；无表结构变更；`down.sql` 删除角色绑定和工具权限 | 已落地 |
| `0062` | `0062_ai_rule_health_tool_permission.up.sql` | AI | 种子 `alert.rules.health`（read_only）并绑定 admin；用于批量规则体检（按规则关联资源取历史曲线并计算峰值/P95/破限比例，契约 §10.12.1）；无表结构变更；`down.sql` 删除角色绑定和工具权限 | 已落地 |
| `0063` | `0063_ai_rds_backup_tool_permission.up.sql` | AI | 种子 `rds.backup.query`（read_only）并绑定 admin；用于 RDS 备份策略（窗口/周期/保留天数）与最近备份记录只读查询，支撑规则体检时段假设的证据验证（契约 §10.12.1）；无表结构变更；`down.sql` 删除角色绑定和工具权限 | 已落地 |
| `0064` | `0064_ai_provider_context_window.up.sql` | AI | `ai_provider` 增加 `context_window_tokens`（INTEGER NOT NULL DEFAULT 0；0=未配置，对话输入预算回退全局 `ai.chat_prompt_token_budget`；配置后按“窗口 − 输出上限”计算输入预算并覆盖全局，契约 §10.22）；`ADD COLUMN IF NOT EXISTS` 幂等；`down.sql` 删除该列（人工回滚参考） | 已落地 |
| `0065` | `0065_ai_provider_max_output_tokens.up.sql` | AI | `ai_provider` 增加 `max_output_tokens`（INTEGER NOT NULL DEFAULT 0；0=未配置用全局 `ai.chat_max_output_tokens`；随对话/分析请求下发 `max_tokens`，配置窗口时不超过窗口一半，契约 §10.22）；`ADD COLUMN IF NOT EXISTS` 幂等；`down.sql` 删除该列（人工回滚参考） | 已落地 |
| `0066` | `0066_obs_evidence_link.up.sql` | Observability | 新增 `obs_evidence_link` 证据-主体关联表：`evidence_id + subject_type + subject_id + relation` 自然键唯一索引幂等，无数据库外键（应用层完整性，design §5.1）；`down.sql` 删表（人工回滚参考） | 已落地 |
| `0067` | `0067_ai_evidence_collect_job.up.sql` | AI | 新增 `ai_evidence_collect_job` 告警触发采集作业表：`dedup_key` 唯一约束幂等、`query_params` JSONB 冻结查询、状态机 `pending/running/done/failed/skipped`，无数据库外键（P1-2，design §6.3）；`down.sql` 删表（人工回滚参考） | 已落地 |
| `0068` | `0068_evidence_retention_output.up.sql` | Observability/AI | `obs_evidence_ref` 新增 `payload_purged_at/payload_purge_reason` 显式清理元数据；新增 `ai_analysis_output`：`output_id` 业务唯一、`run_type+run_id` 幂等，保存模型原始结构化输出/服务端最终回答/hash/校验/证据锚点/覆盖度与输出清理元数据，无数据库外键；`down.sql` 删除输出表和证据清理列（人工回滚参考，会永久丢失输出内容） | 已落地 |
| `0069` | `0069_asset_application_observability_service_names.up.sql` | Asset/AI | `asset_application` 新增 `observability_service_names JSONB NOT NULL DEFAULT '[]'`，保存运维显式维护的观测后端 `service.name` 别名（最多 20 个、单项最长 128 字符）；用于 AI 应用日志证据的 CMDB 依赖+别名候选解析，不用于模糊匹配；`ADD COLUMN IF NOT EXISTS` 幂等；`down.sql` 删除该列（人工回滚参考） | 已落地 |
| `0070` | `0070_asset_dependency_candidate.up.sql` | Asset | 新建 `asset_dependency_candidate`：`candidate_id` 业务唯一、源/目标资源业务 ID、`relation_type`、`status`、`confidence`、JSONB `evidence_refs/source_types`、观测计数与时间、确认/拒绝元数据；`(source_resource_id,target_resource_id,relation_type)` 唯一保证候选幂等；无外键、时间戳由 Go 维护；复用 `app:assets:read/write`，无新增权限；`down.sql` 删除候选表（人工回滚参考） | 已落地 |
| `0071` | `0071_asset_service_identity_candidate.up.sql` | Asset | 新建 `asset_service_identity_candidate`：`identity_id` 业务唯一、`identity_name` 精确唯一、状态机 `proposed/ignored/registered`、JSONB `evidence_refs`（最多 10 条）、观测计数与时间、登记/忽略元数据；无外键、时间戳由 Go 维护；复用 `app:assets:read/write` |
| `0072` | `0072_service_identity_ai_automation.up.sql` | Asset/AI | 新建 `asset_service_identity_automation_batch`：`batch_id` 业务唯一、状态机 `manual_required/rejected/register_failed/auto_registered/rolled_back/rollback_failed`、JSONB `decision_payload`、登记产物引用与回滚元数据；无外键、时间戳由 Go 维护；复用 `app:assets:read/write` |
| `0073` | `0073_asset_trust_verification.up.sql` | Asset | 资产可信度：`asset_resource` 新增 `verified/verification_source/verified_at`；`asset_application` 新增 `unverified_service_names` JSONB 与 `origin`（`cloud_sync/manual/identity_registration`，存量回填）；`asset_service_identity_candidate` 新增 `last_verification` JSONB 快照；无外键、时间戳由 Go 维护 |
| `0074` | `0074_asset_trust_level.up.sql` | Asset | CMDB 可信度分级：`asset_resource_relation` 新增 `trust_level`(T0-T4)/`evidence_refs` JSONB(≤10)/`decided_by`/`automation_batch_id`/`verified_at`，`origin` 取值扩展 `manual/cloud_sync/ai_auto/inferred`；`asset_resource` 新增 `trust_level`；存量可按批次追溯的 AI 自动边回填 `origin=ai_auto`+T2，云同步边/资源 T3，登记产物按验证状态 T1/T2 |
| `0075` | `0075_inspection_recommendation_execution_loop.up.sql` | Inspection | 巡检建议-执行闭环：`inspection_recommendation` 新增 `task_id`/`execution_status`/`execution_finished_at`（全部带默认值，存量行为空=未转执行/未完成）；`task_id` 非空部分索引；无外键、时间戳由 Go 维护 |
| `0076` | `0076_runbook_step_command_spec.up.sql` | Runbook | `runbook_step` 新增 `command_spec_id`（varchar(64) 默认空串）与 `medium_selector`（jsonb 默认 {}）：跨上下文弱引用无外键，存在性由应用层校验 |
| `0077` | `0077_init_notification.up.sql` | Notification | 新建 `notification_channel`/`notification_template`/`notification_message` 三表：业务 ID 唯一、通道类型 v1 仅 webhook/wecom_bot 真实落地（dingtalk/feishu/email/slack 枚举预留显式 unsupported）、发送记录状态机 pending/sending/success/failed、`max_attempts=1`（同步直发 + 手动重发，无自动重试 worker）；种子 `app:notifications:read/manage/send` 并绑定 admin；无外键、时间戳由 Go 维护。注意：`0021` 是永久跳过的版本号（见 0021 行），Notification 落地使用新递增版本 0077，不得补写 0021 |
| `0078` | `0078_inspection_policy_notify.up.sql` | Inspection | `inspection_policy` 新增 `notify_enabled`（默认 false）/`notify_channel_id`/`notify_template_id` 三列，绑定建议生成时的通知发送（批次 3.5d，默认关闭）；无外键、时间戳由 Go 维护 |
| `0079` | `0079_audit_operation_hash_chain.up.sql` | Audit | 审计哈希链（批次 N3）：`audit_operation` 新增 `chain_seq`（唯一索引防断链）/`prev_hash`/`entry_hash`（sha256 canonical 链式）；存量行由 `cmd/audit-verify -backfill` 幂等补链（非 SQL 迁移）；种子 `app:audits:verify` 并绑定 admin |
| `0080` | `0080_knowledge_base.up.sql` | Knowledge | 知识库（批次 N4）：`kb_document`（document_id 业务唯一、tags/entities JSONB、draft-published-archived 状态机、current_version）与 `kb_document_version`（document_id+version 唯一不可变快照）；种子 `app:knowledge:read/write/publish` 并绑定 admin；无外键、时间戳由 Go 维护 |
| `0081` | `0081_ticket_module.up.sql` | Ticket | 工单模块（批次 W2）：`ticket`（ticket_id 业务唯一、category/priority/status、resolved_at/closed_at）、`ticket_participant`（ticket_id+user_id+role 唯一）、`ticket_comment`（v1 不可变）、`ticket_link`（ticket_id+object_type+object_id 唯一幂等关联）；种子 `app:tickets:read/write/assign` 并绑定 admin；无外键、时间戳由 Go 维护 |
| `0082` | `0082_incident_module.up.sql` | Incident | 事件管理（批次 W3）：`incident`（incident_id 业务唯一、severity/impact_scope/commander、root_cause/resolution/postmortem 字段）、`incident_event`（事件自身时间线）、`incident_link`（多态关联幂等）；种子 `app:incidents:read/write/postmortem` 并绑定 admin；无外键、时间戳由 Go 维护 |
| `0083` | `0083_approval_engine.up.sql` | Approval | 审批引擎（批次 W4a）：`approval_request`（approval_id 业务唯一、object_type/object_id 幂等、status 状态机、current_step）与审批步骤表（步骤快照、审批人/决定/时间）；种子 `app:approvals:read/write/approve` 并绑定 admin；无外键、时间戳由 Go 维护 |
| `0084` | `0084_change_module.up.sql` | Change | 变更管理（批次 W4b）：`change_request`（change_id 业务唯一、change_type/risk_level/status 状态机、release_plan/rollback_plan、approval_id 绑定）与变更时间线表；种子 `app:changes:read/write` 并绑定 admin；无外键、时间戳由 Go 维护 |
| `0085` | `0085_change_release_steps.up.sql` | Change | 发布步骤编排（批次 W4c）：`change_release_step`（change_id+step_no 有序步骤、pause_before、runbook_template_id/target 弱引用、执行状态）；无外键、时间戳由 Go 维护 |
| `0086` | `0086_change_ai_risk.up.sql` | Change | AI 风险分析（批次 W4e）：`change_request` 新增 `ai_risk_analysis` 文本与 `ai_risk_analyzed_at` 时间戳 |
| `0087` | `0087_todo_center.up.sql` | Todo | 待办中心（批次 W5）：仅种子 `app:todos:read` 并绑定 admin；无表结构变更（聚合层跨模块只读查询） |
| `0088` | `0088_knowledge_enhancement.up.sql` | Knowledge | 知识库增强（批次 W8a）：`kb_category` 受管分类表（name 唯一、enabled、sort_order，种子 runbook/postmortem/architecture/troubleshooting 四分类）；`kb_document` 新增 `category`（category 索引）/`useful_count`/`not_useful_count`（entities 类型扩展 incident/ticket 为应用层校验，无表结构变更） |
| `0089` | `0089_resolution_negative_sample.up.sql` | Asset | 解析负样本统计（批次 W9a）：`asset_resolution_negative_sample`（sample_id 业务唯一、kind/reason_code/observed_key、occurrence_count 聚合计数、last_evidence_id 回放引用）；无外键、时间戳由 Go 维护 |
| `0090` | `0090_resource_private_ip.up.sql` | Asset | 私网 IP 一等字段（批次 W9c-1）：`asset_resource` 新增 `private_ip` varchar(45)（IPv6 兼容）并从 labels 存量回填、非空部分索引；支撑采集内存阶段 IP 精确匹配（CMDB ADR 决策 4 前置） |
| `0091` | `0091_root_cause_confirmation.up.sql` | AI | 根因人工确认（批次 W10c）：`ai_root_cause_confirmation`（confirmation_id 业务唯一、alert_id 维度、root_cause_code/statement 快照、evidence_refs JSONB、active/revoked 生命周期、确认人/时间）；无外键、时间戳由 Go 维护；权限复用 `app:ai:chat` 无新增种子 |
| `0092` | `0092_ticket_attachment.up.sql` | Ticket | 工单附件元数据（批次 X4）：`ticket_attachment`（attachment_id 业务唯一、ticket_id 维度索引、filename/content_type/size_bytes/storage_path 相对路径、uploader）；文件本体在本地磁盘不入库；无外键、时间戳由 Go 维护；权限复用 `app:tickets:*` 无新增种子 |
| `0093` | `0093_execution_rollback_phase.up.sql` | Execution | 执行回滚编排（批次 8）：`exec_step.phase` 区分 forward/rollback；回滚步骤在发起回滚时逆序物化追加进同一任务，租赁按任务状态感知相位；无外键、时间戳由 Go 维护；无权限种子 |
| `0094` | `0094_medium_integration_account.up.sql` | Execution | cloud_run_command 介体 integration 账号绑定（批次 9）：平台直连 worker 经 integration_account_id 解 AK/SK 调华为 COC，目标实例由任务/步骤参数指定；无权限种子 |
| `0095` | `0095_agent_token_rotation.up.sql` | Execution | Agent Token TTL+主动轮换+吊销列表（批次 10）：`exec_agent_token` 表（每 agent 可多 token 宽限期重叠，鉴权改经本表）；`exec_agent.token_hash` 保留作回滚安全网不再被新链路消费；无权限种子 |
| `0096` | `0096_cross_medium_dag.up.sql` | Execution | 跨介体 DAG 编排（批次 13）：`exec_step.medium_id` 步骤级介体绑定 + 任务级跨介体依赖支柱；无外键、时间戳由 Go 维护；无权限种子 |
| `0097` | `0097_runbook_step_depends_on.up.sql` | Runbook | 模板级步骤依赖声明（批次 13）：元素为同模板内步骤 step_order 序引用，展开时重映射为物化步骤 ID；无权限种子 |
| `0098` | `0098_ai_memory_embedding.up.sql` | AI | AI 记忆 pgvector 向量列（批次 14A，可选增强路径）：pgvector 扩展不可用时 DO 块捕获异常降级不阻塞迁移，列仅在扩展存在时创建；无权限种子 |
| `0099` | `0099_asset_pod_ip_version.up.sql` | Asset | Pod IP 时间版本清单（证据完备性 P1-2）：`asset_pod_ip_version`（version_id 业务唯一、integration_account_id/cluster_resource_id/cloud_cluster_id、namespace/pod_name/pod_uid/pod_ip/node_name、workload_kind/workload_name 经 ownerReferences 解析、first_seen_at/last_seen_at/deleted_at 时间区间）；部分唯一索引 `(cluster_resource_id, pod_uid) WHERE deleted_at IS NULL` 保证每个 Pod 至多一个开放版本，`(account, pod_ip, first_seen_at, last_seen_at)` 支撑按 IP+时间命中；无外键、时间戳由 Go 维护；可重建观测缓存，按保留期（默认 7 天）清理；无权限种子 |
| `0100` | `0100_asset_service_workload_binding.up.sql` | Asset | service.name ↔ 工作负载机器观测绑定（证据完备性 P1-3）：`asset_service_workload_binding`（binding_id 业务唯一、integration_account_id、service_name、cluster_name/namespace/workload_kind/workload_name、source、observation_count 累加计数、first_seen_at/last_seen_at）；唯一索引 `(integration_account_id, service_name, cluster_name, namespace, workload_kind, workload_name)` 幂等 upsert，`(namespace, workload_kind, workload_name, last_seen_at)` 支撑按工作负载反查；无外键、时间戳由 Go 维护；可重建观测缓存，按保留期（默认 14 天）清理；与人工维护的 `observability_service_names` 别名分开存放不覆盖；无权限种子 |
| `0101` | `0101_ai_diagnostic_tools_permission.up.sql` | AI | 证据完备性 P1-5 定点补查六工具权限种子（design §7.2）：`postgres.session.lifecycle` / `postgres.db_log.query` / `workload.resolve` / `trace.query` / `logs.query` / `changes.query` 全部 read_only、无需确认、仅绑内置 admin；参数溯源校验在 Agent 循环内强制执行（ops/ai-contract.md §10.28） |
| `0102` | `0102_ai_p16_tools_permission.up.sql` | AI | 证据完备性 P1-6 两工具权限种子：`app.metrics.query` / `rds.parameters.query` 全部 read_only、无需确认、仅绑内置 admin；白名单与溯源约束见 ops/ai-contract.md §10.29 |
| `0103` | `0103_asset_db_account_attribution.up.sql` | Asset | 数据库账号归属登记（证据完备性 P1-7，design §5.5）：`asset_db_account_attribution`（attribution_id 业务唯一、integration_account_id/region/instance_id/account_name、cluster/namespace/workload_kind/workload_name、application_id、is_shared、status candidate/confirmed/rejected、source、observation_count/first_seen_at/last_seen_at、confirmed_by/confirmed_at、note）；唯一索引 `(integration_account_id, instance_id, account_name, namespace, workload_kind, workload_name)` 幂等 upsert——冲突只累加计数不回写人工状态；无外键、时间戳由 Go 维护；账号名是 CMDB 登记事实而非证据（证据链仍只留 user_hash，adr-cmdb-trust-provenance 决策 7）；无权限种子（API 复用 assets read/write） |
| `0104` | `0104_ai_gap_probe_result.up.sql` | AI | 证据缺口周期探测结果（证据完备性 P2-1，闭环 C）：`ai_gap_probe_result`（probe_result_id 业务唯一、probe_type/target_key/gap_code/status/detail JSONB/probed_at）；`(probe_type, target_key)` 唯一索引——每目标一行 upsert 保界，v1 不留探测历史；无外键、时间戳由 Go 维护；权限种子 `app:ai:evidence-gaps:read` 仅绑 admin（聚合视图含全平台数据源覆盖面语义） |
| `0105` | `0105_asset_db_direct_credential.up.sql` | Asset | 数据库只读直连凭据登记（证据完备性 P2-2，design §6.4/§11）：`asset_db_direct_credential`（credential_id 业务唯一、integration_account_id/region/instance_id/resource_id、host/port/dbname/username、password_ciphertext BYTEA、enabled、last_verified_at/last_verify_status、last_collected_at、note）；唯一索引 `(integration_account_id, instance_id)`——与告警触发取证链 derivePostgresEvidenceQuery 的坐标推导同一口径；`last_collected_at` 兼作每实例频率上限原子 check-and-set 载体；无外键、时间戳由 Go 维护；口令 AES-GCM 加密（复用 Integration CredentialVault 密钥环），API 只回 has_credential；无权限种子（API 复用 assets read/write） |
| `0106` | `0106_ai_provider_probe_result.up.sql` | AI | provider 连通性探测结果持久化（验收 9.7.16 健康状态展示）：`ai_provider` 新增 `last_probe_at`/`last_probe_ok`（可空，NULL 表示从未探测）、`last_probe_detail`（脱敏错误类别，probe 层 sanitize）、`last_probe_latency_ms`；专用 UpdateProbeResult 路径维护（probe 不持有密钥密文，不能走全量 upsert），类型 a/c 探测错误不写库；列表接口随行返回供前端健康列渲染 |
| `0107` | `0107_user_mfa.up.sql` | Identity | MFA 二次校验（契约 `ops/auth-contract.md` §10.2）：`iam_user_mfa`（user_id 唯一、status pending/enabled、AES-GCM 加密 TOTP 秘密、enabled_at）+ `iam_user_mfa_backup_code`（user_id+code_hash SHA-256、used_at 一次性消费，不存明文）；种子权限 `app:identity:mfa:reset` 绑 admin 角色 |
| `0108` | `0108_ai_assets_get_permission.up.sql` | AI | 批次 J5a `assets.get` 只读工具权限种子（契约 `ops/ai-contract.md` §10.12.1）：`iam_ai_tool_permission` + admin 角色绑定，无表结构变更 |
| `0109` | `0109_ai_changes_list_permission.up.sql` | AI | 批次 J5b `changes.list` 变更浏览只读工具权限种子（契约同上）：无表结构变更 |
| `0110` | `0110_ai_traces_topology_permission.up.sql` | AI | 批次 J5d `traces.search` / `topology.get` 只读工具权限种子（契约 `ops/ai-contract.md` §10.12.1/§10.12.2）：无表结构变更 |
| `0111` | `0111_dimension_context_fields.up.sql` | Asset/Change | 全局维度上下文字段（adr-global-context-switcher 决策 1）：`asset_application` 增 `business_line/cluster` 锚点字段；`change_request` 增 `business_line/environment/cluster` 快照字段（存量回填哨兵值 `unknown`） |
| `0112` | `0112_execution_approval_id.up.sql` | Execution | 批次 L5c 高风险审批门禁：`exec_task` 增 `approval_id`（object_type=execution 审批单业务 ID，无审批任务空串；存量行不回填——旧规则创建不追溯审批） |
| `0113` | `0113_execution_step_retry_continue_on_fail.up.sql` | Execution/Runbook | 批次 L5d 失败策略与手动重试（决策域 C2 地基）：`runbook_step`/`exec_step` 增 `continue_on_fail BOOLEAN`（失败容忍，默认 false 保持既有 fail-fast）；`exec_step` 增 `attempt INT`（执行轮次，默认 1，重试 +1）；`exec_log_stream` 增 `attempt INT`（日志所属轮次，默认 1；历史轮次日志保留） |
| `0114` | `0114_execution_step_condition.up.sql` | Execution/Runbook | 批次 L5e 条件表达式：`runbook_step`/`exec_step` 增 `condition_expr JSONB`（闭集声明式条件，空对象=无条件；列名避开 SQL 关键字 CONDITION）；步骤状态 `skipped` 无约束迁移（status 为无 CHECK 的 VARCHAR） |
| `0115` | `0115_execution_max_parallel.up.sql` | Execution/Runbook | 批次 L5f 任务级并发度上限：`runbook_template`/`exec_task` 增 `max_parallel INT`（0=不限，创建任务时快照，运行期不可变） |
| `0116` | `0116_ai_runbooks_list_permission.up.sql` | AI | 批次 L5h Agent Loop 的 Runbook 目录只读工具权限种子：`runbooks.list`（`read_only`，仅绑 admin，无表结构变更）；`execution.tasks.propose` 的 `require_confirm` 种子自 0022 即存在，本批只开放其 Agent Loop 可达性，无需变更权限模式 |
| `0117` | `0117_asset_db_direct_credential_id_width.up.sql` | Asset | 数据库只读直连凭据登记缺陷修复：`asset_db_direct_credential.credential_id` 由 `VARCHAR(36)` 放宽到 `VARCHAR(64)`；应用层生成格式为 `dbcred-<uuid>`（43 字符），原列宽导致首次登记在真实 PostgreSQL 以 SQLSTATE 22001 失败；仅列宽变更，无数据改写、无权限种子 |
| `0118` | `0118_repair_admin_superset.up.sql` | Identity | 内置 admin 授权超集修复：将当前已种子的全部 `iam_permission`、`iam_data_scope`、`iam_ai_tool_permission` 幂等补齐绑定到 `admin` 角色，吸收历史环境手工授权漂移/部分迁移补跑造成的缺口；不解锁/重置/创建用户，不修改非 admin 角色，无表结构变更。受限账号应使用自定义角色，不能依赖裁剪内置 admin |
| `0119` | `0119_asset_relation_ai_weave.up.sql` | Asset | AI 拓扑编织边模型增量（adr-huawei-native-first-sync §3.4 / W1）：`asset_resource_relation` 新增 `confidence DOUBLE PRECISION`（可空——NULL 区分非编织边与合法的 0 值置信度）、`reasoning_summary VARCHAR(200) NOT NULL DEFAULT ''`（应用层按字符截断兜底）、`ai_run_id VARCHAR(36) NOT NULL DEFAULT ''`（编织批次业务 ID，不复用绑定服务身份批次的 `automation_batch_id`）；部分索引 `(ai_run_id) WHERE ai_run_id <> ''` 支撑按批次回滚/审计/decay 扫描；`origin` 应用层取值扩展 `ai_weave`（无 DDL）；编织信任级三档不新增平行列，映射复用 `trust_level`——verified→T3 / inferred→T1 / hypothesis→T0（评审结论见 `docs/asset-dependency-candidate-discovery.md` §13）；纯增量迁移，不改写既有列与存量数据，无权限种子 |
| `0120` | `0120_asset_topology_weave_run.up.sql` | Asset | AI 拓扑编织批次表（adr-huawei-native-first-sync §3.5 / W3）：新建 `asset_topology_weave_run`——批次级审计实体，登记触发渠道（manual/periodic）/状态机（running→success/failed）/模型身份（provider_id+model）/输入规模（resource_count）/逐批计数（batch_count/completed/failed/capped——capped 是成本上限生效的可审计证据）/token 消耗/产出边分级统计（verified/inferred/hypothesis）/质量与冲突计数（dropped_invalid/conflict_yield/already_present）；`run_id` 唯一索引被 `asset_resource_relation.ai_run_id` 业务引用（非外键），支撑按批次审计/回滚/decay 扫描；部分索引 `(status) WHERE status='running'`；时间戳应用层维护，无权限种子 |
| `0121` | `0121_weave_run_rollback.up.sql` | Asset | 编织批次回滚标记列（adr-huawei-native-first-sync W5 / trust ADR 决策 8）：`asset_topology_weave_run` 增 `rolled_back_at TIMESTAMPTZ NULL` + `rolled_back_by VARCHAR(64)`——对齐服务身份批次回滚审计先例（0072 族），回滚状态在批次行可见不必翻审计明细；幂等 `IF NOT EXISTS`，无权限种子 |
| `0122` | `0122_alert_asset_backfill.up.sql` | Alert | 历史告警归属回填标记列：`alert_alert` 增 `asset_backfill_at TIMESTAMPTZ NULL`——记录一次资产匹配回填尝试时刻，避免无法归属告警被后台 worker 无限重扫；幂等 `IF NOT EXISTS`，无权限种子 |
| `0123` | `0123_resolution_negative_evidence_id.up.sql` | Asset | 解析负样本证据 ID 列扩容：`asset_resolution_negative_sample.last_evidence_id` 由 `VARCHAR(36)` 放宽到 `VARCHAR(64)`——AI 证据业务 ID `ev-<uuid>` 为 39 字符，原长度导致依赖负样本首次落库失败；无权限种子 |
| `0124` | `0124_resolution_negative_account_id.up.sql` | Asset | 解析负样本账号 ID 列扩容：`asset_resolution_negative_sample.integration_account_id` 由 `VARCHAR(36)` 放宽到 `VARCHAR(64)`——接入账号业务 ID 为 `acc-<uuid>` 40 字符，原长度导致依赖负样本首次落库失败；与 0117 凭据 ID 扩容同口径，无权限种子 |
| `0125` | `0125_weave_run_batch_offset.up.sql` | Asset | AI 拓扑编织周期批次窗口轮转偏移：`asset_topology_weave_run` 增 `batch_offset INT NOT NULL DEFAULT 0`——周期触发且计划批次数超过 `weave_max_batches_per_run` 时窗口从该偏移环形选取（上一已结束周期批次 offset + 已执行批次数 对当前计划批次数取模），使单轮成本上限不变的同时连续周期轮转覆盖全部计划批次；手动触发与未截断轮次恒为 0；无权限种子 |
| `0126` | `0126_asset_topology_weave_setting.up.sql` | Asset | AI 拓扑编织运行时开关表：新建 `asset_topology_weave_setting`（单行 `setting_id=default`，`weave_enabled`/`lifecycle_enabled` BOOLEAN NOT NULL DEFAULT TRUE、`updated_by`、`created_at`/`updated_at` 应用层维护，唯一索引 `setting_id`）——部署配置默认开启且为上限，前端拓扑页可通过 `GET/PUT /api/assets/topology/weave-settings` 关闭/重新开启周期织网与生命周期重验并持久化；无行时按部署配置默认值；无权限种子 |
| `0127` | `0127_inspection_trend_solution.up.sql` | Inspection | 巡检趋势与结构化方案：`inspection_finding` 增 `evidence_details JSONB NOT NULL DEFAULT '[]'::jsonb`（脱敏证据快照：最多 168 点曲线、stats、阈值/上下文，供发现详情抽屉渲染）；`inspection_recommendation` 增 `steps JSONB NOT NULL DEFAULT '[]'::jsonb`、`impact/verification/rollback/expected_effect TEXT NOT NULL DEFAULT ''`（结构化解决方案）；无权限种子 |
| `0128` | `0128_ai_cmdb_topology_tool_permission.up.sql` | AI | 新增只读工具 `cmdb.topology.get` 权限种子（read_only，仅绑定 admin），用于自由提问与诊断的 CMDB 资源关系拓扑查询；无表结构变更 |
| `0129` | `0129_inspection_recommendation_links_effect.up.sql` | Inspection | 巡检建议关联与效果验证：`inspection_recommendation` 增 `runbook_template_id`/`knowledge_document_id`（VARCHAR(64) 默认 ''）、`effect_status`（VARCHAR(16) 默认 ''）、`effect_note`（TEXT 默认 ''）、`effect_verified_by`（VARCHAR(64) 默认 ''）、`effect_verified_at`（TIMESTAMPTZ 可空）；供 Runbook/知识库关联与采纳/转执行后的效果回写；无权限种子 |
| `0130` | `0130_ai_alert_cluster_tool_permission.up.sql` | AI | 新增只读工具 `alert.cluster.analyze` 权限种子（read_only，仅绑定 admin），用于对话内多告警聚合与 CMDB T1+ 拓扑爆炸半径分析（与 `POST /api/ai/alert-cluster-analysis` 复用同一服务）；无表结构变更 |
| `0131` | `0131_change_release_event.up.sql` | Change | 发版事件接入（ops/change-contract.md §7，步骤 12.2）：`change_release_event`（event_id 唯一、source_id+external_id 联合唯一幂等、application_id/service_name/environment/cluster_id/namespace/workload_kind/workload_name、images_before/images_after JSONB、kind release/rollback/restart/config、started_at/finished_at、status running/success/failed/canceled、operator_name/commit_id/change_url/change_id、origin cce/codearts/webhook/manual）；`change_release_workload_state`（按账号+区域+集群+namespace+工作负载唯一，保存当前生效 revision/RS/images/摘要供回滚与 StatefulSet/DaemonSet 比对）；`change_release_sync_lease`（单实例采集租约 + last_success_at 数据新鲜度）；无外键、时间戳由 Go 维护；无新权限种子（复用 app:changes:read/write） |
| `0132` | `0132_change_release_observation.up.sql` | Change | 发版观测快照（ops/change-contract.md §7.2）：`change_release_observation`（observation_id 唯一、event_id 唯一、账号/集群/命名空间/工作负载、observed_at、health_status healthy/degraded/failed/unknown、summary/events/logs/images JSONB、events_status/logs_status/images_status、created_at/updated_at）；只保存状态摘要、截断事件首行、provider 侧脱敏后的容器日志尾部与 SWR tag 元数据；无外键、时间戳由 Go 维护；无新权限种子（复用 app:changes:read） |

这些迁移必须同步种子化权限和 AI 工具权限，并把 admin 角色绑定到新增权限：

- Integration（`0018` 已落地）：`app:integrations:read/create/update/delete/check`（HTTP 层 action 与权限码一一对应）。
- Observability（`0019` 已落地）：`app:observability:read`（HTTP 层 `observability` + `read`）；AI 工具 `cloud.metrics.query`、`cloud.logs.search`、`cloud.traces.query`、`cloud.topology.get` 等 readonly 模式待 `0019+` 种子。
- Inspection：`app:inspections:read/create/update/run`，AI 工具 `inspection.runs.create`、`inspection.findings.analyze`。
- Notification：`app:notifications:read/create/update/test`。
- Execution Agent：`app:executions:media:read/create/update/delete`、`app:executions:agents:manage`、`app:executions:command_specs:read/create/update/delete`，AI 工具 `execution.media.list`、`execution.tasks.propose`；`execution.tasks.dispatch` 不授予 AI。
- AI 运维助手（`0049`）：`app:ai:chat`、`app:ai:chat:feedback`，均绑定 `admin`；对话内部工具复用既有 `alarm.analyze`、`metrics.query`、`execution.tasks.propose` 工具权限。

建表仍遵守全局规范：`id BIGSERIAL` 仅作内部主键；跨上下文和对外 API 使用 `provider_account_id`、`inspection_run_id`、`medium_id`、`agent_id`、`command_spec_id`、`lease_id` 等业务 ID；业务表必须包含由 Go 维护的 `created_at` / `updated_at`；默认不加数据库外键，通过 repository 事务、唯一索引和存在性校验保证一致性。

执行介体相关表还必须预留审计与安全字段：介体类型、网络区域、环境、风险等级上限、允许的 Command Spec、Agent 最近心跳、租约过期时间、输出脱敏策略、结果摘要。凭据只保存引用，不保存明文密钥、SSH 私钥、云 AK/SK 或临时 Token。

## 运行期判读

迁移状态的结构化结果与 readiness 语义已统一到 `ops/health-contract.md`，用于联调与探针判读。

## 前端联调常见症状

| 现象 | 可能原因 | 处理 |
| --- | --- | --- |
| 登录成功，Authed 接口 403（含域账号导入页） | 未执行 `0002`、`0004`、`0016` 或旧 token 未刷新 | `make migrate` 追平至最新版本，并重新登录 |
| API 启动即退出（`ensure bootstrap admin role failed`） | 仅执行 `0001` 且 bootstrap 已配置，admin 角色不存在 | 同上，须先执行 `0002` |
| Dashboard `/readyz` 显示迁移未追平 | pending `0002` 或更高版本 | 同上 |
| 401 循环跳转登录 | JWT 无效或未注入 `JWT_SECRET` | 检查 `auth.jwt_secret` 与登录响应 |

前端在 403 时会提示检查迁移 `0002`；可通过 `GET /readyz` 的 `checks[migration]` 确认 pending 数量。
