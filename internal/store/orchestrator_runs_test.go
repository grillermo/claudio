package store

import (
	"errors"
	"testing"
	"time"

	"claudio/internal/model"
)

// passRun is what the runner posts for a pass that claude answered.
func passRun(ref string, start time.Time) model.TaskRun {
	r := claudeRun(ref, start, opusUsage(), sonnetUsage())
	r.Source = model.RunSourceClaudeResult
	return r
}

func TestUpsertOrchestratorRuns(t *testing.T) {
	s, now := newStore(t)
	_, task := startLoopRun(t, s, "App updates")
	job, err := s.QueueOrchestrate("claudio", model.OrchestrateRequest{Summary: "Plan it", SourceTaskID: task.ID})
	if err != nil {
		t.Fatal(err)
	}
	later := passRun("s2", now.Add(time.Hour))
	later.Usage = nil
	later.InputTokens = 7
	runs, err := s.UpsertOrchestratorRuns(job.ID, []model.TaskRun{later, passRun("s1", *now)})
	if err != nil || len(runs) != 2 {
		t.Fatalf("upsert: %+v, %v", runs, err)
	}
	first := runs[0]
	if first.JobID != job.ID || first.App != "claudio" || first.LoopRunID == nil || *first.LoopRunID != *task.LoopRunID ||
		first.SourceRef != "s1" || first.Attempt != 1 || runs[1].Attempt != 2 || first.InputTokens != 15 || first.OutputTokens != 150 ||
		len(first.Usage) != 2 || *first.Usage[0].CostUSD != 1.5 || *first.CostUSD != 2.0 || !first.Complete || !first.StartedAt.Equal(*now) {
		t.Errorf("first run: %+v", first)
	}
	if runs[1].InputTokens != 7 || len(runs[1].Usage) != 0 {
		t.Errorf("a run without usage rows keeps its totals: %+v", runs[1])
	}

	// A pass that failed is counted like any other, and a repeat replaces its numbers.
	startJob(t, s, job.ID)
	if _, err := s.FinishOrchestrateJob(job.ID, "agent failed"); err != nil {
		t.Fatal(err)
	}
	again := passRun("s1", *now)
	again.Usage = again.Usage[:1]
	runs, err = s.UpsertOrchestratorRuns(job.ID, []model.TaskRun{again})
	if err != nil || len(runs) != 2 || runs[0].InputTokens != 10 || len(runs[0].Usage) != 1 {
		t.Fatalf("second upsert: %+v, %v", runs, err)
	}
	if list, err := s.ListTaskRuns(task.ID); err != nil || len(list) != 0 {
		t.Errorf("a pass is no task's run: %+v, %v", list, err)
	}
}

func TestUpsertOrchestratorRunsRefuses(t *testing.T) {
	s, now := newStore(t)
	job, err := s.QueueOrchestrate("claudio", model.OrchestrateRequest{Summary: "Plan it"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpsertOrchestratorRuns(9999, []model.TaskRun{passRun("s1", *now)}); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown job: %v", err)
	}
	bad := passRun("s2", *now)
	bad.Source = "guess"
	if _, err := s.UpsertOrchestratorRuns(job.ID, []model.TaskRun{passRun("s1", *now), bad}); !errors.Is(err, ErrInvalidRun) {
		t.Errorf("bad source: %v", err)
	}
	if runs, err := s.ListOrchestratorRuns(job.ID); err != nil || len(runs) != 0 {
		t.Errorf("a refused request stores nothing: %+v, %v", runs, err)
	}
	// A task's run cannot claim to be a pass.
	task := addTask(t, s, model.CreateTaskRequest{})
	if _, err := s.UpsertTaskRuns(task.ID, []model.TaskRun{passRun("s1", *now)}); !errors.Is(err, ErrInvalidRun) {
		t.Errorf("task run with a pass source: %v", err)
	}
}

func TestWhichLoopRunAPassBelongsTo(t *testing.T) {
	s, now := newStore(t)
	_, one := startLoopRun(t, s, "App updates")
	_, two := startLoopRun(t, s, "Sentry checks")
	draft := addTask(t, s, model.CreateTaskRequest{SourceTaskID: two.ID})
	mine := addTask(t, s, model.CreateTaskRequest{})
	id := func(task model.Task) *int64 { return task.LoopRunID }
	for name, c := range map[string]struct {
		job  model.OrchestrateJob
		want int64
	}{
		"places a loop draft":               {model.OrchestrateJob{Summary: model.PlaceTasksSummary, PlaceTaskID: draft.ID}, *id(two)},
		"places the user's draft":           {model.OrchestrateJob{PlaceTaskID: mine.ID}, 0},
		"a loop task asked, places another": {model.OrchestrateJob{LoopRunID: id(one), PlaceTaskID: mine.ID}, 0},
		"a loop task asked, no draft":       {model.OrchestrateJob{LoopRunID: id(one)}, *id(one)},
		"a loop's document and a draft":     {model.OrchestrateJob{DocumentPath: "a.md", LoopRunID: id(one), PlaceTaskID: draft.ID}, *id(one)},
		"the user's document and a draft":   {model.OrchestrateJob{DocumentPath: "a.md", PlaceTaskID: draft.ID}, *id(two)},
	} {
		if got, err := s.passLoopRun(c.job); err != nil || got != c.want {
			t.Errorf("%s: %d, %v; want %d", name, got, err, c.want)
		}
	}

	// A job that runs again for another draft keeps the first session where it was.
	job, err := s.QueueOrchestrate("claudio", model.OrchestrateRequest{})
	if err != nil {
		t.Fatal(err)
	}
	place := func(taskID int64) {
		t.Helper()
		if _, err := s.db.Exec(`UPDATE orchestrate_jobs SET place_task_id=? WHERE id=?`, taskID, job.ID); err != nil {
			t.Fatal(err)
		}
	}
	place(draft.ID)
	if _, err := s.UpsertOrchestratorRuns(job.ID, []model.TaskRun{passRun("s1", *now)}); err != nil {
		t.Fatal(err)
	}
	place(mine.ID)
	runs, err := s.UpsertOrchestratorRuns(job.ID, []model.TaskRun{passRun("s1", *now), passRun("s2", now.Add(time.Hour))})
	if err != nil || len(runs) != 2 || runs[0].LoopRunID == nil || *runs[0].LoopRunID != *id(two) || runs[1].LoopRunID != nil {
		t.Fatalf("runs: %+v, %v", runs, err)
	}
}
