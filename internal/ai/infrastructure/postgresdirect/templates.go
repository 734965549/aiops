// Package postgresdirect PostgreSQL 只读直连模板采集（证据完备性 P2-2，design §6.4/§11）。
// SQL 是服务端版本化固定模板——不接受任何外部输入拼接，模型与用户都不可指定 SQL。
// 安全姿态：按需连接即用即关（不驻留池）、内核级只读事务、statement_timeout/lock_timeout
// 数据库层 backstop、行数硬顶；账号名只在内存哈希（证据只留 u:/d: 前缀哈希），
// SQL 文本与 queryid 不进证据。
package postgresdirect

// 固定模板 SQL。版本变更必须同步 internal/ai/evidence 的 schema 评审；
// 模板只读系统目录/统计视图，不触碰用户表数据。

// templateHeldLocksV1 空闲事务持有的锁：pg_locks ⋈ pg_stat_activity，
// 对象名经 pg_class 解析（relation 类）；locktype 白名单收敛在关系/事务/咨询类。
const templateHeldLocksV1 = `
SELECT l.pid,
       COALESCE(a.usename, '') AS usename,
       COALESCE(a.datname, '') AS datname,
       l.locktype,
       l.mode AS lock_mode,
       COALESCE(c.relname, '') AS object_name,
       GREATEST(EXTRACT(EPOCH FROM (now() - a.xact_start))::bigint, 0) AS xact_age_seconds,
       (a.state = 'idle in transaction') AS idle_in_transaction,
       (a.backend_xid IS NOT NULL) AS backend_xid_held
FROM pg_locks l
JOIN pg_stat_activity a ON a.pid = l.pid
LEFT JOIN pg_class c ON c.oid = l.relation
WHERE a.state LIKE 'idle in transaction%'
  AND a.backend_type = 'client backend'
  AND l.granted
  AND l.locktype IN ('relation','extend','page','tuple','transactionid','virtualxid','object','advisory')
ORDER BY xact_age_seconds DESC
LIMIT $1`

// templateXactXIDV1 空闲事务 xid 分配状态：已分配 xid 的空闲事务阻止 vacuum
// 可见性推进——长事务危害判定的关键一手事实。
const templateXactXIDV1 = `
SELECT a.pid,
       COALESCE(a.usename, '') AS usename,
       (a.backend_xid IS NOT NULL) AS backend_xid_held,
       GREATEST(EXTRACT(EPOCH FROM (now() - COALESCE(a.xact_start, a.backend_start)))::bigint, 0) AS xact_age_seconds,
       (a.state = 'idle in transaction') AS idle_in_transaction
FROM pg_stat_activity a
WHERE a.state LIKE 'idle in transaction%'
  AND a.backend_type = 'client backend'
ORDER BY xact_age_seconds DESC
LIMIT $1`

// templateStatementsByUserV1 按账号聚合的语句统计：只有聚合计数/耗时/行数，
// queryid 与 SQL 文本不出模板。total_exec_time 需要 PG14+；
// 更老版本或扩展未启用时查询失败，由采集层如实降级为 limitation。
const templateStatementsByUserV1 = `
SELECT r.rolname AS usename,
       sum(s.calls)::bigint AS calls,
       (sum(s.total_exec_time) / 1000.0)::float8 AS total_seconds,
       (sum(s.total_exec_time) / GREATEST(sum(s.calls), 1) / 1000.0)::float8 AS mean_seconds,
       sum(s.rows)::bigint AS rows,
       sum(s.shared_blks_read)::bigint AS shared_blks_read
FROM pg_stat_statements s
JOIN pg_roles r ON r.oid = s.userid
GROUP BY r.rolname
ORDER BY total_seconds DESC
LIMIT $1`

// templateVersions 模板版本与 SQL 的确定性映射。
var templateVersions = map[string]string{
	"held_locks.v1":                templateHeldLocksV1,
	"xact_xid.v1":                  templateXactXIDV1,
	"pg_stat_statements_by_user.v1": templateStatementsByUserV1,
}

// 行数硬顶：模板 LIMIT 与扫描双层封顶一致（防御纵深）；
// 长事务现场的正常量级是个位数到几十，200 已是宽裕上限。
const templateRowCap = 200
