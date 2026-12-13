package application

import (
	"context"
	"encoding/json"
	"time"

	aievidence "github.com/734965549/aiops/internal/ai/evidence"
	"github.com/734965549/aiops/pkg/logger"
	"github.com/google/uuid"
)

// PostgreSQL 只读直连采集编排（证据完备性 P2-2，design §6.4/§11）。
// 触发边界：只在告警触发取证链执行（evidence_collect worker），
// 交互式/Agent Loop 不暴露——本服务没有任何用户身份参数，
// 目标坐标完全由入队冻结的告警标签推导，凭据解析按实例坐标进行。

type PostgresHeldLocksEvidenceResult = aievidence.PostgresHeldLocksEvidenceResult

const PostgresHeldLocksSchemaV1 = aievidence.PostgresHeldLocksEvidenceSchemaV1

// DBDirectConnCredential 是解析出的连接材料；Password 只在内存短暂存在。
type DBDirectConnCredential struct {
	CredentialID string
	Host         string
	Port         int
	DBName       string
	Username     string
	Password     string
}

// DBDirectCredentialPort 直连凭据解析端口（装配层组合 asset 仓储 + Integration Vault）。
type DBDirectCredentialPort interface {
	// ResolveForInstance 解析启用中的凭据并解密口令；未登记返回 (nil, nil)。
	ResolveForInstance(ctx context.Context, accountID, instanceID string) (*DBDirectConnCredential, error)
	// HasCredential 是否已登记启用且含口令（覆盖度缺口判定用，不解密）。
	HasCredential(ctx context.Context, accountID, instanceID string) bool
	// TryMarkCollected 每实例频率上限的原子 check-and-set；false 表示频率受限。
	TryMarkCollected(ctx context.Context, credentialID string, cutoff, now time.Time) (bool, error)
}

// PostgresDirectConnInput 模板采集连接输入。
type PostgresDirectConnInput struct {
	Host     string
	Port     int
	DBName   string
	Username string
	Password string
}

// PostgresDirectTemplateOutcome 模板采集出站结果。
type PostgresDirectTemplateOutcome struct {
	HeldLocks        []aievidence.HeldLockRow
	XactXIDs         []aievidence.XactXIDRow
	StatementsByUser []aievidence.StatementsByUserRow
	Executed         []string
	StatementsAbsent bool
	Truncated        bool
	TemplateErrors   map[string]string
}

// PostgresDirectTemplatesPort 固定模板采集端口（infra postgresdirect 实现）。
// 返回 error 仅用于连接级失败；模板级失败在 Outcome.TemplateErrors 分类表达。
type PostgresDirectTemplatesPort interface {
	Collect(ctx context.Context, input PostgresDirectConnInput) (*PostgresDirectTemplateOutcome, error)
}

// PostgresDirectCollectService 直连采集编排：凭据解析 → 频率闸门 → 模板采集 → 证据成形。
// 不持久化——定稿落库由 finalizePostgresHeldLocksEvidence 在调用链完成（与其他证据同口径）。
type PostgresDirectCollectService struct {
	credentials DBDirectCredentialPort
	templates   PostgresDirectTemplatesPort
	minInterval time.Duration
	now         func() time.Time
}

func NewPostgresDirectCollectService(credentials DBDirectCredentialPort, templates PostgresDirectTemplatesPort, minInterval time.Duration) *PostgresDirectCollectService {
	if minInterval <= 0 {
		minInterval = 10 * time.Minute
	}
	return &PostgresDirectCollectService{credentials: credentials, templates: templates, minInterval: minInterval, now: time.Now}
}

// Collect 对告警冻结坐标执行一次直连采集。业务结果全部经返回值表达（无 error）：
// 未登记/频率受限/功能关闭都是 skipped+limitation 语义而非错误。
func (s *PostgresDirectCollectService) Collect(ctx context.Context, query PostgresEvidenceQuery) *PostgresHeldLocksEvidenceResult {
	result := &PostgresHeldLocksEvidenceResult{SchemaVersion: PostgresHeldLocksSchemaV1}
	if s == nil || s.credentials == nil || s.templates == nil {
		result.Status = EvidenceStatusSkipped
		result.Reason = "postgres direct collector is not configured"
		result.Limitations = append(result.Limitations, aievidence.LimitationDirectDisabled)
		return result
	}
	credential, err := s.credentials.ResolveForInstance(ctx, query.AccountID, query.InstanceID)
	if err != nil {
		logger.From(ctx).Warn("postgres direct credential resolve failed", logger.Error(err))
		result.Status = EvidenceStatusError
		result.Reason = "credential resolution failed"
		return result
	}
	if credential == nil {
		result.Status = EvidenceStatusSkipped
		result.Reason = "no direct credential registered for instance"
		result.Limitations = append(result.Limitations, aievidence.LimitationDirectCredentialNotConfigured)
		return result
	}
	now := s.now().UTC()
	allowed, err := s.credentials.TryMarkCollected(ctx, credential.CredentialID, now.Add(-s.minInterval), now)
	if err != nil {
		// 频率闸门查询失败时不放行：fail-closed 防止无上限重复连接数据库（与作业频率同口径）。
		logger.From(ctx).Warn("postgres direct frequency gate failed", logger.Error(err))
		result.Status = EvidenceStatusSkipped
		result.Reason = "frequency check failed"
		result.Limitations = append(result.Limitations, aievidence.LimitationDirectFrequencyLimited)
		return result
	}
	if !allowed {
		result.Status = EvidenceStatusSkipped
		result.Reason = "per-instance frequency limited"
		result.Limitations = append(result.Limitations, aievidence.LimitationDirectFrequencyLimited)
		return result
	}
	outcome, err := s.templates.Collect(ctx, PostgresDirectConnInput{
		Host: credential.Host, Port: credential.Port, DBName: credential.DBName,
		Username: credential.Username, Password: credential.Password,
	})
	credential.Password = ""
	if err != nil {
		result.Status = EvidenceStatusError
		result.Reason = "direct connection failed"
		return result
	}
	if outcome == nil {
		result.Status = EvidenceStatusError
		result.Reason = "empty direct collect outcome"
		return result
	}
	result.HeldLocks = outcome.HeldLocks
	result.XactXIDs = outcome.XactXIDs
	result.StatementsByUser = outcome.StatementsByUser
	result.TemplatesExecuted = outcome.Executed
	result.Truncated = outcome.Truncated
	if outcome.StatementsAbsent {
		result.Limitations = append(result.Limitations, aievidence.LimitationDirectStatementsNotEnabled)
	}
	if len(outcome.TemplateErrors) > 0 {
		result.Limitations = append(result.Limitations, aievidence.LimitationDirectPartialTemplates)
		for template, class := range outcome.TemplateErrors {
			result.CollectionErrors = append(result.CollectionErrors, template+": "+class)
		}
	}
	if len(outcome.Executed) == 0 {
		result.Status = EvidenceStatusError
		result.Reason = "all direct templates failed"
		return result
	}
	result.Status = EvidenceStatusOK
	return result
}

// finalizePostgresHeldLocksEvidence 定稿直连证据：补齐元数据、签发 evidence_id
// 并 fail-closed 落库——与其他维度证据同一独立快照语义（未落库不进模型）。
func finalizePostgresHeldLocksEvidence(ctx context.Context, store PostgresEvidenceStore, query PostgresEvidenceQuery, in *PostgresHeldLocksEvidenceResult, maxBytes int) *PostgresHeldLocksEvidenceResult {
	if in == nil {
		return nil
	}
	out := *in
	out.HeldLocks = append([]aievidence.HeldLockRow(nil), in.HeldLocks...)
	out.XactXIDs = append([]aievidence.XactXIDRow(nil), in.XactXIDs...)
	out.StatementsByUser = append([]aievidence.StatementsByUserRow(nil), in.StatementsByUser...)
	out.TemplatesExecuted = append([]string(nil), in.TemplatesExecuted...)
	out.Limitations = append([]string(nil), in.Limitations...)
	out.CollectionErrors = append([]string(nil), in.CollectionErrors...)
	preparePostgresDimensionMetadata(ctx, &out.TraceID, &out.ResourceID, &out.InstanceID, &out.WindowStart, &out.WindowEnd, &out.CollectedAt, query)
	if out.SchemaVersion == "" {
		out.SchemaVersion = PostgresHeldLocksSchemaV1
	}
	if out.Status != EvidenceStatusOK {
		out.HeldLocks, out.XactXIDs, out.StatementsByUser = nil, nil, nil
		out.RetainedCount, out.EvidenceID = 0, ""
		return &out
	}
	out.EvidenceID = "ev-" + uuid.NewString()
	out.OriginalCount = len(out.HeldLocks) + len(out.XactXIDs) + len(out.StatementsByUser)
	out.RetainedCount = out.OriginalCount
	if maxBytes > 0 {
		if raw, err := json.Marshal(&out); err == nil && len(raw) > maxBytes {
			// 直连证据天然行数封顶（模板 200 行）；超限只可能是异常膨胀——
			// 截尾 held_locks 保留 xid/统计（诊断价值密度更高）。
			for len(out.HeldLocks) > 20 {
				out.HeldLocks = out.HeldLocks[:len(out.HeldLocks)-20]
				out.Truncated = true
				if raw, err := json.Marshal(&out); err == nil && len(raw) <= maxBytes {
					break
				}
			}
			out.RetainedCount = len(out.HeldLocks) + len(out.XactXIDs) + len(out.StatementsByUser)
		}
	}
	if store == nil {
		return failPostgresHeldLocksEvidence(&out, "postgres_held_locks_snapshot_store_disabled")
	}
	if err := store.SavePostgresHeldLocks(ctx, query, &out); err != nil {
		logger.From(ctx).Warn("postgres held locks evidence snapshot persist failed",
			logger.String("evidence_id", out.EvidenceID), logger.Error(err))
		return failPostgresHeldLocksEvidence(&out, "postgres_held_locks_snapshot_persist_failed")
	}
	return &out
}

func failPostgresHeldLocksEvidence(in *PostgresHeldLocksEvidenceResult, reason string) *PostgresHeldLocksEvidenceResult {
	in.Status, in.Reason = EvidenceStatusError, reason
	in.HeldLocks, in.XactXIDs, in.StatementsByUser = nil, nil, nil
	in.RetainedCount, in.EvidenceID = 0, ""
	return in
}
