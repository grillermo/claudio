package runner

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"claudio/internal/model"
	"claudio/internal/store"
)

// runningTask creates a task on machine "pc" that is running in the given tmux session.
func runningTask(t *testing.T, st *store.Store, session string) model.Task {
	t.Helper()
	task, err := st.CreateTask(model.CreateTaskRequest{App: "demo", Title: session, Prompt: "p"})
	if err != nil {
		t.Fatal(err)
	}
	q := model.TaskStatusQueued
	if _, err := st.UpdateTask(task.ID, model.UpdateTaskRequest{Status: &q}); err != nil {
		t.Fatal(err)
	}
	task, err = st.ClaimTask(task.ID, model.ClaimRequest{RunnerMachine: "pc", TmuxSession: session})
	if err != nil {
		t.Fatal(err)
	}
	return task
}

// fakeActivityTmux answers list-windows with the given lines per session, and exits 1 for others.
func fakeActivityTmux(t *testing.T, sessions map[string]string) string {
	t.Helper()
	var b strings.Builder
	b.WriteString("#!/bin/sh\n[ \"$1\" = list-windows ] || exit 2\ncase \"$3\" in\n")
	for name, lines := range sessions {
		fmt.Fprintf(&b, "'=%s') echo '%s' ;;\n", name, lines)
	}
	b.WriteString("*) echo \"can't find session: $3\" >&2; exit 1 ;;\nesac\n")
	path := filepath.Join(t.TempDir(), "tmux")
	if err := os.WriteFile(path, []byte(b.String()), 0755); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestReapFlagsGoneAndIdleSessions(t *testing.T) {
	st, ts := newTestAPI(t)
	busy := runningTask(t, st, "claude-busy")
	idle := runningTask(t, st, "claude-idle")
	gone := runningTask(t, st, "claude-gone")
	asking := runningTask(t, st, "claude-asking")
	if _, _, err := st.Ask(model.AskRequest{
		Session:   model.Session{ID: "s1", Machine: "pc", Cwd: "/home/u/c/demo"},
		TaskID:    &asking.ID,
		Questions: []model.QuestionInput{{Question: "A or B?", Header: "Pick", Options: []model.Option{{Label: "A"}, {Label: "B"}}}},
	}); err != nil {
		t.Fatal(err)
	}

	now, old := time.Now().Unix(), time.Now().Add(-2*time.Hour).Unix()
	r := &Runner{
		Client:      NewClient(ts.URL, ts.Client()),
		Machine:     "pc",
		IdleTimeout: time.Hour,
		TmuxBin: fakeActivityTmux(t, map[string]string{
			// Detached: session_activity is stuck at the start; one of two windows had output just now.
			"claude-busy":   fmt.Sprintf("%d %d\n%d %d", old, old, old, now),
			"claude-idle":   fmt.Sprintf("%d %d", old, old),
			"claude-asking": fmt.Sprintf("%d %d", old, old),
		}),
		active: map[int64]string{busy.ID: "claude-busy", idle.ID: "claude-idle", gone.ID: "claude-gone", asking.ID: "claude-asking"},
	}
	if err := r.Reap(context.Background()); err != nil {
		t.Fatalf("Reap: %v", err)
	}

	for _, tc := range []struct {
		task              model.Task
		status, errSubstr string
	}{
		{busy, model.TaskStatusRunning, ""},
		{asking, model.TaskStatusRunning, ""},
		{idle, model.TaskStatusNeedsReview, "idle for 2h0m0s"},
		{gone, model.TaskStatusNeedsReview, "ended without calling complete_task"},
	} {
		got, _ := st.GetTask(tc.task.ID)
		if got.Status != tc.status || !strings.Contains(got.Error, tc.errSubstr) {
			t.Errorf("%s: want %s %q, got %s %q", tc.task.Title, tc.status, tc.errSubstr, got.Status, got.Error)
		}
	}
	if r.ActiveSlots() != 2 {
		t.Fatalf("want the idle and gone slots freed (2 left), got %d", r.ActiveSlots())
	}
}

// Quota that runs out during an explainer leaves agy idle; the reaper names it in the error,
// unless the pane only echoes a task that asks about that error.
func TestReapNamesTheQuotaErrorOfAnIdleAgyExplainer(t *testing.T) {
	const quoted = "Individual quota reached. Please upgrade your subscription. Resets in 28h32m35s."
	for _, c := range []struct {
		name, prompt string
		named        bool
	}{
		{"a real error", "p", true},
		{"the prompt's echo", "Explain: " + quoted, false},
	} {
		t.Run(c.name, func(t *testing.T) { testReapIdleAgyExplainer(t, c.prompt, quoted, c.named) })
	}
}

func testReapIdleAgyExplainer(t *testing.T, prompt, pane string, named bool) {
	st, ts := newTestAPI(t)
	task, err := st.CreateTask(model.CreateTaskRequest{App: "demo", Prompt: prompt, Kind: model.TaskKindExplainer})
	if err != nil {
		t.Fatal(err)
	}
	queued := model.TaskStatusQueued
	if _, err := st.UpdateTask(task.ID, model.UpdateTaskRequest{Status: &queued}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.ClaimTask(task.ID, model.ClaimRequest{RunnerMachine: "pc", TmuxSession: "agy-task-7"}); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-2 * time.Hour).Unix()
	r := &Runner{
		Client:      NewClient(ts.URL, ts.Client()),
		Machine:     "pc",
		IdleTimeout: time.Hour,
		TmuxBin: writeScript(t, filepath.Join(t.TempDir(), "tmux"), fmt.Sprintf(`case "$1" in
list-windows) echo '%d %d' ;;
capture-pane) echo '%s' ;;
*) exit 2 ;;
esac
`, old, old, pane)),
	}
	if err := r.Reap(context.Background()); err != nil {
		t.Fatalf("Reap: %v", err)
	}
	got, err := st.GetTask(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != model.TaskStatusNeedsReview || strings.Contains(got.Error, "out of quota: Individual quota reached.") != named {
		t.Errorf("task = %s %q, want needs_review, quota message named = %v", got.Status, got.Error, named)
	}
}

func TestReapIdleTimeoutZeroOnlyFlagsGoneSessions(t *testing.T) {
	st, ts := newTestAPI(t)
	idle := runningTask(t, st, "claude-idle")
	gone := runningTask(t, st, "claude-gone")
	r := &Runner{
		Client:  NewClient(ts.URL, ts.Client()),
		Machine: "pc",
		TmuxBin: fakeActivityTmux(t, map[string]string{"claude-idle": "1000 1000"}),
	}
	if err := r.Reap(context.Background()); err != nil {
		t.Fatalf("Reap: %v", err)
	}
	if got, _ := st.GetTask(idle.ID); got.Status != model.TaskStatusRunning {
		t.Fatalf("idle check is off, want running, got %s", got.Status)
	}
	if got, _ := st.GetTask(gone.ID); got.Status != model.TaskStatusNeedsReview {
		t.Fatalf("want needs_review, got %s", got.Status)
	}
}

func TestReapFlagsNothingWhenTmuxCannotBeAsked(t *testing.T) {
	st, ts := newTestAPI(t)
	task := runningTask(t, st, "claude-work")
	r := &Runner{
		Client:      NewClient(ts.URL, ts.Client()),
		Machine:     "pc",
		IdleTimeout: time.Hour,
		TmuxBin:     filepath.Join(t.TempDir(), "missing-tmux"),
	}
	if err := r.Reap(context.Background()); err == nil {
		t.Fatal("want an error when tmux cannot run")
	}
	if got, _ := st.GetTask(task.ID); got.Status != model.TaskStatusRunning {
		t.Fatalf("want running, got %s", got.Status)
	}
}

func TestReapGoesOnPastATaskWhoseTmuxQueryFails(t *testing.T) {
	st, ts := newTestAPI(t)
	broken := runningTask(t, st, "claude-broken") // created first, so listed before gone
	gone := runningTask(t, st, "claude-gone")
	tmux := fakeActivityTmux(t, map[string]string{"claude-broken": "not-a-time"})
	r := &Runner{
		Client:      NewClient(ts.URL, ts.Client()),
		Machine:     "pc",
		IdleTimeout: time.Hour,
		TmuxBin:     tmux,
		active:      map[int64]string{broken.ID: "claude-broken", gone.ID: "claude-gone"},
	}
	err := r.Reap(context.Background())
	if err == nil || !strings.Contains(err.Error(), "claude-broken") {
		t.Fatalf("want the broken task's tmux error after the pass, got %v", err)
	}
	if got, _ := st.GetTask(broken.ID); got.Status != model.TaskStatusRunning {
		t.Fatalf("tmux could not be asked about the broken task: want running, got %s", got.Status)
	}
	if got, _ := st.GetTask(gone.ID); got.Status != model.TaskStatusNeedsReview {
		t.Fatalf("want the gone task after the broken one flagged needs_review, got %s", got.Status)
	}
	if r.ActiveSlots() != 1 {
		t.Fatalf("want only the gone slot freed (1 left), got %d", r.ActiveSlots())
	}
}

func TestReapLeavesATaskThatJustCompleted(t *testing.T) {
	st, ts := newTestAPI(t)
	task := runningTask(t, st, "claude-work")
	// The fake tmux completes the task over HTTP, then reports the session gone: complete_task
	// landing between the reaper's list and its flag.
	fakeTmux := filepath.Join(t.TempDir(), "tmux")
	script := fmt.Sprintf("#!/bin/sh\ncurl -sf -X POST -d '{}' '%s/api/tasks/%d/complete' >/dev/null || exit 2\nexit 1\n", ts.URL, task.ID)
	os.WriteFile(fakeTmux, []byte(script), 0755)
	r := &Runner{Client: NewClient(ts.URL, ts.Client()), Machine: "pc", TmuxBin: fakeTmux}
	if err := r.Reap(context.Background()); err != nil {
		t.Fatalf("Reap: %v", err)
	}
	if got, _ := st.GetTask(task.ID); got.Status != model.TaskStatusCompleting {
		t.Fatalf("want completing, got %s", got.Status)
	}
}

func TestRunStartsTheReaper(t *testing.T) {
	st, ts := newTestAPI(t)
	task := runningTask(t, st, "claude-work")
	// Alive for Reconcile (has-session), gone for the reaper (list-windows).
	fakeTmux := filepath.Join(t.TempDir(), "tmux")
	os.WriteFile(fakeTmux, []byte("#!/bin/sh\n[ \"$1\" = has-session ]\n"), 0755)
	r := &Runner{
		Client:       NewClient(ts.URL, ts.Client()),
		Machine:      "pc",
		TmuxBin:      fakeTmux,
		PollTimeoutS: 1,
		ReapInterval: 20 * time.Millisecond,
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { r.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if got, _ := st.GetTask(task.ID); got.Status == model.TaskStatusNeedsReview {
			return
		}
	}
	t.Fatal("the reaper never flagged the gone session")
}

func TestStepKillsSessionOfDeletedTask(t *testing.T) {
	st, ts := newTestAPI(t)
	task := runningTask(t, st, "claude-doomed")
	other := runningTask(t, st, "claude-other")
	if _, err := st.DeleteTask(task.ID); err != nil {
		t.Fatal(err)
	}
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
		active:       map[int64]string{task.ID: "claude-doomed", other.ID: "claude-other"},
	}
	if err := r.Step(context.Background()); err != nil {
		t.Fatalf("Step: %v", err)
	}
	got, _ := os.ReadFile(log)
	if strings.TrimSpace(string(got)) != "kill-session -t =claude-doomed" {
		t.Fatalf("want only the deleted task's session killed, tmux got %q", got)
	}
	if r.ActiveSlots() != 1 {
		t.Fatalf("want the deleted task's slot freed, got %d active", r.ActiveSlots())
	}
	// Taken once: another runner on another machine, or the next poll, finds nothing to kill.
	if k, err := st.NextSessionKill("pc"); err != nil || k != nil {
		t.Fatalf("want the kill consumed, got %+v, %v", k, err)
	}
}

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
		t.Fatalf("want one list (no re-read before flagging) and one session_lost, got %d and %d: %+v", lists, lost, srv.requests())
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
