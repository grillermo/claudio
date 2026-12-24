# Run Statistics, Phase 2: Claude Collection at Merge — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use subagent-driven-development (recommended) or executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** The runner reads a finished task's Claude Code transcript, turns it into a `model.TaskRun`, posts it to the server at merge time, and sends the agent, model and effort it launched with in the claim.

**Architecture:** A new pure-parsing package `internal/usage` (path key, session finder, transcript parser, context-window and price tables) does all the file reading. `internal/runner` gains a `launched` result from the launch functions (so the claim carries agent/model/effort), a `Client.PutTaskRuns` method, and a never-failing collection step inside `handleMerge`. `cmd/claudio-runner` gets the `-claude-config-dirs` flag.

**Tech Stack:** Go 1.27, stdlib only (`encoding/json`, `bufio`, `os`, `path/filepath`). No new dependencies. Tests are table or fixture based with `testing` and `httptest`.

**Spec:** `docs/superpowers/specs/2026-12-23-task-run-statistics-design.md`, sections 3.2, 3.4, 3.5, 6 (Claude parts), 11 and phase 2 of section 12.

---

## Scope and neighbouring plans

This plan owns only the Claude half of the runner side (spec phase 2).

| Owned by another plan | What this plan assumes from it |
|---|---|
| Phase 1 (server: schema, routes) | `model.TaskRun`, `model.TaskRunUsage`, `model.TransitionRequest.Agent/Model/Effort`, and `PUT /api/tasks/{id}/runs` taking `{"runs":[…]}` (see below) |
| Phase 3 (agy parser, sweep, backfill, `-agy-dir`, `stats-pending`, `{"none":true}`) | This plan skips agy tasks at merge with a log line; phase 3 replaces that skip. It reuses `usage.ParseClaudeSession`, `usage.FindClaudeSessions`, and `Runner.collectClaudeRuns` / `Client.PutTaskRuns` from here. |
| Phases 4 to 6 (aggregates, iOS, connector) | Nothing |

### Contracts assumed from phase 1 (verified in Task 0)

```go
// internal/model (spec section 5, JSON snake_case)
type TaskRunUsage struct {
	Model               string
	InputTokens         int64
	OutputTokens        int64
	CacheReadTokens     int64
	CacheWriteTokens    int64
	APICalls            int
	PeakContextTokens   int64
	CostUSD             *float64
}
type TaskRun struct { /* exactly as in spec section 5, including Usage []TaskRunUsage */ }

// TransitionRequest gains (json: agent, model, effort; all omitempty):
//   Agent, Model, Effort string
```

`PUT /api/tasks/{id}/runs` body is `{"runs":[TaskRun…]}`; this plan builds that body with a local struct, so it does not depend on the name of phase 1's request type. The server fills `model_requested` / `effort_requested` from the task row's `model` / `effort` (stored at claim); the runner leaves `ModelRequested` and `EffortRequested` empty. If phase 1 did not do that, say so in review: it is a one-line server change, not a runner one.

## Decisions made in this plan

- **Dedup by `message.id`, keeping the line with the largest `output_tokens`.** Claude writes one line per content block with the same usage; keeping the largest is safe if a streamed line was ever partial.
- **`isSidechain:true` lines inside the main file** count in the per-model usage rows but not in the headline `api_calls` / `peak_context_tokens` (spec D5).
- **A `cost-state` replaces the usage rows entirely** (it is authoritative and includes subagents and side calls), but each row keeps `api_calls` and `peak_context_tokens` from the transcript for the same model. Last `cost-state` wins.
- **Unsplit cache writes** (`cache_creation` object missing) are priced as 5 minute writes.
- **Cost from the price table is `nil` when any model is unpriced, or when a model without a known cache-read price (haiku) has cache tokens.** Spec 3.5 lists no cache rate for haiku; guessing would fake precision.
- **`ParseClaudeSession` returns `usage.ErrNoUsage`** when the file holds no model call and no `cost-state`; the runner treats it as "nothing to post".
- **agy tasks are skipped** at merge (tmux session starting with `agy-`).
- **Collection waits up to 10 s after the tmux kill** for `cost-state`, polling every 500 ms (`Runner.UsageWait`; negative disables the wait in tests).

## File structure

| File | Responsibility |
|---|---|
| `internal/usage/tables.go` (create) | `ContextWindow`, `Price`, `Tokens`, `Cost`. Sources in comments. One-line updates. |
| `internal/usage/paths.go` (create) | `ClaudeProjectKey`, `ParseDirList`, `ExpandDirs`, `FindClaudeSessions`. |
| `internal/usage/claude.go` (create) | `ParseClaudeSession` and its line types. |
| `internal/usage/tables_test.go`, `paths_test.go`, `claude_test.go` (create) | Tests. |
| `internal/usage/testdata/claude/*` (create) | JSONL fixtures. |
| `internal/runner/runner.go` (modify) | `launched`, `launchTaskInfo`, claim with agent/model/effort, collection in `handleMerge`, new `Runner` fields. |
| `internal/runner/agy.go` (modify) | `launchAgyWithSettings` returns `launched`. |
| `internal/runner/usage.go` (create) | `collectClaudeRuns`, `postRunsForMerge`. Keeps `runner.go` from growing. |
| `internal/runner/client.go` (modify) | `PutTaskRuns`. |
| `internal/runner/usage_test.go` (create) | Runner tests. |
| `cmd/claudio-runner/main.go` (modify) | `-claude-config-dirs`. |

---

### Task 0: Verify the phase 1 contracts exist

**Files:** none changed.

- [ ] **Step 1: Check the types**

Run:
```bash
go doc ./internal/model TaskRun | head -40
go doc ./internal/model TaskRunUsage | head -20
go doc ./internal/model TransitionRequest | grep -E "Agent|Model|Effort"
```
Expected: `TaskRun` with `Usage []TaskRunUsage`, `StartedAt, EndedAt time.Time`, `CostUSD *float64`, `APIDurationMS *int64`; `TransitionRequest` shows `Agent`, `Model`, `Effort` string fields.

- [ ] **Step 2: If any is missing, stop**

Phase 1 has not been merged into this branch. Do not recreate those types here (that would conflict with phase 1). Merge or rebase onto the branch that has phase 1, then rerun Step 1. Report the blocker through `complete_task` if it cannot be resolved.

---

### Task 1: Context window and price tables

**Files:**
- Create: `internal/usage/tables.go`
- Test: `internal/usage/tables_test.go`

- [ ] **Step 1: Write the failing test**

```go
package usage

import (
	"math"
	"testing"
)

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

func TestContextWindow(t *testing.T) {
	cases := map[string]int64{
		"claude-opus-5-5":             1_000_000,
		"claude-sonnet-5-5":           1_000_000,
		"claude-haiku-5-5":            1_000_000,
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

func TestCostUnknownWhenUnpriced(t *testing.T) {
	if _, ok := Cost("mystery-model", Tokens{Input: 1}); ok {
		t.Error("an unknown model must not be priced")
	}
	// Haiku has no known cache-read price (spec 3.5), so any cache token makes the cost unknown.
	if _, ok := Cost("claude-haiku-5-5", Tokens{Input: 10, CacheRead: 1}); ok {
		t.Error("haiku with cache tokens must be unknown")
	}
	got, ok := Cost("claude-haiku-5-5", Tokens{Input: 1000, Output: 1000})
	if !ok || !near(got, 0.0006) {
		t.Errorf("haiku without cache = %v, %v; want 0.0006, true", got, ok)
	}
}
```

- [ ] **Step 2: Run to verify it fails**

Run: `go test ./internal/usage/ -run 'TestContextWindow|TestCost' -v`
Expected: FAIL (`undefined: ContextWindow`, package has no non-test files).

- [ ] **Step 3: Write the implementation**

```go
// Package usage reads what the agents leave on disk about a run (Claude Code transcripts)
// and turns it into numbers for model.TaskRun. It only reads files; it never writes or
// deletes them. See docs/superpowers/specs/2026-12-23-task-run-statistics-design.md.
package usage

import "strings"

// contextWindows is each model's context window in tokens. Claude Code does not record it
// and the runner has no API key to ask the Models API, so it is a table (spec 3.4).
// Source: Anthropic model table (claude-api reference, cached 2026-11-03).
var contextWindows = map[string]int64{
	"claude-opus-5-5":   1_000_000,
	"claude-sonnet-5-5": 1_000_000,
	"claude-haiku-5-5":  1_000_000,
	"claude-fable-5-2":  1_000_000,
}

// ModelPrice is USD per million tokens. A 5 minute cache write costs 1.25x Input and a 1 hour
// write 2x Input (verified against Claude Code's own cost for task 521, spec 3.2).
type ModelPrice struct {
	Input, Output, CacheRead float64
	// CacheKnown is false when the spec lists no cache-read price for the model (haiku); a run
	// with cache tokens on such a model then has an unknown cost instead of a wrong one.
	CacheKnown bool
}

// prices, same source and date as contextWindows (spec 3.5).
var prices = map[string]ModelPrice{
	"claude-opus-5-5":   {Input: 4, Output: 20, CacheRead: 0.20, CacheKnown: true},
	"claude-sonnet-5-5": {Input: 2, Output: 10, CacheRead: 0.10, CacheKnown: true},
	"claude-haiku-5-5":  {Input: 0.10, Output: 0.50, CacheKnown: false},
	"claude-fable-5-2":  {Input: 8, Output: 40, CacheRead: 0.20, CacheKnown: true},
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
```

- [ ] **Step 4: Run to verify it passes**

Run: `go test ./internal/usage/ -run 'TestContextWindow|TestCost' -v`
Expected: PASS (4 tests).

- [ ] **Step 5: Commit**

```bash
git add internal/usage/tables.go internal/usage/tables_test.go
git commit -m "usage: context window and price tables for the run statistics

Co-Authored-By: Claude Sonnet 5.5 <noreply@anthropic.com>"
```

---

### Task 2: Project key, directory list helpers

**Files:**
- Create: `internal/usage/paths.go`
- Test: `internal/usage/paths_test.go`

- [ ] **Step 1: Write the failing test**

```go
package usage

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestClaudeProjectKey(t *testing.T) {
	cases := map[string]string{
		"/home/grillermo/c/claudio/.worktrees/task-521": "-home-grillermo-c-claudio--worktrees-task-521",
		"/tmp/a b_c/d.e":                                "-tmp-a-b-c-d-e",
		"":                                              "",
	}
	for in, want := range cases {
		if got := ClaudeProjectKey(in); got != want {
			t.Errorf("ClaudeProjectKey(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestParseDirList(t *testing.T) {
	got := ParseDirList(" ~/.claude , ~/.local/share/claude-swap/sessions/* ,,/abs ", "/home/u")
	want := []string{"/home/u/.claude", "/home/u/.local/share/claude-swap/sessions/*", "/abs"}
	if !slices.Equal(got, want) {
		t.Fatalf("ParseDirList = %q, want %q", got, want)
	}
	if got := ParseDirList("", "/home/u"); len(got) != 0 {
		t.Fatalf("an empty list = %q, want none", got)
	}
}

func TestExpandDirs(t *testing.T) {
	root := t.TempDir()
	for _, d := range []string{"sessions/1-a", "sessions/2-b"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	os.WriteFile(filepath.Join(root, "sessions", "notes.txt"), nil, 0o644) // a file is not a config dir
	plain := filepath.Join(root, ".claude")                                  // does not exist: kept as is
	got := ExpandDirs([]string{plain, filepath.Join(root, "sessions", "*"), plain})
	want := []string{plain, filepath.Join(root, "sessions", "1-a"), filepath.Join(root, "sessions", "2-b")}
	if !slices.Equal(got, want) {
		t.Fatalf("ExpandDirs = %q, want %q", got, want)
	}
}
```

- [ ] **Step 2: Run to verify it fails**

Run: `go test ./internal/usage/ -run 'TestClaudeProjectKey|TestParseDirList|TestExpandDirs' -v`
Expected: FAIL (`undefined: ClaudeProjectKey`).

- [ ] **Step 3: Write the implementation**

```go
package usage

import (
	"os"
	"path/filepath"
	"strings"
)

// ClaudeProjectKey is the folder name Claude Code uses under <config dir>/projects/ for a
// working directory: every character that is not an ASCII letter or digit becomes "-".
// /home/u/c/app/.worktrees/task-5 -> -home-u-c-app--worktrees-task-5.
func ClaudeProjectKey(worktreePath string) string {
	var b strings.Builder
	for _, r := range worktreePath {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	return b.String()
}

// ParseDirList splits a comma separated list of directories (the -claude-config-dirs flag),
// trims blanks, drops empties and expands a leading "~" to home. Glob characters are kept;
// ExpandDirs resolves them when the dirs are used.
func ParseDirList(csv, home string) []string {
	var out []string
	for _, p := range strings.Split(csv, ",") {
		p = strings.TrimSpace(p)
		switch {
		case p == "":
			continue
		case p == "~":
			p = home
		case strings.HasPrefix(p, "~/"):
			p = filepath.Join(home, p[2:])
		}
		out = append(out, p)
	}
	return out
}

// ExpandDirs resolves glob patterns to the existing directories they match (claude-swap
// adds a sessions/<n>-<account> folder per login, so the set changes over time). A pattern
// without glob characters is kept as is, even if it does not exist yet. Duplicates are dropped.
func ExpandDirs(patterns []string) []string {
	var out []string
	seen := map[string]bool{}
	add := func(p string) {
		if !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	for _, p := range patterns {
		if !strings.ContainsAny(p, "*?[") {
			add(p)
			continue
		}
		matches, _ := filepath.Glob(p) // sorted; only a malformed pattern errors, and then there is nothing to add
		for _, m := range matches {
			if fi, err := os.Stat(m); err == nil && fi.IsDir() {
				add(m)
			}
		}
	}
	return out
}
```

- [ ] **Step 4: Run to verify it passes**

Run: `go test ./internal/usage/ -run 'TestClaudeProjectKey|TestParseDirList|TestExpandDirs' -v`
Expected: PASS (3 tests).

- [ ] **Step 5: Commit**

```bash
git add internal/usage/paths.go internal/usage/paths_test.go
git commit -m "usage: Claude project key and config-dir list helpers

Co-Authored-By: Claude Sonnet 5.5 <noreply@anthropic.com>"
```

---

### Task 3: Fixtures and `ParseClaudeSession`

**Files:**
- Create: `internal/usage/testdata/claude/nocost.jsonl`, `costed.jsonl`, `withsub/` (see below)
- Create: `internal/usage/claude.go`
- Test: `internal/usage/claude_test.go`

Fixtures are usage-only: no prompt, message or tool content (spec section 10 and 11). Field names are the real ones seen in a Claude Code 2.1.346 transcript: `custom-title.customTitle`, `agent-name.agentName`, `assistant.message.{id,model,usage}`, `api-request.params.output_config.effort`, `cost-state.modelUsage`.

- [ ] **Step 1: Create the fixtures**

`internal/usage/testdata/claude/nocost.jsonl` (exactly these lines; no `cost-state`; session id is the file name):

```
{"type":"custom-title","customTitle":"claude-task-9-demo","sessionId":"s1"}
{"type":"agent-name","agentName":"claude-task-9-demo","sessionId":"s1"}
{"type":"api-request","sessionId":"s1","timestamp":"2026-12-22T10:00:00.000Z","querySource":"repl_main_thread","params":{"model":"claude-opus-5-5","output_config":{"effort":"high"}}}
{"type":"api-request","sessionId":"s1","timestamp":"2026-12-22T10:00:01.000Z","querySource":"generate_session_title","params":{"model":"claude-haiku-5-5","output_config":{"effort":"low"}}}
{"type":"assistant","isSidechain":false,"timestamp":"2026-12-22T10:00:05.000Z","message":{"model":"claude-opus-5-5","id":"msg_A","usage":{"input_tokens":10,"output_tokens":1000,"output_tokens_details":{"thinking_tokens":200},"cache_read_input_tokens":50000,"cache_creation_input_tokens":10000,"cache_creation":{"ephemeral_5m_input_tokens":0,"ephemeral_1h_input_tokens":10000}}}}
{"type":"assistant","isSidechain":false,"timestamp":"2026-12-22T10:00:05.500Z","message":{"model":"claude-opus-5-5","id":"msg_A","usage":{"input_tokens":10,"output_tokens":1000,"output_tokens_details":{"thinking_tokens":200},"cache_read_input_tokens":50000,"cache_creation_input_tokens":10000,"cache_creation":{"ephemeral_5m_input_tokens":0,"ephemeral_1h_input_tokens":10000}}}}
{"type":"api-request","sessionId":"s1","timestamp":"2026-12-22T10:00:50.000Z","querySource":"repl_main_thread","params":{"model":"claude-opus-5-5","output_config":{"effort":"medium"}}}
{"type":"assistant","isSidechain":false,"timestamp":"2026-12-22T10:01:00.000Z","message":{"model":"claude-opus-5-5","id":"msg_B","usage":{"input_tokens":6,"output_tokens":2000,"output_tokens_details":{"thinking_tokens":0},"cache_read_input_tokens":70000,"cache_creation_input_tokens":4000,"cache_creation":{"ephemeral_5m_input_tokens":0,"ephemeral_1h_input_tokens":4000}}}}
{"type":"assistant","isSidechain":false,"timestamp":"2026-12-22T10:01:10.000Z","message":{"model":"<synthetic>","id":"msg_syn","usage":{"input_tokens":99999,"output_tokens":99999,"cache_read_input_tokens":99999,"cache_creation_input_tokens":99999}}}
{"type":"assistant","isSidechain":true,"timestamp":"2026-12-22T10:01:30.000Z","message":{"model":"claude-sonnet-5-5","id":"msg_side","usage":{"input_tokens":5,"output_tokens":300,"cache_read_input_tokens":1000,"cache_creation_input_tokens":0}}}
{"type":"user","timestamp":"2026-12-22T10:01:40.000Z","message":"a plain string message, not an object with usage"}
{"type":"assistant","timestamp":"2026-12-22
```

The last line is deliberately cut off (a session still being written): the parser must skip it. Write the file with `printf` or an editor so that the final line has no closing and no trailing newline.

`internal/usage/testdata/claude/costed.jsonl`: the first 11 lines of `nocost.jsonl` (everything but the cut-off line), then:

```
{"type":"cost-state","sessionId":"s1","totalCostUSD":1.0,"totalAPIDuration":1,"modelUsage":{"claude-opus-5-5":{"inputTokens":1,"outputTokens":1,"thinkingTokens":0,"cacheReadInputTokens":1,"cacheCreationInputTokens":1,"costUSD":1.0}}}
{"type":"cost-state","sessionId":"s1","totalCostUSD":0.75,"totalAPIDuration":41216,"modelUsage":{"claude-opus-5-5":{"inputTokens":30,"outputTokens":3316,"thinkingTokens":809,"cacheReadInputTokens":578474,"cacheCreationInputTokens":42055,"costUSD":0.5},"claude-haiku-5-5":{"inputTokens":100,"outputTokens":50,"thinkingTokens":0,"cacheReadInputTokens":0,"cacheCreationInputTokens":0,"costUSD":0.25}}}
```

Subagent fixtures, a session `aaaaaaaa-0000-0000-0000-000000000001` with a subagent folder:

`internal/usage/testdata/claude/withsub/aaaaaaaa-0000-0000-0000-000000000001.jsonl`:
```
{"type":"custom-title","customTitle":"claude-task-3-sub","sessionId":"x"}
{"type":"assistant","isSidechain":false,"timestamp":"2026-12-22T11:00:00.000Z","message":{"model":"claude-opus-5-5","id":"msg_M","usage":{"input_tokens":1,"output_tokens":100,"cache_read_input_tokens":1000,"cache_creation_input_tokens":0}}}
```
`internal/usage/testdata/claude/withsub/aaaaaaaa-0000-0000-0000-000000000001/subagents/agent-a1.jsonl`:
```
{"type":"assistant","isSidechain":true,"timestamp":"2026-12-22T11:00:10.000Z","message":{"model":"claude-sonnet-5-5","id":"msg_S1","usage":{"input_tokens":2,"output_tokens":500,"cache_read_input_tokens":3000,"cache_creation_input_tokens":0}}}
{"type":"assistant","isSidechain":true,"timestamp":"2026-12-22T11:00:10.200Z","message":{"model":"claude-sonnet-5-5","id":"msg_S1","usage":{"input_tokens":2,"output_tokens":500,"cache_read_input_tokens":3000,"cache_creation_input_tokens":0}}}
```
`…/subagents/agent-a2.jsonl`:
```
{"type":"assistant","isSidechain":true,"timestamp":"2026-12-22T11:00:20.000Z","message":{"model":"claude-sonnet-5-5","id":"msg_S2","usage":{"input_tokens":3,"output_tokens":200,"cache_read_input_tokens":0,"cache_creation_input_tokens":100}}}
```
`…/subagents/agent-a1.meta.json`: `{"agentType":"implementer","model":"claude-sonnet-5-5"}` (must not be counted as a subagent).

- [ ] **Step 2: Write the failing tests**

```go
package usage

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func fixture(parts ...string) string {
	return filepath.Join(append([]string{"testdata", "claude"}, parts...)...)
}

func ts(t *testing.T, s string) time.Time {
	t.Helper()
	v, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// nocost.jsonl has no cost-state, a duplicated message id, a <synthetic> line, a sidechain
// line, a non-object message and a cut-off last line. Costs are priced from the table.
func TestParseClaudeSessionWithoutCostState(t *testing.T) {
	run, err := ParseClaudeSession(fixture("nocost.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if run.Agent != "claude" || run.Source != "claude-transcript" || run.SourceRef != "nocost" || run.Complete {
		t.Errorf("identity wrong: %+v", run)
	}
	if run.Model != "claude-opus-5-5" || run.Effort != "medium" || run.ContextWindow != 1_000_000 {
		t.Errorf("model/effort/window = %q %q %d (effort is the last main-thread api-request, not the title one)", run.Model, run.Effort, run.ContextWindow)
	}
	// Main thread: msg_A once (deduplicated) and msg_B. Peak = 6+70000+4000.
	if run.APICalls != 2 || run.PeakContextTokens != 74006 || run.Subagents != 0 {
		t.Errorf("calls/peak/subagents = %d %d %d, want 2 74006 0", run.APICalls, run.PeakContextTokens, run.Subagents)
	}
	// Totals are opus (16 / 3000 / 120000 / 14000) plus the sidechain sonnet line (5 / 300 / 1000 / 0).
	if run.InputTokens != 21 || run.OutputTokens != 3300 || run.ThinkingTokens != 200 ||
		run.CacheReadTokens != 121000 || run.CacheWriteTokens != 14000 {
		t.Errorf("totals wrong: %+v", run)
	}
	if len(run.Usage) != 2 {
		t.Fatalf("usage rows = %+v, want opus and sonnet (and no <synthetic>)", run.Usage)
	}
	opus, sonnet := run.Usage[0], run.Usage[1] // sorted by model id: opus < sonnet
	if opus.Model != "claude-opus-5-5" || opus.InputTokens != 16 || opus.OutputTokens != 3000 ||
		opus.CacheReadTokens != 120000 || opus.CacheWriteTokens != 14000 || opus.APICalls != 2 || opus.PeakContextTokens != 74006 {
		t.Errorf("opus row wrong: %+v", opus)
	}
	if sonnet.Model != "claude-sonnet-5-5" || sonnet.InputTokens != 5 || sonnet.APICalls != 1 || sonnet.PeakContextTokens != 1005 {
		t.Errorf("sonnet row wrong: %+v", sonnet)
	}
	// opus 0.196064 + sonnet 0.00311 (see spec 3.5 prices; every cache write is 1h = 2x input).
	if run.CostUSD == nil || !near(*run.CostUSD, 0.199174) || run.CostSource != "price-table" || run.APIDurationMS != nil {
		t.Errorf("cost = %v %q, want 0.199174 price-table", run.CostUSD, run.CostSource)
	}
	if !run.StartedAt.Equal(ts(t, "2026-12-22T10:00:00Z")) || !run.EndedAt.Equal(ts(t, "2026-12-22T10:01:40Z")) {
		t.Errorf("window = %v .. %v", run.StartedAt, run.EndedAt)
	}
}

// costed.jsonl is nocost.jsonl plus two cost-state lines; the last one wins and replaces the
// usage rows (it includes models that appear in no transcript, like haiku), keeping the
// transcript's call counts and peaks.
func TestParseClaudeSessionCostStateWins(t *testing.T) {
	run, err := ParseClaudeSession(fixture("costed.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if run.Source != "claude-cost-state" || !run.Complete || run.CostSource != "claude-code" {
		t.Errorf("source/complete/cost source = %q %v %q", run.Source, run.Complete, run.CostSource)
	}
	if run.CostUSD == nil || !near(*run.CostUSD, 0.75) || run.APIDurationMS == nil || *run.APIDurationMS != 41216 {
		t.Errorf("cost/api duration = %v %v, want 0.75 / 41216", run.CostUSD, run.APIDurationMS)
	}
	if run.InputTokens != 130 || run.OutputTokens != 3366 || run.ThinkingTokens != 809 ||
		run.CacheReadTokens != 578474 || run.CacheWriteTokens != 42055 {
		t.Errorf("totals wrong: %+v", run)
	}
	if len(run.Usage) != 2 || run.Usage[0].Model != "claude-haiku-5-5" || run.Usage[1].Model != "claude-opus-5-5" {
		t.Fatalf("usage rows = %+v, want haiku and opus only (cost-state is authoritative)", run.Usage)
	}
	haiku, opus := run.Usage[0], run.Usage[1]
	if haiku.APICalls != 0 || haiku.PeakContextTokens != 0 || haiku.CostUSD == nil || !near(*haiku.CostUSD, 0.25) {
		t.Errorf("haiku row wrong: %+v", haiku)
	}
	if opus.InputTokens != 30 || opus.APICalls != 2 || opus.PeakContextTokens != 74006 || opus.CostUSD == nil || !near(*opus.CostUSD, 0.5) {
		t.Errorf("opus row wrong: %+v", opus)
	}
	if run.APICalls != 2 || run.PeakContextTokens != 74006 || run.Model != "claude-opus-5-5" {
		t.Errorf("headline wrong: %+v", run)
	}
}

func TestParseClaudeSessionSubagents(t *testing.T) {
	run, err := ParseClaudeSession(fixture("withsub", "aaaaaaaa-0000-0000-0000-000000000001.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if run.Subagents != 2 {
		t.Errorf("subagents = %d, want 2 (the .meta.json is not one)", run.Subagents)
	}
	// Headline is the main thread only; subagent contexts are separate.
	if run.APICalls != 1 || run.PeakContextTokens != 1001 {
		t.Errorf("headline calls/peak = %d %d, want 1 1001", run.APICalls, run.PeakContextTokens)
	}
	if len(run.Usage) != 2 {
		t.Fatalf("usage = %+v", run.Usage)
	}
	sonnet := run.Usage[1]
	// msg_S1 once (deduplicated) + msg_S2: in 5, out 700, cache read 3000, cache write 100 (unsplit, so 5m).
	if sonnet.Model != "claude-sonnet-5-5" || sonnet.InputTokens != 5 || sonnet.OutputTokens != 700 ||
		sonnet.CacheReadTokens != 3000 || sonnet.CacheWriteTokens != 100 || sonnet.APICalls != 2 || sonnet.PeakContextTokens != 3002 {
		t.Errorf("sonnet row wrong: %+v", sonnet)
	}
	if !run.EndedAt.Equal(ts(t, "2026-12-22T11:00:20Z")) {
		t.Errorf("ended = %v, want the last subagent event", run.EndedAt)
	}
}

func TestParseClaudeSessionEmptyFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "e.jsonl")
	os.WriteFile(p, []byte(`{"type":"custom-title","customTitle":"x"}`+"\n"), 0o644)
	if _, err := ParseClaudeSession(p); !errors.Is(err, ErrNoUsage) {
		t.Fatalf("err = %v, want ErrNoUsage", err)
	}
	if _, err := ParseClaudeSession(filepath.Join(t.TempDir(), "missing.jsonl")); err == nil || errors.Is(err, ErrNoUsage) {
		t.Fatalf("a missing file must be a plain error, got %v", err)
	}
}
```

- [ ] **Step 3: Run to verify they fail**

Run: `go test ./internal/usage/ -run TestParseClaudeSession -v`
Expected: FAIL (`undefined: ParseClaudeSession`, `ErrNoUsage`).

- [ ] **Step 4: Write the implementation**

```go
package usage

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"claudio/internal/model"
)

// Values of model.TaskRun.Source and .CostSource written for Claude runs.
const (
	SourceClaudeCostState  = "claude-cost-state"
	SourceClaudeTranscript = "claude-transcript"
	CostSourceClaudeCode   = "claude-code"
	CostSourcePriceTable   = "price-table"
)

// ErrNoUsage means a transcript holds no model call and no cost-state: nothing to report yet.
var ErrNoUsage = errors.New("usage: the session has no model calls and no cost-state")

type claudeUsage struct {
	InputTokens   int64 `json:"input_tokens"`
	OutputTokens  int64 `json:"output_tokens"`
	OutputDetails struct {
		Thinking int64 `json:"thinking_tokens"`
	} `json:"output_tokens_details"`
	CacheRead     int64 `json:"cache_read_input_tokens"`
	CacheCreation int64 `json:"cache_creation_input_tokens"`
	CacheSplit    struct {
		M5 int64 `json:"ephemeral_5m_input_tokens"`
		H1 int64 `json:"ephemeral_1h_input_tokens"`
	} `json:"cache_creation"`
}

type claudeMessage struct {
	ID    string       `json:"id"`
	Model string       `json:"model"`
	Usage *claudeUsage `json:"usage"`
}

type costStateModel struct {
	InputTokens    int64   `json:"inputTokens"`
	OutputTokens   int64   `json:"outputTokens"`
	ThinkingTokens int64   `json:"thinkingTokens"`
	CacheRead      int64   `json:"cacheReadInputTokens"`
	CacheCreation  int64   `json:"cacheCreationInputTokens"`
	CostUSD        float64 `json:"costUSD"`
}

type costState struct {
	TotalCostUSD     float64                   `json:"totalCostUSD"`
	TotalAPIDuration int64                     `json:"totalAPIDuration"`
	ModelUsage       map[string]costStateModel `json:"modelUsage"`
}

// claudeLine is the part of a transcript line the parser reads. Message stays raw: only
// "assistant" lines carry an object there ("user" lines may carry a string).
type claudeLine struct {
	Type        string          `json:"type"`
	Timestamp   string          `json:"timestamp"`
	IsSidechain bool            `json:"isSidechain"`
	QuerySource string          `json:"querySource"`
	Params      *struct {
		OutputConfig *struct {
			Effort string `json:"effort"`
		} `json:"output_config"`
	} `json:"params"`
	Message json.RawMessage `json:"message"`
	costState
}

type claudeCall struct {
	model string
	usage claudeUsage
	main  bool // counts in the run's headline (main thread of the main file)
}

func (c claudeCall) context() int64 {
	return c.usage.InputTokens + c.usage.CacheRead + c.usage.CacheCreation
}

type claudeFile struct {
	calls       []claudeCall // deduplicated by message id
	effort      string       // effort of the last main-thread api-request
	first, last time.Time
	costState   *costState // the last cost-state line
}

// readClaudeFile streams one JSONL transcript. A line that does not parse (a session still
// being written ends mid-line) is skipped.
func readClaudeFile(path string, main bool) (*claudeFile, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	out := &claudeFile{}
	byID := map[string]int{}
	r := bufio.NewReaderSize(f, 1<<20)
	for {
		line, err := r.ReadBytes('\n')
		if len(bytes.TrimSpace(line)) > 0 {
			out.addLine(line, main, byID)
		}
		if err == io.EOF {
			return out, nil
		}
		if err != nil {
			return nil, err
		}
	}
}

func (f *claudeFile) addLine(line []byte, main bool, byID map[string]int) {
	var l claudeLine
	if json.Unmarshal(line, &l) != nil {
		return
	}
	if t, err := time.Parse(time.RFC3339Nano, l.Timestamp); err == nil {
		if f.first.IsZero() || t.Before(f.first) {
			f.first = t
		}
		if t.After(f.last) {
			f.last = t
		}
	}
	switch l.Type {
	case "assistant":
		var m claudeMessage
		if json.Unmarshal(l.Message, &m) != nil || m.Usage == nil || m.Model == "" || m.Model == "<synthetic>" {
			return
		}
		call := claudeCall{model: m.Model, usage: *m.Usage, main: main && !l.IsSidechain}
		if m.ID == "" {
			f.calls = append(f.calls, call)
			return
		}
		if i, seen := byID[m.ID]; seen {
			if call.usage.OutputTokens > f.calls[i].usage.OutputTokens {
				f.calls[i] = call
			}
			return
		}
		byID[m.ID] = len(f.calls)
		f.calls = append(f.calls, call)
	case "api-request":
		if main && l.QuerySource == "repl_main_thread" && l.Params != nil && l.Params.OutputConfig != nil && l.Params.OutputConfig.Effort != "" {
			f.effort = l.Params.OutputConfig.Effort
		}
	case "cost-state":
		if main {
			cs := l.costState
			f.costState = &cs
		}
	}
}

type modelAcc struct {
	in, out, think, cacheRead, w5, w1, calls, peak int64
}

// ParseClaudeSession turns one Claude Code session transcript (and its subagents/ folder)
// into a model.TaskRun with its per-model usage rows. It reads numbers only: no message
// content is kept. The caller sets nothing else; the server numbers Attempt.
func ParseClaudeSession(path string) (model.TaskRun, error) {
	main, err := readClaudeFile(path, true)
	if err != nil {
		return model.TaskRun{}, err
	}
	calls := append([]claudeCall(nil), main.calls...)
	first, last := main.first, main.last
	subagents := 0
	subDir := filepath.Join(strings.TrimSuffix(path, ".jsonl"), "subagents")
	if entries, err := os.ReadDir(subDir); err == nil {
		for _, e := range entries {
			if e.IsDir() || !strings.HasPrefix(e.Name(), "agent-") || !strings.HasSuffix(e.Name(), ".jsonl") {
				continue
			}
			sub, err := readClaudeFile(filepath.Join(subDir, e.Name()), false)
			if err != nil {
				continue
			}
			subagents++
			calls = append(calls, sub.calls...)
			if !sub.first.IsZero() && (first.IsZero() || sub.first.Before(first)) {
				first = sub.first
			}
			if sub.last.After(last) {
				last = sub.last
			}
		}
	}
	if len(calls) == 0 && main.costState == nil {
		return model.TaskRun{}, ErrNoUsage
	}
	if first.IsZero() {
		if fi, err := os.Stat(path); err == nil {
			first, last = fi.ModTime(), fi.ModTime()
		}
	}

	accs := map[string]*modelAcc{}
	mainCalls := map[string]int{}
	run := model.TaskRun{
		Agent:     model.AgentClaude,
		Source:    SourceClaudeTranscript,
		SourceRef: strings.TrimSuffix(filepath.Base(path), ".jsonl"),
		Effort:    main.effort,
		Subagents: subagents,
		StartedAt: first,
		EndedAt:   last,
	}
	for _, c := range calls {
		a := accs[c.model]
		if a == nil {
			a = &modelAcc{}
			accs[c.model] = a
		}
		w5, w1 := c.usage.CacheSplit.M5, c.usage.CacheSplit.H1
		if w5+w1 == 0 {
			w5 = c.usage.CacheCreation // unsplit writes are priced as 5 minute writes
		}
		a.in += c.usage.InputTokens
		a.out += c.usage.OutputTokens
		a.think += c.usage.OutputDetails.Thinking
		a.cacheRead += c.usage.CacheRead
		a.w5 += w5
		a.w1 += w1
		a.calls++
		a.peak = max(a.peak, c.context())
		if c.main {
			mainCalls[c.model]++
			run.APICalls++
			run.PeakContextTokens = max(run.PeakContextTokens, c.context())
		}
	}
	for _, name := range sortedKeys(accs) {
		if run.Model == "" || mainCalls[name] > mainCalls[run.Model] {
			run.Model = name
		}
	}

	priced := true
	var total float64
	for _, name := range sortedKeys(accs) {
		a := accs[name]
		row := model.TaskRunUsage{
			Model: name, InputTokens: a.in, OutputTokens: a.out, CacheReadTokens: a.cacheRead,
			CacheWriteTokens: a.w5 + a.w1, APICalls: int(a.calls), PeakContextTokens: a.peak,
		}
		if usd, ok := Cost(name, Tokens{Input: a.in, Output: a.out, CacheRead: a.cacheRead, CacheWrite5m: a.w5, CacheWrite1h: a.w1}); ok {
			row.CostUSD = &usd
			total += usd
		} else {
			priced = false
		}
		run.Usage = append(run.Usage, row)
		run.ThinkingTokens += a.think
	}
	if priced && len(run.Usage) > 0 {
		run.CostUSD, run.CostSource = &total, CostSourcePriceTable
	}

	if cs := main.costState; cs != nil {
		applyCostState(&run, cs)
	}
	sumUsageRows(&run)
	run.ContextWindow = ContextWindow(run.Model)
	return run, nil
}

// applyCostState replaces the run's usage rows with Claude Code's own totals (they include
// subagents and background calls such as title generation), keeping each model's call count
// and peak context from the transcript.
func applyCostState(run *model.TaskRun, cs *costState) {
	prev := map[string]model.TaskRunUsage{}
	for _, u := range run.Usage {
		prev[u.Model] = u
	}
	run.Usage = nil
	run.ThinkingTokens = 0
	for _, name := range sortedKeys(cs.ModelUsage) {
		m := cs.ModelUsage[name]
		cost := m.CostUSD
		run.Usage = append(run.Usage, model.TaskRunUsage{
			Model: name, InputTokens: m.InputTokens, OutputTokens: m.OutputTokens,
			CacheReadTokens: m.CacheRead, CacheWriteTokens: m.CacheCreation,
			APICalls: prev[name].APICalls, PeakContextTokens: prev[name].PeakContextTokens, CostUSD: &cost,
		})
		run.ThinkingTokens += m.ThinkingTokens
	}
	total, dur := cs.TotalCostUSD, cs.TotalAPIDuration
	run.CostUSD, run.CostSource = &total, CostSourceClaudeCode
	run.APIDurationMS = &dur
	run.Source = SourceClaudeCostState
	run.Complete = true
	if run.Model == "" { // cost-state only: the model that wrote the most output
		var best int64 = -1
		for _, u := range run.Usage {
			if u.OutputTokens > best {
				run.Model, best = u.Model, u.OutputTokens
			}
		}
	}
}

// sumUsageRows sets the run's token columns to the sums of its usage rows (spec section 5).
func sumUsageRows(run *model.TaskRun) {
	run.InputTokens, run.OutputTokens, run.CacheReadTokens, run.CacheWriteTokens = 0, 0, 0, 0
	for _, u := range run.Usage {
		run.InputTokens += u.InputTokens
		run.OutputTokens += u.OutputTokens
		run.CacheReadTokens += u.CacheReadTokens
		run.CacheWriteTokens += u.CacheWriteTokens
	}
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
```

Notes for the implementer: `claudeLine` embeds `costState` so the `cost-state` fields (`totalCostUSD`, `totalAPIDuration`, `modelUsage`) decode from the same line; a json embedded struct's promoted fields decode at the top level. `go vet` may flag the unused parameter shadowing of `main` (a variable named `main` inside package `usage` is legal; rename to `mainFile` if the linter complains).

- [ ] **Step 5: Run to verify they pass**

Run: `go test ./internal/usage/ -run TestParseClaudeSession -v`
Expected: PASS (4 tests). If the cost assertion is off by a rounding error, re-check the fixture numbers against the comments before touching the tolerance (`near` uses 1e-9).

- [ ] **Step 6: Commit**

```bash
git add internal/usage/claude.go internal/usage/claude_test.go internal/usage/testdata
git commit -m "usage: parse a Claude Code transcript into a TaskRun

Dedupes by message id, skips synthetic calls, folds in subagent files and
prefers the session's own cost-state, falling back to the price table.

Co-Authored-By: Claude Sonnet 5.5 <noreply@anthropic.com>"
```

---

### Task 4: `FindClaudeSessions`

**Files:**
- Modify: `internal/usage/paths.go` (append)
- Test: `internal/usage/paths_test.go` (append)

- [ ] **Step 1: Write the failing test** (append to `paths_test.go`; add imports `time` and `strings`)

```go
// writeSession writes a transcript whose head is the given custom title (omitted when "")
// and a first event at ts (omitted when "").
func writeSession(t *testing.T, cfg, worktree, id, title, ts string) string {
	t.Helper()
	dir := filepath.Join(cfg, "projects", ClaudeProjectKey(worktree))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	if title != "" {
		b.WriteString(`{"type":"custom-title","customTitle":"` + title + `"}` + "\n")
		b.WriteString(`{"type":"agent-name","agentName":"` + title + `"}` + "\n")
	}
	if ts != "" {
		b.WriteString(`{"type":"api-request","timestamp":"` + ts + `"}` + "\n")
	}
	p := filepath.Join(dir, id+".jsonl")
	if err := os.WriteFile(p, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestFindClaudeSessionsMatchesByTitleAcrossConfigDirs(t *testing.T) {
	const wt = "/w/c/app/.worktrees/task-9"
	a, b := t.TempDir(), t.TempDir() // two claude-swap slots
	mine1 := writeSession(t, a, wt, "s1", "claude-task-9-app-task-9", "2026-12-22T10:00:00Z")
	mine2 := writeSession(t, b, wt, "s2", "claude-task-9-app-task-9", "2026-12-22T12:00:00Z") // resumed on another account
	writeSession(t, a, wt, "other", "claude-task-10-app-task-10", "2026-12-22T10:00:00Z")      // a reused worktree path
	// A subagent folder and a non-jsonl file next to the sessions are not sessions.
	os.MkdirAll(filepath.Join(a, "projects", ClaudeProjectKey(wt), "s1", "subagents"), 0o755)
	os.WriteFile(filepath.Join(a, "projects", ClaudeProjectKey(wt), "notes.txt"), nil, 0o644)

	got := FindClaudeSessions([]string{a, b, filepath.Join(t.TempDir(), "missing")}, wt, "claude-task-9-app-task-9", time.Time{}, time.Time{})
	if !slices.Equal(got, []string{mine1, mine2}) {
		t.Fatalf("got %q, want %q", got, []string{mine1, mine2})
	}
}

func TestFindClaudeSessionsFallsBackToTheTimeWindow(t *testing.T) {
	const wt = "/w/c/app/.worktrees/task-9"
	cfg := t.TempDir()
	inside := writeSession(t, cfg, wt, "inside", "", "2026-12-22T10:03:00Z")
	writeSession(t, cfg, wt, "before", "", "2026-12-22T09:00:00Z")                         // an older run in the same path
	writeSession(t, cfg, wt, "after", "", "2026-12-22T14:00:00Z")                          // a newer one
	writeSession(t, cfg, wt, "titled-other", "claude-task-10-app-task-10", "2026-12-22T10:03:00Z") // another task's: never a fallback
	since := time.Date(2026, 12, 22, 10, 5, 0, 0, time.UTC) // 2 minutes after "inside" began: the 5 minute grace covers it
	until := time.Date(2026, 12, 22, 11, 0, 0, 0, time.UTC)

	got := FindClaudeSessions([]string{cfg}, wt, "claude-task-9-app-task-9", since, until)
	if !slices.Equal(got, []string{inside}) {
		t.Fatalf("got %q, want only %q", got, inside)
	}
}

func TestFindClaudeSessionsPrefersTitleOverWindow(t *testing.T) {
	const wt = "/w/c/app/.worktrees/task-9"
	cfg := t.TempDir()
	titled := writeSession(t, cfg, wt, "titled", "claude-task-9-app-task-9", "2026-01-01T00:00:00Z") // far outside any window
	writeSession(t, cfg, wt, "untitled", "", "2026-12-22T10:03:00Z")
	since := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)

	got := FindClaudeSessions([]string{cfg}, wt, "claude-task-9-app-task-9", since, since.Add(time.Hour))
	if !slices.Equal(got, []string{titled}) {
		t.Fatalf("got %q, want only the titled session %q", got, titled)
	}
}
```

- [ ] **Step 2: Run to verify it fails**

Run: `go test ./internal/usage/ -run TestFindClaudeSessions -v`
Expected: FAIL (`undefined: FindClaudeSessions`).

- [ ] **Step 3: Write the implementation** (append to `paths.go`; add imports `bufio`, `bytes`, `encoding/json`, `io`, `sort`, `time`)

```go
// headLines is how many lines of a transcript FindClaudeSessions reads to learn its title and
// first timestamp. The title lines are among the first ten.
const headLines = 200

// timeGrace is how long before a task's start a transcript may begin and still be the task's.
const timeGrace = 5 * time.Minute

// sessionHead returns a transcript's title (the custom-title or agent-name Claude Code writes,
// equal to the tmux session) and the time of its first event. Either may be zero.
func sessionHead(path string) (title string, first time.Time) {
	f, err := os.Open(path)
	if err != nil {
		return "", time.Time{}
	}
	defer f.Close()
	r := bufio.NewReaderSize(f, 1<<20)
	for range headLines {
		line, err := r.ReadBytes('\n')
		if len(bytes.TrimSpace(line)) > 0 {
			var l struct {
				CustomTitle string `json:"customTitle"`
				AgentName   string `json:"agentName"`
				Timestamp   string `json:"timestamp"`
			}
			if json.Unmarshal(line, &l) == nil {
				if title == "" {
					title = l.CustomTitle
				}
				if title == "" {
					title = l.AgentName
				}
				if first.IsZero() {
					if t, err := time.Parse(time.RFC3339Nano, l.Timestamp); err == nil {
						first = t
					}
				}
			}
		}
		if (title != "" && !first.IsZero()) || err == io.EOF || err != nil {
			break
		}
	}
	return title, first
}

// FindClaudeSessions lists the session transcripts of a task, across every config dir
// (claude-swap keeps one per account, so a task can span several). A session belongs to the
// task when its title equals the task's tmux session. If none does, sessions with no title
// whose first event falls in [since-5m, until] are used instead (a zero until is open ended),
// which guards against a reused worktree path. A session titled for another task is never
// taken. The result is sorted.
func FindClaudeSessions(configDirs []string, worktreePath, tmuxSession string, since, until time.Time) []string {
	key := ClaudeProjectKey(worktreePath)
	var titled, untitled []string
	for _, dir := range configDirs {
		projectDir := filepath.Join(dir, "projects", key)
		entries, err := os.ReadDir(projectDir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".jsonl") {
				continue
			}
			path := filepath.Join(projectDir, e.Name())
			title, first := sessionHead(path)
			switch {
			case title == "":
				if !first.IsZero() && !first.Before(since.Add(-timeGrace)) && (until.IsZero() || !first.After(until)) {
					untitled = append(untitled, path)
				}
			case title == tmuxSession:
				titled = append(titled, path)
			}
		}
	}
	out := titled
	if len(out) == 0 {
		out = untitled
	}
	sort.Strings(out)
	return out
}
```

(The `err == io.EOF || err != nil` condition is just `err != nil`; write it that way and drop the `io` import.)

- [ ] **Step 4: Run to verify it passes**

Run: `go test ./internal/usage/ -v`
Expected: PASS for the whole package.

- [ ] **Step 5: Commit**

```bash
git add internal/usage/paths.go internal/usage/paths_test.go
git commit -m "usage: find a task's Claude sessions by title across config dirs

Co-Authored-By: Claude Sonnet 5.5 <noreply@anthropic.com>"
```

---

### Task 5: The claim carries agent, model and effort

**Files:**
- Modify: `internal/runner/runner.go` (`launchTask`, `launchClautonWithSettings`, `launchClauton`, `handleRun`)
- Modify: `internal/runner/agy.go` (`launchAgy`, `launchAgyWithSettings`)
- Test: `internal/runner/usage_test.go` (create)

Design: a `launched` value comes back from the launch functions. `launchTask` keeps its `(string, error)` signature as a thin wrapper so the ~15 existing test call sites do not change; `handleRun` calls the new `launchTaskInfo`.

- [ ] **Step 1: Write the failing tests** (`internal/runner/usage_test.go`)

```go
package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"claudio/internal/model"
)

func TestLaunchTaskInfoReportsClaudeModelAndEffort(t *testing.T) {
	bin := t.TempDir()
	clauton := writeScript(t, filepath.Join(bin, "clauton"), "echo claude-task-7\n")
	r := &Runner{
		AgentCmd:   AgentCmdClauto,
		ClautonBin: clauton,
		TmuxBin:    fakeAgyTmux(t, bin, "none"),
		TaskModels: TaskModels{Plan: "opus", PlanEffort: "high", Execute: "sonnet"},
	}
	r.init()
	got, err := r.launchTaskInfo(context.Background(), t.TempDir(), "claudio/task-7", 7, model.TaskKindPlan, "plan it")
	if err != nil {
		t.Fatal(err)
	}
	want := launched{Session: "claude-task-7", Agent: model.AgentClaude, Model: "opus", Effort: "high"}
	if got != want {
		t.Fatalf("launched = %+v, want %+v", got, want)
	}
	// A kind with no override reports the agent's default as empty strings.
	got, err = r.launchTaskInfo(context.Background(), t.TempDir(), "claudio/task-8", 8, model.TaskKindTask, "do it")
	if err != nil || got.Model != "" || got.Effort != "" || got.Agent != model.AgentClaude {
		t.Fatalf("task kind launched = %+v, %v; want claude with no model or effort", got, err)
	}
}

func TestLaunchTaskInfoReportsAgyModelAndEffort(t *testing.T) {
	bin := t.TempDir()
	wt := filepath.Join(t.TempDir(), "task-7")
	os.MkdirAll(wt, 0o755)
	agy := writeScript(t, filepath.Join(bin, "agy"), "exit 0\n")
	r := &Runner{
		AgentCmd:      AgentCmdAgy,
		AgyBin:        agy,
		AgyTaskModel:  "gemini-4-neon-low",
		AgyTaskModels: AgyTaskModels{PlanModel: "gemini-4-neon", PlanEffort: "medium"},
		TmuxBin:       fakeAgyTmux(t, bin, "none"),
	}
	r.init()
	got, err := r.launchTaskInfo(context.Background(), wt, "claudio/task-7", 7, model.TaskKindPlan, "plan")
	if err != nil {
		t.Fatal(err)
	}
	if got.Agent != model.AgentAgy || got.Model != "gemini-4-neon" || got.Effort != "medium" || got.Session == "" {
		t.Fatalf("launched = %+v", got)
	}
}

// recordingProxy forwards to the real test API and keeps the request bodies it saw.
type recordingProxy struct {
	*httptest.Server
	mu     sync.Mutex
	bodies map[string][]byte // "METHOD path" -> last body
}

func newRecordingProxy(t *testing.T, upstream string) *recordingProxy {
	t.Helper()
	u, _ := url.Parse(upstream)
	rp := &recordingProxy{bodies: map[string][]byte{}}
	proxy := httputil.NewSingleHostReverseProxy(u)
	rp.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(body))
		rp.mu.Lock()
		rp.bodies[r.Method+" "+r.URL.Path] = body
		rp.mu.Unlock()
		proxy.ServeHTTP(w, r)
	}))
	t.Cleanup(rp.Close)
	return rp
}

func (rp *recordingProxy) body(key string) []byte {
	rp.mu.Lock()
	defer rp.mu.Unlock()
	return rp.bodies[key]
}

func TestHandleRunClaimCarriesAgentModelEffort(t *testing.T) {
	st, ts := newTestAPI(t)
	rp := newRecordingProxy(t, ts.URL)
	appsDir := t.TempDir()
	repo := filepath.Join(appsDir, "demo")
	os.MkdirAll(repo, 0o755)
	runGit(t, repo, "init", "-b", "main")
	runGit(t, repo, "config", "user.email", "test@example.com")
	runGit(t, repo, "config", "user.name", "Test")
	os.WriteFile(filepath.Join(repo, "README.md"), []byte("init\n"), 0o644)
	runGit(t, repo, "add", "README.md")
	runGit(t, repo, "commit", "-m", "init")

	bin := t.TempDir()
	clauton := writeScript(t, filepath.Join(bin, "clauton"), "echo claude-demo-task-1\n")
	task, _ := st.CreateTask(model.CreateTaskRequest{App: "demo", Title: "Work", Prompt: "do work"})
	st.ApplySuggestions("demo", model.SuggestionsRequest{})
	q := model.TaskStatusQueued
	st.UpdateTask(task.ID, model.UpdateTaskRequest{Status: &q})

	r := &Runner{
		Client:     NewClient(rp.URL, rp.Client()),
		AppsDir:    appsDir,
		Machine:    "pc",
		ClautonBin: clauton,
		TmuxBin:    fakeAgyTmux(t, bin, "none"),
		TaskModels: TaskModels{Execute: "sonnet", ExecuteEffort: "low"},
	}
	r.init()
	if err := r.handleRun(context.Background(), model.Task{ID: task.ID, App: "demo", Kind: model.TaskKindExecute, Prompt: "do work"}, nil, nil); err != nil {
		t.Fatal(err)
	}
	var claim model.TransitionRequest
	raw := rp.body("POST /api/tasks/" + itoa(task.ID) + "/transitions/claim")
	if err := json.Unmarshal(raw, &claim); err != nil {
		t.Fatalf("claim body %q: %v", raw, err)
	}
	if claim.Agent != "claude" || claim.Model != "sonnet" || claim.Effort != "low" || !strings.HasPrefix(claim.TmuxSession, "claude-") {
		t.Fatalf("claim = %+v, want agent claude, model sonnet, effort low", claim)
	}
}
```

Add a tiny helper at the bottom of the file (the test file has no other use for `strconv`):

```go
func itoa(n int64) string { return strconv.FormatInt(n, 10) }
```
and add `"strconv"` to the imports.

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./internal/runner/ -run 'TestLaunchTaskInfo|TestHandleRunClaimCarries' -v`
Expected: FAIL to compile (`undefined: launched`, `launchTaskInfo`).

- [ ] **Step 3: Implement in `runner.go`**

Add after the `Runner` struct:

```go
// launched is what a launch decided: the tmux session and what the agent was asked to run.
// Model and Effort are what was passed on the command line after vetting and fallback;
// "" means the agent's own default. They go to the server in the claim (run statistics).
type launched struct {
	Session string
	Agent   string // model.AgentClaude or model.AgentAgy
	Model   string
	Effort  string
}
```

Replace `launchTask` with:

```go
// launchTask starts the task's agent in its own tmux session and returns the session name.
func (r *Runner) launchTask(ctx context.Context, worktreePath, branch string, taskID int64, taskKind, prompt string) (string, error) {
	l, err := r.launchTaskInfo(ctx, worktreePath, branch, taskID, taskKind, prompt)
	return l.Session, err
}

// launchTaskInfo is launchTask plus the agent, model and effort the task was launched with.
func (r *Runner) launchTaskInfo(ctx context.Context, worktreePath, branch string, taskID int64, taskKind, prompt string) (launched, error) {
	var overrides model.ModelSettings
	if r.Client != nil {
		s, err := r.Client.ModelSettings(ctx)
		if err != nil {
			log.Printf("task #%d: fetch model settings failed (falling back to runner flags): %v", taskID, err)
		} else {
			overrides = s
		}
	}
	agent := r.pickAgent(ctx)
	log.Printf("task #%d: launching on %s", taskID, agent)
	if agent == AgentCmdAgy {
		return r.launchAgyWithSettings(ctx, worktreePath, branch, taskID, taskKind, prompt, overrides)
	}
	return r.launchClautonWithSettings(ctx, worktreePath, taskID, taskKind, prompt, overrides)
}

func (r *Runner) launchClauton(ctx context.Context, worktreePath string, taskID int64, taskKind, prompt string) (string, error) {
	l, err := r.launchClautonWithSettings(ctx, worktreePath, taskID, taskKind, prompt, model.ModelSettings{})
	return l.Session, err
}
```

Change `launchClautonWithSettings` to return `(launched, error)`. Its body stays the same except: every `return "", …` becomes `return launched{}, …`; in the model-rejection branch add `mdl = fallback` right after `r.recordModelWarning(...)` and before the second `r.runClauton` call, and make that call pass `mdl` instead of `fallback`; and the final return becomes:

```go
	return launched{Session: session, Agent: model.AgentClaude, Model: mdl, Effort: effort}, nil
```

In `handleRun`, replace the launch and claim:

```go
	prompt := ComposeTaskPrompt(task, upTasks, upQs)
	l, err := r.launchTaskInfo(ctx, wtPath, branch, task.ID, task.Kind, prompt)
	if err != nil {
		return r.failLaunch(ctx, task.ID, err)
	}
	session := l.Session
	_, err = r.Client.Fire(ctx, task.ID, triggerClaim, model.TransitionRequest{
		Actor:         actorRunner,
		RunnerMachine: r.Machine,
		WorktreePath:  wtPath,
		Branch:        branch,
		TmuxSession:   session,
		Agent:         l.Agent,
		Model:         l.Model,
		Effort:        l.Effort,
	})
```
(the rest of `handleRun` is unchanged and keeps using `session`).

- [ ] **Step 4: Implement in `agy.go`**

`launchAgy` becomes:

```go
func (r *Runner) launchAgy(ctx context.Context, worktreePath, branch string, taskID int64, taskKind, prompt string) (string, error) {
	l, err := r.launchAgyWithSettings(ctx, worktreePath, branch, taskID, taskKind, prompt, model.ModelSettings{})
	return l.Session, err
}
```
`launchAgyWithSettings` gets the return type `(launched, error)`; each `return "", …` becomes `return launched{}, …` (there are five: LookPath, launchPrompt, Abs, Marshal, and the tmux start), and the final return becomes:

```go
	return launched{Session: session, Agent: model.AgentAgy, Model: mdl, Effort: effort}, nil
```
(`mdl` and `effort` are already computed in that function before the tmux args are built.)

- [ ] **Step 5: Run the runner package tests**

Run: `go test ./internal/runner/ -count=1`
Expected: PASS, including every pre-existing `launchTask` test (the wrapper keeps their signature) and the three new ones. If `go vet` reports an unused `launchClauton`, it was already unused before this change; leave it.

- [ ] **Step 6: Commit**

```bash
git add internal/runner/runner.go internal/runner/agy.go internal/runner/usage_test.go
git commit -m "runner: send agent, model and effort in the claim

Run statistics need what each task was asked to run; the launch functions
now return it and handleRun forwards it.

Co-Authored-By: Claude Sonnet 5.5 <noreply@anthropic.com>"
```

---

### Task 6: `Client.PutTaskRuns`

**Files:**
- Modify: `internal/runner/client.go`
- Test: `internal/runner/usage_test.go` (append)

- [ ] **Step 1: Write the failing test** (append)

```go
func TestPutTaskRunsSendsTheRunsBody(t *testing.T) {
	var gotMethod, gotPath string
	var gotBody struct {
		Runs []model.TaskRun `json:"runs"`
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod, gotPath = r.Method, r.URL.Path
		json.NewDecoder(r.Body).Decode(&gotBody)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	c := NewClient(srv.URL, srv.Client())
	err := c.PutTaskRuns(context.Background(), 12, []model.TaskRun{{Agent: "claude", SourceRef: "abc", Model: "claude-opus-5-5"}})
	if err != nil {
		t.Fatal(err)
	}
	if gotMethod != http.MethodPut || gotPath != "/api/tasks/12/runs" || len(gotBody.Runs) != 1 || gotBody.Runs[0].SourceRef != "abc" {
		t.Fatalf("got %s %s %+v", gotMethod, gotPath, gotBody)
	}
}
```

- [ ] **Step 2: Run to verify it fails**

Run: `go test ./internal/runner/ -run TestPutTaskRuns -v`
Expected: FAIL (`c.PutTaskRuns undefined`).

- [ ] **Step 3: Implement** (append to `client.go`)

```go
// PutTaskRuns upserts a task's agent runs (PUT /api/tasks/{id}/runs). The server keys them by
// (task, source_ref), so posting the same session again replaces it.
func (c *Client) PutTaskRuns(ctx context.Context, taskID int64, runs []model.TaskRun) error {
	body := struct {
		Runs []model.TaskRun `json:"runs"`
	}{Runs: runs}
	return c.doJSON(ctx, http.MethodPut, fmt.Sprintf("/api/tasks/%d/runs", taskID), body, nil)
}
```

- [ ] **Step 4: Run to verify it passes**

Run: `go test ./internal/runner/ -run TestPutTaskRuns -v`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/runner/client.go internal/runner/usage_test.go
git commit -m "runner: client call to upsert a task's runs

Co-Authored-By: Claude Sonnet 5.5 <noreply@anthropic.com>"
```

---

### Task 7: Collect at merge, never failing the merge

**Files:**
- Create: `internal/runner/usage.go`
- Modify: `internal/runner/runner.go` (`Runner` fields, `handleMerge`)
- Test: `internal/runner/usage_test.go` (append)

- [ ] **Step 1: Write the failing tests** (append; add imports `time`, `claudio/internal/usage`)

```go
// copyFixture puts a usage testdata transcript where Claude Code would have written it for the worktree.
func copyFixture(t *testing.T, cfg, worktree, name, id string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "usage", "testdata", "claude", name))
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(cfg, "projects", usage.ClaudeProjectKey(worktree))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, id+".jsonl"), data, 0o644); err != nil {
		t.Fatal(err)
	}
}

// mergeStub answers every request with 200 and records them; PUT bodies are kept.
type mergeStub struct {
	*httptest.Server
	mu    sync.Mutex
	paths []string
	puts  []struct {
		Runs []model.TaskRun `json:"runs"`
	}
	putCode int // status for PUT /runs; 0 means 200
}

func newMergeStub(t *testing.T, putCode int) *mergeStub {
	t.Helper()
	s := &mergeStub{putCode: putCode}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.paths = append(s.paths, r.Method+" "+r.URL.Path)
		code := 200
		if r.Method == http.MethodPut {
			var b struct {
				Runs []model.TaskRun `json:"runs"`
			}
			json.NewDecoder(r.Body).Decode(&b)
			s.puts = append(s.puts, b)
			if s.putCode != 0 {
				code = s.putCode
			}
		}
		s.mu.Unlock()
		w.WriteHeader(code)
		if code == 200 {
			json.NewEncoder(w).Encode(model.Task{ID: 1, Status: "done"})
		}
	}))
	t.Cleanup(s.Close)
	return s
}

// mergeReadyRepo makes an app repo with a clean worktree branch so MergeAndCleanup succeeds.
func mergeReadyRepo(t *testing.T, taskID int64) (appsDir, wtPath, branch string) {
	t.Helper()
	appsDir = t.TempDir()
	repo := filepath.Join(appsDir, "demo")
	os.MkdirAll(repo, 0o755)
	runGit(t, repo, "init", "-b", "main")
	runGit(t, repo, "config", "user.email", "test@example.com")
	runGit(t, repo, "config", "user.name", "Test")
	os.WriteFile(filepath.Join(repo, "README.md"), []byte("init\n"), 0o644)
	runGit(t, repo, "add", "README.md")
	runGit(t, repo, "commit", "-m", "init")
	wtPath, branch, err := PrepareWorktree(context.Background(), repo, taskID)
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(wtPath, "result.txt"), []byte("done\n"), 0o644)
	runGit(t, wtPath, "add", "result.txt")
	runGit(t, wtPath, "commit", "-m", "task work")
	return appsDir, wtPath, branch
}

func TestHandleMergePostsClaudeRunsThenMerges(t *testing.T) {
	appsDir, wt, branch := mergeReadyRepo(t, 9)
	cfg := t.TempDir()
	copyFixture(t, cfg, wt, "costed.jsonl", "sess-1")
	srv := newMergeStub(t, 0)
	r := &Runner{
		Client: NewClient(srv.URL, srv.Client()), Machine: "pc", AppsDir: appsDir,
		TmuxBin: fakeAgyTmux(t, t.TempDir(), "none"), ClaudeConfigDirs: []string{cfg}, UsageWait: -1,
		active: map[int64]string{9: "claude-task-9-demo"},
	}
	task := model.Task{ID: 9, App: "demo", Branch: branch, WorktreePath: wt, TmuxSession: "claude-task-9-demo"}
	// costed.jsonl is titled claude-task-9-demo, matching the session name above.
	if err := r.handleMerge(context.Background(), task); err != nil {
		t.Fatal(err)
	}
	if len(srv.puts) != 1 || len(srv.puts[0].Runs) != 1 {
		t.Fatalf("PUTs = %+v, want one with one run", srv.puts)
	}
	run := srv.puts[0].Runs[0]
	if run.Agent != "claude" || run.SourceRef != "sess-1" || run.CostUSD == nil || *run.CostUSD != 0.75 {
		t.Fatalf("posted run = %+v", run)
	}
	// The runs are posted before the task is marked merged.
	want := []string{"PUT /api/tasks/9/runs", "POST /api/tasks/9/transitions/merged"}
	if len(srv.paths) != 2 || srv.paths[0] != want[0] || srv.paths[1] != want[1] {
		t.Fatalf("requests = %q, want %q", srv.paths, want)
	}
}

// mergeWith runs handleMerge for task 9 and returns the stub's request log.
func mergeWith(t *testing.T, cfgDirs func(wt string) []string, putCode int) *mergeStub {
	t.Helper()
	appsDir, wt, branch := mergeReadyRepo(t, 9)
	srv := newMergeStub(t, putCode)
	r := &Runner{
		Client: NewClient(srv.URL, srv.Client()), Machine: "pc", AppsDir: appsDir,
		TmuxBin: fakeAgyTmux(t, t.TempDir(), "none"), ClaudeConfigDirs: cfgDirs(wt), UsageWait: -1,
		active: map[int64]string{9: "claude-task-9-demo"},
	}
	task := model.Task{ID: 9, App: "demo", Branch: branch, WorktreePath: wt, TmuxSession: "claude-task-9-demo"}
	if err := r.handleMerge(context.Background(), task); err != nil {
		t.Fatalf("collection trouble must not fail the merge: %v", err)
	}
	return srv
}

func TestHandleMergeStillMergesWhenTheServerRejectsTheRuns(t *testing.T) {
	srv := mergeWith(t, func(wt string) []string {
		cfg := t.TempDir()
		copyFixture(t, cfg, wt, "costed.jsonl", "sess-1")
		return []string{cfg}
	}, 500)
	if last := srv.paths[len(srv.paths)-1]; last != "POST /api/tasks/9/transitions/merged" || len(srv.puts) != 1 {
		t.Fatalf("requests = %q, want the PUT attempted and the merge still reported last", srv.paths)
	}
}

func TestHandleMergeStillMergesWhenNoTranscriptExists(t *testing.T) {
	srv := mergeWith(t, func(string) []string { return []string{t.TempDir()} }, 0)
	if len(srv.puts) != 0 || srv.paths[len(srv.paths)-1] != "POST /api/tasks/9/transitions/merged" {
		t.Fatalf("requests = %q, want no PUT and the merge reported", srv.paths)
	}
}

func TestHandleMergeSkipsAgyTasks(t *testing.T) {
	appsDir, wt, branch := mergeReadyRepo(t, 9)
	srv := newMergeStub(t, 0)
	r := &Runner{
		Client: NewClient(srv.URL, srv.Client()), Machine: "pc", AppsDir: appsDir,
		TmuxBin: fakeAgyTmux(t, t.TempDir(), "none"), ClaudeConfigDirs: []string{t.TempDir()}, UsageWait: -1,
		active: map[int64]string{9: "agy-task-9"},
	}
	task := model.Task{ID: 9, App: "demo", Branch: branch, WorktreePath: wt, TmuxSession: "agy-task-9-demo"}
	if err := r.handleMerge(context.Background(), task); err != nil {
		t.Fatal(err)
	}
	if len(srv.puts) != 0 {
		t.Fatalf("an agy task must not post Claude runs, got %+v", srv.puts)
	}
}

func TestCollectClaudeRunsWaitsForTheCostState(t *testing.T) {
	cfg := t.TempDir()
	const wt = "/w/c/demo/.worktrees/task-9"
	copyFixture(t, cfg, wt, "nocost.jsonl", "sess-1") // no cost-state yet: Complete=false
	r := &Runner{ClaudeConfigDirs: []string{cfg}, UsageWait: 2 * time.Second}
	go func() {
		time.Sleep(700 * time.Millisecond) // Claude exits and writes its totals
		copyFixture(t, cfg, wt, "costed.jsonl", "sess-1")
	}()
	start := time.Now()
	runs := r.collectClaudeRuns(context.Background(), model.Task{ID: 9, WorktreePath: wt, TmuxSession: "claude-task-9-demo"}, time.Now())
	if len(runs) != 1 || !runs[0].Complete || runs[0].Source != "claude-cost-state" {
		t.Fatalf("runs = %+v, want the completed run", runs)
	}
	if time.Since(start) > 1900*time.Millisecond {
		t.Fatalf("took %v: it should stop waiting as soon as the run is complete", time.Since(start))
	}
}

func TestCollectClaudeRunsGivesUpAfterTheWait(t *testing.T) {
	cfg := t.TempDir()
	const wt = "/w/c/demo/.worktrees/task-9"
	copyFixture(t, cfg, wt, "nocost.jsonl", "sess-1")
	r := &Runner{ClaudeConfigDirs: []string{cfg}, UsageWait: 600 * time.Millisecond}
	runs := r.collectClaudeRuns(context.Background(), model.Task{ID: 9, WorktreePath: wt, TmuxSession: "claude-task-9-demo"}, time.Now())
	if len(runs) != 1 || runs[0].Complete {
		t.Fatalf("runs = %+v, want the incomplete run posted anyway", runs)
	}
}
```

Notes: `fakeAgyTmux(t, dir, "none")` is the existing helper from `agy_test.go`; it accepts every tmux call, including the `kill-session` that `handleMerge` makes. The two `costed.jsonl`/`nocost.jsonl` fixtures carry the title `claude-task-9-demo`, which is why the tasks above use that session name.

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./internal/runner/ -run 'TestHandleMerge|TestCollectClaudeRuns' -v`
Expected: FAIL to compile (`unknown field ClaudeConfigDirs`, `collectClaudeRuns`).

- [ ] **Step 3: Implement `internal/runner/usage.go`**

```go
package runner

import (
	"context"
	"errors"
	"log"
	"sort"
	"strings"
	"time"

	"claudio/internal/model"
	"claudio/internal/usage"
)

const (
	// defaultUsageWait is how long a merge waits, after killing the tmux session, for Claude
	// Code to write its closing cost-state line.
	defaultUsageWait = 10 * time.Second
	usagePoll        = 500 * time.Millisecond
)

// collectClaudeRuns reads the task's Claude sessions from the configured config dirs. until is
// the end of the window used to match sessions that carry no title. It waits up to UsageWait
// for every session to hold its cost-state, then returns what it has (runs without a
// cost-state have Complete=false and a price-table cost). It never fails: a session it cannot
// read is logged and left out.
func (r *Runner) collectClaudeRuns(ctx context.Context, task model.Task, until time.Time) []model.TaskRun {
	wait := r.UsageWait
	if wait == 0 {
		wait = defaultUsageWait
	}
	var since time.Time
	if task.StartedAt != nil {
		since = *task.StartedAt
	}
	deadline := time.Now().Add(max(wait, 0))
	for {
		runs, allComplete := r.readClaudeRuns(task, since, until)
		if allComplete || !time.Now().Before(deadline) {
			return runs
		}
		select {
		case <-ctx.Done():
			return runs
		case <-time.After(usagePoll):
		}
	}
}

func (r *Runner) readClaudeRuns(task model.Task, since, until time.Time) (runs []model.TaskRun, allComplete bool) {
	dirs := usage.ExpandDirs(r.ClaudeConfigDirs)
	allComplete = true
	for _, path := range usage.FindClaudeSessions(dirs, task.WorktreePath, task.TmuxSession, since, until) {
		run, err := usage.ParseClaudeSession(path)
		if errors.Is(err, usage.ErrNoUsage) {
			continue
		}
		if err != nil {
			log.Printf("task #%d: usage: read %s: %v", task.ID, path, err)
			continue
		}
		runs = append(runs, run)
		allComplete = allComplete && run.Complete
	}
	sort.Slice(runs, func(i, j int) bool { return runs[i].StartedAt.Before(runs[j].StartedAt) })
	return runs, allComplete && len(runs) > 0
}

// postRunsForMerge collects and posts a merged task's runs. Everything that can go wrong is
// logged and swallowed: statistics must never fail or delay a merge beyond UsageWait.
func (r *Runner) postRunsForMerge(ctx context.Context, task model.Task) {
	if r.Client == nil || len(r.ClaudeConfigDirs) == 0 || task.TmuxSession == "" {
		return
	}
	if strings.HasPrefix(task.TmuxSession, "agy-") {
		log.Printf("task #%d: usage: agy runs are collected by the sweep, not at merge", task.ID)
		return
	}
	runs := r.collectClaudeRuns(ctx, task, time.Now())
	if len(runs) == 0 {
		log.Printf("task #%d: usage: no Claude session found for %q", task.ID, task.TmuxSession)
		return
	}
	if err := r.Client.PutTaskRuns(ctx, task.ID, runs); err != nil {
		log.Printf("task #%d: usage: post %d run(s): %v", task.ID, len(runs), err)
	}
}
```

- [ ] **Step 4: Modify `runner.go`**

Add to the `Runner` struct, after `IdleTimeout`:

```go
	// ClaudeConfigDirs are the Claude Code config dirs (glob patterns allowed) searched for a
	// merged task's transcript; empty disables usage collection. UsageWait is how long a merge
	// waits for the session's closing cost-state (0 = 10 s, negative = do not wait).
	ClaudeConfigDirs []string
	UsageWait        time.Duration
```

In `handleMerge`, insert after the tmux kill and before the `merged` fire:

```go
	if task.TmuxSession != "" {
		r.tmuxKillSession(ctx, task.TmuxSession)
	}
	r.postRunsForMerge(ctx, task)
	_, ferr := r.fireOrMoved(ctx, task.ID, triggerMerged, model.TransitionRequest{Actor: actorRunner})
	return ferr
```

- [ ] **Step 5: Run the tests**

Run: `go test ./internal/runner/ -count=1`
Expected: PASS for the whole package (new tests plus every existing one: `TestRunnerLaunchAndAutoMergeEndToEnd` runs with no `ClaudeConfigDirs`, so collection is skipped there).

- [ ] **Step 6: Commit**

```bash
git add internal/runner/usage.go internal/runner/runner.go internal/runner/usage_test.go
git commit -m "runner: collect and post Claude run usage when a task merges

Waits up to 10 s for Claude's cost-state, never fails or blocks the merge
beyond that, and leaves agy tasks to the sweep.

Co-Authored-By: Claude Sonnet 5.5 <noreply@anthropic.com>"
```

---

### Task 8: `-claude-config-dirs` flag and final verification

**Files:**
- Modify: `cmd/claudio-runner/main.go`

- [ ] **Step 1: Add the flag** (next to the other flag definitions, after `agyBin`)

```go
	claudeConfigDirs := flag.String("claude-config-dirs",
		envDefault("CLAUDIO_CLAUDE_CONFIG_DIRS", "~/.claude,~/.local/share/claude-swap/sessions/*"),
		"comma separated Claude Code config dirs (globs allowed, ~ expanded) searched for a merged task's transcript, to record its token usage; empty disables; env CLAUDIO_CLAUDE_CONFIG_DIRS")
```

and in the `runner.Runner{…}` literal, add:

```go
		ClaudeConfigDirs: usage.ParseDirList(*claudeConfigDirs, home),
```
with `"claudio/internal/usage"` added to the imports. Include the dirs in the startup log line: append ` claude-config-dirs=%v` and `r.ClaudeConfigDirs` to the `log.Printf("claudio-runner starting: …")` call.

- [ ] **Step 2: Build, vet and run everything**

Run:
```bash
go build ./... && go vet ./internal/usage/ ./internal/runner/ ./cmd/claudio-runner/ && go test ./... -count=1
```
Expected: build and vet clean; all tests PASS.

- [ ] **Step 3: Check the flag is wired**

Run: `go run ./cmd/claudio-runner -h 2>&1 | grep -A1 claude-config-dirs`
Expected: the flag and its default `~/.claude,~/.local/share/claude-swap/sessions/*`.

- [ ] **Step 4: Check against a real finished session (manual, read-only, not committed)**

Pick a finished session on a machine that has them (the PC), e.g. `~/.claude/projects/-home-grillermo-c-claudio--worktrees-task-39/1c7cf06f-f40e-40f9-9aae-1022ec0503bf.jsonl`. Write a scratch test file `internal/usage/scratch_test.go` that calls `ParseClaudeSession` on that path and prints `CostUSD`, `OutputTokens` and `PeakContextTokens`, run it with `go test ./internal/usage/ -run Scratch -v`, and compare `CostUSD` with the `totalCostUSD` in the transcript's last `cost-state` line (`grep '"type":"cost-state"' <file> | tail -1`). They must be equal, and `Complete` must be true. Then delete the scratch file (`rm internal/usage/scratch_test.go`) so the tree stays clean; never commit a real transcript. Put the comparison in the `complete_task` summary.

- [ ] **Step 5: Commit and leave the tree clean**

```bash
git add cmd/claudio-runner/main.go
git commit -m "claudio-runner: -claude-config-dirs for run statistics

Co-Authored-By: Claude Sonnet 5.5 <noreply@anthropic.com>"
git status --short
```
Expected: `git status --short` prints nothing.

---

## Self-review

**Spec coverage (sections 3.2, 3.4, 3.5, 6, phase 2 of 12):**

| Requirement | Task |
|---|---|
| `ClaudeProjectKey` | 2 |
| `FindClaudeSessions` (title match across config dirs, time-window fallback, reused path guard) | 4 |
| `ParseClaudeSession` (dedup by id, synthetic skipped, main vs subagents, effort, cost-state last wins, price-table fallback, `complete`) | 3 |
| `ContextWindow`, `Price` tables with sources | 1 |
| Claim sends agent/model/effort; `launchTask` returns them | 5 |
| Collection in `handleMerge`, waits 10 s for cost-state, never fails the merge | 7 |
| `-claude-config-dirs` default `~/.claude,~/.local/share/claude-swap/sessions/*`, globbed | 2 (`ParseDirList`, `ExpandDirs`) and 8 |
| Fixture tests of section 11 (usage-only fixture reproducing task 521's price, duplicate id, synthetic, subagent folder, no cost-state, two cost-states, other task in same dir, claim test, `handleMerge` posts and still merges when collection fails) | 1 (521 price), 3, 4, 5, 7 |
| Section 11 agy fixtures, store/API tests, `statsLoop` | Not here: phases 1 and 3 |

Gap noted on purpose: the section 11 fixture "a trimmed real transcript whose totals equal its cost-state (the task 521 numbers)" is covered as the price reproduction in `TestCostReproducesTask521` plus the hand-built fixtures, because task 521's real transcript is not in the repo and a faithful trim needs 27 calls. Task 8 Step 4 adds the manual real-data check.

**Placeholder scan:** none. Task 8 Step 4 is a manual comparison step with an explicit pass condition, not code left undone. Task 7 Step 1 notes an optional readability split of one table test.

**Type consistency:** `launched{Session, Agent, Model, Effort}` (Task 5) is what `handleRun` reads; `Runner.ClaudeConfigDirs []string` and `UsageWait time.Duration` (Task 7) are what `main.go` and the tests set; `collectClaudeRuns(ctx, task, until) []model.TaskRun` is called the same way in `postRunsForMerge` and the tests; `usage.ParseDirList(csv, home)`, `usage.ExpandDirs([]string)`, `usage.FindClaudeSessions(dirs, worktree, tmux, since, until)`, `usage.ParseClaudeSession(path)`, `usage.Cost`, `usage.Tokens`, `usage.ErrNoUsage` are defined before use.
