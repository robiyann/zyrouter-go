package translator

import (
	"strings"
	"sync"
	"testing"
)

// NewStreamSessionKey must never return the same key twice within a process
// lifetime: a collision makes two live SSE streams share one translation
// state, interleaving their chunks into both clients' responses.
func TestNewStreamSessionKeyUniqueUnderConcurrency(t *testing.T) {
	const goroutines, perG = 100, 100

	var mu sync.Mutex
	seen := make(map[string]struct{}, goroutines*perG)
	var firstKeyVal string
	var wg sync.WaitGroup
	for g := 0; g < goroutines; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			local := make([]string, 0, perG)
			for i := 0; i < perG; i++ {
				local = append(local, NewStreamSessionKey())
			}
			mu.Lock()
			defer mu.Unlock()
			if firstKeyVal == "" {
				firstKeyVal = local[0]
			}
			for _, k := range local {
				if _, dup := seen[k]; dup {
					t.Errorf("duplicate session key %q", k)
					return
				}
				seen[k] = struct{}{}
			}
		}()
	}
	wg.Wait()
	if len(seen) != goroutines*perG {
		t.Fatalf("got %d unique keys, want %d", len(seen), goroutines*perG)
	}
	if !strings.HasPrefix(firstKeyVal, "stream-") {
		t.Fatalf("session key %q must keep the stream- prefix", firstKeyVal)
	}
}

// Two concurrent stream sessions must stay fully isolated: chunks translated
// under key A never influence the output of key B, even when interleaved.
func TestStreamSessionsIsolatedUnderInterleaving(t *testing.T) {
	const turns = 50
	run := func(key string, word string) string {
		var out strings.Builder
		for i := 0; i < turns; i++ {
			chunk := []byte(`data: {"id":"chatcmpl-x","object":"chat.completion.chunk","model":"m","choices":[{"index":0,"delta":{"content":"` + word + `"}}]}` + "\n\n")
			b, err := TranslateOpenAIToClaudeStreamSession(key, chunk)
			if err != nil {
				t.Fatalf("translate: %v", err)
			}
			out.Write(b)
		}
		out.Write(FinishAnthropicStream(key))
		ClearStreamState(key)
		return out.String()
	}

	var wg sync.WaitGroup
	results := make([]string, 2)
	wg.Add(2)
	go func() { defer wg.Done(); results[0] = run(NewStreamSessionKey(), "alpha") }()
	go func() { defer wg.Done(); results[1] = run(NewStreamSessionKey(), "beta") }()
	wg.Wait()

	for i, want := range []string{"alpha", "beta"} {
		got := results[i]
		if strings.Count(got, want) < turns {
			t.Fatalf("session %d: expected %d isolated %q chunks, got contaminated output", i, turns, want)
		}
		other := "beta"
		if want == "beta" {
			other = "alpha"
		}
		if strings.Contains(got, other) {
			t.Fatalf("session %d: leaked %q into %q stream", i, other, want)
		}
	}
}
