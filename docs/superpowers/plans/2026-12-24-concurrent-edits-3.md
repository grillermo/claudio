# One Create per Request and Complete Events Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use subagent-driven-development (recommended) or executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A repeated create makes one task, an agent always gets its answer, and every change to a task is announced.

**Architecture:** Creates carry a key made by the client; the server remembers for 30 days what each key made. Deleting an answered question hides it from the inbox but keeps it for the agent that waits. Work that changes tasks as a side effect is wrapped so that each changed task gets its `task.updated` event.

**Tech Stack:** Go standard library, SQLite; tests with `go test`

---

## Before you start

- **Scenarios fixed:** T8, T14, N7, T17, Q1, S6, S9 (server side; plan 7 has the sheets). They are described in `docs/concurrency/audit.md` and `docs/concurrency/live-tests.md`.
- **Design:** `docs/concurrency/design.md`, sections 4 and 5.
- **Depends on:** plans 1 and 2 (conflict codes; the patches are made on top of them).
- **Can run in parallel with:** plan 5, and plan 6 (app only).
- **Files other plans also edit:** `internal/model/model.go` and `internal/store/tasks.go` with plans 1, 2 and 8; `internal/api/tasks.go` with plan 1; `internal/api/api.go` with plan 8; `internal/api/reviews.go` with plan 4. Run after plan 2 and before plan 4.

The code below was compiled and tested commit by commit in a scratch clone of `fee6e67`, with the plans this one depends on applied. A `diff` block is a git patch: save it and run `git apply --recount <file>`, or make the same edit by hand when `main` has moved. Line numbers are those before the task.

Never test against the production server or database. `docs/concurrency/audit.md` ("Live test setup") shows how to start a separate one.

## File structure

| File | Change | Responsibility here |
|---|---|---|
| `internal/api/api.go` | edit | the wait reads deleted questions |
| `internal/api/api_test.go` | edit | tests |
| `internal/api/changed.go` | new | announces side effects |
| `internal/api/changed_test.go` | new | tests |
| `internal/api/create_once_test.go` | new | tests |
| `internal/api/orchestrate.go` | edit | announced job retry |
| `internal/api/reviews.go` | edit | announces the reviewed task |
| `internal/api/tasks.go` | edit | create answers, announced changes |
| `internal/model/model.go` | edit | `client_key`, `fixes_task_id`, codes |
| `internal/store/orchestrate.go` | edit | joins an equal queued job |
| `internal/store/request_keys.go` | new | remembers what a key made; one open fix per problem |
| `internal/store/request_keys_test.go` | new | tests |
| `internal/store/store.go` | edit | soft delete of questions |
| `internal/store/tasks.go` | edit | opens the schema |

### Task 1: Give the agent an answer the user deleted from the inbox

Q1. `GET /api/wait` counts the questions it finds, so deleting one made the agent wait until its limit. The row now stays with a `deleted_at`: every list leaves it out, and only the wait still sees it.

**Files:**
- Modify: `internal/api/api.go:292-298`
- Modify: `internal/store/store.go:198-204, 240-247, 261-267, 270-280, 286-292`
- Modify: `internal/store/tasks.go:101-106, 1228-1234`
- Test: `internal/api/api_test.go`

- [ ] **Step 1: Write the failing tests**

Change `internal/api/api_test.go`:

```diff
diff --git a/internal/api/api_test.go b/internal/api/api_test.go
--- a/internal/api/api_test.go
+++ b/internal/api/api_test.go
@@ -287,3 +287,40 @@ func TestDeleteQuestion(t *testing.T) {
 		t.Fatalf("deleted question: want 404, got %d", code)
 	}
 }
+
+// Q1: the user answers one of two questions and deletes it, then answers the other. The agent
+// must get both answers instead of waiting forever.
+func TestWaitReturnsAnAnswerDeletedFromTheInbox(t *testing.T) {
+	srv, st, _ := newCappedServer(t, 4)
+	input := func(q string) model.QuestionInput {
+		return model.QuestionInput{Question: q, Header: "H", Options: []model.Option{{Label: "Red"}, {Label: "Blue"}}}
+	}
+	qs, _, err := st.Ask(model.AskRequest{Session: model.Session{ID: "s", Machine: "pc", Cwd: "/c/claudio"},
+		Questions: []model.QuestionInput{input("One?"), input("Two?")}})
+	if err != nil {
+		t.Fatal(err)
+	}
+	red := model.Answer{Selected: []string{"Red"}, Source: "app"}
+	if _, err := st.Answer(qs[0].ID, red); err != nil {
+		t.Fatal(err)
+	}
+	if _, err := st.DeleteQuestion(qs[0].ID); err != nil {
+		t.Fatal(err)
+	}
+	if _, err := st.Answer(qs[1].ID, red); err != nil {
+		t.Fatal(err)
+	}
+	var out struct {
+		Done      bool
+		Questions []model.Question
+	}
+	getJSON(t, fmt.Sprintf("%s/api/wait?ids=%d,%d&timeout=1", srv.URL, qs[0].ID, qs[1].ID), &out)
+	if !out.Done || len(out.Questions) != 2 || out.Questions[0].Answer == nil {
+		t.Fatalf("got %+v", out)
+	}
+	var listed []model.Question
+	getJSON(t, srv.URL+"/api/questions?status=answered", &listed)
+	if len(listed) != 1 || listed[0].ID != qs[1].ID {
+		t.Fatalf("a deleted question is still listed: %+v", listed)
+	}
+}
```

- [ ] **Step 2: Run them and see them fail**

```bash
go test ./internal/api/ -run '^(TestWaitReturnsAnAnswerDeletedFromTheInbox)$'
```

Expected: FAIL. The output includes:

```text
--- FAIL: TestWaitReturnsAnAnswerDeletedFromTheInbox
api_test.go:319: got {Done:false Questions:[{ID:2 SessionID:s TaskID:<nil> Machine:pc Cwd:/c/claudio App:claudio LegacyProject: Question:Two? Header:H
```


- [ ] **Step 3: Implement**

Change `internal/api/api.go`:

```diff
diff --git a/internal/api/api.go b/internal/api/api.go
--- a/internal/api/api.go
+++ b/internal/api/api.go
@@ -292,7 +292,7 @@ func (s *Server) wait(w http.ResponseWriter, r *http.Request) {
 	deadline := time.After(timeout)
 	for {
 		changed := s.Hub.Changed()
-		qs, err := s.Store.Get(ids)
+		qs, err := s.Store.GetAsked(ids)
 		if err != nil {
 			writeErr(w, 500, err.Error())
 			return
```

Change `internal/store/store.go`:

```diff
diff --git a/internal/store/store.go b/internal/store/store.go
--- a/internal/store/store.go
+++ b/internal/store/store.go
@@ -198,7 +198,7 @@ func (s *Store) Ask(req model.AskRequest) (all []model.Question, created []model
 	if err := tx.Commit(); err != nil {
 		return nil, nil, err
 	}
-	all, err = s.Get(ids)
+	all, err = s.GetAsked(ids)
 	if err != nil {
 		return nil, nil, err
 	}
@@ -240,8 +240,10 @@ func (s *Store) Answer(id int64, a model.Answer) (model.Question, error) {
 	return qs[0], nil
 }
 
-// DeleteQuestion removes an answered question and any dependency edges that wait on it, and
-// returns it as it was. Open questions are refused with ErrQuestionOpen.
+// DeleteQuestion hides an answered question from every list and graph, removes any dependency
+// edges that wait on it, and returns it as it was. The row stays: the agent that asked it may
+// still be waiting for its other questions and gets this answer too (GetAsked). Open questions
+// are refused with ErrQuestionOpen.
 func (s *Store) DeleteQuestion(id int64) (model.Question, error) {
 	qs, err := s.Get([]int64{id})
 	if err != nil {
@@ -261,7 +263,7 @@ func (s *Store) DeleteQuestion(id int64) (model.Question, error) {
 	if _, err := tx.Exec(`DELETE FROM task_dependencies WHERE dep_kind='question' AND dep_id=?`, id); err != nil {
 		return model.Question{}, err
 	}
-	if _, err := tx.Exec(`DELETE FROM questions WHERE id=? AND status!='open'`, id); err != nil {
+	if _, err := tx.Exec(`UPDATE questions SET deleted_at=? WHERE id=? AND status!='open'`, s.Now().UnixMilli(), id); err != nil {
 		return model.Question{}, err
 	}
 	if err := tx.Commit(); err != nil {
@@ -270,11 +272,22 @@ func (s *Store) DeleteQuestion(id int64) (model.Question, error) {
 	return qs[0], nil
 }
 
-// Get returns the questions with these ids, in the order given. Unknown ids are skipped.
+// Get returns the questions with these ids, in the order given. Unknown and deleted ids are
+// skipped.
 func (s *Store) Get(ids []int64) ([]model.Question, error) {
+	return s.getEach(`WHERE q.id=? AND q.deleted_at IS NULL`, ids)
+}
+
+// GetAsked is Get for the agent that asked: a question the user answered and then deleted is
+// still there, with its answer.
+func (s *Store) GetAsked(ids []int64) ([]model.Question, error) {
+	return s.getEach(`WHERE q.id=?`, ids)
+}
+
+func (s *Store) getEach(where string, ids []int64) ([]model.Question, error) {
 	out := make([]model.Question, 0, len(ids))
 	for _, id := range ids {
-		qs, err := s.query(`WHERE q.id=?`, id)
+		qs, err := s.query(where, id)
 		if err != nil {
 			return nil, err
 		}
@@ -286,7 +299,7 @@ func (s *Store) Get(ids []int64) ([]model.Question, error) {
 // List returns open questions oldest first, or answered ones newest first (at most limit).
 func (s *Store) List(status string, limit int) ([]model.Question, error) {
 	if status == model.StatusAnswered {
-		return s.query(`WHERE q.status='answered' ORDER BY q.answered_at DESC LIMIT ?`, limit)
+		return s.query(`WHERE q.status='answered' AND q.deleted_at IS NULL ORDER BY q.answered_at DESC LIMIT ?`, limit)
 	}
 	return s.query(`WHERE q.status='open' ORDER BY q.id ASC LIMIT ?`, limit)
 }
```

Change `internal/store/tasks.go`:

```diff
diff --git a/internal/store/tasks.go b/internal/store/tasks.go
--- a/internal/store/tasks.go
+++ b/internal/store/tasks.go
@@ -101,6 +101,11 @@ func (s *Store) migrateTasks() error {
 			return fmt.Errorf("add questions.task_id: %w", err)
 		}
 	}
+	if !cols["deleted_at"] { // hidden by DeleteQuestion, still readable by the agent that asked
+		if _, err := s.db.Exec(`ALTER TABLE questions ADD COLUMN deleted_at INTEGER`); err != nil {
+			return fmt.Errorf("add questions.deleted_at: %w", err)
+		}
+	}
 	if _, err := s.db.Exec(holdSchema); err != nil {
 		return fmt.Errorf("hold schema: %w", err)
 	}
@@ -1228,7 +1233,7 @@ func (s *Store) AppGraph(app string) (model.AppGraph, error) {
 	if err != nil {
 		return model.AppGraph{}, err
 	}
-	allQs, err := s.query(`WHERE q.status='open' OR q.answered_at >= ? ORDER BY q.id ASC`,
+	allQs, err := s.query(`WHERE (q.status='open' OR q.answered_at >= ?) AND q.deleted_at IS NULL ORDER BY q.id ASC`,
 		s.Now().Add(-model.ReattachWindow).UnixMilli())
 	if err != nil {
 		return model.AppGraph{}, err
```

- [ ] **Step 4: Run the tests and see them pass**

```bash
go test ./internal/api/ -run '^(TestWaitReturnsAnAnswerDeletedFromTheInbox)$'
```

Expected: PASS. Then the wider checks, which must also pass; the independent ones can run at the same time:

```bash
go vet ./... && go test ./...
```

- [ ] **Step 5: Commit**

```bash
git add internal/api/api.go internal/api/api_test.go internal/store/store.go internal/store/tasks.go
git commit -m "Give the agent an answer the user deleted from the inbox"
```

### Task 2: Create one task per request, however often it is sent

T8, T14, N7 and T17. `client_key` is optional. The same key with the same content returns the first task and sends no second event; with other content it is 409 `key_reused`. `fixes_task_id` marks a fix task, so the server can answer 409 `fix_exists` (with the open fix) or `nothing_to_fix`. The same summary-only orchestrator request joins the job that is already queued.

`internal/store/request_keys.go` is shared: plan 4 uses it for review comments.

**Files:**
- Modify: `internal/api/tasks.go:161-174`
- Modify: `internal/model/model.go:388-393, 563-568`
- Modify: `internal/store/orchestrate.go:72-78, 94-101`
- Create: `internal/store/request_keys.go`
- Modify: `internal/store/tasks.go:106-111`
- Test: `internal/api/create_once_test.go` (new)
- Test: `internal/store/request_keys_test.go` (new)

- [ ] **Step 1: Write the failing tests**

Create `internal/api/create_once_test.go`:

```go
package api

import (
	"encoding/json"
	"testing"

	"claudio/internal/model"
)

// T8 over HTTP: one task, one task.created event, and a clear answer when the key was used.
func TestRetryingACreateDoesNotDuplicateIt(t *testing.T) {
	srv, _, h := newCappedServer(t, 4)
	events, stop := h.Subscribe()
	defer stop()
	send := func(app string) (int, []byte) {
		resp := post(t, srv.URL+"/api/tasks", model.CreateTaskRequest{App: app, Prompt: "go", ClientKey: "k"})
		defer resp.Body.Close()
		var raw json.RawMessage
		_ = json.NewDecoder(resp.Body).Decode(&raw)
		return resp.StatusCode, raw
	}
	var first, second model.Task
	code, raw := send("alpha")
	if json.Unmarshal(raw, &first); code != 200 || first.ID == 0 {
		t.Fatalf("%d %s", code, raw)
	}
	code, raw = send("alpha")
	if json.Unmarshal(raw, &second); code != 200 || second.ID != first.ID {
		t.Fatalf("retry: %d %s", code, raw)
	}
	code, raw = send("beta")
	if c := conflictOf(t, raw); code != 409 || c.Code != model.ConflictKeyReused || c.Task.ID != first.ID {
		t.Fatalf("same key for another app: %d %s", code, raw)
	}
	if e := <-events; e.Type != "task.created" {
		t.Fatalf("event %+v", e)
	}
	select {
	case e := <-events:
		t.Fatalf("a repeat was announced: %+v", e)
	default:
	}
}
```

Create `internal/store/request_keys_test.go`:

```go
package store

import (
	"errors"
	"testing"

	"claudio/internal/model"
)

// T8: Retry after a lost reply must find the first task.
func TestCreateTaskOnceIsIdempotentPerKey(t *testing.T) {
	s, _ := newStore(t)
	req := model.CreateTaskRequest{App: "claudio", Prompt: "do it", ClientKey: "k1"}
	first, created, err := s.CreateTaskOnce(req)
	if err != nil || !created {
		t.Fatalf("%+v, %v, %v", first, created, err)
	}
	// Still the same request after the task itself was edited.
	if _, err := s.EditTask(first.ID, model.UpdateTaskRequest{Prompt: ptr("edited")}); err != nil {
		t.Fatal(err)
	}
	again, created, err := s.CreateTaskOnce(req)
	if err != nil || created || again.ID != first.ID {
		t.Fatalf("retry: %+v, %v, %v", again, created, err)
	}
	other := req
	other.App = "mema"
	if got, _, err := s.CreateTaskOnce(other); !errors.Is(err, ErrKeyReused) || got.ID != first.ID {
		t.Fatalf("same key, other app: %+v, %v", got, err)
	}
	req.ClientKey = "" // an older client: every request is a task
	if got, created, err := s.CreateTaskOnce(req); err != nil || !created || got.ID == first.ID {
		t.Fatalf("no key: %+v, %v, %v", got, created, err)
	}
	if ts, _ := s.ListTasks("", ""); len(ts) != 2 {
		t.Fatalf("%d tasks, want 2", len(ts))
	}
}

// T14: the server already queued a fix for the merge conflict; a stale sheet asks for another.
func TestASecondFixTaskIsRefused(t *testing.T) {
	s, _ := newStore(t)
	orig := completingTask(t, s, "feature")
	fixes := mergeFailed(t, s, orig.ID, "merge conflict: CONFLICT (content): a.go")
	if len(fixes) != 1 {
		t.Fatalf("setup: %+v", fixes)
	}
	req := model.CreateTaskRequest{App: "claudio", Prompt: "Fix it", FixesTaskID: orig.ID}
	if got, _, err := s.CreateTaskOnce(req); !errors.Is(err, ErrFixExists) || got.ID != fixes[0].ID {
		t.Fatalf("got %+v, %v", got, err)
	}
	// Once that fix is over, another may be made; it then counts as the open one itself.
	setStatus(t, s, fixes[0].ID, model.TaskStatusCancelled)
	req.Prompt = "Try again\n\nFix a problem in task #1 \"feature\" (app claudio)"
	manual, created, err := s.CreateTaskOnce(req)
	if err != nil || !created {
		t.Fatalf("%+v, %v", manual, err)
	}
	if got, _, err := s.CreateTaskOnce(req); !errors.Is(err, ErrFixExists) || got.ID != manual.ID {
		t.Fatalf("second manual fix: %+v, %v", got, err)
	}
}

// N7: the problem was resolved on another device while the sheet was open.
func TestAFixForAResolvedTaskIsRefused(t *testing.T) {
	s, _ := newStore(t)
	orig := holdFixture(t, s, model.TaskStatusDone)
	got, _, err := s.CreateTaskOnce(model.CreateTaskRequest{App: "claudio", Prompt: "Fix it", FixesTaskID: orig.ID})
	if !errors.Is(err, ErrNothingToFix) || got.ID != orig.ID {
		t.Fatalf("got %+v, %v", got, err)
	}
}

// T17
func TestTheSameSummaryIsQueuedOnce(t *testing.T) {
	s, _ := newStore(t)
	a, err := s.QueueOrchestrate("claudio", model.OrchestrateRequest{Summary: "plan the release"})
	if err != nil {
		t.Fatal(err)
	}
	if b, err := s.QueueOrchestrate("claudio", model.OrchestrateRequest{Summary: "plan the release"}); err != nil || b.ID != a.ID {
		t.Fatalf("repeat: job %d, want %d (%v)", b.ID, a.ID, err)
	}
	if c, err := s.QueueOrchestrate("claudio", model.OrchestrateRequest{Summary: "something else"}); err != nil || c.ID == a.ID {
		t.Fatalf("another summary joined job %d (%v)", c.ID, err)
	}
}
```

- [ ] **Step 2: Run them and see them fail**

```bash
go test ./internal/api/ -run '^(TestRetryingACreateDoesNotDuplicateIt)$'
go test ./internal/store/ -run '^(TestCreateTaskOnceIsIdempotentPerKey|TestASecondFixTaskIsRefused|TestAFixForAResolvedTaskIsRefused|TestTheSameSummaryIsQueuedOnce)$'
```

Expected: FAIL. The output includes:

```text
internal/api/create_once_test.go:16:89: unknown field ClientKey in struct literal of type model.CreateTaskRequest
internal/api/create_once_test.go:32:61: undefined: model.ConflictKeyReused
internal/store/request_keys_test.go:13:66: unknown field ClientKey in struct literal of type model.CreateTaskRequest
internal/store/request_keys_test.go:14:27: s.CreateTaskOnce undefined (type *Store has no field or method CreateTaskOnce)
```


- [ ] **Step 3: Implement**

Change `internal/api/tasks.go`:

```diff
diff --git a/internal/api/tasks.go b/internal/api/tasks.go
--- a/internal/api/tasks.go
+++ b/internal/api/tasks.go
@@ -161,14 +161,29 @@ func (s *Server) createTask(w http.ResponseWriter, r *http.Request) {
 	if !readJSON(w, r, &req) {
 		return
 	}
-	task, err := s.Store.CreateTask(req)
+	task, created, err := s.Store.CreateTaskOnce(req)
+	conflict := func(code, msg string) {
+		body := conflictBody(msg, task)
+		body.Code = code
+		writeJSON(w, 409, body)
+	}
 	switch {
+	case errors.Is(err, store.ErrKeyReused):
+		conflict(model.ConflictKeyReused, fmt.Sprintf("this was already created as task #%d in %s", task.ID, task.App))
+	case errors.Is(err, store.ErrFixExists):
+		conflict(model.ConflictFixExists, fmt.Sprintf("task #%d is already fixing this problem", task.ID))
+	case errors.Is(err, store.ErrNothingToFix):
+		conflict(model.ConflictNothingToFix, fmt.Sprintf("task #%d no longer needs a fix: it is %s", task.ID, words(task.Status)))
+	case errors.Is(err, store.ErrNotFound):
+		writeErr(w, 404, err.Error())
 	case errors.Is(err, store.ErrInvalidTask):
 		writeErr(w, 422, err.Error())
 	case err != nil:
 		writeErr(w, 500, err.Error())
 	default:
-		s.Hub.Publish(model.Event{Type: "task.created", Task: &task})
+		if created {
+			s.Hub.Publish(model.Event{Type: "task.created", Task: &task})
+		}
 		writeJSON(w, 200, task)
 	}
 }
```

Change `internal/model/model.go`:

```diff
diff --git a/internal/model/model.go b/internal/model/model.go
--- a/internal/model/model.go
+++ b/internal/model/model.go
@@ -388,6 +388,14 @@ type TransitionConflict struct {
 // ConflictStale is TransitionConflict.Code when the task changed after the client read it.
 const ConflictStale = "stale"
 
+// The other values of TransitionConflict.Code, from POST /api/tasks. Task is then the one that
+// explains the refusal: the task already created, the open fix, or the task with no problem left.
+const (
+	ConflictKeyReused    = "key_reused"
+	ConflictFixExists    = "fix_exists"
+	ConflictNothingToFix = "nothing_to_fix"
+)
+
 // HoldRequest is the optional body of POST /api/tasks/{id}/hold.
 type HoldRequest struct {
 	// LeaseSeconds is how long the hold lasts; 0 means DefaultHoldLease. Capped at MaxHoldLease.
@@ -563,6 +571,12 @@ type CreateTaskRequest struct {
 	ProjectID     *int64 `json:"project_id,omitempty"`
 	Kind          string `json:"kind,omitempty"` // TaskKind*; empty means task
 	PlanPath      string `json:"plan_path,omitempty"`
+	// ClientKey is an id the client makes for this request and sends again when it retries, so a
+	// lost reply does not create a second task. Optional.
+	ClientKey string `json:"client_key,omitempty"`
+	// FixesTaskID marks a "Fix this problem" task: refused (409) when that task has nothing left
+	// to fix or a fix for it is still open. Optional.
+	FixesTaskID int64 `json:"fixes_task_id,omitempty"`
 }
 
 // CreateProjectRequest is what the store needs to start a project.
```

Change `internal/store/orchestrate.go`:

```diff
diff --git a/internal/store/orchestrate.go b/internal/store/orchestrate.go
--- a/internal/store/orchestrate.go
+++ b/internal/store/orchestrate.go
@@ -72,7 +72,8 @@ func (s *Store) addOrchestrateColumns() error {
 }
 
 // QueueOrchestrate queues an orchestrator pass for app. A request with a document or a
-// summary (an approved spec, a plan) gets a job of its own. An empty one joins the app's
+// summary (an approved spec, a plan) gets a job of its own, unless a queued one says exactly the
+// same. An empty one joins the app's
 // queued job when there is one, since every pass sees the app's whole graph. A document the
 // server already handed on returns that job instead of a second one: a queued or running job
 // for the same app and path, or the job its spec review's approval queued (unless it failed),
@@ -94,8 +95,10 @@ func (s *Store) QueueOrchestrate(app string, req model.OrchestrateRequest) (mode
 			return jobs[0], nil
 		}
 	}
-	if req.DocumentPath == "" && req.Summary == "" {
-		jobs, err := s.queryJobs(`WHERE j.app=? AND j.status='queued' ORDER BY j.id ASC LIMIT 1`, app)
+	if req.DocumentPath == "" {
+		// A summary joins only a queued job with the same words: a double tap, or a retry.
+		jobs, err := s.queryJobs(`WHERE j.app=? AND j.status='queued' AND (?='' OR (j.summary=? AND j.document_path=''))
+			ORDER BY j.id ASC LIMIT 1`, app, req.Summary, req.Summary)
 		if err != nil {
 			return model.OrchestrateJob{}, err
 		}
```

Create `internal/store/request_keys.go`:

```go
package store

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"claudio/internal/model"
)

// A client that creates something sends a key of its own (client_key). When the reply is lost
// and the user taps Retry, the same key finds what the first request made instead of making it
// twice. The hash of the request is kept too: a key that comes back with other content is a
// mistake the user must hear about, not a second item.
const requestKeySchema = `
CREATE TABLE IF NOT EXISTS request_keys (
	key        TEXT PRIMARY KEY, -- "<kind>:<client_key>"
	item_id    INTEGER NOT NULL,
	hash       TEXT NOT NULL,
	created_at INTEGER NOT NULL
);
`

// requestKeyTTL is how long a key is remembered: longer than anyone leaves a Retry on screen.
const requestKeyTTL = 30 * 24 * time.Hour

var (
	// ErrKeyReused is returned for a client_key that already created something from other content.
	ErrKeyReused = errors.New("already created from an earlier version of this request")
	// ErrFixExists is returned for a second fix task while the first is still open.
	ErrFixExists = errors.New("a fix task for this problem is already open")
	// ErrNothingToFix is returned for a fix task of a task that no longer has a problem.
	ErrNothingToFix = errors.New("this task no longer needs a fix")
)

func requestHash(req any) string {
	b, _ := json.Marshal(req) // plain structs: cannot fail
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// createdBy returns the id of what key created before, or 0. It must run inside inTx, with
// rememberKey after the insert.
func (s *Store) createdBy(key, hash string) (int64, error) {
	var id int64
	var stored string
	err := s.db.QueryRow(`SELECT item_id, hash FROM request_keys WHERE key=?`, key).Scan(&id, &stored)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if stored != hash {
		return id, ErrKeyReused
	}
	return id, nil
}

func (s *Store) rememberKey(key, hash string, id int64) error {
	now := s.Now()
	if _, err := s.db.Exec(`DELETE FROM request_keys WHERE created_at<?`, now.Add(-requestKeyTTL).UnixMilli()); err != nil {
		return err
	}
	_, err := s.db.Exec(`INSERT INTO request_keys(key, item_id, hash, created_at) VALUES(?,?,?,?)`, key, id, hash, now.UnixMilli())
	return err
}

// CreateTaskOnce is CreateTask for a client's request. With ClientKey, a repeat returns the task
// the first one made and created=false; the same key with other content is ErrKeyReused and that
// task. With FixesTaskID, a task that no longer has a problem is ErrNothingToFix, and one whose
// fix is still open is ErrFixExists with that fix, whether a person or the server made it.
func (s *Store) CreateTaskOnce(req model.CreateTaskRequest) (task model.Task, created bool, err error) {
	key, hash := "", ""
	if req.ClientKey != "" {
		key, hash = "task:"+req.ClientKey, requestHash(req)
	}
	err = s.inTx(func(tx *Store) error {
		if key != "" {
			id, err := tx.createdBy(key, hash)
			if id != 0 {
				var gerr error
				if task, gerr = tx.GetTask(id); gerr != nil {
					return gerr // ErrNotFound: created, and deleted since
				}
				return err
			}
			if err != nil {
				return err
			}
		}
		if req.FixesTaskID != 0 {
			if task, err = tx.checkFixable(req.FixesTaskID); err != nil {
				return err
			}
		}
		if task, err = tx.CreateTask(req); err != nil {
			return err
		}
		created = true
		if key != "" {
			return tx.rememberKey(key, hash, task.ID)
		}
		return nil
	})
	return task, created && err == nil, err
}

// checkFixable refuses a fix for task id when there is nothing to fix or a fix is still open,
// and returns the task that explains why.
func (s *Store) checkFixable(id int64) (model.Task, error) {
	orig, err := s.GetTask(id)
	if err != nil {
		return model.Task{}, err
	}
	if orig.Status != model.TaskStatusNeedsReview && orig.Error == "" {
		return orig, ErrNothingToFix
	}
	open, err := s.queryTasks(`WHERE t.id<>? AND t.status IN `+activeFixStatuses+`
		AND (instr(t.prompt, ?) > 0 OR t.id IN (SELECT fix_task_id FROM task_fixes WHERE task_id=?))
		ORDER BY t.id ASC LIMIT 1`, id, "\n"+fixPromptMarker(id), id)
	if err != nil {
		return model.Task{}, err
	}
	if len(open) > 0 {
		return open[0], ErrFixExists
	}
	return model.Task{}, nil
}
```

Change `internal/store/tasks.go`:

```diff
diff --git a/internal/store/tasks.go b/internal/store/tasks.go
--- a/internal/store/tasks.go
+++ b/internal/store/tasks.go
@@ -106,6 +106,9 @@ func (s *Store) migrateTasks() error {
 			return fmt.Errorf("add questions.deleted_at: %w", err)
 		}
 	}
+	if _, err := s.db.Exec(requestKeySchema); err != nil {
+		return fmt.Errorf("request key schema: %w", err)
+	}
 	if _, err := s.db.Exec(holdSchema); err != nil {
 		return fmt.Errorf("hold schema: %w", err)
 	}
```

- [ ] **Step 4: Run the tests and see them pass**

```bash
go test ./internal/api/ -run '^(TestRetryingACreateDoesNotDuplicateIt)$'
go test ./internal/store/ -run '^(TestCreateTaskOnceIsIdempotentPerKey|TestASecondFixTaskIsRefused|TestAFixForAResolvedTaskIsRefused|TestTheSameSummaryIsQueuedOnce)$'
```

Expected: PASS. Then the wider checks, which must also pass; the independent ones can run at the same time:

```bash
go vet ./... && go test ./...
```

- [ ] **Step 5: Commit**

```bash
git add internal/api/create_once_test.go internal/api/tasks.go internal/model/model.go internal/store/orchestrate.go internal/store/request_keys.go internal/store/request_keys_test.go internal/store/tasks.go
git commit -m "Create one task per request, however often it is sent"
```

### Task 3: Announce the tasks a pass, a job retry or a review changed

S6 and S9. A pass, a job retry and a new review change tasks without saying so. `publishingChanges` compares the app's tasks before and after such work and announces the ones that differ, so a new code path cannot forget an event either.

**Files:**
- Create: `internal/api/changed.go`
- Modify: `internal/api/orchestrate.go:31-37`
- Modify: `internal/api/reviews.go:265-270`
- Modify: `internal/api/tasks.go:342-348`
- Modify: `internal/store/tasks.go:811-816`
- Test: `internal/api/changed_test.go` (new)

- [ ] **Step 1: Write the failing tests**

Create `internal/api/changed_test.go`:

```go
package api

import (
	"testing"
	"time"

	"claudio/internal/model"
)

// updatedTasks drains the events published so far and returns the tasks announced as updated.
func updatedTasks(events <-chan model.Event) map[int64]model.Task {
	out := map[int64]model.Task{}
	for {
		select {
		case e := <-events:
			if e.Type == "task.updated" {
				out[e.Task.ID] = *e.Task
			}
		case <-time.After(50 * time.Millisecond):
			return out
		}
	}
}

// S6: a pass that fails, and the retry of its job, change drafts. Open apps must hear of it.
func TestAPassAnnouncesTheDraftsItChanged(t *testing.T) {
	srv, st, h := newCappedServer(t, 4)
	draft, err := st.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "go"})
	if err != nil {
		t.Fatal(err)
	}
	job := claimedJob(t, srv.URL)
	events, stop := h.Subscribe()
	defer stop()

	post(t, srv.URL+"/api/apps/claudio/suggestions", model.SuggestionsRequest{JobID: job.ID, Error: "agent failed"}).Body.Close()
	if got := updatedTasks(events)[draft.ID]; got.OrchestratorError != "agent failed" {
		t.Fatalf("after the failure: %+v", got)
	}
	post(t, srv.URL+"/api/orchestrate/jobs/"+itoa(job.ID)+"/retry", nil).Body.Close()
	if got, ok := updatedTasks(events)[draft.ID]; !ok || got.OrchestratorError != "" || !got.OrchestratorNeeded {
		t.Fatalf("after the retry: %+v", got)
	}
	job = claimedJob(t, srv.URL)
	updatedTasks(events)
	post(t, srv.URL+"/api/apps/claudio/suggestions", model.SuggestionsRequest{JobID: job.ID,
		Titles: map[int64]string{draft.ID: "A better title"}}).Body.Close()
	if got := updatedTasks(events)[draft.ID]; got.Title != "A better title" {
		t.Fatalf("after a pass that only renames: %+v", got)
	}
}

// S9: a review for a task changes the task's approval state.
func TestCreatingAReviewAnnouncesItsTask(t *testing.T) {
	e := newReviewEnv(t)
	task, err := e.st.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "write the plan"})
	if err != nil {
		t.Fatal(err)
	}
	events, stop := e.hub.Subscribe()
	defer stop()
	body := newReviewBody("# Plan")
	body["task_id"] = task.ID
	if code := e.call(t, "POST", "/api/reviews", body, nil); code != 201 {
		t.Fatalf("create: %d", code)
	}
	if got := updatedTasks(events)[task.ID]; got.ApprovalStatus != "pending" {
		t.Fatalf("task: %+v", got)
	}
}
```

- [ ] **Step 2: Run them and see them fail**

```bash
go test ./internal/api/ -run '^(TestAPassAnnouncesTheDraftsItChanged|TestCreatingAReviewAnnouncesItsTask)$'
```

Expected: FAIL. The output includes:

```text
--- FAIL: TestAPassAnnouncesTheDraftsItChanged
changed_test.go:38: after the failure: {ID:0 App: LegacyProject: ProjectID:<nil> ProjectTitle: Kind: PlanPath: Title: Prompt: Status: PrevStatus: Hold
```


- [ ] **Step 3: Implement**

Create `internal/api/changed.go`:

```go
package api

import (
	"reflect"

	"claudio/internal/model"
)

// publishingChanges runs work, which may change any of the app's unfinished tasks, and then
// publishes task.updated for each one that came out different. Use it where the store does not
// say which tasks it touched: an orchestrator pass renames, places, approves and cancels
// drafts. Tasks work created are left to the caller (task.created).
func (s *Server) publishingChanges(app string, work func()) {
	before, err := s.Store.UnfinishedTasks(app)
	work()
	if err != nil {
		return
	}
	for _, old := range before {
		now, err := s.Store.GetTask(old.ID)
		if err != nil || reflect.DeepEqual(old, now) {
			continue
		}
		s.Hub.Publish(model.Event{Type: "task.updated", Task: &now})
	}
}
```

Change `internal/api/orchestrate.go`:

```diff
diff --git a/internal/api/orchestrate.go b/internal/api/orchestrate.go
--- a/internal/api/orchestrate.go
+++ b/internal/api/orchestrate.go
@@ -31,7 +31,10 @@ func (s *Server) retryOrchestrateJob(w http.ResponseWriter, r *http.Request) {
 		writeErr(w, 400, "bad id")
 		return
 	}
-	job, err := s.Store.RetryOrchestrateJob(id)
+	job, err := s.Store.GetOrchestrateJob(id)
+	if err == nil {
+		s.publishingChanges(job.App, func() { job, err = s.Store.RetryOrchestrateJob(id) })
+	}
 	switch {
 	case errors.Is(err, store.ErrNotFound):
 		writeErr(w, 404, err.Error())
```

Change `internal/api/reviews.go`:

```diff
diff --git a/internal/api/reviews.go b/internal/api/reviews.go
--- a/internal/api/reviews.go
+++ b/internal/api/reviews.go
@@ -265,6 +265,11 @@ func (s *Server) createReview(w http.ResponseWriter, r *http.Request) {
 		}
 	}
 	s.publishReview("review.created", rev)
+	if rev.TaskID != nil { // its approval_status is pending now
+		if t, err := s.Store.GetTask(*rev.TaskID); err == nil {
+			s.Hub.Publish(model.Event{Type: "task.updated", Task: &t})
+		}
+	}
 	event := model.ReviewEventCreated
 	if rev.Version > 1 {
 		event = model.ReviewEventRevised
```

Change `internal/api/tasks.go`:

```diff
diff --git a/internal/api/tasks.go b/internal/api/tasks.go
--- a/internal/api/tasks.go
+++ b/internal/api/tasks.go
@@ -342,7 +342,11 @@ func (s *Server) applySuggestions(w http.ResponseWriter, r *http.Request) {
 	if !readJSON(w, r, &req) {
 		return
 	}
-	res, err := s.Store.ApplySuggestions(r.PathValue("app"), req)
+	var res model.SuggestionsResult
+	var err error
+	s.publishingChanges(r.PathValue("app"), func() {
+		res, err = s.Store.ApplySuggestions(r.PathValue("app"), req)
+	})
 	for i := range res.Tasks {
 		s.Hub.Publish(model.Event{Type: "task.created", Task: &res.Tasks[i]})
 	}
```

Change `internal/store/tasks.go`:

```diff
diff --git a/internal/store/tasks.go b/internal/store/tasks.go
--- a/internal/store/tasks.go
+++ b/internal/store/tasks.go
@@ -811,6 +811,11 @@ func (s *Store) queryTasks(where string, args ...any) ([]model.Task, error) {
 	return out, rows.Err()
 }
 
+// UnfinishedTasks returns the app's tasks that may still change by themselves.
+func (s *Store) UnfinishedTasks(app string) ([]model.Task, error) {
+	return s.queryTasks(`WHERE t.app=? AND t.status NOT IN ('done','cancelled') ORDER BY t.id ASC`, app)
+}
+
 // NextReadyTask returns the oldest queued task whose incoming task dependencies are all done
 // and whose incoming question dependencies are all answered.
 func (s *Store) NextReadyTask() (*model.Task, error) {
```

- [ ] **Step 4: Run the tests and see them pass**

```bash
go test ./internal/api/ -run '^(TestAPassAnnouncesTheDraftsItChanged|TestCreatingAReviewAnnouncesItsTask)$'
```

Expected: PASS. Then the wider checks, which must also pass; the independent ones can run at the same time:

```bash
go vet ./... && go test ./...
```

- [ ] **Step 5: Commit**

```bash
git add internal/api/changed.go internal/api/changed_test.go internal/api/orchestrate.go internal/api/reviews.go internal/api/tasks.go internal/store/tasks.go
git commit -m "Announce the tasks a pass, a job retry or a review changed"
```

## Done when

- The same `client_key` twice returns the same task with one event.
- A problem has at most one open fix task.
- `GET /api/wait` returns an answer that was deleted from the inbox.
- A failed pass, a job retry and a new review each send `task.updated` for the tasks they changed.
- `.claudio/check` passes.
