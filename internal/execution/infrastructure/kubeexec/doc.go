// Package kubeexec 批次 11：kubernetes_pod 平台直连执行适配。
//
// 自实现 WebSocket exec 协议（v4.channel.k8s.io 信道复用）+最小 kubeconfig 解析，
// 决策记录（docs/execution-agent-evolution-evaluation.md W2d/批次 11 计划）：
// 不引入 client-go——依赖面（~50 传递依赖+版本矩阵）相对 v1 静态 kubeconfig
// 场景投入产出比低；协议边缘案例由本包测试钉扎。
//
// 如实边界（契约 ops/execution-agent-contract.md §kubeexec）：
//   - kubeconfig 仅支持静态形态：client-certificate-data/client-key-data、
//     token、username/password；exec-plugin/oidc/gcp/azure/aws auth-provider 不支持。
//   - 多 context 取 current-context；多 cluster/user 按 binding 解析，不做合并猜谜。
//   - 凭据明文只在内存与 Vault 加密存储存在，永不入日志。
package kubeexec
