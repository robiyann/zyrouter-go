package db

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
)

// McpKey lets an agent administer the router over MCP.
type McpKey struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Hint       string `json:"hint"`
	CreatedAt  string `json:"createdAt"`
	LastUsedAt string `json:"lastUsedAt,omitempty"`
}

var ErrMcpKeyNotFound = errors.New("mcp key not found")

// CreateMcpKey stores only the hash, so the key cannot be shown again.
func (r *Repo) CreateMcpKey(name, secret string) (*McpKey, error) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 60 {
		return nil, errors.New("name must have 1 to 60 characters")
	}
	k := &McpKey{ID: "mcp_" + strings.ReplaceAll(uuid.NewString(), "-", ""), Name: name, Hint: "..." + secret[len(secret)-4:], CreatedAt: time.Now().UTC().Format(time.RFC3339)}
	if _, err := r.db.Exec(`INSERT INTO mcpKeys (id, name, keyHash, hint, createdAt) VALUES (?, ?, ?, ?, ?)`, k.ID, k.Name, HashUserSecret(secret), k.Hint, k.CreatedAt); err != nil {
		return nil, fmt.Errorf("create mcp key: %w", err)
	}
	return k, nil
}

func (r *Repo) ListMcpKeys() ([]McpKey, error) {
	rows, err := r.db.Query(`SELECT id, name, hint, createdAt, COALESCE(lastUsedAt, '') FROM mcpKeys ORDER BY createdAt, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	keys := []McpKey{}
	for rows.Next() {
		var k McpKey
		if err := rows.Scan(&k.ID, &k.Name, &k.Hint, &k.CreatedAt, &k.LastUsedAt); err != nil {
			return nil, err
		}
		keys = append(keys, k)
	}
	return keys, rows.Err()
}

func (r *Repo) DeleteMcpKey(id string) error {
	res, err := r.db.Exec(`DELETE FROM mcpKeys WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrMcpKeyNotFound
	}
	return nil
}

// FindMcpKey returns the key with this secret, or nil. The last use is saved at
// most once a minute.
func (r *Repo) FindMcpKey(secret string) (*McpKey, error) {
	var k McpKey
	err := r.db.QueryRow(`SELECT id, name, hint, createdAt, COALESCE(lastUsedAt, '') FROM mcpKeys WHERE keyHash = ?`, HashUserSecret(secret)).
		Scan(&k.ID, &k.Name, &k.Hint, &k.CreatedAt, &k.LastUsedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	if last, _ := time.Parse(time.RFC3339, k.LastUsedAt); now.Sub(last) > time.Minute {
		_, err = r.db.Exec(`UPDATE mcpKeys SET lastUsedAt = ? WHERE id = ?`, now.Format(time.RFC3339), k.ID)
	}
	return &k, err
}

// ProviderBrief is the state of one provider in a few numbers.
type ProviderBrief struct {
	ID, Name string
	Enabled  int
	Disabled int
	Resting  int // enabled accounts with a running cooldown
	OKHour   int // requests answered in the last hour
	ErrHour  int // failed upstream attempts in the last hour
	Statuses string
}

// ProviderBriefs sums up every provider that has accounts.
func (r *Repo) ProviderBriefs(now time.Time) ([]*ProviderBrief, error) {
	byID, out := map[string]*ProviderBrief{}, []*ProviderBrief{}
	each := func(query string, args []any, scan func(*sql.Rows) error) error {
		rows, err := r.db.Query(query, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			if err := scan(rows); err != nil {
				return err
			}
		}
		return rows.Err()
	}
	if err := each(`SELECT provider, SUM(isActive = 1), SUM(COALESCE(isActive, 0) <> 1) FROM providerConnections GROUP BY provider ORDER BY provider`, nil, func(rows *sql.Rows) error {
		p := &ProviderBrief{}
		if err := rows.Scan(&p.ID, &p.Enabled, &p.Disabled); err != nil {
			return err
		}
		byID[p.ID] = p
		out = append(out, p)
		return nil
	}); err != nil {
		return nil, err
	}
	if err := each(`SELECT provider, data FROM providerConnections WHERE isActive = 1 AND data LIKE '%"modelLock_%'`, nil, func(rows *sql.Rows) error {
		var id, data string
		if err := rows.Scan(&id, &data); err != nil {
			return err
		}
		if len(ActiveModelLocks(data)) > 0 {
			byID[id].Resting++
		}
		return nil
	}); err != nil {
		return nil, err
	}
	stamp := func(ago time.Duration) string { return now.Add(-ago).UTC().Format("2006-01-02T15:04:05") }
	count := func(query string, ago time.Duration, set func(*ProviderBrief, int, string)) error {
		return each(query, []any{stamp(ago)}, func(rows *sql.Rows) error {
			var id, extra string
			var n int
			if err := rows.Scan(&id, &n, &extra); err != nil {
				return err
			}
			if p := byID[id]; p != nil {
				set(p, n, extra)
			}
			return nil
		})
	}
	return out, errors.Join(
		count(`SELECT COALESCE(provider, ''), COUNT(*), '' FROM usageHistory WHERE timestamp >= ? AND status IN ('200', 'ok', 'success') GROUP BY provider`, time.Hour, func(p *ProviderBrief, n int, _ string) { p.OKHour = n }),
		// The text of datetime() is what the index holds.
		count(`SELECT COALESCE(provider, ''), COUNT(*), '' FROM requestDetails WHERE status = 'error' AND datetime(timestamp) >= datetime(?) GROUP BY provider`, time.Hour, func(p *ProviderBrief, n int, _ string) { p.ErrHour = n }),
		count(`SELECT provider, 0, group_concat(code) FROM (SELECT DISTINCT COALESCE(provider, '') AS provider, json_extract(data, '$.statusCode') AS code FROM requestDetails
			WHERE status = 'error' AND datetime(timestamp) >= datetime(?) AND COALESCE(json_extract(data, '$.statusCode'), 499) <> 499 ORDER BY 1, 2) GROUP BY provider`, 24*time.Hour, func(p *ProviderBrief, _ int, codes string) { p.Statuses = codes }),
	)
}
