package store

import (
	"testing"

	"claudio/internal/model"
)

// jobLoop returns the loop run a job is stored with, 0 for none.
func jobLoop(t *testing.T, s *Store, id int64) int64 {
	t.Helper()
	job, err := s.GetOrchestrateJob(id)
	if err != nil {
		t.Fatal(err)
	}
	if job.LoopRunID == nil {
		return 0
	}
	return *job.LoopRunID
}

func TestOnlyPlaces(t *testing.T) {
	for _, c := range []struct {
		job  model.OrchestrateJob
		want bool
	}{
		{model.OrchestrateJob{}, true},
		{model.OrchestrateJob{Summary: model.PlaceTasksSummary}, true},
		{model.OrchestrateJob{Summary: "Plan the search"}, false},
		{model.OrchestrateJob{DocumentPath: "docs/a.md"}, false},
		{model.OrchestrateJob{ProjectID: 3}, false},
	} {
		if got := c.job.OnlyPlaces(); got != c.want {
			t.Errorf("%+v: %v, want %v", c.job, got, c.want)
		}
	}
}

func TestAJobKeepsTheLoopRunOfWhatQueuedIt(t *testing.T) {
	s, _ := newStore(t)
	_, task := startLoopRun(t, s, "App updates")
	run := *task.LoopRunID

	asked, err := s.QueueOrchestrate("claudio", model.OrchestrateRequest{Summary: "Plan it", SourceTaskID: task.ID})
	if err != nil || jobLoop(t, s, asked.ID) != run {
		t.Fatalf("asked by a loop task: %+v, %v", asked, err)
	}
	plain, err := s.QueueOrchestrate("claudio", model.OrchestrateRequest{Summary: "Plan that", SourceTaskID: 9999})
	if err != nil || jobLoop(t, s, plain.ID) != 0 {
		t.Fatalf("unknown source: %+v, %v", plain, err)
	}

	// An approved document: its publisher.
	r, publisher := reviewWithTask(t, s, model.TaskStatusDone)
	if _, err := s.db.Exec(`UPDATE tasks SET loop_run_id=?, loop_part=? WHERE id=?`, run, model.LoopPartCreated, publisher.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DecideReview(r.ID, decide(model.ReviewDecisionApproved, ""), nil); err != nil {
		t.Fatal(err)
	}
	var jobID int64
	if err := s.db.QueryRow(`SELECT id FROM orchestrate_jobs WHERE review_id=?`, r.ID).Scan(&jobID); err != nil {
		t.Fatal(err)
	}
	if got := jobLoop(t, s, jobID); got != run {
		t.Errorf("document job: loop run %d, want %d", got, run)
	}
}

func TestProjectFeedbackBelongsToALoopRunOnlyWhenTheWholeProjectDoes(t *testing.T) {
	s, _ := newStore(t)
	_, task := startLoopRun(t, s, "App updates")
	run := *task.LoopRunID
	proj := newProject(t, s, "claudio", "Updates")
	feedback := func() int64 {
		t.Helper()
		job, _, err := s.QueueProjectFeedback(proj.ID, model.ProjectFeedbackRequest{Text: "Split it"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.db.Exec(`UPDATE orchestrate_jobs SET status='done' WHERE id=?`, job.ID); err != nil {
			t.Fatal(err)
		}
		return jobLoop(t, s, job.ID)
	}
	in := func(source int64) model.Task {
		t.Helper()
		got, err := s.insertTask(model.CreateTaskRequest{App: "claudio", ProjectID: &proj.ID, Title: "T", Prompt: "p", SourceTaskID: source}, false)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	in(task.ID)
	in(task.ID)
	if got := feedback(); got != run {
		t.Errorf("all from the run: %d, want %d", got, run)
	}
	mine := in(0)
	if got := feedback(); got != 0 {
		t.Errorf("one task of the user's: %d, want none", got)
	}
	setStatus(t, s, mine.ID, model.TaskStatusCancelled)
	if got := feedback(); got != run {
		t.Errorf("that task cancelled: %d, want %d", got, run)
	}
}

func TestFeedbackOnARevisionKeepsTheLoopRun(t *testing.T) {
	f := newRevisionFixture(t)
	_, task := startLoopRun(t, f.s, "App updates")
	if _, err := f.s.db.Exec(`UPDATE tasks SET loop_run_id=?, loop_part=? WHERE id=?`, *task.LoopRunID, model.LoopPartFollowUp, f.info.ID); err != nil {
		t.Fatal(err)
	}
	f.decide(t, f.propose(t), model.ReviewDecisionChangesRequested, "Keep the check")
	var id int64
	if err := f.s.db.QueryRow(`SELECT MAX(id) FROM orchestrate_jobs`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if got := jobLoop(t, f.s, id); got != *task.LoopRunID {
		t.Errorf("feedback job: loop run %d, want %d", got, *task.LoopRunID)
	}
}
