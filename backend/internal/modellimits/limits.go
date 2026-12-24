// Package modellimits resolves the context window of upstream models: a value
// set by the admin, the provider's own model list, then public model catalogs.
package modellimits

import (
	"encoding/json"
	"log"
	"math"
	"strconv"
	"strings"
	"sync"

	"zyrouter/backend/internal/db"
	"zyrouter/backend/internal/providers"
)

const (
	limitsScope  = "modelLimits"
	catalogScope = "modelCatalog"
	// MaxContext bounds values accepted from providers and from the admin.
	MaxContext = 100_000_000
)

// Limit is the token limit of one model. Zero means unknown.
type Limit struct {
	Context int    `json:"context"`
	Output  int    `json:"output,omitempty"`
	Source  string `json:"source,omitempty"` // manual, provider, catalog or builtin
	Match   string `json:"match,omitempty"`  // catalog entry the model was matched to
}

type storedLimit struct {
	Context int `json:"c,omitempty"`
	Output  int `json:"o,omitempty"`
	Manual  int `json:"m,omitempty"` // context window set by the admin
}

// Service caches limits in memory, so listing models needs no extra queries.
type Service struct {
	repo    *db.Repo
	once    sync.Once
	mu      sync.RWMutex
	stored  map[string]map[string]storedLimit
	catalog catalog
}

func New(repo *db.Repo) *Service { return &Service{repo: repo} }

func (s *Service) load() {
	s.once.Do(func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.stored = map[string]map[string]storedLimit{}
		if s.repo == nil {
			return
		}
		rows, err := s.repo.GetKVScope(limitsScope)
		if err != nil {
			log.Printf("[models] could not load context sizes: %v", err)
		}
		for provider, raw := range rows {
			var limits map[string]storedLimit
			if json.Unmarshal([]byte(raw), &limits) == nil && limits != nil {
				s.stored[provider] = limits
			}
		}
		if rows, err := s.repo.GetKVScope(catalogScope); err == nil {
			var c catalog
			if json.Unmarshal([]byte(rows["v1"]), &c) == nil {
				c.index()
				s.catalog = c
			}
		}
	})
}

func providerKey(provider string) string {
	key := strings.ToLower(strings.TrimSpace(provider))
	if mapped, ok := providers.ProviderAliasMap[key]; ok {
		return mapped
	}
	return key
}

// Resolve returns the best known limit of an upstream model.
func (s *Service) Resolve(provider, model string) Limit {
	s.load()
	s.mu.RLock()
	defer s.mu.RUnlock()

	builtinContext, builtinOutput := providers.GetTokenLimitsForModel(provider, model)
	limit := Limit{Output: builtinOutput}
	stored := s.stored[providerKey(provider)][model]
	if stored.Output > 0 {
		limit.Output = stored.Output
	}
	switch {
	case stored.Manual > 0:
		limit.Context, limit.Source = stored.Manual, "manual"
	case stored.Context > 0:
		limit.Context, limit.Source = stored.Context, "provider"
	case provider == "zcode-pass" && builtinContext > 0:
		limit.Context, limit.Source = builtinContext, "builtin"
	default:
		if context, match := s.catalog.find(model); context > 0 {
			limit.Context, limit.Source, limit.Match = context, "catalog", match
		} else if builtinContext > 0 {
			limit.Context, limit.Source = builtinContext, "builtin"
		}
	}
	// Clients send the published output limit back. One that fills the whole
	// window leaves no room for the prompt.
	if limit.Context > 0 && limit.Output >= limit.Context {
		limit.Output = 0
	}
	return limit
}

// SaveProviderList stores the limits found in a provider's model list. Values
// set by the admin are kept.
func (s *Service) SaveProviderList(provider string, list []map[string]any) error {
	fresh := map[string]storedLimit{}
	for _, item := range list {
		id, _ := item["id"].(string)
		if id == "" {
			id, _ = item["name"].(string)
		}
		id = strings.TrimSpace(id)
		if l := fromPayload(item); id != "" && (l.Context > 0 || l.Output > 0) {
			fresh[id] = l
		}
	}
	return s.update(provider, func(current map[string]storedLimit) map[string]storedLimit {
		for model, l := range current {
			if l.Manual > 0 {
				kept := fresh[model]
				kept.Manual = l.Manual
				fresh[model] = kept
			}
		}
		return fresh
	})
}

// SetManual overrides the context window of a model. Zero returns the model to
// automatic detection.
func (s *Service) SetManual(provider, model string, context int) error {
	return s.update(provider, func(current map[string]storedLimit) map[string]storedLimit {
		next := make(map[string]storedLimit, len(current)+1)
		for k, v := range current {
			next[k] = v
		}
		l := next[model]
		l.Manual = context
		next[model] = l
		return next
	})
}

func (s *Service) update(provider string, change func(map[string]storedLimit) map[string]storedLimit) error {
	s.load()
	s.mu.Lock()
	defer s.mu.Unlock()
	key := providerKey(provider)
	next := change(s.stored[key])
	raw, err := json.Marshal(next)
	if err != nil {
		return err
	}
	if err := s.repo.SetKV(limitsScope, key, string(raw)); err != nil {
		return err
	}
	s.stored[key] = next
	return nil
}

var (
	contextKeys = []string{"context_length", "context_window", "max_context_length", "max_model_len", "contextWindow", "contextLength", "context_size", "max_context_window", "max_input_tokens", "inputTokenLimit"}
	outputKeys  = []string{"max_completion_tokens", "max_output_tokens", "maxOutput", "maxOutputTokens", "outputTokenLimit"}
)

// fromPayload reads the limits from one entry of a provider's model list.
func fromPayload(item map[string]any) storedLimit {
	sources := []map[string]any{item}
	for _, key := range []string{"capabilities", "limits", "limit", "top_provider", "model_info", "metadata"} {
		if nested, ok := item[key].(map[string]any); ok {
			sources = append(sources, nested)
		}
	}
	return storedLimit{Context: firstTokens(sources, contextKeys), Output: firstTokens(sources, outputKeys)}
}

func firstTokens(sources []map[string]any, keys []string) int {
	for _, source := range sources {
		for _, key := range keys {
			var n float64
			switch v := source[key].(type) {
			case float64:
				n = v
			case string:
				n, _ = strconv.ParseFloat(strings.TrimSpace(v), 64)
			}
			if n >= 1 && n <= MaxContext && n == math.Trunc(n) {
				return int(n)
			}
		}
	}
	return 0
}
