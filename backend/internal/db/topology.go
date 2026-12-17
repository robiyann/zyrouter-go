package db

import (
	"database/sql"
	"strings"
	"time"
)

// TopologyTopKey summarizes a single API key's recent topology activity without
// ever exposing the raw secret.
type TopologyTopKey struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	KeyPrefix   string `json:"keyPrefix"`
	IsActive    bool   `json:"isActive"`
	Requests15m int    `json:"requests15m"`
	Errors15m   int    `json:"errors15m"`
}

// TopologyIngressSummary aggregates left-side API key ingress counts and the
// most active keys over the rolling window so the topology view scales to
// thousands of API keys without fetching full key pages.
type TopologyIngressSummary struct {
	TotalKeys       int              `json:"totalKeys"`
	TotalActiveKeys int              `json:"totalActiveKeys"`
	WindowMinutes   int              `json:"windowMinutes"`
	TopKeys         []TopologyTopKey `json:"topKeys"`
}

// TopologyProviderActivity summarizes recent traffic per upstream provider over
// the rolling window.
type TopologyProviderActivity struct {
	Requests15m int   `json:"requests15m"`
	Errors15m   int   `json:"errors15m"`
	Tokens15m   int64 `json:"tokens15m"`
}

// TopologyActivitySummary groups bounded ingress and provider activity metrics.
type TopologyActivitySummary struct {
	Ingress          TopologyIngressSummary              `json:"ingressSummary"`
	ProviderActivity map[string]TopologyProviderActivity `json:"providerActivity"`
}

func maskTopologyKeyPrefix(raw string) string {
	v := strings.TrimSpace(raw)
	if len(v) <= 10 {
		if v == "" {
			return ""
		}
		return "***"
	}
	return v[:7] + "..." + v[len(v)-4:]
}

// GetTopologyActivitySummary computes top active API keys and per-provider
// request/error totals over the given window using indexed queries on apiKeys
// and usageHistory.
func (r *Repo) GetTopologyActivitySummary(window time.Duration, topKeyLimit int) (*TopologyActivitySummary, error) {
	if window <= 0 {
		window = 15 * time.Minute
	}
	if topKeyLimit < 1 {
		topKeyLimit = 7
	}
	if topKeyLimit > 20 {
		topKeyLimit = 20
	}

	windowMins := int(window.Minutes())
	if windowMins < 1 {
		windowMins = 1
	}

	out := &TopologyActivitySummary{
		Ingress: TopologyIngressSummary{
			WindowMinutes: windowMins,
			TopKeys:       make([]TopologyTopKey, 0, topKeyLimit),
		},
		ProviderActivity: make(map[string]TopologyProviderActivity),
	}

	// 1. Exact total and active API key counts (fast index scan on idx_ak_active).
	if err := r.db.QueryRow(`
		SELECT
			COUNT(*),
			COALESCE(SUM(CASE WHEN isActive = 1 THEN 1 ELSE 0 END), 0)
		FROM apiKeys
	`).Scan(&out.Ingress.TotalKeys, &out.Ingress.TotalActiveKeys); err != nil {
		return nil, err
	}

	cutoff := time.Now().UTC().Add(-window).Format(time.RFC3339)

	// 2. Top-N most active API keys in the rolling window.
	seenIDs := make(map[string]struct{}, topKeyLimit)
	keyRows, err := r.db.Query(`
		WITH recent AS (
			SELECT
				COALESCE(NULLIF(TRIM(json_extract(meta, '$.apiKeyId')), ''), NULLIF(TRIM(apiKey), '')) AS refKey,
				COUNT(*) AS reqCount,
				SUM(CASE
					WHEN status IS NOT NULL AND TRIM(status) != ''
						AND lower(TRIM(status)) NOT IN ('200', '201', '204', 'ok', 'success')
						AND substr(TRIM(status), 1, 1) != '2'
					THEN 1 ELSE 0 END) AS errCount
			FROM usageHistory
			WHERE timestamp >= ?
			GROUP BY refKey
			HAVING refKey IS NOT NULL AND refKey != ''
		)
		SELECT
			k.id,
			COALESCE(k.name, ''),
			COALESCE(k.key, ''),
			k.isActive,
			r.reqCount,
			r.errCount
		FROM recent r
		JOIN apiKeys k ON k.id = r.refKey OR k.key = r.refKey
		ORDER BY r.reqCount DESC, k.isActive DESC, k.createdAt DESC
		LIMIT ?
	`, cutoff, topKeyLimit)
	if err != nil {
		return nil, err
	}
	defer keyRows.Close()

	for keyRows.Next() {
		var item TopologyTopKey
		var rawKey string
		var active int
		if err := keyRows.Scan(&item.ID, &item.Name, &rawKey, &active, &item.Requests15m, &item.Errors15m); err != nil {
			return nil, err
		}
		if _, dup := seenIDs[item.ID]; dup {
			continue
		}
		seenIDs[item.ID] = struct{}{}
		item.IsActive = active == 1
		item.KeyPrefix = maskTopologyKeyPrefix(rawKey)
		if strings.TrimSpace(item.Name) == "" {
			item.Name = item.KeyPrefix
		}
		out.Ingress.TopKeys = append(out.Ingress.TopKeys, item)
	}
	if err := keyRows.Err(); err != nil {
		return nil, err
	}

	// Fill remaining slots (up to topKeyLimit) with active configured keys so
	// idle gateways still render real configured ingress keys.
	if len(out.Ingress.TopKeys) < topKeyLimit {
		need := topKeyLimit - len(out.Ingress.TopKeys)
		fillRows, fillErr := r.db.Query(`
			SELECT id, COALESCE(name, ''), COALESCE(key, ''), isActive
			FROM apiKeys
			ORDER BY isActive DESC, createdAt DESC
			LIMIT ?
		`, topKeyLimit+len(seenIDs))
		if fillErr != nil {
			return nil, fillErr
		}
		defer fillRows.Close()
		for fillRows.Next() && need > 0 {
			var id, name, rawKey string
			var active int
			if err := fillRows.Scan(&id, &name, &rawKey, &active); err != nil {
				return nil, err
			}
			if _, exists := seenIDs[id]; exists {
				continue
			}
			seenIDs[id] = struct{}{}
			prefix := maskTopologyKeyPrefix(rawKey)
			if strings.TrimSpace(name) == "" {
				name = prefix
			}
			out.Ingress.TopKeys = append(out.Ingress.TopKeys, TopologyTopKey{
				ID:        id,
				Name:      name,
				KeyPrefix: prefix,
				IsActive:  active == 1,
			})
			need--
		}
		if err := fillRows.Err(); err != nil {
			return nil, err
		}
	}

	// 3. Per-provider traffic summary over the rolling window.
	provRows, err := r.db.Query(`
		SELECT
			lower(trim(provider)) AS prov,
			COUNT(*) AS reqCount,
			SUM(CASE
				WHEN status IS NOT NULL AND TRIM(status) != ''
					AND lower(TRIM(status)) NOT IN ('200', '201', '204', 'ok', 'success')
					AND substr(TRIM(status), 1, 1) != '2'
				THEN 1 ELSE 0 END) AS errCount,
			COALESCE(SUM(promptTokens + completionTokens), 0) AS tokCount
		FROM usageHistory
		WHERE timestamp >= ? AND provider IS NOT NULL AND trim(provider) != ''
		GROUP BY prov
	`, cutoff)
	if err != nil {
		return nil, err
	}
	defer provRows.Close()

	for provRows.Next() {
		var prov string
		var reqCount, errCount int
		var tokCount sql.NullInt64
		if err := provRows.Scan(&prov, &reqCount, &errCount, &tokCount); err != nil {
			return nil, err
		}
		if prov == "" {
			continue
		}
		out.ProviderActivity[prov] = TopologyProviderActivity{
			Requests15m: reqCount,
			Errors15m:   errCount,
			Tokens15m:   tokCount.Int64,
		}
	}
	if err := provRows.Err(); err != nil {
		return nil, err
	}

	return out, nil
}
