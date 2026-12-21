# M8 Plan 7: Task Notifications Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use subagent-driven-development (recommended) or executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** The phone gets an APNs alert when a task needs review, when a finished task fails to merge, and when a project's deploy task is merged (the project is live), with a payload the app can deep-link from.

**Architecture:** `Notifier` in `internal/api/api.go` gains `NotifyTask(ctx, task, event)`. The `complete` and `merged` handlers read the task before and after the store call, and one pure function, `taskEvent(before, after)`, decides which event (if any) the change is. `push.Service` builds one alert per event and sends it to every device, reusing `sendAll` (dead-token pruning included). `ClaudioCore` learns to read `task_id`, `project_id` and `event` and to say where a tap should lead; no view changes.

**Tech Stack:** Go 1.27, `github.com/sideshow/apns2`, SQLite through `modernc.org/sqlite`; Swift 6 with Swift Testing for `ClaudioCore`.

**Spec:** `docs/superpowers/specs/2026-12-21-orchestrator-pipeline-gaps.md`, gap 5, "No notifications for tasks". Built on plan 3 (`docs/superpowers/plans/2026-12-21-m8-projects-schema.md`): `Task.Kind`, `Task.ProjectID`, `model.TaskKindDeploy`, `Store.GetProject`.

---

## The contract

**Events** (`model.TaskEvent*`, the `event` argument of `NotifyTask` and the `event` key of the push):

| Event | When (status before → after, in the `complete` or `merged` handler) | Alert |
|---|---|---|
| `needs_review` | `queued` or `running` → `needs_review`: the runner could not start the task (worktree or launch failed), or flagged a session that is gone or idle (`Reconcile`, and plan 9's reaper) | title: task title; subtitle: `<app> · needs review`; body: `task.Error`, else "The session stopped without completing." |
| `merge_failed` | `completing` → `needs_review`: the merge conflicted or the app's check failed | title: task title; subtitle: `<app> · merge failed`; body: `task.Error`, else "The branch could not be merged." |
| `project_done` | → `done` for a task of kind `deploy`: the deploy task was merged | title: the project's title (task title when it has no project, or the lookup fails); subtitle: `<app> · deployed`; body: the deploy task's summary (what is new, how to try it), else "Deployed." |

Nothing else pushes: not `complete` (`→ completing`), not an ordinary task merging, and not a status that did not change.

**Payload** (APNs, `push-type: alert`, priority 10):

```json
{
  "aps": {
    "alert": {"title": "M8 task pushes", "subtitle": "claudio · deployed", "body": "New: task pushes. Try: break a merge."},
    "sound": "default",
    "thread-id": "claudio"
  },
  "task_id": 15,
  "project_id": 7,
  "event": "project_done"
}
```

- `project_id` is present only when the task has a project. `task_id` and `event` are always present.
- No `badge` key, so the inbox's badge count is left as it is.
- `thread-id` is the app, so Notification Center groups an app's pushes.
- Title is cut to 200 bytes and body to 1500 bytes, on a rune boundary, ending in "…", which keeps the payload under APNs's 4 KB limit.

**Deep link** (`ClaudioCore`): `PushPayload.target(from:)` returns a `PushTarget`: `.question(id)` when `question_id` is present (unchanged pushes); `.project(project_id)` for `project_done` with a project; `.task(task_id)` for any other task push; `nil` for a badge-only push. Also `taskID(from:)`, `projectID(from:)` and `taskEvent(from:) -> TaskPushEvent?`.

## Decisions

- **One rule, one place.** `taskEvent` in `internal/api/notify.go` is pure and table-tested. Both handlers call `s.notifyTask(before, after)`, so the `complete` handler is wired even though no `complete` transition pushes today: completing is followed within seconds by the merge, whose outcome is the news.
- **needs_review vs merge_failed** is told apart by the status before the call, because both arrive as `POST /merged {ok:false}`: a `completing` task was merging, a `queued` one could not start and a `running` one never finished. The runner and store don't change.
- **Project done fires on the deploy task's merge**, not on the project's status. Plan 3's `done` status means "the deploy task can run", not that it ran.
- **Async, like questions.** The push runs in a goroutine with a 15 s timeout, after the response's state is published, so a slow APNs never delays the runner.
- **Before is read separately.** `GetTask` then `CompleteTask`/`MarkMerged` is two statements. The runner is the only caller of `merged` for a task, so a change landing between them is not expected; the worst case is a missed or extra push, never a wrong status.
- **No new store code.** The project title comes from plan 3's `Store.GetProject`.

## Not in this plan

- **ntfy.** The deploy task sends it itself with the ntfy skill; the server does not.
- **The app acting on a tap.** `PushManager.swift` still routes only questions; plan 8 (graph and project views) uses `PushPayload.target(from:)`.
- **What the deploy task writes in its summary.** Its prompt (plan 6) asks for "what is new, how to try it"; this plan only carries the summary.
- **A setting to turn task pushes off**, and pushes for `PATCH /api/tasks/{id}` status edits made by hand.

## Files

| File | Change |
|---|---|
| `internal/model/model.go` | `TaskEventNeedsReview`, `TaskEventMergeFailed`, `TaskEventProjectDone` |
| `internal/push/apns.go` | `Service.NotifyTask`, `BuildTaskNotification`, `orDefault`, `truncate` |
| `internal/push/apns_test.go` | Alerts per event, defaults, size limit, project title |
| `internal/api/api.go` | `NotifyTask` on `Notifier` |
| `internal/api/notify.go`, `notify_test.go` (new) | `taskEvent`, `Server.notifyTask`; their tests |
| `internal/api/tasks.go` | `completeTask` and `markMerged` read the task before and notify after |
| `internal/api/api_test.go` | `fakeNotifier.NotifyTask` |
| `ios/Sources/ClaudioCore/PushPayload.swift` | `TaskPushEvent`, `PushTarget`, `taskID`, `projectID`, `taskEvent`, `target` |
| `ios/Tests/ClaudioCoreTests/PushPayloadTests.swift` | Two tests |
| `docs/ROADMAP.md` | Plan 7 checked off |

`cmd/claudio-server/main.go` does not change: `*push.Service` satisfies the larger interface once task 1 is in.

## Order

Run the tasks in order; each leaves the tree green. Task 1 must come before task 2, because task 2 makes `*push.Service` need `NotifyTask` to compile. Task 3 (Swift) is independent of both. All of this code was built and tested in a scratch clone of this commit: `go vet ./...` and `go test -race ./...` pass, and `CLAUDIO_CORE_ONLY=1 swift test` passes 33 tests.

---

### Task 1: Task events and their APNs alerts

**Files:**
- Modify: `internal/model/model.go` (append at the end)
- Modify: `internal/push/apns.go` (imports; new code between `NotifyBadge` and `sendAll`)
- Test: `internal/push/apns_test.go` (imports; append at the end)

- [ ] **Step 1: Add the event names**

Append to `internal/model/model.go`:

```go
// Events of Notifier.NotifyTask. A task push carries one as "event".
const (
	TaskEventNeedsReview = "needs_review" // a running task stopped without completing: its session is gone or idle
	TaskEventMergeFailed = "merge_failed" // a completed task could not be merged: a conflict or a failed check
	TaskEventProjectDone = "project_done" // a deploy task was merged: the project is live
)
```

- [ ] **Step 2: Write the failing tests**

In `internal/push/apns_test.go`, add `"strings"` and `"unicode/utf8"` to the standard-library imports, so they read:

```go
import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"claudio/internal/model"
	"claudio/internal/store"

	"github.com/sideshow/apns2"
)
```

Append at the end of the file:

```go
func taskPayload(t *testing.T, n *apns2.Notification) (body, alert map[string]any) {
	t.Helper()
	if err := json.Unmarshal(n.Payload.([]byte), &body); err != nil {
		t.Fatal(err)
	}
	return body, body["aps"].(map[string]any)["alert"].(map[string]any)
}

func TestBuildTaskNotificationByEvent(t *testing.T) {
	seven := int64(7)
	task := model.Task{ID: 15, App: "claudio", ProjectID: &seven, Kind: model.TaskKindTask, Title: "Task pushes",
		Error: "merge conflict in api.go", Summary: "Pushes for tasks. Try: break a merge."}
	cases := []struct {
		event, title, subtitle, body string
	}{
		{model.TaskEventNeedsReview, "Task pushes", "claudio · needs review", "merge conflict in api.go"},
		{model.TaskEventMergeFailed, "Task pushes", "claudio · merge failed", "merge conflict in api.go"},
		{model.TaskEventProjectDone, "M8", "claudio · deployed", "Pushes for tasks. Try: break a merge."},
	}
	for _, c := range cases {
		n := BuildTaskNotification(task, c.event, "M8", "com.grillermo.claudio")
		if n == nil || n.PushType != apns2.PushTypeAlert || n.Priority != apns2.PriorityHigh || n.Topic != "com.grillermo.claudio" {
			t.Fatalf("%s: unexpected notification %+v", c.event, n)
		}
		body, alert := taskPayload(t, n)
		if alert["title"] != c.title || alert["subtitle"] != c.subtitle || alert["body"] != c.body {
			t.Fatalf("%s: alert %+v", c.event, alert)
		}
		aps := body["aps"].(map[string]any)
		if aps["sound"] != "default" || aps["thread-id"] != "claudio" || aps["badge"] != nil {
			t.Fatalf("%s: aps %+v", c.event, aps)
		}
		if body["task_id"] != float64(15) || body["project_id"] != float64(7) || body["event"] != c.event {
			t.Fatalf("%s: payload %+v", c.event, body)
		}
	}
	if n := BuildTaskNotification(task, "bogus", "", "com.grillermo.claudio"); n != nil {
		t.Fatalf("unknown event should build nothing, got %+v", n)
	}
}

func TestBuildTaskNotificationDefaults(t *testing.T) {
	task := model.Task{ID: 3, App: "vvterm", Kind: model.TaskKindDeploy, Title: "Deploy"}
	cases := map[string][2]string{
		model.TaskEventNeedsReview: {"Deploy", "The session stopped without completing."},
		model.TaskEventMergeFailed: {"Deploy", "The branch could not be merged."},
		model.TaskEventProjectDone: {"Deploy", "Deployed."},
	}
	for event, want := range cases {
		body, alert := taskPayload(t, BuildTaskNotification(task, event, "", "topic"))
		if alert["title"] != want[0] || alert["body"] != want[1] {
			t.Fatalf("%s: alert %+v", event, alert)
		}
		if _, ok := body["project_id"]; ok {
			t.Fatalf("%s: project_id should be absent without a project: %+v", event, body)
		}
	}
}

func TestBuildTaskNotificationFitsAPNsLimit(t *testing.T) {
	task := model.Task{ID: 1, App: "claudio", Title: strings.Repeat("t", 500), Summary: strings.Repeat("é", 5000)}
	n := BuildTaskNotification(task, model.TaskEventProjectDone, "", "topic")
	if size := len(n.Payload.([]byte)); size > 4096 {
		t.Fatalf("payload is %d bytes, over 4096", size)
	}
	_, alert := taskPayload(t, n)
	title, body := alert["title"].(string), alert["body"].(string)
	if len(title) > maxTaskTitle || len(body) > maxTaskBody {
		t.Fatalf("title %d bytes, body %d bytes", len(title), len(body))
	}
	if !utf8.ValidString(body) || !strings.HasSuffix(body, "…") {
		t.Fatalf("body should be cut on a rune boundary and end in …: %q", body[len(body)-10:])
	}
}

func TestServiceNotifyTaskTitlesProjectDoneWithProject(t *testing.T) {
	st := newTestStore(t)
	_ = st.RegisterDevice(model.Device{Token: "prod-ok", Environment: "production", Platform: "ios"})
	p, err := st.CreateProject(model.CreateProjectRequest{App: "claudio", Title: "Task pushes"})
	if err != nil {
		t.Fatal(err)
	}
	fake := &fakeSender{}
	svc := &Service{Store: st, Sender: fake, Topic: "com.grillermo.claudio"}
	missing := int64(999)
	svc.NotifyTask(context.Background(), model.Task{ID: 4, App: "claudio", ProjectID: &p.ID, Kind: model.TaskKindDeploy,
		Title: "Deploy", Summary: "New: task pushes."}, model.TaskEventProjectDone)
	svc.NotifyTask(context.Background(), model.Task{ID: 5, App: "claudio", ProjectID: &missing, Kind: model.TaskKindDeploy,
		Title: "Deploy other"}, model.TaskEventProjectDone)
	svc.NotifyTask(context.Background(), model.Task{ID: 6, App: "claudio", Title: "Nothing"}, "bogus")

	if len(fake.sent) != 2 {
		t.Fatalf("want 2 pushes, got %d", len(fake.sent))
	}
	if p := fake.sent[0]; p.env != "production" || p.n.DeviceToken != "prod-ok" {
		t.Fatalf("unexpected push %+v", p)
	}
	_, first := taskPayload(t, fake.sent[0].n)
	_, second := taskPayload(t, fake.sent[1].n)
	if first["title"] != "Task pushes" || first["body"] != "New: task pushes." {
		t.Fatalf("project title expected: %+v", first)
	}
	if second["title"] != "Deploy other" {
		t.Fatalf("unknown project should fall back to the task title: %+v", second)
	}
}
```

- [ ] **Step 3: Run them to see them fail**

Run: `go test ./internal/push/`
Expected: FAIL to build, with `undefined: BuildTaskNotification`, `undefined: maxTaskTitle` and `svc.NotifyTask undefined`.

- [ ] **Step 4: Implement**

In `internal/push/apns.go`, add `"strings"` and `"unicode/utf8"` after `"net/http"` in the imports. Then insert this right before `func (s *Service) sendAll(`:

```go
// Task pushes keep under APNs's 4 KB payload limit, whatever a task's title or summary holds.
const (
	maxTaskTitle = 200
	maxTaskBody  = 1500
)

// NotifyTask sends one alert about a task to every device. event is a model.TaskEvent*;
// a project_done push is titled with the task's project when it has one.
func (s *Service) NotifyTask(ctx context.Context, task model.Task, event string) {
	if s == nil || s.Sender == nil || s.Store == nil {
		return
	}
	projectTitle := ""
	if event == model.TaskEventProjectDone && task.ProjectID != nil {
		p, err := s.Store.GetProject(*task.ProjectID)
		if err != nil {
			log.Printf("apns task #%d: project %d: %v", task.ID, *task.ProjectID, err)
		} else {
			projectTitle = p.Title
		}
	}
	n := BuildTaskNotification(task, event, projectTitle, s.Topic)
	if n == nil {
		return
	}
	devices, err := s.Store.ListDevices()
	if err != nil {
		log.Printf("apns list devices: %v", err)
		return
	}
	s.sendAll(ctx, devices, n)
}

// BuildTaskNotification builds the alert for a task event, or nil for an unknown event.
// Besides "aps" the payload has task_id, event and, when the task has a project, project_id:
// the app opens the project for project_done and the task otherwise.
func BuildTaskNotification(task model.Task, event, projectTitle, topic string) *apns2.Notification {
	var title, subtitle, body string
	switch event {
	case model.TaskEventNeedsReview:
		title, subtitle = task.Title, task.App+" · needs review"
		body = orDefault(task.Error, "The session stopped without completing.")
	case model.TaskEventMergeFailed:
		title, subtitle = task.Title, task.App+" · merge failed"
		body = orDefault(task.Error, "The branch could not be merged.")
	case model.TaskEventProjectDone:
		title, subtitle = orDefault(projectTitle, task.Title), task.App+" · deployed"
		body = orDefault(task.Summary, "Deployed.")
	default:
		return nil
	}
	payload := map[string]any{
		"aps": map[string]any{
			"alert": map[string]string{
				"title":    truncate(title, maxTaskTitle),
				"subtitle": subtitle,
				"body":     truncate(body, maxTaskBody),
			},
			"sound":     "default",
			"thread-id": task.App,
		},
		"task_id": task.ID,
		"event":   event,
	}
	if task.ProjectID != nil {
		payload["project_id"] = *task.ProjectID
	}
	b, _ := json.Marshal(payload)
	return &apns2.Notification{
		Topic:    topic,
		PushType: apns2.PushTypeAlert,
		Priority: apns2.PriorityHigh,
		Payload:  b,
	}
}

func orDefault(s, def string) string {
	if s = strings.TrimSpace(s); s == "" {
		return def
	}
	return s
}

// truncate cuts s to at most max bytes, on a rune boundary, ending in "…" when it cuts.
func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	cut := max - len("…")
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}
```

`sendAll` already handles an empty device list (the loop does nothing), so `NotifyTask` does not check for one.

- [ ] **Step 5: Run the tests**

Run: `gofmt -l internal && go vet ./internal/... && go test -race -count=1 ./internal/push/ ./internal/model/`
Expected: `gofmt` lists nothing; both packages `ok`.

- [ ] **Step 6: Commit**

```bash
git add internal/model/model.go internal/push/apns.go internal/push/apns_test.go
git commit -m "Build APNs alerts for task events" -m "needs_review, merge_failed and project_done, each with task_id, event and project_id for a deep link; project_done is titled with the project and carries the deploy task's summary." -m "Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---

### Task 2: Notify from the complete and merged handlers

**Files:**
- Modify: `internal/api/api.go` (the `Notifier` interface)
- Create: `internal/api/notify.go`
- Modify: `internal/api/tasks.go` (`completeTask`, `markMerged`)
- Modify: `internal/api/api_test.go` (`fakeNotifier`)
- Test: `internal/api/notify_test.go` (new)

- [ ] **Step 1: Give the test double the new method**

In `internal/api/api_test.go`, replace the `fakeNotifier` struct with:

```go
type fakeNotifier struct {
	created chan int
	badges  chan int
	tasks   chan taskNote // nil: task pushes are dropped
}

type taskNote struct {
	task  model.Task
	event string
}
```

and add this method after `NotifyBadge`:

```go
func (f *fakeNotifier) NotifyTask(_ context.Context, task model.Task, event string) {
	if f.tasks != nil {
		f.tasks <- taskNote{task, event}
	}
}
```

`TestAskAndAnswerTriggerNotifier` leaves `tasks` nil, so a task push there is dropped instead of blocking.

- [ ] **Step 2: Write the failing tests**

Create `internal/api/notify_test.go`:

```go
package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"claudio/internal/hub"
	"claudio/internal/model"
	"claudio/internal/store"
)

func TestTaskEvent(t *testing.T) {
	task := func(status, kind string) model.Task { return model.Task{Status: status, Kind: kind} }
	const (
		running    = model.TaskStatusRunning
		completing = model.TaskStatusCompleting
		review     = model.TaskStatusNeedsReview
		done       = model.TaskStatusDone
		plain      = model.TaskKindTask
		deploy     = model.TaskKindDeploy
	)
	cases := []struct {
		name          string
		before, after model.Task
		want          string
	}{
		{"session gone or idle", task(running, plain), task(review, plain), model.TaskEventNeedsReview},
		{"merge failed", task(completing, plain), task(review, plain), model.TaskEventMergeFailed},
		{"deploy merged", task(completing, deploy), task(done, deploy), model.TaskEventProjectDone},
		{"task merged", task(completing, plain), task(done, plain), ""},
		{"completed", task(running, plain), task(completing, plain), ""},
		{"completed after review", task(review, deploy), task(completing, deploy), ""},
		{"already in review", task(review, plain), task(review, plain), ""},
		{"already done", task(done, deploy), task(done, deploy), ""},
	}
	for _, c := range cases {
		if got := taskEvent(c.before, c.after); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

// startTask creates a task of the given kind and takes it to running, as the runner does.
func startTask(t *testing.T, url, kind string) model.Task {
	t.Helper()
	r := post(t, url+"/api/tasks", model.CreateTaskRequest{App: "claudio", Kind: kind, Title: kind + " work", Prompt: "do it"})
	var task model.Task
	json.NewDecoder(r.Body).Decode(&task)
	r.Body.Close()
	queued := model.TaskStatusQueued
	doReq(t, http.MethodPatch, fmt.Sprintf("%s/api/tasks/%d", url, task.ID), model.UpdateTaskRequest{Status: &queued}).Body.Close()
	c := post(t, fmt.Sprintf("%s/api/tasks/%d/claim", url, task.ID), model.ClaimRequest{RunnerMachine: "pc", TmuxSession: "s"})
	c.Body.Close()
	if c.StatusCode != 200 {
		t.Fatalf("claim: %d", c.StatusCode)
	}
	return task
}

func TestCompleteAndMergedNotifyTaskEvents(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "notify.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	n := &fakeNotifier{tasks: make(chan taskNote, 8)}
	srv := httptest.NewServer((&Server{Store: st, Hub: hub.New(), Notifier: n, MaxWait: 5 * time.Second}).Handler())
	t.Cleanup(srv.Close)
	step := func(task model.Task, endpoint string, body any) {
		t.Helper()
		r := post(t, fmt.Sprintf("%s/api/tasks/%d/%s", srv.URL, task.ID, endpoint), body)
		r.Body.Close()
		if r.StatusCode != 200 {
			t.Fatalf("%s #%d: %d", endpoint, task.ID, r.StatusCode)
		}
	}

	// A session that dies: the runner flags the running task.
	stuck := startTask(t, srv.URL, model.TaskKindTask)
	step(stuck, "merged", model.MergedRequest{OK: false, Error: "tmux session gone"})
	// A task whose merge fails, then is fixed and merges: only the failure is pushed.
	conflict := startTask(t, srv.URL, model.TaskKindTask)
	step(conflict, "complete", model.CompleteRequest{Summary: "built it"})
	step(conflict, "merged", model.MergedRequest{OK: false, Error: "conflict"})
	step(conflict, "complete", model.CompleteRequest{Summary: "fixed it"})
	step(conflict, "merged", model.MergedRequest{OK: true})
	// The deploy task merges: its project is live.
	deploy := startTask(t, srv.URL, model.TaskKindDeploy)
	step(deploy, "complete", model.CompleteRequest{Summary: "New: task pushes. Try: break a merge."})
	step(deploy, "merged", model.MergedRequest{OK: true})

	got := map[string]taskNote{}
	for len(got) < 3 {
		select {
		case note := <-n.tasks:
			if _, dup := got[note.event]; dup {
				t.Fatalf("%s pushed twice", note.event)
			}
			got[note.event] = note
		case <-time.After(time.Second):
			t.Fatalf("want 3 task pushes, got %+v", got)
		}
	}
	if note := got[model.TaskEventNeedsReview]; note.task.ID != stuck.ID || note.task.Error != "tmux session gone" {
		t.Fatalf("needs_review: %+v", note)
	}
	if note := got[model.TaskEventMergeFailed]; note.task.ID != conflict.ID || note.task.Error != "conflict" {
		t.Fatalf("merge_failed: %+v", note)
	}
	if note := got[model.TaskEventProjectDone]; note.task.ID != deploy.ID || note.task.Summary != "New: task pushes. Try: break a merge." {
		t.Fatalf("project_done: %+v", note)
	}
	select {
	case note := <-n.tasks:
		t.Fatalf("unexpected push %+v", note)
	case <-time.After(100 * time.Millisecond):
	}
}
```

- [ ] **Step 3: Run them to see them fail**

Run: `go test ./internal/api/ -run 'TestTaskEvent|TestCompleteAndMergedNotifyTaskEvents'`
Expected: FAIL to build with `undefined: taskEvent`.

- [ ] **Step 4: Extend the interface**

In `internal/api/api.go`, the interface becomes:

```go
// Notifier sends push notifications asynchronously after state changes.
type Notifier interface {
	NotifyCreated(ctx context.Context, created []model.Question, openCount int)
	NotifyBadge(ctx context.Context, openCount int)
	// NotifyTask reports a task event (model.TaskEvent*): a task that needs review, a merge
	// that failed, or a merged deploy task, which means its project is live.
	NotifyTask(ctx context.Context, task model.Task, event string)
}
```

- [ ] **Step 5: Add the rule**

Create `internal/api/notify.go`:

```go
package api

import (
	"context"
	"time"

	"claudio/internal/model"
)

// taskEvent names the push a task's change from before to after calls for, or "" for none.
// Only the merge outcome is news: completing a task is followed within seconds by its merge.
func taskEvent(before, after model.Task) string {
	if before.Status == after.Status {
		return ""
	}
	switch after.Status {
	case model.TaskStatusNeedsReview:
		if before.Status == model.TaskStatusCompleting {
			return model.TaskEventMergeFailed
		}
		return model.TaskEventNeedsReview
	case model.TaskStatusDone:
		if after.Kind == model.TaskKindDeploy {
			return model.TaskEventProjectDone
		}
	}
	return ""
}

// notifyTask sends the push for a task's change, if it calls for one, without holding up the
// response, as ask does for new questions.
func (s *Server) notifyTask(before, after model.Task) {
	event := taskEvent(before, after)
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

- [ ] **Step 6: Call it from both handlers**

In `internal/api/tasks.go`, `completeTask` and `markMerged` read the task first and notify after publishing:

```diff
@@ -209,7 +209,11 @@ func (s *Server) completeTask(w http.ResponseWriter, r *http.Request) {
 			return
 		}
 	}
-	task, err := s.Store.CompleteTask(id, req.Summary)
+	before, err := s.Store.GetTask(id)
+	var task model.Task
+	if err == nil {
+		task, err = s.Store.CompleteTask(id, req.Summary)
+	}
 	switch {
 	case errors.Is(err, store.ErrNotFound):
 		writeErr(w, 404, err.Error())
@@ -217,6 +221,7 @@ func (s *Server) completeTask(w http.ResponseWriter, r *http.Request) {
 		writeErr(w, 500, err.Error())
 	default:
 		s.Hub.Publish(model.Event{Type: "task.updated", Task: &task})
+		s.notifyTask(before, task)
 		writeJSON(w, 200, task)
 	}
 }
@@ -231,7 +236,11 @@ func (s *Server) markMerged(w http.ResponseWriter, r *http.Request) {
 	if !readJSON(w, r, &req) {
 		return
 	}
-	task, err := s.Store.MarkMerged(id, req)
+	before, err := s.Store.GetTask(id)
+	var task model.Task
+	if err == nil {
+		task, err = s.Store.MarkMerged(id, req)
+	}
 	switch {
 	case errors.Is(err, store.ErrNotFound):
 		writeErr(w, 404, err.Error())
@@ -239,6 +248,7 @@ func (s *Server) markMerged(w http.ResponseWriter, r *http.Request) {
 		writeErr(w, 500, err.Error())
 	default:
 		s.Hub.Publish(model.Event{Type: "task.updated", Task: &task})
+		s.notifyTask(before, task)
 		writeJSON(w, 200, task)
 	}
 }
```

A missing task still answers 404: `GetTask` returns `store.ErrNotFound`, which the existing `switch` handles.

- [ ] **Step 7: Run everything**

Run: `gofmt -l internal cmd && go vet ./... && go test -race -count=1 ./...`
Expected: `gofmt` lists nothing and every package is `ok` (`cmd/claudio-server` builds, proving `*push.Service` satisfies `api.Notifier`). `TestTaskLifecycleClaimCompleteMerged` still passes: it uses `newServer`, which has no notifier.

- [ ] **Step 8: Commit**

```bash
git add internal/api/api.go internal/api/notify.go internal/api/notify_test.go internal/api/tasks.go internal/api/api_test.go
git commit -m "Push task events from the complete and merged handlers" -m "A running task flagged needs_review, a failed merge, and a merged deploy task (its project is live) each send one push; ordinary completions and merges stay quiet." -m "Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---

### Task 3: Task and project deep links in ClaudioCore

**Files:**
- Modify: `ios/Sources/ClaudioCore/PushPayload.swift`
- Test: `ios/Tests/ClaudioCoreTests/PushPayloadTests.swift`

Swift runs on the PC through swiftly, which is not on `PATH` in a non-login shell; every `swift` command below sources it first.

- [ ] **Step 1: Write the failing tests**

In `ios/Tests/ClaudioCoreTests/PushPayloadTests.swift`, add these two tests inside `PushPayloadTests`, after `encodesDeviceRegistration` (before the suite's closing brace):

```swift
@Test func parsesTaskPushFields() {
        let info: [AnyHashable: Any] = ["task_id": 15, "project_id": NSNumber(value: 7), "event": "merge_failed"]
        #expect(PushPayload.taskID(from: info) == 15)
        #expect(PushPayload.projectID(from: info) == 7)
        #expect(PushPayload.taskEvent(from: info) == .mergeFailed)
        #expect(PushPayload.taskEvent(from: ["event": "bogus"]) == nil)
        #expect(PushPayload.taskEvent(from: [:]) == nil)
    }

    @Test func targetsQuestionTaskOrProject() {
        #expect(PushPayload.target(from: ["question_id": 42]) == .question(42))
        #expect(PushPayload.target(from: ["task_id": 15, "project_id": 7, "event": "needs_review"]) == .task(15))
        #expect(PushPayload.target(from: ["task_id": 15, "project_id": 7, "event": "merge_failed"]) == .task(15))
        #expect(PushPayload.target(from: ["task_id": 15, "project_id": 7, "event": "project_done"]) == .project(7))
        #expect(PushPayload.target(from: ["task_id": 15, "event": "project_done"]) == .task(15))
        #expect(PushPayload.target(from: ["aps": ["badge": 3]]) == nil)
    }
```

- [ ] **Step 2: Run them to see them fail**

Run: `bash -c 'source ~/.local/share/swiftly/env.sh && cd ios && CLAUDIO_CORE_ONLY=1 swift test --filter PushPayloadTests'`
Expected: FAIL to build: `type 'PushPayload' has no member 'taskID'` (and `target`, `projectID`, `taskEvent`).

- [ ] **Step 3: Implement**

Replace `ios/Sources/ClaudioCore/PushPayload.swift` with this. `DeviceRegistration`, `hexToken` and `questionID` keep their behavior; `questionID`'s number parsing moves into the private `int64(_:)` that the new readers share.

```swift
import Foundation

/// Body of POST /api/devices on claudio-server.
public struct DeviceRegistration: Codable, Hashable, Sendable {
    public var token: String
    public var environment: String // "sandbox" or "production"
    public var platform: String    // "ios" or "macos"

    public init(token: String, environment: String, platform: String) {
        self.token = token
        self.environment = environment
        self.platform = platform
    }
}

/// What a task push reports: its "event" key, set by claudio-server's NotifyTask.
public enum TaskPushEvent: String, Sendable {
    case needsReview = "needs_review" // a running task stopped without completing
    case mergeFailed = "merge_failed" // a completed task could not be merged
    case projectDone = "project_done" // a deploy task was merged: the project is live
}

/// Where tapping a push should take the app.
public enum PushTarget: Hashable, Sendable {
    case question(Int64)
    case task(Int64)
    case project(Int64)
}

/// Pure-Foundation helpers for APNs tokens and notification payloads.
public enum PushPayload {
    public static func hexToken(from data: Data) -> String {
        data.map { String(format: "%02x", $0) }.joined()
    }

    public static func questionID(from userInfo: [AnyHashable: Any]) -> Int64? {
        int64(userInfo["question_id"])
    }

    public static func taskID(from userInfo: [AnyHashable: Any]) -> Int64? {
        int64(userInfo["task_id"])
    }

    public static func projectID(from userInfo: [AnyHashable: Any]) -> Int64? {
        int64(userInfo["project_id"])
    }

    public static func taskEvent(from userInfo: [AnyHashable: Any]) -> TaskPushEvent? {
        (userInfo["event"] as? String).flatMap(TaskPushEvent.init(rawValue:))
    }

    /// A question push opens its card; project_done opens the project when the task has one;
    /// any other task push opens the task.
    public static func target(from userInfo: [AnyHashable: Any]) -> PushTarget? {
        if let id = questionID(from: userInfo) {
            return .question(id)
        }
        if taskEvent(from: userInfo) == .projectDone, let id = projectID(from: userInfo) {
            return .project(id)
        }
        return taskID(from: userInfo).map(PushTarget.task)
    }

    private static func int64(_ value: Any?) -> Int64? {
        switch value {
        case let id as Int64: return id
        case let id as Int: return Int64(id)
        case let num as NSNumber: return num.int64Value
        case let str as String: return Int64(str)
        default: return nil
        }
    }
}
```

- [ ] **Step 4: Run the tests**

Run: `bash -c 'source ~/.local/share/swiftly/env.sh && cd ios && CLAUDIO_CORE_ONLY=1 swift test'`
Expected: every test passes, including `parsesTaskPushFields`, `targetsQuestionTaskOrProject` and the unchanged `parsesQuestionIDFromIntAndInt64AndNSNumber`.

- [ ] **Step 5: Commit**

```bash
git add ios/Sources/ClaudioCore/PushPayload.swift ios/Tests/ClaudioCoreTests/PushPayloadTests.swift
git commit -m "Read task and project deep links from pushes" -m "PushPayload.target(from:) says whether a tap opens a question, a task or a project; no view uses it yet." -m "Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---

### Task 4: Verify and update the roadmap

**Files:**
- Modify: `docs/ROADMAP.md`

- [ ] **Step 1: Run every check**

Run: `gofmt -l internal cmd && go vet ./... && go test -race -count=1 ./...`
Expected: `gofmt` lists nothing and every package is `ok`.

Run: `bash -c 'source ~/.local/share/swiftly/env.sh && cd ios && CLAUDIO_CORE_ONLY=1 swift test'`
Expected: all tests pass.

- [ ] **Step 2: Check off plan 7 in the roadmap**

In `docs/ROADMAP.md`, add this line after the last checked `Plan` line of Phase M8:

```markdown
- [x] **Plan 7, task notifications:** `docs/superpowers/plans/2026-12-21-m8-task-notifications.md`. APNs pushes for `needs_review`, `merge_failed` and `project_done` (a merged deploy task, with its summary), carrying `task_id`, `event` and `project_id`. `ClaudioCore` reads them with `PushPayload.target(from:)`; the app acts on it in plan 8. ntfy stays with the deploy task.
```

- [ ] **Step 3: Commit**

```bash
git add docs/ROADMAP.md
git commit -m "Record task notifications in the roadmap" -m "Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

- [ ] **Step 4: Hand off**

`git status --short` prints nothing. Do not merge, push or deploy. Call `complete_task` with the three events, the payload keys, and anything that differs from this plan.
