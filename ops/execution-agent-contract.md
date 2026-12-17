# 执行介体与执行代理契约（服务端控制面）

本文档描述 Execution Medium、Execution Agent、Command Spec、Lease 和 Log Stream 的当前服务端实现。平台提供控制面、独立 `cmd/agent` 执行代理二进制（v1，见 §8）与 fake Agent E2E；不能把协议已落地等同于真实执行产品已完整交付。

## 1. 当前实现状态

| 能力 | 状态 | 当前边界 |
| --- | --- | --- |
| Medium 创建/查询/更新/启停 | 已落地 | PATCH 部分更新 + enable/disable；无 delete（介体被任务引用，登记为非目标） |
| Command Spec 查询与管理 | 已落地（批次 L5b 管理面） | 查询 + 受控创建/部分更新/启停（§3.2）；权限种子自 migration 0022 即存在且仅绑 admin；创建默认 `enabled=false`；无物理删除（规格被历史任务引用，登记为非目标） |
| Agent 注册/心跳/管理 | 已落地 | 静态注册令牌 + Agent Token；心跳超时 offline 由 worker 落地；用户侧列表/详情/禁用接口已落地；无 mTLS |
| Agent 任务创建 | 已落地 | command_spec_id 必填、medium_id 可缺省自动选择（见下「自动介体选择」行），生成单步任务 |
| 租约/日志/结果/续租 | 已落地 | 默认 300 秒租约，服务端日志脱敏；续租 API 已落地（批次 J3，§7.2，原子续期+最大生存期上限）；过期租约由生命周期 worker 回收重派（`execution.lifecycle_worker_enabled`，单实例部署默认启用，显式 false 关闭） |
| 用户侧日志查询 | 已落地 | 必须传 step_id；前端 TaskLogViewer 已封装展示（W2a 起 SSE 实时流） |
| 独立 Agent 进程 | 已落地（v1） | `cmd/agent` Go 二进制：register→心跳→lease 轮询→本地执行→回传；真实执行语义见 §8 |
| 自动介体选择 | 已落地 | Runbook 步骤 selector 在展开时自动匹配（见 §Runbook→Agent）；单 Agent 任务与巡检建议转执行在 medium_id 缺省时自动选择（批次 N2，`ops/execution-contract.md` §5.1：规格/风险/在线 agent/空余槽位过滤，无匹配 412 带逐介体排除原因，审计 `execution_medium/select`）；前端转执行对话框默认「自动选择」 |
| Agent Token 生命周期 | 已落地（批次 10） | TTL + 心跳内主动轮换 + 显式吊销，见 §4.4；仍无 mTLS |
| 回滚编排 | 已落地（批次 8） | 步骤级逆序回滚、纯手动发起 + CONFIRM，任务状态机扩展 `rollback_*`，见 `ops/execution-contract.md` §3.1/§5.5；批次 13 起按逆拓扑序物化 |
| Runbook→Agent | 已落地（v1） | execution_mode=agent + runbook_template_id 展开多步任务，DAG 编排；~~同介体约束，跨介体显式失败~~ **批次 13（2026-12-10）解除**：跨介体 DAG 已落地（migration 0096/0097），语义见文末专节 |
| cloud_run_command 平台直连 | 已落地（v1，批次 9） | 华为云 COC 适配：worker 提交预注册脚本+轮询工单回写；仅华为云 ECS，单实例，UniAgent 前提；见文末"cloud_run_command 平台直连"节 |
| kubernetes_pod 平台直连 | 已落地（v1，批次 11） | 手写 WebSocket exec（不引入 client-go），kubeconfig 凭据，exec-only 单容器；未经真实集群实测，见文末专节 |
| database_readonly 平台直连 | 已落地（v1，批次 12） | postgres/mysql 原生 READ ONLY 事务 + 参数绑定 + 类型感知脱敏 + 三层截断；未经真实数据库实例联调，见文末专节 |
| Agent 告警时间线 | 已闭环 | created 创建时写入；started 首次 lease 写（续约不重复）；finished 仅终态写；actor 为 agent:<agent_id>，best-effort |
| 专门前端 | 部分落地 | `/executions/resources` 提供 Medium 管理/Agent 列表禁用+token 清单吊销（批次 K4）/Spec 管理面板（批次 L5b：新建/编辑弹窗+启停，表单组件 SpecFormModal 独立拆分）；任务详情步骤日志查看器（W2a 起 SSE 实时流，终态排空后服务端主动关闭）；无租约专视图 |

核心原则不变：AI 和前端不能直接 SSH、K8s exec、调用云写 API 或数据库写操作；真实动作必须进入 Execution 状态机。migration 0022 将 `execution.tasks.dispatch` AI 工具权限设为 deny。

## 2. 核心概念与数据

| 概念 | 当前实现 |
| --- | --- |
| Execution Medium | exec_medium，记录类型、环境、网络域、能力、allowed_command_ids、max_risk_level、enabled、health_status |
| Execution Agent | exec_agent，记录 medium、状态、public_key、token_hash、版本、能力、心跳、disabled |
| Command Spec | exec_command_spec，记录受控命令模板、参数 schema、风险、超时、退出码、脱敏规则、所需能力 |
| Execution Lease | exec_lease，绑定 task/step/agent/medium，active/released 和 expires_at |
| Execution Log Stream | exec_log_stream，保存 stdout/stderr、sequence、脱敏后 content、truncated、redacted |

Medium 类型：jumpbox、target_host、kubernetes_pod、cloud_run_command、database_readonly。当前种子 Spec 只面向 jumpbox/target_host 的只读 Linux 诊断；cloud_run_command（批次 9，华为云 COC）、kubernetes_pod（批次 11，WebSocket exec）、database_readonly（批次 12，只读 SQL）三类介质均已有平台直连 Adapter（`execution_mode=adapter`，不经 agent lease，见文末各专节）。

Agent 状态值：registered、online、draining、offline、unhealthy、disabled。只有 online 且 disabled=false 可 lease；状态主要由注册和心跳写入；生命周期 worker（2026-12-05 落地，见文末"生命周期 worker"节）按周期把心跳超时（默认 180 秒未上报）的 online Agent 转 offline 并写 `agent_offline` 审计。

任务扩展字段：execution_mode、medium_id、agent_id、dispatch_status、lease_id、command_spec_id。步骤扩展 command_spec_id、command_template、arguments、output_redaction、working_dir、requires_tty。`command_policy_id` 不属于当前字段。

## 3. 用户侧管理 API

### 3.1 Medium

| Method/Path | 权限 | 当前语义 |
| --- | --- | --- |
| `GET /api/executions/media` | `app:executions:media:read` | 分页，支持 enabled/environment/medium_type/keyword；批次 J4 起支持 command_spec_id 规格兼容过滤（内存过滤+内存分页，供确认页选择器） |
| `GET /api/executions/media/:medium_id` | `app:executions:media:read` | 介体详情 |
| `POST /api/executions/media` | `app:executions:media:create` | 创建介体，不返回登录凭据 |

Medium 创建权限不是 `app:executions:agent.manage`。migration 0022 种子的 media update 权限自 2026-12-05 起有对应路由；delete 仍无路由（登记为非目标：介体被任务引用，删除语义不实现）。

| Method/Path | 权限 | 当前语义 |
| --- | --- | --- |
| `PATCH /api/executions/media/:medium_id` | `app:executions:media:update` | 部分更新 name/description/region/network_zone/capabilities/allowed_command_ids/max_risk_level；medium_type/environment 不可变；空变更不审计 |
| `POST /api/executions/media/:medium_id/enable` | `app:executions:media:update` | 启用；幂等 |
| `POST /api/executions/media/:medium_id/disable` | `app:executions:media:update` | 禁用，审计 `disable`；禁用立即生效于 lease 匹配；幂等重复不重复审计 |

### 3.x 用户侧 Agent 管理（2026-12-05 落地）

| Method/Path | 权限 | 当前语义 |
| --- | --- | --- |
| `GET /api/executions/agents` | `app:executions:agents:manage` | 分页列表，medium_id/status/keyword 过滤；不含 token_hash/public_key |
| `GET /api/executions/agents/:agent_id` | `app:executions:agents:manage` | 代理详情 |
| `POST /api/executions/agents/:agent_id/disable` | `app:executions:agents:manage` | 禁用：立即生效于 lease 资格（CanLease 要求 disabled=false）；进行中租约不强制中断，由 TTL 与生命周期 worker 兜底；审计 `agent_disabled` |
| `POST /api/executions/agents/:agent_id/enable` | `app:executions:agents:manage` | 重新启用，审计 `agent_enabled` |

路由共存说明：用户侧 `/executions/agents` 与 agent 面 `/register`/`heartbeat` 等静态段在同一 gin 树共存（gin 1.10 静态优先），enable/disable 用显式静态段避免通配符冲突。

创建请求：

```json
{
  "medium_id": "med-prod-jumpbox-01",
  "name": "生产跳板机 01",
  "medium_type": "jumpbox",
  "environment": "prod",
  "region": "cn-north-4",
  "network_zone": "prod-vpc-a",
  "capabilities": ["linux.command.readonly"],
  "allowed_command_ids": ["cmd_linux_disk_usage"],
  "max_risk_level": "high",
  "enabled": true,
  "description": "生产网络域只读诊断介体"
}
```

### 3.2 Command Spec

**查询（只读）**：

| Method/Path | 权限 |
| --- | --- |
| `GET /api/executions/command-specs` | `app:executions:command_specs:read` |
| `GET /api/executions/command-specs/:command_spec_id` | `app:executions:command_specs:read` |

**管理面（批次 L5b 落地）**：

| Method/Path | 权限 | 语义 |
| --- | --- | --- |
| `POST /api/executions/command-specs` | `app:executions:command_specs:create` | 创建规格；**`enabled` 强制为 false**（即使请求显式传 true 也忽略——启用必须是独立的显式动作）；审计 `create` 含模板全文 |
| `PATCH /api/executions/command-specs/:command_spec_id` | `app:executions:command_specs:update` | 部分更新（nil 字段不改动）：name/description/action_type/medium_types/risk_level/command_template/argument_schema/timeout_seconds/allowed_exit_codes/output_redaction/required_caps；`command_spec_id` 不可变；`enabled` 不经此路径变更；空变更不审计 |
| `POST /api/executions/command-specs/:command_spec_id/enable` | `app:executions:command_specs:update` | 启用；幂等重复不重复审计 |
| `POST /api/executions/command-specs/:command_spec_id/disable` | `app:executions:command_specs:delete` | 禁用；幂等；立即生效于新任务创建与 Runbook 展开（`loadEnabledCommandSpec` fail-closed），进行中/已物化任务不受影响（步骤已快照模板与参数） |

权限种子自 migration 0022 即存在（`create/update/delete` 三码 + `read`）且**仅绑定 admin 角色**——脚本库管理是平台安全边界本身（模板即特权），不授予 operator/viewer。无物理删除：规格被历史任务与 Runbook 模板引用，删除会破坏归档可读性，disable 即删除语义（与 migration 0022 种子描述"Disable controlled command specifications"一致，登记为非目标）。

**创建/更新校验（authoring-time fail-fast）**：

- `command_spec_id`：可选显式提供，字符集 `^[a-z][a-z0-9_]{2,63}$`；缺省服务端生成 `cmd_<8位hex>`；冲突返回 `ALREADY_EXISTS`。
- `name` 必填 1-128 字符；`description` 可选 ≤512 字符。
- `medium_types` 必填非空，闭集子集：`jumpbox/target_host/kubernetes_pod/cloud_run_command/database_readonly`。
- `risk_level` 必填，闭集 `low/medium/high/critical`——规格风险是任务风险推导的下限基底（§5/execution-contract §3.3），缺失或非法拒绝。
- `action_type` 可选，闭集 `diagnose/remediate`，缺省 `diagnose`；当前为分类元数据，不参与执行行为分派。
- `command_template` 必填 1-4096 字符；**全部 `{placeholder}` 引用必须在 `argument_schema.properties` 中声明**（静态校验——否则运行时必因 unresolved placeholder 失败，authoring 期即拒绝）；模板文本本身禁止 shell 元字符 `;&|$`、反引号、重定向符（与渲染期同一闭集，占位符引用不计入——参数值在运行期独立受 `ValidateCommandArguments`/`BuildCommandArgv` 同一闸门）。
- `argument_schema` 必填字段但可为 `{}`（无参数命令）；非空时必须是 object schema（`type` 缺省或 `"object"`），`properties` 每个值必须是 object；`required` 中引用的键必须存在于 `properties`。
- `timeout_seconds` 必填，1-86400。
- `allowed_exit_codes` 可选，元素整数 0-255；空数组语义=仅 0 成功（与既有退出码判定一致）。
- `output_redaction` 可选 object；`patterns` 元素必须是可编译正则（authoring 期编译校验——坏正则不得流入运行期脱敏链）。
- `required_caps` 可选，元素非空字符串 ≤64 字符（介体能力匹配键）。

**快照语义（如实登记）**：步骤在任务创建/Runbook 展开时物化 `command_template/arguments/output_redaction` 快照——规格的后续更新**不回溯**已物化任务，只影响新任务。禁用同理不影响在途任务。这是审计可读性的根基：历史任务的执行文本永远以其物化快照为准。

种子规格：cmd_linux_disk_usage、cmd_linux_memory_snapshot、cmd_linux_cpu_snapshot。

### 3.3 用户侧日志查询

`GET /api/executions/tasks/:task_id/logs?step_id=<step_id>`，权限 `app:executions:read`，step_id 必填。返回脱敏后的日志条目，不是实时 WebSocket/SSE 流。

## 4. Agent 注册与鉴权

### 4.1 静态注册令牌

`POST /api/executions/agents/register` 是 Public 路由，不使用用户 Bearer。调用方通过以下任一方式提供静态注册令牌：

- `X-Register-Token: <token>`
- `Authorization: Bearer <token>`

令牌来自 `execution.agent_register_token`：

- dev/test 可使用开发默认值。
- prod 必须显式配置，配置校验要求长度、字符多样性和熵。
- 当前令牌可复用，不是短期一次性令牌，使用后不会失效。
- 空值或不匹配返回 PERMISSION_DENIED。

### 4.2 注册请求与 Agent Token

```json
{
  "agent_id": "agent-prod-jumpbox-01",
  "medium_id": "med-prod-jumpbox-01",
  "public_key": "base64-public-key",
  "version": "0.1.0",
  "capabilities": ["linux.command.readonly"]
}
```

agent_id 可省略由服务端生成，Medium 必须存在且 enabled。注册成功返回 agent_id、medium_id、status=registered 和随机 `agt_` Agent Token。数据库只保存 token SHA-256 hash，明文只在注册响应返回一次。

后续 heartbeat/lease/log/result 使用 `Authorization: Bearer <agent_token>`。当前没有 mTLS 或 public_key 签名验证，public_key 仅持久化，不参与鉴权。

### 4.3 心跳

`POST /api/executions/agents/:agent_id/heartbeat`，Agent Token 鉴权：

```json
{
  "status": "online",
  "running_tasks": 0,
  "free_slots": 2,
  "version": "0.1.0",
  "observed_at": 1710000000
}
```

心跳更新状态、running_tasks/free_slots/version/last_heartbeat，并把 Medium health_status 置 online。observed_at 当前不作为服务端心跳时间来源。FreeSlots 会保存并在 lease 时递减，但不是完整并发调度器。

## 4.4 Agent Token 生命周期（批次 10 落地，2026-12-10）

**token 不再是永久凭证**。`exec_agent_token` 表是鉴权唯一事实源；`exec_agent.token_hash` 列保留作回滚安全网但不再被消费。

### 生命周期语义

- 新签发 token 硬有效期 **30 天**（`expires_at`，注册与轮换同语义）。
- 验证规则：`status != revoked` 且 `now < expires_at` 且（`grace_expires_at` 为空或 `now < grace_expires_at`）。
- 状态机：`active → superseded`（被轮换，进入宽限）/ `active|superseded → revoked`（显式吊销或轮换链清理），无复活路径。

### 心跳内主动轮换

- 触发条件二选一：硬到期进入轮换窗口（**7 天**），或当前凭证已 `superseded`（宽限内仍用旧凭证=上轮投递失败，必须重新铸币——服务端只存 SHA-256 哈希，**明文无法重发**）。
- 轮换动作：铸新 token（30 天）→ 当前凭证转 `superseded`+**72h 宽限**（覆盖在途调用与 agent 持久化窗口）→ 同 agent 其余 active token 以 `rotation_cleanup` 吊销（轮换链单线化）。
- **铸币节流 1h**：同 agent 存在 1h 内签发的其他 active token 时跳过铸币——病态不切换的 agent 最多每小时一次重投递尝试，宽限用尽后锁定，走人工重注册（与既有恢复语义一致）。
- 心跳响应下发 `rotated_token`+`token_expires_at`；明文仅此响应出现一次，不落任何日志/审计。
- agent 侧语义：**先持久化（同目录临时文件+rename 原子写，0600）再切换内存**；持久化失败则不切换（旧凭证宽限内仍可用，等服务端重投递）。轮换失败不阻断心跳保活。

### 管理面

- `GET /api/executions/agents/:agent_id/tokens`——清单视图（status/expiry/grace/replaced_by/revoke 材料；**永不输出 hash 或明文**），权限 `app:executions:agents:manage`。
- `POST /api/executions/agents/:agent_id/tokens/:token_ref_id/revoke`——显式吊销（入侵响应/运维纠错）；**幂等**（重复吊销返回成功，不覆盖原始 reason）；响应含 `remaining_active` 供运维判断锁定风险。审计动作 `token_revoke`（轮换为 `token_rotate`）。

### 升级与边界（如实登记）

- **迁移回填**：升级前注册的 agent token 迁移为 active 且自迁移时刻起 30 天有效——**agent 二进制须在此窗口内升级**以获得轮换拾取能力，否则 token 到期后需人工删除 token 文件重注册。
- 锁定恢复路径不变：删除 token 文件重新注册。
- 过期/吊销 token 行保留作审计痕迹，无自动清理 job（行体积小，登记为后续候选）。
- W2c 评估结论维持：mTLS 仍暂缓——本批次是评估推荐的便宜缓解路径（TTL+轮换+吊销），非完整双向身份验证。

## 5. 创建 Agent 任务

`POST /api/executions/tasks`，用户权限 `app:executions:create`。当前使用顶层 execution_mode、medium_id、command_spec_id、arguments：

```json
{
  "name": "检查 payment 主机磁盘",
  "source_type": "manual",
  "operation_type": "command",
  "target_type": "host",
  "target_id": "host-prod-01",
  "target_name": "host-prod-01",
  "environment": "prod",
  "execution_mode": "agent",
  "medium_id": "med-prod-jumpbox-01",
  "command_spec_id": "cmd_linux_disk_usage",
  "arguments": { "mount_point": "/" },
  "risk_level": "high",
  "rollback_plan": { "description": "只读诊断命令，无需回滚" }
}
```

也兼容从 parameters 中读取 medium_id、command_spec_id、arguments。

创建要求：

- command_spec_id 必填；medium_id 可缺省——缺省时平台按规格/风险/在线 agent/空余槽位确定性自动选择（批次 N2，见 `ops/execution-contract.md` §5.1），无匹配 412 且带逐介体排除原因。
- Medium enabled，medium_type、allowed_command_ids、capabilities 满足 Spec。
- Spec enabled，arguments 满足 schema/pattern，命令可成功渲染。
- target_host、cloud_run_command、database_readonly 至少 high；prod 至少 medium；不得超过 Medium max_risk_level；override 只能提高。
- low 可直接 pending_execute/pending_dispatch，其余 pending_confirm。
- 生成单个 Agent Step，保存命令模板、参数、脱敏规则和 timeout。

直接创建的 Agent 单任务不经 Runbook 模板展开；execution_mode=agent + runbook_template_id 的 Runbook→Agent 展开为独立已落地能力（见 §1）。source_type=alert 的 Agent 任务告警时间线已闭环：创建时写 execution_created、首次 lease 写 execution_started、终态写 execution_finished（口径同 §1 状态表）。

## 6. 命令安全模型

允许的来源是数据库中已启用的 Command Spec。Runbook 步骤引用 Command Spec 并在创建时展开为 Agent 步骤已落地（0076 起；批次 13 起支持跨介体 DAG），展开产物与直接创建适用同一套安全校验。

安全校验：

- 参数 schema 与字符串 pattern。
- 参数和渲染结果禁止 shell 元字符 `;&|$`、反引号、重定向符。
- 模板必须无未解析占位符。
- 使用受控模板和参数生成 argv，不允许前端/AI 提交自由 shell 字符串。
- 退出码必须命中 allowed_exit_codes，未配置时仅 0 为成功。
- 日志由服务端按步骤和 Spec 双重脱敏，不能只信任 Agent。

这是一套参数化 argv 控制面，不代表仓库内已有真实执行沙箱、命令白名单进程或资源隔离实现。

**脚本库管理安全语义（批次 L5b）**：模板即特权——`rm -rf` 模板一旦存在，AI/用户只需填参数即可触发高危操作，因此 Command Spec 写操作权限边界就是平台安全边界本身。管理面三重控制：①独立权限码 `create/update/delete` 仅绑 admin（operator/viewer 不授予）；②创建默认 `enabled=false`，启用是独立显式动作；③全部写操作强审计且模板全文入 payload。开放用户自定义模板**不改变**"AI 只能填充参数、不能提交自由 shell"的既有保证——变化仅是"谁能定义模板"从迁移作者扩展到授权 admin。

## 7. 租约、日志与结果

### 7.1 领取任务

`POST /api/executions/agents/:agent_id/lease`，Agent Token 鉴权。

- 仅同 Medium、pending_execute、pending_dispatch 的 Agent 任务可领取。
- pending_confirm 返回空 data 对象，不得提前执行。
- 创建默认 300 秒 active lease，任务转 running/leased，步骤转 running。
- 每次租约只认领单个就绪 Agent Step；Runbook 多步任务在创建时已物化展开，步骤按依赖就绪后逐次认领（跨介体 DAG 见文末专节）。

响应：

```json
{
  "lease_id": "lease_xxx",
  "task_id": "task_xxx",
  "step_id": "step_xxx",
  "expires_at": 1710000300,
  "lease_ttl_seconds": 300,
  "command": {
    "argv": ["df", "-h", "/"],
    "timeout_seconds": 10,
    "working_dir": "",
    "env": {}
  }
}
```

`expires_at`（unix 秒）与 `lease_ttl_seconds` 于批次 J3 起下发，agent 据此安排续租节奏（见 §7.2）；旧版 agent 忽略新增字段不影响兼容。当前没有独立 redaction 响应字段；过期租约回收重派由生命周期 worker 承担（见文末"生命周期 worker"节，单实例默认启用）。

### 7.2 续租（批次 J3 落地）

`POST /api/executions/agents/:agent_id/tasks/:task_id/lease/renew`，Agent Token 鉴权：

```json
{
  "lease_id": "lease_xxx",
  "step_id": "step_xxx"
}
```

响应：`{"lease_id": "lease_xxx", "expires_at": 1710000600, "lease_ttl_seconds": 300}`。

语义：

- 续期口径 `new_expires_at = min(now + lease_ttl, created_at + lease_max_lifetime)`——从续租时刻起算而非在原 expires_at 上累加，防止提前续租膨胀生存期。
- **原子条件续期**：服务端以单条条件 UPDATE（`status='active' AND expires_at > now`）续期；租约已被回收/释放/过期时更新零行，返回 409 `FAILED_PRECONDITION`——**续租绝不能复活已被生命周期 worker 回收的租约**（否则已重派步骤会出现双 agent 持约执行，超出已登记的崩溃重复执行语义）。
- **对称竞态加固**：生命周期 worker 回收同样改为原子条件更新（`status='active' AND expires_at <= now`）——扫描快照后、回收落库前被 agent 续期的租约零行命中，跳过全部复位簿记，**回收绝不覆盖有效续期**。两个方向的条件守卫共同消除扫描-更新窗口的双侧状态覆盖。
- 绑定校验与日志/结果一致：lease 不属于该 agent 或不属于路径 task 返回 403 `PERMISSION_DENIED`；step_id 不匹配返回 400。
- **最大生存期上限**：`execution.lease_max_lifetime_seconds`（默认 86400=24h，<=0 取默认）自 lease `created_at` 起算；到达上限后不再可续（409，message 含 max lifetime），租约到期自然进入回收——防止心跳正常但命令卡死的 agent 无限持约挤占崩溃恢复语义。最后一次续期会把 expires_at 截断到上限点（部分续期）。
- 成功续租写审计 `lease_renewed`（resource_type=`execution`，payload 含 lease_id/step_id/agent_id/expires_at；频率对齐心跳审计既有口径）。
- 续租不推进任务/步骤状态、不回写告警时间线，纯粹是租约簿记。

**Agent 侧行为（参考实现 `internal/agentruntime`）**：

- 执行命令期间后台协程按 `min(lease_ttl/2, 30s)` 节奏续租（`expires_at`/`lease_ttl_seconds` 缺失的旧服务端回退 60s 固定间隔）。
- 续租返回确定性租约丢失（409 `FAILED_PRECONDITION`）→ **立即取消在途命令**（context kill）并尽力回报 failed——租约丢失意味着步骤可能已重派他 agent，继续执行只会扩大重复执行窗口；网络错误/5xx 等瞬时失败不 kill，下一 tick 重试。
- 命令结束后续租协程即停；续租本身不要求命令必须长于 TTL 才启用，统一路径无分支。

### 7.3 回传日志

`POST /api/executions/agents/:agent_id/tasks/:task_id/logs`，Agent Token 鉴权：

```json
{
  "lease_id": "lease_xxx",
  "step_id": "step_xxx",
  "stream": "stdout",
  "sequence": 12,
  "content": "Filesystem Size Used Avail Use% Mounted on\n...",
  "truncated": false,
  "observed_at": 1710000001
}
```

服务端校验 lease 属于该 Agent/任务、active 且未过期，步骤属于任务；随后执行步骤与 Spec 双重脱敏并保存。成功响应 `{ "accepted": true }`。

### 7.4 回传结果

`POST /api/executions/agents/:agent_id/tasks/:task_id/result`，Agent Token 鉴权：

```json
{
  "lease_id": "lease_xxx",
  "step_id": "step_xxx",
  "status": "success",
  "exit_code": 0,
  "result_summary": "根分区使用率 61%",
  "started_at": 1710000000,
  "finished_at": 1710000003
}
```

服务端校验退出码，更新步骤和任务 success/failed、exit_code/result_summary，并释放 lease。已终态任务重复请求返回当前详情，不再次执行。

## 8. 独立 Agent 二进制（2026-12-05 落地，v1）

`cmd/agent`（运行时 `internal/agentruntime`）在目标介体上运行：

```bash
agent --server http://api:8080 --medium-id med-prod-jumpbox-01       --register-token <静态注册令牌> --token-file /var/lib/aiops-agent/token.json
```

**生命周期**：token 文件存在则复用（跳过注册）→ 心跳循环（默认 15s，单槽负载）→ lease 轮询（默认 5s）→ 本地执行（期间后台续租，确定性租约丢失即 kill，见 §7.2）→ 流式回传日志 → 回报结果 → 继续轮询（顺序续约天然兼容多步编排）。

**执行模型**：

- `os/exec` 直接起进程，argv 不经 shell 二次解释（服务端渲染已禁元字符）。
- 超时 context kill（默认沿用 spec timeout）；stdout/stderr 按行聚合 ≥2KB 或行尾成块回传，单流 64KB 客户端截断（truncated 标记）。
- 工作目录白名单 `--allowed-workdirs`：lease 指定 working_dir 时必须命中其一，否则该租约直接以 failed 回报；空白名单只接受未指定目录（进程 cwd）。
- `--dry-run` 演练模式不真执行，回传模拟结果并写标注日志。

**安全底线（mTLS 降级登记）**：Bearer Agent Token；token 文件 0600（Windows 语义弱化，部署目标 Linux）；token 不写入日志。崩溃恢复：进程重启不恢复执行中命令，租约过期由服务端生命周期 worker 回收重派——**命令可能被重复执行**（经确认登记）；token 失效（401）v1 不自动重注册，需人工删除 token 文件。

**非目标（v1）**：mTLS/CA；并发多槽执行（v1 单槽串行）；执行中命令的持久化恢复。~~kubernetes_pod/database_readonly 类型的真实执行适配~~ 已于批次 11/12（2026-12-10）以平台直连 Adapter 落地（不经 agent 二进制，见文末专节）。上述项 2026-12-06 经 W2 评估决策**暂缓**，推理与重估触发条件见 docs/execution-agent-evolution-evaluation.md；~~跨介体 DAG 同批评估暂缓~~ **已于批次 13（2026-12-10）解除并落地**。cloud_run_command 已于批次 9（2026-12-10）解除暂缓落地华为云 COC 适配，见文末专节。

~~当前 Agent lease/result 不写 Alert execution_started/finished~~ **批次 J3 翻正（2026-12-14）**：lease 首次派发写 `execution_started`、result 终态落账写 `execution_finished`（dispatch_service.go，`source_type=alert` 守卫，附 agent_id/lease_id/exit_code），该登记滞后于批次 13 前已落地的实现；但 Agent 直连创建路径（§5）仍不写 `execution_created`——alert 来源 Agent 任务时间线缺首环，不能宣称完整闭环。

## 8. 调度与介体选择边界

早期规划的选择顺序为：用户确认页 medium_id → Recommendation/Runbook medium_selector → environment/region/network_zone/capabilities 自动匹配。

当前实现（2026-12-13 复核）：Runbook 步骤 `medium_selector`（migration 0076）在模板展开时自动匹配；单步 Agent 任务与巡检建议转执行在 medium_id 缺省时经批次 N2 `selectMediumForSpec` 自动选择（确定性排序：健康 online → 槽位多 → 创建早），无匹配返回 412 并携带逐介体排除原因，审计 `execution_medium/select` 记录候选/排除/命中明细。~~仍未落地：执行确认页的介体选择器与 environment/region/network_zone 维度的组合匹配。~~ **批次 J4 已落地**：维度组合匹配（environment/region/network_zone 通配语义+精确命中优先排序，见 execution-contract §5.1）覆盖自动选择/显式指定/Runbook selector 三路径；确认时介体覆盖 API+前端确认页选择器落地（execution-contract §5.3）。

## 9. 审计动作

| resource_type | 当前 action |
| --- | --- |
| `execution_medium` | `create` |
| `execution_agent` | `register` / `heartbeat` |
| `execution` | `create` / `confirm` / `reject`（按任务操作） |
| `execution` | `dispatch` / `agent_log` / `agent_result` / `lease_renewed`（批次 J3） |
| `execution` | `cloudrun_dispatch` / `cloudrun_result`（批次 9 平台直连提交与终态落账） |
| `execution_command_spec` | `create` / `update` / `enable` / `disable`（批次 L5b 脚本库管理面；payload 含模板全文与变更字段集） |

~~Medium update/disable/delete、Agent disable、Command Spec create/update/disable 没有当前管理路由~~ **批次 J3 复核翻正（2026-12-14）**：Medium PATCH update 与 enable/disable、Agent enable/disable/tokens 清单/revoke 管理路由均已落地并写审计（`medium_admin.go`/`agent_admin.go`）；**批次 L5b 起 Command Spec create/update/enable/disable 管理路由亦已落地**（见 §3.2），仍无路由的仅 Medium delete（登记为非目标：介体被任务引用）。权限种子不代表功能完成的口径对 Medium delete 继续适用。

审计记录 task/step/medium/agent/spec、风险、状态、退出码等业务摘要；禁止记录 SSH 私钥、密码、Token、原始 Authorization header 或完整敏感日志。

## 10. 前端边界

当前前端已落地（批次 3.4 / W2a 起）：

- `/executions`：任务列表、详情、CONFIRM 确认和同步执行；任务详情内嵌 TaskLogViewer 步骤日志查看器，SSE 实时流（终态排空后服务端主动关闭，可手动关闭实时流回退 REST 刷新）。
- `/executions/resources`：Medium 创建/部分更新/启停、Agent 列表/详情/禁用/启用/token 清单与吊销（批次 K4：弹窗展示状态/签发/过期/宽限/吊销信息，吊销二次确认携带锁定风险评估——唯一 active 凭证高危、remaining_active=0 吊销后显式警示，纯逻辑 `agentTokenLogic.ts` 有专项 Vitest）、Command Spec 只读三面板。
- `web/src/api/execution-resources.ts` 封装 Medium/Agent/Command Spec/任务日志 REST 与 SSE；`web/src/api/execution.ts` 负责任务查询、创建、confirm 与 execute。
- 任务创建入口在告警详情推荐处置、巡检建议转执行对话框和 AI 助手，`/executions` 主页不提供创建表单。

仍然没有：

- 模拟/Agent/Adapter 执行模式选择器和 Agent 参数表单。
- 自动匹配原因、介体健康与租约专门视图。
- 组件渲染级 Execution 前端 Vitest（纯逻辑已有 `executionTaskLogic.spec.ts`/`logEntryLogic.spec.ts`/`agentTokenLogic.spec.ts`，载荷级有 `web/src/api/execution.spec.ts`；组件渲染交互仍无覆盖）。

## 11. 验证覆盖

### 单元与 HTTP 测试

现有测试覆盖：

- 注册令牌为空、缺失、错误时拒绝。
- Agent Token 注册后 hash 鉴权和 online 心跳。
- argv 渲染、shell 元字符拒绝、输出脱敏。
- 核心任务风险、状态机、确认和模拟执行。

当前没有完整的 DispatchService 应用层测试组，租约/日志/结果主要依赖 fake Agent E2E。

### E2E 的实际范围

`e2e-execution-agent.ps1` 覆盖：

1. 创建 jumpbox Medium。
2. 使用静态注册令牌注册 fake Agent，获取 Agent Token。
3. 心跳 online。
4. 创建 manual high Agent 任务。
5. pending_confirm 时 lease 为空，CONFIRM 后成功 lease。
6. 追加一条 stdout，上报 success result。
7. 非法 mount_point 参数被拒绝。

已编码日志读取回环与服务端脱敏断言（9.5.8）、终态重复上报幂等（9.5.9）、审计六动作存在性与敏感缺席（9.5.11，批次 K3）；仍不调用 Command Spec 查询、不检查 argv 具体内容、不禁用 Medium/Agent、不运行真实命令，也不覆盖 Alert 时间线或 Runbook→Agent。

`e2e-execution-agent-permission.ps1` 覆盖错误注册令牌 PERMISSION_DENIED 与批次 K5 viewer 403 矩阵（viewer 仅 `app:executions:read`：Medium 创建/更新/禁用、Agent 管理面列表/enable/disable/tokens/revoke、执行创建全部 PERMISSION_DENIED；用户 JWT 在 agent 面心跳 UNAUTHENTICATED；admin 创建与 viewer 读任务双向正向对照）。更高权限粒度组合（如只有部分 media 权限的角色）仍无覆盖。

真实 Agent、自动选择、管理 UI、日志流、完整脱敏/幂等/禁用/时间线验收均需单独补实现或专项脚本。本轮仅静态复核，未执行任何测试或 E2E。

## Runbook→Agent 展开（v1，2026-12-05 落地）

**触发**：`POST /api/executions` 同时携带 `execution_mode=agent` 与 `runbook_template_id`；不带模板时仍走单步 `createAgentTask`（必须显式 medium_id+command_spec_id）。

**展开规则**：

- 仅 `action_type=command` 步骤可展开，其余类型显式失败（400）。
- 每步必须携带 `command_spec_id`；spec 必须存在且 enabled。
- 步骤参数 = `default_parameters` 合并用户 `parameters[step_id]`（对象层覆盖），按 spec `argument_schema` 校验，模板预渲染失败即拒绝。
- 创建时把 `command_template/arguments/output_redaction` 物化进 `exec_step` 快照，spec 后续更新不影响历史任务。
- 风险 = 模板/步骤/spec 三者最大值，再叠加介质与环境规则；用户只能提高不能降低。

**介体解析**：

- 步骤 `medium_selector` 非空：按 `medium_type` 精确 + `environment` 精确（指定时）+ `capabilities` 全覆盖匹配启用中介体；多命中时 online 健康优先、再按 `medium_id` 字典序（确定性）。
- selector 为空：回退任务级显式 `medium_id`；两者皆无显式失败。
- **同介体约束（批次 13 解除）**：v1 曾要求全部步骤命中同一 medium；批次 13（2026-12-10）起解除——逐步携带介体物化，跨介体 DAG 合法，语义见文末"跨介体 DAG 编排"专节。

**DAG 编排（批次 13 重写，原"顺序续约编排"语义已变更）**：

- 依赖门控：步骤按 `exec_step.depends_on`（物化步骤 ID 集）调度——全部依赖**满足**才解锁（`success`、`skipped`，或 `failed` 且声明 `continue_on_fail`，批次 L5d/L5e，见 execution-contract §3.5/§3.6）；legacy 无依赖声明的模板在展开时按 step_order 合成线性链（行为与批次 13 前等价）。
- 编排控制物化：模板步骤的 `continue_on_fail`/`condition` 与模板 `max_parallel` 在展开时物化进 `exec_step`/`exec_task`（快照语义）；条件在展开期再次复核语法与"仅引用传递祖先"规则，非法即 400 且不落库。
- 并行派发：依赖满足的同相位步骤可并行在途（多 agent/多介体/adapter worker 各自认领）；步骤级 `MarkRunningCAS`（pending→running 条件更新）是并行去重唯一命门。
- **fail-fast 门**：相位内任一**未容忍**的步骤失败即不再派发该相位新步骤（被 `continue_on_fail` 容忍的失败不触发门）；在途并行分支继续跑完（drain），全部在途落账且无新增可执行后才终态化——单步失败不再立即终态化任务。手动重试授权（`attempt>1` 的 pending 步骤）豁免该门（execution-contract §3.5）。
- 失败文案溯源相位内首个失败步骤（drain 收尾步骤可能并非失败源）。
- 任务级 `dispatch_status`/`execution_mode` 降级为展示/信息字段：调度权威在步骤介体+依赖图，不再作串行化令牌；混合模式任务标 `mixed`。
- 巡检建议回写（`source_type=inspection`）仅在任务终态触发。

~~**未闭环（如实登记）**：无续租（lease 过期即回收不延长）。~~ **批次 J3 已闭环**：续租 API + agent 侧执行期续租落地（§7.2），最大生存期上限防无限持约。

## 生命周期 worker（2026-12-05 落地）

- 开关 `execution.lifecycle_worker_enabled`；2026-12-17 起面向单实例部署默认 true，显式 `false` 关闭。当前无统一 worker leader election，多实例/水平扩展必须只保留一个后台 worker 实例；扫描间隔 `lifecycle_scan_interval_seconds`（默认 60）。
- **心跳超时 offline**：`agent_offline_after_seconds`（默认 180）无心跳的 online agent 转 offline，审计 `agent_offline`。
- **租约过期回收**：active 租约过期 → released；running 步骤回 pending（清 started_at）；任务 dispatch 回 pending 重新可调度；agent slots 尽力回收（floor 0）；审计 `lease_expired`。**命令可能被重复执行**（崩溃恢复语义，经确认登记）；终态任务/步骤只清理租约（cleanup_only）。
- Agent 掉线编排卡死由该 worker 兜底恢复，不再需要纯人工处理。

## cloud_run_command 平台直连（v1，批次 9，2026-12-10 落地）

### 执行模型

cloud_run_command 介体的任务不经执行代理租赁：目标 ECS 实例无平台 agent，
API 进程内置 cloudrun worker（`execution.cloudrun_worker_enabled`，单实例部署默认 true，
显式 false 关闭；多实例/水平扩展按 lifecycle 同一口径只保留一个后台 worker 实例；扫描间隔 `cloudrun_scan_interval_seconds` 默认 15s）
直接调用云厂商 API 完成执行。v1 **仅华为云 ECS（COC 云运维中心）**；aws_ssm/aliyun 等
保留枚举显式 unsupported。

- 介体绑定：`exec_medium.integration_account_id` 指向 huawei_cloud+ak_sk 的 integration 账号
  （批次 9 migration 0094），`region` 必填；创建时校验，改绑需重建介体（v1 登记）。
- 模式派生：介体类型 cloud_run_command 的任务创建时 `execution_mode=adapter`（domain
  `ExecutionModeForMedium`）；agent 租赁查询过滤 mode=agent，互不干扰。
- 任务目标：v1 单实例——`parameters.instance_id` 必填（ECS 实例 ID），缺失即步骤永久失败
  （fail-fast）；多实例 fan-out 为后续切片。
- 执行链：步骤 argv → shell 脚本（每元素 POSIX 单引号包裹，与 exec argv 语义等价，
  见下）→ COC `POST /v1/job/scripts` 创建/复用预注册脚本（名 deterministic：
  `aiops_<step_id sha256 前16hex>`，重提同名复用）→ `POST /v1/job/scripts/{uuid}`
  单批单实例执行（execute_user=root、timeout 钳制 5<t<1800、success_rate=100）→
  `GET /v1/job/script/orders/{execute_uuid}` 轮询工单 → 终态后取批次 1 实例结果回写。
- 凭据链：integration 账号凭据引用经 Vault 解密 AK/SK，与观测侧华为链同语义；
  AK/SK 只在 worker 内部流转，不进日志/响应/审计/步骤 output。

### 状态与编排语义

- **无 lease 行**：dispatch_status 恒 pending，"任务无 running 步骤"是防重提的负载不变量
  （替代 lease 语义）。崩溃窗口退化为重提——与 agent 租约过期重派同属已登记的
  **命令可能重复执行**崩溃恢复语义；submit 成功但落库崩溃还会遗留厂商侧孤儿执行。
- 终态映射：工单 FINISHED 且实例 FINISHED → 步骤成功（COC 实例级无退出码字段，
  FINISHED 即成功语义）；ABNORMAL/CANCELED/PAUSED → 步骤失败；实例执行日志截断 64KB
  写入 `output.vendor_execution.message`。
- 兜底超时：提交时刻起 `timeout*2+300s` 仍未终态判失败收敛（覆盖厂商工单悬挂与
  轮询 API 持续失败两类卡死）。
- 提交失败重试：凭据解析/API/脚本创建失败按步记账重试，3 次耗尽判步骤失败（fail-fast）；
  参数缺失/规格禁用等永久错误不重试直接判失败。
- 编排复用：步骤落账与任务终态推导复用批次 8 共享逻辑（相位感知剩余统计/rolled_back/
  rollback_failed 推导/finish hook/inspection 回写/alert 时间线）——回滚步骤同走此路径，
  回滚相位只调度 rollback 步骤。
- 步骤 output 簿记：`vendor_execution` 子对象（vendor/script_uuid/execute_uuid/instance_id/
  region/attempts/submitted_at/timeout_sec，终态合并 instance_status/execute_costs/message）。
- 增量日志不支持（COC 仅终态返回实例日志）；SSE 日志流对 adapter 任务恒空——已登记边界。

### 部署前提与边界（如实登记）

- 目标实例 **UniAgent 在线**；API 进程出网可达 `coc.{region}.myhuaweicloud.com`。
- COC 约束：脚本内容 ≤100KB、入参 ≤20、单次 ≤200 台、脚本名租户内唯一——deterministic
  命名+复用承载；脚本删除 API（`DELETE /v1/job/scripts/{uuid}`）存在但 v1 不主动清理
  （脚本按步骤哈希命名天然幂等，累积边界登记）。
- argv→shell 残余差异：agent 为内核 exec 无 shell，COC 经 shell 执行——命令不存在时
  退出码 127（shell 语义）；shell 元字符拒绝+单引号包裹后 glob/变量/空格展开均不可能。
- IAM 授权项：coc:document:create / coc:instance:executeDocument / coc:job:get。
- 华为侧执行审计（COC 控制台）与平台审计的一致性核验为运维手动项（W2d 警示登记）。
- 未经真实华为云实例实测——httptest 钉扎请求/响应语义，联调需真实环境验收。
- 单步创建自动介体选择（N2 selectMediumForSpec）要求 online agent 有空余槽位——
  cloudrun 介体无 agent 概念故永不命中；cloudrun 任务创建须显式 medium_id
  或经 runbook medium_selector 展开（selector 无 agent 依赖）。
- cloudrun 介体风险下限 high（§5 既有规则）——任务必走人工 CONFIRM 确认，
  确认后 dispatch 转 pending 被 worker 拾取。

## kubernetes_pod 平台直连 exec（v1，批次 11，2026-12-10 落地）

`kubernetes_pod` 介体经 `execution_mode=adapter` 由 API 进程内 kubeexec worker 直连集群
WebSocket exec 执行，不走 agent lease。与 cloud_run_command 同属 adapter 模式但执行
语义根本不同：**k8s exec 是同步流式协议**——无厂商工单可轮询，worker goroutine 持有
流期间 stdout/stderr 实时回传，流终态即步骤终态。

### 执行模型

- 目标定位：任务/步骤参数 `pod_name`（必填）、`namespace`（缺省回落 kubeconfig context
  默认 namespace，再缺省 `default`）、`container`（单容器 pod 可空）。
- 介体绑定 kubernetes provider 的 integration 账号（auth_type=kubeconfig，kubeconfig
  YAML 全文 Vault 加密存储）；复用批次 9 medium→账号绑定机制。
- argv 语义不经 shell：逐元素映射 `command` 查询参数（无 shell 引用转换层——
  与 cloudrun 的 argv→shell 脚本语义不同，更贴近 exec 原义）。
- 流式日志：信道 1/2 帧按行聚合（4KB 行长保护+truncated 标记）写入步骤日志，
  经 step+spec 双层脱敏（与 agent 路径同构）；`lease_id`/`agent_id` 恒空——
  adapter 路径无 lease 实体，如实空值而非伪造。
- 终态：信道 3 Status JSON——Success=exit 0；Failure 解析 `details.causes`
  的 `reason=ExitCode`。退出码非零=步骤失败，退出码经错误文案承载
  （共享落账语义：失败步骤不持久化 output）。
- 编排复用与 cloudrun 完全一致：顺序编排、fail-fast、批次 8 回滚相位兼容、
  终态推导共享 `settleStepResult`、finish hook/alert 时间线钩子链。

### 凭据与 RBAC 边界（如实登记）

- **kubeconfig 仅支持静态形态**：client-certificate-data/client-key-data、token、
  username/password。exec-plugin（aws-iam-authenticator 等）与 auth-provider
  （gcp/azure/oidc）**v1 不支持**——ParseKubeconfig fail-closed 拒绝。
  EKS/AKS/GKE 云托管集群的默认 kubeconfig 多为 exec-plugin 形态，需手工签发
  静态 ServiceAccount token 凭据。
- `pods/exec` create 是高危 RBAC 授权——建议专用 ServiceAccount 按 namespace
  收敛 RoleBinding，凭据粒度即爆炸半径。
- 多 context 取 current-context，不做合并猜谜。

### 故障语义（如实登记）

- **pod 重建/死亡=流中断=步骤失败**（k8s exec 无重连语义）；pod 瞬时性与
  执行上下文的耦合是 W2d 评估登记的固有边界。
- **断连不取消 pod 内命令**（k8s exec 无服务端取消语义）——步骤超时断流后
  命令可能仍在 pod 内运行，孤儿执行需运维知悉。
- API 崩溃/重启=执行 goroutine 蒸发：兜底扫描按 `timeout*2+300s` 预算把
  滞留 running 步骤判失败收敛；输出不可回收。
- 握手失败分类：401=凭据失效、403=RBAC 拒绝（状态码入错误文案供诊断）、
  404=pod 不存在。
- `execution.kubeexec_worker_enabled` 面向单实例部署默认启用；显式 false 关闭。多实例/水平扩展只应保留一个后台 worker 实例。
- **未经真实集群实测**——协议语义经 fake WebSocket server 测试钉扎，
  真实集群联调前需验证 v4.channel.k8s.io 协商细节（老集群可能仅支持
  SPDY 或低版本信道协议，登记为联调核验项）。

## database_readonly 平台直连只读 SQL（v1，批次 12，2026-12-10 落地）

### 执行模型

`database_readonly` 介体派生 `execution_mode=adapter`（批次 12 起）——平台 dbexec worker
直连目标数据库执行只读查询，目标侧无 agent、无 lease 行。与 kubeexec 同为同步流式模型：
worker 对选中步骤起 goroutine 持有专用数据库连接，结果集行级流式泵入步骤日志。
目标定位完全由凭据承载（host/database），任务无需 parameters 指定实例。

### 安全模型（与其余执行类型根本不同——W2d 评估的独立安全域）

1. **只读强制靠数据库原生 READ ONLY 事务**（`sql.TxOptions.ReadOnly`）——非关键词黑名单：
   postgres/mysql 内核级阻断一切写（含 data-modifying CTE、写函数、SELECT FOR UPDATE）。
   首词白名单（SELECT/WITH/EXPLAIN/TABLE/VALUES/SHOW/DESCRIBE）仅是 UX 层早期拒绝，
   不承担安全语义。多语句拒绝（驱动层 multiStatements 恒 false 纵深）。
2. **SQL 参数走驱动级绑定变量**：spec 模板 `{name}` 命名占位编译为位置参数
   （postgres `$1..$n` / mysql `?`），arguments 值永不字符串拼接进 SQL 文本——
   注入在构造上不可能，不依赖任何转义正确性。模板引用的每个占位必须有对应 argument，
   未引用的 argument 报错（模板漂移防护）。
3. **结果集即敏感数据**——三层类型感知脱敏（先于截断，顺序不可颠倒）：
   - 列类型驱动：bytea/blob/binary 等二进制类型永不输出原文，一律 `<binary N bytes>`；
     声明 text 但内容非合法 UTF-8 同处置（终端控制序列注入防护）；
   - 列名启发：命中 password/passwd/secret/token/api_key/private_key/credential 等
     词根的列整列掩码 `****`（NULL 除外）；
   - 内容模式：JWT/PEM 私钥头/AWS AK 形态命中即掩码（误伤方向保守）。
   叠加 step+spec OutputRedaction 双层（与 agent 路径同构的余量防护）。
4. **三层截断强制**：行数上限 500 + 单值 4KB + 总输出 256KB；截断事实在 summary 行
   与 vendor_execution.truncated 如实呈现，不隐藏。
5. **超时双层**：平台 ctx 超时 + 数据库层 backstop（postgres statement_timeout /
   mysql max_execution_time 会话级设置于专用连接）——即使平台侧失效数据库也中断悬挂查询。

### 结果行协议

行帧为结构化 JSON 行（stdout 流）：
`{"type":"columns","names":[...]}` 头行 → 每行 `{"type":"row","values":[...]}`
→ 收尾 `{"type":"summary","rows":N,"truncated":bool,"reason":"..."}`。

### 凭据与部署边界（如实登记）

- integration provider=postgresql/mysql，auth_type=ak_sk（复用为 username/password 语义，
  同 loki/ES 惯例）；材料 host/database 必填，port/sslmode 可选
  （postgres 默认 5432/prefer；mysql 默认 3306/preferred）。
- **平台强制是第二道防线**：DBA 配发只读角色账号仍是第一道纵深——pg `default_transaction_read_only`
  角色或 mysql 只读用户。凭据若配发的是读写账号，平台层仍能内核级阻断写，
  但最小权限原则要求账号层同步收敛。
- 已知引擎边界：mysql read-only 事务允许临时表写（会话级隔离，无跨会话泄露面）；
  postgres dollar-quoted 字符串字面量内的 `{name}` 会被误替换为位置参数
  （语义破损非注入——值永不进入文本；运维诊断 SQL 极少用 dollar-quoting）。
- 未经真实 postgres/mysql 实例联调——编译/脱敏/截断/编排全链单测钉扎，
  驱动胶水层（openDB/tx 编排）按官方 API 直译；首次生产使用前应在测试库联调验证。
- `execution.dbexec_worker_enabled` 面向单实例部署默认启用；显式 false 关闭。多实例/水平扩展只应保留一个后台 worker 实例。
- 崩溃恢复：API 崩溃即 goroutine 蒸发，数据库侧查询最坏活到会话超时自杀；
  平台侧兜底扫描按 timeout×2+300s 预算把滞留 running 步骤判失败（swept 标记）。

### 审计动作

- `dbexec_dispatch`：派单（host/database/dialect 定位，**不含用户名/密码**）。
- `dbexec_result`：终态。**read_only_violation 失败是最高审计价值信号**——
  说明有人尝试借只读通道执行写操作，步骤 error_message 以 `READ-ONLY ENFORCEMENT:` 前缀
  显著呈现，vendor_execution.error_kind 结构化记录。

## 跨介体 DAG 编排（v1，批次 13，2026-12-10 落地）

### 数据模型

- migration 0096：`exec_step.medium_id`（步骤级介体绑定，历史行回填继承任务介质）+
  `exec_step.depends_on`（JSONB 物化依赖步骤 ID 集，历史行按相位内 step_order 合成线性链——
  回滚步骤绝不依赖正向步骤，否则 fail-fast 未运行的正向步骤将永远阻塞回滚）。
- migration 0097：`runbook_step.depends_on`（JSONB int 数组）——模板层以 **step_order 序引用**
  声明依赖：模板 step_id 是服务端生成的 UUID，作者编写时无法引用；展开时重映射为物化步骤 ID。
- 模板写时校验：未知序/自引用/重复依赖/环全部拒绝；展开时对物化 ID 图二次 ValidateDAG 复核。

### 依赖语义

- 空 depends_on 按模板整体分两种：模板内无任何声明 → 展开时按 step_order 合成线性链
  （legacy 桥，现存模板行为零变化）；有声明时未声明步骤为根（并行入口）。
- 依赖满足 = 被依赖步骤 `success`，或 `skipped`（批次 L5e 排序约束语义），或 `failed` 且声明 `continue_on_fail`（批次 L5d）；
  未容忍的 failed/从未运行的依赖使下游永远不可执行（被阻断步骤保持 pending 如实呈现"未派发"——`skipped` 只用于条件跳过，
  不用于失败阻断）。
- `ExecutableSteps`（domain 纯函数）是全路径唯一调度门：agent lease 与三 adapter worker
  （cloudrun/kubeexec/dbexec）共享同一依赖门控+fail-fast 门+相位隔离语义；批次 L5e 起该门对带条件步骤自带求值
  （条件非 true 一律不可执行，fail-closed），批次 L5f 起经 `ExecutableStepsWithin` 按任务 `max_parallel` 截取。

### 调度架构（批次 13 并行化重写）

- **步骤驱动发现**：`FindTasksWithStepsOnMedium`（EXISTS 子查询）取代任务级 medium/mode/
  dispatch_status 三重过滤。跨介体与混合模式（`execution_mode=mixed`）任务的各分支
  按步骤介体归属被 agent lease 或对应 adapter worker 各自发现。
- **认领串行点**：lease 行先插，`MarkRunningCAS` 条件更新认领——竞争落败补偿释放 lease
  （叶子数据无残渣），消除"running 无 lease"不可追踪窗口。
- **任务级条纹互斥**（64 槽哈希）：settle 与认领簿记的 per-task 临界区——并行分支同时
  落账时终态推导基于一致快照、终态钩子（inspection 回写/finish hook/alert 时间线）exactly-once。
  单进程语义：多副本部署的跨进程竞态不在 v1 防护面（登记）。
- **drain 终态语义**：`PhaseTerminalState` 相位全景推导——在途并行分支全部落账且
  无新增可执行（依赖门+fail-fast 门双重封锁）后才终态化；终态成败=相位内有无失败/被阻断步骤。

### 回滚物化（批次 13 适配）

- 回滚顺序改逆拓扑推导（`ReverseTopoOrder`）——step_order 降序在依赖序倒置的一般 DAG 下
  不保证"先撤销依赖者"；成功集依赖闭包内逆拓扑即正确撤销序。
- 回滚步骤继承源正向步骤的介体（跨介体正确性命门——任务级介体仅是首步展示值）；
  v1 串行化链物化（每步依赖前一回滚步），并行回滚为后续候选。
- 逐步介体校验 spec 支持性（取代任务级介体校验）。

### 创建路径语义变更

- 风险推导：逐介体应用类型下限取最高（就高不就低）；任一介体 `max_risk_level` 上限拒绝即整体拒绝。
- 任务级 `medium_id` 保留但降级为首步展示/环境回退值；`execution_mode` 为步骤模式推导的
  展示值，混合模式标 `mixed`。调度均不消费两列。
- 单步创建路径同步物化步骤 medium_id（缺失则步骤对调度隐形——集成纪律）。

### 前端

- 执行详情步骤表：依赖列（物化 ID 翻译为 `#step_order` 可读引用）+介体列。
- Runbook 模板编辑器：步骤依赖输入（逗号分隔 step_order）；模板详情依赖列。

### 未闭环/边界（如实登记）

- ~~并行宽度无平台侧限流~~ **批次 L5f 已闭环**：Runbook 模板 `max_parallel`（0=不限）快照进任务，认领事务内以任务行
  `SELECT ... FOR UPDATE` 串行化后计数+CAS（`MarkRunningWithCap`，跨 agent/worker/进程原子），详见 execution-contract §3.7。
  未声明 `max_parallel` 的既有模板/任务行为不变（0=不限）。
- 跨进程**终态推导/落账簿记**竞态仍不防护（任务级条纹互斥是进程内的，单进程内部署假设）；多副本水平扩展需分布式锁演进（后续候选）。
  并发度上限的认领原子性已不依赖该假设（走 DB 行锁）。
- 模板依赖编辑为序号文本输入——图形化 DAG 编辑器仍为非目标。
- 回滚 v1 保持串行（保守正确性）；并行回滚不优先。

