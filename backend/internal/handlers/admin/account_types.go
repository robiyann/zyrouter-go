package admin

import (
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"zyrouter/backend/internal/handlerutil"
	"zyrouter/backend/internal/models"
)

func (h *AdminHandler) HandleGetAccountTypes(w http.ResponseWriter, r *http.Request) {
	items, err := h.repo.ListAccountTypes(false)
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	handlerutil.WriteJSON(w, http.StatusOK, map[string]any{"accountTypes": items})
}

func (h *AdminHandler) HandleUpsertAccountType(w http.ResponseWriter, r *http.Request) {
	var body struct {
		models.AccountType
		IsActive *int `json:"isActive"`
	}
	if err := decodeJSON(r, &body); err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	item := body.AccountType
	item.ID = strings.TrimSpace(item.ID)
	if item.ID == "" {
		item.ID = strings.TrimSpace(chi.URLParam(r, "id"))
	}
	if body.IsActive != nil {
		item.IsActive = *body.IsActive
	} else if r.Method == http.MethodPost {
		item.IsActive = 1
	} else {
		// Preserve existing active state on PUT when omitted.
		if existing, err := h.repo.GetAccountType(item.ID); err == nil && existing != nil {
			item.IsActive = existing.IsActive
		} else {
			item.IsActive = 1
		}
	}
	item.Name = strings.TrimSpace(item.Name)
	if item.ID == "" || item.Name == "" {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "id and name are required")
		return
	}
	if item.QuotaMode == "" {
		item.QuotaMode = "unlimited"
	}
	if err := h.repo.UpsertAccountType(&item); err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	itemPtr, _ := h.repo.GetAccountType(item.ID)
	handlerutil.WriteJSON(w, http.StatusOK, itemPtr)
}

func (h *AdminHandler) HandleDeleteAccountType(w http.ResponseWriter, r *http.Request) {
	if err := h.repo.DeleteAccountType(chi.URLParam(r, "id")); err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	handlerutil.WriteJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

func (h *AdminHandler) HandleGetAccountTypeModels(w http.ResponseWriter, r *http.Request) {
	aliases, err := h.repo.GetAccountTypeModels(chi.URLParam(r, "id"))
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	handlerutil.WriteJSON(w, http.StatusOK, map[string]any{"aliases": aliases})
}

func (h *AdminHandler) HandleSetAccountTypeModels(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Aliases []string `json:"aliases"`
	}
	if err := decodeJSON(r, &body); err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	aliases, err := h.repo.GetModelAliases()
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	for _, alias := range body.Aliases {
		if _, ok := aliases[alias]; !ok {
			handlerutil.WriteJSONError(w, http.StatusBadRequest, "unknown model alias: "+alias)
			return
		}
	}
	if err := h.repo.SetAccountTypeModels(chi.URLParam(r, "id"), body.Aliases); err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	handlerutil.WriteJSON(w, http.StatusOK, map[string]any{"aliases": body.Aliases})
}
