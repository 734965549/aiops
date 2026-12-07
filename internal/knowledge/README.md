# internal/knowledge 模块说明

Knowledge 是人工策划的运维知识库（批次 N4）：markdown 文档 CRUD、标签/关键字检索、
不可变版本历史、draft/published/archived 状态机。它不做向量检索（v1 为 PG ILIKE）、
不做完整 RAG、不自动生成文档。契约见 `ops/knowledge-contract.md`。

## 1. 能力与边界

- 文档 CRUD：标题/摘要/markdown 正文/标签/关联实体（alert/service/application）。
- 版本快照：创建与每次内容更新写 `kb_document_version` 不可变快照（版本递增）；
  状态迁移不产生新版本。
- 状态机：`draft→published→archived`；published/archived 可回退 draft；发布需正文非空。
- 检索：title/summary/content_md ILIKE + tag 精确 + status 过滤。
- AI 注入（N4d）：published 文档按告警标题/用户问题关键字检索 top-3，**摘要级**注入
  system prompt（不含正文，控制 prompt 体积），references 打 `knowledge_document` 类型，
  审计扩展 `knowledge_docs_used` 计数。

## 2. 分层

- `domain/`：Document/Version 实体、状态机、校验、仓储接口。
- `application/`：DocumentService 用例编排 + 审计端口。
- `infrastructure/persistence/`：GORM 仓储（kb_document/kb_document_version）。
- `infrastructure/audit/`：平台操作审计适配。
- `interfaces/http/`：REST 接口与路由注册（read/write/publish 三权限分离）。

## 3. 与其他模块关系

- AI 模块经端口适配（`internal/ai/infrastructure/knowledge`）调用检索——
  依赖方向保持 knowledge 不 import ai。
- 与 `internal/ai` 知识沉淀（knowledge_item，评审工作流的机器积累条目）互补：
  本模块是**人工策划**内容；两者注入段在 system prompt 中并列。
