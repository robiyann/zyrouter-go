package handlers

import (
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"zyrouter/backend/internal/db"
	"zyrouter/backend/internal/geoip"
	"zyrouter/backend/internal/handlerutil"
	"zyrouter/backend/internal/labels"
	"zyrouter/backend/internal/providers"
	"zyrouter/backend/internal/usagetracker"
)

var (
	sharedGeoResolverMu sync.Mutex
	sharedGeoResolver   *geoip.Resolver
	sharedGeoRepo       *db.Repo
)

func getTopologyGeoResolver(repo *db.Repo) *geoip.Resolver {
	sharedGeoResolverMu.Lock()
	defer sharedGeoResolverMu.Unlock()
	if sharedGeoResolver != nil && sharedGeoRepo == repo {
		return sharedGeoResolver
	}
	if sharedGeoResolver != nil {
		sharedGeoResolver.Close()
	}
	sharedGeoRepo = repo
	sharedGeoResolver = geoip.NewResolver(repo, geoip.Options{})
	return sharedGeoResolver
}

// ProviderGeo describes the cloud/earth destination region for an upstream provider.
type ProviderGeo struct {
	ID     string  `json:"id"`
	Name   string  `json:"name"`
	Region string  `json:"region"`
	Lat    float64 `json:"lat"`
	Lon    float64 `json:"lon"`
	Active int     `json:"active"`
	Total  int     `json:"total"`
}

var providerRegionCoords = map[string]struct {
	Region string
	Lat    float64
	Lon    float64
}{
	"antigravity":  {"US West (Mountain View)", 37.4056, -122.0775},
	"gemini":       {"US West (Mountain View)", 37.4056, -122.0775},
	"openai":       {"US West (San Francisco)", 37.7749, -122.4194},
	"codex":        {"US West (San Francisco)", 37.7749, -122.4194},
	"anthropic":    {"US East (Ashburn)", 39.0438, -77.4874},
	"claude":       {"US East (Ashburn)", 39.0438, -77.4874},
	"github":       {"US Northwest (Seattle)", 47.6062, -122.3321},
	"cursor":       {"US West (San Francisco)", 37.7749, -122.4194},
	"windsurf":     {"US West (Mountain View)", 37.4056, -122.0775},
	"kiro":         {"US East (Virginia)", 38.9586, -77.3570},
	"xai":          {"US West (Palo Alto)", 37.4419, -122.1430},
	"grok-cli":     {"US West (Palo Alto)", 37.4419, -122.1430},
	"grok-web":     {"US West (Palo Alto)", 37.4419, -122.1430},
	"groq":         {"US West (Mountain View)", 37.4056, -122.0775},
	"openrouter":   {"US East (New York)", 40.7128, -74.0060},
	"opencode":     {"US West (Global Edge)", 37.7749, -122.4194},
	"mistral":      {"EU West (Paris)", 48.8566, 2.3522},
	"freepi":       {"US West (Global Edge)", 37.7749, -122.4194},
	"deepseek":     {"Asia East (Hangzhou)", 30.2741, 120.1551},
	"deepseek-web": {"Asia East (Hangzhou)", 30.2741, 120.1551},
	"qoder":        {"Asia East (Hangzhou)", 30.2741, 120.1551},
	"iflow":        {"Asia East (Shanghai)", 31.2304, 121.4737},
	"zcode":        {"Asia Southeast (Singapore)", 1.3521, 103.8198},
	"ollama":       {"Local Edge", -6.2088, 106.8456},
}

func resolveProviderGeo(rawProvider string, origin geoip.Location) ProviderGeo {
	id := strings.ToLower(strings.TrimSpace(rawProvider))
	if coords, ok := providerRegionCoords[id]; ok {
		return ProviderGeo{
			ID:     rawProvider,
			Region: coords.Region,
			Lat:    coords.Lat,
			Lon:    coords.Lon,
		}
	}
	for key, coords := range providerRegionCoords {
		if strings.HasPrefix(id, key+"-") || strings.Contains(id, key) {
			return ProviderGeo{
				ID:     rawProvider,
				Region: coords.Region,
				Lat:    coords.Lat,
				Lon:    coords.Lon,
			}
		}
	}
	if strings.HasPrefix(id, "anthropic-compatible") {
		return ProviderGeo{ID: rawProvider, Region: "US East (Cloud Edge)", Lat: 39.0438, Lon: -77.4874}
	}
	if strings.HasPrefix(id, "openai-compatible") {
		return ProviderGeo{ID: rawProvider, Region: "Custom Endpoint", Lat: origin.Lat, Lon: origin.Lon}
	}
	return ProviderGeo{ID: rawProvider, Region: "Global Relay", Lat: 35.6762, Lon: 139.6503}
}

// HandleTopologyMap serves enriched client IP coordinates, orbital satellite
// position, active provider cloud regions, and recent model routing events.
func HandleTopologyMap(repo *db.Repo) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		geoResolver := getTopologyGeoResolver(repo)
		origin := geoip.DefaultOrigin

		tracker := usagetracker.GetTracker()
		state := tracker.GetActiveState(repo)

		providerMap := make(map[string]*ProviderGeo)
		if repo != nil {
			if statsMap, err := repo.GetProviderConnectionStats("", false); err == nil {
				for rawProvider, st := range statsMap {
					pid := strings.ToLower(strings.TrimSpace(rawProvider))
					if pid == "" || !providers.IsProviderEnabled(pid) {
						continue
					}
					pg := resolveProviderGeo(pid, origin)
					pg.Name = labels.Provider(repo, rawProvider)
					pg.Active = st["active"]
					pg.Total = st["total"]
					providerMap[pid] = &pg
				}
			}
		}

		if _, ok := providerMap["opencode"]; !ok && providers.IsProviderEnabled("opencode") {
			pg := resolveProviderGeo("opencode", origin)
			pg.Name = "OpenCode Zen (Free)"
			pg.Active = 1
			pg.Total = 1
			providerMap["opencode"] = &pg
		}

		providersList := make([]ProviderGeo, 0, len(providerMap))
		for _, item := range providerMap {
			providersList = append(providersList, *item)
		}
		sort.Slice(providersList, func(i, j int) bool {
			if providersList[i].Active != providersList[j].Active {
				return providersList[i].Active > providersList[j].Active
			}
			return providersList[i].Name < providersList[j].Name
		})

		type enrichedEvent struct {
			ID               string         `json:"id,omitempty"`
			Timestamp        string         `json:"timestamp"`
			Model            string         `json:"model"`
			Provider         string         `json:"provider"`
			ProviderRaw      string         `json:"providerRaw"`
			Status           string         `json:"status"`
			Latency          string         `json:"latency,omitempty"`
			DurationMs       int64          `json:"durationMs,omitempty"`
			PromptTokens     int            `json:"promptTokens"`
			CompletionTokens int            `json:"completionTokens"`
			ClientIP         string         `json:"clientIp,omitempty"`
			ClientIdentity   string         `json:"clientIdentity,omitempty"`
			ClientUser       string         `json:"clientUser,omitempty"`
			ClientSource     string         `json:"clientSource,omitempty"`
			Geo              geoip.Location `json:"geo"`
			ProviderGeo      ProviderGeo    `json:"providerGeo"`
		}

		recent := state.RecentRequests
		if len(recent) > 40 {
			recent = recent[:40]
		}
		events := make([]enrichedEvent, 0, len(recent))
		uniqueIPs := make(map[string]struct{})
		privateCount := 0
		resolvedCount := 0

		for _, req := range recent {
			loc := geoResolver.LookupOrEnqueue(req.ClientIP)
			rawProv := strings.ToLower(strings.TrimSpace(req.Provider))
			if strings.Contains(req.Model, "/") {
				prefix := strings.ToLower(strings.SplitN(req.Model, "/", 2)[0])
				if prefix != "" && rawProv == "" {
					rawProv = prefix
				}
			}
			pGeo := resolveProviderGeo(rawProv, origin)
			if pGeo.Name == "" {
				pGeo.Name = req.Provider
			}
			if ipKey := geoip.NormalizeIP(req.ClientIP); ipKey != "" {
				uniqueIPs[ipKey] = struct{}{}
			}
			if loc.IsPrivate {
				privateCount++
			} else if loc.Resolved {
				resolvedCount++
			}
			events = append(events, enrichedEvent{
				ID:               req.ID,
				Timestamp:        req.Timestamp,
				Model:            req.Model,
				Provider:         req.Provider,
				ProviderRaw:      rawProv,
				Status:           req.Status,
				Latency:          req.Latency,
				DurationMs:       req.DurationMs,
				PromptTokens:     req.PromptTokens,
				CompletionTokens: req.CompletionTokens,
				ClientIP:         req.ClientIP,
				ClientIdentity:   req.ClientIdentity,
				ClientUser:       req.ClientUser,
				ClientSource:     req.ClientSource,
				Geo:              loc,
				ProviderGeo:      pGeo,
			})
		}

		var activitySummary *db.TopologyActivitySummary
		if repo != nil {
			if summary, sErr := repo.GetTopologyActivitySummary(15*time.Minute, 7); sErr == nil {
				activitySummary = summary
			}
		}

		resp := map[string]any{
			"satellite": map[string]any{
				"name":          "Zyrouter Orbital Core",
				"orbitLat":      30.0,
				"orbitLon":      138.0,
				"altitudeRatio": 1.66,
				"altitudeKm":    35786,
				"status":        "online",
			},
			"origin":         origin,
			"providers":      providersList,
			"activeRequests": state.ActiveRequests,
			"events":         events,
			"stats": map[string]any{
				"totalEvents":     len(events),
				"uniqueIPs":       len(uniqueIPs),
				"activeCount":     len(state.ActiveRequests),
				"privateIPCount":  privateCount,
				"resolvedIPCount": resolvedCount,
			},
		}
		if activitySummary != nil {
			resp["ingressSummary"] = activitySummary.Ingress
			resp["providerActivity"] = activitySummary.ProviderActivity
		}
		handlerutil.WriteJSON(w, http.StatusOK, resp)
	}
}
