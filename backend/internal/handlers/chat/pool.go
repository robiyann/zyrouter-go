package chat

import (
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"zyrouter/backend/internal/handlerutil"
	"zyrouter/backend/internal/models"
)

const (
	outageAccounts = 3
	outageWindow   = 30 * time.Second
)

var pauseSteps = []time.Duration{5 * time.Second, 10 * time.Second, 20 * time.Second, 40 * time.Second, 60 * time.Second}

// pausedError says that nothing may be sent for a provider and model yet.
type pausedError struct {
	Until  time.Time
	Status int // 429 when a limit is the cause, 503 when the provider is failing
}

func (e *pausedError) Error() string {
	if e.Status == http.StatusTooManyRequests {
		return "all upstream accounts are at their limit"
	}
	return handlerutil.UpstreamPausedMessage
}

// retryAfter is the wait in whole seconds, at least 1.
func (e *pausedError) retryAfter() int {
	return max(1, int((time.Until(e.Until)+time.Second-1)/time.Second))
}

// token tells one trial from the next, so that a long stream which was already
// counted as a success cannot end a later trial.
type token struct{ _ byte }

type accountKey struct{ id, model string }
type routeKey struct{ provider, model string }

// accountHealth is what the router saw of one account and model since it
// started. Cooldowns live in the database, so they survive a restart.
type accountHealth struct {
	lastOK   time.Time
	restedAt time.Time // set while a cooldown has not been followed by a success
	doubtful bool      // needs a trial without having had a cooldown
	trial    *token    // the trial request in flight
}

type routeHealth struct {
	failed     map[string]time.Time
	lastOK     time.Time
	lastStatus int
	pausedAt   time.Time
	until      time.Time
	step       int
	probe      *token    // the request that checks whether the provider is back
	restUntil  time.Time // when the first resting account is ready, for the dashboard
}

// accountPool tracks account health and pauses a provider's model when nothing
// can answer, so failing requests stop using upstream bandwidth.
type accountPool struct {
	mu       sync.Mutex
	clock    func() time.Time
	accounts map[accountKey]*accountHealth
	routes   map[routeKey]*routeHealth
}

func (p *accountPool) now() time.Time {
	if p.clock != nil {
		return p.clock()
	}
	return time.Now()
}

func (p *accountPool) account(id, model string) *accountHealth {
	key := accountKey{id, model}
	a := p.accounts[key]
	if a == nil {
		if p.accounts == nil {
			p.accounts = make(map[accountKey]*accountHealth)
		}
		a = &accountHealth{}
		p.accounts[key] = a
	}
	return a
}

func (p *accountPool) route(provider, model string) *routeHealth {
	key := routeKey{provider, model}
	r := p.routes[key]
	if r == nil {
		if p.routes == nil {
			p.routes = make(map[routeKey]*routeHealth)
		}
		r = &routeHealth{}
		p.routes[key] = r
	}
	return r
}

// admit lets a request through unless the route is paused. When a pause has
// run out, one request at a time may find out whether the provider is back.
// The caller must call release when the request is done.
func (p *accountPool) admit(provider, model string) (release func(), err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	r := p.routes[routeKey{provider, model}]
	now := p.now()
	if r == nil || r.step == 0 {
		return func() {}, nil
	}
	if now.Before(r.until) {
		return nil, &pausedError{Until: r.until, Status: pauseStatus(r.lastStatus)}
	}
	if r.probe != nil {
		return nil, &pausedError{Until: now.Add(time.Second), Status: pauseStatus(r.lastStatus)}
	}
	mine := new(token)
	r.probe = mine
	return func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		if r.probe == mine {
			r.probe = nil
		}
	}, nil
}

func pauseStatus(lastStatus int) int {
	if lastStatus == 0 || lastStatus == http.StatusTooManyRequests {
		return http.StatusTooManyRequests
	}
	return http.StatusServiceUnavailable
}

// paused returns the current pause of a route, or nil.
func (p *accountPool) paused(provider, model string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if r := p.routes[routeKey{provider, model}]; r != nil && r.step > 0 && p.now().Before(r.until) {
		return &pausedError{Until: r.until, Status: pauseStatus(r.lastStatus)}
	}
	return nil
}

// allResting describes a route whose accounts are all cooling down.
func (p *accountPool) allResting(provider, model string, until time.Time) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	r := p.route(provider, model)
	r.restUntil = until
	return &pausedError{Until: until, Status: pauseStatus(r.lastStatus)}
}

// startTrial reports whether the account may take a request now. An account
// that was resting or is doubtful takes one at a time until it succeeds.
// The caller must call end when the request is done.
func (p *accountPool) startTrial(id, model string) (end func(), ok bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	a := p.accounts[accountKey{id, model}]
	if a == nil || (a.restedAt.IsZero() && !a.doubtful) {
		return func() {}, true
	}
	if a.trial != nil {
		return nil, false
	}
	mine := new(token)
	a.trial = mine
	return func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		if a.trial == mine {
			a.trial = nil
		}
	}, true
}

// succeeded records a working answer. It reports whether the stored cooldown
// must be cleared. A request that started before the account was rested, or
// before the route was paused, proves nothing about what happened since.
func (p *accountPool) succeeded(provider, model, id string, started time.Time) (unlock bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := p.now()
	r := p.route(provider, model)
	if r.step == 0 || !started.Before(r.pausedAt) {
		*r = routeHealth{lastOK: now}
	}
	if !sharedAccount(id) {
		return false
	}
	a := p.account(id, model)
	if !a.restedAt.IsZero() && started.Before(a.restedAt) {
		return false
	}
	// The first success after a restart may follow a cooldown set earlier.
	unlock = a.lastOK.IsZero() || !a.restedAt.IsZero()
	a.lastOK, a.restedAt, a.doubtful, a.trial = now, time.Time{}, false, nil
	return unlock
}

// rested marks an account that just got a cooldown.
func (p *accountPool) rested(provider, model, id string, status int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.route(provider, model).lastStatus = status
	a := p.account(id, model)
	a.restedAt, a.doubtful = p.now(), false
}

// workedLately reports whether the route answered anything in the last minute.
func (p *accountPool) workedLately(provider, model string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	r := p.routes[routeKey{provider, model}]
	return r != nil && !r.lastOK.IsZero() && p.now().Sub(r.lastOK) < time.Minute
}

func (p *accountPool) noteStatus(provider, model string, status int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.route(provider, model).lastStatus = status
}

func (p *accountPool) onTrial(id, model string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	a := p.accounts[accountKey{id, model}]
	return a != nil && a.onTrial()
}

// doubt makes an account prove itself with one request at a time.
func (p *accountPool) doubt(id, model string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	a := p.account(id, model)
	a.restedAt, a.doubtful = time.Time{}, true
}

// routeFailed counts a failure that is not the account's own fault and pauses
// the route once enough accounts agree. accounts is how many the provider has.
func (p *accountPool) routeFailed(provider, model, id string, accounts, status int, started time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := p.now()
	r := p.route(provider, model)
	r.lastStatus = status
	if r.step > 0 {
		// A request from before the pause says nothing new.
		if now.Before(r.until) || started.Before(r.pausedAt) {
			return
		}
		r.pause(now)
		return
	}
	if r.failed == nil {
		r.failed = make(map[string]time.Time)
	}
	r.failed[id] = now
	for other, at := range r.failed {
		if now.Sub(at) > outageWindow {
			delete(r.failed, other)
		}
	}
	quiet := r.lastOK.IsZero() || now.Sub(r.lastOK) >= outageWindow
	if quiet && len(r.failed) >= max(1, min(outageAccounts, accounts)) {
		r.pause(now)
	}
}

func (r *routeHealth) pause(now time.Time) {
	r.pausedAt = now
	r.until = now.Add(pauseSteps[min(r.step, len(pauseSteps)-1)])
	r.step++
	r.failed = nil
}

// preferRecent puts the accounts that worked most recently first and doubtful
// ones last. Accounts without a record keep their order in between.
func (p *accountPool) preferRecent(model string, conns []*models.ProviderConnection) {
	p.mu.Lock()
	defer p.mu.Unlock()
	health := make(map[string]accountHealth, len(conns))
	for _, c := range conns {
		if a := p.accounts[accountKey{c.ID, model}]; a != nil {
			health[c.ID] = *a
		}
	}
	slices.SortStableFunc(conns, func(x, y *models.ProviderConnection) int {
		a, b := health[x.ID], health[y.ID]
		if da, db := a.onTrial(), b.onTrial(); da != db {
			if da {
				return 1
			}
			return -1
		}
		return b.lastOK.Compare(a.lastOK)
	})
}

func (a accountHealth) onTrial() bool { return a.doubtful || !a.restedAt.IsZero() }

// reset forgets what the pool knows: one model of a provider, all its models
// when model is empty, or everything when provider is empty too.
func (p *accountPool) reset(provider, model string, ids []string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for key := range p.routes {
		if (provider == "" || key.provider == provider) && (model == "" || key.model == model) {
			delete(p.routes, key)
		}
	}
	for key := range p.accounts {
		if (provider == "" || slices.Contains(ids, key.id)) && (model == "" || key.model == model) {
			delete(p.accounts, key)
		}
	}
}

// AccountHealth is the dashboard view of one account.
type AccountHealth struct {
	LastSuccess time.Time
	Trial       bool
}

// RoutePause is a provider's model that currently gets no traffic.
type RoutePause struct {
	Model string    `json:"model"`
	Until time.Time `json:"until"`
	Cause string    `json:"cause"` // "limit" or "outage"
}

func (p *accountPool) accountHealth(ids []string) map[string]AccountHealth {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make(map[string]AccountHealth, len(ids))
	for key, a := range p.accounts {
		if !slices.Contains(ids, key.id) {
			continue
		}
		h := out[key.id]
		if a.lastOK.After(h.LastSuccess) {
			h.LastSuccess = a.lastOK
		}
		h.Trial = h.Trial || a.onTrial()
		out[key.id] = h
	}
	return out
}

func (p *accountPool) pauses(provider string) []RoutePause {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := []RoutePause{}
	for key, r := range p.routes {
		until := r.until
		if r.step == 0 {
			until = r.restUntil
		}
		if key.provider != provider || (r.step == 0 && !p.now().Before(until)) {
			continue
		}
		cause := "outage"
		if pauseStatus(r.lastStatus) == http.StatusTooManyRequests {
			cause = "limit"
		}
		out = append(out, RoutePause{Model: key.model, Until: until, Cause: cause})
	}
	slices.SortFunc(out, func(a, b RoutePause) int { return strings.Compare(a.Model, b.Model) })
	return out
}

// retryNow ends a pause early. The next request still goes alone.
func (p *accountPool) retryNow(provider, model string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if r := p.routes[routeKey{provider, model}]; r != nil && r.step > 0 {
		r.until = p.now()
	}
}
