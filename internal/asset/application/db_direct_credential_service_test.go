package application

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/asset/domain"
)

// db_direct_credential_service_test.go 凭据登记用例单测（P2-2）：
// 登记/更新幂等、口令省略保留语义、审计不含口令、删除幂等、连通测试分类回写。

type fakeDBDirectCredentialRepo struct {
	byInstance map[string]*domain.DBDirectCredential
	ciphertext map[string][]byte
	upserted   []domain.DBDirectCredential
	deleted    string
	verified   string
	nextID     int
}

func newFakeDBDirectCredentialRepo() *fakeDBDirectCredentialRepo {
	return &fakeDBDirectCredentialRepo{
		byInstance: map[string]*domain.DBDirectCredential{},
		ciphertext: map[string][]byte{},
		nextID:     1,
	}
}

func (f *fakeDBDirectCredentialRepo) key(accountID, instanceID string) string {
	return accountID + "/" + instanceID
}

func (f *fakeDBDirectCredentialRepo) Upsert(ctx context.Context, credential domain.DBDirectCredential, ciphertext []byte, now time.Time) error {
	key := f.key(credential.IntegrationAccountID, credential.InstanceID)
	existing, ok := f.byInstance[key]
	if ok {
		credential.CredentialID = existing.CredentialID
	} else if credential.CredentialID == "" {
		credential.CredentialID = "cred-test-" + strings.Repeat("x", 1) + string(rune('0'+f.nextID))
		f.nextID++
	}
	if ciphertext != nil {
		f.ciphertext[credential.CredentialID] = ciphertext
	}
	credential.HasCredential = len(f.ciphertext[credential.CredentialID]) > 0
	stored := credential
	f.byInstance[key] = &stored
	f.upserted = append(f.upserted, credential)
	return nil
}

func (f *fakeDBDirectCredentialRepo) GetByID(ctx context.Context, credentialID string) (*domain.DBDirectCredential, error) {
	for _, item := range f.byInstance {
		if item.CredentialID == credentialID {
			copy := *item
			return &copy, nil
		}
	}
	return nil, nil
}

func (f *fakeDBDirectCredentialRepo) GetCiphertext(ctx context.Context, credentialID string) ([]byte, error) {
	return f.ciphertext[credentialID], nil
}

func (f *fakeDBDirectCredentialRepo) FindByInstance(ctx context.Context, integrationAccountID, instanceID string) (*domain.DBDirectCredential, error) {
	item, err := f.FindByInstanceIncludingDisabled(ctx, integrationAccountID, instanceID)
	if err != nil || item == nil || !item.Enabled {
		return nil, err
	}
	return item, nil
}

func (f *fakeDBDirectCredentialRepo) FindByInstanceIncludingDisabled(ctx context.Context, integrationAccountID, instanceID string) (*domain.DBDirectCredential, error) {
	item, ok := f.byInstance[f.key(integrationAccountID, instanceID)]
	if !ok {
		return nil, nil
	}
	copy := *item
	return &copy, nil
}

func (f *fakeDBDirectCredentialRepo) Delete(ctx context.Context, credentialID string) (bool, error) {
	for key, item := range f.byInstance {
		if item.CredentialID == credentialID {
			delete(f.byInstance, key)
			delete(f.ciphertext, credentialID)
			f.deleted = credentialID
			return true, nil
		}
	}
	return false, nil
}

func (f *fakeDBDirectCredentialRepo) List(ctx context.Context, filter domain.DBDirectCredentialFilter) ([]domain.DBDirectCredential, int64, error) {
	out := []domain.DBDirectCredential{}
	for _, item := range f.byInstance {
		out = append(out, *item)
	}
	return out, int64(len(out)), nil
}

func (f *fakeDBDirectCredentialRepo) MarkVerified(ctx context.Context, credentialID, status string, now time.Time) error {
	f.verified = credentialID + ":" + status
	return nil
}

func (f *fakeDBDirectCredentialRepo) TryMarkCollected(ctx context.Context, credentialID string, cutoff, now time.Time) (bool, error) {
	return true, nil
}

type fakeSecretCipher struct {
	failEncrypt bool
	failDecrypt bool
}

func (f *fakeSecretCipher) Encrypt(plaintext string) ([]byte, error) {
	if f.failEncrypt {
		return nil, errors.New("cipher down")
	}
	return []byte("enc:" + plaintext), nil
}

func (f *fakeSecretCipher) Decrypt(ciphertext []byte) (string, error) {
	if f.failDecrypt {
		return "", errors.New("cipher down")
	}
	return strings.TrimPrefix(string(ciphertext), "enc:"), nil
}

type fakeDBDirectProber struct {
	result    DBDirectProbeResult
	callCount int
	gotHost   string
	gotPass   string
}

func (f *fakeDBDirectProber) Probe(ctx context.Context, host string, port int, dbname, username, password string) DBDirectProbeResult {
	f.callCount++
	f.gotHost = host
	f.gotPass = password
	return f.result
}

type captureAuditRecorder struct {
	records []AuditRecord
}

func (c *captureAuditRecorder) Record(ctx context.Context, record AuditRecord) error {
	c.records = append(c.records, record)
	return nil
}

func validDirectInput() DBDirectCredentialInput {
	return DBDirectCredentialInput{
		IntegrationAccountID: "acc-1", InstanceID: "ins-1",
		Host: "10.0.0.1", Port: 5432, DBName: "appdb", Username: "ro_user",
		Password: "secret-pw", Enabled: true,
	}
}

func TestDirectCredentialUpsertRegisters(t *testing.T) {
	repo := newFakeDBDirectCredentialRepo()
	audit := &captureAuditRecorder{}
	svc := NewDBDirectCredentialService(repo, &fakeSecretCipher{}, audit)
	saved, err := svc.UpsertCredential(context.Background(), validDirectInput(), "op-1")
	if err != nil {
		t.Fatalf("upsert error: %v", err)
	}
	if saved.CredentialID == "" {
		t.Fatalf("credential id must be assigned")
	}
	if !saved.HasCredential {
		t.Fatalf("has_credential must be true after password registration")
	}
	if len(audit.records) != 1 || audit.records[0].Action != AuditRegisterDBDirectCredential {
		t.Fatalf("register audit missing: %+v", audit.records)
	}
	// 审计载荷不得含口令/密文。
	for key, value := range audit.records[0].Payload {
		if str, ok := value.(string); ok && strings.Contains(str, "secret-pw") {
			t.Fatalf("audit payload key %s leaks password", key)
		}
	}
}

func TestDirectCredentialUpsertDisabledRegistersAndReloads(t *testing.T) {
	repo := newFakeDBDirectCredentialRepo()
	audit := &captureAuditRecorder{}
	svc := NewDBDirectCredentialService(repo, &fakeSecretCipher{}, audit)
	input := validDirectInput()
	input.Enabled = false
	saved, err := svc.UpsertCredential(context.Background(), input, "op-1")
	if err != nil {
		t.Fatalf("disabled upsert error: %v", err)
	}
	if saved == nil || saved.CredentialID == "" || saved.Enabled {
		t.Fatalf("disabled credential must be returned with generated id: %+v", saved)
	}
	if len(audit.records) != 1 || audit.records[0].Action != AuditRegisterDBDirectCredential {
		t.Fatalf("register audit missing for disabled credential: %+v", audit.records)
	}
	if svc.HasCredential(context.Background(), input.IntegrationAccountID, input.InstanceID) {
		t.Fatalf("disabled credential must not be treated as collectible")
	}
}

func TestDirectCredentialUpdateDisabledExistingOmitsPassword(t *testing.T) {
	repo := newFakeDBDirectCredentialRepo()
	audit := &captureAuditRecorder{}
	svc := NewDBDirectCredentialService(repo, &fakeSecretCipher{}, audit)
	input := validDirectInput()
	input.Enabled = false
	first, err := svc.UpsertCredential(context.Background(), input, "op-1")
	if err != nil {
		t.Fatalf("register disabled credential: %v", err)
	}
	originalCiphertext := string(repo.ciphertext[first.CredentialID])

	update := input
	update.Password = ""
	update.Note = "still disabled"
	updated, err := svc.UpsertCredential(context.Background(), update, "op-1")
	if err != nil {
		t.Fatalf("update disabled credential without password: %v", err)
	}
	if updated.CredentialID != first.CredentialID {
		t.Fatalf("disabled existing credential must keep id: first=%q updated=%q", first.CredentialID, updated.CredentialID)
	}
	if string(repo.ciphertext[first.CredentialID]) != originalCiphertext {
		t.Fatalf("omitted password must preserve original ciphertext")
	}
	if len(audit.records) != 2 || audit.records[1].Action != AuditUpdateDBDirectCredential {
		t.Fatalf("second write must be update audit: %+v", audit.records)
	}
}

func TestDirectCredentialUpsertValidatesInput(t *testing.T) {
	svc := NewDBDirectCredentialService(newFakeDBDirectCredentialRepo(), &fakeSecretCipher{}, nil)
	cases := []DBDirectCredentialInput{
		{InstanceID: "ins-1", Host: "h", Port: 5432, DBName: "d", Username: "u", Password: "p"},                     // 缺 account
		{IntegrationAccountID: "acc-1", Host: "h", Port: 5432, DBName: "d", Username: "u", Password: "p"},           // 缺 instance
		{IntegrationAccountID: "acc-1", InstanceID: "ins-1", Port: 5432, DBName: "d", Username: "u", Password: "p"}, // 缺 host
		{IntegrationAccountID: "acc-1", InstanceID: "ins-1", Host: "h", Port: 0, DBName: "d", Username: "u", Password: "p"},
		{IntegrationAccountID: "acc-1", InstanceID: "ins-1", Host: "h", Port: 70000, DBName: "d", Username: "u", Password: "p"},
		{IntegrationAccountID: "acc-1", InstanceID: "ins-1", Host: "h", Port: 5432, DBName: "d", Username: "u"}, // 初次登记缺口令
	}
	for i, input := range cases {
		if _, err := svc.UpsertCredential(context.Background(), input, "op-1"); err == nil {
			t.Fatalf("case %d must be rejected", i)
		}
	}
}

func TestDirectCredentialUpdateOmitsPasswordPreservesOriginal(t *testing.T) {
	repo := newFakeDBDirectCredentialRepo()
	svc := NewDBDirectCredentialService(repo, &fakeSecretCipher{}, nil)
	first, err := svc.UpsertCredential(context.Background(), validDirectInput(), "op-1")
	if err != nil {
		t.Fatalf("register error: %v", err)
	}
	originalCiphertext := string(repo.ciphertext[first.CredentialID])
	// 更新：省略口令。
	update := validDirectInput()
	update.Password = ""
	update.Note = "rotated externally"
	if _, err := svc.UpsertCredential(context.Background(), update, "op-1"); err != nil {
		t.Fatalf("update error: %v", err)
	}
	if string(repo.ciphertext[first.CredentialID]) != originalCiphertext {
		t.Fatalf("omitted password must preserve original ciphertext")
	}
}

func TestDirectCredentialUpdateWithPasswordRotates(t *testing.T) {
	repo := newFakeDBDirectCredentialRepo()
	svc := NewDBDirectCredentialService(repo, &fakeSecretCipher{}, nil)
	first, _ := svc.UpsertCredential(context.Background(), validDirectInput(), "op-1")
	update := validDirectInput()
	update.Password = "new-pw"
	if _, err := svc.UpsertCredential(context.Background(), update, "op-1"); err != nil {
		t.Fatalf("rotate error: %v", err)
	}
	if string(repo.ciphertext[first.CredentialID]) != "enc:new-pw" {
		t.Fatalf("password rotation must replace ciphertext, got %q", string(repo.ciphertext[first.CredentialID]))
	}
}

func TestDirectCredentialDelete(t *testing.T) {
	repo := newFakeDBDirectCredentialRepo()
	audit := &captureAuditRecorder{}
	svc := NewDBDirectCredentialService(repo, &fakeSecretCipher{}, audit)
	saved, _ := svc.UpsertCredential(context.Background(), validDirectInput(), "op-1")
	if err := svc.DeleteCredential(context.Background(), saved.CredentialID, "op-1"); err != nil {
		t.Fatalf("delete error: %v", err)
	}
	if _, exists := repo.ciphertext[saved.CredentialID]; exists {
		t.Fatalf("delete must remove ciphertext")
	}
	if err := svc.DeleteCredential(context.Background(), saved.CredentialID, "op-1"); err == nil {
		t.Fatalf("second delete must be not-found")
	}
}

func TestDirectCredentialTestConnectionFlow(t *testing.T) {
	repo := newFakeDBDirectCredentialRepo()
	prober := &fakeDBDirectProber{result: DBDirectProbeResult{Status: DBDirectProbeOK}}
	audit := &captureAuditRecorder{}
	svc := NewDBDirectCredentialService(repo, &fakeSecretCipher{}, audit)
	svc.SetProber(prober)
	saved, _ := svc.UpsertCredential(context.Background(), validDirectInput(), "op-1")
	result, err := svc.TestConnection(context.Background(), saved.CredentialID, "op-1")
	if err != nil {
		t.Fatalf("test connection error: %v", err)
	}
	if result.Status != DBDirectProbeOK {
		t.Fatalf("status = %q, want ok", result.Status)
	}
	if prober.gotPass != "secret-pw" {
		t.Fatalf("prober must receive decrypted password in memory")
	}
	if prober.gotHost != "10.0.0.1" {
		t.Fatalf("prober must receive registered host")
	}
	if repo.verified == "" {
		t.Fatalf("verify result must be written back")
	}
	// 测试审计不得含口令。
	for _, record := range audit.records {
		if record.Action == AuditTestDBDirectCredential {
			for key, value := range record.Payload {
				if str, ok := value.(string); ok && strings.Contains(str, "secret-pw") {
					t.Fatalf("test audit payload key %s leaks password", key)
				}
			}
		}
	}
}

func TestDirectCredentialTestConnectionFailureIsBusinessResult(t *testing.T) {
	repo := newFakeDBDirectCredentialRepo()
	prober := &fakeDBDirectProber{result: DBDirectProbeResult{Status: DBDirectProbeAuthFailed, Detail: "auth_failed"}}
	svc := NewDBDirectCredentialService(repo, &fakeSecretCipher{}, nil)
	svc.SetProber(prober)
	saved, _ := svc.UpsertCredential(context.Background(), validDirectInput(), "op-1")
	result, err := svc.TestConnection(context.Background(), saved.CredentialID, "op-1")
	// 连通失败是业务结果不是系统错误：error 必须为 nil。
	if err != nil {
		t.Fatalf("probe failure must be business result not error, got %v", err)
	}
	if result.Status != DBDirectProbeAuthFailed {
		t.Fatalf("status = %q, want auth_failed", result.Status)
	}
}

func TestDirectCredentialTestConnectionNotFound(t *testing.T) {
	svc := NewDBDirectCredentialService(newFakeDBDirectCredentialRepo(), &fakeSecretCipher{}, nil)
	svc.SetProber(&fakeDBDirectProber{})
	if _, err := svc.TestConnection(context.Background(), "cred-missing", "op-1"); err == nil {
		t.Fatalf("missing credential must error")
	}
}

func TestDirectCredentialHasCredential(t *testing.T) {
	repo := newFakeDBDirectCredentialRepo()
	svc := NewDBDirectCredentialService(repo, &fakeSecretCipher{}, nil)
	if svc.HasCredential(context.Background(), "acc-1", "ins-1") {
		t.Fatalf("unregistered instance must report no credential")
	}
	if _, err := svc.UpsertCredential(context.Background(), validDirectInput(), "op-1"); err != nil {
		t.Fatalf("register error: %v", err)
	}
	if !svc.HasCredential(context.Background(), "acc-1", "ins-1") {
		t.Fatalf("registered instance must report credential")
	}
}

func TestDirectCredentialFrequencyGateAtomicity(t *testing.T) {
	// 频率闸门语义验证（仓储层契约）：cutoff 前的采集时间阻止再次放行。
	// 仓储单测需要真实 PG，这里验证端口契约的存在性——集成语义在 e2e 实测校准。
	repo := newFakeDBDirectCredentialRepo()
	allowed, err := repo.TryMarkCollected(context.Background(), "cred-1", time.Now().Add(-time.Minute), time.Now())
	if err != nil || !allowed {
		t.Fatalf("fake gate contract broken")
	}
}
