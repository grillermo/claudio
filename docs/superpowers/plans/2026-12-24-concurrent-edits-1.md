# Task Revisions and Conditional Writes Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use subagent-driven-development (recommended) or executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** The server refuses an edit, action, delete or project approval that was made from an outdated screen, and says what changed.

**Architecture:** Every task gets a `revision` that database triggers and the state machine raise when something the user can see and act on changes. Clients send back the revision they had on screen; when it no longer matches, the server answers 409 with `code: "stale"` and the current task. Every new request field is optional, so old clients behave as before.

**Tech Stack:** Go standard library, SQLite; tests with `go test`

---

## Before you start

- **Scenarios fixed:** T1, T5, T6, T7, T11, T16 (server side; plan 6 is the app side). They are described in `docs/concurrency/audit.md` and `docs/concurrency/live-tests.md`.
- **Design:** `docs/concurrency/design.md`, sections 1 and 2.
- **Depends on:** nothing.
- **Can run in parallel with:** plan 5 (app only, no shared files).
- **Files other plans also edit:** `internal/model/model.go` and `internal/store/tasks.go` with plans 2, 3 and 8; `internal/store/fire.go` and `internal/api/transitions.go` with plan 2; `internal/api/tasks.go` with plan 3. Run 1, 2, 3, 4 in that order, one at a time.

The code below was compiled and tested commit by commit in a scratch clone of `fee6e67`, with the plans this one depends on applied. A `diff` block is a git patch: save it and run `git apply --recount <file>`, or make the same edit by hand when `main` has moved. Line numbers are those before the task.

Never test against the production server or database. `docs/concurrency/audit.md` ("Live test setup") shows how to start a separate one.

## File structure

| File | Change | Responsibility here |
|---|---|---|
| `docs/task-lifecycle.md` | edit | documents the new fields |
| `internal/api/projects.go` | edit | `task_ids` |
| `internal/api/revision_test.go` | new | tests |
| `internal/api/tasks.go` | edit | `PATCH` and `DELETE` conditions |
| `internal/api/transitions.go` | edit | `expected_revision`, the stale answer |
| `internal/lifecycle/lifecycle.go` | edit | the confirmation text |
| `internal/model/model.go` | edit | `revision`, conflict codes, optional request fields |
| `internal/store/delete_test.go` | new | tests |
| `internal/store/display.go` | edit | fills `actions[].confirm` |
| `internal/store/display_test.go` | edit | tests |
| `internal/store/fire.go` | edit | raises and checks the revision on transitions |
| `internal/store/projects.go` | edit | approve a subset |
| `internal/store/revision.go` | new | triggers, `EditTask`, the stale check |
| `internal/store/revision_test.go` | new | tests |
| `internal/store/tasks.go` | edit | columns; delete with a check, and its dependents |

### Task 1: Count task revisions and refuse stale edits in the store

T1 and T16. Titles and prompts are written by several paths (the user, a pass, a rename), so SQL triggers raise the counters: no writer can forget. `title_rev` and `prompt_rev` remember when each field last changed, which is what lets a title typed on one device and a prompt typed on the other both survive. `EditTask` checks the status and the revision inside the write's transaction, which closes T16.

Interfaces: `Task.Revision`, `Store.EditTask`, `ErrStale`, `ErrNotEditable`.

**Files:**
- Modify: `internal/model/model.go:311-316, 357-362, 370-377, 570-575`
- Modify: `internal/store/fire.go:44-49, 113-118, 149-155`
- Modify: `internal/store/projects.go:126-132`
- Create: `internal/store/revision.go`
- Modify: `internal/store/tasks.go:132-140, 147-152, 690-696, 704-710`
- Test: `internal/store/revision_test.go` (new)

- [ ] **Step 1: Write the failing tests**

Create `internal/store/revision_test.go`:

```go
package store

import (
	"errors"
	"slices"
	"testing"

	"claudio/internal/lifecycle"
	"claudio/internal/model"
)

func revisionOf(t *testing.T, s *Store, id int64) int64 {
	t.Helper()
	task, err := s.GetTask(id)
	if err != nil {
		t.Fatal(err)
	}
	return task.Revision
}

func TestRevisionCountsWhatAUserSees(t *testing.T) {
	s, _ := newStore(t)
	task := holdFixture(t, s, model.TaskStatusDraft)
	up, _ := s.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "upstream"})
	step := func(name string, bumps bool, f func() error) {
		t.Helper()
		before := revisionOf(t, s, task.ID)
		if err := f(); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if after := revisionOf(t, s, task.ID); (after > before) != bumps {
			t.Errorf("%s: revision %d -> %d, want bumped=%v", name, before, after, bumps)
		}
	}
	step("same title", false, func() error {
		_, err := s.UpdateTask(task.ID, model.UpdateTaskRequest{Title: &task.Title})
		return err
	})
	step("title", true, func() error {
		_, err := s.UpdateTask(task.ID, model.UpdateTaskRequest{Title: ptr("new")})
		return err
	})
	step("prompt", true, func() error {
		_, err := s.UpdateTask(task.ID, model.UpdateTaskRequest{Prompt: ptr("new")})
		return err
	})
	step("hold", false, func() error { _, err := s.HoldTask(task.ID, 0); return err })
	step("release", false, func() error { _, err := s.ReleaseTask(task.ID); return err })
	step("approve", true, func() error { _, err := s.Fire(task.ID, lifecycle.Approve, FireOpts{}); return err })
	var dep model.Dependency
	step("add edge", true, func() (err error) {
		dep, err = s.AddDependency(task.ID, model.AddDependencyRequest{DepKind: "task", DepID: up.ID})
		return err
	})
	step("remove edge", true, func() error { _, err := s.DeleteDependency(dep.ID); return err })
}

// T1: a save from an older screen must not undo the other device's edit of the same text.
func TestEditTaskRefusesAStaleText(t *testing.T) {
	s, _ := newStore(t)
	task := holdFixture(t, s, model.TaskStatusDraft)
	base := task.Revision
	if _, err := s.EditTask(task.ID, model.UpdateTaskRequest{Prompt: ptr("A's prompt"), BaseRevision: base}); err != nil {
		t.Fatal(err)
	}
	_, err := s.EditTask(task.ID, model.UpdateTaskRequest{Title: ptr("B's title"), Prompt: ptr("B's prompt"), BaseRevision: base})
	var stale *StaleError
	if !errors.As(err, &stale) || !slices.Equal(stale.Fields, []string{"prompt"}) {
		t.Fatalf("want a stale prompt, got %v", err)
	}
	if got, _ := s.GetTask(task.ID); got.Prompt != "A's prompt" || got.Title == "B's title" {
		t.Fatalf("a refused edit changed the task: %+v", got)
	}
	// Different fields do not conflict: both edits survive.
	got, err := s.EditTask(task.ID, model.UpdateTaskRequest{Title: ptr("B's title"), BaseRevision: base})
	if err != nil || got.Title != "B's title" || got.Prompt != "A's prompt" {
		t.Fatalf("title-only edit: %+v, %v", got, err)
	}
	// Repeating a save whose reply was lost is not a conflict.
	if _, err := s.EditTask(task.ID, model.UpdateTaskRequest{Title: ptr("B's title"), BaseRevision: base}); err != nil {
		t.Fatalf("repeated save: %v", err)
	}
	// An older client sends no base revision and keeps last write wins.
	if got, err := s.EditTask(task.ID, model.UpdateTaskRequest{Prompt: ptr("old client")}); err != nil || got.Prompt != "old client" {
		t.Fatalf("old client: %+v, %v", got, err)
	}
}

// T16: the editable check and the write share a transaction.
func TestEditTaskRefusesAStartedTask(t *testing.T) {
	s, _ := newStore(t)
	task := holdFixture(t, s, model.TaskStatusRunning)
	if _, err := s.EditTask(task.ID, model.UpdateTaskRequest{Prompt: ptr("late")}); !errors.Is(err, ErrNotEditable) {
		t.Fatalf("got %v", err)
	}
	if _, err := s.EditTask(task.ID, model.UpdateTaskRequest{Prompt: &task.Prompt}); err != nil {
		t.Fatalf("an unchanged text is not an edit: %v", err)
	}
}
```

- [ ] **Step 2: Run them and see them fail**

```bash
go test ./internal/store/ -run '^(TestRevisionCountsWhatAUserSees|TestEditTaskRefusesAStaleText|TestEditTaskRefusesAStartedTask)$'
```

Expected: FAIL. The output includes:

```text
internal/store/revision_test.go:18:14: task.Revision undefined (type model.Task has no field or method Revision)
internal/store/revision_test.go:62:15: task.Revision undefined (type model.Task has no field or method Revision)
```


- [ ] **Step 3: Implement**

Change `internal/model/model.go`:

```diff
diff --git a/internal/model/model.go b/internal/model/model.go
--- a/internal/model/model.go
+++ b/internal/model/model.go
@@ -311,6 +311,9 @@ type Task struct {
 	// NeedsApproval is set from AwaitsApproval: the task won't run until the user approves it
 	// (or its project). Always present.
 	NeedsApproval bool `json:"needs_approval"`
+	// Revision counts the changes to the title, prompt, shown status and incoming edges. A client
+	// sends it back as base_revision or expected_revision, to act only on what it had on screen.
+	Revision int64 `json:"revision"`
 	// Holdable is true while the task may still be held for editing: draft, queued or on_hold.
 	// It also means the title and prompt may be edited.
 	Holdable bool `json:"holdable"`
@@ -357,6 +360,9 @@ type TransitionRequest struct {
 	Agent         string `json:"agent,omitempty"`  // claim only; see ClaimRequest
 	Model         string `json:"model,omitempty"`  // claim only
 	Effort        string `json:"effort,omitempty"` // claim only
+	// ExpectedRevision is the revision the caller acted on; a task that has moved past it answers
+	// 409 with code "stale". 0 (older clients) skips the check.
+	ExpectedRevision int64 `json:"expected_revision,omitempty"`
 }
 
 // TransitionActors are the values TransitionRequest.Actor may take.
@@ -370,8 +376,13 @@ type TransitionConflict struct {
 	Status    string   `json:"status"`
 	Permitted []string `json:"permitted"`
 	Task      *Task    `json:"task,omitempty"`
+	Code      string   `json:"code,omitempty"`   // ConflictStale, or empty for a refused trigger
+	Fields    []string `json:"fields,omitempty"` // stale edit: the texts that changed, "title" and "prompt"
 }
 
+// ConflictStale is TransitionConflict.Code when the task changed after the client read it.
+const ConflictStale = "stale"
+
 // HoldRequest is the optional body of POST /api/tasks/{id}/hold.
 type HoldRequest struct {
 	// LeaseSeconds is how long the hold lasts; 0 means DefaultHoldLease. Capped at MaxHoldLease.
@@ -570,6 +581,9 @@ type UpdateTaskRequest struct {
 	Title  *string `json:"title,omitempty"`
 	Prompt *string `json:"prompt,omitempty"`
 	Status *string `json:"status,omitempty"`
+	// BaseRevision is the task's revision the edit started from. With it, a text someone else
+	// changed since is not overwritten (409, code "stale"). 0 (older clients): last write wins.
+	BaseRevision int64 `json:"base_revision,omitempty"`
 }
 
 // AddDependencyRequest is the body of POST /api/tasks/{id}/dependencies.
```

Change `internal/store/fire.go`:

```diff
diff --git a/internal/store/fire.go b/internal/store/fire.go
--- a/internal/store/fire.go
+++ b/internal/store/fire.go
@@ -44,6 +44,9 @@ type FireOpts struct {
 	Actor  string         // lifecycle.Actor*; empty means user. History only, not authorization.
 	Args   lifecycle.Args // lease, summary, error, claim fields
 	NoWire bool           // a pass re-wires its projects itself, so cancel does not
+	// ExpectedRevision is the task's revision the caller acted on; 0 skips the check. A permitted
+	// trigger on a task that has moved past it is refused with ErrStale.
+	ExpectedRevision int64
 }
 
 // Fire fires trigger t on task id in its own transaction and returns the task as it is after.
@@ -113,6 +116,9 @@ func (s *Store) fireCollect(id int64, t lifecycle.Trigger, o FireOpts) (model.Ta
 	if !ok {
 		return model.Task{}, nil, refused(false, before.Status, row)
 	}
+	if err := checkRevision(before, o.ExpectedRevision); err != nil {
+		return model.Task{}, nil, err
+	}
 	if err := sm.FireCtx(ctx, t, o.Args); err != nil {
 		if h.conflict {
 			// Read the row again so the caller sees what beat it. The error rolls the
@@ -149,7 +155,11 @@ type fireHooks struct {
 
 // SetStatus is the mutator and the only SQL that writes tasks.status.
 func (h *fireHooks) SetStatus(_ context.Context, from, to lifecycle.Status) error {
-	res, err := h.tx.db.Exec(`UPDATE tasks SET status=? WHERE id=? AND status=?`, string(to), h.before.ID, string(from))
+	bump := 1
+	if h.trigger == lifecycle.Hold || h.trigger == lifecycle.Release {
+		bump = 0 // the status a user sees stays the same
+	}
+	res, err := h.tx.db.Exec(`UPDATE tasks SET status=?, revision=revision+? WHERE id=? AND status=?`, string(to), bump, h.before.ID, string(from))
 	if err != nil {
 		return err
 	}
```

Change `internal/store/projects.go`:

```diff
diff --git a/internal/store/projects.go b/internal/store/projects.go
--- a/internal/store/projects.go
+++ b/internal/store/projects.go
@@ -126,7 +126,7 @@ func (s *Store) ApproveProject(id int64) (model.ApproveProjectResult, error) {
 			return err
 		}
 		// A held draft is not queued while the user edits it; its release queues it.
-		if _, err := tx.db.Exec(`UPDATE tasks SET prev_status='queued'
+		if _, err := tx.db.Exec(`UPDATE tasks SET prev_status='queued', revision=revision+1
 			WHERE project_id=? AND status='on_hold' AND prev_status='draft'`, id); err != nil {
 			return err
 		}
```

Create `internal/store/revision.go`:

```go
package store

import (
	"errors"
	"fmt"
	"strings"

	"claudio/internal/model"
)

// A task's revision counts the changes a user could have been looking at: its title, its
// prompt, its status (holds and releases left out, they do not change what is shown) and the
// edges into it. A client sends back the revision it had on screen, and a write made from an
// older one is refused instead of applied to a state nobody looked at. title_rev and prompt_rev
// are the revisions at which each text last changed, so an edit of one field never conflicts
// with an edit of the other. See docs/concurrency/design.md.
//
// Triggers bump it for texts and edges, so every writer is covered, the orchestrator's passes
// included. SetStatus (fire.go) bumps it for the status.
const revisionTriggers = `
CREATE TRIGGER IF NOT EXISTS tasks_rev_title AFTER UPDATE OF title ON tasks WHEN NEW.title IS NOT OLD.title
BEGIN UPDATE tasks SET revision=revision+1, title_rev=revision+1 WHERE id=NEW.id; END;
CREATE TRIGGER IF NOT EXISTS tasks_rev_prompt AFTER UPDATE OF prompt ON tasks WHEN NEW.prompt IS NOT OLD.prompt
BEGIN UPDATE tasks SET revision=revision+1, prompt_rev=revision+1 WHERE id=NEW.id; END;
CREATE TRIGGER IF NOT EXISTS task_deps_rev_add AFTER INSERT ON task_dependencies
BEGIN UPDATE tasks SET revision=revision+1 WHERE id=NEW.task_id; END;
CREATE TRIGGER IF NOT EXISTS task_deps_rev_del AFTER DELETE ON task_dependencies
BEGIN UPDATE tasks SET revision=revision+1 WHERE id=OLD.task_id; END;
`

// ErrStale is returned for a write that names a revision the task has moved past. It is a
// *StaleError.
var ErrStale = errors.New("task changed since it was read")

// ErrNotEditable is returned by EditTask for a new title or prompt on a task that has started.
var ErrNotEditable = errors.New("task cannot be edited")

// StaleError is a write refused because the task changed after the caller read it.
type StaleError struct {
	Fields []string // the edited texts that changed: "title", "prompt"; empty for a trigger or a delete
}

func (e *StaleError) Error() string {
	if len(e.Fields) == 0 {
		return "this task changed on another device; check it and try again"
	}
	return fmt.Sprintf("the %s changed on another device after you opened this task", strings.Join(e.Fields, " and "))
}

func (e *StaleError) Is(target error) bool { return target == ErrStale }

// checkRevision refuses expected when it is set and is not the task's revision. 0 is a client
// that sends none.
func checkRevision(t model.Task, expected int64) error {
	if expected > 0 && expected != t.Revision {
		return &StaleError{}
	}
	return nil
}

// EditTask is a user's PATCH: UpdateTask plus the checks that need the same transaction. A new
// text on a task that has started is ErrNotEditable. With BaseRevision set, a text that someone
// else changed after that revision is not overwritten (ErrStale), unless it already equals the
// one sent.
func (s *Store) EditTask(id int64, req model.UpdateTaskRequest) (model.Task, error) {
	var out model.Task
	err := s.inTx(func(tx *Store) error {
		cur, err := tx.GetTask(id)
		if err != nil {
			return err
		}
		newTitle := req.Title != nil && strings.TrimSpace(*req.Title) != cur.Title
		newPrompt := req.Prompt != nil && strings.TrimSpace(*req.Prompt) != cur.Prompt
		if (newTitle || newPrompt) && !cur.Holdable {
			return ErrNotEditable
		}
		if req.BaseRevision > 0 {
			var titleRev, promptRev int64
			if err := tx.db.QueryRow(`SELECT title_rev, prompt_rev FROM tasks WHERE id=?`, id).Scan(&titleRev, &promptRev); err != nil {
				return err
			}
			var fields []string
			if newTitle && titleRev > req.BaseRevision {
				fields = append(fields, "title")
			}
			if newPrompt && promptRev > req.BaseRevision {
				fields = append(fields, "prompt")
			}
			if len(fields) > 0 {
				return &StaleError{Fields: fields}
			}
		}
		out, err = tx.updateTask(id, req)
		return err
	})
	return out, err
}
```

Change `internal/store/tasks.go`:

```diff
diff --git a/internal/store/tasks.go b/internal/store/tasks.go
--- a/internal/store/tasks.go
+++ b/internal/store/tasks.go
@@ -132,9 +132,12 @@ func (s *Store) addTaskColumns() error {
 		{"approval_status", "TEXT NOT NULL DEFAULT ''"}, // '' | pending | approved | rejected (a review's verdict)
 		{"approval_note", "TEXT NOT NULL DEFAULT ''"},
 		{"approved_at", "INTEGER"},
-		{"agent", "TEXT NOT NULL DEFAULT ''"},  // claim: claude | agy
-		{"model", "TEXT NOT NULL DEFAULT ''"},  // claim: the --model the runner passed
-		{"effort", "TEXT NOT NULL DEFAULT ''"}, // claim: the effort the runner passed
+		{"agent", "TEXT NOT NULL DEFAULT ''"},      // claim: claude | agy
+		{"model", "TEXT NOT NULL DEFAULT ''"},      // claim: the --model the runner passed
+		{"effort", "TEXT NOT NULL DEFAULT ''"},     // claim: the effort the runner passed
+		{"revision", "INTEGER NOT NULL DEFAULT 1"}, // see revision.go
+		{"title_rev", "INTEGER NOT NULL DEFAULT 1"},
+		{"prompt_rev", "INTEGER NOT NULL DEFAULT 1"},
 	} {
 		if cols[c.name] {
 			continue
@@ -147,6 +150,9 @@ func (s *Store) addTaskColumns() error {
 	if _, err := s.db.Exec(`CREATE INDEX IF NOT EXISTS tasks_project_id ON tasks(project_id)`); err != nil {
 		return fmt.Errorf("index tasks.project_id: %w", err)
 	}
+	if _, err := s.db.Exec(revisionTriggers); err != nil {
+		return fmt.Errorf("revision triggers: %w", err)
+	}
 	return nil
 }
 
@@ -690,7 +696,7 @@ func (s *Store) queryTasks(where string, args ...any) ([]model.Task, error) {
 		t.summary, t.error, t.created_at, t.started_at, t.completed_at,
 		t.approval_status, t.approval_note, t.approved_at,
 		EXISTS(SELECT 1 FROM questions q WHERE q.task_id=t.id AND q.status='open'),
-		COALESCE(tp.approved, 0)
+		COALESCE(tp.approved, 0), t.revision
 		FROM tasks t LEFT JOIN projects tp ON tp.id=t.project_id `+where, args...)
 	if err != nil {
 		return nil, err
@@ -704,7 +710,7 @@ func (s *Store) queryTasks(where string, args ...any) ([]model.Task, error) {
 		var waiting, projectApproved bool
 		if err := rows.Scan(&t.ID, &t.App, &projectID, &t.ProjectTitle, &t.Kind, &t.PlanPath, &t.Title, &t.Prompt, &t.Status, &t.PrevStatus, &holdUntil, &t.OrchestratorNeeded,
 			&t.OrchestratorError, &t.RunnerMachine, &t.WorktreePath, &t.Branch, &t.TmuxSession,
-			&t.Summary, &t.Error, &created, &started, &completed, &t.ApprovalStatus, &t.ApprovalNote, &approved, &waiting, &projectApproved); err != nil {
+			&t.Summary, &t.Error, &created, &started, &completed, &t.ApprovalStatus, &t.ApprovalNote, &approved, &waiting, &projectApproved, &t.Revision); err != nil {
 			return nil, err
 		}
 		if projectID.Valid {
```

- [ ] **Step 4: Run the tests and see them pass**

```bash
go test ./internal/store/ -run '^(TestRevisionCountsWhatAUserSees|TestEditTaskRefusesAStaleText|TestEditTaskRefusesAStartedTask)$'
```

Expected: PASS. Then the wider checks, which must also pass; the independent ones can run at the same time:

```bash
go vet ./... && go test ./...
```

- [ ] **Step 5: Commit**

```bash
git add internal/model/model.go internal/store/fire.go internal/store/projects.go internal/store/revision.go internal/store/revision_test.go internal/store/tasks.go
git commit -m "Count task revisions and refuse stale edits in the store"
```

### Task 2: Refuse triggers, edits and deletes made from an older revision

T1, T5 and T11 over HTTP. `PATCH` takes `base_revision`, a transition takes `expected_revision` in its body and `DELETE` takes it in the query. The 409 body is the existing `TransitionConflict` with a `code`, so clients that already swap in `task` from a 409 keep working.

**Files:**
- Modify: `internal/api/tasks.go:174-180, 186-210, 224-237`
- Modify: `internal/api/transitions.go:82-88, 115-120, 136-141`
- Modify: `internal/store/tasks.go:606-651`
- Test: `internal/api/revision_test.go` (new)

- [ ] **Step 1: Write the failing tests**

Create `internal/api/revision_test.go`:

```go
package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"testing"

	"claudio/internal/model"
)

func conflictOf(t *testing.T, raw []byte) model.TransitionConflict {
	t.Helper()
	var c model.TransitionConflict
	if err := json.Unmarshal(raw, &c); err != nil {
		t.Fatalf("%s: %v", raw, err)
	}
	return c
}

// T1 over HTTP: two apps open one task, both save the prompt.
func TestPatchWithAStaleBaseAnswers409WithBothVersions(t *testing.T) {
	srv, st, _ := newCappedServer(t, 4)
	task := readyTask(t, st, "claudio")
	if code, raw := patch(t, srv.URL, task.ID, map[string]any{"prompt": "from the phone", "base_revision": task.Revision}); code != 200 {
		t.Fatalf("first save: %d %s", code, raw)
	}
	code, raw := patch(t, srv.URL, task.ID, map[string]any{"prompt": "from the Mac", "base_revision": task.Revision})
	c := conflictOf(t, raw)
	if code != 409 || c.Code != model.ConflictStale || !slices.Equal(c.Fields, []string{"prompt"}) ||
		c.Task == nil || c.Task.Prompt != "from the phone" || c.Task.Revision <= task.Revision {
		t.Fatalf("second save: %d %s", code, raw)
	}
	// Keeping the Mac's text on purpose: save again from the revision just seen.
	if code, raw := patch(t, srv.URL, task.ID, map[string]any{"prompt": "from the Mac", "base_revision": c.Task.Revision}); code != 200 {
		t.Fatalf("save over it: %d %s", code, raw)
	}
}

// T5 and T11: a tap on a screen that shows an older state changes nothing.
func TestAStaleTriggerIsRefused(t *testing.T) {
	srv, st, _ := newCappedServer(t, 4)
	task := readyTask(t, st, "claudio")
	if code, raw := transition(t, srv.URL, task.ID, "claim", legacyClaim); code != 200 {
		t.Fatalf("claim: %d %s", code, raw)
	}
	code, raw := transition(t, srv.URL, task.ID, "cancel", model.TransitionRequest{ExpectedRevision: task.Revision})
	c := conflictOf(t, raw)
	if code != 409 || c.Code != model.ConflictStale || c.Status != model.TaskStatusRunning {
		t.Fatalf("stale cancel: %d %s", code, raw)
	}
	if code, raw := transition(t, srv.URL, task.ID, "cancel", model.TransitionRequest{ExpectedRevision: c.Task.Revision}); code != 200 {
		t.Fatalf("cancel after seeing it run: %d %s", code, raw)
	}
}

func TestAStaleDeleteIsRefused(t *testing.T) {
	srv, st, _ := newCappedServer(t, 4)
	task := readyTask(t, st, "claudio")
	transition(t, srv.URL, task.ID, "claim", legacyClaim)
	del := func(query string) int {
		resp := doReq(t, http.MethodDelete, fmt.Sprintf("%s/api/tasks/%d%s", srv.URL, task.ID, query), nil)
		resp.Body.Close()
		return resp.StatusCode
	}
	if code := del("?expected_revision=x"); code != 400 {
		t.Fatalf("bad revision: %d", code)
	}
	if code := del(fmt.Sprintf("?expected_revision=%d", task.Revision)); code != 409 {
		t.Fatalf("stale delete: %d", code)
	}
	if code := del(""); code != 204 { // an older client
		t.Fatalf("delete without a revision: %d", code)
	}
}
```

- [ ] **Step 2: Run them and see them fail**

```bash
go test ./internal/api/ -run '^(TestPatchWithAStaleBaseAnswers409WithBothVersions|TestAStaleTriggerIsRefused|TestAStaleDeleteIsRefused)$'
```

Expected: FAIL. The output includes:

```text
--- FAIL: TestPatchWithAStaleBaseAnswers409WithBothVersions
revision_test.go:33: second save: 200 {"id":1,"app":"claudio","project":"claudio","kind":"task","title":"go","prompt":"from the Mac","status":"queued"
```


- [ ] **Step 3: Implement**

Change `internal/api/tasks.go`:

```diff
diff --git a/internal/api/tasks.go b/internal/api/tasks.go
--- a/internal/api/tasks.go
+++ b/internal/api/tasks.go
@@ -174,7 +174,8 @@ func (s *Server) createTask(w http.ResponseWriter, r *http.Request) {
 }
 
 // updateTask serves PATCH /api/tasks/{id}: title and prompt, and only while the task is
-// holdable (a started task's prompt was already handed to its agent). A body with status is
+// holdable (a started task's prompt was already handed to its agent). With base_revision, a text
+// changed by someone else since is answered 409 with code "stale". A body with status is
 // the legacy way to change status: it maps to a trigger inside Store.UpdateTask until the
 // cutover removes it; its refusals are 409, and needs_review has no trigger.
 func (s *Server) updateTask(w http.ResponseWriter, r *http.Request) {
@@ -186,25 +187,29 @@ func (s *Server) updateTask(w http.ResponseWriter, r *http.Request) {
 	if !readJSON(w, r, &req) {
 		return
 	}
-	cur, err := s.Store.GetTask(id)
-	if err != nil {
-		s.writeFireError(w, id, "", err)
-		return
-	}
-	if !cur.Holdable && ((req.Title != nil && strings.TrimSpace(*req.Title) != cur.Title) ||
-		(req.Prompt != nil && strings.TrimSpace(*req.Prompt) != cur.Prompt)) {
-		writeJSON(w, 409, conflictBody(fmt.Sprintf("cannot edit a %s task", words(cur.Status)), cur))
-		return
-	}
 	if req.Status != nil {
 		logLegacy(r, "PATCH status")
 		if *req.Status == model.TaskStatusNeedsReview { // no trigger leads there from the app
+			cur, err := s.Store.GetTask(id)
+			if err != nil {
+				s.writeFireError(w, id, "", err)
+				return
+			}
 			writeJSON(w, 409, conflictBody("cannot set status needs review by hand", cur))
 			return
 		}
 	}
-	task, err := s.Store.UpdateTask(id, req)
+	task, err := s.Store.EditTask(id, req)
 	switch {
+	case errors.Is(err, store.ErrStale):
+		s.writeStale(w, id, err)
+	case errors.Is(err, store.ErrNotEditable):
+		cur, gerr := s.Store.GetTask(id)
+		if gerr != nil {
+			writeErr(w, 500, gerr.Error())
+			return
+		}
+		writeJSON(w, 409, conflictBody(fmt.Sprintf("cannot edit a %s task", words(cur.Status)), cur))
 	case errors.Is(err, store.ErrNotFound):
 		writeErr(w, 404, err.Error())
 	case errors.Is(err, store.ErrInvalidTask):
@@ -224,14 +229,23 @@ func (s *Server) updateTask(w http.ResponseWriter, r *http.Request) {
 	}
 }
 
+// deleteTask serves DELETE /api/tasks/{id}. ?expected_revision= refuses (409, code "stale") to
+// delete a task that changed after the client read it.
 func (s *Server) deleteTask(w http.ResponseWriter, r *http.Request) {
 	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
 	if err != nil {
 		writeErr(w, 400, "bad id")
 		return
 	}
-	task, err := s.Store.DeleteTask(id)
+	expected, err := expectedRevision(r)
+	if err != nil {
+		writeErr(w, 400, err.Error())
+		return
+	}
+	task, err := s.Store.DeleteTaskAt(id, expected)
 	switch {
+	case errors.Is(err, store.ErrStale):
+		s.writeStale(w, id, err)
 	case errors.Is(err, store.ErrNotFound):
 		writeErr(w, 404, err.Error())
 	case err != nil:
```

Change `internal/api/transitions.go`:

```diff
diff --git a/internal/api/transitions.go b/internal/api/transitions.go
--- a/internal/api/transitions.go
+++ b/internal/api/transitions.go
@@ -82,7 +82,7 @@ func (s *Server) transition(w http.ResponseWriter, r *http.Request) {
 		writeErr(w, 400, err.Error())
 		return
 	}
-	task, err := s.fireTask(id, trigger, store.FireOpts{Actor: req.Actor, Args: args})
+	task, err := s.fireTask(id, trigger, store.FireOpts{Actor: req.Actor, Args: args, ExpectedRevision: req.ExpectedRevision})
 	if err != nil {
 		s.writeFireError(w, id, trigger, err)
 		return
@@ -115,6 +115,8 @@ func (s *Server) writeFireError(w http.ResponseWriter, id int64, t lifecycle.Tri
 		writeErr(w, 400, "unknown trigger "+strconv.Quote(string(t)))
 	case errors.Is(err, store.ErrNotFound):
 		writeErr(w, 404, err.Error())
+	case errors.Is(err, store.ErrStale):
+		s.writeStale(w, id, err)
 	case errors.Is(err, store.ErrTransitionRefused), errors.Is(err, store.ErrConflict):
 		cur, gerr := s.Store.GetTask(id)
 		if gerr != nil {
@@ -136,6 +138,36 @@ func conflictBody(msg string, cur model.Task) model.TransitionConflict {
 	return model.TransitionConflict{Error: msg, Status: cur.Status, Permitted: permitted, Task: &cur}
 }
 
+// writeStale answers a write made from an older revision: 409, code "stale", the changed texts
+// and the task as it is now, so the client can show both versions.
+func (s *Server) writeStale(w http.ResponseWriter, id int64, err error) {
+	cur, gerr := s.Store.GetTask(id)
+	if gerr != nil {
+		writeErr(w, 500, gerr.Error())
+		return
+	}
+	body := conflictBody(err.Error(), cur)
+	body.Code = model.ConflictStale
+	var stale *store.StaleError
+	if errors.As(err, &stale) {
+		body.Fields = stale.Fields
+	}
+	writeJSON(w, 409, body)
+}
+
+// expectedRevision reads ?expected_revision=, for a request without a body; 0 when absent.
+func expectedRevision(r *http.Request) (int64, error) {
+	v := r.URL.Query().Get("expected_revision")
+	if v == "" {
+		return 0, nil
+	}
+	n, err := strconv.ParseInt(v, 10, 64)
+	if err != nil || n < 0 {
+		return 0, errors.New("bad expected_revision")
+	}
+	return n, nil
+}
+
 // logLegacy notes a call to a legacy route so the cutover can see whether anything still
 // uses it. The routes are deleted once a day goes by without a line.
 func logLegacy(r *http.Request, route string) {
```

Change `internal/store/tasks.go`:

```diff
diff --git a/internal/store/tasks.go b/internal/store/tasks.go
--- a/internal/store/tasks.go
+++ b/internal/store/tasks.go
@@ -606,46 +606,58 @@ func (s *Store) wouldCycle(taskID, depID int64) (bool, error) {
 }
 
 // DeleteTask removes a task, its dependency edges, and clears any question.task_id references.
-func (s *Store) DeleteTask(id int64) (model.Task, error) {
-	task, err := s.GetTask(id)
+func (s *Store) DeleteTask(id int64) (model.Task, error) { return s.DeleteTaskAt(id, 0) }
+
+// DeleteTaskAt is DeleteTask for a caller that saw the task at revision expected: a task that
+// has moved past it is kept (ErrStale). 0 skips the check.
+func (s *Store) DeleteTaskAt(id, expected int64) (model.Task, error) {
+	var task model.Task
+	err := s.inTx(func(tx *Store) error {
+		var err error
+		if task, err = tx.GetTask(id); err != nil {
+			return err
+		}
+		if err := checkRevision(task, expected); err != nil {
+			return err
+		}
+		return tx.deleteTask(task)
+	})
 	if err != nil {
 		return model.Task{}, err
 	}
-	tx, err := s.begin()
-	if err != nil {
-		return model.Task{}, err
+	return task, nil
+}
+
+// deleteTask does the work of DeleteTaskAt. It must run inside inTx.
+func (s *Store) deleteTask(task model.Task) error {
+	id := task.ID
+	if _, err := s.db.Exec(`DELETE FROM task_dependencies WHERE task_id=? OR (dep_kind='task' AND dep_id=?)`, id, id); err != nil {
+		return err
 	}
-	defer tx.Rollback()
-	if _, err := tx.Exec(`DELETE FROM task_dependencies WHERE task_id=? OR (dep_kind='task' AND dep_id=?)`, id, id); err != nil {
-		return model.Task{}, err
+	if _, err := s.db.Exec(`UPDATE questions SET task_id=NULL WHERE task_id=?`, id); err != nil {
+		return err
 	}
-	if _, err := tx.Exec(`UPDATE questions SET task_id=NULL WHERE task_id=?`, id); err != nil {
-		return model.Task{}, err
+	if _, err := s.db.Exec(`DELETE FROM task_run_usage WHERE run_id IN (SELECT id FROM task_runs WHERE task_id=?)`, id); err != nil {
+		return err
 	}
-	if _, err := tx.Exec(`DELETE FROM task_run_usage WHERE run_id IN (SELECT id FROM task_runs WHERE task_id=?)`, id); err != nil {
-		return model.Task{}, err
+	if _, err := s.db.Exec(`DELETE FROM task_runs WHERE task_id=?`, id); err != nil {
+		return err
 	}
-	if _, err := tx.Exec(`DELETE FROM task_runs WHERE task_id=?`, id); err != nil {
-		return model.Task{}, err
+	if _, err := s.db.Exec(`DELETE FROM task_transitions WHERE task_id=?`, id); err != nil {
+		return err
 	}
-	if _, err := tx.Exec(`DELETE FROM task_transitions WHERE task_id=?`, id); err != nil {
-		return model.Task{}, err
-	}
-	if _, err := tx.Exec(`DELETE FROM tasks WHERE id=?`, id); err != nil {
-		return model.Task{}, err
+	if _, err := s.db.Exec(`DELETE FROM tasks WHERE id=?`, id); err != nil {
+		return err
 	}
 	// A deleted task's agent must stop: queue its session for the runner that owns it. A done
 	// task's session was killed by its merge, and one never claimed has none.
 	if task.TmuxSession != "" && task.RunnerMachine != "" && task.Status != model.TaskStatusDone {
-		if _, err := tx.Exec(`INSERT INTO session_kills(task_id, runner_machine, tmux_session, created_at) VALUES(?,?,?,?)`,
+		if _, err := s.db.Exec(`INSERT INTO session_kills(task_id, runner_machine, tmux_session, created_at) VALUES(?,?,?,?)`,
 			id, task.RunnerMachine, task.TmuxSession, s.Now().UnixMilli()); err != nil {
-			return model.Task{}, err
+			return err
 		}
 	}
-	if err := tx.Commit(); err != nil {
-		return model.Task{}, err
-	}
-	return task, nil
+	return nil
 }
 
 // NextSessionKill takes the oldest session queued for runner to kill, or returns nil when
```

- [ ] **Step 4: Run the tests and see them pass**

```bash
go test ./internal/api/ -run '^(TestPatchWithAStaleBaseAnswers409WithBothVersions|TestAStaleTriggerIsRefused|TestAStaleDeleteIsRefused)$'
```

Expected: PASS. Then the wider checks, which must also pass; the independent ones can run at the same time:

```bash
go vet ./... && go test ./...
```

- [ ] **Step 5: Commit**

```bash
git add internal/api/revision_test.go internal/api/tasks.go internal/api/transitions.go internal/store/tasks.go
git commit -m "Refuse triggers, edits and deletes made from an older revision"
```

### Task 3: Draft the queued dependents of a deleted task

T7. Deleting a task removes its links, so a queued task that waited for it would start without the work it needed. Those tasks go back to draft instead, and the user decides. The project's own deploy task is left alone: it waits for whatever tasks the project still has.

**Files:**
- Modify: `internal/api/tasks.go:242-248, 252-257`
- Modify: `internal/store/tasks.go:606-617, 620-631`
- Test: `internal/api/revision_test.go`
- Test: `internal/store/delete_test.go` (new)

- [ ] **Step 1: Write the failing tests**

Change `internal/api/revision_test.go`:

```diff
diff --git a/internal/api/revision_test.go b/internal/api/revision_test.go
--- a/internal/api/revision_test.go
+++ b/internal/api/revision_test.go
@@ -74,3 +74,18 @@ func TestAStaleDeleteIsRefused(t *testing.T) {
 		t.Fatalf("delete without a revision: %d", code)
 	}
 }
+
+func TestDeleteAnnouncesTheDependentsItDrafted(t *testing.T) {
+	srv, st, h := newCappedServer(t, 4)
+	x, y := readyTask(t, st, "claudio"), readyTask(t, st, "claudio")
+	if _, err := st.AddDependency(y.ID, model.AddDependencyRequest{DepKind: "task", DepID: x.ID}); err != nil {
+		t.Fatal(err)
+	}
+	events, stop := h.Subscribe()
+	defer stop()
+	doReq(t, http.MethodDelete, fmt.Sprintf("%s/api/tasks/%d", srv.URL, x.ID), nil).Body.Close()
+	first, second := <-events, <-events
+	if first.Type != "task.deleted" || second.Type != "task.updated" || second.Task.ID != y.ID || second.Task.Status != model.TaskStatusDraft {
+		t.Fatalf("events: %+v, %+v", first, second)
+	}
+}
```

Create `internal/store/delete_test.go`:

```go
package store

import (
	"testing"

	"claudio/internal/model"
)

// T7: deleting a task must not start the queued tasks that waited for its work.
func TestDeletingAnUnfinishedTaskDraftsWhatWaitedForIt(t *testing.T) {
	s, _ := newStore(t)
	x := holdFixture(t, s, model.TaskStatusQueued)
	y := holdFixture(t, s, model.TaskStatusQueued)
	held := holdFixture(t, s, model.TaskStatusQueued)
	for _, id := range []int64{y.ID, held.ID} {
		if _, err := s.AddDependency(id, model.AddDependencyRequest{DepKind: "task", DepID: x.ID}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.HoldTask(held.ID, 0); err != nil {
		t.Fatal(err)
	}
	_, demoted, err := s.DeleteTaskAt(x.ID, 0)
	if err != nil || len(demoted) != 2 {
		t.Fatalf("demoted %+v, %v", demoted, err)
	}
	if next, err := s.NextReadyTask(); err != nil || next != nil {
		t.Fatalf("task %+v may start without the deleted work (%v)", next, err)
	}
	if got, _ := s.GetTask(y.ID); got.Status != model.TaskStatusDraft {
		t.Fatalf("dependent: %s", got.Status)
	}
	if got, _ := s.GetTask(held.ID); got.Status != model.TaskStatusOnHold || got.DisplayStatus != model.TaskStatusDraft {
		t.Fatalf("held dependent: %s/%s", got.Status, got.DisplayStatus)
	}
}

func TestDeletingADoneTaskLeavesItsDependentsQueued(t *testing.T) {
	s, _ := newStore(t)
	x := holdFixture(t, s, model.TaskStatusDone)
	y := holdFixture(t, s, model.TaskStatusQueued)
	if _, err := s.AddDependency(y.ID, model.AddDependencyRequest{DepKind: "task", DepID: x.ID}); err != nil {
		t.Fatal(err)
	}
	if _, demoted, err := s.DeleteTaskAt(x.ID, 0); err != nil || len(demoted) != 0 {
		t.Fatalf("demoted %+v, %v", demoted, err)
	}
	if next, _ := s.NextReadyTask(); next == nil || next.ID != y.ID {
		t.Fatalf("next: %+v", next)
	}
}

func TestDeletingAProjectTaskKeepsItsDeployTaskQueued(t *testing.T) {
	s, _ := newStore(t)
	p := newProject(t, s, "claudio", "P")
	x := addTask(t, s, model.CreateTaskRequest{App: "claudio", Prompt: "x", ProjectID: &p.ID})
	deploy := addTask(t, s, model.CreateTaskRequest{App: "claudio", Prompt: "ship", ProjectID: &p.ID, Kind: model.TaskKindDeploy})
	setStatus(t, s, deploy.ID, model.TaskStatusQueued)
	if _, ok := waitsOn(t, s, deploy.ID)[x.ID]; !ok {
		t.Fatal("setup: the deploy task does not wait for x")
	}
	if _, demoted, err := s.DeleteTaskAt(x.ID, 0); err != nil || len(demoted) != 0 {
		t.Fatalf("demoted %+v, %v", demoted, err)
	}
}
```

- [ ] **Step 2: Run them and see them fail**

```bash
go test -timeout 30s ./internal/api/ -run '^(TestDeleteAnnouncesTheDependentsItDrafted)$'
go test -timeout 30s ./internal/store/ -run '^(TestDeletingAnUnfinishedTaskDraftsWhatWaitedForIt|TestDeletingADoneTaskLeavesItsDependentsQueued|TestDeletingAProjectTaskKeepsItsDeployTaskQueued)$'
```

Expected: FAIL. The store test does not compile, and the API test waits for a `task.updated` event that never comes, so it stops with `panic: test timed out after 30s`.

- [ ] **Step 3: Implement**

Change `internal/api/tasks.go`:

```diff
diff --git a/internal/api/tasks.go b/internal/api/tasks.go
--- a/internal/api/tasks.go
+++ b/internal/api/tasks.go
@@ -242,7 +242,7 @@ func (s *Server) deleteTask(w http.ResponseWriter, r *http.Request) {
 		writeErr(w, 400, err.Error())
 		return
 	}
-	task, err := s.Store.DeleteTaskAt(id, expected)
+	task, demoted, err := s.Store.DeleteTaskAt(id, expected)
 	switch {
 	case errors.Is(err, store.ErrStale):
 		s.writeStale(w, id, err)
@@ -252,6 +252,9 @@ func (s *Server) deleteTask(w http.ResponseWriter, r *http.Request) {
 		writeErr(w, 500, err.Error())
 	default:
 		s.Hub.Publish(model.Event{Type: "task.deleted", Task: &task})
+		for i := range demoted {
+			s.Hub.Publish(model.Event{Type: "task.updated", Task: &demoted[i]})
+		}
 		w.WriteHeader(204)
 	}
 }
```

Change `internal/store/tasks.go`:

```diff
diff --git a/internal/store/tasks.go b/internal/store/tasks.go
--- a/internal/store/tasks.go
+++ b/internal/store/tasks.go
@@ -606,12 +606,18 @@ func (s *Store) wouldCycle(taskID, depID int64) (bool, error) {
 }
 
 // DeleteTask removes a task, its dependency edges, and clears any question.task_id references.
-func (s *Store) DeleteTask(id int64) (model.Task, error) { return s.DeleteTaskAt(id, 0) }
+func (s *Store) DeleteTask(id int64) (model.Task, error) {
+	task, _, err := s.DeleteTaskAt(id, 0)
+	return task, err
+}
 
 // DeleteTaskAt is DeleteTask for a caller that saw the task at revision expected: a task that
-// has moved past it is kept (ErrStale). 0 skips the check.
-func (s *Store) DeleteTaskAt(id, expected int64) (model.Task, error) {
+// has moved past it is kept (ErrStale). 0 skips the check. It also returns the queued tasks that
+// waited for an unfinished task: they go back to draft, so none starts without that work until
+// the user approves it again.
+func (s *Store) DeleteTaskAt(id, expected int64) (model.Task, []model.Task, error) {
 	var task model.Task
+	var demoted []model.Task
 	err := s.inTx(func(tx *Store) error {
 		var err error
 		if task, err = tx.GetTask(id); err != nil {
@@ -620,12 +626,55 @@ func (s *Store) DeleteTaskAt(id, expected int64) (model.Task, error) {
 		if err := checkRevision(task, expected); err != nil {
 			return err
 		}
-		return tx.deleteTask(task)
+		waiting, err := tx.queuedDependents(task)
+		if err != nil {
+			return err
+		}
+		if err := tx.deleteTask(task); err != nil {
+			return err
+		}
+		demoted, err = tx.demote(waiting)
+		return err
 	})
 	if err != nil {
-		return model.Task{}, err
+		return model.Task{}, nil, err
 	}
-	return task, nil
+	return task, demoted, nil
+}
+
+// queuedDependents are the approved tasks that wait on task and would lose its work if it were
+// deleted. A done task's work is already there. The deploy task of the same project only waits
+// for whatever is left in it, as after a cancel.
+func (s *Store) queuedDependents(task model.Task) ([]model.Task, error) {
+	if task.Status == model.TaskStatusDone {
+		return nil, nil
+	}
+	return s.queryTasks(`WHERE t.id IN (SELECT task_id FROM task_dependencies WHERE dep_kind='task' AND dep_id=?)
+		AND (t.status='queued' OR (t.status='on_hold' AND t.prev_status='queued'))
+		AND NOT (t.kind='deploy' AND t.project_id IS ?)
+		ORDER BY t.id ASC`, task.ID, task.ProjectID)
+}
+
+// demote moves approved tasks back to draft and returns them. One that is held for editing
+// stays held and becomes a draft on release. It must run inside inTx.
+func (s *Store) demote(ts []model.Task) ([]model.Task, error) {
+	var out []model.Task
+	for _, t := range ts {
+		var err error
+		if t.Status == model.TaskStatusOnHold {
+			_, err = s.db.Exec(`UPDATE tasks SET prev_status='draft', revision=revision+1 WHERE id=?`, t.ID)
+		} else {
+			_, err = s.fire(t.ID, lifecycle.MoveToDraft, FireOpts{Actor: lifecycle.ActorSystem})
+		}
+		if err != nil {
+			return nil, err
+		}
+		if t, err = s.GetTask(t.ID); err != nil {
+			return nil, err
+		}
+		out = append(out, t)
+	}
+	return out, nil
 }
 
 // deleteTask does the work of DeleteTaskAt. It must run inside inTx.
```

- [ ] **Step 4: Run the tests and see them pass**

```bash
go test -timeout 30s ./internal/api/ -run '^(TestDeleteAnnouncesTheDependentsItDrafted)$'
go test -timeout 30s ./internal/store/ -run '^(TestDeletingAnUnfinishedTaskDraftsWhatWaitedForIt|TestDeletingADoneTaskLeavesItsDependentsQueued|TestDeletingAProjectTaskKeepsItsDeployTaskQueued)$'
```

Expected: PASS. Then the wider checks, which must also pass; the independent ones can run at the same time:

```bash
go vet ./... && go test ./...
```

- [ ] **Step 5: Commit**

```bash
git add internal/api/revision_test.go internal/api/tasks.go internal/store/delete_test.go internal/store/tasks.go
git commit -m "Draft the queued dependents of a deleted task"
```

### Task 4: Approve only the project drafts the user saw

T6. The app sends the ids of the drafts it was showing. `left` in the answer counts the drafts that were not approved, and the project itself counts as approved only when none are left, so later passes do not approve unseen tasks automatically.

**Files:**
- Modify: `internal/api/projects.go:19-31`
- Modify: `internal/model/model.go:707-712`
- Modify: `internal/store/projects.go:113-137`
- Test: `internal/api/revision_test.go`
- Test: `internal/store/revision_test.go`

- [ ] **Step 1: Write the failing tests**

Change `internal/api/revision_test.go`:

```diff
diff --git a/internal/api/revision_test.go b/internal/api/revision_test.go
--- a/internal/api/revision_test.go
+++ b/internal/api/revision_test.go
@@ -89,3 +89,25 @@ func TestDeleteAnnouncesTheDependentsItDrafted(t *testing.T) {
 		t.Fatalf("events: %+v, %+v", first, second)
 	}
 }
+
+func TestApproveProjectTakesTheDraftsOnScreen(t *testing.T) {
+	srv, st, _ := newCappedServer(t, 4)
+	p, err := st.CreateProject(model.CreateProjectRequest{App: "claudio", Title: "P"})
+	if err != nil {
+		t.Fatal(err)
+	}
+	var ids []int64
+	for range 2 {
+		task, err := st.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "go", ProjectID: &p.ID})
+		if err != nil {
+			t.Fatal(err)
+		}
+		ids = append(ids, task.ID)
+	}
+	resp := post(t, fmt.Sprintf("%s/api/projects/%d/approve", srv.URL, p.ID), model.ApproveProjectRequest{TaskIDs: ids[:1]})
+	defer resp.Body.Close()
+	var res model.ApproveProjectResult
+	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil || len(res.Tasks) != 1 || res.Tasks[0].ID != ids[0] || res.Left != 1 {
+		t.Fatalf("%d %+v %v", resp.StatusCode, res, err)
+	}
+}
```

Change `internal/store/revision_test.go`:

```diff
diff --git a/internal/store/revision_test.go b/internal/store/revision_test.go
--- a/internal/store/revision_test.go
+++ b/internal/store/revision_test.go
@@ -97,3 +97,28 @@ func TestEditTaskRefusesAStartedTask(t *testing.T) {
 		t.Fatalf("an unchanged text is not an edit: %v", err)
 	}
 }
+
+// T6: approving a project queues the drafts the user saw, not one added meanwhile.
+func TestApproveProjectTasksLeavesUnseenDrafts(t *testing.T) {
+	s, _ := newStore(t)
+	p := newProject(t, s, "claudio", "P")
+	mk := func() model.Task {
+		return addTask(t, s, model.CreateTaskRequest{App: "claudio", Prompt: "go", ProjectID: &p.ID})
+	}
+	seen, held, unseen := mk(), mk(), mk()
+	if _, err := s.HoldTask(held.ID, 0); err != nil {
+		t.Fatal(err)
+	}
+	res, err := s.ApproveProjectTasks(p.ID, []int64{seen.ID, held.ID})
+	if err != nil || len(res.Tasks) != 1 || res.Tasks[0].ID != seen.ID || res.Left != 1 || res.Project.Approved {
+		t.Fatalf("%+v, %v", res, err)
+	}
+	for id, want := range map[int64]string{seen.ID: "queued", held.ID: "queued", unseen.ID: "draft"} {
+		if got, _ := s.GetTask(id); got.DisplayStatus != want {
+			t.Errorf("task %d shows %s, want %s", id, got.DisplayStatus, want)
+		}
+	}
+	if res, err = s.ApproveProjectTasks(p.ID, []int64{unseen.ID}); err != nil || res.Left != 0 || !res.Project.Approved {
+		t.Fatalf("the rest: %+v, %v", res, err)
+	}
+}
```

- [ ] **Step 2: Run them and see them fail**

```bash
go test ./internal/api/ -run '^(TestApproveProjectTakesTheDraftsOnScreen)$'
go test ./internal/store/ -run '^(TestApproveProjectTasksLeavesUnseenDrafts)$'
```

Expected: FAIL. The output includes:

```text
internal/api/revision_test.go:107:82: undefined: model.ApproveProjectRequest
internal/api/revision_test.go:110:123: res.Left undefined (type model.ApproveProjectResult has no field or method Left)
internal/store/revision_test.go:112:16: s.ApproveProjectTasks undefined (type *Store has no field or method ApproveProjectTasks)
internal/store/revision_test.go:121:18: s.ApproveProjectTasks undefined (type *Store has no field or method ApproveProjectTasks)
```


- [ ] **Step 3: Implement**

Change `internal/api/projects.go`:

```diff
diff --git a/internal/api/projects.go b/internal/api/projects.go
--- a/internal/api/projects.go
+++ b/internal/api/projects.go
@@ -19,13 +19,18 @@ func (s *Server) listProjects(w http.ResponseWriter, r *http.Request) {
 }
 
 // approveProject queues every draft task of a project: approving the project approves its tasks.
+// With task_ids, only the drafts the client had on screen (model.ApproveProjectRequest).
 func (s *Server) approveProject(w http.ResponseWriter, r *http.Request) {
 	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
 	if err != nil {
 		writeErr(w, 400, "bad id")
 		return
 	}
-	res, err := s.Store.ApproveProject(id)
+	var req model.ApproveProjectRequest
+	if r.ContentLength > 0 && !readJSON(w, r, &req) {
+		return
+	}
+	res, err := s.Store.ApproveProjectTasks(id, req.TaskIDs)
 	switch {
 	case errors.Is(err, store.ErrNotFound):
 		writeErr(w, 404, err.Error())
```

Change `internal/model/model.go`:

```diff
diff --git a/internal/model/model.go b/internal/model/model.go
--- a/internal/model/model.go
+++ b/internal/model/model.go
@@ -707,6 +707,14 @@ type SuggestionsRequest struct {
 type ApproveProjectResult struct {
 	Project Project `json:"project"`
 	Tasks   []Task  `json:"tasks"`
+	// Left counts the drafts the request did not name: added since the client last looked.
+	Left int `json:"left"`
+}
+
+// ApproveProjectRequest is the optional body of POST /api/projects/{id}/approve. TaskIDs are the
+// drafts the client showed; only those are approved. Without it every draft is.
+type ApproveProjectRequest struct {
+	TaskIDs []int64 `json:"task_ids,omitempty"`
 }
 
 // SuggestionsResult is what one orchestrator pass added, and the response of
```

Change `internal/store/projects.go`:

```diff
diff --git a/internal/store/projects.go b/internal/store/projects.go
--- a/internal/store/projects.go
+++ b/internal/store/projects.go
@@ -113,25 +113,48 @@ func (s *Store) UpdateProject(id int64, req model.UpdateProjectRequest) (model.P
 // the graph would (draft -> queued), and returns the tasks it queued. The project stays
 // approved: tasks placed in it later start queued (see insertTask and settleDrafts).
 func (s *Store) ApproveProject(id int64) (model.ApproveProjectResult, error) {
+	return s.ApproveProjectTasks(id, nil)
+}
+
+// ApproveProjectTasks is ApproveProject for a client that names the drafts it had on screen in
+// only (nil means every draft). A draft it does not name is left alone and counted in Left, and
+// the project is then not marked approved: that would queue the unseen drafts later.
+func (s *Store) ApproveProjectTasks(id int64, only []int64) (model.ApproveProjectResult, error) {
 	var out model.ApproveProjectResult
 	err := s.inTx(func(tx *Store) error {
 		if _, err := tx.GetProject(id); err != nil {
 			return err
 		}
-		drafts, err := tx.queryTasks(`WHERE t.project_id=? AND t.status='draft' ORDER BY t.id ASC`, id)
+		drafts, err := tx.queryTasks(`WHERE t.project_id=? AND (t.status='draft' OR (t.status='on_hold' AND t.prev_status='draft'))
+			ORDER BY t.id ASC`, id)
 		if err != nil {
 			return err
 		}
-		if _, err := tx.db.Exec(`UPDATE projects SET approved=1 WHERE id=?`, id); err != nil {
-			return err
+		if only != nil {
+			seen := drafts[:0]
+			for _, d := range drafts {
+				if slices.Contains(only, d.ID) {
+					seen = append(seen, d)
+				} else {
+					out.Left++
+				}
+			}
+			drafts = seen
 		}
-		// A held draft is not queued while the user edits it; its release queues it.
-		if _, err := tx.db.Exec(`UPDATE tasks SET prev_status='queued', revision=revision+1
-			WHERE project_id=? AND status='on_hold' AND prev_status='draft'`, id); err != nil {
-			return err
+		if out.Left == 0 {
+			if _, err := tx.db.Exec(`UPDATE projects SET approved=1 WHERE id=?`, id); err != nil {
+				return err
+			}
 		}
 		out.Tasks = []model.Task{}
 		for _, d := range drafts {
+			// A held draft is not queued while the user edits it; its release queues it.
+			if d.Status == model.TaskStatusOnHold {
+				if _, err := tx.db.Exec(`UPDATE tasks SET prev_status='queued', revision=revision+1 WHERE id=?`, d.ID); err != nil {
+					return err
+				}
+				continue
+			}
 			t, err := tx.fire(d.ID, lifecycle.Approve, FireOpts{Actor: lifecycle.ActorUser})
 			if err != nil {
 				return err
```

- [ ] **Step 4: Run the tests and see them pass**

```bash
go test ./internal/api/ -run '^(TestApproveProjectTakesTheDraftsOnScreen)$'
go test ./internal/store/ -run '^(TestApproveProjectTasksLeavesUnseenDrafts)$'
```

Expected: PASS. Then the wider checks, which must also pass; the independent ones can run at the same time:

```bash
go vet ./... && go test ./...
```

- [ ] **Step 5: Commit**

```bash
git add internal/api/projects.go internal/api/revision_test.go internal/model/model.go internal/store/projects.go internal/store/revision_test.go
git commit -m "Approve only the project drafts the user saw"
```

### Task 5: Tell clients which task actions need a confirmation

T5. Cancelling a queued task is harmless and cancelling a running one stops an agent. The server owns that rule: it sends the question to ask in `actions[].confirm`, and the app only shows it.

**Files:**
- Modify: `docs/task-lifecycle.md:63-68, 83-96`
- Modify: `internal/lifecycle/lifecycle.go:61-66`
- Modify: `internal/model/model.go:342-349`
- Modify: `internal/store/display.go:14-19`
- Test: `internal/store/display_test.go`

- [ ] **Step 1: Write the failing tests**

Change `internal/store/display_test.go`:

```diff
diff --git a/internal/store/display_test.go b/internal/store/display_test.go
--- a/internal/store/display_test.go
+++ b/internal/store/display_test.go
@@ -69,3 +69,21 @@ func TestTaskActionsNeverNil(t *testing.T) {
 		t.Fatalf("cancelled: %+v", got)
 	}
 }
+
+// T5: only cancelling a live agent needs a confirmation.
+func TestCancelAsksFirstOnlyWhileAnAgentRuns(t *testing.T) {
+	s, _ := newStore(t)
+	for status, want := range map[string]string{
+		model.TaskStatusQueued:  "",
+		model.TaskStatusRunning: "This stops the running agent.",
+	} {
+		for _, a := range holdFixture(t, s, status).Actions {
+			if a.Trigger == "cancel" && a.Confirm != want {
+				t.Errorf("%s: confirm %q, want %q", status, a.Confirm, want)
+			}
+			if a.Trigger != "cancel" && a.Confirm != "" {
+				t.Errorf("%s: %s asks %q", status, a.Trigger, a.Confirm)
+			}
+		}
+	}
+}
```

- [ ] **Step 2: Run them and see them fail**

```bash
go test ./internal/store/ -run '^(TestCancelAsksFirstOnlyWhileAnAgentRuns)$'
```

Expected: FAIL. The output includes:

```text
internal/store/display_test.go:81:34: a.Confirm undefined (type model.TaskAction has no field or method Confirm)
internal/store/display_test.go:82:51: a.Confirm undefined (type model.TaskAction has no field or method Confirm)
```


- [ ] **Step 3: Implement**

Change `docs/task-lifecycle.md`:

```diff
diff --git a/docs/task-lifecycle.md b/docs/task-lifecycle.md
--- a/docs/task-lifecycle.md
+++ b/docs/task-lifecycle.md
@@ -63,6 +63,7 @@ errors. The body is optional JSON (`model.TransitionRequest`):
 | `summary` | `complete`, `retry_merge`: the handoff summary |
 | `error` | `merge_failed`, `session_lost`, `launch_failed`: what went wrong |
 | `lease_seconds` | `hold`: lease length (capped at one hour; 0 means the default) |
+| `expected_revision` | The task `revision` the caller acted on. A task that has moved past it answers 409 with `code: "stale"`. Absent: no check |
 | `runner_machine`, `tmux_session`, `worktree_path`, `branch` | `claim`: the first two are required |
 
 | Code | When |
@@ -83,14 +84,22 @@ fields the app renders from:
 - `display_status`: `prev_status` while on hold (`draft` when empty), else `status`.
 - `needs_approval`: always present.
 - `holdable`: whether the task may be held and its title and prompt edited.
-- `actions`: `[{trigger, style}]`, the buttons to show, in display order (the table above).
+- `actions`: `[{trigger, style, confirm}]`, the buttons to show, in display order (the table
+  above). `confirm`, when present, is the text to ask before posting the trigger.
+- `revision`: counts the changes to the title, prompt, shown status and incoming edges. Holds and
+  releases do not change it. Clients send it back to act only on what they had on screen.
 
 ### History and edits
 
 - `GET /api/tasks/{id}/transitions` lists the task's status history, oldest first (404 for an
   unknown task).
 - `PATCH /api/tasks/{id}` takes `title` and `prompt`. A task that is not holdable answers 409
-  when the edit changes either. A `status` in the body still works as a legacy mapping (below).
+  when the edit changes either. With `base_revision`, a text that someone else changed after that
+  revision is not overwritten: 409 with `code: "stale"`, `fields` and the current `task`. Without
+  it (older clients) the last write wins. A `status` in the body still works as a legacy mapping (below).
+
+- `DELETE /api/tasks/{id}?expected_revision=N` answers the same 409 when the task has changed.
+  Queued tasks that waited for a deleted unfinished task go back to `draft`.
 
 ### Pushes by trigger
 
```

Change `internal/lifecycle/lifecycle.go`:

```diff
diff --git a/internal/lifecycle/lifecycle.go b/internal/lifecycle/lifecycle.go
--- a/internal/lifecycle/lifecycle.go
+++ b/internal/lifecycle/lifecycle.go
@@ -61,6 +61,15 @@ func Style(t Trigger) string {
 	return "default"
 }
 
+// Confirm is what the app must ask before it fires a user-facing trigger from status, or "" when
+// a tap is enough. Cancelling a running task stops its agent.
+func Confirm(t Trigger, status Status) string {
+	if t == Cancel && status == Running {
+		return "This stops the running agent."
+	}
+	return ""
+}
+
 // Known reports whether t is a trigger of the table.
 func Known(t Trigger) bool {
 	for _, k := range AllTriggers {
```

Change `internal/model/model.go`:

```diff
diff --git a/internal/model/model.go b/internal/model/model.go
--- a/internal/model/model.go
+++ b/internal/model/model.go
@@ -342,8 +342,9 @@ func (t Task) AwaitsApproval(projectApproved bool) bool {
 
 // TaskAction is one button of a task: a user-facing trigger the task permits now.
 type TaskAction struct {
-	Trigger string `json:"trigger"` // the name to POST to /api/tasks/{id}/transitions/{trigger}
-	Style   string `json:"style"`   // "default" or "destructive"
+	Trigger string `json:"trigger"`           // the name to POST to /api/tasks/{id}/transitions/{trigger}
+	Style   string `json:"style"`             // "default" or "destructive"
+	Confirm string `json:"confirm,omitempty"` // when set, the client asks this before it posts the trigger
 }
 
 // TransitionRequest is the optional body of POST /api/tasks/{id}/transitions/{trigger}. A
```

Change `internal/store/display.go`:

```diff
diff --git a/internal/store/display.go b/internal/store/display.go
--- a/internal/store/display.go
+++ b/internal/store/display.go
@@ -14,6 +14,7 @@ func decorate(t *model.Task) {
 	t.Holdable = lifecycle.Holdable(row)
 	t.Actions = []model.TaskAction{}
 	for _, tr := range lifecycle.Permitted(row) {
-		t.Actions = append(t.Actions, model.TaskAction{Trigger: string(tr), Style: lifecycle.Style(tr)})
+		t.Actions = append(t.Actions, model.TaskAction{Trigger: string(tr), Style: lifecycle.Style(tr),
+			Confirm: lifecycle.Confirm(tr, row.Status)})
 	}
 }
```

- [ ] **Step 4: Run the tests and see them pass**

```bash
go test ./internal/store/ -run '^(TestCancelAsksFirstOnlyWhileAnAgentRuns)$'
```

Expected: PASS. Then the wider checks, which must also pass; the independent ones can run at the same time:

```bash
go vet ./... && go test ./...
```

- [ ] **Step 5: Commit**

```bash
git add docs/task-lifecycle.md internal/lifecycle/lifecycle.go internal/model/model.go internal/store/display.go internal/store/display_test.go
git commit -m "Tell clients which task actions need a confirmation"
```

## Done when

- An edit of a field that changed since the base revision gets 409 `stale`; edits of different fields both survive.
- A trigger, a delete or a project approval names what the user saw and cannot act on anything else.
- Requests without the new fields work as they did.
- `.claudio/check` passes.
