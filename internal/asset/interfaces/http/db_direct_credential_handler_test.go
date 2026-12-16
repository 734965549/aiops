package http

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	assetapp "github.com/734965549/aiops/internal/asset/application"
	assetdomain "github.com/734965549/aiops/internal/asset/domain"
)

// db_direct_credential_handler_test.go 直连凭据登记端点测试（P2-2）：
// 登记/查询/删除/连通测试主路径、鉴权失败、参数错误、口令不回显。

type assetHTTPDirectCredentialRepo struct {
	items      map[string]*assetdomain.DBDirectCredential
	ciphertext map[string][]byte
	nextID     int
}

func newAssetHTTPDirectCredentialRepo() *assetHTTPDirectCredentialRepo {
	return &assetHTTPDirectCredentialRepo{
		items:      map[string]*assetdomain.DBDirectCredential{},
		ciphertext: map[string][]byte{},
		nextID:     1,
	}
}

func (r *assetHTTPDirectCredentialRepo) Upsert(_ context.Context, credential assetdomain.DBDirectCredential, ciphertext []byte, now time.Time) error {
	key := credential.IntegrationAccountID + "/" + credential.InstanceID
	if existing, ok := r.items[key]; ok {
		credential.CredentialID = existing.CredentialID
	} else {
		credential.CredentialID = "cred-http-" + string(rune('a'+r.nextID))
		r.nextID++
	}
	if ciphertext != nil {
		r.ciphertext[credential.CredentialID] = ciphertext
	}
	credential.HasCredential = len(r.ciphertext[credential.CredentialID]) > 0
	stored := credential
	r.items[key] = &stored
	return nil
}

func (r *assetHTTPDirectCredentialRepo) GetByID(_ context.Context, credentialID string) (*assetdomain.DBDirectCredential, error) {
	for _, item := range r.items {
		if item.CredentialID == credentialID {
			cp := *item
			return &cp, nil
		}
	}
	return nil, nil
}

func (r *assetHTTPDirectCredentialRepo) GetCiphertext(_ context.Context, credentialID string) ([]byte, error) {
	return r.ciphertext[credentialID], nil
}

func (r *assetHTTPDirectCredentialRepo) FindByInstance(ctx context.Context, integrationAccountID, instanceID string) (*assetdomain.DBDirectCredential, error) {
	item, err := r.FindByInstanceIncludingDisabled(ctx, integrationAccountID, instanceID)
	if err != nil || item == nil || !item.Enabled {
		return nil, err
	}
	return item, nil
}

func (r *assetHTTPDirectCredentialRepo) FindByInstanceIncludingDisabled(_ context.Context, integrationAccountID, instanceID string) (*assetdomain.DBDirectCredential, error) {
	item, ok := r.items[integrationAccountID+"/"+instanceID]
	if !ok {
		return nil, nil
	}
	cp := *item
	return &cp, nil
}

func (r *assetHTTPDirectCredentialRepo) Delete(_ context.Context, credentialID string) (bool, error) {
	for key, item := range r.items {
		if item.CredentialID == credentialID {
			delete(r.items, key)
			delete(r.ciphertext, credentialID)
			return true, nil
		}
	}
	return false, nil
}

func (r *assetHTTPDirectCredentialRepo) List(_ context.Context, filter assetdomain.DBDirectCredentialFilter) ([]assetdomain.DBDirectCredential, int64, error) {
	out := []assetdomain.DBDirectCredential{}
	for _, item := range r.items {
		out = append(out, *item)
	}
	return out, int64(len(out)), nil
}

func (r *assetHTTPDirectCredentialRepo) MarkVerified(_ context.Context, credentialID, status string, now time.Time) error {
	for _, item := range r.items {
		if item.CredentialID == credentialID {
			item.LastVerifyStatus = status
			item.LastVerifiedAt = &now
		}
	}
	return nil
}

func (r *assetHTTPDirectCredentialRepo) TryMarkCollected(_ context.Context, credentialID string, cutoff, now time.Time) (bool, error) {
	return true, nil
}

type assetHTTPPassThroughCipher struct{}

func (assetHTTPPassThroughCipher) Encrypt(plaintext string) ([]byte, error) {
	return []byte("enc:" + plaintext), nil
}

func (assetHTTPPassThroughCipher) Decrypt(ciphertext []byte) (string, error) {
	return strings.TrimPrefix(string(ciphertext), "enc:"), nil
}

type assetHTTPOKProber struct{}

func (assetHTTPOKProber) Probe(_ context.Context, host string, port int, dbname, username, password string) assetapp.DBDirectProbeResult {
	return assetapp.DBDirectProbeResult{Status: assetapp.DBDirectProbeOK}
}

func directCredentialBody(password string) string {
	return `{"integration_account_id":"acc-1","instance_id":"ins-1","host":"10.0.0.1","port":5432,"dbname":"appdb","username":"ro_user","password":"` + password + `","enabled":true}`
}

func TestDBDirectCredentialEndpoints(t *testing.T) {
	engine, token, _, _ := newAssetHTTPEngine(t, &fakeAssetHTTPAuthorizer{allowed: true})

	// 登记。
	req := httptest.NewRequest(http.MethodPost, "/api/assets/db-direct-credentials", strings.NewReader(directCredentialBody("pw-1")))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("upsert status=%d body=%s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `"has_credential":true`) {
		t.Fatalf("upsert response must carry has_credential: %s", w.Body.String())
	}
	if strings.Contains(w.Body.String(), "pw-1") {
		t.Fatalf("response must never echo password: %s", w.Body.String())
	}

	// 列表：口令/密文字段不存在。
	req = httptest.NewRequest(http.MethodGet, "/api/assets/db-direct-credentials", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	w = httptest.NewRecorder()
	engine.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("list status=%d body=%s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "password") || strings.Contains(w.Body.String(), "ciphertext") {
		t.Fatalf("list response must not carry secret fields: %s", w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "ins-1") {
		t.Fatalf("list must contain registered instance: %s", w.Body.String())
	}

	// 连通测试（fake prober ok）。
	req = httptest.NewRequest(http.MethodGet, "/api/assets/db-direct-credentials", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	w = httptest.NewRecorder()
	engine.ServeHTTP(w, req)
	env := decodeAssetEnvelope(t, w.Body.Bytes())
	var listData struct {
		Items []struct {
			CredentialID string `json:"credential_id"`
		} `json:"items"`
	}
	if err := json.Unmarshal(env.Data, &listData); err != nil || len(listData.Items) == 0 {
		t.Fatalf("decode list: %v", err)
	}
	credentialID := listData.Items[0].CredentialID

	req = httptest.NewRequest(http.MethodPost, "/api/assets/db-direct-credentials/"+credentialID+"/test", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	w = httptest.NewRecorder()
	engine.ServeHTTP(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"status":"ok"`) {
		t.Fatalf("test connection status=%d body=%s", w.Code, w.Body.String())
	}

	// 删除。
	req = httptest.NewRequest(http.MethodDelete, "/api/assets/db-direct-credentials/"+credentialID, nil)
	req.Header.Set("Authorization", "Bearer "+token)
	w = httptest.NewRecorder()
	engine.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("delete status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestDBDirectCredentialUpsertDisabledEndpoint(t *testing.T) {
	engine, token, _, _ := newAssetHTTPEngine(t, &fakeAssetHTTPAuthorizer{allowed: true})
	body := strings.Replace(directCredentialBody("pw-1"), `"enabled":true`, `"enabled":false`, 1)
	req := httptest.NewRequest(http.MethodPost, "/api/assets/db-direct-credentials", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("disabled upsert status=%d body=%s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `"credential_id"`) || !strings.Contains(w.Body.String(), `"enabled":false`) {
		t.Fatalf("disabled upsert must return persisted credential: %s", w.Body.String())
	}
}

func TestDBDirectCredentialUpsertInvalidPayload(t *testing.T) {
	engine, token, _, _ := newAssetHTTPEngine(t, &fakeAssetHTTPAuthorizer{allowed: true})
	req := httptest.NewRequest(http.MethodPost, "/api/assets/db-direct-credentials", strings.NewReader(`{"instance_id":"ins-1"}`))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("invalid payload status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestDBDirectCredentialPermissionDenied(t *testing.T) {
	engine, token, _, _ := newAssetHTTPEngine(t, &fakeAssetHTTPAuthorizer{allowed: false})
	req := httptest.NewRequest(http.MethodPost, "/api/assets/db-direct-credentials", strings.NewReader(directCredentialBody("pw-1")))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestDBDirectCredentialUnauthenticated(t *testing.T) {
	engine, _, _, _ := newAssetHTTPEngine(t, &fakeAssetHTTPAuthorizer{allowed: true})
	req := httptest.NewRequest(http.MethodGet, "/api/assets/db-direct-credentials", nil)
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
}
