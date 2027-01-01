package chat

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"zyrouter/backend/internal/log"
)

const (
	effortScope  = "effortRules"
	effortHeader = "X-Zyrouter-Effort"
	// A learned rule is checked again after this time: providers add levels.
	effortRuleTTL = 7 * 24 * time.Hour
	// After a changed effort did not help, leave the value alone for a while.
	effortClearedFor = 10 * time.Minute
	// A refusal that names no cause needs a second case before it becomes a rule.
	effortVotes = 2
)

var (
	effortLevels = []string{"none", "minimal", "low", "medium", "high", "xhigh", "max"}
	effortWord   = regexp.MustCompile(`\b(none|minimal|low|medium|high|xhigh|max)\b`)
	// What to try when the provider does not say which levels it has.
	effortGuess = map[string]string{"minimal": "low", "medium": "high", "xhigh": "high", "max": "high"}
)

// EffortRule replaces one reasoning effort for one provider and model.
type EffortRule struct {
	Model   string    `json:"model"` // "*" means every model of the provider
	From    string    `json:"from"`
	To      string    `json:"to"`
	Manual  bool      `json:"manual"`
	AddedAt time.Time `json:"addedAt"`
}

// effortBook remembers which efforts a provider's model refuses. Nothing here
// applies to another provider or model.
type effortBook struct {
	mu      sync.Mutex
	loaded  bool
	rules   map[effortKey]EffortRule
	works   map[effortKey]bool
	cleared map[effortKey]time.Time
	votes   map[effortKey]int
}

type effortKey struct{ provider, model, effort string }

func (k effortKey) String() string { return k.provider + "|" + k.effort + "|" + k.model }

// open loads the saved rules once. It needs the lock.
func (h *ChatHandler) openEffortBook() *effortBook {
	b := &h.efforts
	if b.loaded {
		return b
	}
	b.rules, b.works, b.cleared, b.votes = map[effortKey]EffortRule{}, map[effortKey]bool{}, map[effortKey]time.Time{}, map[effortKey]int{}
	b.loaded = true
	if h.Repo == nil {
		return b
	}
	saved, err := h.Repo.GetKVScope(effortScope)
	if err != nil {
		log.Warn("effort", "could not read the saved rules", "error", err)
		b.loaded = false
		return b
	}
	for key, value := range saved {
		var rule EffortRule
		provider, _, ok := strings.Cut(key, "|")
		if ok && json.Unmarshal([]byte(value), &rule) == nil {
			b.rules[effortKey{provider, rule.Model, rule.From}] = rule
		}
	}
	return b
}

func (b *effortBook) rule(provider, model, effort string) (EffortRule, bool) {
	for _, m := range []string{model, "*"} {
		if r, ok := b.rules[effortKey{provider, m, effort}]; ok && (r.Manual || time.Since(r.AddedAt) < effortRuleTTL) {
			return r, true
		}
	}
	return EffortRule{}, false
}

// applyEffortRule changes the effort when a rule covers it.
func (h *ChatHandler) applyEffortRule(provider, model string, body []byte) (out []byte, from, to string) {
	from = bodyEffort(body)
	if from == "" {
		return body, "", ""
	}
	h.efforts.mu.Lock()
	rule, ok := h.openEffortBook().rule(provider, model, from)
	h.efforts.mu.Unlock()
	if !ok || rule.To == from {
		return body, from, ""
	}
	return withEffort(body, rule.To), from, rule.To
}

// suspectEffort returns the body with another effort, when the one it has may be
// why the provider refuses it. An effort that already worked is no suspect.
func (h *ChatHandler) suspectEffort(provider, model string, body []byte) (out []byte, from, to string, ok bool) {
	from = bodyEffort(body)
	if to = effortGuess[from]; to == "" {
		return nil, "", "", false
	}
	h.efforts.mu.Lock()
	defer h.efforts.mu.Unlock()
	b, key := h.openEffortBook(), effortKey{provider, model, from}
	if _, ruled := b.rule(provider, model, from); ruled || b.works[key] || time.Now().Before(b.cleared[key]) {
		return nil, "", "", false
	}
	return withEffort(body, to), from, to, true
}

// fixEffort answers a 400 or 422: it returns the body with an effort the
// provider has, and how sure the refusal is about the effort.
func (h *ChatHandler) fixEffort(provider, model string, err error, body []byte) (out []byte, from, to string, votes int) {
	var ue *upstreamError
	if !errors.As(err, &ue) || ue == nil || (ue.StatusCode != http.StatusBadRequest && ue.StatusCode != http.StatusUnprocessableEntity) {
		return nil, "", "", 0
	}
	from = bodyEffort(body)
	if from == "" {
		return nil, "", "", 0
	}
	text := strings.ToLower(extractErrorText(ue.Body))
	if allowed := allowedEfforts(text, strings.Contains(strings.ToLower(string(ue.Body)), "effort")); len(allowed) > 0 && !slices.Contains(allowed, from) {
		to = nearestEffort(from, allowed)
		return withEffort(body, to), from, to, effortVotes
	}
	if names, _ := namedRejectedParams(err); len(names) > 0 {
		return nil, "", "", 0 // the field itself is refused; dropping it is the fix
	}
	out, from, to, ok := h.suspectEffort(provider, model, body)
	if !ok {
		return nil, "", "", 0
	}
	// The same account took the same request with only the effort changed.
	return out, from, to, effortVotes
}

// learnEffort records that a request refused with one effort worked with another.
func (h *ChatHandler) learnEffort(provider, model, from, to string, votes int) {
	h.efforts.mu.Lock()
	defer h.efforts.mu.Unlock()
	b, key := h.openEffortBook(), effortKey{provider, model, from}
	if b.votes[key] += votes; b.votes[key] < effortVotes {
		return
	}
	delete(b.votes, key)
	rule := EffortRule{Model: model, From: from, To: to, AddedAt: time.Now().UTC()}
	b.rules[key] = rule
	log.Info("effort", "learned a reasoning effort the provider refuses", "provider", provider, "model", model, "from", from, "to", to)
	if err := h.saveEffortRule(key, rule); err != nil {
		log.Warn("effort", "could not save the rule", "error", err)
	}
}

func (h *ChatHandler) saveEffortRule(key effortKey, rule EffortRule) error {
	raw, err := json.Marshal(rule)
	if err != nil || h.Repo == nil {
		return err
	}
	return h.Repo.SetKV(effortScope, key.String(), string(raw))
}

func (h *ChatHandler) effortWorked(provider, model, effort string) {
	if effort == "" {
		return
	}
	h.efforts.mu.Lock()
	h.openEffortBook().works[effortKey{provider, model, effort}] = true
	h.efforts.mu.Unlock()
}

// clearEffort notes that the effort was not why the request was refused.
func (h *ChatHandler) clearEffort(provider, model, effort string) {
	h.efforts.mu.Lock()
	h.openEffortBook().cleared[effortKey{provider, model, effort}] = time.Now().Add(effortClearedFor)
	h.efforts.mu.Unlock()
}

// EffortRules lists the rules of a provider.
func (h *ChatHandler) EffortRules(provider string) []EffortRule {
	h.efforts.mu.Lock()
	defer h.efforts.mu.Unlock()
	b, out := h.openEffortBook(), []EffortRule{}
	for key := range b.rules {
		if key.provider != provider {
			continue
		}
		if rule, ok := b.rule(provider, key.model, key.effort); ok && rule.Model == key.model {
			out = append(out, rule)
		}
	}
	slices.SortFunc(out, func(a, b EffortRule) int { return strings.Compare(a.Model+a.From, b.Model+b.From) })
	return out
}

// SetEffortRule adds a rule by hand, which never expires. An empty target
// removes the rule; the router may then learn a new one.
func (h *ChatHandler) SetEffortRule(provider, model, from, to string) error {
	if model == "" {
		model = "*"
	}
	if !slices.Contains(effortLevels, from) || (to != "" && !slices.Contains(effortLevels, to)) {
		return fmt.Errorf("effort must be one of %s", strings.Join(effortLevels, ", "))
	}
	h.efforts.mu.Lock()
	defer h.efforts.mu.Unlock()
	b, key := h.openEffortBook(), effortKey{provider, model, from}
	if to == "" {
		if err := h.Repo.DeleteKV(effortScope, key.String()); err != nil {
			return err
		}
		delete(b.rules, key)
		return nil
	}
	rule := EffortRule{Model: model, From: from, To: to, Manual: true, AddedAt: time.Now().UTC()}
	if err := h.saveEffortRule(key, rule); err != nil {
		return err
	}
	b.rules[key] = rule
	return nil
}

// allowedEfforts reads the levels from an answer such as "reasoning_effort must
// be one of: none, low, high". The answer may name the field outside its text.
func allowedEfforts(text string, aboutEffort bool) []string {
	if !aboutEffort {
		return nil
	}
	for _, marker := range []string{"one of", "supported values", "allowed values", "valid values", "expected"} {
		if _, list, ok := strings.Cut(text, marker); ok {
			return effortWord.FindAllString(list, -1)
		}
	}
	return nil
}

// nearestEffort prefers the stronger of two equally near levels. It never turns
// reasoning off, and picks max only when nothing else is left.
func nearestEffort(from string, allowed []string) string {
	at := slices.Index(effortLevels, from)
	best, bestScore := "", 1<<30
	for _, level := range allowed {
		i := slices.Index(effortLevels, level)
		score := 2 * max(i-at, at-i)
		if i < at {
			score++
		}
		switch level {
		case "max":
			score += 100
		case "none":
			score += 1000
		}
		if score < bestScore {
			best, bestScore = level, score
		}
	}
	return best
}

// effortPaths are the places a request can carry its effort in.
var effortPaths = [][]string{{"reasoning_effort"}, {"reasoning", "effort"}, {"output_config", "effort"}}

func bodyEffort(body []byte) string {
	if !bytes.Contains(body, []byte(`effort"`)) {
		return ""
	}
	var request struct {
		Effort    any `json:"reasoning_effort"`
		Reasoning any `json:"reasoning"`
		Output    any `json:"output_config"`
	}
	if json.Unmarshal(body, &request) != nil {
		return ""
	}
	for _, value := range []any{request.Effort, request.Reasoning, request.Output} {
		if nested, ok := value.(map[string]any); ok {
			value = nested["effort"]
		}
		if effort, ok := value.(string); ok && effort != "" {
			return strings.ToLower(effort)
		}
	}
	return ""
}

// withEffort changes every effort in the body and leaves the rest as it is.
func withEffort(body []byte, effort string) []byte {
	var request map[string]json.RawMessage
	if json.Unmarshal(body, &request) != nil {
		return body
	}
	value, _ := json.Marshal(effort)
	for _, path := range effortPaths {
		raw, ok := request[path[0]]
		if !ok {
			continue
		}
		if len(path) == 1 {
			request[path[0]] = value
			continue
		}
		var nested map[string]json.RawMessage
		if json.Unmarshal(raw, &nested) != nil || nested[path[1]] == nil {
			continue
		}
		nested[path[1]] = value
		if changed, err := json.Marshal(nested); err == nil {
			request[path[0]] = changed
		}
	}
	out, err := json.Marshal(request)
	if err != nil {
		return body
	}
	return out
}

var plainToken = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,48}$`)

// publicErrorDetail describes a refusal without anything a prompt could be in:
// the provider's own error codes, and the shape of the request.
func publicErrorDetail(status int, errBody, request []byte) string {
	var answer struct {
		Error struct {
			Type  any `json:"type"`
			Code  any `json:"code"`
			Param any `json:"param"`
		} `json:"error"`
	}
	_ = json.Unmarshal(errBody, &answer)
	var parts []string
	for _, v := range []any{answer.Error.Type, answer.Error.Code, answer.Error.Param} {
		if s, ok := v.(string); ok && plainToken.MatchString(s) && !slices.Contains(parts, s) {
			parts = append(parts, s)
		}
	}
	if effort := bodyEffort(request); slices.Contains(effortLevels, effort) {
		parts = append(parts, "effort "+effort)
	}
	var shape struct {
		Tools []json.RawMessage `json:"tools"`
	}
	_ = json.Unmarshal(request, &shape)
	parts = append(parts, fmt.Sprintf("%d tools", len(shape.Tools)), fmt.Sprintf("%d KB", (len(request)+1023)/1024))
	return fmt.Sprintf("HTTP %d (%s)", status, strings.Join(parts, ", "))
}
