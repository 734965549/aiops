package persistence

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/alert/domain"
	"github.com/734965549/aiops/pkg/database"
	"gorm.io/gorm"
)

// alertModel 对应 alert_alert 表；业务主键为 alert_id，与自增 id 分离。
type alertModel struct {
	database.BaseModel
	AlertID         string     `gorm:"column:alert_id;type:varchar(36);uniqueIndex;not null"`
	ExternalID      string     `gorm:"column:external_id;type:varchar(128);not null;default:''"`
	Source          string     `gorm:"column:source;type:varchar(64);not null"`
	SourceID        string     `gorm:"column:source_id;type:varchar(64);not null;default:'';index:idx_alert_source_external,priority:1"`
	SourceName      string     `gorm:"column:source_name;type:varchar(128);not null;default:''"`
	Fingerprint     string     `gorm:"column:fingerprint;type:varchar(128);not null;default:''"`
	DedupKey        string     `gorm:"column:dedup_key;type:varchar(128);not null"`
	LifecycleSeq    int        `gorm:"column:lifecycle_seq;not null;default:1"`
	Name            string     `gorm:"column:name;type:varchar(255);not null"`
	Summary         string     `gorm:"column:summary;type:varchar(512);not null;default:''"`
	Description     string     `gorm:"column:description;type:text;not null;default:''"`
	Severity        string     `gorm:"column:severity;type:varchar(16);not null;index:idx_alert_status_severity_last_seen,priority:2"`
	Status          string     `gorm:"column:status;type:varchar(32);not null;index:idx_alert_status_severity_last_seen,priority:1"`
	RuleID          string     `gorm:"column:rule_id;type:varchar(128);not null;default:''"`
	RuleName        string     `gorm:"column:rule_name;type:varchar(255);not null;default:''"`
	BusinessLine    string     `gorm:"column:business_line;type:varchar(128);not null;default:''"`
	Environment     string     `gorm:"column:environment;type:varchar(64);not null;default:''"`
	ApplicationID   string     `gorm:"column:application_id;type:varchar(36);not null;default:''"`
	ApplicationName string     `gorm:"column:application_name;type:varchar(128);not null;default:''"`
	ResourceID      string     `gorm:"column:resource_id;type:varchar(36);not null;default:''"`
	ResourceType    string     `gorm:"column:resource_type;type:varchar(64);not null;default:''"`
	ResourceName    string     `gorm:"column:resource_name;type:varchar(255);not null;default:''"`
	OwnerUserID     string     `gorm:"column:owner_user_id;type:varchar(36);not null;default:''"`
	AssigneeUserID  string     `gorm:"column:assignee_user_id;type:varchar(36);not null;default:''"`
	Labels          []byte     `gorm:"column:labels;type:jsonb;not null;default:'{}'::jsonb"`
	Annotations     []byte     `gorm:"column:annotations;type:jsonb;not null;default:'{}'::jsonb"`
	OccurrenceCount int        `gorm:"column:occurrence_count;not null;default:1"`
	FirstSeenAt     time.Time  `gorm:"column:first_seen_at;not null"`
	LastSeenAt      time.Time  `gorm:"column:last_seen_at;not null;index:idx_alert_status_severity_last_seen,priority:3"`
	RecoveredAt     *time.Time `gorm:"column:recovered_at"`
	AcknowledgedAt  *time.Time `gorm:"column:acknowledged_at"`
	ClosedAt        *time.Time `gorm:"column:closed_at"`
	SilencedUntil   *time.Time `gorm:"column:silenced_until"`
	// AssetBackfillAt 记录历史告警归属持久化回填尝试时间；NULL 表示尚未尝试。
	AssetBackfillAt *time.Time `gorm:"column:asset_backfill_at"`
}

func (alertModel) TableName() string { return "alert_alert" }

// AlertRepository 告警主记录 GORM 仓储。
type AlertRepository struct {
	db *gorm.DB
}

// NewAlertRepository 创建告警仓储。
func NewAlertRepository(db *gorm.DB) *AlertRepository {
	return &AlertRepository{db: db}
}

// Create 插入告警并回填 created_at/updated_at。
func (r *AlertRepository) Create(ctx context.Context, alert *domain.Alert) error {
	if r == nil || r.db == nil {
		return errors.New("alert repository is not configured")
	}
	if alert == nil {
		return errors.New("alert is nil")
	}
	m, err := toAlertModel(alert)
	if err != nil {
		return err
	}
	if err := r.db.WithContext(ctx).Create(m).Error; err != nil {
		return database.MapUniqueViolation(err, domain.ErrAlreadyExists)
	}
	fillAlertFromModel(alert, m)
	return nil
}

// Update 按 alert_id 更新告警字段。
func (r *AlertRepository) Update(ctx context.Context, alert *domain.Alert) error {
	if r == nil || r.db == nil {
		return errors.New("alert repository is not configured")
	}
	if alert == nil {
		return errors.New("alert is nil")
	}
	m, err := toAlertModel(alert)
	if err != nil {
		return err
	}
	// map 更新而非 struct 更新（批次 L5b 修复）：GORM struct Updates 跳过零值字段——
	// silenced_until 归 nil（unsilence/外部恢复/静默到期三路径）、recovered_at 归 nil、
	// assignee 清空等此前全部静默不入 SET 子句，updated_at 自动刷新使 RowsAffected=1
	// 造成成功假象（P0 主链路元数据腐蚀）。map 键全量入 SET，零值语义可持久化；
	// updated_at 由 GORM AutoUpdateTime 约定自动追加。
	res := r.db.WithContext(ctx).Model(&alertModel{}).Where("alert_id = ?", alert.ID).Updates(map[string]any{
		"external_id":      m.ExternalID,
		"source":           m.Source,
		"source_id":        m.SourceID,
		"source_name":      m.SourceName,
		"fingerprint":      m.Fingerprint,
		"dedup_key":        m.DedupKey,
		"lifecycle_seq":    m.LifecycleSeq,
		"name":             m.Name,
		"summary":          m.Summary,
		"description":      m.Description,
		"severity":         m.Severity,
		"status":           m.Status,
		"rule_id":          m.RuleID,
		"rule_name":        m.RuleName,
		"business_line":    m.BusinessLine,
		"environment":      m.Environment,
		"application_id":   m.ApplicationID,
		"application_name": m.ApplicationName,
		"resource_id":      m.ResourceID,
		"resource_type":    m.ResourceType,
		"resource_name":    m.ResourceName,
		"owner_user_id":    m.OwnerUserID,
		"assignee_user_id": m.AssigneeUserID,
		"labels":           m.Labels,
		"annotations":      m.Annotations,
		"occurrence_count": m.OccurrenceCount,
		"first_seen_at":    m.FirstSeenAt,
		"last_seen_at":     m.LastSeenAt,
		"recovered_at":     m.RecoveredAt,
		"acknowledged_at":  m.AcknowledgedAt,
		"closed_at":        m.ClosedAt,
		"silenced_until":   m.SilencedUntil,
	})
	if res.Error != nil {
		return database.MapUniqueViolation(res.Error, domain.ErrAlreadyExists)
	}
	if res.RowsAffected == 0 {
		return domain.ErrNotFound
	}
	row, err := r.getModelByID(ctx, alert.ID)
	if err != nil {
		return err
	}
	fillAlertFromModel(alert, row)
	return nil
}

func (r *AlertRepository) GetByID(ctx context.Context, alertID string) (*domain.Alert, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("alert repository is not configured")
	}
	row, err := r.getModelByID(ctx, alertID)
	if err != nil {
		return nil, err
	}
	out := toAlertDomain(row)
	return &out, nil
}

// FindActiveByDedupKey 查找 status <> closed 的最新 lifecycle 记录。
func (r *AlertRepository) FindActiveByDedupKey(ctx context.Context, sourceID, dedupKey string) (*domain.Alert, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("alert repository is not configured")
	}
	var row alertModel
	err := r.db.WithContext(ctx).
		Where("source_id = ? AND dedup_key = ? AND status <> ?", sourceID, dedupKey, string(domain.StatusClosed)).
		Order("lifecycle_seq DESC").
		First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, domain.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	out := toAlertDomain(&row)
	return &out, nil
}

// FindLatestByDedupKey 查找 dedup_key 下最新 lifecycle 记录（含 closed），
// 供拉取式接入阻止旧 firing 重开已恢复/关闭的告警。
func (r *AlertRepository) FindLatestByDedupKey(ctx context.Context, sourceID, dedupKey string) (*domain.Alert, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("alert repository is not configured")
	}
	var row alertModel
	err := r.db.WithContext(ctx).
		Where("source_id = ? AND dedup_key = ?", sourceID, dedupKey).
		Order("lifecycle_seq DESC, id DESC").
		First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, domain.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	out := toAlertDomain(&row)
	return &out, nil
}

func (r *AlertRepository) MaxLifecycleSeq(ctx context.Context, dedupKey string) (int, error) {
	if r == nil || r.db == nil {
		return 0, errors.New("alert repository is not configured")
	}
	var maxSeq int
	err := r.db.WithContext(ctx).Model(&alertModel{}).
		Where("dedup_key = ?", dedupKey).
		Select("COALESCE(MAX(lifecycle_seq), 0)").
		Scan(&maxSeq).Error
	return maxSeq, err
}

// ListExpiredSilenced 列出静默到期告警（W4c）：status=silenced 且 silenced_until < now。
func (r *AlertRepository) ListExpiredSilenced(ctx context.Context, now time.Time, limit int) ([]domain.Alert, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("alert repository is not configured")
	}
	if limit <= 0 {
		limit = 100
	}
	var rows []alertModel
	if err := r.db.WithContext(ctx).Model(&alertModel{}).
		Where("status = ? AND silenced_until IS NOT NULL AND silenced_until < ?", string(domain.StatusSilenced), now).
		Order("silenced_until ASC, id ASC").Limit(limit).Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]domain.Alert, 0, len(rows))
	for _, row := range rows {
		out = append(out, toAlertDomain(&row))
	}
	return out, nil
}

func (r *AlertRepository) List(ctx context.Context, filter domain.AlertFilter) ([]domain.Alert, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("alert repository is not configured")
	}
	var rows []alertModel
	q := applyAlertFilter(r.db.WithContext(ctx).Model(&alertModel{}), filter)
	if filter.Limit > 0 {
		q = q.Limit(filter.Limit)
	}
	if filter.Offset > 0 {
		q = q.Offset(filter.Offset)
	}
	if err := q.Order("last_seen_at DESC, id DESC").Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]domain.Alert, 0, len(rows))
	for _, row := range rows {
		out = append(out, toAlertDomain(&row))
	}
	return out, nil
}

func (r *AlertRepository) Count(ctx context.Context, filter domain.AlertFilter) (int64, error) {
	if r == nil || r.db == nil {
		return 0, errors.New("alert repository is not configured")
	}
	var total int64
	if err := applyAlertFilter(r.db.WithContext(ctx).Model(&alertModel{}), filter).Count(&total).Error; err != nil {
		return 0, err
	}
	return total, nil
}

func (r *AlertRepository) getModelByID(ctx context.Context, alertID string) (*alertModel, error) {
	var row alertModel
	err := r.db.WithContext(ctx).Where("alert_id = ?", alertID).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, domain.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &row, nil
}

func applyAlertFilter(q *gorm.DB, filter domain.AlertFilter) *gorm.DB {
	if len(filter.Statuses) > 0 {
		vals := make([]string, 0, len(filter.Statuses))
		for _, s := range filter.Statuses {
			vals = append(vals, string(s))
		}
		q = q.Where("status IN ?", vals)
	}
	if len(filter.Severities) > 0 {
		vals := make([]string, 0, len(filter.Severities))
		for _, s := range filter.Severities {
			vals = append(vals, string(s))
		}
		q = q.Where("severity IN ?", vals)
	}
	if v := strings.TrimSpace(filter.Source); v != "" {
		q = q.Where("source = ?", v)
	}
	if v := strings.TrimSpace(filter.SourceID); v != "" {
		q = q.Where("source_id = ?", v)
	}
	if v := strings.TrimSpace(filter.BusinessLine); v != "" {
		q = q.Where("business_line = ?", v)
	}
	if v := strings.TrimSpace(filter.Environment); v != "" {
		q = q.Where("environment = ?", v)
	}
	if v := strings.TrimSpace(filter.ApplicationID); v != "" {
		q = q.Where("application_id = ?", v)
	}
	if v := strings.TrimSpace(filter.ResourceID); v != "" {
		q = q.Where("resource_id = ?", v)
	}
	if refs := compactAlertResourceRefs(filter.ResourceRefs); len(refs) > 0 {
		q = q.Where(
			"(resource_id IN ? OR labels->>'cloud_resource_id' IN ? OR labels->>'rds_cluster_id' IN ? OR labels->>'instance_id' IN ?)",
			refs, refs, refs, refs,
		)
	}
	if v := strings.TrimSpace(filter.AssigneeUserID); v != "" {
		q = q.Where("assignee_user_id = ?", v)
	}
	if filter.ActiveOnly {
		q = q.Where("status <> ?", string(domain.StatusClosed))
	}
	if filter.FromFirstSeen != nil {
		q = q.Where("first_seen_at >= ?", *filter.FromFirstSeen)
	}
	if filter.ToFirstSeen != nil {
		q = q.Where("first_seen_at <= ?", *filter.ToFirstSeen)
	}
	if kw := strings.TrimSpace(filter.Keyword); kw != "" {
		pattern := "%" + kw + "%"
		q = q.Where("name ILIKE ? OR summary ILIKE ? OR resource_name ILIKE ?", pattern, pattern, pattern)
	}
	// 数据范围过滤（批次 2）：按归属账号 owner_team 收窄。
	if len(filter.OwnerTeams) > 0 {
		q = applyAlertOwnerTeamScope(q, filter.OwnerTeams)
	}
	return q
}

func compactAlertResourceRefs(in []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, item := range in {
		ref := strings.TrimSpace(item)
		if ref == "" || seen[ref] {
			continue
		}
		seen[ref] = true
		out = append(out, ref)
	}
	return out
}

// applyAlertOwnerTeamScope 账号归属团队收窄条件（列表过滤与详情对象级判定共用）。
// 派生链与资产模块 `integration_account_id IN (SELECT account_id FROM integration_account ...)`
// 先例同构；告警侧账号归属有两个载体——CES 接入标签 labels.account_id（直连）
// 与资产匹配产物 resource_id（经 asset_resource 反查归属账号，兜底）。
func applyAlertOwnerTeamScope(q *gorm.DB, ownerTeams []string) *gorm.DB {
	accountScope := "SELECT account_id FROM integration_account WHERE owner_team IN ?"
	return q.Where(
		"labels->>'account_id' IN ("+accountScope+") OR resource_id IN (SELECT resource_id FROM asset_resource WHERE integration_account_id IN ("+accountScope+"))",
		ownerTeams, ownerTeams,
	)
}

// ListMissingAssetLinks 列出尚未尝试归属回填且缺少 application_id 或 resource_id 的告警。
// 按最近发生时间倒序，活跃告警优先；asset_backfill_at 写入后不再重复扫描。
func (r *AlertRepository) ListMissingAssetLinks(ctx context.Context, limit int) ([]domain.Alert, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("alert repository is not configured")
	}
	if limit <= 0 {
		limit = 200
	}
	var rows []alertModel
	if err := r.db.WithContext(ctx).Model(&alertModel{}).
		Where("asset_backfill_at IS NULL AND (application_id = '' OR resource_id = '')").
		Order("last_seen_at DESC, id ASC").Limit(limit).Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]domain.Alert, 0, len(rows))
	for _, row := range rows {
		out = append(out, toAlertDomain(&row))
	}
	return out, nil
}

// UpdateAssetLinks 持久化一次历史告警归属回填结果：只写非空字段，并记录尝试时间。
// 即使没有命中任何归属也写 asset_backfill_at，避免后台 worker 无限重扫无法归属的告警。
func (r *AlertRepository) UpdateAssetLinks(ctx context.Context, link domain.AssetBackfillLink, checkedAt time.Time) error {
	if r == nil || r.db == nil {
		return errors.New("alert repository is not configured")
	}
	link.AlertID = strings.TrimSpace(link.AlertID)
	if link.AlertID == "" {
		return domain.ErrNotFound
	}
	if checkedAt.IsZero() {
		checkedAt = time.Now().UTC()
	}
	fields := map[string]any{
		"asset_backfill_at": checkedAt.UTC(),
		"updated_at":        checkedAt.UTC(),
	}
	if v := strings.TrimSpace(link.ApplicationID); v != "" {
		fields["application_id"] = v
	}
	if v := strings.TrimSpace(link.ApplicationName); v != "" {
		fields["application_name"] = v
	}
	if v := strings.TrimSpace(link.ResourceID); v != "" {
		fields["resource_id"] = v
	}
	if v := strings.TrimSpace(link.ResourceName); v != "" {
		fields["resource_name"] = v
	}
	res := r.db.WithContext(ctx).Model(&alertModel{}).Where("alert_id = ?", link.AlertID).Updates(fields)
	if res.Error != nil {
		return database.MapUniqueViolation(res.Error, domain.ErrAlreadyExists)
	}
	return nil
}

// VisibleInOwnerTeams 详情对象级收窄（批次 Z4a）：单条告警归属判定与列表过滤同一 SQL 片段，
// 两条链都无归属信息的告警不可见（严格语义，fail-closed）。
func (r *AlertRepository) VisibleInOwnerTeams(ctx context.Context, alertID string, ownerTeams []string) (bool, error) {
	if r == nil || r.db == nil {
		return false, errors.New("alert repository is not configured")
	}
	if len(ownerTeams) == 0 {
		return false, nil
	}
	var count int64
	q := r.db.WithContext(ctx).Model(&alertModel{}).Where("alert_id = ?", strings.TrimSpace(alertID))
	q = applyAlertOwnerTeamScope(q, ownerTeams)
	if err := q.Count(&count).Error; err != nil {
		return false, err
	}
	return count > 0, nil
}

func toAlertModel(a *domain.Alert) (*alertModel, error) {
	labels, err := marshalStringMap(a.Labels)
	if err != nil {
		return nil, err
	}
	annotations, err := marshalStringMap(a.Annotations)
	if err != nil {
		return nil, err
	}
	return &alertModel{
		AlertID:         a.ID,
		ExternalID:      a.ExternalID,
		Source:          a.Source,
		SourceID:        a.SourceID,
		SourceName:      a.SourceName,
		Fingerprint:     a.Fingerprint,
		DedupKey:        a.DedupKey,
		LifecycleSeq:    a.LifecycleSeq,
		Name:            a.Name,
		Summary:         a.Summary,
		Description:     a.Description,
		Severity:        string(a.Severity),
		Status:          string(a.Status),
		RuleID:          a.RuleID,
		RuleName:        a.RuleName,
		BusinessLine:    a.BusinessLine,
		Environment:     a.Environment,
		ApplicationID:   a.ApplicationID,
		ApplicationName: a.ApplicationName,
		ResourceID:      a.ResourceID,
		ResourceType:    a.ResourceType,
		ResourceName:    a.ResourceName,
		OwnerUserID:     a.OwnerUserID,
		AssigneeUserID:  a.AssigneeUserID,
		Labels:          labels,
		Annotations:     annotations,
		OccurrenceCount: a.OccurrenceCount,
		FirstSeenAt:     a.FirstSeenAt,
		LastSeenAt:      a.LastSeenAt,
		RecoveredAt:     a.RecoveredAt,
		AcknowledgedAt:  a.AcknowledgedAt,
		ClosedAt:        a.ClosedAt,
		SilencedUntil:   a.SilencedUntil,
	}, nil
}

func toAlertDomain(m *alertModel) domain.Alert {
	if m == nil {
		return domain.Alert{}
	}
	return domain.Alert{
		ID:              m.AlertID,
		ExternalID:      m.ExternalID,
		Source:          m.Source,
		SourceID:        m.SourceID,
		SourceName:      m.SourceName,
		Fingerprint:     m.Fingerprint,
		DedupKey:        m.DedupKey,
		LifecycleSeq:    m.LifecycleSeq,
		Name:            m.Name,
		Summary:         m.Summary,
		Description:     m.Description,
		Severity:        domain.AlertSeverity(m.Severity),
		Status:          domain.AlertStatus(m.Status),
		RuleID:          m.RuleID,
		RuleName:        m.RuleName,
		BusinessLine:    m.BusinessLine,
		Environment:     m.Environment,
		ApplicationID:   m.ApplicationID,
		ApplicationName: m.ApplicationName,
		ResourceID:      m.ResourceID,
		ResourceType:    m.ResourceType,
		ResourceName:    m.ResourceName,
		OwnerUserID:     m.OwnerUserID,
		AssigneeUserID:  m.AssigneeUserID,
		Labels:          unmarshalStringMap(m.Labels),
		Annotations:     unmarshalStringMap(m.Annotations),
		OccurrenceCount: m.OccurrenceCount,
		FirstSeenAt:     m.FirstSeenAt,
		LastSeenAt:      m.LastSeenAt,
		RecoveredAt:     m.RecoveredAt,
		AcknowledgedAt:  m.AcknowledgedAt,
		ClosedAt:        m.ClosedAt,
		SilencedUntil:   m.SilencedUntil,
		CreatedAt:       m.CreatedAt,
		UpdatedAt:       m.UpdatedAt,
	}
}

func fillAlertFromModel(a *domain.Alert, m *alertModel) {
	a.CreatedAt = m.CreatedAt
	a.UpdatedAt = m.UpdatedAt
}
