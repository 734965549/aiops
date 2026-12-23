package http

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"
	"time"

	assetapp "github.com/734965549/aiops/internal/asset/application"
	assetdomain "github.com/734965549/aiops/internal/asset/domain"
	identityapp "github.com/734965549/aiops/internal/identity/application"
	"github.com/734965549/aiops/internal/server"
	"github.com/734965549/aiops/pkg/auth"
	"github.com/734965549/aiops/pkg/config"
	"github.com/gin-gonic/gin"
)

type fakeAssetHTTPAuthorizer struct {
	allowed bool
	last    identityapp.AuthorizationInput
}

func (f *fakeAssetHTTPAuthorizer) Authorize(_ context.Context, in identityapp.AuthorizationInput) (*identityapp.AuthorizationResult, error) {
	f.last = in
	return &identityapp.AuthorizationResult{Allowed: f.allowed}, nil
}

type assetHTTPTestAppRepo struct {
	apps []assetdomain.Application
}

func (r *assetHTTPTestAppRepo) SearchByKeyword(context.Context, string, int) ([]assetdomain.Application, error) {
	return nil, nil
}

func (r *assetHTTPTestAppRepo) Create(_ context.Context, app *assetdomain.Application) error {
	cp := *app
	if cp.CreatedAt.IsZero() {
		now := time.Now().UTC()
		cp.CreatedAt = now
		cp.UpdatedAt = now
	}
	r.apps = append(r.apps, cp)
	*app = cp
	return nil
}

func (r *assetHTTPTestAppRepo) List(_ context.Context) ([]assetdomain.Application, error) {
	out := make([]assetdomain.Application, len(r.apps))
	copy(out, r.apps)
	return out, nil
}

func (r *assetHTTPTestAppRepo) ListPaged(_ context.Context, filter assetdomain.ApplicationFilter) ([]assetdomain.Application, int64, error) {
	total := int64(len(r.apps))
	limit := filter.Limit
	if limit <= 0 {
		limit = 20
	}
	offset := filter.Offset
	if offset < 0 {
		offset = 0
	}
	out := make([]assetdomain.Application, 0)
	for i := offset; i < len(r.apps) && len(out) < limit; i++ {
		out = append(out, r.apps[i])
	}
	return out, total, nil
}

func (r *assetHTTPTestAppRepo) Count(_ context.Context) (int64, error) {
	return int64(len(r.apps)), nil
}

func (r *assetHTTPTestAppRepo) FindByNameEnv(_ context.Context, name, environment string) (*assetdomain.Application, error) {
	for i := range r.apps {
		app := r.apps[i]
		if strings.EqualFold(app.Name, name) {
			if environment == "" || app.Environment == "" || strings.EqualFold(app.Environment, environment) {
				cp := app
				return &cp, nil
			}
		}
	}
	return nil, assetdomain.ErrNotFound
}

func (r *assetHTTPTestAppRepo) ExistsByID(_ context.Context, id string) (bool, error) {
	for _, app := range r.apps {
		if app.ID == id {
			return true, nil
		}
	}
	return false, nil
}

func (r *assetHTTPTestAppRepo) GetByID(_ context.Context, id string) (*assetdomain.Application, error) {
	for i := range r.apps {
		if r.apps[i].ID == id {
			cp := r.apps[i]
			return &cp, nil
		}
	}
	return nil, assetdomain.ErrNotFound
}

func (r *assetHTTPTestAppRepo) Update(_ context.Context, app *assetdomain.Application) error {
	for i := range r.apps {
		if r.apps[i].ID == app.ID {
			cp := *app
			cp.UpdatedAt = time.Now().UTC()
			r.apps[i] = cp
			*app = cp
			return nil
		}
	}
	return assetdomain.ErrNotFound
}

func (r *assetHTTPTestAppRepo) Delete(_ context.Context, id string) error {
	for i := range r.apps {
		if r.apps[i].ID == id {
			r.apps = append(r.apps[:i], r.apps[i+1:]...)
			return nil
		}
	}
	return assetdomain.ErrNotFound
}

type assetHTTPTestResRepo struct {
	rows []assetdomain.Resource
}

func (r *assetHTTPTestResRepo) SearchByKeyword(context.Context, string, int) ([]assetdomain.Resource, error) {
	return nil, nil
}

func (r *assetHTTPTestResRepo) Create(_ context.Context, res *assetdomain.Resource) error {
	cp := *res
	if cp.CreatedAt.IsZero() {
		now := time.Now().UTC()
		cp.CreatedAt = now
		cp.UpdatedAt = now
	}
	r.rows = append(r.rows, cp)
	*res = cp
	return nil
}

func (r *assetHTTPTestResRepo) Count(_ context.Context) (int64, error) {
	return int64(len(r.rows)), nil
}

func (r *assetHTTPTestResRepo) ListAll(_ context.Context) ([]assetdomain.Resource, error) {
	out := make([]assetdomain.Resource, len(r.rows))
	copy(out, r.rows)
	return out, nil
}

func (r *assetHTTPTestResRepo) ListByApplicationID(_ context.Context, applicationID string) ([]assetdomain.Resource, error) {
	out := make([]assetdomain.Resource, 0)
	for _, row := range r.rows {
		if row.ApplicationID == applicationID {
			out = append(out, row)
		}
	}
	return out, nil
}

func (r *assetHTTPTestResRepo) ListFilterOptions(_ context.Context, applicationID string) (assetdomain.ResourceFilterOptions, error) {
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
	out := assetdomain.ResourceFilterOptions{CloudResourceTypes: make([]string, 0, len(types)), Regions: make([]string, 0, len(regions))}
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

func (r *assetHTTPTestResRepo) ListByApplicationIDPaged(_ context.Context, applicationID string, filter assetdomain.ResourceFilter) ([]assetdomain.Resource, int64, error) {
	matched := make([]assetdomain.Resource, 0)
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
		if filter.Source != "" && row.Source != filter.Source {
			continue
		}
		if keyword := strings.TrimSpace(filter.Keyword); keyword != "" {
			haystack := strings.ToLower(strings.Join([]string{
				row.Name, row.ResourceType, row.Namespace, row.Pod, row.Instance,
				row.IntegrationAccountID, row.CloudResourceID, row.CloudResourceType, row.Region,
			}, "\x00"))
			if !strings.Contains(haystack, strings.ToLower(keyword)) {
				continue
			}
		}
		matched = append(matched, row)
	}
	if sortBy := strings.ToLower(strings.TrimSpace(filter.SortBy)); sortBy != "" {
		valueOf := func(row assetdomain.Resource) string {
			switch sortBy {
			case "name":
				return row.Name
			case "resource_type":
				return row.ResourceType
			case "source":
				return row.Source
			case "cloud_resource_type":
				return row.CloudResourceType
			case "integration_account_id":
				return row.IntegrationAccountID
			case "cloud_resource_id":
				return row.CloudResourceID
			case "region":
				return row.Region
			case "sync_status":
				return row.SyncStatus
			default:
				return ""
			}
		}
		descending := strings.HasPrefix(strings.ToLower(strings.TrimSpace(filter.SortOrder)), "desc")
		sort.SliceStable(matched, func(i, j int) bool {
			left, right := valueOf(matched[i]), valueOf(matched[j])
			if left == right {
				return matched[i].ID < matched[j].ID
			}
			if descending {
				return left > right
			}
			return left < right
		})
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
	out := make([]assetdomain.Resource, 0)
	for i := offset; i < len(matched) && len(out) < limit; i++ {
		out = append(out, matched[i])
	}
	return out, total, nil
}

func (r *assetHTTPTestResRepo) ListByExactNames(_ context.Context, names []string) ([]assetdomain.Resource, error) {
	wanted := map[string]bool{}
	for _, name := range names {
		if name != "" {
			wanted[name] = true
		}
	}
	out := make([]assetdomain.Resource, 0)
	for _, row := range r.rows {
		if wanted[row.Name] {
			out = append(out, row)
		}
	}
	return out, nil
}

func (r *assetHTTPTestResRepo) ListByPrivateIP(_ context.Context, integrationAccountID, region, privateIP string) ([]assetdomain.Resource, error) {
	return nil, nil
}

func (r *assetHTTPTestResRepo) ListByCloudResourceID(_ context.Context, cloudResourceID string) ([]assetdomain.Resource, error) {
	out := make([]assetdomain.Resource, 0)
	for _, row := range r.rows {
		if row.Source == assetdomain.ResourceSourceCloudSync && row.CloudResourceID == cloudResourceID {
			out = append(out, row)
		}
	}
	return out, nil
}

func (r *assetHTTPTestResRepo) ListActiveByCloudLabel(_ context.Context, _, _ string) ([]assetdomain.Resource, error) {
	return nil, nil
}

func (r *assetHTTPTestResRepo) ListCloudResourcesPaged(_ context.Context, filter assetdomain.CloudResourceFilter) ([]assetdomain.Resource, error) {
	out := make([]assetdomain.Resource, 0)
	for _, row := range r.rows {
		if row.Source != assetdomain.ResourceSourceCloudSync || row.IntegrationAccountID != filter.IntegrationAccountID {
			continue
		}
		if filter.CloudResourceType != "" && row.CloudResourceType != filter.CloudResourceType {
			continue
		}
		if filter.Region != "" && row.Region != filter.Region {
			continue
		}
		out = append(out, row)
	}
	return out, nil
}

func (r *assetHTTPTestResRepo) FindBestMatch(_ context.Context, q assetdomain.ResourceMatchQuery) (*assetdomain.Resource, error) {
	for i := range r.rows {
		row := r.rows[i]
		if row.ApplicationID != q.ApplicationID {
			continue
		}
		if q.Pod != "" && strings.EqualFold(row.Pod, q.Pod) {
			cp := row
			return &cp, nil
		}
	}
	return nil, assetdomain.ErrNotFound
}

func (r *assetHTTPTestResRepo) GetByID(_ context.Context, id string) (*assetdomain.Resource, error) {
	for i := range r.rows {
		if r.rows[i].ID == id {
			cp := r.rows[i]
			return &cp, nil
		}
	}
	return nil, assetdomain.ErrNotFound
}

func (r *assetHTTPTestResRepo) UpdateVerification(_ context.Context, id string, verified bool, source string, verifiedAt *time.Time) error {
	for i := range r.rows {
		if r.rows[i].ID == id {
			r.rows[i].Verified = verified
			r.rows[i].VerificationSource = source
			r.rows[i].VerifiedAt = verifiedAt
			return nil
		}
	}
	return assetdomain.ErrNotFound
}

func (r *assetHTTPTestResRepo) Update(_ context.Context, res *assetdomain.Resource) error {
	for i := range r.rows {
		if r.rows[i].ID == res.ID {
			cp := *res
			cp.UpdatedAt = time.Now().UTC()
			r.rows[i] = cp
			*res = cp
			return nil
		}
	}
	return assetdomain.ErrNotFound
}

func (r *assetHTTPTestResRepo) Delete(_ context.Context, id string) error {
	for i := range r.rows {
		if r.rows[i].ID == id {
			r.rows = append(r.rows[:i], r.rows[i+1:]...)
			return nil
		}
	}
	return assetdomain.ErrNotFound
}

func (r *assetHTTPTestResRepo) CountByApplicationID(_ context.Context, applicationID string) (int64, error) {
	var n int64
	for _, row := range r.rows {
		if row.ApplicationID == applicationID {
			n++
		}
	}
	return n, nil
}

func (r *assetHTTPTestResRepo) FindByCloudKey(_ context.Context, key assetdomain.CloudResourceKey) (*assetdomain.Resource, error) {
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
	return nil, assetdomain.ErrNotFound
}

func (r *assetHTTPTestResRepo) UpsertCloudSyncWithLease(_ context.Context, res *assetdomain.Resource, _, _ string) (bool, error) {
	key := assetdomain.CloudResourceKey{
		IntegrationAccountID: res.IntegrationAccountID,
		CloudResourceType:    res.CloudResourceType,
		CloudResourceID:      res.CloudResourceID,
		Region:               res.Region,
	}
	if existing, err := r.FindByCloudKey(context.Background(), key); err == nil && existing != nil {
		res.ID = existing.ID
		res.SyncBatchID = existing.SyncBatchID
		return false, r.Update(context.Background(), res)
	}
	return true, r.Create(context.Background(), res)
}

// UpsertCloudSyncBatchWithLease mock 批量 upsert：逐条复用 UpsertCloudSyncWithLease，
// 精确返回 created/updated 计数，供 HTTP 层测试覆盖批量路径。
func (r *assetHTTPTestResRepo) UpsertCloudSyncBatchWithLease(ctx context.Context, resources []*assetdomain.Resource, batchID, fencingToken string) (int, int, error) {
	var created, updated int
	for _, res := range resources {
		if res == nil {
			continue
		}
		c, err := r.UpsertCloudSyncWithLease(ctx, res, batchID, fencingToken)
		if err != nil {
			return created, updated, err
		}
		if c {
			created++
		} else {
			updated++
		}
	}
	return created, updated, nil
}

func (r *assetHTTPTestResRepo) MarkStaleByAccountScopeExceptBatchWithLease(_ context.Context, accountID, region, cloudResourceType, batchID, _ string) (int64, error) {
	var n int64
	for i := range r.rows {
		row := &r.rows[i]
		if row.Source == assetdomain.ResourceSourceCloudSync &&
			row.IntegrationAccountID == accountID &&
			row.Region == region &&
			row.CloudResourceType == cloudResourceType &&
			row.SyncBatchID != batchID &&
			row.SyncStatus == assetdomain.SyncStatusActive {
			row.SyncStatus = assetdomain.SyncStatusStale
			n++
		}
	}
	return n, nil
}

func (r *assetHTTPTestResRepo) MarkStaleByAccountOutsideRegionsWithLease(_ context.Context, _ string, _ []string, _, _ string) (int64, error) {
	return 0, nil
}

func (r *assetHTTPTestResRepo) MarkStaleByAccountRegionExceptTypesWithLease(_ context.Context, accountID, region string, exceptTypes []string, batchID, _ string) (int64, error) {
	except := make(map[string]struct{}, len(exceptTypes))
	for _, t := range exceptTypes {
		except[strings.ToLower(strings.TrimSpace(t))] = struct{}{}
	}
	var n int64
	for i := range r.rows {
		row := &r.rows[i]
		if row.Source == assetdomain.ResourceSourceCloudSync &&
			row.IntegrationAccountID == accountID &&
			row.Region == region &&
			row.SyncBatchID != batchID &&
			row.SyncStatus == assetdomain.SyncStatusActive {
			if _, skip := except[strings.ToLower(strings.TrimSpace(row.CloudResourceType))]; skip {
				continue
			}
			row.SyncStatus = assetdomain.SyncStatusStale
			n++
		}
	}
	return n, nil
}

// PatchCloudSyncLabelsBatchWithLease mock 带 lease 校验的批量 label 回写：按 cloud key 命中 active 资源后整体替换 labels。
func (r *assetHTTPTestResRepo) PatchCloudSyncLabelsBatchWithLease(_ context.Context, patches []assetdomain.CloudSyncLabelPatch, _, _ string) (int, error) {
	updated := 0
	for _, p := range patches {
		for i := range r.rows {
			row := &r.rows[i]
			if row.Source == assetdomain.ResourceSourceCloudSync &&
				row.IntegrationAccountID == p.IntegrationAccountID &&
				row.CloudResourceType == p.CloudResourceType &&
				row.CloudResourceID == p.CloudResourceID &&
				row.Region == p.Region &&
				row.SyncStatus == assetdomain.SyncStatusActive {
				row.Labels = p.Labels
				updated++
			}
		}
	}
	return updated, nil
}

type assetHTTPTestRuleRepo struct {
	rows []assetdomain.MatchRule
}

func (r *assetHTTPTestRuleRepo) Create(_ context.Context, rule *assetdomain.MatchRule) error {
	r.rows = append(r.rows, *rule)
	return nil
}

func (r *assetHTTPTestRuleRepo) List(_ context.Context) ([]assetdomain.MatchRule, error) {
	out := make([]assetdomain.MatchRule, len(r.rows))
	copy(out, r.rows)
	return out, nil
}

func (r *assetHTTPTestRuleRepo) ListPaged(_ context.Context, filter assetdomain.MatchRuleFilter) ([]assetdomain.MatchRule, int64, error) {
	total := int64(len(r.rows))
	limit := filter.Limit
	if limit <= 0 {
		limit = 20
	}
	offset := filter.Offset
	if offset < 0 {
		offset = 0
	}
	out := make([]assetdomain.MatchRule, 0)
	for i := offset; i < len(r.rows) && len(out) < limit; i++ {
		out = append(out, r.rows[i])
	}
	return out, total, nil
}

func (r *assetHTTPTestRuleRepo) ListEnabledByPriority(_ context.Context) ([]assetdomain.MatchRule, error) {
	out := make([]assetdomain.MatchRule, 0)
	for _, row := range r.rows {
		if row.Enabled {
			out = append(out, row)
		}
	}
	return out, nil
}

func (r *assetHTTPTestRuleRepo) GetByID(_ context.Context, id string) (*assetdomain.MatchRule, error) {
	for i := range r.rows {
		if r.rows[i].ID == id {
			cp := r.rows[i]
			return &cp, nil
		}
	}
	return nil, assetdomain.ErrNotFound
}

func (r *assetHTTPTestRuleRepo) Update(_ context.Context, rule *assetdomain.MatchRule) error {
	for i := range r.rows {
		if r.rows[i].ID == rule.ID {
			r.rows[i] = *rule
			return nil
		}
	}
	return assetdomain.ErrNotFound
}

func (r *assetHTTPTestRuleRepo) Delete(_ context.Context, id string) error {
	for i := range r.rows {
		if r.rows[i].ID == id {
			r.rows = append(r.rows[:i], r.rows[i+1:]...)
			return nil
		}
	}
	return assetdomain.ErrNotFound
}

func (r *assetHTTPTestRuleRepo) CountByApplicationID(_ context.Context, applicationID string) (int64, error) {
	var n int64
	for _, row := range r.rows {
		if row.ApplicationID == applicationID {
			n++
		}
	}
	return n, nil
}

func (r *assetHTTPTestRuleRepo) CountByResourceID(_ context.Context, resourceID string) (int64, error) {
	var n int64
	for _, row := range r.rows {
		if row.ResourceID == resourceID {
			n++
		}
	}
	return n, nil
}

func newAssetHTTPEngine(t *testing.T, authz *fakeAssetHTTPAuthorizer) (*gin.Engine, string, *assetHTTPTestAppRepo, *assetHTTPTestResRepo) {
	t.Helper()
	gin.SetMode(gin.TestMode)

	jwtMgr, err := auth.NewJWTManager(auth.Options{
		Secret: "asset-http-test-secret-with-length", Issuer: "aiops-test",
		AccessTTL: time.Hour, RefreshTTL: time.Hour,
	})
	if err != nil {
		t.Fatalf("jwt manager: %v", err)
	}
	token, _, err := jwtMgr.IssueAccess(auth.IssueOptions{UserID: "user-1", Username: "alice"})
	if err != nil {
		t.Fatalf("issue token: %v", err)
	}

	appRepo := &assetHTTPTestAppRepo{}
	resRepo := &assetHTTPTestResRepo{}
	ruleRepo := &assetHTTPTestRuleRepo{}
	svc := assetapp.NewAssetService(appRepo, resRepo, ruleRepo, nil, nil, assetapp.NoopAuditRecorder{}, nil)
	matchRules := assetapp.NewMatchRuleService(ruleRepo, appRepo, resRepo, assetapp.NoopAuditRecorder{})
	relationRepo := &assetHTTPTestRelationRepo{}
	topology := assetapp.NewTopologyService(appRepo, resRepo, relationRepo, assetapp.NoopAuditRecorder{})
	dependencyCandidates := assetapp.NewDependencyCandidateService(appRepo, resRepo, relationRepo, &assetHTTPTestCandidateRepo{}, assetapp.NoopAuditRecorder{}, topology)
	identityRepo := newAssetHTTPTestIdentityRepo()
	identityExecutor := &assetHTTPTestIdentityExecutor{apps: appRepo, resources: resRepo, identities: identityRepo}
	serviceIdentities := assetapp.NewServiceIdentityCandidateService(appRepo, resRepo, identityRepo, identityExecutor, assetapp.NoopAuditRecorder{}, dependencyCandidates)
	handler := NewHandler(svc, matchRules, nil, topology, dependencyCandidates)
	handler.SetServiceIdentityCandidateService(serviceIdentities)
	automation := assetapp.NewServiceIdentityAutomationService(identityRepo, &assetHTTPAutomationBatchRepo{}, serviceIdentities, assetHTTPAutomationVerifier{}, assetHTTPAutomationJudge{}, assetHTTPAutomationRollback{}, assetapp.NoopAuditRecorder{})
	handler.SetServiceIdentityAutomationService(automation)
	directCredentials := assetapp.NewDBDirectCredentialService(newAssetHTTPDirectCredentialRepo(), assetHTTPPassThroughCipher{}, assetapp.NoopAuditRecorder{})
	directCredentials.SetProber(assetHTTPOKProber{})
	handler.SetDBDirectCredentialService(directCredentials)
	// 编织服务常驻装配（fake model 返回空边集）：端点行为测试不依赖模型输出内容。
	weaveSvc := assetapp.NewTopologyWeaveService(resRepo, relationRepo, &assetHTTPTestCandidateRepo{}, newAssetHTTPWeaveRunRepo(), assetHTTPEmptyWeaveModel{}, assetapp.NoopAuditRecorder{}, 40, 20)
	handler.SetTopologyWeaveService(weaveSvc)
	weaveSettings := assetapp.NewTopologyWeaveSettingsService(&assetHTTPTestWeaveSettingRepo{}, assetapp.NoopAuditRecorder{}, assetapp.TopologyWeaveSettingsConfig{
		WeaveEnabled: true, LifecycleEnabled: true, WeaveIntervalSeconds: 21600, LifecycleIntervalSeconds: 3600,
	})
	handler.SetTopologyWeaveSettingsService(weaveSettings)
	registrar := NewRegistrar(handler, authz)

	engine := server.NewEngine(server.Options{
		Cfg: &config.Config{
			App:      config.AppConfig{Env: "dev", Timezone: "Asia/Shanghai"},
			Server:   config.ServerConfig{Port: 8080},
			Database: config.DatabaseConfig{Host: "127.0.0.1", Name: "aiops", SSLMode: "disable"},
			Auth:     config.AuthConfig{JWTSecret: config.DefaultJWTSecretPlaceholder},
		},
		Authenticator: auth.NewJWTAuthenticator(jwtMgr),
		Registrars:    []server.RouteRegistrar{registrar},
		StartedAt:     time.Now(),
	})
	return engine, token, appRepo, resRepo
}

func decodeAssetEnvelope(t *testing.T, body []byte) assetAPIEnvelope {
	t.Helper()
	var env assetAPIEnvelope
	if err := json.Unmarshal(body, &env); err != nil {
		t.Fatalf("unmarshal envelope: %v body=%s", err, string(body))
	}
	return env
}

type assetAPIEnvelope struct {
	Code    string          `json:"code"`
	Message string          `json:"message"`
	TraceID string          `json:"trace_id"`
	Data    json.RawMessage `json:"data"`
}

func TestListApplications_Unauthenticated(t *testing.T) {
	authz := &fakeAssetHTTPAuthorizer{allowed: true}
	engine, _, _, _ := newAssetHTTPEngine(t, authz)

	req := httptest.NewRequest(http.MethodGet, "/api/assets/applications", nil)
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)

	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if decodeAssetEnvelope(t, w.Body.Bytes()).Code != "UNAUTHENTICATED" {
		t.Fatal("expected UNAUTHENTICATED")
	}
}

func TestListApplications_PermissionDenied(t *testing.T) {
	authz := &fakeAssetHTTPAuthorizer{allowed: false}
	engine, token, _, _ := newAssetHTTPEngine(t, authz)

	req := httptest.NewRequest(http.MethodGet, "/api/assets/applications", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)

	if w.Code != http.StatusForbidden {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if decodeAssetEnvelope(t, w.Body.Bytes()).Code != "PERMISSION_DENIED" {
		t.Fatal("expected PERMISSION_DENIED")
	}
	if authz.last.Resource != "assets" || authz.last.Action != "read" {
		t.Fatalf("unexpected authz: %+v", authz.last)
	}
}

func TestListApplications_Success(t *testing.T) {
	authz := &fakeAssetHTTPAuthorizer{allowed: true}
	engine, token, appRepo, _ := newAssetHTTPEngine(t, authz)
	_ = appRepo.Create(context.Background(), &assetdomain.Application{ID: "app-1", Name: "payment-service", Environment: "prod"})

	req := httptest.NewRequest(http.MethodGet, "/api/assets/applications?page=1&page_size=10", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	resp := decodeAssetEnvelope(t, w.Body.Bytes())
	if resp.Code != "OK" {
		t.Fatalf("unexpected envelope: %+v", resp)
	}
	var data struct {
		Items []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"items"`
		Total    int64 `json:"total"`
		Page     int   `json:"page"`
		PageSize int   `json:"page_size"`
	}
	if err := json.Unmarshal(resp.Data, &data); err != nil {
		t.Fatal(err)
	}
	if len(data.Items) != 1 || data.Items[0].ID != "app-1" {
		t.Fatalf("unexpected items: %+v", data.Items)
	}
	if data.Total != 1 || data.Page != 1 || data.PageSize != 10 {
		t.Fatalf("unexpected pagination: total=%d page=%d page_size=%d", data.Total, data.Page, data.PageSize)
	}
}

func TestCreateApplication_Success(t *testing.T) {
	authz := &fakeAssetHTTPAuthorizer{allowed: true}
	engine, token, appRepo, _ := newAssetHTTPEngine(t, authz)

	body := `{"name":"payment-service","environment":"prod","namespace":"payment"}`
	req := httptest.NewRequest(http.MethodPost, "/api/assets/applications", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	resp := decodeAssetEnvelope(t, w.Body.Bytes())
	if resp.Code != "OK" {
		t.Fatalf("unexpected envelope: %+v", resp)
	}
	var app struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	if err := json.Unmarshal(resp.Data, &app); err != nil {
		t.Fatal(err)
	}
	if app.Name != "payment-service" || app.ID == "" {
		t.Fatalf("unexpected app: %+v", app)
	}
	if len(appRepo.apps) != 1 {
		t.Fatalf("expected 1 app in repo, got %d", len(appRepo.apps))
	}
}

func TestCreateApplication_InvalidBody(t *testing.T) {
	authz := &fakeAssetHTTPAuthorizer{allowed: true}
	engine, token, _, _ := newAssetHTTPEngine(t, authz)

	req := httptest.NewRequest(http.MethodPost, "/api/assets/applications", strings.NewReader(`{}`))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if decodeAssetEnvelope(t, w.Body.Bytes()).Code != "INVALID_ARGUMENT" {
		t.Fatal("expected INVALID_ARGUMENT")
	}
}

func TestCreateResource_Success(t *testing.T) {
	authz := &fakeAssetHTTPAuthorizer{allowed: true}
	engine, token, appRepo, resRepo := newAssetHTTPEngine(t, authz)
	_ = appRepo.Create(context.Background(), &assetdomain.Application{ID: "app-1", Name: "order-service", Environment: "prod"})

	body := `{"application_id":"app-1","name":"order-pod","resource_type":"pod","pod":"order-xxx-1","namespace":"order"}`
	req := httptest.NewRequest(http.MethodPost, "/api/assets/resources", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	resp := decodeAssetEnvelope(t, w.Body.Bytes())
	var res struct {
		ID            string `json:"id"`
		ApplicationID string `json:"application_id"`
		Pod           string `json:"pod"`
	}
	if err := json.Unmarshal(resp.Data, &res); err != nil {
		t.Fatal(err)
	}
	if res.ApplicationID != "app-1" || res.Pod != "order-xxx-1" || res.ID == "" {
		t.Fatalf("unexpected resource: %+v", res)
	}
	if len(resRepo.rows) != 1 {
		t.Fatalf("expected 1 resource in repo, got %d", len(resRepo.rows))
	}
}

func TestCreateResource_ApplicationNotFound(t *testing.T) {
	authz := &fakeAssetHTTPAuthorizer{allowed: true}
	engine, token, _, _ := newAssetHTTPEngine(t, authz)

	body := `{"application_id":"missing-app","name":"order-pod","resource_type":"pod"}`
	req := httptest.NewRequest(http.MethodPost, "/api/assets/resources", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)

	if w.Code != http.StatusNotFound {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if decodeAssetEnvelope(t, w.Body.Bytes()).Code != "NOT_FOUND" {
		t.Fatal("expected NOT_FOUND")
	}
}

func TestListResources_Success(t *testing.T) {
	authz := &fakeAssetHTTPAuthorizer{allowed: true}
	engine, token, appRepo, resRepo := newAssetHTTPEngine(t, authz)
	_ = appRepo.Create(context.Background(), &assetdomain.Application{ID: "app-1", Name: "svc", Environment: "prod"})
	_ = resRepo.Create(context.Background(), &assetdomain.Resource{ID: "res-1", ApplicationID: "app-1", Pod: "p1"})

	req := httptest.NewRequest(http.MethodGet, "/api/assets/applications/app-1/resources?page=1&page_size=10", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	resp := decodeAssetEnvelope(t, w.Body.Bytes())
	var data struct {
		Items []struct {
			ID  string `json:"id"`
			Pod string `json:"pod"`
		} `json:"items"`
		Total    int64 `json:"total"`
		Page     int   `json:"page"`
		PageSize int   `json:"page_size"`
	}
	if err := json.Unmarshal(resp.Data, &data); err != nil {
		t.Fatal(err)
	}
	if len(data.Items) != 1 || data.Items[0].Pod != "p1" {
		t.Fatalf("unexpected items: %+v", data.Items)
	}
	if data.Total != 1 || data.Page != 1 || data.PageSize != 10 {
		t.Fatalf("unexpected pagination: total=%d page=%d page_size=%d", data.Total, data.Page, data.PageSize)
	}
}

func TestListResources_FiltersCloudSyncFields(t *testing.T) {
	authz := &fakeAssetHTTPAuthorizer{allowed: true}
	engine, token, appRepo, resRepo := newAssetHTTPEngine(t, authz)
	_ = appRepo.Create(context.Background(), &assetdomain.Application{ID: "app-1", Name: "svc", Environment: "prod"})
	_ = resRepo.Create(context.Background(), &assetdomain.Resource{
		ID: "res-ecs-active", ApplicationID: "app-1", Name: "ecs-active",
		Source: assetdomain.ResourceSourceCloudSync, CloudResourceType: "ecs", Region: "cn-north-4", SyncStatus: assetdomain.SyncStatusActive,
	})
	_ = resRepo.Create(context.Background(), &assetdomain.Resource{
		ID: "res-ecs-stale", ApplicationID: "app-1", Name: "ecs-stale",
		Source: assetdomain.ResourceSourceCloudSync, CloudResourceType: "ecs", Region: "cn-north-4", SyncStatus: assetdomain.SyncStatusStale,
	})
	_ = resRepo.Create(context.Background(), &assetdomain.Resource{
		ID: "res-rds-active", ApplicationID: "app-1", Name: "rds-active",
		Source: assetdomain.ResourceSourceCloudSync, CloudResourceType: "rds", Region: "cn-south-1", SyncStatus: assetdomain.SyncStatusActive,
	})

	req := httptest.NewRequest(http.MethodGet, "/api/assets/applications/app-1/resources?page=1&page_size=10&cloud_resource_type=ecs&region=cn-north-4&sync_status=active", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	resp := decodeAssetEnvelope(t, w.Body.Bytes())
	var data struct {
		Items []struct {
			ID                string `json:"id"`
			CloudResourceType string `json:"cloud_resource_type"`
			Region            string `json:"region"`
			SyncStatus        string `json:"sync_status"`
		} `json:"items"`
		Total int64 `json:"total"`
	}
	if err := json.Unmarshal(resp.Data, &data); err != nil {
		t.Fatal(err)
	}
	if data.Total != 1 || len(data.Items) != 1 {
		t.Fatalf("unexpected filtered result: total=%d items=%+v", data.Total, data.Items)
	}
	item := data.Items[0]
	if item.ID != "res-ecs-active" || item.CloudResourceType != "ecs" || item.Region != "cn-north-4" || item.SyncStatus != "active" {
		t.Fatalf("unexpected item: %+v", item)
	}
}

func TestListResources_FiltersKeywordAndSource(t *testing.T) {
	authz := &fakeAssetHTTPAuthorizer{allowed: true}
	engine, token, appRepo, resRepo := newAssetHTTPEngine(t, authz)
	_ = appRepo.Create(context.Background(), &assetdomain.Application{ID: "app-1", Name: "svc", Environment: "prod"})
	_ = resRepo.Create(context.Background(), &assetdomain.Resource{
		ID: "res-cloud-prod", ApplicationID: "app-1", Name: "prod-elb-001",
		Source: assetdomain.ResourceSourceCloudSync, CloudResourceID: "elb-prod-001",
	})
	_ = resRepo.Create(context.Background(), &assetdomain.Resource{
		ID: "res-manual-prod", ApplicationID: "app-1", Name: "prod-manual",
		Source: assetdomain.ResourceSourceManual,
	})
	_ = resRepo.Create(context.Background(), &assetdomain.Resource{
		ID: "res-cloud-test", ApplicationID: "app-1", Name: "test-elb",
		Source: assetdomain.ResourceSourceCloudSync,
	})

	req := httptest.NewRequest(http.MethodGet, "/api/assets/applications/app-1/resources?page=1&page_size=10&keyword=prod&source=cloud_sync", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	resp := decodeAssetEnvelope(t, w.Body.Bytes())
	var data struct {
		Items []struct {
			ID string `json:"id"`
		} `json:"items"`
		Total int64 `json:"total"`
	}
	if err := json.Unmarshal(resp.Data, &data); err != nil {
		t.Fatal(err)
	}
	if data.Total != 1 || len(data.Items) != 1 || data.Items[0].ID != "res-cloud-prod" {
		t.Fatalf("unexpected keyword/source result: total=%d items=%+v", data.Total, data.Items)
	}
}

func TestListResources_SortsByColumn(t *testing.T) {
	authz := &fakeAssetHTTPAuthorizer{allowed: true}
	engine, token, appRepo, resRepo := newAssetHTTPEngine(t, authz)
	_ = appRepo.Create(context.Background(), &assetdomain.Application{ID: "app-1", Name: "svc", Environment: "prod"})
	for _, name := range []string{"charlie", "alpha", "bravo"} {
		_ = resRepo.Create(context.Background(), &assetdomain.Resource{
			ID: "res-" + name, ApplicationID: "app-1", Name: name,
		})
	}

	fetchNames := func(query string) []string {
		req := httptest.NewRequest(http.MethodGet, "/api/assets/applications/app-1/resources?page=1&page_size=10&"+query, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		engine.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
		}
		resp := decodeAssetEnvelope(t, w.Body.Bytes())
		var data struct {
			Items []struct {
				Name string `json:"name"`
			} `json:"items"`
		}
		if err := json.Unmarshal(resp.Data, &data); err != nil {
			t.Fatal(err)
		}
		names := make([]string, 0, len(data.Items))
		for _, item := range data.Items {
			names = append(names, item.Name)
		}
		return names
	}

	asc := fetchNames("sort_by=name&sort_order=asc")
	if strings.Join(asc, ",") != "alpha,bravo,charlie" {
		t.Fatalf("unexpected ascending order: %v", asc)
	}
	desc := fetchNames("sort_by=name&sort_order=desc")
	if strings.Join(desc, ",") != "charlie,bravo,alpha" {
		t.Fatalf("unexpected descending order: %v", desc)
	}
}

func TestListResourceFilterOptions(t *testing.T) {
	authz := &fakeAssetHTTPAuthorizer{allowed: true}
	engine, token, appRepo, resRepo := newAssetHTTPEngine(t, authz)
	_ = appRepo.Create(context.Background(), &assetdomain.Application{ID: "app-1", Name: "svc", Environment: "prod"})
	_ = appRepo.Create(context.Background(), &assetdomain.Application{ID: "app-2", Name: "other", Environment: "prod"})
	for _, row := range []assetdomain.Resource{
		{ID: "res-1", ApplicationID: "app-1", Name: "a", CloudResourceType: "ecs", Region: "cn-north-4"},
		{ID: "res-2", ApplicationID: "app-1", Name: "b", CloudResourceType: "elb", Region: "cn-east-3"},
		{ID: "res-3", ApplicationID: "app-1", Name: "c", CloudResourceType: "ecs", Region: "cn-north-4"},
		{ID: "res-4", ApplicationID: "app-1", Name: "d"},
		{ID: "res-5", ApplicationID: "app-2", Name: "e", CloudResourceType: "rds", Region: "cn-south-1"},
	} {
		_ = resRepo.Create(context.Background(), &row)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/assets/applications/app-1/resource-facets", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	resp := decodeAssetEnvelope(t, w.Body.Bytes())
	var data struct {
		CloudResourceTypes []string `json:"cloud_resource_types"`
		Regions            []string `json:"regions"`
	}
	if err := json.Unmarshal(resp.Data, &data); err != nil {
		t.Fatal(err)
	}
	if strings.Join(data.CloudResourceTypes, ",") != "ecs,elb" {
		t.Fatalf("unexpected cloud_resource_types: %v", data.CloudResourceTypes)
	}
	if strings.Join(data.Regions, ",") != "cn-east-3,cn-north-4" {
		t.Fatalf("unexpected regions: %v", data.Regions)
	}
}

func TestListResourceFilterOptions_RequiresApplication(t *testing.T) {
	authz := &fakeAssetHTTPAuthorizer{allowed: true}
	engine, token, _, _ := newAssetHTTPEngine(t, authz)

	req := httptest.NewRequest(http.MethodGet, "/api/assets/applications/%20/resource-facets", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestListResources_LabelsPassthrough(t *testing.T) {
	authz := &fakeAssetHTTPAuthorizer{allowed: true}
	engine, token, appRepo, resRepo := newAssetHTTPEngine(t, authz)
	_ = appRepo.Create(context.Background(), &assetdomain.Application{ID: "app-1", Name: "svc", Environment: "prod"})
	_ = resRepo.Create(context.Background(), &assetdomain.Resource{
		ID:            "res-1",
		ApplicationID: "app-1",
		Pod:           "p1",
		Source:        assetdomain.ResourceSourceCloudSync,
		Labels: map[string]string{
			"namespace":  "SYS.ECS",
			"dim_name":   "instance_id",
			"private_ip": "10.0.0.1",
			"flavor":     "s6.large.2",
		},
	})

	req := httptest.NewRequest(http.MethodGet, "/api/assets/applications/app-1/resources?page=1&page_size=10", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	resp := decodeAssetEnvelope(t, w.Body.Bytes())
	var data struct {
		Items []struct {
			ID     string            `json:"id"`
			Pod    string            `json:"pod"`
			Labels map[string]string `json:"labels"`
		} `json:"items"`
	}
	if err := json.Unmarshal(resp.Data, &data); err != nil {
		t.Fatal(err)
	}
	if len(data.Items) != 1 {
		t.Fatalf("expected 1 item, got %d", len(data.Items))
	}
	item := data.Items[0]
	if item.Pod != "p1" {
		t.Fatalf("unexpected pod: %s", item.Pod)
	}
	if item.Labels == nil {
		t.Fatal("expected labels to be present, got nil")
	}
	expected := map[string]string{
		"namespace":  "SYS.ECS",
		"dim_name":   "instance_id",
		"private_ip": "10.0.0.1",
		"flavor":     "s6.large.2",
	}
	if len(item.Labels) != len(expected) {
		t.Fatalf("expected %d labels, got %d: %+v", len(expected), len(item.Labels), item.Labels)
	}
	for k, v := range expected {
		if got, ok := item.Labels[k]; !ok || got != v {
			t.Errorf("label %q: expected %q, got %q (present=%v)", k, v, got, ok)
		}
	}
}

func TestUpdateApplication_Success(t *testing.T) {
	authz := &fakeAssetHTTPAuthorizer{allowed: true}
	engine, token, appRepo, _ := newAssetHTTPEngine(t, authz)
	_ = appRepo.Create(context.Background(), &assetdomain.Application{ID: "app-1", Name: "svc", Environment: "prod"})

	body := `{"name":"svc-v2","environment":"staging","description":"updated"}`
	req := httptest.NewRequest(http.MethodPut, "/api/assets/applications/app-1", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	resp := decodeAssetEnvelope(t, w.Body.Bytes())
	var app struct {
		Name        string `json:"name"`
		Environment string `json:"environment"`
	}
	if err := json.Unmarshal(resp.Data, &app); err != nil {
		t.Fatal(err)
	}
	if app.Name != "svc-v2" || app.Environment != "staging" {
		t.Fatalf("unexpected app: %+v", app)
	}
}

func TestDeleteApplication_BlockedWhenHasResources(t *testing.T) {
	authz := &fakeAssetHTTPAuthorizer{allowed: true}
	engine, token, appRepo, resRepo := newAssetHTTPEngine(t, authz)
	_ = appRepo.Create(context.Background(), &assetdomain.Application{ID: "app-1", Name: "svc"})
	_ = resRepo.Create(context.Background(), &assetdomain.Resource{ID: "res-1", ApplicationID: "app-1", Pod: "p1"})

	req := httptest.NewRequest(http.MethodDelete, "/api/assets/applications/app-1", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)

	if w.Code != http.StatusPreconditionFailed {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if decodeAssetEnvelope(t, w.Body.Bytes()).Code != "FAILED_PRECONDITION" {
		t.Fatal("expected FAILED_PRECONDITION")
	}
}

func TestDeleteResource_Success(t *testing.T) {
	authz := &fakeAssetHTTPAuthorizer{allowed: true}
	engine, token, appRepo, resRepo := newAssetHTTPEngine(t, authz)
	_ = appRepo.Create(context.Background(), &assetdomain.Application{ID: "app-1", Name: "svc"})
	_ = resRepo.Create(context.Background(), &assetdomain.Resource{ID: "res-1", ApplicationID: "app-1", Pod: "p1"})

	req := httptest.NewRequest(http.MethodDelete, "/api/assets/resources/res-1", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if len(resRepo.rows) != 0 {
		t.Fatal("resource should be deleted")
	}
}
