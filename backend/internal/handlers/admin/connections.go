package admin

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"zyrouter/backend/internal/db"
	"zyrouter/backend/internal/handlers/chat"
	"zyrouter/backend/internal/handlerutil"
	"zyrouter/backend/internal/labels"
	"zyrouter/backend/internal/models"
	"zyrouter/backend/internal/providers"
)

const maxConnectionPage = 200

// connectionRow is what the dashboard shows for one account. Credentials stay
// on the server.
type connectionRow struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Hint        string `json:"hint"`
	Priority    *int   `json:"priority"`
	IsActive    bool   `json:"isActive"`
	ProxyPoolID string `json:"proxyPoolId,omitempty"`
	// Status is new, healthy, resting, or trial.
	Status      string     `json:"status"`
	LastSuccess *time.Time `json:"lastSuccess,omitempty"`
	RestUntil   *time.Time `json:"restUntil,omitempty"`  // the cooldown that ends last
	RestModels  []string   `json:"restModels,omitempty"` // models that are resting
}

// setHealth adds what the router knows about the account.
func (row *connectionRow) setHealth(data string, health chat.AccountHealth) {
	row.Status = "new"
	if !health.LastSuccess.IsZero() {
		row.Status, row.LastSuccess = "healthy", &health.LastSuccess
	}
	if health.Trial {
		row.Status = "trial"
	}
	for model, until := range db.ActiveModelLocks(data) {
		row.Status = "resting"
		row.RestModels = append(row.RestModels, model)
		if row.RestUntil == nil || until.After(*row.RestUntil) {
			row.RestUntil = &until
		}
	}
	slices.Sort(row.RestModels)
}

func newConnectionRow(c *models.ProviderConnection, base string) connectionRow {
	var data struct {
		APIKey      string `json:"apiKey"`
		BaseURL     string `json:"baseUrl"`
		ProxyPoolID string `json:"proxyPoolId"`
	}
	_ = json.Unmarshal([]byte(c.Data), &data)
	row := connectionRow{ID: c.ID, Name: c.ID, Priority: c.Priority, IsActive: c.IsActive == 1}
	if c.Name != nil && *c.Name != "" {
		row.Name = labels.Account(*c.Name, c.Provider, base)
	}
	if data.ProxyPoolID != "__none__" {
		row.ProxyPoolID = data.ProxyPoolID
	}
	switch {
	case data.APIKey != "":
		row.Hint = maskCredential(data.APIKey)
	case data.BaseURL != "":
		row.Hint = data.BaseURL
	case c.Email != nil && *c.Email != "":
		row.Hint = *c.Email
	default:
		row.Hint = c.AuthType
	}
	return row
}

func maskCredential(key string) string {
	if len(key) <= 14 {
		return "..." + key[max(0, len(key)-2):]
	}
	return key[:7] + "..." + key[len(key)-4:]
}

// connectionSelection names accounts either by ID or as "everything that
// matches this search", so selecting 100,000 accounts is still a small request.
type connectionSelection struct {
	IDs     []string `json:"ids"`
	All     bool     `json:"all"`
	Query   string   `json:"q"`
	Status  string   `json:"status"`
	Exclude []string `json:"exclude"`
}

func (s connectionSelection) filter(provider, base string) (db.ConnectionFilter, bool) {
	if s.All {
		return db.ConnectionFilter{Provider: provider, NameBase: base, Query: s.Query, Status: s.Status, Exclude: s.Exclude}, true
	}
	return db.ConnectionFilter{Provider: provider, IDs: s.IDs}, len(s.IDs) > 0
}

// HandleListConnections returns one page of accounts and the counts the page
// header needs.
// GET /api/providers/{id}/connections?q=&status=&limit=&offset=&models=1
func (h *AdminHandler) HandleListConnections(w http.ResponseWriter, r *http.Request) {
	provider := providers.ResolveAlias(strings.TrimSpace(chi.URLParam(r, "id")))
	query := r.URL.Query()
	limit, _ := strconv.Atoi(query.Get("limit"))
	if limit < 1 || limit > maxConnectionPage {
		limit = 100
	}
	offset, _ := strconv.Atoi(query.Get("offset"))
	base := h.accountNameBase(provider)
	filter := db.ConnectionFilter{Provider: provider, NameBase: base, Query: query.Get("q"), Status: query.Get("status")}
	fail := func(err error) { handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error()) }

	conns, err := h.repo.ListConnections(filter, limit, max(offset, 0))
	if err != nil {
		fail(err)
		return
	}
	items := make([]connectionRow, len(conns))
	for i, c := range conns {
		items[i] = newConnectionRow(c, base)
	}
	out := map[string]any{"items": items}
	health := map[string]chat.AccountHealth{}
	if router, ok := h.chatTester.(*chat.ChatHandler); ok {
		ids := make([]string, len(conns))
		for i, c := range conns {
			ids[i] = c.ID
		}
		health = router.AccountHealth(ids)
		out["pauses"] = router.RoutePauses(provider)
	}
	for i, c := range conns {
		items[i].setHealth(c.Data, health[c.ID])
	}
	for name, f := range map[string]db.ConnectionFilter{
		"matched": filter,
		"total":   {Provider: provider},
		"active":  {Provider: provider, Status: "active"},
	} {
		if out[name], err = h.repo.CountConnections(f); err != nil {
			fail(err)
			return
		}
	}
	if query.Get("models") == "1" {
		defaults, custom, err := h.repo.ConnectionModels(provider)
		if err != nil {
			fail(err)
			return
		}
		out["defaultModels"], out["customModels"] = defaults, custom
	}
	handlerutil.WriteJSON(w, http.StatusOK, out)
}

// HandleRetryPause lets a paused model of a provider take traffic right away.
// POST /api/providers/{id}/pauses/retry
func (h *AdminHandler) HandleRetryPause(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Model string `json:"model"`
	}
	if err := decodeJSON(r, &body); err != nil || body.Model == "" {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "model is required")
		return
	}
	router, ok := h.chatTester.(*chat.ChatHandler)
	if !ok {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, "router is not available")
		return
	}
	if err := router.RetryRoute(providers.ResolveAlias(strings.TrimSpace(chi.URLParam(r, "id"))), body.Model); err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	handlerutil.WriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// HandleEffortRules lists or changes the reasoning efforts that are replaced for
// one provider. An empty "to" removes a rule.
// GET, PUT /api/providers/{id}/effort-rules
func (h *AdminHandler) HandleEffortRules(w http.ResponseWriter, r *http.Request) {
	router, ok := h.chatTester.(*chat.ChatHandler)
	if !ok {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, "router is not available")
		return
	}
	provider := providers.ResolveAlias(strings.TrimSpace(chi.URLParam(r, "id")))
	if r.Method == http.MethodPut {
		var in struct{ Model, From, To string }
		if err := decodeJSON(r, &in); err != nil {
			handlerutil.WriteJSONError(w, http.StatusBadRequest, "invalid request body")
			return
		}
		if err := router.SetEffortRule(provider, strings.TrimSpace(in.Model), in.From, in.To); err != nil {
			handlerutil.WriteJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	handlerutil.WriteJSON(w, http.StatusOK, map[string]any{"rules": router.EffortRules(provider)})
}

// HandleConnectionAction applies one action to the selected accounts in one
// transaction.
// POST /api/providers/{id}/connections/actions
func (h *AdminHandler) HandleConnectionAction(w http.ResponseWriter, r *http.Request) {
	provider := providers.ResolveAlias(strings.TrimSpace(chi.URLParam(r, "id")))
	var body struct {
		connectionSelection
		Action      string `json:"action"`
		ProxyPoolID string `json:"proxyPoolId"`
	}
	if err := decodeJSON(r, &body); err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	filter, ok := body.filter(provider, h.accountNameBase(provider))
	if !ok {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "select at least one account")
		return
	}

	var updated int
	var err error
	switch body.Action {
	case "enable", "disable":
		updated, err = h.repo.SetConnectionsActive(filter, body.Action == "enable")
	case "delete":
		updated, err = h.repo.DeleteConnections(filter)
	case "rename":
		updated, err = h.repo.RenameConnections(filter, h.accountNameBase(provider))
	case "proxy":
		pools := []string{}
		if body.ProxyPoolID != "" {
			pools = append(pools, body.ProxyPoolID)
		}
		updated, err = h.repo.AssignConnectionProxies(filter, pools)
	case "distribute":
		var pools []string
		if pools, err = h.activeProxyPoolIDs(); err == nil {
			if len(pools) == 0 {
				handlerutil.WriteJSONError(w, http.StatusBadRequest, "there is no active proxy")
				return
			}
			updated, err = h.repo.AssignConnectionProxies(filter, pools)
		}
	case "top", "up", "down":
		if len(body.IDs) != 1 {
			handlerutil.WriteJSONError(w, http.StatusBadRequest, "move one account at a time")
			return
		}
		updated = 1
		err = h.repo.MoveConnection(provider, body.IDs[0], body.Action)
	default:
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "unknown action")
		return
	}
	if errors.Is(err, db.ErrConnectionNotFound) {
		handlerutil.WriteJSONError(w, http.StatusNotFound, err.Error())
		return
	}
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	handlerutil.WriteJSON(w, http.StatusOK, map[string]any{"updated": updated})
}

func (h *AdminHandler) activeProxyPoolIDs() ([]string, error) {
	pools, err := h.repo.GetProxyPools()
	if err != nil {
		return nil, err
	}
	ids := []string{}
	for _, p := range pools {
		if p != nil && p.IsActive != 0 {
			ids = append(ids, p.ID)
		}
	}
	return ids, nil
}

// accountNameBase is the part before the number in generated account names.
func (h *AdminHandler) accountNameBase(provider string) string {
	return labels.AccountBase(h.repo, provider)
}

// accountNamer returns a function that yields "<base>-N" for a provider,
// continuing after the highest number in use.
func (h *AdminHandler) accountNamer(provider, base string) func() string {
	if base = labels.Slug(base); base == "" {
		base = h.accountNameBase(provider)
	}
	next := -1
	return func() string {
		if next < 0 {
			next, _ = h.repo.MaxConnectionNameNumber(provider, base)
		}
		next++
		return base + "-" + strconv.Itoa(next)
	}
}
