package persistence

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/asset/domain"
	"github.com/734965549/aiops/pkg/database"
	"gorm.io/gorm"
)

// ResourceRepository 资源 GORM 仓储。
type ResourceRepository struct {
	db *gorm.DB
}

// NewResourceRepository 创建资源仓储。
func NewResourceRepository(db *gorm.DB) *ResourceRepository {
	return &ResourceRepository{db: db}
}

func (r *ResourceRepository) Create(ctx context.Context, res *domain.Resource) error {
	if r == nil || r.db == nil {
		return errors.New("asset resource repository is not configured")
	}
	if res == nil {
		return errors.New("resource is nil")
	}
	m := toResourceModel(res)
	if err := r.db.WithContext(ctx).Create(&m).Error; err != nil {
		return database.MapUniqueViolation(err, domain.ErrAlreadyExists)
	}
	res.CreatedAt = m.CreatedAt
	res.UpdatedAt = m.UpdatedAt
	return nil
}

func (r *ResourceRepository) ListAll(ctx context.Context) ([]domain.Resource, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("asset resource repository is not configured")
	}
	var rows []resourceModel
	if err := r.db.WithContext(ctx).Order("created_at ASC, id ASC").Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]domain.Resource, 0, len(rows))
	for i := range rows {
		out = append(out, toResourceDomain(&rows[i]))
	}
	return out, nil
}

func (r *ResourceRepository) ListByApplicationID(ctx context.Context, applicationID string) ([]domain.Resource, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("asset resource repository is not configured")
	}
	var rows []resourceModel
	if err := r.db.WithContext(ctx).Where("application_id = ?", applicationID).Order("created_at ASC, id ASC").Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]domain.Resource, 0, len(rows))
	for _, row := range rows {
		out = append(out, toResourceDomain(&row))
	}
	return out, nil
}

// resourceSortColumns 是对外可排序字段白名单：key 为 API 的 sort_by，value 为数据库列名。
// 未命中白名单的值一律回退默认排序，绝不把外部字符串直接拼进 ORDER BY。
var resourceSortColumns = map[string]string{
	"name":                   "name",
	"resource_type":          "resource_type",
	"source":                 "source",
	"cloud_resource_type":    "cloud_resource_type",
	"integration_account_id": "integration_account_id",
	"cloud_resource_id":      "cloud_resource_id",
	"region":                 "region",
	"sync_status":            "sync_status",
	"last_synced_at":         "last_synced_at",
	"namespace":              "namespace",
	"pod":                    "pod",
	"instance":               "instance",
	"sync_batch_id":          "sync_batch_id",
	"created_at":             "created_at",
	"updated_at":             "updated_at",
}

// resourceOrderClause 返回安全的 ORDER BY 片段，固定追加 id ASC 保证分页结果稳定。
func resourceOrderClause(filter domain.ResourceFilter) string {
	column, ok := resourceSortColumns[strings.ToLower(strings.TrimSpace(filter.SortBy))]
	if !ok {
		return "created_at ASC, id ASC"
	}
	direction := "ASC"
	switch strings.ToLower(strings.TrimSpace(filter.SortOrder)) {
	case "desc", "descend", "descending":
		direction = "DESC"
	}
	return fmt.Sprintf("%s %s, id ASC", column, direction)
}

// escapeLikePattern 把用户输入里的 LIKE 通配符转义成字面量，避免 % / _ 变成通配。
func escapeLikePattern(value string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(value)
}

// ListByApplicationIDPaged 按应用 + 分页过滤返回资源列表与总数。
// 默认排序 created_at ASC, id ASC；传入合法 sort_by / sort_order 时改用对应字段。
func (r *ResourceRepository) ListByApplicationIDPaged(ctx context.Context, applicationID string, filter domain.ResourceFilter) ([]domain.Resource, int64, error) {
	if r == nil || r.db == nil {
		return nil, 0, errors.New("asset resource repository is not configured")
	}
	q := r.db.WithContext(ctx).Model(&resourceModel{}).Where("application_id = ?", applicationID)
	if cloudType := strings.TrimSpace(filter.CloudResourceType); cloudType != "" {
		q = q.Where("cloud_resource_type = ?", cloudType)
	}
	if region := strings.TrimSpace(filter.Region); region != "" {
		q = q.Where("region = ?", region)
	}
	if syncStatus := strings.TrimSpace(filter.SyncStatus); syncStatus != "" {
		q = q.Where("sync_status = ?", syncStatus)
	}
	if source := strings.TrimSpace(filter.Source); source != "" {
		q = q.Where("source = ?", source)
	}
	if keyword := strings.TrimSpace(filter.Keyword); keyword != "" {
		pattern := "%" + escapeLikePattern(keyword) + "%"
		q = q.Where(`(name ILIKE ? OR resource_type ILIKE ? OR namespace ILIKE ? OR pod ILIKE ? OR instance ILIKE ? OR integration_account_id ILIKE ? OR cloud_resource_id ILIKE ? OR cloud_resource_type ILIKE ? OR region ILIKE ?)`,
			pattern, pattern, pattern, pattern, pattern, pattern, pattern, pattern, pattern)
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	limit := filter.Limit
	if limit <= 0 {
		limit = 20
	}
	offset := filter.Offset
	if offset < 0 {
		offset = 0
	}
	var rows []resourceModel
	// Order 只挂在 Find 上：带 ORDER BY 的 COUNT(*) 在 PostgreSQL 下会报 GROUP BY 错误。
	if err := q.Order(resourceOrderClause(filter)).Limit(limit).Offset(offset).Find(&rows).Error; err != nil {
		return nil, 0, err
	}
	out := make([]domain.Resource, 0, len(rows))
	for _, row := range rows {
		out = append(out, toResourceDomain(&row))
	}
	return out, total, nil
}

// ListFilterOptions 返回当前应用下 cloud_resource_type / region 的去重字典值。
// 只统计非空值并按字典序升序；这两列基数远小于资源数，不做分页。
func (r *ResourceRepository) ListFilterOptions(ctx context.Context, applicationID string) (domain.ResourceFilterOptions, error) {
	out := domain.ResourceFilterOptions{CloudResourceTypes: []string{}, Regions: []string{}}
	if r == nil || r.db == nil {
		return out, errors.New("asset resource repository is not configured")
	}
	appID := strings.TrimSpace(applicationID)
	if appID == "" {
		return out, nil
	}
	if err := r.db.WithContext(ctx).Model(&resourceModel{}).
		Where("application_id = ? AND cloud_resource_type <> ''", appID).
		Distinct().Order("cloud_resource_type ASC").
		Pluck("cloud_resource_type", &out.CloudResourceTypes).Error; err != nil {
		return out, err
	}
	if err := r.db.WithContext(ctx).Model(&resourceModel{}).
		Where("application_id = ? AND region <> ''", appID).
		Distinct().Order("region ASC").
		Pluck("region", &out.Regions).Error; err != nil {
		return out, err
	}
	return out, nil
}

func (r *ResourceRepository) GetByID(ctx context.Context, id string) (*domain.Resource, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("asset resource repository is not configured")
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, domain.ErrNotFound
	}
	var row resourceModel
	if err := r.db.WithContext(ctx).Where("resource_id = ?", id).First(&row).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, domain.ErrNotFound
		}
		return nil, err
	}
	out := toResourceDomain(&row)
	return &out, nil
}

// ListByExactNames 按资源显示名精确查询；空输入直接返回空，不做任何模糊或大小写归一化。
func (r *ResourceRepository) ListByExactNames(ctx context.Context, names []string) ([]domain.Resource, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("asset resource repository is not configured")
	}
	seen := map[string]bool{}
	clean := make([]string, 0, len(names))
	for _, name := range names {
		name = strings.TrimSpace(name)
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		clean = append(clean, name)
	}
	if len(clean) == 0 {
		return []domain.Resource{}, nil
	}
	var rows []resourceModel
	if err := r.db.WithContext(ctx).Where("name IN ?", clean).Order("created_at ASC, id ASC").Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]domain.Resource, 0, len(rows))
	for _, row := range rows {
		out = append(out, toResourceDomain(&row))
	}
	return out, nil
}

// ListByCloudResourceID 按云厂商稳定 ID 查询云同步资源（跨账号/区域可能命中多条）。
// ListByPrivateIP 按 private_ip 一等列精确匹配同账号（+区域）云同步资源（批次 W9c 起走索引列，
// 不再 JSONB 提取——采集内存阶段 IP 关联是高频路径，adr 决策 4）。
// JSONB 等值查询，不做网段/模糊匹配；空 IP 直接返回空。
func (r *ResourceRepository) ListByPrivateIP(ctx context.Context, integrationAccountID, region, privateIP string) ([]domain.Resource, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("asset resource repository is not configured")
	}
	privateIP = strings.TrimSpace(privateIP)
	integrationAccountID = strings.TrimSpace(integrationAccountID)
	if privateIP == "" || integrationAccountID == "" {
		return []domain.Resource{}, nil
	}
	query := r.db.WithContext(ctx).Where("source = ?", domain.ResourceSourceCloudSync).
		Where("integration_account_id = ?", integrationAccountID).
		Where("private_ip = ?", privateIP)
	if strings.TrimSpace(region) != "" {
		query = query.Where("region = ?", strings.TrimSpace(region))
	}
	var rows []resourceModel
	if err := query.Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]domain.Resource, 0, len(rows))
	for i := range rows {
		domainRow := toResourceDomain(&rows[i])
		out = append(out, domainRow)
	}
	return out, nil
}

// ListByPrivateIPAnyAccount 跨账号按私网 IP 精确查询云同步资源（步骤 14.2：
// SigNoz 账号未映射云账号时的“全部云账号唯一命中”通道；调用方负责唯一性/非 stale 判定）。
func (r *ResourceRepository) ListByPrivateIPAnyAccount(ctx context.Context, privateIP string) ([]domain.Resource, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("asset resource repository is not configured")
	}
	privateIP = strings.TrimSpace(privateIP)
	if privateIP == "" {
		return []domain.Resource{}, nil
	}
	var rows []resourceModel
	if err := r.db.WithContext(ctx).Where("source = ?", domain.ResourceSourceCloudSync).
		Where("private_ip = ?", privateIP).Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]domain.Resource, 0, len(rows))
	for i := range rows {
		out = append(out, toResourceDomain(&rows[i]))
	}
	return out, nil
}

// ListActiveByCloudLabelToken 按逗号分隔 label 列表中的单个 token 精确查询 active 云同步资源
// （步骤 14.2：RDS 内网域名/代理地址标签匹配；域名大小写不敏感，token 去除首尾空白）。
func (r *ResourceRepository) ListActiveByCloudLabelToken(ctx context.Context, labelKey, token string) ([]domain.Resource, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("asset resource repository is not configured")
	}
	labelKey = strings.TrimSpace(labelKey)
	token = strings.ToLower(strings.TrimSpace(token))
	if labelKey == "" || token == "" {
		return []domain.Resource{}, nil
	}
	var rows []resourceModel
	if err := r.db.WithContext(ctx).
		Where("source = ? AND sync_status = ?", domain.ResourceSourceCloudSync, domain.SyncStatusActive).
		Where("? = ANY(string_to_array(REPLACE(LOWER(COALESCE(labels->>?, '')), ' ', ''), ','))", token, labelKey).
		Order("created_at ASC, id ASC").Limit(20).Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]domain.Resource, 0, len(rows))
	for i := range rows {
		out = append(out, toResourceDomain(&rows[i]))
	}
	return out, nil
}

func (r *ResourceRepository) ListByCloudResourceID(ctx context.Context, cloudResourceID string) ([]domain.Resource, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("asset resource repository is not configured")
	}
	cloudResourceID = strings.TrimSpace(cloudResourceID)
	if cloudResourceID == "" {
		return nil, nil
	}
	var rows []resourceModel
	if err := r.db.WithContext(ctx).
		Where("source = ? AND cloud_resource_id = ?", domain.ResourceSourceCloudSync, cloudResourceID).
		Order("created_at ASC, id ASC").Limit(20).Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]domain.Resource, 0, len(rows))
	for _, row := range rows {
		out = append(out, toResourceDomain(&row))
	}
	return out, nil
}

// ListActiveByCloudLabel 按 labels 指定键值精确查询 active 云同步资源。
// JSONB 路径用参数化 key（jsonb_extract_path_text）避免拼接 SQL；空键值直接返回空。
func (r *ResourceRepository) ListActiveByCloudLabel(ctx context.Context, key, value string) ([]domain.Resource, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("asset resource repository is not configured")
	}
	key = strings.TrimSpace(key)
	value = strings.TrimSpace(value)
	if key == "" || value == "" {
		return nil, nil
	}
	var rows []resourceModel
	if err := r.db.WithContext(ctx).
		Where("source = ? AND sync_status = ? AND jsonb_extract_path_text(labels, ?) = ?",
			domain.ResourceSourceCloudSync, domain.SyncStatusActive, key, value).
		Order("created_at ASC, id ASC").Limit(20).Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]domain.Resource, 0, len(rows))
	for _, row := range rows {
		out = append(out, toResourceDomain(&row))
	}
	return out, nil
}

// ListCloudResourcesPaged 按账号发现云同步资源；limit 上限 50，排序稳定便于复现。
func (r *ResourceRepository) ListCloudResourcesPaged(ctx context.Context, filter domain.CloudResourceFilter) ([]domain.Resource, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("asset resource repository is not configured")
	}
	accountID := strings.TrimSpace(filter.IntegrationAccountID)
	if accountID == "" {
		return nil, nil
	}
	q := r.db.WithContext(ctx).Model(&resourceModel{}).
		Where("source = ?", domain.ResourceSourceCloudSync).
		Where("integration_account_id = ?", accountID)
	if cloudType := strings.TrimSpace(filter.CloudResourceType); cloudType != "" {
		q = q.Where("cloud_resource_type = ?", cloudType)
	}
	if region := strings.TrimSpace(filter.Region); region != "" {
		q = q.Where("region = ?", region)
	}
	if len(filter.Regions) > 0 {
		regions := make([]string, 0, len(filter.Regions))
		for _, region := range filter.Regions {
			if v := strings.TrimSpace(region); v != "" {
				regions = append(regions, v)
			}
		}
		if len(regions) > 0 {
			q = q.Where("region IN ?", regions)
		}
	}
	if len(filter.OwnerTeams) > 0 {
		q = q.Where("integration_account_id IN (SELECT account_id FROM integration_account WHERE owner_team IN ?)", filter.OwnerTeams)
	}
	if keyword := strings.TrimSpace(filter.Keyword); keyword != "" {
		pattern := "%" + escapeLikePattern(keyword) + "%"
		q = q.Where(`(name ILIKE ? OR cloud_resource_id ILIKE ? OR cloud_resource_type ILIKE ? OR region ILIKE ?)`,
			pattern, pattern, pattern, pattern)
	}
	limit := filter.Limit
	if limit <= 0 {
		limit = 20
	}
	if limit > 50 {
		limit = 50
	}
	var rows []resourceModel
	if err := q.Order("created_at ASC, id ASC").Limit(limit).Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]domain.Resource, 0, len(rows))
	for _, row := range rows {
		out = append(out, toResourceDomain(&row))
	}
	return out, nil
}

// SearchByKeyword 跨全部资源模糊检索（批次 J5a，AI assets.get keyword 模式）。
// 不限定应用/来源——手工资源与身份登记资源必须同样可命中；
// 字段口径与 ListByApplicationIDPaged keyword 一致，排序确定性保证截断稳定。
func (r *ResourceRepository) SearchByKeyword(ctx context.Context, keyword string, limit int) ([]domain.Resource, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("asset resource repository is not configured")
	}
	keyword = strings.TrimSpace(keyword)
	if keyword == "" || limit <= 0 {
		return []domain.Resource{}, nil
	}
	pattern := "%" + escapeLikePattern(keyword) + "%"
	var rows []resourceModel
	err := r.db.WithContext(ctx).
		Where(`(name ILIKE ? OR resource_type ILIKE ? OR namespace ILIKE ? OR pod ILIKE ? OR instance ILIKE ? OR integration_account_id ILIKE ? OR cloud_resource_id ILIKE ? OR cloud_resource_type ILIKE ? OR region ILIKE ?)`,
			pattern, pattern, pattern, pattern, pattern, pattern, pattern, pattern, pattern).
		Order("name ASC, id ASC").
		Limit(limit).
		Find(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make([]domain.Resource, 0, len(rows))
	for i := range rows {
		out = append(out, toResourceDomain(&rows[i]))
	}
	return out, nil
}

func (r *ResourceRepository) Update(ctx context.Context, res *domain.Resource) error {
	if r == nil || r.db == nil {
		return errors.New("asset resource repository is not configured")
	}
	if res == nil || strings.TrimSpace(res.ID) == "" {
		return errors.New("resource is nil")
	}
	result := r.db.WithContext(ctx).Model(&resourceModel{}).Where("resource_id = ?", res.ID).Updates(map[string]any{
		"name": res.Name, "resource_type": res.ResourceType,
		"namespace": res.Namespace, "pod": res.Pod,
		"node": res.Node, "instance": res.Instance,
		"updated_at": time.Now().UTC(),
	})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return domain.ErrNotFound
	}
	var row resourceModel
	if err := r.db.WithContext(ctx).Where("resource_id = ?", res.ID).First(&row).Error; err != nil {
		return err
	}
	res.UpdatedAt = row.UpdatedAt
	return nil
}

// UpdateVerification 只更新资源的验证状态字段，供身份验证提升/降级使用。
func (r *ResourceRepository) UpdateVerification(ctx context.Context, id string, verified bool, source string, verifiedAt *time.Time) error {
	if r == nil || r.db == nil {
		return errors.New("asset resource repository is not configured")
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return domain.ErrNotFound
	}
	result := r.db.WithContext(ctx).Model(&resourceModel{}).Where("resource_id = ?", id).Updates(map[string]any{
		"verified": verified, "verification_source": strings.TrimSpace(source),
		"verified_at": verifiedAt, "updated_at": time.Now().UTC(),
	})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return domain.ErrNotFound
	}
	return nil
}

func (r *ResourceRepository) Delete(ctx context.Context, id string) error {
	if r == nil || r.db == nil {
		return errors.New("asset resource repository is not configured")
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return domain.ErrNotFound
	}
	res := r.db.WithContext(ctx).Where("resource_id = ?", id).Delete(&resourceModel{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return domain.ErrNotFound
	}
	return nil
}

func (r *ResourceRepository) CountByApplicationID(ctx context.Context, applicationID string) (int64, error) {
	if r == nil || r.db == nil {
		return 0, errors.New("asset resource repository is not configured")
	}
	var total int64
	if err := r.db.WithContext(ctx).Model(&resourceModel{}).Where("application_id = ?", strings.TrimSpace(applicationID)).Count(&total).Error; err != nil {
		return 0, err
	}
	return total, nil
}

func (r *ResourceRepository) Count(ctx context.Context) (int64, error) {
	if r == nil || r.db == nil {
		return 0, errors.New("asset resource repository is not configured")
	}
	var total int64
	if err := r.db.WithContext(ctx).Model(&resourceModel{}).Count(&total).Error; err != nil {
		return 0, err
	}
	return total, nil
}

// FindBestMatch 按 ops/alert-contract.md §9.1 优先级匹配：pod > node > instance > name。
func (r *ResourceRepository) FindBestMatch(ctx context.Context, q domain.ResourceMatchQuery) (*domain.Resource, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("asset resource repository is not configured")
	}
	appID := strings.TrimSpace(q.ApplicationID)
	if appID == "" {
		return nil, domain.ErrNotFound
	}
	var rows []resourceModel
	if err := r.db.WithContext(ctx).Where("application_id = ?", appID).Find(&rows).Error; err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, domain.ErrNotFound
	}
	pod := strings.TrimSpace(q.Pod)
	node := strings.TrimSpace(q.Node)
	instance := strings.TrimSpace(q.Instance)
	name := strings.TrimSpace(q.Name)
	namespace := strings.TrimSpace(q.Namespace)

	matchField := func(row resourceModel, field string, want string) bool {
		want = strings.TrimSpace(want)
		if want == "" {
			return false
		}
		switch field {
		case "pod":
			return strings.EqualFold(row.Pod, want)
		case "node":
			return strings.EqualFold(row.Node, want)
		case "instance":
			return strings.EqualFold(row.Instance, want)
		case "name":
			return strings.EqualFold(row.Name, want)
		case "namespace":
			return row.Namespace == "" || strings.EqualFold(row.Namespace, want)
		default:
			return false
		}
	}

	tryOrder := []struct {
		field string
		value string
	}{
		{"pod", pod},
		{"node", node},
		{"instance", instance},
		{"name", name},
	}
	for _, step := range tryOrder {
		if step.value == "" {
			continue
		}
		for i := range rows {
			row := rows[i]
			if namespace != "" && row.Namespace != "" && !strings.EqualFold(row.Namespace, namespace) {
				continue
			}
			if matchField(row, step.field, step.value) {
				out := toResourceDomain(&row)
				return &out, nil
			}
		}
	}
	return nil, domain.ErrNotFound
}

func (r *ResourceRepository) FindByCloudKey(ctx context.Context, key domain.CloudResourceKey) (*domain.Resource, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("asset resource repository is not configured")
	}
	return r.findByCloudKey(ctx, r.db, key)
}

func (r *ResourceRepository) findByCloudKey(ctx context.Context, db *gorm.DB, key domain.CloudResourceKey) (*domain.Resource, error) {
	accountID := strings.TrimSpace(key.IntegrationAccountID)
	cloudType := strings.TrimSpace(key.CloudResourceType)
	cloudID := strings.TrimSpace(key.CloudResourceID)
	region := strings.TrimSpace(key.Region)
	if accountID == "" || cloudType == "" || cloudID == "" {
		return nil, domain.ErrNotFound
	}
	var row resourceModel
	err := db.WithContext(ctx).
		Where("source = ? AND integration_account_id = ? AND cloud_resource_type = ? AND cloud_resource_id = ? AND region = ?",
			domain.ResourceSourceCloudSync, accountID, cloudType, cloudID, region).
		First(&row).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, domain.ErrNotFound
		}
		return nil, err
	}
	out := toResourceDomain(&row)
	return &out, nil
}
