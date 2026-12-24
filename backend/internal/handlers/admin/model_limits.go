package admin

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"zyrouter/backend/internal/handlers/chat"
	"zyrouter/backend/internal/handlerutil"
	"zyrouter/backend/internal/modellimits"
	"zyrouter/backend/internal/models"
	"zyrouter/backend/internal/providers"
)

// fetchUpstreamModelList requests the model list of a provider.
func (h *AdminHandler) fetchUpstreamModelList(ctx context.Context, conn *models.ProviderConnection, canonical, baseURL, apiKey string) ([]map[string]any, int, bool) {
	client := http.DefaultClient
	modelsURL := strings.TrimRight(baseURL, "/") + "/models"
	var staticHeaders map[string]string
	if canonical == "zcode-pass" {
		var err error
		if client, modelsURL, staticHeaders, err = h.zcodePassInventoryRoute(conn, baseURL); err != nil {
			return nil, 0, false
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, modelsURL, nil)
	if err != nil {
		return nil, 0, false
	}
	for key, value := range staticHeaders {
		req.Header.Set(key, value)
	}
	if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, 0, false
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, resp.StatusCode, false
	}
	var body struct {
		Data   []map[string]any `json:"data"`
		Models []map[string]any `json:"models"`
	}
	if json.NewDecoder(resp.Body).Decode(&body) != nil {
		return nil, resp.StatusCode, false
	}
	if len(body.Data) == 0 {
		body.Data = body.Models
	}
	return body.Data, resp.StatusCode, true
}

// RunModelLimitRefresh keeps context sizes current until ctx ends. It reads the
// public catalogs and the model lists of custom API-key providers once a day.
// The saved model inventory is never touched. MODEL_CATALOG=off disables it.
func (h *AdminHandler) RunModelLimitRefresh(ctx context.Context) {
	if strings.EqualFold(os.Getenv("MODEL_CATALOG"), "off") {
		return
	}
	wait := 5 * time.Second // let startup finish first
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		wait = modellimits.CatalogMaxAge
		if err := h.limits.RefreshCatalog(ctx); err != nil {
			log.Printf("[models] could not refresh the public model catalog: %v", err)
			wait = time.Hour
		}
		h.refreshProviderLimits(ctx)
	}
}

func (h *AdminHandler) refreshProviderLimits(ctx context.Context) {
	nodes, err := h.repo.GetProviderNodes()
	if err != nil {
		log.Printf("[models] could not list providers: %v", err)
		return
	}
	for _, node := range nodes {
		conns, err := h.repo.GetProviderConnections(node.ID, true)
		if err != nil || len(conns) == 0 || !providers.IsProviderEnabled(strings.ToLower(node.ID)) {
			continue
		}
		var data, nodeData struct {
			APIKey  string `json:"apiKey"`
			BaseURL string `json:"baseUrl"`
		}
		_ = json.Unmarshal([]byte(conns[0].Data), &data)
		_ = json.Unmarshal([]byte(node.Data), &nodeData)
		if data.BaseURL == "" {
			data.BaseURL = nodeData.BaseURL
		}
		if data.BaseURL == "" {
			continue
		}
		if list, _, ok := h.fetchUpstreamModelList(ctx, conns[0], strings.ToLower(node.ID), data.BaseURL, data.APIKey); ok && len(list) > 0 {
			if err := h.limits.SaveProviderList(node.ID, list); err != nil {
				log.Printf("[models] could not save context sizes of %s: %v", node.ID, err)
			}
		}
	}
}

// aliasLimits returns the published limits of the enabled aliases.
func (h *AdminHandler) aliasLimits(records []*models.ModelAlias) map[string]modellimits.Limit {
	out := map[string]modellimits.Limit{}
	router, ok := h.chatTester.(*chat.ChatHandler)
	if !ok {
		return out
	}
	for _, record := range records {
		if record.IsActive != 1 {
			continue
		}
		if limit := router.AliasLimit(record.Alias); limit.Context > 0 {
			out[record.Alias] = limit
		}
	}
	return out
}

// HandleSetModelContext sets the context size of one upstream model. Zero
// returns it to automatic detection.
func (h *AdminHandler) HandleSetModelContext(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Model   string `json:"model"`
		Context int    `json:"context"`
	}
	if err := decodeJSON(r, &body); err != nil || strings.TrimSpace(body.Model) == "" {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "model and context are required")
		return
	}
	if body.Context < 0 || body.Context > modellimits.MaxContext {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "context must be between 0 and 100000000 tokens")
		return
	}
	provider := chi.URLParam(r, "id")
	if err := h.limits.SetManual(provider, strings.TrimSpace(body.Model), body.Context); err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, "failed to save the context size")
		return
	}
	handlerutil.WriteJSON(w, http.StatusOK, map[string]any{"limit": h.limits.Resolve(provider, strings.TrimSpace(body.Model))})
}
