package db

import (
	"errors"
	"fmt"
	"time"
)

// BansosBan shuts an address out of every bansos.
type BansosBan struct {
	IP        string `json:"ip"` // as middleware.IPGroup writes it
	Reason    string `json:"reason,omitempty"`
	CreatedAt string `json:"createdAt"`
	ExpiresAt string `json:"expiresAt,omitempty"` // empty: until someone lifts it
}

// MaxBanHours is the longest ban with an end.
const MaxBanHours = 24 * 365

var ErrBansosBanNotFound = errors.New("this address is not banned")

// Until returns when the ban ends. The zero time means never.
func (b BansosBan) Until() time.Time {
	until, _ := time.Parse(time.RFC3339, b.ExpiresAt)
	return until
}

// SetBansosBan adds a ban or replaces the one the address has.
func (r *Repo) SetBansosBan(b BansosBan) error {
	_, err := r.db.Exec(`INSERT INTO bansosBans (ip, reason, createdAt, expiresAt) VALUES (?, ?, ?, ?)
		ON CONFLICT(ip) DO UPDATE SET reason = excluded.reason, createdAt = excluded.createdAt, expiresAt = excluded.expiresAt`, b.IP, b.Reason, b.CreatedAt, b.ExpiresAt)
	return err
}

func (r *Repo) DeleteBansosBan(ip string) error {
	res, err := r.db.Exec(`DELETE FROM bansosBans WHERE ip = ?`, ip)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrBansosBanNotFound
	}
	return nil
}

// ListBansosBans removes bans that are over and returns the others, newest first.
func (r *Repo) ListBansosBans(now time.Time) ([]BansosBan, error) {
	if _, err := r.db.Exec(`DELETE FROM bansosBans WHERE expiresAt <> '' AND expiresAt <= ?`, now.UTC().Format(time.RFC3339)); err != nil {
		return nil, err
	}
	rows, err := r.db.Query(`SELECT ip, reason, createdAt, expiresAt FROM bansosBans ORDER BY createdAt DESC, ip`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []BansosBan{}
	for rows.Next() {
		var b BansosBan
		if err := rows.Scan(&b.IP, &b.Reason, &b.CreatedAt, &b.ExpiresAt); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// BansosUse is what one address got from the bansos keys.
type BansosUse struct {
	IP       string
	Requests int64
	Tokens   int64
	LastAt   time.Time
}

func (r *Repo) BansosUseByIP(since time.Time) ([]BansosUse, error) {
	rows, err := r.db.Query(`SELECT COALESCE(json_extract(h.meta, '$.clientIp'), ''), COUNT(*), SUM(h.promptTokens + h.completionTokens), MAX(h.timestamp)
		FROM bansos b CROSS JOIN usageHistory h INDEXED BY idx_uh_meta_apikey_ts ON json_extract(h.meta, '$.apiKeyId') = b.apiKeyId AND h.timestamp >= ?
		GROUP BY 1`, since.UTC().Format("2006-01-02T15:04:05"))
	if err != nil {
		return nil, fmt.Errorf("bansos use by address: %w", err)
	}
	defer rows.Close()
	var out []BansosUse
	for rows.Next() {
		var u BansosUse
		var at string
		if err := rows.Scan(&u.IP, &u.Requests, &u.Tokens, &at); err != nil {
			return nil, fmt.Errorf("bansos use by address: %w", err)
		}
		u.LastAt, _ = time.Parse(time.RFC3339, at)
		out = append(out, u)
	}
	return out, rows.Err()
}

// BansosFailure counts the requests of one address that no account could answer.
type BansosFailure struct {
	IP       string
	Requests int64
	Attempts int64 // upstream calls: one request tries several accounts
	LastAt   time.Time
}

// BansosFailuresByIP leaves out requests that another account answered later.
func (r *Repo) BansosFailuresByIP(since time.Time) ([]BansosFailure, error) {
	from := since.UTC().Format("2006-01-02T15:04:05")
	rows, err := r.db.Query(`WITH failed AS (
			SELECT substr(d.id, 1, instr(d.id, '-err-') - 1) AS request, COALESCE(json_extract(d.data, '$.client.ip'), '') AS ip, d.timestamp AS at
			FROM requestDetails d
			WHERE d.status = 'error' AND datetime(d.timestamp) >= datetime(?) AND instr(d.id, '-err-') > 1
			AND json_extract(d.data, '$.client.apiKeyId') IN (SELECT apiKeyId FROM bansos))
		SELECT ip, COUNT(DISTINCT request), COUNT(*), MAX(at) FROM failed
		WHERE request NOT IN (
			SELECT COALESCE(json_extract(h.meta, '$.requestId'), '') FROM bansos b
			CROSS JOIN usageHistory h INDEXED BY idx_uh_meta_apikey_ts ON json_extract(h.meta, '$.apiKeyId') = b.apiKeyId AND h.timestamp >= ?)
		GROUP BY ip`, from, from)
	if err != nil {
		return nil, fmt.Errorf("bansos failures by address: %w", err)
	}
	defer rows.Close()
	var out []BansosFailure
	for rows.Next() {
		var f BansosFailure
		var at string
		if err := rows.Scan(&f.IP, &f.Requests, &f.Attempts, &at); err != nil {
			return nil, fmt.Errorf("bansos failures by address: %w", err)
		}
		f.LastAt, _ = time.Parse(time.RFC3339, at)
		out = append(out, f)
	}
	return out, rows.Err()
}
