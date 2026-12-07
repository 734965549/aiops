# Knowledge 知识库契约

> 状态：批次 N4（2026-12-07）v1 落地。本文是知识库模块的对外稳定契约。

## 1. 定位与边界

知识库存放**人工撰写与策划**的运维知识（markdown 文档），供 AI 回答时按上下文检索注入，提升告警分析、巡检解读的一致性与准确性。

**v1 不做**（诚实边界）：

- 不做 pgvector/embedding 向量检索——检索为 PostgreSQL ILIKE 关键字匹配（标题/摘要/正文）。
- 不做完整 RAG 管线——AI 集成为"注入"路径：回答前按上下文关键字检索 top-N published 文档摘要注入 system prompt。
- 不自动从告警/复盘生成文档草稿（后续迭代）。
- 不做多人协同编辑、外部存储、附件。

## 2. 领域模型

### 2.1 Document

| 字段 | 说明 |
| --- | --- |
| document_id | 业务 ID（UUID），对外标识 |
| title | 标题，必填，≤255 字符 |
| summary | 摘要，≤1024 字符 |
| content_md | markdown 正文；发布时必填 |
| tags | 字符串数组，去重去空，单个 ≤64 字符 |
| entities | 关联实体数组 `{type, id}`；type ∈ `alert/service/application` |
| status | `draft/published/archived` |
| current_version | 当前版本号，创建为 1，每次内容更新 +1 |
| created_by/updated_by | 操作者 user_id |

### 2.2 状态机

```
draft --(publish)--> published --(archive)--> archived
published --(撤回)--> draft
archived --(恢复)--> draft
```

- 发布前置：`content_md` 非空，否则 412 FAILED_PRECONDITION。
- 非法迁移返回 412。

### 2.3 版本快照

每次创建/内容更新写入 `kb_document_version` 不可变快照（document_id+version 唯一），含标题/正文/tags/change_summary/操作者。历史版本不因后续更新改变。状态迁移不产生新版本。

## 3. HTTP API

统一前缀 `/api/knowledge`，统一响应结构 `code/message/trace_id/data`。

| 方法 | 路径 | 权限 | 说明 |
| --- | --- | --- | --- |
| GET | /documents | app:knowledge:read | 列表/检索：status/keyword/tag + 分页 |
| POST | /documents | app:knowledge:write | 创建（draft + v1 快照） |
| GET | /documents/:document_id | app:knowledge:read | 详情 |
| PUT | /documents/:document_id | app:knowledge:write | 更新内容（版本 +1 + 快照） |
| GET | /documents/:document_id/versions | app:knowledge:read | 版本历史（新到旧） |
| POST | /documents/:document_id/transition | app:knowledge:publish | 状态迁移 `{"target": "published"}` |

- 检索语义：`keyword` 对 title/summary/content_md 做 ILIKE 模糊匹配；`tag` 精确匹配单个标签；`status` 仅接受合法状态值。
- 权限种子：`0080_knowledge_base`（admin 默认绑定 read/write/publish）。
- 审计：create/update/publish/archive/draft 迁移写 `knowledge/*` 动作审计（resource_type=knowledge_document），经哈希链防篡改（批次 N3）。

## 4. AI 注入集成（N4d）

- 回答生成前，按告警/会话上下文关键字检索 **published** 文档 top-N（默认 3）注入 system prompt，预算裁剪遵循既有 promptBudget 机制。
- draft/archived 文档永不进入注入与检索注入路径。
- 注入使用记录扩展登记（见 ops/ai-contract.md `knowledge_used` 段落）。

## 5. 验证覆盖

- domain：状态机迁移表、实体校验、发布前置。
- application：创建含 v1 快照、更新版本递增且快照不可变、发布需正文、非法迁移 412、注入检索只含 published。
- HTTP：路由权限码绑定（read/write/publish 分离）。
- E2E：`scripts/e2e-knowledge.ps1`（CRUD/版本/迁移/权限/注入烟测）。

## 6. 迁移

`0080_knowledge_base`：`kb_document`/`kb_document_version` 两表 + 权限种子。无外键（应用层保证完整性惯例）；tags/entities 为 JSONB。
