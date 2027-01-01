package store

import (
	"testing"
	"time"

	"claudio/internal/model"
)

// approveEditedSpec approves a spec with an edit and returns the job that writes it.
func approveEditedSpec(t *testing.T, s *Store, path string) (model.Review, model.OrchestrateJob) {
	t.Helper()
	r := reviewWithEdit(t, s, path)
	if _, err := s.DecideReview(r.ID, decide(model.ReviewDecisionApproved, ""), nil); err != nil {
		t.Fatal(err)
	}
	job, err := s.OrchestrateJobForReview(r.ID)
	if err != nil {
		t.Fatal(err)
	}
	return r, job
}

const specPath = "docs/superpowers/specs/a-design.md"

func finish(t *testing.T, s *Store, id int64, errText string) {
	t.Helper()
	if _, err := s.FinishOrchestrateJob(id, errText); err != nil {
		t.Fatal(err)
	}
}

func TestRequestByPathRetriesTheFailedJobWithEdits(t *testing.T) {
	for _, path := range []string{specPath, planA, "docs/notes.md"} {
		s, _ := newStore(t)
		if path == planA { // the job only writes the file
			addPlanTask(t, s, "claudio", model.TaskKindExecute, planA, model.TaskStatusDone)
		}
		_, job := approveEditedSpec(t, s, path)
		finish(t, s, job.ID, "uncommitted changes")
		got, err := s.QueueOrchestrate("claudio", model.OrchestrateRequest{DocumentPath: path})
		if err != nil || got.ID != job.ID || got.Status != model.OrchestrateQueued || got.Error != "" {
			t.Errorf("%s: got %+v, %v; want job %d queued again", path, got, err, job.ID)
		}
	}
}

// The approval note names the file from the repo root; the job of a document published from a
// subfolder stores its path from that folder.
func TestRequestByRepoPathRetriesTheJobOfASubfolderDocument(t *testing.T) {
	s, _ := newStore(t)
	req := reviewReq("notes.md", editedDoc)
	req.Cwd = "/home/u/c/claudio/bot"
	r := mustCreate(t, s, req)
	editLine(t, s, r.ID, "b1", 3, "Old words.", "New words.")
	if _, err := s.DecideReview(r.ID, decide(model.ReviewDecisionApproved, ""), nil); err != nil {
		t.Fatal(err)
	}
	job, err := s.OrchestrateJobForReview(r.ID)
	if err != nil {
		t.Fatal(err)
	}
	finish(t, s, job.ID, "boom")
	got, err := s.QueueOrchestrate("claudio", model.OrchestrateRequest{DocumentPath: "bot/notes.md"})
	if err != nil || got.ID != job.ID || got.Status != model.OrchestrateQueued {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestRequestByPathAfterALaterApprovalLeavesTheOldFailure(t *testing.T) {
	s, _ := newStore(t)
	_, old := approveEditedSpec(t, s, specPath)
	finish(t, s, old.ID, "boom")
	later := approve(t, s, specPath, "# Newer text", "")
	job, err := s.OrchestrateJobForReview(later.ID)
	if err != nil {
		t.Fatal(err)
	}
	finish(t, s, job.ID, "")
	got, err := s.QueueOrchestrate("claudio", model.OrchestrateRequest{DocumentPath: specPath})
	if err != nil || got.ID != job.ID {
		t.Fatalf("got %+v, %v; want job %d", got, err, job.ID)
	}
}

func nextID(t *testing.T, next func() (*model.Task, error)) int64 {
	t.Helper()
	task, err := next()
	if err != nil {
		t.Fatal(err)
	}
	if task == nil {
		return 0
	}
	return task.ID
}

func TestLinkedTaskWaitsUntilTheEditsAreWritten(t *testing.T) {
	for _, release := range []string{"done", "review deleted", "annotations deleted"} {
		s, _ := newStore(t)
		linked := readyTask(t, s, "claudio", "")
		req := reviewReq(specPath, editedDoc)
		req.TaskID = &linked.ID
		r := mustCreate(t, s, req)
		editLine(t, s, r.ID, "b1", 3, "Old words.", "New words.")
		if _, err := s.DecideReview(r.ID, decide(model.ReviewDecisionApproved, ""), nil); err != nil {
			t.Fatal(err)
		}
		job, err := s.OrchestrateJobForReview(r.ID)
		if err != nil {
			t.Fatal(err)
		}
		other := readyTask(t, s, "claudio", "")
		if got := nextID(t, s.NextReadyTask); got != other.ID {
			t.Fatalf("%s: handed out %d, want the unrelated %d", release, got, other.ID)
		}
		if _, err := s.db.Exec(`UPDATE tasks SET forced=1 WHERE id=?`, linked.ID); err != nil {
			t.Fatal(err)
		}
		if got := nextID(t, s.NextForcedTask); got != 0 {
			t.Fatalf("%s: forced %d handed out", release, got)
		}
		for _, errText := range []string{"", "boom"} { // running, then failed
			if _, err := s.ClaimOrchestrateJob("r", time.Minute); err != nil {
				t.Fatal(err)
			}
			if errText != "" {
				finish(t, s, job.ID, errText)
			}
			if got := nextID(t, s.NextForcedTask); got != 0 {
				t.Fatalf("%s: %d handed out before the job is done", release, got)
			}
		}
		switch release {
		case "done":
			if _, err := s.RetryOrchestrateJob(job.ID); err != nil {
				t.Fatal(err)
			}
			finish(t, s, job.ID, "")
		case "review deleted":
			if err := s.DeleteReview(r.ID); err != nil {
				t.Fatal(err)
			}
		default:
			if _, err := s.db.Exec(`DELETE FROM review_annotations WHERE review_id=?`, r.ID); err != nil {
				t.Fatal(err)
			}
		}
		if got := nextID(t, s.NextForcedTask); got != linked.ID {
			t.Errorf("%s: handed out %d, want %d", release, got, linked.ID)
		}
	}
}

func TestTasksOfAPlanWaitForThePassThatOnlyWrites(t *testing.T) {
	s, _ := newStore(t)
	held := readyTask(t, s, "claudio", planA)
	other := readyTask(t, s, "claudio", planB)
	elsewhere := readyTask(t, s, "demo", planA)
	// Published from a subfolder, so the job's path is not the tasks' plan_path.
	req := reviewReq(planA, editedDoc)
	req.Cwd = "/home/u/c/claudio/bot"
	r := mustCreate(t, s, req)
	editLine(t, s, r.ID, "b1", 3, "Old words.", "New words.")
	if _, err := s.DecideReview(r.ID, decide(model.ReviewDecisionApproved, ""), nil); err != nil {
		t.Fatal(err)
	}
	job, err := s.OrchestrateJobForReview(r.ID)
	if err != nil || job.DocumentKind != model.DocumentKindEdits {
		t.Fatalf("job: %+v, %v", job, err)
	}
	for _, want := range []int64{other.ID, elsewhere.ID} {
		if got := nextID(t, s.NextReadyTask); got != want {
			t.Fatalf("handed out %d, want %d", got, want)
		}
		if _, err := s.db.Exec(`UPDATE tasks SET status='done' WHERE id=?`, want); err != nil {
			t.Fatal(err)
		}
	}
	if got := nextID(t, s.NextReadyTask); got != 0 {
		t.Fatalf("handed out %d before the edits are written", got)
	}
	finish(t, s, job.ID, "")
	if got := nextID(t, s.NextReadyTask); got != held.ID {
		t.Fatalf("handed out %d, want %d", got, held.ID)
	}
}

// readyTask adds a task that is ready to run; with a plan it is the one that executes it.
func readyTask(t *testing.T, s *Store, app, plan string) model.Task {
	t.Helper()
	req := model.CreateTaskRequest{App: app, Title: "work", Prompt: "work"}
	if plan != "" {
		req.Kind, req.PlanPath = model.TaskKindExecute, plan
	}
	task, err := s.CreateTask(req)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE tasks SET status='queued' WHERE id=?`, task.ID); err != nil {
		t.Fatal(err)
	}
	return task
}
