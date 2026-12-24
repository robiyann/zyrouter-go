package admin

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"

	"github.com/go-chi/chi/v5"

	"zyrouter/backend/internal/db"
	"zyrouter/backend/internal/handlerutil"
	"zyrouter/backend/internal/models"
	"zyrouter/backend/internal/providers"
)

const (
	maxBulkItems = 1000
	// Every test in one request runs at the same time and can take 10 seconds.
	maxBulkProxyTests = 20
)

type bulkError struct {
	ID    string `json:"id"`
	Error string `json:"error"`
}

// decodeBulk reads the body and checks the item count. It writes the error
// response itself and reports whether the handler may continue.
func decodeBulk(w http.ResponseWriter, r *http.Request, dst any, limit int, count func() int) bool {
	if err := decodeJSON(r, dst); err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "invalid request body")
		return false
	}
	if n := count(); n == 0 || n > limit {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, fmt.Sprintf("send between 1 and %d items", limit))
		return false
	}
	return true
}

func connectionAPIKey(rawData string) string {
	var data struct {
		APIKey string `json:"apiKey"`
	}
	_ = json.Unmarshal([]byte(rawData), &data)
	return strings.TrimSpace(data.APIKey)
}

// HandleBulkCreateProviderConnections adds many accounts in one transaction.
// Keys the provider already has are skipped, so a list can safely be sent again.
// POST /api/providers/bulk-create
func (h *AdminHandler) HandleBulkCreateProviderConnections(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Connections []*models.ProviderConnection `json:"connections"`
		// NamePrefix replaces the provider name in generated account names.
		NamePrefix string `json:"namePrefix"`
	}
	if !decodeBulk(w, r, &body, maxBulkItems, func() int { return len(body.Connections) }) {
		return
	}
	type providerState struct {
		keys         map[string]bool
		nextPriority int
		nextName     func() string
	}
	states := map[string]*providerState{}
	accepted := make([]*models.ProviderConnection, 0, len(body.Connections))
	failures := []bulkError{}
	skipped := 0
	for i, conn := range body.Connections {
		fail := func(message string) {
			failures = append(failures, bulkError{ID: fmt.Sprintf("line %d", i+1), Error: message})
		}
		if conn == nil || strings.TrimSpace(conn.Provider) == "" {
			fail("provider is required")
			continue
		}
		if !providers.IsProviderEnabled(conn.Provider) {
			fail("provider is disabled by ENABLED_PROVIDERS")
			continue
		}
		key := connectionAPIKey(conn.Data)
		if key == "" {
			fail("API key is empty")
			continue
		}
		state := states[conn.Provider]
		if state == nil {
			existing, err := h.repo.GetConnectionImportState(conn.Provider)
			if err != nil {
				handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
				return
			}
			state = &providerState{
				keys:         existing.Keys,
				nextPriority: existing.MaxPriority + 1,
				nextName:     h.accountNamer(conn.Provider, body.NamePrefix),
			}
			states[conn.Provider] = state
		}
		if state.keys[key] {
			skipped++
			continue
		}
		if err := prepareProviderConnection(conn, func() int { return state.nextPriority }, state.nextName); err != nil {
			fail(err.Error())
			continue
		}
		if *conn.Priority >= state.nextPriority {
			state.nextPriority = *conn.Priority + 1
		}
		state.keys[key] = true
		accepted = append(accepted, conn)
	}
	if err := h.repo.CreateProviderConnections(accepted); err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	handlerutil.WriteJSON(w, http.StatusOK, map[string]any{"created": len(accepted), "skipped": skipped, "errors": failures})
}

// HandleBulkUpdateProviderConnections changes status, priority, or proxy of many
// accounts in one transaction.
// POST /api/providers/bulk-update
func (h *AdminHandler) HandleBulkUpdateProviderConnections(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Updates []struct {
			ID          string          `json:"id"`
			IsActive    *bool           `json:"isActive"`
			Priority    *int            `json:"priority"`
			ProxyPoolID json.RawMessage `json:"proxyPoolId"`
		} `json:"updates"`
	}
	if !decodeBulk(w, r, &body, maxBulkItems, func() int { return len(body.Updates) }) {
		return
	}
	patches := make([]db.ProviderConnectionPatch, 0, len(body.Updates))
	for _, u := range body.Updates {
		patch := db.ProviderConnectionPatch{ID: u.ID, IsActive: u.IsActive, Priority: u.Priority}
		if len(u.ProxyPoolID) > 0 {
			// null leaves the string empty, which removes the proxy.
			var poolID string
			if err := json.Unmarshal(u.ProxyPoolID, &poolID); err != nil {
				handlerutil.WriteJSONError(w, http.StatusBadRequest, "proxyPoolId must be a string or null")
				return
			}
			patch.ProxyPoolID = &poolID
		}
		patches = append(patches, patch)
	}
	updated, err := h.repo.PatchProviderConnections(patches)
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	handlerutil.WriteJSON(w, http.StatusOK, map[string]any{"updated": updated})
}

// HandleBulkDeleteProviderInventoryModels removes many models from a provider's
// stored inventory with one write.
// POST /api/providers/{id}/models/bulk-delete
func (h *AdminHandler) HandleBulkDeleteProviderInventoryModels(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Models []string `json:"models"`
	}
	if !decodeBulk(w, r, &body, maxBulkItems, func() int { return len(body.Models) }) {
		return
	}
	if err := h.deleteInventoryModels(strings.TrimSpace(chi.URLParam(r, "id")), body.Models); err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	handlerutil.WriteJSON(w, http.StatusOK, map[string]any{"deleted": len(body.Models)})
}

// HandleBulkCreateModelAliases publishes many models. Names that are invalid or
// already in use are returned in errors and do not stop the others.
// POST /api/model-aliases/bulk-create
func (h *AdminHandler) HandleBulkCreateModelAliases(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Aliases []struct {
			Alias  string `json:"alias"`
			Target string `json:"target"`
		} `json:"aliases"`
	}
	if !decodeBulk(w, r, &body, maxBulkItems, func() int { return len(body.Aliases) }) {
		return
	}
	rows, err := h.repo.RawDB().Query(`SELECT lower(alias) FROM modelAliases UNION SELECT lower(key) FROM kv WHERE scope = 'modelAliases'`)
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	defer rows.Close()
	used := map[string]bool{}
	for rows.Next() {
		var alias string
		if err := rows.Scan(&alias); err != nil {
			handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}
		used[alias] = true
	}
	if err := rows.Err(); err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	created := []string{}
	failures := []bulkError{}
	for _, item := range body.Aliases {
		alias, target := strings.TrimSpace(item.Alias), strings.TrimSpace(item.Target)
		lower := strings.ToLower(alias)
		switch {
		case strings.HasPrefix(strings.ToLower(target), "combo:"):
			err = fmt.Errorf("target must be a provider model")
		case used[lower]:
			err = fmt.Errorf("model_alias_conflict: alias already exists")
		default:
			err = h.repo.SetModelAlias(alias, target)
		}
		if err != nil {
			failures = append(failures, bulkError{ID: alias, Error: err.Error()})
			continue
		}
		used[lower] = true
		created = append(created, alias)
	}
	handlerutil.WriteJSON(w, http.StatusOK, map[string]any{"created": created, "errors": failures})
}

// HandleBulkDeleteProxyPools removes many proxy pools in one transaction.
// POST /api/proxy-pools/bulk-delete
func (h *AdminHandler) HandleBulkDeleteProxyPools(w http.ResponseWriter, r *http.Request) {
	var body struct {
		IDs []string `json:"ids"`
	}
	if !decodeBulk(w, r, &body, maxBulkItems, func() int { return len(body.IDs) }) {
		return
	}
	deleted, err := h.repo.DeleteProxyPools(body.IDs)
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	handlerutil.WriteJSON(w, http.StatusOK, map[string]any{"deleted": deleted})
}

// HandleBulkTestProxyPools tests several proxy pools at the same time.
// POST /api/proxy-pools/bulk-test
func (h *AdminHandler) HandleBulkTestProxyPools(w http.ResponseWriter, r *http.Request) {
	var body struct {
		IDs []string `json:"ids"`
	}
	if !decodeBulk(w, r, &body, maxBulkProxyTests, func() int { return len(body.IDs) }) {
		return
	}
	pools, err := h.repo.GetProxyPools()
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	byID := make(map[string]*models.ProxyPool, len(pools))
	for _, pool := range pools {
		byID[pool.ID] = pool
	}
	seen := map[string]bool{}
	results := map[string]any{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, id := range body.IDs {
		pool := byID[id]
		if pool == nil || seen[id] {
			continue
		}
		seen[id] = true
		wg.Add(1)
		go func() {
			defer wg.Done()
			// Pools that could not be tested are left out of the results.
			if result, err := h.testProxyPool(r.Context(), pool); err == nil {
				mu.Lock()
				results[id] = result
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	handlerutil.WriteJSON(w, http.StatusOK, map[string]any{"results": results})
}
