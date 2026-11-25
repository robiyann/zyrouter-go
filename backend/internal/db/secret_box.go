package db

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"zyrouter/backend/internal/constants"
)

const sealedKeyVersionPrefix = "v1:"

var (
	// ErrAPIKeyNotFound is returned when the requested API key ID does not exist.
	ErrAPIKeyNotFound = errors.New("api key not found")
	// ErrLegacyKeyNotRecoverable is returned when a key only has a one-way hash and no encrypted secret.
	ErrLegacyKeyNotRecoverable = errors.New("legacy hash-only key is not recoverable")

	sealKeyMu         sync.Mutex
	ephemeralSealKeys = make(map[string][]byte)
)

func resolveSealKey(database *sql.DB) ([]byte, error) {
	if envSecret := strings.TrimSpace(os.Getenv("API_KEY_ENCRYPTION_KEY")); envSecret != "" {
		sum := sha256.Sum256([]byte("zyrouter-apikey-seal-v1|" + envSecret))
		return sum[:], nil
	}

	dbFile := mainDatabasePath(database)
	tempRoot := filepath.Clean(os.TempDir())
	if dbFile == "" || dbFile == ":memory:" || strings.HasPrefix(strings.ToLower(filepath.Clean(dbFile)), strings.ToLower(tempRoot)) {
		cacheKey := dbFile
		if cacheKey == "" || cacheKey == ":memory:" {
			cacheKey = fmt.Sprintf("mem:%p", database)
		} else {
			cacheKey = filepath.Clean(cacheKey)
		}
		sealKeyMu.Lock()
		defer sealKeyMu.Unlock()
		if key, ok := ephemeralSealKeys[cacheKey]; ok && len(key) == 32 {
			return append([]byte(nil), key...), nil
		}
		key := make([]byte, 32)
		if _, err := rand.Read(key); err != nil {
			return nil, fmt.Errorf("generate ephemeral seal key: %w", err)
		}
		ephemeralSealKeys[cacheKey] = key
		return append([]byte(nil), key...), nil
	}

	sealDir := filepath.Dir(filepath.Clean(dbFile))
	if strings.EqualFold(filepath.Base(sealDir), "db") {
		sealDir = filepath.Dir(sealDir)
	}
	sealFile := filepath.Join(sealDir, "api-key-seal.key")

	sealKeyMu.Lock()
	defer sealKeyMu.Unlock()

	if raw, err := os.ReadFile(sealFile); err == nil {
		if decoded, decErr := hex.DecodeString(strings.TrimSpace(string(raw))); decErr == nil && len(decoded) == 32 {
			sum := sha256.Sum256(append([]byte("zyrouter-apikey-seal-v1|"), decoded...))
			return sum[:], nil
		}
	}

	keyBytes := make([]byte, 32)
	if _, err := rand.Read(keyBytes); err != nil {
		return nil, fmt.Errorf("generate persistent seal key: %w", err)
	}
	if err := os.MkdirAll(sealDir, constants.FilePermDir); err != nil {
		return nil, fmt.Errorf("create seal key dir: %w", err)
	}
	if err := os.WriteFile(sealFile, []byte(hex.EncodeToString(keyBytes)), constants.FilePermKey); err != nil {
		return nil, fmt.Errorf("persist seal key: %w", err)
	}
	sum := sha256.Sum256(append([]byte("zyrouter-apikey-seal-v1|"), keyBytes...))
	return sum[:], nil
}

func mainDatabasePath(database *sql.DB) string {
	if database == nil {
		return ""
	}
	rows, err := database.Query(`PRAGMA database_list`)
	if err != nil {
		return ""
	}
	defer rows.Close()
	for rows.Next() {
		var seq int
		var name, file string
		if err := rows.Scan(&seq, &name, &file); err == nil && name == "main" {
			return strings.TrimSpace(file)
		}
	}
	return ""
}

func apiKeyAAD(id, keyHash string) []byte {
	return []byte("apikey:v1:" + strings.TrimSpace(id) + ":" + strings.TrimSpace(keyHash))
}

func (r *Repo) sealAPIKey(id, keyHash, plaintext string) (string, error) {
	key, err := resolveSealKey(r.db)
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
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	sealed := gcm.Seal(nonce, nonce, []byte(plaintext), apiKeyAAD(id, keyHash))
	return sealedKeyVersionPrefix + base64.StdEncoding.EncodeToString(sealed), nil
}

func (r *Repo) unsealAPIKey(id, keyHash, encoded string) (string, error) {
	if !strings.HasPrefix(encoded, sealedKeyVersionPrefix) {
		return "", errors.New("unsupported encrypted key format")
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(encoded, sealedKeyVersionPrefix))
	if err != nil {
		return "", fmt.Errorf("decode encrypted key: %w", err)
	}
	key, err := resolveSealKey(r.db)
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
	if len(raw) <= nonceSize {
		return "", errors.New("invalid encrypted key payload")
	}
	plaintext, err := gcm.Open(nil, raw[:nonceSize], raw[nonceSize:], apiKeyAAD(id, keyHash))
	if err != nil {
		return "", fmt.Errorf("authenticate encrypted key: %w", err)
	}
	return string(plaintext), nil
}
