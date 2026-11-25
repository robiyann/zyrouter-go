package geoip

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"

	"zyrouter/backend/internal/db"
)

// DefaultOrigin is used for loopback/LAN requests when no custom coordinates are configured.
var DefaultOrigin = Location{
	Country:     "Local Gateway",
	CountryCode: "LOC",
	City:        "Jakarta",
	Lat:         -6.2088,
	Lon:         106.8456,
	IsPrivate:   true,
	Resolved:    true,
}

// Location describes a normalized Earth geolocation coordinate for an IP.
type Location struct {
	IP          string  `json:"ip,omitempty"`
	Country     string  `json:"country"`
	CountryCode string  `json:"countryCode"`
	City        string  `json:"city"`
	Lat         float64 `json:"lat"`
	Lon         float64 `json:"lon"`
	ISP         string  `json:"isp,omitempty"`
	IsPrivate   bool    `json:"isPrivate"`
	Resolved    bool    `json:"resolved"`
}

// Options configures background GeoIP resolution.
type Options struct {
	EndpointTemplate string
	Timeout          time.Duration
	Origin           Location
}

// Resolver performs non-blocking IP geolocation backed by memory + SQLite cache.
type Resolver struct {
	repo             *db.Repo
	origin           Location
	endpointTemplate string
	client           *http.Client

	mu       sync.RWMutex
	mem      map[string]cacheEntry
	inflight map[string]struct{}

	queue     chan string
	closeOnce sync.Once
	closed    chan struct{}
}

type cacheEntry struct {
	loc       Location
	expiresAt time.Time
}

var cgnatPrefix = netip.MustParsePrefix("100.64.0.0/10")

// NewResolver creates an async GeoIP resolver with a single bounded background worker.
func NewResolver(repo *db.Repo, opts Options) *Resolver {
	origin := opts.Origin
	if origin.City == "" && origin.Lat == 0 && origin.Lon == 0 {
		origin = DefaultOrigin
	}
	origin.IsPrivate = true
	origin.Resolved = true

	tmpl := strings.TrimSpace(opts.EndpointTemplate)
	if tmpl == "" {
		tmpl = "https://ipwho.is/%s"
	}
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = 3 * time.Second
	}

	r := &Resolver{
		repo:             repo,
		origin:           origin,
		endpointTemplate: tmpl,
		client:           &http.Client{Timeout: timeout},
		mem:              make(map[string]cacheEntry),
		inflight:         make(map[string]struct{}),
		queue:            make(chan string, 128),
		closed:           make(chan struct{}),
	}
	go r.worker()
	return r
}

// Close shuts down the background GeoIP lookup worker.
func (r *Resolver) Close() {
	if r == nil {
		return
	}
	r.closeOnce.Do(func() {
		close(r.closed)
	})
}

// LookupOrEnqueue resolves an IP instantaneously from memory/SQLite or enqueues
// a background lookup without blocking the caller.
func (r *Resolver) LookupOrEnqueue(rawIP string) Location {
	if r == nil {
		return DefaultOrigin
	}
	ip := NormalizeIP(rawIP)
	if ip == "" || IsPrivateOrLocalIP(ip) {
		loc := r.origin
		loc.IP = ip
		loc.IsPrivate = true
		loc.Resolved = true
		return loc
	}

	now := time.Now()
	r.mu.RLock()
	entry, ok := r.mem[ip]
	r.mu.RUnlock()
	if ok && now.Before(entry.expiresAt) {
		return entry.loc
	}

	if r.repo != nil {
		if rec, err := r.repo.GetIPGeoCache(ip); err == nil && rec != nil {
			loc := Location{
				IP:          ip,
				Country:     rec.Country,
				CountryCode: rec.CountryCode,
				City:        rec.City,
				Lat:         rec.Lat,
				Lon:         rec.Lon,
				ISP:         rec.ISP,
				IsPrivate:   rec.IsPrivate,
				Resolved:    true,
			}
			r.mu.Lock()
			r.mem[ip] = cacheEntry{loc: loc, expiresAt: now.Add(24 * time.Hour)}
			r.mu.Unlock()
			return loc
		}
	}

	r.enqueue(ip)
	return Location{
		IP:          ip,
		Country:     "Resolving",
		CountryCode: "--",
		City:        ip,
		Lat:         r.origin.Lat,
		Lon:         r.origin.Lon,
		IsPrivate:   false,
		Resolved:    false,
	}
}

func (r *Resolver) enqueue(ip string) {
	r.mu.Lock()
	if _, active := r.inflight[ip]; active {
		r.mu.Unlock()
		return
	}
	r.inflight[ip] = struct{}{}
	r.mu.Unlock()

	select {
	case <-r.closed:
		r.mu.Lock()
		delete(r.inflight, ip)
		r.mu.Unlock()
	case r.queue <- ip:
	default:
		r.mu.Lock()
		delete(r.inflight, ip)
		r.mu.Unlock()
	}
}

func (r *Resolver) worker() {
	for {
		select {
		case <-r.closed:
			return
		case ip := <-r.queue:
			r.resolveAndCache(ip)
		}
	}
}

func (r *Resolver) resolveAndCache(ip string) {
	defer func() {
		r.mu.Lock()
		delete(r.inflight, ip)
		r.mu.Unlock()
	}()

	ctx, cancel := context.WithTimeout(context.Background(), r.client.Timeout)
	defer cancel()

	loc, ok := r.fetchRemoteGeo(ctx, ip)
	now := time.Now()
	if !ok {
		// Negative cache for 10m so unreachable networks don't retry per poll.
		fallback := Location{
			IP:          ip,
			Country:     "Unknown",
			CountryCode: "--",
			City:        ip,
			Lat:         r.origin.Lat,
			Lon:         r.origin.Lon,
			IsPrivate:   false,
			Resolved:    false,
		}
		r.mu.Lock()
		r.mem[ip] = cacheEntry{loc: fallback, expiresAt: now.Add(10 * time.Minute)}
		r.mu.Unlock()
		return
	}

	r.mu.Lock()
	r.mem[ip] = cacheEntry{loc: loc, expiresAt: now.Add(7 * 24 * time.Hour)}
	r.mu.Unlock()

	if r.repo != nil {
		_ = r.repo.UpsertIPGeoCache(&db.IPGeoRecord{
			IP:          ip,
			Country:     loc.Country,
			CountryCode: loc.CountryCode,
			City:        loc.City,
			Lat:         loc.Lat,
			Lon:         loc.Lon,
			ISP:         loc.ISP,
			IsPrivate:   false,
			UpdatedAt:   now.UTC().Format(time.RFC3339),
		})
	}
}

func (r *Resolver) fetchRemoteGeo(ctx context.Context, ip string) (Location, bool) {
	endpoint := fmt.Sprintf(r.endpointTemplate, ip)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return Location{}, false
	}
	req.Header.Set("User-Agent", "zyrouter-geoip/1.0")
	resp, err := r.client.Do(req)
	if err != nil {
		return Location{}, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Location{}, false
	}

	var raw struct {
		Success     *bool   `json:"success"`
		Status      string  `json:"status"`
		Country     string  `json:"country"`
		CountryCode string  `json:"country_code"`
		CodeAlt     string  `json:"countryCode"`
		City        string  `json:"city"`
		Latitude    float64 `json:"latitude"`
		LatAlt      float64 `json:"lat"`
		Longitude   float64 `json:"longitude"`
		LonAlt      float64 `json:"lon"`
		ISP         string  `json:"isp"`
		Connection  struct {
			ISP string `json:"isp"`
		} `json:"connection"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		return Location{}, false
	}
	if raw.Success != nil && !*raw.Success {
		return Location{}, false
	}
	if raw.Status != "" && !strings.EqualFold(raw.Status, "success") {
		return Location{}, false
	}

	lat := raw.Latitude
	if lat == 0 {
		lat = raw.LatAlt
	}
	lon := raw.Longitude
	if lon == 0 {
		lon = raw.LonAlt
	}
	code := raw.CountryCode
	if code == "" {
		code = raw.CodeAlt
	}
	isp := strings.TrimSpace(raw.Connection.ISP)
	if isp == "" {
		isp = strings.TrimSpace(raw.ISP)
	}
	if lat == 0 && lon == 0 && raw.Country == "" && raw.City == "" {
		return Location{}, false
	}
	return Location{
		IP:          ip,
		Country:     strings.TrimSpace(raw.Country),
		CountryCode: strings.ToUpper(strings.TrimSpace(code)),
		City:        strings.TrimSpace(raw.City),
		Lat:         lat,
		Lon:         lon,
		ISP:         isp,
		IsPrivate:   false,
		Resolved:    true,
	}, true
}

// NormalizeIP strips port suffixes and returns canonical IP text when valid.
func NormalizeIP(raw string) string {
	val := strings.TrimSpace(raw)
	if val == "" || strings.EqualFold(val, "unknown") {
		return ""
	}
	if strings.Contains(val, ",") {
		val = strings.TrimSpace(strings.Split(val, ",")[0])
	}
	if addrPort, err := netip.ParseAddrPort(val); err == nil {
		return addrPort.Addr().Unmap().String()
	}
	val = strings.Trim(val, "[]")
	if addr, err := netip.ParseAddr(val); err == nil {
		return addr.Unmap().String()
	}
	return ""
}

// IsPrivateOrLocalIP checks whether an IP has no public geographic location.
func IsPrivateOrLocalIP(raw string) bool {
	addr, err := netip.ParseAddr(strings.TrimSpace(raw))
	if err != nil {
		return true
	}
	addr = addr.Unmap()
	return addr.IsLoopback() || addr.IsPrivate() || addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast() || addr.IsUnspecified() || cgnatPrefix.Contains(addr)
}
