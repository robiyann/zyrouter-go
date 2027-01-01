package db

import (
	"errors"
	"fmt"
	"time"
)

const (
	// BansosSlot is the time one row of bansosStats covers.
	BansosSlot = 10 * time.Minute
	// bansosTotals is the slot of the row that sums up the whole life of a bansos.
	bansosTotals = 0
	bansosKeep   = 48 * time.Hour
)

// BansosStatKey names one row: a model of a bansos during one slot.
type BansosStatKey struct {
	BansosID, Model string
	Slot            int64 // Unix time divided by BansosSlot
}

// BansosStat counts what visitors got. One visitor request counts once, however
// many accounts the router had to try.
type BansosStat struct {
	Requests, OK         int64
	Input, Output, Cache int64
	Streams, FirstMs     int64 // finished streams and their summed time to the first token
	GenTokens, GenMs     int64 // output tokens of streams and the time after the first token
}

func (s *BansosStat) Add(o BansosStat) {
	s.Requests += o.Requests
	s.OK += o.OK
	s.Input += o.Input
	s.Output += o.Output
	s.Cache += o.Cache
	s.Streams += o.Streams
	s.FirstMs += o.FirstMs
	s.GenTokens += o.GenTokens
	s.GenMs += o.GenMs
}

// AddBansosStats adds counts to their slots and to the totals. Slots that no
// page shows anymore are removed, so the table stays small.
// recent holds the latest results of each bansos that changed.
func (r *Repo) AddBansosStats(stats map[BansosStatKey]BansosStat, recent map[string]string, now time.Time) error {
	tx, err := r.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for key, s := range stats {
		for _, slot := range []int64{key.Slot, bansosTotals} {
			// A bansos deleted in the meantime gets no rows.
			if _, err := tx.Exec(`INSERT INTO bansosStats (bansosId, slot, model, requests, ok, input, output, cache, streams, firstMs, genTokens, genMs)
				SELECT ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ? WHERE EXISTS (SELECT 1 FROM bansos WHERE id = ?)
				ON CONFLICT(bansosId, slot, model) DO UPDATE SET requests = requests + excluded.requests, ok = ok + excluded.ok,
				input = input + excluded.input, output = output + excluded.output, cache = cache + excluded.cache,
				streams = streams + excluded.streams, firstMs = firstMs + excluded.firstMs, genTokens = genTokens + excluded.genTokens, genMs = genMs + excluded.genMs`,
				key.BansosID, slot, key.Model, s.Requests, s.OK, s.Input, s.Output, s.Cache, s.Streams, s.FirstMs, s.GenTokens, s.GenMs, key.BansosID); err != nil {
				return fmt.Errorf("save bansos stats: %w", err)
			}
		}
	}
	for id, results := range recent {
		if _, err := tx.Exec(`INSERT INTO kv (scope, key, value) VALUES ('bansosRecent', ?, ?) ON CONFLICT(scope, key) DO UPDATE SET value = excluded.value`, id, results); err != nil {
			return fmt.Errorf("save recent bansos results: %w", err)
		}
	}
	if _, err := tx.Exec(`DELETE FROM kv WHERE scope = 'bansosRecent' AND key NOT IN (SELECT id FROM bansos)`); err != nil {
		return fmt.Errorf("remove old bansos results: %w", err)
	}
	if _, err := tx.Exec(`DELETE FROM bansosStats WHERE slot > ? AND slot < ?`, bansosTotals, now.Add(-bansosKeep).Unix()/int64(BansosSlot.Seconds())); err != nil {
		return fmt.Errorf("remove old bansos stats: %w", err)
	}
	return tx.Commit()
}

// BansosRecent returns the saved latest results of every bansos.
func (r *Repo) BansosRecent() (map[string]string, error) {
	rows, err := r.db.Query(`SELECT key, value FROM kv WHERE scope = 'bansosRecent'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var id, results string
		if err := rows.Scan(&id, &results); err != nil {
			return nil, err
		}
		out[id] = results
	}
	return out, rows.Err()
}

// GetBansosStats returns the slots since a moment and the totals of a bansos.
func (r *Repo) GetBansosStats(id string, since time.Time) (slots map[BansosStatKey]BansosStat, total BansosStat, err error) {
	rows, err := r.db.Query(`SELECT slot, model, requests, ok, input, output, cache, streams, firstMs, genTokens, genMs
		FROM bansosStats WHERE bansosId = ? AND (slot = ? OR slot >= ?)`, id, bansosTotals, since.Unix()/int64(BansosSlot.Seconds()))
	if err != nil {
		return nil, total, err
	}
	defer rows.Close()
	slots = map[BansosStatKey]BansosStat{}
	for rows.Next() {
		key := BansosStatKey{BansosID: id}
		var s BansosStat
		if err := rows.Scan(&key.Slot, &key.Model, &s.Requests, &s.OK, &s.Input, &s.Output, &s.Cache, &s.Streams, &s.FirstMs, &s.GenTokens, &s.GenMs); err != nil {
			return nil, total, err
		}
		if key.Slot == bansosTotals {
			total.Add(s)
		} else {
			slots[key] = s
		}
	}
	return slots, total, rows.Err()
}

// SeedBansosTotals takes the token totals of a bansos without any stats from
// the usage history. Run it before new requests arrive.
func (r *Repo) SeedBansosTotals() error {
	rows, err := r.db.Query(`SELECT id, apiKeyId FROM bansos b WHERE NOT EXISTS (SELECT 1 FROM bansosStats s WHERE s.bansosId = b.id)`)
	if err != nil {
		return err
	}
	var todo [][2]string
	for rows.Next() {
		var ids [2]string
		if err := rows.Scan(&ids[0], &ids[1]); err != nil {
			rows.Close()
			return err
		}
		todo = append(todo, ids)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	for _, ids := range todo {
		if _, err := r.db.Exec(`INSERT INTO bansosStats (bansosId, slot, model, input, output, cache)
			SELECT ?, ?, '', SUM(promptTokens), SUM(completionTokens), COALESCE(SUM(json_extract(tokens, '$.cached_tokens')), 0)
			FROM usageHistory WHERE json_extract(meta, '$.apiKeyId') = ? HAVING COUNT(*) > 0`, ids[0], bansosTotals, ids[1]); err != nil {
			return fmt.Errorf("seed bansos totals: %w", err)
		}
	}
	return nil
}

// BansosVisitors lists the addresses that used a bansos key since a moment.
func (r *Repo) BansosVisitors(keyID string, since time.Time) (map[string]time.Time, error) {
	rows, err := r.db.Query(`SELECT COALESCE(json_extract(meta, '$.clientIp'), ''), MAX(timestamp) FROM usageHistory
		WHERE json_extract(meta, '$.apiKeyId') = ? AND timestamp >= ? GROUP BY 1`, keyID, since.UTC().Format("2006-01-02T15:04:05"))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]time.Time{}
	for rows.Next() {
		var ip, at string
		if err := rows.Scan(&ip, &at); err != nil {
			return nil, err
		}
		if seen, err := time.Parse(time.RFC3339, at); err == nil && ip != "" {
			out[ip] = seen
		}
	}
	return out, rows.Err()
}
