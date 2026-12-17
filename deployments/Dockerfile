# 多阶段构建：第一阶段编译 Go 二进制，第二阶段运行轻量镜像。

FROM golang:1.26-alpine AS builder
WORKDIR /workspace
ENV GOPROXY=https://goproxy.cn,direct
# 优先复制 go.mod / go.sum 以充分利用 layer 缓存。
COPY go.mod go.sum ./
RUN go mod download

COPY . .

ARG VERSION=dev
ARG COMMIT=none
ARG BUILD_AT=unknown

ENV CGO_ENABLED=0 GOOS=linux

RUN go build -trimpath \
    -ldflags "-s -w \
      -X 'github.com/734965549/aiops/internal/version.Version=${VERSION}' \
      -X 'github.com/734965549/aiops/internal/version.Commit=${COMMIT}' \
      -X 'github.com/734965549/aiops/internal/version.BuildAt=${BUILD_AT}'" \
    -o /out/aiops-api ./cmd/api && \
    go build -trimpath \
    -ldflags "-s -w \
      -X 'github.com/734965549/aiops/internal/version.Version=${VERSION}' \
      -X 'github.com/734965549/aiops/internal/version.Commit=${COMMIT}' \
      -X 'github.com/734965549/aiops/internal/version.BuildAt=${BUILD_AT}'" \
    -o /out/aiops-migrate ./cmd/migrate

FROM alpine:3.21
# wget 用于 HEALTHCHECK；tini 用于正确转发 SIGTERM 给 Go 进程触发优雅退出。
RUN sed -i 's#https\?://dl-cdn.alpinelinux.org#https://mirrors.aliyun.com#g' /etc/apk/repositories && \
    apk --no-cache add ca-certificates tzdata wget tini && \
    cp /usr/share/zoneinfo/Asia/Shanghai /etc/localtime && \
    echo "Asia/Shanghai" > /etc/timezone && \
    addgroup -S aiops && adduser -S -G aiops aiops

WORKDIR /app
COPY --from=builder /out/aiops-api /app/aiops-api
COPY --from=builder /out/aiops-migrate /app/aiops-migrate
COPY migrations /app/migrations
# 工单附件 v1 使用单实例本地磁盘。预建目录并交给运行用户，命名卷首次挂载时可继承属主。
RUN mkdir -p /data/ticket-attachments && chown -R aiops:aiops /data

USER aiops

EXPOSE 8080

# 容器内默认健康检查：/readyz 须返回 data.status=ready（含 DB/迁移/Redis 等依赖）。
HEALTHCHECK --interval=15s --timeout=5s --start-period=30s --retries=5 \
  CMD wget -qO- http://127.0.0.1:8080/readyz | grep -q '"status":"ready"' || exit 1

ENTRYPOINT ["/sbin/tini", "--", "/app/aiops-api"]
