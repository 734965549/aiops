package cloudrun

import (
	"context"
	"testing"

	integdomain "github.com/734965549/aiops/internal/integration/domain"
	integcred "github.com/734965549/aiops/internal/integration/infrastructure/credential"
	apperr "github.com/734965549/aiops/pkg/errors"
)

type memAccountRepo struct {
	byID map[string]*integdomain.IntegrationAccount
}

func (r *memAccountRepo) Create(_ context.Context, account *integdomain.IntegrationAccount) error {
	cp := *account
	r.byID[account.AccountID] = &cp
	return nil
}

func (r *memAccountRepo) Update(_ context.Context, account *integdomain.IntegrationAccount) error {
	cp := *account
	r.byID[account.AccountID] = &cp
	return nil
}

func (r *memAccountRepo) GetByID(_ context.Context, accountID string) (*integdomain.IntegrationAccount, error) {
	account, ok := r.byID[accountID]
	if !ok {
		return nil, integdomain.ErrNotFound
	}
	cp := *account
	return &cp, nil
}

func (r *memAccountRepo) List(_ context.Context, filter integdomain.AccountFilter) ([]integdomain.IntegrationAccount, error) {
	return nil, nil
}

func (r *memAccountRepo) Count(_ context.Context, filter integdomain.AccountFilter) (int64, error) {
	return 0, nil
}

func (r *memAccountRepo) SoftDelete(_ context.Context, accountID string) error {
	delete(r.byID, accountID)
	return nil
}

type memCredRepo struct {
	byAccount map[string]*integdomain.CredentialRef
}

func (r *memCredRepo) Create(_ context.Context, ref *integdomain.CredentialRef) error {
	cp := *ref
	r.byAccount[ref.AccountID] = &cp
	return nil
}

func (r *memCredRepo) Update(_ context.Context, ref *integdomain.CredentialRef) error {
	cp := *ref
	r.byAccount[ref.AccountID] = &cp
	return nil
}

func (r *memCredRepo) GetByAccountID(_ context.Context, accountID string) (*integdomain.CredentialRef, error) {
	ref, ok := r.byAccount[accountID]
	if !ok {
		return nil, integdomain.ErrNotFound
	}
	cp := *ref
	return &cp, nil
}

func (r *memCredRepo) DeleteByAccountID(_ context.Context, accountID string) error {
	delete(r.byAccount, accountID)
	return nil
}

func newResolverFixture(t *testing.T) (*CredentialResolver, *memAccountRepo, *memCredRepo, integdomain.CredentialVault) {
	t.Helper()
	vault, err := integcred.NewVault("unit-test-cloudrun-credential-key", 1)
	if err != nil {
		t.Fatalf("new vault: %v", err)
	}
	accounts := &memAccountRepo{byID: map[string]*integdomain.IntegrationAccount{}}
	creds := &memCredRepo{byAccount: map[string]*integdomain.CredentialRef{}}
	return NewCredentialResolver(accounts, creds, vault), accounts, creds, vault
}

func seedHuaweiAccount(t *testing.T, accounts *memAccountRepo, creds *memCredRepo, vault integdomain.CredentialVault, accountID string) {
	t.Helper()
	_ = accounts.Create(context.Background(), &integdomain.IntegrationAccount{
		AccountID: accountID,
		Name:      "huawei-prod",
		Provider:  integdomain.ProviderHuaweiCloud,
		AuthType:  integdomain.AuthAKSK,
		ProjectID: "proj-cn-north-4",
		Enabled:   true,
	})
	ciphertext, _, err := vault.Encrypt(integdomain.CredentialMaterial{
		"access_key": "AKRESOLVED",
		"secret_key": "SKRESOLVED",
	})
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	_ = creds.Create(context.Background(), &integdomain.CredentialRef{
		CredentialRefID: "ref-1",
		AccountID:       accountID,
		Ciphertext:      ciphertext,
	})
}

func TestResolveHuaweiCloudSuccess(t *testing.T) {
	resolver, accounts, creds, vault := newResolverFixture(t)
	seedHuaweiAccount(t, accounts, creds, vault, "acc-1")
	cred, err := resolver.ResolveHuaweiCloud(context.Background(), "acc-1")
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if cred.AccessKey != "AKRESOLVED" || cred.SecretKey != "SKRESOLVED" {
		t.Fatalf("unexpected credential material")
	}
	if cred.ProjectID != "proj-cn-north-4" {
		t.Fatalf("expected project id, got %q", cred.ProjectID)
	}
}

func TestResolveHuaweiCloudRejectsNonHuaweiProvider(t *testing.T) {
	resolver, accounts, creds, vault := newResolverFixture(t)
	seedHuaweiAccount(t, accounts, creds, vault, "acc-1")
	account, _ := accounts.GetByID(context.Background(), "acc-1")
	account.Provider = integdomain.ProviderPrometheus
	_ = accounts.Update(context.Background(), account)
	_, err := resolver.ResolveHuaweiCloud(context.Background(), "acc-1")
	if apperr.CodeOf(err) != apperr.CodeFailedPrecondition {
		t.Fatalf("expected failed precondition, got %v", err)
	}
}

func TestResolveHuaweiCloudRejectsDisabledAndWrongAuth(t *testing.T) {
	resolver, accounts, creds, vault := newResolverFixture(t)
	seedHuaweiAccount(t, accounts, creds, vault, "acc-1")
	account, _ := accounts.GetByID(context.Background(), "acc-1")
	account.Enabled = false
	_ = accounts.Update(context.Background(), account)
	if _, err := resolver.ResolveHuaweiCloud(context.Background(), "acc-1"); apperr.CodeOf(err) != apperr.CodeFailedPrecondition {
		t.Fatalf("disabled account: expected failed precondition, got %v", err)
	}
	account.Enabled = true
	account.AuthType = integdomain.AuthAgency
	_ = accounts.Update(context.Background(), account)
	if _, err := resolver.ResolveHuaweiCloud(context.Background(), "acc-1"); apperr.CodeOf(err) != apperr.CodeFailedPrecondition {
		t.Fatalf("agency auth: expected failed precondition, got %v", err)
	}
}

func TestResolveHuaweiCloudRequiresProjectIDAndCredential(t *testing.T) {
	resolver, accounts, creds, vault := newResolverFixture(t)
	seedHuaweiAccount(t, accounts, creds, vault, "acc-1")
	account, _ := accounts.GetByID(context.Background(), "acc-1")
	account.ProjectID = ""
	_ = accounts.Update(context.Background(), account)
	if _, err := resolver.ResolveHuaweiCloud(context.Background(), "acc-1"); apperr.CodeOf(err) != apperr.CodeFailedPrecondition {
		t.Fatalf("missing project id: expected failed precondition, got %v", err)
	}
	account.ProjectID = "proj-1"
	_ = accounts.Update(context.Background(), account)
	_ = creds.DeleteByAccountID(context.Background(), "acc-1")
	if _, err := resolver.ResolveHuaweiCloud(context.Background(), "acc-1"); apperr.CodeOf(err) != apperr.CodeFailedPrecondition {
		t.Fatalf("missing credential: expected failed precondition, got %v", err)
	}
}

func TestResolveHuaweiCloudMissingAccount(t *testing.T) {
	resolver, _, _, _ := newResolverFixture(t)
	_, err := resolver.ResolveHuaweiCloud(context.Background(), "acc-absent")
	if apperr.CodeOf(err) != apperr.CodeFailedPrecondition {
		t.Fatalf("expected failed precondition, got %v", err)
	}
	if _, err := resolver.ResolveHuaweiCloud(context.Background(), ""); apperr.CodeOf(err) != apperr.CodeInvalidArgument {
		t.Fatalf("empty account id: expected invalid argument, got %v", err)
	}
}

func TestNilResolverFailsClosed(t *testing.T) {
	var resolver *CredentialResolver
	_, err := resolver.ResolveHuaweiCloud(context.Background(), "acc-1")
	if apperr.CodeOf(err) != apperr.CodeUnavailable {
		t.Fatalf("expected unavailable, got %v", err)
	}
}
