# 阶段三：接上发版和关系（步骤 12～14）

> 回到[路线图](../ai-diagnosis-landing-roadmap.md)。
> 目的：让平台知道"谁在什么时候发了什么"，以及"谁和谁有关系"。这两样对每一层故障都有用，所以排在 MySQL 前面。

## 步骤 12：发版事件接入

**问题**：平台只有人工填写的变更单，没有自动的发版记录。变更单也不适合补录：完成时间在流转到终态时由系统写入，草稿又不会被 AI 当作证据。

**方案**：新增独立的"发版事件"。变更单管审批，发版事件只记录事实，两者用 `change_id` 可选关联。

**开始前**：公司用 CodeArts 发版（2026-12-26 确认）。12.1 可以直接开始。

**改哪里**：

- `internal/change/`：新增 `domain/release_event.go`，以及 application、persistence、HTTP 对应文件。不要塞进现有的 `service.go`（451 行）。
- 新迁移（示例编号 `0131`）；装配放 `cmd/api/wire_release_event.go`。`cmd/api/main.go` 已有 799 行，加装配前要先腾出行数，不能超过 800。
- 前端在"变更与发布"页增加"发版记录"页签，支持手工补录。

**数据表** `change_release_event`：

| 字段 | 说明 |
| --- | --- |
| `event_id` | 业务 ID，唯一 |
| `source_id`、`external_id` | 哪个发版系统、对方的流水号。两者联合唯一，用来防重复 |
| `application_id`、`service_name` | 应用 ID 可为空；服务名必填 |
| `environment` | 环境，必填 |
| `version`、`commit_id` | 版本和提交号 |
| `started_at`、`finished_at` | **发版的真实时间**，不是入库时间 |
| `status` | `running` / `success` / `failed` / `canceled` / `rolled_back` |
| `operator_name`、`change_url`、`change_id` | 操作人、发版系统链接、关联变更单 |
| `origin` | `pull` / `webhook` / `manual` |
| `created_at`、`updated_at` | Go 程序维护，不用数据库默认值 |

另建 `change_release_source` 存来源名称和令牌摘要。令牌只存 sha256，做法参考 `internal/alert/domain/webhook_secret.go`。

**接口**：

| 接口 | 用途 | 鉴权 |
| --- | --- | --- |
| `POST /api/changes/release-events/ingest/:source_id` | 发版系统推送 | `X-AIOPS-Webhook-Token`，挂 Public 路由组 |
| `POST /api/changes/release-events` | 手工补录 | `app:changes:write` |
| `GET /api/changes/release-events` | 按应用、服务、时间段查询 | `app:changes:read` |
| 来源管理的增删改查 | 创建来源、轮换令牌 | `app:changes:write` |

**规则**：

1. 同一 `source_id + external_id` 重复推送时更新同一条，不新增。
2. 状态只能前进：`running` 可变为终态；`success` 可变为 `rolled_back`。旧消息晚到时忽略。
3. `service_name` 能唯一对应到应用时自动填 `application_id`；对应不上就留空，**不要猜**。
4. 请求体限制大小；不接收代码内容、环境变量和密钥。
5. 创建来源、轮换令牌、手工补录都写审计。

**本步分三段做，每段单独提交**：

| 段 | 内容 | 依赖外部吗 |
| --- | --- | --- |
| 12.1 | 数据表、手工补录、查询、页面 | 不依赖，先做 |
| 12.2 | 从 CodeArts 流水线自动拉取 | 要先试通接口 |
| 12.3 | 推送接口（可选） | 只在不用 CodeArts 或拉取不可行时才做 |

### 12.2 从 CodeArts 自动拉取

你们用 CodeArts 发版，优先让平台**主动拉**，不用流水线推送。原因：

- 不用改任何流水线，也不会影响发版。
- 能查到历史记录，接入当天就有过去的发版数据。
- CodeArts 自带的"第三方接口调用"插件要求接口能被公网访问，并有有效证书。平台部署在内网时用不了，也不应该为此把平台暴露到公网。

**先验证接口**（人 + AI，写代码前必须做）。用只读账号调用两个接口，结果写进本节末尾：

| 接口（SDK：`codeartspipeline/v2`） | 用来做什么 |
| --- | --- |
| `ListPipelines` | 列出项目下的流水线，找到主线业务用的那条 |
| `ListPipelineRuns` | 查某条流水线的执行记录，可按开始时间过滤和分页 |

要确认六件事：

1. 现有 AK/SK 有没有流水线查询权限。没有就只申请 CodeArts Pipeline 只读。
2. CodeArts 的**项目 ID**（32 位）。它不是云账号里的区域项目 ID，两个不要混用。
3. 流水线所在区域。
4. 一条流水线里哪个阶段是真正的部署；构建和测试成功不代表已经发版。
5. `start_time`、`end_time` 的单位是秒还是毫秒。
6. 历史记录能查多久，每分钟能调用多少次。

如果公司是在 CodeArts **部署**服务里单独发版，不经过流水线，改用 `codeartsdeploy/v2` 的 `ListDeployTaskHistoryByDate`，按同样方法验证。它一次最多查 30 天。

**怎么改**：

1. 来源类型增加 `codearts_pipeline`，绑定一个已有的云账号，复用它的凭据和数据范围校验。不要另存一份 AK/SK。
2. 人工配置对应关系，不靠名字猜：

   | 配置项 | 说明 |
   | --- | --- |
   | CodeArts 项目 ID、区域 | |
   | 流水线 ID | 一条流水线一行 |
   | 对应的应用、服务名 | 从平台已有应用里选 |
   | 环境 | 测试和生产必须分开 |
   | 部署阶段名称 | 用这个阶段判断是否真的发了版 |

   没有配置的流水线不拉取。
3. 字段对应：

   | CodeArts | 发版事件 |
   | --- | --- |
   | `pipeline_run_id` | `external_id` |
   | 部署阶段的开始、结束时间；拿不到时用整条流水线的时间，并标明 | `started_at`、`finished_at` |
   | `executor_name` | `operator_name` |
   | `build_params.commit_id` | `commit_id` |
   | `build_params.tag`；没有时用分支加 `run_number` | `version` |
   | `detail_url` | `change_url` |

   不保存提交说明、代码仓地址和其他构建参数。
4. 状态对应：`COMPLETED` → `success`，`RUNNING`/`PAUSED`/`SUSPEND` → `running`，`FAILED` → `failed`，`CANCELED` → `canceled`（发版事件状态里要加上这一项），`IGNORED` 不入库。部署阶段没有执行的不入库。失败的发版也要保留，它可能已经改了一部分机器。
5. 后台每 5 分钟拉一次，默认关闭，由来源上的开关启用。多个实例同时运行时用租约保证只有一个在拉，参考 `alert_sync_lease_repository.go`。
6. 首次接入回补最近 7 天，以后每次往前多查 1 小时，避免漏掉执行时间较长的流水线。重复拉取由 `source_id + external_id` 去重。
7. 拉取失败时保留上次进度，页面显示最近成功时间和失败原因。AI 查询时，如果数据已超过 30 分钟没更新，要说明"发版数据可能不完整"，不能说"没有发版"。

**改哪里**：客户端放 `internal/observability/infrastructure/provider/huawei/`；`internal/change` 只定义端口，由装配层注入，不直接引用华为 SDK。

**接口实测结论**：待填。

### 12.3 推送接口（可选）

用其他发版系统时，在发布完成后执行：

```bash
curl -m 5 -X POST "$AIOPS_URL/api/changes/release-events/ingest/$SOURCE_ID"   -H "X-AIOPS-Webhook-Token: $AIOPS_RELEASE_TOKEN" -H "Content-Type: application/json"   -d '{"external_id":"build-1024","service_name":"order-service","environment":"prod",
       "version":"v2.3.1","commit_id":"abc123","status":"success",
       "started_at":"2026-12-23T22:10:00+08:00","finished_at":"2026-12-23T22:15:00+08:00"}' || true
```

令牌放在发版系统的密钥管理里。末尾的 `|| true` 保证推送失败不影响发版。

**不要做**：不让 AI 触发发版或回滚；不一次接多个发版系统；不把发版事件自动变成变更单。

**先写的测试**：重复推送、状态倒退、令牌错误、超大请求体、补录过去的时间、服务名对应不上应用、无权限；拉取侧再加：重复拉取、分页、只有构建没有部署的流水线、接口失败后重试、数据过期提示。迁移用真实 PostgreSQL 验证。

**文档**：把 `ops/change-contract.md` §7 从"规划"改为"已实现"；`ops/migration-contract.md`；验收清单。

**完成标准**：

- [ ] 主线业务最近一次发版已补录，时间是真实发版时间，不是录入时间。
- [ ] 主线业务的 CodeArts 流水线能自动拉到，最近 7 天的记录和控制台一致，重复拉取不产生两条。
- [ ] 只构建、没有部署的流水线不会被当成发版。
- [ ] 拉取中断时，AI 会说明数据可能不完整。

## 步骤 13：查变更不再只靠应用 ID

**问题**：`recent_changes_adapter.go` 只按告警的 `application_id` 精确查。告警没有关联应用时直接跳过。变更单上的 `resource_ids` 没有参与匹配。

**改哪里**：`internal/ai/application/change_evidence_port.go`、`recent_changes_collect.go`、`internal/ai/infrastructure/change/recent_changes_adapter.go`、`list_adapter.go`。

**怎么改**：

1. 查询条件扩展为：应用 ID、资源 ID、上下游应用 ID、时间窗口。
2. 按下面的顺序查，并给每条结果标注关联方式：

   | 关联方式 | 含义 | 回答里怎么说 |
   | --- | --- | --- |
   | `same_application` | 同一应用 | 可作为直接相关的变更 |
   | `same_resource` | 变更单写明了这个资源 | 可作为直接相关的变更 |
   | `dependency` | 该应用依赖故障资源 | "依赖它的 X 服务发过版" |
   | `time_only` | 只有时间接近 | 必须写"未确认是否相关" |

3. 数据来源同时包含变更单和发版事件。同一次发布两边都有时，按 `change_id` 合并。
4. 窗口默认为故障开始前 24 小时，可放宽到 72 小时。结束点是故障开始时间，之后的变更不算原因。
5. `time_only` 最多返回 10 条，只包含同环境的发版。
6. 查询失败时状态是 `error`；查到 0 条时才是"没有变更"。两者不能混淆。
7. `changes.list` 工具的结果也包含发版事件，考题 Q4 用它回答。

**权限**：现有契约规定变更只在告警所属应用范围内可见。放宽到上下游和 `time_only` 后，必须按用户的数据范围逐条过滤，看不到的不返回，也不提示"还有 N 条你看不到"。先改 `ops/ai-contract.md` §10.26 再改代码。

**先写的测试**：四种关联方式各一例；没有应用时仍能返回 `time_only`；无权限的变更被过滤；故障之后的变更不返回；查询失败不被说成没有变更。

**完成标准**：

- [ ] 告警没有关联应用时，仍能列出同环境前一晚的发版，并标注"未确认是否相关"。
- [ ] 考题 Q4 能答对。

## 步骤 14：补主从和应用依赖关系

**问题**：华为云接口返回了实例类型（`Single` / `Ha` / `Replica`）和关联实例，但 `mapRDSInstance` 没有保存，平台不知道 4 个从库属于同一主库。应用和数据库的依赖数据也很少。

### 14.1 主从关系（AI 做）

**改哪里**：

- `internal/observability/infrastructure/provider/huawei/resource_mapper.go` 的 `mapRDSInstance`。
- `internal/asset/domain/cloud_relation_rules.go` 的 `CloudRelationRules`。

**怎么改**：

1. 保存两个标签：`rds_instance_role`（`single` / `ha` / `replica`）和 `primary_instance_id`。
2. `primary_instance_id` 取 `related_instance` 中 `type=replica_of` 的 ID，表示"本实例是谁的只读实例"。
3. 增加一条规则：`primary_instance_id` 指向 `rds`，关系类型 `depends_on`，来源类型 `rds`。方向是从库 → 主库。
4. 主库不在资产里时不生成关系，沿用现有的未解析计数。
5. 只有 native 同步走这个接口。步骤 2 第 6 项若是 ces 模式，需先确认标签能否由 hybrid 或 native 补上。

这张规则表由拓扑查询和拓扑编织共用，两边的测试都要跑。

**先写的测试**：从库、主库、单机、主库缺失、一主多从；重复同步不产生重复关系。

### 14.2 应用依赖（人做）

只先做步骤 1 选定的主线业务。在"资产管理 → 拓扑"里登记：

- [ ] 发版服务对应的应用，以及它的日志/链路服务名。
- [ ] 该应用依赖主库，以及读流量走哪几个从库。
- [ ] 该应用使用的数据库账号。多个应用共用一个账号的，要标明"共用"。这一项目前**只有接口、没有页面**：`POST /api/assets/db-account-attributions`，字段见 `ops/cloud-observability-contract.md` 的数据库账号归属章节。可以让 AI 帮你生成调用命令。
- [ ] 核对平台给出的依赖候选，逐条确认或拒绝，不要批量确认。

**完成标准**：

- [ ] 在拓扑里从任一从库能看到主库，并能找到其他 3 个从库。
- [ ] 从主库或从库能找到那个发版的应用。
- [ ] 重新同步资产后，人工登记的关系还在。
