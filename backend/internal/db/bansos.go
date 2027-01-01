package db

import (
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"zyrouter/backend/internal/models"
)

var ErrBansosNotFound = errors.New("bansos not found")

const (
	BansosActive    = "active"
	BansosPaused    = "paused"
	BansosExpired   = "expired"
	BansosExhausted = "exhausted"

	maxBansosTitle   = 80
	maxBansosMessage = 280
)

// BansosInput holds the settings an administrator can change at any time.
type BansosInput struct {
	Title             string `json:"title"`
	Message           string `json:"message"`
	PublicBaseURL     string `json:"publicBaseUrl"`
	AccountTypeID     string `json:"accountTypeId"`
	TokenBudget       int64  `json:"tokenBudget"`
	ExpiresAt         string `json:"expiresAt"`
	RequestsPerMinute int    `json:"requestsPerMinute"`
	TokensPerDay      int    `json:"tokensPerDay"`
	IPPerMinute       int    `json:"ipPerMinute"`  // for each visitor IP, 0 = unlimited
	IPConcurrent      int    `json:"ipConcurrent"` // for each visitor IP, 0 = unlimited
	IsPaused          bool   `json:"isPaused"`

	// AutoBan bans a visitor IP when AutoBanPercent or fewer of its last 100
	// requests kept to the limits per IP.
	AutoBan        bool `json:"autoBan"`
	AutoBanPercent int  `json:"autoBanPercent"`
	AutoBanHours   int  `json:"autoBanHours"` // 0 = until someone lifts it
}

// Bansos is a public giveaway page on top of one budgeted API key.
type Bansos struct {
	BansosInput
	ID           string `json:"id"`
	APIKeyID     string `json:"apiKeyId"`
	TokensUsed   int64  `json:"tokensUsed"`
	RequestCount int64  `json:"requestCount"`
	Status       string `json:"status"`
	CreatedAt    string `json:"createdAt"`
	UpdatedAt    string `json:"updatedAt"`
}

func (b *Bansos) statusAt(now time.Time) string {
	if expires, err := time.Parse(time.RFC3339, b.ExpiresAt); err == nil && !now.Before(expires) {
		return BansosExpired
	}
	if b.TokenBudget > 0 && b.TokensUsed >= b.TokenBudget {
		return BansosExhausted
	}
	if b.IsPaused {
		return BansosPaused
	}
	return BansosActive
}

// normalize cleans the input and reports the first problem in plain words.
func (in *BansosInput) normalize() error {
	in.Title = strings.TrimSpace(in.Title)
	in.Message = strings.TrimSpace(in.Message)
	in.AccountTypeID = strings.TrimSpace(in.AccountTypeID)
	in.ExpiresAt = strings.TrimSpace(in.ExpiresAt)
	in.PublicBaseURL = strings.TrimSuffix(strings.TrimRight(strings.TrimSpace(in.PublicBaseURL), "/"), "/v1")
	switch {
	case in.Title == "":
		return errors.New("title is required")
	case utf8.RuneCountInString(in.Title) > maxBansosTitle:
		return fmt.Errorf("title can be at most %d characters", maxBansosTitle)
	case utf8.RuneCountInString(in.Message) > maxBansosMessage:
		return fmt.Errorf("message can be at most %d characters", maxBansosMessage)
	case in.TokenBudget < 0 || in.RequestsPerMinute < 0 || in.TokensPerDay < 0 || in.IPPerMinute < 0 || in.IPConcurrent < 0:
		return errors.New("limits cannot be negative")
	case in.AutoBan && in.IPPerMinute == 0 && in.IPConcurrent == 0:
		return errors.New("auto ban needs a limit per IP address")
	case in.AutoBan && (in.AutoBanPercent < 1 || in.AutoBanPercent > 99):
		return errors.New("the auto ban percentage must be between 1 and 99")
	case in.AutoBanPercent < 0 || in.AutoBanPercent > 99 || in.AutoBanHours < 0 || in.AutoBanHours > MaxBanHours:
		return errors.New("the auto ban settings are out of range")
	case in.TokenBudget == 0 && in.ExpiresAt == "":
		return errors.New("set a token budget or an end time; both cannot be unlimited")
	}
	base, err := url.Parse(in.PublicBaseURL)
	if err != nil || (base.Scheme != "http" && base.Scheme != "https") || base.Host == "" || base.User != nil || base.RawQuery != "" || base.Fragment != "" {
		return errors.New("base URL must look like https://example.com")
	}
	if in.ExpiresAt != "" {
		expires, err := time.Parse(time.RFC3339, in.ExpiresAt)
		if err != nil {
			return errors.New("end time is not a valid date")
		}
		in.ExpiresAt = expires.UTC().Format(time.RFC3339)
	}
	return nil
}

func (in *BansosInput) restrictions() (string, error) {
	policy := models.KeyRestrictions{}
	if in.RequestsPerMinute > 0 || in.TokensPerDay > 0 {
		policy.RateLimit = &models.KeyRateLimit{RequestsPerMinute: in.RequestsPerMinute, TokensPerDay: in.TokensPerDay}
	}
	if in.ExpiresAt != "" {
		policy.ExpiresAt = &in.ExpiresAt
	}
	raw, err := json.Marshal(policy)
	return string(raw), err
}

func (r *Repo) checkBansosAccountType(id string) error {
	if id == "administrator" {
		return errors.New("a bansos cannot use the administrator account type")
	}
	typ, err := r.GetAccountType(id)
	if err != nil {
		return err
	}
	if typ == nil {
		return errors.New("choose an account type")
	}
	if typ.IsActive != 1 {
		return fmt.Errorf("account type %q is inactive", typ.Name)
	}
	aliases, err := r.GetAccountTypeModels(id)
	if err != nil {
		return err
	}
	if len(aliases) == 0 {
		return fmt.Errorf("account type %q has no models yet; add some under Account Types, Manage Models", typ.Name)
	}
	return nil
}

// newBansosID returns 10 random characters without look-alikes such as 0 and o.
func newBansosID() (string, error) {
	const alphabet = "23456789abcdefghijkmnpqrstuvwxyz"
	raw := make([]byte, 10)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	for i := range raw {
		raw[i] = alphabet[int(raw[i])%len(alphabet)]
	}
	return string(raw), nil
}

// CreateBansos creates the page, its API key, and the key's counter together.
func (r *Repo) CreateBansos(in BansosInput, rawKey string, now time.Time) (*Bansos, error) {
	if err := in.normalize(); err != nil {
		return nil, err
	}
	if in.ExpiresAt != "" {
		if expires, _ := time.Parse(time.RFC3339, in.ExpiresAt); !now.Before(expires) {
			return nil, errors.New("end time must be in the future")
		}
	}
	if err := r.checkBansosAccountType(in.AccountTypeID); err != nil {
		return nil, err
	}
	id, err := newBansosID()
	if err != nil {
		return nil, err
	}
	policy, err := in.restrictions()
	if err != nil {
		return nil, err
	}
	keyID := "key_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	keyHash := HashUserSecret(rawKey)
	sealed, err := r.sealAPIKey(keyID, keyHash, rawKey)
	if err != nil {
		return nil, fmt.Errorf("seal api key: %w", err)
	}
	stamp := now.UTC().Format(time.RFC3339)
	tx, err := r.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`INSERT INTO apiKeys (id, key, keyHash, encryptedKey, name, machineId, isActive, restrictions, createdAt, accountTypeId, tokenBudget)
		VALUES (?, ?, ?, ?, ?, '', 1, ?, ?, ?, ?)`, keyID, keyPrefix(rawKey), keyHash, sealed, in.Title, policy, stamp, in.AccountTypeID, in.TokenBudget); err != nil {
		return nil, fmt.Errorf("create bansos key: %w", err)
	}
	if err := ensureKeyCounter(tx, keyID, now); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`INSERT INTO bansos (id, apiKeyId, title, message, publicBaseUrl, isPaused, ipPerMinute, ipConcurrent, autoBan, autoBanPercent, autoBanHours, createdAt, updatedAt) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id, keyID, in.Title, in.Message, in.PublicBaseURL, boolInt(in.IsPaused), in.IPPerMinute, in.IPConcurrent, boolInt(in.AutoBan), in.AutoBanPercent, in.AutoBanHours, stamp, stamp); err != nil {
		return nil, fmt.Errorf("create bansos: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return r.GetBansos(id, now)
}

// UpdateBansos changes the settings; the link, key, and usage stay the same.
func (r *Repo) UpdateBansos(id string, in BansosInput, now time.Time) (*Bansos, error) {
	current, err := r.GetBansos(id, now)
	if err != nil {
		return nil, err
	}
	if err := in.normalize(); err != nil {
		return nil, err
	}
	if err := r.checkBansosAccountType(in.AccountTypeID); err != nil {
		return nil, err
	}
	policy, err := in.restrictions()
	if err != nil {
		return nil, err
	}
	tx, err := r.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`UPDATE apiKeys SET name = ?, restrictions = ?, accountTypeId = ?, tokenBudget = ? WHERE id = ?`,
		in.Title, policy, in.AccountTypeID, in.TokenBudget, current.APIKeyID); err != nil {
		return nil, fmt.Errorf("update bansos key: %w", err)
	}
	if _, err := tx.Exec(`UPDATE bansos SET title = ?, message = ?, publicBaseUrl = ?, isPaused = ?, ipPerMinute = ?, ipConcurrent = ?, autoBan = ?, autoBanPercent = ?, autoBanHours = ?, updatedAt = ? WHERE id = ?`,
		in.Title, in.Message, in.PublicBaseURL, boolInt(in.IsPaused), in.IPPerMinute, in.IPConcurrent, boolInt(in.AutoBan), in.AutoBanPercent, in.AutoBanHours, now.UTC().Format(time.RFC3339), id); err != nil {
		return nil, fmt.Errorf("update bansos: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return r.GetBansos(id, now)
}

// DeleteBansos removes the page together with its key.
func (r *Repo) DeleteBansos(id string) error {
	var keyID string
	err := r.db.QueryRow(`SELECT apiKeyId FROM bansos WHERE id = ?`, id).Scan(&keyID)
	if err == sql.ErrNoRows {
		return ErrBansosNotFound
	}
	if err != nil {
		return err
	}
	return r.DeleteApiKey(keyID)
}

func (r *Repo) GetBansos(id string, now time.Time) (*Bansos, error) {
	items, err := r.queryBansos(now, ` WHERE b.id = ?`, id)
	if err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return nil, ErrBansosNotFound
	}
	return items[0], nil
}

func (r *Repo) ListBansos(now time.Time) ([]*Bansos, error) {
	return r.queryBansos(now, ` ORDER BY b.createdAt DESC, b.id`)
}

func (r *Repo) queryBansos(now time.Time, tail string, args ...any) ([]*Bansos, error) {
	rows, err := r.db.Query(`SELECT b.id, b.apiKeyId, b.title, b.message, b.publicBaseUrl, b.isPaused, b.ipPerMinute, b.ipConcurrent, b.autoBan, b.autoBanPercent, b.autoBanHours, b.createdAt, b.updatedAt,
		COALESCE(k.accountTypeId, ''), k.tokenBudget, COALESCE(k.restrictions, ''), COALESCE(c.totalTokens, 0), COALESCE(c.requestCount, 0)
		FROM bansos b JOIN apiKeys k ON k.id = b.apiKeyId LEFT JOIN apiKeyCounters c ON c.apiKeyId = b.apiKeyId`+tail, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []*Bansos{}
	for rows.Next() {
		var b Bansos
		var policy string
		if err := rows.Scan(&b.ID, &b.APIKeyID, &b.Title, &b.Message, &b.PublicBaseURL, &b.IsPaused, &b.IPPerMinute, &b.IPConcurrent, &b.AutoBan, &b.AutoBanPercent, &b.AutoBanHours, &b.CreatedAt, &b.UpdatedAt,
			&b.AccountTypeID, &b.TokenBudget, &policy, &b.TokensUsed, &b.RequestCount); err != nil {
			return nil, err
		}
		limits, err := (&models.APIKey{Restrictions: &policy}).ParseRestrictions()
		if err != nil {
			return nil, fmt.Errorf("read limits of bansos %s: %w", b.ID, err)
		}
		if limits != nil {
			if limits.RateLimit != nil {
				b.RequestsPerMinute, b.TokensPerDay = limits.RateLimit.RequestsPerMinute, limits.RateLimit.TokensPerDay
			}
			if limits.ExpiresAt != nil {
				b.ExpiresAt = *limits.ExpiresAt
			}
		}
		b.Status = b.statusAt(now)
		items = append(items, &b)
	}
	return items, rows.Err()
}
