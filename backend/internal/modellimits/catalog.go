package modellimits

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"
)

// CatalogMaxAge is how long a downloaded catalog is used before a refresh.
const CatalogMaxAge = 24 * time.Hour

// Public catalogs, no key needed. Variables so tests can use a local server.
var (
	openRouterURL = "https://openrouter.ai/api/v1/models"
	modelsDevURL  = "https://models.dev/api.json"
)

type catalog struct {
	FetchedAt time.Time      `json:"fetchedAt"`
	Models    map[string]int `json:"models"`
	byWords   map[string]string
}

// normalize drops the vendor path and the ":free" style tag, and treats dots,
// underscores and dashes alike: "z-ai/GLM-5.3:free" becomes "glm-5-3".
func normalize(model string) string {
	name := strings.ToLower(strings.TrimSpace(model))
	name = name[strings.LastIndex(name, "/")+1:]
	name, _, _ = strings.Cut(name, ":")
	return strings.Join(strings.FieldsFunc(name, func(r rune) bool { return r == '.' || r == '_' || r == '-' || r == ' ' }), "-")
}

// wordKey ignores the order of words but not of numbers, so that
// "claude-5-5-opus" finds "claude-opus-5-5" while "x-5-4" never finds "x-4-5".
func wordKey(name string) string {
	var words, numbers []string
	for _, part := range strings.Split(name, "-") {
		if part != "" && strings.Trim(part, "0123456789") == "" {
			numbers = append(numbers, part)
		} else {
			words = append(words, part)
		}
	}
	sort.Strings(words)
	return strings.Join(words, "-") + "|" + strings.Join(numbers, "-")
}

func (c *catalog) index() {
	names := make([]string, 0, len(c.Models))
	for name := range c.Models {
		names = append(names, name)
	}
	sort.Strings(names)
	c.byWords = make(map[string]string, len(names))
	for _, name := range names {
		if key := wordKey(name); c.byWords[key] == "" {
			c.byWords[key] = name
		}
	}
}

// Endings that name a variant with the same context window: reasoning effort,
// quantization, fine-tune labels and build dates.
var variantSuffix = regexp.MustCompile(`-(?:xhigh|high|medium|low|minimal|thinking|latest|preview|free|tiered|value|fast|short|abliterated|uncensored|uncen|fp8|fp16|bf16|nvfp4|awq|gptq|int4|int8|[4-8]bit|\d{4}|\d{8})$`)

func (c *catalog) find(model string) (int, string) {
	name := normalize(model)
	for name != "" {
		for _, candidate := range []string{name, strings.TrimPrefix(name, "zai-")} {
			if context := c.Models[candidate]; context > 0 {
				return context, candidate
			}
			if match := c.byWords[wordKey(candidate)]; match != "" {
				return c.Models[match], match
			}
		}
		shorter := variantSuffix.ReplaceAllString(name, "")
		if shorter == name {
			break
		}
		name = shorter
	}
	return 0, ""
}

// RefreshCatalog downloads the public catalogs when the stored copy is older
// than CatalogMaxAge. The previous copy stays in use when a download fails.
func (s *Service) RefreshCatalog(ctx context.Context) error {
	s.load()
	s.mu.RLock()
	age := time.Since(s.catalog.FetchedAt)
	s.mu.RUnlock()
	if age < CatalogMaxAge {
		return nil
	}

	votes := map[string]map[int]int{}
	devErr := download(ctx, modelsDevURL, func(d *json.Decoder) error { return readModelsDev(d, votes) })
	routerModels := map[string]int{}
	routerErr := download(ctx, openRouterURL, func(d *json.Decoder) error { return readOpenRouter(d, routerModels) })
	if devErr != nil || routerErr != nil {
		// One catalog alone would drop models found through the other.
		return fmt.Errorf("models.dev: %v, openrouter: %v", devErr, routerErr)
	}

	next := catalog{FetchedAt: time.Now().UTC(), Models: make(map[string]int, len(votes))}
	for name, sizes := range votes {
		best, count := 0, 0
		for size, n := range sizes {
			if n > count || (n == count && size < best) {
				best, count = size, n
			}
		}
		next.Models[name] = best
	}
	for name, size := range routerModels {
		next.Models[name] = size
	}
	if len(next.Models) == 0 {
		return fmt.Errorf("the catalogs listed no models")
	}
	next.index()
	raw, err := json.Marshal(next)
	if err != nil {
		return err
	}
	if err := s.repo.SetKV(catalogScope, "v1", string(raw)); err != nil {
		return err
	}
	s.mu.Lock()
	s.catalog = next
	s.mu.Unlock()
	return nil
}

func download(ctx context.Context, url string, read func(*json.Decoder) error) error {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return read(json.NewDecoder(io.LimitReader(resp.Body, 64<<20)))
}

func readOpenRouter(d *json.Decoder, out map[string]int) error {
	var body struct {
		Data []struct {
			ID      string `json:"id"`
			Context int    `json:"context_length"`
		} `json:"data"`
	}
	if err := d.Decode(&body); err != nil {
		return err
	}
	for _, m := range body.Data {
		name := normalize(m.ID)
		if m.Context <= 0 || m.Context > MaxContext || name == "" {
			continue
		}
		// A ":free" listing can be smaller than the model itself.
		if m.Context > out[name] {
			out[name] = m.Context
		}
	}
	return nil
}

// readModelsDev reads one provider at a time: the file is several megabytes.
func readModelsDev(d *json.Decoder, votes map[string]map[int]int) error {
	if token, err := d.Token(); err != nil {
		return err
	} else if token != json.Delim('{') {
		return fmt.Errorf("unexpected format")
	}
	for d.More() {
		if _, err := d.Token(); err != nil {
			return err
		}
		var provider struct {
			Models map[string]struct {
				Limit struct {
					Context float64 `json:"context"`
				} `json:"limit"`
			} `json:"models"`
		}
		if err := d.Decode(&provider); err != nil {
			return err
		}
		for id, m := range provider.Models {
			name, size := normalize(id), int(m.Limit.Context)
			if size <= 0 || size > MaxContext || name == "" {
				continue
			}
			if votes[name] == nil {
				votes[name] = map[int]int{}
			}
			votes[name][size]++
		}
	}
	_, err := d.Token()
	return err
}
