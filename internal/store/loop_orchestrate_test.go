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

// placeIn is a placement in a new project called title.
func placeIn(title string) *model.Placement {
	return &model.Placement{Mode: model.PlacementIndependent, NewProjectTitle: title, Reason: "new work"}
}

// applyPass applies a pass and fails the test when it is refused.
func applyPass(t *testing.T, s *Store, req model.SuggestionsRequest) model.SuggestionsResult {
	t.Helper()
	res, err := s.ApplySuggestions("claudio", req)
	if err != nil {
		t.Fatal(err)
	}
	return res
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

func TestAPlacedDraftKeepsItsLoopRun(t *testing.T) {
	s, _ := newStore(t)
	_, task := startLoopRun(t, s, "App updates")
	run := *task.LoopRunID
	draft := addTask(t, s, model.CreateTaskRequest{SourceTaskID: task.ID})
	job, err := s.NextOrchestrateJob()
	if err != nil || job == nil {
		t.Fatalf("no job: %v", err)
	}
	startJob(t, s, job.ID)
	res := applyPass(t, s, model.SuggestionsRequest{JobID: job.ID, ReplaceTaskID: &draft.ID, NewTasks: []model.SuggestedTask{
		{ClientID: "a", Title: "A", Prompt: "do a", Placement: placeIn("Widgets")},
		{ClientID: "b", Title: "B", Prompt: "do b", Placement: placeIn("Widgets")},
	}})
	if len(res.Tasks) < 2 {
		t.Fatalf("tasks: %+v", res.Tasks)
	}
	tasks, err := s.ListTasks("", "")
	if err != nil {
		t.Fatal(err)
	}
	deploys := 0
	for _, got := range tasks {
		if got.ProjectID == nil || got.App != "claudio" {
			continue
		}
		wantLoop(t, s, got.ID, run, model.LoopPartFollowUp)
		if got.Kind == model.TaskKindDeploy {
			deploys++
		}
	}
	if deploys != 1 {
		t.Errorf("%d deploy tasks, want the one the server adds", deploys)
	}
}

func TestADocumentPassGivesItsOwnTasksTheDocumentsLoopRun(t *testing.T) {
	s, _ := newStore(t)
	_, one := startLoopRun(t, s, "App updates")
	_, two := startLoopRun(t, s, "Sentry checks")
	draft := addTask(t, s, model.CreateTaskRequest{SourceTaskID: two.ID})
	job, err := s.QueueOrchestrate("claudio", model.OrchestrateRequest{DocumentPath: "docs/a.md", SourceTaskID: one.ID})
	if err != nil {
		t.Fatal(err)
	}
	startJob(t, s, job.ID)
	res := applyPass(t, s, model.SuggestionsRequest{JobID: job.ID, ReplaceTaskID: &draft.ID, NewTasks: []model.SuggestedTask{
		{ClientID: "doc", Title: "From the document", Prompt: "p", Placement: placeIn("Document work")},
		{ClientID: "draft", Title: "From the draft", Prompt: "p", FromDraft: true, Placement: placeIn("Draft work")},
	}})
	wantLoop(t, s, res.Tasks[0].ID, *one.LoopRunID, model.LoopPartFollowUp)
	wantLoop(t, s, res.Tasks[1].ID, *two.LoopRunID, model.LoopPartFollowUp)
}

func TestARevisionsNewTasksJoinTheLoopRunOfItsInformation(t *testing.T) {
	f := newRevisionFixture(t)
	_, task := startLoopRun(t, f.s, "App updates")
	if _, err := f.s.db.Exec(`UPDATE tasks SET loop_run_id=?, loop_part=? WHERE id=?`, *task.LoopRunID, model.LoopPartFollowUp, f.info.ID); err != nil {
		t.Fatal(err)
	}
	f.decide(t, f.propose(t), model.ReviewDecisionApproved, "")
	var id int64
	if err := f.s.db.QueryRow(`SELECT id FROM tasks WHERE title='Pair the TV'`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	wantLoop(t, f.s, id, *task.LoopRunID, model.LoopPartFollowUp)
	wantLoop(t, f.s, f.build.ID, 0, "") // an edited task stays what it was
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

// coverWith makes task id the update task that the loop run of runTask covers subject with.
func coverWith(t *testing.T, s *Store, lp model.Loop, runTask model.Task, id int64) {
	t.Helper()
	if _, err := s.db.Exec(`INSERT INTO loop_tasks(loop_id, loop_run_id, task_id, subject, fingerprint, created_at) VALUES(?,?,?,'x','y',1)`,
		lp.ID, *runTask.LoopRunID, id); err != nil {
		t.Fatal(err)
	}
}

// coveringTask returns the task that covers the one loop subject.
func coveringTask(t *testing.T, s *Store) int64 {
	t.Helper()
	var id int64
	if err := s.db.QueryRow(`SELECT task_id FROM loop_tasks`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestARevisionsReplacementOfALoopTaskKeepsItsLoopRunInAMixedProject(t *testing.T) {
	f := newRevisionFixture(t)
	lp, task := startLoopRun(t, f.s, "App updates")
	if _, err := f.s.db.Exec(`UPDATE tasks SET loop_run_id=?, loop_part=? WHERE id=?`, *task.LoopRunID, model.LoopPartCreated, f.check.ID); err != nil {
		t.Fatal(err)
	}
	coverWith(t, f.s, lp, task, f.check.ID)
	f.decide(t, f.propose(t), model.ReviewDecisionApproved, "")
	id := coveringTask(t, f.s)
	if got := f.task(t, id); got.Title != "Pair the TV" {
		t.Fatalf("covered by %q", got.Title)
	}
	wantLoop(t, f.s, id, *task.LoopRunID, model.LoopPartFollowUp)
	if err := f.s.backfillLoopRuns(); err != nil { // a restart
		t.Fatal(err)
	}
	wantLoop(t, f.s, id, *task.LoopRunID, model.LoopPartFollowUp)
}

func TestADocumentPassMovesALoopSubjectToTheDraftsReplacement(t *testing.T) {
	s, _ := newStore(t)
	lp, one := startLoopRun(t, s, "App updates")
	draft := addTask(t, s, model.CreateTaskRequest{SourceTaskID: one.ID})
	coverWith(t, s, lp, one, draft.ID)
	job, err := s.QueueOrchestrate("claudio", model.OrchestrateRequest{DocumentPath: "docs/a.md"})
	if err != nil {
		t.Fatal(err)
	}
	startJob(t, s, job.ID)
	res := applyPass(t, s, model.SuggestionsRequest{JobID: job.ID, ReplaceTaskID: &draft.ID, NewTasks: []model.SuggestedTask{
		{ClientID: "draft", Title: "From the draft", Prompt: "p", FromDraft: true, Placement: placeIn("Draft work")},
		{ClientID: "doc", Title: "From the document", Prompt: "p", Placement: placeIn("Document work")},
	}})
	if got := coveringTask(t, s); got != res.Tasks[0].ID {
		t.Errorf("covered by task %d, want the draft's replacement %d", got, res.Tasks[0].ID)
	}
	wantLoop(t, s, res.Tasks[1].ID, 0, "")
}

func TestFeedbackOnARevisionOfAWholeProjectKeepsTheLoopRun(t *testing.T) {
	f := newRevisionFixture(t)
	_, task := startLoopRun(t, f.s, "App updates")
	if _, err := f.s.db.Exec(`UPDATE tasks SET loop_run_id=?, loop_part=? WHERE project_id=?`,
		*task.LoopRunID, model.LoopPartFollowUp, f.proj.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.db.Exec(`UPDATE orchestrate_jobs SET status='done'`); err != nil {
		t.Fatal(err)
	}
	job, _, err := f.s.QueueProjectFeedback(f.proj.ID, model.ProjectFeedbackRequest{Text: "pyatv works"})
	if err != nil {
		t.Fatal(err)
	}
	startJob(t, f.s, job.ID)
	f.job = job
	rev := f.revision()
	rev.InfoTaskID = 0
	res, err := f.apply(rev)
	if err != nil || res.Review == nil {
		t.Fatalf("no review: %+v, %v", res, err)
	}
	r, err := f.s.GetReview(res.Review.ID)
	if err != nil {
		t.Fatal(err)
	}
	f.decide(t, r, model.ReviewDecisionChangesRequested, "Keep the check")
	var id int64
	if err := f.s.db.QueryRow(`SELECT MAX(id) FROM orchestrate_jobs`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if id == job.ID {
		t.Fatal("no feedback job")
	}
	if got := jobLoop(t, f.s, id); got != *task.LoopRunID {
		t.Errorf("feedback job: loop run %d, want %d", got, *task.LoopRunID)
	}
}

func TestAnAlreadyQueuedJobKeepsItsLoopRun(t *testing.T) {
	s, _ := newStore(t)
	_, one := startLoopRun(t, s, "App updates")
	_, two := startLoopRun(t, s, "Sentry checks")
	for _, req := range []model.OrchestrateRequest{{Summary: "Plan it"}, {DocumentPath: "docs/a.md"}} {
		req.SourceTaskID = one.ID
		first, err := s.QueueOrchestrate("claudio", req)
		if err != nil {
			t.Fatal(err)
		}
		req.SourceTaskID = two.ID
		again, err := s.QueueOrchestrate("claudio", req)
		if err != nil || again.ID != first.ID {
			t.Fatalf("%+v: job %d, want %d, %v", req, again.ID, first.ID, err)
		}
		if got := jobLoop(t, s, first.ID); got != *one.LoopRunID {
			t.Errorf("%+v: loop run %d, want %d", req, got, *one.LoopRunID)
		}
	}
}
