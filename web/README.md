# web 前端模块说明（粤语版）

## 呢个模块做咩

`web` 系 AI 运维平台嘅前端界面，即系用户见到同点击嘅「门面」。后端负责做菜，前端负责餐牌、点餐、显示结果。

当前技术栈大致系：

- Vite + Vue。
- TypeScript。
- Pinia 状态管理。
- Vue Router 路由。
- API 请求封装。

## 调用关系

```text
用户浏览器
  -> web/src/views 页面
  -> web/src/stores 状态
  -> web/src/api 请求封装
  -> 后端 /api/identity/* /healthz 等接口
```

启动开发服务时：

```text
npm install
npm run dev
```

生产构建：

```text
npm run build
```

若在 Windows 网盘映射目录（如 `D:\E盘\...`）或 junction 路径下构建失败，报错
`emitted chunks and assets must be strings ... received ".../index.html"`，
`vite.config.ts` 已通过 `root: realpathSync` + `preserveSymlinks` 规避。
仍失败时请将仓库放到纯 ASCII 本地路径（如 `C:\dev\aiops`）再构建。

在 WorkBuddy / 带批量删除保护的执行环境里，`npm run build` 可能在 Vite 清空旧
`dist/static` 时被拦截并报 `SAFE_DELETE_BULK_CONFIRM_REQUIRED`（属于环境策略，不是源码错误）。
此时用 `npx vite build --no-emptyOutDir` 跳过清空即可完成构建；旧哈希资源会保留在 `dist` 中，
不影响 `index.html` 指向的新产物。CI 与常规本地环境仍使用 `npm run build`。

在火绒（Huorong）安全软件开启 HIPS 的机器上，esbuild 服务进程“创建临时文件→立即删除”
的 IPC 模式会被实时防护拦截，构建在 rendering chunks 阶段报
`[vite:esbuild-transpile] remove <TMP>\esbuild-*: Access is denied`（属于环境策略，不是源码错误）。
两种处理方式任选：

- 推荐在火绒信任区添加 `web\node_modules\esbuild\*`（或 esbuild.exe）与构建临时目录；
- 或构建前把 TMP/TEMP 指向项目内目录（火绒对项目目录删除更宽松）：
  PowerShell 示例 `New-Item -ItemType Directory -Force -Path web\.esbuild-tmp; $env:TMP="$PWD\web\.esbuild-tmp"; $env:TEMP="$PWD\web\.esbuild-tmp"; npm run build`。
  `web/.esbuild-tmp/` 已加入 `.gitignore`。

## 容器化（前后端分离）

前端是**独立镜像 `aiops-web`**，与后端 `aiops-api` 分开，不打包在一起：

- 镜像构建文件：`web/Dockerfile`，**构建上下文为 `web/` 目录**（内部 `COPY package*.json` / `COPY ./`）。
- 镜像内 Nginx 默认使用 `web/nginx.conf`（K8s 版，反代 `aiops-api.<ns>.svc.cluster.local`）。
- Docker Compose 联调使用 `deployments/docker-compose.web.yml`，挂载 `deployments/nginx/web.conf` 反代同网络 `api:8080`，宿主机端口 80。

构建镜像（注意上下文是 `web/`）：

```bash
docker build -f web/Dockerfile -t aiops-web:dev web   # 在仓库根目录
# 或在 web/ 目录内：docker build -t aiops-web:dev .
```

同源反代部署时保持 `web/.env.production` 的 `VITE_API_BASE=`（空），浏览器请求同源 `/api`；分域部署再注入 API 地址。详见 `deployments/README.md`「生产前端接入」。

## Alert 模块 E2E

后端与数据库就绪后，可在仓库根目录执行：

```powershell
.\scripts\e2e-alert.ps1
```

默认连 `http://127.0.0.1:8080`，账号 `admin` / `admin123`。覆盖接入源、Webhook 入库、去重、列表/详情、状态流转与 AI 分析入口；转派/静默在脚本外另行 API 验证。验收明细见 `ops/alert-contract.md` §12.1。

告警页面路由：`/alerts`（`web/src/views/alerts/index.vue`）。

执行任务 E2E（需先跑 `e2e-alert.ps1` 或提供 `-AlertId`）：

```powershell
.\scripts\e2e-execution.ps1
```

执行任务页面：`/executions`（`web/src/views/executions/index.vue`）；告警详情可「创建执行任务」，确认后跳转执行页，结果回写时间线。

Runbook 全链路 E2E（需迁移 `0012`，可独立运行或 `-AlertId`）：

```powershell
.\scripts\e2e-runbook.ps1
```

覆盖：告警 ingest → processing → 预案推荐 → 从 Runbook 创建任务（dry-run）→ 确认 → 执行 → 时间线回写。详见 `ops/runbook-contract.md`。

## 入参

| 来源 | 入参 | 说明 |
| --- | --- | --- |
| 用户操作 | 表单、点击、路由跳转 | 例如登录页输入用户名密码 |
| `.env.development` / `.env.production` | `VITE_API_BASE` 等 | dev 走 Vite proxy；生产见 `deployments/README.md` |
| 后端响应 | token、用户信息、错误码 | 前端保存状态同提示用户 |

## 出参

| 输出 | 说明 |
| --- | --- |
| 页面 UI | 登录页、Dashboard、错误页、占位页 |
| HTTP 请求 | 调用后端接口 |
| 本地状态 | 保存 token、用户资料、登录状态 |

## 通俗比喻

`web` 就似餐厅大厅同餐牌。客人唔会入厨房同厨师讲 SQL，佢只会睇菜单、点餐、等上菜。前端就负责令呢个过程清晰、顺手、好睇。