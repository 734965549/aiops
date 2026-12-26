# Knowledge 知识库契约

> 状态：批次 N4（2026-12-07）v1 落地；批次 W8a（分类/有效性反馈/实体类型扩展）、W8b（RAG-lite 正文分片注入）、W8d（复盘草稿自动归类）已落地。本文是知识库模块的对外稳定契约。

## 1. 定位与边界

知识库存放**人工撰写与策划**的运维知识（markdown 文档），供 AI 回答时按上下文检索注入，提升告警分析、巡检解读的一致性与准确性。

**v1 不做**（诚实边界）：

- 不做 pgvector/embedding 向量检索——检索为 PostgreSQL ILIKE 关键字匹配（标题/摘要/正文）。
- 不做完整 RAG 管线——AI 集成为"注入"路径：回答前按上下文关键字检索 top-N published 文档摘要注入 system prompt。
- ~~不自动从告警/复盘生成文档草稿~~ 已由批次 W3c 落地（事件复盘发布自动生成 `[事件复盘]` 草稿）。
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
| entities | 关联实体数组 `{type, id}`；type ∈ `alert/service/application/incident/ticket`（W8a 扩展 incident/ticket） |
| category | 分类名（W8a）；空=未分类，非空必须引用已启用分类，引用 `kb_category.name` |
| useful_count / not_useful_count | 有效性反馈计数（W8a），原子累加 |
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
| POST | /documents/:document_id/feedback | app:knowledge:read | 有效性反馈 `{"useful": true|false}`（W8a） |
| GET | /categories | app:knowledge:read | 分类列表，`enabled_only=false` 含停用（W8a） |
| POST | /categories | app:knowledge:write | 创建分类 `{"name", "description", "sort_order"}`（W8a） |

- 检索语义：`keyword` 对 title/summary/content_md 做 ILIKE 模糊匹配；`tag` 精确匹配单个标签；`category` 精确匹配分类名（W8a）；`status` 仅接受合法状态值。

### 3.1 有效性反馈语义（W8a）

- 仅 `published` 文档接受反馈；draft/archived 返回 412 FAILED_PRECONDITION（反馈是消费侧信号，只面向消费场景）。
- 计数是**群体信号**而非一人一票：平台不做用户级去重，同一用户可重复反馈。用户级去重需要反馈明细表，超出 W8a 范围（若未来引入，口径变更须先修订本节）。
- 计数原子累加（单条 UPDATE），并发反馈不丢失。
- 反馈动作写审计 `knowledge/feedback`。

### 3.2 分类管理语义（W8a）

- 分类是受管列表（`kb_category`），文档按 **name** 引用而非 id——name 即稳定标识。
- 创建/更新文档时 category 非空则必须存在且 `enabled=true`；不存在返回 404，停用返回 412。**不自动创建、不猜测**。
- W8a 仅开放创建+列表；改名/停用会破坏既有文档引用的稳定性，不开放（确有需要时以契约修订为准）。
- 迁移 0088 预置四个种子分类：`runbook/postmortem/architecture/troubleshooting`。
- 权限种子：`0080_knowledge_base`（admin 默认绑定 read/write/publish）。
- 审计：create/update/publish/archive/draft 迁移写 `knowledge/*` 动作审计（resource_type=knowledge_document），经哈希链防篡改（批次 N3）。

## 4. AI 注入集成（N4d 摘要级；W8b 升级为 RAG-lite 正文分片）

- 回答生成前，按告警/会话上下文关键字检索 **published** 文档 top-N（默认 3）注入 system prompt。
- draft/archived 文档永不进入注入与检索注入路径。
- 注入使用记录扩展登记（见 ops/ai-contract.md `knowledge_used` 段落）。

### 4.1 RAG-lite 正文分片检索（W8b）

**诚实边界**：无向量检索——pgvector/embedding 按计划推迟 W13。本实现是**确定性关键字分片匹配**，不声称语义检索能力。

- **分片策略**：查询时内存分片（不落库——运维文档 KB 级体量，避免分片存储一致性维护）。优先按 markdown 标题边界聚合小节；单段落超 600 字符（按 rune 计，多字节字符不按字节腰斩）硬切并保留 80 字符重叠窗口防上下文边界丢失；小节未超限合并，避免碎屑分片浪费预算。
- **打分**：关键字按空白/标点切词滤单字符噪声，统计分片内全部词项大小写不敏感命中数求和；每文档取最优一个分片（保持文档多样性），跨文档按命中数降序、并列按文档 ID 字典序（可重现）。
- **候选池**：ILIKE 预筛宽池（top-N × 3，上限 30）保证高分分片不因预筛窄化漏出。
- **预筛分词（批次 X9 修正）**：查询先分词——ASCII 字母数字/连字符 run（≥2 字符）整词保留，CJK run 生成重叠二元组（bigram），去重上限 8 词，任一词 ILIKE 命中标题/摘要/正文即入池（OR 语义）。修正前整句查询作单一 ILIKE 模式，自然语言提问几乎永不命中、注入能力等同死代码（活体验收发现）。批次 X10 补强：X9 仅接入 SearchPublishedForInjection（无生产调用方），AI 注入实际走 SearchPublishedExcerpts——预筛与打分词项现已统一分词（活体验收三轮发现接线缺口）。无有效词（纯符号/单字符）时回退单模式整串匹配。诚实边界：无停用词/词权重，噪声二元组存在但宽池+打分排序下影响有限；真正语义检索仍属 pgvector 切片。
- **注入形态**：`《标题》：摘要` 行后追加 `正文摘录：<最优分片原文>`；体积有界 = 3 文档 × 600 字符分片上限 + 标题摘要。
- **退化**：正文为空分片退化为摘要；关键字无命中仍取首分片（预筛已保证相关性下限）。

### 4.1 已知限制（2026-12-25 登记）

- 告警分析（`POST /api/ai/analyze-alert`）不读取知识库，只有 AI 助手会注入。
- AI 助手带告警上下文时只用告警名检索，按服务名或实例名写的文档可能搜不到；自由提问只取问题前 64 字节，最多 8 个检索词。
- 计划改进见 `docs/ai-landing/phase-6-knowledge.md` 步骤 28（未实现）。

## 5. 验证覆盖

- domain：状态机迁移表、实体校验、发布前置。
- application：创建含 v1 快照、更新版本递增且快照不可变、发布需正文、非法迁移 412、注入检索只含 published。
- HTTP：路由权限码绑定（read/write/publish 分离）。
- E2E：`scripts/e2e-knowledge.ps1`（CRUD/版本/迁移/权限/注入烟测）。

## 6. 迁移

- `0080_knowledge_base`：`kb_document`/`kb_document_version` 两表 + 权限种子。无外键（应用层保证完整性惯例）；tags/entities 为 JSONB。
- `0088_knowledge_enhancement`（W8a）：`kb_category` 表 + `kb_document` 增加 `category/useful_count/not_useful_count` 三列 + 种子分类。
