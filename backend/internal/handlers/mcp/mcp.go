// Package mcp lets an agent administer the router through the Model Context
// Protocol. The agent always connects to us: nothing is pushed, no connection
// stays open, and answers are small because they leave the server as traffic.
package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	"zyrouter/backend/internal/authlog"
	"zyrouter/backend/internal/db"
	"zyrouter/backend/internal/handlers/chat"
	"zyrouter/backend/internal/handlerutil"
	"zyrouter/backend/internal/log"
	"zyrouter/backend/internal/middleware"
)

const (
	maxRequest    = 2 << 20
	callsPerMin   = 120
	newestVersion = "2025-06-18"
)

var keyFormat = regexp.MustCompile(`^zymcp_[0-9a-f]{64}$`)

var versions = map[string]bool{"2025-03-26": true, newestVersion: true}

// Router is the part of the chat handler that knows which models are paused.
type Router interface {
	RoutePauses(provider string) []chat.RoutePause
}

type Handler struct {
	repo   *db.Repo
	router Router
	root   chi.Router // admin requests of the agent run through the normal routes

	guard guard

	mu     sync.Mutex
	minute int64
	calls  map[string]int
}

func NewHandler(repo *db.Repo, router Router, root chi.Router) *Handler {
	return &Handler{repo: repo, router: router, root: root, guard: guard{failures: map[string]*failure{}}, calls: map[string]int{}}
}

func (h *Handler) Mount(r chi.Router) {
	r.Post("/mcp", h.serve)
	// A client may ask for an open event stream or end a session. We have neither.
	none := func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Allow", "POST")
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
	r.Get("/mcp", none)
	r.Delete("/mcp", none)
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcReply struct {
	Version string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

func (h *Handler) serve(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	// Browsers send Origin. Agents do not, and no web page may use this.
	if r.Header.Get("Origin") != "" {
		handlerutil.WriteJSONError(w, http.StatusForbidden, "browser requests are not allowed")
		return
	}
	ip := middleware.RequestClientIP(r)
	if wait := h.guard.blocked(ip, time.Now()); wait > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
		handlerutil.WriteJSONError(w, http.StatusTooManyRequests, "too many wrong MCP keys from this address")
		return
	}
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	var key *db.McpKey
	if ok && keyFormat.MatchString(token) {
		var err error
		if key, err = h.repo.FindMcpKey(token); err != nil {
			log.Error("mcp", "key lookup failed", "error", err)
			handlerutil.WriteJSONError(w, http.StatusInternalServerError, "key lookup failed")
			return
		}
	}
	if key == nil {
		if worthLogging, blocks := h.guard.fail(ip, time.Now()); blocks {
			h.audit(r, "mcp_blocked", http.StatusTooManyRequests, fmt.Sprintf("%d wrong MCP keys, blocked for %d minutes", failureLimit, int(failureWindow.Minutes())))
		} else if worthLogging {
			h.audit(r, "mcp_denied", http.StatusUnauthorized, "unknown MCP key")
		}
		w.Header().Set("WWW-Authenticate", "Bearer")
		handlerutil.WriteJSONError(w, http.StatusUnauthorized, "a valid MCP key is required")
		return
	}
	if !h.allow(key.ID, time.Now()) {
		w.Header().Set("Retry-After", "60")
		handlerutil.WriteJSONError(w, http.StatusTooManyRequests, "too many MCP calls, try again in a minute")
		return
	}
	var req struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxRequest))
	if err != nil || json.Unmarshal(raw, &req) != nil || req.Method == "" {
		handlerutil.WriteJSON(w, http.StatusBadRequest, rpcReply{Version: "2.0", ID: json.RawMessage("null"), Error: &rpcError{-32700, "send one JSON-RPC request"}})
		return
	}
	if len(req.ID) == 0 {
		w.WriteHeader(http.StatusAccepted) // a notification gets no answer
		return
	}
	reply := rpcReply{Version: "2.0", ID: req.ID}
	switch req.Method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(req.Params, &p)
		if !versions[p.ProtocolVersion] {
			p.ProtocolVersion = newestVersion
		}
		reply.Result = map[string]any{
			"protocolVersion": p.ProtocolVersion, "capabilities": map[string]any{"tools": map[string]any{}},
			"serverInfo": map[string]string{"name": "zyrouter", "version": "1"}, "instructions": instructions,
		}
	case "ping":
		reply.Result = map[string]any{}
	case "tools/list":
		reply.Result = map[string]any{"tools": toolList}
	case "tools/call":
		var p struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		_ = json.Unmarshal(req.Params, &p)
		run := h.tool(p.Name)
		if run == nil {
			reply.Error = &rpcError{-32602, fmt.Sprintf("unknown tool %q", p.Name)}
			break
		}
		if len(p.Arguments) == 0 || string(p.Arguments) == "null" {
			p.Arguments = json.RawMessage("{}")
		}
		text, err := run(call{r: r, key: key, args: p.Arguments})
		result := map[string]any{"content": []map[string]string{{"type": "text", "text": text}}}
		if err != nil {
			result = map[string]any{"content": []map[string]string{{"type": "text", "text": err.Error()}}, "isError": true}
		}
		reply.Result = result
	default:
		reply.Error = &rpcError{-32601, "unknown method " + req.Method}
	}
	handlerutil.WriteJSON(w, http.StatusOK, reply)
}

// allow counts calls, so a runaway agent cannot eat the bandwidth.
func (h *Handler) allow(id string, now time.Time) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if minute := now.Unix() / 60; minute != h.minute {
		h.minute, h.calls = minute, map[string]int{}
	}
	h.calls[id]++
	return h.calls[id] <= callsPerMin
}

func (h *Handler) audit(r *http.Request, event string, status int, detail string) {
	authlog.Record(db.AuthLogEntry{Event: event, IP: middleware.RequestClientIP(r), Method: r.Method, Path: r.URL.Path, Status: status,
		RequestID: middleware.GetRequestID(r), UserAgent: r.UserAgent(), Detail: detail})
}

// capture keeps the answer of an internal request in memory, up to a limit.
type capture struct {
	header http.Header
	status int
	body   bytes.Buffer
	total  int
}

const captureMax = 8 << 20

func (c *capture) Header() http.Header { return c.header }
func (c *capture) WriteHeader(status int) {
	if c.status == 0 {
		c.status = status
	}
}
func (c *capture) Write(b []byte) (int, error) {
	c.WriteHeader(http.StatusOK)
	c.total += len(b)
	if c.total > captureMax {
		return 0, fmt.Errorf("the answer is larger than %d MB", captureMax>>20)
	}
	return c.body.Write(b)
}

// admin runs a request as the administrator, through the same routes and checks
// as the dashboard.
func (h *Handler) admin(c call, method, target string, body []byte) (*capture, error) {
	ctx, cancel := context.WithTimeout(c.r.Context(), 110*time.Second)
	defer cancel()
	// A fresh route context: the router would otherwise continue the /mcp one.
	ctx = context.WithValue(ctx, chi.RouteCtxKey, nil)
	ctx = middleware.WithAdministrator(ctx, "MCP: "+c.key.Name)
	req, err := http.NewRequestWithContext(ctx, method, target, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.RequestURI = target
	req.RemoteAddr = net.JoinHostPort(middleware.RequestClientIP(c.r), "0")
	req.Host = c.r.Host
	req.Header.Set("User-Agent", "zyrouter-mcp")
	if len(body) > 0 {
		req.Header.Set("Content-Type", "application/json")
	}
	out := &capture{header: http.Header{}}
	h.root.ServeHTTP(out, req)
	return out, nil
}
