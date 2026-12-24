# Holds, Hand-out and Passes Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use subagent-driven-development (recommended) or executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A task being edited is never started or rewritten under the user, and no agent runs for a task that changed or went away.

**Architecture:** Each open editor holds a task under its own name, and the task leaves `on_hold` when the last one leaves. The runner claims the exact revision it was handed and stops the session when the claim is refused. An orchestrator pass skips drafts that were edited after the pass read them.

**Tech Stack:** Go standard library, SQLite; tests with `go test`; the runner uses tmux

---

## Before you start

- **Scenarios fixed:** T2, N4, T3, T4, T9, T10, T15 (the claim; see the open items in `design.md`). They are described in `docs/concurrency/audit.md` and `docs/concurrency/live-tests.md`.
- **Design:** `docs/concurrency/design.md`, sections 1 and 3.
- **Depends on:** plan 1 (`Task.Revision`, `FireOpts`, `edited_at`).
- **Can run in parallel with:** plan 5.
- **Files other plans also edit:** `internal/model/model.go` and `internal/store/tasks.go` with plans 1, 3 and 8; `internal/store/fire.go`, `internal/store/revision.go` and `internal/api/transitions.go` with plan 1. Run after plan 1 and before plan 3.

The code below was compiled and tested commit by commit in a scratch clone of `fee6e67`, with the plans this one depends on applied. A `diff` block is a git patch: save it and run `git apply --recount <file>`, or make the same edit by hand when `main` has moved. Line numbers are those before the task.

Never test against the production server or database. `docs/concurrency/audit.md` ("Live test setup") shows how to start a separate one.

## File structure

| File | Change | Responsibility here |
|---|---|---|
| `internal/api/hold_test.go` | edit | tests |
| `internal/api/transitions.go` | edit | passes `holder` on |
| `internal/model/model.go` | edit | `holder` |
| `internal/runner/claim_test.go` | new | tests |
| `internal/runner/client.go` | edit | `expected_revision`, `ErrNotFound`, `Task` |
| `internal/runner/runner.go` | edit | claim with a revision, retry, stop the session |
| `internal/store/fire.go` | edit | uses the holders on hold, release and approve |
| `internal/store/holders.go` | new | one lease per editor |
| `internal/store/holders_test.go` | new | tests |
| `internal/store/pass_edit_test.go` | new | tests |
| `internal/store/revision.go` | edit | was this draft edited during the pass |
| `internal/store/tasks.go` | edit | schema, cleanup, and a pass skips edited drafts |

### Task 1: Give every open editor its own hold

T2 and N4. A new table, `task_holds`, has one lease per editor. `holder` is a name the client makes up; every older client shares the empty name and so keeps today's behaviour. Approving while somebody else is typing only changes where the task goes once it is released, so nothing runs with a half-edited prompt.

**Files:**
- Modify: `internal/api/transitions.go:82-88`
- Modify: `internal/model/model.go:364-369`
- Modify: `internal/store/fire.go:47-52, 119-124, 176-191`
- Create: `internal/store/holders.go`
- Modify: `internal/store/tasks.go:101-106, 695-700`
- Test: `internal/api/hold_test.go`
- Test: `internal/store/holders_test.go` (new)

- [ ] **Step 1: Write the failing tests**

Change `internal/api/hold_test.go`:

```diff
diff --git a/internal/api/hold_test.go b/internal/api/hold_test.go
--- a/internal/api/hold_test.go
+++ b/internal/api/hold_test.go
@@ -103,3 +103,21 @@ func TestRunnerNextReleasesAnExpiredHold(t *testing.T) {
 
 // setClock moves the store's clock. Requests are not in flight, so no handler reads Now meanwhile.
 func setClock(st *store.Store, t time.Time) { st.Now = func() time.Time { return t } }
+
+// T2 over HTTP: an older app (no holder) leaving does not end a newer app's hold.
+func TestHoldersAreSeparateOverHTTP(t *testing.T) {
+	srv, st, _ := newCappedServer(t, 4)
+	task := readyTask(t, st, "claudio")
+	transition(t, srv.URL, task.ID, "hold", model.TransitionRequest{Holder: "mac-1"})
+	transition(t, srv.URL, task.ID, "hold", nil)
+	if code, raw := transition(t, srv.URL, task.ID, "release", nil); code != 200 {
+		t.Fatalf("release: %d %s", code, raw)
+	}
+	if w := nextWork(t, srv, "runner=pc&timeout=1"); w.Kind != "none" {
+		t.Fatalf("handed out while the Mac edits: %+v", w)
+	}
+	transition(t, srv.URL, task.ID, "release", model.TransitionRequest{Holder: "mac-1"})
+	if w := nextWork(t, srv, "runner=pc&timeout=1"); w.Kind != "run" {
+		t.Fatalf("not handed out after both left: %+v", w)
+	}
+}
```

Create `internal/store/holders_test.go`:

```go
package store

import (
	"testing"
	"time"

	"claudio/internal/lifecycle"
	"claudio/internal/model"
)

func fireAs(t *testing.T, s *Store, id int64, trig lifecycle.Trigger, holder string) model.Task {
	t.Helper()
	out, err := s.Fire(id, trig, FireOpts{Holder: holder})
	if err != nil {
		t.Fatalf("%s by %q: %v", trig, holder, err)
	}
	return out
}

func wantNotReady(t *testing.T, s *Store, why string) {
	t.Helper()
	if next, err := s.NextReadyTask(); err != nil || next != nil {
		t.Fatalf("%s: handed out %+v, %v", why, next, err)
	}
}

// T2: one editor leaving must not end the other's hold.
func TestReleaseOnlyEndsTheCallersHold(t *testing.T) {
	s, now := newStore(t)
	task := holdFixture(t, s, model.TaskStatusQueued)
	fireAs(t, s, task.ID, lifecycle.Hold, "mac")
	*now = now.Add(time.Minute)
	held := fireAs(t, s, task.ID, lifecycle.Hold, "phone")
	if want := now.Add(model.DefaultHoldLease); !held.HoldUntil.Equal(want) {
		t.Fatalf("hold_until %v, want the later lease %v", held.HoldUntil, want)
	}
	out := fireAs(t, s, task.ID, lifecycle.Release, "phone")
	if out.Status != model.TaskStatusOnHold || !out.HoldUntil.Equal(now.Add(model.DefaultHoldLease-time.Minute)) {
		t.Fatalf("after the phone left: %+v", out)
	}
	wantNotReady(t, s, "the Mac still edits")
	if out = fireAs(t, s, task.ID, lifecycle.Release, "mac"); out.Status != model.TaskStatusQueued {
		t.Fatalf("after both left: %s", out.Status)
	}
}

// N4: approving elsewhere is remembered, and takes effect when the last editor leaves.
func TestApproveWaitsForTheOtherEditor(t *testing.T) {
	s, _ := newStore(t)
	task := holdFixture(t, s, model.TaskStatusDraft)
	fireAs(t, s, task.ID, lifecycle.Hold, "phone")
	out := fireAs(t, s, task.ID, lifecycle.Approve, "mac")
	if out.Status != model.TaskStatusOnHold || out.DisplayStatus != model.TaskStatusQueued || out.Revision <= task.Revision {
		t.Fatalf("approve during an edit: %+v", out)
	}
	wantNotReady(t, s, "the phone still edits")
	if out = fireAs(t, s, task.ID, lifecycle.Release, "phone"); out.Status != model.TaskStatusQueued {
		t.Fatalf("released to %s", out.Status)
	}
}

func TestApproveFromTheOnlyEditorIsImmediate(t *testing.T) {
	s, _ := newStore(t)
	task := holdFixture(t, s, model.TaskStatusDraft)
	fireAs(t, s, task.ID, lifecycle.Hold, "phone")
	if out := fireAs(t, s, task.ID, lifecycle.Approve, "phone"); out.Status != model.TaskStatusQueued {
		t.Fatalf("got %s", out.Status)
	}
}

func TestAnExpiredHolderNoLongerCounts(t *testing.T) {
	s, now := newStore(t)
	task := holdFixture(t, s, model.TaskStatusQueued)
	fireAs(t, s, task.ID, lifecycle.Hold, "crashed")
	*now = now.Add(model.DefaultHoldLease - time.Second)
	fireAs(t, s, task.ID, lifecycle.Hold, "phone")
	*now = now.Add(time.Minute)
	if out := fireAs(t, s, task.ID, lifecycle.Release, "phone"); out.Status != model.TaskStatusQueued {
		t.Fatalf("got %s", out.Status)
	}
	var rows int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM task_holds`).Scan(&rows); err != nil || rows != 0 {
		t.Fatalf("%d holds left, %v", rows, err)
	}
}
```

- [ ] **Step 2: Run them and see them fail**

```bash
go test ./internal/api/ -run '^(TestHoldersAreSeparateOverHTTP)$'
go test ./internal/store/ -run '^(TestReleaseOnlyEndsTheCallersHold|TestApproveWaitsForTheOtherEditor|TestApproveFromTheOnlyEditorIsImmediate|TestAnExpiredHolderNoLongerCounts)$'
```

Expected: FAIL. The output includes:

```text
internal/api/hold_test.go:111:66: unknown field Holder in struct literal of type model.TransitionRequest
internal/api/hold_test.go:119:69: unknown field Holder in struct literal of type model.TransitionRequest
internal/store/holders_test.go:13:40: unknown field Holder in struct literal of type FireOpts
```


- [ ] **Step 3: Implement**

Change `internal/api/transitions.go`:

```diff
diff --git a/internal/api/transitions.go b/internal/api/transitions.go
--- a/internal/api/transitions.go
+++ b/internal/api/transitions.go
@@ -82,7 +82,7 @@ func (s *Server) transition(w http.ResponseWriter, r *http.Request) {
 		writeErr(w, 400, err.Error())
 		return
 	}
-	task, err := s.fireTask(id, trigger, store.FireOpts{Actor: req.Actor, Args: args, ExpectedRevision: req.ExpectedRevision})
+	task, err := s.fireTask(id, trigger, store.FireOpts{Actor: req.Actor, Args: args, ExpectedRevision: req.ExpectedRevision, Holder: req.Holder})
 	if err != nil {
 		s.writeFireError(w, id, trigger, err)
 		return
```

Change `internal/model/model.go`:

```diff
diff --git a/internal/model/model.go b/internal/model/model.go
--- a/internal/model/model.go
+++ b/internal/model/model.go
@@ -364,6 +364,10 @@ type TransitionRequest struct {
 	// ExpectedRevision is the revision the caller acted on; a task that has moved past it answers
 	// 409 with code "stale". 0 (older clients) skips the check.
 	ExpectedRevision int64 `json:"expected_revision,omitempty"`
+	// Holder names the open editor behind a hold or a release, and behind an approve or
+	// move_to_draft sent from that editor. The task stays on hold until every holder released it
+	// or ran out. Older clients send none and share one holder.
+	Holder string `json:"holder,omitempty"`
 }
 
 // TransitionActors are the values TransitionRequest.Actor may take.
```

Change `internal/store/fire.go`:

```diff
diff --git a/internal/store/fire.go b/internal/store/fire.go
--- a/internal/store/fire.go
+++ b/internal/store/fire.go
@@ -47,6 +47,9 @@ type FireOpts struct {
 	// ExpectedRevision is the task's revision the caller acted on; 0 skips the check. A permitted
 	// trigger on a task that has moved past it is refused with ErrStale.
 	ExpectedRevision int64
+	// Holder names the editor behind a hold, a release, or an approve from an editor that has the
+	// task on hold (one id per open editor). "" is the one holder all older clients share.
+	Holder string
 }
 
 // Fire fires trigger t on task id in its own transaction and returns the task as it is after.
@@ -119,6 +122,12 @@ func (s *Store) fireCollect(id int64, t lifecycle.Trigger, o FireOpts) (model.Ta
 	if err := checkRevision(before, o.ExpectedRevision); err != nil {
 		return model.Task{}, nil, err
 	}
+	if done, err := s.shareHold(before, t, o); err != nil {
+		return model.Task{}, nil, err
+	} else if done {
+		after, err := s.GetTask(id)
+		return after, nil, err
+	}
 	if err := sm.FireCtx(ctx, t, o.Args); err != nil {
 		if h.conflict {
 			// Read the row again so the caller sees what beat it. The error rolls the
@@ -176,16 +185,22 @@ func (h *fireHooks) SetStatus(_ context.Context, from, to lifecycle.Status) erro
 // OnHold records the lease. Entering the hold also remembers the status to go back to; a
 // refresh of a task already on hold leaves prev_status alone.
 func (h *fireHooks) OnHold(_ context.Context, lease time.Duration) error {
-	until := h.tx.Now().Add(lease).UnixMilli()
+	until, err := h.tx.addHolder(h.before.ID, h.opts.Holder, lease)
+	if err != nil {
+		return err
+	}
 	if h.before.Status == model.TaskStatusOnHold {
 		_, err := h.tx.db.Exec(`UPDATE tasks SET hold_until=? WHERE id=?`, until, h.before.ID)
 		return err
 	}
-	_, err := h.tx.db.Exec(`UPDATE tasks SET prev_status=?, hold_until=? WHERE id=?`, h.before.Status, until, h.before.ID)
+	_, err = h.tx.db.Exec(`UPDATE tasks SET prev_status=?, hold_until=? WHERE id=?`, h.before.Status, until, h.before.ID)
 	return err
 }
 
 func (h *fireHooks) OnExitHold(context.Context) error {
+	if _, err := h.tx.db.Exec(`DELETE FROM task_holds WHERE task_id=?`, h.before.ID); err != nil {
+		return err
+	}
 	_, err := h.tx.db.Exec(`UPDATE tasks SET prev_status='', hold_until=NULL WHERE id=?`, h.before.ID)
 	return err
 }
```

Create `internal/store/holders.go`:

```go
package store

import (
	"time"

	"claudio/internal/lifecycle"
	"claudio/internal/model"
)

// A task is on hold while at least one editor has it open. Each editor (a screen on one device)
// has its own lease here; tasks.hold_until is the latest of them. A lease that ran out no
// longer counts, so a row left by a crashed app does no harm.
const holdSchema = `
CREATE TABLE IF NOT EXISTS task_holds (
	task_id INTEGER NOT NULL,
	holder  TEXT NOT NULL,    -- the client's id for the open editor; '' for older clients
	until   INTEGER NOT NULL, -- Unix ms
	PRIMARY KEY (task_id, holder)
);
`

// addHolder starts or refreshes one editor's lease and returns when the hold as a whole ends.
func (s *Store) addHolder(taskID int64, holder string, lease time.Duration) (int64, error) {
	if _, err := s.db.Exec(`INSERT INTO task_holds(task_id, holder, until) VALUES(?,?,?)
		ON CONFLICT(task_id, holder) DO UPDATE SET until=excluded.until`,
		taskID, holder, s.Now().Add(lease).UnixMilli()); err != nil {
		return 0, err
	}
	var until int64
	err := s.db.QueryRow(`SELECT MAX(until) FROM task_holds WHERE task_id=?`, taskID).Scan(&until)
	return until, err
}

// shareHold handles the triggers that would end a hold other editors still have. A release only
// drops the caller's lease. An approve or move to draft changes what the task goes back to once
// the last editor leaves (as approving its project does), so it cannot start under someone
// typing. It reports false when nobody else holds the task and the trigger should just fire.
func (s *Store) shareHold(t model.Task, trig lifecycle.Trigger, o FireOpts) (bool, error) {
	if t.Status != model.TaskStatusOnHold ||
		(trig != lifecycle.Release && trig != lifecycle.Approve && trig != lifecycle.MoveToDraft) {
		return false, nil
	}
	var others int
	var until int64
	if err := s.db.QueryRow(`SELECT COUNT(*), COALESCE(MAX(until), 0) FROM task_holds
		WHERE task_id=? AND holder<>? AND until>?`, t.ID, o.Holder, s.Now().UnixMilli()).Scan(&others, &until); err != nil {
		return false, err
	}
	if others == 0 {
		return false, nil
	}
	if _, err := s.db.Exec(`DELETE FROM task_holds WHERE task_id=? AND holder=?`, t.ID, o.Holder); err != nil {
		return false, err
	}
	if _, err := s.db.Exec(`UPDATE tasks SET hold_until=? WHERE id=?`, until, t.ID); err != nil {
		return false, err
	}
	if trig == lifecycle.Release {
		return true, nil
	}
	back := model.TaskStatusQueued
	if trig == lifecycle.MoveToDraft {
		back = model.TaskStatusDraft
	}
	_, err := s.db.Exec(`UPDATE tasks SET prev_status=?, revision=revision+1 WHERE id=?`, back, t.ID)
	return true, err
}
```

Change `internal/store/tasks.go`:

```diff
diff --git a/internal/store/tasks.go b/internal/store/tasks.go
--- a/internal/store/tasks.go
+++ b/internal/store/tasks.go
@@ -101,6 +101,9 @@ func (s *Store) migrateTasks() error {
 			return fmt.Errorf("add questions.task_id: %w", err)
 		}
 	}
+	if _, err := s.db.Exec(holdSchema); err != nil {
+		return fmt.Errorf("hold schema: %w", err)
+	}
 	if err := s.addTaskColumns(); err != nil {
 		return err
 	}
@@ -695,6 +698,9 @@ func (s *Store) deleteTask(task model.Task) error {
 	if _, err := s.db.Exec(`DELETE FROM task_transitions WHERE task_id=?`, id); err != nil {
 		return err
 	}
+	if _, err := s.db.Exec(`DELETE FROM task_holds WHERE task_id=?`, id); err != nil {
+		return err
+	}
 	if _, err := s.db.Exec(`DELETE FROM tasks WHERE id=?`, id); err != nil {
 		return err
 	}
```

- [ ] **Step 4: Run the tests and see them pass**

```bash
go test ./internal/api/ -run '^(TestHoldersAreSeparateOverHTTP)$'
go test ./internal/store/ -run '^(TestReleaseOnlyEndsTheCallersHold|TestApproveWaitsForTheOtherEditor|TestApproveFromTheOnlyEditorIsImmediate|TestAnExpiredHolderNoLongerCounts)$'
```

Expected: PASS. Then the wider checks, which must also pass; the independent ones can run at the same time:

```bash
go vet ./... && go test ./...
```

- [ ] **Step 5: Commit**

```bash
git add internal/api/hold_test.go internal/api/transitions.go internal/model/model.go internal/store/fire.go internal/store/holders.go internal/store/holders_test.go internal/store/tasks.go
git commit -m "Give every open editor its own hold"
```

### Task 2: Stop agents whose task was edited, deleted or never claimed

T3, T4 and T15. The claim carries the revision of the task the prompt was built from. A 409 (edited, held, taken) and a 404 (deleted) both kill the session that was just started. A network error is retried; when a retry gets 409, the runner asks for the task and accepts it if it is running in this very session, which means the first claim did arrive. The state machine still refuses a second claim: tests rely on that.

**Files:**
- Modify: `internal/runner/client.go:17-23, 62-67, 142-147`
- Modify: `internal/runner/runner.go:91-97, 312-340`
- Test: `internal/runner/claim_test.go` (new)

- [ ] **Step 1: Write the failing tests**

Create `internal/runner/claim_test.go`:

```go
package runner

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"claudio/internal/model"
)

// claimRunner is a runner against url whose tmux only records its arguments.
func claimRunner(t *testing.T, url string) (r *Runner, killed func() bool) {
	t.Helper()
	dir := t.TempDir()
	log := filepath.Join(dir, "tmux.log")
	tmux := filepath.Join(dir, "tmux")
	if err := os.WriteFile(tmux, []byte("#!/bin/sh\necho \"$@\" >> "+log+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	r = &Runner{Client: NewClient(url, nil), Machine: "pc", TmuxBin: tmux, active: map[int64]string{},
		ClaimRetry: []time.Duration{time.Millisecond, time.Millisecond}}
	return r, func() bool {
		b, _ := os.ReadFile(log)
		return strings.Contains(string(b), "kill-session -t =s1")
	}
}

// T3: the prompt was edited between the hand-out and the claim.
func TestClaimOfAnEditedTaskStopsTheAgent(t *testing.T) {
	st, ts := newTestAPI(t)
	task, err := st.CreateTask(model.CreateTaskRequest{App: "demo", Prompt: "old"})
	if err != nil {
		t.Fatal(err)
	}
	queued := model.TaskStatusQueued
	if _, err := st.UpdateTask(task.ID, model.UpdateTaskRequest{Status: &queued}); err != nil {
		t.Fatal(err)
	}
	handed, err := st.NextReadyTask()
	if err != nil || handed == nil {
		t.Fatalf("hand-out: %+v, %v", handed, err)
	}
	prompt := "new"
	if _, err := st.EditTask(task.ID, model.UpdateTaskRequest{Prompt: &prompt, BaseRevision: handed.Revision}); err != nil {
		t.Fatal(err)
	}
	r, killed := claimRunner(t, ts.URL)
	if err := r.claimLaunched(context.Background(), *handed, launched{Session: "s1"}, "/w", "b"); err != nil {
		t.Fatal(err)
	}
	if !killed() || r.ActiveSlots() != 0 {
		t.Fatalf("the agent with the old prompt still runs (killed %v, slots %d)", killed(), r.ActiveSlots())
	}
	again, _ := st.NextReadyTask()
	if again == nil || again.Prompt != "new" {
		t.Fatalf("want the task handed out again with the new prompt, got %+v", again)
	}
	if err := r.claimLaunched(context.Background(), *again, launched{Session: "s2"}, "/w", "b"); err != nil || r.ActiveSlots() != 1 {
		t.Fatalf("second launch: %v, %d slots", err, r.ActiveSlots())
	}
}

// T4: the task was deleted while its agent started.
func TestClaimOfADeletedTaskStopsTheAgent(t *testing.T) {
	_, ts := newTestAPI(t)
	r, killed := claimRunner(t, ts.URL)
	if err := r.claimLaunched(context.Background(), model.Task{ID: 999}, launched{Session: "s1"}, "/w", "b"); err != nil {
		t.Fatal(err)
	}
	if !killed() {
		t.Fatal("an agent keeps running for a task that no longer exists")
	}
}

// T15: the server took the claim but its reply was lost.
func TestClaimIsRepeatedAfterALostReply(t *testing.T) {
	st, ts := newTestAPI(t)
	task, _ := st.CreateTask(model.CreateTaskRequest{App: "demo", Prompt: "go"})
	queued := model.TaskStatusQueued
	task, err := st.UpdateTask(task.ID, model.UpdateTaskRequest{Status: &queued})
	if err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	lossy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		out, _ := http.NewRequest(req.Method, ts.URL+req.URL.Path, req.Body)
		out.Header, out.ContentLength = req.Header, req.ContentLength
		resp, err := http.DefaultClient.Do(out)
		if err != nil {
			t.Error(err)
			return
		}
		defer resp.Body.Close()
		if calls.Add(1) == 1 {
			panic(http.ErrAbortHandler) // drops the connection without an answer
		}
		w.WriteHeader(resp.StatusCode)
		io.Copy(w, resp.Body)
	}))
	defer lossy.Close()
	r, killed := claimRunner(t, lossy.URL)
	if err := r.claimLaunched(context.Background(), task, launched{Session: "s1"}, "/w", "b"); err != nil {
		t.Fatal(err)
	}
	if killed() || r.ActiveSlots() != 1 {
		t.Fatalf("killed %v, slots %d; want the same agent kept", killed(), r.ActiveSlots())
	}
}

func TestAnUnclaimedAgentIsStoppedWhenTheServerStaysAway(t *testing.T) {
	down := httptest.NewServer(http.NotFoundHandler())
	down.Close()
	r, killed := claimRunner(t, down.URL)
	if err := r.claimLaunched(context.Background(), model.Task{ID: 1}, launched{Session: "s1"}, "/w", "b"); err == nil {
		t.Fatal("want the network error")
	}
	if !killed() {
		t.Fatal("the agent keeps running although the server never heard of it")
	}
}
```

- [ ] **Step 2: Run them and see them fail**

```bash
go test ./internal/runner/ -run '^(TestClaimOfAnEditedTaskStopsTheAgent|TestClaimOfADeletedTaskStopsTheAgent|TestClaimIsRepeatedAfterALostReply|TestAnUnclaimedAgentIsStoppedWhenTheServerStaysAway)$'
```

Expected: FAIL. The output includes:

```text
internal/runner/claim_test.go:28:3: unknown field ClaimRetry in struct literal of type Runner
internal/runner/claim_test.go:55:14: r.claimLaunched undefined (type *Runner has no field or method claimLaunched)
```


- [ ] **Step 3: Implement**

Change `internal/runner/client.go`:

```diff
diff --git a/internal/runner/client.go b/internal/runner/client.go
--- a/internal/runner/client.go
+++ b/internal/runner/client.go
@@ -17,7 +17,10 @@ import (
 	"claudio/internal/model"
 )
 
-var ErrConflict = errors.New("conflict")
+var (
+	ErrConflict = errors.New("conflict")
+	ErrNotFound = errors.New("not found")
+)
 
 // Client calls claudio-server's HTTP API.
 type Client struct {
@@ -62,6 +65,13 @@ func (c *Client) ListRunningTasks(ctx context.Context, runnerMachine string) ([]
 	return out, err
 }
 
+// Task returns one task as it is now.
+func (c *Client) Task(ctx context.Context, id int64) (model.Task, error) {
+	var out model.Task
+	err := c.doJSON(ctx, http.MethodGet, fmt.Sprintf("/api/tasks/%d", id), nil, &out)
+	return out, err
+}
+
 func (c *Client) AppGraph(ctx context.Context, app string) (model.AppGraph, error) {
 	var out model.AppGraph
 	err := c.doJSON(ctx, http.MethodGet, "/api/apps/"+url.PathEscape(app)+"/graph", nil, &out)
@@ -142,6 +152,9 @@ func (c *Client) doJSON(ctx context.Context, method, path string, body, out any)
 	if resp.StatusCode == http.StatusConflict {
 		return fmt.Errorf("%w: %s", ErrConflict, strings.TrimSpace(string(data)))
 	}
+	if resp.StatusCode == http.StatusNotFound {
+		return fmt.Errorf("%w: HTTP 404 %s: %s", ErrNotFound, path, strings.TrimSpace(string(data)))
+	}
 	if resp.StatusCode/100 != 2 {
 		return fmt.Errorf("HTTP %d %s: %s", resp.StatusCode, path, strings.TrimSpace(string(data)))
 	}
```

Change `internal/runner/runner.go`:

```diff
diff --git a/internal/runner/runner.go b/internal/runner/runner.go
--- a/internal/runner/runner.go
+++ b/internal/runner/runner.go
@@ -91,7 +91,10 @@ type Runner struct {
 	PollTimeoutS  int
 	CheckTimeout  time.Duration // limit for an app's .claudio/check; <= 0 means defaultCheckTimeout
 	ReapInterval  time.Duration // how often Run looks for stuck sessions; <= 0 never does
-	IdleTimeout   time.Duration // idle time after which a session is stuck; <= 0 only flags gone sessions
+	// ClaimRetry are the waits between attempts to claim a launched task while the server cannot
+	// be reached; nil means defaultClaimRetry.
+	ClaimRetry  []time.Duration
+	IdleTimeout time.Duration // idle time after which a session is stuck; <= 0 only flags gone sessions
 	// ClaudeConfigDirs are the Claude Code config dirs (glob patterns allowed) searched for a
 	// merged task's transcript; empty disables usage collection. UsageWait is how long a merge
 	// waits for the session's closing cost-state (0 = 10 s, negative = do not wait).
@@ -312,29 +315,65 @@ func (r *Runner) handleRun(ctx context.Context, task model.Task, upTasks []model
 	if err != nil {
 		return r.failLaunch(ctx, task.ID, err)
 	}
-	session := l.Session
-	_, err = r.Client.Fire(ctx, task.ID, triggerClaim, model.TransitionRequest{
-		Actor:         actorRunner,
-		RunnerMachine: r.Machine,
-		WorktreePath:  wtPath,
-		Branch:        branch,
-		TmuxSession:   session,
-		Agent:         l.Agent,
-		Model:         l.Model,
-		Effort:        l.Effort,
-	})
-	if errors.Is(err, ErrConflict) {
-		// Another runner claimed it, or the task was cancelled while the agent started.
-		r.tmuxKillSession(ctx, session)
-		return nil
+	return r.claimLaunched(ctx, task, l, wtPath, branch)
+}
+
+// defaultClaimRetry spaces the attempts to claim a task whose agent already runs.
+var defaultClaimRetry = []time.Duration{time.Second, 3 * time.Second, 10 * time.Second}
+
+// claimLaunched claims the task for the agent just started. The claim names the revision the
+// prompt came from, so a task edited, held, deleted or taken since is refused, and the session
+// is killed: an edited task is handed out again with its new prompt. When the server cannot be
+// reached the claim is repeated: its reply may be all that was lost, so a refusal then counts as
+// claimed if the task already runs in this session. An agent whose claim never
+// got through is killed too, so none works on a task the server may hand out again.
+func (r *Runner) claimLaunched(ctx context.Context, task model.Task, l launched, wtPath, branch string) error {
+	req := model.TransitionRequest{
+		Actor:            actorRunner,
+		RunnerMachine:    r.Machine,
+		WorktreePath:     wtPath,
+		Branch:           branch,
+		TmuxSession:      l.Session,
+		Agent:            l.Agent,
+		Model:            l.Model,
+		Effort:           l.Effort,
+		ExpectedRevision: task.Revision,
 	}
-	if err != nil {
-		return err
+	waits := r.ClaimRetry
+	if waits == nil {
+		waits = defaultClaimRetry
 	}
-	r.mu.Lock()
-	r.active[task.ID] = session
-	r.mu.Unlock()
-	return nil
+	for attempt := 0; ; attempt++ {
+		_, err := r.Client.Fire(ctx, task.ID, triggerClaim, req)
+		switch {
+		case err == nil, attempt > 0 && errors.Is(err, ErrConflict) && r.claimedBy(ctx, task.ID, l.Session):
+			r.mu.Lock()
+			r.active[task.ID] = l.Session
+			r.mu.Unlock()
+			return nil
+		case errors.Is(err, ErrConflict), errors.Is(err, ErrNotFound):
+			log.Printf("task #%d: claim refused, stopping its agent: %v", task.ID, err)
+			r.tmuxKillSession(ctx, l.Session)
+			return nil
+		case attempt >= len(waits):
+			// Not ctx: the runner may be shutting down, and the session must still go.
+			kctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
+			defer cancel()
+			r.tmuxKillSession(kctx, l.Session)
+			return fmt.Errorf("claim task #%d: %w", task.ID, err)
+		}
+		select {
+		case <-time.After(waits[attempt]):
+		case <-ctx.Done():
+			waits = waits[:attempt+1] // one last try, then give up
+		}
+	}
+}
+
+// claimedBy reports whether the server has the task running in this runner's session.
+func (r *Runner) claimedBy(ctx context.Context, id int64, session string) bool {
+	t, err := r.Client.Task(ctx, id)
+	return err == nil && t.Status == model.TaskStatusRunning && t.RunnerMachine == r.Machine && t.TmuxSession == session
 }
 
 // failLaunch tells the server the task never started (queued -> needs_review) and returns cause.
```

- [ ] **Step 4: Run the tests and see them pass**

```bash
go test ./internal/runner/ -run '^(TestClaimOfAnEditedTaskStopsTheAgent|TestClaimOfADeletedTaskStopsTheAgent|TestClaimIsRepeatedAfterALostReply|TestAnUnclaimedAgentIsStoppedWhenTheServerStaysAway)$'
```

Expected: PASS. Then the wider checks, which must also pass; the independent ones can run at the same time:

```bash
go vet ./... && go test ./...
```

- [ ] **Step 5: Commit**

```bash
git add internal/runner/claim_test.go internal/runner/client.go internal/runner/runner.go
git commit -m "Stop agents whose task was edited, deleted or never claimed"
```

### Task 3: Keep a draft the user edited during an orchestrator pass

T9 and T10. A pass reads the drafts when it is claimed and writes its result later. A draft whose `edited_at` is at or after the claim is neither replaced nor renamed, and it stays in line for the next pass, which reads the new text.

**Files:**
- Modify: `internal/store/revision.go:58-63, 90-95`
- Modify: `internal/store/tasks.go:141-146, 1006-1020, 1075-1087, 1117-1122`
- Test: `internal/store/pass_edit_test.go` (new)

- [ ] **Step 1: Write the failing tests**

Create `internal/store/pass_edit_test.go`:

```go
package store

import (
	"testing"
	"time"

	"claudio/internal/model"
)

// runningPass adds a draft and starts the orchestrator pass that reads it.
func runningPass(t *testing.T, s *Store, now *time.Time) (model.Task, model.OrchestrateJob) {
	t.Helper()
	draft := addTask(t, s, model.CreateTaskRequest{Title: "mine", Prompt: "old text"})
	job, err := s.NextOrchestrateJob()
	if err != nil || job == nil {
		t.Fatalf("job: %+v, %v", job, err)
	}
	*now = now.Add(time.Second)
	startJob(t, s, job.ID)
	*now = now.Add(time.Second)
	return draft, *job
}

// T9: a draft edited and released during a pass must not be replaced by tasks written from the
// old text. It waits for the next pass.
func TestAPassDoesNotReplaceADraftEditedMeanwhile(t *testing.T) {
	s, now := newStore(t)
	draft, job := runningPass(t, s, now)
	if _, err := s.EditTask(draft.ID, model.UpdateTaskRequest{Prompt: ptr("new text"), BaseRevision: draft.Revision}); err != nil {
		t.Fatal(err)
	}
	res, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{JobID: job.ID, ReplaceTaskID: &draft.ID,
		NewTasks: []model.SuggestedTask{{ClientID: "a", Title: "A", Prompt: "from the old text"}}})
	if err != nil || len(res.Tasks) != 0 {
		t.Fatalf("%+v, %v", res, err)
	}
	got, _ := s.GetTask(draft.ID)
	if got.Status != model.TaskStatusDraft || got.Prompt != "new text" || !got.OrchestratorNeeded {
		t.Fatalf("draft: %+v", got)
	}
	if next, _ := s.NextOrchestrateJob(); next == nil {
		t.Fatal("no pass was queued for the new text")
	}
}

// T10: the user's title wins over the pass's.
func TestAPassKeepsATitleTheUserSetMeanwhile(t *testing.T) {
	s, now := newStore(t)
	draft, job := runningPass(t, s, now)
	if _, err := s.EditTask(draft.ID, model.UpdateTaskRequest{Title: ptr("The user's title")}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{JobID: job.ID,
		Titles: map[int64]string{draft.ID: "The pass's title"}}); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetTask(draft.ID); got.Title != "The user's title" {
		t.Fatalf("title %q", got.Title)
	}
}
```

- [ ] **Step 2: Run them and see them fail**

```bash
go test ./internal/store/ -run '^(TestAPassDoesNotReplaceADraftEditedMeanwhile|TestAPassKeepsATitleTheUserSetMeanwhile)$'
```

Expected: FAIL. The output includes:

```text
--- FAIL: TestAPassDoesNotReplaceADraftEditedMeanwhile
pass_edit_test.go:35: {Projects:[] Tasks:[{ID:2 App:claudio LegacyProject: ProjectID:<nil> ProjectTitle: Kind:task PlanPath: Title:A Prompt:from the o
```


- [ ] **Step 3: Implement**

Change `internal/store/revision.go`:

```diff
diff --git a/internal/store/revision.go b/internal/store/revision.go
--- a/internal/store/revision.go
+++ b/internal/store/revision.go
@@ -58,6 +58,17 @@ func checkRevision(t model.Task, expected int64) error {
 	return nil
 }
 
+// editedDuring reports whether a user edited the task's texts after job was claimed, so the
+// pass worked from the old ones. A pass without a job (an old runner) is never told so.
+func (s *Store) editedDuring(id int64, job model.OrchestrateJob) (bool, error) {
+	if job.ClaimedAt == nil {
+		return false, nil
+	}
+	var edited bool
+	err := s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM tasks WHERE id=? AND edited_at>=?)`, id, job.ClaimedAt.UnixMilli()).Scan(&edited)
+	return edited, err
+}
+
 // EditTask is a user's PATCH: UpdateTask plus the checks that need the same transaction. A new
 // text on a task that has started is ErrNotEditable. With BaseRevision set, a text that someone
 // else changed after that revision is not overwritten (ErrStale), unless it already equals the
@@ -90,6 +101,11 @@ func (s *Store) EditTask(id int64, req model.UpdateTaskRequest) (model.Task, err
 				return &StaleError{Fields: fields}
 			}
 		}
+		if newTitle || newPrompt {
+			if _, err := tx.db.Exec(`UPDATE tasks SET edited_at=? WHERE id=?`, tx.Now().UnixMilli(), id); err != nil {
+				return err
+			}
+		}
 		out, err = tx.updateTask(id, req)
 		return err
 	})
```

Change `internal/store/tasks.go`:

```diff
diff --git a/internal/store/tasks.go b/internal/store/tasks.go
--- a/internal/store/tasks.go
+++ b/internal/store/tasks.go
@@ -141,6 +141,7 @@ func (s *Store) addTaskColumns() error {
 		{"revision", "INTEGER NOT NULL DEFAULT 1"}, // see revision.go
 		{"title_rev", "INTEGER NOT NULL DEFAULT 1"},
 		{"prompt_rev", "INTEGER NOT NULL DEFAULT 1"},
+		{"edited_at", "INTEGER NOT NULL DEFAULT 0"}, // Unix ms of the user's last title or prompt edit
 	} {
 		if cols[c.name] {
 			continue
@@ -1006,15 +1007,15 @@ func (s *Store) passJob(id int64) (model.OrchestrateJob, error) {
 }
 
 // settleDrafts marks the app's waiting drafts as seen by the orchestrator, with errText when
-// the pass failed. Drafts added after the job was claimed were not in the graph the pass
-// read, so they keep waiting. With keepUnplaced, so do drafts that have no project yet. A job
+// the pass failed. Drafts added or edited after the job was claimed were not in the graph the
+// pass read, so they keep waiting. With keepUnplaced, so do drafts that have no project yet. A job
 // is queued when any draft still waits.
 func (s *Store) settleDrafts(app string, job model.OrchestrateJob, errText string, keepUnplaced bool) error {
 	where := ` WHERE app=? AND status='draft' AND orchestrator_needed=1`
 	args := []any{app}
 	if job.ClaimedAt != nil {
-		where += ` AND created_at<=?`
-		args = append(args, job.ClaimedAt.UnixMilli())
+		where += ` AND created_at<=? AND edited_at<?`
+		args = append(args, job.ClaimedAt.UnixMilli(), job.ClaimedAt.UnixMilli())
 	}
 	if keepUnplaced {
 		where += ` AND project_id IS NOT NULL`
@@ -1075,13 +1076,19 @@ func (s *Store) applyPass(app string, req model.SuggestionsRequest) (model.Sugge
 			return p.res, err
 		}
 	}
-	// A held draft is being edited in the app: the pass read it before the hold, so its
-	// replacement is dropped. The draft keeps orchestrator_needed and is placed by a pass after
-	// its release (ReleaseTask queues one).
+	// A held draft is being edited in the app, and one edited since the job was claimed was read
+	// with its old text: the replacement is dropped. The draft keeps orchestrator_needed and is
+	// placed by a later pass (ReleaseTask queues one, or settleDrafts below).
 	heldSkipped := false
 	if req.ReplaceTaskID != nil && len(req.NewTasks) > 0 {
-		if t, err := s.GetTask(*req.ReplaceTaskID); err == nil && t.App == app && t.Status == model.TaskStatusOnHold {
-			req.NewTasks, heldSkipped = nil, true
+		if t, err := s.GetTask(*req.ReplaceTaskID); err == nil && t.App == app {
+			edited, err := s.editedDuring(t.ID, job)
+			if err != nil {
+				return p.res, err
+			}
+			if edited || t.Status == model.TaskStatusOnHold {
+				req.NewTasks, heldSkipped = nil, true
+			}
 		}
 	}
 	if req.ReplaceTaskID != nil && len(req.NewTasks) > 0 { // with nothing to place there is nothing to replace
@@ -1117,6 +1124,12 @@ func (s *Store) applyPass(app string, req model.SuggestionsRequest) (model.Sugge
 		} else if err != nil {
 			return p.res, err
 		}
+		// So is the title of one edited while the pass ran.
+		if edited, err := s.editedDuring(id, job); err != nil {
+			return p.res, err
+		} else if edited {
+			continue
+		}
 		if _, err := s.UpdateTask(id, model.UpdateTaskRequest{Title: &title}); err != nil && !errors.Is(err, ErrNotFound) {
 			return p.res, err
 		}
```

- [ ] **Step 4: Run the tests and see them pass**

```bash
go test ./internal/store/ -run '^(TestAPassDoesNotReplaceADraftEditedMeanwhile|TestAPassKeepsATitleTheUserSetMeanwhile)$'
```

Expected: PASS. Then the wider checks, which must also pass; the independent ones can run at the same time:

```bash
go vet ./... && go test ./...
```

- [ ] **Step 5: Commit**

```bash
git add internal/store/pass_edit_test.go internal/store/revision.go internal/store/tasks.go
git commit -m "Keep a draft the user edited during an orchestrator pass"
```

## Done when

- One editor leaving never ends another's hold, and Approve waits for the last editor.
- A prompt saved between the hand-out and the claim makes the claim fail, and the session is killed.
- A draft edited during a pass keeps the user's text and title.
- `.claudio/check` passes.
