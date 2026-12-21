package application

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/734965549/aiops/internal/integration/domain"
	"github.com/734965549/aiops/internal/integration/infrastructure/credential"
	apperr "github.com/734965549/aiops/pkg/errors"
)

type fakeUnitOfWork struct {
	repos domain.TransactionRepositories
}

func (f *fakeUnitOfWork) WithinTransaction(ctx context.Context, fn func(ctx context.Context, repos domain.TransactionRepositories) error) error {
	return fn(ctx, f.repos)
}

type memAccountRepo struct {
	byID map[string]*domain.IntegrationAccount
}

func newMemAccountRepo() *memAccountRepo {
	return &memAccountRepo{byID: map[string]*domain.IntegrationAccount{}}
}

func (r *memAccountRepo) Create(_ context.Context, account *domain.IntegrationAccount) error {
	cp := *account
	r.byID[account.AccountID] = &cp
	return nil
}

func (r *memAccountRepo) Update(_ context.Context, account *domain.IntegrationAccount) error {
	if _, ok := r.byID[account.AccountID]; !ok {
		return domain.ErrNotFound
	}
	cp := *account
	r.byID[account.AccountID] = &cp
	return nil
}

func (r *memAccountRepo) GetByID(_ context.Context, accountID string) (*domain.IntegrationAccount, error) {
	acc, ok := r.byID[accountID]
	if !ok {
		return nil, domain.ErrNotFound
	}
	cp := *acc
	return &cp, nil
}

func (r *memAccountRepo) List(context.Context, domain.AccountFilter) ([]domain.IntegrationAccount, error) {
	return nil, nil
}

func (r *memAccountRepo) Count(context.Context, domain.AccountFilter) (int64, error) {
	return 0, nil
}

func (r *memAccountRepo) SoftDelete(_ context.Context, accountID string) error {
	acc, ok := r.byID[accountID]
	if !ok {
		return domain.ErrNotFound
	}
	acc.Deleted = true
	acc.Enabled = false
	return nil
}

type memCredentialRepo struct {
	byAccount map[string]*domain.CredentialRef
}

func newMemCredentialRepo() *memCredentialRepo {
	return &memCredentialRepo{byAccount: map[string]*domain.CredentialRef{}}
}

func (r *memCredentialRepo) Create(_ context.Context, ref *domain.CredentialRef) error {
	cp := *ref
	r.byAccount[ref.AccountID] = &cp
	return nil
}

func (r *memCredentialRepo) Update(_ context.Context, ref *domain.CredentialRef) error {
	if _, ok := r.byAccount[ref.AccountID]; !ok {
		return domain.ErrNotFound
	}
	cp := *ref
	r.byAccount[ref.AccountID] = &cp
	return nil
}

func (r *memCredentialRepo) GetByAccountID(_ context.Context, accountID string) (*domain.CredentialRef, error) {
	ref, ok := r.byAccount[accountID]
	if !ok {
		return nil, domain.ErrNotFound
	}
	cp := *ref
	return &cp, nil
}

func (r *memCredentialRepo) DeleteByAccountID(_ context.Context, accountID string) error {
	delete(r.byAccount, accountID)
	return nil
}

type memCapabilityRepo struct {
	byAccount map[string][]domain.Capability
}

func newMemCapabilityRepo() *memCapabilityRepo {
	return &memCapabilityRepo{byAccount: map[string][]domain.Capability{}}
}

func (r *memCapabilityRepo) ReplaceForAccount(_ context.Context, accountID string, caps []domain.Capability) error {
	cp := append([]domain.Capability(nil), caps...)
	r.byAccount[accountID] = cp
	return nil
}

func (r *memCapabilityRepo) ListByAccountID(_ context.Context, accountID string) ([]domain.Capability, error) {
	return r.byAccount[accountID], nil
}

type memCheckRepo struct {
	latest map[string]*domain.ConnectivityCheck
}

func newMemCheckRepo() *memCheckRepo {
	return &memCheckRepo{latest: map[string]*domain.ConnectivityCheck{}}
}

func (r *memCheckRepo) Create(_ context.Context, check *domain.ConnectivityCheck) error {
	cp := *check
	r.latest[check.AccountID] = &cp
	return nil
}

func (r *memCheckRepo) LatestByAccountID(_ context.Context, accountID string) (*domain.ConnectivityCheck, error) {
	check, ok := r.latest[accountID]
	if !ok {
		return nil, domain.ErrNotFound
	}
	cp := *check
	return &cp, nil
}

func newTestAccountService(t *testing.T) (*AccountService, *memAccountRepo, *memCredentialRepo) {
	t.Helper()
	accounts := newMemAccountRepo()
	creds := newMemCredentialRepo()
	caps := newMemCapabilityRepo()
	checks := newMemCheckRepo()
	vault, err := credential.NewVault("unit-test-credential-key", 1)
	if err != nil {
		t.Fatalf("new vault: %v", err)
	}
	uow := &fakeUnitOfWork{repos: domain.TransactionRepositories{
		Accounts: accounts, Credentials: creds, Capabilities: caps, Checks: checks,
	}}
	svc := NewAccountService(accounts, creds, caps, checks, vault, nil, nil, uow)
	return svc, accounts, creds
}

func TestDeletePurgesCredentials(t *testing.T) {
	svc, _, creds := newTestAccountService(t)
	dto, err := svc.Create(context.Background(), Actor{UserID: "u1"}, CreateAccountInput{
		Name:       "hw-aksk",
		Provider:   string(domain.ProviderHuaweiCloud),
		AuthType:   string(domain.AuthAKSK),
		Regions:    []string{"cn-south-1"},
		ProjectID:  "proj-1",
		Credential: map[string]string{"access_key": "AK", "secret_key": "SK"},
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := creds.GetByAccountID(context.Background(), dto.AccountID); err != nil {
		t.Fatalf("credential should exist before delete: %v", err)
	}
	if err := svc.Delete(context.Background(), dto.AccountID, Actor{UserID: "u1"}); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := creds.GetByAccountID(context.Background(), dto.AccountID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("credential should be purged after delete, got err=%v", err)
	}
	if _, err := svc.Get(context.Background(), dto.AccountID); err == nil {
		t.Fatal("account should be soft-deleted and no longer active")
	}
}

func TestCreateAuthNoneSkipsCredentialVault(t *testing.T) {
	svc, accounts, creds := newTestAccountService(t)
	dto, err := svc.Create(context.Background(), Actor{UserID: "u1"}, CreateAccountInput{
		Name: "prom-no-auth", Provider: string(domain.ProviderPrometheus), AuthType: string(domain.AuthNone),
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if dto.HasCredential {
		t.Fatal("expected has_credential=false for auth_type=none without credential")
	}
	acc := accounts.byID[dto.AccountID]
	if acc.CredentialRefID != "" {
		t.Fatalf("expected empty credential_ref_id, got %q", acc.CredentialRefID)
	}
	if len(creds.byAccount) != 0 {
		t.Fatal("expected no credential ref stored")
	}
}

func TestCreateAuthNoneStoresOptionalConfig(t *testing.T) {
	svc, accounts, creds := newTestAccountService(t)
	dto, err := svc.Create(context.Background(), Actor{UserID: "u1"}, CreateAccountInput{
		Name: "prom-config", Provider: string(domain.ProviderPrometheus), AuthType: string(domain.AuthNone),
		Credential: map[string]string{"base_url": "http://127.0.0.1:9090"},
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if !dto.HasCredential {
		t.Fatal("expected has_credential=true when optional config provided")
	}
	if accounts.byID[dto.AccountID].CredentialRefID == "" {
		t.Fatal("expected credential_ref_id set")
	}
	if len(creds.byAccount) != 1 {
		t.Fatalf("expected one credential ref, got %d", len(creds.byAccount))
	}
}

func TestCreateStoresExtraConfig(t *testing.T) {
	svc, accounts, _ := newTestAccountService(t)
	dto, err := svc.Create(context.Background(), Actor{UserID: "u1"}, CreateAccountInput{
		Name: "hw-ces", Provider: string(domain.ProviderHuaweiCloud), AuthType: string(domain.AuthNone),
		ExtraConfig: map[string]any{"sync_mode": "ces", "max_resources": float64(5000)},
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	acc := accounts.byID[dto.AccountID]
	if string(acc.ExtraConfig) != `{"max_resources":5000,"sync_mode":"ces"}` {
		t.Fatalf("extra_config = %s", string(acc.ExtraConfig))
	}
	if dto.ExtraConfig["sync_mode"] != "ces" {
		t.Fatalf("dto extra_config = %+v", dto.ExtraConfig)
	}
}

// TestCreateHuaweiEmptyExtraConfigDefaultsToNative 验证华为账号未传 extra_config 时显式落库 native
// （native-first N3 默认值翻转，见 docs/adr-huawei-native-first-sync.md 决策 1/Q2：
// 显式写入避免依赖解析器默认值；依赖 CES 分组口径的账号需显式钉住 sync_mode=ces/hybrid）。
func TestCreateHuaweiEmptyExtraConfigDefaultsToNative(t *testing.T) {
	svc, accounts, _ := newTestAccountService(t)
	dto, err := svc.Create(context.Background(), Actor{UserID: "u1"}, CreateAccountInput{
		Name: "hw-default-native", Provider: string(domain.ProviderHuaweiCloud), AuthType: string(domain.AuthNone),
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	acc := accounts.byID[dto.AccountID]
	if string(acc.ExtraConfig) != `{"sync_mode":"native"}` {
		t.Fatalf("extra_config = %s, want {\"sync_mode\":\"native\"}", string(acc.ExtraConfig))
	}
	if dto.ExtraConfig["sync_mode"] != "native" {
		t.Fatalf("dto extra_config = %+v, want sync_mode=native", dto.ExtraConfig)
	}
}

// TestCreateNonHuaweiEmptyExtraConfigStaysEmpty 验证非华为账号未传 extra_config 时仍写 {}，
// 不受华为默认 ces 逻辑影响。
func TestCreateNonHuaweiEmptyExtraConfigStaysEmpty(t *testing.T) {
	svc, accounts, _ := newTestAccountService(t)
	dto, err := svc.Create(context.Background(), Actor{UserID: "u1"}, CreateAccountInput{
		Name: "prom-empty", Provider: string(domain.ProviderPrometheus), AuthType: string(domain.AuthNone),
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	acc := accounts.byID[dto.AccountID]
	if string(acc.ExtraConfig) != `{}` {
		t.Fatalf("extra_config = %s, want {}", string(acc.ExtraConfig))
	}
}

func TestCreateRejectsSecretInExtraConfig(t *testing.T) {
	cases := []struct {
		name  string
		extra map[string]any
	}{
		{"secret key", map[string]any{"secret_key": "do-not-store"}},
		{"private key", map[string]any{"private_key": "do-not-store"}},
		{"encryption key", map[string]any{"encryption_key": "do-not-store"}},
		{"client key nested", map[string]any{"nested": map[string]any{"client_key": "do-not-store"}}},
		{"private key in array", map[string]any{"items": []any{map[string]any{"private_key": "do-not-store"}}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc, _, _ := newTestAccountService(t)
			_, err := svc.Create(context.Background(), Actor{UserID: "u1"}, CreateAccountInput{
				Name: "hw-bad", Provider: string(domain.ProviderHuaweiCloud), AuthType: string(domain.AuthNone),
				ExtraConfig: tc.extra,
			})
			if err == nil {
				t.Fatal("expected extra_config secret rejection")
			}
		})
	}
}

func TestCreateRejectsInvalidHuaweiExtraConfig(t *testing.T) {
	cases := []struct {
		name  string
		extra map[string]any
	}{
		{"invalid sync mode", map[string]any{"sync_mode": "bad"}},
		{"max too large", map[string]any{"max_resources": float64(20001)}},
		{"max wrong type", map[string]any{"max_resources": "20000"}},
		{"per type budget too large", map[string]any{"per_type_budget": float64(20001)}},
		{"per type budget wrong type", map[string]any{"per_type_budget": "2000"}},
		{"per type budget non positive", map[string]any{"per_type_budget": float64(0)}},
		{"region projects wrong type", map[string]any{"region_projects": "cn-south-1=pid"}},
		{"region project missing project", map[string]any{"region_projects": []any{map[string]any{"region": "cn-south-1"}}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc, _, _ := newTestAccountService(t)
			_, err := svc.Create(context.Background(), Actor{UserID: "u1"}, CreateAccountInput{
				Name: "hw-bad", Provider: string(domain.ProviderHuaweiCloud), AuthType: string(domain.AuthNone), ExtraConfig: tc.extra,
			})
			if err == nil {
				t.Fatal("expected invalid extra_config rejection")
			}
		})
	}
}

func TestCreateStoresPerTypeBudget(t *testing.T) {
	svc, accounts, _ := newTestAccountService(t)
	dto, err := svc.Create(context.Background(), Actor{UserID: "u1"}, CreateAccountInput{
		Name: "hw-budget", Provider: string(domain.ProviderHuaweiCloud), AuthType: string(domain.AuthNone),
		ExtraConfig: map[string]any{"sync_mode": "native", "per_type_budget": float64(500)},
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	acc := accounts.byID[dto.AccountID]
	if string(acc.ExtraConfig) != `{"per_type_budget":500,"sync_mode":"native"}` {
		t.Fatalf("extra_config = %s", string(acc.ExtraConfig))
	}
}

func TestCheckConnectivityAuthNoneWithoutCredential(t *testing.T) {
	svc, _, _ := newTestAccountService(t)
	dto, err := svc.Create(context.Background(), Actor{UserID: "u1"}, CreateAccountInput{
		Name: "hw-none", Provider: string(domain.ProviderHuaweiCloud), AuthType: string(domain.AuthNone),
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	svc.checkers = map[domain.ProviderType]domain.ProviderChecker{
		domain.ProviderHuaweiCloud: &noopChecker{provider: domain.ProviderHuaweiCloud},
	}
	check, err := svc.CheckConnectivity(context.Background(), dto.AccountID, Actor{UserID: "u1"})
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	if check.Status != string(domain.ConnectivityOK) {
		t.Fatalf("expected ok status, got %q", check.Status)
	}
}

type noopChecker struct{ provider domain.ProviderType }

func (n *noopChecker) Provider() domain.ProviderType { return n.provider }

func (n *noopChecker) CheckConnectivity(_ context.Context, account domain.IntegrationAccount, _ domain.CredentialMaterial) (*domain.ConnectivityCheck, error) {
	return &domain.ConnectivityCheck{
		AccountID: account.AccountID, Status: domain.ConnectivityOK, Provider: account.Provider,
		Capabilities: domain.DefaultCapabilitiesForProvider(account.Provider), Message: "ok",
	}, nil
}

func TestValidateCredentialInputPrometheusNoneAllowsEmptyBaseURL(t *testing.T) {
	if err := validateCredentialInput(domain.ProviderPrometheus, domain.AuthNone, nil); err != nil {
		t.Fatalf("expected nil error, got %v", err)
	}
}

func TestValidateCredentialInputPrometheusAKSKRequiresBaseURL(t *testing.T) {
	err := validateCredentialInput(domain.ProviderPrometheus, domain.AuthAKSK, map[string]string{
		"access_key": "AK", "secret_key": "SK",
	})
	if err == nil {
		t.Fatal("expected base_url required error")
	}
}

func TestCreateRejectsCustomProvider(t *testing.T) {
	svc, _, _ := newTestAccountService(t)
	_, err := svc.Create(context.Background(), Actor{UserID: "u1"}, CreateAccountInput{
		Name: "custom", Provider: "custom", AuthType: string(domain.AuthNone),
	})
	if err == nil {
		t.Fatal("expected invalid provider error for custom")
	}
}

func TestCreateRejectsUnsupportedProviderAuthType(t *testing.T) {
	svc, _, _ := newTestAccountService(t)
	_, err := svc.Create(context.Background(), Actor{UserID: "u1"}, CreateAccountInput{
		Name: "hw-token", Provider: string(domain.ProviderHuaweiCloud), AuthType: string(domain.AuthAPIToken),
		Credential: map[string]string{"api_token": "tok"},
	})
	if err == nil {
		t.Fatal("expected error for huawei_cloud + api_token")
	}
	_, err = svc.Create(context.Background(), Actor{UserID: "u1"}, CreateAccountInput{
		Name: "signoz-aksk", Provider: string(domain.ProviderSigNoz), AuthType: string(domain.AuthAKSK),
		Credential: map[string]string{"access_key": "AK", "secret_key": "SK"},
	})
	if err == nil {
		t.Fatal("expected error for signoz + ak_sk")
	}
}

func TestUpdateRejectsUnsupportedProviderAuthType(t *testing.T) {
	svc, _, _ := newTestAccountService(t)
	dto, err := svc.Create(context.Background(), Actor{UserID: "u1"}, CreateAccountInput{
		Name: "signoz", Provider: string(domain.ProviderSigNoz), AuthType: string(domain.AuthNone),
		Credential: map[string]string{"base_url": "http://127.0.0.1:8080"},
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	authType := string(domain.AuthAKSK)
	_, err = svc.Update(context.Background(), dto.AccountID, Actor{UserID: "u1"}, UpdateAccountInput{
		AuthType: &authType,
	})
	if err == nil {
		t.Fatal("expected error when switching signoz to ak_sk")
	}
}

func TestCreateSigNozRequiresBaseURL(t *testing.T) {
	svc, _, _ := newTestAccountService(t)
	_, err := svc.Create(context.Background(), Actor{UserID: "u1"}, CreateAccountInput{
		Name: "signoz-no-url", Provider: string(domain.ProviderSigNoz), AuthType: string(domain.AuthAPIToken),
		Credential: map[string]string{"api_token": "tok"},
	})
	if err == nil {
		t.Fatal("expected error when signoz credential misses base_url")
	}
	dto, err := svc.Create(context.Background(), Actor{UserID: "u1"}, CreateAccountInput{
		Name: "signoz-ok", Provider: string(domain.ProviderSigNoz), AuthType: string(domain.AuthAPIToken),
		Credential: map[string]string{"api_token": "tok", "base_url": "http://10.0.0.1:8080"},
	})
	if err != nil {
		t.Fatalf("signoz with base_url must be creatable: %v", err)
	}
	if dto.AccountID == "" {
		t.Fatal("account id missing")
	}
}

func TestCreateSigNozNoneRequiresBaseURL(t *testing.T) {
	svc, _, _ := newTestAccountService(t)
	_, err := svc.Create(context.Background(), Actor{UserID: "u1"}, CreateAccountInput{
		Name: "signoz-none-no-url", Provider: string(domain.ProviderSigNoz), AuthType: string(domain.AuthNone),
	})
	if err == nil {
		t.Fatal("none auth must not bypass base_url requirement")
	}
}

func TestUpdateAuthTypeToNonNoneRequiresCredential(t *testing.T) {
	svc, _, _ := newTestAccountService(t)
	dto, err := svc.Create(context.Background(), Actor{UserID: "u1"}, CreateAccountInput{
		Name: "prom", Provider: string(domain.ProviderPrometheus), AuthType: string(domain.AuthNone),
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	authType := string(domain.AuthAPIToken)
	_, err = svc.Update(context.Background(), dto.AccountID, Actor{UserID: "u1"}, UpdateAccountInput{
		AuthType: &authType,
	})
	if err == nil {
		t.Fatal("expected error when switching to api_token without credential")
	}
}

func TestUpdateAuthTypeToNonNoneWithCredential(t *testing.T) {
	svc, _, _ := newTestAccountService(t)
	dto, err := svc.Create(context.Background(), Actor{UserID: "u1"}, CreateAccountInput{
		Name: "prom", Provider: string(domain.ProviderPrometheus), AuthType: string(domain.AuthNone),
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	authType := string(domain.AuthAPIToken)
	updated, err := svc.Update(context.Background(), dto.AccountID, Actor{UserID: "u1"}, UpdateAccountInput{
		AuthType:   &authType,
		Credential: map[string]string{"api_token": "tok", "base_url": "http://127.0.0.1:9090"},
	})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if updated.AuthType != string(domain.AuthAPIToken) {
		t.Fatalf("expected auth_type api_token, got %q", updated.AuthType)
	}
	if !updated.HasCredential {
		t.Fatal("expected has_credential=true after storing credential")
	}
}

func TestUpdateProviderToPrometheusWithoutBaseURLRejectsStoredCredential(t *testing.T) {
	svc, _, _ := newTestAccountService(t)
	dto, err := svc.Create(context.Background(), Actor{UserID: "u1"}, CreateAccountInput{
		Name: "hw", Provider: string(domain.ProviderHuaweiCloud), AuthType: string(domain.AuthAKSK),
		Credential: map[string]string{"access_key": "AK", "secret_key": "SK"},
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	provider := string(domain.ProviderPrometheus)
	authType := string(domain.AuthAKSK)
	_, err = svc.Update(context.Background(), dto.AccountID, Actor{UserID: "u1"}, UpdateAccountInput{
		Provider: &provider,
		AuthType: &authType,
	})
	if err == nil {
		t.Fatal("expected error when switching to prometheus without base_url in stored credential")
	}
}

func TestUpdateProviderRefreshesCapabilities(t *testing.T) {
	svc, _, _ := newTestAccountService(t)
	dto, err := svc.Create(context.Background(), Actor{UserID: "u1"}, CreateAccountInput{
		Name: "prom", Provider: string(domain.ProviderPrometheus), AuthType: string(domain.AuthNone),
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	provider := string(domain.ProviderSigNoz)
	updated, err := svc.Update(context.Background(), dto.AccountID, Actor{UserID: "u1"}, UpdateAccountInput{
		Provider: &provider,
	})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	want := []string{"metrics", "logs", "traces", "topology", "alerts"}
	if len(updated.Capabilities) != len(want) {
		t.Fatalf("expected %d capabilities, got %v", len(want), updated.Capabilities)
	}
	for i, c := range want {
		if updated.Capabilities[i] != c {
			t.Fatalf("expected capabilities %v, got %v", want, updated.Capabilities)
		}
	}
}

func TestSanitizeConnectivityMessageRedactsCredentialValues(t *testing.T) {
	got := sanitizeConnectivityMessage("provider rejected secret-value", "secret-value")
	if got != "connectivity check failed" {
		t.Fatalf("expected generic message, got %q", got)
	}
	got = sanitizeConnectivityMessage("provider timeout")
	if got != "provider timeout" {
		t.Fatalf("expected benign message preserved, got %q", got)
	}
}

func TestNormalizeRegionsDropsDangerousCharacters(t *testing.T) {
	in := []string{"cn-north-4", "evil.com/", "cn south", "cn@north", "cn?north", "ap-southeast-1", "  ", "cn-north-4"}
	got := normalizeRegions(in)
	// 危险字符被丢弃，合法 region 去重后保留并排序
	if len(got) != 2 {
		t.Fatalf("expected 2 safe regions, got %v", got)
	}
	if got[0] != "ap-southeast-1" || got[1] != "cn-north-4" {
		t.Fatalf("unexpected regions: %v", got)
	}
}

func TestNormalizeRegionsAllDangerousYieldsEmpty(t *testing.T) {
	got := normalizeRegions([]string{"evil.com/", "cn?north", "a#b", "x@y"})
	if len(got) != 0 {
		t.Fatalf("expected empty slice for all-dangerous input, got %v", got)
	}
}

func TestValidateRegionsAcceptsValidInput(t *testing.T) {
	cases := []struct {
		provider domain.ProviderType
		regions  []string
	}{
		{domain.ProviderHuaweiCloud, []string{"cn-north-4", "ap-southeast-1"}},
		{domain.ProviderHuaweiCloud, []string{"  cn-north-4  ", ""}},
		{domain.ProviderPrometheus, []string{"CN-North-4"}},
	}
	for _, tc := range cases {
		t.Run(string(tc.provider), func(t *testing.T) {
			if err := validateRegions(tc.provider, tc.regions); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestValidateRegionsRejectsHuaweiInvalidRegions(t *testing.T) {
	cases := []struct {
		name   string
		region string
	}{
		{"uppercase", "CN-North-4"},
		{"leading hyphen", "-cn-north-4"},
		{"trailing hyphen", "cn-north-4-"},
		{"double hyphen", "cn--north"},
		{"underscore", "cn_north"},
		{"slash payload", "evil.com/"},
		{"too long", strings.Repeat("a", huaweiRegionMaxLen+1)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := validateRegions(domain.ProviderHuaweiCloud, []string{tc.region}); err == nil {
				t.Fatalf("expected error for region %q, got nil", tc.region)
			}
		})
	}
}

func TestValidateRegionsRejectsDangerousCharactersForOtherProviders(t *testing.T) {
	for _, p := range []domain.ProviderType{domain.ProviderPrometheus, domain.ProviderSigNoz} {
		t.Run(string(p), func(t *testing.T) {
			if err := validateRegions(p, []string{"evil.com/"}); err == nil {
				t.Fatalf("expected error for dangerous region on %s", p)
			}
		})
	}
}

func TestCreateDatabaseProviderRequiresHostAndDatabase(t *testing.T) {
	svc, _, _ := newTestAccountService(t)
	// 缺 host/database 必须拒绝（批次 12 材料校验钉扎）。
	_, err := svc.Create(context.Background(), Actor{UserID: "u1"}, CreateAccountInput{
		Name: "pg-missing", Provider: string(domain.ProviderPostgreSQL), AuthType: string(domain.AuthAKSK),
		Credential: map[string]string{"access_key": "ro_user", "secret_key": "x"},
	})
	if err == nil {
		t.Fatal("missing host/database must be rejected")
	}
	// 完整材料可建。
	dto, err := svc.Create(context.Background(), Actor{UserID: "u1"}, CreateAccountInput{
		Name: "pg-ok", Provider: string(domain.ProviderPostgreSQL), AuthType: string(domain.AuthAKSK),
		Credential: map[string]string{
			"access_key": "ro_user", "secret_key": "x",
			"host": "pg.internal", "database": "aiops", "port": "5432", "sslmode": "require",
		},
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if !dto.HasCredential {
		t.Fatal("expected has_credential=true")
	}
}

func TestDatabaseProvidersDeriveNoCapabilities(t *testing.T) {
	// 纯凭据载体——无观测能力（批次 12 钉扎，AI 证据采集遍历应自然跳过）。
	for _, p := range []domain.ProviderType{domain.ProviderPostgreSQL, domain.ProviderMySQL} {
		if caps := domain.DefaultCapabilitiesForProvider(p); len(caps) != 0 {
			t.Fatalf("%s must derive zero capabilities, got %v", p, caps)
		}
		if auths := domain.SupportedAuthTypes(p); len(auths) != 1 || auths[0] != domain.AuthAKSK {
			t.Fatalf("%s must derive ak_sk only, got %v", p, auths)
		}
	}
}

func TestCreateRegionProjectsMembershipValidation(t *testing.T) {
	svc, _, _ := newTestAccountService(t)
	// 映射区域属于账号区域集合：通过。
	_, err := svc.Create(context.Background(), Actor{UserID: "u1"}, CreateAccountInput{
		Name: "hw-rp-ok", Provider: string(domain.ProviderHuaweiCloud), AuthType: string(domain.AuthNone),
		Regions: []string{"cn-south-1", "cn-north-4"},
		ExtraConfig: map[string]any{"region_projects": []any{
			map[string]any{"region": "cn-south-1", "project_id": "pid-south"},
			map[string]any{"region": "cn-north-4", "project_id": "pid-north"},
		}},
	})
	if err != nil {
		t.Fatalf("member region mapping must pass: %v", err)
	}
	// 映射区域不属于账号区域集合：拒绝。
	_, err = svc.Create(context.Background(), Actor{UserID: "u1"}, CreateAccountInput{
		Name: "hw-rp-dangling", Provider: string(domain.ProviderHuaweiCloud), AuthType: string(domain.AuthNone),
		Regions: []string{"cn-south-1"},
		ExtraConfig: map[string]any{"region_projects": []any{
			map[string]any{"region": "cn-north-4", "project_id": "pid-north"},
		}},
	})
	if err == nil {
		t.Fatal("dangling region mapping must be rejected")
	}
	if got := apperr.CodeOf(err); got != apperr.CodeInvalidArgument {
		t.Fatalf("expected invalid argument, got %v (%v)", got, err)
	}
}

func TestUpdateRegionRemovalWithDanglingMappingRejected(t *testing.T) {
	svc, _, _ := newTestAccountService(t)
	dto, err := svc.Create(context.Background(), Actor{UserID: "u1"}, CreateAccountInput{
		Name: "hw-rp-update", Provider: string(domain.ProviderHuaweiCloud), AuthType: string(domain.AuthNone),
		Regions: []string{"cn-south-1", "cn-north-4"},
		ExtraConfig: map[string]any{"region_projects": []any{
			map[string]any{"region": "cn-south-1", "project_id": "pid-south"},
			map[string]any{"region": "cn-north-4", "project_id": "pid-north"},
		}},
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	// 仅移除 cn-north-4 区域而不更新 extra_config：残留悬空映射必须被拦截。
	_, err = svc.Update(context.Background(), dto.AccountID, Actor{UserID: "u1"}, UpdateAccountInput{
		RegionsSet: true, Regions: []string{"cn-south-1"},
	})
	if err == nil {
		t.Fatal("region removal leaving dangling mapping must be rejected")
	}
	// 同时更新区域与 extra_config（去掉对应映射）：通过。
	_, err = svc.Update(context.Background(), dto.AccountID, Actor{UserID: "u1"}, UpdateAccountInput{
		RegionsSet: true, Regions: []string{"cn-south-1"},
		ExtraConfigSet: true, ExtraConfig: map[string]any{"region_projects": []any{
			map[string]any{"region": "cn-south-1", "project_id": "pid-south"},
		}},
	})
	if err != nil {
		t.Fatalf("consistent regions+extra_config update must pass: %v", err)
	}
}
