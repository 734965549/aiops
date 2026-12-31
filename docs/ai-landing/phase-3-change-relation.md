# 阶段三：接上发版和关系（步骤 12～14）

> 回到[路线图](../ai-diagnosis-landing-roadmap.md)。
> 目的：让平台知道"谁在什么时候发了什么"，以及"谁和谁有关系"。这两样对每一层故障都有用，所以排在 MySQL 前面。

## 步骤 12：自动发现发版

**问题**：平台只有人工填写的变更单，不知道服务什么时候真的换了版本。

**以谁为准**：

| 来源 | 能证明什么 | 定位 |
| --- | --- | --- |
| **CCE 工作负载** | 集群里**实际**什么时候换了镜像、换成哪个版本 | **第一来源，必做** |
| CodeArts 流水线 | 谁触发的、对应哪次代码提交 | 补充信息，后做 |
| 手工补录 | 不在 CCE 上的服务 | 兜底 |

流水线成功不等于线上已经换版本；有人直接在 CCE 控制台改镜像，流水线里也看不到。所以判断"有没有发版"只看 CCE。

**本步分三段做，每段单独提交**：

| 段 | 内容 | 什么时候做 |
| --- | --- | --- |
| 12.1 | 打通 CCE 只读，确认真实集群能读到数据 | **现在最先做** |
| 12.2 | 发版事件表，从 CCE 自动生成，加查询、页面和手工补录 | 12.1 通过后 |
| 12.3 | 用 CodeArts 补上操作人和提交号 | 步骤 14、13 之后；最迟在二期开始前 |

### 12.1 打通 CCE 只读

**已有的代码**：读取 Pod、ReplicaSet 和事件的客户端（`cce_kube_client.go`、`cce_kube_workload_reads.go`），容器 IP 清单（`asset.pod_inventory_enabled`，默认关闭）。2026-12-27 已在真实集群验证能读，结论见本节末尾。

**这一步同时解决三件事**：步骤 12.2 的发版、步骤 14 的"IP 是哪个服务"、步骤 23 的容器事件。

**AI 做**：

1. 用平台里已有的华为云账号，对测试环境的一个 CCE 集群调用只读接口，分别读 `pods`、`replicasets`、`events`。不要让用户手工抓数据。
2. 能读到就继续；读不到时写清楚是地址、签名、网络还是权限问题。
3. 确认：`xk-order2` 和 `pv-upms` 的工作负载、镜像标签、最近几次 ReplicaSet 的创建时间，与 CCE 控制台一致。
4. 确认容器 IP 是不是独立 IP，还是共用节点 IP。这决定步骤 14 从数据库连接能不能直接找到服务。
5. 走现有接口网关不通时，改用只读的 kubeconfig。注意：现在只有执行模块支持 kubeconfig，读取这条路要另写代码。

**人做，只有缺权限时才需要**：CCE 的权限分两层，两层都要有。

- IAM：CCE 只读。
- 集群内：CCE 控制台"权限管理"里，给该用户授予**只读（view）**命名空间权限。这个角色看不到 Secret。

**完成标准**：

- [x] 至少一个测试集群能稳定读到 Pod 和 ReplicaSet。
- [ ] 结果和控制台一致：在 CCE 控制台核对 `xk-order2`、`pv-upms` 的当前镜像和更新时间（人做）。
- [x] 结论写在这里：

**2026-12-27 实测结论（203，平台内置华为云账号 `华为ces只读` AK/SK，CCE Kubernetes API 网关）**

- **网关路径已打通，kubeconfig 退路本次未触发**：`CheckPodsReadonly`、`pods`、`replicasets`、`events` 均可读取；平台 `asset.pod_inventory_enabled` 的 Pod IP 清单当前覆盖 10/10 个 CCE 集群（最近观测 2026-12-27 17:41–17:42，共约 7702 行版本记录）。
- **测试集群 `aurora-test-standard-master`**（`0659ce4c-a717-11ef-8a2d-0255ac1000ab`，`cn-south-1`，命名空间 `aurora-test1`）：Pod 127、ReplicaSet 774、Event 59（均为 Warning，含 `FailedToRetrieveImagePullSecret` 等）。
  - `xk-order2`（Deployment）：当前 Pod `xk-order2-64d76dbc9-jfkqx`（IP `10.0.12.76`，节点 `10.51.11.124`，Running，2026-12-27 14:17:47+08）；当前 ReplicaSet revision 264（创建 2026-12-27 14:17:47+08，镜像 `swr.cn-south-1.myhuaweicloud.com/codearts_test/xk-order2:1.0.7969`，desired=ready=1）；最近历史 revision 263/262/261/260/259（均 12-18 创建，镜像 `1.0.7922/1.0.7916/1.0.7915/1.0.7912/1.0.7910`）。
  - `pv-upms`（Deployment）：当前 Pod `pv-upms-6d854b6486-j4f8q`（IP `10.0.5.195`，节点 `10.51.11.78`，Running，2026-12-23 16:16:38+08）；当前 ReplicaSet revision 50（创建 2026-12-23 16:16:38+08，镜像 `swr.cn-south-1.myhuaweicloud.com/codearts_test/pv-upms:1.0.1382`，desired=ready=1）；最近历史 revision 49/48/47/46/45（镜像 `1.0.1380/1.0.1364/1.0.1361/1.0.1357/1.0.1340`）。
- **生产集群 `aurora-prod-cce-master`**（`bc713165-9d51-11ee-b971-0255ac1000ab`，命名空间 `aurora-prod`）：Pod 409、ReplicaSet 900、Event 0（接口可读）。`xk-order2` 当前 ReplicaSet revision 703（创建 2026-12-25 09:49:44+08，镜像 `swr.cn-south-1.myhuaweicloud.com/codearts_prd/xk-order2-20261225094736:pass`，desired=ready=20，20 个 Running Pod）；`pv-upms` 当前 revision 249（创建 2026-12-22 20:04:05+08，镜像 `swr.cn-south-1.myhuaweicloud.com/codearts_prd/pv-upms-20261222200207:pass`，desired=ready=8，8 个 Running Pod）。
- **容器 IP 结论**：`xk-order2`/`pv-upms` 的 Pod 均为独立 Pod IP（`hostNetwork=false`，每个 Pod 独立地址，与节点 IP 不同）；`aurora-test1` 中 Pod IP 为 `10.0.x.x`、节点为 `10.51.11.x`；`aurora-prod` 中 Pod IP 与节点 IP 同属 `10.51.12–15` 网段但地址逐一不同。**这还不能证明数据库看到的就是 Pod IP**：访问集群外时可能被转换成节点 IP，取决于集群网络模式。要等步骤 14.2 查到真实会话后才能下结论。
- **稳定性与边界**：`aurora-test-standard-master` 与 `aurora-prod-cce-master` 读取稳定；`gz-dev-standard` 连续探测时 `ListPods` 出现一次 429（内部重试 4 次耗尽，`CheckPodsReadonly`/`replicasets`/`events` 仍成功），12.2 周期采集需复用同一次读取并错峰。以上镜像标签与 ReplicaSet 创建时间直接来自 CCE Kubernetes API（与控制台同源），建议在 CCE 控制台抽检确认。读取端 kubeconfig 退路本次不需要、仍未实现（当前仅执行模块支持 kubeconfig 账号）。

### 12.2 从 CCE 自动生成发版事件

**数据表** `change_release_event`：

| 字段 | 说明 |
| --- | --- |
| `event_id` | 业务 ID，唯一 |
| `source_id`、`external_id` | 来源和对方的编号，联合唯一，用来防重复。CCE 用"集群 + 命名空间 + 工作负载 + 修订号" |
| `application_id`、`service_name` | 应用 ID 可为空；服务名取工作负载名 |
| `environment`、`cluster_id`、`namespace`、`workload_kind`、`workload_name` | 在哪里发的 |
| `images_before`、`images_after` | 换之前和之后的镜像标签 |
| `kind` | `release` 换了镜像 / `rollback` 回到旧版本 / `restart` 镜像没变只是重启 / `config` 只改了配置 |
| `started_at`、`finished_at` | **真实时间**，不是入库时间。完成时间取新副本全部就绪，拿不到就留空 |
| `status` | `running` / `success` / `failed` / `canceled` |
| `operator_name`、`commit_id`、`change_url`、`change_id` | 由 CodeArts 或变更单补充，可为空 |
| `origin` | `cce` / `codearts` / `webhook` / `manual` |
| `created_at`、`updated_at` | Go 程序维护，不用数据库默认值 |

**怎么判断发版**：

1. Deployment 换镜像时，CCE 会新建一个 ReplicaSet。比较新旧 ReplicaSet 的镜像，就知道从哪个版本换到哪个版本，时间取新 ReplicaSet 的创建时间。
2. **接入当天就有历史**：旧的 ReplicaSet 默认保留最近 10 个，首次接入时直接用它们回补，不用从零开始攒。
3. 回滚会重新启用旧的 ReplicaSet，创建时间是老的。所以要定期保存"当前生效的是哪个"，发现切换时按切换时间记为 `rollback`。
4. 镜像没变但生成了新 ReplicaSet：多半是重启或改了环境变量，记为 `restart` 或 `config`，不能说成发了新版本。
5. 使用固定标签（如 `latest`）时标签不变，要比较容器实际运行的镜像摘要。
6. 扩缩容不算发版。
7. StatefulSet 和 DaemonSet 没有 ReplicaSet，靠每轮保存的镜像对比来发现，没有历史可回补。

**采集**：

1. 每 2 分钟读一次，与容器 IP 清单共用同一次读取，不重复请求。默认关闭，只在一个实例开启，用租约防止重复，参考 `alert_sync_lease_repository.go`。
2. 失败时保留上次结果，页面显示最近成功时间。数据超过 10 分钟没更新时，AI 要说"发版数据可能不完整"，不能说"没有发版"。
3. 工作负载自动登记为服务，来源标为 CCE 观测。它是真实运行的对象，不需要模型判断，也不需要人确认。这一步也解决了步骤 14 里"服务没登记"的问题。
4. 只读 Pod、ReplicaSet、Deployment、StatefulSet、DaemonSet 的名称、镜像、状态和时间。不读 Secret，不保存环境变量。

**改哪里**：发版事件放 `internal/change/`，新增独立文件，不要塞进 `service.go`（451 行）；`internal/change` 只定义端口，由装配层注入 CCE 读取。装配放 `cmd/api/wire_release_event.go`，`cmd/api/main.go` 已有 799 行，不能超过 800。迁移编号以实际最新加一为准。

**接口**：

| 接口 | 用途 | 鉴权 |
| --- | --- | --- |
| `GET /api/changes/release-events` | 按服务、环境、时间段查询 | `app:changes:read`，按数据范围过滤 |
| `POST /api/changes/release-events` | 手工补录，用于不在 CCE 上的服务 | `app:changes:write`，写审计 |

前端在"变更与发布"页增加"发版记录"页签。

**不要做**：不让 AI 触发发版或回滚；不把发版事件自动变成变更单；不依赖流水线判断是否已发版。

**先写的测试**：换镜像、回滚、重启、只改配置、扩缩容、固定标签、StatefulSet；重复采集不产生两条；首次回补；读取失败和数据过期提示；手工补录过去的时间；无权限。迁移用真实 PostgreSQL 验证。

**文档**：`ops/change-contract.md` §7、`ops/migration-contract.md`、`ops/cloud-observability-contract.md`、验收清单。

**完成标准**：

- [x] 测试环境发一次版，5 分钟内平台自动出现记录，时间和新旧版本正确，**没有人工录入**。
- [ ] 回滚一次能识别为回滚；单纯重启不会被说成发版。
- [ ] 抽查 10 个服务的最近一次发版，和 CCE 控制台一致。

**2026-12-31 实测结论（203，提交 `0be2188`；此前工作区镜像 `eb2d694-step122` → `eb2d694-step122-fix1`；migration 0131；203 repo clean、`/readyz` ready 且 0131/0131；开启 `AIOPS_CHANGE__RELEASE_EVENTS_ENABLED=true`）**

- **自动采集与回补生效**：worker 启动后首轮 10 集群中 9 个成功、1 个（`0659ce4c-a717-11ef-8a2d-0255ac1000ab`）读快照遇 429 重试耗尽；下一周期 10/10 成功。首次接入按保留的 ReplicaSet 自动回补历史（共 8058 条，全部 `kind=release/status=success`、`origin=cce`；10 个集群、473 个服务名）。此后 2 分钟一轮；采集期间测试环境实际发生的发版被自动发现：`virtual-power-prod/vpp-base-backend` 1.0.318→1.0.319（RS 创建 12:15:37）、`vpp-forecast-backend` 1.0.316→1.0.317（12:15:50）在 12:16:28 落库；`lynxai` 命名空间 `im/iam/audit/cicd/edgehub` 等 12:19:58–12:20:29 的发版在随后周期落入，均无人工录入、时间与新/旧镜像来自 CCE ReplicaSet。
- **共享读取与限流**：发版采集与 Pod IP 清单共用同一 CCE 集群快照缓存（TTL 90s + 并发 singleflight）；大集群 `0659ce41…` 在首轮/重启后重启周期仍偶发一次 429（重试 4 次耗尽后的普通失败，保留旧状态与旧事件，下一周期成功）；`last_success_at` 只在全目标成功时推进。
- **工作负载自动登记**：10 集群共 3082 个工作负载 upsert 为 `asset_resource`（`source=cce_observation`、`resource_type=service`、`verified=true`、`verification_source=cce_kube_api`、`trust_level=T3`），挂载于账号云应用 `cloud-acc-50843711-8bfe-a6b14dae8003`，标签含 `cluster_id/cluster_resource_id/namespace/workload_kind/workload_name`；重复周期只更新不新增（有单集群 20 个账号/资源幂等实测）。
- **接口与页面**：`GET /api/changes/release-events` 返回分页 + `last_success_at`/`stale`（实测 `stale=false`）；`POST` 手工补录过去时间 `2026-12-30T03:00:00+08:00` 返回 200（`origin=manual`、`source_id=manual`、操作人 `admin`），重复 `external_id` 返回 409 `ALREADY_EXISTS`，`audit_operation` 记录 `create_release_event`；测试补录行已清理。前端构建产物含“发版记录”页签（`ReleaseEventsTab.vue`），web 200。
- **真实 PostgreSQL 校验**：在 203 主机用 Linux 测试二进制对真实库运行仓储测试：`change_release_event` 幂等/状态只前进/过滤分页、`change_release_workload_state` upsert、`change_release_sync_lease` 租约/失败结果/错误截断、`asset_resource` CCE 部分唯一键 upsert 全部通过。
- **修复记录**：运行中发现滚动发布期间 Pod 摘要集合从 `{旧,新}` 收敛到 `{新}` 被旧判据误报为固定标签换版本（2 条同镜像 release 事件）；已改为仅“摘要集合整体替换且无交集”才判定（`digestsReplaced`），旧误报事件已清理，新增回归单测。
- **最终提交 `0be2188` 重启复核**：重启首轮 8/10（2 个集群读快照遇 429 重试耗尽，保留旧状态/旧事件），下一周期 10/10 成功且 `created=0/status_updated=0`（重启后幂等、无重复事件），`last_success_at` 推进、`last_error` 清空、`stale=false`；API `GET` 正常、无 token 返回 401。
- **待完成**：未在测试集群执行真实回滚/单纯重启专项验证（需先与控制台核对），以及 10 个服务最近发版与 CCE 控制台人工抽查；因此后两项完成标准保持未勾选。

### 12.3 用 CodeArts 补充操作人和提交号

12.2 已经知道"什么时候换成了哪个版本"。这一段补"谁发的、对应哪次提交"。不影响先找到发版，但它是[二期看代码差异](phase-8-code-diff.md)的前提，**可以晚做，不能不做**。

1. 用 `codeartspipeline/v2` 的 `ListPipelines` 和 `ListPipelineRuns` 只读查询，先只查"测试流水线"分组。
2. 权限在 CodeArts 项目的"设置 → 成员管理"里加，角色选"浏览者"，并确认对流水线只有查看。不在 IAM 里配置。
3. 和 CCE 发版事件对应：流水线产物的镜像标签与 `images_after` 一致时才合并。拿不到镜像标签时，要求服务名完全一致，并且流水线部署时间与 CCE 换版时间相差 10 分钟以内；命中多个就不合并。
4. 只补 `operator_name`、`commit_id`、`change_url`，不改 CCE 给出的时间和版本。流水线有记录而 CCE 没有变化时，不生成发版事件。
5. 不保存提交说明、代码仓地址和构建参数。

**2026-12-31 实现与待 live 说明**：已落地只读客户端 `codearts_pipeline_client.go`（`ListPipelines` + `ListPipelineRuns`，端点 `codearts.{region}.myhuaweicloud.com`）与补全器 `ReleaseEventCodeArtsEnricher`（镜像标签优先、服务名完全一致 + ≤10 分钟时间窗回退、命中多条不合并、只填空白字段、不新建发版事件、不保存提交说明/仓库地址/构建参数），配置 `change.release_events_codearts_*`/`codearts_project_id`/`codearts_region`/`codearts_group_path_id` 默认关闭；单测与 httptest 客户端测试通过（提交 `af5239e`）。**未做 live**：需人提供 CodeArts 项目 ID（及测试流水线分组 ID）并在项目「成员管理」给只读账号授予“浏览者”后，开启 `release_events_codearts_enabled=true` 验证。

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

- [ ] 告警没有关联应用时，仍能列出同环境前一晚的发版，并标注"未确认是否相关"。（逻辑由 `TestStep13NoApplicationStillReturnsTimeOnly` 等单测覆盖；203 现有自动发版事件 `environment` 均为空、带 `environment` 的存量告警 `first_seen_at` 过早，尚缺可现场取数的同环境样本，保持未勾选）
- [x] 考题 Q4 能答对。**2026-12-31 203 live（部署 `6137b9b`，glm5.3）**：问「2026-12-17 app-e2e 有没有发版」，回答正确给出变更单 `chg-08d78d0a` v2.0.0、完成时间 `2026-12-17 11:10:17`，并如实说明窗口内 `release_events` 为空、`release_stale=false`、`assets.get` 未检索到 app-e2e 资产；`changes.list` 观测含 `release_events`/`release_stale` 字段。实现要点：`recent_changes` 与 `changes.list` 双源（变更单 + 发版事件）、按 `change_id` 合并、四类 `association` 分级（`same_application`/`same_resource`/`dependency`/`time_only`）、默认 24h（上限 72h，右端点=首次发生时间）、`time_only` 最多 10 条且要求同环境非空、查询失败返回 error、按用户数据范围逐条静默过滤（`ChangeScopeAuthorizer`）；契约 §10.26/§10.12.1 先行更新。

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

### 14.2 自动织出"服务 → 数据库"（AI 做）

**原则**：服务连数据库，一定会在某个地方留下信息。平台自己去这些地方找，不让人逐条说，也不让人去查。

**三个地方，从最完整的开始**：

| 来源 | 怎么知道 | 优点 | 局限 |
| --- | --- | --- | --- |
| **A 数据库的当前连接** | 查一个实例上现在有哪些客户端 IP 连着，再用步骤 12.1 的容器 IP 清单找到服务 | 每个实例查一次，就能得到**所有**在用它的服务，不要求服务接入调用链 | 容器共用节点 IP 时只能定位到节点；停掉的服务看不到 |
| **B SigNoz 调用链** | 调用记录里有数据库类型和地址 | 能知道是哪个接口在访问 | 只覆盖接了调用链的服务 |
| **C 服务的连接配置** | 工作负载或配置中心里写的数据库地址 | 服务没流量时也能知道 | 可能含密码，涉及安全边界，先不做 |

A 和 B 任意一个能确认就连线；两个一致时可信度更高；两个冲突时不自动确认。MySQL、PostgreSQL、Redis 由平台按实例引擎判断，不用人区分。

**先验证**（AI 做，用平台已有的账号自己查，不要让用户去截图）：

1. A：对 `aurora-test-gaussdb-02_gz` 查当前连接。先用 DAS 的 `ListDbUsers` 取得 `db_user_id`，再用 `ListProcesses` 列出会话的客户端地址、账号和库名。两个都是只读接口，仅支持 MySQL。`ListDbUsers` 返回空，才需要在 DAS 登记数据库用户。不可用时，改用只读数据库账号查 `information_schema.processlist`，该账号需要 `PROCESS` 权限。
2. B：通过平台的 SigNoz 账号查 `xk-order2`、`pv-upms` 最近的数据库调用，看有没有地址、字段叫什么。
3. 看客户端 IP 是容器 IP、节点 IP 还是代理 IP。
4. 把结论写在这里。只有确实缺权限时，才列出需要人开通的具体权限。

**2026-12-31 先验证结论（203 只读探针，随步骤 14.2 提交 `171c283`）**

- **A（数据库当前连接）受阻**：`DAS ListDbUsers` 对 `aurora-test-gaussdb-02_gz`、`bi-prd-mysql`、`aurora-prd-mysql-rds01_gz-replica01` 均 `total=0`，`ListProcesses` 必填 `db_user_id` 无法调用；平台无登记的 MySQL 直连凭据（`asset_db_direct_credential` 空）。按手册先停在这里，A 采集器未写代码。
  - 需人二选一开通：① 在 DAS 控制台为测试 MySQL 实例登记数据库用户（需要实例数据库账号/口令）；② 提供带 `PROCESS` 权限的只读 MySQL 账号，经平台直连凭据登记后用 `information_schema.processlist` 查询。
- **B（SigNoz 调用链）可读且字段已实测**：近 2–6 小时 DB span（`db.system exists` 服务端过滤可用）100% 携带 `k8s.namespace.name` / `k8s.cluster.name` / `k8s.pod.name` / `deployment.environment`；`db.system` 出现 `mysql`/`redis`/`clickhouse`；服务包含 `pv-upms`、`xk-order2`、`xuntian-wos`、`pomp-data-collection` 等；`server.address` 全部为 IP 或短主机名（`net.peer.name`/`net.peer.ip` 当前数据未出现，回退列已保留）。
- **地址命中边界**：`pv-upms` 183 spans（mysql 164 + redis 19，namespace `aurora-prod`、cluster `aurora-prod-cce-master`）；`xk-order2` 54 spans；两者 MySQL span 的 `server.address` 为集群内 Service 地址（`10.51.0.x` / `172.16.x.x`）而非 RDS 私网 IP/内网域名/代理地址，按唯一性规则不匹配（不是映射漏配）；Redis span 地址可唯一命中 CMDB DCS 资源（`pv-upms -> aurora-prd-redis-dcs01_gz`，`10.51.0.7`）。
- **RDS 字段实测**：`ListInstances` 61 实例（Ha 25 / Replica 13 / Single 23），`related_instance` 含 `replica_of` 13、`replica` 13；每实例私网 IP 均为单值；`private_dns_names` 共 59 条；MySQL 代理 `ListRdSforMySqlProxy` 获取到代理地址（4 个不同地址在 2026-12-27 探针，2026-12-31 同步后 15 个实例带 `proxy_addresses`）。
- **运行效果（203 live）**：部署 `171c283` 后 16:06 轮次自动创建 trace 候选 `pv-upms -> aurora-prd-redis-dcs01_gz`（`source_type=trace_server_address`、`confidence=high`，证据 `ev-ffd9e794…`），随后每 15 分钟轮次累积证据；17:15:17 轮次（5 条证据、首尾间隔 68m50s > 1h）观测型自动确认 `confirmed=1, relations_created=1`，创建 `pv-upms -> aurora-prd-redis-dcs01_gz` 的 `origin=ai_auto`、`trust_level=T3` 关系（同时 8 条 `client_ip_exact_match` 候选在同部署 16:06 轮次被自动确认，共 9 条 ai_auto T3 关系）。

#### A 数据库当前连接

1. 每 10 分钟对每个 MySQL 实例查一次，从库也要查，读流量多半在从库。先只开测试环境。
2. **只取**客户端 IP、账号、库名。会话里的 SQL 正文在内存中直接丢弃，不保存、不写日志。IP 只在内存里用来匹配，不落库。
3. 客户端 IP → 容器 IP 清单 → 工作负载。按连接时刻匹配，因为容器 IP 会被重新分配。命中多个就跳过。
4. 是节点 IP 时只记到节点，交给来源 B 补充，不猜是节点上的哪个服务。
5. 同时得到"哪个服务用哪个数据库账号"，自动写入数据库账号归属候选，步骤 16 会用到。多个服务用同一账号时标为"共用"。
6. PostgreSQL 已有同类采集，复用它的匹配代码，不要另写一套。
7. 运维工具、备份、监控账号的连接单独归类，不当成业务依赖。

#### B 修好调用链扫描

平台已有这项扫描，但现在织不出来（2026-12-27 按源码核对，203 的实际开关未核对）：

| # | 断点 | 位置 | 改法 |
| --- | --- | --- | --- |
| 1 | 扫描默认关闭 | `asset.trace_scan_enabled`、`asset.service_binding_scan_enabled` | 修好后在一个实例开启 |
| 2 | **拿 SigNoz 账号去匹配华为云的数据库**，两个账号不同就永远匹配不到。已用临时测试复现；现有单测两边用了同一个账号，所以没发现 | `trace_scan.go`、`resolveTraceDependencyTarget` | SigNoz 账号上配置对应的云账号，只在其中匹配；没配置时，全部云账号里唯一命中才采用 |
| 3 | 每轮只取最新 200 条，且没有先筛选数据库调用 | `scanAccount`、SigNoz `QueryTraces` | 先筛数据库调用，再按"服务 + 地址"汇总 |
| 4 | 只认 `server.address` | `traceDependencyAttributeKeys` | 按实测补旧字段，如 `net.peer.name` |
| 5 | 服务要先登记，而自动登记要求两个不同模型都同意，203 只有一个可用 | `service_identity_automation.go` | 步骤 12.2 已从 CCE 自动登记服务，这里直接用 |
| 6 | 扫描发现的关系一直停在"待确认"，AI 排障读不到 | `AutoConfirmLowRiskPostgresCandidates` | 按下面的规则自动确认 |
| 7 | 连的是读写分离代理或内网域名时，地址不等于实例 IP | `resolveTraceDependencyTargetObserved` | 同步 RDS 时保存内网域名和代理地址，指向对应主库 |

#### 自动确认和过期

1. 同一条关系在至少 2 轮、间隔超过 1 小时都被观测到，且两端都唯一，自动确认为 T3，来源记为 `ai_auto`。可以查看依据，也可以撤销。
2. 人工拒绝过的不再自动确认。
3. 14 天没有再观测到，标为过期，不删除，排障时不当作当前关系。

**不要做**：不让模型凭服务名猜它用哪个库；不因名字相似就连线；地址、账号、密码和 SQL 不写进日志和提示词。

**先写的测试**：SigNoz 账号与华为云账号不同仍能连上（现在会失败）；容器 IP 被重新分配后不会连错；节点 IP 不猜服务；同一 IP 出现在两个云账号时跳过；A、B 一致和冲突各一例；SQL 正文不落库；单轮观测不自动确认；人工拒绝后不复活。

**文档**：`ops/cloud-observability-contract.md` §5.5.10～§5.5.13、`docs/adr-cmdb-trust-provenance.md`。

### 14.3 人只处理例外（人做）

平台给出覆盖率和待处理清单，例如：

> 测试环境 122 个服务：自动连上数据库 95 个，没有数据库连接 12 个，待处理 15 个（只定位到节点 9、地址对不上 4、命中多个 2）。

（数字是示意。）人只看"待处理"，并从自动确认的关系里抽查 10 条。

**2026-12-31 覆盖率与待处理清单（203 live）**

- 测试环境 `cce_observation` 工作负载（namespace 含 test）共 **1353** 个；B 通道自动确认关系 9 条：8 条 `client_ip_exact_match`（`ccetest-*` ECS → `aurora_test_postgresql_0001` RDS，T3 `ai_auto`）+ 1 条 `trace_server_address`（`pv-upms -> aurora-prd-redis-dcs01_gz` DCS，T3 `ai_auto`，17:15:17 轮次满足 5 轮观测且首尾间隔 >1h 自动确认）；另有 trace 候选在途：`pv-order-job -> 同一 DCS`（2 轮）与 `xk-order2 -> 同一 DCS`（1 轮）。覆盖率极低的原因是 **A 通道受阻**（DAS `ListDbUsers` 为空，需登记 DB 用户或提供带 `PROCESS` 权限的只读 MySQL 账号）与 **B 通道地址限制**（服务 MySQL span 的 `server.address` 为 K8s Service 地址，不是 RDS 私网 IP/内网域名/代理）。待处理清单：A 缺失导致所有 MySQL 实例的当前连接未知；B 中 `pv-upms`/`xk-order2`/`xuntian-wos` 等 MySQL 连接只能到 Service 地址（可核对 Service 后端或等 A）；其余服务无遥测或不在同环境。
- 抽查：8 条 `ccetest-* -> aurora_test_postgresql_0001` 均为 PostgreSQL 会话客户端 IP 精确匹配 ECS 私网 IP（证据 `postgres_activity`，T3）；`pv-upms -> aurora-prd-redis-dcs01_gz` 为 SigNoz trace DB span 的 `server.address` 命中 DCS 私网 IP（证据 `traces`，T3），来源经 span k8s 属性（namespace `aurora-prod` + cluster `aurora-prod-cce-master`）唯一锚定。当前自动关系总数不足 10 条，细则等 A 打通后补足抽查。

**完成标准**：

- [x] 不做任何人工登记，拓扑里能看到 `xk-order2`、`pv-upms` 各自连的数据库，或明确说明为什么连不上。（已明确说明：MySQL 连接地址为 K8s Service 地址 `10.51.0.x`/`172.16.x.x`，非 RDS 私网 IP/内网域名/代理；Redis 连接已自动发现 `pv-upms -> aurora-prd-redis-dcs01_gz`、`xk-order2 -> 同一 DCS` 候选）
- [ ] 能从 `aurora-test-gaussdb-02_gz` 反查出当前在用它的服务，和数据库当前连接一致。（A 通道阻塞：需 DAS 登记数据库用户或 `PROCESS` 只读账号）
- [ ] 抽查 10 条自动关系，10 条都对。有错就先修规则，不能靠人工删掉了事。（当前自动关系 9 条：8 条 `ccetest-*` + 1 条 `pv-upms -> aurora-prd-redis-dcs01_gz`，全部抽查一致；数量不足 10 条，待 A 通道补足）
- [x] 有从库的实例，从任一从库能看到主库和其他从库。（14.1 live：同步后 4 个从库标签 `primary_instance_id=4e5da500…in01`，从主库/从库根拓扑可见 4 条从库→主库 `depends_on`（cloud_sync T3）；根拓扑权威序修复 `02c6fa2` 让 cloud_sync 派生边不再被 ai_weave T0 遮蔽）
- [x] 重新同步资产后，关系还在。（2026-12-31 触发华为云资产同步 `sync-3a486108…` success：created=50/updated=1937，RDS 标签与从库→主库派生关系保持）
