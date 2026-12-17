# Kubernetes 部署说明

本文档面向 staging / production 的 Kubernetes 部署。当前项目的推荐形态是：

```text
Browser
  -> Ingress / Gateway
  -> Frontend static hosting (Nginx / CDN / object storage)
  -> aiops-api Deployment
  -> external PostgreSQL
  -> external Redis
```

数据库和 Redis 默认按外部托管资源处理，不在本仓库的 Kubernetes 清单中创建 PostgreSQL、Redis、PVC 或公网端口。

## 部署边界

- Kubernetes 只部署应用层：`aiops-api`、可选前端静态资源服务、Ingress / Service / ConfigMap / Secret。
- PostgreSQL 外挂：使用 RDS、自建高可用 PostgreSQL、或平台 DBA 提供的实例。
- Redis 外挂：生产环境必须可用，`AIOPS_REDIS__REQUIRED=true`。
- 数据库初始化和迁移必须在 API 发布前由 DBA 显式执行，保持 `AIOPS_DATABASE__AUTO_MIGRATE=false`。
- 不使用 initContainer、应用启动钩子或 API 自动迁移生产数据库；迁移由发布流水线或 DBA 用镜像内置 `/app/aiops-migrate` 显式执行（可封装为一次性 Job，保证同一时间仅一个实例连库），避免并发迁移、权限扩大和不可审计变更。
- 不把数据库密码、JWT secret、Redis 密码、AI provider key 写入 Git、ConfigMap、镜像层或前端环境变量。

## 前置条件

1. 已有可访问的 Kubernetes 集群，业务命名空间建议固定为 `aiops`。
2. 已有外部 PostgreSQL，且从 K8s 节点或 Pod 网络可访问。
3. 已有外部 Redis，生产环境建议开启密码、TLS 或内网访问控制。
4. CI/CD 能构建并推送后端镜像：

   ```bash
   docker build -f deployments/Dockerfile \
     -t registry.example.com/aiops/aiops-api:<version> \
     --build-arg VERSION=<version> \
     --build-arg COMMIT=<commit> \
     --build-arg BUILD_AT=<build-time> \
     .
   docker push registry.example.com/aiops/aiops-api:<version>
   ```

5. 前端已完成生产构建：

   ```bash
   cd web
   npm run build
   ```

   仓库已提供前端镜像构建文件 `web/Dockerfile`（Node 构建 + Nginx 托管，构建上下文为 `web/`）。生产可直接构建 `aiops-web` 镜像，也可选择对象存储 + CDN 或企业静态资源平台托管 `web/dist`。构建命令见下文「前端部署」。

## 外挂数据库要求

PostgreSQL：

- 版本建议 PostgreSQL 14+，推荐 16。
- 生产库账号最小权限至少需要连接、建表、建索引、写入迁移元数据和业务表数据。
- `schema_migrations` 按仓库迁移账本结构维护，不能混用 golang-migrate 或其它迁移工具的元数据表。
- 生产建议开启 SSL，按数据库侧要求设置 `AIOPS_DATABASE__SSL_MODE=require` 或 `verify-full`。
- 根据 API 副本数控制连接池：`max_open_conns * replicas` 不应超过数据库连接上限。

Redis：

- 生产设置 `AIOPS_REDIS__REQUIRED=true`，Redis 不可用时 `/readyz` 必须阻止接流量。
- Redis 用于 refresh token 轮换等会话能力，不应视为可随意丢失的本地缓存。
- 如果使用托管 Redis，确认安全组、子网路由、密码、DB 编号和 TLS 策略。

## 发布顺序

```text
1. 构建并推送 aiops-api 镜像（内含 aiops-migrate 与迁移 SQL）
2. 构建并发布前端静态资源
3. 备份外部 PostgreSQL
4. 由发布流水线或 DBA 用镜像内置 aiops-migrate 对外部 PostgreSQL 执行迁移（runner 写入账本）
5. apply / update Kubernetes ConfigMap、Secret、Deployment、Service、Ingress
6. 等待 /readyz 返回 data.status=ready
7. 执行业务 E2E 或手工验收
8. 观察日志、审计、告警 15-30 分钟
```

## 数据库初始化

生产 Kubernetes 部署不允许 API 进程自动初始化数据库，也不在 API Pod 或启动钩子中运行迁移。迁移由发布流水线（或 DBA 手动触发）使用**镜像内置的自研迁移二进制**对外部 PostgreSQL 显式执行；`schema_migrations` 账本只能由 runner 写入，**禁止手工执行 SQL 后手工维护账本**（与 `ops/migration-contract.md` 的禁止清单一致）。

迁移执行方式（按优先级）：

```bash
# 方式 A（推荐）：镜像内置 aiops-migrate；可在流水线 Job 或任意能连库的节点执行
docker run --rm \
  -e AIOPS_DATABASE__HOST=prod-postgres.example.internal \
  -e AIOPS_DATABASE__PORT=5432 \
  -e AIOPS_DATABASE__USER=aiops \
  -e AIOPS_DATABASE__PASSWORD=<postgres-password> \
  -e AIOPS_DATABASE__NAME=aiops \
  -e AIOPS_DATABASE__SSL_MODE=require \
  registry.example.com/aiops/aiops-api:<version> /app/aiops-migrate

# 方式 B：等价入口（同一镜像）
docker run --rm ... registry.example.com/aiops/aiops-api:<version> /app/aiops-api -migrate

# 方式 C：源码方式（本地 / CI）
go run ./cmd/migrate -config <prod-config>
```

- `deployments/Dockerfile` 同时构建 `/app/aiops-api` 与 `/app/aiops-migrate`，并在构建期把仓库 `migrations/` 复制到镜像 `/app/migrations`；runner 按版本顺序执行全部 `*.up.sql` 并写入 `schema_migrations`（含 SHA-256 checksum），无需任何手工账本维护。
- 若用 K8s Job 跑迁移：设置 `backoffLimit`，并保证同一时间只有一个 Job 实例连库（runner 无分布式锁）；迁移成功后再滚动更新 API。
- `/readyz` 的 migration 子项会比对镜像内 `migrations/` 与账本：pending 或 checksum 漂移都会让 Pod 不就绪；不要为了让 `/readyz` 变绿而预写账本。
- `make migrate` / `go run ./cmd/migrate` 是开发环境方式，不作为 Kubernetes 生产部署步骤。

迁移结果检查：

```sql
SELECT version, name, applied_at
FROM public.schema_migrations
ORDER BY version;
```

SQL 分句与编写约束（块注释/行尾注释内不得含分号等）见 `ops/migration-contract.md`；迁移版本清单以仓库 `migrations/` 目录与该契约为准，本文档不再重复罗列。

## 基础清单示例

以下 YAML 是可直接改造的基础清单。生产环境请按企业镜像仓库、Ingress Controller、Secret 管理器和网络策略调整。

### Namespace

```yaml
apiVersion: v1
kind: Namespace
metadata:
  name: aiops
```

### ConfigMap

```yaml
apiVersion: v1
kind: ConfigMap
metadata:
  name: aiops-api-config
  namespace: aiops
data:
  AIOPS_APP__NAME: aiops
  AIOPS_APP__ENV: prod
  AIOPS_APP__TIMEZONE: Asia/Shanghai

  AIOPS_SERVER__HOST: 0.0.0.0
  AIOPS_SERVER__PORT: "8080"
  AIOPS_SERVER__READ_TIMEOUT_S: "660"
  AIOPS_SERVER__WRITE_TIMEOUT_S: "660"
  AIOPS_SERVER__SHUTDOWN_TIMEOUT_S: "10"

  AIOPS_LOGGER__LEVEL: info
  AIOPS_LOGGER__FORMAT: json
  AIOPS_LOGGER__OUTPUT: stdout

  AIOPS_DATABASE__DRIVER: postgres
  AIOPS_DATABASE__HOST: prod-postgres.example.internal
  AIOPS_DATABASE__PORT: "5432"
  AIOPS_DATABASE__USER: aiops
  AIOPS_DATABASE__NAME: aiops
  AIOPS_DATABASE__SSL_MODE: require
  AIOPS_DATABASE__MAX_IDLE_CONNS: "10"
  AIOPS_DATABASE__MAX_OPEN_CONNS: "50"
  AIOPS_DATABASE__CONN_MAX_LIFETIME_S: "60"
  AIOPS_DATABASE__LOG_LEVEL: warn
  AIOPS_DATABASE__AUTO_MIGRATE: "false"

  AIOPS_REDIS__REQUIRED: "true"
  AIOPS_REDIS__ADDR: prod-redis.example.internal:6379
  AIOPS_REDIS__DB: "0"
  AIOPS_REDIS__POOL_SIZE: "50"

  AIOPS_AUTH__JWT_ISSUER: aiops
  AIOPS_AUTH__ACCESS_TTL_M: "120"
  AIOPS_AUTH__REFRESH_TTL_H: "168"
  AIOPS_AUTH__BOOTSTRAP_USERNAME: ""
  AIOPS_AUTH__BOOTSTRAP_PASSWORD: ""
  AIOPS_AUTH__BOOTSTRAP_DISPLAY_NAME: ""

  AIOPS_INTEGRATION__CREDENTIAL_ENCRYPTION_KEY_VERSION: "1"

  # 多副本 API 只承担请求面；后台 worker 集中到下文 aiops-worker 单副本 Deployment。
  # 代码默认值面向单实例开箱启用，K8s 多副本必须显式关闭，避免重复调度。
  AIOPS_ALERT_SYNC__WORKER_ENABLED: "false"
  AIOPS_ALERT_SILENCE__WORKER_ENABLED: "false"
  AIOPS_NOTIFICATION__RETRY_WORKER_ENABLED: "false"
  AIOPS_INSPECTION__SCHEDULER_ENABLED: "false"
  AIOPS_EXECUTION__LIFECYCLE_WORKER_ENABLED: "false"
  AIOPS_EXECUTION__CLOUDRUN_WORKER_ENABLED: "false"
  AIOPS_EXECUTION__KUBEEXEC_WORKER_ENABLED: "false"
  AIOPS_EXECUTION__DBEXEC_WORKER_ENABLED: "false"

  # 分域部署时填写前端正式 origin；同源反代时可不依赖 CORS。
  AIOPS_CORS__ALLOW_ORIGINS: https://aiops.example.com
  AIOPS_CORS__ALLOW_CREDENTIALS: "true"
```

### Secret

生产建议由 External Secrets、Sealed Secrets、Vault、云厂商 Secret Manager 或 CI 注入。下面仅展示字段形态。

```yaml
apiVersion: v1
kind: Secret
metadata:
  name: aiops-api-secret
  namespace: aiops
type: Opaque
stringData:
  AIOPS_DATABASE__PASSWORD: "<postgres-password>"
  AIOPS_REDIS__PASSWORD: "<redis-password>"
  AIOPS_AUTH__JWT_SECRET: "<at-least-32-bytes-high-entropy-secret>"
  AIOPS_INTEGRATION__CREDENTIAL_ENCRYPTION_KEY: "<independent-high-entropy-secret>"
  AIOPS_EXECUTION__AGENT_REGISTER_TOKEN: "<high-entropy-token-for-execution-agent-registration>"
```

如果 Redis 不需要密码，可以删除 `AIOPS_REDIS__PASSWORD`，不要写空密码到共享模板中。

`AIOPS_EXECUTION__AGENT_REGISTER_TOKEN` 是 Execution Agent 注册接口的准入令牌：prod 环境 `Config.Validate` 强制非空且需达到接近 JWT 的熵要求，缺失或弱值时 Pod 会在配置校验阶段退出；外部 Agent 注册、心跳与领取租约都依赖它。

`AIOPS_INTEGRATION__CREDENTIAL_ENCRYPTION_KEY` 用于加密 Integration 接入账号凭据，必须与
`AIOPS_AUTH__JWT_SECRET` 分离。`aiops-api:1.2` 起非 dev 环境启动时会拒绝空值、弱密钥、dev
占位符以及与 JWT secret 相同的值。建议使用 32 字节以上随机值，例如：

```bash
openssl rand -base64 32
```

升级已有集群时，如果 Secret 缺少该项，新版本 Pod 会在配置校验阶段退出，可先生成密钥并 patch：

```bash
KEY="$(openssl rand -base64 32)"
kubectl -n aiops patch secret aiops-api-secret \
  -p "{\"data\":{\"AIOPS_INTEGRATION__CREDENTIAL_ENCRYPTION_KEY\":\"$(printf %s "$KEY" | base64 | tr -d '\n')\"}}"
```

### Deployment

```yaml
apiVersion: apps/v1
kind: Deployment
metadata:
  name: aiops-api
  namespace: aiops
  labels:
    app.kubernetes.io/name: aiops-api
spec:
  replicas: 2
  revisionHistoryLimit: 5
  selector:
    matchLabels:
      app.kubernetes.io/name: aiops-api
  template:
    metadata:
      labels:
        app.kubernetes.io/name: aiops-api
    spec:
      containers:
        - name: api
          image: registry.example.com/aiops/aiops-api:<version>
          imagePullPolicy: IfNotPresent
          ports:
            - name: http
              containerPort: 8080
          envFrom:
            - configMapRef:
                name: aiops-api-config
            - secretRef:
                name: aiops-api-secret
          readinessProbe:
            httpGet:
              path: /readyz
              port: http
            initialDelaySeconds: 10
            periodSeconds: 15
            timeoutSeconds: 5
            failureThreshold: 5
          livenessProbe:
            httpGet:
              path: /healthz
              port: http
            initialDelaySeconds: 30
            periodSeconds: 20
            timeoutSeconds: 5
            failureThreshold: 3
          lifecycle:
            preStop:
              exec:
                command: ["sh", "-c", "sleep 10"]
          resources:
            requests:
              cpu: 100m
              memory: 256Mi
            limits:
              cpu: 1000m
              memory: 1Gi
          securityContext:
            runAsNonRoot: true
            allowPrivilegeEscalation: false
            capabilities:
              drop: ["ALL"]
            seccompProfile:
              type: RuntimeDefault
      terminationGracePeriodSeconds: 30
```

探针语义：

- `/healthz` 是 liveness，只检查进程存活。
- `/readyz` 是 readiness，会检查 config、migration、db、redis；只有顶层 `data.status=ready` 才能接流量。
- 迁移未追平、外部数据库不可达、Redis 必需但不可达时，Pod 应保持未就绪。

### Service

```yaml
apiVersion: v1
kind: Service
metadata:
  name: aiops-api
  namespace: aiops
spec:
  type: ClusterIP
  selector:
    app.kubernetes.io/name: aiops-api
  ports:
    - name: http
      port: 8080
      targetPort: http
```

### Worker Deployment（单副本后台闭环）

核心后台 worker 在代码默认值中面向单实例开箱启用；Kubernetes 多副本 API 不能依赖该默认值裸奔。
推荐形态是 `aiops-api` 多副本显式关闭 worker（见 ConfigMap），另起 `aiops-worker` 单副本显式启用。
该 Pod 使用同一镜像并仍会启动 HTTP 进程，但 label 不被 `aiops-api` Service 选中，只承担后台调度；
执行任务仍必须经过原有 RBAC、审批、CONFIRM 与状态机，worker 不是绕过入口。

```yaml
apiVersion: apps/v1
kind: Deployment
metadata:
  name: aiops-worker
  namespace: aiops
  labels:
    app.kubernetes.io/name: aiops-worker
spec:
  replicas: 1
  revisionHistoryLimit: 5
  # 无 leader election 前避免 RollingUpdate maxSurge 造成两个 worker 短暂并存。
  strategy:
    type: Recreate
  selector:
    matchLabels:
      app.kubernetes.io/name: aiops-worker
  template:
    metadata:
      labels:
        app.kubernetes.io/name: aiops-worker
    spec:
      containers:
        - name: worker
          image: registry.example.com/aiops/aiops-api:<version>
          imagePullPolicy: IfNotPresent
          env:
            # env 优先级高于 envFrom，覆盖 ConfigMap 中面向 API 副本的 false。
            - name: AIOPS_ALERT_SYNC__WORKER_ENABLED
              value: "true"
            - name: AIOPS_ALERT_SILENCE__WORKER_ENABLED
              value: "true"
            - name: AIOPS_NOTIFICATION__RETRY_WORKER_ENABLED
              value: "true"
            - name: AIOPS_INSPECTION__SCHEDULER_ENABLED
              value: "true"
            - name: AIOPS_EXECUTION__LIFECYCLE_WORKER_ENABLED
              value: "true"
            - name: AIOPS_EXECUTION__CLOUDRUN_WORKER_ENABLED
              value: "true"
            - name: AIOPS_EXECUTION__KUBEEXEC_WORKER_ENABLED
              value: "true"
            - name: AIOPS_EXECUTION__DBEXEC_WORKER_ENABLED
              value: "true"
          envFrom:
            - configMapRef:
                name: aiops-api-config
            - secretRef:
                name: aiops-api-secret
          ports:
            - name: http
              containerPort: 8080
          readinessProbe:
            httpGet:
              path: /readyz
              port: http
            initialDelaySeconds: 10
            periodSeconds: 15
            timeoutSeconds: 5
            failureThreshold: 5
          livenessProbe:
            httpGet:
              path: /healthz
              port: http
            initialDelaySeconds: 30
            periodSeconds: 20
            timeoutSeconds: 5
            failureThreshold: 3
          resources:
            requests:
              cpu: 100m
              memory: 256Mi
            limits:
              cpu: 1000m
              memory: 1Gi
          securityContext:
            runAsNonRoot: true
            allowPrivilegeEscalation: false
            capabilities:
              drop: ["ALL"]
            seccompProfile:
              type: RuntimeDefault
      terminationGracePeriodSeconds: 30
```

当前没有 worker leader election；`aiops-worker` 必须保持 `replicas: 1`，并使用 `Recreate` 降低滚动升级期间双副本并存窗口。
如果该 Pod 迁移或重建，Kubernetes 会保证替换实例启动；不要手工让第二个副本并发运行。`Recreate` 只是部署约束，
不是跨集群故障的强一致 leader 语义。后续如需真正高可用 worker，应先实现 leader election/分布式锁并补充故障切换验收。

工单附件 v1 仍是单实例本地磁盘。本文参考配置不启用 `AIOPS_TICKET__ATTACHMENT_DIR`，上传/下载端点会诚实 503；
若在 Kubernetes 启用，必须自行提供多副本一致的共享存储/对象存储方案，不能把普通单 Pod 本地卷当成已解决的多副本附件语义。

### Ingress

分域部署示例：`https://api.example.com` 指向 API，前端部署在 `https://aiops.example.com`。

```yaml
apiVersion: networking.k8s.io/v1
kind: Ingress
metadata:
  name: aiops-api
  namespace: aiops
  annotations:
    # SSE 对话回合最长 ai.turn_budget_s（默认 600s），服务端读写超时按 660s 对齐；
    # nginx ingress 默认 60s 会截断流式响应。proxy-body-size 对齐 server.max_request_body_bytes
    # （默认 10MB）：带图消息的 data URL 可达约 8MB，默认 1m 会 413。
    nginx.ingress.kubernetes.io/proxy-read-timeout: "660"
    nginx.ingress.kubernetes.io/proxy-send-timeout: "660"
    nginx.ingress.kubernetes.io/proxy-body-size: "10m"
spec:
  ingressClassName: nginx
  tls:
    - hosts:
        - api.example.com
      secretName: aiops-api-tls
  rules:
    - host: api.example.com
      http:
        paths:
          - path: /
            pathType: Prefix
            backend:
              service:
                name: aiops-api
                port:
                  name: http
```

同源部署时，建议由前端 Nginx 或网关把这些路径反代到 `aiops-api`：

- `/api`
- `/healthz`
- `/readyz`
- `/version`

## 前端部署

如果前端也部署到 Kubernetes，建议单独做 `aiops-web` 镜像和 Deployment，不要和 `aiops-api` 放在同一个 Pod。前端容器只负责托管 `web/dist` 静态资源，可在容器内 Nginx 直接反代 API，也可以只暴露静态资源，由 Ingress 或外部 Nginx 统一反代。

### 用 Docker 构建 dist

如果部署机或构建机系统较旧，宿主机 Node.js / npm 版本跟不上，可以直接用 Node 官方镜像构建前端产物，不依赖宿主机 Node 环境。

在仓库 `web/` 目录执行：

```bash
docker run --rm -it \
  -v "$PWD":/app \
  -w /app \
  -e npm_config_registry=https://registry.npmmirror.com \
  node:22 \
  sh -c "npm ci && npm run build"
```

构建成功后应看到：

```text
web/dist/index.html
web/dist/static/
```

> 产物目录为 `static/` 而非默认的 `assets/`：前端存在 SPA 路由 `/assets`（资源与应用），
> 若产物目录同名，反向代理的 `try_files` 会优先命中静态目录，导致该路由直接访问被重定向。
> 见 `web/vite.config.ts` 的 `build.assetsDir`。

如果前端和后端走同源反代，`web/.env.production` 中 `VITE_API_BASE` 保持为空即可。若是分域部署，例如前端访问 `https://aiops.example.com`、后端访问 `https://api.example.com`，构建时需要注入 API 地址：

```bash
docker run --rm -it \
  -v "$PWD":/app \
  -w /app \
  -e npm_config_registry=https://registry.npmmirror.com \
  -e VITE_API_BASE=https://api.example.com \
  node:22 \
  sh -c "npm ci && npm run build"
```

如果 `node_modules/` 已经存在且怀疑版本不干净，先删除后再构建；生产构建建议以 `npm ci` 和 `package-lock.json` 为准。

### aiops-web 镜像

仓库已提供前端镜像构建文件 `web/Dockerfile`，构建上下文为 `web/`（内部路径不带 `web/` 前缀），内容如下：

```dockerfile
FROM node:20-alpine AS builder
WORKDIR /workspace

RUN npm install -g npm@11.6.2

COPY package*.json ./
RUN npm ci

COPY . ./
RUN npm run build

FROM nginxinc/nginx-unprivileged:1.27-alpine
COPY nginx.conf /etc/nginx/conf.d/default.conf
COPY --from=builder /workspace/dist /usr/share/nginx/html

EXPOSE 8080
```

同源部署时，前端构建保持 `VITE_API_BASE=`，让浏览器请求同源 `/api`、`/readyz` 等路径。

`web/nginx.conf` 示例：

```nginx
server {
  listen 8080;
  server_name _;

  root /usr/share/nginx/html;
  index index.html;

  location / {
    try_files $uri $uri/ /index.html;
  }

  location /api/ {
    proxy_pass http://aiops-api.aiops.svc.cluster.local:8080/api/;
    proxy_set_header Host $http_host;
    proxy_set_header X-Forwarded-Host $http_host;
    proxy_set_header X-Forwarded-Proto $scheme;
    proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
    proxy_set_header Origin "";
  }

  location = /healthz {
    proxy_pass http://aiops-api.aiops.svc.cluster.local:8080/healthz;
  }

  location = /readyz {
    proxy_pass http://aiops-api.aiops.svc.cluster.local:8080/readyz;
  }

  location = /version {
    proxy_pass http://aiops-api.aiops.svc.cluster.local:8080/version;
  }
}
```

如果命名空间不是 `aiops`，把 `aiops-api.aiops.svc.cluster.local` 改成实际命名空间，例如 `aiops-api.aurora-test8.svc.cluster.local`。

构建和推送：

```bash
docker build -f web/Dockerfile -t registry.example.com/aiops/aiops-web:<version> web
docker push registry.example.com/aiops/aiops-web:<version>
```

如果已经按上一节用 Docker 构建好了 `web/dist`，也可以只构建 Nginx 运行镜像，跳过镜像内的 `npm ci`。仓库**未内置**该运行态 Dockerfile；如需此模式，请自行在 `web/` 下新增 `web/Dockerfile.runtime`：

```dockerfile
FROM nginxinc/nginx-unprivileged:1.27-alpine
COPY nginx.conf /etc/nginx/conf.d/default.conf
COPY dist /usr/share/nginx/html
EXPOSE 8080
```

从 `web/` 目录构建并推送：

```bash
docker build -f Dockerfile.runtime -t registry.example.com/aiops/aiops-web:<version> .
docker push registry.example.com/aiops/aiops-web:<version>
```

### aiops-web Deployment

```yaml
apiVersion: apps/v1
kind: Deployment
metadata:
  name: aiops-web
  namespace: aiops
  labels:
    app.kubernetes.io/name: aiops-web
spec:
  replicas: 2
  revisionHistoryLimit: 5
  selector:
    matchLabels:
      app.kubernetes.io/name: aiops-web
  template:
    metadata:
      labels:
        app.kubernetes.io/name: aiops-web
    spec:
      containers:
        - name: web
          image: registry.example.com/aiops/aiops-web:<version>
          imagePullPolicy: IfNotPresent
          ports:
            - name: http
              containerPort: 8080
          readinessProbe:
            httpGet:
              path: /
              port: http
            initialDelaySeconds: 5
            periodSeconds: 10
            timeoutSeconds: 3
            failureThreshold: 3
          livenessProbe:
            httpGet:
              path: /
              port: http
            initialDelaySeconds: 15
            periodSeconds: 20
            timeoutSeconds: 3
            failureThreshold: 3
          resources:
            requests:
              cpu: 50m
              memory: 64Mi
            limits:
              cpu: 500m
              memory: 256Mi
          securityContext:
            runAsNonRoot: true
            runAsUser: 101
            runAsGroup: 101
            allowPrivilegeEscalation: false
            capabilities:
              drop: ["ALL"]
```

### aiops-web Service

集群内访问或 Ingress 转发使用 `ClusterIP`：

```yaml
apiVersion: v1
kind: Service
metadata:
  name: aiops-web
  namespace: aiops
spec:
  type: ClusterIP
  selector:
    app.kubernetes.io/name: aiops-web
  ports:
    - name: http
      port: 80
      targetPort: http
```

如果没有 Ingress，也可以临时用云厂商 LoadBalancer 暴露前端：

```yaml
apiVersion: v1
kind: Service
metadata:
  name: aiops-web-lb
  namespace: aiops
spec:
  type: LoadBalancer
  selector:
    app.kubernetes.io/name: aiops-web
  ports:
    - name: http
      port: 80
      targetPort: http
```

LoadBalancer 模式下，推荐仍由 `aiops-web` 容器内 Nginx 反代 `/api` 到 `aiops-api`，这样浏览器仍是同源访问，不需要后端 CORS。

### Ingress 统一入口

如果使用 Ingress Controller，可以让同一个域名同时代理前端和后端。此时 `aiops-web` 的 Nginx 可以只托管静态资源，API 由 Ingress 转发：

```yaml
apiVersion: networking.k8s.io/v1
kind: Ingress
metadata:
  name: aiops
  namespace: aiops
  annotations:
    # SSE 对话回合最长 ai.turn_budget_s（默认 600s），服务端读写超时按 660s 对齐；
    # nginx ingress 默认 60s 会截断流式响应。proxy-body-size 对齐 server.max_request_body_bytes
    # （默认 10MB）：带图消息的 data URL 可达约 8MB，默认 1m 会 413。
    nginx.ingress.kubernetes.io/proxy-read-timeout: "660"
    nginx.ingress.kubernetes.io/proxy-send-timeout: "660"
    nginx.ingress.kubernetes.io/proxy-body-size: "10m"
spec:
  ingressClassName: nginx
  tls:
    - hosts:
        - aiops.example.com
      secretName: aiops-tls
  rules:
    - host: aiops.example.com
      http:
        paths:
          - path: /api
            pathType: Prefix
            backend:
              service:
                name: aiops-api
                port:
                  name: http
          - path: /healthz
            pathType: Exact
            backend:
              service:
                name: aiops-api
                port:
                  name: http
          - path: /readyz
            pathType: Exact
            backend:
              service:
                name: aiops-api
                port:
                  name: http
          - path: /version
            pathType: Exact
            backend:
              service:
                name: aiops-api
                port:
                  name: http
          - path: /
            pathType: Prefix
            backend:
              service:
                name: aiops-web
                port:
                  name: http
```

这种模式是推荐的生产形态：浏览器只访问 `https://aiops.example.com`，前端和后端同源，后端可以不配置 CORS。

### 外部自建 Nginx 代理

如果不使用 K8s Ingress，也可以在集群外自建 Nginx，把流量转到 `aiops-web` 和 `aiops-api` 的 Service。常见做法：

```text
Browser
  -> external Nginx / SLB
  -> aiops-web Service
  -> aiops-api Service
```

外部 Nginx 示例：

```nginx
upstream aiops_web {
  server <aiops-web-lb-or-nodeport>:80;
}

upstream aiops_api {
  server <aiops-api-lb-or-nodeport>:8080;
}

server {
  listen 80;
  server_name aiops.example.com;

  location /api/ {
    proxy_pass http://aiops_api/api/;
    proxy_set_header Host $http_host;
    proxy_set_header X-Forwarded-Host $http_host;
    proxy_set_header X-Forwarded-Proto $scheme;
    proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
    proxy_set_header Origin "";
  }

  location = /healthz {
    proxy_pass http://aiops_api/healthz;
  }

  location = /readyz {
    proxy_pass http://aiops_api/readyz;
  }

  location = /version {
    proxy_pass http://aiops_api/version;
  }

  location / {
    proxy_pass http://aiops_web;
    proxy_set_header Host $host;
    proxy_set_header X-Forwarded-Proto $scheme;
    proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
  }
}
```

外部 Nginx 模式下，K8s 侧通常需要把 `aiops-web` 和 `aiops-api` 以 LoadBalancer 或 NodePort 暴露给 Nginx 所在网络。不要暴露 PostgreSQL 和 Redis。

### 同源反代

适合企业内网统一域名，例如 `https://aiops.example.com`。构建时 `VITE_API_BASE` 留空或设为 `/`，浏览器请求同源路径。

Nginx 关键配置：

```nginx
server {
  listen 8080;
  server_name aiops.example.com;

  root /usr/share/nginx/html;
  index index.html;

  location / {
    try_files $uri $uri/ /index.html;
  }

  location /api/ {
    proxy_pass http://aiops-api.aiops.svc.cluster.local:8080/api/;
    proxy_set_header Host $http_host;
    proxy_set_header X-Forwarded-Host $http_host;
    proxy_set_header X-Forwarded-Proto $scheme;
    proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
    proxy_set_header Origin "";
  }

  location = /healthz {
    proxy_pass http://aiops-api.aiops.svc.cluster.local:8080/healthz;
  }

  location = /readyz {
    proxy_pass http://aiops-api.aiops.svc.cluster.local:8080/readyz;
  }

  location = /version {
    proxy_pass http://aiops-api.aiops.svc.cluster.local:8080/version;
  }
}
```

### 分域部署

适合前端静态资源在 CDN / 对象存储，API 独立域名，例如：

```text
Frontend: https://aiops.example.com
API:      https://api.example.com
```

前端构建：

```bash
VITE_API_BASE=https://api.example.com npm run build
```

后端配置：

```text
AIOPS_CORS__ALLOW_ORIGINS=https://aiops.example.com
AIOPS_CORS__ALLOW_CREDENTIALS=true
```

`allow_credentials=true` 时禁止使用 `*`。

## 部署命令示例

```bash
kubectl apply -f namespace.yaml
kubectl apply -f configmap.yaml
kubectl apply -f secret.yaml
kubectl apply -f deployment.yaml
kubectl apply -f service.yaml
kubectl apply -f ingress.yaml
kubectl -n aiops rollout status deployment/aiops-api
```

验证：

```bash
kubectl -n aiops get pods
kubectl -n aiops logs deploy/aiops-api --tail=100
curl -fsS https://api.example.com/healthz
curl -fsS https://api.example.com/readyz
curl -fsS https://api.example.com/version
```

`/readyz` 必须返回统一响应，且 `data.status` 为 `ready`。

## E2E 验收

staging 环境建议在迁移和发布后执行：

```powershell
$env:API_BASE = "https://api.example.com"
.\scripts\e2e-alert.ps1
.\scripts\e2e-asset.ps1
.\scripts\e2e-runbook.ps1
.\scripts\e2e-execution.ps1
.\scripts\e2e-identity-access.ps1
```

若生产环境不允许自动化写入测试数据，应至少按 `docs/demo-flow.md` 和 `docs/acceptance-checklist.md` 做人工抽检。

## 外挂数据库排障

| 现象 | 常见原因 | 处理 |
| --- | --- | --- |
| Pod Running 但未 Ready | `/readyz` 中 migration/db/redis 非 ok | 查 `kubectl logs` 和 `/readyz` 的 checks |
| `migration` degraded | 镜像内迁移与账本未追平（pending 或 checksum 漂移） | 用当前镜像的 `/app/aiops-migrate` 补跑迁移后，再滚动 API；禁止手工改账本 |
| `db` down | 安全组、DNS、SSL、账号密码或连接池配置错误 | 从临时调试 Pod 或 DBA 运维网络验证连通性 |
| `redis` down | `redis.required=true` 且 Redis 不可达 | 检查 Redis 地址、密码、DB 编号和网络策略 |
| 登录后 403 | 权限种子迁移未追平，常见于缺少 `0002` 或后续权限迁移 | 执行完整迁移并检查 `schema_migrations` |
| API 启动失败 | prod 环境使用弱 JWT、缺少 `AIOPS_INTEGRATION__CREDENTIAL_ENCRYPTION_KEY`、配置非法、bootstrap 绑定失败 | 检查 Secret、关闭 bootstrap、确认迁移完整 |

## 生产安全检查

- `AIOPS_APP__ENV=prod`。
- `AIOPS_DATABASE__AUTO_MIGRATE=false`。
- `AIOPS_AUTH__BOOTSTRAP_USERNAME/PASSWORD` 为空。
- `AIOPS_AUTH__JWT_SECRET` 使用高熵密钥，长度至少 32 字节。
- `AIOPS_INTEGRATION__CREDENTIAL_ENCRYPTION_KEY` 已通过 Secret 注入独立强密钥，且不同于 JWT secret。
- `AIOPS_EXECUTION__AGENT_REGISTER_TOKEN` 已注入强熵值（prod 启动校验强制）；未部署 Execution Agent 时该令牌仍须配置。
- PostgreSQL / Redis 不通过 Kubernetes LoadBalancer、NodePort 或 Ingress 暴露。
- 前端不持有任何服务端密钥。
- CORS 只允许正式前端域名。
- API 镜像 tag 使用不可变版本，不使用 `latest`。
- 外部 PostgreSQL 已备份；迁移由自研 runner 执行、账本由 runner 写入，执行记录可追溯。
- 日志使用 stdout/json，便于平台采集并保留 `trace_id`。

## 回滚

API 回滚：

```bash
kubectl -n aiops rollout undo deployment/aiops-api
kubectl -n aiops rollout status deployment/aiops-api
```

前端回滚：切回上一版静态资源目录、镜像 tag 或 CDN 发布版本。

数据库回滚：不要由应用自动执行。按 DBA 流程基于备份和对应 `*.down.sql` 人工评估后处理。若迁移失败，原则上不要继续发布新 API，先修复数据库状态。

## 可选：ai-orchestrator（type c 编排服务，批次 W1e）

平台默认分析路径是 type b 平台直连模型，**ai-orchestrator 不是必需组件**；只有注册 type c provider 时才需要部署（协议与配置见 `ops/ai-contract.md` §9.4）。

镜像构建：

```bash
docker build -f deployments/Dockerfile.ai-orchestrator   -t registry.example.com/aiops/aiops-ai-orchestrator:<version> .
docker push registry.example.com/aiops/aiops-ai-orchestrator:<version>
```

密钥经 Secret 注入（`ORCH_API_KEY` 与平台 provider 注册的 `api_key` 一致；模型密钥不进 ConfigMap）：

```yaml
apiVersion: v1
kind: Secret
metadata:
  name: aiops-ai-orchestrator-secret
  namespace: aiops
type: Opaque
stringData:
  AIOPS_AI_ORCH_API_KEY: "<与平台 provider api_key 一致>"
  AIOPS_AI_ORCH_MODEL_API_KEY: "<模型密钥>"
---
apiVersion: apps/v1
kind: Deployment
metadata:
  name: aiops-ai-orchestrator
  namespace: aiops
spec:
  replicas: 1
  selector:
    matchLabels:
      app: aiops-ai-orchestrator
  template:
    metadata:
      labels:
        app: aiops-ai-orchestrator
    spec:
      containers:
        - name: ai-orchestrator
          image: registry.example.com/aiops/aiops-ai-orchestrator:<version>
          imagePullPolicy: IfNotPresent
          env:
            - name: AIOPS_AI_ORCH_ADDR
              value: ":8090"
            - name: AIOPS_AI_ORCH_MODEL_BASE_URL
              value: "https://<模型服务地址>"   # 内网模型网关；服务未内置 SSRF 校验，出站范围靠 NetworkPolicy 约束
            - name: AIOPS_AI_ORCH_MODEL_NAME
              value: "<模型名>"
            - name: AIOPS_AI_ORCH_TIMEOUT_S
              value: "30"
          envFrom:
            - secretRef:
                name: aiops-ai-orchestrator-secret
          ports:
            - containerPort: 8090
          readinessProbe:        # 仅进程存活语义；模型可达性按调用期重试+降级处理
            httpGet:
              path: /healthz
              port: 8090
            periodSeconds: 15
          livenessProbe:
            httpGet:
              path: /healthz
              port: 8090
            periodSeconds: 30
          resources:
            requests:
              cpu: 50m
              memory: 64Mi
            limits:
              cpu: 500m
              memory: 256Mi
---
apiVersion: v1
kind: Service
metadata:
  name: aiops-ai-orchestrator
  namespace: aiops
spec:
  type: ClusterIP          # 内网服务，不经 Ingress 暴露
  selector:
    app: aiops-ai-orchestrator
  ports:
    - port: 8090
      targetPort: 8090
```

部署边界：

- Service 必须保持 `ClusterIP` 且不挂 Ingress——`/api/tool/invoke` 仅受单静态 API Key 保护，暴露公网等于把模型调用能力挂牌。
- 平台 provider 注册 `base_url=http://aiops-ai-orchestrator.aiops.svc.cluster.local:8090`。
- 建议用 NetworkPolicy 限制本服务出站仅到模型网关与 DNS（服务本身无 SSRF 校验，见契约 §9.4 部署注意）。

## 相关文档

- `deployments/README.md`：Compose 与镜像构建说明。
- `ops/migration-contract.md`：迁移 runner 与生产迁移边界。
- `ops/health-contract.md`：`/healthz` 和 `/readyz` 契约。
- `docs/release-checklist.md`：发布前检查清单。
- `docs/acceptance-checklist.md`：主链路验收顺序。
