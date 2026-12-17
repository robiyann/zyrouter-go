package usagetracker

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"zyrouter/backend/internal/db"
	"zyrouter/backend/internal/handlerutil"
	"zyrouter/backend/internal/labels"
)

const ringCap = 50

// ActiveRequest matches the Next.js dashboard activeRequests item shape.
type ActiveRequest struct {
	Model    string `json:"model"`
	Provider string `json:"provider"`
	Account  string `json:"account"`
	Count    int    `json:"count"`
}

// RecentRequest matches the dashboard recentRequests item shape with proxy & account traces.
type RecentRequest struct {
	ID               string  `json:"id,omitempty"`
	Timestamp        string  `json:"timestamp"`
	Model            string  `json:"model"`
	Provider         string  `json:"provider"`
	Account          string  `json:"account,omitempty"`
	Proxy            string  `json:"proxy,omitempty"`
	Strategy         string  `json:"strategy,omitempty"`
	PromptTokens     int     `json:"promptTokens"`
	CompletionTokens int     `json:"completionTokens"`
	CachedTokens     int     `json:"cachedTokens,omitempty"`
	Cost             float64 `json:"cost,omitempty"`
	Latency          string  `json:"latency,omitempty"`
	DurationMs       int64   `json:"durationMs,omitempty"`
	Status           string  `json:"status"`
	PublicModel      string  `json:"publicModel,omitempty"`
	ErrorMessage     string  `json:"errorMessage,omitempty"`
	ClientIdentity   string  `json:"clientIdentity,omitempty"`
	ClientIP         string  `json:"clientIp,omitempty"`
	ClientSource     string  `json:"clientSource,omitempty"`
	APIKeyID         string  `json:"apiKeyId,omitempty"`
}

// MarshalJSON ensures any raw API key in ClientIdentity or APIKeyID is masked before SSE/JSON serialization.
func (r RecentRequest) MarshalJSON() ([]byte, error) {
	type Alias RecentRequest
	aux := (Alias)(r)
	aux.ClientIdentity = handlerutil.SanitizeClientIdentity(aux.ClientIdentity, aux.APIKeyID)
	if handlerutil.LooksLikeCredential(aux.APIKeyID) {
		aux.APIKeyID = handlerutil.MaskCredential(aux.APIKeyID)
	}
	return json.Marshal(aux)
}

// StreamPayload represents the payload sent over SSE on /api/usage/stream.
type StreamPayload struct {
	ActiveRequests []ActiveRequest `json:"activeRequests"`
	RecentRequests []RecentRequest `json:"recentRequests"`
	ErrorProvider  string          `json:"errorProvider"`
	Pending        PendingState    `json:"pending"`
}

// PendingState represents in-flight counts by model and account.
type PendingState struct {
	ByModel   map[string]int            `json:"byModel"`
	ByAccount map[string]map[string]int `json:"byAccount"`
}

// Tracker tracks in-flight requests, recent completions, and broadcasts SSE updates.
type Tracker struct {
	mu                sync.RWMutex
	byModel           map[string]int
	byAccount         map[string]map[string]int
	lastErrorProvider string
	lastErrorTs       int64
	recentRing        []RecentRequest
	subscribers       map[chan []byte]struct{}
	broadcastDebounce *time.Timer
	lastBroadcastRepo *db.Repo
}

type trackerSnapshot struct {
	byModel           map[string]int
	byAccount         map[string]map[string]int
	lastErrorProvider string
	lastErrorTs       int64
	recentRing        []RecentRequest
}

var globalTracker *Tracker
var once sync.Once

// GetTracker returns the singleton UsageTracker instance.
func GetTracker() *Tracker {
	once.Do(func() {
		globalTracker = NewTracker()
	})
	return globalTracker
}

// NewTracker creates a new Tracker instance.
func NewTracker() *Tracker {
	return &Tracker{
		byModel:     make(map[string]int),
		byAccount:   make(map[string]map[string]int),
		recentRing:  make([]RecentRequest, 0, ringCap),
		subscribers: make(map[chan []byte]struct{}),
	}
}

// TrackPending updates the in-flight count for a given model, provider, and connection.
func (t *Tracker) TrackPending(model, provider, connectionID string, started bool, isError bool) {
	t.mu.Lock()
	defer t.mu.Unlock()

	modelKey := model
	if provider != "" {
		modelKey = fmt.Sprintf("%s (%s)", model, provider)
	}

	delta := 1
	if !started {
		delta = -1
	}

	// Update byModel
	newModelCount := t.byModel[modelKey] + delta
	if newModelCount <= 0 {
		delete(t.byModel, modelKey)
	} else {
		t.byModel[modelKey] = newModelCount
	}

	// Update byAccount
	if connectionID != "" {
		accountMap, ok := t.byAccount[connectionID]
		if !ok && started {
			accountMap = make(map[string]int)
			t.byAccount[connectionID] = accountMap
		}
		if accountMap != nil {
			newAccCount := accountMap[modelKey] + delta
			if newAccCount <= 0 {
				delete(accountMap, modelKey)
				if len(accountMap) == 0 {
					delete(t.byAccount, connectionID)
				}
			} else {
				accountMap[modelKey] = newAccCount
			}
		}
	}

	if !started && isError && provider != "" {
		t.lastErrorProvider = provider
		t.lastErrorTs = time.Now().UnixMilli()
	}

	t.scheduleBroadcastLocked(nil)
}

// PushRecent adds a completed request to the ring buffer and notifies subscribers.
func (t *Tracker) PushRecent(req RecentRequest, repo *db.Repo) {
	t.mu.Lock()
	defer t.mu.Unlock()

	// Prepend to ring
	if len(t.recentRing) >= ringCap {
		t.recentRing = append([]RecentRequest{req}, t.recentRing[:ringCap-1]...)
	} else {
		t.recentRing = append([]RecentRequest{req}, t.recentRing...)
	}

	t.scheduleBroadcastLocked(repo)
}

// GetActiveState computes the current active state for SSE streaming.
func (t *Tracker) GetActiveState(repo *db.Repo) StreamPayload {
	t.mu.RLock()
	snapshot := t.snapshotLocked()
	t.mu.RUnlock()
	return t.buildPayload(repo, snapshot)
}

func (t *Tracker) snapshotLocked() trackerSnapshot {
	snapshot := trackerSnapshot{
		byModel:           make(map[string]int, len(t.byModel)),
		byAccount:         make(map[string]map[string]int, len(t.byAccount)),
		lastErrorProvider: t.lastErrorProvider,
		lastErrorTs:       t.lastErrorTs,
		recentRing:        append([]RecentRequest(nil), t.recentRing...),
	}
	for key, value := range t.byModel {
		snapshot.byModel[key] = value
	}
	for account, models := range t.byAccount {
		inner := make(map[string]int, len(models))
		for model, count := range models {
			inner[model] = count
		}
		snapshot.byAccount[account] = inner
	}
	return snapshot
}

func (t *Tracker) buildPayload(repo *db.Repo, snapshot trackerSnapshot) StreamPayload {
	// Build connection name map
	connMap := make(map[string]string)
	if repo != nil {
		if conns, err := repo.GetProviderConnections("", true); err == nil {
			for _, c := range conns {
				name := c.ID
				if c.Name != nil && *c.Name != "" {
					name = *c.Name
				} else if c.Email != nil && *c.Email != "" {
					name = *c.Email
				}
				connMap[c.ID] = name
			}
		}
	}

	var active []ActiveRequest
	for connID, models := range snapshot.byAccount {
		accName := connMap[connID]
		if accName == "" {
			if len(connID) > 8 {
				accName = fmt.Sprintf("Account %s...", connID[:8])
			} else {
				accName = "Account " + connID
			}
		}
		for modelKey, count := range models {
			if count > 0 {
				mName, pName := parseModelKey(modelKey)
				active = append(active, ActiveRequest{
					Model:    mName,
					Provider: pName,
					Account:  accName,
					Count:    count,
				})
			}
		}
	}

	// If byAccount was empty but byModel had items (e.g. no-auth/public requests)
	if len(active) == 0 {
		for modelKey, count := range snapshot.byModel {
			if count > 0 {
				mName, pName := parseModelKey(modelKey)
				active = append(active, ActiveRequest{
					Model:    mName,
					Provider: pName,
					Account:  "Public / Direct",
					Count:    count,
				})
			}
		}
	}

	recent := make([]RecentRequest, 0, ringCap)
	seen := make(map[string]bool)
	for _, r := range snapshot.recentRing {
		k := r.ID
		if k == "" {
			k = fmt.Sprintf("%s|%s|%s|%d|%d", r.Timestamp, r.Provider, r.Model, r.PromptTokens, r.CompletionTokens)
		}
		if !seen[k] {
			seen[k] = true
			recent = append(recent, r)
			if len(recent) >= ringCap {
				break
			}
		}
	}

	if len(recent) < ringCap && repo != nil && repo.RawDB() != nil {
		limit := ringCap - len(recent)
		for _, item := range QueryPersistedRecentRequests(repo, repo, limit) {
			if !seen[item.ID] {
				seen[item.ID] = true
				recent = append(recent, item)
			}
		}
	}
	sort.SliceStable(recent, func(i, j int) bool {
		return RecentTimestampAfter(recent[i].Timestamp, recent[j].Timestamp, recent[i].ID, recent[j].ID)
	})

	errProv := ""
	if time.Now().UnixMilli()-snapshot.lastErrorTs < 10000 {
		errProv = snapshot.lastErrorProvider
	}

	return StreamPayload{
		ActiveRequests: active,
		RecentRequests: recent,
		ErrorProvider:  errProv,
		Pending: PendingState{
			ByModel:   snapshot.byModel,
			ByAccount: snapshot.byAccount,
		},
	}
}

// QueryPersistedRecentRequests reads recent completed requests from usageHistory
// and recent failed requests from requestDetails, sorted newest-first.
func QueryPersistedRecentRequests(repo *db.Repo, resolver labels.Resolver, limit int) []RecentRequest {
	if repo == nil || repo.RawDB() == nil || limit <= 0 {
		return nil
	}
	if resolver == nil {
		resolver = repo
	}

	type rawHistoryRow struct {
		id, ts, prov, mod, status, clientIdentity, clientIP, clientSource, apiKeyID string
		proxy, strategy, account, errorMsg, publicModel                             string
		prompt, completion                                                          int
		durationMs                                                                  int64
	}

	rawRows := make([]rawHistoryRow, 0, limit*2)
	scanInto := func(query string) {
		rows, err := repo.RawDB().Query(query, limit)
		if err != nil {
			return
		}
		defer rows.Close()
		for rows.Next() {
			var row rawHistoryRow
			if err := rows.Scan(
				&row.id, &row.ts, &row.prov, &row.mod, &row.prompt, &row.completion,
				&row.status, &row.clientIdentity, &row.clientIP, &row.clientSource, &row.apiKeyID,
				&row.proxy, &row.strategy, &row.account, &row.durationMs, &row.errorMsg, &row.publicModel,
			); err == nil {
				rawRows = append(rawRows, row)
			}
		}
	}

	scanInto(`SELECT
		COALESCE(NULLIF(json_extract(meta, '$.requestId'), ''), printf('history-%d', id)),
		timestamp,
		COALESCE(provider, ''),
		COALESCE(model, ''),
		CASE WHEN promptTokens > 0 THEN promptTokens ELSE COALESCE(json_extract(tokens, '$.prompt_tokens'), json_extract(tokens, '$.input_tokens'), 0) END,
		CASE WHEN completionTokens > 0 THEN completionTokens ELSE COALESCE(json_extract(tokens, '$.completion_tokens'), json_extract(tokens, '$.output_tokens'), 0) END,
		COALESCE(status, ''),
		COALESCE(json_extract(meta, '$.clientIdentity'), ''),
		COALESCE(json_extract(meta, '$.clientIp'), ''),
		COALESCE(json_extract(meta, '$.clientSource'), ''),
		COALESCE(json_extract(meta, '$.apiKeyId'), ''),
		COALESCE(json_extract(meta, '$.proxy'), ''),
		COALESCE(json_extract(meta, '$.strategy'), ''),
		COALESCE(json_extract(meta, '$.account'), connectionId, ''),
		CAST(COALESCE(json_extract(meta, '$.latencyMs'), 0) AS INTEGER),
		'',
		COALESCE(json_extract(meta, '$.publicModel'), '')
		FROM usageHistory ORDER BY datetime(timestamp) DESC, id DESC LIMIT ?`)

	scanInto(`SELECT
		id,
		timestamp,
		COALESCE(provider, ''),
		COALESCE(model, ''),
		0,
		0,
		COALESCE(NULLIF(CAST(json_extract(data, '$.statusCode') AS TEXT), ''), status, 'error'),
		COALESCE(json_extract(data, '$.client.identity'), ''),
		COALESCE(json_extract(data, '$.client.ip'), ''),
		COALESCE(json_extract(data, '$.client.source'), ''),
		COALESCE(json_extract(data, '$.client.apiKeyId'), ''),
		COALESCE(json_extract(data, '$.proxy'), ''),
		COALESCE(json_extract(data, '$.strategy'), ''),
		COALESCE(json_extract(data, '$.account'), connectionId, ''),
		CAST(COALESCE(json_extract(data, '$.latency.total'), 0) AS INTEGER),
		COALESCE(json_extract(data, '$.errorMessage'), json_extract(data, '$.error'), ''),
		COALESCE(json_extract(data, '$.publicModel'), '')
		FROM requestDetails WHERE status = 'error' ORDER BY datetime(timestamp) DESC, rowid DESC LIMIT ?`)

	keyNames := make(map[string]string)
	if keyRows, kErr := repo.RawDB().Query(`SELECT id, COALESCE(name, '') FROM apiKeys WHERE name IS NOT NULL AND name != ''`); kErr == nil {
		defer keyRows.Close()
		for keyRows.Next() {
			var kid, kname string
			if keyRows.Scan(&kid, &kname) == nil && strings.TrimSpace(kname) != "" {
				keyNames[kid] = strings.TrimSpace(kname)
			}
		}
	}

	recent := make([]RecentRequest, 0, len(rawRows))
	seen := make(map[string]bool, len(rawRows))
	for _, row := range rawRows {
		if row.status == "success" || row.status == "ok" {
			row.status = "200"
		}
		if seen[row.id] {
			continue
		}
		seen[row.id] = true
		displayProvider := labels.Provider(resolver, row.prov)
		displayModel := labels.Model(resolver, row.prov, row.mod)
		if row.publicModel != "" && row.publicModel != "unknown" {
			displayModel = row.publicModel
		}
		clientIdent := handlerutil.SanitizeClientIdentity(row.clientIdentity, row.apiKeyID)
		if row.apiKeyID != "" {
			if name := keyNames[row.apiKeyID]; name != "" {
				clientIdent = name
			}
		}
		latency := ""
		if row.durationMs > 0 {
			latency = fmt.Sprintf("%.2fs", float64(row.durationMs)/1000.0)
		}
		recent = append(recent, RecentRequest{
			ID:               row.id,
			Timestamp:        row.ts,
			Provider:         displayProvider,
			Model:            displayModel,
			Account:          row.account,
			Proxy:            row.proxy,
			Strategy:         row.strategy,
			PromptTokens:     row.prompt,
			CompletionTokens: row.completion,
			DurationMs:       row.durationMs,
			Latency:          latency,
			Status:           row.status,
			PublicModel:      row.publicModel,
			ErrorMessage:     row.errorMsg,
			ClientIdentity:   clientIdent,
			ClientIP:         row.clientIP,
			ClientSource:     row.clientSource,
			APIKeyID:         row.apiKeyID,
		})
	}
	sort.SliceStable(recent, func(i, j int) bool {
		return RecentTimestampAfter(recent[i].Timestamp, recent[j].Timestamp, recent[i].ID, recent[j].ID)
	})
	if len(recent) > limit {
		recent = recent[:limit]
	}
	return recent
}

// RecentTimestampAfter compares two RFC3339Nano timestamps descending, breaking ties lexically.
func RecentTimestampAfter(left, right, leftID, rightID string) bool {
	leftTime, leftErr := time.Parse(time.RFC3339Nano, strings.TrimSpace(left))
	rightTime, rightErr := time.Parse(time.RFC3339Nano, strings.TrimSpace(right))
	if leftErr == nil && rightErr == nil {
		if !leftTime.Equal(rightTime) {
			return leftTime.After(rightTime)
		}
	} else if leftErr != rightErr {
		return leftErr == nil
	}
	if left != right {
		return left > right
	}
	return leftID > rightID
}

func parseModelKey(key string) (model, provider string) {
	if idx := strings.LastIndex(key, " ("); idx > 0 && strings.HasSuffix(key, ")") {
		return key[:idx], key[idx+2 : len(key)-1]
	}
	return key, "unknown"
}

// Subscribe registers a channel to receive encoded SSE payload events.
func (t *Tracker) Subscribe() (chan []byte, func()) {
	ch := make(chan []byte, 16)
	t.mu.Lock()
	t.subscribers[ch] = struct{}{}
	t.mu.Unlock()

	var once sync.Once
	unsubscribe := func() {
		once.Do(func() {
			t.mu.Lock()
			delete(t.subscribers, ch)
			close(ch)
			t.mu.Unlock()
		})
	}

	return ch, unsubscribe
}

func (t *Tracker) scheduleBroadcastLocked(repo *db.Repo) {
	if repo != nil {
		t.lastBroadcastRepo = repo
	}
	if len(t.subscribers) == 0 {
		if t.broadcastDebounce != nil {
			t.broadcastDebounce.Stop()
			t.broadcastDebounce = nil
		}
		return
	}
	if t.broadcastDebounce != nil {
		t.broadcastDebounce.Stop()
	}
	activeRepo := t.lastBroadcastRepo

	t.broadcastDebounce = time.AfterFunc(12*time.Millisecond, func() {
		t.mu.RLock()
		if len(t.subscribers) == 0 {
			t.mu.RUnlock()
			return
		}
		snapshot := t.snapshotLocked()
		t.mu.RUnlock()

		payload := t.buildPayload(activeRepo, snapshot)
		b, err := json.Marshal(payload)
		if err != nil {
			return
		}

		t.mu.RLock()
		for ch := range t.subscribers {
			select {
			case ch <- b:
			default:
			}
		}
		t.mu.RUnlock()
	})
}
