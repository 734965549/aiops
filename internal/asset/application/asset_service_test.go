package application

import (
	"context"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/asset/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

type fakeAppRepo struct {
	mu   sync.Mutex
	apps map[string]domain.Application
}

func (r *fakeAppRepo) SearchByKeyword(_ context.Context, keyword string, limit int) ([]domain.Application, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	keyword = strings.ToLower(strings.TrimSpace(keyword))
	out := make([]domain.Application, 0)
	for _, app := range r.apps {
		if keyword == "" || strings.Contains(strings.ToLower(app.Name), keyword) || strings.Contains(strings.ToLower(app.Description), keyword) {
			out = append(out, app)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].ID < out[j].ID
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (r *fakeAppRepo) Create(_ context.Context, app *domain.Application) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.apps[app.Name] = *app
	return nil
}

func (r *fakeAppRepo) List(_ context.Context) ([]domain.Application, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]domain.Application, 0, len(r.apps))
	for _, app := range r.apps {
		out = append(out, app)
	}
	return out, nil
}

func (r *fakeAppRepo) ListPaged(_ context.Context, filter domain.ApplicationFilter) ([]domain.Application, int64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	all := make([]domain.Application, 0, len(r.apps))
	for _, app := range r.apps {
		all = append(all, app)
	}
	total := int64(len(all))
	limit := filter.Limit
	if limit <= 0 {
		limit = 20
	}
	offset := filter.Offset
	if offset < 0 {
		offset = 0
	}
	out := make([]domain.Application, 0)
	for i := offset; i < len(all) && len(out) < limit; i++ {
		out = append(out, all[i])
	}
	return out, total, nil
}

func (r *fakeAppRepo) Count(_ context.Context) (int64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return int64(len(r.apps)), nil
}

func (r *fakeAppRepo) FindByNameEnv(_ context.Context, name, environment string) (*domain.Application, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	app, ok := r.apps[name]
	if !ok {
		return nil, domain.ErrNotFound
	}
	if environment != "" && app.Environment != "" && app.Environment != environment {
		return nil, domain.ErrNotFound
	}
	cp := app
	return &cp, nil
}

func (r *fakeAppRepo) ExistsByID(_ context.Context, id string) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, app := range r.apps {
		if app.ID == id {
			return true, nil
		}
	}
	return false, nil
}

func (r *fakeAppRepo) GetByID(_ context.Context, id string) (*domain.Application, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, app := range r.apps {
		if app.ID == id {
			cp := app
			return &cp, nil
		}
	}
	return nil, domain.ErrNotFound
}

func (r *fakeAppRepo) Update(_ context.Context, app *domain.Application) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for name, row := range r.apps {
		if row.ID == app.ID {
			r.apps[name] = *app
			return nil
		}
	}
	return domain.ErrNotFound
}

func (r *fakeAppRepo) Delete(_ context.Context, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for name, app := range r.apps {
		if app.ID == id {
			delete(r.apps, name)
			return nil
		}
	}
	return domain.ErrNotFound
}

type fakeResRepo struct {
	mu           sync.Mutex
	rows         []domain.Resource
	upsertErr    error            // 非 nil 时所有 UpsertCloudSync 失败
	upsertErrFor map[string]error // 按 CloudResourceType 注入 upsert 失败
	leaseOwned   func(batchID, fencingToken string) bool
	syncStarted  map[string]time.Time
}

func (r *fakeResRepo) SearchByKeyword(_ context.Context, keyword string, limit int) ([]domain.Resource, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	keyword = strings.ToLower(strings.TrimSpace(keyword))
	out := make([]domain.Resource, 0)
	for _, row := range r.rows {
		if keyword == "" ||
			strings.Contains(strings.ToLower(row.Name), keyword) ||
			strings.Contains(strings.ToLower(row.CloudResourceID), keyword) ||
			strings.Contains(strings.ToLower(row.ResourceType), keyword) {
			out = append(out, row)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].ID < out[j].ID
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (r *fakeResRepo) rowsSnapshot() []domain.Resource {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]domain.Resource, len(r.rows))
	copy(out, r.rows)
	return out
}

func (r *fakeResRepo) syncStatusAt(index int) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if index < 0 || index >= len(r.rows) {
		return ""
	}
	return r.rows[index].SyncStatus
}

func (r *fakeResRepo) Create(_ context.Context, res *domain.Resource) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.rows = append(r.rows, *res)
	return nil
}

func (r *fakeResRepo) ListFilterOptions(_ context.Context, applicationID string) (domain.ResourceFilterOptions, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	types := map[string]struct{}{}
	regions := map[string]struct{}{}
	for _, row := range r.rows {
		if row.ApplicationID != applicationID {
			continue
		}
		if v := strings.TrimSpace(row.CloudResourceType); v != "" {
			types[v] = struct{}{}
		}
		if v := strings.TrimSpace(row.Region); v != "" {
			regions[v] = struct{}{}
		}
	}
	out := domain.ResourceFilterOptions{CloudResourceTypes: make([]string, 0, len(types)), Regions: make([]string, 0, len(regions))}
	for v := range types {
		out.CloudResourceTypes = append(out.CloudResourceTypes, v)
	}
	for v := range regions {
		out.Regions = append(out.Regions, v)
	}
	sort.Strings(out.CloudResourceTypes)
	sort.Strings(out.Regions)
	return out, nil
}

func (r *fakeResRepo) Count(_ context.Context) (int64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return int64(len(r.rows)), nil
}

func (r *fakeResRepo) ListAll(_ context.Context) ([]domain.Resource, error) {
	return r.rowsSnapshot(), nil
}

func (r *fakeResRepo) ListByApplicationID(_ context.Context, applicationID string) ([]domain.Resource, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]domain.Resource, 0)
	for _, row := range r.rows {
		if row.ApplicationID == applicationID {
			out = append(out, row)
		}
	}
	return out, nil
}

func (r *fakeResRepo) ListByApplicationIDPaged(_ context.Context, applicationID string, filter domain.ResourceFilter) ([]domain.Resource, int64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	matched := make([]domain.Resource, 0)
	for _, row := range r.rows {
		if row.ApplicationID != applicationID {
			continue
		}
		if filter.CloudResourceType != "" && row.CloudResourceType != filter.CloudResourceType {
			continue
		}
		if filter.Region != "" && row.Region != filter.Region {
			continue
		}
		if filter.SyncStatus != "" && row.SyncStatus != filter.SyncStatus {
			continue
		}
		matched = append(matched, row)
	}
	total := int64(len(matched))
	limit := filter.Limit
	if limit <= 0 {
		limit = 20
	}
	offset := filter.Offset
	if offset < 0 {
		offset = 0
	}
	out := make([]domain.Resource, 0)
	for i := offset; i < len(matched) && len(out) < limit; i++ {
		out = append(out, matched[i])
	}
	return out, total, nil
}

func (r *fakeResRepo) FindBestMatch(_ context.Context, q domain.ResourceMatchQuery) (*domain.Resource, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.rows {
		row := r.rows[i]
		if row.ApplicationID != q.ApplicationID {
			continue
		}
		if q.Pod != "" && row.Pod == q.Pod {
			cp := row
			return &cp, nil
		}
		if q.Instance != "" && row.Instance == q.Instance {
			cp := row
			return &cp, nil
		}
	}
	return nil, domain.ErrNotFound
}

func (r *fakeResRepo) GetByID(_ context.Context, id string) (*domain.Resource, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.rows {
		if r.rows[i].ID == id {
			cp := r.rows[i]
			return &cp, nil
		}
	}
	return nil, domain.ErrNotFound
}

func (r *fakeResRepo) ListByExactNames(_ context.Context, names []string) ([]domain.Resource, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	wanted := map[string]bool{}
	for _, name := range names {
		name = strings.TrimSpace(name)
		if name != "" {
			wanted[name] = true
		}
	}
	out := make([]domain.Resource, 0)
	for _, row := range r.rows {
		if wanted[row.Name] {
			out = append(out, row)
		}
	}
	return out, nil
}

func (r *fakeResRepo) ListByPrivateIP(_ context.Context, integrationAccountID, region, privateIP string) ([]domain.Resource, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]domain.Resource, 0)
	for _, row := range r.rows {
		if row.Source != domain.ResourceSourceCloudSync || row.IntegrationAccountID != integrationAccountID {
			continue
		}
		if strings.TrimSpace(region) != "" && row.Region != region {
			continue
		}
		// 与真实实现保真（批次 X5b 修正）：W9c 起 private_ip 是一等列，
		// 持久层按列索引精确匹配，不走 labels。
		if row.PrivateIP == privateIP {
			out = append(out, row)
		}
	}
	return out, nil
}

func (r *fakeResRepo) ListByPrivateIPAnyAccount(_ context.Context, privateIP string) ([]domain.Resource, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]domain.Resource, 0)
	for _, row := range r.rows {
		if row.Source != domain.ResourceSourceCloudSync {
			continue
		}
		if row.PrivateIP == privateIP {
			out = append(out, row)
		}
	}
	return out, nil
}

func (r *fakeResRepo) ListActiveByCloudLabelToken(_ context.Context, labelKey, token string) ([]domain.Resource, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	labelKey = strings.TrimSpace(labelKey)
	token = strings.ToLower(strings.TrimSpace(token))
	out := make([]domain.Resource, 0)
	if labelKey == "" || token == "" {
		return out, nil
	}
	for _, row := range r.rows {
		if row.Source != domain.ResourceSourceCloudSync {
			continue
		}
		if row.SyncStatus != "" && row.SyncStatus != domain.SyncStatusActive {
			continue
		}
		for _, part := range strings.Split(row.Labels[labelKey], ",") {
			if strings.ToLower(strings.TrimSpace(part)) == token {
				out = append(out, row)
				break
			}
		}
	}
	return out, nil
}

func (r *fakeResRepo) ListByCloudResourceID(_ context.Context, cloudResourceID string) ([]domain.Resource, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	cloudResourceID = strings.TrimSpace(cloudResourceID)
	out := make([]domain.Resource, 0)
	for _, row := range r.rows {
		if row.Source == domain.ResourceSourceCloudSync && strings.EqualFold(strings.TrimSpace(row.CloudResourceID), cloudResourceID) {
			out = append(out, row)
		}
	}
	return out, nil
}

func (r *fakeResRepo) ListActiveByCloudLabel(_ context.Context, key, value string) ([]domain.Resource, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	key = strings.TrimSpace(key)
	value = strings.TrimSpace(value)
	out := make([]domain.Resource, 0)
	if key == "" || value == "" {
		return out, nil
	}
	for _, row := range r.rows {
		if row.Source != domain.ResourceSourceCloudSync {
			continue
		}
		if row.SyncStatus != "" && row.SyncStatus != domain.SyncStatusActive {
			continue
		}
		if strings.TrimSpace(row.Labels[key]) == value {
			out = append(out, row)
		}
	}
	return out, nil
}

func (r *fakeResRepo) ListCloudResourcesPaged(_ context.Context, filter domain.CloudResourceFilter) ([]domain.Resource, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	accountID := strings.TrimSpace(filter.IntegrationAccountID)
	if accountID == "" {
		return nil, nil
	}
	out := make([]domain.Resource, 0)
	for _, row := range r.rows {
		if row.Source != domain.ResourceSourceCloudSync || row.IntegrationAccountID != accountID {
			continue
		}
		if filter.CloudResourceType != "" && !strings.EqualFold(row.CloudResourceType, filter.CloudResourceType) {
			continue
		}
		if filter.Region != "" && row.Region != filter.Region {
			continue
		}
		if len(filter.Regions) > 0 {
			inSet := false
			for _, region := range filter.Regions {
				if row.Region == region {
					inSet = true
					break
				}
			}
			if !inSet {
				continue
			}
		}
		out = append(out, row)
		if filter.Limit > 0 && len(out) >= filter.Limit {
			break
		}
	}
	return out, nil
}

func (r *fakeResRepo) UpdateVerification(_ context.Context, id string, verified bool, source string, verifiedAt *time.Time) error {
	for i := range r.rows {
		if r.rows[i].ID == id {
			r.rows[i].Verified = verified
			r.rows[i].VerificationSource = source
			r.rows[i].VerifiedAt = verifiedAt
			return nil
		}
	}
	return domain.ErrNotFound
}

func (r *fakeResRepo) Update(_ context.Context, res *domain.Resource) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.updateLocked(res)
}

func (r *fakeResRepo) updateLocked(res *domain.Resource) error {
	for i := range r.rows {
		if r.rows[i].ID == res.ID {
			r.rows[i] = *res
			return nil
		}
	}
	return domain.ErrNotFound
}

func (r *fakeResRepo) Delete(_ context.Context, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.rows {
		if r.rows[i].ID == id {
			r.rows = append(r.rows[:i], r.rows[i+1:]...)
			return nil
		}
	}
	return domain.ErrNotFound
}

func (r *fakeResRepo) CountByApplicationID(_ context.Context, applicationID string) (int64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var n int64
	for _, row := range r.rows {
		if row.ApplicationID == applicationID {
			n++
		}
	}
	return n, nil
}

func (r *fakeResRepo) FindByCloudKey(_ context.Context, key domain.CloudResourceKey) (*domain.Resource, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.findByCloudKeyLocked(key)
}

func (r *fakeResRepo) findByCloudKeyLocked(key domain.CloudResourceKey) (*domain.Resource, error) {
	for i := range r.rows {
		row := r.rows[i]
		if row.IntegrationAccountID == key.IntegrationAccountID &&
			row.CloudResourceType == key.CloudResourceType &&
			row.CloudResourceID == key.CloudResourceID &&
			row.Region == key.Region {
			cp := row
			return &cp, nil
		}
	}
	return nil, domain.ErrNotFound
}

func (r *fakeResRepo) UpsertCloudSync(_ context.Context, res *domain.Resource) (bool, error) {
	return r.upsertCloudSync(res)
}

func (r *fakeResRepo) UpsertCloudSyncWithLease(_ context.Context, res *domain.Resource, batchID, fencingToken string) (bool, error) {
	if r.leaseOwned != nil && !r.leaseOwned(batchID, fencingToken) {
		return false, domain.ErrLeaseLost
	}
	return r.upsertCloudSyncWithBatch(res, batchID)
}

func (r *fakeResRepo) UpsertCloudSyncBatchWithLease(_ context.Context, resources []*domain.Resource, batchID, fencingToken string) (int, int, error) {
	if r.leaseOwned != nil && !r.leaseOwned(batchID, fencingToken) {
		return 0, 0, domain.ErrLeaseLost
	}
	created, updated := 0, 0
	for _, res := range resources {
		if res == nil {
			continue
		}
		if ok, err := r.upsertCloudSyncWithBatch(res, batchID); err != nil {
			return created, updated, err
		} else if ok {
			created++
		} else {
			updated++
		}
	}
	return created, updated, nil
}

func (r *fakeResRepo) PromoteSuccessfulSyncBatch(_ context.Context, accountID, batchID string, syncedSince time.Time) (int64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var n int64
	for i := range r.rows {
		row := &r.rows[i]
		if row.Source == domain.ResourceSourceCloudSync &&
			row.IntegrationAccountID == accountID &&
			row.SyncStatus == domain.SyncStatusActive &&
			row.LastSyncedAt != nil && !row.LastSyncedAt.Before(syncedSince) {
			row.SyncBatchID = batchID
			n++
		}
	}
	return n, nil
}

func (r *fakeResRepo) upsertCloudSync(res *domain.Resource) (bool, error) {
	return r.upsertCloudSyncWithBatch(res, "")
}

func (r *fakeResRepo) upsertCloudSyncWithBatch(res *domain.Resource, batchID string) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.upsertErr != nil {
		return false, r.upsertErr
	}
	if r.upsertErrFor != nil {
		if err := r.upsertErrFor[res.CloudResourceType]; err != nil {
			return false, err
		}
	}
	if batchID != "" && res.LastSyncedAt != nil {
		if r.syncStarted == nil {
			r.syncStarted = map[string]time.Time{}
		}
		if _, ok := r.syncStarted[batchID]; !ok {
			r.syncStarted[batchID] = *res.LastSyncedAt
		}
	}
	key := domain.CloudResourceKey{
		IntegrationAccountID: res.IntegrationAccountID,
		CloudResourceType:    res.CloudResourceType,
		CloudResourceID:      res.CloudResourceID,
		Region:               res.Region,
	}
	if existing, err := r.findByCloudKeyLocked(key); err == nil && existing != nil {
		res.ID = existing.ID
		res.SyncBatchID = existing.SyncBatchID
		return false, r.updateLocked(res)
	}
	r.rows = append(r.rows, *res)
	return true, nil
}

func (r *fakeResRepo) MarkStaleByAccountScopeExceptBatch(_ context.Context, accountID, region, cloudResourceType, batchID string) (int64, error) {
	return r.markStaleByAccountScopeExceptBatch(accountID, region, cloudResourceType, batchID)
}

func (r *fakeResRepo) MarkStaleByAccountScopeExceptBatchWithLease(_ context.Context, accountID, region, cloudResourceType, batchID, fencingToken string) (int64, error) {
	if r.leaseOwned != nil && !r.leaseOwned(batchID, fencingToken) {
		return 0, domain.ErrLeaseLost
	}
	return r.markStaleByAccountScopeExceptBatch(accountID, region, cloudResourceType, batchID)
}

func (r *fakeResRepo) markStaleByAccountScopeExceptBatch(accountID, region, cloudResourceType, batchID string) (int64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var startedAt time.Time
	if r.syncStarted != nil {
		startedAt = r.syncStarted[batchID]
	}
	var n int64
	for i := range r.rows {
		row := &r.rows[i]
		if row.Source == domain.ResourceSourceCloudSync &&
			row.IntegrationAccountID == accountID &&
			row.Region == region &&
			row.CloudResourceType == cloudResourceType &&
			(startedAt.IsZero() || row.LastSyncedAt == nil || row.LastSyncedAt.Before(startedAt)) &&
			row.SyncStatus == domain.SyncStatusActive {
			row.SyncStatus = domain.SyncStatusStale
			n++
		}
	}
	return n, nil
}

// MarkStaleByAccountRegionExceptTypes 模拟反向 stale：account+region 下所有 active 的 cloud_sync
// 资源（排除当前批次）标记 stale，但跳过 exceptTypes 中的类型，见 §13.1。
func (r *fakeResRepo) MarkStaleByAccountRegionExceptTypes(_ context.Context, accountID, region string, exceptTypes []string, batchID string) (int64, error) {
	return r.markStaleByAccountRegionExceptTypes(accountID, region, exceptTypes, batchID)
}

func (r *fakeResRepo) MarkStaleByAccountOutsideRegionsWithLease(_ context.Context, accountID string, regions []string, _, _ string) (int64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(regions) == 0 {
		return 0, nil
	}
	kept := map[string]bool{}
	for _, region := range regions {
		kept[region] = true
	}
	var count int64
	for i := range r.rows {
		row := &r.rows[i]
		if row.Source != domain.ResourceSourceCloudSync || row.IntegrationAccountID != accountID || row.SyncStatus != domain.SyncStatusActive {
			continue
		}
		if kept[row.Region] {
			continue
		}
		row.SyncStatus = domain.SyncStatusStale
		count++
	}
	return count, nil
}

func (r *fakeResRepo) MarkStaleByAccountRegionExceptTypesWithLease(_ context.Context, accountID, region string, exceptTypes []string, batchID, fencingToken string) (int64, error) {
	if r.leaseOwned != nil && !r.leaseOwned(batchID, fencingToken) {
		return 0, domain.ErrLeaseLost
	}
	return r.markStaleByAccountRegionExceptTypes(accountID, region, exceptTypes, batchID)
}

func (r *fakeResRepo) PatchCloudSyncLabelsBatchWithLease(_ context.Context, patches []domain.CloudSyncLabelPatch, batchID, fencingToken string) (int, error) {
	if r.leaseOwned != nil && !r.leaseOwned(batchID, fencingToken) {
		return 0, domain.ErrLeaseLost
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	updated := 0
	for _, patch := range patches {
		for i := range r.rows {
			row := &r.rows[i]
			if row.Source != domain.ResourceSourceCloudSync || row.SyncStatus != domain.SyncStatusActive {
				continue
			}
			if row.IntegrationAccountID == patch.IntegrationAccountID &&
				strings.EqualFold(row.CloudResourceType, patch.CloudResourceType) &&
				row.CloudResourceID == patch.CloudResourceID && row.Region == patch.Region {
				row.Labels = patch.Labels
				updated++
			}
		}
	}
	return updated, nil
}

func (r *fakeResRepo) markStaleByAccountRegionExceptTypes(accountID, region string, exceptTypes []string, batchID string) (int64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	except := make(map[string]struct{}, len(exceptTypes))
	for _, t := range exceptTypes {
		except[strings.ToLower(strings.TrimSpace(t))] = struct{}{}
	}
	var startedAt time.Time
	if r.syncStarted != nil {
		startedAt = r.syncStarted[batchID]
	}
	var n int64
	for i := range r.rows {
		row := &r.rows[i]
		if row.Source == domain.ResourceSourceCloudSync &&
			row.IntegrationAccountID == accountID &&
			row.Region == region &&
			(startedAt.IsZero() || row.LastSyncedAt == nil || row.LastSyncedAt.Before(startedAt)) &&
			row.SyncStatus == domain.SyncStatusActive {
			if _, skip := except[strings.ToLower(strings.TrimSpace(row.CloudResourceType))]; skip {
				continue
			}
			row.SyncStatus = domain.SyncStatusStale
			n++
		}
	}
	return n, nil
}

type fakeRuleRepo struct {
	rules []domain.MatchRule
}

func (r *fakeRuleRepo) Create(_ context.Context, rule *domain.MatchRule) error {
	r.rules = append(r.rules, *rule)
	return nil
}

func (r *fakeRuleRepo) List(_ context.Context) ([]domain.MatchRule, error) { return r.rules, nil }

func (r *fakeRuleRepo) ListPaged(_ context.Context, filter domain.MatchRuleFilter) ([]domain.MatchRule, int64, error) {
	total := int64(len(r.rules))
	limit := filter.Limit
	if limit <= 0 {
		limit = 20
	}
	offset := filter.Offset
	if offset < 0 {
		offset = 0
	}
	out := make([]domain.MatchRule, 0)
	for i := offset; i < len(r.rules) && len(out) < limit; i++ {
		out = append(out, r.rules[i])
	}
	return out, total, nil
}

func (r *fakeRuleRepo) ListEnabledByPriority(_ context.Context) ([]domain.MatchRule, error) {
	out := make([]domain.MatchRule, 0)
	for _, rule := range r.rules {
		if rule.Enabled {
			out = append(out, rule)
		}
	}
	return out, nil
}

func (r *fakeRuleRepo) GetByID(_ context.Context, id string) (*domain.MatchRule, error) {
	for i := range r.rules {
		if r.rules[i].ID == id {
			cp := r.rules[i]
			return &cp, nil
		}
	}
	return nil, domain.ErrNotFound
}

func (r *fakeRuleRepo) Update(_ context.Context, rule *domain.MatchRule) error {
	for i := range r.rules {
		if r.rules[i].ID == rule.ID {
			r.rules[i] = *rule
			return nil
		}
	}
	return domain.ErrNotFound
}

func (r *fakeRuleRepo) Delete(_ context.Context, id string) error {
	for i := range r.rules {
		if r.rules[i].ID == id {
			r.rules = append(r.rules[:i], r.rules[i+1:]...)
			return nil
		}
	}
	return domain.ErrNotFound
}

func (r *fakeRuleRepo) CountByApplicationID(_ context.Context, applicationID string) (int64, error) {
	var n int64
	for _, rule := range r.rules {
		if rule.ApplicationID == applicationID {
			n++
		}
	}
	return n, nil
}

func (r *fakeRuleRepo) CountByResourceID(_ context.Context, resourceID string) (int64, error) {
	var n int64
	for _, rule := range r.rules {
		if rule.ResourceID == resourceID {
			n++
		}
	}
	return n, nil
}

func TestNormalizeAssetPage(t *testing.T) {
	page, pageSize := normalizeAssetPage(0, 0)
	if page != 1 || pageSize != 20 {
		t.Fatalf("expected defaults page=1 page_size=20, got page=%d page_size=%d", page, pageSize)
	}
	page, pageSize = normalizeAssetPage(2, 200)
	if page != 2 || pageSize != 100 {
		t.Fatalf("expected capped page_size=100, got page=%d page_size=%d", page, pageSize)
	}
}

func TestMatcherService_MatchApplicationAndPod(t *testing.T) {
	apps := &fakeAppRepo{apps: map[string]domain.Application{
		"payment-service": {ID: "app-1", Name: "payment-service", Environment: "prod"},
	}}
	resources := &fakeResRepo{rows: []domain.Resource{
		{ID: "res-1", ApplicationID: "app-1", Pod: "payment-xxx-1", Namespace: "payment"},
	}}
	svc := NewMatcherService(apps, resources, nil)
	out, err := svc.Match(context.Background(), MatchInput{
		ApplicationName: "payment-service",
		Environment:     "prod",
		Labels:          map[string]string{"pod": "payment-xxx-1", "namespace": "payment"},
	})
	if err != nil {
		t.Fatalf("match: %v", err)
	}
	if out.ApplicationID != "app-1" || out.ResourceID != "res-1" {
		t.Fatalf("unexpected match result: %+v", out)
	}
}

func TestMatcherService_MatchByServiceLabel(t *testing.T) {
	apps := &fakeAppRepo{apps: map[string]domain.Application{
		"checkout-service": {ID: "app-2", Name: "checkout-service", Environment: "prod"},
	}}
	svc := NewMatcherService(apps, &fakeResRepo{}, nil)
	out, err := svc.Match(context.Background(), MatchInput{
		Environment: "prod",
		Labels:      map[string]string{"service": "checkout-service"},
	})
	if err != nil {
		t.Fatalf("match: %v", err)
	}
	if out.ApplicationID != "app-2" || out.ResourceID != "" {
		t.Fatalf("unexpected match result: %+v", out)
	}
}

func TestMatcherService_MatchInstanceWhenNoPod(t *testing.T) {
	apps := &fakeAppRepo{apps: map[string]domain.Application{
		"metrics-app": {ID: "app-3", Name: "metrics-app", Environment: "prod"},
	}}
	resources := &fakeResRepo{rows: []domain.Resource{
		{ID: "res-2", ApplicationID: "app-3", Instance: "node-1"},
	}}
	svc := NewMatcherService(apps, resources, nil)
	out, err := svc.Match(context.Background(), MatchInput{
		ApplicationName: "metrics-app",
		Environment:     "prod",
		Labels:          map[string]string{"instance": "node-1"},
	})
	if err != nil {
		t.Fatalf("match: %v", err)
	}
	if out.ApplicationID != "app-3" || out.ResourceID != "res-2" {
		t.Fatalf("unexpected match result: %+v", out)
	}
}

func TestMatcherService_NoMatchReturnsEmpty(t *testing.T) {
	svc := NewMatcherService(&fakeAppRepo{apps: map[string]domain.Application{}}, &fakeResRepo{}, nil)
	out, err := svc.Match(context.Background(), MatchInput{ApplicationName: "missing"})
	if err != nil {
		t.Fatalf("match: %v", err)
	}
	if out.ApplicationID != "" || out.ResourceID != "" {
		t.Fatalf("expected empty match, got %+v", out)
	}
}

func TestAssetService_CreateResourceApplicationNotFound(t *testing.T) {
	svc := NewAssetService(&fakeAppRepo{apps: map[string]domain.Application{}}, &fakeResRepo{}, nil, nil, nil, NoopAuditRecorder{}, nil)
	_, err := svc.CreateResource(context.Background(), Actor{}, CreateResourceInput{
		ApplicationID: "missing-app-id",
		Name:          "pod-1",
		ResourceType:  "pod",
	})
	if err == nil {
		t.Fatal("expected error for missing application")
	}
}

type fakeResourceAuthz struct {
	allowed     bool
	err         error
	input       AuthorizationInput
	inputs      []AuthorizationInput
	denyRegions map[string]bool
	teams       []string
	hasAll      bool
}

func (f *fakeResourceAuthz) Authorize(_ context.Context, in AuthorizationInput) (*AuthorizationResult, error) {
	f.input = in
	f.inputs = append(f.inputs, in)
	if f.err != nil {
		return nil, f.err
	}
	if f.denyRegions[in.ObjectRegion] {
		return &AuthorizationResult{Allowed: false}, nil
	}
	return &AuthorizationResult{Allowed: f.allowed}, nil
}

func (f *fakeResourceAuthz) ResolveAccessibleOwnerTeams(context.Context, string) ([]string, bool, error) {
	return f.teams, f.hasAll, nil
}

type fakeAccountScope struct {
	ownerTeam string
	regions   []string
	err       error
}

func (f *fakeAccountScope) ResolveAccountScope(context.Context, string) (string, []string, error) {
	return f.ownerTeam, f.regions, f.err
}

func newAnalysisAssetService(resources *fakeResRepo) *AssetService {
	return NewAssetService(&fakeAppRepo{}, resources, nil, nil, nil, nil, nil)
}

func cloudSyncedResource() domain.Resource {
	return domain.Resource{
		ID: "res-business", ApplicationID: "app-1", Name: "orders-rds",
		ResourceType: "database", Source: domain.ResourceSourceCloudSync,
		IntegrationAccountID: "acc-1", CloudResourceID: "cluster-1",
		CloudResourceType: "rds", Region: "cn-north-4",
		Labels: map[string]string{"namespace": "SYS.RDS", "dim_name": "rds_cluster_id"},
	}
}

func TestGetResourceForAnalysisByBusinessID(t *testing.T) {
	resources := &fakeResRepo{rows: []domain.Resource{cloudSyncedResource()}}
	svc := newAnalysisAssetService(resources)
	authz := &fakeResourceAuthz{allowed: true}
	svc.SetDataScope(authz, &fakeAccountScope{ownerTeam: "sre"})

	snapshot, err := svc.GetResourceForAnalysis(context.Background(), "u-1", "res-business")
	if err != nil {
		t.Fatalf("get resource: %v", err)
	}
	if snapshot.ResourceID != "res-business" || snapshot.IntegrationAccountID != "acc-1" {
		t.Fatalf("snapshot = %+v", snapshot)
	}
	if authz.input.UserID != "u-1" || authz.input.ObjectTeam != "sre" || authz.input.ObjectRegion != "cn-north-4" {
		t.Fatalf("authz input = %+v", authz.input)
	}
}

func TestGetResourceForAnalysisByCloudResourceID(t *testing.T) {
	resources := &fakeResRepo{rows: []domain.Resource{cloudSyncedResource()}}
	svc := newAnalysisAssetService(resources)
	svc.SetDataScope(&fakeResourceAuthz{allowed: true}, &fakeAccountScope{ownerTeam: "sre"})

	snapshot, err := svc.GetResourceForAnalysis(context.Background(), "u-1", "cluster-1")
	if err != nil {
		t.Fatalf("get resource by cloud id: %v", err)
	}
	if snapshot.ResourceID != "res-business" || snapshot.CloudResourceID != "cluster-1" {
		t.Fatalf("snapshot = %+v", snapshot)
	}
}

func TestGetResourceForAnalysisScopeDenied(t *testing.T) {
	resources := &fakeResRepo{rows: []domain.Resource{cloudSyncedResource()}}
	svc := newAnalysisAssetService(resources)
	svc.SetDataScope(&fakeResourceAuthz{allowed: false}, &fakeAccountScope{ownerTeam: "dba"})

	_, err := svc.GetResourceForAnalysis(context.Background(), "u-1", "cluster-1")
	if err == nil || apperr.CodeOf(err) != apperr.CodePermissionDenied {
		t.Fatalf("expected permission denied, got %v", err)
	}
}

func TestGetResourceForAnalysisFailsClosedWithoutGuard(t *testing.T) {
	resources := &fakeResRepo{rows: []domain.Resource{cloudSyncedResource()}}
	svc := newAnalysisAssetService(resources)

	_, err := svc.GetResourceForAnalysis(context.Background(), "u-1", "res-business")
	if err == nil || apperr.CodeOf(err) != apperr.CodeUnavailable {
		t.Fatalf("expected unavailable, got %v", err)
	}
}

func TestGetResourceForAnalysisNotFound(t *testing.T) {
	svc := newAnalysisAssetService(&fakeResRepo{})
	svc.SetDataScope(&fakeResourceAuthz{allowed: true}, &fakeAccountScope{})

	_, err := svc.GetResourceForAnalysis(context.Background(), "u-1", "missing")
	if err == nil || apperr.CodeOf(err) != apperr.CodeNotFound {
		t.Fatalf("expected not found, got %v", err)
	}
}

func TestListCloudResourcesForAgent(t *testing.T) {
	rows := []domain.Resource{
		cloudSyncedResource(),
		{ID: "res-2", Source: domain.ResourceSourceCloudSync, IntegrationAccountID: "acc-1", CloudResourceType: "ecs", CloudResourceID: "i-1", Region: "cn-north-4"},
		{ID: "manual", Source: domain.ResourceSourceManual, IntegrationAccountID: "acc-1"},
	}
	resources := &fakeResRepo{rows: rows}
	svc := newAnalysisAssetService(resources)
	svc.SetDataScope(&fakeResourceAuthz{
		allowed: true, teams: []string{"sre"}, hasAll: false,
	}, &fakeAccountScope{ownerTeam: "sre", regions: []string{"cn-north-4"}})

	snapshots, err := svc.ListCloudResourcesForAgent(context.Background(), "u-1", ListCloudResourcesQuery{
		AccountID: "acc-1", ResourceType: "rds", Limit: 20,
	})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(snapshots) != 1 || snapshots[0].CloudResourceID != "cluster-1" {
		t.Fatalf("snapshots = %+v", snapshots)
	}
}

func TestListCloudResourcesForAgentScopeDenied(t *testing.T) {
	resources := &fakeResRepo{rows: []domain.Resource{cloudSyncedResource()}}
	svc := newAnalysisAssetService(resources)
	svc.SetDataScope(&fakeResourceAuthz{allowed: false, hasAll: true}, &fakeAccountScope{ownerTeam: "dba"})

	_, err := svc.ListCloudResourcesForAgent(context.Background(), "u-1", ListCloudResourcesQuery{AccountID: "acc-1"})
	if err == nil || apperr.CodeOf(err) != apperr.CodePermissionDenied {
		t.Fatalf("expected permission denied, got %v", err)
	}
}

func TestListCloudResourcesForAgentMultiRegionStrictPass(t *testing.T) {
	rows := []domain.Resource{
		cloudSyncedResource(),
		{ID: "res-south", Source: domain.ResourceSourceCloudSync, IntegrationAccountID: "acc-1", CloudResourceType: "ecs", CloudResourceID: "i-south", Region: "cn-south-1"},
		// 已移除区域的残留行：未指定 region 查询时不得返回（授权未覆盖该区域）。
		{ID: "res-zombie", Source: domain.ResourceSourceCloudSync, IntegrationAccountID: "acc-1", CloudResourceType: "ecs", CloudResourceID: "i-zombie", Region: "cn-east-3"},
	}
	resources := &fakeResRepo{rows: rows}
	svc := newAnalysisAssetService(resources)
	authz := &fakeResourceAuthz{allowed: true, hasAll: true}
	svc.SetDataScope(authz, &fakeAccountScope{ownerTeam: "sre", regions: []string{"cn-south-1", "cn-north-4"}})

	snapshots, err := svc.ListCloudResourcesForAgent(context.Background(), "u-1", ListCloudResourcesQuery{AccountID: "acc-1", Limit: 20})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	// 每个配置区域逐一校验（与 sync_scope 同一语义）。
	if len(authz.inputs) != 2 {
		t.Fatalf("expected per-region authorize calls, got %d", len(authz.inputs))
	}
	seen := map[string]bool{}
	for _, in := range authz.inputs {
		seen[in.ObjectRegion] = true
		if in.ObjectTeam != "sre" {
			t.Fatalf("owner team must be carried in every check, got %+v", in)
		}
	}
	if !seen["cn-south-1"] || !seen["cn-north-4"] {
		t.Fatalf("each account region must be authorized, got %v", seen)
	}
	// 授权/过滤一致：配置区域内资源返回，zombie 区域残留行被过滤。
	ids := map[string]bool{}
	for _, s := range snapshots {
		ids[s.ResourceID] = true
	}
	if !ids["res-business"] || !ids["res-south"] {
		t.Fatalf("configured-region rows must be returned, got %v", ids)
	}
	if ids["res-zombie"] {
		t.Fatal("rows in de-configured regions must not be returned for unfiltered queries")
	}
}

func TestListCloudResourcesForAgentMultiRegionAnyDenyFails(t *testing.T) {
	resources := &fakeResRepo{rows: []domain.Resource{cloudSyncedResource()}}
	svc := newAnalysisAssetService(resources)
	authz := &fakeResourceAuthz{
		allowed: true, hasAll: true,
		denyRegions: map[string]bool{"cn-north-4": true},
	}
	svc.SetDataScope(authz, &fakeAccountScope{ownerTeam: "sre", regions: []string{"cn-south-1", "cn-north-4"}})

	_, err := svc.ListCloudResourcesForAgent(context.Background(), "u-1", ListCloudResourcesQuery{AccountID: "acc-1"})
	if apperr.CodeOf(err) != apperr.CodePermissionDenied {
		t.Fatalf("expected permission denied when any region is out of scope, got %v", err)
	}
}

func TestListCloudResourcesForAgentExplicitRegionEscapeHatch(t *testing.T) {
	// 指定 region 时只校验该区域：部分区域用户可查询自己区域内的资源（授权/过滤一致的逃生口）。
	resources := &fakeResRepo{rows: []domain.Resource{
		cloudSyncedResource(),
		{ID: "res-south", Source: domain.ResourceSourceCloudSync, IntegrationAccountID: "acc-1", CloudResourceType: "rds", CloudResourceID: "i-south", Region: "cn-south-1"},
	}}
	svc := newAnalysisAssetService(resources)
	authz := &fakeResourceAuthz{
		allowed: true, hasAll: true,
		denyRegions: map[string]bool{"cn-north-4": true},
	}
	svc.SetDataScope(authz, &fakeAccountScope{ownerTeam: "sre", regions: []string{"cn-south-1", "cn-north-4"}})

	snapshots, err := svc.ListCloudResourcesForAgent(context.Background(), "u-1", ListCloudResourcesQuery{
		AccountID: "acc-1", Region: "cn-south-1", Limit: 20,
	})
	if err != nil {
		t.Fatalf("explicit in-scope region query must pass: %v", err)
	}
	if len(authz.inputs) != 1 || authz.inputs[0].ObjectRegion != "cn-south-1" {
		t.Fatalf("explicit region must trigger exactly one check on that region, got %+v", authz.inputs)
	}
	if len(snapshots) != 1 || snapshots[0].ResourceID != "res-south" {
		t.Fatalf("only the requested region rows must be returned, got %+v", snapshots)
	}
}

func TestListCloudResourcesForAgentExplicitRegionDenied(t *testing.T) {
	resources := &fakeResRepo{rows: []domain.Resource{cloudSyncedResource()}}
	svc := newAnalysisAssetService(resources)
	authz := &fakeResourceAuthz{
		allowed: true, hasAll: true,
		denyRegions: map[string]bool{"cn-north-4": true},
	}
	svc.SetDataScope(authz, &fakeAccountScope{ownerTeam: "sre", regions: []string{"cn-south-1", "cn-north-4"}})

	_, err := svc.ListCloudResourcesForAgent(context.Background(), "u-1", ListCloudResourcesQuery{
		AccountID: "acc-1", Region: "cn-north-4",
	})
	if apperr.CodeOf(err) != apperr.CodePermissionDenied {
		t.Fatalf("explicit out-of-scope region must be denied, got %v", err)
	}
}
