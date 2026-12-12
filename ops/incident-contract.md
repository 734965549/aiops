# 事件管理契约

> 模块：`internal/incident`（批次 W3 落地）。事件（Incident）是告警、变更、执行任务、工单的顶层协同对象，承接告警升格、处置过程、复盘沉淀全生命周期。

## 1. 核心语义

- 事件状态机：`open -> mitigating -> resolved -> postmortem`
  - `open`：待处置（升格或手动创建后的初始状态）
  - `mitigating`：处置中
  - `resolved`：已解决（可因复发降级回 `mitigating`）
  - `postmortem`：已复盘（**终态**，一切字段与关联冻结）
- 合法流转：`open->mitigating`、`mitigating->resolved`、`mitigating->open`（降级退回）、`resolved->mitigating`（复发重开）、`resolved->postmortem`（仅经复盘发布端点）。
- `resolved->postmortem` 只能通过 `POST /api/incidents/{incident_id}/postmortem` 完成，通用 `transition` 端点拒绝该目标态。
- severity 枚举沿用告警口径：`p0/p1/p2/p3/info`。
- 复盘发布必须填写复盘结论（非空），否则 400。

## 2. 权限

| 权限码 | 用途 |
| --- | --- |
| `app:incidents:read` | 列表/详情/时间线/关联 |
| `app:incidents:write` | 创建/编辑/流转/根因/处置/关联管理/告警升格 |
| `app:incidents:postmortem` | 发布复盘/知识沉淀 |

迁移 `0082_incident_module` 种子三项权限并绑定 admin 角色。

## 3. 接口

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| GET | `/api/incidents` | 分页列表，支持 `status/severity/keyword/page/page_size` |
| POST | `/api/incidents` | 手动创建事件 |
| POST | `/api/incidents/escalate` | 告警升格：body `{alert_id, alert_name?, alert_severity?}`，自动创建 alert 关联 |
| GET | `/api/incidents/{incident_id}` | 详情（含 links + 合并时间线） |
| PUT | `/api/incidents/{incident_id}` | 编辑标题/摘要/级别/影响范围/负责人（postmortem 拒绝） |
| POST | `/api/incidents/{incident_id}/transition` | 状态流转，body `{status}` |
| POST | `/api/incidents/{incident_id}/root-cause` | 记录根因，body `{content}` |
| POST | `/api/incidents/{incident_id}/resolution` | 记录处置过程，body `{content}` |
| POST | `/api/incidents/{incident_id}/postmortem` | 发布复盘，body `{conclusion, action_items?}`，状态进入 postmortem |
| POST | `/api/incidents/{incident_id}/knowledge-draft` | 复盘后一键沉淀知识库草稿，返回 `{document_id}`，自动建立 knowledge 关联 |
| POST | `/api/incidents/{incident_id}/links` | 添加关联，body `{object_type, object_id}`；object_type ∈ `alert/change/execution/ticket/knowledge`；幂等（重复关联不报错） |
| DELETE | `/api/incidents/{incident_id}/links/{object_type}/{object_id}` | 解除关联 |

统一响应 `code/message/trace_id/data`；错误码沿用平台规范。批次 Y1 起哨兵错误经 application 翻译层映射：事件不存在 `NOT_FOUND`(404)、非法参数/级别/关联类型 `INVALID_ARGUMENT`(400)、非法状态流转 `FAILED_PRECONDITION`(412)；此前未翻译路径一律 500 的缺陷已修复。

## 4. 时间线聚合

详情接口的 `timeline` 字段合并以下来源并按时间升序：

| source | 内容 |
| --- | --- |
| `incident` | 事件自身动作（created/transition/root_cause/resolution/postmortem/link_added/link_removed/knowledge_draft） |
| `alert` | 所有关联告警的事件流水（firing/acknowledged/recovered 等，经 alert 上下文只读端口组装） |

每条目字段：`source/source_id/event_type/actor_name/message/created_at`。

## 5. 告警升格语义

- `POST /api/incidents/escalate` 创建事件并自动关联来源告警（`object_type=alert`）。
- 事件级别继承告警 severity；缺省 `p2`。
- 标题缺省为「告警升格：{alert_name}」。
- 前端告警详情操作区提供「升级为事件」入口（`AlertCollaborationActions`），创建成功跳转 `/incidents?incident_id=...`。

## 6. 复盘与知识沉淀

- 复盘发布后事件冻结：`update/transition/root-cause/resolution/links` 全部拒绝（400）。
- `knowledge-draft` 将标题/级别/影响范围/根因/处置过程/复盘结论/改进措施组装为 Markdown 提交知识库 `DocumentService.Create`（draft 状态），知识库审核发布流程不变。
- 草稿创建成功自动添加 `object_type=knowledge` 关联。

## 7. 数据模型

表 `incident` / `incident_event` / `incident_link`（迁移 0082）。对外只暴露业务 ID `incident_id`；`incident_event` 记录事件自身时间线，哈希链审计由 audit 模块独立覆盖（每次写操作一条 operation_audit）。
