// Package loki Grafana Loki 日志后端的只读观测适配（批次 7c）。
//
// 与 prometheus/signoz 同语义：配置凭证的账号走真实 HTTP API
// （GET /loki/api/v1/query_range，LogQL 查询），未配置凭证的账号回退 fake scaffold
// （数据自带 fake=true 标签）。仅实现 LogSearchPort——Loki 不承担指标/链路/拓扑能力。
//
// 凭据材料口径（与 integration checker 一致）：
//   - base_url：Loki 服务地址（必填，网关或直读路径均可）；
//   - api_token/access_token：可选 Bearer 令牌；
//   - access_key/secret_key：可选 basic auth 用户名/密码（ak_sk 认证类型的语义复用，
//     常见于 nginx/反向代理 basic auth 前置的 Loki 部署）；
//   - org_id：可选 X-Scope-OrgID 头（多租户 Loki）。
//
// 令牌与密码只在请求头内使用，禁止写入日志、证据或响应。
package loki
