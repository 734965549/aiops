package application

import (
	"context"
)

// dbexec_port.go 批次 12：database_readonly 平台直连只读 SQL 执行的应用层端口。
// 实现位于 internal/execution/infrastructure/dbexec（编译/脱敏/执行器）。
// 与 cloudrun_port/kubeexec_port 同范式——端口类型全在本层定义。

// DBDialect 目标引擎方言——由 integration 账号 provider 类型派生。
type DBDialect string

const (
	DBDialectPostgreSQL DBDialect = "postgresql"
	DBDialectMySQL      DBDialect = "mysql"
)

// DBConnCredential 凭据解析后的数据库连接材料。
// 密码仅内存瞬态，禁止入日志/审计/步骤 output/错误文案。
type DBConnCredential struct {
	Dialect  DBDialect
	Host     string
	Port     int
	Database string
	Username string
	Password string
	SSLMode  string
}

// DBExecInput 一次只读执行的输入——SQLTemplate 含 {name} 命名占位，
// Arguments 为绑定值（驱动级绑定，永不字符串拼接进 SQL 文本）。
type DBExecInput struct {
	Credential     *DBConnCredential
	SQLTemplate    string
	Arguments      map[string]any
	TimeoutSeconds int
}

// DBExecOutcome 执行结果元数据；行内容经 emit 流式输出不聚合于此。
type DBExecOutcome struct {
	Rows      int
	Truncated bool
}

// DBExecErrorKind 执行错误分类——worker 据此写失败语义与审计。
type DBExecErrorKind string

const (
	// DBExecErrReadOnlyViolation 只读强制真实触发（内核级拦截写意图）——
	// 高审计价值：说明有人尝试借只读通道执行写操作。
	DBExecErrReadOnlyViolation DBExecErrorKind = "read_only_violation"
	DBExecErrCompile           DBExecErrorKind = "compile" // 模板/参数/首词校验失败（永久，不重试）
	DBExecErrConnect           DBExecErrorKind = "connect"
	DBExecErrTimeout           DBExecErrorKind = "timeout"
	DBExecErrQuery             DBExecErrorKind = "query"
)

// DBExecError 分类执行错误。
type DBExecError struct {
	Kind    DBExecErrorKind
	Message string
}

func (e *DBExecError) Error() string { return e.Message }

// DBExecClient 只读执行端口——emit 逐行消费结构化 JSON 行。
type DBExecClient interface {
	ExecuteReadOnly(ctx context.Context, in DBExecInput, emit func(line string) error) (*DBExecOutcome, error)
}

// DBCredentialResolver 按 integration 账号解析数据库连接材料（fail-closed 链）。
type DBCredentialResolver interface {
	ResolveDatabase(ctx context.Context, accountID string) (*DBConnCredential, error)
}
