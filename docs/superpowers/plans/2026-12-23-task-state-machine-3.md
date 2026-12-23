# Task State Machine, Phase 3: Runner, Reaper, Orchestrator and Agent Callers — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use subagent-driven-development (recommended) or executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Every status change a runner, the reaper, an agent (MCP proxy or `claudio done`) asks for goes through `POST /api/tasks/{id}/transitions/{trigger}` as a named trigger (`claim`, `launch_failed`, `merged`, `merge_failed`, `session_lost`, `complete`, `retry_merge`) instead of `/claim`, `/merged` and `/complete`; a 409 means "already moved", not an error to retry; `stillRunning` is gone; cancelling a running task stops its agent through `session_kills`.

**Architecture:** The runner gets one `Client.Fire` and one helper, `fireOrMoved`, that turns a 409 into a logged no-op. `handleRun`, `handleMerge`, `Reap` and `Reconcile` call it with the trigger that names what happened. The reaper's check-then-act `stillRunning` re-read is replaced by the server's compare-and-set (the 409). The proxy and CLI fire `complete`, and on a 409 whose `permitted` list holds `retry_merge` they fire that (D10). Cancelling a running task is already queued by the server (phase 1's `OnCancelled` hook writes the `session_kills` row); this plan proves the runner takes it and frees the slot.

**Tech Stack:** Go 1.27 (`net/http`, `httptest`), `claudio/internal/{runner,proxy,model}`, `cmd/claudio`. No new dependencies.

**Spec:** `docs/superpowers/specs/2026-12-23-task-state-machine-design.md`, §8 (runner, reaper, orchestrator and agents) and §14 phase 3.

---

## Scope and prerequisites

**This plan owns (spec §8, §14 phase 3):** `runner.Client.Fire`; `handleRun` (launch failure, claim); `handleMerge`; `Reap` (drop `stillRunning`); `Reconcile`; the 409-is-not-an-error rule; the runner's cancelled-session kill; the proxy's `complete_task` and the CLI's `claudio done` with the `retry_merge` fallback; removal of the runner's calls to the legacy routes.

**Other plans own (do not do them here):**
- Phase 1: `internal/lifecycle`, `Store.Fire`, `OnCancelled` writing `session_kills` (D3), store callers (`settleDrafts`, `ApproveProject`, review decision, `adoptEdgeProject`, pass `replace_task_id`) moved to `fire` with actor `orchestrator`.
- Phase 2: the HTTP route, the 409 body, display fields, push per trigger, legacy-route wrappers.
- Phase 4: `task_transitions`. Phase 5: iOS. Phase 6: deleting the legacy routes, `model.MergedRequest`, `UpdateTaskRequest.Status`.

**The orchestrator, in this plan:** the runner's orchestrator pass (`handleOrchestrate`) never writes a task status itself; it posts suggestions and the server applies them with `fire` (phase 1). So there is no runner code to change for it. Task 8 adds a guard test so the runner, proxy and CLI can never call a legacy status route again.

**No deploy.** Nothing here changes the iOS app. Runners, proxy and CLI are rebuilt on each machine in phase 6.

**Wire facts this plan relies on (from spec §5, §9):**
- Route: `POST /api/tasks/{id}/transitions/{trigger}`; JSON body fields `actor`, `summary`, `error`, `lease_seconds`, `runner_machine`, `worktree_path`, `branch`, `tmux_session`.
- 409 body: `{"error": "...", "status": "running", "permitted": ["complete","cancel"], "task": {...}}`.
- `actor` values used here: `runner`, `reaper`, `agent`.
- Trigger wire names: `claim`, `launch_failed`, `merged`, `merge_failed`, `session_lost`, `complete`, `retry_merge`.

**Test style:** package `runner` already has `newTestAPI(t)` (real `store` + real `api.Server` on `httptest`), `runningTask(t, st, session)` and `fakeActivityTmux(t, map)` in `reaper_test.go`. Reuse them. New stub-server tests use the helper from Task 2.

**Check the prerequisites before Task 1:**

- [ ] **Step 0a: Confirm phases 1 and 2 are on this branch**

Run:
```bash
cd /home/grillermo/c/claudio/.worktrees/task-442
ls internal/lifecycle && grep -n "transitions/{trigger}" internal/api/*.go
```
Expected: the package lists and a route line prints. If either is missing, stop: phases 1 and 2 must land first (spec §14: phases 1 → 2 → 3 are ordered).

- [ ] **Step 0b: Check which request types phase 2 already added**

Run:
```bash
grep -n "type TransitionRequest\|type TransitionRefusal" internal/model/*.go
```
Expected: either both are found (skip the matching sub-step in Task 1) or neither (Task 1 adds them). If they exist with other field names, use the existing names everywhere this plan says `TransitionRequest`/`TransitionRefusal`.

---

## File Structure

| File | Change | Responsibility |
|---|---|---|
| `internal/model/model.go` | modify (only if missing) | `TransitionRequest` (body) and `TransitionRefusal` (409 body) shared by runner, proxy and CLI |
| `internal/runner/client.go` | modify | add `Fire`; delete `ClaimTask` and `MarkMerged` (Task 8) |
| `internal/runner/transitions.go` | create | trigger and actor names, `fireOrMoved` |
| `internal/runner/transitions_test.go` | create | stub-server helper, `fireOrMoved` tests |
| `internal/runner/runner.go` | modify | `handleRun`, `handleMerge`, `Reconcile`, kill log line |
| `internal/runner/reaper.go` | modify | `Reap` fires `session_lost`; `stillRunning` deleted |
| `internal/runner/runner_test.go`, `reaper_test.go`, `client_test.go` | modify | new behaviour tests; fake routes renamed |
| `internal/runner/legacy_routes_test.go` | create | guard: no legacy status route left in non-test code |
| `internal/proxy/client.go`, `tools.go` | modify | `CompleteTask` fires `complete`, falls back to `retry_merge` |
| `internal/proxy/proxy_test.go` | modify | fallback tests |
| `cmd/claudio/main.go`, `main_test.go` | modify | `claudio done` uses the new route and the same fallback |

---

### Task 1: `model` request types and `runner.Client.Fire`

**Files:**
- Modify: `internal/model/model.go` (next to `ClaimRequest`, ~line 662) — only the types that Step 0b found missing
- Modify: `internal/runner/client.go`
- Test: `internal/runner/client_test.go`

- [ ] **Step 1: Add the shared types (skip any that already exist)**

In `internal/model/model.go`, after `MergedRequest`:

```go
// TransitionRequest is the optional body of POST /api/tasks/{id}/transitions/{trigger}.
// Fields a trigger does not use are ignored by the server.
type TransitionRequest struct {
	Actor         string `json:"actor,omitempty"`
	Summary       string `json:"summary,omitempty"`
	Error         string `json:"error,omitempty"`
	LeaseSeconds  int    `json:"lease_seconds,omitempty"`
	RunnerMachine string `json:"runner_machine,omitempty"`
	WorktreePath  string `json:"worktree_path,omitempty"`
	Branch        string `json:"branch,omitempty"`
	TmuxSession   string `json:"tmux_session,omitempty"`
}

// TransitionRefusal is the 409 body of the transitions route: the trigger is not permitted from
// the task's current status (or lost a race). Permitted lists the user-facing triggers that are.
type TransitionRefusal struct {
	Error     string   `json:"error"`
	Status    string   `json:"status"`
	Permitted []string `json:"permitted"`
	Task      *Task    `json:"task,omitempty"`
}
```

- [ ] **Step 2: Write the failing client test**

In `internal/runner/client_test.go`, in the fake server's `switch`, add this case next to the `/claim` and `/merged` ones (keep those for now; Task 8 removes them):

```go
		case "/api/tasks/3/transitions/merged":
			var body model.TransitionRequest
			json.NewDecoder(r.Body).Decode(&body)
			if body.Actor != "runner" {
				w.WriteHeader(400)
				return
			}
			json.NewEncoder(w).Encode(model.Task{ID: 3, Status: "done"})
		case "/api/tasks/4/transitions/merged":
			w.WriteHeader(409)
			w.Write([]byte(`{"error":"cannot merged a done task","status":"done","permitted":[]}`))
```

and, after the `MarkMerged` assertions:

```go
	fired, err := c.Fire(ctx, 3, "merged", model.TransitionRequest{Actor: "runner"})
	if err != nil || fired.Status != "done" {
		t.Fatalf("Fire: %+v %v", fired, err)
	}
	if _, err := c.Fire(ctx, 4, "merged", model.TransitionRequest{Actor: "runner"}); !errors.Is(err, ErrConflict) {
		t.Fatalf("Fire on a 409: want ErrConflict, got %v", err)
	}
```

Add `"errors"` to the file's imports if missing. If the fake handler's variable for the request is not named `r`, use its name.

- [ ] **Step 3: Run it and see it fail**

Run: `go test ./internal/runner -run TestClient -v 2>&1 | tail -20` (use the actual test function name in `client_test.go`; `grep -n "^func Test" internal/runner/client_test.go`)
Expected: FAIL to compile, `c.Fire undefined`.

- [ ] **Step 4: Implement `Fire`**

In `internal/runner/client.go`, after `MarkMerged`:

```go
// Fire fires one lifecycle trigger on a task (POST /api/tasks/{id}/transitions/{trigger}). A 409
// (the trigger is not permitted from the task's current status, or another actor won the race)
// comes back as ErrConflict wrapping the server's message.
func (c *Client) Fire(ctx context.Context, id int64, trigger string, req model.TransitionRequest) (model.Task, error) {
	var out model.Task
	path := fmt.Sprintf("/api/tasks/%d/transitions/%s", id, url.PathEscape(trigger))
	err := c.doJSON(ctx, http.MethodPost, path, req, &out)
	return out, err
}
```

- [ ] **Step 5: Run the test**

Run: `go test ./internal/runner -run TestClient -v 2>&1 | tail -20`
Expected: PASS.

- [ ] **Step 6: Commit**

```bash
git add internal/model/model.go internal/runner/client.go internal/runner/client_test.go
git commit -m "runner: Client.Fire for the transitions route" -m "Co-Authored-By: Claude Sonnet 5.5 <noreply@anthropic.com>"
```

---

### Task 2: trigger names and `fireOrMoved`

**Files:**
- Create: `internal/runner/transitions.go`
- Create: `internal/runner/transitions_test.go`

`fireOrMoved` is the one place that says a 409 is not an error. Every later task uses it.

- [ ] **Step 1: Write the failing test and the stub-server helper**

Create `internal/runner/transitions_test.go`:

```go
package runner

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"claudio/internal/model"
)

// fired is one request the stub server saw.
type fired struct {
	Method, Path string
	Body         model.TransitionRequest
}

// stubServer answers every request with the status in codes[path] (200 and a {"id":..} task when
// absent) and records them in order. It stands in for claudio-server in tests that only care
// which trigger the runner fired.
type stubServer struct {
	*httptest.Server
	mu    sync.Mutex
	seen  []fired
	codes map[string]int
}

func newStubServer(t *testing.T, codes map[string]int, running []model.Task) *stubServer {
	t.Helper()
	s := &stubServer{codes: codes}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body model.TransitionRequest
		if r.Method == http.MethodPost {
			json.NewDecoder(r.Body).Decode(&body)
		}
		s.mu.Lock()
		s.seen = append(s.seen, fired{r.Method, r.URL.Path, body})
		code := s.codes[r.URL.Path]
		s.mu.Unlock()
		if r.Method == http.MethodGet && r.URL.Path == "/api/tasks" {
			json.NewEncoder(w).Encode(running)
			return
		}
		if code == http.StatusConflict {
			w.WriteHeader(code)
			w.Write([]byte(`{"error":"cannot do that","status":"done","permitted":[]}`))
			return
		}
		json.NewEncoder(w).Encode(model.Task{ID: 1, Status: "running"})
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *stubServer) requests() []fired {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]fired(nil), s.seen...)
}

func TestFireOrMovedTreatsAConflictAsAlreadyMoved(t *testing.T) {
	srv := newStubServer(t, map[string]int{"/api/tasks/9/transitions/merged": 409}, nil)
	r := &Runner{Client: NewClient(srv.URL, srv.Client())}

	moved, err := r.fireOrMoved(context.Background(), 9, triggerMerged, model.TransitionRequest{Actor: actorRunner})
	if err != nil || !moved {
		t.Fatalf("a 409 is not an error: want moved=true, nil; got moved=%v err=%v", moved, err)
	}
	moved, err = r.fireOrMoved(context.Background(), 10, triggerMerged, model.TransitionRequest{Actor: actorRunner})
	if err != nil || moved {
		t.Fatalf("a 200 means it fired: want moved=false, nil; got moved=%v err=%v", moved, err)
	}
}

func TestFireOrMovedReturnsOtherErrors(t *testing.T) {
	srv := newStubServer(t, nil, nil)
	srv.Close() // connection refused
	r := &Runner{Client: NewClient(srv.URL, srv.Client())}
	if _, err := r.fireOrMoved(context.Background(), 9, triggerMerged, model.TransitionRequest{}); err == nil {
		t.Fatal("want a network failure returned")
	}
}
```

- [ ] **Step 2: Run it and see it fail**

Run: `go test ./internal/runner -run TestFireOrMoved -v 2>&1 | tail -10`
Expected: FAIL to compile (`fireOrMoved`, `triggerMerged`, `actorRunner` undefined).

- [ ] **Step 3: Implement**

Create `internal/runner/transitions.go`:

```go
package runner

import (
	"context"
	"errors"
	"log"

	"claudio/internal/model"
)

// Trigger names on the wire (spec §3). The server owns which status each may leave; the runner
// only says what happened.
const (
	triggerClaim        = "claim"
	triggerLaunchFailed = "launch_failed"
	triggerMerged       = "merged"
	triggerMergeFailed  = "merge_failed"
	triggerSessionLost  = "session_lost"
)

// Actors, recorded in the task's history. They are declared by the caller and are not authorization.
const (
	actorRunner = "runner"
	actorReaper = "reaper"
)

// fireOrMoved fires a trigger. A 409 means another actor already moved the task (the user
// cancelled or resolved it, or the agent completed in the reaper's window): that is logged and
// reported as moved=true, never as an error, and nothing is retried. Any other failure is returned.
func (r *Runner) fireOrMoved(ctx context.Context, id int64, trigger string, req model.TransitionRequest) (moved bool, err error) {
	_, err = r.Client.Fire(ctx, id, trigger, req)
	if errors.Is(err, ErrConflict) {
		log.Printf("task #%d: %s refused, it has already moved on: %v", id, trigger, err)
		return true, nil
	}
	return false, err
}
```

- [ ] **Step 4: Run the tests**

Run: `go test ./internal/runner -run TestFireOrMoved -v 2>&1 | tail -10`
Expected: PASS (2 tests).

- [ ] **Step 5: Commit**

```bash
git add internal/runner/transitions.go internal/runner/transitions_test.go
git commit -m "runner: fireOrMoved, a 409 on a trigger means the task already moved" -m "Co-Authored-By: Claude Sonnet 5.5 <noreply@anthropic.com>"
```

---

### Task 3: `handleRun` fires `launch_failed` and `claim`

**Files:**
- Modify: `internal/runner/runner.go` (`handleRun`, ~lines 267-296)
- Test: `internal/runner/runner_test.go`

Today a worktree or launch failure calls `MarkMerged(ok=false)` on a `queued` task and the error is dropped (`_, _ =`). It becomes `launch_failed` (queued → needs_review). The claim becomes `Fire(claim)`; a 409 still kills the session just launched.

- [ ] **Step 1: Write the failing tests**

Append to `internal/runner/runner_test.go`:

```go
func TestHandleRunFiresLaunchFailedWhenTheWorktreeFails(t *testing.T) {
	srv := newStubServer(t, nil, nil)
	r := &Runner{
		Client:  NewClient(srv.URL, srv.Client()),
		Machine: "pc",
		AppsDir: t.TempDir(), // no repo for the app, so PrepareWorktree fails
	}
	err := r.handleRun(context.Background(), model.Task{ID: 5, App: "ghost", Title: "T"}, nil, nil)
	if err == nil {
		t.Fatal("want the worktree error returned")
	}
	reqs := srv.requests()
	if len(reqs) != 1 || reqs[0].Path != "/api/tasks/5/transitions/launch_failed" {
		t.Fatalf("want exactly one launch_failed, got %+v", reqs)
	}
	if reqs[0].Body.Actor != "runner" || reqs[0].Body.Error == "" {
		t.Fatalf("want actor runner and the error text, got %+v", reqs[0].Body)
	}
}

func TestHandleRunStillReturnsTheLaunchErrorWhenTheTaskWasCancelled(t *testing.T) {
	srv := newStubServer(t, map[string]int{"/api/tasks/5/transitions/launch_failed": 409}, nil)
	r := &Runner{Client: NewClient(srv.URL, srv.Client()), Machine: "pc", AppsDir: t.TempDir()}
	if err := r.handleRun(context.Background(), model.Task{ID: 5, App: "ghost"}, nil, nil); err == nil {
		t.Fatal("the launch error must still be returned when launch_failed gets a 409")
	}
}
```

Add `"context"` to the imports of `runner_test.go` if missing.

- [ ] **Step 2: Run and see them fail**

Run: `go test ./internal/runner -run TestHandleRun -v 2>&1 | tail -15`
Expected: FAIL, the stub sees `/api/tasks/5/merged` instead of the `launch_failed` route.

- [ ] **Step 3: Implement**

Replace `handleRun` in `internal/runner/runner.go`:

```go
func (r *Runner) handleRun(ctx context.Context, task model.Task, upTasks []model.Task, upQs []model.Question) error {
	repoDir := filepath.Join(r.AppsDir, task.App)
	wtPath, branch, err := PrepareWorktree(ctx, repoDir, task.ID)
	if err != nil {
		return r.failLaunch(ctx, task.ID, err)
	}
	prompt := ComposeTaskPrompt(task, upTasks, upQs)
	session, err := r.launchTask(ctx, wtPath, branch, task.ID, task.Kind, prompt)
	if err != nil {
		return r.failLaunch(ctx, task.ID, err)
	}
	_, err = r.Client.Fire(ctx, task.ID, triggerClaim, model.TransitionRequest{
		Actor:         actorRunner,
		RunnerMachine: r.Machine,
		WorktreePath:  wtPath,
		Branch:        branch,
		TmuxSession:   session,
	})
	if errors.Is(err, ErrConflict) {
		// Another runner claimed it, or the task was cancelled while the agent started.
		r.tmuxKillSession(ctx, session)
		return nil
	}
	if err != nil {
		return err
	}
	r.mu.Lock()
	r.active[task.ID] = session
	r.mu.Unlock()
	return nil
}

// failLaunch tells the server the task never started (queued -> needs_review) and returns cause.
// A 409 means the task was cancelled or taken meanwhile; that is logged, and cause is still returned.
func (r *Runner) failLaunch(ctx context.Context, id int64, cause error) error {
	_, ferr := r.fireOrMoved(ctx, id, triggerLaunchFailed, model.TransitionRequest{Actor: actorRunner, Error: cause.Error()})
	if ferr != nil {
		log.Printf("task #%d: could not report the launch failure: %v", id, ferr)
	}
	return cause
}
```

- [ ] **Step 4: Run the tests**

Run: `go test ./internal/runner -run 'TestHandleRun|TestRunner' -v 2>&1 | tail -20`
Expected: PASS. Then the whole package: `go test ./internal/runner 2>&1 | tail -5` — Expected: `ok`. (Existing full-flow tests claim through the real API now; they pass only if phase 2's route exists.)

- [ ] **Step 5: Commit**

```bash
git add internal/runner/runner.go internal/runner/runner_test.go
git commit -m "runner: handleRun fires launch_failed and claim instead of MarkMerged and ClaimTask" -m "Co-Authored-By: Claude Sonnet 5.5 <noreply@anthropic.com>"
```

---

### Task 4: `handleMerge` fires `merged` and `merge_failed`

**Files:**
- Modify: `internal/runner/runner.go` (`handleMerge`, ~lines 298-313)
- Test: `internal/runner/runner_test.go`

- [ ] **Step 1: Write the failing tests**

Append to `internal/runner/runner_test.go`:

```go
func TestHandleMergeFiresMergeFailedWhenTheMergeFails(t *testing.T) {
	srv := newStubServer(t, nil, nil)
	r := &Runner{
		Client:  NewClient(srv.URL, srv.Client()),
		Machine: "pc",
		AppsDir: t.TempDir(), // no repo, so the merge fails
		active:  map[int64]string{7: "claude-7"},
	}
	err := r.handleMerge(context.Background(), model.Task{ID: 7, App: "ghost", Branch: "claudio/task-7", WorktreePath: "/nope"})
	if err != nil {
		t.Fatalf("a reported merge failure is not an error: %v", err)
	}
	reqs := srv.requests()
	if len(reqs) != 1 || reqs[0].Path != "/api/tasks/7/transitions/merge_failed" {
		t.Fatalf("want exactly one merge_failed, got %+v", reqs)
	}
	if reqs[0].Body.Actor != "runner" || reqs[0].Body.Error == "" {
		t.Fatalf("want actor runner and the error text, got %+v", reqs[0].Body)
	}
	if r.ActiveSlots() != 0 {
		t.Fatalf("want the slot freed, got %d", r.ActiveSlots())
	}
}

func TestHandleMergeIgnoresAConflict(t *testing.T) {
	srv := newStubServer(t, map[string]int{"/api/tasks/7/transitions/merge_failed": 409}, nil)
	r := &Runner{
		Client:  NewClient(srv.URL, srv.Client()),
		Machine: "pc",
		AppsDir: t.TempDir(),
		active:  map[int64]string{7: "claude-7"},
	}
	if err := r.handleMerge(context.Background(), model.Task{ID: 7, App: "ghost"}); err != nil {
		t.Fatalf("a 409 means the user already moved the task; want nil, got %v", err)
	}
	if r.ActiveSlots() != 0 {
		t.Fatalf("want the slot freed, got %d", r.ActiveSlots())
	}
}
```

- [ ] **Step 2: Run and see them fail**

Run: `go test ./internal/runner -run TestHandleMerge -v 2>&1 | tail -15`
Expected: FAIL (the stub sees `/merged`).

- [ ] **Step 3: Implement**

Replace `handleMerge`:

```go
func (r *Runner) handleMerge(ctx context.Context, task model.Task) error {
	defer r.freeSlot(task.ID)
	repoDir := filepath.Join(r.AppsDir, task.App)
	if err := MergeAndCleanup(ctx, repoDir, task.WorktreePath, task.Branch, r.CheckTimeout); err != nil {
		_, ferr := r.fireOrMoved(ctx, task.ID, triggerMergeFailed, model.TransitionRequest{Actor: actorRunner, Error: err.Error()})
		return ferr
	}
	if task.TmuxSession != "" {
		r.tmuxKillSession(ctx, task.TmuxSession)
	}
	_, ferr := r.fireOrMoved(ctx, task.ID, triggerMerged, model.TransitionRequest{Actor: actorRunner})
	return ferr
}
```

The `defer` keeps the old behaviour (slot freed after the call on every path).

- [ ] **Step 4: Run the package**

Run: `go test ./internal/runner 2>&1 | tail -8`
Expected: `ok`. The existing end-to-end merge test (`merged result.txt on main`, `runner_test.go` ~line 137) now reaches `done` through `merged`.

- [ ] **Step 5: Commit**

```bash
git add internal/runner/runner.go internal/runner/runner_test.go
git commit -m "runner: handleMerge fires merged and merge_failed, a 409 is already-moved" -m "Co-Authored-By: Claude Sonnet 5.5 <noreply@anthropic.com>"
```

---

### Task 5: `Reap` and `Reconcile` fire `session_lost`; delete `stillRunning`

**Files:**
- Modify: `internal/runner/reaper.go`, `internal/runner/runner.go` (`Reconcile`)
- Test: `internal/runner/reaper_test.go`, `internal/runner/runner_test.go`

The old `stillRunning` re-listed running tasks to dodge a race with `complete_task`; the race window stayed open. The server's compare-and-set closes it: `session_lost` is only permitted from `running`, so a task that completed meanwhile answers 409.

- [ ] **Step 1: Write the failing tests**

Append to `internal/runner/reaper_test.go`:

```go
func TestReapFiresSessionLostWithoutReListing(t *testing.T) {
	task := model.Task{ID: 5, Title: "gone", TmuxSession: "claude-gone", Status: "running"}
	srv := newStubServer(t, nil, []model.Task{task})
	r := &Runner{
		Client:  NewClient(srv.URL, srv.Client()),
		Machine: "pc",
		TmuxBin: fakeActivityTmux(t, map[string]string{}), // every session is gone
		active:  map[int64]string{5: "claude-gone"},
	}
	if err := r.Reap(context.Background()); err != nil {
		t.Fatalf("Reap: %v", err)
	}
	var lists, lost int
	for _, q := range srv.requests() {
		switch {
		case q.Method == "GET" && q.Path == "/api/tasks":
			lists++
		case q.Path == "/api/tasks/5/transitions/session_lost":
			lost++
			if q.Body.Actor != "reaper" || !strings.Contains(q.Body.Error, "ended without calling complete_task") {
				t.Fatalf("want actor reaper and the reason, got %+v", q.Body)
			}
		}
	}
	if lists != 1 || lost != 1 {
		t.Fatalf("want one list (no stillRunning re-read) and one session_lost, got %d and %d: %+v", lists, lost, srv.requests())
	}
	if r.ActiveSlots() != 0 {
		t.Fatalf("want the slot freed, got %d", r.ActiveSlots())
	}
}

func TestReapTreatsAConflictAsAlreadyMoved(t *testing.T) {
	task := model.Task{ID: 5, Title: "gone", TmuxSession: "claude-gone", Status: "running"}
	srv := newStubServer(t, map[string]int{"/api/tasks/5/transitions/session_lost": 409}, []model.Task{task})
	r := &Runner{
		Client:  NewClient(srv.URL, srv.Client()),
		Machine: "pc",
		TmuxBin: fakeActivityTmux(t, map[string]string{}),
		active:  map[int64]string{5: "claude-gone"},
	}
	if err := r.Reap(context.Background()); err != nil {
		t.Fatalf("a 409 is not a reaper failure; Reap returned %v", err)
	}
	if r.ActiveSlots() != 0 {
		t.Fatalf("want the slot freed on a conflict, got %d", r.ActiveSlots())
	}
}
```

Append to `internal/runner/runner_test.go`:

```go
func TestReconcileFiresSessionLostForAMissingSession(t *testing.T) {
	task := model.Task{ID: 8, Title: "orphan", TmuxSession: "claude-orphan", Status: "running"}
	srv := newStubServer(t, nil, []model.Task{task})
	fakeTmux := filepath.Join(t.TempDir(), "tmux")
	if err := os.WriteFile(fakeTmux, []byte("#!/bin/sh\nexit 1\n"), 0755); err != nil {
		t.Fatal(err)
	}
	r := &Runner{Client: NewClient(srv.URL, srv.Client()), Machine: "pc", TmuxBin: fakeTmux}
	if err := r.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	var got *fired
	for _, q := range srv.requests() {
		if q.Path == "/api/tasks/8/transitions/session_lost" {
			q := q
			got = &q
		}
	}
	if got == nil || got.Body.Actor != "runner" || !strings.Contains(got.Body.Error, "not found on runner startup") {
		t.Fatalf("want session_lost by the runner with the startup reason, got %+v", srv.requests())
	}
}
```

Add `"os"` and `"path/filepath"` to `runner_test.go` imports if missing.

- [ ] **Step 2: Run and see them fail**

Run: `go test ./internal/runner -run 'TestReap|TestReconcile' -v 2>&1 | tail -20`
Expected: FAIL (`/merged` seen, and two lists).

- [ ] **Step 3: Implement the reaper change**

In `internal/runner/reaper.go`, replace the loop body's tail (from the `// complete_task may have landed` comment through `r.freeSlot(t.ID)`) with:

```go
		log.Printf("reaper: task #%d (%s) %s -> needs_review", t.ID, t.Title, reason)
		// session_lost is permitted only from running: if complete_task, the user or another
		// runner moved the task since the list, the server answers 409 and nothing is overwritten.
		if _, err := r.fireOrMoved(ctx, t.ID, triggerSessionLost, model.TransitionRequest{Actor: actorReaper, Error: reason}); err != nil {
			fail(t, err)
			continue
		}
		r.freeSlot(t.ID)
```

Delete the whole `stillRunning` function. Update the doc comment of `Reap`: replace "and complete_task still works from needs_review" with "and complete_task still works from needs_review (it fires retry_merge)" — keep the rest.

- [ ] **Step 4: Implement the Reconcile change**

In `internal/runner/runner.go`, replace the `_, _ = r.Client.MarkMerged(...)` call in `Reconcile` with:

```go
		if _, err := r.fireOrMoved(ctx, t.ID, triggerSessionLost, model.TransitionRequest{
			Actor: actorRunner,
			Error: fmt.Sprintf("tmux session %q not found on runner startup", t.TmuxSession),
		}); err != nil {
			log.Printf("reconcile: task #%d: %v", t.ID, err)
		}
```

- [ ] **Step 5: Run the package**

Run: `go test ./internal/runner 2>&1 | tail -8`
Expected: `ok`, including the existing `TestReapFlagsGoneAndIdleSessions` and `TestReapLeavesATaskThatJustCompleted` (the latter now passes because the server answers 409, not because of a re-read).

- [ ] **Step 6: Confirm `stillRunning` is gone**

Run: `grep -rn "stillRunning" --include=*.go . ; echo "exit=$?"`
Expected: no lines, `exit=1`.

- [ ] **Step 7: Commit**

```bash
git add internal/runner/reaper.go internal/runner/runner.go internal/runner/reaper_test.go internal/runner/runner_test.go
git commit -m "runner: reaper and reconcile fire session_lost, stillRunning removed" -m "The server's compare-and-set replaces the check-then-act re-read." -m "Co-Authored-By: Claude Sonnet 5.5 <noreply@anthropic.com>"
```

---

### Task 6: cancelling a running task stops its agent (`session_kills`)

**Files:**
- Modify: `internal/runner/runner.go` (the `"kill"` case, ~line 204)
- Test: `internal/runner/reaper_test.go`

Phase 1's `OnCancelled` hook queues the `session_kills` row (D3). This task proves the runner side end to end through the real API and fixes the log line, which still says "deleted".

- [ ] **Step 1: Write the failing tests**

Append to `internal/runner/reaper_test.go` (add `"net/http"` and `"strings"` imports if missing):

```go
// cancelOverHTTP fires cancel on a task through the real transitions route.
func cancelOverHTTP(t *testing.T, base string, id int64) {
	t.Helper()
	resp, err := http.Post(fmt.Sprintf("%s/api/tasks/%d/transitions/cancel", base, id), "application/json", strings.NewReader(`{"actor":"user"}`))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("cancel: HTTP %d", resp.StatusCode)
	}
}

func TestStepKillsSessionOfCancelledRunningTask(t *testing.T) {
	st, ts := newTestAPI(t)
	task := runningTask(t, st, "claude-cancelled")
	other := runningTask(t, st, "claude-other")
	cancelOverHTTP(t, ts.URL, task.ID)

	log := filepath.Join(t.TempDir(), "tmux.log")
	fakeTmux := filepath.Join(t.TempDir(), "tmux")
	if err := os.WriteFile(fakeTmux, []byte("#!/bin/sh\necho \"$@\" >> "+log+"\n"), 0755); err != nil {
		t.Fatal(err)
	}
	r := &Runner{
		Client:       NewClient(ts.URL, ts.Client()),
		Machine:      "pc",
		TmuxBin:      fakeTmux,
		PollTimeoutS: 1,
		active:       map[int64]string{task.ID: "claude-cancelled", other.ID: "claude-other"},
	}
	if err := r.Step(context.Background()); err != nil {
		t.Fatalf("Step: %v", err)
	}
	got, _ := os.ReadFile(log)
	if strings.TrimSpace(string(got)) != "kill-session -t =claude-cancelled" {
		t.Fatalf("want only the cancelled task's session killed, tmux got %q", got)
	}
	if r.ActiveSlots() != 1 {
		t.Fatalf("want the cancelled task's slot freed, got %d active", r.ActiveSlots())
	}
	if after, _ := st.GetTask(task.ID); after.Status != model.TaskStatusCancelled {
		t.Fatalf("the task stays cancelled, got %s", after.Status)
	}
}

func TestReapIgnoresACancelledTask(t *testing.T) {
	st, ts := newTestAPI(t)
	task := runningTask(t, st, "claude-cancelled")
	cancelOverHTTP(t, ts.URL, task.ID)
	r := &Runner{
		Client:  NewClient(ts.URL, ts.Client()),
		Machine: "pc",
		TmuxBin: fakeActivityTmux(t, map[string]string{}), // the session is already gone
	}
	if err := r.Reap(context.Background()); err != nil {
		t.Fatalf("Reap: %v", err)
	}
	if after, _ := st.GetTask(task.ID); after.Status != model.TaskStatusCancelled {
		t.Fatalf("a cancelled task is not running, so it is never flagged; got %s", after.Status)
	}
}
```

- [ ] **Step 2: Run them**

Run: `go test ./internal/runner -run 'TestStepKillsSessionOfCancelled|TestReapIgnoresACancelled' -v 2>&1 | tail -15`
Expected: PASS if phase 1's `OnCancelled` queues the kill. If `TestStepKillsSessionOfCancelledRunningTask` FAILS with "tmux got ''", the phase 1 hook is missing or wrong: fix it in `internal/store` (the hook named `OnCancelled`): when the task left `running` and has a `tmux_session` and `runner_machine`, run

```go
if _, err := s.db.Exec(`INSERT INTO session_kills(task_id, runner_machine, tmux_session, created_at) VALUES(?,?,?,?)`,
	task.ID, task.RunnerMachine, task.TmuxSession, s.Now().UnixMilli()); err != nil {
	return err
}
```

using the transaction's `*Store` (never the pool: single connection), and re-run.

- [ ] **Step 3: Fix the kill log line**

In `internal/runner/runner.go`, change the message in the `"kill"` case:

```go
			log.Printf("task #%d cancelled or deleted: killing tmux session %q", work.Kill.TaskID, work.Kill.TmuxSession)
```

- [ ] **Step 4: Run the package**

Run: `go test ./internal/runner 2>&1 | tail -8`
Expected: `ok`.

- [ ] **Step 5: Commit**

```bash
git add internal/runner/runner.go internal/runner/reaper_test.go
git commit -m "runner: tests that cancelling a running task kills its session through session_kills" -m "Co-Authored-By: Claude Sonnet 5.5 <noreply@anthropic.com>"
```

---

### Task 7: agents fire `complete`, with the `retry_merge` fallback (D10)

**Files:**
- Modify: `internal/proxy/client.go` (`CompleteTask`), `cmd/claudio/main.go` (`done`)
- Test: `internal/proxy/proxy_test.go`, `cmd/claudio/main_test.go`

An agent's `complete_task` on a `needs_review` task used to move it to `completing`. Now the client fires `complete`; the server answers 409 with `permitted`; when that list holds `retry_merge`, the client fires it. Nothing else is guessed. A task that is not completable (`completing`, `done`, `cancelled`) now gives the caller the server's message instead of a silent 200.

- [ ] **Step 1: Write the failing proxy tests**

Append to `internal/proxy/proxy_test.go` (imports: `context`, `encoding/json`, `net/http`, `net/http/httptest`, `strings`, `testing`, `claudio/internal/model` — most are already there):

```go
// completeStub answers complete with firstCode/firstBody, and retry_merge with 200.
func completeStub(t *testing.T, firstCode int, firstBody string, paths *[]string) *Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*paths = append(*paths, r.URL.Path)
		switch r.URL.Path {
		case "/api/tasks/3/transitions/complete":
			w.WriteHeader(firstCode)
			w.Write([]byte(firstBody))
		case "/api/tasks/3/transitions/retry_merge":
			json.NewEncoder(w).Encode(model.Task{ID: 3, Status: "completing", Summary: "again"})
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(srv.Close)
	return &Client{BaseURL: srv.URL, HTTP: srv.Client(), MaxBackoff: 10 * time.Millisecond}
}

func TestCompleteTaskFiresComplete(t *testing.T) {
	var paths []string
	c := completeStub(t, 200, `{"id":3,"status":"completing"}`, &paths)
	task, err := c.CompleteTask(context.Background(), 3, "all done")
	if err != nil || task.Status != "completing" {
		t.Fatalf("got %+v, %v", task, err)
	}
	if len(paths) != 1 || paths[0] != "/api/tasks/3/transitions/complete" {
		t.Fatalf("want one complete request, got %v", paths)
	}
}

func TestCompleteTaskFallsBackToRetryMergeFromNeedsReview(t *testing.T) {
	var paths []string
	c := completeStub(t, 409, `{"error":"cannot complete a needs review task","status":"needs_review","permitted":["retry_merge","resolve"]}`, &paths)
	task, err := c.CompleteTask(context.Background(), 3, "again")
	if err != nil || task.Status != "completing" {
		t.Fatalf("got %+v, %v", task, err)
	}
	if len(paths) != 2 || paths[1] != "/api/tasks/3/transitions/retry_merge" {
		t.Fatalf("want complete then retry_merge, got %v", paths)
	}
}

func TestCompleteTaskReturnsTheServersMessageWhenNothingFits(t *testing.T) {
	var paths []string
	c := completeStub(t, 409, `{"error":"cannot complete a done task","status":"done","permitted":[]}`, &paths)
	_, err := c.CompleteTask(context.Background(), 3, "")
	if err == nil || !strings.Contains(err.Error(), "cannot complete a done task") {
		t.Fatalf("want the server's message, got %v", err)
	}
	if len(paths) != 1 {
		t.Fatalf("want no retry_merge when it is not permitted, got %v", paths)
	}
}
```

Add `"time"` to the imports if missing.

- [ ] **Step 2: Run and see them fail**

Run: `go test ./internal/proxy -run TestCompleteTask -v 2>&1 | tail -15`
Expected: FAIL (the client still posts `/complete`).

- [ ] **Step 3: Implement the proxy client**

In `internal/proxy/client.go`, replace `CompleteTask` (and add `fireTransition`):

```go
// CompleteTask hands a running task to the runner to merge. From needs_review the server refuses
// complete with a 409 whose permitted list holds retry_merge; this then fires that, so which
// trigger runs stays explicit and in the server's table (spec D10). Any other refusal comes back
// as an error carrying the server's message.
func (c *Client) CompleteTask(ctx context.Context, id int64, summary string) (model.Task, error) {
	req := model.TransitionRequest{Actor: "agent", Summary: summary}
	task, refusal, err := c.fireTransition(ctx, id, "complete", req)
	if err != nil || refusal == nil {
		return task, err
	}
	if !slices.Contains(refusal.Permitted, "retry_merge") {
		return model.Task{}, fmt.Errorf("complete_task: %s", refusal.Error)
	}
	task, refusal, err = c.fireTransition(ctx, id, "retry_merge", req)
	if err != nil {
		return model.Task{}, err
	}
	if refusal != nil {
		return model.Task{}, fmt.Errorf("complete_task: %s", refusal.Error)
	}
	return task, nil
}

// fireTransition posts one trigger. A 409 comes back as a refusal and a nil error.
func (c *Client) fireTransition(ctx context.Context, id int64, trigger string, req model.TransitionRequest) (model.Task, *model.TransitionRefusal, error) {
	var raw json.RawMessage
	path := fmt.Sprintf("/api/tasks/%d/transitions/%s", id, trigger)
	code, err := c.do(ctx, "POST", path, req, &raw, http.StatusConflict)
	if err != nil {
		return model.Task{}, nil, err
	}
	if code == http.StatusConflict {
		var ref model.TransitionRefusal
		if err := json.Unmarshal(raw, &ref); err != nil {
			return model.Task{}, nil, fmt.Errorf("%s: unreadable 409: %w", trigger, err)
		}
		return model.Task{}, &ref, nil
	}
	var task model.Task
	if err := json.Unmarshal(raw, &task); err != nil {
		return model.Task{}, nil, fmt.Errorf("%s: unreadable answer: %w", trigger, err)
	}
	return task, nil, nil
}
```

Add `"slices"` to the imports of `client.go` (`encoding/json`, `net/http`, `fmt` are already there; check).

- [ ] **Step 4: Run the proxy package**

Run: `go test ./internal/proxy 2>&1 | tail -10`
Expected: `ok`, including the existing `TestCompleteTaskTool` (real server, running task → `complete` → `completing`).

- [ ] **Step 5: Write the failing CLI tests**

In `cmd/claudio/main_test.go`, update the two existing assertions to the new route and body:
- `gotPath != "/api/tasks/7/complete"` → `gotPath != "/api/tasks/7/transitions/complete"`
- `gotPath != "/api/tasks/42/complete"` → `gotPath != "/api/tasks/42/transitions/complete"`

(their `gotBody["summary"]` checks stay). Then append:

```go
func TestCLIDoneFallsBackToRetryMerge(t *testing.T) {
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		if r.URL.Path == "/api/tasks/7/transitions/complete" {
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write([]byte(`{"error":"cannot complete a needs review task","status":"needs_review","permitted":["retry_merge","resolve"]}`))
			return
		}
		_ = json.NewEncoder(w).Encode(model.Task{ID: 7, Title: "T", Status: "completing"})
	}))
	defer srv.Close()

	if err := run(srv.URL, srv.Client(), []string{"done", "7"}, ""); err != nil {
		t.Fatal(err)
	}
	if len(paths) != 2 || paths[1] != "/api/tasks/7/transitions/retry_merge" {
		t.Fatalf("want complete then retry_merge, got %v", paths)
	}
}

func TestCLIDoneShowsTheServersRefusal(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusConflict)
		_, _ = w.Write([]byte(`{"error":"cannot complete a done task","status":"done","permitted":[]}`))
	}))
	defer srv.Close()

	err := run(srv.URL, srv.Client(), []string{"done", "7"}, "")
	if err == nil || !strings.Contains(err.Error(), "cannot complete a done task") {
		t.Fatalf("want the server's message, got %v", err)
	}
}
```

- [ ] **Step 6: Run and see them fail**

Run: `go test ./cmd/claudio -run TestCLIDone -v 2>&1 | tail -15`
Expected: FAIL (still posts `/complete`).

- [ ] **Step 7: Implement the CLI**

In `cmd/claudio/main.go`, replace the `postJSON(... "/complete" ...)` call in the `done` case with:

```go
		out, err := completeTask(client, baseURL, id, *summary)
		if err != nil {
			return err
		}
```

(remove the now-duplicate `var out model.Task` line above it), and add:

```go
// completeTask fires complete on the task. When the server refuses with a permitted list that
// holds retry_merge (the task is in needs_review), it fires that instead.
func completeTask(c *http.Client, baseURL string, id int64, summary string) (model.Task, error) {
	req := model.TransitionRequest{Actor: "agent", Summary: summary}
	for _, trigger := range []string{"complete", "retry_merge"} {
		var out model.Task
		refusal, err := postTransition(c, fmt.Sprintf("%s/api/tasks/%d/transitions/%s", baseURL, id, trigger), req, &out)
		if err != nil {
			return model.Task{}, err
		}
		if refusal == nil {
			return out, nil
		}
		if trigger == "retry_merge" || !slices.Contains(refusal.Permitted, "retry_merge") {
			return model.Task{}, fmt.Errorf("claudio: %s", refusal.Error)
		}
	}
	return model.Task{}, fmt.Errorf("claudio: unreachable")
}

// postTransition posts a trigger. A 409 comes back as a refusal and a nil error; any other
// non-2xx is an error, worded as postJSON words it.
func postTransition(c *http.Client, url string, body model.TransitionRequest, out *model.Task) (*model.TransitionRefusal, error) {
	b, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("claudio: %w", err)
	}
	resp, err := c.Post(url, "application/json", bytes.NewReader(b))
	if err != nil {
		return nil, fmt.Errorf("claudio: %w", err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("claudio: %w", err)
	}
	if resp.StatusCode == http.StatusConflict {
		var ref model.TransitionRefusal
		if err := json.Unmarshal(data, &ref); err != nil {
			return nil, fmt.Errorf("claudio: HTTP 409: %s", strings.TrimSpace(string(data)))
		}
		return &ref, nil
	}
	if resp.StatusCode/100 != 2 {
		return nil, fmt.Errorf("claudio: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(data)))
	}
	if len(data) > 0 {
		if err := json.Unmarshal(data, out); err != nil {
			return nil, fmt.Errorf("claudio: %w", err)
		}
	}
	return nil, nil
}
```

Add `"slices"` to the imports if missing (`bytes`, `encoding/json`, `io`, `net/http`, `strings`, `fmt` are already used by `postJSON`).

- [ ] **Step 8: Run the CLI and proxy packages**

Run: `go test ./cmd/claudio ./internal/proxy 2>&1 | tail -10`
Expected: both `ok`. `TestCLIHTTPError` (404 text) still passes.

- [ ] **Step 9: Commit**

```bash
git add internal/proxy/client.go internal/proxy/proxy_test.go cmd/claudio/main.go cmd/claudio/main_test.go
git commit -m "proxy, cli: complete_task and claudio done fire complete, with retry_merge on a refusal" -m "Co-Authored-By: Claude Sonnet 5.5 <noreply@anthropic.com>"
```

---

### Task 8: drop the legacy runner calls, add the guard, run everything

**Files:**
- Modify: `internal/runner/client.go` (delete `ClaimTask`, `MarkMerged`), `internal/runner/client_test.go`
- Create: `internal/runner/legacy_routes_test.go`

- [ ] **Step 1: Write the guard test**

Create `internal/runner/legacy_routes_test.go`:

```go
package runner

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// legacyRoute matches a call to one of the status routes that phase 6 deletes. Runners, the proxy
// and the CLI must use POST /api/tasks/{id}/transitions/{trigger} (spec §9).
var legacyRoute = regexp.MustCompile(`/api/tasks/(%d|\{id\})/(claim|complete|merged|hold|release)\b`)

func TestNoCallerUsesALegacyStatusRoute(t *testing.T) {
	var dirs = []string{".", "../proxy", "../../cmd/claudio", "../../cmd/claudio-runner", "../../cmd/claudio-proxy"}
	for _, dir := range dirs {
		files, err := filepath.Glob(filepath.Join(dir, "*.go"))
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range files {
			if strings.HasSuffix(f, "_test.go") {
				continue
			}
			src, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			if loc := legacyRoute.FindIndex(src); loc != nil {
				t.Errorf("%s calls a legacy status route (%q); fire a trigger instead", f, src[loc[0]:loc[1]])
			}
		}
	}
}
```

- [ ] **Step 2: Run it and see it fail**

Run: `go test ./internal/runner -run TestNoCallerUsesALegacyStatusRoute -v 2>&1 | tail -10`
Expected: FAIL naming `internal/runner/client.go` (the old `ClaimTask` and `MarkMerged` paths).

- [ ] **Step 3: Delete the old client methods and their test lines**

In `internal/runner/client.go` delete `ClaimTask` and `MarkMerged`. In `internal/runner/client_test.go` delete the `/api/tasks/3/claim` and `/api/tasks/3/merged` cases and their `ClaimTask` and `MarkMerged` assertions (the `Fire` assertions from Task 1 cover them). Run `grep -rn "MarkMerged\|\.ClaimTask" --include=*.go internal/runner cmd` — Expected: only `st.ClaimTask` (store, in test helpers) remains; no `Client.` use.

- [ ] **Step 4: Run the guard**

Run: `go test ./internal/runner -run TestNoCallerUsesALegacyStatusRoute -v 2>&1 | tail -10`
Expected: PASS.

- [ ] **Step 5: Run the whole gate**

Run: `go vet ./... && go test -race ./... 2>&1 | tail -20 && ./.claudio/check 2>&1 | tail -10`
Expected: no vet output, every package `ok`, check exits 0. A failing test outside this plan's files means a phase 1 or 2 regression; do not paper over it here.

- [ ] **Step 6: Commit**

```bash
git add internal/runner/client.go internal/runner/client_test.go internal/runner/legacy_routes_test.go
git commit -m "runner: remove ClaimTask and MarkMerged, guard against legacy status routes" -m "Co-Authored-By: Claude Sonnet 5.5 <noreply@anthropic.com>"
```

---

## Self-review

**Spec coverage (§8 table and §14 phase 3):**

| Requirement | Task |
|---|---|
| `Client.Fire` mapping 409 to `ErrConflict` | 1 |
| 409 on `merged`/`merge_failed`/`session_lost` is logged, slot freed, moves on | 2, 4, 5 |
| `handleRun` worktree/launch failure → `launch_failed` | 3 |
| `handleRun` claim → `Fire(claim)`, conflict kills the session | 3 |
| `handleMerge` → `merged` / `merge_failed` | 4 |
| `Reap` → `session_lost` actor `reaper`, `stillRunning` deleted | 5 |
| `Reconcile` → `session_lost` actor `runner` | 5 |
| Orchestrator pass: server-side `fire`, actor `orchestrator` (phase 1); runner has no status write | Scope section, guard in 8 |
| Proxy `complete_task` and `claudio done` fire `complete`, `retry_merge` from the 409's `permitted` (D10) | 7 |
| Cancel running task stops the agent via `session_kills` (D3) | 6 |
| Legacy runner calls gone (so phase 6 can delete the routes) | 8 |

**Placeholder scan:** no TBD/TODO; every code step has code. The conditional steps (0b, the `OnCancelled` repair in 6.2) state the exact condition and the exact fix.

**Type consistency:** `model.TransitionRequest` (fields `Actor`, `Summary`, `Error`, `RunnerMachine`, `WorktreePath`, `Branch`, `TmuxSession`) and `model.TransitionRefusal` (`Error`, `Status`, `Permitted`, `Task`) are used identically in Tasks 1, 2, 3, 4, 5, 7. Runner helpers: `fireOrMoved(ctx, id, trigger, req) (bool, error)`, `failLaunch(ctx, id, cause) error`, constants `triggerClaim/LaunchFailed/Merged/MergeFailed/SessionLost`, `actorRunner/actorReaper`. Test helpers: `newStubServer(t, codes, running)`, `(*stubServer).requests() []fired`, `fired{Method, Path, Body}`.

**Behaviour changes to expect (all spec-accepted, §9):** an agent completing a `completing`/`done` task now gets an error with the server's message instead of a silent 200; the runner no longer retries or errors on a 409.
