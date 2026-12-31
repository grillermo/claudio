package store

import (
	"errors"
	"testing"

	"claudio/internal/model"
)

func claimAs(t *testing.T, s *Store, id int64, session, agent, mdl string) model.Task {
	t.Helper()
	task, err := s.ClaimTask(id, model.ClaimRequest{RunnerMachine: "pc", TmuxSession: session, Agent: agent, Model: mdl})
	if err != nil {
		t.Fatal(err)
	}
	return task
}

func requeue(t *testing.T, s *Store, id int64) {
	t.Helper()
	if _, err := s.db.Exec(`UPDATE tasks SET status=? WHERE id=?`, model.TaskStatusQueued, id); err != nil {
		t.Fatal(err)
	}
}

func TestReportTaskModelStoresTheObservedModelApartFromTheRequested(t *testing.T) {
	s, _ := newStore(t)
	task := queuedTask(t, s, "claudio")
	claimed := claimAs(t, s, task.ID, "claude-1", "claude", "opusplan")
	if claimed.Agent != "claude" || claimed.ModelRequested != "opusplan" || claimed.ModelObserved != "" {
		t.Fatalf("claimed = %q %q %q", claimed.Agent, claimed.ModelRequested, claimed.ModelObserved)
	}

	got, changed, err := s.ReportTaskModel(task.ID, "claude-1", "claude-opus-5-5", "")
	if err != nil || !changed || got.ModelObserved != "claude-opus-5-5" || got.ModelRequested != "opusplan" {
		t.Fatalf("first report = %+v, %v, %v", got, changed, err)
	}
	if _, changed, err = s.ReportTaskModel(task.ID, "claude-1", "claude-opus-5-5", ""); err != nil || changed {
		t.Fatalf("same report: changed %v, %v", changed, err)
	}
	got, changed, err = s.ReportTaskModel(task.ID, "claude-1", "claude-sonnet-5-5", "")
	if err != nil || !changed || got.ModelObserved != "claude-sonnet-5-5" {
		t.Fatalf("switch = %+v, %v, %v", got, changed, err)
	}

	// The runs' model_requested still comes from what the runner passed.
	runs, err := s.UpsertTaskRuns(task.ID, []model.TaskRun{claudeRun("sess-1", t0, opusUsage())})
	if err != nil || runs[0].ModelRequested != "opusplan" {
		t.Fatalf("model_requested = %+v, %v", runs, err)
	}
}

func TestReportTaskModelRefusesATaskThatIsNotRunningThatSession(t *testing.T) {
	s, _ := newStore(t)
	task := queuedTask(t, s, "claudio")
	if _, _, err := s.ReportTaskModel(task.ID, "", "m", ""); !errors.Is(err, ErrConflict) {
		t.Fatalf("queued: %v, want ErrConflict", err)
	}
	claimAs(t, s, task.ID, "claude-2", "claude", "")
	if _, _, err := s.ReportTaskModel(task.ID, "claude-1", "m", ""); !errors.Is(err, ErrConflict) {
		t.Fatalf("another attempt's session: %v, want ErrConflict", err)
	}
	if _, _, err := s.ReportTaskModel(999, "claude-1", "m", ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("no task: %v, want ErrNotFound", err)
	}
	if got, _ := s.GetTask(task.ID); got.ModelObserved != "" {
		t.Fatalf("a refused report was stored: %q", got.ModelObserved)
	}
}

func TestANewClaimClearsTheObservedModel(t *testing.T) {
	s, _ := newStore(t)
	task := queuedTask(t, s, "claudio")
	claimAs(t, s, task.ID, "claude-1", "claude", "opus")
	if _, _, err := s.ReportTaskModel(task.ID, "claude-1", "claude-opus-5-5", "ana@example.com"); err != nil {
		t.Fatal(err)
	}
	requeue(t, s, task.ID)
	// This attempt runs on agy's default model: nothing of the first one may show.
	got := claimAs(t, s, task.ID, "agy-1", "agy", "")
	if got.Agent != "agy" || got.ModelRequested != "" || got.ModelObserved != "" || got.Account != "" {
		t.Fatalf("reclaimed = %q %q %q %q", got.Agent, got.ModelRequested, got.ModelObserved, got.Account)
	}
}

func TestReportTaskModelStoresTheAccount(t *testing.T) {
	s, _ := newStore(t)
	task := queuedTask(t, s, "claudio")
	claimAs(t, s, task.ID, "claude-1", "claude", "")
	for _, c := range []struct {
		name, account, want string
		changed             bool
	}{
		{"first", "ana@example.com", "ana@example.com", true},
		{"same", "ana@example.com", "ana@example.com", false},
		{"unknown, or an older runner", "", "ana@example.com", false},
		{"account switch on the same model", "bob@example.com", "bob@example.com", true},
	} {
		got, changed, err := s.ReportTaskModel(task.ID, "claude-1", "claude-opus-5-5", c.account)
		if err != nil || changed != c.changed || got.Account != c.want {
			t.Fatalf("%s: account %q, changed %v, %v", c.name, got.Account, changed, err)
		}
	}

	// A finished task keeps it.
	if _, err := s.CompleteTask(task.ID, "did it"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE tasks SET status=? WHERE id=?`, model.TaskStatusDone, task.ID); err != nil {
		t.Fatal(err)
	}
	if got, err := s.GetTask(task.ID); err != nil || got.Account != "bob@example.com" {
		t.Fatalf("done task's account = %q, %v", got.Account, err)
	}
}
