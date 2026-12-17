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
	ClientUser       string  `json:"clientUser,omitempty"`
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
	LiveTokPerSec  int             `json:"liveTokPerSec"`
}

const liveTPSWindowSec = 5

type liveTokenBucket struct {
	sec    int64
	tokens int64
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
	pendingRecent     []RecentRequest
	subscribers       map[chan []byte]struct{}
	broadcastDebounce *time.Timer
	lastBroadcastRepo *db.Repo
	liveBuckets       [liveTPSWindowSec]liveTokenBucket
	liveTickerRunning bool
}

type trackerSnapshot struct {
	byModel           map[string]int
	byAccount         map[string]map[string]int
	lastErrorProvider string
	lastErrorTs       int64
	recentRing        []RecentRequest
	liveTokPerSec     int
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

	if started {
		t.ensureLiveTickerLocked()
	}
	t.scheduleBroadcastLocked(nil)
}

// RecordLiveTokens records newly generated output tokens into the 5-second
// sliding window and activates the 1-second live TPS broadcast while active.
func (t *Tracker) RecordLiveTokens(tokens int) {
	if tokens <= 0 {
		return
	}
	nowSec := time.Now().Unix()
	t.mu.Lock()
	idx := nowSec % liveTPSWindowSec
	if idx < 0 {
		idx += liveTPSWindowSec
	}
	if t.liveBuckets[idx].sec != nowSec {
		t.liveBuckets[idx] = liveTokenBucket{sec: nowSec, tokens: 0}
	}
	t.liveBuckets[idx].tokens += int64(tokens)
	t.ensureLiveTickerLocked()
	t.mu.Unlock()
}

// LiveTokPerSec returns the current real-time output tokens/sec over the active 5s window.
func (t *Tracker) LiveTokPerSec() int {
	t.mu.RLock()
	rate := t.computeLiveTPSLocked(time.Now().Unix())
	t.mu.RUnlock()
	return rate
}

func (t *Tracker) computeLiveTPSLocked(nowSec int64) int {
	var total int64
	var minSec int64
	for i := range t.liveBuckets {
		b := t.liveBuckets[i]
		if b.sec <= 0 || b.tokens <= 0 {
			continue
		}
		age := nowSec - b.sec
		if age < 0 || age >= liveTPSWindowSec {
			continue
		}
		total += b.tokens
		if minSec == 0 || b.sec < minSec {
			minSec = b.sec
		}
	}
	if total <= 0 || minSec == 0 {
		return 0
	}
	span := nowSec - minSec + 1
	if span < 1 {
		span = 1
	}
	if span > liveTPSWindowSec {
		span = liveTPSWindowSec
	}
	return int((total + span/2) / span)
}

func (t *Tracker) ensureLiveTickerLocked() {
	if t.liveTickerRunning || len(t.subscribers) == 0 {
		return
	}
	t.liveTickerRunning = true
	go t.runLiveTicker()
}

func (t *Tracker) runLiveTicker() {
	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()
	for range ticker.C {
		t.mu.Lock()
		if len(t.subscribers) == 0 {
			t.liveTickerRunning = false
			t.mu.Unlock()
			return
		}
		snapshot := t.snapshotLocked()
		activeCount := len(t.byModel)
		shouldStop := activeCount == 0 && snapshot.liveTokPerSec == 0
		if shouldStop {
			t.liveTickerRunning = false
		}
		t.mu.Unlock()

		// Broadcast lightweight in-memory delta (zero SQLite I/O, no 50-item history resend).
		payload := t.buildDeltaPayload(nil, snapshot, nil)
		if b, err := json.Marshal(payload); err == nil {
			t.mu.RLock()
			for ch := range t.subscribers {
				select {
				case ch <- b:
				default:
				}
			}
			t.mu.RUnlock()
		}
		if shouldStop {
			return
		}
	}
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
	if len(t.subscribers) > 0 {
		t.pendingRecent = append(t.pendingRecent, req)
		if len(t.pendingRecent) > ringCap {
			t.pendingRecent = t.pendingRecent[len(t.pendingRecent)-ringCap:]
		}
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
		liveTokPerSec:     t.computeLiveTPSLocked(time.Now().Unix()),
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

func lookupActiveConnectionNames(repo *db.Repo, byAccount map[string]map[string]int) map[string]string {
	connMap := make(map[string]string, len(byAccount))
	if repo == nil || repo.RawDB() == nil || len(byAccount) == 0 {
		return connMap
	}
	args := make([]any, 0, len(byAccount))
	for connID := range byAccount {
		if strings.TrimSpace(connID) != "" {
			args = append(args, connID)
		}
	}
	if len(args) == 0 {
		return connMap
	}
	placeholders := strings.TrimRight(strings.Repeat("?,", len(args)), ",")
	rows, err := repo.RawDB().Query(
		`SELECT id, COALESCE(name, ''), COALESCE(email, '') FROM providerConnections WHERE id IN (`+placeholders+`)`,
		args...,
	)
	if err != nil {
		return connMap
	}
	defer rows.Close()
	for rows.Next() {
		var id, name, email string
		if rows.Scan(&id, &name, &email) == nil {
			if strings.TrimSpace(name) != "" {
				connMap[id] = name
			} else if strings.TrimSpace(email) != "" {
				connMap[id] = email
			} else {
				connMap[id] = id
			}
		}
	}
	return connMap
}

func (t *Tracker) buildActiveList(repo *db.Repo, snapshot trackerSnapshot) []ActiveRequest {
	connMap := lookupActiveConnectionNames(repo, snapshot.byAccount)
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
	return active
}

func (t *Tracker) buildDeltaPayload(repo *db.Repo, snapshot trackerSnapshot, deltaRecent []RecentRequest) StreamPayload {
	active := t.buildActiveList(repo, snapshot)
	recent := make([]RecentRequest, 0, len(deltaRecent))
	if len(deltaRecent) > 0 {
		recent = append(recent, deltaRecent...)
		sort.SliceStable(recent, func(i, j int) bool {
			return RecentTimestampAfter(recent[i].Timestamp, recent[j].Timestamp, recent[i].ID, recent[j].ID)
		})
	}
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
		LiveTokPerSec: snapshot.liveTokPerSec,
	}
}

func (t *Tracker) buildPayload(repo *db.Repo, snapshot trackerSnapshot) StreamPayload {
	active := t.buildActiveList(repo, snapshot)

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
		LiveTokPerSec: snapshot.liveTokPerSec,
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
		id, ts, prov, mod, status, clientIdentity, clientUser, clientIP, clientSource, apiKeyID string
		proxy, strategy, account, errorMsg, publicModel                                         string
		prompt, completion                                                                      int
		durationMs                                                                              int64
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
				&row.status, &row.clientIdentity, &row.clientUser, &row.clientIP, &row.clientSource, &row.apiKeyID,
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
		COALESCE(json_extract(meta, '$.clientUser'), ''),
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
		COALESCE(json_extract(data, '$.client.user'), ''),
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

	type keyOwnerInfo struct{ name, user string }
	keyInfo := make(map[string]keyOwnerInfo)
	seenKeyIDs := make(map[string]struct{})
	keyArgs := make([]any, 0, len(rawRows))
	for _, row := range rawRows {
		kid := strings.TrimSpace(row.apiKeyID)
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
		if keyRows, kErr := repo.RawDB().Query(`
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
		clientUser := strings.TrimSpace(row.clientUser)
		if row.apiKeyID != "" {
			if info, ok := keyInfo[row.apiKeyID]; ok {
				if info.name != "" {
					clientIdent = info.name
				}
				if clientUser == "" && info.user != "" {
					clientUser = info.user
				}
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
			ClientUser:       clientUser,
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
	if len(t.byModel) > 0 || t.computeLiveTPSLocked(time.Now().Unix()) > 0 {
		t.ensureLiveTickerLocked()
	}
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

	t.broadcastDebounce = time.AfterFunc(120*time.Millisecond, func() {
		t.mu.Lock()
		if len(t.subscribers) == 0 {
			t.pendingRecent = nil
			t.mu.Unlock()
			return
		}
		snapshot := t.snapshotLocked()
		deltaRecent := t.pendingRecent
		t.pendingRecent = nil
		t.mu.Unlock()

		payload := t.buildDeltaPayload(activeRepo, snapshot, deltaRecent)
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
