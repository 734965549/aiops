package persistence

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/asset/domain"
	"github.com/google/uuid"
)

// 需要真实 PostgreSQL：varchar 列宽约束只有真库能验证，录制型 driver 抓不到 SQLSTATE 22001。
func TestDBDirectCredentialUpsertCreateRealPostgresGeneratedID(t *testing.T) {
	db := openAssetTestPostgres(t)
	repo := NewDBDirectCredentialRepository(db)
	ctx := context.Background()
	suffix := uuid.NewString()[:8]
	accountID := "acc-dbcred-" + suffix
	instanceID := "ins-dbcred-" + suffix
	t.Cleanup(func() {
		db.Where("integration_account_id = ? AND instance_id = ?", accountID, instanceID).Delete(&dbDirectCredentialModel{})
	})

	input := domain.DBDirectCredential{
		IntegrationAccountID: accountID,
		InstanceID:           instanceID,
		Host:                 "10.255.0.1",
		Port:                 5432,
		DBName:               "appdb",
		Username:             "ro_user",
		Enabled:              false,
		Note:                 "real pg width regression",
	}
	if err := repo.Upsert(ctx, input, []byte("ciphertext"), time.Now().UTC()); err != nil {
		t.Fatalf("upsert generated credential id: %v", err)
	}

	collectible, err := repo.FindByInstance(ctx, accountID, instanceID)
	if err != nil || collectible != nil {
		t.Fatalf("disabled credential must not be collectible: row=%+v err=%v", collectible, err)
	}
	managed, err := repo.FindByInstanceIncludingDisabled(ctx, accountID, instanceID)
	if err != nil || managed == nil {
		t.Fatalf("disabled credential must remain visible to management upsert: row=%+v err=%v", managed, err)
	}

	rows, total, err := repo.List(ctx, domain.DBDirectCredentialFilter{InstanceID: instanceID, Page: 1, PageSize: 10})
	if err != nil || total != 1 || len(rows) != 1 {
		t.Fatalf("load created credential: rows=%+v total=%d err=%v", rows, total, err)
	}
	credentialID := rows[0].CredentialID
	if managed.CredentialID != credentialID {
		t.Fatalf("management and list reads must resolve same credential id: managed=%q listed=%q", managed.CredentialID, credentialID)
	}
	if !strings.HasPrefix(credentialID, "dbcred-") || len(credentialID) != len("dbcred-")+36 {
		t.Fatalf("unexpected generated credential id %q (len=%d)", credentialID, len(credentialID))
	}
	if rows[0].Enabled {
		t.Fatalf("enabled=false must persist on initial create: %+v", rows[0])
	}
	if !rows[0].HasCredential {
		t.Fatalf("ciphertext presence must map to has_credential: %+v", rows[0])
	}
}
