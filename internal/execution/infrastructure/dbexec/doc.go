// Package dbexec 批次 12：database_readonly 平台直连只读 SQL 执行适配。
//
// 安全模型（W2d 评估：与其余执行类型完全不同的独立安全域）：
//
//  1. 只读强制靠**数据库原生 READ ONLY 事务**——非关键词黑名单：
//     postgres/mysql 内核级阻断一切写（含 data-modifying CTE、写函数、
//     SELECT FOR UPDATE）；首词校验仅是 UX 层早期拒绝，不承担安全语义。
//  2. SQL 参数走**驱动级绑定变量**：spec 模板 {name} 命名占位编译为位置参数
//     （postgres $1..$n / mysql ?），arguments 值永不字符串拼接进 SQL 文本——
//     注入在构造上不可能，不依赖任何转义正确性。
//  3. 结果集即敏感数据：三层类型感知脱敏（列类型/列名启发/内容模式）
//     +三层截断（行数/单值字节/总字节）强制。
//
// 如实边界（契约 ops/execution-agent-contract.md §database_readonly）：
//   - postgres dollar-quoted 字符串字面量内的 {name} 会被误替换为位置参数
//     （语义破损非注入——值永不进入文本）；运维诊断 SQL 极少用 dollar-quoting。
//   - mysql read-only 事务允许临时表写（会话级隔离，无跨会话泄露面）。
//   - 账号最小权限仍是纵深必要层：平台强制是第二道，DBA 配发只读角色是第一道。
package dbexec
