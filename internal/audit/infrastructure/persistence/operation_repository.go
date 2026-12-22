// Package persistence 用 GORM 实现 Audit 仓储，映射 audit_operation 表。
package persistence

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"time"

	"github.com/734965549/aiops/internal/audit/domain"
	"github.com/734965549/aiops/pkg/database"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type operationModel struct {
	database.BaseModel
	AuditID      string `gorm:"column:audit_id;type:varchar(36);uniqueIndex;not null"`
	UserID       string `gorm:"column:user_id;type:varchar(36);not null;default:'';index"`
	ResourceType string `gorm:"column:resource_type;type:varchar(64);not null;index:idx_audit_operation_resource,priority:1"`
	ResourceID   string `gorm:"column:resource_id;type:varchar(128);not null;index:idx_audit_operation_resource,priority:2"`
	Action       string `gorm:"column:action;type:varchar(64);not null;index"`
	Payload      []byte `gorm:"column:payload;type:jsonb;not null;default:'{}'::jsonb"`
	IP           string `gorm:"column:ip;type:varchar(64);not null;default:''"`
	UserAgent    string `gorm:"column:user_agent;type:varchar(512);not null;default:''"`
	ChainSeq     int64  `gorm:"column:chain_seq"`
	PrevHash     string `gorm:"column:prev_hash;type:varchar(64);not null;default:''"`
	EntryHash    string `gorm:"column:entry_hash;type:varchar(64);not null;default:''"`
}

func (operationModel) TableName() string { return "audit_operation" }

// OperationAuditRepository GORM 仓储。
type OperationAuditRepository struct {
	db *gorm.DB
}

// NewOperationAuditRepository 创建仓储。
func NewOperationAuditRepository(db *gorm.DB) *OperationAuditRepository {
	return &OperationAuditRepository{db: db}
}

// lockAuditChainAppend 串行化审计哈希链追加：事务级 advisory lock 在提交/回滚时自动释放。
// 仅对当前链尾行 FOR UPDATE 不够：并发事务可同时读到同一链尾（旧行未被更新），
// 各自插入 chain_seq=尾+1 触发唯一索引冲突并丢失审计行（2026-12-22 live 复现）。
// 锁在读取链尾前获取，后到事务等待前者提交后会重新读取新链尾。
func lockAuditChainAppend(tx *gorm.DB) error {
	return tx.Exec("SELECT pg_advisory_xact_lock(hashtext('aiops_audit_operation_chain'))").Error
}

func (r *OperationAuditRepository) Create(ctx context.Context, audit *domain.OperationAudit) error {
	if r == nil || r.db == nil {
		return errors.New("audit repository is not configured")
	}
	if audit == nil {
		return errors.New("audit is nil")
	}
	payload, err := marshalPayload(audit.Payload)
	if err != nil {
		return err
	}
	// 批次 N3 哈希链：事务级 advisory lock 串行化链尾读取与追加，
	// chain_seq=max+1、prev_hash=链尾 entry_hash；链尾行仍保留 FOR UPDATE，
	// 避免保留清理并发删除链尾导致新行引用已删除节点。
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockAuditChainAppend(tx); err != nil {
			return err
		}
		var last operationModel
		prevHash := ""
		nextSeq := int64(1)
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("chain_seq IS NOT NULL").Order("chain_seq DESC").Limit(1).First(&last).Error
		switch {
		case err == nil:
			prevHash = last.EntryHash
			nextSeq = last.ChainSeq + 1
		case errors.Is(err, gorm.ErrRecordNotFound):
			// 链首：prev_hash 空串（存量未链化行不参与，见 ops/audit-contract.md §8）
		default:
			return err
		}
		createdAt := audit.CreatedAt
		if createdAt.IsZero() {
			createdAt = time.Now().UTC()
		}
		// 微秒精度契约：timestamptz 仅保留微秒，落库值必须与哈希输入逐位一致，
		// 否则读回重算失配（2026-12-17 修复；驱动截断/四舍五入语义不再影响一致性）。
		createdAt = createdAt.UTC().Truncate(time.Microsecond)
		entryHash := domain.ComputeEntryHash(audit.ResourceType, audit.ResourceID, audit.Action,
			audit.UserID, audit.Payload, createdAt, prevHash)
		m := operationModel{
			AuditID:      audit.ID,
			UserID:       audit.UserID,
			ResourceType: audit.ResourceType,
			ResourceID:   audit.ResourceID,
			Action:       audit.Action,
			Payload:      payload,
			IP:           audit.IP,
			UserAgent:    audit.UserAgent,
			ChainSeq:     nextSeq,
			PrevHash:     prevHash,
			EntryHash:    entryHash,
		}
		m.CreatedAt = createdAt
		if err := tx.Create(&m).Error; err != nil {
			return database.MapUniqueViolation(err, domain.ErrAlreadyExists)
		}
		audit.CreatedAt = m.CreatedAt
		audit.UpdatedAt = m.UpdatedAt
		audit.ChainSeq = nextSeq
		audit.PrevHash = prevHash
		audit.EntryHash = entryHash
		return nil
	})
}

func (r *OperationAuditRepository) List(ctx context.Context, filter domain.OperationAuditFilter) ([]domain.OperationAudit, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("audit repository is not configured")
	}
	var rows []operationModel
	q := applyAuditFilter(r.db.WithContext(ctx), filter)
	if err := q.Order("created_at DESC, id DESC").Limit(filter.Limit).Offset(filter.Offset).Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]domain.OperationAudit, 0, len(rows))
	for _, row := range rows {
		out = append(out, toOperationDomain(&row))
	}
	return out, nil
}

// DeleteOlderThan 删除早于 cutoff 的行，单批最多 limit 条（批次 N3c 保留 worker）。
// 返回删除条数与是否可能还有更多。注意：该操作绕过 GORM hook 属预期（硬删除无 updated_at 语义）。
func (r *OperationAuditRepository) DeleteOlderThan(ctx context.Context, cutoff time.Time, limit int) (int, bool, error) {
	if r == nil || r.db == nil {
		return 0, false, errors.New("audit repository is not configured")
	}
	// 分批删除避免长事务：先取本批主键再删。
	var ids []int64
	if err := r.db.WithContext(ctx).Model(&operationModel{}).
		Where("created_at < ?", cutoff).Order("id ASC").Limit(limit).Pluck("id", &ids).Error; err != nil {
		return 0, false, err
	}
	if len(ids) == 0 {
		return 0, false, nil
	}
	if err := r.db.WithContext(ctx).Where("id IN ?", ids).Delete(&operationModel{}).Error; err != nil {
		return 0, false, err
	}
	return len(ids), len(ids) >= limit, nil
}

// ListOlderThan 按 id 升序返回 created_at 早于 cutoff 的行（批次 W1c 归档导出）。
func (r *OperationAuditRepository) ListOlderThan(ctx context.Context, cutoff time.Time, limit int) ([]domain.OperationAudit, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("audit repository is not configured")
	}
	var rows []operationModel
	if err := r.db.WithContext(ctx).Where("created_at < ?", cutoff).
		Order("id ASC").Limit(limit).Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]domain.OperationAudit, 0, len(rows))
	for i := range rows {
		out = append(out, toOperationDomain(&rows[i]))
	}
	return out, nil
}

// DeleteByAuditIDs 按业务 audit_id 精确删除（批次 W1c：归档导出后的删除步）。
// 只删除已归档的确切行——即使并发出现意外补写也不存在"删了没归档"的窗口。
// 硬删除绕过 GORM hook 属预期（无 updated_at 语义），同 DeleteOlderThan。
func (r *OperationAuditRepository) DeleteByAuditIDs(ctx context.Context, auditIDs []string) (int, error) {
	if r == nil || r.db == nil {
		return 0, errors.New("audit repository is not configured")
	}
	if len(auditIDs) == 0 {
		return 0, nil
	}
	res := r.db.WithContext(ctx).Where("audit_id IN ?", auditIDs).Delete(&operationModel{})
	if res.Error != nil {
		return 0, res.Error
	}
	return int(res.RowsAffected), nil
}

// ListChained 按 chain_seq 升序返回已链化条目（校验扫描用）；limit<=0 表示不限。
func (r *OperationAuditRepository) ListChained(ctx context.Context, afterSeq int64, limit int) ([]domain.OperationAudit, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("audit repository is not configured")
	}
	var rows []operationModel
	q := r.db.WithContext(ctx).Where("chain_seq IS NOT NULL AND chain_seq > ?", afterSeq).
		Order("chain_seq ASC")
	if limit > 0 {
		q = q.Limit(limit)
	}
	if err := q.Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]domain.OperationAudit, 0, len(rows))
	for i := range rows {
		out = append(out, toOperationDomain(&rows[i]))
	}
	return out, nil
}

// ListUnchained 按 id 升序返回未链化存量行（回填用）；limit<=0 表示不限。
func (r *OperationAuditRepository) ListUnchained(ctx context.Context, afterID int64, limit int) ([]domain.OperationAudit, int64, error) {
	if r == nil || r.db == nil {
		return nil, 0, errors.New("audit repository is not configured")
	}
	var rows []operationModel
	q := r.db.WithContext(ctx).Where("chain_seq IS NULL AND id > ?", afterID).Order("id ASC")
	if limit > 0 {
		q = q.Limit(limit)
	}
	if err := q.Find(&rows).Error; err != nil {
		return nil, 0, err
	}
	out := make([]domain.OperationAudit, 0, len(rows))
	var lastID int64
	for i := range rows {
		out = append(out, toOperationDomain(&rows[i]))
		lastID = rows[i].ID
	}
	return out, lastID, nil
}

// BackfillChain 事务内为一批存量行分配链序并写回哈希（幂等：chain_seq 已存在则跳过）。
// rows 必须按 id 升序传入；链序接续当前链尾。返回回填条数。
func (r *OperationAuditRepository) BackfillChain(ctx context.Context, auditIDs []string) (int, error) {
	if r == nil || r.db == nil {
		return 0, errors.New("audit repository is not configured")
	}
	if len(auditIDs) == 0 {
		return 0, nil
	}
	filled := 0
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockAuditChainAppend(tx); err != nil {
			return err
		}
		var last operationModel
		prevHash := ""
		nextSeq := int64(1)
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("chain_seq IS NOT NULL").Order("chain_seq DESC").Limit(1).First(&last).Error
		switch {
		case err == nil:
			prevHash = last.EntryHash
			nextSeq = last.ChainSeq + 1
		case errors.Is(err, gorm.ErrRecordNotFound):
		default:
			return err
		}
		for _, auditID := range auditIDs {
			var row operationModel
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
				Where("audit_id = ?", auditID).First(&row).Error; err != nil {
				return err
			}
			if row.ChainSeq != 0 {
				continue
			}
			payload := map[string]any{}
			_ = json.Unmarshal(row.Payload, &payload)
			entryHash := domain.ComputeEntryHash(row.ResourceType, row.ResourceID, row.Action,
				row.UserID, payload, row.CreatedAt, prevHash)
			row.ChainSeq = nextSeq
			row.PrevHash = prevHash
			row.EntryHash = entryHash
			if err := tx.Save(&row).Error; err != nil {
				return err
			}
			prevHash = entryHash
			nextSeq++
			filled++
		}
		return nil
	})
	return filled, err
}

// RechainRows 单事务批量写回重链哈希（audit-verify -repair 配套，2026-12-17）。
// 只更新 prev_hash/entry_hash 两列，updated_at 由 GORM hook 自动维护；
// 行已不存在（并发保留清理）跳过计数、不作为错误。返回实际写回行数。
// 幂等：重算哈希是确定性函数，重复执行结果相同，崩溃后可安全重跑。
func (r *OperationAuditRepository) RechainRows(ctx context.Context, updates []domain.ChainUpdate) (int, error) {
	if r == nil || r.db == nil {
		return 0, errors.New("audit repository is not configured")
	}
	if len(updates) == 0 {
		return 0, nil
	}
	written := 0
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockAuditChainAppend(tx); err != nil {
			return err
		}
		for _, u := range updates {
			if u.AuditID == "" {
				return errors.New("chain update audit_id is empty")
			}
			// map 形式 Updates 会触发 BeforeUpdate hook，但 hook 写在模型实例上的
			// UpdatedAt 不会进入 map 推导出的 SET 子句，因此 updated_at 在此显式维护。
			res := tx.Model(&operationModel{}).Where("audit_id = ?", u.AuditID).
				Updates(map[string]any{
					"prev_hash":  u.PrevHash,
					"entry_hash": u.EntryHash,
					"updated_at": time.Now(),
				})
			if res.Error != nil {
				return res.Error
			}
			written += int(res.RowsAffected)
		}
		return nil
	})
	return written, err
}

func (r *OperationAuditRepository) Count(ctx context.Context, filter domain.OperationAuditFilter) (int64, error) {
	if r == nil || r.db == nil {
		return 0, errors.New("audit repository is not configured")
	}
	var n int64
	q := applyAuditFilter(r.db.WithContext(ctx).Model(&operationModel{}), filter)
	if err := q.Count(&n).Error; err != nil {
		return 0, err
	}
	return n, nil
}

// StreamExport 键集分页流式扫描（批次 F6a 服务端全量导出）。
// 排序与列表 API 一致（created_at DESC, id DESC）；游标 (created_at, id) 行值比较——
// offset 分页在导出期间遇并发写入会行移/重复，键集语义只含游标前已存在行。
// consume 返回错误即终止扫描并透传；每批重新查询，内存有界。
func (r *OperationAuditRepository) StreamExport(ctx context.Context, filter domain.OperationAuditFilter, batchSize int, consume func(batch []domain.OperationAudit) error) error {
	if r == nil || r.db == nil {
		return errors.New("audit repository is not configured")
	}
	if batchSize <= 0 {
		batchSize = 500
	}
	var cursorCreatedAt time.Time
	var cursorID int64
	first := true
	for {
		q := applyAuditFilter(r.db.WithContext(ctx), filter)
		if !first {
			q = q.Where("(created_at, id) < (?, ?)", cursorCreatedAt, cursorID)
		}
		var rows []operationModel
		if err := q.Order("created_at DESC, id DESC").Limit(batchSize).Find(&rows).Error; err != nil {
			return err
		}
		if len(rows) == 0 {
			return nil
		}
		batch := make([]domain.OperationAudit, 0, len(rows))
		for i := range rows {
			batch = append(batch, toOperationDomain(&rows[i]))
		}
		if err := consume(batch); err != nil {
			return err
		}
		if len(rows) < batchSize {
			return nil
		}
		last := rows[len(rows)-1]
		cursorCreatedAt = last.CreatedAt
		cursorID = last.ID
		first = false
	}
}

func applyAuditFilter(q *gorm.DB, filter domain.OperationAuditFilter) *gorm.DB {
	if v := strings.TrimSpace(filter.ResourceType); v != "" {
		q = q.Where("resource_type = ?", v)
	}
	if v := strings.TrimSpace(filter.ResourceID); v != "" {
		q = q.Where("resource_id = ?", v)
	}
	if v := strings.TrimSpace(filter.UserID); v != "" {
		q = q.Where("user_id = ?", v)
	}
	if v := strings.TrimSpace(filter.Action); v != "" {
		q = q.Where("action = ?", v)
	}
	if v := strings.TrimSpace(filter.TraceID); v != "" {
		q = q.Where("payload->>'trace_id' = ?", v)
	}
	return q
}

func marshalPayload(payload map[string]any) ([]byte, error) {
	if payload == nil {
		payload = map[string]any{}
	}
	return json.Marshal(payload)
}

func toOperationDomain(m *operationModel) domain.OperationAudit {
	if m == nil {
		return domain.OperationAudit{}
	}
	out := domain.OperationAudit{
		ID: m.AuditID, UserID: m.UserID, ResourceType: m.ResourceType,
		ResourceID: m.ResourceID, Action: m.Action, IP: m.IP, UserAgent: m.UserAgent,
		CreatedAt: m.CreatedAt, UpdatedAt: m.UpdatedAt,
		ChainSeq: m.ChainSeq, PrevHash: m.PrevHash, EntryHash: m.EntryHash,
	}
	_ = json.Unmarshal(m.Payload, &out.Payload)
	if out.Payload == nil {
		out.Payload = map[string]any{}
	}
	return out
}
