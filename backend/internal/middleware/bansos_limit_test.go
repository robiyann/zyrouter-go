package middleware

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"zyrouter/backend/internal/models"
)

type limitRig struct {
	*BansosLimiter
	now  time.Time
	key  *models.APIKey
	next http.HandlerFunc
}

func newLimitRig(perMinute, concurrent int) *limitRig {
	rig := &limitRig{BansosLimiter: NewBansosLimiter(), now: time.Unix(1_800_000_000, 0),
		key:  &models.APIKey{BansosID: "b1", BansosIPPerMinute: perMinute, BansosIPConcurrent: concurrent},
		next: func(http.ResponseWriter, *http.Request) {}}
	rig.hold = 0
	rig.clock = func() time.Time { return rig.now }
	return rig
}

// failBody fails the test when something reads the request body.
type failBody struct{ t *testing.T }

func (b failBody) Read([]byte) (int, error) {
	b.t.Error("the body of a refused request was read")
	return 0, io.EOF
}

func (l *limitRig) request(t *testing.T, path, ip string) *http.Request {
	r := httptest.NewRequest("POST", path, failBody{t})
	r.RemoteAddr = "127.0.0.1:5000"
	r.Header.Set("X-9r-Via-Proxy", "1")
	r.Header.Set("X-Real-IP", ip)
	return r.WithContext(context.WithValue(r.Context(), ApiKeyContextKey, l.key))
}

func (l *limitRig) send(t *testing.T, r *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	l.Limit(l.next).ServeHTTP(rec, r)
	return rec
}

func TestBansosLimitPerMinute(t *testing.T) {
	l := newLimitRig(2, 0)
	post := func(ip string) *httptest.ResponseRecorder { return l.send(t, l.request(t, "/v1/chat/completions", ip)) }
	post("1.1.1.1")
	l.now = l.now.Add(20 * time.Second)
	post("1.1.1.1")
	rec := post("1.1.1.1")
	if rec.Code != 429 || rec.Header().Get("Retry-After") != "40" || !strings.Contains(rec.Body.String(), "2 requests per minute") {
		t.Fatalf("got %d, %q, %s", rec.Code, rec.Header().Get("Retry-After"), rec.Body)
	}
	if post("2.2.2.2").Code != 200 {
		t.Error("another address has its own limit")
	}
	l.key = &models.APIKey{BansosID: "b2", BansosIPPerMinute: 2}
	if post("1.1.1.1").Code != 200 {
		t.Error("another bansos has its own limit")
	}
	l.key = &models.APIKey{BansosID: "b1", BansosIPPerMinute: 2}
	l.now = l.now.Add(40 * time.Second)
	if post("1.1.1.1").Code != 200 {
		t.Error("a place is free after a minute")
	}
}

func TestBansosLimitConcurrent(t *testing.T) {
	l := newLimitRig(0, 1)
	l.next = func(http.ResponseWriter, *http.Request) {
		if rec := l.send(t, l.request(t, "/v1/messages", "1.1.1.1")); rec.Code != 429 || !strings.Contains(rec.Body.String(), `"type":"error"`) {
			t.Errorf("second request: %d %s", rec.Code, rec.Body)
		}
	}
	l.send(t, l.request(t, "/v1/messages", "1.1.1.1"))
	// A handler that dies with the connection also gives its place back.
	l.next = func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }
	func() {
		defer func() {
			if err, _ := recover().(error); !errors.Is(err, http.ErrAbortHandler) {
				t.Error("the abort must pass through")
			}
		}()
		l.send(t, l.request(t, "/v1/messages", "1.1.1.1"))
	}()
	l.next = func(http.ResponseWriter, *http.Request) {}
	if rec := l.send(t, l.request(t, "/v1/messages", "1.1.1.1")); rec.Code != 200 {
		t.Errorf("the place was not given back: %d", rec.Code)
	}
}

func TestBansosLimitBlocksAfterManyRefusals(t *testing.T) {
	l := newLimitRig(1, 0)
	post := func() int {
		rec := l.send(t, l.request(t, "/v1/chat/completions", "1.1.1.1"))
		n, _ := strconv.Atoi(rec.Header().Get("Retry-After"))
		return n
	}
	post()
	for i := range 30 {
		if n := post(); n > 60 {
			t.Fatalf("blocked after %d refusals", i+1)
		}
	}
	if n := post(); n != 600 {
		t.Fatalf("Retry-After = %d, want a block of 600 seconds", n)
	}
	l.now = l.now.Add(9 * time.Minute)
	if n := post(); n != 60 {
		t.Errorf("Retry-After = %d: requests during a block must not extend it", n)
	}
	l.now = l.now.Add(time.Minute)
	if n := post(); n != 0 {
		t.Error("the block must end")
	}
	l.now = l.now.Add(2 * time.Minute)
	l.key = &models.APIKey{BansosID: "other", BansosIPPerMinute: 1}
	post()
	if len(l.visitors) != 1 {
		t.Errorf("%d visitors kept, want only the current one", len(l.visitors))
	}
}

func TestBansosLimitOnlyCountsBansosRequests(t *testing.T) {
	l := newLimitRig(1, 1)
	for _, path := range []string{"/v1/messages/count_tokens", "/v1/messages/count_tokens"} {
		if l.send(t, l.request(t, path, "1.1.1.1")).Code != 200 {
			t.Error("counting tokens is free")
		}
	}
	for _, key := range []*models.APIKey{{}, {BansosID: "b1"}} {
		l.key = key
		for range 3 {
			if l.send(t, l.request(t, "/v1/chat/completions", "1.1.1.1")).Code != 200 {
				t.Errorf("key %+v must not be limited", key)
			}
		}
	}
}

func TestBansosLimitAddress(t *testing.T) {
	l := newLimitRig(1, 0)
	for i := range 3 {
		r := l.request(t, "/v1/chat/completions", "1.1.1.1")
		r.Header.Set("CF-Connecting-IP", fmt.Sprintf("9.9.9.%d", i))
		r.Header.Set("X-Forwarded-For", fmt.Sprintf("9.9.8.%d, 1.1.1.1", i))
		if code := l.send(t, r).Code; (code == 200) != (i == 0) {
			t.Errorf("request %d: %d, a made-up header must not open a new limit", i, code)
		}
	}
	direct := l.request(t, "/v1/chat/completions", "5.5.5.5")
	direct.RemoteAddr = "8.8.8.8:1"
	if got := VisitorIP(direct); got != "8.8.8.8" {
		t.Errorf("address without our nginx = %s", got)
	}
	for ip, want := range map[string]string{"2001:db8:1:2:aaaa::1": "2001:db8:1:2::", "2001:db8:1:2:bbbb::9": "2001:db8:1:2::", "::ffff:1.2.3.4": "1.2.3.4"} {
		if got := VisitorIP(l.request(t, "/", ip)); got != want {
			t.Errorf("%s counts as %s, want %s", ip, got, want)
		}
	}
}
