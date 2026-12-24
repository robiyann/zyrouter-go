package admin

import (
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"zyrouter/backend/internal/authlog"
	"zyrouter/backend/internal/bansos"
	"zyrouter/backend/internal/db"
	"zyrouter/backend/internal/handlerutil"
	"zyrouter/backend/internal/middleware"
)

func writeBansosError(w http.ResponseWriter, err error) {
	if errors.Is(err, db.ErrBansosNotFound) {
		handlerutil.WriteJSONError(w, http.StatusNotFound, err.Error())
		return
	}
	handlerutil.WriteJSONError(w, http.StatusBadRequest, err.Error())
}

func (h *AdminHandler) HandleListBansos(w http.ResponseWriter, r *http.Request) {
	items, err := h.repo.ListBansos(time.Now())
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	handlerutil.WriteJSON(w, http.StatusOK, map[string]any{"bansos": items})
}

func (h *AdminHandler) HandleCreateBansos(w http.ResponseWriter, r *http.Request) {
	var in db.BansosInput
	if err := decodeJSON(r, &in); err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	secret, err := GenerateRandomKey()
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, "failed to generate api key")
		return
	}
	item, err := h.repo.CreateBansos(in, secret, time.Now())
	if err != nil {
		writeBansosError(w, err)
		return
	}
	recordBansosEvent(r, "bansos_created", item)
	handlerutil.WriteJSON(w, http.StatusCreated, item)
}

func (h *AdminHandler) HandleUpdateBansos(w http.ResponseWriter, r *http.Request) {
	var in db.BansosInput
	if err := decodeJSON(r, &in); err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	item, err := h.repo.UpdateBansos(chi.URLParam(r, "id"), in, time.Now())
	if err != nil {
		writeBansosError(w, err)
		return
	}
	handlerutil.WriteJSON(w, http.StatusOK, item)
}

func (h *AdminHandler) HandleDeleteBansos(w http.ResponseWriter, r *http.Request) {
	item, err := h.repo.GetBansos(chi.URLParam(r, "id"), time.Now())
	if err != nil {
		writeBansosError(w, err)
		return
	}
	if err := h.repo.DeleteBansos(item.ID); err != nil {
		writeBansosError(w, err)
		return
	}
	bansos.Forget(item.APIKeyID)
	recordBansosEvent(r, "bansos_deleted", item)
	handlerutil.WriteJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

// HandleRotateBansosKey replaces the public key. The page shows the new one.
func (h *AdminHandler) HandleRotateBansosKey(w http.ResponseWriter, r *http.Request) {
	item, err := h.repo.GetBansos(chi.URLParam(r, "id"), time.Now())
	if err != nil {
		writeBansosError(w, err)
		return
	}
	secret, err := GenerateRandomKey()
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, "failed to generate api key")
		return
	}
	if _, err := h.repo.RotateApiKey(item.APIKeyID, secret); err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, "failed to rotate the bansos key")
		return
	}
	recordBansosEvent(r, "bansos_key_rotated", item)
	handlerutil.WriteJSON(w, http.StatusOK, item)
}

func recordBansosEvent(r *http.Request, event string, item *db.Bansos) {
	authlog.Record(db.AuthLogEntry{
		Event: event, IP: middleware.RequestClientIP(r), Method: r.Method, Path: r.URL.Path,
		Status: http.StatusOK, RequestID: middleware.GetRequestID(r), UserAgent: r.UserAgent(),
		Referer: r.Referer(), Detail: fmt.Sprintf("bansosId=%s keyId=%s", item.ID, item.APIKeyID),
	})
}

// rejectBansosKey stops key routes from changing a key that belongs to a
// bansos, because the page and its key must change together.
func (h *AdminHandler) rejectBansosKey(w http.ResponseWriter, id string) bool {
	key, err := h.repo.GetApiKeyByID(id)
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, "failed to read API key")
		return true
	}
	if key != nil && key.BansosID != "" {
		handlerutil.WriteJSONError(w, http.StatusConflict, "this key belongs to a bansos; change it on the Bansos page")
		return true
	}
	return false
}
