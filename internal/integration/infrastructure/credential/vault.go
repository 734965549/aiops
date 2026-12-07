package credential

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/734965549/aiops/internal/integration/domain"
)

// Vault 使用 AES-GCM 加密凭据 JSON，密文首字节为密钥版本号便于轮换。
// 批次 N5b：keyring 支持多版本解密——当前版本用于加密写入，历史版本仅用于
// 解密读取（轮换过渡期）；外部 Vault/KMS 集成不做，契约诚实登记。
type Vault struct {
	key     []byte
	version byte
	// keyring 是版本号→密钥的解密环（含当前版本）；nil 时退化为单版本行为。
	keyring map[byte][]byte
}

func NewVault(encryptKey string, keyVersion int) (*Vault, error) {
	if strings.TrimSpace(encryptKey) == "" {
		return nil, errors.New("credential encryption key is required")
	}
	key := deriveKey(encryptKey)
	if len(key) != 32 {
		return nil, errors.New("invalid encryption key length")
	}
	if keyVersion <= 0 || keyVersion > 255 {
		return nil, errors.New("invalid key version")
	}
	return &Vault{key: key, version: byte(keyVersion)}, nil
}

// NewVaultWithKeyring 构造多版本解密 Vault：currentKey/currentVersion 用于加密，
// keyring（version→raw key）并入解密环；当前版本密钥始终以 currentKey 为准。
func NewVaultWithKeyring(currentKey string, currentVersion int, keyring map[int]string) (*Vault, error) {
	v, err := NewVault(currentKey, currentVersion)
	if err != nil {
		return nil, err
	}
	ring := map[byte][]byte{v.version: v.key}
	for version, raw := range keyring {
		if version <= 0 || version > 255 {
			return nil, errors.New("invalid keyring version")
		}
		if strings.TrimSpace(raw) == "" {
			return nil, errors.New("keyring contains empty key")
		}
		if byte(version) == v.version {
			continue
		}
		ring[byte(version)] = deriveKey(raw)
	}
	v.keyring = ring
	return v, nil
}

func deriveKey(raw string) []byte {
	sum := sha256.Sum256([]byte(raw))
	return sum[:]
}

func (v *Vault) Encrypt(material domain.CredentialMaterial) ([]byte, string, error) {
	if v == nil {
		return nil, "", errors.New("credential vault is not configured")
	}
	if len(material) == 0 {
		return nil, "", domain.ErrCredentialRequired
	}
	plain, err := json.Marshal(material)
	if err != nil {
		return nil, "", err
	}
	block, err := aes.NewCipher(v.key)
	if err != nil {
		return nil, "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, "", err
	}
	payload := gcm.Seal(nonce, nonce, plain, nil)
	out := append([]byte{v.version}, payload...)
	return out, v.Fingerprint(material), nil
}

func (v *Vault) Decrypt(ciphertext []byte) (domain.CredentialMaterial, error) {
	if v == nil {
		return nil, errors.New("credential vault is not configured")
	}
	if len(ciphertext) == 0 {
		return nil, domain.ErrCredentialRequired
	}
	version := ciphertext[0]
	key := v.key
	if v.keyring != nil {
		k, ok := v.keyring[version]
		if !ok {
			return nil, fmt.Errorf("unsupported credential key version %d", version)
		}
		key = k
	} else if version != v.version {
		return nil, fmt.Errorf("unsupported credential key version %d", version)
	}
	return v.decryptPayloadWithKey(ciphertext[1:], key)
}

func (v *Vault) decryptPayload(payload []byte) (domain.CredentialMaterial, error) {
	return v.decryptPayloadWithKey(payload, v.key)
}

func (v *Vault) decryptPayloadWithKey(payload []byte, key []byte) (domain.CredentialMaterial, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonceSize := gcm.NonceSize()
	if len(payload) < nonceSize {
		return nil, errors.New("invalid ciphertext")
	}
	plain, err := gcm.Open(nil, payload[:nonceSize], payload[nonceSize:], nil)
	if err != nil {
		return nil, err
	}
	out := domain.CredentialMaterial{}
	if err := json.Unmarshal(plain, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (v *Vault) Fingerprint(material domain.CredentialMaterial) string {
	raw, _ := json.Marshal(material)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:8])
}
