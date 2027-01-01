package chat

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"time"

	"zyrouter/backend/internal/db"
	"zyrouter/backend/internal/log"
	"zyrouter/backend/internal/providers"
)

// providerAttempt is one request's pass over the accounts of a provider and
// model. It decides who is at fault for each failure.
type providerAttempt struct {
	h               *ChatHandler
	provider, model string
	route           string // the pool entry: the provider, or one pinned account
	accounts        int    // active accounts; 0 until it is needed
	limited         []limitedAccount
	refused         bool // stopped because the provider refuses this request
	adaptable       bool // its effort may be why, and another one can be tried
	adapted         bool // it already runs with another effort
	ruled           int  // 429s in a row that an error rule without a text handled
}

const maxRefusals = 4

type limitedAccount struct {
	id    string
	trial bool // it was already on trial, so this 429 is a second one
}

func (h *ChatHandler) newAttempt(provider, model string) *providerAttempt {
	return &providerAttempt{h: h, provider: provider, model: model, route: provider}
}

// refusalsAllowed is how many accounts may answer 429 before the request is the
// suspect. Several accounts can be at their limit at once, so a request with
// nothing else to change gets more of them.
func (a *providerAttempt) refusalsAllowed() int {
	if a.adaptable || a.adapted {
		return 2
	}
	return maxRefusals
}

func (a *providerAttempt) accountCount() int {
	if a.accounts == 0 {
		n, err := a.h.Repo.CountConnections(db.ConnectionFilter{Provider: a.provider, Status: "active"})
		if err != nil {
			n = outageAccounts
		}
		a.accounts = max(1, n)
	}
	return a.accounts
}

// fail handles a failed account and reports whether another one may be tried.
// more tells whether the provider has accounts this request has not used.
// The caller has already ruled out a client that left or a started answer.
func (a *providerAttempt) fail(id string, connData *ConnectionData, err error, started time.Time, more bool) bool {
	h := a.h
	status, text := http.StatusBadGateway, ""
	var ue *upstreamError
	transport := false
	if errors.As(err, &ue) && ue != nil {
		if !h.isAccountError(a.provider, ue) {
			return false
		}
		status, text = ue.StatusCode, extractErrorText(ue.Body)
	} else if transport = isRetryableConnectionError(err); !transport {
		return false
	}
	shared := sharedAccount(id)
	level := 0
	if shared {
		level = h.Repo.GetConnectionBackoffLevel(id)
	}
	cls := providers.ClassifyErrorWithRules(status, text, level, h.effectiveProviderErrorRules(a.provider))
	outage := !cls.MatchedRule && (transport || status >= 500)
	trial := shared && h.pool.onTrial(id, a.model)

	if status != http.StatusTooManyRequests || cls.MatchedRule {
		a.limited = nil
	}
	if status == http.StatusTooManyRequests && cls.MatchedRule && !cls.MatchedText &&
		cls.Action != providers.ActionDelete && cls.Action != providers.ActionDisable {
		a.ruled++
	} else {
		a.ruled = 0
	}
	switch {
	case !shared:
		// Nothing to rest: the provider has no accounts of its own.
	case outage && transport && usesProxy(connData):
		log.Warn("fallback", "proxy failed, trying another account", "provider", a.provider, "model", a.model, "conn", id)
		return true
	case status == http.StatusTooManyRequests && !cls.MatchedRule:
		a.limited = append(a.limited, limitedAccount{id, trial})
		if len(a.limited) >= 2 && more {
			// Two accounts in a row refused the same request. That is often the
			// prompt and not a limit, so do not burn the remaining accounts.
			for i, l := range a.limited {
				last := i == len(a.limited)-1
				switch {
				case last && l.trial:
					h.restAccount(a.route, a.model, id, status, cls)
				case !l.trial:
					if !last {
						_ = h.Repo.UnlockConnectionModel(l.id, a.model)
					}
					h.pool.doubt(l.id, a.model)
				}
			}
			h.pool.noteStatus(a.route, a.model, status)
			a.refused = true
			log.Warn("fallback", "two accounts in a row returned 429, stopping this request", "provider", a.provider, "model", a.model)
			return false
		}
		h.restAccount(a.route, a.model, id, status, cls)
	case outage && !trial:
		// Probably the provider. The account only rests if it fails again.
		h.pool.doubt(id, a.model)
	default:
		h.applyAccountAction(a.route, a.model, id, status, cls)
	}
	log.Warn("fallback", "account failed", "provider", a.provider, "model", a.model, "conn", id, "status", status, "transport", transport, "rule", cls.MatchedRuleID)

	if outage || !shared || cls.Action == providers.ActionIgnore {
		h.pool.routeFailed(a.route, a.model, id, a.accountCount(), status, started)
	}
	if a.ruled >= a.refusalsAllowed() && more && h.pool.workedLately(a.route, a.model) {
		a.refused = true
		// Others get answers right now, so the provider refuses this request and
		// not the accounts. More tries only make more accounts look bad.
		log.Warn("fallback", "accounts refuse a request while others work, stopping it", "accounts", a.ruled, "provider", a.provider, "model", a.model)
		return false
	}
	return h.pool.paused(a.route, a.model) == nil
}

// applyAccountAction carries out the rule or default for a failing account.
func (h *ChatHandler) applyAccountAction(provider, model, id string, status int, cls providers.ErrorClassification) {
	var err error
	switch cls.Action {
	case providers.ActionDelete:
		err = h.Repo.DeleteProviderConnection(id)
	case providers.ActionDisable:
		err = h.Repo.DisableProviderConnection(id)
	case providers.ActionIgnore:
		return
	default:
		h.restAccount(provider, model, id, status, cls)
		return
	}
	h.pool.noteStatus(provider, model, status)
	if err != nil {
		log.Warn("fallback", "error rule could not "+cls.Action+" the account", "conn", id, "error", err)
		cls.CooldownMs = 120000
		h.restAccount(provider, model, id, status, cls)
		return
	}
	log.Warn("fallback", "error rule applied", "action", cls.Action, "provider", provider, "conn", id, "status", status, "rule", cls.MatchedRuleID)
}

func (h *ChatHandler) restAccount(provider, model, id string, status int, cls providers.ErrorClassification) {
	seconds := (cls.CooldownMs + 999) / 1000
	h.pool.rested(provider, model, id, status)
	if seconds <= 0 {
		return
	}
	if err := h.Repo.LockConnectionModel(id, model, seconds, cls.NewBackoffLevel); err != nil {
		log.Warn("fallback", "cooldown not saved", "conn", id, "model", model, "error", err)
	}
}

// accountSucceeded records a working answer. It writes to the database only
// when there is a cooldown to clear.
func (h *ChatHandler) accountSucceeded(provider, model, id string, started time.Time) {
	if h.pool.succeeded(provider, model, id, started) {
		if err := h.Repo.UnlockConnectionModel(id, model); err != nil {
			log.Warn("fallback", "unlock failed", "provider", provider, "model", model, "error", err)
		}
	}
	h.slots.notify()
}

// routeError turns the failure of a whole pass into a pause when nothing can
// be sent any more, so the client learns when to come back.
func (h *ChatHandler) routeError(provider, model string, err error) error {
	if p := h.pool.paused(provider, model); p != nil {
		return p
	}
	var ue *upstreamError
	if errors.As(err, &ue) && ue != nil && ue.StatusCode == http.StatusTooManyRequests {
		if readyAt, ok := h.Repo.ProviderReadyAt(provider, model); !ok {
			return h.pool.allResting(provider, model, readyAt)
		}
	}
	return err
}

func usesProxy(c *ConnectionData) bool {
	if c == nil {
		return false
	}
	if (c.ProxyPoolID != "" && c.ProxyPoolID != "__none__") || c.ConnectionProxyEnabled {
		return true
	}
	enabled, _ := c.ProviderSpecificData["connectionProxyEnabled"].(bool)
	relay, _ := c.ProviderSpecificData["vercelRelayUrl"].(string)
	return enabled || relay != ""
}

// outcomeWriter calls onOutput once, when the first real output reaches the
// client. Keep-alive comments do not count.
type outcomeWriter struct {
	http.ResponseWriter
	onOutput func()
}

func (o *outcomeWriter) Write(b []byte) (int, error) {
	if o.onOutput != nil && len(b) > 0 && !bytes.HasPrefix(b, []byte(":")) {
		o.onOutput()
		o.onOutput = nil
	}
	return o.ResponseWriter.Write(b)
}

func (o *outcomeWriter) Flush() {
	if f, ok := o.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// ResetPool makes accounts new again after a manual reset.
func (h *ChatHandler) ResetPool(provider, model string) {
	provider = providers.ResolveAlias(provider)
	var ids []string
	if provider != "" {
		conns, _ := h.Repo.GetProviderConnections(provider, false)
		for _, c := range conns {
			ids = append(ids, c.ID)
		}
	}
	h.pool.reset(provider, model, ids)
	h.slots.notify()
}

// AccountHealth returns what the pool knows about these accounts.
func (h *ChatHandler) AccountHealth(ids []string) map[string]AccountHealth {
	return h.pool.accountHealth(ids)
}

// RoutePauses lists the models of a provider that get no traffic right now.
func (h *ChatHandler) RoutePauses(provider string) []RoutePause { return h.pool.pauses(provider) }

// RetryRoute lets traffic through again before the pause or the cooldowns of a
// model have run out. It only clears cooldowns when every account is resting.
func (h *ChatHandler) RetryRoute(provider, model string) error {
	if _, ok := h.Repo.ProviderReadyAt(provider, model); !ok {
		if err := h.Repo.ResetProviderHealth(provider, model); err != nil {
			return err
		}
		h.ResetPool(provider, model)
	}
	h.pool.retryNow(provider, model)
	h.slots.notify()
	return nil
}

type routeContextKey struct{}

// A request tied to one account has its own pause, so that this account cannot
// stop traffic to the others.
func pinnedRoute(provider, id string) string { return provider + "#" + id }

func withRoute(ctx context.Context, route string) context.Context {
	return context.WithValue(ctx, routeContextKey{}, route)
}

func routeOf(ctx context.Context, provider string) string {
	if route, ok := ctx.Value(routeContextKey{}).(string); ok {
		return route
	}
	return provider
}

func clientGone(ctx context.Context, err error) bool {
	return ctx.Err() != nil || errors.Is(err, context.Canceled)
}
