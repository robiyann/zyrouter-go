package chat

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"time"

	"zyrouter/backend/internal/handlerutil"
	"zyrouter/backend/internal/models"
)

var errAccountsBusy = errors.New("all upstream accounts are busy, try again in a few seconds")

// accountQueueWait bounds how long a request waits for a free account.
var accountQueueWait = 10 * time.Second

// accountSlots counts requests in flight per upstream account.
type accountSlots struct {
	mu     sync.Mutex
	active map[string]int
	freed  chan struct{}
}

// tryAcquire takes a slot unless the account already serves limit requests.
// A limit of 0 always succeeds but is still counted.
func (s *accountSlots) tryAcquire(id string, limit int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if limit > 0 && sharedAccount(id) && s.active[id] >= limit {
		return false
	}
	if s.active == nil {
		s.active = make(map[string]int)
	}
	s.active[id]++
	return true
}

func (s *accountSlots) release(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.active[id]--; s.active[id] <= 0 {
		delete(s.active, id)
	}
	s.wake()
}

// notify wakes waiting requests when an account may have become usable.
func (s *accountSlots) notify() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.wake()
}

func (s *accountSlots) wake() {
	if s.freed != nil {
		close(s.freed)
		s.freed = nil
	}
}

// changed returns a channel that closes when the next slot is released.
func (s *accountSlots) changed() <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.freed == nil {
		s.freed = make(chan struct{})
	}
	return s.freed
}

// sharedAccount is false for the placeholder IDs of providers without accounts.
func sharedAccount(id string) bool {
	return id != "" && id != "noauth" && id != "default"
}

func (h *ChatHandler) accountConcurrencyLimit(provider string) int {
	if strat, ok := h.getProviderStrategy(provider); ok {
		return strat.MaxConcurrentPerAccount
	}
	return 0
}

// orderByLoad moves accounts at their limit to the end. With leastBusy it also
// puts the account with the fewest requests in flight first. Ties keep the
// configured order.
func (h *ChatHandler) orderByLoad(conns []*models.ProviderConnection, limit int, leastBusy bool) []*models.ProviderConnection {
	if len(conns) < 2 || (limit <= 0 && !leastBusy) {
		return conns
	}
	h.slots.mu.Lock()
	load := make(map[string]int, len(conns))
	for _, c := range conns {
		n := h.slots.active[c.ID]
		switch {
		case limit > 0 && n >= limit:
			load[c.ID] = limit
		case leastBusy:
			load[c.ID] = n
		}
	}
	h.slots.mu.Unlock()
	slices.SortStableFunc(conns, func(a, b *models.ProviderConnection) int { return load[a.ID] - load[b.ID] })
	return conns
}

// writeForwardError reports a failed forward. A full account pool tells the
// client to retry and an oversized request says so; other upstream details stay
// private.
func writeForwardError(w http.ResponseWriter, err error, write func(http.ResponseWriter, int, string)) {
	if errors.Is(err, errAccountsBusy) {
		w.Header().Set("Retry-After", "5")
		write(w, http.StatusTooManyRequests, errAccountsBusy.Error())
		return
	}
	var pause *pausedError
	if errors.As(err, &pause) {
		seconds := pause.retryAfter()
		w.Header().Set("Retry-After", strconv.Itoa(seconds))
		write(w, pause.Status, fmt.Sprintf("%s, try again in %d seconds", pause.Error(), seconds))
		return
	}
	// Retrying the same body cannot succeed, so a 502 would mislead the client.
	var ue *upstreamError
	if errors.As(err, &ue) && ue != nil && ue.StatusCode == http.StatusRequestEntityTooLarge {
		write(w, http.StatusRequestEntityTooLarge, "request is too large for the upstream; remove large images or start a new conversation")
		return
	}
	if ue != nil && (ue.StatusCode == http.StatusBadRequest || ue.StatusCode == http.StatusUnprocessableEntity) {
		write(w, http.StatusBadRequest, "the provider refused this request; check its parameters or start a new conversation")
		return
	}
	if ue != nil && ue.StatusCode == http.StatusTooManyRequests {
		seconds := max(1, int(time.Until(mustParseTime(extractRetryAfter(ue.Body))).Seconds()+1))
		if extractRetryAfter(ue.Body) == "" {
			seconds = 5
		}
		w.Header().Set("Retry-After", strconv.Itoa(seconds))
		write(w, http.StatusTooManyRequests, fmt.Sprintf("the upstream accounts are at their limit, try again in %d seconds", seconds))
		return
	}
	handlerutil.WriteUpstreamError(w)
}
