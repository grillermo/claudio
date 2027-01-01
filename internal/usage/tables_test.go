package usage

import (
	"math"
	"testing"
)

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

func TestContextWindow(t *testing.T) {
	cases := map[string]int64{
		"claude-opus-5-5":             1_000_000,
		"claude-opus-5-6":             1_000_000,
		"claude-opus-5-6[1m]":         1_000_000,
		"claude-sonnet-5-5":           1_000_000,
		"claude-sonnet-5-6":           1_000_000,
		"claude-haiku-5-5":            1_000_000,
		"claude-sonnet-5":             1_000_000,
		"claude-opus-4-8":             1_000_000,
		"claude-fable-5-2":            1_000_000,
		"claude-opus-5-5-20261201":    1_000_000, // dated snapshot
		"claude-opus-5-5[1m]":         1_000_000, // Claude Code's suffix
		"gpt-5":                       0,
		"":                            0,
		"claude-opus-5-50-not-a-real": 0, // a longer id is not a prefix match
	}
	for model, want := range cases {
		if got := ContextWindow(model); got != want {
			t.Errorf("ContextWindow(%q) = %d, want %d", model, got, want)
		}
	}
}

// Task 521 (spec 3.2): the table must reproduce Claude Code's own totalCostUSD 1.2312022.
func TestCostReproducesTask521(t *testing.T) {
	got, ok := Cost("claude-opus-5-5", Tokens{Input: 56, Output: 15598, CacheRead: 1686771, CacheWrite1h: 72708})
	if !ok || !near(got, 1.2312022) {
		t.Fatalf("Cost = %v, %v; want 1.2312022, true", got, ok)
	}
}

func TestCostCacheWriteMultipliers(t *testing.T) {
	// Sonnet input $2/M: 5m write is 1.25x = $2.50/M, 1h write is 2x = $4/M.
	got, ok := Cost("claude-sonnet-5-5", Tokens{CacheWrite5m: 1_000_000, CacheWrite1h: 1_000_000})
	if !ok || !near(got, 6.5) {
		t.Fatalf("Cost = %v, %v; want 6.5, true", got, ok)
	}
}

// Claude Code 2.1.357 reported costUSD 0.105288 for this Sonnet 5.6 call (its modelUsage entry).
func TestCostSonnet56(t *testing.T) {
	got, ok := Cost("claude-sonnet-5-6", Tokens{Input: 2, Output: 4, CacheWrite1h: 26311})
	if !ok || !near(got, 0.105288) {
		t.Fatalf("Cost = %v, %v; want 0.105288, true", got, ok)
	}
	got, ok = Cost("claude-sonnet-5-6", Tokens{CacheRead: 1_000_000, CacheWrite5m: 1_000_000})
	if !ok || !near(got, 2.6) {
		t.Fatalf("cache cost = %v, %v; want 2.6, true", got, ok)
	}
}

func TestCostOpus56(t *testing.T) {
	// Opus 5.6: $4/M input, $20/M output, $0.20/M cache read, $5/M 5m write, $8/M 1h write.
	got, ok := Cost("claude-opus-5-6", Tokens{
		Input: 1_000_000, Output: 1_000_000, CacheRead: 1_000_000, CacheWrite5m: 1_000_000, CacheWrite1h: 1_000_000,
	})
	if !ok || !near(got, 37.20) {
		t.Fatalf("Cost(opus-5-6) = %v, %v; want 37.20, true", got, ok)
	}
	if got2, ok := Cost("claude-opus-5-6[1m]", Tokens{Input: 500_000}); !ok || !near(got2, 2.0) {
		t.Fatalf("Cost(opus-5-6[1m]) = %v, %v; want 2.0, true", got2, ok)
	}
}

func TestCostSonnet5AndOpus48(t *testing.T) {
	all := Tokens{Input: 1_000_000, Output: 1_000_000, CacheRead: 1_000_000, CacheWrite5m: 1_000_000, CacheWrite1h: 1_000_000}
	for model, want := range map[string]float64{
		"claude-sonnet-5": 2 + 10 + 0.20 + 2.50 + 4,
		"claude-opus-4-8": 5 + 25 + 0.50 + 6.25 + 10,
	} {
		if got, ok := Cost(model, all); !ok || !near(got, want) {
			t.Errorf("Cost(%s) = %v, %v; want %v, true", model, got, ok, want)
		}
	}
}

func TestCostHaiku55WithCache(t *testing.T) {
	// Haiku 5.5 (<=100K): $0.10/M input, $0.50/M output, $0.01/M cache read, $0.125/M 5m write, $0.20/M 1h write.
	got, ok := Cost("claude-haiku-5-5", Tokens{
		Input: 1_000_000, Output: 1_000_000, CacheRead: 1_000_000, CacheWrite5m: 1_000_000, CacheWrite1h: 1_000_000,
	})
	if !ok || !near(got, 0.935) {
		t.Fatalf("Cost(haiku-5-5 with cache) = %v, %v; want 0.935, true", got, ok)
	}
}

func TestCostUnknownWhenUnpriced(t *testing.T) {
	if _, ok := Cost("mystery-model", Tokens{Input: 1}); ok {
		t.Error("an unknown model must not be priced")
	}
	got, ok := Cost("claude-haiku-5-5", Tokens{Input: 1000, Output: 1000})
	if !ok || !near(got, 0.0006) {
		t.Errorf("haiku without cache = %v, %v; want 0.0006, true", got, ok)
	}
}
