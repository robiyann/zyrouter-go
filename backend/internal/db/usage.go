package db

import (
	"fmt"
	"strings"
	"time"
	"zyrouter/backend/internal/handlerutil"
	"zyrouter/backend/internal/labels"
	"zyrouter/backend/internal/pagination"
)

// GetUsageDaily returns the daily usage JSON data for a given date key.
func (r *Repo) GetUsageDaily(dateKey string) (string, error) {
	var data string
	err := r.db.QueryRow(`SELECT data FROM usageDaily WHERE dateKey = ?`, dateKey).Scan(&data)
	if err != nil {
		return "", fmt.Errorf("get daily usage %s: %w", dateKey, err)
	}
	return data, nil
}

// InsertUsageHistory logs a single request's token usage to the usageHistory table.
func (r *Repo) InsertUsageHistory(provider, model, connectionID, apiKey, endpoint string, promptTokens, completionTokens int, cost float64, status string, totalTokens int, meta string, tokensJSON string) error {
	timestamp := time.Now().UTC().Format(time.RFC3339)
	_, err := r.db.Exec(
		`INSERT INTO usageHistory (timestamp, provider, model, connectionId, apiKey, endpoint, promptTokens, completionTokens, cost, status, tokens, meta)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		timestamp, provider, model, connectionID, apiKey, endpoint, promptTokens, completionTokens, cost, status, tokensJSON, meta,
	)
	if err != nil {
		return fmt.Errorf("insert usage history: %w", err)
	}
	return nil
}

// GetAdminUsageHistoryCursor returns sanitized admin usage history using a
// timestamp/id keyset. It deliberately omits raw API secrets and payloads.
func (r *Repo) GetAdminUsageHistoryCursor(limit int, rawCursor, providerFilter, modelFilter string, since ...time.Time) (map[string]any, error) {
	if limit < 1 || limit > 100 {
		limit = 50
	}
	cursor, err := pagination.Decode(rawCursor)
	if err != nil {
		return nil, err
	}
	buildBranchWhere := func(modelExpr string) (string, []any) {
		where := "1=1"
		args := make([]any, 0, 6)
		if len(since) > 0 && !since[0].IsZero() {
			where += " AND datetime(timestamp) >= datetime(?)"
			args = append(args, since[0].UTC().Format(time.RFC3339Nano))
		}
		if providerFilter != "" {
			where += " AND provider LIKE ?"
			args = append(args, "%"+providerFilter+"%")
		}
		if modelFilter != "" {
			where += " AND " + modelExpr
			args = append(args, "%"+modelFilter+"%", "%"+modelFilter+"%")
		}
		return where, args
	}

	providerFilter = strings.TrimSpace(providerFilter)
	modelFilter = strings.TrimSpace(modelFilter)

	uhWhere, uhArgs := buildBranchWhere("(model LIKE ? OR COALESCE(json_extract(meta, '$.publicModel'), '') LIKE ?)")
	if cursor.Timestamp != "" {
		uhWhere += ` AND (datetime(timestamp) < datetime(?) OR (datetime(timestamp) = datetime(?) AND (id * 2) < ?))`
		uhArgs = append(uhArgs, cursor.Timestamp, cursor.Timestamp, cursor.ID)
	}
	uhArgs = append(uhArgs, limit+1)

	rdWhere, rdArgs := buildBranchWhere("(model LIKE ? OR '' LIKE ?)")
	rdWhere += " AND status = 'error'"
	if cursor.Timestamp != "" {
		rdWhere += ` AND (datetime(timestamp) < datetime(?) OR (datetime(timestamp) = datetime(?) AND ((rowid * 2) + 1) < ?))`
		rdArgs = append(rdArgs, cursor.Timestamp, cursor.Timestamp, cursor.ID)
	}
	rdArgs = append(rdArgs, limit+1)

	args := make([]any, 0, len(uhArgs)+len(rdArgs)+1)
	args = append(args, uhArgs...)
	args = append(args, rdArgs...)
	args = append(args, limit+1)

	rows, err := r.db.Query(`
		SELECT id, timestamp, provider, model, publicModel,
		       promptTokens, completionTokens, status, latencyMs,
		       clientIdentity, clientUser, clientIp, clientSource, apiKeyId, connectionId, account, proxy, strategy, errorMessage
		FROM (
			SELECT * FROM (
				SELECT (id * 2) AS id, timestamp, COALESCE(provider, '') AS provider, COALESCE(model, '') AS model,
				       COALESCE(NULLIF(json_extract(meta, '$.publicModel'), ''), '') AS publicModel,
				       promptTokens, completionTokens, COALESCE(status, '') AS status,
				       CAST(COALESCE(json_extract(meta, '$.latencyMs'), 0) AS INTEGER) AS latencyMs,
				       COALESCE(json_extract(meta, '$.clientIdentity'), '') AS clientIdentity,
				       COALESCE(json_extract(meta, '$.clientUser'), '') AS clientUser,
				       COALESCE(json_extract(meta, '$.clientIp'), '') AS clientIp,
				       COALESCE(json_extract(meta, '$.clientSource'), '') AS clientSource,
				       COALESCE(json_extract(meta, '$.apiKeyId'), '') AS apiKeyId,
				       COALESCE(json_extract(meta, '$.connectionId'), '') AS connectionId,
				       COALESCE(json_extract(meta, '$.account'), '') AS account,
				       COALESCE(json_extract(meta, '$.proxy'), '') AS proxy,
				       COALESCE(json_extract(meta, '$.strategy'), '') AS strategy,
				       '' AS errorMessage
				FROM usageHistory
				WHERE `+uhWhere+`
				ORDER BY datetime(timestamp) DESC, id DESC
				LIMIT ?
			)
			UNION ALL
			SELECT * FROM (
				SELECT ((rowid * 2) + 1) AS id, timestamp, COALESCE(provider, '') AS provider, COALESCE(model, '') AS model,
				       COALESCE(NULLIF(json_extract(data, '$.publicModel'), ''), '') AS publicModel,
				       0 AS promptTokens, 0 AS completionTokens,
				       COALESCE(NULLIF(CAST(json_extract(data, '$.statusCode') AS TEXT), ''), status, 'error') AS status,
				       CAST(COALESCE(json_extract(data, '$.latency.total'), 0) AS INTEGER) AS latencyMs,
				       COALESCE(json_extract(data, '$.client.identity'), '') AS clientIdentity,
				       COALESCE(json_extract(data, '$.client.user'), '') AS clientUser,
				       COALESCE(json_extract(data, '$.client.ip'), '') AS clientIp,
				       COALESCE(json_extract(data, '$.client.source'), '') AS clientSource,
				       COALESCE(json_extract(data, '$.client.apiKeyId'), '') AS apiKeyId,
				       COALESCE(connectionId, '') AS connectionId,
				       COALESCE(json_extract(data, '$.account'), '') AS account,
				       COALESCE(json_extract(data, '$.proxy'), '') AS proxy,
				       COALESCE(json_extract(data, '$.strategy'), '') AS strategy,
				       COALESCE(json_extract(data, '$.errorMessage'), json_extract(data, '$.error'), '') AS errorMessage
				FROM requestDetails
				WHERE `+rdWhere+`
				ORDER BY datetime(timestamp) DESC, rowid DESC
				LIMIT ?
			)
		) ORDER BY datetime(timestamp) DESC, id DESC LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type adminUsageRow struct {
		dbID, prompt, completion, latency                                                                                                                 int
		timestamp, provider, model, publicModel, status, identity, clientUser, ip, source, apiKeyID, connectionID, account, proxy, strategy, errorMessage string
	}
	result := make([]adminUsageRow, 0, limit+1)
	for rows.Next() {
		var item adminUsageRow
		if err := rows.Scan(&item.dbID, &item.timestamp, &item.provider, &item.model, &item.publicModel, &item.prompt, &item.completion, &item.status, &item.latency, &item.identity, &item.clientUser, &item.ip, &item.source, &item.apiKeyID, &item.connectionID, &item.account, &item.proxy, &item.strategy, &item.errorMessage); err != nil {
			return nil, err
		}
		result = append(result, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	hasMore := len(result) > limit
	if hasMore {
		result = result[:limit]
	}

	type keyOwnerInfo struct{ name, user string }
	keyInfo := make(map[string]keyOwnerInfo)
	seenKeyIDs := make(map[string]struct{})
	keyArgs := make([]any, 0, len(result))
	for _, item := range result {
		kid := strings.TrimSpace(item.apiKeyID)
		if kid == "" {
			continue
		}
		if _, exists := seenKeyIDs[kid]; !exists {
			seenKeyIDs[kid] = struct{}{}
			keyArgs = append(keyArgs, kid)
		}
	}
	if len(keyArgs) > 0 {
		placeholders := strings.TrimRight(strings.Repeat("?,", len(keyArgs)), ",")
		if keyRows, kErr := r.db.Query(`
			SELECT k.id, COALESCE(k.name, ''), COALESCE(u.displayName, ''), COALESCE(u.telegramUsername, '')
			FROM apiKeys k LEFT JOIN users u ON k.userId = u.id
			WHERE k.id IN (`+placeholders+`)`, keyArgs...); kErr == nil {
			defer keyRows.Close()
			for keyRows.Next() {
				var kid, kname, disp, uname string
				if keyRows.Scan(&kid, &kname, &disp, &uname) == nil {
					uLabel := strings.TrimSpace(disp)
					un := strings.TrimSpace(strings.TrimPrefix(uname, "@"))
					if uLabel != "" && un != "" {
						uLabel = uLabel + " (@" + un + ")"
					} else if un != "" {
						uLabel = "@" + un
					}
					keyInfo[kid] = keyOwnerInfo{name: strings.TrimSpace(kname), user: uLabel}
				}
			}
		}
	}

	accountIDs := make([]string, 0, len(result))
	for _, item := range result {
		accountIDs = append(accountIDs, item.connectionID)
	}
	accountNames := r.connectionNames(accountIDs)

	items := make([]map[string]any, 0, len(result))
	for _, item := range result {
		account := item.connectionID
		if name := accountNames[account]; name != "" {
			account = name
		} else if item.account != "" {
			account = item.account // deleted since; the row keeps the name it had
		}
		displayProvider := labels.Provider(r, item.provider)
		displayModel := labels.Model(r, item.provider, item.model)
		if item.publicModel != "" && item.publicModel != "unknown" {
			displayModel = item.publicModel
		}
		clientIdent := handlerutil.SanitizeClientIdentity(item.identity, item.apiKeyID)
		clientUser := strings.TrimSpace(item.clientUser)
		if item.apiKeyID != "" {
			if info, ok := keyInfo[item.apiKeyID]; ok {
				if info.name != "" {
					clientIdent = info.name
				}
				if clientUser == "" && info.user != "" {
					clientUser = info.user
				}
			}
		}
		entry := map[string]any{
			"id": item.dbID, "timestamp": item.timestamp,
			"provider": displayProvider, "rawProvider": item.provider,
			"model": displayModel, "rawModel": item.model, "publicModel": item.publicModel,
			"account": account, "connectionId": item.connectionID, "proxy": item.proxy, "strategy": item.strategy,
			"promptTokens": item.prompt, "completionTokens": item.completion, "totalTokens": item.prompt + item.completion,
			"status": item.status, "durationMs": item.latency,
			"clientIdentity": clientIdent, "clientUser": clientUser, "clientIp": item.ip, "clientSource": item.source, "apiKeyId": item.apiKeyID,
		}
		if item.errorMessage != "" {
			entry["errorMessage"] = item.errorMessage
		}
		items = append(items, entry)
	}
	response := map[string]any{"items": items, "limit": limit, "hasMore": hasMore, "nextCursor": ""}
	if hasMore && len(result) > 0 {
		last := result[len(result)-1]
		response["nextCursor"] = pagination.Encode(last.timestamp, int64(last.dbID))
	}
	return response, nil
}

// UpsertUsageDaily inserts or replaces a daily usage aggregation record.
// The data parameter should be a JSON string matching the 9Router daily aggregation format.
// NOTE: INSERT OR REPLACE is an atomic full-row replace of the pre-merged JSON
// blob. Merging happens in-process (see handlers/chat/usage.go dailyUsageMu), so
// concurrent writers from MULTIPLE processes can still clobber each other. This
// is documented as single-writer unless the aggregation moves SQL-side.
func (r *Repo) UpsertUsageDaily(dateKey string, data string) error {
	_, err := r.db.Exec(
		`INSERT OR REPLACE INTO usageDaily (dateKey, data) VALUES (?, ?)`,
		dateKey, data,
	)
	if err != nil {
		return fmt.Errorf("upsert daily usage %s: %w", dateKey, err)
	}
	return nil
}

// InsertRequestDetail logs a request detail record for the Recent Requests dashboard tab.
func (r *Repo) InsertRequestDetail(id, provider, model, connectionID, status string, data string) error {
	timestamp := time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
	_, err := r.db.Exec(
		`INSERT OR IGNORE INTO requestDetails (id, timestamp, provider, model, connectionId, status, data) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		id, timestamp, provider, model, connectionID, status, data,
	)
	if err != nil {
		return fmt.Errorf("insert request detail %s: %w", id, err)
	}
	return nil
}

// UpdateConnectionLastUsed updates the lastUsedAt timestamp and increments
// consecutiveUseCount for the given provider connection.
func (r *Repo) UpdateConnectionLastUsed(connectionID string) error {
	now := time.Now().UTC().Format(time.RFC3339)
	_, err := r.db.Exec(
		`UPDATE providerConnections SET lastUsedAt = ?, consecutiveUseCount = COALESCE(consecutiveUseCount, 0) + 1 WHERE id = ?`,
		now, connectionID,
	)
	if err != nil {
		return fmt.Errorf("update connection last used %s: %w", connectionID, err)
	}
	return nil
}
