package admin

import (
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"zyrouter/backend/internal/authlog"
	"zyrouter/backend/internal/bansos"
	"zyrouter/backend/internal/db"
	"zyrouter/backend/internal/handlerutil"
	"zyrouter/backend/internal/log"
	"zyrouter/backend/internal/middleware"
)

const (
	bansosVisitorsShown = 500
)

// SetBansosLimiter connects the limiter that enforces bans and loads them.
func (h *AdminHandler) SetBansosLimiter(l *middleware.BansosLimiter) error {
	h.bansosLimiter = l
	l.OnAutoBan(h.saveAutoBan)
	_, err := h.applyBans(time.Now())
	return err
}

// saveAutoBan keeps a ban of the limiter across restarts.
func (h *AdminHandler) saveAutoBan(b middleware.AutoBan) {
	h.bansMu.Lock()
	defer h.bansMu.Unlock()
	now := time.Now()
	ban := db.BansosBan{IP: b.IP, CreatedAt: now.UTC().Format(time.RFC3339),
		Reason: fmt.Sprintf("Auto ban: only %d of the last 100 requests kept to the limits", b.Kept)}
	if !b.Until.IsZero() {
		ban.ExpiresAt = b.Until.UTC().Format(time.RFC3339)
	}
	err := h.repo.SetBansosBan(ban)
	if err == nil {
		_, err = h.applyBans(now)
	}
	if err != nil {
		log.Error("bansos", "could not save an automatic ban", "error", err)
		return
	}
	authlog.Record(db.AuthLogEntry{Event: "bansos_ip_auto_banned", IP: b.IP, Status: http.StatusForbidden, Detail: b.BansosID + ": " + ban.Reason})
}

func (h *AdminHandler) applyBans(now time.Time) ([]db.BansosBan, error) {
	bans, err := h.repo.ListBansosBans(now)
	if err != nil {
		return nil, err
	}
	until := make(map[string]time.Time, len(bans))
	for _, b := range bans {
		until[b.IP] = b.Until()
	}
	if h.bansosLimiter != nil {
		h.bansosLimiter.SetBans(until)
	}
	return bans, nil
}

type bansosVisitor struct {
	IP       string `json:"ip"`
	Requests int64  `json:"requests"` // answered
	Failed   int64  `json:"failed"`   // no account could answer
	Attempts int64  `json:"attempts"` // upstream calls made for the failed ones
	Tokens   int64  `json:"tokens"`
	Refused  int    `json:"refused"`
	// Why requests were refused: fast, parallel, blocked, or banned.
	RefusedWhy map[middleware.Reason]int `json:"refusedWhy,omitempty"`
	LastAt     time.Time                 `json:"lastAt"`
	Self       bool                      `json:"self,omitempty"` // the address of whoever asks
}

// HandleBansosVisitors lists the busiest addresses of the last 24 hours and all
// bans.
func (h *AdminHandler) HandleBansosVisitors(w http.ResponseWriter, r *http.Request) {
	now := time.Now()
	bans, err := h.repo.ListBansosBans(now)
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	uses, err := h.repo.BansosUseByIP(now.Add(-24 * time.Hour))
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	failures, err := h.repo.BansosFailuresByIP(now.Add(-24 * time.Hour))
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	self, byIP := middleware.VisitorIP(r), map[string]*bansosVisitor{}
	get := func(address string, at time.Time) *bansosVisitor {
		ip := bansos.PublicIP(address)
		if ip == "" {
			return nil
		}
		v := byIP[ip]
		if v == nil {
			v = &bansosVisitor{IP: ip, Self: ip == self}
			byIP[ip] = v
		}
		if at.After(v.LastAt) {
			v.LastAt = at
		}
		return v
	}
	for _, u := range uses {
		if v := get(u.IP, u.LastAt); v != nil {
			v.Requests += u.Requests
			v.Tokens += u.Tokens
		}
	}
	for _, f := range failures {
		if v := get(f.IP, f.LastAt); v != nil {
			v.Failed += f.Requests
			v.Attempts += f.Attempts
		}
	}
	out := map[string]any{"bans": bans}
	if h.bansosLimiter != nil {
		refused, since := h.bansosLimiter.Refused()
		out["refusedSince"] = since.UTC()
		for ip, n := range refused {
			if v := get(ip, n.LastAt); v != nil {
				v.Refused, v.RefusedWhy = n.Count, n.Why
			}
		}
	}
	list := make([]*bansosVisitor, 0, len(byIP))
	for _, v := range byIP {
		list = append(list, v)
	}
	sort.Slice(list, func(i, j int) bool {
		a, b := list[i].Requests+list[i].Failed+int64(list[i].Refused), list[j].Requests+list[j].Failed+int64(list[j].Refused)
		return a > b || a == b && list[i].IP < list[j].IP
	})
	out["total"] = len(list)
	out["visitors"] = list[:min(len(list), bansosVisitorsShown)]
	handlerutil.WriteJSON(w, http.StatusOK, out)
}

func (h *AdminHandler) HandleBanBansosIP(w http.ResponseWriter, r *http.Request) {
	var in struct {
		IP     string `json:"ip"`
		Hours  int    `json:"hours"` // 0 means until someone lifts it
		Reason string `json:"reason"`
	}
	if err := decodeJSON(r, &in); err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	ip := bansos.PublicIP(strings.TrimSpace(in.IP))
	switch {
	case ip == "":
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "write a public IP address, such as 203.0.113.7")
		return
	case in.Hours < 0 || in.Hours > db.MaxBanHours:
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "hours must be between 0 and 8760")
		return
	case len(in.Reason) > 200:
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "the reason is too long")
		return
	}
	now := time.Now().UTC()
	ban := db.BansosBan{IP: ip, Reason: strings.TrimSpace(in.Reason), CreatedAt: now.Format(time.RFC3339)}
	if in.Hours > 0 {
		ban.ExpiresAt = now.Add(time.Duration(in.Hours) * time.Hour).Format(time.RFC3339)
	}
	h.changeBans(w, r, "bansos_ip_banned", ip, func() error { return h.repo.SetBansosBan(ban) })
}

func (h *AdminHandler) HandleUnbanBansosIP(w http.ResponseWriter, r *http.Request) {
	ip := middleware.IPGroup(strings.TrimSpace(r.URL.Query().Get("ip")))
	h.changeBans(w, r, "bansos_ip_unbanned", ip, func() error { return h.repo.DeleteBansosBan(ip) })
}

func (h *AdminHandler) changeBans(w http.ResponseWriter, r *http.Request, event, ip string, change func() error) {
	h.bansMu.Lock()
	defer h.bansMu.Unlock()
	err := change()
	if errors.Is(err, db.ErrBansosBanNotFound) {
		handlerutil.WriteJSONError(w, http.StatusNotFound, err.Error())
		return
	}
	var bans []db.BansosBan
	if err == nil {
		bans, err = h.applyBans(time.Now())
	}
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	authlog.Record(db.AuthLogEntry{Event: event, IP: middleware.RequestClientIP(r), Method: r.Method, Path: r.URL.Path,
		Status: http.StatusOK, RequestID: middleware.GetRequestID(r), UserAgent: r.UserAgent(), Detail: ip})
	handlerutil.WriteJSON(w, http.StatusOK, map[string]any{"bans": bans})
}
