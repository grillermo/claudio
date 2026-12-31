package store

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"claudio/internal/model"
)

// queuedTask creates a task that is queued and ready to be claimed.
func queuedTask(t *testing.T, s *Store, app string) model.Task {
	t.Helper()
	task, err := s.CreateTask(model.CreateTaskRequest{App: app, Prompt: "go"})
	if err != nil {
		t.Fatal(err)
	}
	queued := model.TaskStatusQueued
	if task, err = s.UpdateTask(task.ID, model.UpdateTaskRequest{Status: &queued}); err != nil {
		t.Fatal(err)
	}
	return task
}

func TestClaimStoresAgentModelEffort(t *testing.T) {
	s, _ := newStore(t)
	task := queuedTask(t, s, "claudio")
	if _, err := s.ClaimTask(task.ID, model.ClaimRequest{RunnerMachine: "pc", WorktreePath: "/w", Branch: "b",
		TmuxSession: "claude-task-1-x", Agent: "claude", Model: "opus", Effort: "medium"}); err != nil {
		t.Fatal(err)
	}
	agent, mdl, effort, err := s.taskLaunch(task.ID)
	if err != nil || agent != "claude" || mdl != "opus" || effort != "medium" {
		t.Fatalf("taskLaunch = %q %q %q, %v", agent, mdl, effort, err)
	}
}

func TestClaimWithoutAgentLeavesColumnsEmpty(t *testing.T) {
	s, _ := newStore(t)
	task := queuedTask(t, s, "claudio")
	if _, err := s.ClaimTask(task.ID, model.ClaimRequest{RunnerMachine: "pc", TmuxSession: "s"}); err != nil {
		t.Fatal(err)
	}
	agent, mdl, effort, err := s.taskLaunch(task.ID)
	if err != nil || agent != "" || mdl != "" || effort != "" {
		t.Fatalf("taskLaunch = %q %q %q, %v; an old runner sends none", agent, mdl, effort, err)
	}
}

func TestTaskColumnsMigrationIsIdempotent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "m.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	// Make it look like a database from before this change.
	for _, c := range []string{"agent", "model", "effort", "model_observed", "account"} {
		if _, err := s.db.Exec(`ALTER TABLE tasks DROP COLUMN ` + c); err != nil {
			t.Fatal(err)
		}
	}
	s.Close()
	for i := 0; i < 2; i++ { // the first open adds them, the second must not fail
		s, err = Open(path)
		if err != nil {
			t.Fatalf("open #%d: %v", i+1, err)
		}
		cols, err := s.columns("tasks")
		if err != nil || !cols["agent"] || !cols["model"] || !cols["effort"] || !cols["model_observed"] || !cols["account"] {
			t.Fatalf("open #%d: columns %v, %v", i+1, cols, err)
		}
		s.Close()
	}
}

func f64(v float64) *float64 { return &v }

// claudeRun is a finished Claude run; usage rows decide its token totals.
func claudeRun(ref string, start time.Time, usage ...model.TaskRunUsage) model.TaskRun {
	return model.TaskRun{Agent: model.AgentClaude, Source: model.RunSourceClaudeCostState, SourceRef: ref,
		Model: "claude-opus-5-5", Effort: "medium", APICalls: 5, PeakContextTokens: 80000, ContextWindow: 1000000,
		CostUSD: f64(2.0), CostSource: model.CostSourceClaudeCode,
		StartedAt: start, EndedAt: start.Add(10 * time.Minute), Complete: true, Usage: usage}
}

func opusUsage() model.TaskRunUsage {
	return model.TaskRunUsage{Model: "claude-opus-5-5", InputTokens: 10, OutputTokens: 100,
		CacheReadTokens: 1000, CacheWriteTokens: 50, APICalls: 5, PeakContextTokens: 80000, CostUSD: f64(1.5)}
}

func sonnetUsage() model.TaskRunUsage {
	return model.TaskRunUsage{Model: "claude-sonnet-5-5", InputTokens: 5, OutputTokens: 50,
		CacheReadTokens: 500, PeakContextTokens: 30000, CostUSD: f64(0.5)}
}

// setStatusAt forces a task's status and completion time, skipping the lifecycle.
func setStatusAt(t *testing.T, s *Store, id int64, status string, completed time.Time) {
	t.Helper()
	if _, err := s.db.Exec(`UPDATE tasks SET status=?, completed_at=? WHERE id=?`, status, completed.UnixMilli(), id); err != nil {
		t.Fatal(err)
	}
}

var t0 = time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)

func TestUpsertTaskRunsStoresRunAndSumsUsage(t *testing.T) {
	s, _ := newStore(t)
	task := queuedTask(t, s, "claudio")
	if _, err := s.ClaimTask(task.ID, model.ClaimRequest{RunnerMachine: "pc", TmuxSession: "s", Agent: "claude", Model: "opus", Effort: "high"}); err != nil {
		t.Fatal(err)
	}
	run := claudeRun("sess-1", t0, opusUsage(), sonnetUsage())
	run.InputTokens = 999 // the server overwrites token totals with the usage sums
	got, err := s.UpsertTaskRuns(task.ID, []model.TaskRun{run})
	if err != nil || len(got) != 1 {
		t.Fatalf("upsert: %v, %d runs", err, len(got))
	}
	r := got[0]
	if r.TaskID != task.ID || r.Attempt != 1 || r.InputTokens != 15 || r.OutputTokens != 150 ||
		r.CacheReadTokens != 1500 || r.CacheWriteTokens != 50 {
		t.Fatalf("run totals: %+v", r)
	}
	if r.ModelRequested != "opus" || r.EffortRequested != "high" {
		t.Fatalf("requested not filled from the task: %q %q", r.ModelRequested, r.EffortRequested)
	}
	if len(r.Usage) != 2 || r.Usage[0].Model != "claude-opus-5-5" || *r.Usage[1].CostUSD != 0.5 {
		t.Fatalf("usage: %+v", r.Usage)
	}
	if r.CostUSD == nil || *r.CostUSD != 2.0 || !r.Complete || !r.StartedAt.Equal(t0) || r.CollectedAt.IsZero() {
		t.Fatalf("scalars: %+v", r)
	}
}

func TestUpsertTaskRunsIsIdempotentAndReplacesUsage(t *testing.T) {
	s, _ := newStore(t)
	task := queuedTask(t, s, "claudio")
	if _, err := s.UpsertTaskRuns(task.ID, []model.TaskRun{claudeRun("sess-1", t0, opusUsage(), sonnetUsage())}); err != nil {
		t.Fatal(err)
	}
	again := claudeRun("sess-1", t0, opusUsage()) // the sonnet row is gone now
	again.Complete = false
	got, err := s.UpsertTaskRuns(task.ID, []model.TaskRun{again})
	if err != nil || len(got) != 1 {
		t.Fatalf("second upsert: %v, %d runs", err, len(got))
	}
	if len(got[0].Usage) != 1 || got[0].CacheReadTokens != 1000 || got[0].Complete {
		t.Fatalf("not replaced: %+v", got[0])
	}
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM task_run_usage`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("task_run_usage rows = %d, %v; want 1", n, err)
	}
}

func TestUpsertTaskRunsNumbersAttemptsByStart(t *testing.T) {
	s, _ := newStore(t)
	task := queuedTask(t, s, "claudio")
	late := claudeRun("late", t0.Add(time.Hour), opusUsage())
	if _, err := s.UpsertTaskRuns(task.ID, []model.TaskRun{late}); err != nil {
		t.Fatal(err)
	}
	got, err := s.UpsertTaskRuns(task.ID, []model.TaskRun{claudeRun("early", t0, opusUsage())})
	if err != nil || len(got) != 2 {
		t.Fatalf("upsert: %v, %d runs", err, len(got))
	}
	if got[0].SourceRef != "early" || got[0].Attempt != 1 || got[1].SourceRef != "late" || got[1].Attempt != 2 {
		t.Fatalf("attempts: %+v", got)
	}
}

func TestUpsertTaskRunsValidates(t *testing.T) {
	s, _ := newStore(t)
	task := queuedTask(t, s, "claudio")
	bad := map[string]func(*model.TaskRun){
		"agent":      func(r *model.TaskRun) { r.Agent = "gpt" },
		"source":     func(r *model.TaskRun) { r.Source = "none" },
		"source_ref": func(r *model.TaskRun) { r.SourceRef = " " },
		"times":      func(r *model.TaskRun) { r.EndedAt = r.StartedAt.Add(-time.Second) },
		"negative":   func(r *model.TaskRun) { r.OutputTokens = -1 },
		"usage":      func(r *model.TaskRun) { r.Usage = []model.TaskRunUsage{{Model: ""}} },
		"duplicate model": func(r *model.TaskRun) {
			r.Usage = []model.TaskRunUsage{{Model: "claude-opus-5-5"}, {Model: "claude-opus-5-5"}}
		},
	}
	for name, mutate := range bad {
		r := claudeRun("x", t0, opusUsage())
		mutate(&r)
		if _, err := s.UpsertTaskRuns(task.ID, []model.TaskRun{r}); !errors.Is(err, ErrInvalidRun) {
			t.Errorf("%s: err = %v, want ErrInvalidRun", name, err)
		}
	}
	if _, err := s.UpsertTaskRuns(9999, []model.TaskRun{claudeRun("x", t0)}); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown task: %v, want ErrNotFound", err)
	}
}

func TestMarkRunsNone(t *testing.T) {
	s, _ := newStore(t)
	task := queuedTask(t, s, "claudio")
	if err := s.MarkRunsNone(task.ID); err != nil {
		t.Fatal(err)
	}
	if runs, err := s.ListTaskRuns(task.ID); err != nil || len(runs) != 0 {
		t.Fatalf("a none mark is never listed: %v, %v", runs, err)
	}
	var n int
	s.db.QueryRow(`SELECT COUNT(*) FROM task_runs WHERE task_id=? AND source='none' AND complete=1`, task.ID).Scan(&n)
	if n != 1 {
		t.Fatalf("none rows = %d, want 1", n)
	}
	if err := s.MarkRunsNone(task.ID); err != nil { // twice is fine
		t.Fatal(err)
	}
	// A real run replaces the mark.
	if _, err := s.UpsertTaskRuns(task.ID, []model.TaskRun{claudeRun("s", t0, opusUsage())}); err != nil {
		t.Fatal(err)
	}
	s.db.QueryRow(`SELECT COUNT(*) FROM task_runs WHERE task_id=? AND source='none'`, task.ID).Scan(&n)
	if n != 0 {
		t.Fatalf("none rows after a real run = %d, want 0", n)
	}
	// And a none posted afterwards changes nothing.
	if err := s.MarkRunsNone(task.ID); err != nil {
		t.Fatal(err)
	}
	s.db.QueryRow(`SELECT COUNT(*) FROM task_runs WHERE task_id=?`, task.ID).Scan(&n)
	if n != 1 {
		t.Fatalf("rows = %d, want only the real run", n)
	}
	if err := s.MarkRunsNone(9999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown task: %v", err)
	}
}

func TestListTaskRunsUnknownTask(t *testing.T) {
	s, _ := newStore(t)
	if _, err := s.ListTaskRuns(42); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
	task := queuedTask(t, s, "claudio")
	runs, err := s.ListTaskRuns(task.ID)
	if err != nil || runs == nil || len(runs) != 0 {
		t.Fatalf("a task without runs lists []: %#v, %v", runs, err)
	}
}

func TestDeleteTaskRemovesItsRuns(t *testing.T) {
	s, _ := newStore(t)
	task := queuedTask(t, s, "claudio")
	if _, err := s.UpsertTaskRuns(task.ID, []model.TaskRun{claudeRun("s", t0, opusUsage())}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DeleteTask(task.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	var runs, usage int
	s.db.QueryRow(`SELECT COUNT(*) FROM task_runs`).Scan(&runs)
	s.db.QueryRow(`SELECT COUNT(*) FROM task_run_usage`).Scan(&usage)
	if runs != 0 || usage != 0 {
		t.Fatalf("left behind: %d runs, %d usage rows", runs, usage)
	}
}

// claimedOn queues a task, claims it for machine and forces its status.
func claimedOn(t *testing.T, s *Store, machine, status string) model.Task {
	t.Helper()
	task := queuedTask(t, s, "claudio")
	if _, err := s.ClaimTask(task.ID, model.ClaimRequest{RunnerMachine: machine, TmuxSession: "s", Agent: "claude"}); err != nil {
		t.Fatal(err)
	}
	setStatusAt(t, s, task.ID, status, t0)
	return task
}

func pendingIDs(t *testing.T, s *Store, machine string, limit int) []int64 {
	t.Helper()
	ts, err := s.PendingStatsTasks(machine, limit)
	if err != nil {
		t.Fatal(err)
	}
	ids := []int64{}
	for _, tk := range ts {
		ids = append(ids, tk.ID)
	}
	return ids
}

func TestPendingStatsTasksSelection(t *testing.T) {
	s, _ := newStore(t)
	done := claimedOn(t, s, "PC", model.TaskStatusDone)
	cancelled := claimedOn(t, s, "PC", model.TaskStatusCancelled)
	claimedOn(t, s, "PC", model.TaskStatusRunning) // not finished: never pending
	claimedOn(t, s, "mac", model.TaskStatusDone)   // another machine's
	if got := pendingIDs(t, s, "PC", 10); len(got) != 2 || got[0] != done.ID || got[1] != cancelled.ID {
		t.Fatalf("pending = %v, want done and cancelled of PC in id order", got)
	}
	if got := pendingIDs(t, s, "PC", 1); len(got) != 1 || got[0] != done.ID {
		t.Fatalf("limit 1: %v", got)
	}
	// A complete run takes the task off the list.
	if _, err := s.UpsertTaskRuns(done.ID, []model.TaskRun{claudeRun("a", t0, opusUsage())}); err != nil {
		t.Fatal(err)
	}
	// A none mark does too.
	if err := s.MarkRunsNone(cancelled.ID); err != nil {
		t.Fatal(err)
	}
	if got := pendingIDs(t, s, "PC", 10); len(got) != 0 {
		t.Fatalf("pending after collecting = %v, want none", got)
	}
}

func TestPendingStatsTasksRetriesIncompleteRunsAfterAnHour(t *testing.T) {
	s, now := newStore(t)
	task := claimedOn(t, s, "PC", model.TaskStatusDone)
	open := claudeRun("a", t0, opusUsage())
	open.Complete = false
	if _, err := s.UpsertTaskRuns(task.ID, []model.TaskRun{open}); err != nil {
		t.Fatal(err)
	}
	if got := pendingIDs(t, s, "PC", 10); len(got) != 0 {
		t.Fatalf("collected just now: %v, want none", got)
	}
	*now = now.Add(61 * time.Minute)
	if got := pendingIDs(t, s, "PC", 10); len(got) != 1 || got[0] != task.ID {
		t.Fatalf("an hour later: %v, want the task again", got)
	}
}

func TestPendingStatsTasksWaitsAnHourOnNeedsReview(t *testing.T) {
	s, now := newStore(t)
	task := claimedOn(t, s, "PC", model.TaskStatusNeedsReview)
	if _, err := s.db.Exec(`INSERT INTO task_transitions(task_id, "trigger", from_status, to_status, actor, created_at)
		VALUES(?, 'merge_failed', 'completing', 'needs_review', 'runner', ?)`, task.ID, now.UnixMilli()); err != nil {
		t.Fatal(err)
	}
	if got := pendingIDs(t, s, "PC", 10); len(got) != 0 {
		t.Fatalf("needs_review just now: %v, want none (the user may still be working in it)", got)
	}
	*now = now.Add(61 * time.Minute)
	if got := pendingIDs(t, s, "PC", 10); len(got) != 1 {
		t.Fatalf("needs_review idle > 1h: %v, want the task", got)
	}
}

func TestRunStatsByTask(t *testing.T) {
	s, _ := newStore(t)
	a := queuedTask(t, s, "claudio")
	b := queuedTask(t, s, "claudio")
	if _, err := s.UpsertTaskRuns(a.ID, []model.TaskRun{claudeRun("a", t0, opusUsage(), sonnetUsage())}); err != nil {
		t.Fatal(err)
	}
	got, err := s.runStatsByTask([]int64{a.ID, b.ID})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := got[b.ID]; ok {
		t.Fatalf("a task without runs has no entry: %+v", got)
	}
	if rs := got[a.ID]; rs.Runs != 1 || rs.TotalTokens != 15+150+1500+50 || rs.Model != "claude-opus-5-5" || rs.Agent != "claude" {
		t.Fatalf("stats of a: %+v", rs)
	}
	if empty, err := s.runStatsByTask(nil); err != nil || len(empty) != 0 {
		t.Fatalf("no ids: %v, %v", empty, err)
	}
}

func TestReclaimWithoutAgentKeepsEarlierValues(t *testing.T) {
	s, _ := newStore(t)
	task := queuedTask(t, s, "claudio")
	if _, err := s.ClaimTask(task.ID, model.ClaimRequest{RunnerMachine: "pc", TmuxSession: "s",
		Agent: "claude", Model: "opus", Effort: "medium"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE tasks SET status=? WHERE id=?`, model.TaskStatusQueued, task.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ClaimTask(task.ID, model.ClaimRequest{RunnerMachine: "pc", TmuxSession: "s2"}); err != nil {
		t.Fatal(err)
	}
	agent, mdl, effort, err := s.taskLaunch(task.ID)
	if err != nil || agent != "claude" || mdl != "opus" || effort != "medium" {
		t.Fatalf("taskLaunch = %q %q %q, %v; an empty claim must not blank them", agent, mdl, effort, err)
	}
}
