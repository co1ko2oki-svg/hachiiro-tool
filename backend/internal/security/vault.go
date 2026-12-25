package security

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

const encPrefix = "enc:v1:"

var (
	vaultMu  sync.Mutex
	vaultKey []byte
)

func deriveFallbackKey() []byte {
	host, _ := os.Hostname()
	user := os.Getenv("USERNAME")
	if user == "" {
		user = os.Getenv("USER")
	}
	seed := fmt.Sprintf("hachiiro:%s:%s:vault-v1", host, user)
	sum := sha256.Sum256([]byte(seed))
	return sum[:]
}

func loadOrCreateKey(keyDir string) ([]byte, error) {
	vaultMu.Lock()
	defer vaultMu.Unlock()

	if len(vaultKey) == 32 {
		return vaultKey, nil
	}

	if keyDir == "" {
		keyDir = "database"
	}
	_ = os.MkdirAll(keyDir, 0o700)
	keyPath := filepath.Join(keyDir, ".vault.key")

	if sealed, err := os.ReadFile(keyPath); err == nil && len(sealed) > 0 {
		if raw, unsealErr := dpapiUnprotect(sealed); unsealErr == nil && len(raw) == 32 {
			vaultKey = raw
			return vaultKey, nil
		}
	}

	raw := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, raw); err != nil {
		raw = deriveFallbackKey()
	}

	if sealed, err := dpapiProtect(raw); err == nil && len(sealed) > 0 {
		_ = os.WriteFile(keyPath, sealed, 0o600)
		vaultKey = raw
		return vaultKey, nil
	}

	vaultKey = deriveFallbackKey()
	return vaultKey, nil
}

func ProtectSecret(keyDir, plaintext string) (string, error) {
	if plaintext == "" {
		return "", nil
	}
	if strings.HasPrefix(plaintext, encPrefix) {
		return plaintext, nil
	}

	key, err := loadOrCreateKey(keyDir)
	if err != nil {
		return "", err
	}

	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}

	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}

	sealed := gcm.Seal(nonce, nonce, []byte(plaintext), []byte("hachiiro-vault"))
	return encPrefix + base64.StdEncoding.EncodeToString(sealed), nil
}

func UnprotectSecret(keyDir, stored string) (string, error) {
	if stored == "" {
		return "", nil
	}
	if !strings.HasPrefix(stored, encPrefix) {
		return stored, nil
	}

	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(stored, encPrefix))
	if err != nil {
		return "", err
	}

	key, err := loadOrCreateKey(keyDir)
	if err != nil {
		return "", err
	}

	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}

	nonceSize := gcm.NonceSize()
	if len(raw) < nonceSize {
		return "", errors.New("corrupted vault payload")
	}

	plain, err := gcm.Open(nil, raw[:nonceSize], raw[nonceSize:], []byte("hachiiro-vault"))
	if err != nil {
		return "", err
	}
	return string(plain), nil
}

func SealJSON(keyDir string, rawJSON []byte) ([]byte, error) {
	encoded, err := ProtectSecret(keyDir, string(rawJSON))
	if err != nil {
		return nil, err
	}
	return []byte(encoded), nil
}

func OpenJSON(keyDir string, stored []byte) ([]byte, error) {
	trimmed := strings.TrimSpace(string(stored))
	if trimmed == "" {
		return nil, errors.New("empty vault file")
	}
	if strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[") {
		return stored, nil
	}
	plain, err := UnprotectSecret(keyDir, trimmed)
	if err != nil {
		return nil, err
	}
	return []byte(plain), nil
}
