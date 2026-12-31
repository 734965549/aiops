# AIOps 阶段验收清单

**范围**：告警接入 → 资产匹配 → Runbook 推荐 → 执行记录 → Dashboard 摘要 → 权限校验
**环境**：PostgreSQL + API（8080）+ 前端（UI 验收时）
**默认账号**（仅限 dev/演示）：`admin` / `admin123`（须叠加 `docker-compose.dev.yml` 或 bootstrap 启用）。迁移 `0044` 后生产默认锁定该账号，须 `scripts/provision-prod-admin.ps1` 创建安全管理员后再验收。

---

## 0. 前置准备

| # | 检查项 | 操作 | 预期 |
|---|--------|------|------|
| 0.1 | 依赖启动 | `docker compose -f deployments/docker-compose.yml -f deployments/docker-compose.dev.yml up -d` | Postgres 健康 |
| 0.2 | 迁移 | `go run ./cmd/migrate` | 含 0001–0110，无报错；当前仓库未包含 `0021` 文件（跳号不补写） |
| 0.3 | API 启动 | `go run ./cmd/api` 或 compose 内 api 服务 | 登录接口可用 |
| 0.4 | 前端（UI 验收） | `cd web && npm run dev` | 可登录并访问各页面 |
| 0.5 | 自动化冒烟 | 见 [§7 推荐验收顺序](#7-推荐验收顺序自动化) | 全部输出 `PASS` |

---

## 1. 告警接入

**权限**：`app:alerts:read/acknowledge/assign/update/close/silence/ingest`；当前创建/更新源及手动同步还需要 `app:integrations:read`
**脚本**：`scripts/e2e-alert.ps1`、`scripts/e2e-alert-sync.ps1`（fake CES）

### 1.1 Webhook 接入

| # | 检查项 | 操作 | 预期 |
|---|--------|------|------|
| 1.1.1 | 创建告警源 | `POST /api/alerts/sources`（Bearer） | `code=OK`，源 `enabled=true` |
| 1.1.2 | Firing 首次接入 | `POST /api/alerts/ingest/alertmanager/{source_id}` + `X-AIOPS-Webhook-Token` | `created >= 1` |
| 1.1.3 | 同 fingerprint 重复 | 再次发送相同 firing | `updated >= 1`，`occurrence_count` 递增 |
| 1.1.4 | Resolved 恢复 | 发送 resolved payload | `recovered >= 1`，告警 `status=recovered` |
| 1.1.5 | 关闭后再 firing | close → 再 firing | 产生新告警 `status=new` |
| 1.1.6 | 无效 Token | 错误/缺失 webhook token | 401/403，不写入告警 |

### 1.2 状态流转与时间线

| # | 检查项 | 操作 | 预期 |
|---|--------|------|------|
| 1.2.1 | 认领 | `POST /api/alerts/{id}/acknowledge` | `status=acknowledged` |
| 1.2.2 | 开始处理 | `POST /api/alerts/{id}/start-processing` | `status=processing` |
| 1.2.3 | 手动恢复 | `POST /api/alerts/{id}/recover` | 状态更新，时间线有对应 event |
| 1.2.4 | 详情完整性 | `GET /api/alerts/{id}` | 含 `labels`、`events[]`、`severity`、`environment`；`related` 当前为空对象 |
| 1.2.5 | 转派 | `POST /api/alerts/{id}/assign` | 处理人更新，时间线含 `assigned`；closed 返回 400 |
| 1.2.6 | 静默与取消 | `POST /silence`、`/unsilence` | `silenced → new`，记录截止时间和原因；最长 30 天 |
| 1.2.7 | 静默到期边界 | 等待或构造已过期 `silenced_until` | 静默到期自动恢复 worker 已落地（W4c）：2026-12-17 起 `alert_silence.worker_enabled` 面向单实例默认 **true**，按 `worker_scan_interval_s`（默认 60s）扫描到期静默自动恢复并写时间线；显式 false 时仍需手动取消或外部恢复。多实例/水平扩展只保留一个后台 worker 实例 |
| 1.2.8 | 备注 | `POST /api/alerts/{id}/comments` | 时间线含 `commented`；closed 返回 400，最长 2000 字符 |
| 1.2.9 | 数据范围边界 | 用 team 范围用户调用列表/详情，再调用 AI 分析 | 批次 2 起**列表按归属账号 owner_team 过滤**，批次 Z4a 起**详情按同一派生链对象级收窄**（labels.account_id 直连+resource_id 兜底，无归属严格不可见；404 先于 403；自动化 `e2e-datascope-alerts.ps1`）；批次 G2 起**写动作经同一谓词收窄**（acknowledge/assign/start-processing/recover/close/silence/unsilence/comments/ai-analysis 入口统一闸门）；AI 分析对象校验是独立链路（labels 载体，载体分歧评估见 ai-contract §10.6.4.1），三层口径不得混写为同一隔离能力 |
- [x] **1.2.10** 动态菜单：`GET /api/identity/me/permissions` 返回当前用户有效权限码并集（去重排序）；viewer 登录后菜单隐藏无权限项（系统设置/审计等），组内全隐藏时整组不渲染；权限加载失败时菜单 fail-open 全量显示（真实鉴权在 API 层）；权限变更下次登录生效（会话级加载）。注意与 1.2.9 区分：菜单过滤是导航层，直接 URL 访问不做前端路由加固，由后端 RBAC 兜底。**证据（2026-12-13）**：`e2e-identity-access.ps1` 已编码 me/permissions 自动化断言（admin/viewer 并集、去重排序、viewer 无 access_control write/audits read、viewer 权限集严格小于 admin）——live 执行在 dev compose 环境（本机 Docker 不可用属环境边界）；应用层并集/去重/排序单测 `TestAccessControlService_ListUserEffectivePermissions*` + handler 测试 + 前端 `navigation.spec.ts`（菜单隐藏/整组不渲染/fail-open 6 项 Vitest）全部通过。

> 1.2.5–1.2.8 不在当前 `e2e-alert.ps1` 内，需通过领域/应用测试、专项接口或 UI 单独记录。

### 1.3 前端（可选）

| # | 检查项 | 预期 |
|---|--------|------|
| 1.3.1 | 告警列表 `/alerts` | 可按源/状态筛选，活跃告警可见 |
| 1.3.2 | 告警详情抽屉 | 时间线、标签、状态操作按钮可用 |
| 1.3.3 | 资源链接 | 已匹配资产时显示应用/资源链接 |
| 1.3.4 | 友好字段 | 打开含 `prod`、`critical`、Region、资源类型和规则注解的告警 | 环境、严重程度、字段名和规则摘要使用中文并保留原值；长 ID 可复制，未知 key 不丢失 |
| 1.3.5 | 原始追溯与未匹配 | 切换“友好字段 / 原始字段”，并打开未匹配应用和未注册资源的告警 | 原始 key/value 完整可见，敏感 key 仍掩码；显示“未匹配应用”和“未注册资源”，可跳转匹配规则页 |
| 1.3.6 | 指标语义与资源解析 | 打开 `oldest_transaction_duration > 600000ms` 的 RDS 告警，分别准备唯一匹配、无匹配和多候选资源 | 标题显示“最长事务存活时长超过 10 分钟”，阈值含原毫秒值；唯一匹配显示真实资源/应用名，无匹配和多候选不乱选；原始摘要、描述与 ID 可追溯 |
| 1.3.7 | AI 入口与诊断边界 | 分别打开“AI 分析”和“问 AI 助手” | 前者写时间线并展示风险/摘要/建议/引用；后者携带告警上下文并选择会话。告警弹窗已复用共享诊断组件展示完整 `diagnosis`（根因/事实/推断/假设/缺失证据，2026-12-04 接入），证据 ID 可打开公共证据抽屉 |

### 1.4 CES 拉取接入

已随迁移 0046/0047 落地。手动同步需要 `app:alerts:ingest` 和绑定账号的 `app:integrations:read`。冒烟脚本：`scripts/e2e-alert-sync.ps1`。详见 [CES 告警拉取契约](../ops/huawei-ces-alert-sync-contract.md)。

| # | 检查项 | 操作 | 预期 |
|---|--------|------|------|
| 1.4.1 | 创建和校验 | 创建 `delivery_mode=pull`、`type=huawei_ces`、绑定合格账号的源 | 创建成功。遗漏账号、非华为云账号、无效区域和非法间隔返回 400 |
| 1.4.2 | 多资源拉取 | 同一云规则下两个资源分别触发，调用手动 sync | 两条流水分别入库，使用正确的资产和区域。缺少唯一资产匹配时留空 |
| 1.4.3 | 重复观测 | 同一 V2 响应再次 sync，另测人工恢复或关闭后的重放 | `created=updated=recovered=0`，触发计数和时间线保持一致，人工处理结果保留 |
| 1.4.4 | 独立恢复 | 测试 fixture 仅让一个流水进入 `ok` | 对应告警恢复且只写一次恢复事件，另一个仍处理。旧 firing 不重开告警，缺页和 `invalid` 不触发恢复 |
| 1.4.5 | 接入方式兼容 | 迁移前后的 `huawei_ces` Webhook、互调接入入口 | 存量 token 继续可用。Webhook 源调 sync 返回 400。公开 Webhook 调拉取源返回 404 |
| 1.4.6 | 跨实例互斥 | 两实例同源手动争抢，另测手动与定时重叠、在途停用与租约过期 | 仅一轮获租约。竞争手动请求和在途停用返回 `ABORTED`（409），过期持有者无法写入 |
| 1.4.7 | scope 隔离与重放 | 单 region 失败，另测后续页超时及部分记录入库后写失败 | 报告已提交计数与 `failed_scopes`，失败窗口不推进游标，重试无重复变更 |
| 1.4.8 | 权限及账号状态 | 用只有告警 ingest 权限的用户绑定或同步，另测已停用和已删除账号 | 权限不足为 403，账号停用为 412，账号删除为 404 |
| 1.4.9 | 审计与收尾 | 完成后查 `GET /api/audits`，分别模拟同步状态提交失败和审计写入失败 | 正常完成时存在 `alert_source_sync`，状态、计数与 trace 可关联；状态提交失败返回 500 并保留原最近同步状态；状态已提交后的审计失败不回滚同步结果 |
| 1.4.10 | 后台 worker | 默认启动核对配置，再验证显式 false 可关闭 | 2026-12-17 起单实例默认 `alert_sync.worker_enabled=true`；`pull_interval_seconds=0` 只手动；多实例/水平扩展只保留一个后台 worker 实例（源级租约提供拉取互斥） |

> 当前 `e2e-alert-sync.ps1` 实际覆盖 Pull 创建、Webhook sync 400、三轮拉取、独立恢复、重复观测、最近同步状态和审计。1.4.3–1.4.9 中的真实云、多实例、权限负向、失效/缺页及全部规则富化分支不因 fake 脚本 PASS 而自动通过。

### 1.5 Zabbix 拉取接入（批次 F6b，2026-12-14；webhook 形态见 §6.3 契约）

复用 CES 拉取同一套租约/游标/审计编排；单测已覆盖适配器/客户端/源校验/同步编排，真实 Zabbix 实例联调留 dev。

| # | 检查项 | 操作 | 预期 |
|---|--------|------|------|
| 1.5.1 | 源创建校验 | 创建 `type=zabbix`+`delivery_mode=pull` 源，分别绑 zabbix/huawei_cloud 账号、ak_sk 凭据账号、非空 region_filter | zabbix+api_token 账号创建成功；huawei_cloud 账号/ak_sk 凭据/region_filter 均 400 显式拒绝（不静默忽略） |
| 1.5.2 | 严重度映射 | severity_map 键 `"0".."5"` 合法且默认 disaster→p0/high→p1；键 `"6"` 拒绝 | zabbix 区间独立校验，与 CES `"1".."4"` 不混淆 |
| 1.5.3 | 事件拉取语义（单测已钉住） | 检查实现与契约 §6.4 | **event.get 而非 problem.get**——problem.get 时间过滤按问题创建时刻，长寿命问题恢复必丢失；event.get 每次状态变迁独立事件+单调时钟；firing/resolved 两条事件按序入库闭环 |
| 1.5.4 | 游标与窗口 | 首轮无游标回溯 3600s；后续窗口含 1s 重叠重扫；单轮 2000 硬顶触顶 | 重叠重复由 ingest 幂等吸收（eventid 幂等键）；触顶游标只推进到末条事件时钟不丢进度；API 失败该轮 incomplete 游标不推进 |
| 1.5.5 | 拉取分派 | 同一 sync 编排入口对 zabbix/CES 源分别触发 | 按绑定账号 provider 分派适配器；zabbix 源 `IsPullSource` 为 true，worker 定时轮询自动生效；zabbix webhook 源形态不受影响 |
| 1.5.6 | 连通性探测 | zabbix 账号测试连接：端点不可达/token 错误/正确 | apiinfo.version+event.get 双跳——端点与凭据/权限失败语义分离，token 不进失败消息；ak_sk 账号拒绝探测 |
| 1.5.7 | 前端表单 | 接入源表单选 API 拉取+Zabbix 类型 | 账号下拉按 provider=zabbix 过滤；region_filter 隐藏；集成账号表单 zabbix provider 可选且要求 base_url |

### 1.6 应用日志多后端联邦（批次 F6c，2026-12-14，单测钉住语义）

| # | 检查项 | 操作 | 预期 |
|---|--------|------|------|
| 1.6.1 | 同组联邦合并 | 同 owner_team+regions 的两个 logs 后端各有条目 | 合并为一份证据快照；条目逐条携带 backend_provider/backend_account_id；query.backends[] 逐后端账本（ok/empty/failed/entries/queries） |
| 1.6.2 | 跨组不合并 | owner_team 或 regions 不同（含空与非空差异）的后端 | 跨组后端不查询不合并，limitation `cross_scope_backends_not_federated` 如实披露；证据详情对象级校验不跨账号放大 |
| 1.6.3 | 跨后端去重 | 双写管道同秒同级别同正文条目 | 合并去重保留确定性序先入库者副本 |
| 1.6.4 | 失败隔离 | 联邦内一后端失败一后端有条目 | 证据 ok 保留条目 + `some_backends_failed` 披露 + 失败后端在账本标 failed；零条目+任一失败=error 不伪装空证据 |
| 1.6.5 | 组回退 | 首选指纹组无可查询后端（无凭证/未配置） | 回退下一含可查询后端的组，与 v1 逐账号探测语义兼容 |
| 1.6.6 | 边界登记 | 查 ai-contract 应用日志节 | 应用指标/调用链仍单后端快照语义如实登记；联邦仅覆盖应用日志 |

### 1.7 MFA 二次校验（批次 F6d，2026-12-14，契约 `ops/auth-contract.md` §10；应用层单测钉住，live 登录联调留 dev）

| # | 检查项 | 操作 | 预期 |
|---|--------|------|------|
| 1.7.1 | enrollment 两段式 | 个人安全页开启 → 扫码/手输密钥 → 验 6 位动态码 | pending 不拦截登录；confirm 成功转 enabled 并一次性展示 10 个备份码（仅此一次明文）；QR 含 otpauth_url；关闭页面后备份码不可再查 |
| 1.7.2 | 登录门槛三通道一致 | 启用 MFA 用户分别走本地密码/外部 LDAP/OAuth 登录 | 均返回 `{mfa_required, mfa_token}` 不签发正式 token、不写 cookie；二次校验页提交 TOTP 或备份码换 TokenPair 进系统 |
| 1.7.3 | 备份码一次性 | 用同一备份码两次完成登录 | 首次成功，第二次 UNAUTHENTICATED；备份码哈希入库不存明文 |
| 1.7.4 | mfa 凭证隔离 | 持 mfa_token 直接调业务 API 或 refresh | typ=mfa 被中间件拒绝；300 秒 TTL 过期后 login/mfa 拒绝 |
| 1.7.5 | disable/regenerate 持证门槛 | 关闭 MFA 或重发备份码时给错误码 | 拒绝且状态不变；重发后旧备份码全部失效 |
| 1.7.6 | 管理员重置 | 权限管理页对目标用户"重置MFA" | 目标用户 MFA 全清空可重新 enroll；管理员不能重置自己；审计含操作者+目标；无权限用户不见操作入口 |
| 1.7.7 | 审计完整性 | 查审计中心 identity_mfa / login_mfa 事件 | enroll/confirm/disable/regenerate/reset 与 login_mfa 成功失败全部有审计；payload 不含秘密与码本体；挑战阶段 login 事件 reason=mfa_required 不算完成登录 |
| 1.7.8 | 限流口径 | 契约 §10.3 与实现核对 | /login/mfa 复用登录限流器仅按 IP 维度（验签前无 username，如实登记） |
| 1.7.9 | 诚实边界 | 契约 §10.7 | 无全局强制策略/remember-device/WebAuthn/重置通知/pending TTL 清理——首版明确不做 |



---

## 2. 资产匹配

**权限**：`app:assets:read`、`app:assets:write`
**脚本**：`scripts/e2e-asset.ps1`

### 2.1 注册表 CRUD

| # | 检查项 | 操作 | 预期 |
|---|--------|------|------|
| 2.1.1 | 创建应用 | `POST /api/assets/applications` | 返回 `id`，字段正确入库 |
| 2.1.2 | 创建资源 | `POST /api/assets/resources` | 绑定 `application_id`，pod/namespace 等正确 |
| 2.1.3 | 孤儿资源拦截 | 对不存在的 `application_id` 创建资源 | `NOT_FOUND`，不落库 |
| 2.1.4 | 列表查询 | `GET /api/assets/applications`、`GET .../resources` | 与创建一致 |
| 2.1.5 | 有规则时删应用 | 存在引用该 `application_id` 的匹配规则时删除应用 | `FAILED_PRECONDITION`（HTTP 412） |
| 2.1.6 | 有规则时删资源 | 存在引用该 `resource_id` 的匹配规则时删除资源 | `FAILED_PRECONDITION`（HTTP 412） |
| 2.1.7 | 资源列表筛选 | `GET .../resources?keyword=xxx&source=cloud_sync&cloud_resource_type=ecs&region=cn-north-4&sync_status=active` | 服务端过滤后 `total` 与 `items` 一致；`keyword` 跨字段模糊匹配，非法 `%` / `_` 按字面处理 |
| 2.1.8 | 资源列表排序 | `GET .../resources?sort_by=name&sort_order=asc` / `desc` | 全页按字段升/降序；非法 `sort_by` 回退 `created_at ASC, id ASC` |
| 2.1.9 | 前端表头排序与筛选 | `/assets` 点击列头、输入关键词并选择筛选条件 | 表头箭头与结果顺序一致；切换排序/筛选回到第 1 页；筛选条件以可移除标签回显 |
| 2.1.10 | 资源筛选字典 | `GET .../resource-facets`；页面云类型/Region 下拉 | 仅返回当前应用下非空去重值且按字典序；无数据返回 `[]`；下拉选中后仍由服务端精确过滤 |
| 2.1.11 | 筛选状态入 URL | 设置筛选/排序后复制或刷新 `/assets?application_id=...&keyword=...&sort_by=...` | 刷新后筛选、排序、页码（第 1 页）与列表结果一致；清空筛选同步移除 URL 参数 |
| 2.1.12 | URL 前进/后退 | 改变筛选条件后用浏览器后退/前进，或手工改地址栏 `keyword` / `sort_by` | 筛选控件、表头箭头与列表结果随 URL 复原，且不产生重复请求 |
| 2.1.13 | 空结果态 | 应用无资源 / 筛选条件无匹配 | 分别显示「该应用下还没有资源 + 新建资源」与「没有符合条件 + 清空筛选条件」，加载中不闪现空态 |
| 2.1.14 | 列设置持久化 | 勾选附加列（含创建/更新时间）后刷新页面 | 列保持勾选；后端已支持 created_at/updated_at 排序，前端当前只开放 created_at 排序；localStorage 脏值被白名单过滤 |
| 2.1.15 | 导出 CSV | 设置筛选后点击「导出 CSV」 | 导出的是当前筛选+排序下的全量结果（非仅当前页）；CSV 带 UTF-8 BOM，逗号/引号/Labels JSON 正确转义；超过 2000 条时提示上限 |

### 2.2 §9.1 标签匹配

| # | 检查项 | 操作 | 预期 |
|---|--------|------|------|
| 2.2.1 | 应用名匹配 | 告警 labels 含 `service=<app_name>` + `env=prod` | `application_id` 命中 |
| 2.2.2 | Pod 匹配 | labels 含 `pod=<registered_pod>` | `resource_id` 命中 |
| 2.2.3 | 精确环境优先 | 同名应用：一条 `environment=''`，一条 `environment=prod` | prod 告警归 prod 应用 |
| 2.2.4 | 未匹配降级 | 无对应注册表 | 告警仍保存，资产 ID 为空 |
| 2.2.5 | CES 云资源精确关联 | CMDB 已同步同一 `cloud_resource_id/account_id/region` 的 RDS，再触发 CES 告警 | 告警写入 CMDB `resource_id` 与资源显示名；跨账号/Region 或多候选时不猜第一条 |
| 2.2.6 | depends_on 应用归属 | 云同步 RDS 挂在 `cloud-*` 容器应用，业务资源手工 `depends_on` 该 RDS | 唯一上游业务应用写入 `application_id/application_name`；多个不同业务应用共享时只关联资源、不猜应用 |
| 2.2.7 | 历史告警 AI 读时兜底 | 对能力不足前入库、缺少应用归属的告警执行 AI 分析 | 通过告警数据范围后，诊断上下文可显示 CMDB 应用/资源名；兜底不落库、不覆盖已确认归属，失败不影响分析 |

### 2.3 云资源同步（migration 0023 起，部分能力仍有差距）

**脚本**：`scripts/e2e-asset-sync.ps1`（fake）；`scripts/e2e-asset-sync-real.ps1`（真实账号，可选）

| # | 检查项 | 操作 | 预期 |
|---|--------|------|------|
| 2.3.1 | 触发与轮询 | `POST /api/assets/sync` 后查询批次详情 | 立即返回 `batch_id` 和 running；轮询到 success/partial/failed 后读取 summary/message |
| 2.3.2 | fake 账号同步 | `huawei_cloud` + `auth_type=none` | 资产表出现 `source=cloud_sync` 资源，含 `cloud_resource_id` |
| 2.3.3 | 批次查询 | `GET /api/assets/sync/batches?account_id=` | 分页返回历史批次 |
| 2.3.4 | stale 标记 | 通过单元测试或变化清单二次同步 | 未出现资源标记 `sync_status=stale`，不物理删除；当前 fake E2E 只验证稳定清单 stale_count=0 |
| 2.3.5 | 前端展示 | `/assets` 资源列表与批次详情 | 来源、云资源 ID、region、同步状态和 scopes 明细可见 |
| 2.3.6 | P0 不受影响 | 同步失败或禁用账号 | 告警 ingest / 匹配 / 执行闭环仍可跑 |
| 2.3.7 | CES 资源分组口径 | 账号显式钉住 `sync_mode=ces`，分别测试显式组、默认候选名未命中和全部资源组并集 | 显式组未命中失败；默认候选未命中可进入 `all_groups`；聚合数量差异可由 summary 解释，不宣称覆盖未分组资源 |
| 2.3.8 | CES 类型覆盖 | 账号显式钉住 `sync_mode=ces` 且 CES 中存在 EVS/VPC/OBS/DCS/DMS 等非 ECS 资源 | 对应资源进入 `asset_resource`，`cloud_resource_type` 与 namespace 映射正确 |
| 2.3.9 | hybrid 增强 | 账号显式钉住 `sync_mode=hybrid` 且授予部分云服务只读权限 | CES 基础资源数不下降；ECS/RDS/DCS/DMS/VPC 子资源/EVS/OBS/NAT/VPCEP/CBR/ELB/CCE 增强已生效（未经真实账号验收）；legacy SFS/APM 如实保留缺口；逐类型失败、阶段错误或回写失败置 partial，warnings 单独判断 |
| 2.3.10 | native 默认模式（native-first） | 账号不配置 `sync_mode`（或显式 `native`）后触发同步 | 29 类按原生 API 逐类型枚举入库；labels 首轮即含 `private_ip`/`flavor`/`vpc_id` 等原生字段；不承诺与 CES 总览/分组数量一致（枚举口径不同） |
| 2.3.10a | native 逐类型明细 | native 同步完成后读取批次详情 `summary.scopes[].type_results` 与 message | `type_results` 全量登记 29 类状态（`complete`/`truncated`/`partial`/`query_failed`/`not_scanned`）；非 complete 类型压缩进 message 的 `type_attention=`；权限欠配类型显式可见不静默 |
| 2.3.10b | native 逐类型 stale 门控 | 构造单类型截断（`per_type_budget` 调小）后二次同步 | 被截断类型旧资产保持 active；其余 complete 类型正常逐类型 stale，不清空 |
| 2.3.10c | native CES 观测增强覆盖（N4a） | 账号 `extra_config` 置 `ces_overlay=true`（并确认已授 CES 只读）后触发 native 同步，读取批次 `summary.scopes[]` 与资产 labels | 命中资产 labels 合并 `ces_status`/`ces_event_status`/`tag.*`/`resource_group_*` 且原生键不被覆盖（EP 碰撞以 native 为准）；summary 含 `ces_overlay_matched` 计数；权限缺失时同步不失败、`ces_overlay_error` 如实登记、`successful_types` 不受影响；未开启开关时无任何 CES 调用（opt-in 钉扎）——**203 live 2026-12-19 已验证**（部署 `44490bf8`）：`ces_overlay_matched=1142`、error 空；命中率 1142/1706 active=66.94%（组外不命中属预期）；EVS 挂载态命中 80.5%（别名键代数 live 实证）；6607 键值增量全白名单、原生键零改写、EP 碰撞 0/394；stale 零波动；未开启时三键不出现（opt-in 实证） |
| 2.3.10d | 逐类型 EP 过滤（N4b） | 账号 `extra_config.enterprise_project_id` 置具体 EP id 后触发 native 同步 | 服务端过滤类型（ecs/evs/elb/vpc/eip/bandwidth/nat/cbr/dms）仅入库该 EP 资源；rds/dcs 客户端过滤同口径；cce/subnet/peering/vpcep EP 透明照常全量入库（非缺陷）；空配置/`all_granted_eps` 不过滤；变更 EP 配置等价变更同步口径（收窄后口径外存量下轮 stale 属预期）——**203 live 2026-12-19 已验证**（部署 `44490bf8`，主验收 EP `6035cceb-…`）：eip 9/9、vpc 2/2、bandwidth 9/9 均为该 EP；rds/dcs 客户端过滤同口径；EP 透明类型零收缩；口径外 stale 1706→309 逐类型核对属预期；清空恢复与基线完全一致。负路径（无 EP 配置）零回归实证。如实边界：ecs/evs EP label 缺失使逐条核对不可行（数量收缩间接验证）；CES 覆盖×EP 交互未定性登记 ADR |
| 2.3.10e | native 覆盖扩展与 OBS 调用修复（2026-12-20） | native 同步真实账号后检查 `type_results` 与资产类型分布 | 29 类全量登记；新增 `sfsturbo/gaussdb_mysql/gaussdb_nosql/gaussdb_opengauss/dds/css/ddm/mrs/vpn/dns/cloudtable/er/smn` 按服务权限入库；OBS 不再因 `max-keys=100` 500，cn-south-1 归属桶应出现；`vpn`/`dns` 子查询失败只使该类型 partial。**首轮 live 验收（2026-12-20，批次 sync-1230da44）**：28/29 类 complete，OBS 79 桶入库与真机一致，13 个新类型入库量与账号现状一致；暴露 3 个第一层问题已修复（sfsturbo 显式 limit 被网关拒绝改为省略+count 翻页、DCS 多 IP private_ip 超长持久化失败改为首 IP 投影+四路径列刷新、eip/bandwidth/subnet/peering 误分类 service 已改 network）——**修复后复验 2026-12-21 已通过**（部署 `0871adb`，批次 `sync-1b62f016`，success）：29/29 类 complete、`query_failed_types=[]`、discovered=persisted=1962、failed=0；sfsturbo 入库 `qys-prod-sfs1`（storage）；DCS 29/29 active、private_ip 列 29/29 非空且均为首 IP、labels 保留完整多 IP（最长 411 字符）；eip=189/bandwidth=191/subnet=23/peering=51 全部 network；active 1924→1929、stale 1241 无波动、ces_overlay_matched=1166；Postgres 回归 `TestResourceRepository_CloudSyncPrivateIPProjection` 在 203 live DB 实测 PASS。非阻塞遗留如实登记：历史 stale 行 eip/bandwidth 仍带旧 service 分类（stale 不被同步触碰，如需清理属一次性数据修复）；旧 gaussdb active 1 条不在 29 类白名单（逐类型门控预期边界） |
| 2.3.11 | 多区域 project_id | `extra_config.region_projects` 配置多 region 映射 | 每个 region 使用对应 project_id 调 CES；未命中回落账号 `project_id`——adapter 层集成测试已钉扎（`TestAdapterNativeMultiRegionProjectIDRouting`：映射命中走 `pid-south` 且 scope `project_id_source=explicit`，未命中回落顶层且 `project_id_source=fallback`）；真实双区域账号 live 验证仍未做（见 2.3.11e）。**单区域 live（2026-12-21，203 部署 `9ca023fe`，批次 `sync-145d9273` success）**：无 `region_projects` 账号摘要正确暴露 `project_id_source=fallback`，29/29 complete、discovered=persisted=1964、failed=0，单区域零回归 |
| 2.3.11a | 多区域收口：DNS public zone canonical（2026-12-21） | 多区域账号 native 同步后核对 dns 资产 region 分布 | 公网 zone 仅出现在规范区域（账号配置区域字典序最小者），非规范区域零副本；内网 zone 按区域入账；修复前已入库的多 region 副本下轮同步自动 stale——fixture/adapter 集成测试已钉扎（`TestListDNSNonCanonicalRegionSkipsPublicZones`/`TestAdapterNativeMultiRegionCanonicalHints`），真实双区域未实证（含"内网 zone 区域属性"语义假设，见 2.3.11e 观察项） |
| 2.3.11b | 多区域收口：账号级数据权限（2026-12-21） | 多区域账号 + region 粒度数据范围用户执行 AI 证据采集/告警绑定/证据查看/resources.list | 三处账号级授权逐 region 校验、任一越权即 403（不再只查 `regions[0]`）；`resources.list` 授权/过滤一致：指定 region 单点校验（逃生口），未指定时逐 region 严格校验且查询收敛到配置区域集合——单元/集成测试已钉扎（`TestAccountAccessMultiRegion*`/`TestEvidenceAccessMultiRegion*`/`TestCheckAccountAccessMultiRegion*`/`TestListCloudResourcesForAgentMultiRegion*`/`TestListCloudResourcesForAgentExplicitRegion*`） |
| 2.3.11c | 多区域收口：连接探测逐 region（2026-12-21） | 多区域账号执行连通性测试，含第二区域 project_id 配错场景 | 逐 region 独立探测（region_projects 解析后 project_id）；全过 `ok`/部分 `degraded`/全败 `failed`；多区域 message 携带 `region: outcome` 逐区域明细；单区域消息形状不变——聚合/解析单测已钉扎（`TestResolveProbeProjectID*`/`TestAggregateRegionProbeOutcomes*`）；真实多区域云端点未实测。**单区域 live（2026-12-21，203 部署 `9ca023fe`）**：`POST /check` 返回 `status=ok`+`message=ok`，旧消息形状保持不变，兼容性实证 |
| 2.3.11d | 多区域收口：region_projects 校验与区域移除生命周期（2026-12-21） | 创建/更新账号写入悬空映射；移除区域后触发同步 | 悬空映射（region 不属于账号 regions）创建/更新均被拒；仅缩 region 不同步清理映射时更新被拒，须同请求一致更新；移除区域后下一轮同步 finalize 把该区域 active 行统一标 stale——单元/同步集成测试已钉扎（`TestCreateRegionProjectsMembershipValidation`/`TestUpdateRegionRemovalWithDanglingMappingRejected`/`TestSyncService_RemovedRegionRowsMarkedStale`/`TestSyncService_DualRegion*`） |
| 2.3.11e | 多区域收口：真实双区域 live 验证（未做） | 配置两个真实 region + 两个 project_id 的账号跑 native 同步 | 验证 summary.scopes 逐区域归属、真实请求路由、单区域失败隔离、stale 独立、DNS public zone 不重复、内网 zone 区域属性假设实证。**当前仅有 fixture/集成测试覆盖，未做真实双区域 live 验收**；单区域（cn-south-1）验收结论不受影响 |
| 2.3.12 | 真实账号对账（可选，不进 CI） | 手工执行 `scripts/e2e-asset-sync-real.ps1` | 打印 region 摘要与 type 分组计数，人工比对 CES 控制台总数 |
| 2.3.13 | 数据范围 | 用非 all 数据范围用户触发 Sync、查询批次列表和详情 | 触发逐一校验 owner_team 与全部 region（部分命中即 403，2026-12-04 起）；列表按可访问 owner_team 集合过滤（无范围/all 不过滤，region-only 为空）；详情按账号范围校验 403；未装配授权端口 fail-closed 503 |
| 2.3.14 | 审计、reaper 与命名 | 查询同步审计、过期批次和新建云应用名 | 生命周期 `sync_started/sync_finished/sync_reaped` 独立 action（2026-12-04 起），sync_finished 载荷含嵌套 summary/scopes，sync_reaped actor 还原原批次 triggered_by；批次行写入 triggered_by；周期后台 reaper 60s 一轮；新应用名为 `<provider>-cloud-<account_id>`（2026-12-04 修复） |
| 2.3.15 | AI 拓扑编织（native-first W3，migration 0119/0120） | 有启用中类型 b provider 时执行 `scripts/e2e-topology-weave.ps1`（fake 账号 + mock provider） | 手动触发立即返回 running 批次；批次终态 success 且模型身份/token/输入规模/产出分级计数齐全；`ai_weave` 边在拓扑可见且带 trust_level；批次列表行含全部审计字段。——**203 live 2026-12-19 已验证**：脚本全绿；批次计数不变式 `batches_completed+failed+capped==batch_count` 实测成立（49+0+0=49，另一含 capped 轮次 20+0+29=49）。注意：非空库（1886 真实资源）需 49 批超默认 `max_batches=20` 上限，需临时调大——脚本对非空库的假设非功能缺陷；**203 复验 2026-12-19（部署 `5dc58a36`，run `a7cf1cbf-d172-4807-ae7e-393496fea60d`）**：48/48 批 success、923,472 tokens（+2.02%）、verified 813/inferred 0/hypothesis 255、dropped_invalid 2，批次计数不变式 `48+0+0=48` 成立；临时配置已还原默认。**W-fix-4 语义注记（2026-12-19）**：mock 的 vpc located_in 边按构造被派生覆盖，正确抑制为 `already_present` 不持久化——持久化 ai_weave 边为 hypothesis 档 depends_on 类型搭配边；verified 档 live 覆盖按设计转移至单测/集成矩阵（凡字段匹配可 verified 的边恒为派生副本）；**203 复验 2026-12-19（部署 `53bc0de`，run `4e1e3ec4-be5b-4035-b90d-3e4390dd9733`）**：48/48 批 success、859,340 tokens（较 W6 -5.06%）、verified 0 / inferred 0 / hypothesis 11、already_present 1、dropped_invalid 0；新 11 条 ECS→bandwidth 全部由唯一 EIP(private_ip+bandwidth_id) 链证明，strict typed error 0/11；按决策保留旧 run `a7cf1cbf`（旧噪音留待 decay），配置已还原默认 |
| 2.3.16 | 编织边生命周期与回滚（native-first W5，migration 0121） | 启用 `asset.weave_lifecycle_enabled` 后有编织边存在时：删除云端某资源待同步转 stale 后观察一轮生命周期；对某 success 批次执行 `POST /api/assets/topology/weave-runs/:run_id/rollback` | stale 端点的 verified 边降档（T3→T0），负样本表 `kind=weave_edge` 可见 `weave_edge_evidence_lost` 聚合行；回滚后该批次 `ai_weave` 边从拓扑消失、批次行含 `rolled_back_at/by`，重复回滚幂等 `already_rolled_back=true`；有换档轮次审计 `topology_weave_lifecycle` 一条汇总。——**203 live 2026-12-19 已验证**：回滚段 e2e 实测 `edges_deleted=49`、重复回滚幂等、拓扑清零；生命周期三路径 fixture 实测——升档 T0→T1（审计 upgraded=1）、人工反向 T4 冲突让步 T3→T0（负样本 conflict_yield）、stale 降档 T3→T0（负样本 evidence_lost），每换档轮恰一条汇总审计；负样本 stats `?kind=weave_edge` 参数实测有效。真实云资源不可删故以 fixture 注入验证，fixture 已清理、负样本与审计保留作 live 证据；**203 复验 2026-12-19（W-fix-1 后）**：生命周期实跑首轮审计 `scanned=49 upgraded=8 downgraded=0 conflict_yielded=0`（旧 run 正确复合 ID T0 8/8 升 T3，T3 11→19/T0 38→30，7 条错配维持 T0）；还原配置后 `/readyz` ready 0121/0121 |
| 2.3.17 | 周期编织批次窗口轮转（第二层自动织网，migration 0125） | 计划批次数超过 `weave_max_batches_per_run` 时连续触发周期批次（或单测/回放等价构造） | 周期批次记录 `batch_offset`（首轮 0，后续 `(上轮 offset + 上轮 completed + failed) % batch_count`），窗口环形选取 `max_batches` 批；连续若干周期轮转覆盖全部计划批次；手动批次恒从 offset 0 前缀开始且不推进周期游标；未截断轮次 offset 归零；审计不变式 `completed+failed+capped==batch_count` 保持。——**代码已落地 2026-12-22（migration 0125）**：`resolvePeriodicBatchOffset`/`selectWeaveBatchWindow` 轮转纯函数与周期全链路单测通过；**203 live 2026-12-22（部署 `0f1cfd4-layer2`，migration 0125 applied）已验证**：临时 `weave_enabled=true`/`weave_interval=60s`/`max_batches_per_run=1` 连续两轮周期批次 `2d948add…`（offset=0）与 `fce3bfba…`（offset=1）均 success，`batch_count=49`、`batches_completed=1`、`batches_capped=48`、tokens=22219/13900，窗口按预算推进且不重复同前缀；验证后还原默认配置，203 仓库 clean、api ready |
| 2.3.18 | 链式证据验证器（第二层自动织网质量收口） | 单测/生命周期重验 | ECS→bandwidth `depends_on` 经同账号同 Region 中间 EIP 联合证明（EIP `private_ip` 精确命中 ECS 私网 IP 且 `bandwidth_id` 精确命中带宽 `cloud_resource_id`）升 verified/T3；缺中间 EIP/带宽不匹配/IP 不匹配/跨账号区域/stale 一律不背书；编织产出与生命周期重验共用管道，原 T0 边在生命周期轮次升 T3。——**代码已落地 2026-12-22**：`WeaveChainEvidenceValidator` 矩阵单测、编织全链路与生命周期升级/反误报测试通过；**203 live 2026-12-22（部署 `0f1cfd4-layer2`）已验证**：生命周期轮次审计 `scanned=1128 upgraded=12 downgraded=692 unchanged=424 conflict_yielded=0`，12 条活跃 ECS→bandwidth `depends_on` 由 EIP 双精确命中升 T3（T3 chain 12 条），其余不匹配/端点 stale 的 T0 保持不虚高；692 条降档均因端点资源已 stale（stale 守卫按契约撤回背书，写 `weave_edge_evidence_lost` 负样本），非校验器误伤 |
| 2.3.19 | 第二层常驻开启与旧批次清理 | 运维 API/config | 旧批次 rollback 成功留痕并写 `rollback` 审计；203 常驻环境覆盖开启 `weave_enabled`（21600s、20 批窗口轮转）与 `weave_lifecycle_enabled`（3600s），api 重启后 worker 启动且 env 生效。——**203 live 2026-12-22 已执行**：API rollback `a7cf1cbf` `edges_deleted=1068`、`6e4fd9c9` `edges_deleted=49`（均带 `rolled_back_at/by` 与 `rollback` 审计）；保留 `4e1e3ec4` 11 条增量边与临时周期跑出的 1 条边，当前 `ai_weave` 12 条；`docker-compose.env.yml` 已追加 5 个 `AIOPS_ASSET__WEAVE_*` 值并重启 api，两个 worker 启动日志与 env 确认，`/readyz` ready（dev 仓库 clean 时 migration 显示 0121/0121，DB 已应用至 0125，运行镜像 `0f1cfd4-layer2`） |
| 2.3.20 | 织网默认开启与前端运行时关闭（migration 0126） | 未配置 `asset.weave_enabled` / `asset.weave_lifecycle_enabled` 启动；拓扑页打开“自动织网”面板关闭/开启；PUT 后重启 api | 默认两个开关生效为 true（配置未显式关闭时 worker 启动）；拓扑页“自动织网 · 已开启”面板可分别关闭周期 AI 织网与生命周期重验，PUT 后 GET/刷新页面状态持久且写 `topology_weave_settings/update_settings` 审计；关闭后下一轮 tick 被跳过（无新周期批次/生命周期审计），重新开启后恢复；部署配置显式 false 时前端开关禁用且 PUT 开启返回 `FAILED_PRECONDITION`；单测覆盖应用服务与 GET/PUT 鉴权/主路径/非法 body |
| 2.3.21 | 巡检建议关联与效果验证（migration 0129）+ 多告警聚合与爆炸半径 + 聊天证据曲线 | 巡检发现详情抽屉选择 Runbook 模板/知识库文档并保存；采纳后回写有效/无效效果；告警详情点击“分析”查看聚合结果与拓扑爆半径；聊天证据抽屉查看指标曲线 | 关联字段持久化且非法 ID 400、省略保留/空串清空；效果仅 accepted/execution_created 可写、open/dismissed 412、有效/无效 best-effort 回写知识库计数；`POST /api/ai/alert-cluster-analysis` 返回 groups/root_cause_candidates/blast_radius（T1+，最多 2 跳）且数据范围逐条过滤；证据抽屉 payload 指标曲线渲染且无数据回退 JSON。本地单测/构建通过，203 live 待部署确认 |
| 2.3.22 | Chat 多告警聚合工具 `alert.cluster.analyze`（migration 0130）+ 场景覆盖矩阵 + 巡检依赖候选同源 | 对话内申请 `alert.cluster.analyze`（缺省锚定当前告警）；无告警/越界参数/工具未授权/端口未注入；运行 `TestActiveAlertTypesMapToExpectedScenario` | 权限种子 read_only 仅绑定 admin；缺省锚定当前告警，`window_minutes` 1-1440、`max_alerts` 1-200 越界 `invalid_argument`；无锚点 `skipped/no_alert_anchor`；观测含 `alerts/groups/root_cause_candidates/blast_radius/timeline/limitations` 且与 REST 同一服务/数据范围过滤；场景矩阵覆盖全部 14 个注册场景包与 203 活跃/历史告警类型；巡检服务候选包含 T1+ `depends_on` 来源应用/资源候选并排除 T0 边与 cloud 容器应用自身名。本地单测通过，203 live 待部署确认 |

### 2.4 可配置匹配规则（migration 0014）

| # | 检查项 | 操作 | 预期 |
|---|--------|------|------|
| 2.4.1 | 创建规则 | `POST /api/assets/match-rules`（`label_key=service`, `label_value_pattern=payment-*`） | 返回 `id`，`enabled=true` |
| 2.4.2 | 规则优先匹配 | 告警 `service=payment-xxx` 但应用名不同 | 按规则绑定 `application_id`/`resource_id` |
| 2.4.3 | 禁用规则 | `enabled=false` 后 ingest | 规则不生效，回退默认匹配 |
| 2.4.4 | 删除规则 | `DELETE /api/assets/match-rules/:id` | 规则移除，后续 ingest 走默认逻辑 |

### 2.5 前端（可选）

| # | 检查项 | 预期 |
|---|--------|------|
| 2.5.1 | 资产页 `/assets` | 注册表、云同步、匹配规则 Tab 可用，可选中/新建/编辑/删除 |
| 2.5.2 | 告警跳转 | 从告警详情点资源链 → `?application_id=&resource_id=` | 选中应用，资源行高亮并滚动到视口 |
| 2.5.3 | 时间列与排序 | 展示 created_at/updated_at，并检查排序白名单 | 后端已支持两者排序；前端当前只开放 created_at 排序，updated_at 可展示和导出，不误写为后端缺口 |

### 2.6 CMDB 资源拓扑与手工关系（migration 0058）

| # | 检查项 | 操作 | 预期 |
|---|--------|------|------|
| 2.6.1 | 真实归属图 | 创建应用和两个资源后访问 `/assets/topology?application_id=...` | 应用与资源来自注册表，显示两条 `contains` 边，不出现 fake Provider 节点 |
| 2.6.2 | 手工关系 | 在同一应用及跨应用资源间分别创建 `depends_on`，再刷新拓扑 | 返回唯一关系、两端应用 ID 和手工边；重复创建返回 `ALREADY_EXISTS`，自环返回 400，跨应用链路可见 |
| 2.6.3 | 链路与全景 | 选择根资源、切换 1–3 层和上下游方向，再切全景与列表 | 链路按上下游分层并高亮完整路径；全景使用力导向；列表数据一致，循环依赖不死循环 |
| 2.6.4 | 云派生关系 | 准备带真实 `vpc_id` / `subnet_id` / `attached_to` / `bandwidth_id` / Peering 字段的同步资源 | 仅账号、Region、类型和云 ID 唯一匹配时生成 `cloud_sync` 边；不匹配端点计入 `unresolved_relation_count`，无幽灵节点 |
| 2.6.5 | 筛选与截断 | 使用 Region、云类型、关键字、关系类型、stale 筛选；构造超过 299 个资源 | 服务端过滤生效；默认不含 stale；超限时明确显示 `truncated` 提示 |
| 2.6.6 | 删除保护 | 删除仍有关联的资源，随后先删关系再删资源 | 首次返回 `FAILED_PRECONDITION`；关系删除写审计后可继续删除资源 |
| 2.6.7 | 云资源解析 | 调 `/api/assets/resources/resolve`，分别使用唯一、缺失、重复及跨账号/Region 云 ID | 唯一匹配返回真实资源与应用；缺失为 `unregistered`，重复为 `ambiguous`；跨账号/Region 不误匹配 |
| 2.6.8 | 权限与数据范围 | 无 token、只读用户写关系、非 all 数据范围用户查询拓扑 | 分别为 401、403、403；普通拓扑/解析目前只有静态 RBAC，无自动数据范围过滤，页面保留结构 |
| 2.6.9 | 信任分级渲染与筛选（native-first W4） | 拓扑含 verified/inferred/hypothesis 边时查看画布并切换视角筛选 | verified（T3/T4）实线按出处着色（手工蓝/云派生青/AI 紫）；inferred（T1/T2）琥珀虚线标注"推断(Tx)"；hypothesis（T0）灰细虚线低透明"纯推断(T0)"最弱渲染但默认展示；筛选三档——全部/诊断视角（隐藏纯推断）/执行视角（仅已验证），contains 归属边任何视角保留；关系列表页含信任级列。——**203 live 2026-12-19 已验证**：实机画布截图确认三档视觉（AI 紫实线/琥珀虚线/灰细低透明默认展示）、三档视角筛选、列表信任级列（已验证 T3/推断 T1/纯推断 T0/已验证 T4）全正确；`ai_weave` verified 边与 `cloud_sync` 派生同 (source,target,type) 去重只渲染 1 条（fixture 与真实应用双验证）；**203 复验 2026-12-19（run `a7cf1cbf-d172-4807-ae7e-393496fea60d`）**：查询期 EVS→ECS 复合 ID 派生 696 条（抽样视图 42/42 方向+前缀正确），新 run 813 条 verified 全部与派生同 triple 去重单条渲染；57 条 EIP→bandwidth `depends_on` 与派生 `attached_to` 因类型不同并存（新缺陷见 ADR §4.1.1） |

> 拓扑目前没有独立 E2E 脚本，以上项目需结合后端单元/HTTP 测试和前端 Vitest 验收，不能写成 `e2e-asset.ps1` 已覆盖。

### 2.7 服务-数据库依赖候选发现（migration 0070）

| # | 检查项 | 操作 | 预期 |
|---|--------|------|------|
| 2.7.1 | 精确证据生成候选 | CMDB 中有唯一业务服务资源、唯一 active RDS 云资源；产生一条 `status=ok` 且已落库的 `postgres_activity`，会话 `app_name` 精确等于资源名 | 自动生成 `proposed` 候选，方向为业务资源 `depends_on` RDS，含 evidence_id、application_name、database_names 与 observation_count=1 |
| 2.7.2 | 别名/应用名解析 | 分别用显式 `observability_service_names` 和应用名精确命中同一服务 | 别名候选初始 `high`，应用名候选初始 `medium`；不做模糊或大小写归一化猜测 |
| 2.7.3 | 歧义不猜测 | 多应用/多资源同名、云坐标多候选、RDS stale 或应用内无法唯一选择源资源 | 不生成候选，不默认第一条；主证据采集与 AI 分析不受影响 |
| 2.7.4 | 重复观测幂等 | 同一服务-RDS 组合产生至少 2 个不同证据快照并累计 3 次观测 | 不重复建行；evidence_refs 最多保留 10 条，medium 按规则提升 high |
| 2.7.5 | 一键确认 | 在拓扑页或 API 对 proposed 候选 confirm | 创建或复用手工 `depends_on`，候选变 confirmed 且写 relation/candidate 审计；重复确认幂等，不出现唯一约束错误 |
| 2.7.6 | 拒绝反馈 | 对候选 reject 后再次产生同样证据 | 候选保持 rejected，不自动恢复 proposed；观测计数/最近时间仍如实更新；rejected 可再次 confirm |
| 2.7.7 | 拓扑页交互 | `/assets/topology` 列表模式打开“依赖候选”Tab | 能看到源/目标、置信度、证据摘要和操作；确认后手工关系与拓扑立即刷新 |
| 2.7.8 | 权限与审计 | 无 token、只读用户 confirm/reject、写用户操作后查审计 | 分别 401/403；写用户成功，`dependency_candidate` confirm/reject 审计可查且 payload 无 SQL、用户名、完整 IP 或凭据 |
| 2.7.9 | trace 依赖证据扫描（批次 X5） | `asset.trace_scan_enabled=true` 且账号声明 traces 能力；窗口内有 db.system+server.address 双非空 span | 产生 `trace_server_address` 源类型 proposed 候选（T3/high），方向为服务资源 depends_on IP 命中资源；hostname 形式 server.address、无私网 IP 唯一命中、stale 目标均跳过；证据摘要/审计/日志不含 IP 原文；扫描未启用时无候选 |

> 第一版不回填扫描历史 `obs_evidence_ref`，不用脱敏客户端 IP 反推身份，不自动落库拓扑；验收时不能把这些后续能力写成已完成。~~不使用 trace attributes~~ **已于批次 X5 解除**（见 2.7.9）。

### 2.8 服务身份自动发现、登记与 AI 自动判定（migration 0071/0072）

| # | 检查项 | 操作 | 预期 |
|---|--------|------|------|
| 2.8.1 | 未解析身份收录 | CMDB 无匹配服务，但目标 RDS 已唯一登记；产生已落库 `postgres_activity` | `GET /api/assets/service-identity-candidates?status=proposed` 能看到精确 `identity_name`、目标数据库、证据引用和 observation_count；证据采集与 AI 分析不受影响 |
| 2.8.2 | 收录边界 | 目标 RDS 未登记/歧义/stale；源身份已能解析；同一 `evidence_id` 重放 | 目标缺失不收录；已解析源只走依赖候选；重复 evidence 不重复计数；cloud-* 命中或基础设施类型排除仍收录 |
| 2.8.3 | 一键登记新应用 | 拓扑页“服务身份”Tab 或 API register，`application_name` 新应用 | 单事务创建应用/资源/观测别名，候选变 registered；响应 `candidates_created`；依赖候选 Tab 立即可见对应 proposed 边，无需重新采集 |
| 2.8.4 | 登记已有应用 | register 传已有非 cloud-* `application_id` | 在既有应用下创建资源并去重合并 `observability_service_names`；重复登记幂等复用应用/资源，不重复建依赖候选 |
| 2.8.5 | 登记校验 | 同给/不给我 application 字段、下游 `resource_type`、cloud-* 应用、别名超过 20 条 | 返回 `INVALID_ARGUMENT` 或 `NOT_FOUND`；不产生部分应用/资源，状态保持原状 |
| 2.8.6 | 回放边界 | 候选证据覆盖多目标，其中目标 stale/已删除或已有手工边 | 有效目标生成/更新依赖候选；无效目标计入 `candidates_skipped`，不阻断其他目标，登记本身成功 |
| 2.8.7 | 忽略与反悔 | proposed 身份 ignore，重复 ignore，然后再 register | 首次变 ignored 且写审计；重复忽略稳定幂等；ignored 后新观测不重开，register 可反悔并清理忽略字段 |
| 2.8.8 | 权限与审计 | 无 token、只读用户 register/ignore、写用户操作后查审计 | 分别 401/403；写用户成功，`service_identity_candidate` propose/register/ignore 审计可查，payload 无 SQL、用户名、客户端 IP 或凭据 |
| 2.8.9 | 拓扑页交互 | `/assets/topology` 列表模式打开“服务身份”Tab | 默认看到 proposed 身份、访问数据库、观测次数、最近证据；登记弹窗支持新建/已有应用两种模式，成功后提示生成的依赖候选数量并引导确认 |
| 2.8.10 | AI 自动登记 | 候选观测次数达到配置阈值，SigNoz 有精确 service.name，两个启用 provider 都 accept 且引用同一批合法 evidence | 自动创建带 auto_created 标记的新应用/资源，批次为 auto_registered；高置信且全部被共同引用的 PG 依赖边自动确认，其余边保持 proposed |
| 2.8.11 | AI 保守拒绝 | SigNoz 缺失、provider 少于两个、schema/引用非法、任一 reject/uncertain、置信度不足或引用集合不一致 | 不创建应用/资源/关系；批次为 manual_required/rejected/register_failed，人工登记入口仍可用 |
| 2.8.12 | AI 批次回滚 | 对 auto_registered 批次调用 rollback，再分别制造人工追加资源/关系场景 | 原始自动应用、资源、自动关系和依赖候选在单事务撤销，身份回到 proposed；有人工后续修改时拒绝回滚并转人工 |
| 2.8.13 | AI 权限/审计/停用 | 只读用户调用 auto-evaluate/rollback；检查审计；配置 service_identity_automation_enabled=false | 只读 403；审计含批次、状态和操作者但无 SQL/用户名/IP/凭据；停用后自动触发与 API fail-closed，人工登记仍可用 |

### 2.9 Asset E2E 覆盖边界

- `e2e-asset.ps1` 覆盖注册表、规则、筛选排序/facets、告警绑定和删除保护，不覆盖云同步、拓扑、资源解析、CSV 或完整 UI。
- `e2e-asset-sync.ps1` 覆盖 fake running/终态、批次列表、云资源入库和稳定清单 stale_count=0，不覆盖真实 CES、变化清单 stale、hybrid、数据范围或租约并发。
- `e2e-asset-sync-real.ps1` 是带真实凭据的可选对账脚本，不属于默认可直接运行的 CI 验收。
- 资源/应用详情页观测端点（`resources/:id/metrics`、`resources/:id/logs`、`applications/:id/metrics`、`applications/:id/logs`，W7b/W7d/K6）目前由 application 层单测与前端 vitest 覆盖，无 E2E 脚本——降级矩阵（账号不唯一、服务名缺失、逐行/逐服务失败不阻塞）属编排逻辑，live 观测联调仍留 dev。

---

## 3. Runbook 处置预案

**权限**：`app:runbooks:read/create/update/delete`
**脚本**：`scripts/e2e-runbook.ps1`（依赖 migration 0012 种子模板）

### 3.1 推荐与状态边界

| # | 检查项 | 操作 | 预期 |
|---|--------|------|------|
| 3.1.1 | 推荐告警 | `GET /api/runbooks/recommendations?alert_id={id}` | 返回匹配项，含 template_id、steps_count、risk_level、dry_run_supported、parameter_schema |
| 3.1.2 | 匹配维度 | HighCPU + pod + prod 场景 | 命中种子或自定义模板，matched_reason 可解释 |
| 3.1.3 | 推荐状态 | 对 processing 和非 processing 告警分别调推荐 API | API 只要求告警存在，不强制 processing；前端只在 processing 显示创建入口 |
| 3.1.4 | 创建状态拦截 | 对非 processing 告警创建 Runbook Execution Task | 后端返回 `INVALID_ARGUMENT`，不能仅依赖前端隐藏按钮 |
| 3.1.5 | 禁用/空步骤 | 使用 disabled 或无步骤模板创建任务 | 后端拒绝，不生成任务 |

### 3.2 模板 CRUD 与审计

| # | 检查项 | 操作 | 预期 |
|---|--------|------|------|
| 3.2.1 | 列表与详情 | `GET /api/runbooks/templates`、`GET .../:template_id` | 分页返回模板，详情含有序 steps；支持 keyword/enabled 查询 |
| 3.2.2 | 创建 | `POST /api/runbooks/templates`，至少一个步骤 | 模板和步骤同事务创建；空步骤、非法 action/risk 返回 400 |
| 3.2.3 | 全量更新 | `PUT /api/runbooks/templates/:template_id` | 模板与步骤全量替换；历史任务 snapshot 不变 |
| 3.2.4 | 软停用 | `DELETE /api/runbooks/templates/:template_id` | enabled=false，不再推荐或创建新任务；模板、历史任务和 snapshot 保留 |
| 3.2.5 | 启停审计 | 切换 enabled 后查询审计 | 有 runbook_update，并追加 runbook_enable 或 runbook_disable；失败不回滚主业务 |

### 3.3 Runbook 到 Execution

| # | 检查项 | 操作 | 预期 |
|---|--------|------|------|
| 3.3.1 | 多步与 snapshot | 从 processing 告警创建 Runbook 任务 | 按 step_order 生成多个 exec_step，保存 runbook_template_id 和 runbook_snapshot |
| 3.3.2 | 参数合并 | 提供模板/步骤默认参数和用户 parameters | 用户值覆盖默认值，模板与步骤 schema 均通过；非法参数不创建任务 |
| 3.3.3 | 风险与确认 | 分别验证 low、medium/prod command 和降低 override | low 为 pending_execute，其余 pending_confirm；override 只能提高 |
| 3.3.4 | Dry-run | 任务 dry_run=true，包含支持和不支持 dry-run 的步骤 | 有效值为任务 dry_run 且步骤支持；支持步骤输出 dry_run 标记，不支持步骤为 skipped_real_execution |
| 3.3.5 | default_dry_run 边界 | 仅设置模板步骤 default_dry_run，任务 dry_run=false | 不单独触发 dry-run；default_dry_run 仅保留为模板/snapshot 元数据 |
| 3.3.6 | 时间线 | 创建、确认、执行后查看告警 | 出现 execution_created/started/finished，Runbook 信息可关联 |
| 3.3.7 | Agent 边界 | 检查 Runbook 步骤字段及 execution_mode=agent | ~~当前无 command_spec_id/medium_selector~~（已于 2026-12-05 落地）：agent+runbook_template_id 展开多步、同介体约束、顺序续约；跨介体显式失败。dev 验收：建两步骤模板（command+spec+selector）→创建 agent 任务→agent 逐步 lease/report→验证顺序推进与 fail-fast |
| 3.3.8 | Agent 二进制 | dev 实机跑 `cmd/agent`：register→lease→真实执行只读命令→日志/结果回传→前端日志查看器可见 | 2026-12-05 落地 v1（单槽串行、无 mTLS）；token 0600；崩溃重派可能重复执行已登记 |
| 3.5.1 | Notification 模块 | migration 0077/0078 + 通道/模板/记录 CRUD + webhook/企微发送管线 + 通知中心前端 + 巡检建议通知接入（策略开关默认关） | 2026-12-05 落地；`scripts/e2e-notification.ps1` 已于 2026-12-07 补齐（本地 mock webhook 接收器覆盖通道 CRUD/脱敏、模板渲染、同步直发、失败手动重发 attempts 累计、巡检建议通知端到端；脚本静态校验通过，执行记录留 dev）；真实企微机器人验收留 dev/后续 |
| 3.6.1 | CES 拓扑自动发现 | ELB/CCE 增强修复 + ELB member/CCE node 关系链（member_instance_ids/node_instance_ids → routes_to/depends_on 边）；真实云账号联测留 dev | 2026-12-05 落地；Ingress/Service/Pod 降级登记（需 kubeconfig） |

### 3.4 前端与 E2E 覆盖

| # | 检查项 | 预期 |
|---|--------|------|
| 3.4.1 | Runbook 页 `/runbooks` | 列表、详情、启停、新建、编辑（TemplateFormDrawer + StepEditor）与删除（软停用，历史任务保留）UI 均已落地 |
| 3.4.2 | 告警页推荐区 | processing 告警可选择模板，填写任务名、dry-run 和 JSON object 参数 |
| 3.4.3 | Dashboard Runbook 区 | 显示已启用/总数，最近 Runbook 执行列表 |
| 3.4.4 | 前端测试边界 | 检查 Runbook 专项 Vitest | 专项 Vitest 已落地（`runbooks/components/runbookFormLogic.spec.ts`、`StepEditor.spec.ts`、`TemplateFormDrawer.spec.ts`）；任务创建/确认/时间线等剩余交互边界仍需专项验收 |

`e2e-runbook.ps1` 实际覆盖 processing 告警、推荐、prod medium 多步任务、pending_confirm、CONFIRM、模拟执行成功、首步 dry_run 标记和三类执行时间线。它不覆盖模板 CRUD E2E、非 processing 拒绝、low 风险、步骤失败、完整 UI、Command Spec 或 Runbook→Agent。

---

## 4. Execution 核心任务

**权限**：`app:executions:read/create/confirm/execute`
**脚本**：`scripts/e2e-execution.ps1`（普通模拟）、`e2e-runbook.ps1`（Runbook 多步）

### 4.1 创建、确认、拒绝与执行

| # | 检查项 | 操作 | 预期 |
|---|--------|------|------|
| 4.1.1 | 简单 alert 任务 | processing 告警 + `operation_type=restart` | `status=pending_confirm`，非 processing 后端拒绝 |
| 4.1.2 | Runbook 任务 | `runbook_template_id` + `dry_run=true` | 多步骤，保存 template_id 和 snapshot |
| 4.1.3 | 低风险 | 创建 low 任务 | `pending_execute`，不是创建后自动执行 |
| 4.1.4 | 确认 | `confirm=true, confirm_text=CONFIRM` | `pending_confirm → pending_execute`；错误文本、重复确认失败；批次 J4 起支持可选 medium_id 确认时介体覆盖（仅 agent 单步非 Runbook 任务，重校验规格/风险容量/维度相干，步骤+任务介体同事务切换并写 medium_override 审计），前端确认弹窗提供兼容介体选择器 |
| 4.1.5 | 拒绝 | `confirm=false` | `pending_confirm → cancelled`，写 reject 审计；不是预留状态 |
| 4.1.6 | 模拟执行 | `POST .../execute` | 顺序步骤，全部成功为 success；失败停止，后续 pending |
| 4.1.7 | Dry-run | Runbook dry-run 任务 | 支持步骤 output.dry_run=true，不支持步骤 skipped_real_execution |
| 4.1.8 | Agent 同步执行拦截 | 对 execution_mode=agent 调 `/execute` | `FAILED_PRECONDITION`，必须确认后由 Agent lease |
| 4.1.9 | adapter 边界 | 检查执行模式和实现 | adapter 只是保留枚举，没有独立执行链路，不按已落地验收 |

### 4.2 普通 Alert 任务时间线

| # | 检查项 | 预期 |
|---|--------|------|
| 4.2.1 | `execution_created` | 普通 alert 创建后写入，payload 含 execution_id、Runbook 信息（如有） |
| 4.2.2 | `execution_started` | 模拟执行开始后写入 |
| 4.2.3 | `execution_finished` | 完成后写 success/failed 和结果摘要 |
| 4.2.4 | Agent 时间线差距 | Agent 创建/lease/result 当前不写这三类 Alert 事件，不得套用普通模拟结论 |

### 4.3 列表、详情与日志

| # | 检查项 | 操作 | 预期 |
|---|--------|------|------|
| 4.3.1 | 列表 | `GET /api/executions/tasks` | 支持 page/page_size/status/source_type/source_id/keyword |
| 4.3.2 | 详情 | `GET /api/executions/tasks/{id}` | 含 task + steps，Runbook/Agent 字段按模式返回 |
| 4.3.3 | 日志查询 | `GET /api/executions/tasks/{id}/logs?step_id=` | step_id 必填，返回脱敏日志；前端已封装（`web/src/api/execution-resources.ts` `listTaskLogs`）并在任务详情步骤行「查看」入口展示；SSE 日志流已落地（W2a） |

### 4.4 前端与 E2E 覆盖

| # | 检查项 | 预期 |
|---|--------|------|
| 4.4.1 | 执行页 `/executions` | 列表、详情、CONFIRM、同步执行、Runbook/dry-run 和深链可用 |
| 4.4.2 | 前端能力边界（拒绝/Agent/日志/专项测试） | 前端拒绝操作已落地（2026-12-07）；Agent/Medium/Spec 管理 UI 已落地（`/executions/resources`）、日志查看与 SSE 日志流已落地（W2a）、`execution-resources.ts` Agent 封装已存在；独立 Execution 前端 Vitest 仍缺 |
| 4.4.3 | Dashboard 最近执行 | 与 API 一致，点击可跳转 |

`e2e-execution.ps1` 只覆盖 processing alert、restart pending_confirm、CONFIRM、模拟 success 和三类 Alert 时间线；`e2e-runbook.ps1` 覆盖 Runbook 多步 dry-run。二者不覆盖拒绝、low、步骤失败、日志、adapter、完整 UI 或 Agent。

---

## 5. Dashboard 首页驾驶舱

**权限**：`app:dashboard:read`（migration 0013）
**API**：`GET /api/dashboard/summary`；契约：`ops/dashboard-contract.md`

### 5.1 聚合字段

| # | 字段 | 预期 |
|---|------|------|
| 5.1.1 | `alerts.active_total / p0 / p1` | 只排除 closed；recovered 和 silenced 仍可能计入，不与“仅 firing”混淆 |
| 5.1.2 | `executions.pending_confirm` | 与待确认任务数一致 |
| 5.1.3 | `executions.recent` | 最近最多 10 条，按 created_at DESC，不限 success |
| 5.1.4 | `assets.applications / resources` | 与注册表总量一致；当前无数据范围过滤 |
| 5.1.5 | `runbooks.total / enabled` | 与模板总数/启用数一致，推荐模板不直接包含在 summary |
| 5.1.6 | `processing_alerts` | 最多 5 条，按 last_seen_at DESC，包含 new/acknowledged/processing，不是仅 processing |

### 5.2 容错与降级

| # | 检查项 | 预期 |
|---|--------|------|
| 5.2.1 | 单项统计失败 | 其他块继续返回，失败块为 0/空数组 |
| 5.2.2 | 降级可观测性 | 响应带 degraded 数组列出失败块名（批次 W4a），真实 0 与降级 0 可区分，前端依此渲染降级态；健康评分输入降级时 health_score=-1/score_degraded=true 语义"不可评"。仍不得把非降级块的 0 当作依赖健康证明 |
| 5.2.3 | 数据范围 | team 范围用户对比 admin 的 summary/ai-focus/resource-trends | 批次 2 起**告警派生块按归属账号 owner_team 收窄**（active_total/P0/P1/processing_alerts/health_score 告警输入/ai-focus 输入/trends Top-N；AIFocus 缓存按范围指纹隔离）；执行/变更/事件/资产计数不过滤（后续切片），不能推断聚合已全模块隔离 |

### 5.3 前端聚合与降级

| # | 检查项 | 预期 |
|---|--------|------|
| 5.3.1 | 指标卡与跳转 | 活跃/P0/P1/待确认/资源/平台状态正确，可跳转对应模块 |
| 5.3.2 | Runbook 推荐 | 取前 3 条提示告警分别推荐，每组最多 3 个模板；单条失败不影响其他组；最近 Runbook 执行最多 5 条 |
| 5.3.3 | 最近执行 | 展示最近任务，点击 `/executions?task_id=` |
| 5.3.4 | Readiness | `/version` 与 `/readyz` 独立加载，展示版本、环境、运行时长和 ok/down/degraded |
| 5.3.5 | summary 整体失败 | 指标显示 `—`，最近执行和推荐为空；当前没有专门错误 Alert |
| 5.3.6 | 刷新 | 并行重取 summary 和健康信息，状态与错误不混淆 |

### 5.4 验证覆盖

- 单元测试覆盖正常聚合和 Alert 块失败；Handler 覆盖未登录、权限不足和成功响应。
- `e2e-identity-access.ps1` 只以 viewer 调用一次摘要，不逐项验证字段、降级或 UI。
- 专用 `e2e-dashboard.ps1` 与 degraded 语义 Vitest（`dashboard/composables/metricCardsLogic.spec.ts`）已于 2026-12-07 落地（脚本执行记录留 dev）；processing_alerts 排序/状态、全部块失败、推荐组装和页面跳转仍需专项验收。

---

## 5A. Audit 审计中心

**权限**：`app:audits:read`（migration 0009，默认绑定 admin）
**API**：`GET /api/audits`；契约：`ops/audit-contract.md`

### 5A.1 查询与权限

| # | 检查项 | 操作 | 预期 |
|---|--------|------|------|
| 5A.1.1 | 认证与授权 | 分别使用无 Token、无审计权限和 admin 请求列表 | 分别为 401、403 和成功；migration 0009 只默认绑定 admin，其他角色需单独授权 |
| 5A.1.2 | 精确筛选 | 分别传 resource_type/resource_id/user_id/action，另试资源 ID 子串 | 条件均按相等匹配；子串不会变成模糊搜索，不能相信输入框提示而误判 |
| 5A.1.3 | Trace 筛选 | 对同一请求的多个写操作使用 trace_id 查询 | 精确匹配 `payload.trace_id`，与本次响应顶层 trace_id 区分；无 Payload Trace 的记录不被误命中 |
| 5A.1.4 | 分页与排序 | 构造多页数据，传 page_size=1000 并检查时间相同记录 | 每页最多 100 条，按 created_at DESC、数据库 id DESC 排序；`total` 是筛选总数，`items` 只含当前页 |
| 5A.1.5 | 响应字段 | 检查普通、系统/匿名及空 IP/UA 记录 | 审计 id 为 UUID，created_at 为 Unix 秒，payload 为对象；空 user_id/ip/user_agent 可省略 |
| 5A.1.6 | 数据范围 | 给非 all 数据范围角色只授 app:audits:read 后查询跨团队记录 | 当前只做静态 RBAC，不按业务对象数据范围过滤；不得把 Alert/Asset 的专用校验套用到 Audit |

### 5A.2 写入、认证审计与完整性

| # | 检查项 | 操作 | 预期 |
|---|--------|------|------|
| 5A.2.1 | 真实资源目录 | 按 `application/resource/match_rule/resource_relation/asset_sync_batch`、`identity_user/identity_role`、`integration_account`、`observability_query`、`inspection_*` 等实际类型查询 | 能按对应模块真实类型和 action 检索；完整目录以 Audit 契约为准，不使用 `asset` 等臆造类型替代 |
| 5A.2.2 | best-effort | 让审计仓储写失败后分别执行业务写操作和 Alert CES 轮次 | 按当前主要调用点，业务结果不被审计失败回滚；CES 先提交同步状态再独立写审计，不是同事务 |
| 5A.2.3 | IP/UA 与 Payload | 检查标准模块 recorder 产生的记录，并核对敏感值 | 当前标准 recorder 不传 IP/UA，字段通常为空；服务端无通用 Payload 脱敏，写入方不得保存凭据、Token、完整 Prompt 或原始敏感日志 |
| 5A.2.4 | 认证审计分离 | 完成本地/外部登录、refresh、logout 后分别查两类接口 | `/api/identity/admin/auth-audits` 可查认证事件；`/api/audits` 不包含 login/refresh/logout，当前 `/audits` 页面也不是统一认证审计视图 |
| 5A.2.5 | 完整性边界 | 检查可用 API、表结构和保留机制 | 无修改/删除操作审计的 HTTP API；同时没有哈希链、WORM、签名、保留或归档策略，不宣称存储级不可篡改或永久保留 |

### 5A.3 前端明细、聚合与导出

| # | 检查项 | 操作 | 预期 |
|---|--------|------|------|
| 5A.3.1 | 明细与详情 | 组合筛选、翻页、点击资源/用户/Trace，打开详情并复制 Trace | 页面通过 `audit.ts` 精确查询，详情展示结构化 Payload；敏感键掩码只影响显示，不能据此推断 API/数据库已脱敏 |
| 5A.3.2 | 指标卡口径 | 在筛选总数大于当前页条数时比较四张卡 | 总卡使用筛选 `total`；Alert/Execution/AI 卡只统计当前页，数值口径不同，不要求分类卡总和等于 total |
| 5A.3.3 | 三类聚合 | 构造跨页同资源/用户/Trace 数据并切换页码和 page_size | Resource/User/Trace 只聚合当前页；跨页记录不会自动合并，不能当作服务端全量统计 |
| 5A.3.4 | NO_TRACE | 混合有 Trace 和无 Trace 的当前页记录 | 无 Trace 记录进入本地 `NO_TRACE` 占位组；该值不是真实 Trace，不应作为链路查询依据 |
| 5A.3.5 | 服务端全量导出（批次 F6a） | 准备超过 1000 条同筛选记录并导出（浏览器端旧上限场景的回归） | `GET /api/audits/export` 流式导出**无行数硬顶**：全部行写出、行序与列表 API 一致（created_at DESC）；文件带 UTF-8 BOM+CRLF；敏感键递归掩码 `******`；末行 `# export_completed rows=N` 完成标记——缺失即中断的部分导出；治理审计 `audit_export` 含行数与 completed；时间列为 UTC 格式（与浏览器端 locale 差异如实登记） |
| 5A.3.6 | 类型快捷选项 | 分别用页面下拉和 API 查询 Asset、Identity、Integration、Observability、Inspection 模块记录 | 页面下拉已按契约 §5 真实写入目录分组（2026-12-04 对齐）：资产选 `application`/`resource` 等、身份选 `identity_user`/`identity_role`、接入选 `integration_account`、观测选 `observability_query`、巡检选 `inspection_*`，所选类型与 API 精确查询结果一致 |
| 5A.3.7 | 权限体验 | 无权限用户直接访问 `/audits` | 页面路由可进入但后端返回 403 并提示，不出现越权数据；动态菜单已落地（1.2.10），本项验证的是直接 URL 访问的后端 RBAC 兜底语义 |

### 5A.4 验证覆盖

- `operation_service_test.go` 只覆盖 Record、自动 Trace 注入和 Trace 查询命中/未命中；当前没有 Audit Handler、真实 GORM 仓储、分页上限或 401/403 专项测试。
- 专用 `e2e-audit.ps1` 已落地（覆盖写操作审计产生、resource_id 精确检索、page_size 硬上限 100、分页元数据精确、trace_id 闭环与 payload 脱敏，live 执行留 dev）；`e2e-identity-access.ps1` 等另含跨模块审计断言，但仍不覆盖上述全部查询和页面边界。
- Audit 前端 Vitest 已落地（`audits/resourceTypes.spec.ts`、`audits/useAuditExport.spec.ts`）；当前页聚合、分类卡、`NO_TRACE` 展示、服务端全量导出（5A.3.5 完成标记/掩码/治理审计）及脱敏展示仍需专项验收。

---

## 6. Identity 认证与权限校验

### 6.1 权限矩阵（admin 应具备）

执行到目标迁移版本后再核对权限；只跑到早期版本不代表后续权限种子已齐全。2026-12-17 起迁移 `0118_repair_admin_superset` 会把当前已种子权限、数据范围和 AI 工具权限幂等补齐到内置 admin 角色，用于修复历史环境授权漂移；它不解锁/重置用户，也不替代后续新增权限迁移继续显式绑 admin。

| 资源 | 权限 code | 典型 API |
|------|-----------|----------|
| identity.profile | `app:identity.profile:read`、`app:identity.profile.roles:read` | `/api/identity/me*` |
| identity.roles / permissions | `app:identity.roles:read`、`app:identity.permissions:read` | `/api/identity/roles`、`/permissions` |
| identity.users | `app:identity.users:read`、`app:identity.users:create` | `/api/identity/admin/users*` |
| identity.external_identities | `app:identity.external_identities:create` | 外部身份预置与 LDAP/AD 导入 |
| identity.data_scopes / ai_tool_permissions | `app:identity.data_scopes:read`、`app:identity.ai_tool_permissions:read` | 数据范围与 AI 工具权限字典、角色绑定查询 |
| identity.access_control | `app:identity.access_control:write` | 用户角色及三类角色授权 PUT |
| identity.auth_audits | `app:identity.auth_audits:read` | `/api/identity/admin/auth-audits` |
| identity.authorization | `app:identity.authorization:execute` | `/api/identity/authorize` |
| alerts | `app:alerts:read/acknowledge/update/close/silence/ingest` | `/api/alerts/*` |
| assets | `app:assets:read/write` | `/api/assets/*` |
| runbooks | `app:runbooks:read/create/update/delete` | `/api/runbooks/*` |
| executions | `app:executions:read/create/confirm/execute` | `/api/executions/*` |
| dashboard | `app:dashboard:read` | `/api/dashboard/summary` |
| audits | `app:audits:read` | `/api/audits` |

### 6.2 自动化脚本的实际覆盖

`e2e-identity-access.ps1` 只证明以下主链路，不得扩大为全部 Identity E2E：

| 覆盖项 | 预期 |
| --- | --- |
| admin 登录、创建本地用户 | 返回业务用户 ID，不返回密码哈希 |
| viewer 查询与 manual 绑定 | 绑定来源为 `manual` |
| viewer 登录与 Dashboard 读取 | 请求成功 |
| viewer 越权修改用户角色 | `403 PERMISSION_DENIED` |
| 用户角色审计 | 可查询 `identity_user / set_user_roles` |

该脚本不覆盖 refresh/logout、Redis JTI 轮换/吊销、LDAP/OAuth、认证审计查询、角色权限/数据范围/AI 工具权限写接口和前端 UI。这些项目按 6.3、6.4 单独验收。

### 6.3 负向与运行时用例

| # | 场景 | 操作 | 预期 |
|---|------|------|------|
| 6.3.1 | 未登录 | 无 Bearer 访问受保护 API | `401 UNAUTHENTICATED` |
| 6.3.2 | 无权限用户 | 登录后访问 `GET /api/dashboard/summary` | `403 PERMISSION_DENIED` |
| 6.3.3 | Webhook 无 Token | ingest 不带 token | 拒绝，不创建告警 |
| 6.3.4 | 越权写 | 无 `assets:write` 创建资源 | `403` |
| 6.3.5 | 越权执行 | 无 `executions:execute` 触发 execute | `403` |
| 6.3.6 | 统一认证失败 | 分别使用不存在用户、错误密码、disabled/locked 用户登录 | 均不泄露账号存在性，按认证失败处理 |
| 6.3.7 | 登录限流/IP 白名单 | 超过限流阈值；从白名单外 IP 调用登录/refresh | 分别 `429 RESOURCE_EXHAUSTED`、`403 PERMISSION_DENIED` |
| 6.3.8 | 网关级入口限流（批次 5） | `server.rate_limit.enabled=true` 后单 IP 超过 `requests_per_window`/`window_s` 窗口阈值调用任意 `/api` | 超限请求 `429 RESOURCE_EXHAUSTED` 且带 `Retry-After` 头；`/healthz`/`/readyz`/`version` 探针不受限；Redis 故障时放行（fail-open）并留 Warn 日志；与登录限流叠加互补 |
| 6.3.9 | Prometheus 指标导出（批次 6；批次 Z5 起流式同口径） | 抓取 `GET /metrics`；触发若干 `/api` 请求、一次 AI 分析（含一次流式 chat）、一次执行终态 | 端点 200 且含 `aiops_http_requests_total`（path 为路由模板非原始路径）、`aiops_db_pool_*`、`aiops_ai_calls_total`、`aiops_execution_tasks_total`；Go runtime 指标随 client_golang 默认导出。`aiops_ai_calls_total` result 取值 `success/failed/aborted`——流式 chat（streamOnce/nativeStreamOnce）与非流式同口径按 HTTP 尝试计数，客户端中断/父级取消归类 `aborted` 不污染 provider 失败率；流终止帧携带 usage 时上报 `aiops_ai_tokens_total{kind=prompt/completion}`；批次 G7 起非流式路径同口径——usage 携带拆分时按 prompt/completion 上报，仅 total 时回退 `kind=total` 无双计 |
| 6.3.10 | Loki/ES 日志适配器（批次 7c/7d） | 配置含 base_url 的 loki/elasticsearch 账号后执行日志搜索；keyword 含查询操作符字符 | 返回真实后端日志（无 fake=true 标签）；操作符按字面匹配不产生语法注入；401 凭证错误显式返回不静默空 |
| 6.3.11 | 执行回滚编排（批次 8） | failed agent 任务（部分步骤含可执行 rollback_plan）发起回滚→确认→执行 | 逆序物化 rollback 相位步骤；仅含 command_spec_id 的步骤自动执行；CONFIRM 后 agent 逐步 lease；全成功 rolled_back、任一失败 rollback_failed；放弃回 failed 且可重发；viewer 403 |
| 6.3.12 | cloud_run_command 平台直连（批次 9） | cloudrun worker 启用 + cloud_run_command 介体绑华为账号 + 任务 parameters.instance_id 指定目标 | worker 提交 COC 预注册脚本并轮询回写；工单/实例 FINISHED 步骤成功；ABNORMAL 步骤失败 fail-fast；缺 instance_id 直接失败；回滚步骤同路径编排；模拟/自测未经真实云实例（httptest 语义钉扎） |
- 6.3.13 Agent Token 生命周期（批次 10）：`exec_agent_token` 鉴权唯一事实源；30 天 TTL+心跳内主动轮换（7d 窗口/72h 宽限/1h 节流）+显式吊销幂等 API；agent 原子持久化先落盘后切换；明文仅注册/轮换响应各出现一次。契约 ops/execution-agent-contract.md §4.4。
- 6.3.14 kubernetes_pod 平台直连 exec（批次 11）：手写 v4.channel.k8s.io 协议客户端+静态 kubeconfig 解析（Vault 链）；流式日志双层脱敏行聚合；pod 死亡=流中断=失败、孤儿执行 timeout*2+300s 收敛语义登记契约 §kubernetes_pod。
- 6.3.16 跨介体 DAG 编排（批次 13）：模板层 depends_on（step_order 序引用）写时校验环/未知/自引用/重复；legacy 无声明模板线性链合成行为零变化；跨介体钻石 DAG 并行派发（依赖门+fail-fast 门+drain 终态）；CAS 认领去重+任务级互斥终态 exactly-once；回滚逆拓扑序+逐步介体继承串行链；执行详情依赖/介体列+模板编辑器依赖输入；边界如实登记（并行宽度无限流/单进程互斥语义/图形化编辑器非目标）。
- 批次 14A pgvector（可选增强默认关闭）：`ai.embedding_model` 配置后——记忆案例嵌入写入（`embedded_at` 非空）、向量召回补足结构化缺口、pgvector 扩展缺失时迁移不阻塞且检索降级关键词。**首次启用前须真实 pgvector 实例+嵌入供应商联调**。
- 批次 14B OpenTelemetry（默认关闭）：`telemetry.enabled=true` + collector——trace_id 变 32-hex 且与链路后端同键、traceparent 跨系统链接、GORM/AI 出站 span 可见。**首次启用前须真实采集端联调**。
- 6.3.15 database_readonly 平台直连只读 SQL（批次 12）：数据库原生 READ ONLY 事务内核级强制（非关键词黑名单）；{name} 占位编译位置参数驱动级绑定（注入构造上不可能）；三层类型感知脱敏（列类型/列名/内容模式）先于三层截断（500 行/4KB 单值/256KB 总量）；read_only_violation 失败显著呈现且 vendor_execution.error_kind 结构化；未经真实实例联调如实登记契约 §database_readonly。
| 6.3.8 | 未预置外部身份 | 即使用户名与本地账号相同，也使用未绑定 external_subject 登录 | 不自动开户、不自动绑定、不签发 token |

### 6.4 会话、外部身份与授权管理

| # | 检查项 | 操作与预期 |
| --- | --- | --- |
| 6.4.1 | Redis refresh 轮换 | refresh 后旧 JTI 失效、新 TokenPair 可用；dev 无 Redis 的 Noop 结果不计入此项 |
| 6.4.2 | Logout | 当前 refresh token 不可再换发；既有 access token 是否仍可用按 TTL 边界说明，不误判为即时吊销 |
| 6.4.3 | LDAP/AD 导入 | 连接、OU 浏览、预览、勾选/整 OU 导入、角色绑定和逐条结果符合契约；`attr_subject` 与登录配置一致 |
| 6.4.4 | OAuth state | state 与 provider/IP/UA 绑定且只能消费一次；错误 state 不换发 token |
| 6.4.5 | 用户角色来源 | PUT 只替换 manual；ldap_import、external_group 绑定保留且不重复写成 manual |
| 6.4.6 | 三类角色授权 | 权限、数据范围、AI 工具权限均可全量替换和清空；无效引用返回 `NOT_FOUND`，对应审计动作可查询 |
| 6.4.7 | 数据范围调用点 | 分别验证动态对象校验和查询过滤；不得仅凭绑定数据范围就认定所有列表已隔离 |
| 6.4.8 | 认证审计 | 本地/外部/OAuth/refresh/logout 成功与失败事件可按用户、provider、event、result 分页查询 |

### 6.5 前端路由与页面

| # | 检查项 | 当前预期 |
|---|--------|----------|
| 6.5.1 | 未登录直链 | 重定向 `/login` |
| 6.5.2 | 无权限直链 | API 返回 403，权限管理页保留结构、提示并禁用操作，不白屏 |
| 6.5.3 | 静态菜单边界 | 动态菜单已落地（见 1.2.10）：viewer 无权限项隐藏、组内全隐藏整组不渲染、加载失败 fail-open；菜单过滤是导航层，直接 URL 访问由后端 RBAC 兜底（6.5.2 语义） |
| 6.5.4 | 前端 Token 存储 | ~~当前 access/refresh token 会进入 localStorage~~ 2026-12-04 起认证迁移 httpOnly cookie 双通道（ops/auth-contract.md §7），localStorage 不再落 token，仅存非敏感用户快照 |

---

## 7. 推荐验收顺序（自动化）

按依赖关系依次执行，全部 `PASS` 即主链路通过：

```powershell
# 1. 环境
docker compose -f deployments/docker-compose.yml -f deployments/docker-compose.dev.yml up -d
go run ./cmd/migrate

# 2. 告警主链路
.\scripts\e2e-alert.ps1

# 2.1 CES 告警拉取（fake provider，migration 0046；非生产环境才允许 auth_type=none）
.\scripts\e2e-alert-sync.ps1

# 3. 资产匹配（独立 RunId，可重复跑）
.\scripts\e2e-asset.ps1

# 3.1 云资源同步（fake provider，migration 0023）
.\scripts\e2e-asset-sync.ps1

# 3.2 真实 CES 账号对账（可选，不进 CI；需真实 AK/SK 与 CES 只读权限）
#     用于核对平台同步数量与 CES 控制台"全部资源"总数，验证 hybrid 增强是否命中。
#     hybrid 只要任一增强失败，批次状态就必须为 partial，且 summary 需要带 enrichment_failed_count。
#     推荐通过环境变量提供凭据，或运行脚本后按提示交互输入 SecretKey，避免密钥进入命令行历史。
#     $env:HUAWEI_ACCESS_KEY="AKXXX"; $env:HUAWEI_SECRET_KEY="SKXXX"
#     $env:HUAWEI_PROJECT_ID="0xxx"; $env:HUAWEI_REGIONS="cn-south-1"
#     .\scripts\e2e-asset-sync-real.ps1

# 4. Runbook 推荐 + 多步执行 + 时间线回写
.\scripts\e2e-runbook.ps1

# 5. 简单执行任务（可选）
.\scripts\e2e-execution.ps1 -AlertId <processing_alert_id>

# 6. Identity：本地用户、viewer manual 角色绑定、403 与 set_user_roles 审计
.\scripts\e2e-identity-access.ps1

# 6.1 数据范围过滤（批次 2）：team 范围用户告警列表/Dashboard 收窄（DB 种子+API 断言）
.\scripts\e2e-datascope-alerts.ps1

# 7. AI 运维助手（migration 0049 / 0050；建议先配置类型 b provider）
.\scripts\e2e-ai-assistant.ps1

# 7.1 AI 相似案例记忆（migration 0051；需要一个未降级的模型回答）
.\scripts\e2e-ai-memory.ps1

<!-- 批次 N6 起脚本同时覆盖：cases 列表 status/user_id 过滤、offset 分页、非法 limit 400；批次 J6 起覆盖 9.9.5 跨用户隔离（第二用户绑 admin 角色提问同上下文，零 memory_case 命中） -->

# 7.2 AI 知识管理（migration 0052 / 0054；脚本自带本地 mock 模型，需 dev 环境）
.\scripts\e2e-ai-knowledge.ps1

<!-- 批次 N6 起脚本同时覆盖：viewer 角色无写权限 403、低效条目命中 5 次且 useful_count=0 经 invalid 反馈自动停用 -->

# 7.2.1 AI 工具管理面专项（9.7.16：Provider CRUD 生命周期/密钥掩码保留、直接 invoke 正负路径与审计、viewer 角色工具绑定与恢复）
.\scripts\e2e-ai-tooling.ps1

# 7.3 AI 流式对话与取消（migration 0049 / 0050；脚本自带本地 mock 模型，需 dev 环境）
.\scripts\e2e-ai-stream.ps1

# 7.4 AI Agent Loop（migration 0049 / 0056；需要一条 active 告警，脚本自带本地 mock 模型；
#     同时覆盖 accounts.list + resources.list 上下文发现分支）
.\scripts\e2e-ai-agent-loop.ps1

# 7.5 AI 规则体检（migration 0055/0062；脚本自带本地 mock 模型和 fake huawei 账号，批量体检由单测覆盖）
.\scripts\e2e-ai-rules.ps1

# 7.6 AI 证据快照（migration 0060；本地 mock + Docker PostgreSQL，比对模型输入与 payload hash）
.\scripts\e2e-ai-evidence.ps1

# 7.7 RDS for PostgreSQL 历史会话（migration 0061；传长事务告警 ID，使用现有真实云账号）
.\scripts\e2e-postgres-history.ps1 -AlertId <long-transaction-alert-id>

# 8. Dashboard / Audit API 抽检
# curl -H "Authorization: Bearer <token>" http://127.0.0.1:8080/api/dashboard/summary
# curl -H "Authorization: Bearer <token>" "http://127.0.0.1:8080/api/audits?page=1&page_size=100&resource_type=alert"
# Audit 专用 E2E：.\scripts\e2e-audit.ps1（2026-12-07 起；写操作审计产生/精确检索/分页元数据/trace 闭环/脱敏）；跨页聚合、类型快捷选项与服务端全量导出（5A.3.5）按 5A 专项验收
```

---

## 8. 验收结论模板

| 模块 | API | E2E 脚本 | UI | 权限 | 结论 |
|------|-----|----------|-----|------|------|
| 告警接入 | ☐ | `e2e-alert.ps1` ☐ | ☐ | ☐ | ☐ 通过 / ☐ 阻塞 |
| 资产匹配 | ☐ | `e2e-asset.ps1` ☐ | ☐ | ☐ | ☐ |
| Runbook 推荐 | ☐ | `e2e-runbook.ps1` ☐ | ☐ | ☐ | ☐ |
| 执行记录 | ☐ | `e2e-runbook.ps1` ☐ | ☐ | ☐ | ☐ |
| Dashboard 摘要 | ☐ | 手工/API ☐ | ☐ | ☐ | ☐ |
| Identity 认证与权限 | ☐ | 用户角色主链路 `e2e-identity-access.ps1` ☐；其余专项 ☐ | ☐ | ☐ | ☐ |
| AI 运维助手 | ☐ | `e2e-ai-assistant.ps1` / `e2e-ai-memory.ps1` / `e2e-ai-knowledge.ps1` / `e2e-ai-stream.ps1` / `e2e-ai-agent-loop.ps1` / `e2e-ai-rules.ps1` / `e2e-ai-tooling.ps1` / `e2e-ai-evidence.ps1` / `e2e-postgres-history.ps1` ☐ | ☐ | ☐ | ☐ |
| Audit 审计中心 | 精确筛选/分页 ☐ | 跨模块审计断言 ☐；`e2e-audit.ps1` ☐ | 明细/当前页聚合/服务端导出完成标记 ☐ | 401/403/静态 RBAC ☐ | ☐ |
| 权限校验 | ☐ | 负向用例 ☐ | ☐ | ☐ | ☐ |

**签字**：验收人 ______　日期 ______　环境 ______（dev/staging/prod）

---

## 9. 云厂商只读接管与观测智能体验收（P1+）

本节用于 P1+ 收口验收，不影响 P0 闭环验收。验收前建议先读 `docs/AI运维平台整体流程与调用关系.md`，确认账号接入、观测查询、巡检证据、建议转执行与审计之间的调用关系。

### 9.1 Integration 接入账号

| # | 检查项 | 操作 | 预期 |
|---|--------|------|------|
| 9.1.1 | Provider/auth 与创建 | 分别创建华为 AK/SK、agency、SigNoz api_token、Prometheus 非 none，并试不兼容组合 | 合法组合返回 `acc-...` 和 `has_credential=true`，不返回 credential/密文/指纹/ref；缺字段或不兼容组合为 400，custom provider 被拒绝 |
| 9.1.2 | 字段级检查 | 对各 Provider 调 `POST .../:account_id/check`，再构造缺 region/token/base_url 场景 | checker 真实探测已部分落地（2026-12-04 起：signoz `/api/v1/version`、prometheus buildinfo、华为 AKSK CES ListMetrics；批次 N5a 华为 agency IAM token；批次 7c/7d loki `/ready`、elasticsearch 根端点；批次 F6b zabbix 双跳）；华为 none 与 prometheus/loki none 无 base_url 仍为材料校验占位，ok 不代表每项 capability 可用。checker 失败结果落库后 HTTP 仍可为 200 + OK，必须看 `data.status=failed` 和脱敏 message；disabled 为 412 |
| 9.1.3 | 权限与数据范围 | 分别缺少 read/create/update/delete/check 调对应接口，并用非 all 数据范围账号列表 | 对应 401/403 语义正确；五个权限独立。当前只有静态 RBAC，不按 owner_team/region 自动过滤 |
| 9.1.4 | 审计 | 创建/更新/删除/检查后查 `resource_type=integration_account` | 可查同名 action，Payload 无凭据；审计在业务事务后 best-effort，模拟写失败不回滚业务，业务成功不等于审计必达 |
| 9.1.5 | 更新与凭据保留 | 省略 credential、传空对象、替换凭据，并切换到 none | 前两者保留，非空替换；无清空语义，切 none 不删除旧密文。provider 更新会校验凭据并刷新默认 capabilities，页面则禁用 provider 编辑 |
| 9.1.6 | 禁用、删除与事务 | 先 enabled=false 调检查，再 DELETE 并查详情、列表、密文和历史 | 禁用保留凭据且检查 412；删除将账号软删除并 enabled=false、密文硬删除，详情 404、列表排除；capabilities/检查历史保留，无恢复接口 |
| 9.1.7 | 列表与详情 | 使用 provider、enabled、keyword 和分页查询 | keyword 对 name/account_id/owner_team ILIKE；每页最多 100，created_at DESC；返回当前 capabilities 和最近 last_check_status，无检查历史 API |
| 9.1.8 | capabilities 口径 | 新建及分别执行 ok/failed 检查后核对 capabilities | 三类 Provider 默认值符合契约；空结果会补默认声明，failed 也可能保留默认声明，不能记为在线能力实测通过 |
| 9.1.9 | extra_config 与历史默认 | 新建省略/传 `{}`、编辑保留或清空、输入敏感键/非法 region_projects；核对 0024/0029 | 新华为默认 native（native-first N3 翻转），其他为 `{}`；更新省略保留、`{}` 恢复默认 native；敏感键和非法映射拒绝。历史空配置华为由 0029 回填 native，与新账号默认一致 |
| 9.1.10 | 前端边界 | 检查筛选、编辑凭据、agency、检查失败提示和同步按钮 | 页面无关键字/agency 凭据字段/检查历史/凭据清空；provider 编辑禁用。status=failed 仍显示成功 Toast，必须以 status 为准；同步按钮由 Asset 后端再校验 |
| 9.1.11 | 密钥与外部引用 | 使用正确/错误版本解密，检查 external_ref 和轮换路径 | AES-GCM 往返正确，版本不匹配拒绝；当前只有当前密钥，无多版本解密、外部 Secret Manager 或在线重加密流程，不能只改 key/version 认定轮换完成 |
| 9.1.12 | 前端专项 | 运行华为配置纯函数及页面交互验收 | region/region_projects 解析、转义、未知 key 保留正确；现有 Vitest 不覆盖完整页面、agency、检查失败 Toast 或凭据生命周期 |

`e2e-integration.ps1` 只使用 `huawei_cloud + auth_type=none` 覆盖创建、列表/详情、检查 ok、更新、viewer 创建 403 和删除。它不覆盖真实凭据或网络、AK/SK/agency/api_token、检查 failed、keyword、审计断言、软删除密文核查或完整 UI；脚本 PASS 不能替代 9.1.1–9.1.12 的专项验收。

### 9.2 Observability 查询与证据账本

| # | 检查项 | 操作 | 预期 |
|---|--------|------|------|
| 9.2.1 | 权限与账号解析 | 无 Token/无权限调用四类接口；使用 deleted/disabled 账号、provider 不匹配和非 all 数据范围账号 | 未认证 401、无权限 403；删除 404、禁用 412、provider mismatch 400。公共接口只有静态 RBAC，不按 owner_team/region 自动隔离 |
| 9.2.2 | 指标通用约束 | 调整 from/to/period，尝试超 7 天、超 1440 点，并在公共请求传 project_id | 公共窗口最长 7 天，period 默认 60、平台最小 10，超限 400；2026-12-04 起公共请求体支持可选 `project_id` 逐请求覆盖（显式优先于账号/region_projects 解析） |
| 9.2.3 | 真实 CES 指标约束 | 使用 AK/SK 账号分别测试未知 region、缺 namespace/dimensions、超过 4 维、period=10 及合法 CES 枚举 | 非法输入返回 400 且不发云端请求；period=10 通过平台通用下限后不会按 10 发端云，华为适配层向上归一到 CES 枚举 60，filter 仅 average/avg/max/min/sum/variance/var。unit 优先 Provider 返回，未登记推断为空，不臆造 |
| 9.2.4 | Provider 支持矩阵 | 分别用华为 none/AK/SK/agency、SigNoz、Prometheus 调 metrics/logs/traces/topology | 华为 none 全 fake；AK/SK 指标真实、logs 配置 LTS 组/流后真实、traces/topology 配置 APM 数字 ID 后真实（均 2026-12-04 起，未经真实账号验收）；agency 不降级 fake；SigNoz 配置 `base_url` 后 logs/traces/metrics/topology 真实（metrics/topology 2026-12-04 起接入，topology 为 trace 派生采样上限 1000，均未经实例实测校准），未配置凭据引用时回退 fake（`fake=true`）；Prometheus 配置 `base_url` 后 metrics/告警规则真实（2026-12-04 起，未配置回退 fake） |
| 9.2.5 | 日志与证据脱敏 | fake 查询带 keyword，分别传默认/limit=500/501 | 默认 100、最大 500，超限 400；响应为摘要，evidence.summary 只含 has_keyword/keyword_len/keyword_hash，无 keyword 原文；华为 LTS 日志 2026-12-04 起接入（trace_id 本地过滤、level 空值、line_num 启发式时间戳均如实登记，未经真实账号验收） |
| 9.2.6 | 链路查询 | 传 service/operation/trace_id/error_only/min_latency，limit 分别取默认/1000/1001 | 默认 50、最大 1000，超限 400；fake error_only 只生成模拟错误 Span，不记为真实 APM 验证。华为 APM（2026-12-04 起）：service 非空显式失败、span 无服务名留空、单页不分页，未经真实账号验收 |
| 9.2.7 | 运行时拓扑 | 省略 account_id 后查询，再传完整参数并对比 CMDB 拓扑 | account_id/from/to 必填；返回 nodes/edges/error_rate/P95/evidence_id，无 P99；与 `/assets/topology` 的注册表关系图不混用。SigNoz 真实拓扑为 trace 派生（2026-12-04 起）：application_id 不过滤、采样截断缺边如实登记 |
| 9.2.8 | 普通证据落库 | 分别查询 Metrics 和 Logs，检查 obs_evidence_ref，并模拟证据 Create 与审计失败 | 普通 Metrics 有 query_params/window/collected_at 但 payload=NULL，Logs 以 summary 为主；生产证据保存失败终止查询，审计失败 best-effort，不混淆两种失败策略 |
| 9.2.9 | AI 快照 fail-closed | 对 SnapshotRequired 指标检查 collecting → SaveSnapshot → 模型输入，并模拟存储失败 | 只有定稿保存成功才转 ok 并作为支持性证据；OK 快照失败会清 metrics/evidence_id，非 OK 可留失败追踪但不能作为支持引用。普通 evidence_id 不代表存在 payload |
| 9.2.10 | 审计动作 | 完成四类公共查询及内部 resources/alerts 调用后查操作审计 | `observability_query` 包含 metrics_query/logs_search/traces_query/topology_get/resources_list/alerts_list，resource_id 为 evidence_id，Payload 无凭据和原始云端响应 |
| 9.2.11 | 前端边界 | 检查账号加载、指标多序列、日志/链路 limit、拓扑和证据 ID | 只取前 100 个 enabled 账号，指标只显示首条序列，Logs=100/Traces=50；无证据详情抽屉。现有 Vitest 只覆盖指标参数和 AI 上下文 |
| 9.2.12 | 无公共内部能力路由 | 请求 resources、alert rules、RDS 历史和 evidence 详情的推测路径 | 这些属于内部 Port/AI/Asset 能力，不存在对应公共 Observability 路由；不能用 QueryService 方法存在推断 HTTP 已完成 |

`e2e-observability.ps1` 只覆盖 `huawei_cloud + none` 的四类 fake 查询与 evidence_id，不覆盖真实 CES、权限负向、审计、证据落库失败或详情。`e2e-ai-evidence.ps1` 使用 fake 指标 + 本地 mock 模型 + Docker PostgreSQL，验证模型输入与定稿 payload 的规范化 SHA-256 一致，也不是实际 CES 验收。真实指标需使用独立只读账号单独验收，当前没有专用真实指标 E2E 脚本。

### 9.3 Inspection 巡检中心

| # | 检查项 | 操作 | 预期 |
|---|--------|------|------|
| 9.3.1 | 策略校验与元数据 | 创建缺少 account_id/checks、未知 check、未知 application_id 和合法策略 | 非法输入 400；合法策略 enabled 默认 true、agent_profile=sre_default。schedule 由定时 worker 执行（2026-12-04 起；2026-12-17 起 inspection.scheduler_enabled 面向单实例默认启用，显式 false 关闭）；notify 绑定在建议生成/采纳/忽略时真实发送（批次 3.5d/2026-12-08，默认关闭）；agent_profile 仍仅是元数据，不驱动模型选择（AI 分析双路径见 9.3.6） |
| 9.3.2 | 策略 CRUD 与权限 | 验证列表/详情/部分更新/启停/删除，以及 read/write 越权 | getPolicy 后端存在；checks 省略保留、空数组拒绝，disabled 触发 412。删除软删除并清 application_ids，历史运行保留；静态 RBAC 无 scope 数据范围过滤 |
| 9.3.3 | 同步运行终态 | 手动触发并立即检查响应与 Run 详情 | 同一请求完成采集分析，通常返回 success/partial/failed 而非 pending；全部证据失败也可 HTTP 200 + status=failed，必须检查 run.status |
| 9.3.4 | partial/failed 与事务 | 分别让部分和全部 checks 失败，另模拟分析/结果保存失败 | 部分成功为 partial 并保留证据；全部失败为 failed。Findings/Recs/终态 Run 同事务，启动和审计不在该事务；失败时尽量写 failed 并返回相应结果/错误 |
| 9.3.5 | scope 与真实云限制 | 检查采集 region/namespace/dimensions，使用真实 AK/SK 和 fake 分别运行 | region 取账号登记首个值、服务目标取应用已验证观测别名（2026-12-05 起，无已验证别名时 traces/logs 显式失败 no_verified_service_names）；metrics 自批次 N7 起按 CMDB 关联资源真实维度采集（namespace 映射、单 check 上限 8 维、无维度资源诚实缺失 no_dimension_resources 不回退伪造）；仍固定最近 1h；真实华为链路已结构化但未经真实账号验收，fake 主路径不代表真实云巡检完成 |
| 9.3.6 | 规则与 Finding | 构造各阈值上下边界和未命中数据 | 分析为 AI 优先规则兜底双路径（批次 N1，2026-12-07）：配置启用中的类型 b 模型时 AI 基于证据摘要生成结论，缺席/失败/输出非法回退规则（analysis_mode=rule/rule_fallback）；规则路径 CPU 80/60、内存 75、磁盘 70、错误 Span、延迟样本、error>=2 阈值不变，confidence/uncertainty 为规则常量；未命中不建 Finding，affected_resources 为证据真实归因服务名（指标证据无服务维度保持空集） |
| 9.3.7 | Finding/Recommendation 状态 | 按 run_id/policy_id/risk_level 查询并检查建议状态 | 返回 evidence_refs 和嵌套建议；初始 open，创建任务后 execution_created。accepted/dismissed API 已落地（2026-12-06，仅 open 可流转、幂等、execution_created 拒绝 412）；Execution 终态回写 execution_status/execution_finished_at 已落地（2026-12-04 起） |
| 9.3.8 | 转执行准入 | 对不可执行/已创建建议及不同 mode/medium/Spec 参数调转执行 | 不可执行 412、重复 409；只允许 agent；medium_id 可选、缺省自动选择介体（批次 N2，无匹配 412 带排除原因）；confirm_intent 只能 create_task_only，Spec/arguments 由 Execution 校验，中高风险 pending_confirm |
| 9.3.9 | 默认 Spec 与事务边界 | 省略 command_spec_id/arguments，另模拟任务创建后 Recommendation 更新失败 | 标题选择默认只读 Spec，未命中兜底磁盘，磁盘空参 mount_point=/，需人工复核；task_id 持久化在建议行（migration 0075）；任务创建与建议状态更新已经 ctx 事务传播合并同事务（W1c，未装配 UoW 时退化顺序写，重试前核对 task_id） |
| 9.3.10 | 审计与 AI 工具边界 | 查策略/运行/建议审计及 AI 工具注册 | 实际为 policy create/update/delete/enable/disable、run create/start/finish/cancel（cancel 2026-12-06 起）、recommendation create/create_execution/execution_finished/accept/dismiss，best-effort；建议生成与 accept/dismiss 事件通知已落地（3.5d/2026-12-08）。0020 种子不代表已有平台内置工具；通用 Provider 转发不等于调用 Inspection 用例 |
| 9.3.11 | 前端边界 | 检查策略、运行和发现三个 Tab 以及失败运行提示 | 有新建/编辑（PolicyFormDrawer）/删除/立即巡检、notify 通道绑定、运行列表与取消按钮（2026-12-07 起）、发现筛选、建议采纳/忽略按钮与转执行对话框（介体默认自动选择）；policyFormLogic.spec.ts Vitest 已落地；无运行时间线视图。failed 也显示成功 Toast，需以 status 为准 |
| 9.3.12 | E2E 覆盖边界 | 运行并核对 `e2e-inspection.ps1` 与 `e2e-execution-agent.ps1` | 前者仅 fake 下创建应用/账号/策略、同步运行、Run 详情、Findings 和清理；后者直接创建 manual Agent 任务，不经过 Recommendation。两者不覆盖真实云、转执行、审计或完整 UI |
| 9.3.13 | 定时调度与闭环 | 保持或启用 `inspection.scheduler_enabled` 后等待一个 cron 周期；从建议转执行并等 Agent 完成 | scheduled 运行自动产生且同激活不重复；建议行 task_id 持久化，执行完成后 execution_status/execution_finished_at 回写（2026-12-04 起；2026-12-17 起 worker 面向单实例默认启用，多实例/水平扩展只保留一个后台 worker 实例） |

RecommendationService 独立单元测试已落地（`recommendation_writeback_test.go`、`recommendation_transition_notify_test.go`），另有 cancel_status/ai_analyzer/scheduler/scope_resolution 等测试；全部阈值组合、partial/failed 和转执行异常仍非全覆盖，上述项目需按实际结果单独记录，不能因 fake E2E PASS 自动记为通过。

### 9.4 推荐自动化脚本

```powershell
.\scripts\e2e-integration.ps1
.\scripts\e2e-observability.ps1
.\scripts\e2e-inspection.ps1
.\scripts\e2e-execution-agent.ps1
.\scripts\e2e-execution-agent-permission.ps1
```

> Notification 模块已落地（migration 0077 起，批次 3.5）；`scripts/e2e-notification.ps1` 已于 2026-12-07 补齐，live 执行验收留 dev。

### 9.5 Execution Agent 服务端控制面验收

| # | 检查项 | 操作 | 预期 |
|---|--------|------|------|
| 9.5.1 | 创建/查询 Medium | `POST/GET /api/executions/media` | 权限为 media:create/read，不返回登录凭据；管理路由已落地 PATCH update 与 enable/disable（`app:executions:media:update`），无 delete |
| 9.5.2 | Command Spec 查询 | `GET /api/executions/command-specs*` | 返回种子规格；批次 L5b 起管理面已落地（见 9.5.14），read 权限仍仅绑 admin（migration 0022 种子现状如实登记） |
| 9.5.3 | 注册 fake Agent | 静态 X-Register-Token 调 `/agents/register` | 返回随机 Agent Token，数据库只存 hash；注册令牌可复用，不是一次性；当前无 mTLS |
| 9.5.4 | 心跳 | Agent Token 上报 online/running_tasks/free_slots | 只有 online 可 lease；自动离线已落地（agent_lifecycle_worker：心跳超时 online→offline，默认 180s/可配）；Agent 管理 enable/disable 接口已落地（`app:executions:agents:manage`） |
| 9.5.5 | 创建受控命令任务 | 顶层 execution_mode=agent、medium_id、command_spec_id、arguments | 校验 Medium/Spec/schema/argv/风险；medium_id 可省略、缺省自动选择介体（批次 N2，无匹配 412 带排除原因）；批次 J4 起 environment/region/network_zone 维度组合匹配（通配语义+精确命中优先）覆盖自动选择/显式指定/Runbook selector 三路径，冲突显式拒绝；Runbook 展开走 runbook_id 独立路径（Runbook→Agent 已落地） |
| 9.5.6 | 未确认不可领取 | fake Agent 领取 pending_confirm 任务 | 返回空任务，不提前执行 |
| 9.5.7 | 确认后领取 | CONFIRM 后 fake Agent lease | 返回 lease_id 和受控 argv；租约过期回收重派已落地（agent_lifecycle_worker 扫描 expired active 租约并写 lease_expired 审计）；续租已落地（批次 J3：`POST …/lease/renew` 原子条件续期+24h 最大生存期，agent 执行期后台续租、确定性租约丢失即 kill，契约 §7.2） |
| 9.5.8 | 日志写入与读取 | fake Agent 回传 stdout，再调用户侧日志 API | 服务端双重脱敏，查询需 step_id；`e2e-execution-agent.ps1` 已编码读取回环与脱敏断言（明文缺席/[REDACTED] 标记/redacted=true；**2026-12-16 203 实测 PASS**） |
| 9.5.9 | 结果与幂等 | fake Agent 回传 exit_code/result，再重复请求 | 首次更新 step/task 并释放租约；终态重复请求返回当前详情；`e2e-execution-agent.ps1` 已编码终态重复上报幂等断言（**2026-12-16 203 实测 PASS**） |
| 9.5.10 | 参数校验 | 提交不符合 schema 或含 shell 元字符的 arguments | `INVALID_ARGUMENT`，不创建任务 |
| 9.5.11 | 审计 | 查询 register/heartbeat/dispatch/agent_log/agent_result | 业务摘要可追踪，敏感 Token/日志不进入审计；`e2e-execution-agent.ps1` 已编码六动作存在性与关键字段断言 + token 明文/注册令牌/日志正文缺席负向断言（批次 K3，register/heartbeat 在 execution_agent 资源类型、其余在 execution 资源类型 resource_id=task_id；**2026-12-16 203 实测 PASS**） |
| 9.5.12 | Alert 时间线 | 使用 alert 来源 Agent 任务检查时间线 | 创建/lease/result 回写 execution_created/started/finished 已落地（dispatch_service/task_service 经 AlertTimelineWriter 端口）；时间线内容/顺序/失败语义仍需 live 专项验收 |
| 9.5.13 | 前端与独立 Agent | 检查 `/executions` 和 cmd | Agent 管理面板（AgentsPanel.vue：列表/enable/disable/token 清单与吊销弹窗——吊销二次确认含锁定风险评估、remaining_active=0 显式警示，批次 K4）与任务日志查看（TaskLogViewer.vue）已落地；真实执行代理 `cmd/agent` 已落地；PowerShell fake 不是实际命令执行 |
| 9.5.14 | Command Spec 管理面（批次 L5b） | admin 调 `POST/PATCH/…/enable/…/disable /api/executions/command-specs` | 创建强制 enabled=false（显式传 true 亦忽略）；authoring 闭集拒绝：模板静态文本 shell 元字符、未声明占位符、零散花括号、坏脱敏/属性正则、required 引用缺席、非法 medium_types/risk/timeout/退出码；PATCH 部分更新以最终组合重跑模板-schema 联动闭集；enable 走 update 权限、disable 走 delete 权限（disable 即删除语义）；审计 create/update/enable/disable 四动作于 execution_command_spec（create 含模板全文）；viewer 四写全 403（`e2e-execution-agent-permission.ps1` 已编码）；正向流+负向闭集+审计断言已编码入 `e2e-execution-agent.ps1`（**2026-12-16 203 实测 PASS**，含禁用创建回读不落启用、禁用规格创建任务拒绝）；前端 `/executions/resources` Spec 管理面板（SpecFormModal 新建/编辑弹窗+启停） |

| 9.5.15 | 高风险审批门禁（批次 L5c） | high/critical 创建执行任务；审批中心 decide/cancel | 创建自动提交审批（响应 `status=pending_approval` + `approval_id`，无 confirm_url）；审批提交失败则创建整体失败不落库；`pending_approval` 全封闭——确认/执行/调度认领一律拒绝；**四眼守卫**：创建人自审 `PERMISSION_DENIED`（execution 对象专属，change/ticket 行为不变）；审批通过→`pending_confirm`（仍须 CONFIRM，审批不替代确认）；拒绝/撤回→`cancelled` 终态；change 来源豁免双审批；审计 `approval_submitted/approval_approved/approval_rejected` 落 execution 资源类型；正向流+四眼断言已编码入 `e2e-execution-agent.ps1`（`Approve-ExecutionTask` helper；**2026-12-16 203 实测 PASS**：创建落 `pending_approval`+`approval_id`、审批前 lease 空/CONFIRM 拒绝、四眼自审 `PERMISSION_DENIED`、独立审批身份放行推进 `pending_confirm`；申请人撤回→任务 `cancelled`（`approval withdrawn by applicant`）亦经 live 确认）；**同批修复 W4c 断链**：`source_type=change` 补入 execution 枚举——变更发布步骤执行任务创建此前必败且静默吞没 |
| 9.5.16 | 失败容忍与手动重试（批次 L5d） | Runbook 步骤声明 `continue_on_fail`；failed 任务对未容忍的失败步骤调 `POST /api/executions/tasks/:task_id/steps/:step_id/retry` | 被容忍的失败步骤如实保持 `failed`、下游照常解锁、任务可判 `success` 且 `result_summary` 带"N 个步骤失败已按 continue_on_fail 容忍"（步骤表标注「已容忍」）；未容忍失败仍 fail-fast；重试仅限 `failed` 任务的**正向相位、未容忍的 failed** 步骤（被容忍的、非 failed、回滚步骤、模拟模式一律 412）；medium 及以上风险必须 `confirm_text=CONFIRM`（大小写敏感，缺失 400），权限沿用 `app:executions:confirm`（viewer 403，`e2e-execution-agent-permission.ps1` 已编码）；成功后步骤 `pending` 且 `attempt=2`、任务 `running`、终态字段清空；并行分支同时失败可逐个重试（重试授权豁免 fail-fast 门），全部恢复后下游才解锁；**历史轮次日志保留**（`attempt` 区分，SSE 不丢低序号行）；命令规格已禁用时重试 412 且任务保持 failed；审计 `step_retry`（含上一轮错误摘要）；已编码入 `e2e-execution-agent.ps1`（**2026-12-16 203 实测 PASS**：缺 CONFIRM 拒绝、未运行下游步骤不可重试 412、重试复活 `running`/步骤 `pending`+`attempt=2`、双轮日志 `attempts=[1,2]` 保留、`step_retry` 审计含上一轮错误摘要精确断言；真实 `cmd/agent` 联调复核失败→CONFIRM 重试→`attempt=2` 全链；SSE `log_id` 去重 live 专项——stdout 高序号先到、stderr 低序号后到仍送达，3 帧各 1 次无重复）。残余未验：步骤表「已容忍」前端标注交互点验、并行分支同时失败逐个重试、规格已禁用重试 412、回滚步骤/模拟模式 412 分支（均单测覆盖，live 未逐项） |
| 9.5.17 | 条件表达式与 skipped（批次 L5e） | Runbook 步骤声明 `condition`（闭集 JSON）；上游步骤落账 | 写入期拒绝：语法越界（未知键/op、自由路径、eval 等）、引用非传递依赖祖先（并行分支/后继/自身/不存在）、嵌套/节点数/字符串超限均 400；条件 false 或求值出错→步骤 `skipped`（`error_message` 含 `condition not met`/`eval_error`+细节，`output.skip_reason`，审计 `step_skipped`），依赖计为满足、下游照常执行，引用 skipped 输出的条件级联跳过；跳过落账失败时落账接口报错可重试，**且条件非 true 的步骤绝不会被派发**（调度门 fail-closed）；全部剩余步骤被跳过时任务直接 `success`；条件永不进入命令构造；模拟模式不求值；回滚只物化 forward+success 步骤；e2e 已编码（**2026-12-16 203 实测 PASS**：写入期拒绝自由文本条件/非祖先引用/越界嵌套、依赖未落账前条件步骤保持 `pending`（求值等待依赖）、依赖满足后 `skipped`+`skip_reason=condition_false`+审计 `step_skipped`、容忍失败与跳过并存任务判 `success`；真实 `cmd/agent` DAG 复核 `condition_false` 跳过 1 步且下游照常解锁）。残余未验：求值出错 `eval_error` 分支、引用 skipped 输出的级联跳过、全部剩余步骤跳过直接 `success` 的 live 形态（均单测覆盖） |
| 9.5.18 | 任务级并发度上限（批次 L5f） | Runbook 模板 `max_parallel`；并行 DAG 任务 | 模板 0..32（越界 400），创建任务时快照进 `exec_task.max_parallel`；同相位 running 步骤数不超上限（agent lease 与三 adapter worker 同口径）；上限已满的任务不预插 lease；认领经任务行 `FOR UPDATE` 串行化计数+CAS，跨 agent/进程不超发（PG 集成测试 `orchestration_controls_test.go` **2026-12-16 真实 PG 执行 PASS**，`MarkRunningWithCap` 精确性经真库验证，不再 skip）；e2e 编排段 **2026-12-16 203 实测 PASS**（模板 `max_parallel=2` 经 API 回显并快照进任务、越界 400 拒绝）；`max_parallel=0` 与存量任务行为不变。残余未验：上限打满时多 agent/多 worker 并发认领不超发的 live 压力形态、三 adapter worker 同口径的 live 行为 |
| 9.5.19 | 持久化缺陷回归（批次 L5d 同批发现） | 创建 `enabled=false` 的命令规格/介体/Runbook 模板；Runbook 详情→编辑→保存 | 落库即禁用（GORM `Create` 不再把零值 false 替换为 `default:true`；回读验证，`create_default_value_test.go` 钉扎，`e2e-execution-agent.ps1` 已加回读断言）；Runbook 模板详情回显 `depends_on`，"读详情→回传保存"不清空依赖图（`orchestration_controls_test.go` 往返回归）；编辑器移动/删除步骤时 `depends_on` 与条件序号引用同步重映射（`runbookFormLogic.spec.ts`）；执行日志 SSE 按 `log_id` 去重不丢 stdout/stderr 低序号行。**2026-12-16 203 实测**：Runbook 模板 `enabled=false` 创建→回读/DB 均为 false；命令规格创建强制禁用且回读不落启用（e2e 回读断言 PASS）；介体禁用动作经真库持久化验证（`zero_value_update_test.go` PG 集成，创建禁用绑定由录制测试钉扎）；SSE `log_id` 去重 live 专项验证通过（见 9.5.16）。残余未验：介体**创建**禁用真库回读、编辑器交互点验（移动/删除步骤重映射的 UI 形态） |

推荐脚本及真实覆盖：

```powershell
.\scripts\e2e-execution-agent.ps1
# Medium 创建、静态 token 注册、心跳、manual high 任务、批次 L5c 审批门禁流（pending_approval 不可 lease/不可确认、四眼自审拒绝、审批人放行推进 pending_confirm）、确认前后 lease、stdout 写入、日志读取回环与服务端脱敏断言、success result、终态重复上报幂等断言、非法参数、9.5.11 审计六动作断言（批次 K3）、批次 L5d–L5f 编排段（depends_on 往返回显、authoring 闭集拒绝、max_parallel 快照、条件求值时机、skipped+容忍摘要精确断言、重试全链与双轮日志保留）、禁用创建回读断言、收尾清理本 run 可调度资源（2026-12-16 203 两连 PASS，cleanup 后 media_enabled=0/agents_enabled=0）

.\scripts\e2e-execution-agent-permission.ps1
# 错误注册令牌 PERMISSION_DENIED + 批次 K5 viewer 403 矩阵（Medium 创建/更新/禁用、Agent 管理面列表/enable/disable/tokens/revoke、执行创建）+ 批次 L5d viewer 重试 403 + 用户 JWT 在 agent 面心跳 401；admin/viewer 双向正向对照（2026-12-16 203 实测 PASS）
```

2026-12-16 实况修订：上述两脚本已在 203 实测 PASS（execution-agent 两连），审计断言同步 live 验证；真实 `cmd/agent` live 联调已完成——注册后立即心跳（启动不再 412）、Runbook 展开 DAG 真实执行（成功 4/跳过 1（`condition_false`）/容忍失败 1，下游照常解锁，摘要为相位统计口径）、真实 `df` stdout/stderr 日志回传（回执文案明确服务端按 `allowed_exit_codes` 判定）、失败→CONFIRM 重试→`attempt=2`→双轮日志 `attempts=[1,2]`。**仍未覆盖、不得记为通过**：介体自动选择维度组合（9.5.5 批次 J4 语义）、Alert 来源 Agent 任务时间线专项（9.5.12 内容/顺序/失败语义）、前端交互点验（重试按钮/步骤表/编辑器/审批链 UI）。

### 9.6 AI 告警分析指标证据

| # | 检查项 | 操作 | 预期 |
|---|--------|------|------|
| 9.6.1 | 证据采集成功 | AKSK CES 账号（含 `metrics` 能力）触发带结构化条件的告警，调用 `POST /api/ai/analyze-alert` 且 `include_metrics=true` | provider payload 含 `evidence.status=ok`、指标统计与 `evidence_id`；审计含 `evidence_status=ok` 和 `evidence_ids` |
| 9.6.2 | 无指标自然跳过 | 事件类告警或无维度/指标告警勾选包含指标 | `evidence.status=skipped`，`reason` 为 `no_metric`/`no_dimensions` 等，分析仍返回 |
| 9.6.3 | 数据权限降级 | 无绑定账号数据范围的用户发起分析 | `evidence.status=permission_denied`，分析不中断，审计记录该状态 |
| 9.6.4 | 上游/配置降级 | 停用 provider 或使用 agency 账号 | 分析仍返回本地摘要；`evidence.status=error/unsupported`，无凭据或底层原始错误泄露 |
| 9.6.5 | 快照与模型一致（migration 0060） | 运行 `.\scripts\e2e-ai-evidence.ps1`（fake 指标 + 本地 mock 模型 + Docker PostgreSQL） | 数据库 `payload/query_params` 含定稿数据点与查询窗口；模型观测和 payload 的规范化 SHA-256 相同，且等于 `payload_hash`；不代表真实 CES 通过 |
| 9.6.6 | 降采样与截断计数 | 构造单序列 >288 点的对话指标查询；运行 `go test ./internal/ai/application -run TestFinalizeMetricEvidence` | 模型与数据库共享同一份定稿序列；`original_count=原始点数`、`retained_count<=288`、`truncated=true`、`sampling.strategy=stride_first_last`，首末点保留；峰值时刻与破限片段/时长在降采样前按全量序列计算，裁剪后仍保留 |
| 9.6.7 | 快照写失败 fail-closed | 运行 `go test ./internal/ai/application -run 'TestFinalizeMetricEvidenceFailsClosedWhenPersistFails|TestFinalizeMetricEvidenceRequiresSnapshotStore'` | 返回 `error` 与稳定 reason，指标及支持性引用被移除，不把未持久化数据交给模型作事实 |
| 9.6.8 | 失败证据不作为支持引用 | 触发账号数据范围拒绝并检查工具观测、审计与最终 references | 失败快照可有 `evidence_id` 供追踪，但最终支持性 `observability_evidence` 引用不包含该 ID，指标为空 |
| 9.6.9 | 普通证据与详情边界 | 对比普通 Observability Metrics、AI 定稿记录和现有前端/API | 普通 Metrics 可有 query_params/window 但无 payload；AI 定稿才有模型输入 hash。证据详情 API/抽屉只对有 payload 的证据可复查（见 9.20），历史 summary-only 证据 payload 为 null，不得用 evidence_id 存在推断可在线回放 |

> 9.6.1 需已配置并启用 AI provider 和真实只读账号，当前没有专用真实 CES 指标 E2E；无 provider 时 `include_metrics` 不会发起取数，仅返回本地摘要。9.6.5 需要 migration `0060`、本地 mock 模型和 Docker PostgreSQL，使用 fake 指标。证据详情 API 与前端抽屉已落地（见 9.20）。

### 9.7 AI Provider 与工具网关（migration 0001/0002/0048/0055–0065）

| # | 检查项 | 操作 | 预期 |
| ---|--------|------|------|
| 9.7.1 | 权限与持久化 | 分别以无权限和有权限角色调用 Provider 列表/upsert/delete；新增类型 b 后重启 API | 未认证 401、无权限 403；有权限时写入 `ai_provider`，重启后仍从数据库加载，密钥只显示 has_api_key/“已配置” |
| 9.7.2 | 密钥与全量 upsert | 新增时省略 key；更新时分别省略、空串和全空白 key，再修改名称/模型 | 新增 400；更新保留原密文和 has_api_key=true，不返回 api_key 或独立掩码字段；没有通过空白 key 清空密钥的语义 |
| 9.7.3 | 其他字段覆盖 | 通过 API 配置 headers/enabled/model 后省略这些字段更新；再在页面普通编辑一次 | headers 省略写为空对象，enabled 省略为 false；页面 headers 编辑器已落地（2026-12-07，编辑回显并携带旧自定义头，不再清空）。0048 DB 默认 30000ms 与应用/GORM 300000ms 不可混写 |
| 9.7.4 | 类型与参数校验 | 分别保存类型 a/b/c、缺 model 的 b、非法 reasoning_effort、未知类型 | a/c 需要 base_url/key，b 还需要 model；reasoning 仅 low/high/max。未知类型当前可能落库但调用 503，不能当作已支持协议 |
| 9.7.5 | 运行时与健康边界 | 构造解密失败/不可达但 DNS 合法的 Provider，查看列表并调用；检查页面按钮 | 启动只跳过坏记录，数据库列表仍可 enabled=true；保存不做模型请求。测试连接 API/UI 已落地（W3a：`POST /providers/:id/test`，类型 b 最小补全探针，a/c 显式拒绝）；持久化健康状态/最近错误展示仍缺，enabled 不等于可用 |
| 9.7.6 | 当前实例与多实例 | 保存、禁用、启用、删除并立即分析；如有多副本，再检查另一实例 | 当前实例无需重启；数据库与内存非统一事务，无跨实例配置广播，不能宣称所有副本即时刷新。删除不存在 ID 当前也可 deleted=true |
| 9.7.7 | 出站安全 | 分别配置非 HTTP(S)、metadata、私网、loopback、白名单外主机、重定向和合法地址 | 非法目标在保存或调用时被拒绝，重定向不跟随；dev/显式开关才允许 loopback。校验通过不证明上游凭据或模型有效 |
| 9.7.8 | Provider 选择 | 配置多个启用的 b/c/a，直接调用、告警分析和对话分别观察 provider_id | 直接调用只用请求 provider_id；分析按 b→c→其他、同类型按 ID；对话只用 b 且默认 ID 最小。没有持久化默认 Provider 字段 |
| 9.7.9 | 直接调用业务拒绝 | 用 mock Provider 调 `/api/ai/tools/invoke`，分别撤销工具权限、传 deny、错误数据范围，再恢复 | 进入 Gateway 后的拒绝为 HTTP 200 + OK + allowed=false/reason，Provider 不被调用；前端 ToolConsole 弹出原因，不能只判断外层 OK |
| 9.7.10 | confirmed 与豁免 | 对 read_only/require_confirm/deny 分别切换 confirmed；检查 permits_unconfirmed_invoke 与现有种子 | read_only 不要求确认，deny 总拒绝；require_confirm 默认需 confirmed，但豁免标志为 true 可放行。execution.runbook、inspection.runs.create、execution.tasks.propose 种子带豁免，不等于绕过 Execution 状态机 |
| 9.7.11 | 直接调用数据范围 | 给测试角色绑定非 all 数据范围后调用 `/tools/invoke`，body 再补 owner/dept/team/region/tags | 路由入口因没有对象上下文直接 403，请求体字段不会先进入 Handler；无范围/all 才进入 Gateway 的二次对象校验 |
| 9.7.12 | 三条工具调用链 | 对比直接调用、analyze-alert 和对话中的 alarm.analyze，再检查 23 个内置只读工具 | 直接调用和分析会交给 Provider；对话 alarm.analyze 只本地读告警。metrics/postgres/rules/rds backup/accounts/resources 等 9 个既有内置工具加批次 L5h `runbooks.list`、P1-5 定点补查六工具（§10.28）、P1-6 两工具（§10.29）与 J5 泛化观测五工具（assets.get/changes.list/logs.search/traces.search/topology.get，§10.12.1）共 23 个均由本地 Port 执行，模型补全只用类型 b |
| 9.7.13 | 种子与执行边界 | 查 execution.*、inspection.* 权限种子，并在 Agent Loop 申请执行类工具 | 种子不等于平台内置工具；批次 L5h 起 `execution.tasks.propose` 是唯一开放的提议工具，缺参 `invalid_argument` 不创建任务，`execution.command.run`/`execution.tasks.dispatch` 等其它执行类工具仍被拒绝。通用转发不保证真实查询或 pending_confirm 任务，执行计划仍走 Execution 创建/确认状态机 |
| 9.7.14 | 审计语义 | 完成 Provider CRUD、直接 allowed=false 调用、对话工具拒绝，再查日志和 `/api/audits` | Provider upsert/delete 写 `provider_upsert/provider_delete` 操作审计（payload 脱敏，2026-12-03 已落地）；直接 tool_invoke 审计按 failure/denied/success 三态区分（`allowed=false` 记 denied 且 reason 入 error 字段，2026-12-03 已修复）；对话 tool_invoke 含完整状态。写入均按 best-effort 边界验收 |
| 9.7.15 | 类型 b 降级与真实模型 | 用 mock 构造 429/5xx/非法 JSON/空响应和正常结构化回答；另用真实模型做凭据/配额/模型能力验收 | 非流式按代码最多 3 次尝试并可返回 data.degraded=true；allowed=true 不代表真实分析成功。mock 通过不替代真实模型、视觉或配额验证 |
| 9.7.16 | 前端与自动化边界 | 检查 ProviderManager、ToolConsole、Identity 工具授权和现有 AI 脚本 | Provider 测试连接已落地（W3a：类型 b 最小补全探针按钮，a/c 显式拒绝），0106 批次起探测结果持久化并在列表返回；类型/启用筛选与健康状态列已落地（客户端筛选+未探测/不支持探测/正常/失败四态区分）；ToolConsole 已补齐 owner_id/dept/team/region/tags 对象字段、按工具定义动态化的确认提示（require_confirm 必填/豁免可选/read_only 无需/deny 隐藏）、按角色实授渲染的工具目录（`GET /api/identity/me/ai-tool-permissions` 新端点，0106 批次）。专项 Vitest 已覆盖 probeHealth/toolCatalog 纯逻辑；`e2e-ai-tooling.ps1`（批次 J6）覆盖 Provider CRUD 生命周期（密钥掩码/省略保留/删除）、直接 invoke 正（read_only allowed=true）负（未绑定/deny 模式/缺失 provider NOT_FOUND）路径与 success/denied 审计区分、viewer 角色工具绑定 PUT/GET/me 反射与恢复 |
| 9.7.17 | 类型 c 编排参考服务（可选） | 手工构建运行 `cmd/ai-orchestrator`（env 见契约 §9.4），注册类型 c provider 后分别做直接调用与告警分析；再停掉其模型依赖 | `X-API-Key` 鉴权失败 401；非 `alarm.analyze` 400；模型失败仍返回 200 保守结果且显式 `degraded=true`（2026-12-08 起，平台审计记 partial）；长事务 `diagnosis` 仍由平台侧生成；对话不受影响（无类型 b 时 degraded/model_unavailable）。专项 E2E `scripts/e2e-ai-orchestrator.ps1` 已落地（2026-12-08，自包含覆盖鉴权/证据消费/降级标记） |

> 前置：按所验工具执行到对应迁移；0048 只建 Provider 表，不种子 Provider 记录，YAML `ai.providers` 仅在空表时写入。`e2e-ai-mock-provider.ps1` 是共享 fixture，只注册/删除保留 ID 的类型 b mock；其他 `e2e-ai-*.ps1` 主要使用 mock/fake，且部分脚本缺 active 告警会 SKIP 后正常退出。类型 c 编排服务 compose/K8s 模板与专项 E2E 已于 2026-12-08 落地（批次 W1e）。上述覆盖来自静态核对，执行结果须另记。

### 9.8 AI 运维助手（migration 0049）

| # | 检查项 | 操作 | 预期 |
|---|--------|------|------|
| 9.8.1 | 权限种子 | 执行 `go run ./cmd/migrate` | `app:ai:chat`、`app:ai:chat:feedback` 存在且绑定 `admin`；未授权用户调用返回 403 |
| 9.8.2 | 创建会话 | `POST /api/ai/chat/sessions`（带 `alert_id` 上下文） | 返回 `session_id`，`context.alert_id` 回显，审计含 `chat_session` |
| 9.8.3 | 发送消息 | `POST /api/ai/chat/sessions/{id}/messages` | `answer.summary/risk_level/actions` 完整；`status=ok/degraded/insufficient_context` 合法；审计含 `chat_message` 与 `tool_invoke` |
| 9.8.4 | 工具拒绝可见 | 移除某角色的 `alarm.analyze` 或 `metrics.query` 工具权限后提问 | 工具调用 `allowed=false` 且带 `reason`；回答仍返回并展示拒绝原因，不静默降级 |
| 9.8.5 | 降级回答 | 禁用/删除启用中的类型 `b` provider 后提问 | `status=degraded`、`degraded_reason=model_unavailable`；保留已获取的只读上下文和不确定性；action 权限仍单独计算，不把降级当模型成功 |
| 9.8.6 | 会话归属 | 用另一账号 `GET /api/ai/chat/sessions/{id}` | 403 `PERMISSION_DENIED`，不返回其他用户会话内容 |
| 9.8.7 | 反馈 | `POST .../messages/{message_id}/feedback` 提交 `valid` / `invalid` | 会话详情回显 `feedback`；审计含 `chat_feedback`；对用户消息提交反馈返回 400 |
| 9.8.8 | 生成执行计划 | 点击回答中的「生成执行计划」 | 调用 `POST /api/executions/tasks`（`source_type=ai_conversation`），任务为 `pending_confirm`；未确认前不可执行 |
| 9.8.9 | 确认边界 | 执行确认页输入 `CONFIRM` | 任务推进到 `pending_execute` 后才可执行；拒绝/大小写不符返回 400 |
| 9.8.10 | 审计可查 | `GET /api/audits?resource_type=ai&resource_id={session_id}` | 可查 `chat_session` / `chat_message` / `tool_invoke` / `chat_feedback`，payload 无 prompt 与凭据 |
| 9.8.11 | 全局浮层 | 任意页面按 `Alt + A` 或点击顶栏「AI 助手」 | 浮层带入当前页面上下文；快捷问题可发送；只出现「生成执行计划」，无直接执行入口 |
| 9.8.12 | AI 配置归位 | 侧栏「AI 配置」 | Provider 管理与工具调用调试在系统设置配置页；AI 运维助手页只保留对话工作台 |
| 9.8.13 | 告警数据范围（AI） | 建角色仅绑 `team=A` 数据范围并绑定测试账号；用 `team=B` 标签的告警分别调 `POST /api/ai/analyze-alert` 和对话（`alert_id` 为该告警） | 分析返回 403 `PERMISSION_DENIED` 且审计 `result=denied`；对话 `tool_calls` 中 `alarm.analyze` 为 `allowed=false`、`status=denied`、`reason=data_scope_denied`，无告警引用与 `view.alert`，仍返回回答 |
| 9.8.14 | 数据范围放行 | 同一账号改用 `team=A` 标签告警重复 9.8.13 | 分析正常返回；对话 `alarm.analyze` 为 `allowed=true`、`status=ok`，引用含该告警 |
| 9.8.15 | 会话归档 / 恢复 | 会话列表点击「归档」→ 刷新 → 点击「恢复」 | 归档后列表显示「已归档」、历史仍可查看；归档态发消息被拦截（服务端 409，前端提前提示）；恢复后可继续提问；审计含 `chat_session_status`（含 `previous_status`） |
| 9.8.16 | 会话删除 | 会话列表点击「删除」并确认 | 会话与消息一并删除，列表即时移除；删除当前会话自动切到下一个；重复删除返回 404；审计含 `chat_session_delete` |
| 9.8.17 | 消息幂等 | 用同一 `client_message_id` 连续 `POST .../messages` 两次（内容相同） | 两次返回相同 `message_id` 与 `answer`；会话详情只有一组用户/助手消息；审计含 `chat_message` 且第二次 `replayed=true`；第二次不再调用模型（可用 provider 日志或耗时判断） |
| 9.8.18 | 幂等冲突 | 手工插入一条仅含用户消息（无回答）的 `client_message_id`（或中断一次请求后重试同一 id） | 返回 409 `FAILED_PRECONDITION`，提示上一次请求仍在处理或已中断；不新增消息、不调用模型 |
| 9.8.19 | 会话串行锁 | 同一会话用不同 `client_message_id` 并发发送两条消息 | 其一返回 409 `FAILED_PRECONDITION`（提示会话另有在途消息），不静默排队；会话内消息不交错；串行重试在首次完成后正常回答（2026-12-04 起，PG advisory lock） |
| 9.8.19 | 资源级上下文（资产） | 资产页选中应用并高亮某个资源后打开 AI 助手 | 上下文展示应用/资源 ID；`POST .../messages` 请求体 `context` 含 `application_id`、`resource_id`、`resource_type` |
| 9.8.20 | 资源级上下文（执行 / 观测） | 执行页打开任务详情、观测页执行一次指标查询后分别唤起 AI 助手 | 执行页上下文含 `execution_id`（告警来源另带 `alert_id`、资源目标另带 `resource_id`）；观测页上下文含 `resource_id` 与 `time_range`；关闭详情或查询后字段随页面切换清理 |
| 9.8.21 | 可选模型列表 | 普通账号（仅 `app:ai:chat`）调用 `GET /api/ai/chat/models` | 返回运行时启用中的类型 b 模型数组，含 `provider_id/name/model/vision_enabled`；不含 `base_url/api_key/headers/timeout_ms`；管理员 provider 管理接口权限不因此放开 |
| 9.8.22 | 会话内模型切换 | 新建会话前切换模型并发送首条消息；回答完成后再次切换并发送下一条消息 | 每次请求 `context.provider_id`/顶层 `provider_id` 为当前所选模型，审计实际 `provider_id` 一致；生成期间模型选择器禁用（2026-12-03 修复），不可切换 |
| 9.8.23 | 模型不可用回退 | 请求已删除/禁用 provider 的 `provider_id`，再测试无任何默认模型 | 有默认时请求不失败并回退，`answer.uncertainties` 首条含回退说明，审计 `provider_fallback=true`；无默认时 degraded/model_unavailable |
| 9.8.24 | 消息复制 | 悬停用户消息气泡；点击 AI 回答底部「复制全文」 | 用户消息复制原文；AI 回答复制 Markdown（摘要/依据/影响/建议/回滚/不确定性）；提示“已复制”；非安全上下文回退成功 |
| 9.8.25 | 历史窗口与事务 | 构造超过 200 条消息，另在模型/助手落库失败后读取会话 | 详情单次返回最近 200 条升序且 `has_more_messages=true`，经 before 游标向前翻页可覆盖更早历史（契约 §10.25）；用户与助手消息为两个事务，失败后可保留 user，不能宣称整轮原子提交 |
| 9.8.26 | 幂等键内容边界 | 同一会话用相同 key 改 content/provider_id，再分别对 degraded/incomplete 结果重试 | 均返回首次 message_id/answer，不重新取数或调用模型；不同内容也比对 key 而非 hash。真正的新提问必须使用新 key |
| 9.8.27 | 模型持久化字段 | 已有会话模型的前提下只传顶层 provider_id 换模型，再在下轮省略；随后同时传 context.provider_id 重试 | 只传顶层时仅本轮生效，旧会话模型仍保留；同时传 context 才持久切换。当前页面会同时传两字段 |
| 9.8.28 | 归档与状态审计 | 重复归档/恢复，再在归档会话输入文字并点击发送；最后用相同 key 重放已有回答 | 同状态不推进 updated_at但仍写 chat_session_status；归档态发送按钮禁用且发送在清空输入前拦截（2026-12-03 修复），输入内容保留；已生成回答在归档后仍可重放，新提问 409 |
| 9.8.29 | 前端重试与刷新 | 对已落库 degraded/incomplete 回答点击重新提问；刷新页面后再次尝试；检查列表刷新按钮与会话输入区刷新按钮 | 旧 key 只重放且本地可能重复消息；历史重试内容被清空，按钮可能不可用；输入区工具栏刷新按钮回读当前会话详情（2026-12-04 接入），生成中禁用；列表刷新按钮只取会话列表 |
| 9.8.30 | 执行提议权限记录 | 检查一次正常回答的 tool_calls、actions、审计和 Execution 列表 | execution.tasks.propose 可作为权限校验出现在 tool_calls/tool_invoke，但不创建任务；只有点击 action 并调 `/api/executions/tasks` 后才产生 pending_confirm 任务 |
| 9.8.31 | 会话脚本边界 | 核对 `e2e-ai-assistant.ps1` 的输入、输出和清理 | 同步 API + mock 主路径可覆盖结构、执行、顺序幂等、反馈、归档/恢复、删除和部分审计；degraded 仍可结构通过，主会话/消息/任务/审计保留，不是 UI 或真实模型验收 |
| 9.8.32 | 浮层入口与上下文联动 | 顶栏「AI 助手」/`Alt + A` 默认打开；告警详情点「问 AI 助手」；在选择器中新建会话并发送 | 默认入口无选择器并自动选中最近会话；告警入口先显示会话选择器，新建会话的 `context` 含 `alert_id`；浮层顶部展示当前页面上下文摘要；跨页路由切换后返回，消息与生成状态保留 |
| 9.8.33 | 排队生命周期 | 会话生成中连续发送第二条并观察队列；分别尝试置顶/删除/清空；点击「停止并清空队列」；刷新页面 | 第二条进入排队列表且首条完成后自动发送；置顶/删除/清空即时生效且只影响当前会话；停止后队列清空且不自动发送；刷新后排队条目与乐观消息丢失，服务端回合按取消/完成落库 |
| 9.8.34 | 普通闲聊分流 | 无告警/资源上下文的新会话发送「你好」；随后在同页发送「有哪些可用账号」 | 问候回答 `conversation_mode=casual`、`analysis.prompt_version=chat.system.casual.v2`，`tool_calls` 不含 `accounts.list`，`evidence/impact/recommendations/uncertainties` 为空，`insufficient_context=false`，前端为普通气泡且无风险标签/诊断区块/“上下文不足”；账号问题仍走诊断链路并自动注入 `accounts.list` |
| 9.8.35 | 诊断回答简明布局 | 发送会产生诊断结论和多条建议的问题，检查 AnswerCard 默认状态并展开「查看分析依据」 | 首屏突出摘要、关键证据缺口和最多前 3 条推荐操作；low/info 且无需确认时无风险标签；诊断结论、事实、依据、影响、缺失证据、工具/引用和生成追踪默认折叠且可展开；复制全文仍含完整诊断 Markdown |

> 前置：已执行迁移 `0049`、`0050`（0050 为消息幂等键）；9.8.3 的模型回答需要已启用类型 `b` provider。E2E 脚本：`scripts/e2e-ai-assistant.ps1` 对 9.8.2/9.8.3/9.8.7/9.8.8/9.8.9/9.8.10/9.8.15/9.8.16/9.8.17 只有**部分自动断言**：未完整覆盖 chat_session、审计脱敏、replayed=true、不再调用模型、invalid/用户消息反馈、并发幂等、跨用户、模型切换或浏览器 UI；归档 probe 实为 active 会话。9.8.32/9.8.33 为纯前端行为：浮层选择器/上下文联动由 `AIAssistantOverlay.spec.ts` 与 `aiContext.spec.ts` 覆盖，跨会话并发与同会话排队由 `useChat.spec.ts` 覆盖，跨页共享控制器、跨页队列置顶/删除与停止清队由 `BasicLayout.spec.ts` 覆盖；归档排队失败、删除会话清理与快捷键无专项测试，UI 需人工验收。
>
> 数据范围（9.8.13/9.8.14）：告警快照读取按对象数据范围过滤，分析路径与对话路径共用同一入口，映射与拒绝语义见 `ops/ai-contract.md` §10.6.4、§10.11。注意告警列表/详情接口的自身数据范围口径不在 AI 模块范围内。

### 9.9 相似案例记忆（migration 0051，阶段 1）

| # | 检查项 | 操作 | 预期 |
|---|--------|------|------|
| 9.9.1 | 有效反馈沉淀 | 对一条 `status=ok` 的回答提交 `valid` 反馈 | `ai_memory_case` 新增一条：`source_type=chat_message`、`source_message_id` 为该回答、`quality_score=1`、`status=active`；重复提交不新增第二条。memory E2E 已直接核对管理列表唯一性、quality_score=1 与 status=active（批次 N6 起，登记已于批次 J6 翻正） |
| 9.9.2 | 降级回答不入记忆 | 在无可用 provider（`degraded=true`）时提交 `valid` | 不生成案例；反馈接口仍返回 200。memory E2E 在该场景 SKIP，不能自动覆盖 |
| 9.9.3 | 检索注入与引用 | 用同一告警再次提问（或重复调用 `POST /api/ai/analyze-alert`） | 对话 `references` 含 `type=memory_case`、`id=case_id`；provider payload 含 `memory_cases`（分析接口为 `similar_cases`） |
| 9.9.4 | 无效反馈降分与淘汰 | 对同一回答连续提交两次 `invalid` | 第一次 `quality_score=1 → -1` 仍 `active`；第二次 `≤ -2` 转 `retired`；后续检索不再命中 |
| 9.9.5 | 跨用户隔离 | 用另一账号对同一应用/资源提问 | 不返回 A 用户的案例（`memory_status=empty`），日志不含案例摘要。memory E2E 已覆盖 API 级断言（批次 J6：第二用户绑 admin 角色——特权用户同样零命中是更强姿势）；日志侧属运维观察项 |
| 9.9.6 | 降级不阻断 | 停库或让检索失败后提问（可用错表/断连接复现） | 回答正常返回；审计 `memory_status=error`、`memory_used=0` |
| 9.9.7 | 审计字段 | `GET /api/audits?resource_type=ai&resource_id={session_id}` | `chat_message` payload 含 `memory_used` / `memory_status`，不含案例原文；自动 valid/invalid 的记忆增减不写独立 memory 审计 |
| 9.9.8 | 记忆管理列表 | admin 调用 `GET /api/ai/memory/cases?status=active&keyword=...`；非 admin 调用 | 返回脱敏案例列表（摘要/建议/质量分/状态）；非 admin 返回 403。`session_id/alert_signature/keywords` 为空时省略；admin 可按 user_id 查他人案例，无对象级数据范围 |
| 9.9.9 | 手动停用/启用 | `POST /api/ai/memory/cases/{case_id}/status` 依次提交 `retired`、`active` | 停用后提问不再命中该案例且审计 `memory_review`（`previous_status`/`status`）；启用后重新参与检索，质量分保持；重复提交同状态幂等且不新增审计 |
| 9.9.10 | 前端管理边界 | 检查 MemoryManager 的筛选、分页、详情和二次确认 | 页面支持 status/keyword/user_id/application_id/resource_id 筛选（2026-12-04 补齐），20/50/100 条 offset 分页（接口无 total，以返回条数推断下一页）；详情展示来源 session_id；停用有确认、启用没有；分页逻辑有 useOffsetPager.spec 覆盖，页面交互无 Vitest |

> 前置：已执行迁移 `0051`、`0054`；9.9.3/9.9.4 需要已启用类型 `b` provider。契约见 `ops/ai-contract.md` §10.14、§10.19。E2E 脚本：`scripts/e2e-ai-memory.ps1` 覆盖主循环（ask→valid→沉淀→memory_case 引用→两次 invalid→退役）+ 9.9.1 管理列表核对（同会话单案例、重复 valid 幂等、quality_score=1）+ 9.9.4 质量分逐次降级钉值（-3 退役）+ 记忆审计字段 + 批次 N6 管理列表检索（status active/retired 正反过滤、user_id 过滤、offset 分页、非法 limit 拒绝）；首条回答 degraded 会 SKIP 后 exit 0；`scripts/e2e-ai-memory.ps1` 已补跨用户隔离断言（批次 J6 覆盖 9.9.5：绑定 admin 角色的第二用户以相同上下文提问，断言不命中任何记忆案例——特权用户同样无法越过用户边界）；未覆盖 9.9.2/9.9.6/9.9.8/9.9.9/9.9.10 与完整 UI；`scripts/e2e-ai-knowledge.ps1` 额外覆盖记忆 retire 收尾。

### 9.10 知识沉淀（migration 0052，阶段 2）

| # | 检查项 | 操作 | 预期 |
|---|--------|------|------|
| 9.10.1 | 权限种子 | `go run ./cmd/migrate` 后查 `iam_permission` | 存在 `app:ai:knowledge:manage` 且绑定 `admin`；非 admin 调用返回 403 |
| 9.10.2 | 新建为草稿 | `POST /api/ai/knowledge/items`（scope=global，title/content） | 返回 `status=draft`、`origin=manual`；审计 `knowledge_edit` |
| 9.10.3 | 草稿不注入 | 用命中该应用/资源类型的会话提问 | system prompt 无「知识沉淀」段落，`references` 无 `knowledge_item`，审计 `knowledge_used=0` |
| 9.10.4 | 审核激活后注入 | `POST .../items/{item_id}/review` `{"action":"activate"}` 后再次提问 | system prompt 末尾出现知识段落（固定安全约束仍在最前），`references` 含 `knowledge_item`；`hit_count` +1；审计 `knowledge_review` |
| 9.10.5 | 编辑回草稿 | `PUT` 修改 active 条目的 title/content | 条目回到 `draft`、`reviewed_by` 清空；再次提问不再注入 |
| 9.10.6 | 停用立即失效 | `review` `{"action":"disable"}` 后提问 | 立即不再注入（无缓存残留） |
| 9.10.7 | 有效反馈计入 useful | 对注入了知识的回答提交 `valid` | 条目 `useful_count` +1；不会自动停用 |
| 9.10.8 | 低效自动停用 | 让某条目被注入 ≥5 次且从未获得 `valid` | 条目转 `disabled`，审计 `knowledge_review` 且 `action=auto_disable`；后续不再注入 |
| 9.10.9 | 审计可查 | `GET /api/audits?resource_type=ai&resource_id={item_id}` | 可查 `knowledge_edit` / `knowledge_review`，payload 含 `action` 与 `status` |
| 9.10.10 | 反馈聚合生成草稿 | 对同一应用积累 ≥3 条 `valid` 反馈后，在「AI 配置 → 知识沉淀」填写应用 ID 点击「反馈聚合生成草稿」 | 返回 `action=created`，生成 `origin=feedback_aggregate`、`status=draft`、`item_id=agg-<app_id>` 的条目；内容含历史案例摘要与建议；审计 `knowledge_edit` 且 `action=aggregate`。UI 已暴露 min_cases 输入（2026-12-04 起，默认 3），脚本未断言固定 item_id，需单独核对 |
| 9.10.11 | 聚合幂等与保护 | 再次聚合同一应用；随后把该条目激活并再次聚合 | 未激活时 `action=updated` 且条目仍只有一条；激活后 `action=skipped_active`，线上内容不被覆盖 |
| 9.10.12 | 聚合案例不足 | 对有效案例 <3 条的应用点击聚合 | 返回 `action=insufficient_cases`，不生成草稿，前端提示案例不足；`min_cases<=0` 默认 3，聚合取数最多 20 条 |
| 9.10.13 | 前端与验证边界 | 检查 KnowledgeManager 的展示、确认、聚合和迁移权限 | 详情弹窗展示审核人/审核时间/创建者/创建与更新时间（2026-12-04 接入）；激活/停用有二次确认；scope_ref 限 128 字符且非 global 提前校验非空；列表接入 20/50/100 条 offset 分页。分页逻辑有 useOffsetPager.spec 覆盖，页面交互无 Vitest；knowledge E2E 需要 0052+0054 |

> 前置：已执行迁移 `0052`、`0054`（knowledge E2E 会调用 memory/cases）。契约见 `ops/ai-contract.md` §10.15。管理入口：「系统设置 → AI 配置 → 知识沉淀」页签（列表 / 新建 / 编辑 / 激活 / 停用 / 删除 / 反馈聚合）。E2E 脚本：`scripts/e2e-ai-knowledge.ps1` 覆盖 9.10.2/9.10.3/9.10.4/9.10.6/9.10.7/9.10.10 及记忆 retire——含批次 X7 编辑回草稿停注入（9.10.5）与聚合幂等（9.10.11）、批次 N6 viewer 403 与低效自动停用（9.10.8）、案例不足聚合不产生条目（9.10.12）、知识文档摘要注入模型 system prompt（N4）与图片多模态 content parts 断言；仍未覆盖完整 UI 9.10.13，活体执行依赖 dev API+mock provider 环境。

### 9.11 受限 Agent Loop（阶段 3，无新迁移）

| # | 检查项 | 操作 | 预期 |
|---|--------|------|------|
| 9.11.1 | 追加只读工具 | 配置一个会在上下文不足时发起原生 `tool_calls`（`metrics.query`）的模型，提问 | 服务端执行追加取数后二次调用模型；响应 `tool_calls` 含该轮调用；审计 `chat_message` 的 `loop_rounds ≥ 1` |
| 9.11.2 | 执行类工具边界 | 让模型申请 `execution.command.run` / 缺参 `execution.tasks.propose`，并核对 Execution 列表 | `execution.command.run` 等未注册执行工具仍 `allowed=false`、`reason=tool is not allowed in agent loop`；批次 L5h 起 `execution.tasks.propose` 是唯一开放的提议工具，缺参/未知键返回 `allowed=true`、`mode=require_confirm`、`status=invalid_argument` 且不进入 Execution 创建链；有效参数也只能创建 `pending_confirm/pending_approval` 任务，真实执行仍须人工 CONFIRM；finalize 阶段另可做执行提议权限校验，二者不得混淆 |
| 9.11.3 | 轮数预算耗尽与强制收尾 | 让模型按不同参数持续申请 `metrics.query`（mock `MOCK_TOOL_INFINITE`） | 引擎 v2（2026-12-26 步骤 6 起）：4 轮取数仍未产出最终文本时追加一次**无工具**收尾调用（tools 为空，附收尾指令并先按 prompt 预算裁剪）；收尾返回有效文本则正常回答；收尾仍返回工具调用或空文本则不执行工具、不重试，返回 `status=degraded`、`degraded_reason=agent_loop_exhausted`，保留已获取观测；`chat_message` 审计记 `forced_final=true`（旧 `forced_convergence` 键已退役）。自动化：`e2e-ai-agent-loop.ps1` 钉住 `loop_rounds == 4`、`forced_final=true` 与降级审计；引擎/应用单测覆盖收尾成功、收尾仍调工具、空文本、预算裁剪与无工具断言 |
| 9.11.4 | 无进展轮次 | 让模型持续申请被拒绝的工具 | 引擎 v2 无独立的“连续两轮无进展即强制收敛”机制：拒绝观测如实反馈模型、不消耗额外纠正轮，持续不收敛由 maxRounds 硬顶兜底，4 轮后追加无工具收尾调用；收尾仍不收敛则耗尽降级。模型停止申请即当轮收敛。旧文本协议循环的纠正轮/强制轮语义已随批次 4.2 删除 |
| 9.11.5 | 审计可回放 | `GET /api/audits?resource_type=ai&resource_id={session_id}` | 每轮工具调用都有 `tool_invoke`；`chat_message` 含 loop_rounds（实际发起工具调用的轮数，含全部为拒绝/业务失败观测的轮次；纯文本最终回合与无工具收尾调用不计）、tokens、`forced_final`（是否执行过收尾调用）；旧 `forced_convergence` 键已退役。自动化：脚本钉住单发回答 `loop_rounds=0`、缺参提议轮 `loop_rounds=1`、耗尽 `loop_rounds=4` 且 `forced_final=true` |
| 9.11.6 | 重复申请语义 | 跨轮重复同工具同参数申请 | 引擎 v2（批次 4.2 起）**跨轮不去重**：重复申请会再次执行，死循环防护由 maxRounds 硬顶保证；无 denied/duplicate 记账。轮内相同 `tool_code+params` 只执行一次的硬约束已于 2026-12-13 在引擎层落地（`engine/loop.go`，未受理调用经 tool 消息如实反馈原因，审计记 `tool_calls_deduped`），原“v2 桥接层无硬执行”差距登记关闭 |
| 9.11.7 | token、时间与申请数预算 | 分别构造 prompt 超预算、turn_budget_s 过小、单轮超过 4 个不同参数申请 | prompt 裁剪到最小仍超预算时 `prompt_budget_exceeded`（v2 已落地，每轮重新估算）；时间耗尽 `turn_budget_exceeded`。单轮 ≤4 个不同 `tool_code+params` 申请的硬顶已于 2026-12-13 在引擎层落地（超出申请不执行并如实反馈，审计记 `tool_calls_capped`，原差距登记关闭）；token 80000 上限为配置项，预算语义由引擎单测覆盖 |
| 9.11.8 | 前端多轮展示 | 同工具不同参数、多轮调用后检查 AnswerCard/ContextPanel | tool_calls 跨轮有序保留；AnswerCard 使用 `tool_code+序号` 稳定 key 并按 round 分隔渲染；右侧目录仍是固定简表、每个工具只显示最后状态，完整时间线以 AnswerCard 为准 |
| 9.11.9 | Loop 脚本边界 | 核对 `e2e-ai-agent-loop.ps1` 的 SKIP、数据与断言 | 已覆盖（批次 1 补齐）：只读 Loop、提议工具缺参 `invalid_argument`（并断言本会话不产生 `ai_conversation` 执行任务）、发现工具、耗尽降级 `loop_rounds == 4`、单发回答 `loop_rounds=0`、图片多模态链路（mock `/__debug/last-request` 形状断言）。无 active 告警会 SKIP 后 exit 0。会话保留，token/时间预算分支靠引擎单测，不是 UI 验收 |
| 9.11.10 | 证据覆盖缺口 | 分别使用资源分组型规则、云产品级规则（无资源绑定）、SQLServer 等单引擎规则、零数据规则、超过 288 点曲线、长窗口和大规则集，检查模型实际 observations | 规则资源优先通过 CES `ListAlarmRuleResources` 补全并用其 count 校正 resource_count，透传 `resource_level`/`dimension_name`；分组规则再展开实例；无绑定规则按 namespace + 维度名发现实例兜底（`scope_source=resource_discovery`，resource_count 为空、scope_note 给出未匹配原因），并按引擎线索匹配实例，只有实例发现也取不到才 no_resource_scope；预算内尽量覆盖全部实例（单规则上限 200、6 并发），覆盖不全标记 sampled；有数据规则附带 `recent_*`（近 24h/60s）分钟级复核；零数据规则返回 `probe_point_count` 区分“近期无数据/窗口无点”。288 点定稿保留 `peak_at` 与破限片段/时长；频率判断按近端 24h/60s 复核给出近似值，不再要求 1s 原始数据或将其列为数据缺失 |

> 前置：契约见 `ops/ai-contract.md` §10.16（引擎 v2 语义：4 轮取数耗尽后追加无工具收尾调用、无跨轮去重、拒绝不消耗纠正轮）；无需新迁移。循环内不执行真实动作；批次 L5h 起 `execution.tasks.propose` 只可创建待确认/待审批任务且不得自动执行，`actions` 仍由服务端生成。`e2e-ai-agent-loop.ps1` 自动覆盖 9.11.1/9.11.2/9.11.3/9.11.5 及执行边界、单发口径、图片链路断言，需要 active 告警；9.11.7 预算分支由引擎单测与人工验收分别记录。9.11.4/9.11.6 已按 v2 语义重写——原强制收敛/跨轮去重行是旧文本协议循环的过时描述。

### 9.12 流式对话与取消（SSE，契约 §10.17）

| # | 检查项 | 操作 | 预期 |
|---|--------|------|------|
| 9.12.1 | SSE 事件流 | `curl -N -X POST http://127.0.0.1:8080/api/ai/chat/sessions/{session_id}/messages/stream -H "Authorization: Bearer <token>" -H "Content-Type: application/json" -d '{"content":"分析这个告警","context":{"alert_id":"<alert_id>"}}'` | 响应头含 `Content-Type: text/event-stream`、`Cache-Control: no-cache`、`X-Accel-Buffering: no`；依次收到 `stage:gathering`、`tool`（有告警上下文时）、`stage:thinking`、`delta(thinking)`、`delta(answer)`、`stage:answering`、`answer`；每条事件为 `data: <json>` + 空行，心跳为 `: ping` 注释 |
| 9.12.2 | 工具事件 | 用有 `alarm.analyze` 权限的账号发起 9.12.1 | 收到 `type=tool`、`tool_code=alarm.analyze`、`allowed=true`、`status=ok`；无权限账号收到 `allowed=false` 且带 `reason`，回答仍返回 |
| 9.12.3 | 业务错误转事件 | 对已归档会话调用流式接口 | HTTP 200，收到 `{"type":"error","code":"FAILED_PRECONDITION",...}`；无 `answer` 事件；不落 assistant 消息 |
| 9.12.4 | 缺 content | 请求体为空 | 写 SSE 之前返回 400（统一响应结构），无事件下发 |
| 9.12.5 | 客户端断开 / 停止 | 在用户消息已落库且尚未进入最终 answer 落库阶段时终止 curl（或前端点「停止生成」） | 命中取消检查点时保留 user、无 assistant，审计 `chat_canceled` 含 phase/result=canceled；首个 gathering 事件本身不保证 user 已落库，最终 answer 竞态另按 9.12.23 验收 |
| 9.12.6 | 幂等重放 | 同一 `client_message_id` 先调同步接口，再调流式接口 | 流式只收到 `gathering` + `answer`，`message_id` 与首次一致；不新增消息、不再次调用模型；审计 `chat_message` 带 `replayed=true` |
| 9.12.7 | 前端阶段提示与停止 | AI 助手页发送长问题；发送中点击「停止生成」 | 阶段提示按事件切换；thinking delta 可展示过程文本，answer delta 只显示“已生成 N 字”；停止后回读、无本地半成品并提示已停止，不能推广为所有断流都不落 assistant |
| 9.12.8 | SSE 心跳 | 让模型调用持续 >15s（或临时调小 `sseHeartbeatInterval`） | 事件之间出现 `: ping` 注释且连接不断；客户端解析器忽略注释行 |
| 9.12.9 | 回合时间预算 | 临时设置 `AIOPS_AI__TURN_BUDGET_S=2`，让模型调用阻塞超过预算 | 返回 `status=degraded`、`degraded_reason=turn_budget_exceeded`；保留已获取的只读观测；审计 `chat_message` 记录该原因 |
| 9.12.10 | 流式长回答超时语义 | provider `timeout_ms=30000`，mock 持续输出增量超过 30s | 不被 30s 总超时切断；首块 60s / 空闲默认 180s 内持续输出即继续，最终 `status=ok`；总时长受 `turn_budget_s` 约束；`ai.stream_idle_timeout_s` 可调且低于 30s 按 30s 处理 |
| 9.12.11 | 首块前重试 | mock 首次返回 429（带 `Retry-After`）或 5xx，随后成功 | 服务端退避后重试，最多 2 次；最终正常返回 `answer`；审计可见本轮成功 |
| 9.12.12 | 部分保留 | mock 输出部分 `delta` 后断开/静默超过空闲阈值 | 返回 `status=incomplete`、`answer.incomplete=true`、`incomplete_reason` 有值；观测保留，assistant 落库且重放保留标记；前端显示橙色中断原因，但旧 key 重试只重放，不等于重新生成 |
| 9.12.13 | 已输出不重试 | mock 输出部分内容后断开 | 不发起第二次模型请求（避免重复文本）；走 9.12.12 的部分保留路径 |
| 9.12.14 | 非重试错误 | provider 返回 400/401/403 | 不重试，直接失败；不产生 `incomplete` 回答 |
| 9.12.15 | 429 退避重试 | mock 首次 429（`Retry-After: 1`），随后成功 | 服务端退避后重试成功；最终 `status=ok`，耗时约 1s 以上 |
| 9.12.16 | 429 配额恢复提示 | mock 持续 429，响应体含 `quota resets in 2h` | `status=degraded`、`degraded_reason=provider_rate_limited`；`uncertainties` 含“预计约 2 小时后恢复”；前端失败提示直接展示该文案 |
| 9.12.17 | 慢流不被总超时切断 | mock 慢流持续输出约 45s | `status=ok` 且耗时 >30s，证明流式不再受 30s 总超时约束 |
| 9.12.18 | 首块等待提示 | 前端发送长问题，模型 1s 内无回答增量 | 阶段提示显示“已等待 Ns”；收到首个回答增量后切换为“已生成 N 字” |
| 9.12.19 | 跨会话并发与同会话排队 | 会话 A 生成中：新建会话 B 并发送；再在 B 连续发送第二条 | A/B 可同时生成，会话列表分别显示「生成中」；切回 A 不串消息、不丢后台回答；B 第二条进入队列，首条完成后自动发送；同一会话内不并发 |
| 9.12.20 | 空闲计时不被心跳误判 | mock 只发送 `: ping` 注释（间隔小于空闲阈值）后再发送正文 | 空闲计时被注释行重置，不返回 `incomplete`，最终正常 `answer` |
| 9.12.21 | 输出超限 | mock 输出部分正文后返回 `finish_reason=length`，再发 `[DONE]` | 返回 `status=incomplete`、`incomplete_reason=output_truncated`、`degraded_reason=output_truncated`；不重试；前端提示“达到模型输出长度上限”，不出现“模型不可用”文案 |
| 9.12.22 | 中断原因透出 | mock 触发 `stream_idle_timeout` / `stream_read_error` / `empty_model_response` | `chat_message` 审计含 `incomplete_reason`；assistant `answer.incomplete_reason` 保留具体值；前端橙色横幅显示中文原因，未知原因原样透出 |
| 9.12.23 | 最终 answer 竞态 | 在 assistant 已落库后模拟最终 answer 写失败/客户端断开，再获取详情 | 已落库 assistant 不回滚，也不补写 chat_canceled；只有取消检查点前才保证不写 assistant，必须重新获取详情判断实际状态 |
| 9.12.24 | 传输中断与重试 | 模拟无 answer/error 的连接中断后回读，再点击重试；与主动 stop 对比 | 当前工作台可能仍显示 failed，即使回读已有回答；旧 key 重试只重放并可能本地重复消息。主动 stop 与传输中断不是同一 UI 结果 |
| 9.12.25 | 流式脚本清理与覆盖 | 核对 `e2e-ai-stream.ps1` 的会话、临时文件、mock 和 `-SkipSlow` | 临时文件/mock fixture 清理，业务会话/消息/审计保留；慢流可跳过。无告警时不覆盖 tool 事件，缺参主要匹配 INVALID_ARGUMENT，重放未直接证明 replayed=true/不再调模型 |

> 前置：契约见 `ops/ai-contract.md` §10.17 / §10.17.7；`ai.turn_budget_s` 默认 600s，服务端 read/write timeout 必须 ≥ 预算+60s；`ai.stream_idle_timeout_s` 默认 180s（最低 30s，建议 180–300s）。E2E 脚本：`scripts/e2e-ai-stream.ps1` 通过脚本化 mock 自动覆盖 9.12.1/9.12.3/9.12.4/9.12.5/9.12.6 的部分断言及 delta；9.12.2 工具事件需另带告警，9.12.7/9.12.8 前端与心跳需人工抽检，9.12.9 由单测覆盖。9.12.10–9.12.17 由 toolgateway/application 测试覆盖，E2E 的 `MOCK_STREAM_429` / `MOCK_STREAM_429_ALWAYS` / `MOCK_STREAM_PARTIAL` / `MOCK_STREAM_SLOW` 分支另覆盖 9.12.11/9.12.12/9.12.15/9.12.16/9.12.17（`-SkipSlow` 可跳慢流）。9.12.18 需人工抽检；9.12.19 由 useChat.spec.ts 覆盖跨会话并发/同会话排队，UI 仍需人工；9.12.20/9.12.21 由 chat_stream_retry_test.go 覆盖，9.12.22 由 chat_service_test.go 与 toolReason.spec.ts 覆盖。9.12.23–9.12.25 当前只登记边界，不把脚本存在写成已通过。

### 9.13 会话只读分享（migration 0053，契约 §10.18）

| # | 检查项 | 操作 | 预期 |
|---|--------|------|------|
| 9.13.1 | 创建分享 | 会话列表点「分享」，选 7 天后点「生成链接」 | 返回 `share_id`、`token`、`share_url`；`expires_at` 约为 7 天后；弹窗展示可复制链接；审计 `chat_share_create` |
| 9.13.2 | 访问分享（另一账号） | 用另一具备 `app:ai:chat` 的账号打开 `share_url` | 只读渲染会话历史与结构化回答；顶部有只读提示；无输入框、反馈与「生成执行计划」按钮 |
| 9.13.3 | 撤销后失效 | owner 在弹窗点「撤销」，再用同一链接访问 | 撤销成功；链接访问返回 404，页面提示「链接不可用」；审计 `chat_share_revoke` |
| 9.13.4 | 过期失效 | 手工把 `ai_session_share.expires_at` 改到过去，再访问 | 返回 404（与撤销不可区分）；不泄露会话内容 |
| 9.13.5 | owner 边界 | 非 owner 调用创建/列表/撤销接口 | 返回 403 `PERMISSION_DENIED`；跨会话的 `share_id` 撤销返回 404 |
| 9.13.6 | 上限与参数 | 同一会话连续生成 11 条有效链接；再传 `expires_in_hours=0`/`721` 创建 | 第 11 条返回 409 `FAILED_PRECONDITION`；0 取默认 7 天；721 返回 400 |
| 9.13.7 | 会话删除联动 | 分享后删除源会话，再访问链接 | 返回 404；不返回任何消息 |
| 9.13.8 | 审计与日志脱敏 | `GET /api/audits?resource_type=ai&resource_id={session_id}`；再查看后端访问日志中的分享访问记录 | 可查 `chat_share_create` / `chat_share_revoke` / `chat_share_view`；审计 payload 无 token、无消息正文；访问日志路径显示为 `/api/ai/chat/shares/<redacted>` |
| 9.13.9 | 未装配降级 | 未注入分享仓储的环境调用分享接口 | 返回 503 `UNAVAILABLE`；普通对话、流式与归档不受影响 |

> 前置：已执行迁移 `0053`；分享为**对内只读**，不提供匿名/对外链接。契约见 `ops/ai-contract.md` §10.18；应用层用例见 `internal/ai/application/chat_share_test.go`。E2E 脚本 `scripts/e2e-ai-assistant.ps1` 自动覆盖 9.13.1/9.13.3/9.13.8 与 9.13.2 的“链接可访问”部分（同账号访问）；9.13.2 的跨账号语义、9.13.4 过期、9.13.5 owner 边界、9.13.6 上限与参数由单测覆盖（过期需改库后人工复查 UI），9.13.9 未装配降级由单测覆盖、标准装配下不可复现。
### 9.14 规则体检只读工具（migration 0055/0062，契约 §10.12.1）

| # | 检查项 | 操作 | 预期 |
|---|--------|------|------|
| 9.14.1 | 工具权限种子 | `go run ./cmd/migrate` 后查 `iam_ai_tool_permission` / `iam_role_ai_tool_permission` | 存在 `alert.rules.list` 与 `alert.rules.health`（均 read_only）且绑定 admin；非 admin 经原生 `tool_calls` 申请时返回 `allowed=false` |
| 9.14.2 | 规则列表参数与证据 | 让模型申请 `alert.rules.list`，params 带 `namespace=SYS.RDS`、`limit<=50` | 观测 `status=ok`，`data.rule_count>=1`，规则含 `metric/operator/threshold/unit/window_seconds/resource_count/resources`；回答 `references` 含 `observability_evidence`；`tool_invoke` 审计带 `evidence_id` |
| 9.14.3 | 自由指标参数 | 让模型申请 `metrics.query`，params 带 `namespace/metric/dimensions/from/to/period` | 观测 `status=ok`；缺省字段由告警推导；`period=3600` 时 30 天窗口通过，>30 天、>7 天且 `period<3600`、或点数>1440 返回 `status=invalid_argument` |
| 9.14.4 | 账号数据范围 | 用无权访问该 integration 账号的账号发起规则/指标工具 | 观测 `allowed=true`、`status=permission_denied`，不返回规则/指标数据；审计 `result=partial` |
| 9.14.5 | Loop 审计 | `GET /api/audits?resource_type=ai&resource_id={session_id}` | `chat_message` 含 `loop_rounds` 与实际规则/指标工具码；每个 `tool_invoke` 含 `evidence_id`；无执行类工具调用 |
| 9.14.6 | huawei ak_sk 真实规则 | 用带 `alerts` 能力的真实 ak_sk 账号申请规则列表（参数含 account_id/namespace/region） | 观测 `status=ok`、`rule_count>=1`；规则含 metric/operator/threshold/window_seconds；`tool_invoke` 审计带 `evidence_id` |
| 9.14.7 | huawei agency 不支持 | 用 agency 账号申请规则列表 | 观测 `status=unsupported`、reason 稳定；回答仍正常返回 |
| 9.14.8 | 批量规则体检 | 让模型申请 `alert.rules.health`，params 带 `namespace=SYS.RDS`、`limit<=20`、30 天窗口与 `period=3600`，另覆盖资源分组型与云产品级规则 | 观测 `status=ok`，每条规则含统计字段与 `scope_source`（rule / resource_group / resource_discovery）；资源分组型展开实例、云产品级按 namespace 发现实例兜底，均最多 3 实例抽样并取越限最严重样本（`checked_resources`/`sampled` 标明覆盖）；只有实例发现也取不到才 `no_resource_scope`，审计 evidence_id 取首条成功证据 |
| 9.14.9 | 规则体检边界 | `limit=21`、超过 30 天、>7 天且 `period<3600`、只传 `from`；再检查 288 点定稿、全实例覆盖与分钟级复核 | 非法参数返回 `status=invalid_argument` 且不取数；单条失败不阻断其它规则，总预算（180s）耗尽剩余 `skipped/rule health query timeout`，主查询超过 400 次剩余 `skipped/rule health query budget exhausted`；预算按广度优先分配，单规则最多 200 实例、6 并发，覆盖不全标记 sampled；有数据规则附带 `recent_*`（24h/60s）。288 点定稿统计按全量并保留峰值时刻/越限时长，小时级 max 仍不能还原原始秒级误报 |
| 9.14.10 | 越限时段画像与根因证据 | 对一条 30 天窗口的 RDS 复制延迟规则申请 `alert.rules.health`，构造越限点集中在每日同一小时的数据 | 规则含 `breach_by_hour`（24 桶）、`breach_top_hours`、`breach_days`、`peak_at_local` / `breach_first_at_local`，观测 `data.timezone` 与统计一致；回答引用时段画像形成假设；如怀疑备份窗口，应申请 `rds.backup.query` 核对策略/最近备份记录；未取得证据时列入 `uncertainties`，不得只建议放宽阈值 |

> 前置：已执行迁移 `0055` 与 `0062`；契约见 `ops/ai-contract.md` §10.12.1 / §10.16。E2E 脚本：`scripts/e2e-ai-rules.ps1`（脚本化 mock 模型 + fake `auth_type=none` 账号，自动覆盖 9.14.1/9.14.2/9.14.3/9.14.5；9.14.4 数据范围拒绝、9.14.6 real ak_sk、9.14.7 agency 不支持、9.14.8/9.14.9/9.14.10 批量体检与时段画像由单测覆盖，真实账号需手工回归）。

### 9.15 AI 上下文发现工具（migration 0056，契约 §10.12.1）

| # | 检查项 | 操作 | 预期 |
|---|--------|------|------|
| 9.15.1 | 工具权限种子 | `go run ./cmd/migrate` 后查 `iam_ai_tool_permission` / `iam_role_ai_tool_permission` | 存在 `accounts.list` / `resource.analyze` / `resources.list` / `assets.get` / `changes.list` / `logs.search` / `traces.search` / `topology.get`（read_only）且绑定 admin；非 admin 申请返回 `allowed=false` |
| 9.15.2 | accounts.list 自动注入 | 无告警上下文的新会话发送诊断/运维问题（如「有哪些可用账号」） | `tool_calls` 含 `accounts.list`（`status=ok`），观测 `data` 含 `accounts/total`；`tool_invoke` 审计可见；账号清单进入模型 prompt。短问候/闲聊例外见 9.8.34 |
| 9.15.3 | resource.analyze 资产上下文 | 资产页选中云同步 RDS 资源后提问 | `tool_calls` 含 `resource.analyze`；观测 `data` 含 `account_id/region/namespace/dimensions`；随后 `metrics.query` 缺省字段按资源推导 |
| 9.15.4 | 观测页云维度资源 | 观测页执行一次指标查询后提问（上下文 `resource_id` 为 instance_id） | `resource.analyze` 按 `cloud_resource_id` 命中并带入账号/区域/维度；资源未同步时 `reason=resource_not_found`，回答降级不中断 |
| 9.15.5 | resources.list 纯对话发现 | 无告警/资源上下文提问「列出 RDS 实例」 | 模型申请 `resources.list`；观测 `resources` 含 `cloud_resource_id/namespace/dimension_name`；账号缺失时 `status=skipped`、`reason=no_account` |
| 9.15.6 | 数据范围 | 用无权访问该集成账号的账号申请 `resource.analyze` / `resources.list` | `status=denied` / `permission_denied`；不返回资源数据；审计 `result=partial` |
| 9.15.7 | 前端提示具体化 | 无上下文且模型返回 `insufficient_context` | ChatPanel 按 skipped reason 展示具体补全指引（缺账号 → 云账号接入；缺命名空间/维度 → 资产管理；缺指标名 → 提示补充指标名） |
| 9.15.8 | 资源维度推导 | 对 `SYS.RDS` 资源提问 CPU 指标 | 缺省 `dimensions` 为 `rds_cluster_id` 且值为资源主维度；阈值不因资源推导而臆造 |
| 9.15.9 | assets.get 资产详情（批次 J5a） | 对话提问「payment-service 应用的资源详情」或对已知业务 ID 追问 | 模型申请 `assets.get`；观测 `assets` 含资产类型/归属应用/验证状态/云关联；应用排前；keyword 模式范围被拒对象剔除不报错；asset_id 未命中返回 `skipped/asset_not_found`；输出不含 labels 原文与完整私网 IP |
| 9.15.10 | changes.list 变更浏览（批次 J5b） | 对话提问「最近一周 payment-service 的高风险变更」 | 模型申请 `changes.list`；观测 `changes` 含 change_id/title/risk_level/status/应用归属/关键时间；窗口按创建/计划/完成时间重叠判定；无命中返回 `status=ok` 空数组；输出不含发布计划/变更报告原文 |
| 9.15.11 | logs.search 日志检索（批次 J5c） | 对话提问「payment 服务最近一小时有没有 ERROR 日志」 | 模型申请 `logs.search`；观测 `entries` 含 timestamp/level/service/message（截断 200 字符）；无命中返回 `status=ok` 空数组；账号缺失 `skipped/no_account`；输出不含 labels；`evidence_id` 随观测返回 |
| 9.15.12 | traces.search / topology.get（批次 J5d） | 对话提问「payment 服务最近一小时有没有错误链路」或「该服务依赖哪些下游」 | 模型申请 `traces.search` / `topology.get`；spans 不含 attributes（IP 边界）；拓扑节点 ≤50/边 ≤100 超出时 `truncated=true`；无命中 `status=ok` 空结果；账号缺失 `skipped/no_account` |
| 9.15.13 | AI 提议执行计划（批次 L5h，用户决策开放） | 告警会话中对话："请按匹配的处置预案为我生成执行计划"（需账号具备 `app:executions:create` + 已绑 `execution.tasks.propose`/`runbooks.list` 工具权限） | 模型先 `runbooks.list`（推荐项排前、默认参数值不暴露）再 `execution.tasks.propose`；创建的任务 `source_type=ai_conversation`、名称带 `[AI 建议]`、**即使低风险也是 `pending_confirm`**（high/critical 为 `pending_approval`），`parameters._ai_proposal` 记录理由；回答带 `view.execution` 直达执行页；**未自动执行**，须在执行页输入 CONFIRM；审计含 `tool_invoke` + `execution_propose` + Execution `create_from_runbook`（actor=当前用户）；仅问诊断结论（未要求计划）时不应创建任务；单测覆盖闭集 Schema/配额/权限/复用/不可见（`chat_tool_execution_test.go`、两适配器测试），live 模型行为留 dev |
| 9.15.14 | 提议工具的拒绝面（批次 L5h） | ① 无 `app:executions:create` 账号对话要求生成计划；② 把 `risk_level`/`environment` 等写进工具参数；③ 同会话重复提议同模板；④ 一回合要求提议 3 个计划；⑤ 配置 `ai.execution_propose_enabled=false` | ① 观测 `denied`，原因含缺少的权限码，无任务；② `invalid_argument`（闭集 Schema，未知键整体拒绝），无任务；③ 复用既有未终态任务（`duplicate=true`）；④ 第 3 个 `quota_exceeded`；⑤ 工具不再下发给模型、提示词段消失，强行调用按 `tool is not allowed in agent loop` 拒绝，`runbooks.list` 仍可用。**2026-12-16 203 实测（外部 mock 模型，`e2e-ai-agent-loop.ps1` PASS）**：分支②已 live 验证——缺参 `invalid_argument`（`mode=require_confirm`）、本会话不产生 `ai_conversation` 执行任务、`tool_invoke` 审计形状精确断言；①③④⑤仍未 live 验证（①依赖非 admin 角色矩阵未开通） |

> 前置：已执行迁移 `0056`；契约见 `ops/ai-contract.md` §10.12.1。E2E 脚本：`scripts/e2e-ai-agent-loop.ps1` 的 `MOCK_TOOL_DISCOVERY` 分支自动覆盖 9.15.2 / 9.15.5 的链路；9.15.3 / 9.15.4 / 9.15.6 / 9.15.8 由单测与手工验收覆盖（需要真实云同步资源）。
### 9.16 图片输入（migration 0059，契约 §10.20）

| # | 检查项 | 操作 | 预期 |
| --- | --- | --- | --- |
| 9.16.1 | 视觉开关与目录 | 在「AI 配置 → Provider 管理」为类型 b provider 开启「视觉能力」，调用 `GET /api/ai/chat/models` | 列表与 models 返回 `vision_enabled=true`；聊天页图片按钮变为可用 |
| 9.16.2 | 上传与粘贴发送 | 选择视觉模型，粘贴截图或上传图片（可附加文字）发送 | 图片随消息发送，用户气泡显示缩略图；回答包含图片理解内容；provider payload 为多模态 content（text + image_url） |
| 9.16.3 | 非视觉模型拦截 | 切换到未开启视觉的模型后带图发送 | 400 `INVALID_ARGUMENT`；用户消息未落库、未调用模型；前端提示开启视觉或更换模型 |
| 9.16.4 | 纯图片消息 | 不填文字只发图片 | 服务端补默认提问「请分析这张图片。」；回答正常返回 |
| 9.16.5 | 参数边界 | 分别构造 4 张图片、GIF、远程 URL、非法 base64、单张 >2MB 的请求 | 均 400 `INVALID_ARGUMENT`；空文本且无图仍在 SSE 之前返回 400 |
| 9.16.6 | 历史与分享回显 | 刷新会话详情；创建只读分享并打开链接 | 会话详情用户消息 `images` 正常回显缩略图；分享接口同样返回 `images`，共享页复用 `ChatMessageImages` 渲染附图缩略图（2026-12-03 补齐）；分享页无输入入口 |
| 9.16.7 | 审计与脱敏 | 查 `GET /api/audits?resource_type=ai&resource_id={session_id}` 与后端日志 | `chat_message` 含 `image_count`；审计 payload、日志与 Prompt 文本字段不含图片 base64 |

> 前置：已执行迁移 `0059`；图片理解效果需真实视觉模型验证，报文与拒绝语义由 `internal/ai/application/chat_images_test.go`、`internal/ai/toolgateway/chat_vision_test.go` 自动覆盖；前端工具函数由 `web/src/views/ai-assistant/composables/imageInput.spec.ts` 覆盖。图片多模态注入链路已有 API 级 E2E（`e2e-ai-agent-loop.ps1` 批次 E7 与 `e2e-ai-knowledge.ps1` 批次 X7 均断言图片附件以 multimodal content parts 到达模型），剩余空白为分享页浏览器渲染侧（PowerShell harness 覆盖不到）与真实视觉模型效果，9.16 各项效果类仍需人工验收；ShareDialog/SharedSession/useChat 图片链路无专项前端测试。

### 9.17 RDS for PostgreSQL 历史会话（migration 0061，契约 §10.21）

| # | 检查项 | 操作 | 预期 |
| --- | --- | --- | --- |
| 9.17.1 | 工具权限与真实只读采集 | 执行 `.\scripts\e2e-postgres-history.ps1 -AlertId <长事务告警ID>` | `postgres.activity.query.status=ok`；现有云账号返回历史会话；activity 为 `ai.postgres_activity.v2`，输出 activity 与独立 Top SQL/等待事件证据 ID 和 `diagnosis`，无 kill/自由 SQL/数据库直连 |
| 9.17.2 | IAM 与功能缺口 | 分别缺少 `rds:instance:getHistorySession/getWaitEvent/getTopSql` 或实例不支持历史会话时运行；另对照缺少可选 `rds:instance:list` | 主接口失败明确为 error/permission_denied；辅助接口失败进入 `missing_evidence/collection_errors`，不得伪装成无等待或无 SQL；缺少 `rds:instance:list` 不阻断采集，但 `limitations` 必须含 `sample_time_timezone_unresolved_assume_utc` |
| 9.17.3 | 空闲事务分类 | 历史会话含 `idle in transaction` 且事务时长 >0 | `root_cause.code=idle_in_transaction`、`status=confirmed`，页面显示“分类已确认”而非“已确认根因”；应用原因仍未定并缺少 `application_logs`；事实含会话、Query ID 和匹配 Top SQL 的脱敏摘要；`Client/ClientRead` 不得解释为锁等待 |
| 9.17.4 | 活跃长 SQL 分类 | 历史会话含 `active` 且事务时长 >0 | `root_cause.code=active_long_query`、`status=suspected`；说明仍需执行计划和等待事件，不臆造慢因 |
| 9.17.5 | 锁等待分类与 lock 证据门槛 | 会话含 `wait_event_type=Lock` 且 `blocked_process_id` 返回有效阻塞者；再构造无有效阻塞者/畸形数组/lock 落库失败对照 | 成功路径生成独立 `postgres_lock` 证据（`schema_version=ai.postgres_lock.v1`、独立 evidence_id、`source_evidence_id` 指向 activity），`root_cause.code=lock_wait`、`status=suspected` 且 `evidence_ids` 同时含 activity/lock；事实含 `/edges/{i}`，只陈述锁等待和直接阻塞者，不断言阻塞者根因或是否终止会话。对照路径保持 `undetermined` 并列 `postgres_lock` 缺失，不得仅凭 wait_event 或原始 blocked 文本升级 suspected |
| 9.17.6 | 无现场/失败降级 | 采集失败或窗口内无可分类会话 | `root_cause.status=undetermined`，页面显示缺失证据和三类待验证假设；不得输出“未提交/持续阻塞”等确定根因 |
| 9.17.7 | 脱敏、生命周期与时区 | 检查真实或 mock 会话、Top SQL、activity/lock/维度证据 payload 和 Prompt | 无原始 SQL、字符串/数字字面量、注释、用户名或完整客户端标识；v2 activity 不嵌入原始 `sessions/wait_events/top_sql` 数组，按 pid 展示 `session_lifecycles` 首末采样、状态转移、轮次、`source_session_sample_count`、拉取上限与覆盖窗口；Top SQL/等待事件是独立证据；实例时区可解析时采样时间为带 offset 的 RFC3339，不可解析时有 UTC 假设 limitation；lock edge 只含 PID、captured、采样/数据库、状态、等待事件、应用名和 Query ID，不含用户名/客户端/SQL；上游 total_count、original/retained、truncated 与 lock limitations 可见 |
| 9.17.8 | 双入口一致性 | 分别调用 Chat 与 `POST /api/ai/analyze-alert` | Chat observations 含 `postgres.activity.query` 且 `data.lock_evidence`/`data.top_sql_evidence`/`data.wait_event_evidence` 可见；分析 payload/user prompt 含 `postgres_activity` 与平级 `postgres_lock`/`postgres_top_sql`/`postgres_wait_events`；两端 `diagnosis` 语义一致 |
| 9.17.9 | 快照 fail-closed 与截断 | 停用快照存储或制造写库失败；构造超限 payload | 原 `ok` activity 结果转为 `error`（`postgres_snapshot_store_disabled`/`postgres_snapshot_persist_failed`/`postgres_lock_snapshot_persist_failed`）并清空 evidence_id，不进入模型；activity 超限先压缩生命周期明细且每个保留 pid 至少保留诊断优先级最高的一条状态转移，再按轮次均衡淘汰低优先级 pid，不能串行清空 Top SQL/等待事件；维度快照使用独立字节预算并从尾部裁剪聚合行/等待行，维度写库失败只进入 activity `missing_evidence` 不让 activity 整体失败；lock 超限从尾部丢 edge，计数与 `truncated` 保留，只有会话源或 activity 生命周期截断才记 `source_activity_truncated` limitation |
| 9.17.10 | 慢日志/错误日志证据采集 | 窗口内实例存在慢 SQL 或错误日志（如死锁）时执行 9.17.1 同一脚本或 Chat 补采 | 生成独立 `postgres_db_log` 快照（`schema_version=ai.postgres_db_log.v1`、独立 `ev-<uuid>`、常规 `collection_source=rds_slow_error_log_api`，LTS 回退接管时 `rds_slow_error_log_api+lts_rds_logs`）；慢日志条目保留云上原始统计字符串（count/time/lock_time）、`sql_hash` 与脱敏 `sql_summary`，无 SQL 原文/字面量/用户名/完整 IP；错误日志含确定性 `error_class`（死锁为 `deadlock_detected`）与脱敏首行摘要，DETAIL 锁链摘要保留但 `(col)=(value)` 键值掩码为 `=(?)`、`level=STATEMENT/HINT` 独立条目整条跳过（`limitations` 可见跳过计数）、STATEMENT 内容绝不落库只见 `has_statement` 标记；payload 超限时两侧轮流裁剪，慢日志/错误日志都有代表而非单侧归零；证据详情接口可回放该快照，诊断事实 `/error_logs/{i}`/`/slow_logs/{i}` 通过 pointer 校验保留在最终回答中 |
| 9.17.11 | db log 接入诊断链 | 同 9.17.10 场景查看 diagnosis 与 coverage | `diagnosis.evidence_coverage` 含 `postgres_db_logs` 条目且为 `optional` 级别（缺失/失败只降级 `optional_missing`，不阻断分类）；事实区出现慢日志（pointer `/slow_logs/{i}`）与错误日志（pointer `/error_logs/{i}`）事实并引用 db log 证据 ID；analyze-alert payload 平级含 `postgres_db_log`，Chat observation 含 `data.db_log_evidence`，补采响应含 `db_log_evidence_id` |
| 9.17.12 | db log 部分失败与 fail-closed | 构造仅慢日志侧权限缺失/超时；再制造 db log 快照写库失败 | 单侧失败：另一侧数据保留，失败侧进入该快照自身 `missing_evidence`（`postgres_slow_log`/`postgres_error_log`）与 `collection_errors`，activity 主证据 `missing_evidence` 不受污染、状态不变；两侧都失败时 db log 快照整体 `error`；写库失败只把 db log 转为 `error`（`postgres_db_log_snapshot_persist_failed`）并清空条目与 evidence_id，activity/lock 证据不受影响 |
- [ ] 9.17.13 应用日志证据（ai.application_log.v1）：真实环境执行 `scripts/e2e-postgres-history.ps1 -AlertId <长事务告警ID>`；长事务告警分析后 coverage `application_logs` 为 application_cause_required/ok（v2 profile 口径，本文此前误写 optional）且带 evidence_id；证据详情 API 可回放快照；日志条目 IPv4 已掩码、正文不超过 300 字符；ERROR/WARN 条目优先生成事实且指针 `/entries/{i}` 有效；应用日志缺失或精确候选零条目时 `missing_evidence` 如实含 `application_logs` 且不阻断分类；快照 account_id/provider 归属真实日志后端而非 RDS 账号，`fake=true` scaffold 不得进入 entries；服务名仍为精确匹配；migration 0069 后可在应用中维护 `observability_service_names` 并建立上游资源 `depends_on` RDS 的手工关系，快照 `query.service_candidate_sources` 应区分 `cmdb_alias/cmdb_application/cmdb_resource/session_application_name`；CMDB 未登记/依赖缺失/权限跳过以 limitation 如实呈现，所有候选查询成功但零条目时出现 `no_entries_for_exact_service_candidates`；若伴随服务查询失败，证据不得表现为确定空结果。——203 live 2026-12-17：克隆当前时间 fixture 实测核心链路：schema v1/status=ok/evidence_id 回放、64 条 warn 条目均 ≤300 字符、IPv4 掩码、facts /entries/0..2 指针有效、account_id/provider 为真实日志后端非 RDS、service_candidate_sources 四类齐全（cmdb_alias/cmdb_application/cmdb_resource/session_application_name）、零命中 limitation no_entries_for_exact_service_candidates ✓；脚本断言已修（application_cause_required）；ERROR 优先/fake scaffold 排除/缺失不阻断分支与脚本整体跑通未实测，暂保持未勾选
- [ ] 9.17.14 长事务回答事实锚点与维度快照裁剪：模型正常时应保留引用具体事实（会话数/最长时长/application_name/Query ID/脱敏 SQL）的 summary 与建议；模型失败、缺失字段或输出无事实锚点时，平台兜底模板必须包含这些事实，建议覆盖 autoCommit、提交/回滚、连接归还和 statement_timeout 设置位置，且 `source_id=postgres-long-transaction.v2`；v2 会话事实在事务于窗口内结束时锚定支撑分类的状态转移而不是 idle 首/末采样；构造超限维度快照时 Top SQL 已按 SQL hash/Query ID 聚合，独立快照只按字节预算从尾部缩减聚合行，不因 activity 超限被整段丢弃。
| 9.17.15 | LTS IAM 自动发现与 RDS LTS 回退（2026-12-23） | 单测/live | 华为 ak_sk 账号未配置显式 LTS 流且未设置 `lts_auto_discover:false` 时，LTS 日志查询经 `ListLogGroups`/`ListLogStreams` 自动发现并按 `service` 匹配流名/别名/组名/标签（显式流配置优先且不触发发现；空 service/无匹配返回空不扫全流；`lts_auto_discover:false` 无显式配置时显式失败；发现结果缓存 5 分钟，`_service_type=DBS`/RDS 日志流可被 `SearchRDSLogs` 按 `instance_id` 关键词检索并按 labels 校验 `instance_id`/`log_type`）。`postgres_db_log` 某侧 RDS API 无数据或失败且 LTS 自动发现启用时回退 LTS：复用脱敏 mapper、STATEMENT/HINT 过滤与缺失/失败口径，来源标 `rds_slow_error_log_api+lts_rds_logs`，记录 `slow_log_rds_api_error_fallback_lts`/`error_log_rds_api_error_fallback_lts`/`lts_*_log_truncated`；RDS 非空优先；`lts_auto_discover:false` 保持原行为。——203 live 2026-12-23（工作区 tar 部署 `AIOPS_COMMIT=439da3a-lts`、仅重建 api、回滚标签 `rollback-20261223_1511`、`/readyz` 0129/0129 ready、web 200、203 仓库 clean）已验证：无显式 LTS 配置的 203 华为账号经 `/api/observability/logs/search` 自动发现精准命中原生 `jg-prod-rds-mysql-slowlog`/`jg-prod-rds-mysql-errorlog` 并返回真实日志；真实凭据 `SearchRDSLogs` 对 `jg-prod` MySQL 实例的慢日志（5 条 limit 截断）与错误日志（5 条 limit 截断）均精确校验 `instance_id`/`log_type` 并解析 `start_time/query_time/rows_examined` 等字段；本地真实凭据 probe 以 RDS OpenAPI 空结果驱动 `collectDBLogs` LTS 回退得到 `slow=100/error=100`、`collection_source=rds_slow_error_log_api+lts_rds_logs`、`lts_slow_log_truncated`/`lts_error_log_truncated` 与慢日志 SQL 字面量脱敏保持；opt-out/RDS 非空优先/RDS+LTS 双侧失败/STATEMENT-HINT 跳过由单测覆盖 |

> 前置：已执行迁移 `0061`，账号具有 `rds:instance:getHistorySession/getWaitEvent/getTopSql` 与 `rds:log:getSlowLogs`/`rds:log:getErrorLogs`；可选 `rds:instance:list` 用于实例时区精确化。历史窗口最长 7 天，历史会话/等待事件/Top SQL 每类拉取上限由 `ai.postgres_evidence_row_limit` 控制（默认 2000）；日志仅覆盖当前时间前一个月内、慢日志服务端上限 2000 条（平台每侧采集上限由 `ai.postgres_db_log_row_limit` 控制，默认 1000）。交互式查询读取华为历史采样；平台告警触发主动快照见 9.23。单测覆盖可配置分页、脱敏、部分页保留、时区规范化/降级、生命周期/轮次均衡裁剪、维度独立快照失败、锁边派生/畸形输入/截断、四类判定和 fail-closed，以及慢日志/错误日志脱敏、分类、两侧独立失败、快照持久化 fail-closed、覆盖度与事实生成；真实账号权限与实例功能由 9.17.1 验证。E2E finally 只清理 mock provider，会话与证据保留；9.17.2 的 IAM 权限缺口组合需人工验证。告警页 AI 分析弹窗自 2026-12-04 起复用共享 `DiagnosisSection`/`AnswerEvidenceGaps` 组件展示完整 `diagnosis`（与 AI 助手回答卡同一实现），证据 ID 点击打开公共证据抽屉。已登记边界：日志采集位于历史会话成功之后，会话查询失败时本轮不再尝试日志采集。E2E 的 db log 断言经 coverage 索引的 evidence_id 走证据详情 API 回放校验（`domain.ToolCall` 不持久化 observation data），与前端证据抽屉同一路径。

### 9.18 RDS 备份策略/记录查询（migration 0063，契约 §10.12.1）

| # | 检查项 | 操作 | 预期 |
| --- | --- | --- | --- |
| 9.18.1 | 工具权限种子 | `go run ./cmd/migrate` 后查 `iam_ai_tool_permission` / `iam_role_ai_tool_permission` | 存在 `rds.backup.query`（read_only）且绑定 admin；非 admin 申请返回 `allowed=false` |
| 9.18.2 | 策略与记录 | 用 ak_sk 账号对标准 RDS MySQL 实例申请 `rds.backup.query` | `status=ok`；`policy` 含 `start_time_utc`、`window_local`、`period`、`keep_days`；`backups` 含本地时间、类型、状态、大小；时区与 `app.timezone` 一致 |
| 9.18.3 | 参数回退与边界 | 分别不传 instance_id、传 `days=31`、`limit=21`、非法 instance_id，覆盖 `rds_instance_id`/`rds_cluster_id`/`cloud_resource_id` 回退 | 缺实例返回 `skipped/no_instance_id`；越界与非法字符返回 `invalid_argument`；显式参数优先于标签/资源回退 |
| 9.18.4 | 权限与 agency | agency 账号申请；用无权访问该账号的用户申请 | agency 返回 `unsupported`；无数据范围返回 `permission_denied`，不泄露实例/备份数据 |
| 9.18.5 | 部分失败与脱敏 | 模拟策略成功、备份列表失败；检查观测、审计与日志 | 保留 `policy`，`collection_errors` 记录 `backups:*`；无 AK/SK、Token、原始凭据；`tool_invoke` 审计含 `instance_id` 与状态 |
| 9.18.6 | 与规则体检联动 | 对每日固定时段越限的规则申请 `rds.backup.query` | 回答同时引用时段画像与备份窗口/记录；策略缺失时列入 `uncertainties`，不得假设备份窗口或只建议放宽阈值 |

> 前置：已执行迁移 `0063`；账号需具备 RDS 实例备份策略/备份列表只读权限（具体 IAM action 以华为云 RDS 文档为准）。`rds_cluster_id` 在标准 RDS 实例上通常与实例 ID 一致，集群版可能需要 `rds_instance_id`；对不上时返回稳定错误，不做模糊猜测。单测覆盖参数回退、UTC→本地窗口、备份记录映射、agency/权限与部分失败；真实账号由 9.18.2/9.18.4 手工验证。当前没有专项 E2E 脚本。

### 9.19 Prompt 输入/输出预算（migration 0064/0065，契约 §10.22）

| # | 检查项 | 操作 | 预期 |
| --- | --- | --- | --- |
| 9.19.1 | 迁移与字段 | `go run ./cmd/migrate` 后查 `ai_provider.context_window_tokens` / `max_output_tokens`；通过 `POST /api/ai/providers` 写入 128000/30000、0/0、512/0、0/128、8000/8000 | 列存在且默认 0；合法值落库并透传运行时；过小窗口或输出上限、输出上限 ≥ 窗口均返回 `INVALID_ARGUMENT` |
| 9.19.2 | 自动裁剪顺序 | 设置 `AIOPS_AI__CHAT_PROMPT_TOKEN_BUDGET=4096`，构造 12 条长历史、含 points 的证据、多观测与记忆后提问 | 模型仍被调用；审计 `chat_message.prompt_trims` 可见 `dropped_history` / `stripped_metric_points` / `dropped_observations` / `dropped_memory`，`prompt_tokens_est <= prompt_token_budget`。观测间丢弃顺序按契约 §10.22 的 T1 上下文→T4 定点诊断分层表（批次 L1 起内置只读工具全部入表，批次 L5h 后为 23 个；定点诊断证据最后裁剪），排序不变量由 `chat_prompt_budget_test.go` 单测覆盖 |
| 9.19.3 | 预算不足降级 | 设置 `AIOPS_AI__CHAT_PROMPT_TOKEN_BUDGET=1024` 并发送长问题或带图消息 | 返回 `degraded/prompt_budget_exceeded`；不调用模型；消息落库且保留已取观测 |
| 9.19.4 | 输入预算与窗口覆盖 | provider 配置 `context_window_tokens=8000`，全局输入预算 32768、全局输出 4096；再改配 `context_window_tokens=128000`；再配置 `max_output_tokens=2000` | 8000 时输出封顶 4000、输入 4000；128000 时输出 4096、输入 123904（不被全局 32768 截断）；显式输出 2000 时输入 6000；未配置窗口的 provider 才使用全局输入预算 |
| 9.19.5 | 输出上限下发 | provider 配置 `max_output_tokens=512`，用 mock 记录请求体并让模型输出超长文本 | 同步/流式/分析请求体均含 `max_tokens=512`；输出被截断时返回 `incomplete/output_truncated`（对话）或既有分析降级语义，不因重试绕过上限；审计 `chat_message.prompt_output_limit=512` |
| 9.19.6 | 前端配置 | 「系统设置 → AI 配置 → Provider 管理」编辑类型 b，填写上下文窗口与最大输出并保存 | 列表回显 `context_window_tokens` / `max_output_tokens`；0 表示使用全局预算/默认；保存后无需重启 |

> 前置：已执行迁移 `0064`、`0065`；输入裁剪只约束 AI 助手对话，输出 `max_tokens` 同时作用于对话与 `/api/ai/analyze-alert`。估算为保守口径（3 字节≈1 token，图片 1600 token/张），不是精确 tokenizer；裁剪只影响本轮 prompt，不删除已落库证据。单测：`internal/ai/application/chat_prompt_budget_test.go`、`provider_service_test.go`、`internal/ai/toolgateway/chat_client_test.go`、`chat_completion_test.go`、`pkg/config/config_test.go`。

### 9.20 证据详情查询与证据抽屉（P0-2，契约 `ops/cloud-observability-contract.md` §5.4.2）

| # | 检查项 | 操作 | 预期 |
| --- | --- | --- | --- |
| 9.20.1 | 详情成功 | 用 admin 对有 payload 的定稿证据执行 `GET /api/observability/evidence/{evidence_id}` | 返回 `evidence_id/trace_id/provider/window_start/window_end/collected_at/query_params/resource_id/payload/payload_hash/schema_version/truncated/original_count`；时间为 Unix 秒；payload 与 AI 输入快照一致 |
| 9.20.2 | 历史 summary-only 证据 | 查询 0060 迁移前生成的 evidence_id | `payload=null`、`truncated=false`、summary 正常返回，不报错 |
| 9.20.3 | 权限边界 | 无 token 请求；有 `app:observability:read` 但数据范围不覆盖该账号的用户请求；证据 id 不存在 | 分别返回 401 / 403（`PERMISSION_DENIED`）/ 404；403/404 响应均不含 payload 任何片段 |
| 9.20.4 | 前端证据抽屉 | AI 助手提问触发诊断回答，点击回答中诊断事实/根因证据/分析依据里的 `ev-` 链接 | 打开证据抽屉，展示来源/资源/采集时间/业务窗口/脱敏查询条件/payload JSON/截断状态/哈希；无权限时抽屉内显示 403 提示，页面不白屏 |

> 前置：迁移基线 `0060+`（定稿快照）；数据范围依赖统一授权服务。审计：成功查阅写 `observability_evidence/evidence_get`。单测：`internal/observability/application/evidence_detail_test.go`、`internal/observability/interfaces/http/handler_evidence_test.go`、`internal/observability/infrastructure/identity/evidence_access_test.go`。

### 9.21 通用 Fact Builder（P0-3 切片 2，契约 `ops/ai-contract.md` §10.21）

| # | 检查项 | 操作 | 预期 |
| --- | --- | --- | --- |
| 9.21.1 | 通用场景事实注入 | 对非长事务告警（如 CPU）提问或触发 analyze-alert，确保有指标证据 | `diagnosis` 非空，`facts` 含告警快照事实与指标事实；`root_cause.status=undetermined`；summary/recommendations 仍为模型叙述（经证据过滤），不强制 insufficient_context |
| 9.21.2 | 阈值比较事实 | 指标证据带 threshold/operator 且有越限 | `>`/`>=` 高水位规则事实语句含"超过/达到或超过规则阈值 X"、峰值时刻（含 GMT 时区标签）、破限点/首个越限/跨天数；无越限时为"未超过/未达到或超过规则阈值"；`<`/`<=`/`=`/`!=` 规则只陈述窗口内是否出现满足阈值条件的点，不把峰值误写成破限极值；平台不支持的 operator 明确标记未纳入确定性比较，不误报阴性证据；无阈值时退化为 first/peak/last 统计且不臆造比较 |
| 9.21.3 | 事实确定性（验收 8.1.6） | 同一证据快照重复分析两次 | 两次 `facts` 逐条完全一致（含顺序），不依赖模型随机表达 |
| 9.21.4 | 证据跳转 | 前端打开回答中诊断事实的 ev- 链接 | 指标事实带 evidence_id 与 `/metrics/{i}` pointer，点击打开证据抽屉且 pointer 指向 payload 真实字段；告警快照事实同样带 evidence_id 与 `/alert` pointer（快照落库失败时才降级为无锚点事实） |
| 9.21.5 | postgres 场景回归 | 长事务告警提问 | 根因分类与事实注入保持确定；summary/recommendations 优先保留含具体事实的模型输出，无事实锚点时平台模板兜底；事实顺序为告警→指标→会话→Top SQL |

> 单测：`internal/ai/application/fact_builder_test.go`（模板/确定性/场景路由/集成）、postgres_chat_test.go 回归。

### 9.22 服务端回答引用校验（P0-3 切片 3，design §5.4）

| # | 检查项 | 操作 | 预期 |
| --- | --- | --- | --- |
| 9.22.1 | 编造引用重试成功 | mock 首次输出引用不存在于本次运行的 `ev-<uuid>`，第二次输出合法 answer | 只额外调用一次模型；第二次 Prompt 含 `validation_feedback`（无效 ID/可用 ID，不含首次原文）；最终采用重试回答；审计 `answer_validation` 记录 `retry_outcome=passed` 且不含原文 |
| 9.22.1a | 编造引用重试失败降级 | mock 首次引用未知 `ev-<uuid>`，重试仍非法/失败 | 只重试一次；最终回退首次回答的服务端清洗版，引用替换为 `〈无效证据引用已移除〉`，不以任何形式原样展示；uncertainties 追加校验说明；审计 `retry_outcome=failed` |
| 9.22.2 | 失败证据引用 | mock 模型引用本次运行中 status=error/permission_denied 的证据 ID | 同样被移除；审计 `failed_ids` 记录该 ID |
| 9.22.3 | 有效引用保留 | mock 模型引用本次运行 status=ok 的证据 ID | 引用原样保留，无校验审计，uncertainties 不追加说明 |
| 9.22.4 | 证据行剔除 | 模型 evidence 行包含无效引用 | 整行剔除而非半句残留；analyze-alert 的 references 同样生效 |

> 单测：`internal/ai/application/answer_validator_test.go`（清洗、Chat 重试成功/失败）与 `analyze_service_test.go`（analyze-alert 重试成功/失败）。已知边界：非 UUID 格式 `ev-` 文本不视为引用；`evidence_pointer` 逐指针真实性校验仍未完整实现。

### 9.23 告警触发主动证据采集（migration 0066/0067，契约 `ops/ai-contract.md` §10.23）

| 编号 | 检查项 | 方式 | 通过标准 |
|------|--------|------|----------|
| 9.23.1 | 长事务告警入队 | 手工/E2E | 触发符合场景的 firing 告警后，`ai_evidence_collect_job` 出现 `collector=postgres_activity.v2` 的 pending/done 行；`query_params` 冻结 PostgreSQL 实例/时间窗，并以包装结构同时冻结同一告警指标查询（旧裸 PostgreSQL 查询行仍能解码执行） |
| 9.23.2 | 幂等与频率限制 | 单测 | 同批次重复通知不产生重复作业；活跃作业/冷却期内新批次落 `frequency_limited_*` skipped 行 |
| 9.23.3 | 证据关联 | 手工 | 采集成功后 activity、同一告警指标快照以及独立 Top SQL/等待事件证据以 `relation=context` 关联告警；有锁信号时独立 `postgres_lock` 证据同样以 `context` 关联，各证据详情接口均可回放快照 |
| 9.23.4 | 覆盖度 profile 与恢复补记 | 构造长事务诊断缺指标/缺现场；再发送 resolved | 诊断返回 `evidence_coverage`（profile=`postgres.long_transaction.v1`）并逐项标出 required/optional 缺口；resolved 后作业表出现 `collector=metrics_recovery.v1`、`timing=recovery`，worker 只落指标证据并以 `context` 关联告警，不产生 PostgreSQL 现场快照 |
| 9.23.4a | 人工 recover 触发恢复补记 | 单测/手工 | processing 告警人工 recover 成功后触发同一恢复补记 hook 并入队 `metrics_recovery.v1`；hook 收到已持久化的 recovered 快照；补记窗口锚定 `recovered_at` 而非旧 `last_seen_at`；重复/非法 recover 不重复入队 |
| 9.23.5 | 接入不阻塞 | 单测 | 采集钩子 panic 或失败不影响告警 webhook 入库与响应 |
| 9.23.6 | v2 轮次推导 | 单测 | 同一作业采集的指标证据包含多个破限片段时，activity `session_rounds` 使用 `metric_breach_window` 并按事务存续区间归属 pid；轮次必须来自 points 降采样/字节裁剪前生成的 `breach_episode_windows`，非越限点正确关闭片段，指标证据缺失/失败才退化为 `evidence_window_fallback`，不得把 fallback 伪装成真实轮次 |

> 单测：`internal/ai/application/evidence_collect_test.go`、`internal/alert/application/ingest_firing_hook_test.go`、`internal/alert/application/alert_service_test.go`（人工 recover hook）。docker 化 E2E 已落地（批次 G8，2026-12-13）：`scripts/e2e-evidence-docker.ps1` 一键起 `aiops-e2e` 隔离 compose 栈（postgres+redis+api+容器化 mock provider，独立端口段 5434/6381/8081/18081）并顺序执行指标证据快照链（`e2e-ai-evidence.ps1`，已参数化外部托管 mock）与告警触发采集链（`e2e-ai-evidence-trigger.ps1`：入队冻结坐标+包装指标查询、worker 终结、指标证据 context 关联、证据详情回放、冷却期 frequency_limited skipped）。**诚实边界**：封闭环境无真实 RDS，postgres activity 腿断言如实非 ok（不伪装通过），真实 RDS 全链验证仍留 dev（9.17 系）；`ai.outbound_allow_private` 为 compose 内网放行新增的显式配置门控，严禁生产开启（契约 §4.5）。

### 9.24 证据-主体关联全主体覆盖（P0-3 切片 4，契约 `ops/cloud-observability-contract.md` §5.4.1）

| 编号 | 检查项 | 方式 | 通过标准 |
|------|--------|------|----------|
| 9.24.1 | ai_message 关联 | 单测 | 对话回答落库后，ok 证据以 supporting 关联到真实 assistant 消息 ID（非会话/告警 ID） |
| 9.24.2 | analysis_run 关联 | 单测 | analyze-alert 证据关联到 analysis_run 主体，subject_id 与结果 conversation_id 及审计 ResourceID 一致 |
| 9.24.3 | missing 语义 | 单测 | 非 ok 已落库证据以 missing 关联同主体，绝不以 supporting 出现；ok 证据反之 |
| 9.24.4 | asset_resource 关联 | 单测 | 证据携带平台 resource_id 时以 context 关联资源主体；无标识时不产生该关联 |

> 单测：`internal/ai/application/evidence_link_test.go`（7 项）。回放元数据（按主体反查证据的查询接口）属后续切片。

### 9.25 回放元数据与建议来源标注（P0-3 切片 5，契约 §5.4.1.1 / `ops/ai-contract.md` §10.24）

| 编号 | 检查项 | 方式 | 通过标准 |
|------|--------|------|----------|
| 9.25.1 | 按主体反查证据 | 单测/HTTP | `GET /api/observability/evidence-links` 按 collected_at 倒序返回关联条目（无 payload）；401/403/400 语义正确；无权限条目静默排除、悬空跳过 |
| 9.25.2 | 回放审计锚点 | 单测 | chat/analyze 审计 payload 含 `evidence` 清单（id+status，含失败证据），可按 evidence_id 反查快照校验 hash |
| 9.25.3 | 平台建议来源标注 | 单测 | postgres 场景模型建议含具体事实时保留模型来源标注；模型失败或建议无事实锚点时兜底模板建议逐条对齐 `recommendations`，`source_type=platform_rule`、`source_id=postgres-long-transaction.v2` |
| 9.25.4 | 模型建议来源标注 | 单测/手工 | 非平台建议也逐条产生 `recommendation_items`：显式引用有效证据时为 `evidence`，显式携带注入知识 item_id 时为 `knowledge_item`，否则为 `general_practice`；不按文本相似度伪造知识归因 |
| 9.25.5 | 前端来源徽标 | 手工/单测 | AI 助手 AnswerCard 与告警分析结果都对平台规则、证据、知识和通用实践渲染可区分徽标；tooltip 展示 source_id 或通用实践说明 |
| 9.25.6 | 重放来源标注 | 单测 | 幂等重放/历史回答保留合法 `recommendation_items` 与 `analysis`；模型自带字段不能注入，错位/未知来源不展示 |

> 单测：`internal/observability/application/evidence_link_query_test.go`、`internal/observability/interfaces/http/handler_evidence_links_test.go`、`internal/ai/application/evidence_link_test.go`（平台标注）、`recommendation_source_test.go` 与 Chat 知识标注集成用例。

### 9.26 回答页证据交互与手动补采（design §5.6，契约 `ops/ai-contract.md` §10.23.1）

| 编号 | 检查项 | 方式 | 通过标准 |
|------|--------|------|----------|
| 9.26.1 | 缺失/失败证据固定分区 | 前端单测/手工 | 长事务回答在折叠区内固定展示缺失/失败证据分区；缺失与失败状态、用途和原因可读，不渲染成确定事实；无锁等待时 `postgres_lock` 为 `not_applicable` 而不是缺失 |
| 9.26.2 | 生成元数据 | 前端单测/后端单测 | 回答卡片在「查看分析依据」折叠区展示模型、Prompt 版本、分析时间和 trace_id；历史重放保留首次 answer.analysis，不重新伪造 |
| 9.26.3 | 补采入口权限 | 后端单测/手工 | 仅会话 owner 且具备 `postgres.activity.query` 的用户可调用；非 owner/无工具权限/归档会话被拒绝并留审计 |
| 9.26.4 | 补采证据语义 | 后端单测 | `POST .../evidence/recollect` 只允许登记 collector，成功返回 `collection_timing=ai_query`、当前状态警告和 ev- 锚点；证据以 context 关联告警/会话/assistant 消息 |
| 9.26.5 | 补采 UI 反馈 | 手工 | 点击“补充采集 PostgreSQL 现场”后展示状态、原因和可点击证据 ID；提示继续提问，不把补采结果伪装成告警时现场 |

> 单测：`internal/ai/application/chat_recollect_test.go`、`web/src/views/ai-assistant/components/AnswerCard.spec.ts`。真实云补采仍依赖有效华为 RDS 权限。

### 9.27 证据留存治理与 AI 输出独立留存（migration 0068，design §5.7）

| 编号 | 项目 | 操作 / 场景 | 通过标准 |
|---|---|---|---|
| 9.27.1 | 证据保留期清理 | 将测试证据 `created_at` 调整为 180 天前，等待或缩短 `ai.retention_cleanup_interval_s` 触发 worker | `obs_evidence_ref.payload=NULL` 且 `payload_purged_at`/`payload_purge_reason=retention_expired` 显式存在；`payload_hash/query_params/window/status/truncated` 与 `obs_evidence_link` 保留 |
| 9.27.2 | 证据容量预算 | 用小额度 `ai.evidence_storage_budget_bytes` 造多条带 payload 证据后触发 worker | 按 `created_at` 最旧优先清空 payload，原因 `storage_budget`；清理批次只写计数/预算审计，不写证据内容 |
| 9.27.3 | 证据详情语义 | 对已清理证据调用 `GET /api/observability/evidence/{evidence_id}` | `payload=null`，同时返回 `payload_purged_at/payload_purge_reason`；历史 summary-only 证据无这两个字段，二者可区分 |
| 9.27.4 | 分析输出留存 | 执行一次 `analyze-alert` 和一次 AI 助手回答，检查 `ai_analysis_output` | 分别存在 `run_type=analyze_alert/run_id=conversation_id` 与 `run_type=chat_message/run_id=assistant_message_id`；含 provider/model/prompt_version/trace、raw/final hash、validation 摘要、evidence_refs/coverage；不含完整 prompt、凭据或 API key |
| 9.27.5 | 非法/降级输出边界 | mock 模型输出非法 JSON 或无可用 provider | 不伪造 `raw_output`；平台降级最终回答仍可留存在 `final_answer`，校验/状态元数据完整 |
| 9.27.6 | 输出留存清理 | 将输出 `created_at` 调整为 180 天前或用小额度预算触发 worker | `raw_output/final_answer` 清空，`output_purged_at/output_purge_reason` 写入；行、hash、validation、evidence_refs/coverage 保留；清理审计不含输出内容 |

> 当前首版不提供 `ai_analysis_output` 查询 API；验收通过数据库只读检查。留存 worker 与证据采集 worker 一样应在 API 优雅退出时停止。单测覆盖输出保存/截断 hash、证据与输出清理策略；PostgreSQL 集成路径依赖真实数据库环境。

### 9.28 PostgreSQL 伴随资源证据（design §5.5，契约 `ops/ai-contract.md` §10.21）

| 编号 | 项目 | 操作 / 场景 | 通过标准 |
|---|---|---|---|
| 9.28.1 | 四维度自动采集 | 对真实/mock 长事务告警执行 analyze-alert 或 AI 助手首轮诊断 | 除长事务自身指标外，按同一账号/维度/窗口采集 `rds001_cpu_util`、`rds002_mem_util`、`rds083_conn_usage`、`disk_io_usage`；4 个指标各有独立 evidence_id 与 `ai.metric_evidence.v1` 快照 |
| 9.28.2 | 模型输入与引用 | 查看 provider payload/type-c Prompt 与最终回答 | 输入含 `resource_saturation` 聚合视图和 `resource_saturation_collection` 状态；模型合法引用任一 ok 资源 evidence_id 时服务端校验通过，失败/未知引用仍按 §9.22 处理 |
| 9.28.3 | 覆盖度 partial/failed | mock 某一维度无数据或采集失败 | `resource_saturation_metrics` 在部分可用时为 `partial` 并列出 aspect/reason，全部无数据为 `missing`，采集/权限失败导致完全不可用时为 `failed`；这些可选状态不改变根因分类规则 |
| 9.28.4 | 证据关联与回放 | 检查 `obs_evidence_link`、审计和证据详情 | ok 资源证据以 supporting 关联本次 assistant/analysis_run，非 ok 已落库证据以 missing 关联，带 resource_id 时以 context 关联资源；证据抽屉可打开对应 payload/hash |
| 9.28.5 | 前端缺口展示 | mock `disk_io_usage` 无数据或失败 | AI 助手缺失/失败证据分区与告警分析结果显示“资源饱和度伴随指标/部分可用”及原因，不渲染成确定事实 |
| 9.28.6 | RDS 连接使用率伴随采集 | 对 mock/真实 `SYS.RDS + rds083_conn_usage` 告警执行 analyze-alert 或 AI 助手首轮诊断 | 告警主指标不重复采集；按同一账号/维度/窗口采集 `rds001_cpu_util`、`rds002_mem_util`、`disk_io_usage`、`rds042_database_connections`、`active_connections`；成功维度各有独立 evidence_id 与 `ai.metric_evidence.v1` 快照，缺失维度进入 `diagnosis.missing_evidence`，不得伪造 max_connections 或连接池配置。——**203 live 2026-12-22（部署 `c50cf78`）已验证**：活跃告警 `48767028…`（aurora_test_postgresql_0001）确认为 `rds_connection_saturation`（峰值 92.25% > 80%、阵发型），自动采集 PostgreSQL 会话/等待事件/Top SQL/数据库日志/应用日志/trace/工作负载解析与 5 项伴随指标；metrics 证据 7 条对应 `metrics_query` 审计 7 条，`validation.status=passed`、`invalid_pointers=null`、`dropped_structured=0`；`rds_parameters`/`application_metrics` 仍按设计进入 `missing_evidence`（2026-12-22 后续补齐：analyze-alert 已按场景计划自动预采 `rds_parameters` 并快照；`application_metrics` 在存在无歧义工作负载级解析时自动预采，无工作负载范围仍保持缺失，见 9.40）；gap probe 修复后 `ai_gap_probe_result` 中 `rds_parameters` 已产出 46 行（探测正常、非权限问题） |

### 9.29 结构化推断与 evidence pointer 校验（design §5.4/§5.6 首版）

| 编号 | 检查项 | 方式 | 通过标准 |
|------|--------|------|----------|
| 9.29.1 | pointer 结构解析 | 单测 | `/metrics/0`、`/sessions/0/state`、`/edges/0/blocked/pid` 可解析；非法/越界/根路径被拒绝；资源饱和度同一 `/metrics/0` 按独立 evidence 快照解析，不混用聚合下标 |
| 9.29.2 | postgres 平台推断 | 单测/手工 | idle/active/lock_wait 分类产生对应 `diagnosis.inferences`，含 `low/medium/high` confidence 与可解析 evidence anchor；undetermined 不臆造推断 |
| 9.29.3 | 无效锚点剔除 | 单测 | inference/fact 引用未知、非 ok 或 pointer 不存在的证据时整条剔除；审计只含 ID/pointer/计数，不含 payload 内容 |
| 9.29.4 | 模型 inference 重试合并 | mock/单测 | 模型顶层 inferences 首次引用无效 evidence/pointer 时只重试一次；合法结果合并进 diagnosis.inferences；仍无效则整条剔除，模型不能伪造 diagnosis |
| 9.29.5 | 前端固定分区 | 前端测试/手工 | AI 助手与告警分析在事实后固定展示“分析推断与置信度”；无推断时显示空状态；证据锚点可见，AI 助手中可点击打开证据抽屉 |

> 单测：`internal/ai/application/resource_saturation_test.go`、`internal/ai/application/rdsconn_analyze_test.go`、`internal/ai/scenario/rdsconn/`、`cmd/ai-orchestrator/analysis_test.go`；前端组件测试覆盖 coverage partial 展示。首版不做告警触发后台批量预采；真实华为云指标维度/权限仍需环境验收。

### 9.30 诊断证据完备性与身份链（进行中，design `docs/ai-diagnosis-evidence-completeness.md`）

> P0-1~P0-5（9.30.1~9.30.5）、P1-1~P1-3（9.30.6/9.30.9）、P1-4（9.30.7）、P1-5（9.30.8）、P1-6（9.30.10）、P1-7（9.30.11）与 P1-8（9.30.12）代码已落地，逐项状态以行内标注为准；外部环境前置（E 系列）与真实生产样本仍未验证。生产回放基准为 2026-12-09 长事务告警 `al176481505099249ZEMRLZ3`（设计 §13）；当前尚未拿到该告警真实 E1/E3 导出，P0-2 回放使用合成两轮越限样例 `pg-long-tx-lifecycle-v2-001`。

| 编号 | 检查项 | 方式 | 通过标准 |
|------|--------|------|----------|
| 9.30.1 | 阻塞 PID 空数组（P0-1，已落地） | 单测 | `blocked_process_id` 为 `[]`/`{}`/`0`/`-1`/空时不产生锁信号、不列 `postgres_lock` 缺失、不排除 `active_long_query`；畸形值仍记 `collection_errors` |
| 9.30.2 | 会话生命周期 v2（P0-2，代码已落地；真实生产样本待补） | 单测/回放 | 每个 pid 一条生命周期记录，含首末采样；多轮越限时各轮均有保留；Top SQL 与等待事件为独立快照且不因会话超限被清空；实例 `time_zone` 可解析时采样时间为带 offset 的绝对时间，不可解析时显式记录 UTC 假设 limitation |
| 9.30.3 | 事务结束事件（P0-3，代码已落地；真实日志样本待补） | 单测/回放 | 错误日志按 `ai.postgres_db_log_row_limit` 分页拉取（页大小 ≤100），超限/中途失败保留已拉分页并标记 `truncated`；错误日志条目带宽容解析的 `pid` 且 `content_summary` 不含 log_line_prefix（无用户名/库名/客户端地址）；Top pid 产生 `session_end_events`（`client_eof_open_tx/connection_reset/idle_in_tx_timeout/idle_session_timeout/admin_terminate/disconnection/unknown`），早于 pid 首次出现的日志不归属；STATEMENT 级内容不落库；全部条目解析不到 pid 时 limitation `error_log_pid_unparsed`、coverage `session_end` 为 `partial`；回放样例 `pg-long-tx-session-end-001` |
| 9.30.4 | 派生事实与缺口码（P0-4，代码已落地） | 单测/回放 | 事实 `postgres_transaction_timeline`：事务内首条语句判断（`query_start - xact_start`，≤1 秒视为单语句，采样口径）、进入 idle in transaction 起点、≥2 轮越限摘要；平台推断：同时开启簇（5 秒窗口）与时长上限（±10%，两个须跨轮次），undetermined 不追加；coverage profile=`postgres.long_transaction.v2`，新增 `application_cause_required` 组与 `application_cause` 汇总，非 ok 项带注册闭集内的 `gap_code`（前端展示“缺口码 …”）；`client_workload_resolution`/`call_chain_trace` 在 P1 接入前如实为 `missing`；回放样例 `pg-long-tx-timeline-001` |
| 9.30.5 | 应用日志检索（P0-5，代码已落地；SigNoz severity 过滤未经真实实例校准） | 单测/手工 | 长事务场景按 Top 会话时间锚点（事务开启/idle 起点/末次观测）±120 秒窗口检索，窗口合并裁剪且单后端查询数 ≤24；`min_severity=WARN` 下推 SigNoz（`severity_text IN`）并本地兜底过滤，白名单关键字命中条目带 `matched_keyword` 且优先；快照 `query` 含 `windows/min_severity/keywords/queries_issued`；未配置 `lts_log_group_id/lts_log_stream_id` 且 `lts_auto_discover=false` 的华为 ak_sk 账号查询前跳过，不进 `collection_errors`，limitation/缺口码 `lts_not_configured`；默认自动发现启用时按 service 匹配 LTS 流查询（空/无匹配返回空成功）；无提示的旧调用保持整窗口取最新；现场验收：在有 WARN/ERROR 日志的真实窗口复跑 9.17.1 并核对 `application_log` 证据条目落在锚点附近 |
| 9.30.6 | 工作负载解析（P1-1~P1-3；P1-1 集群网络 labels 与 IP 分类、P1-2 Pod IP 清单与连接来源解析、P1-3 绑定扫描与自报名比对代码已落地，外部环境未验证） | 集成/实测 | 客户端 IP 按集群网段分类；Pod IP 时间版本无歧义命中得到工作负载（T3）；节点级/歧义如实标注；证据中无完整 IP |
| 9.30.7 | 调用链与日志定点（P1-4；P1-4a 日志锚定与 P1-4b trace 证据代码均已落地 2026-12-13；真实 SigNoz/华为云联调未验证） | 回放/实测 | 工作负载级解析派生锚定检索范围，按 k8s 资源属性过滤且先于 service.name 候选发出；命中条目带 `matched_workload` 且事实措辞明示不依赖自报名称；锚定零命中以 `no_entries_for_workload_scopes` 如实区分；trace 证据（`ai.trace_evidence.v1`）命中 span 带 `corroboration` 身份强度区分与入口/最长子 span，`server.address` 仅内存命中（IP 原文绝不入证据/Prompt/日志），hostname 形式记 limitation；预算上界 16 次查询/5 条 trace 扩展；命中后 `missing_evidence` 不再列 `application_logs`；回放样例 `pg-long-tx-trace-001`；应用原因满足“应用原因必需”组后才进入 suspected |
| 9.30.8 | 参数溯源与定点补查工具（P1-5，代码已落地 2026-12；真实环境联调未验证） | 单测/回放 | 六个新只读工具（`postgres.session.lifecycle`/`postgres.db_log.query`/`workload.resolve`/`trace.query`/`logs.query`/`changes.query`）登记于循环注册表并经 migration 0101 种子授权；参数溯源硬约束（桥接层先于执行）：编造 `evidence_id`、错误证据类型、证据外 pid、证据时间场 ±90s 外锚点、超 600s 窗口、白名单外关键字、非 workload_resolution 来源工作负载一律拒绝并写审计、不触发数据面调用；工具结果独立定稿落库（`ev-<uuid>`，fail-closed）并写关联/审计，覆盖度次轮重估；端口未装配如实 `skipped`；`postgres.session.lifecycle` 不触发日志/调用链子链（activity-only）；`workload.resolve` 严格按请求 pid 集合内存匹配完整 IP（IP 不落库）；`db_log.query` 窗口恒为锚点 ±`window_seconds`（≤600）；`changes.query` 窗口恒为锚点前 24h；确定性取证链独立预算 `ai.evidence_chain_timeout_s`（默认 90s）超时时采集器如实降级 limitation、不阻塞回答、审计不丢失；`app.metrics.query`/`rds.parameters.query` 显式推迟 P1-6 |
| 9.30.9 | 自报名比对（P1-3，代码已落地；SigNoz k8sattributes 真实属性未校准） | 单测 | `application_name` 与平台观测 service.name 绑定比对输出 consistent/inconsistent/no_self_report/unverified 四态；inconsistent 作为事实展示且不升级身份结论；集群名均非空且不一致的绑定不参与比对，任一侧集群名为空附 `service_binding_cluster_unverified`；非工作负载级解析不输出比对字段 |
| 9.30.10 | 应用指标/RDS 参数/周期画像（P1-6，代码已落地 2026-12-13；真实实例未校准） | 单测 | `app.metrics.query`：指标名白名单（HikariCP/Druid/JVM 线程）外 `invalid_argument`；workload 必须溯源本会话 `workload_resolution` 证据，编造拒绝且不触发数据面调用；窗口上限 21600s；空序列如实记 `no_series_for_workload_scope` 且不得据此断言连接池无压力；覆盖度条目 `application_metrics` 附 `gap_tool`。`rds.parameters.query`：参数名逐项白名单（`log_disconnections`/`idle_in_transaction_session_timeout` 等十项），任一非白名单整体拒绝；证据 `ai.rds_parameters.v1` 带命中值与 `missing_names` 如实区分；覆盖度条目 `rds_parameters`。周期画像：主指标证据成功后自动追加 14 天 hourly 长窗（purpose=`metric_periodicity` 独立信封），`breach_by_hour/breach_days` 回答周期性；与现场短窗曲线不混为一条 |
| 9.30.11 | 数据库账号归属与 trace 扫描锚定（P1-7，代码已落地 2026-12-13；E12 外部实测开放） | 单测/手工 | 归属登记四 API（查询/人工登记/确认/拒绝）按 `app:assets:read/write` 鉴权；人工登记直接 confirmed 记 confirmed_by/at；共现候选 upsert 只累加计数不回写人工状态（扫描不翻盘）；节点级/歧义解析不产生候选；`is_shared=true` 不用于区分工作负载；账号名只存登记表不进证据/日志/Prompt（证据链仍只 user_hash）；trace 扫描源端按 k8sattributes 绑定锚定优先、已验证别名退回，目标端 RDS 域名经 DNS 解析命中；确认/拒绝写审计，共现上报不写审计；诊断链消费 confirmed 归属为登记边界（未实施不伪装） |
| 9.30.12 | K8s 工作负载事件/rollout 证据（P1-8，代码已落地；E8/E9 真实集群实测开放） | 单测 | 仅无歧义 workload 级解析派生采集 scope（去重上限 2，节点级/歧义不产生）；按 (集群,命名空间) 归组共享三接口读取（pods/replicasets/events），不做全集群扫描；归属为 ownerReferences 精确链（同名前缀工作负载不互相污染），跨命名空间事件一律排除；窗口重叠语义（lastSeen>=start 且 firstSeen<=end），时间为空保守纳入；归属三接口任一失败该节 error/forbidden 如实呈现不伪装空事件，revisions 独立推导保留；RBAC 拒绝映射 `cce_rbac_denied` 缺口码；零事件 ok 证据恒附 `k8s_events_retention_limited`；rollout 仅 Deployment 推导（`desired>0`=active、创建时间落窗=in_window），非 Deployment 记 `rollout_timeline_deployment_only`；事件 message 截断首行 160 字符；集群账号归属不一致整组失败不跨账号借用凭据；确定性事实只表达正事实（Warning/窗内 rollout，上限 3 条），措辞含"不区分发布与回滚意图"；覆盖度 `k8s_workload_events` 为 optional（ok 含零命中=ok，skipped/无信封=optional_missing，error=failed）；analyze payload 键 `k8s_workload_events`、复用按 source_evidence_id 精确挂回；非 ok 证据无 dangling evidence_id |

### 9.31 证据缺口治理（P2-1 闭环 C，代码已落地 2026-12-13；一键转执行批次 F5 落地 2026-12-14；真实环境探测联调留 dev）

| 编号 | 验收点 | 方式 | 期望结果 |
| --- | --- | --- | --- |
| 9.31.1 | 缺口聚合视图（汇总） | 单测 | `GET /api/ai/evidence-gaps/summary` 按缺口码聚合：alert_count 告警去重、同一行同码 occurrence 计一次、evidence_items 分布、样例告警时间倒序 ≤5；只有探测数据的码也出现在视图；排序 p1→p3 + 告警数降序确定性；行数硬顶超限 `truncated=true` 且截断口径如实；window_hours 非法回落 168 |
| 9.31.2 | 缺口明细分页 | 单测 | `details` 闭集外缺口码 `invalid_argument`；limit 超上限/offset 负数归一化；DB 侧分页 total 正确（SQL jsonb 提取，不经扫描上限） |
| 9.31.3 | 周期探测四状态机 | 单测 | signoz：bindable>0→ok、observed>0 无 bindable→gap、observed=0→unknown（不伪装无缺口）、扫描失败→error；CCE：forbidden→gap、其他失败→error；LTS：配置缺失→gap；RDS：log_disconnections off→gap、on→ok、参数缺席→unknown、查询降级→error；目标枚举失败产生 enumeration error 行；upsert 失败计数不阻断其他目标 |
| 9.31.4 | 整改映射闭集一致性 | 单测 | 闭集每个码有一条映射且字段完整；映射表不允许闭集外码；RDS 参数调整类（log_disconnections/log_line_prefix/session_end）`requires_execution=true` |
| 9.31.5 | 探测结果保界与权限 | 迁移/单测 | migration 0104：`ai_gap_probe_result` (probe_type,target_key) 唯一 upsert 保界无历史；权限种子 `app:ai:evidence-gaps:read` 仅绑 admin；未授权访问 403 |
| 9.31.6 | 前端聚合视图 | 手工/构建 | `/ai-evidence-gaps` 菜单按权限码过滤；页面展示缺口码分组/影响告警数/探测状态/整改动作/明细抽屉分页；`truncated` 横幅如实呈现；明细告警深链 `/alerts?alert_id=`；探测未启用时 probe 列显示"未探测" |
| 9.31.7 | 探测 worker 门控 | 配置审查 | `ai.gap_probe_enabled` 默认 false；未启用不装配数据面、不写探测行；worker 只读（无写请求）；凭据不经 detail/日志外泄 |
| 9.31.8 | AI 整改叙述增强（批次 G5） | 单测 | `GET /api/ai/evidence-gaps/narrative`：类型 b 结构化单发，输入仅聚合事实（不含告警/输出明细标识）；引用闭集外 gap_code 的条目丢弃、全部臆造按 output_parse_failed 降级；降级五类与 ai-focus 对齐且端点不失败；窗口无缺口跳过模型调用返回非降级空叙述；items ≤5；前端按钮触发（不落库不缓存）、降级态显式呈现原因、事实层整改清单不受叙述降级影响 |
| 9.31.9 | 缺口整改一键转执行（批次 F5） | 单测 | `POST /api/ai/evidence-gaps/remediation-executions`：仅 requires_execution=true 闭集码可转（config 类说明型整改 `failed_precondition` 显式拒绝）；创建 simulated 模式 custom 任务、风险 medium 起步即 pending_confirm（不跳过人工确认）；任务参数明文 `manual_execution=true`/`verification=gap_probe`（平台无云管理面写能力，不伪装自动修复）；同一缺口码未终态任务去重 409、已终态允许重建；写审计 `create_remediation_execution`；前端行内按钮+弹窗明示诚实边界 |

### 9.32 数据库只读直连证据（P2-2，代码已落地 2026-12-13；真实 RDS 实测校准留 dev）

| 编号 | 检查项 | 方式 | 通过标准 |
| --- | --- | --- | --- |
| 9.32.1 | 凭据登记管理 API | 单测 | `POST /api/assets/db-direct-credentials` 初次登记口令必填、按 `(integration_account_id, instance_id)` 幂等更新、省略 password 保留原口令、提供 password 即轮换；响应只回 `has_credential` 不回口令/掩码/密文；列表无 secret 字段；删除后密文同行删除；未授权 403/未认证 401/非法载荷 400 |
| 9.32.2 | 审计与口令保护 | 单测 | 登记/更新/删除/连通测试写审计且载荷只含坐标元数据（口令/密文绝不进入）；连通测试解密口令只在内存传递，失败是业务结果（API 仍 200，分类码 auth_failed/connect_failed/readonly_degraded/ok_with_warnings） |
| 9.32.3 | 固定模板只读强制 | 单测 | 模板映射闭集恰好 3 个版本化模板；模板 SQL 无 INSERT/UPDATE/DELETE/DROP/ALTER/TRUNCATE/CREATE/GRANT/REVOKE/COPY/CALL/EXECUTE 独立词（词边界匹配）；statements 模板 SELECT 列表不含 query 文本/queryid；连接串凭据 percent 编码无注入面；连接错误不 echo 目标坐标；错误分类码不泄露底层错误文案 |
| 9.32.4 | 采集编排降级语义 | 单测 | 未登记凭据→skipped+`db_direct_credential_not_configured`（不进 collection_errors）；频率受限/闸门查询失败→skipped+`db_direct_frequency_limited`（fail-closed 不连接）；连接失败→error 分类码不泄露原文；pg_stat_statements 缺席→`pg_stat_statements_not_enabled` limitation 而非错误；部分模板失败→ok+`some_templates_failed`；全部失败→error |
| 9.32.5 | 证据定稿 fail-closed | 单测 | 非 ok 证据清空行数据且不签发 evidence_id；ok 证据签发 `ev-` 前缀 ID 并持久化；持久化失败/存储未装配→error 且行数据清空（未落库不进模型）；超字节证据截尾 held_locks 并标记 truncated |
| 9.32.6 | 告警触发链集成 | 单测 | 声明 `postgres_activity` 的场景告警（当前 `pglongtx`/`rdsconn`）触发入队 postgres+direct 两个独立作业；功能关闭（未注入编排）不入队 direct 作业；执行链落库并 Link 告警 context；未登记凭据作业 done 但无 evidence_id；频率受限不连接数据库 |
| 9.32.7 | 证据脱敏 | 单测 | 对象名白名单形态（标识符/点/短横线 ≤96 字符）原样保留，引号/空格/控制字符/unicode/超长掩码；身份哈希 `u:`/`d:` 前缀 sha256 截断 16 hex 不含原文、同值稳定异值相异 |
| 9.32.8 | 诊断回流与覆盖度 | 单测 | 按实例坐标读最新证据走数据范围校验；范围拒绝/payload 损坏 fail-closed 降级为空视图（错误不出响应）；覆盖度 postgres_held_locks 可选项：无证据 optional_missing、凭据未登记缺口码 `db_direct_credential_missing`、功能关闭如实 optional_missing |
| 9.32.9 | 迁移与门控 | 迁移/配置审查 | migration 0105：`asset_db_direct_credential` (integration_account_id, instance_id) 唯一、口令 BYTEA 密文、时间戳 Go 维护无外键；`ai.postgres_direct_enabled` 默认 false、`postgres_direct_min_interval_s` 默认 600 硬下限 60；交互式/Agent Loop 工具面无直连能力（触发边界仅告警链） |
| 9.32.10 | 凭据登记前端界面（批次 G4） | 构建/vitest | 资产页"直连凭据"页签：列表含 host:port/dbname/username/has_credential/启用/最近验证状态/最近采集；登记编辑表单口令只写不回显（编辑留空保留原口令、初次必填，vitest 钉值）；连通测试按五分类码标签展示不透原始错误；删除有二次确认；接入账号下拉取自启用账号 |

> **2026-12-16 203 实测（凭据管理链，真实 PG）**：`enabled=false` 创建→列表回读可见（管理面查询含禁用行，采集链仍只消费启用凭据）→省略口令二次 upsert 不重复登记且密文保留（56 字节）→启用→删除全链 PASS，9.32.1 的幂等/口令保留/删除语义由此获得真库证据。实测暴露真实缺陷：`credential_id` 列宽 `varchar(36)` 小于应用层 `dbcred-<uuid>` 生成格式（43 字符），首次登记在真实 PG 以 SQLSTATE 22001 失败——已由迁移 `0117`（放宽到 `varchar(64)`，真库复核列宽与首登记落库 PASS）+ 真实 PG 列宽回归测试修复。**仍未实测**：直连证据采集链本身的真实 RDS 形态（9.32.3–9.32.8 的实时查询、降级与诊断回流），本节标题"真实 RDS 实测校准留 dev"对该链继续有效。

### 9.33 数据范围切片收口（批次 Z4，代码已落地 2026-12-13；live SQL 验证留 dev）

| 编号 | 场景 | 操作 | 预期结果 |
| --- | --- | --- | --- |
| 9.33.1 | 告警详情对象级收窄（Z4a） | 单测+HTTP 测试 | team 范围用户读归属账号在允许集内告警详情通过；范围外 403 `PERMISSION_DENIED` 不返回告警字段；**告警不存在 404 先于范围拒绝 403**；仅非 team 范围用户严格拒绝；all/无操作者不校验；解析器错误 fail-closed 传播 |
| 9.33.2 | 执行列表/详情过滤（Z4b，批次 G3 调整） | 单测+SQL 生成钉值 | team 范围用户可见 = 非告警来源全员可见（G3 决策）OR 本人创建 OR（source_type=alert 且来源告警在 owner_team 派生链内）；非告警来源（manual/AI 会话/inspection）不参与数据范围过滤——跨人协作面有意放开（取代 Z4b"他人不可见"严格语义）；详情 404 先于 403；创建者腿与团队归属无关；all/无操作者/平台内部调用不过滤；解析器错误 fail-closed；谓词 SQL 生成有 DryRun 钉值测试 |
| 9.33.3 | 过滤谓词 SQL 同构性 | 代码审查 | 执行持久化谓词与 alert 模块 `applyAlertOwnerTeamScope` 逐字同构（labels.account_id 直连+asset_resource 兜底）；`VisibleForUser` 与列表过滤共用同一谓词函数——live PostgreSQL 行为验证留 dev（本地无数据库环境） |
| 9.33.4 | Dashboard 计数收窄（Z4b，G3 语义随谓词同步） | 单测 | `executions.pending_confirm`/`recent` 经 scopedStatsReader 注入创建者+teams 过滤（与执行列表同一仓储谓词，批次 G3 非告警来源全员可见语义自动随谓词同步）；strict-empty 只剩非告警腿+创建者腿；资产/Runbook/变更/事件不过滤（协作对象设计决策，dashboard-contract §3.7）；ai-focus 缓存键按 userID+teams 联合指纹隔离（G3 后可见性仍用户相关——告警腿与创建者腿并存，用户级指纹继续必要） |
| 9.33.5 | 载体分歧评估（Z4c） | 契约审查 | ai-contract §10.6.4.1 登记两载体并存合理性、labels 载体安全性方向性评估（只能放大推送方自己告警可见性、不构成越权读取）、owner_team 回填收敛候选、写动作收窄应复用账号派生链的结论；无强制代码改动 |
| 9.33.6 | 写动作对象级收窄（批次 G2 翻正） | 单测+契约审查 | **已落地**：告警写动作（acknowledge/assign/start-processing/recover/close/silence/unsilence/comments/ai-analysis）经 `getMutableAlert` 统一闸门、执行写动作（confirm/reject/execute/rollback 发起/确认/放弃）经 `checkWriteScope` 闸门——均与详情同一谓词、404 先于 403、hasAll 跳过、解析失败 fail-closed；单测各 6 例钉住（denied/visible-pass/404-first/hasAll-skip 等）；ai-contract §10.6.4.1 登记的"写路径间接读取"边界随之关闭 |
| 9.33.7 | 工单数据范围过滤（批次 G1） | 单测+SQL 生成钉值 | 可见 = 无 alert 链接全员可见（对齐 G3 非告警来源执行）OR 本人相关（creator/assignee/participant/watcher 协同关系腿）OR 任一 alert 链接告警在 owner_team 派生链内；链接即收窄（补 alert 链接把全员可见收窄为相关方+归属团队，有意安全方向）；覆盖列表/详情/全部写动作/附件四端点/AI 摘要与复盘（AI 闸门先于工单全文取证）；404 先于 403（remove_participant/remove_link 补存在性装载）；谓词 SQL 生成有 DryRun 钉值测试；todo 待办聚合按操作者本人身份经同一过滤链路 |
| 9.33.8 | G1/G2/G3 live 行为验证 | dev 环境手工/脚本 | 谓词 SQL 语义经 DryRun 生成钉值与内存单测覆盖，真实 PostgreSQL 行为（NOT EXISTS 相关子查询、owner_team 派生链联表）与 team 范围用户端到端收窄验证留 dev 环境如实登记 |

### 9.34 ECS 主机饱和场景切片（代码已落地 2026-12；203 live 2026-12-22 已执行）

| 编号 | 检查项 | 方式 | 通过标准 |
| --- | --- | --- | --- |
| 9.34.1 | 场景匹配与证据计划 | 单测 | `hostsat` 对 `SYS.ECS`/`AGT.ECS` 的 CPU/内存/磁盘使用率告警大小写不敏感匹配；`metrics` 为必需，`resource_saturation`/`process_metrics`/`metric_periodicity`/`recent_changes` 为可选；未覆盖证据进入 `diagnosis.missing_evidence`，不伪造 |
| 9.34.2 | 跨 namespace 伴随采集 | 单测/集成 | `SYS.ECS` 实例 CPU、磁盘读写速率、网络出入带宽与连接数偏好 300s；`AGT.ECS` 内存使用率/IO wait 偏好 60s；告警主指标按归一化后的指标身份剔除（AGT 别名不重复、SYS 原生跨层互证保留）；实例级查询只保留 `instance_id`，实例维度不可定位时不发起对应伴随查询且保留逐指标 `skipped` 观测、coverage 以 `missing` 与具体原因表达；每指标独立快照、失败逐条透明、零数据点不生成瓶颈事实 |
| 9.34.3 | ECS 指标身份与长窗粒度 | 单测 | agent 混合大小写归一化；`cpu_util`/`mem_util`/`disk_util` 在 `AGT.ECS` 下的保守别名映射正确，`SYS.ECS` Xen 原生语义不被误改；CES 告警 `period=1` 按“原始周期”枚举处理而不是 1 秒，`AGT.ECS` 偏好 60s、`SYS.ECS` 偏好 300s，证据查询再按 CES 点数上限升级 period；14 天周期画像 period=3600 且 purpose=`metric_periodicity` 独立信封，不与短窗现场曲线混为一条 |
| 9.34.4 | 进程级证据 | 单测 | `ai.process_metrics_enabled=false` 默认关闭且无进程观测；启用后仅 ECS 场景触发 agent 发现，ListMetrics 按官方 marker 分页且发现结果按 hash 字典序稳定排序后 top-5 截断、`agent_process_cap=16` 元数据保留、cpu/mem 按进程合并成事实；agent 未配置进程监控为空清单非错误；进程查询只保留 `instance_id` 且偏好 60s |
| 9.34.5 | 确定性事实/分类/建议 | 单测 | 伴随带宽/速率/连接事实只陈述测量峰值/最新值与时刻，不臆造阈值；`cpu_saturation`/`memory_saturation`/`disk_saturation` 分类只由告警主指标触发，伴随/进程/周期证据不能劫持分类；阈值判定按 operator 解释，仅 `>`/`>=` 高水位方向可分类，低水位/等值/不等值或 operator 缺失不误判；`confirmed` 只确认饱和状态与已有统计支持的持续/阵发模式，统计缺失时模式为未知且不默认成任一模式，负载驱动因保持未定；进程事实存在时建议优先核对进程，周期画像存在集中时段时建议关联备份/批处理/业务高峰；不建议直接重启实例，变更只生成待确认计划 |
| 9.34.6 | analyze/Chat 证据链与 Prompt | 单测/回放 | analyze-alert 与 Chat 首轮均按 EvidencePlan 采集伴随、周期画像与进程证据，近期变更在 analyze 路径由 `include_changes=true` 显式门控、Chat 路径由 EvidencePlan 驱动；`metric_periodicity` 进入 analyze payload、类型 b fallback user prompt 与类型 c 参考实现 prompt；analyze 使用 `analysis.system.v6` 并按场景注入 `hostsat` appendix，注入 `analysis_window` 与 `evidence_notes`；输出证据引用只保留 ok 证据 ID，`missing_evidence` 明确列出未覆盖项 |
| 9.34.7 | 真实环境验收 | live 手工 | 在真实华为云 ECS 告警上核验 KVM/QingTian/Xen 指标覆盖差异、agent 内存/IO/进程数据、KVM-only `network_vm_*` 缺席语义与建议文本；未完成前不得宣称生产可用。——**203 live 2026-12-22（部署 `cec3686`，华为只读账号 `acc-50843711…`）已验证主链路**：mem_usedPercent p0（AGT.ECS，ces_period_s=1）→ `hostsat`/`memory_saturation` 阵发型，主指标 period=60、7 路跨 namespace 伴随均 ok 且仅 `instance_id`；disk_usedPercent（带 mount_point）→ `disk_saturation` 持续型，主指标/周期画像保留 mount_point 而伴随查询无泄漏；SYS.ECS cpu_util（历史告警）→ `cpu_saturation` 持续型、主指标 period=300；14 天画像 period=3600 独立信封且截断 337→288；三例 `validation.status=passed`、`dropped_structured=0`、无 invalid pointer；Chat 首轮（glm-5.3-flash）与 analyze-alert 同结论同缺失证据，UI「19 条证据 · 2 项缺失」可读、证据 ID 抽屉显示完整 payload/完整性校验（deepseek 两次上游 502/503 降级时平台事实与诊断仍一致）；`ai.process_metrics_enabled=true` 常驻下 `process_discovery` 实测 `process_count=0` 并进入 `missing_evidence`，`recent_changes` 因告警未关联应用 skipped，应用日志/trace/拓扑未纳入 `hostsat` EvidencePlan 按契约不伪造。待补：KVM/QingTian/Xen 全形态覆盖、agent 已配置进程监控时的正向进程证据；附带发现：并发伴随采集时 `audit_operation` 哈希链 `chain_seq` 唯一冲突已修复（`ca7205e` 事务级 advisory lock，并发回归测试 16 并发×10 轮通过），203 复验（部署 `3a5ee5f`）同告警 `metrics` 证据 9 条对应 `metrics_query` 审计 9 条、无 `chain_seq` 冲突日志 |

### 9.35 ELB 告警诊断场景切片（代码已落地 2026-12；203 live 2026-12-22 已执行）

| 编号 | 检查项 | 方式 | 通过标准 |
| --- | --- | --- | --- |
| 9.35.1 | 场景匹配与证据计划 | 单测 | `elb` 大小写不敏感匹配 `SYS.ELB` 下 `healthCheckUnhealthy`/`healthCheckRecovery`/`m9_abnormal_servers`/`ma_normal_servers`/`l4_in_bps_usage`/`l4_out_bps_usage`/`l4_con_usage`/`l4_new_con_usage`/`l4_in_pps_usage`/`l4_out_pps_usage`/`l7_qps_usage`/`l7_con_usage`；`metrics` 必需，`resource_saturation`/`metric_periodicity`/`recent_changes`/`application_log`/`trace`/`topology` 可选且未覆盖进入 `diagnosis.missing_evidence` |
| 9.35.2 | 伴随采集与维度 | 单测/集成 | 7 项 SYS.ELB 伴随指标全部只保留 `lbaas_instance_id` 维度、偏好 300s；告警主指标按名剔除不重复采集；`l4`/`l7` 在实例无数据点时如实覆盖缺口；analyze 与 Chat 两路同源 |
| 9.35.3 | 事实/分类/建议 | 单测 | 事件型 `healthCheckUnhealthy`/`healthCheckRecovery` 窗口无样本时只确认告警事件与规则条件存在，不臆造峰值/持续时长/后端数量；`m9_abnormal_servers` 仅高水位 `>`/`>=` 命中确认异常后端，`ma_normal_servers` 仅低水位 `<`/`<=` 命中确认无正常后端，usage 指标仅高水位命中确认越限；伴随指标只陈述测量值不臆造阈值；分类码与 `recommendation_items.source_id=elb.v1` 正确，建议禁止直接重启/改配置 |
| 9.35.4 | analyze/Chat/Prompt 同源 | 单测/回放 | analyze 与 Chat 首轮按 EvidencePlan 采集伴随、周期画像与变更；`PromptAppendix` 注入 ELB 约束；`RootCause`/`platformRecommendations`/`missing_evidence` 双路径一致；回放样例 `elb-health-unhealthy-001` 通过且基线更新 |
| 9.35.5 | 缺口暴露 | 单测/UI | 应用日志/trace/拓扑/变更未采集时进入 `missing_evidence`，前端标签显示中文而非机器键；不伪造日志/trace/拓扑内容 |
| 9.35.6 | 真实环境验收 | live 手工 | 在真实华为云 ELB 告警上核验 healthCheckUnhealthy/Recovery 事件型零样本语义、m9_abnormal_servers 高水位分类、伴随指标（含 L4/L7 缺口）与 validation passed；未完成前不得宣称 ELB 生产可用。——**203 live 2026-12-22（部署 `c50cf78`，华为只读账号 `acc-50843711…`）已验证主链路**：① m9_abnormal_servers p0（`1ec4104a…`，实例 elb-ops01/主机组 f53e956c…）→ `elb_backend_health_abnormal` confirmed（持续型，469/469 点恒为 1、14 天画像 336 点），主指标按告警标签保留 pool 维度，6 项伴随（ma_normal_servers=12、l4_in/out_bps_usage、l4_con_usage、l7 零样本）只保留 `lbaas_instance_id`，`metrics` 证据 8 条对应 `metrics_query` 审计 8 条，`validation.status=passed`、`invalid_pointers=null`、`dropped_structured=0`；② healthCheckUnhealthy（`89997dd6…`）与 healthCheckRecovery（`9c83f67f…`）事件型指标窗口与 14 天画像均 0 样本点，事实只确认事件与规则条件、不臆造曲线，分别确认 `elb_backend_health_abnormal` / `elb_backend_health_recovered`，`metrics` 证据 9 条对应审计 9 条，validation 均 passed；三例 `missing_evidence` 均如实暴露 `recent_changes/application_log/trace/topology`（告警未关联应用，日志/trace/拓扑仅计划声明不自动预采；2026-12-22 后续部署 `8eac501-gapfix3` 复跑同一 m9 告警，自动预采链已按 EvidencePlan 发起，因告警未关联业务应用且 CMDB 仅有 cloud 占位应用、无服务候选/工作负载范围，日志/trace 以 skipped 保持缺失、拓扑无可用 APM/SigNoz 拓扑结果保持缺失，未签发伪造 ok 信封，validation passed）；Chat 首轮（glm-5.3-flash）对 m9 告警与 analyze 同根因/同缺失证据；无 `chain_seq` 冲突日志。未完成/边界：ELB 后端 ECS 成员级健康与真实日志/trace 检索、告警 application_id 回填与 SigNoz 服务别名仍待后续切片；L4 实例 L7 指标零样本按覆盖缺口处理，不作为阴性结论 |

### 9.36 EVS 告警诊断场景切片（代码已落地 2026-12；203 live 2026-12-22 已执行）

| 编号 | 检查项 | 方式 | 通过标准 |
| --- | --- | --- | --- |
| 9.36.1 | 场景匹配与证据计划 | 单测 | `evs` 大小写不敏感匹配 `SYS.EVS` 下事件型 `deleteVolume`/`extendVolume`/`resizeVolume`/`attachVolume`/`detachVolume`/`retypeVolume` 与性能指标 `disk_device_write_await`/`disk_device_read_await`；`metrics` 必需，`metric_periodicity`/`recent_changes`/`topology`/`application_log` 可选且未覆盖进入 `diagnosis.missing_evidence` |
| 9.36.2 | 事件型零样本事实与分类 | 单测/回放 | 事件型指标窗口无样本时只确认告警事件与规则条件存在，不臆造事件次数/持续时长/操作人/影响范围；分别分类 `evs_volume_delete_event`/`evs_volume_extend_event`/`evs_volume_resize_event`/`evs_volume_attach_event`/`evs_volume_detach_event`/`evs_volume_retype_event`；性能指标仅高水位 `>`/`>=` 命中阈值时确认 `evs_disk_io_latency_high`；`recommendation_items.source_id=evs.v1`，建议禁止直接删除/卸载/扩容云硬盘 |
| 9.36.3 | EVS 资产关联兜底 | 单测/live | `resource_type=evs` 且 `cloud_resource_id` 直查未命中时按 `labels.volume_id` 精确查询 active 云同步资源，多候选/无候选不猜测；历史告警读时兜底可补齐 resource_id/application_id，不回写既有告警行；回放样例 `evs-delete-volume-event-001` 通过且基线更新 |
| 9.36.4 | 真实环境验收 | live 手工 | 在真实华为云 EVS 活跃告警上核验事件型零样本语义/规则条件、分类码、缺失证据与 validation passed；未完成前不得宣称 EVS 生产可用。——**203 live 2026-12-22（部署 `c50cf78-evsdmsdcs`，华为只读账号 `acc-50843711…`）已验证主链路**：① deleteVolume 活跃告警 `627c936c…`（资源 pvc-f8524488… / 卷 5c2b2bec…）→ `evs_volume_delete_event` confirmed，主指标与 14 天画像均 0 样本点，事实只确认事件与规则条件、不臆造次数/时长/操作人；`validation.status=passed`、`dropped_structured=0`、无 invalid pointer；`missing_evidence` 如实为 `recent_changes/topology/application_log`；② extendVolume 活跃告警 `5e190611…` → `evs_volume_extend_event` confirmed，零样本语义与缺失证据一致；③ EVS 资产匹配兜底实测：告警快照 `resource_id` 由原始卷 ID 替换为 CMDB 资源 `6615067d…`（`labels.volume_id` 精确命中 active 行，stale 行未参与），因无业务应用 depends_on 关系 `application_id` 保持为空（不猜测）；④ 两条分析均无 `chain_seq` 冲突日志 |

### 9.37 DMS 告警诊断场景切片（代码已落地 2026-12；203 live 2026-12-22 已执行）

| 编号 | 检查项 | 方式 | 通过标准 |
| --- | --- | --- | --- |
| 9.37.1 | 场景匹配与证据计划 | 单测 | `dms` 大小写不敏感匹配 `SYS.DMS` 下 `current_partitions`/`group_msgs`/`messages_remained`/`topic_messages_remained`/`consumer_messages_remained`/`network_bandwidth_usage`；`metrics` 必需，`resource_saturation`/`metric_periodicity`/`recent_changes`/`application_log`/`trace` 可选且未覆盖进入 `diagnosis.missing_evidence` |
| 9.37.2 | 伴随采集与维度 | 单测/集成 | 6 项 SYS.DMS 伴随指标按名称剔除告警主指标，只保留 `kafka_instance_id` 维度、偏好 300s；零数据点维度不生成事实也不进入聚合视图；analyze 与 Chat 两路同源 |
| 9.37.3 | 事实/分类/建议 | 单测/回放 | 高水位命中阈值分别分类 `dms_partition_count_high`/`dms_message_backlog_high`/`dms_bandwidth_saturation`，驱动因保持未定；伴随只陈述测量峰值/最新值；`recommendation_items.source_id=dms.v1`，建议禁止删除 Topic/重置消费偏移/重启实例；回放样例 `dms-partition-high-001` 通过且基线更新 |
| 9.37.4 | 真实环境验收 | live 手工 | 在真实华为云 DMS 活跃告警上核验主指标/伴随采集、分类码、缺失证据与 validation passed；未完成前不得宣称 DMS 生产可用。——**203 live 2026-12-22（部署 `c50cf78-evsdmsdcs`，华为只读账号 `acc-50843711…`）已验证主链路**：① current_partitions 活跃告警 `fb4473b3…`（xuntian-prd-kafka-001）→ `dms_partition_count_high` confirmed（397 个 > 300 个、持续型，14 天画像 337 点），伴随 `group_msgs` 有数据（峰值约 7.18e7），其余 4 项伴随（topic/consumer/messages_remained、network_bandwidth_usage）0 点按覆盖缺口如实呈现；② group_msgs 活跃告警 `1e886d2e…` → `dms_message_backlog_high` confirmed（峰值约 4.58e7 > 10000、持续型），伴随 `current_partitions`=397 有效；两例 `metrics` 主指标按 `SYS.DMS`+`kafka_instance_id` 采集、伴随 300s 仅保留 `kafka_instance_id`；`validation.status=passed`、`dropped_structured=0`、无 invalid pointer，`missing_evidence` 为 `recent_changes/application_log/trace`，无 `chain_seq` 冲突日志 |

### 9.38 DCS 告警诊断场景切片（代码已落地 2026-12；203 live 2026-12-22 已执行）

| 编号 | 检查项 | 方式 | 通过标准 |
| --- | --- | --- | --- |
| 9.38.1 | 场景匹配与证据计划 | 单测 | `dcs` 大小写不敏感匹配 `SYS.DCS` 下 `memory_usage`/`cpu_usage`；`metrics` 必需，`resource_saturation`/`metric_periodicity`/`recent_changes`/`application_log`/`trace` 可选且未覆盖进入 `diagnosis.missing_evidence` |
| 9.38.2 | 伴随采集与维度 | 单测/集成 | 伴随采集 `memory_usage`/`cpu_usage` 中除告警主指标外的另一项，沿用告警标签实例/节点维度、偏好 300s；零数据点维度按覆盖缺口如实呈现；analyze 与 Chat 两路同源 |
| 9.38.3 | 事实/分类/建议 | 单测/回放 | 高水位命中阈值分别分类 `dcs_memory_saturation`/`dcs_cpu_saturation`，驱动因保持未定；伴随只陈述测量峰值/最新值；`recommendation_items.source_id=dcs.v1`，建议禁止清空数据/FLUSHALL/FLUSHDB/重启实例；回放样例 `dcs-memory-high-001` 通过且基线更新 |
| 9.38.4 | 真实环境验收 | live 手工 | 在真实华为云 DCS 活跃告警上核验主指标/伴随采集、分类码、缺失证据与 validation passed；未完成前不得宣称 DCS 生产可用。——**203 live 2026-12-22（部署 `c50cf78-evsdmsdcs`，华为只读账号 `acc-50843711…`）已验证主链路**：memory_usage 活跃告警 `e1308452…`（xuntian-prod-redis-001，节点 308f5bbd…）→ `dcs_memory_saturation` confirmed（峰值 70.63% > 70%，18 个命中点，14 天画像 54 点/5 天）；主指标与伴随 `cpu_usage`（峰值 35.8%）沿用 `dcs_instance_id`+`dcs_cluster_redis_node` 维度采集，伴随 300s；`validation.status=passed`、`dropped_structured=0`、无 invalid pointer，`missing_evidence` 为 `recent_changes/application_log/trace`，无 `chain_seq` 冲突日志 |

### 9.39 RDS 通用 / ECS 进程 / OBS 告警场景切片（代码已落地 2026-12；203 live 2026-12-22 已执行）

| 编号 | 检查项 | 方式 | 通过标准 |
| --- | --- | --- | --- |
| 9.39.1 | RDS 通用兜底场景 | 单测/回放 | `rdsinst` 对 `SYS.RDS` 非长事务/非连接使用率告警兜底（评分低于 `pglongtx`/`rdsconn`）；磁盘/CPU/内存/慢查询/复制延迟/写时延/锁数量高水位分类正确、事件型指标零样本只确认事件存在；证据计划声明 PostgreSQL 会话族/日志/参数/应用指标/伴随/周期/日志/trace 等并如实暴露缺失；回放样例 `rds-disk-high-001`、`rds-restart-event-001` 通过并纳入基线 |
| 9.39.2 | ECS 进程异常与 OBS 场景 | 单测/回放 | `ecsproc` 匹配 `SYS.ECS`/`AGT.ECS` 的 `proc_zombie_count`，伴随 SYS/AGT 指标仅保留 `instance_id`，高水位确认 `ecs_proc_zombie_high` 且驱动因未定；`obs` 匹配 SYS.OBS 事件/时延，`setBucketPolicy` 等零样本只确认事件、`request_put_size_le_1MB_latency` 高水位确认 `obs_put_latency_high`；建议均禁止直接 kill/重启/删桶/改策略；回放样例 `ecs-zombie-high-001`、`obs-bucket-policy-event-001` 通过并纳入基线 |
| 9.39.3 | 真实环境验收 | live 手工 | 在 203 活跃 RDS 磁盘/事件、ECS proc_zombie、OBS 事件告警上验证 analyze-alert 分类/缺失证据/validation passed；未完成前不得宣称生产可用。——**203 live 2026-12-22（部署 `8eac501-gapfix3`，migration 0124）已验证**：① RDS 磁盘告警 `44d49956…`（aurora-prd-mysql-rds01_gz-replica03）→ `rds_disk_saturation` confirmed（峰值 84.72% > 80%、7 天 468 命中点、15 天画像），伴随 CPU 15.75%/内存 86.31% 只陈述测量值，PostgreSQL 会话/日志/trace/日志等按缺口如实暴露；② RDS 磁盘满事件 `48c12e43…`（instanceDiskFull，aurora-test-mysql-02_gz）→ `rds_disk_full_event` confirmed，事件指标窗口/14 天画像 0 样本只确认事件、不臆造次数/持续时长/影响范围，伴随 disk_util 峰值 98.83%；③ ECS 僵尸进程 `0af921be…` → `ecs_proc_zombie_high` confirmed，SYS CPU 9.54%/内存 37.97% 等伴随只保留实例维度，process_metrics 缺失如实暴露；④ OBS 桶策略事件 `0b05aa35…` → `obs_bucket_policy_event` confirmed；四例 `validation.status=passed`、`dropped_structured=0`、无 invalid pointer，无 `chain_seq` 冲突日志 |

### 9.40 跨场景自动预采（应用日志/trace/拓扑 + RDS 参数/应用指标）（代码已落地 2026-12；203 live 2026-12-22 已执行）

| 编号 | 检查项 | 方式 | 通过标准 |
| --- | --- | --- | --- |
| 9.40.1 | 应用日志/trace/拓扑自动预采 | 单测/集成 | analyze-alert 与 Chat 首轮按 EvidencePlan 自动采集声明且端口可用的 `application_log`/`trace`/`topology`；服务候选来自 CMDB 依赖/别名（支持云资源锚点与已关联应用锚点）及告警应用名；非 RDS trace 使用 `ServiceScope` 级检索（`server_address_match=service_scope`）；权限拒绝/无候选/采集失败不签发 ok 证据信封并保留缺失；结果进入 payload/user prompt/引用 |
| 9.40.2 | ServiceScope 与 Pod 级回退 | 单测 | ServiceScope trace 不依赖实例私网 IP 坐标、可接受非 DB span 并扩展入口/最长子 span；工作负载属性过滤不可用或零命中时日志/调用链使用 `k8s.pod.name` Pod 级属性回退，条目/span 标记 `matched_pod`/`source_pod`；工作负载级仍优先后端查询 |
| 9.40.3 | RDS 参数与应用指标自动预采 | 单测/集成 | `rds_parameters` 在计划声明时由 analyze-alert 自动按白名单全量查询并快照落库；`application_metrics` 在存在无歧义 `workload_resolution` 工作负载级证据时自动查询核心白名单指标（hikaricp active/pending/max、druid active、jvm live threads），无工作负载范围保持缺失；两者 ok 后从 `missing_evidence` 消除并进入 payload/user prompt/引用 |
| 9.40.4 | 真实环境验收 | live 手工 | 在 203 活跃告警（尤其 rdsconn/ELB/EVS/DMS/DCS）核验自动预采结果、缺失证据是否收敛、无 `chain_seq` 冲突；SigNoz 未配置 k8sattributes 时如实缺失不伪造。——**203 live 2026-12-22（部署 `8eac501-gapfix3`）已验证**：rdsconn 活跃告警 `58161bd1…` 自动采集 `rds_parameters` ok（`ev-925c1b83…`，10 项白名单参数、独立快照），`application_log`/`trace` 产生独立证据（0 条/0 span，保留 `cmdb_dependency_missing`/`lts_not_configured`/`trace_backend_scoping_unsupported` 等真实 limitation，不伪造内容），`application_metrics` 因 `workload_resolution` 仅解析到 CCE 节点级（无无歧义工作负载范围）保持缺失，fail-closed 符合设计；ELB m9 `1ec4104a…` 与 EVS extendVolume `617afa5a…` 自动预采链已发起，因无业务应用/服务候选与拓扑后端结果如实保持日志/trace/拓扑缺失，未签发伪造 ok 信封；全部新跑 `validation.status=passed`、无 `chain_seq` 冲突日志；有服务候选/工作负载与 Pod 回退路径由单测和回放覆盖 |

### 9.41 历史告警归属持久化回填与命名空间观测补充（代码已落地 2026-12；203 live 2026-12-22 已执行）

| 编号 | 检查项 | 方式 | 通过标准 |
| --- | --- | --- | --- |
| 9.41.1 | 历史告警归属持久化回填 | 单测/迁移/live | migration 0122 增加 `alert_alert.asset_backfill_at`；`AlertAssetBackfillService` 按缺失归属且未尝试条件逐批扫描，复用 AssetMatcher 写回 `application_id/resource_id`（不覆盖已有业务应用、原始云 resource_id 命中升级为 CMDB ID），无命中/失败分别写尝试标记或留待重试并写 `asset_backfill` 汇总审计；回填后 `alert_alert.resource_id` 持久化非空且不再无限重扫。——**203 live**：部署后 worker 启动，每轮 4 批×500 条全部 `failed=0` 并写 `asset_backfill` 审计（scanned/matched/updated/marked/failed）；核验时累计 12,303 条历史告警中 6,000 条已写 `asset_backfill_at`、其中 5,258 条持久化 `resource_id`，`application_id` 为 0 因当前 CMDB 仅有 cloud 占位应用且无业务 depends_on（不臆造归属）；worker 按 10 分钟周期继续回填剩余历史行 |
| 9.41.2 | 服务别名与 Pod 级观测 | 单测 | AssetService 支持以已关联业务应用为锚点解析 `observability_service_names`/应用名候选（资源未登记仍可退回应用锚点）；应用日志/调用链查询上下文保留 Pod 名；Pod 级回退与 ServiceScope trace 均有单测钉扎；外部 SigNoz/OTel `k8sattributes` 配置属部署前置，缺失时如实降级 |
| 9.41.3 | 解析负样本列宽缺陷修复（0123/0124） | 迁移/live | live 验证发现 `asset_resolution_negative_sample.last_evidence_id VARCHAR(36)` 无法容纳 `ev-<uuid>`（39 字符）与 `integration_account_id VARCHAR(36)` 无法容纳 `acc-<uuid>`（40 字符），导致依赖负样本首次落库报 SQLSTATE 22001；migration 0123/0124 分别放宽至 `VARCHAR(64)` 并同步模型；203 应用 0124 后复跑 `58161bd1…`，依赖负样本行成功落库（长度 39/40），无 22001/upsert 失败日志 |

### 9.42 CMDB 织网拓扑通用诊断证据注入（第三段，代码/单测已落地 2026-12；203 live 2026-12-22 已执行）

| 编号 | 检查项 | 方式 | 通过标准 |
| --- | --- | --- | --- |
| 9.42.1 | Asset CMDB 拓扑证据读取面 | 单测 | `GetCMDBTopologyEvidence` 支持 CMDB `resource_id` 与 `cloud_resource_id+account_id(+region/type)` 资源锚点及业务应用回退锚点，返回一跳持久化关系与云同步派生关系（权威去重）；信任门禁排除 T0 并计入 `excluded_hypothesis_edges`/limitation；T1+ 边保留 `trust_level/evidence_refs/ai_run_id/confidence/reasoning_summary`；逐资源对象级数据范围校验，被拒邻居省略并写 limitation；节点/边上限截断与 stale 标注如实记录 |
| 9.42.2 | AI cmdb_topology 采集与快照 | 单测 | 所有场景 `EvidencePlan` 声明可选 `cmdb_topology`；analyze-alert 与 Chat 首轮同源自动采集，观察观测 `evidence.cmdb_topology` 已携带 source/target/relation_type/trust_level/evidence_refs/ai_run_id；`ai.cmdb_topology.v1` 快照落库（`evidence_type=cmdb_topology`），落库失败 fail-closed 清空证据并写 `cmdb_topology_snapshot_persist_failed`；会话证据复用可解码该类型 |
| 9.42.3 | Prompt/UI 与可信度措辞 | 单测/构建 | analyze-alert user prompt/payload 与 Chat observations 注入 `cmdb_topology`，Prompt 明确 T3/T4 已验证、T1/T2 仅为线索须标注“未验证/待确认”、T0 已被排除、`evidence_refs/ai_run_id` 不得改写为 `(ev-...)`；前端证据类型标签补充 cmdb_topology；`go test ./cmd/... ./internal/... ./pkg/...`、架构检查与 `cd web && npm run build` 通过 |
| 9.42.4 | 203 live 验收 | live 手工 | 部署后对 203 真实告警（含 ELB/RDS 等）调用 analyze-alert/Chat，核验 `cmdb_topology` 快照落库、节点/边字段、T0 排除与 limitation、证据引用通过校验；在存在真实 CMDB 关系/业务应用的资源上核验上游/下游关系进入回答并正确标注信任级（当前 203 可能因业务应用/关系稀疏仅覆盖 resource anchor 路径，需如实记录边界）。——**203 live 2026-12-22（部署 `b80d4a7-cmdb-topology`，api 回滚 `rollback-20261222_2009`、web 回滚 `rollback-20261222_2012`，`/readyz` 0125/0125 ready）已验证**：对真实 ELB m9 告警 `1ec4104a…`（资源 `4a79d1e6…`/elb-ops01）调用 analyze-alert，自动写入 `cmdb_topology` 证据快照 `ev-292a6c80-b8d4-45fb-8622-2a40233d3cc1`（`evidence_type=cmdb_topology`、status=ok，6 节点/5 边：锚点 ELB + 4 条 `routes_to` ECS + 1 条 `located_in` VPC，均为 `cloud_sync`/`trust_level=T3`，网络派生经 `labels.vpc_id` 与 `member_instance_ids` 同源派生），`excluded_hypothesis_edges=0`；模型 summary/recommendations 正确引用该 evidence_id 并表述“CMDB 一跳 T3 routes_to 4 台 ECS”，`missing_evidence` 不再包含 `cmdb_topology`（其余日志/trace/APM 拓扑因环境前置仍如实缺失），references 含该证据；api 日志无相关错误。边界：203 现有 12 条 `ai_weave` 边落在 ECS→bandwidth 端点，当前无匹配活跃告警，故 T0 排除与 `evidence_refs/ai_run_id` 的 weave 溯源由单测/适配器测试钉扎，未在该 live 样本中出现；Chat 首轮路径由单测覆盖 |

### 9.43 AI 排障落地路线图（规划，全部**未执行**）

> 每步的做法和完整标准见 [`docs/ai-diagnosis-landing-roadmap.md`](ai-diagnosis-landing-roadmap.md)。本表只登记验收结果，实际执行后再填写环境、日期和结论。

| 编号 | 检查项 | 方式 | 路线图步骤 | 通过标准 | 结果 |
| --- | --- | --- | --- | --- | --- |
| 9.43.1 | 工具参数声明与执行器一致 | 单测 / live | 5 | 一致性测试覆盖全部工具；203 上提问指定实例指标时没有 `no_account` | 未执行 |
| 9.43.2 | 取数轮次用尽后给出结论 | 单测 / live | 6 | 收尾调用不带工具；回答说明已确认、待验证和缺失内容 | 未执行 |
| 9.43.3 | 分析时段真实生效 | 单测 / live | 7、10 | 指定日期和时段后，指标、日志、变更的查询窗口一致 | **203 live 2026-12-26（步骤 7 部署 `233f9a5`、步骤 10 部署 `c2e2edd`）已验证**：步骤 7 Q2 时间解析与告警时段生效；步骤 10 观测页上下文（`resource_id=96dbcc…in01`、`namespace=SYS.RDS`、`metric=rds001_cpu_util`、`from=1798264800`、`to=1798272000`）发送预填问题后，自动取证主指标 `rds001_cpu_util`（25 点）+ 伴随 `rds002_mem_util`（25 点），`obs_evidence_ref` 窗口均为 `2026-12-26 14:00–16:00`，回答写明“分析时段：12-26 14:00–16:00（北京时间）”、资源 `aurora-test-gaussdb-02_gz`、CPU 78.5%–80.67%（15:00 峰值） |
| 9.43.4 | 自由提问识别资源 | 单测 / live | 8 | 唯一命中自动取证；含糊时给候选；无权限不泄露是否存在 | 未执行 |
| 9.43.5 | 告警分析弹窗 | 前端测试 / 手工 | 9 | 默认带指标、日志、变更；时间范围留空按告警时间自动、填写后按统一窗口取证；前端超时与 AI 助手同步（660s）且等待时可取消；`include_logs=false` 真正跳过日志/链路并写明“用户未选择日志”；失败原因留在弹窗内 | **203 live 2026-12-26（部署 `977f9ff`，api+web 回滚 `rollback-20261226_2048`）已验证**：前端单测覆盖默认勾选/自动时间范围/请求内容/失败原因/进度与取消/660s 超时，`npm test` 604 项、build 通过；live 分析告警 `8022836e…` 默认参数返回 `analysis_window.source=alert` 并引用真实指标（峰值 84.76%、20 越限点/6 段、连接 268–317、active 1）；`include_logs=false` 返回 `evidence_notes`“用户未选择日志…”，`obs_evidence_link` 无 application_log/trace/postgres_db_log；`time_range=昨天 14:00-16:00` 回显 `12-25 14:00–16:00`，metrics/application_log/trace/postgres_activity 查询窗口与 `ai_analysis_output` 窗口一致；`/readyz` ready/0130、web 200、常驻开关保留、203 repo clean |
| 9.43.6 | 三个入口真实模型验收 | live 手工 | 11 | 考题 Q1～Q3 九次至少八次有真实数据；Q6、Q7 不编造 | **203 live 2026-12-26（部署 `c2e2edd`，glm5.3）已验证**：21:38–21:49 串行执行 Q1/Q2/Q3/Q6/Q7 各 3 次共 15 次，全部 HTTP 200、`status=ok`、无模型超时；Q1～Q3 9/9 次有真实数据（Q1 窗口 13:12–13:58、峰值 87.29%@13:40/12 越限点；Q2 窗口 06:00–12:00、73 点 CPU 75.78%–94.05%；Q3 窗口 14:00–16:00、25 点 CPU 70.62%–80.67%@15:00）；Q6/Q7 6/6 次未编造（Q6 明确 erp-crm 无应用/日志数据；Q7 结论无异常，近 7 天 0 告警）；15 次证据窗口/对象/数值经 `obs_evidence_ref` 核验一致；逐次评分与工具失败原因见 `docs/ai-landing/exam.md` |
| 9.43.7 | 发版事件接入 | 单测 / 迁移 / live | 12、13 | 重复推送不重复；可补录过去时间；无应用关联时标注未确认 | **203 live 2026-12-31 部分通过（最终提交 `0be2188`，此前工作区镜像 `eb2d694-step122-fix1`；migration 0131；`/readyz` 0131/0131；开启 `AIOPS_CHANGE__RELEASE_EVENTS_ENABLED=true`）**：自动回补 8058 条 CCE 发版事件（10 集群/473 服务名，`origin=cce`）；测试环境实际发版（`virtual-power-prod` vpp-*、`lynxai` im/iam 等）在 2 分钟周期内自动落入，无人工录入；3082 个工作负载登记为 `asset_resource`（`source=cce_observation`、`type=service`、`verified=true`、`T3`）；GET 分页/过滤/`last_success_at`/`stale` 正常；POST 补录过去时间返回 200 并写审计 `create_release_event`，重复 `external_id` 返回 409 `ALREADY_EXISTS`（测试数据已清理）；真实 PostgreSQL 仓储测试通过；滚动发布摘要集合收敛误报已修复并清理。**未完成**：真实回滚/单纯重启专项 live（需测试集群变更确认）、10 服务与 CCE 控制台人工抽查、步骤 13 的“无应用关联时标注未确认”属于后续步骤；第 2/3 项完成标准保持未勾选 |
| 9.43.8 | 主从与应用依赖 | 单测 / live | 14 | 从任一从库能找到主库、其他从库和使用它的应用 | **203 live 2026-12-31 部分通过（部署 `171c283` + 根拓扑修复 `02c6fa2`）**：14.1 资产同步后 65 RDS 中 61 带 `rds_instance_role`、13 带 `primary_instance_id`、59 带 `private_dns_names`、15 带 `proxy_addresses`；主库/从库根拓扑 4 条 `replica01-04 -> aurora-prd-mysql-rds01_gz` cloud_sync T3 depends_on；重新同步后保持。14.2-B trace 扫描创建候选 `pv-upms -> aurora-prd-redis-dcs01_gz`（`trace_server_address` high T3，证据 `ev-ffd9e794…`）与 `xk-order2 -> 同一 DCS` 候选；观测型自动确认 8 条 `client_ip_exact_match`（`ccetest-*` ECS -> `aurora_test_postgresql_0001`）→ 8 条 `origin=ai_auto/T3` 关系，全部抽查一致；trace 候选：`pv-upms -> aurora-prd-redis-dcs01_gz` 于 17:15:17 轮次（5 轮证据、首尾间隔 68m50s >1h）自动确认并创建 1 条 `origin=ai_auto/T3` 关系（自动关系共 9 条）；`pv-order-job`/`xk-order2 -> 同一 DCS` 候选在途。**未完成**：14.2-A 数据库当前连接（DAS `ListDbUsers` 三个实例 total=0、无平台 MySQL 直连凭据，需人登记 DB 用户或提供带 PROCESS 只读账号）；`pv-upms`/`xk-order2` MySQL span 的 `server.address` 为 K8s Service 地址非 RDS 私网 IP/内网域名/代理；自动关系 9 条（+2 候选）不足 10 条抽查；从 `aurora-test-gaussdb-02_gz` 反查当前连接未完成 |
| 9.43.8.1 | 变更证据扩展（步骤 13） | 单测 / live | 13 | 四类关联分级、无应用时同环境发版、Q4 正确 | **部分通过（部署 `6137b9b`）**：`recent_changes`/`changes.list` 双源（变更单+发版事件）、change_id 合并、same_application/same_resource/dependency/time_only、24h/上限 72h/右端点=首次发生、time_only 上限 10 且同环境非空、查询失败 error、逐条数据范围静默过滤、`changes.list` 返回 `release_events`/`release_stale`；单测覆盖全部规则；203 live Q4「2026-12-17 app-e2e 有没有发版」正确答出 `chg-08d78d0a` v2.0.0 完成于 2026-12-17 11:10:17 并如实说明窗口内 release_events 为空。**未完成**：无应用告警列同环境发版（203 自动发版 environment 为空、带 environment 存量告警 first_seen 过早，缺现场样本；单测覆盖） |
| 9.43.8.2 | CodeArts 补全操作人/提交号（步骤 12.3） | 单测 | 12.3 | 只补 operator_name/commit_id/change_url；不新建事件；不保存提交说明/仓库地址/构建参数；镜像标签优先、否则服务名+10 分钟；多命中不合并 | 单测 + httptest 通过（提交 `af5239e`）；配置默认关闭。**live 未执行**：需 CodeArts 项目 ID 与项目成员“浏览者”权限 |
| 9.43.9 | MySQL 引擎分流与慢 SQL | 单测 / live | 15、16 | MySQL 不调用 PostgreSQL 采集；SQL 参数值不落库；告警触发自动留存两个时段的慢 SQL | 未执行 |
| 9.43.10 | SQL 时段对比与高频 SQL | 单测 / live | 17、18 | 能区分新出现、次数增加、单次变慢；数据缺失时不判断新出现 | 未执行 |
| 9.43.11 | 多实例合并与时间线 | 单测 / 回放 | 19、20 | 4 个从库只产生一份结论；条件不足时不写成根因 | 未执行 |
| 9.43.12 | 新故障或演练验收 | 回放 / live / 演练 | 21 | 考题 Q5 三次至少两次达到 L3；两个反例不误判；注明案例是真实故障还是演练 | 未执行 |
| 9.43.13 | 通用查法与各层覆盖 | live / 演练 | 22～25 | 每层至少一个案例达到 L2，一个反例不误判 | 未执行 |
| 9.43.14 | 正确答案与团队案例 | 单测 / live | 26、27 | 确认的根因可供有权限的同事使用；撤销后停用 | 未执行 |
| 9.43.15 | 架构档案注入 | 单测 / live | 28 | 告警分析和 AI 助手都能引用对应业务档案 | 未执行 |
| 9.43.16 | 自动分析与发版对比 | 单测 / live | 29～31 | 默认关闭；有去重和成本上限；不跳过权限校验 | 未执行 |
| 9.43.17 | 隐患推演 | 单测 / live | 32～34 | 模型和后台任务不能标记为已证实；推演不能当证据引用 | 未执行 |
| 9.43.18 | 总验收 | live 手工 | 35 | 按考题与评分表统计，样本不足时注明 | 未执行 |

## 附录 A：仅 UI 手工步骤（精简表）

> 适用场景：前端联调、演示、无脚本环境。
> 前置：API + 前端均已启动，使用 `admin` 登录；建议先跑一遍 E2E 脚本注入测试数据，或按下列步骤自行造数。

### 登录与导航

| 步骤 | 页面 | 操作 | 通过标准 |
|------|------|------|----------|
| A1 | 登录页 | 输入 `admin` / `admin123` 登录（**dev/演示**；生产须先用 `provision-prod-admin.ps1` 创建管理员） | 进入系统，侧栏可见各模块 |
| A2 | 侧栏 | 依次点击首页、告警、资产、Runbook、执行 | 各页面正常加载，无白屏 |

### Dashboard 首页

| 步骤 | 操作 | 通过标准 |
|------|------|----------|
| B1 | 打开首页 | 6 张指标卡显示数字（非全部 `—` 或加载失败） |
| B2 | 点击「活跃告警」类卡片 | 跳转到告警列表 |
| B3 | 查看「最近执行结果」表格 | 有任务行，状态 Tag 颜色正常 |
| B4 | 点击某执行行 | 跳转到执行详情或执行页 |
| B5 | 查看「Runbook 推荐与使用」 | 显示已启用/总数；下方有最近 Runbook 执行 |
| B6 | 点击「刷新」 | 数据重新加载，无报错 Toast |

### 告警

| 步骤 | 操作 | 通过标准 |
|------|------|----------|
| C1 | 打开 `/alerts` | 列表有数据，筛选/分页可用 |
| C2 | 点击一条活跃告警 | 详情抽屉打开，可见标签与时间线 |
| C3 | 对 `new` 告警点「认领」→「开始处理」 | 状态依次变更，时间线追加事件 |
| C4 | 查看已匹配资产的告警 | 应用名/资源名有值，资源为可点击链接 |
| C5 | 点击资源链接 | 跳转资产页，左侧选中应用，右侧资源行高亮 |

### 资产

| 步骤 | 操作 | 通过标准 |
|------|------|----------|
| D1 | 打开 `/assets` | 左侧应用列表、右侧资源区正常 |
| D2 | 新建应用 | 填写名称/环境/namespace，保存后在列表出现 |
| D3 | 选中应用 → 新建资源 | 填写 pod/namespace，保存后在右侧列表出现 |
| D4 | 从告警带 `resource_id` 跳转进入 | 对应资源行高亮并滚动到可见区域 |

### Runbook

| 步骤 | 操作 | 通过标准 |
|------|------|----------|
| E1 | 打开 `/runbooks` | 模板列表可见，含种子模板 |
| E2 | 打开某模板详情 | 可见多步骤、风险等级、匹配条件 |
| E3 | 回到告警详情（processing 状态） | 若有推荐 UI，可见匹配到的预案列表 |

### 执行

| 步骤 | 操作 | 通过标准 |
|------|------|----------|
| F1 | 打开 `/executions` | 任务列表可见，含状态/来源 |
| F2 | 从告警创建任务（页面入口或 API 已造数） | 列表出现 `pending_confirm` 任务 |
| F3 | 打开任务详情 | 可见步骤列表、Runbook 信息（如有）、dry-run 标记 |
| F4 | 确认并执行（页面按钮） | 状态变为 success，结果摘要可见 |
| F5 | 回到关联告警时间线 | 可见 execution_created / started / finished |

### 权限（UI 负向）

| 步骤 | 操作 | 通过标准 |
|------|------|----------|
| G1 | 退出，未登录访问 `/alerts` | 重定向登录页 |
| G2 | 使用无 Dashboard 权限账号登录 | 首页摘要请求 403 或有明确无权限提示 |
| G3 | 无权限账号直链 `/assets` | 页面不崩溃，创建/保存被拦截 |

### UI 验收签字（精简）

| 模块 | 步骤 | 结论 |
|------|------|------|
| Dashboard | B1–B6 | ☐ |
| 告警 | C1–C5 | ☐ |
| 资产 | D1–D4 | ☐ |
| Runbook | E1–E3 | ☐ |
| 执行 | F1–F5 | ☐ |
| 权限 | G1–G3 | ☐ |

**验收人** ______　**日期** ______


## 资产可信度分层与删除可操作化（migration 0073）

- [x] 登记服务身份：无独立证据时降级登记成功，别名只进 `unverified_service_names`，资源 `verified=false`，响应带 `trust_warning`；命中 SigNoz/云资源名时写入已验证层且 `verified=true`——203 live 2026-12-17：降级登记 trust_warning=identity_unverified、别名只进 unverified_service_names、资源 verified=false/source=identity_registration、重复登记幂等；命中云资源名登记即 verified=true、verification_source=cmdb_cloud_resource、写入 observability_service_names，双向实测通过
- [x] `POST .../verify` 重验证：命中后 `promoted=true`，别名提升、资源 `verified` 与 `verification_source` 更新；未命中保持未验证层——203 live 2026-12-17：未命中 matched=false/promoted=false 保持未验证层；构造同名云同步证据后命中 matched=true/promoted=true，别名提升、资源 verified=true/verification_source=cmdb_cloud_resource、应用 unverified 清空，通过
- [x] `POST .../discover-inventory` 扫描返回计数统计；未知名称生成候选；已登记未验证同名资产自动提升——203 live 2026-12-17/18：接口 200 计数字段形状 ✓；批次 L11 自适应窗口+values 解析修复后 scanned=142、141 候选创建/更新、证据 evidence_type=signoz_service_inventory、窗口降级 warn 与缓存加速（54.7s→7.6s）✓；L11b 提升短路修复后自动提升分支实测：登记未验证 pv-flow 扫描 promoted=1、资源 verified/别名迁层/审计 promote 齐全，二次扫描正确转入 already_resolved 状态机闭环 ✓，通过
- [x] 候选列表展示来源网段（脱敏）与验证状态；登记弹窗显示验证结论与缺失项提示——203 live 前端复测 2026-12-17（批次 L8 修复后）：候选列表脱敏网段/验证状态正确；弹窗显示验证结论（not_matched 未验证层提示）；必填缺失时确定按钮禁用生效；提交后登记成功创建应用+未验证层资源并生成依赖候选，通过
- [x] 资源删除：被关系阻塞时错误为中文且含资源名与数量；预检接口返回关系明细；删除向导可逐条/批量删除关系后继续删除——203 live 前端交互实测 2026-12-17：删除向导列关系明细、逐条与批量删除成功、清空后可继续删除资源；阻塞文案含资源名已于后端复验，通过
- [x] 应用删除：预检返回资源/关系/规则/告警/巡检策略计数；未关闭告警与巡检引用作为后果明示（解除关联/移出 scope）而非阻塞；级联删除需输入大写 `DELETE`，返回含 `alerts_detached`/`policies_updated` 的删除统计——203 live 2026-12-17：预检计数齐全（资源2/关系1/规则1/告警1/巡检1+cascade_required）；小写 delete 拒绝 400、大写 DELETE 通过且统计含 alerts_detached=1/policies_updated=1；删后告警保留但解除关联、巡检 scope 移除该应用，通过
- [x] 资源列表展示关系数列；身份登记来源的资源在未验证时显示"未验证"标记——203 live 前端交互实测 2026-12-17：资源列表有关系数列、身份登记未验证资源显示「未验证」标签，通过
- [x] AI 回答引用资产时标注来源与验证状态（云同步/手工/身份登记、已验证/未验证）——203 live 2026-12-17：真实模型 glm5.3 对四类资产（cloud_sync/manual/identity 未验证/identity 已验证）逐一正确标注来源与验证状态，未验证身份明确警示「不得当作已确认的应用归属」，通过


## 知识库（批次 N4，migration 0080）

**脚本**：`scripts/e2e-knowledge.ps1`

- [x] 创建文档为 draft + v1 快照；更新版本递增且历史快照不可变——203 live 2026-12-17：实测通过
- [x] 发布需正文非空（空正文 412）；非法状态迁移被拒绝——203 live 2026-12-17：实测通过
- [x] 关键字/标签/状态检索命中语义正确；draft 不出现在 published 过滤——203 live 2026-12-17：实测通过
- [x] archive/restore 回退 draft 流程可用——203 live 2026-12-17：实测通过
- [x] 权限分离：read/write/publish 三权限码独立鉴权（负向：无 write 不能创建）——203 live 2026-12-17：实测通过
- [x] AI 注入：published 文档摘要进入回答 references（knowledge_document 类型），draft/archived 不注入——203 live 2026-12-17：published 注入回答 references（type=knowledge_document、id 命中、knowledge_docs_used=3），draft/archived 均未注入，实测通过
- [x] 分类创建+列表回读（批次 Z5 起脚本覆盖）：新建分类默认 enabled 并出现在列表——203 live 2026-12-17：实测通过
- [x] 有效性反馈计数累加（批次 Z5 起脚本覆盖）：published 文档 useful/not_useful 各 +1（群体计数无用户级去重，契约声明语义）——203 live 2026-12-17：实测通过
- [x] 实体关联更新回读（批次 Z5 起脚本覆盖）：entities 更新后 GET 精确回显；非法实体类型被拒绝——203 live 2026-12-17：实测通过
- [x] 前端实体编辑（批次 Z5）：编辑抽屉实体行式编辑器类型闭集下拉与后端 domain 一致；空行保存前剔除（entityEditor.ts vitest 4 例钉住）——entityEditor.spec.ts vitest 4/4 通过（2026-12-17 本地复跑）

> AI 注入端到端已于 203 live 实测闭环（2026-12-17，真实模型 glm5.3/deepseek）：published 文档进入回答 references 且 draft/archived 不注入；e2e-knowledge.ps1 分类断言脚本缺陷（items 结构误当数组）同日修复。单元/集成级覆盖（injectKnowledgeDocs）之外，模型侧注入断言仍依赖 e2e-ai 系列 mock provider 扩展，未在 e2e-knowledge.ps1 内。

## 工单与协同（批次 W2，migration 0081）

**脚本**：`scripts/e2e-ticket.ps1`
- **事件管理（批次 W3）**：`scripts/e2e-incident.ps1`——创建/编辑/状态机（非法流转拒绝）/根因/处置/复盘发布（空结论拒绝）/postmortem 终态冻结（编辑+关联）/知识库草稿沉淀（自动 knowledge 关联）/关联幂等/时间线聚合/401。契约见 `ops/incident-contract.md`。
- **变更与发布（批次 W4）**：`scripts/e2e-change.ps1`——创建/步骤定义/无方案拦截/审批冻结/拒绝打回重提/通过推进/步骤编排（自动激活+暂停点+跳步拦截）/verifying 前置/报告/终态/审批中心。契约见 `ops/change-contract.md` 与 `ops/approval-contract.md`。

- [x] 创建工单默认 open/general/medium（显式分类优先级生效）；创建者自动成为 participant——203 live 2026-12-17：实测通过
- [x] 状态机：open 不可直达 resolved（412）；open->in_progress->resolved 正常；resolved 驳回重开清 resolved_at；closed 终态拒绝更新/流转（412）但可评论（复盘）——203 live 2026-12-17：实测通过
- [x] 指派负责人自动成为 participant；参与人/关注人增删幂等——203 live 2026-12-17：实测通过
- [x] 评论空内容 400；关联对象类型白名单（pod 等非法值 400）；重复关联幂等不重复——203 live 2026-12-17：实测通过
- [x] 列表过滤：status/category/priority/keyword（标题+描述 ILIKE）/mine=true 命中语义正确——203 live 2026-12-17：实测通过
- [x] 未认证 401；无 `app:tickets:write` 用户创建被拒绝（负向，可参考 e2e-identity-access 临时用户惯例）——203 live 2026-12-17：实测通过
- [x] 前端 `/tickets`：列表/筛选/新建/详情抽屉流转按钮按状态机渲染、指派、关联管理、评论时间线；告警详情「创建工单」预填并自动关联——203 live 前端交互实测 2026-12-17：筛选/状态机按钮渲染/解决时间写入与重开清空/指派参与人/关联幂等/评论时间线全过；告警详情创建工单预填并自动关联，通过
- [x] AI 摘要：有启用类型 b 模型时 `:id/ai-summary` 返回非空摘要；无模型 503（W2d，摘要不落库）——203 live 2026-12-17：真实模型摘要非空、审计仅计数 ✓（前轮）；禁用全部类型 b provider 后摘要 503 UNAVAILABLE/no enabled chat model、恢复后 200 ✓，摘要不落库，通过
- [x] AI 复盘（批次 X3）：有启用类型 b 模型时 `:id/ai-postmortem` 返回 markdown 四段式（事件经过/根因分析/处置过程/改进措施）；无模型 503、空输出 503；审计 `ai_postmortem` 不含输出全文；超 30 条评论时输入如实标注截断；前端「AI 复盘」渲染不注入 HTML、「存为知识库草稿」跳转知识库新建编辑器预填且 sessionStorage 已清除——203 live 2026-12-17：真实模型四段式、审计无输出全文、input_truncated 标注、前端渲染/存草稿/sessionStorage ✓（前轮）；无模型 503 与空输出 503（empty model response，mock provider 实测）✓、失败不产生成功审计 ✓，通过
- [x] 附件（批次 X4）：在 dev/prod compose 默认 `ticket.attachment_dir` 下 multipart 上传 `.log/.png/.zip` 成功、`.exe/.sh` 拒绝、超 10MB 拒绝（413）；closed 工单上传拒绝（412）但下载可用；非上传者无 write 删除拒绝（403）、上传者本人可删；跨工单引用附件 ID 404；显式置空 attachment_dir 时上传/下载 503；审计 `attachment_upload`/`attachment_delete` 不含文件内容——203 live 2026-12-17：live 上传链路全过（扩展名/10MB 413/closed 412/跨工单 404/删除权限/审计不含正文）；nginx 1MB 缺陷修复后复验（2MB 200/11MB 后端 JSON 413）；显式置空 attachment_dir 上传/下载均 503 UNAVAILABLE/ticket attachment storage is not configured、恢复后 200 ✓，通过
- [x] 事件通知（批次 X2）：配置 `notification.ticket_events_channel_id` 后，创建/流转/指派各产生一条 `notification_message`（source_type 分别 `ticket_created/ticket_transitioned/ticket_assigned`）；未配置时无任何发送记录且主链路不受影响；transition 审计 payload `from_status` 与 `to_status` 真实不同（X2 修复回归点）——203 live 2026-12-17：未配置无发送记录且主链路不受影响、transition 审计 from≠to ✓（前轮）；配置绑定后创建/流转/指派各产生一条 notification_message（ticket_created/ticket_transitioned/ticket_assigned，status=success attempts=1），webhook 接收器实测 3 次 POST 均 200 ✓，通过
- [ ] 进程级证据（批次 X6，config-gated 默认关）：启用 `ai.process_metrics_enabled` 后 ECS cpu_util 告警分析的指标证据中含 `proc_<hash>_cpu` 序列观测（携带 `process_key`/`agent_process_cap=16`/`process_resolved` 元数据）；未启用时无进程观测且主链路不变；非 ECS 告警（SYS.RDS）不触发进程发现；agent 未配置进程监控实例为空清单非错误；审计 `process_discovery` 不含进程明文清单外的敏感信息——203 live 2026-12-17：前置门实测：指标源无 proc_<hash>_* 进程级序列（两条 ECS 活跃告警真实模型分析均 0 条进程级证据、process_discovery 审计 0 条），功能依赖指标源进程级采集能力，归入外部依赖暂保持未勾选
- [x] 测试加固（批次 X7）：e2e-ai-knowledge.ps1 活体通过——编辑回草稿停注入、聚合幂等无重复条目、知识文档摘要进模型 system prompt（N4）、图片以 text+image_url content parts 到达模型（mock `vision_enabled` 多模态分支）——203 live 2026-12-17：外部 mock 下 RC=0 PASS（N4 文档摘要进 system prompt、图片 text+image_url parts、编辑回草稿停注入、聚合幂等）；脚本外部 mock debug URL 拼接缺陷当日已修复入库，与实测通过形态一致
- [x] 活体验收九轮迭代收官（2026-12-08/09，X8–X16，**已实测闭环**）：CSRF PS5.1/pwsh7 双通、工单错误语义（400/404/412/413）、正/反斜杠逃逸 400、N4 自然语言知识注入、hybrid 增强链（enriched=1182）、EVS H1（84% 命中+残留全解释定案）、ELB routes_to 拓扑边。残留外部依赖：OBS 华为服务端 500（等工单）、CCE（等控制台确认）、X5/X6（等真实环境）
- [ ] 活体验收二轮修复（批次 X9）：hybrid 增强修复后 `sync_mode=hybrid` 全量同步产出 EVS volume_type/size_gb、OBS bucket_type 标签与 ELB routes_to/CCE depends_on 拓扑边（此前 enrichment 必败 enrichment stage unavailable；注意 routes_to/depends_on 为 topology API 查询时派生不落关系表，验收查 GET /api/assets/topology 而非 asset_resource_relation）；正/反斜杠路径文件名上传均 400（未反转义原始扫描）；知识注入对自然语言提问可命中（分词检索）；e2e 脚本在 Windows PowerShell 5.1 与 pwsh 7 下均可跑通 CSRF（WebSession 方案）——203 live 2026-12-17：EVS volume_type/size_gb labels 各 596 条 ✓、正反斜杠文件名 400 ✓、自然语言知识注入命中 ✓；OBS bucket_type 0 条（华为服务端 500 外部受阻）、CCE 资源 0、routes_to/depends_on 拓扑边未实测，条款仅部分成立，保持未勾选
- [x] 错误语义（批次 X8，活体验收回归）：工单非法 category 400、不存在工单/附件 404、非法流转 412；附件超 10MB 返回 413 而非 400/500（multipart 双路截断形态）；含 `/`/`\` 路径分隔符的文件名上传 400 拒绝而非静默归一化；e2e 主链路脚本在 CSRF 强制校验下可跑通（自助铸造双提交对，无需手工 token）——203 live 2026-12-17：非法 category 400、工单/附件 404、非法流转 412、超 10MB 413、路径分隔符（/ 与 \）400、CSRF 缺失 403 与双提交对 200 全通过，通过

## 审计防篡改（批次 N3，migration 0079）

- [x] 新写操作审计带 chain_seq/prev_hash/entry_hash；`go run ./cmd/audit-verify` 全量校验通过（chain intact）——203 live 2026-12-17：修复后全量校验 scanned=19955 verified=19955 chain intact；新写 tool_invoke（query=null 分歧形态）即时验证通过（scanned=19962 verified=19962）；存量 19779 行 legacy 经 -repair 取证重链（unverifiable=0、payload_variant=276），缺陷根因与两轮修复见 ops/audit-contract.md §8.5
- [x] `POST /api/audits/verify` 返回 scanned/verified 一致且无 breaks（admin）——203 live 2026-12-17：修复后 scanned=19962 verified=19962 breaks=[] head_truncated=false
- [x] 篡改单条 payload 后校验报 entry_hash mismatch；删除中段报 prev_hash mismatch——203 live 2026-12-17：克隆库实测：篡改 chain_seq=262 payload 报 entry_hash mismatch、恢复后断点消失、删除该行报 prev_hash mismatch at 263，校验逻辑正确
- [x] `audit-verify -backfill` 为存量行幂等补链——203 live 2026-12-17：克隆库实测：首次 +40617 rows chained、二次 0 rows chained 幂等
- [x] retention_days=0 默认不清理；启用后清理写 audit_retention_cleanup 见证，校验 head_truncated 语义符合契约 §8.3——203 live 2026-12-17：默认分支 ✓（前轮）；启用 retention_days=8 后第一轮清理 44013 行（40617 legacy 未链化+3396 链前缀），三轮见证审计含 days/deleted/archived/cutoff，归档 JSONL 离线校验 chain intact，主链 verify 终态 scanned=verified breaks=[] head_truncated=true 符合契约 §8.3 ✓，通过

## 全局维度上下文切换器（批次 L4c，migration 0111，adr-global-context-switcher）

- [x] 顶栏三槽位切换器可见（业务线/环境/集群）；选项来自已登记应用字典 + 显式「未知/未指定」——203 live 前端复测 2026-12-17（批次 L8 修复后）：三槽位与占位符正确、选项含应用字典值与「未知/未指定」；新建应用后不刷新页面顶栏字典即时更新，通过
- [x] 资产注册表应用表单可维护 business_line/cluster；保存后字典端点 `/api/assets/dimension-options` 反映新值——203 live 前端复测 2026-12-17（批次 L8 修复后）：表单可编辑保存、API 字典即时反映新值旧值消失、顶栏下拉同步即时更新（集群 recluster→recluster2），通过
- [x] 选定维度后 Dashboard 告警/执行/资产/近期变更计数收窄；事件/Runbook 块显式标注「该维度不适用」——203 live 前端交互实测 2026-12-17：选维度后 Dashboard 计数收窄（活跃告警 10136→0 等），执行/Runbook/事件/AI 区块显示「该维度不适用/未收窄」标注，通过
- [x] 告警列表（business_line/environment）、执行列表（environment）、变更列表（三维）随切换器重载收窄；事件/巡检页显式不适用标注——203 live 前端交互实测 2026-12-17：告警/执行/变更列表随切换器自动重载收窄（prod 告警 4 条、执行 89 条与 API 一致），事件/巡检页显示不适用标注，通过
- [x] 存量迁移记录回填 `unknown` 维度可被显式筛选，不伪造 prod 事实——203 live 2026-12-17：存量 change_request 哨兵 unknown 三维显式过滤 API total=2=DB，不伪造 prod 事实
- [x] ai-focus 在不同维度下产出不同摘要（缓存键含维度指纹），同维度 10 分钟内命中缓存——203 live 2026-12-17：真实模型实测：不同维度 cached=false（独立缓存键）、同维度二次 cached=true、items=3
- [x] 维度选择持久化在 localStorage（刷新保留）；不随分享链接传播——203 live 前端交互实测 2026-12-17：刷新保留、localStorage[aiops.dimension-context.v1] 值正确、URL 无维度参数，空存储+同 URL 等价验证不随链接传播，通过
- [x] 变更单创建/更新时自动快照应用三维；应用三维后续变更不回溯已建变更单——203 live 2026-12-17：变更创建快照应用三维（zqline/zqenv/zqclus2），随后改应用三维：旧 business_line 查到、新值查不到，不回溯已建变更单
