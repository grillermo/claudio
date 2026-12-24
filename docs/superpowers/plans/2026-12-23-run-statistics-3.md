# Run Statistics 3: agy Parser, Sweep and Backfill — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use subagent-driven-development (recommended) or executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Read agy's token usage from its SQLite files, and add a runner sweep (every 10 minutes) that collects statistics for every finished task that has none yet, which also backfills the ~365 tasks already run.

**Architecture:** `internal/usage` gains a pure agy reader (`FindAgyConversations`, `ParseAgyConversation`, `CollectAgy`) that decodes the `gen_metadata` protobuf blobs with `protowire` (no generated code) and opens agy's databases read-only. `internal/runner` gains `statsLoop`, which asks the server for `GET /api/runner/stats-pending`, collects each task's runs (agy via this plan, Claude via the parser from plan 2), and `PUT`s them back; a task with nothing on disk gets a `{"none":true}` mark so it leaves the pending list.

**Tech Stack:** Go 1.27, `google.golang.org/protobuf/encoding/protowire`, `modernc.org/sqlite` (already a dependency), `net/http/httptest` for runner tests.

**Spec:** `docs/superpowers/specs/2026-12-23-task-run-statistics-design.md` — sections 3.3, 6.1 (agy parts), 6.2 steps 3 and 4, and phase 3 of section 12.

---

## Scope and neighbours

**This plan owns**

- `internal/usage/agy.go`, `internal/usage/agyproto.go` and the test helper package `internal/usage/usagetest`.
- `internal/runner/stats.go` (sweep, backfill, the "none" mark), three `Client` methods, two `Runner` fields, the `statsLoop` start in `Run`.
- `cmd/claudio-runner`: the `-agy-dir` flag (and `-claude-config-dirs` only if plan 2 did not add it).

**Other plans own (this plan only consumes them)**

| Owner | Name | Used here |
|---|---|---|
| Plan 1 (server: schema, routes) | `model.TaskRun`, `model.TaskRunUsage` (spec §5), `PUT /api/tasks/{id}/runs` with `{"runs":[…]}` or `{"none":true}`, `tasks.agent/model/effort` | the types and the PUT route |
| Plan 1 / a server plan | **`GET /api/runner/stats-pending?machine=&limit=`** (spec §6.2 step 3 puts its server side in phase 3, but it needs `internal/api` and `internal/store`, which are outside this plan's files) | the route; runner tests fake it with `httptest` |
| Plan 2 (Claude collection) | `usage.FindClaudeSessions`, `usage.ParseClaudeSession` (spec §6.1 signatures), `Runner.ClaudeConfigDirs`, flag `-claude-config-dirs` | the Claude half of the sweep |

If the stats-pending route does not exist on the server when this plan ships, `statsLoop` logs one HTTP 404 line per 10 minutes and does nothing else; nothing breaks.

**Not in this plan:** merge-time collection (plan 2), aggregate routes, iOS, connector.

## File structure

| File | Responsibility |
|---|---|
| `internal/usage/usagetest/agy.go` (create) | Test-only helpers: build a fake agy data dir (summaries DB + conversation DBs with `protowire` blobs). Imports no claudio package. |
| `internal/usage/agyproto.go` (create) | Decode one `gen_metadata` blob into an `agyCall`; field-lookup helpers; `effortFromModel`. |
| `internal/usage/agy.go` (create) | `openReadOnly`, `FindAgyConversations`, `ParseAgyConversation`, `CollectAgy`, `ErrNoUsage`. |
| `internal/usage/agy_test.go` (create) | Tests for the above. |
| `internal/runner/client.go` (modify) | `StatsPending`, `PutTaskRuns`, `MarkNoRuns`. |
| `internal/runner/stats.go` (create) | `collectTaskRuns`, `Sweep`, `sweepAll`, `statsLoop`. |
| `internal/runner/stats_test.go` (create) | Sweep, backfill, none-mark and loop tests with a fake server. |
| `internal/runner/runner.go` (modify) | Fields `AgyDir`, `ClaudeConfigDirs` (if missing), `StatsInterval`; start `statsLoop` in `Run`. |
| `cmd/claudio-runner/main.go` (modify) | `-agy-dir` flag, wire `AgyDir`. |
| `README.md` (modify) | Mention `-agy-dir` in the runner flags line. |

## Facts about agy's files (verified on the PC, 2026-12-23)

Use these exact names; the tests in this plan build files with them.

- `<agy dir>/conversation_summaries.db`, table `conversation_summaries`: `conversation_id`, `workspace_uris` (JSON array, e.g. `["file:///home/grillermo/c/claudio/.worktrees/task-197"]`), `agent_name`, `parent_conversation_id` (`''` for a root), `last_modified_time` (datetime, text like `2026-12-22 19:28:24.587093672+00:00`).
- `<agy dir>/conversations/<conversation_id>.db`, table `gen_metadata(idx integer primary key, data blob, size integer)`: one blob per model call.
- Blob layout (`protoc --decode_raw` on real rows). Let `m` = field `1` of the blob (a message):

| Path | Meaning |
|---|---|
| `m.4.2` | uncached input tokens of the call |
| `m.4.3` | output tokens |
| `m.4.5` | cache-read tokens (absent on some calls) |
| `m.9.10.1` | context tokens in use after the call |
| `m.9.10.4` | context window (512000 for `gemini-4-neon`) |
| `m.19` | model id string (`gemini-4-neon`) |

  Summing `m.4.2` and `m.4.3` over task 197's 18 blobs gives input 91,988 and output 18,162, the numbers in spec §3.3.
- agy records no cost, no cache-write tokens and no start time. So `CostUSD` stays nil, `CacheWriteTokens` 0, and `StartedAt` is filled by the runner from the task row (Task 6).

---

### Task 0: Check what the other plans delivered

**Files:** none (read-only check)

- [ ] **Step 1: Confirm the model types exist**

Run:

```bash
grep -n "type TaskRun struct\|type TaskRunUsage struct" internal/model/*.go
```

Expected: both types are found. If not, plan 1 has not landed: stop and report; this plan cannot compile without them.

- [ ] **Step 2: Confirm the field names this plan uses**

This plan uses these fields (spec §5). Open the two structs and confirm each exists with a compatible type; if a name or type differs, adapt every use in this plan before starting.

`TaskRun`: `Agent, Source, SourceRef, Model, Effort string`; `InputTokens, OutputTokens, ThinkingTokens, CacheReadTokens, CacheWriteTokens, PeakContextTokens, ContextWindow int64`; `APICalls, Subagents int`; `CostUSD *float64`; `StartedAt, EndedAt time.Time`; `Complete bool`; `Usage []TaskRunUsage`.
`TaskRunUsage`: `Model string`; `InputTokens, OutputTokens, CacheReadTokens, CacheWriteTokens, PeakContextTokens int64`; `APICalls int`; `CostUSD *float64`.

- [ ] **Step 3: Confirm the Claude parser exists (plan 2)**

Run:

```bash
grep -rn "func FindClaudeSessions\|func ParseClaudeSession" internal/usage/
grep -n "ClaudeConfigDirs" internal/runner/runner.go cmd/claudio-runner/main.go
```

Expected: `FindClaudeSessions(configDirs []string, worktreePath, tmuxSession string, since, until time.Time) []string` and `ParseClaudeSession(path string) (model.TaskRun, error)` are found. `Runner.ClaudeConfigDirs []string` may or may not exist yet; Task 6 adds it only if missing. If the two functions are missing, plan 2 has not landed: stop and report.

- [ ] **Step 4: Baseline**

Run: `go build ./... && go test ./internal/runner/ ./internal/usage/ 2>&1 | tail -5`
Expected: build succeeds, tests PASS.

---

### Task 1: protobuf dependency and the agy fixture helper

**Files:**
- Modify: `go.mod`, `go.sum`
- Create: `internal/usage/usagetest/agy.go`

- [ ] **Step 1: Add the dependency**

Run:

```bash
go get google.golang.org/protobuf@v1.36.12
```

Expected: `go.mod` gains `google.golang.org/protobuf v1.36.12` (`go mod tidy` in Step 3 moves it to the direct block).

- [ ] **Step 2: Write the helper**

Create `internal/usage/usagetest/agy.go`:

```go
// Package usagetest builds fake agy data directories for tests in internal/usage and
// internal/runner. It imports no claudio package, so both can use it.
package usagetest

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"google.golang.org/protobuf/encoding/protowire"
	_ "modernc.org/sqlite"
)

// Call is one model call as agy records it in gen_metadata.
type Call struct {
	Model     string
	In        uint64 // uncached input tokens (m.4.2)
	Out       uint64 // output tokens (m.4.3)
	CacheRead uint64 // cache-read tokens (m.4.5), omitted when 0
	Peak      uint64 // context tokens in use after the call (m.9.10.1)
	Window    uint64 // context window (m.9.10.4)
}

func varintField(b []byte, num protowire.Number, v uint64) []byte {
	b = protowire.AppendTag(b, num, protowire.VarintType)
	return protowire.AppendVarint(b, v)
}

func bytesField(b []byte, num protowire.Number, v []byte) []byte {
	b = protowire.AppendTag(b, num, protowire.BytesType)
	return protowire.AppendBytes(b, v)
}

// Blob encodes c the way agy's gen_metadata rows are laid out (see the plan's facts table).
func Blob(c Call) []byte {
	var usage []byte
	usage = varintField(usage, 2, c.In)
	usage = varintField(usage, 3, c.Out)
	if c.CacheRead > 0 {
		usage = varintField(usage, 5, c.CacheRead)
	}
	var limit []byte
	limit = varintField(limit, 1, c.Peak)
	limit = varintField(limit, 4, c.Window)
	ctxMsg := bytesField(nil, 10, limit)

	var inner []byte
	inner = bytesField(inner, 4, usage)
	inner = bytesField(inner, 9, ctxMsg)
	inner = bytesField(inner, 19, []byte(c.Model))
	return bytesField(nil, 1, inner)
}

// AgyDir is a fake agy data directory: conversation_summaries.db and conversations/.
type AgyDir struct{ Dir string }

// NewAgyDir creates an empty one under t.TempDir().
func NewAgyDir(t testing.TB) *AgyDir {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "conversations"), 0o755); err != nil {
		t.Fatal(err)
	}
	db := open(t, filepath.Join(dir, "conversation_summaries.db"))
	defer db.Close()
	exec(t, db, "CREATE TABLE conversation_summaries ("+
		"conversation_id text PRIMARY KEY, "+
		"workspace_uris text NOT NULL, "+
		"agent_name text NOT NULL DEFAULT '', "+
		"parent_conversation_id text NOT NULL DEFAULT '', "+
		"last_modified_time datetime NOT NULL)")
	return &AgyDir{Dir: dir}
}

// ConversationPath is where agy keeps conversation id's database.
func (d *AgyDir) ConversationPath(id string) string {
	return filepath.Join(d.Dir, "conversations", id+".db")
}

// Add registers conversation id (parent "" for a root) for worktree, last modified at
// modified (e.g. "2026-12-22 19:28:24.587093672+00:00"), and writes its gen_metadata rows:
// one per blob, in order. Pass raw []byte for a corrupt blob.
func (d *AgyDir) Add(t testing.TB, id, parent, worktree, modified string, blobs ...[]byte) {
	t.Helper()
	uris, err := json.Marshal([]string{"file://" + worktree})
	if err != nil {
		t.Fatal(err)
	}
	sum := open(t, filepath.Join(d.Dir, "conversation_summaries.db"))
	exec(t, sum, "INSERT INTO conversation_summaries "+
		"(conversation_id, workspace_uris, parent_conversation_id, last_modified_time) VALUES (?,?,?,?)",
		id, string(uris), parent, modified)
	sum.Close()

	conv := open(t, d.ConversationPath(id))
	defer conv.Close()
	exec(t, conv, "CREATE TABLE gen_metadata (idx integer, data blob, size integer NOT NULL DEFAULT 0, PRIMARY KEY (idx))")
	for i, b := range blobs {
		exec(t, conv, "INSERT INTO gen_metadata (idx, data, size) VALUES (?,?,0)", i, b)
	}
}

func open(t testing.TB, path string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	return db
}

func exec(t testing.TB, db *sql.DB, q string, args ...any) {
	t.Helper()
	if _, err := db.Exec(q, args...); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}
```

- [ ] **Step 3: Verify it builds and tidy the module**

Run:

```bash
go mod tidy && go build ./... && go vet ./internal/usage/...
```

Expected: no output, exit 0. `git diff go.mod` shows `google.golang.org/protobuf` in the direct `require` block.

- [ ] **Step 4: Commit**

```bash
git add go.mod go.sum internal/usage/usagetest/agy.go
git commit -m "usage: fake agy data dir helper and the protobuf dependency

Co-Authored-By: Claude Sonnet 5.5 <noreply@anthropic.com>"
```

---

### Task 2: Decode gen_metadata and parse one conversation

**Files:**
- Create: `internal/usage/agyproto.go`
- Create: `internal/usage/agy.go`
- Test: `internal/usage/agy_test.go`

- [ ] **Step 1: Write the failing tests**

Create `internal/usage/agy_test.go`:

```go
package usage

import (
	"errors"
	"os"
	"testing"

	"claudio/internal/usage/usagetest"
)

const agyTime = "2026-12-22 19:28:24.587093672+00:00"

func neon(in, out, cacheRead, peak uint64) []byte {
	return usagetest.Blob(usagetest.Call{Model: "gemini-4-neon", In: in, Out: out, CacheRead: cacheRead, Peak: peak, Window: 512000})
}

func TestParseAgyConversationSumsCallsAndSkipsBadBlobs(t *testing.T) {
	d := usagetest.NewAgyDir(t)
	d.Add(t, "c1", "", "/w/task-1", agyTime,
		neon(1000, 100, 500, 2000),
		[]byte{0xff, 0xff, 0xff},                // not protobuf at all
		[]byte{0x10, 0x01},                      // valid protobuf, but no usage message
		neon(200, 50, 1500, 3500),
		neon(300, 25, 0, 3000),
	)

	run, err := ParseAgyConversation(d.ConversationPath("c1"))
	if err != nil {
		t.Fatal(err)
	}
	if run.Agent != "agy" || run.Source != "agy-gen-metadata" || run.SourceRef != "c1" {
		t.Fatalf("identity = %q %q %q", run.Agent, run.Source, run.SourceRef)
	}
	if run.InputTokens != 1500 || run.OutputTokens != 175 || run.CacheReadTokens != 2000 || run.CacheWriteTokens != 0 {
		t.Fatalf("tokens in/out/cr/cw = %d/%d/%d/%d", run.InputTokens, run.OutputTokens, run.CacheReadTokens, run.CacheWriteTokens)
	}
	if run.APICalls != 3 || run.PeakContextTokens != 3500 || run.ContextWindow != 512000 {
		t.Fatalf("calls/peak/window = %d/%d/%d", run.APICalls, run.PeakContextTokens, run.ContextWindow)
	}
	if run.Model != "gemini-4-neon" || run.Effort != "" || run.CostUSD != nil || run.Complete {
		t.Fatalf("model/effort/cost/complete = %q %q %v %v", run.Model, run.Effort, run.CostUSD, run.Complete)
	}
	if len(run.Usage) != 1 || run.Usage[0].Model != "gemini-4-neon" || run.Usage[0].APICalls != 3 ||
		run.Usage[0].InputTokens != 1500 || run.Usage[0].PeakContextTokens != 3500 {
		t.Fatalf("usage = %+v", run.Usage)
	}
}

func TestParseAgyConversationMixedModelsMainModelHasMostCalls(t *testing.T) {
	d := usagetest.NewAgyDir(t)
	d.Add(t, "c1", "", "/w/task-1", agyTime,
		usagetest.Blob(usagetest.Call{Model: "claude-sonnet-5-5-medium", In: 10, Out: 5, Peak: 100, Window: 1000000}),
		neon(20, 6, 0, 200),
		neon(30, 7, 0, 300),
	)
	run, err := ParseAgyConversation(d.ConversationPath("c1"))
	if err != nil {
		t.Fatal(err)
	}
	if run.Model != "gemini-4-neon" {
		t.Fatalf("main model = %q, want the model with most calls", run.Model)
	}
	if len(run.Usage) != 2 || run.InputTokens != 60 || run.ContextWindow != 1000000 {
		t.Fatalf("usage rows %d, input %d, window %d", len(run.Usage), run.InputTokens, run.ContextWindow)
	}
}

func TestParseAgyConversationReadsEffortFromModelSuffix(t *testing.T) {
	d := usagetest.NewAgyDir(t)
	d.Add(t, "c1", "", "/w/task-1", agyTime,
		usagetest.Blob(usagetest.Call{Model: "claude-sonnet-5-5-medium", In: 1, Out: 1, Peak: 1, Window: 1}))
	run, err := ParseAgyConversation(d.ConversationPath("c1"))
	if err != nil {
		t.Fatal(err)
	}
	if run.Effort != "medium" {
		t.Fatalf("effort = %q, want medium", run.Effort)
	}
}

func TestParseAgyConversationNoUsableBlobs(t *testing.T) {
	d := usagetest.NewAgyDir(t)
	d.Add(t, "c1", "", "/w/task-1", agyTime, []byte{0xff, 0xff})
	if _, err := ParseAgyConversation(d.ConversationPath("c1")); !errors.Is(err, ErrNoUsage) {
		t.Fatalf("err = %v, want ErrNoUsage", err)
	}
}

func TestParseAgyConversationIsReadOnly(t *testing.T) {
	d := usagetest.NewAgyDir(t)
	d.Add(t, "c1", "", "/w/task-1", agyTime, neon(1, 1, 0, 1))
	path := d.ConversationPath("c1")
	before, _ := os.Stat(path)

	if _, err := ParseAgyConversation(path); err != nil {
		t.Fatal(err)
	}
	after, _ := os.Stat(path)
	if before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) {
		t.Fatalf("database changed: %v -> %v", before, after)
	}

	missing := d.ConversationPath("nope")
	if _, err := ParseAgyConversation(missing); err == nil {
		t.Fatal("a missing database must be an error")
	}
	if _, err := os.Stat(missing); err == nil {
		t.Fatal("a missing database must not be created")
	}
}

func TestEffortFromModel(t *testing.T) {
	for model, want := range map[string]string{
		"claude-sonnet-5-5-medium": "medium",
		"gemini-4-neon-high":       "high",
		"gemini-4-neon":            "",
		"gemini-4-neon-xhigh":      "xhigh",
		"":                         "",
	} {
		if got := effortFromModel(model); got != want {
			t.Errorf("effortFromModel(%q) = %q, want %q", model, got, want)
		}
	}
}
```

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./internal/usage/ -run 'Agy|Effort' 2>&1 | head -20`
Expected: build FAIL: `undefined: ParseAgyConversation`, `ErrNoUsage`, `effortFromModel`.

- [ ] **Step 3: Write the protobuf decoder**

Create `internal/usage/agyproto.go`:

```go
package usage

import (
	"slices"
	"strings"

	"google.golang.org/protobuf/encoding/protowire"
)

// agyCall is what one gen_metadata blob says about one model call. The field numbers are
// inferred from agy's behaviour (docs/superpowers/specs/2026-12-23-task-run-statistics-design.md
// §3.3), not from a spec: m is field 1 of the blob; m.4.2 uncached input, m.4.3 output,
// m.4.5 cache read, m.9.10.1 context in use, m.9.10.4 the context window, m.19 the model id.
type agyCall struct {
	model     string
	in, out   int64
	cacheRead int64
	peak      int64
	window    int64
}

// decodeAgyCall returns false for a blob that does not decode or carries no usage message.
func decodeAgyCall(blob []byte) (agyCall, bool) {
	var c agyCall
	m, ok := fieldBytes(blob, 1)
	if !ok {
		return c, false
	}
	usage, ok := fieldBytes(m, 4)
	if !ok {
		return c, false
	}
	in, okIn := fieldVarint(usage, 2)
	out, okOut := fieldVarint(usage, 3)
	if !okIn && !okOut {
		return c, false
	}
	c.in, c.out = int64(in), int64(out)
	if v, ok := fieldVarint(usage, 5); ok {
		c.cacheRead = int64(v)
	}
	if ctxMsg, ok := fieldBytes(m, 9); ok {
		if limit, ok := fieldBytes(ctxMsg, 10); ok {
			if v, ok := fieldVarint(limit, 1); ok {
				c.peak = int64(v)
			}
			if v, ok := fieldVarint(limit, 4); ok {
				c.window = int64(v)
			}
		}
	}
	c.model = "unknown"
	if name, ok := fieldBytes(m, 19); ok && len(name) > 0 {
		c.model = string(name)
	}
	return c, true
}

// fieldBytes returns the first length-delimited field num of msg. ok is false when it is
// absent or msg does not decode up to it.
func fieldBytes(msg []byte, num protowire.Number) ([]byte, bool) {
	for len(msg) > 0 {
		n, typ, tagLen := protowire.ConsumeTag(msg)
		if tagLen < 0 {
			return nil, false
		}
		msg = msg[tagLen:]
		valLen := protowire.ConsumeFieldValue(n, typ, msg)
		if valLen < 0 {
			return nil, false
		}
		if n == num && typ == protowire.BytesType {
			v, _ := protowire.ConsumeBytes(msg)
			return v, true
		}
		msg = msg[valLen:]
	}
	return nil, false
}

// fieldVarint returns the first varint field num of msg.
func fieldVarint(msg []byte, num protowire.Number) (uint64, bool) {
	for len(msg) > 0 {
		n, typ, tagLen := protowire.ConsumeTag(msg)
		if tagLen < 0 {
			return 0, false
		}
		msg = msg[tagLen:]
		valLen := protowire.ConsumeFieldValue(n, typ, msg)
		if valLen < 0 {
			return 0, false
		}
		if n == num && typ == protowire.VarintType {
			v, _ := protowire.ConsumeVarint(msg)
			return v, true
		}
		msg = msg[valLen:]
	}
	return 0, false
}

var agyEfforts = []string{"none", "low", "medium", "high", "xhigh", "max"}

// effortFromModel returns the effort an agy model id ends with ("claude-sonnet-5-5-medium" ->
// "medium"), or "" when it has no such suffix. agy writes no effort field of its own.
func effortFromModel(model string) string {
	i := strings.LastIndex(model, "-")
	if i < 0 {
		return ""
	}
	if suffix := model[i+1:]; slices.Contains(agyEfforts, suffix) {
		return suffix
	}
	return ""
}
```

- [ ] **Step 4: Write ParseAgyConversation**

Create `internal/usage/agy.go`:

```go
package usage

import (
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"sort"

	_ "modernc.org/sqlite"

	"claudio/internal/model"
)

// Run identity of everything this file produces.
const (
	AgyAgent             = "agy"
	AgySourceGenMetadata = "agy-gen-metadata"
)

// ErrNoUsage means a conversation database held no gen_metadata blob that decoded to a usage
// message (a conversation that has not made a model call yet, or whose blobs are all corrupt).
var ErrNoUsage = errors.New("usage: no model calls with usage in the conversation")

// openReadOnly opens a SQLite file for reading only. agy may hold its databases open, so this
// never takes a write lock, and it errors rather than creating a file that is missing.
func openReadOnly(path string) (*sql.DB, error) {
	u := url.URL{Scheme: "file", Path: path, RawQuery: "mode=ro&_pragma=busy_timeout(3000)"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err := db.Ping(); err != nil {
		db.Close()
		return nil, fmt.Errorf("open %s read-only: %w", path, err)
	}
	return db, nil
}

// ParseAgyConversation reads one conversation database (conversations/<id>.db) into a run:
// tokens summed per model, API calls, the peak context and the context window. The run's
// SourceRef is the file's conversation id; times, Complete and Subagents are left for
// CollectAgy, which has the summaries row. A blob that does not decode is skipped.
func ParseAgyConversation(dbPath string) (model.TaskRun, error) {
	db, err := openReadOnly(dbPath)
	if err != nil {
		return model.TaskRun{}, err
	}
	defer db.Close()
	rows, err := db.Query("SELECT data FROM gen_metadata ORDER BY idx")
	if err != nil {
		return model.TaskRun{}, fmt.Errorf("read gen_metadata of %s: %w", dbPath, err)
	}
	defer rows.Close()

	byModel := map[string]*model.TaskRunUsage{}
	run := model.TaskRun{Agent: AgyAgent, Source: AgySourceGenMetadata, SourceRef: conversationID(dbPath)}
	for rows.Next() {
		var data []byte
		if err := rows.Scan(&data); err != nil {
			return model.TaskRun{}, err
		}
		c, ok := decodeAgyCall(data)
		if !ok {
			continue
		}
		u := byModel[c.model]
		if u == nil {
			u = &model.TaskRunUsage{Model: c.model}
			byModel[c.model] = u
		}
		u.InputTokens += c.in
		u.OutputTokens += c.out
		u.CacheReadTokens += c.cacheRead
		u.APICalls++
		u.PeakContextTokens = max(u.PeakContextTokens, c.peak)
		run.APICalls++
		run.PeakContextTokens = max(run.PeakContextTokens, c.peak)
		run.ContextWindow = max(run.ContextWindow, c.window)
	}
	if err := rows.Err(); err != nil {
		return model.TaskRun{}, err
	}
	if run.APICalls == 0 {
		return model.TaskRun{}, ErrNoUsage
	}

	names := make([]string, 0, len(byModel))
	for name := range byModel {
		names = append(names, name)
	}
	sort.Strings(names) // a stable order, and a stable winner when two models tie
	for _, name := range names {
		u := byModel[name]
		run.Usage = append(run.Usage, *u)
		run.InputTokens += u.InputTokens
		run.OutputTokens += u.OutputTokens
		run.CacheReadTokens += u.CacheReadTokens
		if run.Model == "" || u.APICalls > byModel[run.Model].APICalls {
			run.Model = name
		}
	}
	run.Effort = effortFromModel(run.Model)
	return run, nil
}
```

Add the small helper `conversationID` at the bottom of `internal/usage/agy.go` (it needs `path/filepath` and `strings` in the import block):

```go
// conversationID is the id of conversations/<id>.db.
func conversationID(dbPath string) string {
	return strings.TrimSuffix(filepath.Base(dbPath), ".db")
}
```

Update the import block to:

```go
import (
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"sort"
	"strings"

	_ "modernc.org/sqlite"

	"claudio/internal/model"
)
```

- [ ] **Step 5: Run to verify they pass**

Run: `go test ./internal/usage/ -run 'Agy|Effort' -v 2>&1 | tail -20`
Expected: every test PASS.

- [ ] **Step 6: Commit**

```bash
gofmt -l internal/usage && go vet ./internal/usage/...
git add internal/usage/agy.go internal/usage/agyproto.go internal/usage/agy_test.go
git commit -m "usage: parse an agy conversation's gen_metadata with protowire, read-only

Co-Authored-By: Claude Sonnet 5.5 <noreply@anthropic.com>"
```

---

### Task 3: FindAgyConversations

**Files:**
- Modify: `internal/usage/agy.go`
- Test: `internal/usage/agy_test.go`

- [ ] **Step 1: Write the failing tests**

Append to `internal/usage/agy_test.go`:

```go
func TestFindAgyConversationsMatchesTheExactWorktreeAndItsChildren(t *testing.T) {
	d := usagetest.NewAgyDir(t)
	d.Add(t, "other19", "", "/w/task-19", agyTime, neon(1, 1, 0, 1))
	d.Add(t, "root197", "", "/w/task-197", agyTime, neon(1, 1, 0, 1))
	d.Add(t, "child1", "root197", "/w/elsewhere", "2026-12-22 19:30:00.5+00:00", neon(1, 1, 0, 1))
	d.Add(t, "grandchild", "child1", "/w/elsewhere", agyTime, neon(1, 1, 0, 1))
	d.Add(t, "stranger", "other19", "/w/task-19", agyTime, neon(1, 1, 0, 1))

	got, err := FindAgyConversations(d.Dir+"/conversation_summaries.db", "/w/task-197")
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, c := range got {
		ids = append(ids, c.ID)
	}
	want := []string{"root197", "child1", "grandchild"}
	if len(ids) != 3 || ids[0] != want[0] || ids[1] != want[1] || ids[2] != want[2] {
		t.Fatalf("ids = %v, want %v (task-19 must not match task-197)", ids, want)
	}
	if got[1].ParentID != "root197" || got[1].LastModified.IsZero() {
		t.Fatalf("child = %+v", got[1])
	}
}

func TestFindAgyConversationsNothingForAnUnknownWorktree(t *testing.T) {
	d := usagetest.NewAgyDir(t)
	d.Add(t, "root197", "", "/w/task-197", agyTime, neon(1, 1, 0, 1))
	got, err := FindAgyConversations(d.Dir+"/conversation_summaries.db", "/w/task-5")
	if err != nil || len(got) != 0 {
		t.Fatalf("got %v, %v; want none", got, err)
	}
}

func TestFindAgyConversationsMissingSummariesIsAnError(t *testing.T) {
	if _, err := FindAgyConversations(t.TempDir()+"/conversation_summaries.db", "/w/task-1"); err == nil {
		t.Fatal("want an error when agy has no summaries database")
	}
}
```

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./internal/usage/ -run FindAgy 2>&1 | head`
Expected: build FAIL `undefined: FindAgyConversations`.

- [ ] **Step 3: Implement**

Append to `internal/usage/agy.go` (add `encoding/json`, `slices`, `time` to the imports):

```go
// AgyConversation is one row of conversation_summaries that belongs to a task.
type AgyConversation struct {
	ID           string
	ParentID     string // "" for a root conversation, else the conversation that spawned it
	AgentName    string // "implementer", "code-reviewer"… for subagents
	LastModified time.Time
}

// FindAgyConversations returns the root conversations whose workspace_uris contain
// file://<worktreePath> exactly (task-19 does not match task-197), followed by every
// conversation spawned from them (children, grandchildren…) through parent_conversation_id,
// roots first. summariesDB is <agy dir>/conversation_summaries.db, opened read-only.
func FindAgyConversations(summariesDB, worktreePath string) ([]AgyConversation, error) {
	db, err := openReadOnly(summariesDB)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	rows, err := db.Query("SELECT conversation_id, workspace_uris, agent_name, parent_conversation_id, last_modified_time FROM conversation_summaries")
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", summariesDB, err)
	}
	defer rows.Close()

	want := "file://" + filepath.Clean(worktreePath)
	all := map[string]AgyConversation{}
	var order []string
	var out []AgyConversation
	included := map[string]bool{}
	for rows.Next() {
		var id, uris, agentName, parent string
		var modified any
		if err := rows.Scan(&id, &uris, &agentName, &parent, &modified); err != nil {
			return nil, err
		}
		c := AgyConversation{ID: id, ParentID: parent, AgentName: agentName, LastModified: parseAgyTime(modified)}
		all[id] = c
		order = append(order, id)
		var list []string
		if json.Unmarshal([]byte(uris), &list) == nil && parent == "" &&
			slices.ContainsFunc(list, func(u string) bool { return strings.TrimRight(u, "/") == want }) {
			included[id] = true
			out = append(out, c)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for changed := true; changed; {
		changed = false
		for _, id := range order {
			if c := all[id]; !included[id] && included[c.ParentID] {
				included[id] = true
				out = append(out, c)
				changed = true
			}
		}
	}
	return out, nil
}

// parseAgyTime reads last_modified_time, which the driver hands back as a time.Time or as the
// stored text ("2026-12-22 19:28:24.587093672+00:00"). Anything else is the zero time.
func parseAgyTime(v any) time.Time {
	switch x := v.(type) {
	case time.Time:
		return x
	case []byte:
		return parseAgyTime(string(x))
	case string:
		for _, layout := range []string{"2006-01-02 15:04:05.999999999-07:00", time.RFC3339Nano, "2006-01-02 15:04:05"} {
			if t, err := time.Parse(layout, x); err == nil {
				return t
			}
		}
	}
	return time.Time{}
}
```

Update the import block of `internal/usage/agy.go` to:

```go
import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"claudio/internal/model"
)
```

- [ ] **Step 4: Run to verify they pass**

Run: `go test ./internal/usage/ -run 'FindAgy' -v 2>&1 | tail -12`
Expected: three tests PASS.

- [ ] **Step 5: Commit**

```bash
gofmt -l internal/usage && go vet ./internal/usage/...
git add internal/usage/agy.go internal/usage/agy_test.go
git commit -m "usage: find the agy conversations of a worktree, with their subagents

Co-Authored-By: Claude Sonnet 5.5 <noreply@anthropic.com>"
```

---

### Task 4: CollectAgy (a task's runs, subagents folded in)

**Files:**
- Modify: `internal/usage/agy.go`
- Test: `internal/usage/agy_test.go`

`CollectAgy(agyDir, worktreePath, now)` is the one function the runner calls. One run per root conversation; each descendant conversation is folded into its root's usage rows and counted in `Subagents`; the headline `APICalls` and `PeakContextTokens` stay the root's (spec D5).

- [ ] **Step 1: Write the failing tests**

Append to `internal/usage/agy_test.go` (add `"time"` to its imports):

```go
func TestCollectAgyFoldsSubagentsIntoTheirRoot(t *testing.T) {
	d := usagetest.NewAgyDir(t)
	d.Add(t, "root1", "", "/w/task-7", "2026-12-22 19:00:00+00:00",
		neon(1000, 100, 500, 2000), neon(200, 50, 1500, 3500))
	d.Add(t, "sub1", "root1", "/w/task-7", "2026-12-22 19:20:00+00:00",
		usagetest.Blob(usagetest.Call{Model: "claude-sonnet-5-5-medium", In: 40, Out: 8, CacheRead: 4, Peak: 9000, Window: 1000000}))
	d.Add(t, "sub2", "root1", "/w/task-7", "2026-12-22 19:10:00+00:00",
		neon(7, 3, 0, 100))
	d.Add(t, "emptysub", "root1", "/w/task-7", "2026-12-22 19:11:00+00:00") // no calls yet

	now := time.Date(2026, 12, 22, 21, 0, 0, 0, time.UTC)
	runs, err := CollectAgy(d.Dir, "/w/task-7", now)
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 1 {
		t.Fatalf("runs = %d, want 1", len(runs))
	}
	r := runs[0]
	if r.SourceRef != "root1" || r.Subagents != 2 {
		t.Fatalf("ref %q subagents %d, want root1 and 2 (the empty one is not counted)", r.SourceRef, r.Subagents)
	}
	if r.APICalls != 2 || r.PeakContextTokens != 3500 {
		t.Fatalf("headline calls/peak = %d/%d, want the root's 2/3500", r.APICalls, r.PeakContextTokens)
	}
	if r.InputTokens != 1000+200+40+7 || r.OutputTokens != 100+50+8+3 || r.CacheReadTokens != 500+1500+4 {
		t.Fatalf("tokens in/out/cr = %d/%d/%d", r.InputTokens, r.OutputTokens, r.CacheReadTokens)
	}
	if len(r.Usage) != 2 {
		t.Fatalf("usage rows = %+v", r.Usage)
	}
	var neonRow, sonnetRow bool
	for _, u := range r.Usage {
		switch u.Model {
		case "gemini-4-neon":
			neonRow = u.InputTokens == 1207 && u.APICalls == 3
		case "claude-sonnet-5-5-medium":
			sonnetRow = u.InputTokens == 40 && u.PeakContextTokens == 9000
		}
	}
	if !neonRow || !sonnetRow {
		t.Fatalf("usage rows not folded as expected: %+v", r.Usage)
	}
	wantEnd := time.Date(2026, 12, 22, 19, 20, 0, 0, time.UTC)
	if !r.EndedAt.Equal(wantEnd) || !r.StartedAt.IsZero() {
		t.Fatalf("ended %v started %v, want the newest modification and a zero start", r.EndedAt, r.StartedAt)
	}
	if !r.Complete {
		t.Fatal("idle for 1h40m: want Complete")
	}
}

func TestCollectAgyRecentConversationIsNotComplete(t *testing.T) {
	d := usagetest.NewAgyDir(t)
	d.Add(t, "root1", "", "/w/task-7", "2026-12-22 19:00:00+00:00", neon(1, 1, 0, 1))
	runs, err := CollectAgy(d.Dir, "/w/task-7", time.Date(2026, 12, 22, 19, 30, 0, 0, time.UTC))
	if err != nil || len(runs) != 1 || runs[0].Complete {
		t.Fatalf("runs %+v err %v; want one incomplete run", runs, err)
	}
}

func TestCollectAgyNothingFound(t *testing.T) {
	d := usagetest.NewAgyDir(t)
	runs, err := CollectAgy(d.Dir, "/w/task-404", time.Now())
	if err != nil || len(runs) != 0 {
		t.Fatalf("runs %v err %v, want none", runs, err)
	}
	// a data dir that does not exist is "nothing found", not an error: agy may never have run here
	runs, err = CollectAgy(t.TempDir()+"/absent", "/w/task-404", time.Now())
	if err != nil || len(runs) != 0 {
		t.Fatalf("absent dir: runs %v err %v, want none", runs, err)
	}
}

func TestCollectAgyRootWithoutAConversationFileIsSkipped(t *testing.T) {
	d := usagetest.NewAgyDir(t)
	d.Add(t, "gone", "", "/w/task-7", agyTime, neon(1, 1, 0, 1))
	if err := os.Remove(d.ConversationPath("gone")); err != nil {
		t.Fatal(err)
	}
	runs, err := CollectAgy(d.Dir, "/w/task-7", time.Now())
	if err != nil || len(runs) != 0 {
		t.Fatalf("runs %v err %v, want none", runs, err)
	}
}
```

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./internal/usage/ -run CollectAgy 2>&1 | head`
Expected: build FAIL `undefined: CollectAgy`.

- [ ] **Step 3: Implement**

Append to `internal/usage/agy.go` (add `io/fs` and `os` to the imports):

```go
// agyCompleteAfter is how long a conversation must be left alone before its run counts as
// complete: agy writes no end marker, so idle time stands in for one.
const agyCompleteAfter = time.Hour

// CollectAgy returns the runs agy recorded for the task that worked in worktreePath: one per
// root conversation, usually one. agyDir is agy's data dir (~/.gemini/antigravity-cli). Each
// conversation spawned from a root is folded into it: its tokens join the root's per-model
// usage rows and it counts in Subagents, while the headline APICalls and PeakContextTokens stay
// the root's own. EndedAt is the newest last_modified_time of the family; StartedAt is left
// zero because agy records none, and Complete is true once the family has been idle for an
// hour as of now. A missing agy dir, no matching conversation, or a conversation with no
// usable calls is "nothing found" (no runs, no error).
func CollectAgy(agyDir, worktreePath string, now time.Time) ([]model.TaskRun, error) {
	summaries := filepath.Join(agyDir, "conversation_summaries.db")
	if _, err := os.Stat(summaries); errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	convs, err := FindAgyConversations(summaries, worktreePath)
	if err != nil {
		return nil, err
	}
	byID := make(map[string]AgyConversation, len(convs))
	for _, c := range convs {
		byID[c.ID] = c
	}
	rootOf := func(c AgyConversation) string {
		for i := 0; c.ParentID != "" && i < 32; i++ {
			parent, ok := byID[c.ParentID]
			if !ok {
				break
			}
			c = parent
		}
		return c.ID
	}

	var runs []model.TaskRun
	index := map[string]int{} // root id -> position in runs
	for _, c := range convs {
		if c.ParentID != "" {
			continue
		}
		run, err := parseConversation(agyDir, c.ID)
		if err != nil {
			return nil, err
		}
		if run == nil {
			continue
		}
		run.EndedAt = c.LastModified
		index[c.ID] = len(runs)
		runs = append(runs, *run)
	}
	for _, c := range convs {
		if c.ParentID == "" {
			continue
		}
		i, ok := index[rootOf(c)]
		if !ok {
			continue
		}
		child, err := parseConversation(agyDir, c.ID)
		if err != nil {
			return nil, err
		}
		if child == nil {
			continue
		}
		foldSubagent(&runs[i], *child)
		if c.LastModified.After(runs[i].EndedAt) {
			runs[i].EndedAt = c.LastModified
		}
	}
	for i := range runs {
		runs[i].Complete = now.Sub(runs[i].EndedAt) >= agyCompleteAfter
	}
	return runs, nil
}

// parseConversation parses conversations/<id>.db, or returns nil when there is nothing to
// read: the file is gone or holds no usable call.
func parseConversation(agyDir, id string) (*model.TaskRun, error) {
	path := filepath.Join(agyDir, "conversations", id+".db")
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	run, err := ParseAgyConversation(path)
	if errors.Is(err, ErrNoUsage) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &run, nil
}

// foldSubagent adds a subagent's per-model usage to its root run's rows and totals. The
// root's APICalls and PeakContextTokens are the main thread's, so they do not change.
func foldSubagent(root *model.TaskRun, child model.TaskRun) {
	root.Subagents++
	for _, cu := range child.Usage {
		i := slices.IndexFunc(root.Usage, func(u model.TaskRunUsage) bool { return u.Model == cu.Model })
		if i < 0 {
			root.Usage = append(root.Usage, cu)
		} else {
			u := &root.Usage[i]
			u.InputTokens += cu.InputTokens
			u.OutputTokens += cu.OutputTokens
			u.CacheReadTokens += cu.CacheReadTokens
			u.CacheWriteTokens += cu.CacheWriteTokens
			u.APICalls += cu.APICalls
			u.PeakContextTokens = max(u.PeakContextTokens, cu.PeakContextTokens)
		}
		root.InputTokens += cu.InputTokens
		root.OutputTokens += cu.OutputTokens
		root.CacheReadTokens += cu.CacheReadTokens
		root.CacheWriteTokens += cu.CacheWriteTokens
	}
	root.ContextWindow = max(root.ContextWindow, child.ContextWindow)
}
```

Update the import block to add `"io/fs"` and `"os"`:

```go
import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"claudio/internal/model"
)
```

- [ ] **Step 4: Run to verify they pass**

Run: `go test ./internal/usage/ -v 2>&1 | grep -E '^(--- |FAIL|ok|PASS)' | tail -20`
Expected: all `--- PASS`, then `ok  claudio/internal/usage`.

- [ ] **Step 5: Commit**

```bash
gofmt -l internal/usage && go vet ./internal/usage/...
git add internal/usage/agy.go internal/usage/agy_test.go
git commit -m "usage: CollectAgy folds subagent conversations into their root run

Co-Authored-By: Claude Sonnet 5.5 <noreply@anthropic.com>"
```

---

### Task 5: Client methods for the sweep

**Files:**
- Modify: `internal/runner/client.go`
- Test: `internal/runner/client_test.go`

- [ ] **Step 1: Write the failing tests**

Look at the top of `internal/runner/client_test.go` for its imports, then append (merge any missing imports: `encoding/json`, `io`, `net/http`, `net/http/httptest`, `claudio/internal/model`):

```go
func TestClientStatsPendingAsksForThisMachineAndLimit(t *testing.T) {
	var gotPath, gotMachine, gotLimit string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotMachine, gotLimit = r.URL.Path, r.URL.Query().Get("machine"), r.URL.Query().Get("limit")
		w.Write([]byte(`[{"id":7,"tmux_session":"agy-task-7-x"}]`))
	}))
	defer ts.Close()

	tasks, err := NewClient(ts.URL, nil).StatsPending(context.Background(), "PC", 20)
	if err != nil {
		t.Fatal(err)
	}
	if gotPath != "/api/runner/stats-pending" || gotMachine != "PC" || gotLimit != "20" {
		t.Fatalf("asked %s machine=%q limit=%q", gotPath, gotMachine, gotLimit)
	}
	if len(tasks) != 1 || tasks[0].ID != 7 {
		t.Fatalf("tasks = %+v", tasks)
	}
}

func TestClientPutTaskRunsAndMarkNoRuns(t *testing.T) {
	var bodies []string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut || r.URL.Path != "/api/tasks/7/runs" {
			t.Errorf("got %s %s", r.Method, r.URL.Path)
		}
		b, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(b))
		w.WriteHeader(http.StatusNoContent)
	}))
	defer ts.Close()
	c := NewClient(ts.URL, nil)

	if err := c.PutTaskRuns(context.Background(), 7, []model.TaskRun{{Agent: "agy", SourceRef: "c1"}}); err != nil {
		t.Fatal(err)
	}
	if err := c.MarkNoRuns(context.Background(), 7); err != nil {
		t.Fatal(err)
	}
	var first struct {
		Runs []model.TaskRun `json:"runs"`
		None bool            `json:"none"`
	}
	if err := json.Unmarshal([]byte(bodies[0]), &first); err != nil || len(first.Runs) != 1 || first.Runs[0].SourceRef != "c1" || first.None {
		t.Fatalf("runs body = %s (%v)", bodies[0], err)
	}
	if bodies[1] != `{"none":true}` {
		t.Fatalf("none body = %s", bodies[1])
	}
}
```

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./internal/runner/ -run 'ClientStatsPending|ClientPutTaskRuns' 2>&1 | head`
Expected: build FAIL: `c.StatsPending undefined`.

If plan 2 already added a `PutTaskRuns` method, reuse it: delete this plan's `PutTaskRuns` from Step 3 and keep its test only if the signature `(ctx, taskID int64, runs []model.TaskRun) error` matches; otherwise adapt the call in Task 6.

- [ ] **Step 3: Implement**

Append to `internal/runner/client.go`:

```go
// StatsPending lists up to limit finished tasks run on machine whose statistics have not been
// collected yet (GET /api/runner/stats-pending). The server decides which; an empty list means
// the sweep is done.
func (c *Client) StatsPending(ctx context.Context, machine string, limit int) ([]model.Task, error) {
	q := url.Values{}
	q.Set("machine", machine)
	q.Set("limit", fmt.Sprintf("%d", limit))
	var out []model.Task
	err := c.doJSON(ctx, http.MethodGet, "/api/runner/stats-pending?"+q.Encode(), nil, &out)
	return out, err
}

// PutTaskRuns upserts the runs collected for a task (PUT /api/tasks/{id}/runs).
func (c *Client) PutTaskRuns(ctx context.Context, taskID int64, runs []model.TaskRun) error {
	body := struct {
		Runs []model.TaskRun `json:"runs"`
	}{Runs: runs}
	return c.doJSON(ctx, http.MethodPut, fmt.Sprintf("/api/tasks/%d/runs", taskID), body, nil)
}

// MarkNoRuns tells the server the agent left nothing to read for a task, so it stops being
// pending. The server stores it as a run with source 'none'.
func (c *Client) MarkNoRuns(ctx context.Context, taskID int64) error {
	body := struct {
		None bool `json:"none"`
	}{None: true}
	return c.doJSON(ctx, http.MethodPut, fmt.Sprintf("/api/tasks/%d/runs", taskID), body, nil)
}
```

- [ ] **Step 4: Run to verify they pass**

Run: `go test ./internal/runner/ -run 'ClientStatsPending|ClientPutTaskRuns' -v 2>&1 | tail -8`
Expected: both PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/runner/client.go internal/runner/client_test.go
git commit -m "runner: client calls for stats-pending and task runs

Co-Authored-By: Claude Sonnet 5.5 <noreply@anthropic.com>"
```

---

### Task 6: Collect and sweep

**Files:**
- Modify: `internal/runner/runner.go` (fields)
- Create: `internal/runner/stats.go`
- Test: `internal/runner/stats_test.go`

- [ ] **Step 1: Add the Runner fields**

In `internal/runner/runner.go`, inside `type Runner struct`, after the `IdleTimeout` line add:

```go
	// AgyDir is agy's data dir (~/.gemini/antigravity-cli), read-only, for the statistics sweep.
	AgyDir string
	// StatsInterval is how often statsLoop sweeps for tasks without statistics; <= 0 means 10
	// minutes. The loop runs only when AgyDir or ClaudeConfigDirs is set.
	StatsInterval time.Duration
```

Then run `grep -n "ClaudeConfigDirs" internal/runner/runner.go`. If it is **not** there (plan 2 has not added it), also add, next to `AgyDir`:

```go
	// ClaudeConfigDirs are the Claude Code config dirs whose projects/ hold task transcripts
	// (~/.claude and the claude-swap session dirs).
	ClaudeConfigDirs []string
```

- [ ] **Step 2: Write the failing tests**

Create `internal/runner/stats_test.go`:

```go
package runner

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"
	"time"

	"claudio/internal/model"
	"claudio/internal/usage/usagetest"
)

// statsServer fakes the three server routes the sweep uses. batches are handed out one per
// stats-pending call (then an empty list); every PUT body is recorded by task id.
type statsServer struct {
	mu       sync.Mutex
	batches  [][]model.Task
	gets     int
	machines []string
	puts     map[int64]statsPut
	failPut  bool
}

type statsPut struct {
	Runs []model.TaskRun `json:"runs"`
	None bool            `json:"none"`
}

func newStatsServer(t *testing.T, batches ...[]model.Task) (*statsServer, *Client) {
	t.Helper()
	s := &statsServer{batches: batches, puts: map[int64]statsPut{}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/runner/stats-pending", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.gets++
		s.machines = append(s.machines, r.URL.Query().Get("machine"))
		batch := []model.Task{}
		if len(s.batches) > 0 {
			batch, s.batches = s.batches[0], s.batches[1:]
		}
		json.NewEncoder(w).Encode(batch)
	})
	mux.HandleFunc("PUT /api/tasks/{id}/runs", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.failPut {
			http.Error(w, "boom", http.StatusInternalServerError)
			return
		}
		id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
		var p statsPut
		b, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(b, &p); err != nil {
			t.Errorf("bad body %s: %v", b, err)
		}
		s.puts[id] = p
		w.WriteHeader(http.StatusNoContent)
	})
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	return s, NewClient(ts.URL, nil)
}

func (s *statsServer) put(id int64) (statsPut, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.puts[id]
	return p, ok
}

func (s *statsServer) getCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.gets
}

const sweepTime = "2026-12-22 19:00:00+00:00"

func agyTask(id int64, worktree string) model.Task {
	started := time.Date(2026, 12, 22, 18, 0, 0, 0, time.UTC)
	done := time.Date(2026, 12, 22, 19, 5, 0, 0, time.UTC)
	return model.Task{
		ID: id, TmuxSession: "agy-task-" + strconv.FormatInt(id, 10) + "-x", WorktreePath: worktree,
		Status: model.TaskStatusDone, StartedAt: &started, CompletedAt: &done,
		CreatedAt: started.Add(-time.Minute),
	}
}

func TestSweepPostsAgyRunsWithTimesFromTheTaskRow(t *testing.T) {
	d := usagetest.NewAgyDir(t)
	d.Add(t, "c7", "", "/w/task-7", sweepTime,
		usagetest.Blob(usagetest.Call{Model: "gemini-4-neon", In: 100, Out: 20, CacheRead: 300, Peak: 4000, Window: 512000}))
	srv, client := newStatsServer(t, []model.Task{agyTask(7, "/w/task-7")})
	r := &Runner{Client: client, Machine: "PC", AgyDir: d.Dir}

	done, err := r.Sweep(context.Background())
	if err != nil || done != 1 {
		t.Fatalf("done %d err %v, want 1", done, err)
	}
	p, ok := srv.put(7)
	if !ok || p.None || len(p.Runs) != 1 {
		t.Fatalf("put = %+v ok=%v", p, ok)
	}
	run := p.Runs[0]
	if run.Agent != "agy" || run.SourceRef != "c7" || run.InputTokens != 100 || run.PeakContextTokens != 4000 {
		t.Fatalf("run = %+v", run)
	}
	if want := time.Date(2026, 12, 22, 18, 0, 0, 0, time.UTC); !run.StartedAt.Equal(want) {
		t.Fatalf("started %v, want the task's started_at %v", run.StartedAt, want)
	}
	if want := time.Date(2026, 12, 22, 19, 0, 0, 0, time.UTC); !run.EndedAt.Equal(want) {
		t.Fatalf("ended %v, want agy's last_modified_time %v", run.EndedAt, want)
	}
	if srv.machines[0] != "PC" {
		t.Fatalf("asked for machine %q", srv.machines[0])
	}
}

func TestSweepMarksTasksWithNothingOnDiskAsNone(t *testing.T) {
	d := usagetest.NewAgyDir(t)
	noSession := agyTask(8, "/w/task-8")
	noSession.TmuxSession = "" // cancelled before it ever launched
	claude := agyTask(9, "/w/task-9")
	claude.TmuxSession = "claude-task-9-x" // its transcript was deleted
	srv, client := newStatsServer(t, []model.Task{agyTask(7, "/w/task-7"), noSession, claude})
	r := &Runner{Client: client, Machine: "PC", AgyDir: d.Dir, ClaudeConfigDirs: []string{t.TempDir()}}

	done, err := r.Sweep(context.Background())
	if err != nil || done != 3 {
		t.Fatalf("done %d err %v, want 3", done, err)
	}
	for _, id := range []int64{7, 8, 9} {
		if p, ok := srv.put(id); !ok || !p.None || len(p.Runs) != 0 {
			t.Fatalf("task %d put = %+v ok=%v, want the none mark", id, p, ok)
		}
	}
}

func TestSweepSkipsATaskItCannotPostAndKeepsGoing(t *testing.T) {
	d := usagetest.NewAgyDir(t)
	srv, client := newStatsServer(t, []model.Task{agyTask(7, "/w/task-7")})
	srv.failPut = true
	r := &Runner{Client: client, Machine: "PC", AgyDir: d.Dir}

	done, err := r.Sweep(context.Background())
	if err != nil || done != 0 {
		t.Fatalf("done %d err %v, want 0 and no error (the failure is logged)", done, err)
	}
}

func TestSweepAllDrainsBatchesAndStopsWhenNothingProgresses(t *testing.T) {
	d := usagetest.NewAgyDir(t)
	srv, client := newStatsServer(t,
		[]model.Task{agyTask(1, "/w/task-1")},
		[]model.Task{agyTask(2, "/w/task-2")},
	)
	r := &Runner{Client: client, Machine: "PC", AgyDir: d.Dir}
	r.sweepAll(context.Background())
	if _, ok := srv.put(1); !ok {
		t.Fatal("task 1 not posted")
	}
	if _, ok := srv.put(2); !ok {
		t.Fatal("task 2 not posted")
	}
	if srv.getCount() != 3 {
		t.Fatalf("stats-pending called %d times, want 3 (two batches, then the empty one)", srv.getCount())
	}

	// A task that can never be posted must not keep the sweep spinning.
	stuck, client2 := newStatsServer(t)
	stuck.failPut = true
	stuck.batches = [][]model.Task{
		{agyTask(5, "/w/task-5")}, {agyTask(5, "/w/task-5")}, {agyTask(5, "/w/task-5")},
	}
	r2 := &Runner{Client: client2, Machine: "PC", AgyDir: d.Dir}
	r2.sweepAll(context.Background())
	if stuck.getCount() != 1 {
		t.Fatalf("stats-pending called %d times, want 1: a pass that posts nothing ends the sweep", stuck.getCount())
	}
}

func TestSweepWithoutConfiguredDirsMarksNothingFoundButDoesNotCrash(t *testing.T) {
	srv, client := newStatsServer(t, []model.Task{agyTask(7, "/w/task-7")})
	r := &Runner{Client: client, Machine: "PC"} // no AgyDir, no ClaudeConfigDirs
	done, err := r.Sweep(context.Background())
	if err != nil || done != 1 {
		t.Fatalf("done %d err %v", done, err)
	}
	if p, _ := srv.put(7); !p.None {
		t.Fatalf("put = %+v, want none", p)
	}
}
```

- [ ] **Step 3: Run to verify they fail**

Run: `go test ./internal/runner/ -run 'Sweep' 2>&1 | head`
Expected: build FAIL `r.Sweep undefined`, `r.sweepAll undefined`.

- [ ] **Step 4: Implement**

Create `internal/runner/stats.go`:

```go
package runner

import (
	"context"
	"fmt"
	"log"
	"strings"
	"time"

	"claudio/internal/model"
	"claudio/internal/usage"
)

// The statistics sweep: every statsInterval the runner asks the server which finished tasks
// have no run statistics (GET /api/runner/stats-pending), reads the agents' own files for each
// one and posts the numbers (PUT /api/tasks/{id}/runs). The same code backfills the tasks run
// before statistics existed: a sweep keeps asking for batches while it makes progress.
const (
	statsBatch           = 20 // tasks asked for per stats-pending call
	defaultStatsInterval = 10 * time.Minute
	maxSweepPasses       = 50 // batches one sweepAll may drain, so one tick cannot run away
	claudeAgent          = "claude"
)

// taskAgent says which agent ran a task, from its tmux session name (claude-task-N-… or
// agy-task-N-…, see agySessionBase). "" when it never launched.
func taskAgent(t model.Task) string {
	switch {
	case strings.HasPrefix(t.TmuxSession, "agy-"):
		return usage.AgyAgent
	case strings.HasPrefix(t.TmuxSession, claudeAgent+"-"):
		return claudeAgent
	}
	return ""
}

// collectTaskRuns reads the runs the agent left for t. No runs and no error means nothing is
// on disk (never launched, files deleted, directory not configured).
func (r *Runner) collectTaskRuns(t model.Task, now time.Time) ([]model.TaskRun, error) {
	var runs []model.TaskRun
	var err error
	switch taskAgent(t) {
	case usage.AgyAgent:
		if r.AgyDir != "" && t.WorktreePath != "" {
			runs, err = usage.CollectAgy(r.AgyDir, t.WorktreePath, now)
		}
	case claudeAgent:
		runs, err = r.collectClaudeRuns(t, now)
	}
	if err != nil {
		return nil, err
	}
	for i := range runs {
		fillRunTimes(&runs[i], t)
	}
	return runs, nil
}

// collectClaudeRuns reads the Claude Code transcripts of t with the parser from internal/usage.
func (r *Runner) collectClaudeRuns(t model.Task, now time.Time) ([]model.TaskRun, error) {
	if len(r.ClaudeConfigDirs) == 0 || t.WorktreePath == "" {
		return nil, nil
	}
	var since time.Time
	if t.StartedAt != nil {
		since = *t.StartedAt
	}
	var runs []model.TaskRun
	for _, path := range usage.FindClaudeSessions(r.ClaudeConfigDirs, t.WorktreePath, t.TmuxSession, since, now) {
		run, err := usage.ParseClaudeSession(path)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		runs = append(runs, run)
	}
	return runs, nil
}

// fillRunTimes gives a run the start and end times the agent's files lacked (agy records no
// start), from the task row, so the server's NOT NULL columns always get a value.
func fillRunTimes(run *model.TaskRun, t model.Task) {
	if run.StartedAt.IsZero() {
		switch {
		case t.StartedAt != nil:
			run.StartedAt = *t.StartedAt
		default:
			run.StartedAt = t.CreatedAt
		}
	}
	if run.EndedAt.IsZero() {
		switch {
		case t.CompletedAt != nil:
			run.EndedAt = *t.CompletedAt
		default:
			run.EndedAt = run.StartedAt
		}
	}
}

// Sweep handles one batch of tasks the server says need statistics: it collects each task's
// runs and posts them, or posts the "none" mark when nothing is on disk. It returns how many
// tasks it posted. A task that fails (unreadable files, a failed post) is logged and left
// pending for the next sweep; it never stops the others.
func (r *Runner) Sweep(ctx context.Context) (int, error) {
	r.init()
	tasks, err := r.Client.StatsPending(ctx, r.Machine, statsBatch)
	if err != nil {
		return 0, err
	}
	done := 0
	for _, t := range tasks {
		if ctx.Err() != nil {
			break
		}
		runs, err := r.collectTaskRuns(t, time.Now())
		if err != nil {
			log.Printf("stats: task #%d: collect: %v", t.ID, err)
			continue
		}
		if len(runs) == 0 {
			err = r.Client.MarkNoRuns(ctx, t.ID)
		} else {
			err = r.Client.PutTaskRuns(ctx, t.ID, runs)
		}
		if err != nil {
			log.Printf("stats: task #%d: post: %v", t.ID, err)
			continue
		}
		done++
	}
	return done, nil
}

// sweepAll runs Sweep until a batch posts nothing (the server has no more pending tasks, or
// every one of them failed), at most maxSweepPasses times. That is what drains the backfill in
// one go instead of one batch per interval.
func (r *Runner) sweepAll(ctx context.Context) {
	for pass := 0; pass < maxSweepPasses && ctx.Err() == nil; pass++ {
		done, err := r.Sweep(ctx)
		if err != nil {
			log.Printf("stats: sweep: %v", err)
			return
		}
		if done == 0 {
			return
		}
		log.Printf("stats: collected %d task(s)", done)
	}
}
```

- [ ] **Step 5: Run to verify they pass**

Run: `go test ./internal/runner/ -run 'Sweep' -v 2>&1 | grep -E '^(--- |FAIL|ok)'`
Expected: five `--- PASS`, then `ok`.

If `TestSweepAllDrainsBatches…` reports `stats-pending called 2 times` in the first half, check the fake: a sweep that posts task 2 returns done=1, so a third call must follow and get the empty list. If it reports fewer, `sweepAll` stopped early.

- [ ] **Step 6: Commit**

```bash
gofmt -l internal/runner && go vet ./internal/runner/
git add internal/runner/stats.go internal/runner/stats_test.go internal/runner/runner.go
git commit -m "runner: sweep for tasks without statistics, collect agy and Claude runs, mark none

Co-Authored-By: Claude Sonnet 5.5 <noreply@anthropic.com>"
```

---

### Task 7: statsLoop, started by Run

**Files:**
- Modify: `internal/runner/stats.go`, `internal/runner/runner.go`
- Test: `internal/runner/stats_test.go`

- [ ] **Step 1: Write the failing test**

Append to `internal/runner/stats_test.go`:

```go
func TestStatsLoopSweepsAtStartAndEveryInterval(t *testing.T) {
	d := usagetest.NewAgyDir(t)
	srv, client := newStatsServer(t)
	r := &Runner{Client: client, Machine: "PC", AgyDir: d.Dir, StatsInterval: 20 * time.Millisecond}

	ctx, cancel := context.WithCancel(context.Background())
	finished := make(chan struct{})
	go func() { r.statsLoop(ctx); close(finished) }()

	deadline := time.Now().Add(3 * time.Second)
	for srv.getCount() < 3 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if srv.getCount() < 3 {
		t.Fatalf("stats-pending called %d times, want at least 3 (one at start, then every interval)", srv.getCount())
	}
	cancel()
	select {
	case <-finished:
	case <-time.After(3 * time.Second):
		t.Fatal("statsLoop did not stop when its context ended")
	}
}

func TestStatsEnabledOnlyWithADataDir(t *testing.T) {
	if (&Runner{}).statsEnabled() {
		t.Fatal("no data dir: the loop must stay off, so runners that do not run agents are untouched")
	}
	if !(&Runner{AgyDir: "/x"}).statsEnabled() || !(&Runner{ClaudeConfigDirs: []string{"/x"}}).statsEnabled() {
		t.Fatal("a configured data dir turns the loop on")
	}
}
```

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./internal/runner/ -run 'StatsLoop|StatsEnabled' 2>&1 | head`
Expected: build FAIL `r.statsLoop undefined`.

- [ ] **Step 3: Implement**

Append to `internal/runner/stats.go`:

```go
// statsEnabled reports whether this runner has any agent data to read. Without it the sweep
// would only mark every task "none", so Run does not start it.
func (r *Runner) statsEnabled() bool {
	return r.AgyDir != "" || len(r.ClaudeConfigDirs) > 0
}

// statsLoop sweeps at start (which is the backfill on a runner that has never collected) and
// then every StatsInterval until ctx ends.
func (r *Runner) statsLoop(ctx context.Context) {
	interval := r.StatsInterval
	if interval <= 0 {
		interval = defaultStatsInterval
	}
	for {
		r.sweepAll(ctx)
		select {
		case <-ctx.Done():
			return
		case <-time.After(interval):
		}
	}
}
```

In `internal/runner/runner.go`, in `Run`, after the `if r.Models != nil { go r.modelsLoop(ctx) }` block add:

```go
	if r.statsEnabled() {
		go r.statsLoop(ctx)
	}
```

- [ ] **Step 4: Run to verify they pass**

Run: `go test ./internal/runner/ 2>&1 | tail -5`
Expected: `ok  claudio/internal/runner` (the whole package, so the new goroutine does not disturb existing `Run` tests: they set neither dir).

- [ ] **Step 5: Commit**

```bash
gofmt -l internal/runner && go vet ./internal/runner/
git add internal/runner/stats.go internal/runner/stats_test.go internal/runner/runner.go
git commit -m "runner: run the statistics sweep every 10 minutes from Run

Co-Authored-By: Claude Sonnet 5.5 <noreply@anthropic.com>"
```

---

### Task 8: `-agy-dir` flag and docs

**Files:**
- Modify: `cmd/claudio-runner/main.go`
- Modify: `README.md:361`

- [ ] **Step 1: Add the flag**

In `cmd/claudio-runner/main.go`, next to the `-geminiConfig` flag (`geminiConfig := flag.String("agy-config", …)`), add:

```go
	agyDir := flag.String("agy-dir", envDefault("CLAUDIO_AGY_DIR", filepath.Join(home, ".gemini", "antigravity-cli")),
		"agy's data dir (conversation_summaries.db and conversations/), opened read-only to collect run statistics; empty skips agy statistics; env CLAUDIO_AGY_DIR")
```

In the `&runner.Runner{…}` literal add the field after `IdleTimeout`:

```go
		AgyDir:       *agyDir,
```

- [ ] **Step 2: Check `-claude-config-dirs` (owned by plan 2)**

Run: `grep -n "claude-config-dirs\|ClaudeConfigDirs" cmd/claudio-runner/main.go`

If both appear, plan 2 already wired it: go to Step 3. If neither appears, add the flag and the field. Flag, next to `-agy-dir`:

```go
	claudeDirs := flag.String("claude-config-dirs", envDefault("CLAUDIO_CLAUDE_CONFIG_DIRS",
		filepath.Join(home, ".claude")+","+filepath.Join(home, ".local", "share", "claude-swap", "sessions", "*")),
		"comma-separated Claude Code config dirs (globs allowed) whose projects/ hold task transcripts, read to collect run statistics; env CLAUDIO_CLAUDE_CONFIG_DIRS")
```

Runner field: `ClaudeConfigDirs: expandDirs(*claudeDirs),` and the helper at the bottom of the file (add `strings` to the imports):

```go
// expandDirs splits a comma-separated list of directories and expands each glob; a pattern
// that matches nothing is dropped.
func expandDirs(list string) []string {
	var out []string
	for _, p := range strings.Split(list, ",") {
		if p = strings.TrimSpace(p); p == "" {
			continue
		}
		matches, err := filepath.Glob(p)
		if err != nil {
			continue
		}
		out = append(out, matches...)
	}
	return out
}
```

- [ ] **Step 3: Mention the flag in the README**

Run `sed -n 359,364p README.md`, then add `-agy-dir` (default `~/.gemini/antigravity-cli`, read-only, for run statistics) to the "Runner flags worth knowing" sentence in the same style as its neighbours.

- [ ] **Step 4: Verify**

Run:

```bash
go build ./... && go vet ./cmd/... && go run ./cmd/claudio-runner -h 2>&1 | grep -A1 -- '-agy-dir'
```

Expected: the build is clean and the help prints the `-agy-dir` line with the default `…/.gemini/antigravity-cli`.

- [ ] **Step 5: Commit**

```bash
gofmt -l cmd internal && git add cmd/claudio-runner/main.go README.md
git commit -m "runner: -agy-dir flag for the statistics sweep

Co-Authored-By: Claude Sonnet 5.5 <noreply@anthropic.com>"
```

---

### Task 9: Whole-repo check and the backfill on the PC

**Files:** none

- [ ] **Step 1: Full test run**

Run: `go build ./... && go vet ./... && go test ./... 2>&1 | tail -15`
Expected: every package `ok`, no vet output. Fix anything this plan broke before going on.

- [ ] **Step 2: Check the parser against real data (read-only, on the PC)**

Write a throwaway program outside the repo (it must not be committed), for example in `/tmp/agycheck/main.go` inside a `go run`-able module that uses the repo via `replace claudio => <this worktree>`, or simpler as a temporary test file `internal/usage/real_agy_test.go` you delete afterwards:

```go
//go:build realagy

package usage

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRealAgyTask197(t *testing.T) {
	home, _ := os.UserHomeDir()
	runs, err := CollectAgy(filepath.Join(home, ".gemini", "antigravity-cli"), "/home/grillermo/c/claudio/.worktrees/task-197", time.Now())
	if err != nil || len(runs) == 0 {
		t.Fatalf("runs %d err %v", len(runs), err)
	}
	r := runs[0]
	t.Logf("in=%d out=%d cache_read=%d peak=%d window=%d calls=%d subagents=%d", r.InputTokens, r.OutputTokens, r.CacheReadTokens, r.PeakContextTokens, r.ContextWindow, r.APICalls, r.Subagents)
}
```

Run: `go test -tags realagy -run TestRealAgyTask197 -v ./internal/usage/`
Expected (spec §3.3, task 197): `out=18162`, `peak=87160`, `window=512000`, `calls=18`. `in` is 91,988 for the root alone and higher if the task had subagent conversations. Then delete the file: `rm internal/usage/real_agy_test.go`, and confirm `git status --short` is empty.

- [ ] **Step 3: Backfill on the PC (after this branch is merged and the runner restarted by the repo's normal activation)**

The first `statsLoop` sweep after the restart is the backfill. Watch it:

```bash
journalctl --user -u claudio-runner -n 100 --no-pager | grep 'stats:'
```

Expected: lines such as `stats: collected 20 task(s)`, repeated until the server has no pending task left. Then compare totals with the spec's check: the sum of `cost_usd` over Claude runs should be close to the $334.13 summed from transcripts (§3.2), and `GET /api/runner/stats-pending?machine=PC&limit=20` should answer `[]`. If the unit name differs, find the runner's logs the way the repo's `./activate` documents.

This step is operational; the plan's code tasks are complete without it.

---

## Self-review

**Spec coverage**

| Spec requirement | Task |
|---|---|
| §3.3 agy data: summaries DB, `gen_metadata`, field meanings, 512,000 window, caveats | Facts table, Tasks 1–2 |
| §6.1 `FindAgyConversations`: roots by `workspace_uris` plus children by `parent_conversation_id` | Task 3 |
| §6.1 `ParseAgyConversation` with `protowire`, skip bad blobs, window from field 1.9.10.4, read-only DB access | Tasks 2, 4 |
| §6.1 `-agy-dir` flag (default `~/.gemini/antigravity-cli`) | Task 8 |
| §6.2 step 3: `statsLoop` every 10 min using `GET /api/runner/stats-pending`, upserts idempotent | Tasks 5–7 |
| §6.2 step 4: backfill = sweep without age limit, drains in passes | Task 6 (`sweepAll`), Task 9 |
| §6.2 step 4: "none" mark `{"none":true}` for tasks whose files are gone | Tasks 5–6 |
| §12 phase 3: "Run the backfill on the PC" | Task 9 |
| §12 phase 3: stats-pending server side | Not here (outside the listed files); named under Scope and neighbours |

**Placeholder scan:** none. Every code step has full code; the only conditionals (Task 0, Task 5 Step 2, Task 6 Step 1, Task 8 Step 2) are explicit checks with the code for each branch.

**Type consistency:** `usage.AgyAgent`, `usage.AgySourceGenMetadata`, `usage.ErrNoUsage`, `usage.AgyConversation`, `usage.FindAgyConversations`, `usage.ParseAgyConversation`, `usage.CollectAgy(agyDir, worktreePath string, now time.Time) ([]model.TaskRun, error)`, `usagetest.Call/Blob/AgyDir/NewAgyDir/Add/ConversationPath`, `Client.StatsPending/PutTaskRuns/MarkNoRuns`, `Runner.AgyDir/StatsInterval/ClaudeConfigDirs`, `Runner.collectTaskRuns/collectClaudeRuns/Sweep/sweepAll/statsLoop/statsEnabled`, `taskAgent`, `fillRunTimes` are spelled the same in every task.
