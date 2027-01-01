// Package bansos serves the public giveaway pages. Every link shares the same
// embedded HTML, CSS, and JavaScript; only a small JSON payload differs.
package bansos

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	stats "zyrouter/backend/internal/bansos"
	"zyrouter/backend/internal/db"
	"zyrouter/backend/internal/handlerutil"
	"zyrouter/backend/internal/log"
	"zyrouter/backend/internal/models"
)

//go:embed page
var pageFiles embed.FS

const (
	payloadTTL = 2 * time.Second
	modelsTTL  = 15 * time.Second
	csp        = "default-src 'none'; script-src 'self'; style-src 'self' https://fonts.googleapis.com; " +
		"font-src https://fonts.gstatic.com; connect-src 'self'; img-src 'self' data:; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"
)

var validID = regexp.MustCompile(`^[2-9a-z]{10}$`)

// Model is one entry of the public model list.
type Model struct {
	ID      string `json:"id"`
	Context int    `json:"context,omitempty"`
}

// ListModels returns the models a key can really use.
type ListModels func(key *models.APIKey) ([]Model, error)

// body is a response stored once in both encodings.
type body struct {
	contentType, etag string
	plain, zipped     []byte
}

func newBody(contentType string, plain []byte) *body {
	sum := sha256.Sum256(plain)
	var buf bytes.Buffer
	zw, _ := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	_, _ = zw.Write(plain)
	_ = zw.Close()
	return &body{contentType: contentType, etag: hex.EncodeToString(sum[:6]), plain: plain, zipped: buf.Bytes()}
}

func (b *body) write(w http.ResponseWriter, r *http.Request, status int, cache string) {
	h := w.Header()
	h.Set("Content-Type", b.contentType)
	h.Set("Cache-Control", cache)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Robots-Tag", "noindex")
	h.Set("Referrer-Policy", "no-referrer")
	h.Add("Vary", "Accept-Encoding")
	etag := `W/"` + b.etag + `"`
	h.Set("ETag", etag)
	if status == http.StatusOK && r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	out := b.plain
	if strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") && len(b.zipped) < len(b.plain) {
		h.Set("Content-Encoding", "gzip")
		out = b.zipped
	}
	w.WriteHeader(status)
	_, _ = w.Write(out)
}

type entry struct {
	mu         sync.Mutex
	at         time.Time
	data, live *body
	models     []Model
	modelsAt   time.Time
	modelsType string

	statsMu sync.Mutex
	stats   *body
	statsAt time.Time
}

// Handler serves all bansos pages.
type Handler struct {
	repo   *db.Repo
	stats  *stats.Stats
	models ListModels
	page   *body
	assets map[string]*body

	mu      sync.Mutex
	entries map[string]*entry
}

func NewHandler(repo *db.Repo, counts *stats.Stats, list ListModels) *Handler {
	h := &Handler{repo: repo, stats: counts, models: list, assets: map[string]*body{}, entries: map[string]*entry{}}
	html := string(mustRead("index.html"))
	for placeholder, file := range map[string]struct{ name, contentType string }{
		"{{css}}":   {"page.css", "text/css; charset=utf-8"},
		"{{js}}":    {"page.js", "text/javascript; charset=utf-8"},
		"{{icon}}":  {"icon.png", "image/png"},
		"{{touch}}": {"touch.png", "image/png"},
		"{{gsap}}":  {"gsap.min.js", "text/javascript; charset=utf-8"},
	} {
		asset := newBody(file.contentType, mustRead(file.name))
		name := asset.etag + "-" + file.name
		h.assets[name] = asset
		html = strings.ReplaceAll(html, placeholder, name)
	}
	h.page = newBody("text/html; charset=utf-8", []byte(html))
	return h
}

func mustRead(name string) []byte {
	raw, err := pageFiles.ReadFile("page/" + name)
	if err != nil {
		panic(err)
	}
	return raw
}

// Mount adds the public routes. They need no login or key.
func (h *Handler) Mount(r chi.Router) {
	r.Get("/bansos/_/{file}", h.asset)
	r.Get("/bansos/{id}", h.html)
	r.Get("/bansos/{id}/data", h.payload(func(e *entry) *body { return e.data }))
	r.Get("/bansos/{id}/live", h.payload(func(e *entry) *body { return e.live }))
	r.Get("/bansos/{id}/stats", h.statsPayload)
}

func (h *Handler) asset(w http.ResponseWriter, r *http.Request) {
	asset := h.assets[chi.URLParam(r, "file")]
	if asset == nil {
		http.NotFound(w, r)
		return
	}
	asset.write(w, r, http.StatusOK, "public, max-age=31536000, immutable")
}

func (h *Handler) html(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Security-Policy", csp)
	w.Header().Set("X-Frame-Options", "DENY")
	status := http.StatusOK
	if _, _, err := h.load(chi.URLParam(r, "id")); errors.Is(err, db.ErrBansosNotFound) {
		status = http.StatusNotFound
	}
	h.page.write(w, r, status, "no-cache")
}

func (h *Handler) payload(pick func(*entry) *body) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		data, live, err := h.load(chi.URLParam(r, "id"))
		if err != nil {
			writeError(w, err)
			return
		}
		pick(&entry{data: data, live: live}).write(w, r, http.StatusOK, "no-store")
	}
}

func writeError(w http.ResponseWriter, err error) {
	w.Header().Set("Cache-Control", "no-store")
	if errors.Is(err, db.ErrBansosNotFound) {
		handlerutil.WriteJSONError(w, http.StatusNotFound, "bansos not found")
		return
	}
	log.Error("bansos", "page data failed", "error", err)
	handlerutil.WriteJSONError(w, http.StatusServiceUnavailable, "bansos is temporarily unavailable")
}

// load returns the payloads of one bansos, reading the database at most once
// per payloadTTL however many people have the page open.
func (h *Handler) load(id string) (data, live *body, err error) {
	if !validID.MatchString(id) {
		return nil, nil, db.ErrBansosNotFound
	}
	h.mu.Lock()
	e := h.entries[id]
	h.mu.Unlock()
	if e == nil {
		// Unknown IDs never enter the map, so guessing links cannot grow it.
		if _, err := h.repo.GetBansos(id, time.Now()); err != nil {
			return nil, nil, err
		}
		h.mu.Lock()
		if e = h.entries[id]; e == nil {
			e = &entry{}
			h.entries[id] = e
		}
		h.mu.Unlock()
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.data != nil && time.Since(e.at) < payloadTTL {
		return e.data, e.live, nil
	}
	if err := h.refresh(id, e, time.Now()); err != nil {
		if errors.Is(err, db.ErrBansosNotFound) {
			h.mu.Lock()
			delete(h.entries, id)
			h.mu.Unlock()
		}
		return nil, nil, err
	}
	return e.data, e.live, nil
}

type recentUse struct {
	Model   string `json:"m"`
	Tokens  int64  `json:"t"`
	Seconds int64  `json:"s"`
}

type livePayload struct {
	Rev       string      `json:"rev"`
	Now       string      `json:"now"`
	Used      int64       `json:"used"`
	Requests  int64       `json:"requests"`
	PerMinute int64       `json:"perMinute"`
	HourAgo   *int64      `json:"hourAgo,omitempty"`
	Recent    []recentUse `json:"recent"`
}

type infoPayload struct {
	Title     string       `json:"title"`
	Message   string       `json:"message"`
	Status    string       `json:"status"`
	Budget    int64        `json:"budget"`
	ExpiresAt string       `json:"expiresAt"`
	Key       string       `json:"key,omitempty"`
	BaseURL   string       `json:"baseUrl,omitempty"`
	Models    []Model      `json:"models,omitempty"`
	Live      *livePayload `json:"live,omitempty"`
}

func (h *Handler) refresh(id string, e *entry, now time.Time) error {
	b, err := h.repo.GetBansos(id, now)
	if err != nil {
		return err
	}
	info := infoPayload{Title: b.Title, Message: b.Message, Status: b.Status, Budget: b.TokenBudget, ExpiresAt: b.ExpiresAt}
	live := livePayload{Now: now.UTC().Format("2006-01-02T15:04:05.000Z"), Used: b.TokensUsed, Requests: b.RequestCount, Recent: []recentUse{}}
	if b.Status == db.BansosActive {
		secret, key, err := h.repo.RevealApiKeySecret(b.APIKeyID)
		if err != nil {
			return err
		}
		if e.modelsAt.IsZero() || e.modelsType != b.AccountTypeID || now.Sub(e.modelsAt) >= modelsTTL {
			list, err := h.models(key)
			if err != nil {
				return err
			}
			e.models, e.modelsAt, e.modelsType = list, now, b.AccountTypeID
		}
		info.Key, info.BaseURL, info.Models = secret, b.PublicBaseURL, e.models

		created, _ := time.Parse(time.RFC3339, b.CreatedAt)
		activity := stats.Read(b.APIKeyID, created, now)
		live.PerMinute = activity.TokensPerMinute
		if activity.HasLastHour {
			before := max(0, b.TokensUsed-activity.LastHour)
			live.HourAgo = &before
		}
		for _, use := range activity.Recent {
			live.Recent = append(live.Recent, recentUse{use.Model, use.Tokens, max(0, int64(now.Sub(use.At).Seconds()))})
		}
	}
	// rev changes only when something other than the running figures changes.
	fixed, err := json.Marshal(info)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(fixed)
	live.Rev = hex.EncodeToString(sum[:4])
	info.Live = &live
	rawInfo, err := json.Marshal(info)
	if err != nil {
		return err
	}
	rawLive, err := json.Marshal(live)
	if err != nil {
		return err
	}
	const jsonType = "application/json; charset=utf-8"
	e.data, e.live, e.at = newBody(jsonType, rawInfo), newBody(jsonType, rawLive), now
	return nil
}
