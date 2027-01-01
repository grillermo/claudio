// Package usage reads what the agents leave on disk about a run (Claude Code transcripts)
// and turns it into numbers for model.TaskRun. It only reads files; it never writes or
// deletes them. See docs/superpowers/specs/2026-12-23-task-run-statistics-design.md.
package usage

import "strings"

// contextWindows is each model's context window in tokens. Claude Code does not record it
// and the runner has no API key to ask the Models API, so it is a table (spec 3.4).
// Source: Anthropic model table (claude-api reference, cached 2026-11-03);
// claude-sonnet-5-6 from https://platform.claude.com/docs/en/models/sonnet-5-6/overview (2026-12-24);
// claude-opus-5-6 from https://platform.claude.com/docs/en/models/opus-5-6/overview (2027-01-01);
// claude-sonnet-5 and claude-opus-4-8 from
// https://platform.claude.com/docs/en/about-claude/models/overview (2027-01-01).
var contextWindows = map[string]int64{
	"claude-opus-5-5":   1_000_000,
	"claude-opus-5-6":   1_000_000,
	"claude-sonnet-5-5": 1_000_000,
	"claude-sonnet-5-6": 1_000_000,
	"claude-haiku-5-5":  1_000_000,
	"claude-fable-5-2":  1_000_000,
	"claude-sonnet-5":   1_000_000,
	"claude-opus-4-8":   1_000_000,
}

// ModelPrice is USD per million tokens. A 5 minute cache write costs 1.25x Input and a 1 hour
// write 2x Input (verified against Claude Code's own cost for task 521, spec 3.2).
type ModelPrice struct {
	Input, Output, CacheRead float64
	// CacheKnown is false when a model has no known cache-read price; a run with cache tokens
	// on such a model then has an unknown cost instead of a wrong one.
	CacheKnown bool
}

// prices, same source and date as contextWindows (spec 3.5); claude-sonnet-5-6 (2026-12-24),
// claude-opus-5-6 and claude-haiku-5-5 cache read (2027-01-01) from
// https://platform.claude.com/docs/en/about-claude/pricing. Haiku 5.5 uses its standard
// <=100K prompt tier ($0.10/$0.50/$0.01 per MTok; 5m write 1.25x = $0.125, 1h write 2x = $0.20).
// claude-sonnet-5 and claude-opus-4-8 are from the same page (2027-01-01).
var prices = map[string]ModelPrice{
	"claude-opus-5-5":   {Input: 4, Output: 20, CacheRead: 0.20, CacheKnown: true},
	"claude-opus-5-6":   {Input: 4, Output: 20, CacheRead: 0.20, CacheKnown: true},
	"claude-sonnet-5-5": {Input: 2, Output: 10, CacheRead: 0.10, CacheKnown: true},
	"claude-sonnet-5-6": {Input: 2, Output: 10, CacheRead: 0.10, CacheKnown: true},
	"claude-haiku-5-5":  {Input: 0.10, Output: 0.50, CacheRead: 0.01, CacheKnown: true},
	"claude-fable-5-2":  {Input: 8, Output: 40, CacheRead: 0.20, CacheKnown: true},
	"claude-sonnet-5":   {Input: 2, Output: 10, CacheRead: 0.20, CacheKnown: true},
	"claude-opus-4-8":   {Input: 5, Output: 25, CacheRead: 0.50, CacheKnown: true},
}

// lookup finds a model by exact id, or by id followed by a dated suffix ("-2026…") or Claude
// Code's context suffix ("[1m]").
func lookup[T any](table map[string]T, model string) (T, bool) {
	if v, ok := table[model]; ok {
		return v, true
	}
	for id, v := range table {
		if strings.HasPrefix(model, id+"-20") || strings.HasPrefix(model, id+"[") {
			return v, true
		}
	}
	var zero T
	return zero, false
}

// ContextWindow returns the model's context window in tokens, or 0 when unknown.
func ContextWindow(model string) int64 {
	w, _ := lookup(contextWindows, model)
	return w
}

// Price returns the model's price table entry.
func Price(model string) (ModelPrice, bool) { return lookup(prices, model) }

// Tokens is one model's usage, with cache writes split by lifetime because they price
// differently.
type Tokens struct {
	Input, Output, CacheRead, CacheWrite5m, CacheWrite1h int64
}

// Cost is the API-equivalent cost in USD of t on the model. ok is false when the model has
// no price or its cache price is unknown and t holds cache tokens.
func Cost(model string, t Tokens) (usd float64, ok bool) {
	p, found := Price(model)
	if !found {
		return 0, false
	}
	if !p.CacheKnown && t.CacheRead+t.CacheWrite5m+t.CacheWrite1h > 0 {
		return 0, false
	}
	usd = float64(t.Input)*p.Input +
		float64(t.Output)*p.Output +
		float64(t.CacheRead)*p.CacheRead +
		float64(t.CacheWrite5m)*1.25*p.Input +
		float64(t.CacheWrite1h)*2*p.Input
	return usd / 1_000_000, true
}
