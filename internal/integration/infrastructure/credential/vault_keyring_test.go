package credential

import (
	"testing"

	"github.com/734965549/aiops/internal/integration/domain"
)

func TestKeyringDecryptsOldVersions(t *testing.T) {
	// 旧版本 vault 加密 → 新版本 keyring vault 解密成功
	oldVault, err := NewVault("old-key-material", 1)
	if err != nil {
		t.Fatalf("old vault: %v", err)
	}
	material := domain.CredentialMaterial{"access_key": "ak", "secret_key": "sk"}
	ciphertext, _, err := oldVault.Encrypt(material)
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	if ciphertext[0] != 1 {
		t.Fatalf("expected version byte 1, got %d", ciphertext[0])
	}

	newVault, err := NewVaultWithKeyring("new-key-material", 2, map[int]string{1: "old-key-material"})
	if err != nil {
		t.Fatalf("new vault: %v", err)
	}
	out, err := newVault.Decrypt(ciphertext)
	if err != nil {
		t.Fatalf("keyring decrypt old version: %v", err)
	}
	if out["access_key"] != "ak" || out["secret_key"] != "sk" {
		t.Fatalf("material mismatch: %+v", out)
	}
}

func TestKeyringEncryptsWithCurrentVersion(t *testing.T) {
	vault, err := NewVaultWithKeyring("new-key-material", 2, map[int]string{1: "old-key-material"})
	if err != nil {
		t.Fatalf("vault: %v", err)
	}
	ciphertext, _, err := vault.Encrypt(domain.CredentialMaterial{"k": "v"})
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	if ciphertext[0] != 2 {
		t.Fatalf("encrypt must use current version 2, got %d", ciphertext[0])
	}
}

func TestKeyringRejectsUnknownVersion(t *testing.T) {
	oldVault, _ := NewVault("some-key", 3)
	ciphertext, _, _ := oldVault.Encrypt(domain.CredentialMaterial{"k": "v"})
	vault, err := NewVaultWithKeyring("new-key-material", 2, map[int]string{1: "old-key-material"})
	if err != nil {
		t.Fatalf("vault: %v", err)
	}
	if _, err := vault.Decrypt(ciphertext); err == nil {
		t.Fatal("version 3 not in keyring must be rejected")
	}
}

func TestSingleVersionBehaviorUnchangedWithoutKeyring(t *testing.T) {
	vault, _ := NewVault("same-key", 1)
	ciphertext, _, err := vault.Encrypt(domain.CredentialMaterial{"k": "v"})
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	out, err := vault.Decrypt(ciphertext)
	if err != nil || out["k"] != "v" {
		t.Fatalf("single version roundtrip: %v", err)
	}
	other, _ := NewVault("same-key", 2)
	if _, err := other.Decrypt(ciphertext); err == nil {
		t.Fatal("single-version vault must reject mismatched version")
	}
}
