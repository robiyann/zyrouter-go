package admin

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"

	"zyrouter/backend/internal/authlog"
	"zyrouter/backend/internal/db"
	"zyrouter/backend/internal/handlerutil"
	"zyrouter/backend/internal/middleware"
)

func (h *AdminHandler) HandleListMcpKeys(w http.ResponseWriter, r *http.Request) {
	keys, err := h.repo.ListMcpKeys()
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	handlerutil.WriteJSON(w, http.StatusOK, map[string]any{"keys": keys})
}

// HandleCreateMcpKey answers with the secret, which is shown only this once.
func (h *AdminHandler) HandleCreateMcpKey(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name string `json:"name"`
	}
	if err := decodeJSON(r, &in); err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, "failed to create a key")
		return
	}
	secret := "zymcp_" + hex.EncodeToString(raw)
	key, err := h.repo.CreateMcpKey(in.Name, secret)
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	recordMcpEvent(r, "mcp_key_created", key.Name)
	handlerutil.WriteJSON(w, http.StatusCreated, map[string]any{"key": key, "secret": secret})
}

func (h *AdminHandler) HandleDeleteMcpKey(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	err := h.repo.DeleteMcpKey(id)
	if errors.Is(err, db.ErrMcpKeyNotFound) {
		handlerutil.WriteJSONError(w, http.StatusNotFound, err.Error())
		return
	}
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	recordMcpEvent(r, "mcp_key_revoked", id)
	handlerutil.WriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func recordMcpEvent(r *http.Request, event, detail string) {
	authlog.Record(db.AuthLogEntry{Event: event, IP: middleware.RequestClientIP(r), Method: r.Method, Path: r.URL.Path,
		Status: http.StatusOK, RequestID: middleware.GetRequestID(r), UserAgent: r.UserAgent(), Detail: detail})
}
