// Package elasticsearch Elasticsearch/OpenSearch 日志后端的只读观测适配（批次 7d）。
//
// 与 loki/signoz/prometheus 同语义：配置凭证的账号走真实 HTTP API
// （POST /<index>/_search，query DSL），未配置凭证的账号回退 fake scaffold
// （数据自带 fake=true 标签）。仅实现 LogSearchPort——ES 在本平台只承担日志能力。
//
// 凭据材料口径（与 integration checker 一致，契约 §4.1/§5.2.2）：
//   - base_url：ES 服务地址（必填）；
//   - index：索引模式（可选，默认 logs-*；避免 * 全索引误扫）；
//   - api_key：原生 ES ApiKey（Authorization: ApiKey 头，优先级最高）；
//   - api_token/access_token：Bearer 令牌（代理/托管形态）；
//   - access_key/secret_key：basic auth 用户名/密码（ak_sk 语义复用）；
//
// 密钥材料只在请求头内使用，禁止写入日志、证据或响应。
package elasticsearch
