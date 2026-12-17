# deployments 模块说明（粤语版）

## 呢个目录做咩

`deployments` 系部署相关文件嘅「搬屋清单」。代码写好之后，要点样打包、点样连数据库同 Redis、点样一键起服务，就靠呢度。

## 调用关系

```text
Dockerfile（后端）
  -> 编译 Go 后端（输出 /app/aiops-api 与 /app/aiops-migrate）
  -> 复制 migrations/（运行时供 /readyz 判读或 auto_migrate）
  -> 默认唔复制 config.yaml（运行时靠环境变量）

web/Dockerfile（前端，独立镜像 aiops-web，构建上下文为 web/）
  -> node:20-alpine 执行 npm ci + npm run build 产出 web/dist
  -> nginx-unprivileged 托管 dist，监听 8080
  -> 默认使用 web/nginx.conf（K8s，反代 aiops-api.<ns>.svc.cluster.local）

docker-compose.yml（主文件）
  -> 启动 aiops-api（纯 env，默认唔自动迁移、无 bootstrap）
  -> 启动 PostgreSQL + Redis（端口映射到宿主机，仅限本机 dev）
  -> 无 .env 时 JWT 默认 dev 占位值；生产须显式注入；健康检查走 /readyz
  -> 只含后端与中间件，前端不在其中

docker-compose.dev.yml（覆盖）
  -> AUTO_MIGRATE=true + bootstrap 管理员
  -> 挂载 configs/config.example.yaml 为 /app/configs/config.yaml
  -> 覆盖 JWT 为 dev 占位值
  -> 工单附件写入命名卷 aiops-ticket-attachments-dev

docker-compose.prod.yml（生产）
  -> 只拉预构建镜像（${AIOPS_IMAGE}），不 build；PG/Redis 不映射宿主机端口
  -> secrets 经 .env.production 注入；先 migrate 再启 API
  -> 单实例核心 worker 默认启用；工单附件写入命名卷 aiops-ticket-attachments

docker-compose.web.yml（独立前端服务，须与主文件一起用）
  -> 构建/启动 aiops-web（与 aiops-api 分属不同容器/镜像）
  -> 端口 80:8080，加入 aiops-net，依赖 api 健康
  -> 挂载 deployments/nginx/web.conf，反代到同网络 api:8080

deployments/nginx/web.conf
  -> compose 专用的前端 Nginx 配置：/api、/healthz、/readyz、/version 反代 api:8080
  -> 与 web/nginx.conf（K8s 服务名）区分，勿混用

docker-compose.host.yml（主机专用兼容覆盖）
  -> 仅对 postgres 放宽 seccomp：老内核 + 较新 Docker 时 PostgreSQL initdb 会 EPERM
```

## 镜像标签

- `make docker` 产出 `aiops-api:$(VERSION)`（`VERSION` 默认 `git describe` 或 `dev`）。
- Compose 使用 `aiops-api:${AIOPS_VERSION:-dev}`，与 Makefile 对齐；构建前可设 `AIOPS_VERSION=$(git describe --tags --always --dirty)`。
- 生产 `docker-compose.prod.yml` 使用完整镜像引用 `${AIOPS_IMAGE:?...}`（不再拼接仓库名），优先 digest（`registry/repo@sha256:...`），禁止 latest；上线前运行 `scripts/verify-prod-version.ps1` 或 `scripts/deploy-prod.ps1 -SkipUp` 校验。`scripts/deploy-prod.ps1` 已扩展为完整发布链路（备份 → migrate → verify → 建管理员 → up API → /readyz），加 `-SkipUp` 才退化为仅校验镜像；详见 `docs/release-checklist.md` §9。dev 仍用 `AIOPS_VERSION` tag。

## 入参

| 文件 | 入参 | 说明 |
| --- | --- | --- |
| `Dockerfile` | 源码、go.mod、go.sum | 构建后端二进制（`aiops-api` + `aiops-migrate`） |
| `web/Dockerfile` | `web/` 目录（`package*.json`、源码） | 构建前端镜像，**构建上下文为 `web/`** |
| `docker-compose.yml` | 可选 `JWT_SECRET`、可选 `AIOPS_VERSION` | 编排后端服务；PG 默认 aiops/aiops；完整迁移会经过 0016 种子与 0044 默认管理员锁定，不保证 admin/admin123 可登录 |
| `docker-compose.dev.yml` | 叠加于主文件 | dev 就绪：迁移 + admin + YAML |
| `docker-compose.prod.yml` | `.env.production`（`AIOPS_IMAGE`、`POSTGRES_PASSWORD`、JWT/凭据密钥等） | 生产链路：预构建镜像 + secrets + 不暴露端口 |
| `docker-compose.web.yml` | 叠加于主文件 | 独立 `aiops-web` 前端服务（端口 80） |
| `nginx/web.conf` | 无 | compose 版前端反代配置（反代 `api:8080`） |
| `docker-compose.host.yml` | 叠加于主文件 | 主机兼容覆盖：postgres `seccomp=unconfined`，仅在老内核需要 |
| `docker-compose.e2e-evidence.yml` | 叠加于主文件+dev | 证据采集 docker 化 E2E（批次 G8）：ai-e2e-mock 容器化 mock provider + 隔离端口段 5434/6381/8081/18081；必须带 `-p aiops-e2e`；注入 `AIOPS_AI__OUTBOUND_ALLOW_PRIVATE=true`（仅限该封闭网络，严禁生产）；一键入口 `scripts/e2e-evidence-docker.ps1` |
| `Dockerfile.ai-mock` | 源码、go.mod、go.sum | 构建 AI E2E 脚本化 mock 模型服务镜像（`aiops-ai-mock`），仅供 E2E 不参与生产 |
| `.env` / 环境变量 | 数据库密码、JWT secret 等 | 覆盖部署配置 |

## 出参

| 输出 | 说明 |
| --- | --- |
| Docker 镜像 | `aiops-api:<version>`（后端）、`aiops-web:<version>`（前端，叠加 `docker-compose.web.yml`） |
| 容器服务 | API（8080）、PostgreSQL（5432）、Redis（6379）、Web（80→容器 8080，仅叠加 web 文件时） |
| 暴露端口 | 主 compose 映射 PG/Redis 到宿主机，**仅限本机开发** |

## 后台 worker 默认策略

平台当前交付形态是**单实例模块化单体**。为了避免“部署成功但核心闭环全部停摆”，以下 worker 由代码默认值和 compose 生产模板默认启用：告警拉取、静默到期恢复、通知自动重试、巡检定时调度、执行 Agent 生命周期、cloudrun / kubeexec / dbexec 三类平台直连执行派发。

要点：

- worker 只消费已经进入平台状态机的数据；执行任务仍然必须经过 RBAC、风险等级、审批、`CONFIRM` 和审计，默认启用不等于绕过生产安全边界。
- 可以用 YAML 或 `AIOPS_...` 环境变量显式设 `false` 关闭；当前是启动期静态配置，修改后需要重启 API 容器。
- 当前未实现 worker leader election。Compose 模板是单实例，所以默认可用；Kubernetes 多副本必须按 `deployments/kubernetes.md` 把 API 副本设为 false，并用单副本 `aiops-worker` 承担后台调度。
- 外部依赖仍然要真实配置：告警拉取要有启用的告警源，通知重试要有通道/模板，巡检要有策略，直连执行要有介体、Command Spec 和凭据。worker 打开只保证平台闭环不再默认停摆，不会伪造外部数据已经接入。
- 前端选择性收敛应优先使用业务对象启停：禁用告警源、通知通道/模板、巡检策略、执行介体/Command Spec/Agent、AI Provider 等。worker 开关是部署级总闸，不应该替代日常功能授权和启停管理。

工单附件 v1 为单实例本地磁盘：dev/prod compose 都挂命名卷避免容器重建丢失；多实例附件一致性和对象存储仍是后续能力。

## 前后端分离

后端与前端是**两个独立镜像、两个独立容器**，互不打包：

- 后端：`aiops-api`（`deployments/Dockerfile`）。
- 前端：`aiops-web`（`web/Dockerfile`，构建上下文为 `web/`），Nginx 托管 `web/dist`，并把 `/api`、`/healthz`、`/readyz`、`/version` 反代到 `api:8080`。

本地一次起全栈（含前端容器）：

```bash
docker compose -f deployments/docker-compose.yml \
  -f deployments/docker-compose.dev.yml \
  -f deployments/docker-compose.host.yml \
  -f deployments/docker-compose.web.yml up -d
```

访问 `http://127.0.0.1/`（web）与 `http://127.0.0.1:8080`（api）。单独构建前端镜像（注意构建上下文是 `web/`）：

```bash
docker build -f web/Dockerfile -t aiops-web:dev web
```

只想跑后端（不含前端容器）时，去掉 `-f deployments/docker-compose.web.yml` 即可。`docker-compose.host.yml` 仅在 PostgreSQL 因 seccomp 报错的宿主机才需要。

## 安全提示

- PostgreSQL 默认 `aiops/aiops`、dev JWT 占位值**只适用于本机联调或受控初始化**。`admin/admin123` 还依赖 dev/test bootstrap 重新激活被 0044 锁定的默认账号，不能作为完整迁移或生产环境的通用登录前提。
- 生产部署：勿将 PostgreSQL / Redis 端口发布到公网或宿主机；JWT、DB 密码、Integration 凭据加密密钥、`AIOPS_EXECUTION__AGENT_REGISTER_TOKEN` 须通过 secrets / CI 注入；关闭 bootstrap；`database.auto_migrate=false`；先执行 `/app/aiops-migrate`（或 `go run ./cmd/migrate`）再启 API。迁移 `0044` 已按 `username=admin` + 已知 admin123 哈希锁定默认管理员（status=locked、清空 password_hash），API 对外开放前运行 `scripts/provision-prod-admin.ps1` 创建安全管理员（bcrypt cost 12 + admin 角色），不得依赖默认账号（详见 `docs/release-checklist.md` §2.8 / §5.1）。JWT TTL 生产默认 60min / 72h；API 容器非 root + read_only + cap_drop + no-new-privileges。
- `aiops-api:1.2` 起，非 dev 环境必须配置 `AIOPS_INTEGRATION__CREDENTIAL_ENCRYPTION_KEY`。该密钥用于加密云账号 AK/SK、Token 等接入凭据，必须是独立强随机值，不能为空、不能使用 dev 占位符、不能与 `AIOPS_AUTH__JWT_SECRET` 相同。

## 生产前端接入（CORS + VITE_API_BASE）

前后端分域或同源两种常见部署，须**同时**配置后端 CORS 与前端构建环境变量。

| 模式 | 架构 | `web/.env.production` | 后端 `cors.allow_origins` |
| --- | --- | --- | --- |
| **A. 同源反代（推荐）** | Nginx 将 `https://app.example.com/api/*` 反代到 API | `VITE_API_BASE=` 或 `/` | 可不配（浏览器同源无 CORS） |
| **B. 分域直连** | 前端 `https://app.example.com`，API `https://api.example.com` | `VITE_API_BASE=https://api.example.com` | 必须包含 `https://app.example.com` |

配置示例（分域）：

```bash
# 前端构建（web/.env.production）
VITE_API_BASE=https://api.example.com

# 后端（环境变量或 configs/config.yaml）
AIOPS_CORS__ALLOW_ORIGINS=https://app.example.com
AIOPS_CORS__ALLOW_CREDENTIALS=true
```

`docker-compose.yml` 中已预留注释项 `# AIOPS_CORS__ALLOW_ORIGINS=...`；生产勿沿用 `localhost:5173`。

本地 dev：`npm run dev` 走 Vite proxy（`/` + 代理 `/api`），CORS 仅在后端直连浏览器时生效；`configs/config.example.yaml` 已包含 `5173` 与 `127.0.0.1:5173`。

## 服务器超时预算链（AI 告警分析等长请求）

平台存在**多层超时**，必须保持预算链自洽——外层必须大于内层总和，否则会出现「服务端执行成功但客户端收到空响应」的静默失败（排查成本极高）：

```text
浏览器 axios（analyzeAlert 单请求 90s）
  < nginx proxy_read_timeout / proxy_send_timeout（web.conf，660s）
  == 服务器 read/write_timeout_s（660s）
  > AI 分析内层：证据采集 5s + 模型调用（provider timeout_ms，建议 60s）

AI 助手 SSE 对话：
  ai.turn_budget_s（默认 600s）+ 60s 余量 <= nginx / 服务器 660s
  ai.stream_idle_timeout_s（默认 180s，建议 180-300s）只约束模型连续无输出，不影响总预算
  服务端每 15s 写 `: ping` 注释心跳，避免长思考被代理判为空闲；provider 的注释/心跳也重置空闲计时。
```

**配置要点：**

1. **环境变量优先级高于 config yaml**（viper 规则：`AIOPS_SERVER__*` > `server.*`）。`docker-compose.yml` 的 `AIOPS_SERVER__READ_TIMEOUT_S` / `AIOPS_SERVER__WRITE_TIMEOUT_S` 是 compose 部署的实际生效值——调整超时**只改 compose env 这一处**，不要只改 yaml（会被覆盖，且两层不一致时难以排查）。
2. AI 分析链路的超时预算已按上表对齐：前端 `web/src/api/ai.ts` 的 `analyzeAlert` 单独 90s；`ops/ai-contract.md` §9.4 有完整说明。
3. 模型 provider 的 `timeout_ms`（AI Provider 管理页配置）应 ≤ 前端 90s 减去证据采集 5s，建议 60000。思考型模型（带推理链）超过预算时会直接降级返回兜底结果（不重试），审计记 `result=partial` + `tool_error`。

## 主机兼容与部署纪律

- **CentOS 7 老内核 + Docker 26**：默认 seccomp 会拦截 PostgreSQL 16 的 syscall（initdb / 启动报 `Operation not permitted`），postgres 服务**必须**叠加 `docker-compose.host.yml`（`seccomp=unconfined`）。完整启动命令见上文「本地一次起全栈」。
- **部署机不落任何手工改动**：所有修改（代码、配置、compose）一律走「开发机提交 → git → bundle/pull → 203 重建镜像 → compose up」流程。部署机工作区应保持 `git status` 干净；紧急热修复也必须在开发机提交后重新部署，避免下次发布覆盖或产生「改了什么不知道」的漂移。
- 排查部署机问题时可用 `git status` / `git diff` 快速确认是否存在漂移。

## 通俗比喻

`deployments` 就似搬新铺：Dockerfile 负责将厨房、桌椅、招牌打包装车；docker-compose 负责到新地址之后，边个放厨房、边个放收银台、边个接电。
