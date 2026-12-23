# Task State Machine — Plan 2: API, Display Fields and Legacy Wrappers

> **For agentic workers:** REQUIRED SUB-SKILL: Use subagent-driven-development (recommended) or executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Expose the lifecycle machine over HTTP: `POST /api/tasks/{id}/transitions/{trigger}`, the `actions` / `display_status` / `holdable` / `needs_approval` fields on every task, `GET /api/tasks/{id}/transitions`, a PATCH limited to title and prompt, the legacy routes as thin wrappers, pushes chosen by trigger, and the CLI and MCP callers moved to the new route.

**Architecture:** Spec `docs/superpowers/specs/2026-12-23-task-state-machine-design.md`, sections 5 and 9 (legacy wrappers) and phase 2 of section 14. Plan 1 (phase 1) already built `internal/lifecycle` and `Store.Fire`; this plan adds only the HTTP layer on top, plus the display fields the store sets when it reads a task. Every handler calls `Store.Fire`, so the table decides; handlers map its three errors (`ErrUnknownTrigger` → 400, `ErrTransitionRefused` / `ErrConflict` → 409) and never judge a transition themselves.

**Tech Stack:** Go 1.x stdlib `net/http` (Go 1.22 pattern mux), SQLite via `internal/store`, `internal/lifecycle` (qmuntal/stateless). Tests: `go test -race ./...`; gate: `.claudio/check`.

**Owned by other plans (do not do here):** the lifecycle package, `Store.Fire` and moving store callers to it (plan 1); `runner.Client.Fire`, `handleRun`/`handleMerge`/`Reap`/`Reconcile` (plan 3); writing `task_transitions` rows from `SetStatus` (plan 4, history *writes*); the iOS app (plan 5); deleting the wrappers and making PATCH `status` a 400 (plan 6, the cutover).

---

## Prerequisites (plan 1 must be merged)

This plan names these plan-1 symbols. **Task 0 verifies them.** If plan 1 spelled one differently, change *this plan's code* to match, never plan 1's.

| Symbol | Used as |
|---|---|
| `lifecycle.Status`, `lifecycle.Trigger` (string types) | conversions from `model.Task.Status` |
| `lifecycle.Row{Status, PrevStatus lifecycle.Status}` | input to `Permitted`, `DisplayStatus` |
| `lifecycle.Permitted(Row) []Trigger` (user-facing, fixed order), `lifecycle.Style(Trigger) string`, `lifecycle.DisplayStatus(Row) Status` | display fields |
| Trigger constants `lifecycle.Approve, MoveToDraft, Cancel, Hold, Release, Claim, LaunchFailed, Complete, RetryMerge, Merged, MergeFailed, SessionLost, Resolve` | handlers, push table |
| `lifecycle.Args{Lease time.Duration; Summary, Error string; Claim model.ClaimRequest}` | `FireOpts.Args` |
| `store.FireOpts{Actor string; Args lifecycle.Args; NoWire bool}`, `(*Store).Fire(id int64, t lifecycle.Trigger, o FireOpts) (model.Task, error)` | every handler |
| `store.ErrUnknownTrigger`, `store.ErrTransitionRefused`, `store.ErrConflict`, `store.ErrNotFound` | error mapping (use `errors.Is`) |
| `(*Store).UpdateTask(id, model.UpdateTaskRequest)` still maps `Status` to a trigger and returns `ErrTransitionRefused` when refused | PATCH wrapper |

## File structure

| File | Responsibility |
|---|---|
| `internal/model/model.go` (modify) | `Task` gains `DisplayStatus`, `Holdable`, `Actions`; `NeedsApproval` loses `omitempty`; new `TaskAction`, `TransitionRequest`, `TransitionConflict`, `TaskTransition` |
| `internal/lifecycle/holdable.go` (create) | `Holdable(Row) bool`, the one place that says "hold is permitted" |
| `internal/store/display.go` (create) | `decorate(*model.Task)` sets the display fields; called by `queryTasks` |
| `internal/store/transitions.go` (create) | `TaskTransitions(id)`: read path of `task_transitions` (rows are written by plan 4) |
| `internal/api/transitions.go` (create) | the new route, request parsing, shared `fireTask` + `writeFireError`, `GET …/transitions` |
| `internal/api/notify.go` (modify) | push chosen by trigger (`triggerEvent`, `notifyTrigger`) replaces `taskEvent` |
| `internal/api/tasks.go` (modify) | legacy wrappers (`claimTask`, `completeTask`, `markMerged`, `holdTask`, `releaseTask`), PATCH limited |
| `cmd/claudio/main.go`, `internal/proxy/client.go`, `internal/mcpremote/{client,tools}.go` (modify) | CLI `done`, MCP `complete_task`, remote `approve_task` use the new route |
| `docs/task-lifecycle.md` (modify) | API section |

Route and field names other plans rely on are frozen in Task 1 and Task 4; do not rename them.

---

### Task 0: Verify the plan-1 interfaces

**Files:** none (read only)

- [ ] **Step 1: Confirm plan 1 is merged and names match**

```bash
cd /home/grillermo/c/claudio/.worktrees/task-440
git log --oneline -20 | head -20
ls internal/lifecycle
grep -n 'func Permitted\|func DisplayStatus\|func Style\|type Row\|type Args\|Approve \|MoveToDraft\|RetryMerge\|SessionLost\|LaunchFailed\|MergeFailed' internal/lifecycle/*.go | head -30
grep -n 'func (s \*Store) Fire\|type FireOpts\|ErrTransitionRefused\|ErrUnknownTrigger\|ErrConflict' internal/store/*.go | grep -v _test | head
```

Expected: `internal/lifecycle` exists and every symbol from the Prerequisites table is found. If `internal/lifecycle` does not exist, **stop**: plan 1 has not landed; call `complete_task` saying so (do not write plan-1 code here).

- [ ] **Step 2: Baseline is green**

Run: `go build ./... && go test -race ./internal/... ./cmd/... 2>&1 | tail -15`
Expected: all `ok`. Fix nothing here; if red, report it.

---

### Task 1: Model — display fields and request/response types

**Files:**
- Modify: `internal/model/model.go` (the `Task` struct near line 275, `UpdateTaskRequest` near 521, add types near `HoldRequest` near 328)
- Test: `internal/model/contract_test.go` (add a test)

- [ ] **Step 1: Write the failing test**

Append to `internal/model/contract_test.go`:

```go
func TestTaskJSONAlwaysCarriesDisplayFields(t *testing.T) {
	raw, err := json.Marshal(Task{ID: 1, Status: TaskStatusDraft})
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"display_status", "needs_approval", "holdable", "actions"} {
		if _, ok := m[k]; !ok {
			t.Errorf("task JSON has no %q: %s", k, raw)
		}
	}
	if _, ok := m["actions"].([]any); !ok {
		t.Errorf("actions must be a JSON array even when empty, got %T (%s)", m["actions"], raw)
	}
}
```

If the file lacks an `encoding/json` import, add it.

- [ ] **Step 2: Run it to see it fail**

Run: `go test ./internal/model -run TestTaskJSONAlwaysCarriesDisplayFields -v`
Expected: FAIL (`task JSON has no "display_status"` and `"actions"` is `null`/missing).

- [ ] **Step 3: Implement**

In `internal/model/model.go`, in `Task`, replace the `NeedsApproval` field and its comment with:

```go
	// The fields below are read only: the server sets them every time it reads a task, from
	// the lifecycle table (internal/lifecycle), so a client renders them and keeps no status
	// rules of its own.
	//
	// DisplayStatus is the status a user sees: PrevStatus while on_hold, draft when that is empty.
	DisplayStatus string `json:"display_status"`
	// NeedsApproval is set from AwaitsApproval: the task won't run until the user approves it
	// (or its project). Always present.
	NeedsApproval bool `json:"needs_approval"`
	// Holdable is true while the task may still be held for editing: draft, queued or on_hold.
	// It also means the title and prompt may be edited.
	Holdable bool `json:"holdable"`
	// Actions are the buttons the user may press now, in display order. Never null.
	Actions []TaskAction `json:"actions"`
```

Add below `HoldRequest`:

```go
// TaskAction is one button of a task: a user-facing trigger the task permits now.
type TaskAction struct {
	Trigger string `json:"trigger"` // the name to POST to /api/tasks/{id}/transitions/{trigger}
	Style   string `json:"style"`   // "default" or "destructive"
}

// TransitionRequest is the optional body of POST /api/tasks/{id}/transitions/{trigger}. A
// field the trigger does not use is ignored.
type TransitionRequest struct {
	Actor         string `json:"actor,omitempty"` // user (default), agent, runner, reaper, orchestrator or system; history only
	Summary       string `json:"summary,omitempty"`
	Error         string `json:"error,omitempty"`
	LeaseSeconds  int    `json:"lease_seconds,omitempty"`
	RunnerMachine string `json:"runner_machine,omitempty"`
	WorktreePath  string `json:"worktree_path,omitempty"`
	Branch        string `json:"branch,omitempty"`
	TmuxSession   string `json:"tmux_session,omitempty"`
}

// TransitionActors are the values TransitionRequest.Actor may take.
var TransitionActors = []string{"user", "agent", "runner", "reaper", "orchestrator", "system"}

// TransitionConflict is the 409 body of a refused transition. Permitted lists the user-facing
// triggers the task permits now (the same names as its Actions); Task lets a client re-render
// without another GET.
type TransitionConflict struct {
	Error     string   `json:"error"`
	Status    string   `json:"status"`
	Permitted []string `json:"permitted"`
	Task      *Task    `json:"task,omitempty"`
}

// TaskTransition is one row of GET /api/tasks/{id}/transitions: a status change.
type TaskTransition struct {
	ID         int64     `json:"id"`
	TaskID     int64     `json:"task_id"`
	Trigger    string    `json:"trigger"`
	FromStatus string    `json:"from_status"`
	ToStatus   string    `json:"to_status"`
	Actor      string    `json:"actor"`
	Detail     string    `json:"detail"`
	CreatedAt  time.Time `json:"created_at"`
}
```

Do **not** remove `UpdateTaskRequest.Status` (plan 6 does, at the cutover).

- [ ] **Step 4: Run it to see it pass**

Run: `go build ./... && go test ./internal/model -v 2>&1 | tail -15`
Expected: PASS and the module builds. If an existing test compares task JSON golden text, update it for the new keys.

- [ ] **Step 5: Commit**

```bash
git add internal/model
git commit -m "model: display fields and transition types for the task API

Task gains display_status, holdable and actions, and needs_approval is always
present, so a client renders what the server says instead of keeping status rules."
```

---

### Task 2: Store — set the display fields on every task read

**Files:**
- Create: `internal/lifecycle/holdable.go`, `internal/lifecycle/holdable_test.go`
- Create: `internal/store/display.go`, `internal/store/display_test.go`
- Modify: `internal/store/tasks.go` (in `queryTasks`, next to `t.NeedsApproval = …`, near line 629)

- [ ] **Step 1: Write the failing lifecycle test**

`internal/lifecycle/holdable_test.go`:

```go
package lifecycle

import "testing"

func TestHoldable(t *testing.T) {
	want := map[Status]bool{
		"draft": true, "queued": true, "on_hold": true,
		"running": false, "completing": false, "needs_review": false, "done": false, "cancelled": false,
	}
	for status, ok := range want {
		if got := Holdable(Row{Status: status}); got != ok {
			t.Errorf("Holdable(%s) = %v, want %v", status, got, ok)
		}
	}
}
```

Run: `go test ./internal/lifecycle -run TestHoldable` → FAIL (`undefined: Holdable`).

- [ ] **Step 2: Implement `Holdable`**

Open `internal/lifecycle` and find how `Permitted` builds its list (it builds a machine with no-op hooks and calls `PermittedTriggers`, then keeps the user-facing ones). If the unfiltered list comes from a helper, reuse it; otherwise factor it out of `Permitted` first (a pure refactor; the existing tests must still pass). Name it `permittedAll(row Row) []Trigger`. Then create `internal/lifecycle/holdable.go`:

```go
package lifecycle

import "slices"

// Holdable reports whether the task may be held for editing: the hold trigger is permitted.
// It is the one place that says so; the task's holdable JSON field and its edit rule come
// from here.
func Holdable(row Row) bool {
	return slices.Contains(permittedAll(row), Hold)
}
```

Run: `go test ./internal/lifecycle -v 2>&1 | tail -15` → PASS.

- [ ] **Step 3: Write the failing store test**

`internal/store/display_test.go` (reuse the store tests' constructor; find it with `grep -n 'func newStore\|func newTestStore\|func openStore' internal/store/*_test.go` and use the same helper and task-creating helper `placement_test.go`/`hold_test.go` use; the example below uses `newTestStore` and `mustQueuedTask`, rename to the real ones):

```go
package store

import (
	"testing"
	"time"

	"claudio/internal/model"
)

func triggers(as []model.TaskAction) []string {
	out := []string{}
	for _, a := range as {
		out = append(out, a.Trigger)
	}
	return out
}

func TestTaskReadsCarryDisplayFields(t *testing.T) {
	st := newTestStore(t)
	task := mustQueuedTask(t, st)

	got, err := st.GetTask(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.DisplayStatus != "queued" || !got.Holdable {
		t.Fatalf("queued: %+v", got)
	}
	if want := []string{"move_to_draft", "cancel"}; !equalStrings(triggers(got.Actions), want) {
		t.Fatalf("queued actions = %v, want %v", triggers(got.Actions), want)
	}
	if got.Actions[1].Style != "destructive" || got.Actions[0].Style != "default" {
		t.Fatalf("styles: %+v", got.Actions)
	}

	held, err := st.HoldTask(task.ID, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if held.Status != model.TaskStatusOnHold || held.DisplayStatus != "queued" || !held.Holdable {
		t.Fatalf("held: %+v", held)
	}
	if want := []string{"move_to_draft", "cancel"}; !equalStrings(triggers(held.Actions), want) {
		t.Fatalf("held actions = %v, want %v", triggers(held.Actions), want)
	}
}

func TestTaskActionsNeverNil(t *testing.T) {
	st := newTestStore(t)
	task := mustQueuedTask(t, st)
	if _, err := st.Fire(task.ID, lifecycle.Cancel, FireOpts{Actor: "user"}); err != nil {
		t.Fatal(err)
	}
	got, _ := st.GetTask(task.ID)
	if got.Actions == nil || len(got.Actions) != 0 || got.Holdable || got.DisplayStatus != "cancelled" {
		t.Fatalf("cancelled: %+v", got)
	}
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
```

Add the import `"claudio/internal/lifecycle"`. Run: `go test ./internal/store -run 'TestTaskReadsCarry|TestTaskActionsNeverNil'` → FAIL (empty `DisplayStatus`).

- [ ] **Step 4: Implement**

`internal/store/display.go`:

```go
package store

import (
	"claudio/internal/lifecycle"
	"claudio/internal/model"
)

// decorate sets the read-only fields a client renders (display_status, holdable, actions)
// from the lifecycle table. queryTasks calls it for every task it returns, so every response
// that holds a task carries them.
func decorate(t *model.Task) {
	row := lifecycle.Row{Status: lifecycle.Status(t.Status), PrevStatus: lifecycle.Status(t.PrevStatus)}
	t.DisplayStatus = string(lifecycle.DisplayStatus(row))
	t.Holdable = lifecycle.Holdable(row)
	t.Actions = []model.TaskAction{}
	for _, tr := range lifecycle.Permitted(row) {
		t.Actions = append(t.Actions, model.TaskAction{Trigger: string(tr), Style: lifecycle.Style(tr)})
	}
}
```

In `internal/store/tasks.go` `queryTasks`, right after `t.NeedsApproval = t.AwaitsApproval(projectApproved)` add `decorate(&t)`.

Replace the duplicated "effective status" logic in `model.Task.AwaitsApproval` only if it is trivial; **leave it alone** (model cannot import lifecycle). Spec §4 lists `ListApps` as a Go copy to switch to `DisplayStatus`: `grep -n 'PrevStatus' internal/store/projects.go internal/store/tasks.go` and, where a status is chosen as "prev_status when on_hold, else status", call `lifecycle.DisplayStatus` instead. Skip a site if it needs more than a one-line swap.

- [ ] **Step 5: Run the store and model suites**

Run: `go test -race ./internal/store ./internal/model ./internal/lifecycle 2>&1 | tail -15`
Expected: PASS. Tests that built tasks by hand and compared whole structs may now see the new fields: update their expectations.

- [ ] **Step 6: Commit**

```bash
git add internal/lifecycle internal/store
git commit -m "store: set display_status, holdable and actions on every task read

queryTasks decorates each task from the lifecycle table, so lists, the graph, wait,
websocket events and 409 bodies all carry what a client may offer."
```

---

### Task 3: Push by trigger

**Files:**
- Modify: `internal/api/notify.go`, `internal/api/notify_test.go`

- [ ] **Step 1: Rewrite the test first**

Replace the body of `internal/api/notify_test.go`'s table test (it currently calls `taskEvent(c.before, c.after)` at line ~49) with:

```go
func TestTriggerEvent(t *testing.T) {
	deploy := model.Task{Kind: model.TaskKindDeploy}
	plain := model.Task{Kind: model.TaskKindTask}
	cases := []struct {
		name    string
		trigger lifecycle.Trigger
		task    model.Task
		want    string
	}{
		{"merge failed", lifecycle.MergeFailed, plain, model.TaskEventMergeFailed},
		{"session lost", lifecycle.SessionLost, plain, model.TaskEventNeedsReview},
		{"launch failed", lifecycle.LaunchFailed, plain, model.TaskEventNeedsReview},
		{"deploy merged", lifecycle.Merged, deploy, model.TaskEventProjectDone},
		{"plain merged", lifecycle.Merged, plain, ""},
		{"deploy resolved by the user", lifecycle.Resolve, deploy, ""},
		{"complete", lifecycle.Complete, plain, ""},
		{"hold refresh", lifecycle.Hold, plain, ""},
		{"cancel", lifecycle.Cancel, plain, ""},
	}
	for _, c := range cases {
		if got := triggerEvent(c.trigger, c.task); got != c.want {
			t.Errorf("%s: triggerEvent = %q, want %q", c.name, got, c.want)
		}
	}
}
```

Keep the file's other tests (the ones about `Notifier` being called); adapt any that call `notifyTask(before, after)` to `notifyTrigger(trigger, after)`. Add the import `"claudio/internal/lifecycle"`. Run: `go test ./internal/api -run TestTriggerEvent` → FAIL (`undefined: triggerEvent`).

- [ ] **Step 2: Implement**

Replace `taskEvent` and `notifyTask` in `internal/api/notify.go`:

```go
// triggerEvent names the push a fired trigger calls for, or "" for none. Only deploys and
// errors reach the phone: a merged deploy task (its project is live), a task that needs
// review and a failed merge. Merging an ordinary task is not pushed, completing one is
// followed within seconds by its merge, and a user's own resolve is never news to them.
func triggerEvent(t lifecycle.Trigger, task model.Task) string {
	switch t {
	case lifecycle.MergeFailed:
		return model.TaskEventMergeFailed
	case lifecycle.SessionLost, lifecycle.LaunchFailed:
		return model.TaskEventNeedsReview
	case lifecycle.Merged:
		if task.Kind == model.TaskKindDeploy {
			return model.TaskEventProjectDone
		}
	}
	return ""
}

// notifyTrigger sends the push the trigger calls for, if any, without holding up the
// response, as ask does for new questions.
func (s *Server) notifyTrigger(t lifecycle.Trigger, after model.Task) {
	event := triggerEvent(t, after)
	if s.Notifier == nil || event == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		s.Notifier.NotifyTask(ctx, after, event)
	}()
}
```

Add the `lifecycle` import. `notifyTask` still has two callers in `tasks.go` (`completeTask`, `markMerged`); they are rewritten in Task 6, so the build is red until then. To keep each commit green, **do this task and Task 6's `completeTask`/`markMerged` rewrite in the same commit**, or temporarily keep a one-line `notifyTask` shim:

```go
// notifyTask is removed in the legacy-wrapper task.
func (s *Server) notifyTask(before, after model.Task) {}
```

Use the shim (delete it in Task 6).

- [ ] **Step 3: Run**

Run: `go test -race ./internal/api -run 'TestTriggerEvent|Notif' -v 2>&1 | tail -15` → PASS; then `go build ./...`.

- [ ] **Step 4: Commit**

```bash
git add internal/api
git commit -m "api: choose the push by the trigger fired, not by comparing statuses"
```

---

### Task 4: `POST /api/tasks/{id}/transitions/{trigger}`

**Files:**
- Create: `internal/api/transitions.go`, `internal/api/transitions_test.go`
- Modify: `internal/api/api.go` (route table near line 85)

**Contract (frozen — plans 3 and 5 depend on it):**

| | |
|---|---|
| Route | `POST /api/tasks/{id}/transitions/{trigger}` |
| Body | optional `model.TransitionRequest` |
| 200 | the task (with display fields) |
| 400 | bad id, unknown trigger, bad `actor`, negative `lease_seconds` — `{"error": …}` |
| 404 | no such task |
| 409 | `model.TransitionConflict`: `{"error","status","permitted","task"}`; `permitted` is the task's `actions` triggers |
| 422 | `claim` without `runner_machine` and `tmux_session` |
| After 200 | hub `task.updated` for every trigger (including the `hold` lease refresh), then `notifyTrigger` |

- [ ] **Step 1: Write the failing tests**

Create `internal/api/transitions_test.go`. Use the helpers already in the package: `newCappedServer(t, 4)` returns `(srv, st, hub)`, `readyTask(t, st, "claudio")` makes a queued task, `post(t, url, body)` returns `*http.Response`.

```go
package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"claudio/internal/model"
)

func transition(t *testing.T, srvURL string, id int64, trigger string, body any) (int, []byte) {
	t.Helper()
	resp := post(t, fmt.Sprintf("%s/api/tasks/%d/transitions/%s", srvURL, id, trigger), body)
	defer resp.Body.Close()
	var raw json.RawMessage
	_ = json.NewDecoder(resp.Body).Decode(&raw)
	return resp.StatusCode, raw
}

func TestTransitionFiresAndPublishes(t *testing.T) {
	srv, st, h := newCappedServer(t, 4)
	events, stop := h.Subscribe()
	defer stop()
	task := readyTask(t, st, "claudio")

	code, raw := transition(t, srv.URL, task.ID, "move_to_draft", nil)
	if code != 200 {
		t.Fatalf("code %d: %s", code, raw)
	}
	var got model.Task
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got.Status != model.TaskStatusDraft || got.DisplayStatus != "draft" {
		t.Fatalf("task: %+v", got)
	}
	select {
	case e := <-events:
		if e.Type != "task.updated" || e.Task.Status != model.TaskStatusDraft {
			t.Fatalf("event: %+v", e)
		}
	case <-time.After(time.Second):
		t.Fatal("no task.updated")
	}
}

func TestTransitionErrors(t *testing.T) {
	srv, st, _ := newCappedServer(t, 4)
	task := readyTask(t, st, "claudio")

	cases := []struct {
		name    string
		id      string
		trigger string
		body    any
		want    int
	}{
		{"bad id", "x", "approve", nil, 400},
		{"unknown trigger", fmt.Sprint(task.ID), "explode", nil, 400},
		{"bad actor", fmt.Sprint(task.ID), "move_to_draft", map[string]any{"actor": "root"}, 400},
		{"negative lease", fmt.Sprint(task.ID), "hold", map[string]any{"lease_seconds": -1}, 400},
		{"no such task", "99999", "cancel", nil, 404},
		{"not permitted", fmt.Sprint(task.ID), "approve", nil, 409}, // queued tasks cannot be approved
		{"claim without args", fmt.Sprint(task.ID), "claim", map[string]any{"actor": "runner"}, 422},
	}
	for _, c := range cases {
		resp := post(t, fmt.Sprintf("%s/api/tasks/%s/transitions/%s", srv.URL, c.id, c.trigger), c.body)
		resp.Body.Close()
		if resp.StatusCode != c.want {
			t.Errorf("%s: code %d, want %d", c.name, resp.StatusCode, c.want)
		}
	}
}

func TestTransitionConflictBody(t *testing.T) {
	srv, st, _ := newCappedServer(t, 4)
	task := readyTask(t, st, "claudio")
	code, raw := transition(t, srv.URL, task.ID, "approve", nil)
	if code != 409 {
		t.Fatalf("code %d: %s", code, raw)
	}
	var c model.TransitionConflict
	if err := json.Unmarshal(raw, &c); err != nil {
		t.Fatal(err)
	}
	if c.Status != "queued" || c.Error != "cannot approve a queued task" ||
		len(c.Permitted) != 2 || c.Permitted[0] != "move_to_draft" || c.Permitted[1] != "cancel" ||
		c.Task == nil || c.Task.ID != task.ID {
		t.Fatalf("conflict: %+v", c)
	}
}

func TestTransitionHoldAndRelease(t *testing.T) {
	srv, st, _ := newCappedServer(t, 4)
	task := readyTask(t, st, "claudio")

	code, raw := transition(t, srv.URL, task.ID, "hold", model.TransitionRequest{LeaseSeconds: 60})
	var held model.Task
	_ = json.Unmarshal(raw, &held)
	if code != 200 || held.Status != model.TaskStatusOnHold || held.PrevStatus != model.TaskStatusQueued || held.HoldUntil == nil {
		t.Fatalf("hold: %d %s", code, raw)
	}
	// A second hold is the heartbeat: it only moves the lease.
	code, raw = transition(t, srv.URL, task.ID, "hold", model.TransitionRequest{LeaseSeconds: 3600})
	var again model.Task
	_ = json.Unmarshal(raw, &again)
	if code != 200 || !again.HoldUntil.After(*held.HoldUntil) {
		t.Fatalf("refresh: %d %s", code, raw)
	}
	code, raw = transition(t, srv.URL, task.ID, "release", nil)
	var rel model.Task
	_ = json.Unmarshal(raw, &rel)
	if code != 200 || rel.Status != model.TaskStatusQueued || rel.HoldUntil != nil {
		t.Fatalf("release: %d %s", code, raw)
	}
	// Release of a task that is not on hold is a 409 on the new route.
	if code, _ = transition(t, srv.URL, task.ID, "release", nil); code != http.StatusConflict {
		t.Fatalf("release of a queued task: %d", code)
	}
}

func TestTransitionClaimThenComplete(t *testing.T) {
	srv, st, _ := newCappedServer(t, 4)
	task := readyTask(t, st, "claudio")
	claim := model.TransitionRequest{Actor: "runner", RunnerMachine: "pc", WorktreePath: "/w", Branch: "b", TmuxSession: "s"}
	if code, raw := transition(t, srv.URL, task.ID, "claim", claim); code != 200 {
		t.Fatalf("claim: %d %s", code, raw)
	}
	code, raw := transition(t, srv.URL, task.ID, "complete", model.TransitionRequest{Actor: "agent", Summary: "did it"})
	var got model.Task
	_ = json.Unmarshal(raw, &got)
	if code != 200 || got.Status != model.TaskStatusCompleting || got.Summary != "did it" {
		t.Fatalf("complete: %d %s", code, raw)
	}
}
```

Run: `go test ./internal/api -run TestTransition` → FAIL (404 from the mux: route missing).

- [ ] **Step 2: Implement the handler**

`internal/api/transitions.go`:

```go
package api

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"claudio/internal/lifecycle"
	"claudio/internal/model"
	"claudio/internal/store"
)

// words turns a trigger or status name into prose: underscores become spaces.
func words(s string) string { return strings.ReplaceAll(s, "_", " ") }

// errMissingArgs is a transition request that lacks what its trigger needs (422).
var errMissingArgs = errors.New("missing arguments")

// transitionArgs builds the arguments a trigger takes from the request body.
func transitionArgs(t lifecycle.Trigger, req model.TransitionRequest) (lifecycle.Args, error) {
	if req.LeaseSeconds < 0 {
		return lifecycle.Args{}, errors.New("bad lease_seconds")
	}
	a := lifecycle.Args{
		Lease:   min(time.Duration(req.LeaseSeconds)*time.Second, model.MaxHoldLease),
		Summary: req.Summary,
		Error:   req.Error,
	}
	if t == lifecycle.Claim {
		if req.RunnerMachine == "" || req.TmuxSession == "" {
			return a, fmt.Errorf("%w: claim needs runner_machine and tmux_session", errMissingArgs)
		}
		a.Claim = model.ClaimRequest{RunnerMachine: req.RunnerMachine, WorktreePath: req.WorktreePath,
			Branch: req.Branch, TmuxSession: req.TmuxSession}
	}
	return a, nil
}

// transition serves POST /api/tasks/{id}/transitions/{trigger}: the one way to change a
// task's status. The lifecycle table decides; this only maps the request and the errors.
func (s *Server) transition(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, 400, "bad id")
		return
	}
	trigger := lifecycle.Trigger(r.PathValue("trigger"))
	var req model.TransitionRequest
	if r.ContentLength > 0 && !readJSON(w, r, &req) {
		return
	}
	if req.Actor == "" {
		req.Actor = "user"
	}
	if !slices.Contains(model.TransitionActors, req.Actor) {
		writeErr(w, 400, "bad actor "+strconv.Quote(req.Actor))
		return
	}
	args, err := transitionArgs(trigger, req)
	switch {
	case errors.Is(err, errMissingArgs):
		writeErr(w, 422, err.Error())
		return
	case err != nil:
		writeErr(w, 400, err.Error())
		return
	}
	task, err := s.fireTask(id, trigger, store.FireOpts{Actor: req.Actor, Args: args})
	if err != nil {
		s.writeFireError(w, id, trigger, err)
		return
	}
	writeJSON(w, 200, task)
}

// fireTask fires one trigger and, when it went through, tells the app (task.updated, for
// every trigger, the hold lease refresh included) and sends the push it calls for.
func (s *Server) fireTask(id int64, t lifecycle.Trigger, o store.FireOpts) (model.Task, error) {
	task, err := s.Store.Fire(id, t, o)
	if err != nil {
		return task, err
	}
	s.Hub.Publish(model.Event{Type: "task.updated", Task: &task})
	s.notifyTrigger(t, task)
	return task, nil
}

// writeFireError maps a Fire error to its response: 400 unknown trigger, 404 no such task, 409
// refused or lost a race (with the permitted triggers and the task as it is now), else 500.
func (s *Server) writeFireError(w http.ResponseWriter, id int64, t lifecycle.Trigger, err error) {
	switch {
	case errors.Is(err, store.ErrUnknownTrigger):
		writeErr(w, 400, "unknown trigger "+strconv.Quote(string(t)))
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, 404, err.Error())
	case errors.Is(err, store.ErrTransitionRefused), errors.Is(err, store.ErrConflict):
		cur, gerr := s.Store.GetTask(id)
		if gerr != nil {
			writeErr(w, 500, gerr.Error())
			return
		}
		writeJSON(w, 409, conflictBody(fmt.Sprintf("cannot %s a %s task", words(string(t)), words(cur.Status)), cur))
	default:
		writeErr(w, 500, err.Error())
	}
}

// conflictBody is the 409 body for a task in its current state.
func conflictBody(msg string, cur model.Task) model.TransitionConflict {
	permitted := make([]string, len(cur.Actions))
	for i, a := range cur.Actions {
		permitted[i] = a.Trigger
	}
	return model.TransitionConflict{Error: msg, Status: cur.Status, Permitted: permitted, Task: &cur}
}
```

In `internal/api/api.go`, after the `PATCH /api/tasks/{id}` line add:

```go
	mux.HandleFunc("POST /api/tasks/{id}/transitions/{trigger}", s.transition)
	mux.HandleFunc("GET /api/tasks/{id}/transitions", s.listTransitions)
```

(`listTransitions` is written in Task 5; add a stub in `transitions.go` now so it builds: `func (s *Server) listTransitions(w http.ResponseWriter, r *http.Request) { writeErr(w, 501, "not implemented") }` and delete it in Task 5.)

- [ ] **Step 3: Run**

Run: `go test -race ./internal/api -run TestTransition -v 2>&1 | tail -30`
Expected: PASS. A failure on `TestTransitionErrors/negative lease` means the lease check must come before the actor check, or plan 1's `hold` handles lease 0: check `Args.Lease == 0` falls back to the default (`model.DefaultHoldLease`) in plan 1's hook; if it does not, set `a.Lease = model.DefaultHoldLease` here when `req.LeaseSeconds == 0`.

- [ ] **Step 4: Race test of the wire contract**

Append to `transitions_test.go`: two goroutines POST `complete` and `cancel` on one running task (claim it first); assert exactly one 200 and one 409:

```go
func TestTransitionRaceHasOneWinner(t *testing.T) {
	srv, st, _ := newCappedServer(t, 4)
	task := readyTask(t, st, "claudio")
	claim := model.TransitionRequest{Actor: "runner", RunnerMachine: "pc", WorktreePath: "/w", Branch: "b", TmuxSession: "s"}
	if code, raw := transition(t, srv.URL, task.ID, "claim", claim); code != 200 {
		t.Fatalf("claim: %d %s", code, raw)
	}
	codes := make(chan int, 2)
	for _, trig := range []string{"complete", "cancel"} {
		go func() { c, _ := transition(t, srv.URL, task.ID, trig, nil); codes <- c }()
	}
	a, b := <-codes, <-codes
	if !(a == 200 && b == 409 || a == 409 && b == 200) {
		t.Fatalf("codes %d and %d: want one 200 and one 409", a, b)
	}
}
```

Run: `go test -race ./internal/api -run TestTransition -count=3` → PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/api
git commit -m "api: POST /api/tasks/{id}/transitions/{trigger}

The one route that changes a task's status. 400 unknown trigger or actor, 404, 409 with
the permitted triggers and the task, 422 for a claim without its arguments; every success
publishes task.updated and sends the push its trigger calls for."
```

---

### Task 5: `GET /api/tasks/{id}/transitions` (history read path)

**Files:**
- Create: `internal/store/transitions.go`, `internal/store/transitions_test.go`
- Modify: `internal/store/tasks.go` (`migrateTasks`, only if the table does not exist yet), `internal/api/transitions.go` (replace the stub), `internal/api/transitions_test.go`

Plan 4 owns *writing* history rows (inside `SetStatus`). This task adds the read path and makes sure the table exists, so the route works on its own; tests insert rows by hand.

- [ ] **Step 1: Check whether plan 4 already created the table**

Run: `grep -rn 'task_transitions' internal/store/*.go | grep -v _test | head`
If a `CREATE TABLE IF NOT EXISTS task_transitions` exists, skip Step 4's migration edit. If not, Step 4 adds exactly the statement from spec §6 (idempotent, so plan 4 landing later is harmless).

- [ ] **Step 2: Write the failing store test**

`internal/store/transitions_test.go` (use the package's store constructor, here `newTestStore`):

```go
package store

import (
	"errors"
	"testing"
)

func TestTaskTransitionsOldestFirst(t *testing.T) {
	st := newTestStore(t)
	task := mustQueuedTask(t, st)
	for i, row := range []struct{ trig, from, to, actor, detail string }{
		{"claim", "queued", "running", "runner", ""},
		{"session_lost", "running", "needs_review", "reaper", "session gone"},
	} {
		_, err := st.db.Exec(`INSERT INTO task_transitions(task_id, trigger, from_status, to_status, actor, detail, created_at)
			VALUES(?,?,?,?,?,?,?)`, task.ID, row.trig, row.from, row.to, row.actor, row.detail, int64(1000+i))
		if err != nil {
			t.Fatal(err)
		}
	}
	got, err := st.TaskTransitions(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Trigger != "claim" || got[1].Detail != "session gone" || got[1].CreatedAt.UnixMilli() != 1001 {
		t.Fatalf("transitions: %+v", got)
	}
	if _, err := st.TaskTransitions(99999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown task: %v", err)
	}
	empty := mustQueuedTask(t, st)
	if got, err := st.TaskTransitions(empty.ID); err != nil || got == nil || len(got) != 0 {
		t.Fatalf("task without history: %v %v", got, err)
	}
}
```

Run: `go test ./internal/store -run TestTaskTransitions` → FAIL (`undefined: TaskTransitions`).

- [ ] **Step 3: Implement the read path**

`internal/store/transitions.go`:

```go
package store

import (
	"time"

	"claudio/internal/model"
)

// TaskTransitions returns a task's status changes, oldest first, for debugging (GET
// /api/tasks/{id}/transitions). A task without history gets an empty, non-nil slice.
func (s *Store) TaskTransitions(id int64) ([]model.TaskTransition, error) {
	if _, err := s.GetTask(id); err != nil {
		return nil, err
	}
	rows, err := s.db.Query(`SELECT id, task_id, trigger, from_status, to_status, actor, detail, created_at
		FROM task_transitions WHERE task_id=? ORDER BY id`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.TaskTransition{}
	for rows.Next() {
		var tr model.TaskTransition
		var created int64
		if err := rows.Scan(&tr.ID, &tr.TaskID, &tr.Trigger, &tr.FromStatus, &tr.ToStatus, &tr.Actor, &tr.Detail, &created); err != nil {
			return nil, err
		}
		tr.CreatedAt = time.UnixMilli(created)
		out = append(out, tr)
	}
	return out, rows.Err()
}
```

(Use `s.db` or `s.pool` — whichever name the neighbouring read methods in `tasks.go` use.)

- [ ] **Step 4: Migration, only if Step 1 found none**

In `migrateTasks` (`internal/store/tasks.go:73`), next to the other `CREATE TABLE IF NOT EXISTS` statements, add:

```go
	if _, err := s.db.Exec(`CREATE TABLE IF NOT EXISTS task_transitions (
		id          INTEGER PRIMARY KEY,
		task_id     INTEGER NOT NULL REFERENCES tasks(id),
		trigger     TEXT NOT NULL,
		from_status TEXT NOT NULL,
		to_status   TEXT NOT NULL,
		actor       TEXT NOT NULL,
		detail      TEXT NOT NULL DEFAULT '',
		created_at  INTEGER NOT NULL
	);
	CREATE INDEX IF NOT EXISTS task_transitions_task ON task_transitions(task_id, id);`); err != nil {
		return err
	}
```

Run: `go test -race ./internal/store -run TestTaskTransitions -v` → PASS.

- [ ] **Step 5: Handler and test**

Replace the stub in `internal/api/transitions.go`:

```go
// listTransitions serves GET /api/tasks/{id}/transitions: the task's status changes, oldest
// first. For debugging; nothing in the app calls it.
func (s *Server) listTransitions(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, 400, "bad id")
		return
	}
	ts, err := s.Store.TaskTransitions(id)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, 404, err.Error())
	case err != nil:
		writeErr(w, 500, err.Error())
	default:
		writeJSON(w, 200, ts)
	}
}
```

Append to `transitions_test.go`:

```go
func TestListTransitionsRoute(t *testing.T) {
	srv, st, _ := newCappedServer(t, 4)
	task := readyTask(t, st, "claudio")
	var out []model.TaskTransition
	getJSON(t, fmt.Sprintf("%s/api/tasks/%d/transitions", srv.URL, task.ID), &out)
	if out == nil || len(out) != 0 {
		t.Fatalf("want an empty list, got %+v", out)
	}
	resp, err := http.Get(srv.URL + "/api/tasks/99999/transitions")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 404 {
		t.Fatalf("code %d", resp.StatusCode)
	}
}
```

`getJSON` decodes `[]` into a non-nil empty slice; if it leaves `out` nil for `[]`, assert on `len(out) != 0` only.

- [ ] **Step 6: Run and commit**

Run: `go test -race ./internal/api ./internal/store 2>&1 | tail -10` → PASS.

```bash
git add internal/api internal/store
git commit -m "api: GET /api/tasks/{id}/transitions, the history read path

Oldest first, 404 for an unknown task. The table is created idempotently; the rows are
written by the history plan."
```

---

### Task 6: Legacy routes as thin wrappers

**Files:**
- Modify: `internal/api/tasks.go` (`claimTask`, `completeTask`, `markMerged`, `holdTask`, `releaseTask`; delete the `notifyTask` shim from Task 3)
- Modify: `internal/api/transitions.go` (add `logLegacy`)
- Test: `internal/api/legacy_test.go` (create); update `hold_test.go`, `tasks_test.go`, `runner_test.go` where they assert the old permissive behaviour

**Mapping (spec §9):**

| Legacy request | Trigger (actor) | Refused |
|---|---|---|
| `POST /claim` | `claim` (runner) | 409 with the **task** as the body (as today) |
| `POST /complete` | `complete` from `running`, `retry_merge` from `needs_review` (agent) | 409 `TransitionConflict` (was a silent 200) |
| `POST /merged {ok:true}` | `merged` (runner) | 409 |
| `POST /merged {ok:false}` | `completing`→`merge_failed`, `running`→`session_lost`, `queued`→`launch_failed` (runner) | any other status: 409 |
| `POST /hold` | `hold` (user) | 409 |
| `POST /release` | `release` (user) | not on hold: **200** with the unchanged task, no event |

Every wrapper calls `logLegacy` first.

- [ ] **Step 1: Write the failing tests**

`internal/api/legacy_test.go`:

```go
package api

import (
	"encoding/json"
	"fmt"
	"testing"

	"claudio/internal/model"
)

func legacy(t *testing.T, srvURL string, id int64, route string, body any) (int, model.Task) {
	t.Helper()
	resp := post(t, fmt.Sprintf("%s/api/tasks/%d/%s", srvURL, id, route), body)
	defer resp.Body.Close()
	var task model.Task
	_ = json.NewDecoder(resp.Body).Decode(&task)
	return resp.StatusCode, task
}

var legacyClaim = model.ClaimRequest{RunnerMachine: "pc", WorktreePath: "/w", Branch: "b", TmuxSession: "s"}

func TestLegacyClaimComplete(t *testing.T) {
	srv, st, _ := newCappedServer(t, 4)
	task := readyTask(t, st, "claudio")
	if code, got := legacy(t, srv.URL, task.ID, "claim", legacyClaim); code != 200 || got.Status != model.TaskStatusRunning {
		t.Fatalf("claim: %d %+v", code, got)
	}
	// A second claim is refused with the task itself as the body, as the runner expects.
	if code, got := legacy(t, srv.URL, task.ID, "claim", legacyClaim); code != 409 || got.ID != task.ID {
		t.Fatalf("second claim: %d %+v", code, got)
	}
	if code, got := legacy(t, srv.URL, task.ID, "complete", model.CompleteRequest{Summary: "s"}); code != 200 || got.Status != model.TaskStatusCompleting {
		t.Fatalf("complete: %d %+v", code, got)
	}
	// complete on a completing task used to answer a silent 200.
	if code, _ := legacy(t, srv.URL, task.ID, "complete", nil); code != 409 {
		t.Fatalf("second complete: %d, want 409", code)
	}
}

func TestLegacyMergedPicksTheTrigger(t *testing.T) {
	srv, st, _ := newCappedServer(t, 4)

	merged := readyTask(t, st, "claudio")
	legacy(t, srv.URL, merged.ID, "claim", legacyClaim)
	legacy(t, srv.URL, merged.ID, "complete", nil)
	if code, got := legacy(t, srv.URL, merged.ID, "merged", model.MergedRequest{OK: true}); code != 200 || got.Status != model.TaskStatusDone {
		t.Fatalf("merged ok: %d %+v", code, got)
	}

	failedMerge := readyTask(t, st, "claudio")
	legacy(t, srv.URL, failedMerge.ID, "claim", legacyClaim)
	legacy(t, srv.URL, failedMerge.ID, "complete", nil)
	code, got := legacy(t, srv.URL, failedMerge.ID, "merged", model.MergedRequest{Error: "conflict"})
	if code != 200 || got.Status != model.TaskStatusNeedsReview || got.Error != "conflict" {
		t.Fatalf("merge failed: %d %+v", code, got)
	}

	lost := readyTask(t, st, "claudio")
	legacy(t, srv.URL, lost.ID, "claim", legacyClaim)
	if code, got := legacy(t, srv.URL, lost.ID, "merged", model.MergedRequest{Error: "gone"}); code != 200 || got.Status != model.TaskStatusNeedsReview {
		t.Fatalf("session lost: %d %+v", code, got)
	}

	never := readyTask(t, st, "claudio")
	if code, got := legacy(t, srv.URL, never.ID, "merged", model.MergedRequest{Error: "no worktree"}); code != 200 || got.Status != model.TaskStatusNeedsReview {
		t.Fatalf("launch failed: %d %+v", code, got)
	}

	// ok=false on a done task has no trigger: refused.
	if code, _ := legacy(t, srv.URL, merged.ID, "merged", model.MergedRequest{Error: "x"}); code != 409 {
		t.Fatalf("merged on done: %d", code)
	}
}

func TestLegacyCompleteFromNeedsReviewRetriesTheMerge(t *testing.T) {
	srv, st, _ := newCappedServer(t, 4)
	task := readyTask(t, st, "claudio")
	legacy(t, srv.URL, task.ID, "claim", legacyClaim)
	legacy(t, srv.URL, task.ID, "merged", model.MergedRequest{Error: "gone"}) // running → needs_review
	if code, got := legacy(t, srv.URL, task.ID, "complete", nil); code != 200 || got.Status != model.TaskStatusCompleting {
		t.Fatalf("retry: %d %+v", code, got)
	}
}

func TestLegacyReleaseOfAFreeTaskIsANoOp(t *testing.T) {
	srv, st, h := newCappedServer(t, 4)
	task := readyTask(t, st, "claudio")
	events, stop := h.Subscribe()
	defer stop()
	code, got := legacy(t, srv.URL, task.ID, "release", nil)
	if code != 200 || got.Status != model.TaskStatusQueued {
		t.Fatalf("release: %d %+v", code, got)
	}
	select {
	case e := <-events:
		t.Fatalf("a no-op release must not publish: %+v", e)
	default:
	}
}
```

Run: `go test ./internal/api -run TestLegacy -v 2>&1 | tail -20` → at least the "second complete: 409" assertion FAILS (old behaviour is 200).

- [ ] **Step 2: Rewrite the wrappers**

Add to `internal/api/transitions.go`:

```go
// logLegacy notes a call to a legacy route so the cutover can see whether anything still
// uses it. The routes are deleted once a day goes by without a line.
func logLegacy(r *http.Request, route string) {
	log.Printf("legacy route %s used by %s", route, r.RemoteAddr)
}
```

(import `"log"`.) In `internal/api/tasks.go`, replace the five handlers (keep each one's doc comment, shortened to say it wraps `Fire`) with:

```go
// pathID reads {id}, writing the 400 itself.
func pathID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, 400, "bad id")
		return 0, false
	}
	return id, true
}

// claimTask serves POST /api/tasks/{id}/claim: the legacy wrapper of the claim trigger. A
// refused claim answers 409 with the task itself, as the runner reads it.
func (s *Server) claimTask(w http.ResponseWriter, r *http.Request) {
	logLegacy(r, "/claim")
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var req model.ClaimRequest
	if !readJSON(w, r, &req) {
		return
	}
	task, err := s.fireTask(id, lifecycle.Claim, store.FireOpts{Actor: "runner", Args: lifecycle.Args{Claim: req}})
	if errors.Is(err, store.ErrTransitionRefused) || errors.Is(err, store.ErrConflict) {
		cur, gerr := s.Store.GetTask(id)
		if gerr != nil {
			writeErr(w, 500, gerr.Error())
			return
		}
		writeJSON(w, 409, cur)
		return
	}
	if err != nil {
		s.writeFireError(w, id, lifecycle.Claim, err)
		return
	}
	writeJSON(w, 200, task)
}

// completeTask serves POST /api/tasks/{id}/complete: the legacy wrapper of complete (from
// running) and retry_merge (from needs_review). A task in any other status answers 409.
func (s *Server) completeTask(w http.ResponseWriter, r *http.Request) {
	logLegacy(r, "/complete")
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var req model.CompleteRequest
	if r.ContentLength > 0 && !readJSON(w, r, &req) {
		return
	}
	cur, err := s.Store.GetTask(id)
	if err != nil {
		s.writeFireError(w, id, lifecycle.Complete, err)
		return
	}
	trigger := lifecycle.Complete
	if cur.Status == model.TaskStatusNeedsReview {
		trigger = lifecycle.RetryMerge
	}
	task, err := s.fireTask(id, trigger, store.FireOpts{Actor: "agent", Args: lifecycle.Args{Summary: req.Summary}})
	if err != nil {
		s.writeFireError(w, id, trigger, err)
		return
	}
	writeJSON(w, 200, task)
}

// mergedTrigger picks the trigger a legacy POST /merged stands for from the task's status.
func mergedTrigger(ok bool, status string) (lifecycle.Trigger, bool) {
	if ok {
		return lifecycle.Merged, true
	}
	switch status {
	case model.TaskStatusCompleting:
		return lifecycle.MergeFailed, true
	case model.TaskStatusRunning:
		return lifecycle.SessionLost, true
	case model.TaskStatusQueued:
		return lifecycle.LaunchFailed, true
	}
	return "", false
}

// markMerged serves POST /api/tasks/{id}/merged: the legacy wrapper of merged, merge_failed,
// session_lost and launch_failed, picked from the task's status.
func (s *Server) markMerged(w http.ResponseWriter, r *http.Request) {
	logLegacy(r, "/merged")
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var req model.MergedRequest
	if !readJSON(w, r, &req) {
		return
	}
	cur, err := s.Store.GetTask(id)
	if err != nil {
		s.writeFireError(w, id, lifecycle.Merged, err)
		return
	}
	trigger, ok := mergedTrigger(req.OK, cur.Status)
	if !ok {
		writeJSON(w, 409, conflictBody(fmt.Sprintf("cannot report a failed merge of a %s task", words(cur.Status)), cur))
		return
	}
	task, err := s.fireTask(id, trigger, store.FireOpts{Actor: "runner", Args: lifecycle.Args{Error: req.Error}})
	if err != nil {
		s.writeFireError(w, id, trigger, err)
		return
	}
	writeJSON(w, 200, task)
}

// holdTask serves POST /api/tasks/{id}/hold: the legacy wrapper of hold (a second call is the
// heartbeat that refreshes the lease). The optional body is a model.HoldRequest.
func (s *Server) holdTask(w http.ResponseWriter, r *http.Request) {
	logLegacy(r, "/hold")
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var req model.HoldRequest
	if r.ContentLength > 0 && !readJSON(w, r, &req) {
		return
	}
	args, err := transitionArgs(lifecycle.Hold, model.TransitionRequest{LeaseSeconds: req.LeaseSeconds})
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	task, err := s.fireTask(id, lifecycle.Hold, store.FireOpts{Actor: "user", Args: args})
	if err != nil {
		s.writeFireError(w, id, lifecycle.Hold, err)
		return
	}
	writeJSON(w, 200, task)
}

// releaseTask serves POST /api/tasks/{id}/release: the legacy wrapper of release. A task that
// is not on hold is returned unchanged with 200, as before; the new route answers 409.
func (s *Server) releaseTask(w http.ResponseWriter, r *http.Request) {
	logLegacy(r, "/release")
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	cur, err := s.Store.GetTask(id)
	if err != nil {
		s.writeFireError(w, id, lifecycle.Release, err)
		return
	}
	if cur.Status != model.TaskStatusOnHold {
		writeJSON(w, 200, cur)
		return
	}
	task, err := s.fireTask(id, lifecycle.Release, store.FireOpts{Actor: "user"})
	if err != nil {
		s.writeFireError(w, id, lifecycle.Release, err)
		return
	}
	writeJSON(w, 200, task)
}
```

Delete the `notifyTask` shim from `notify.go`. Add the `lifecycle` and `fmt` imports to `tasks.go`; remove `time` if unused. `ErrTaskStarted` is no longer mapped by `holdTask`; leave the error defined (plan 1 may still return it) and let `go vet` tell you if it is dead.

- [ ] **Step 3: Update tests that asserted the old behaviour**

Run: `go test -race ./internal/api 2>&1 | tail -40`. For each failure that asserts an old permissive result (a silent 200 on `/complete` from a wrong status, `ErrTaskStarted` text on a refused hold), update the expectation to the new 409 and put the reason in the commit message. Do not loosen any assertion that is about behaviour that did not change.

- [ ] **Step 4: Run and commit**

Run: `go vet ./... && go test -race ./internal/api -count=1 2>&1 | tail -10` → PASS.

```bash
git add internal/api
git commit -m "api: legacy claim/complete/merged/hold/release become wrappers over Fire

Each maps its request to a trigger and logs one line, so the cutover can see what still
calls it. /complete and /merged from a wrong status now answer 409 instead of a silent
200; /claim keeps the task as its 409 body and /release of a free task stays a 200 no-op."
```

---

### Task 7: PATCH takes title and prompt; status maps through the wrapper

**Files:**
- Modify: `internal/api/tasks.go` (`updateTask`)
- Test: `internal/api/legacy_test.go` (append), `internal/api/tasks_test.go` (adjust old permissive cases)

Rules (spec §5, §9): a PATCH may edit `title` and `prompt` only while the task is `holdable` (409 otherwise, D9). `status` still works during the window through plan 1's `UpdateTask` mapping (`queued`→`approve`, `draft`→`move_to_draft`, `cancelled`→`cancel`, `done`→`resolve`), logs a legacy line, and refusals are 409. `needs_review` is always 409. Plan 6 turns `status` into a 400; **do not do that here**.

- [ ] **Step 1: Write the failing tests**

Append to `legacy_test.go` (add imports `bytes`, `net/http`):

```go
func patch(t *testing.T, srvURL string, id int64, body any) (int, []byte) {
	t.Helper()
	b, _ := json.Marshal(body)
	req, _ := http.NewRequest(http.MethodPatch, fmt.Sprintf("%s/api/tasks/%d", srvURL, id), bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var raw json.RawMessage
	_ = json.NewDecoder(resp.Body).Decode(&raw)
	return resp.StatusCode, raw
}

func TestPatchEditsOnlyHoldableTasks(t *testing.T) {
	srv, st, _ := newCappedServer(t, 4)
	task := readyTask(t, st, "claudio")
	if code, raw := patch(t, srv.URL, task.ID, map[string]any{"title": "new", "prompt": "new prompt"}); code != 200 {
		t.Fatalf("edit queued: %d %s", code, raw)
	}
	legacy(t, srv.URL, task.ID, "claim", legacyClaim)
	code, raw := patch(t, srv.URL, task.ID, map[string]any{"prompt": "too late"})
	if code != 409 {
		t.Fatalf("edit running: %d %s", code, raw)
	}
	var c model.TransitionConflict
	_ = json.Unmarshal(raw, &c)
	if c.Error != "cannot edit a running task" || c.Task == nil {
		t.Fatalf("body: %s", raw)
	}
	// Sending the title and prompt it already has is not an edit.
	cur, _ := st.GetTask(task.ID)
	if code, raw := patch(t, srv.URL, task.ID, map[string]any{"title": cur.Title, "prompt": cur.Prompt}); code != 200 {
		t.Fatalf("unchanged text: %d %s", code, raw)
	}
}

func TestPatchStatusMapsToTriggers(t *testing.T) {
	srv, st, _ := newCappedServer(t, 4)
	task := readyTask(t, st, "claudio")
	if code, raw := patch(t, srv.URL, task.ID, map[string]any{"status": "draft"}); code != 200 {
		t.Fatalf("queued→draft: %d %s", code, raw)
	}
	if code, raw := patch(t, srv.URL, task.ID, map[string]any{"status": "queued"}); code != 200 {
		t.Fatalf("draft→queued: %d %s", code, raw)
	}
	if code, _ := patch(t, srv.URL, task.ID, map[string]any{"status": "needs_review"}); code != 409 {
		t.Fatalf("needs_review: %d, want 409", code)
	}
	if code, raw := patch(t, srv.URL, task.ID, map[string]any{"status": "cancelled"}); code != 200 {
		t.Fatalf("cancel: %d %s", code, raw)
	}
	// Nothing leaves cancelled any more.
	if code, _ := patch(t, srv.URL, task.ID, map[string]any{"status": "queued"}); code != 409 {
		t.Fatalf("un-cancel: %d, want 409", code)
	}
}
```

Run: `go test ./internal/api -run TestPatch -v 2>&1 | tail -20` → FAIL (edit of a running task returns 200).

- [ ] **Step 2: Implement**

Replace `updateTask` in `internal/api/tasks.go`:

```go
// updateTask serves PATCH /api/tasks/{id}: title and prompt, and only while the task is
// holdable (a started task's prompt was already handed to its agent). A body with status is
// the legacy way to change status: it maps to a trigger inside Store.UpdateTask until the
// cutover removes it; its refusals are 409, and needs_review has no trigger.
func (s *Server) updateTask(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var req model.UpdateTaskRequest
	if !readJSON(w, r, &req) {
		return
	}
	cur, err := s.Store.GetTask(id)
	if err != nil {
		s.writeFireError(w, id, "", err)
		return
	}
	if !cur.Holdable && ((req.Title != nil && strings.TrimSpace(*req.Title) != cur.Title) ||
		(req.Prompt != nil && strings.TrimSpace(*req.Prompt) != cur.Prompt)) {
		writeJSON(w, 409, conflictBody(fmt.Sprintf("cannot edit a %s task", words(cur.Status)), cur))
		return
	}
	if req.Status != nil {
		logLegacy(r, "PATCH status")
		if *req.Status == model.TaskStatusNeedsReview { // no trigger leads there from the app
			writeJSON(w, 409, conflictBody("cannot set status needs review by hand", cur))
			return
		}
	}
	task, err := s.Store.UpdateTask(id, req)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, 404, err.Error())
	case errors.Is(err, store.ErrInvalidTask):
		writeErr(w, 422, err.Error())
	case errors.Is(err, store.ErrTransitionRefused), errors.Is(err, store.ErrConflict):
		now, gerr := s.Store.GetTask(id)
		if gerr != nil {
			writeErr(w, 500, gerr.Error())
			return
		}
		writeJSON(w, 409, conflictBody(fmt.Sprintf("cannot change the status of a %s task", words(now.Status)), now))
	case err != nil:
		writeErr(w, 500, err.Error())
	default:
		s.Hub.Publish(model.Event{Type: "task.updated", Task: &task})
		writeJSON(w, 200, task)
	}
}
```

The push for a PATCH status change is dropped on purpose: its targets (`approve`, `move_to_draft`, `cancel`, `resolve`) call for none in the push table.

- [ ] **Step 3: Update old tests, run, commit**

Run: `go test -race ./internal/api ./cmd/... 2>&1 | tail -30`. Tests that un-cancel, reopen `done`, or PATCH a running task's status asserted behaviour the spec removes: change them to expect 409, reason in the commit.

```bash
git add internal/api
git commit -m "api: PATCH edits title and prompt of holdable tasks only; status stays a wrapper

A started task's prompt is already with its agent, so editing it is a 409 now. PATCH
status still maps to a trigger until the cutover; un-cancelling and reopening done are
refused because nothing leaves cancelled or done."
```

---

### Task 8: CLI and agent MCP (`claudio done`, `complete_task`)

**Files:**
- Modify: `cmd/claudio/main.go` (the `done` case near line 59), `cmd/claudio/main_test.go` (paths asserted at lines 39 and 58)
- Modify: `internal/proxy/client.go` (`CompleteTask`, near line 143), `internal/proxy/proxy_test.go` (`TestCompleteTaskTool`, line 293)

Both fire `complete` through the new route with actor `agent`. On a 409 whose `permitted` holds `retry_merge` (the task is in `needs_review`) they fire `retry_merge` (spec D10). On any other 409 they report the server's `error`.

- [ ] **Step 1: CLI test first**

In `cmd/claudio/main_test.go`, change the two expectations to the new path and body, and add the fallback case. The existing tests capture `gotPath`/`gotBody` from an `httptest` server; change them to:

```go
	if gotPath != "/api/tasks/7/transitions/complete" || gotBody["summary"] != "merged ok" || gotBody["actor"] != "agent" {
```

(and `/api/tasks/42/transitions/complete` at the second site). Add:

```go
func TestDoneFallsBackToRetryMergeFromNeedsReview(t *testing.T) {
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/complete") {
			w.WriteHeader(409)
			_, _ = w.Write([]byte(`{"error":"cannot complete a needs review task","status":"needs_review","permitted":["retry_merge","resolve"]}`))
			return
		}
		_, _ = w.Write([]byte(`{"id":9,"title":"t","status":"completing"}`))
	}))
	defer srv.Close()
	if err := run(srv.URL, srv.Client(), []string{"done", "9"}, "" /* envTaskID */); err != nil {
		t.Fatal(err)
	}
	want := []string{"/api/tasks/9/transitions/complete", "/api/tasks/9/transitions/retry_merge"}
	if !slices.Equal(paths, want) {
		t.Fatalf("paths %v, want %v", paths, want)
	}
}
```

Match the real entry-point name and signature the other tests in that file call (not `run` if it is called differently). Imports: `slices`, `strings`.

Run: `go test ./cmd/claudio` → FAIL (old path).

- [ ] **Step 2: Implement in the CLI**

In `cmd/claudio/main.go` replace the `done` post with:

```go
		out, err := fireTransition(client, baseURL, id, "complete", model.TransitionRequest{Actor: "agent", Summary: *summary})
		if err != nil {
			return err
		}
		fmt.Printf("task #%d (%s) -> %s\n", out.ID, out.Title, out.Status)
		return nil
```

and add:

```go
// fireTransition POSTs a trigger to the task. A 409 that permits retry_merge (the task is in
// needs_review) is retried once as retry_merge, so an agent's complete still re-queues a failed
// merge; any other refusal comes back as the server's message.
func fireTransition(c *http.Client, baseURL string, id int64, trigger string, req model.TransitionRequest) (model.Task, error) {
	var out model.Task
	url := fmt.Sprintf("%s/api/tasks/%d/transitions/%s", baseURL, id, trigger)
	err := postJSON(c, url, req, &out)
	if err == nil {
		return out, nil
	}
	var conflict model.TransitionConflict
	if trigger == "complete" && strings.Contains(err.Error(), "HTTP 409: ") {
		raw := err.Error()[strings.Index(err.Error(), "HTTP 409: ")+len("HTTP 409: "):]
		if json.Unmarshal([]byte(raw), &conflict) == nil && slices.Contains(conflict.Permitted, "retry_merge") {
			return fireTransition(c, baseURL, id, "retry_merge", req)
		}
		if conflict.Error != "" {
			return out, fmt.Errorf("claudio: %s", conflict.Error)
		}
	}
	return out, err
}
```

Imports: `encoding/json`, `slices`.

- [ ] **Step 3: Proxy client test and implementation**

In `internal/proxy/proxy_test.go` `TestCompleteTaskTool` (line 293) change the stub's expected path to `/api/tasks/<id>/transitions/complete` and add a second subtest that makes the stub answer 409 with `permitted:["retry_merge"]` for `complete` and 200 for `retry_merge`, asserting the tool returns the completing task. Then replace `Client.CompleteTask`:

```go
// CompleteTask fires complete on a running task, with an optional summary. When the task is in
// needs_review the server refuses with 409 and lists retry_merge among the permitted triggers;
// then the agent's call fires retry_merge instead.
func (c *Client) CompleteTask(ctx context.Context, id int64, summary string) (model.Task, error) {
	req := model.TransitionRequest{Actor: "agent", Summary: summary}
	for _, trigger := range []string{"complete", "retry_merge"} {
		var raw json.RawMessage
		path := fmt.Sprintf("/api/tasks/%d/transitions/%s", id, trigger)
		code, err := c.do(ctx, "POST", path, req, &raw, http.StatusConflict)
		if err != nil {
			return model.Task{}, err
		}
		if code != http.StatusConflict {
			var out model.Task
			return out, json.Unmarshal(raw, &out)
		}
		var conflict model.TransitionConflict
		if err := json.Unmarshal(raw, &conflict); err != nil {
			return model.Task{}, err
		}
		if trigger == "complete" && slices.Contains(conflict.Permitted, "retry_merge") {
			continue
		}
		return model.Task{}, errors.New(conflict.Error)
	}
	return model.Task{}, errors.New("complete refused")
}
```

`do` decodes any 2xx or 409 body into the `json.RawMessage`, so the code decides how to read it. Add imports `slices`, `errors` (and `encoding/json` if missing).

- [ ] **Step 4: Run and commit**

Run: `go test -race ./cmd/... ./internal/proxy 2>&1 | tail -15` → PASS.

```bash
git add cmd internal/proxy
git commit -m "cli, proxy: claudio done and complete_task fire complete through the transition route

On a 409 that permits retry_merge (the task is in needs_review) they fire that instead, so
an agent can still re-queue a failed merge; other refusals show the server's message."
```

---

### Task 9: Remote MCP connector (`internal/mcpremote`)

**Files:**
- Modify: `internal/mcpremote/client.go` (`QueueTask`, line 141), `internal/mcpremote/tools.go` (`TaskBrief`, `brief`, `approveTask`)
- Test: `internal/mcpremote/mcpremote_test.go`

- [ ] **Step 1: Failing tests**

In `internal/mcpremote/mcpremote_test.go`, find the existing test of `approve_task` (`grep -n 'approve' internal/mcpremote/mcpremote_test.go`) and (a) change the fake server's expectation from `PATCH /api/tasks/{id}` to `POST /api/tasks/{id}/transitions/approve`, and (b) add:

```go
func TestBriefCarriesActions(t *testing.T) {
	b := brief(model.Task{ID: 1, Status: "queued", DisplayStatus: "queued", Holdable: true,
		Actions: []model.TaskAction{{Trigger: "move_to_draft", Style: "default"}, {Trigger: "cancel", Style: "destructive"}}})
	if b.DisplayStatus != "queued" || !b.Holdable || !slices.Equal(b.Actions, []string{"move_to_draft", "cancel"}) {
		t.Fatalf("brief: %+v", b)
	}
}
```

Run: `go test ./internal/mcpremote` → FAIL.

- [ ] **Step 2: Implement**

`client.go`: replace `QueueTask` with

```go
// ApproveTask fires the approve trigger: a draft joins the queue, as the graph's Approve does.
func (c *Client) ApproveTask(ctx context.Context, id int64) (model.Task, error) {
	var out model.Task
	return out, c.call(ctx, "POST", fmt.Sprintf("/api/tasks/%d/transitions/approve", id), model.TransitionRequest{Actor: "user"}, &out)
}
```

and update its caller. In `tools.go` add to `TaskBrief`:

```go
	DisplayStatus string   `json:"display_status,omitempty"`
	Holdable      bool     `json:"holdable,omitempty"`
	Actions       []string `json:"actions,omitempty"` // the triggers the user may fire now, e.g. approve, cancel
```

and in `brief()` fill them (`Actions` from `t.Actions[i].Trigger`). In `approveTask`, keep the on-hold message and the orchestrator-pending check, and replace the `t.Status != Draft` case with the table's answer:

```go
	case !slices.ContainsFunc(t.Actions, func(a model.TaskAction) bool { return a.Trigger == "approve" }):
		return TaskOutput{}, fmt.Errorf("task %d is %s, not a draft: only drafts can be approved", id, t.Status)
```

Order the cases: on_hold, then this one, then the orchestrator check. Then `c.ApproveTask`.

- [ ] **Step 3: Run and commit**

Run: `go test -race ./internal/mcpremote 2>&1 | tail -10` → PASS.

```bash
git add internal/mcpremote
git commit -m "mcpremote: approve through the transition route; briefs carry display_status and actions"
```

---

### Task 10: Document the API and run the whole gate

**Files:**
- Modify: `docs/task-lifecycle.md` (created by plan 1; if it is missing, create it with just this section), `README.md` only if it lists the task routes (`grep -n 'tasks/{id}/\(claim\|complete\|merged\)' README.md docs/*.md`)

- [ ] **Step 1: Add an "API" section to `docs/task-lifecycle.md`**

Write: the route `POST /api/tasks/{id}/transitions/{trigger}` with its body fields and the response table from Task 4; the task fields (`status`, `prev_status`, `display_status`, `needs_approval`, `holdable`, `actions[{trigger,style}]`); `GET /api/tasks/{id}/transitions`; "PATCH takes title and prompt, 409 on a non-holdable task"; the legacy mapping table from Task 6 marked "deleted at the cutover"; and the push-by-trigger table. Update any other doc that names the legacy routes as the way to change status.

- [ ] **Step 2: Full gate**

```bash
go vet ./... && go test -race ./... && ./.claudio/check
```

Expected: all pass. `.claudio/check` also runs the dictation and review-UI checks and, where swiftly is installed, the Swift core tests; this plan touches no Swift, so a failure there is not caused by it: report it, do not fix it here.

- [ ] **Step 3: Confirm the tree is clean and commit**

```bash
git add docs
git commit -m "docs: task lifecycle API, display fields and the legacy-route mapping"
git status --short
```

Expected: `git status --short` prints nothing.

---

## Self-review (done against the spec)

**Spec coverage.**

| Requirement | Task |
|---|---|
| §5 `POST …/transitions/{trigger}`, codes 200/400/404/409/422, 409 body, hub publish, push table | 3, 4 |
| §5 display fields on every task (`actions`, `display_status`, `needs_approval` always, `holdable`) | 1, 2 |
| §5 PATCH limited to title and prompt, 409 for non-holdable (D9) | 7 |
| §5/§6 `GET /api/tasks/{id}/transitions` (D11) | 5 |
| §5 CLI and MCP (`claudio done`, `complete_task`; D10 `retry_merge` fallback) | 8 |
| §9 legacy routes as wrappers with log line and the mapping table | 6, 7 |
| §14 phase 2 "push by trigger (replaces `taskEvent`)" | 3 |
| Remote connector's approve moved off PATCH (consistent with D7, not in the spec text) | 9 |

Not in scope by design: runner callers (plan 3), history writes (plan 4), iOS (plan 5), PATCH `status` → 400 and wrapper deletion (plan 6). The `task_transitions` table creation is idempotent in Task 5 so plan 4 may land before or after.

**Placeholders:** none intended. Two steps (Task 2 step 2, Task 8 step 3) tell the engineer to read plan 1's code and adapt to what it actually named; both say exactly what to look for and give the final code.

**Type consistency:** `model.TaskAction{Trigger, Style}`, `model.TransitionRequest`, `model.TransitionConflict{Error, Status, Permitted, Task}`, `model.TaskTransition`, `lifecycle.Holdable`, `Server.fireTask`, `Server.writeFireError`, `conflictBody`, `words`, `transitionArgs`, `pathID`, `logLegacy`, `triggerEvent`, `notifyTrigger`, `Store.TaskTransitions`, `mcpremote.Client.ApproveTask` are each defined once and used under the same name later.
