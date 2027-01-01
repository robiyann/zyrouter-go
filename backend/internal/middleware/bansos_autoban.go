package middleware

import (
	"net"
	"time"

	"zyrouter/backend/internal/models"
)

// autoBanWindow is how many of the latest requests of a visitor are judged.
const autoBanWindow = 100

// AutoBan is a visitor the limiter has just banned.
type AutoBan struct {
	BansosID, IP string
	Kept         int       // how many of the last 100 requests kept to the limits
	Until        time.Time // zero means until someone lifts it
}

// record holds whether each of the latest requests kept to the limits.
type record struct {
	kept  [autoBanWindow]bool
	total int
}

func (r *record) add(kept bool) {
	r.kept[r.total%autoBanWindow] = kept
	r.total++
}

func (r *record) count() (n int) {
	for _, kept := range r.kept {
		if kept {
			n++
		}
	}
	return n
}

// OnAutoBan sets what saves a new automatic ban. Set it before requests arrive.
func (l *BansosLimiter) OnAutoBan(save func(AutoBan)) { l.onAutoBan = save }

// judge adds a request to the visitor's record and bans them when too few kept
// to the limits. What the provider answered plays no part: that is not the
// visitor's doing. It needs the lock.
func (l *BansosLimiter) judge(key *models.APIKey, ip string, v *visitor, kept bool, now time.Time) {
	if key.BansosAutoBanPercent <= 0 {
		v.recent = record{} // switching it on later starts afresh
		return
	}
	v.recent.add(kept)
	if kept || v.recent.total <= autoBanWindow {
		return
	}
	n := v.recent.count()
	if n > key.BansosAutoBanPercent {
		return
	}
	// The address of a proxy in our own network could be everyone.
	if addr := net.ParseIP(ip); addr == nil || addr.IsLoopback() || addr.IsPrivate() {
		return
	}
	ban := AutoBan{BansosID: key.BansosID, IP: ip, Kept: n}
	if key.BansosAutoBanHours > 0 {
		ban.Until = now.Add(time.Duration(key.BansosAutoBanHours) * time.Hour)
	}
	if l.bans == nil {
		l.bans = map[string]time.Time{}
	}
	l.bans[ip] = ban.Until
	// After the ban they start with a clean record.
	v.recent, v.blocked, v.rejected = record{}, time.Time{}, nil
	if l.onAutoBan != nil {
		go l.onAutoBan(ban)
	}
}
