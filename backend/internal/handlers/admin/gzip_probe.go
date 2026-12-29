package admin

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"zyrouter/backend/internal/handlerutil"
	"zyrouter/backend/internal/proxy"
)

// HandleTestProviderGzip handles POST /api/providers/{id}/test-gzip. It sends a
// short live request with a gzip body, then a normal one if that fails.
func (h *AdminHandler) HandleTestProviderGzip(w http.ResponseWriter, r *http.Request) {
	var reqBody struct {
		Model string `json:"model"`
	}
	if err := decodeJSON(r, &reqBody); err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	model := strings.TrimSpace(reqBody.Model)
	if model == "" {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "model is required")
		return
	}
	ctx, probe := proxy.WithGzipProbe(r.Context())
	res, err := h.testProviderModel(ctx, chi.URLParam(r, "id"), model, "ping")
	if err != nil || res == nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, "gzip test failed to run")
		return
	}
	result, message := gzipVerdict(probe, res)
	handlerutil.WriteJSON(w, http.StatusOK, map[string]any{
		"result": result, "message": message, "model": model, "gzipStatus": probe.Status,
	})
}

func gzipVerdict(probe *proxy.GzipProbe, res *ProviderTestResult) (result, message string) {
	switch {
	case res.Status != "ok":
		return "unknown", "The request also failed without gzip: " + res.Message
	case !probe.Sent:
		return "unknown", "This provider's requests cannot be sent with gzip."
	case probe.Status == http.StatusOK:
		return "supported", "This provider accepts gzip."
	case probe.Status == 0:
		return "unknown", "The connection dropped during the gzip request. Try again."
	case probe.Status == http.StatusTooManyRequests:
		return "unknown", "The provider's rate limit stopped the gzip request. Try again later."
	default:
		return "unsupported", fmt.Sprintf("This provider refuses gzip (HTTP %d), but works without it.", probe.Status)
	}
}
