package middleware

import "time"

const (
	failuresBeforeRest = 3
	failureRest        = 5 * time.Minute
)

type workedKey struct{ bansos, model string }

// failures is a row of failed requests of one visitor for one model.
type failures struct {
	model     string
	count     int
	since     time.Time
	restUntil time.Time
}

// Result tells the limiter how a request of a visitor ended. A visitor whose
// requests keep failing while the same model answers others has to wait: the
// provider refuses what they send, and repeating it makes the accounts look
// bad. After the wait one request may try; if it fails, they wait again.
func (l *BansosLimiter) Result(bansosID, ip, model string, ok bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.clock()
	route := workedKey{bansosID, model}
	if ok {
		l.worked[route] = now
	}
	v := l.visitors[visitorKey{bansosID, ip}]
	if v == nil {
		return
	}
	f := &v.failing
	switch {
	case ok:
		*f = failures{}
		return
	case f.count == 0 || f.model != model:
		*f = failures{model: model, since: now}
	}
	f.count++
	// The visitor had no answer since then, so an answer was someone else's.
	worked := l.worked[route]
	if f.count >= failuresBeforeRest && worked.After(f.since) && now.Sub(worked) < 2*failureRest {
		f.restUntil = now.Add(failureRest)
	}
}
