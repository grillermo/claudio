package store

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"claudio/internal/model"
)

// editLine stores an edit of a one-line block the way a save does.
func editLine(t *testing.T, s *Store, reviewID int64, block string, line int, quote, body string) {
	t.Helper()
	if _, err := s.db.Exec(`INSERT INTO review_annotations(review_id, kind, start_block, end_block, start_offset, end_offset,
		quote, line_start, line_end, body, source, created_at, updated_at) VALUES(?,?,?,?,-1,-1,?,?,?,?,?,?,?)`,
		reviewID, model.AnnotationKindEdit, block, block, quote, line, line, body, model.ReviewSourceIOS,
		s.Now().UnixMilli(), s.Now().UnixMilli()); err != nil {
		t.Fatal(err)
	}
}

const editedDoc = "# Title\n\nOld words.\n"

func reviewWithEdit(t *testing.T, s *Store, path string) model.Review {
	t.Helper()
	r := mustCreate(t, s, reviewReq(path, editedDoc))
	editLine(t, s, r.ID, "b1", 3, "Old words.", "New words.")
	return r
}

func TestEveryDecisionWorksWithOnlyAnEdit(t *testing.T) {
	for _, c := range []struct{ decision, stored, status string }{
		{model.ReviewDecisionApproved, model.ReviewDecisionApprovedWithNote, model.ReviewStatusDecided},
		{model.ReviewDecisionApprovedWithNote, model.ReviewDecisionApprovedWithNote, model.ReviewStatusDecided},
		{model.ReviewDecisionRejected, model.ReviewDecisionRejected, model.ReviewStatusDecided},
		{model.ReviewDecisionChangesRequested, model.ReviewDecisionChangesRequested, model.ReviewStatusRevising},
	} {
		s, _ := newStore(t)
		r := reviewWithEdit(t, s, "docs/a.md")
		got, err := s.DecideReview(r.ID, decide(c.decision, ""), nopRevision)
		if err != nil || got.Decision != c.stored || got.Status != c.status {
			t.Errorf("%s: %+v, %v", c.decision, got, err)
			continue
		}
		job, err := s.OrchestrateJobForReview(r.ID)
		if c.stored == model.ReviewDecisionApprovedWithNote {
			if err != nil || !job.HasEdits {
				t.Errorf("%s: job %+v, %v", c.decision, job, err)
			}
		} else if !errors.Is(err, ErrNotFound) {
			t.Errorf("%s queued %+v, %v", c.decision, job, err)
		}
	}
}

func TestJobsSayWhetherTheReviewHasEdits(t *testing.T) {
	for path, kind := range map[string]string{
		"docs/superpowers/specs/a-design.md": model.DocumentKindSpec,
		planA:                                model.DocumentKindPlan,
		"docs/notes.md":                      model.DocumentKindOther,
		"":                                   model.DocumentKindOther,
	} {
		s, _ := newStore(t)
		plain := approve(t, s, path, "# Other text", "")
		if job, err := s.OrchestrateJobForReview(plain.ID); err != nil || job.HasEdits {
			t.Errorf("%q without edits: %+v, %v", path, job, err)
		}
		r := reviewWithEdit(t, s, path)
		if _, err := s.DecideReview(r.ID, decide(model.ReviewDecisionApproved, ""), nil); err != nil {
			t.Fatal(err)
		}
		if job, err := s.OrchestrateJobForReview(r.ID); err != nil || !job.HasEdits || job.DocumentKind != kind {
			t.Errorf("%q with an edit: %+v, %v", path, job, err)
		}
	}
}

// A plan that has its tasks gets a pass that only writes the file. It takes no draft, settles
// none when it ends either way, and once done does not stand in for a later request for the plan.
// Until then such a request gets it, queued again if it failed: the file lacks the edits.
func TestEditedPlanWithTasksQueuesAPassThatOnlyWrites(t *testing.T) {
	for _, failure := range []string{"", "conflict"} {
		s, now := newStore(t)
		addPlanTask(t, s, "claudio", model.TaskKindExecute, planA, model.TaskStatusDone)
		r := reviewWithEdit(t, s, planA)
		if _, err := s.DecideReview(r.ID, decide(model.ReviewDecisionApproved, ""), nil); err != nil {
			t.Fatal(err)
		}
		draft, err := s.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "place me"})
		if err != nil {
			t.Fatal(err)
		}
		job, err := s.OrchestrateJobForReview(r.ID)
		if err != nil || job.DocumentKind != model.DocumentKindEdits || job.DocumentPath != planA || !job.HasEdits ||
			!strings.Contains(job.Summary, "approved with edits") {
			t.Fatalf("job: %+v, %v", job, err)
		}
		// Its first turn may belong to the draft's own job; finish whatever comes before it.
		*now = now.Add(time.Second)
		var claimed *model.OrchestrateJob
		for range 3 {
			if claimed, err = s.ClaimOrchestrateJob("pc", time.Hour); err != nil || claimed == nil {
				t.Fatalf("claim: %+v, %v", claimed, err)
			}
			if claimed.ID == job.ID {
				break
			}
			if err := s.requeueJob(claimed.ID); err != nil {
				t.Fatal(err)
			}
			if _, err := s.db.Exec(`UPDATE orchestrate_jobs SET turn=id+1000 WHERE id=?`, claimed.ID); err != nil {
				t.Fatal(err)
			}
		}
		if claimed.ID != job.ID || claimed.PlaceTaskID != 0 {
			t.Fatalf("claimed: %+v", claimed)
		}
		if _, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{JobID: job.ID, Error: failure}); err != nil {
			t.Fatal(err)
		}
		if got, _ := s.GetTask(draft.ID); !got.OrchestratorNeeded || got.OrchestratorError != "" {
			t.Errorf("failure %q: the draft was settled: %+v", failure, got)
		}
		done, _ := s.GetOrchestrateJob(job.ID)
		if want := map[string]string{"": model.OrchestrateDone, "conflict": model.OrchestrateFailed}[failure]; done.Status != want {
			t.Errorf("failure %q: job is %s", failure, done.Status)
		}
		for range 2 { // the second finds it queued
			asked, err := s.QueueOrchestrate("claudio", model.OrchestrateRequest{DocumentPath: planA})
			if err != nil || (asked.ID == job.ID) != (failure != "") {
				t.Fatalf("failure %q: asking for the plan returned %+v, %v", failure, asked, err)
			}
			if failure != "" && (asked.Status != model.OrchestrateQueued || !asked.HasEdits) {
				t.Errorf("not queued again: %+v", asked)
			}
		}
		if got, _ := s.GetTask(draft.ID); !got.OrchestratorNeeded || got.OrchestratorError != "" {
			t.Errorf("failure %q: the draft was settled: %+v", failure, got)
		}
	}
}

// The user removed the link to plan 2 from the index, so only plan 1 is implemented.
func TestApprovedIndexIsReadWithItsEdits(t *testing.T) {
	s, _ := newStore(t)
	const two = "[two](../superpowers/plans/2026-12-24-x-2.md)"
	r := mustCreate(t, s, reviewReq("docs/x/README.md", "[one](../superpowers/plans/2026-12-24-x-1.md)\n\n"+two+"\n"))
	editLine(t, s, r.ID, "b1", 3, two, "Plan 2 is dropped.")
	if _, err := s.DecideReview(r.ID, decide(model.ReviewDecisionApproved, ""), nil); err != nil {
		t.Fatal(err)
	}
	job, err := s.OrchestrateJobForReview(r.ID)
	if err != nil || !strings.Contains(job.Summary, planA) || strings.Contains(job.Summary, planB) {
		t.Fatalf("job: %+v, %v", job, err)
	}
}

// An older runner would start from the text before the edits, so it is never handed such a job.
func TestJobWithEditsWaitsForARunnerThatWritesThem(t *testing.T) {
	s, _ := newStore(t)
	r := reviewWithEdit(t, s, "docs/superpowers/specs/a-design.md")
	if _, err := s.DecideReview(r.ID, decide(model.ReviewDecisionApproved, ""), nil); err != nil {
		t.Fatal(err)
	}
	old := JobSupport{Documents: true, ProjectFeedback: true}
	if j, err := s.ClaimOrchestrateJobFor("old", time.Minute, old); err != nil || j != nil {
		t.Fatalf("old runner got %+v, %v", j, err)
	}
	if j, err := s.ClaimOrchestrateJobFor("new", time.Minute, supportsAll); err != nil || j == nil || *j.ReviewID != r.ID {
		t.Fatalf("new runner got %+v, %v", j, err)
	}
}

// A review published from a subfolder stores its path relative to that folder; the pass that only
// writes the edits names the file from the repo root.
func TestPassThatOnlyWritesNamesTheFileFromTheRepoRoot(t *testing.T) {
	s, _ := newStore(t)
	const file = "bot/" + planA
	addPlanTask(t, s, "claudio", model.TaskKindExecute, planA, model.TaskStatusDone)
	req := reviewReq(planA, editedDoc)
	req.Cwd = "/home/u/c/claudio/bot"
	r := mustCreate(t, s, req)
	editLine(t, s, r.ID, "b1", 3, "Old words.", "New words.")
	if _, err := s.DecideReview(r.ID, decide(model.ReviewDecisionApproved, ""), nil); err != nil {
		t.Fatal(err)
	}
	job, err := s.OrchestrateJobForReview(r.ID)
	if err != nil || job.DocumentKind != model.DocumentKindEdits || job.DocumentPath != file || !strings.Contains(job.Summary, file) {
		t.Fatalf("job: %+v, %v", job, err)
	}
}

// approveEditedPlanWithTasks queues the pass that only writes the file.
func approveEditedPlanWithTasks(t *testing.T, s *Store) (model.Review, model.OrchestrateJob) {
	t.Helper()
	addPlanTask(t, s, "claudio", model.TaskKindExecute, planA, model.TaskStatusDone)
	r := reviewWithEdit(t, s, planA)
	if _, err := s.DecideReview(r.ID, decide(model.ReviewDecisionApproved, ""), nil); err != nil {
		t.Fatal(err)
	}
	job, err := s.OrchestrateJobForReview(r.ID)
	if err != nil {
		t.Fatal(err)
	}
	return r, job
}

// An older runner is never handed a job with edits, and a pass that only writes creates nothing,
// so a plain request for a pass joins neither.
func TestPlainRequestDoesNotJoinAJobWithEdits(t *testing.T) {
	for _, path := range []string{planA, "docs/superpowers/specs/a-design.md"} {
		s, _ := newStore(t)
		if path == planA {
			addPlanTask(t, s, "claudio", model.TaskKindExecute, planA, model.TaskStatusDone)
		}
		r := reviewWithEdit(t, s, path)
		if _, err := s.DecideReview(r.ID, decide(model.ReviewDecisionApproved, ""), nil); err != nil {
			t.Fatal(err)
		}
		job, err := s.OrchestrateJobForReview(r.ID)
		if err != nil {
			t.Fatal(err)
		}
		asked, err := s.QueueOrchestrate("claudio", model.OrchestrateRequest{})
		if err != nil || asked.ID == job.ID {
			t.Errorf("%s: a plain request returned %+v, %v", path, asked, err)
		}
	}
}

func TestPassThatOnlyWritesWaitsForANewRunnerWithoutItsAnnotations(t *testing.T) {
	s, _ := newStore(t)
	r, _ := approveEditedPlanWithTasks(t, s)
	if _, err := s.db.Exec(`DELETE FROM review_annotations WHERE review_id=?`, r.ID); err != nil {
		t.Fatal(err)
	}
	old := JobSupport{Documents: true, ProjectFeedback: true}
	if j, err := s.ClaimOrchestrateJobFor("old", time.Minute, old); err != nil || j != nil {
		t.Fatalf("old runner got %+v, %v", j, err)
	}
}

func TestPruneKeepsEditedReviewUntilItsJobIsDone(t *testing.T) {
	for _, status := range []string{model.OrchestrateQueued, model.OrchestrateRunning, model.OrchestrateFailed, model.OrchestrateDone} {
		s, now := newStore(t)
		r, job := approveEditedPlanWithTasks(t, s)
		if _, err := s.db.Exec(`UPDATE orchestrate_jobs SET status=? WHERE id=?`, status, job.ID); err != nil {
			t.Fatal(err)
		}
		*now = now.Add(2 * model.ReviewRetention)
		want := 0
		if status == model.OrchestrateDone {
			want = 1
		}
		if n, err := s.PruneReviews(); err != nil || n != want {
			t.Errorf("%s job: pruned %d, %v; want %d (review #%d)", status, n, err, want, r.ID)
		}
	}
}

func TestDeletingAnEditedReviewFailsItsUnfinishedJob(t *testing.T) {
	for _, status := range []string{model.OrchestrateQueued, model.OrchestrateRunning, model.OrchestrateFailed, model.OrchestrateDone} {
		s, _ := newStore(t)
		r, job := approveEditedPlanWithTasks(t, s)
		if _, err := s.db.Exec(`UPDATE orchestrate_jobs SET status=? WHERE id=?`, status, job.ID); err != nil {
			t.Fatal(err)
		}
		if err := s.DeleteReview(r.ID); err != nil {
			t.Fatalf("%s: %v", status, err)
		}
		got, err := s.GetOrchestrateJob(job.ID)
		if err != nil {
			t.Fatal(err)
		}
		want, reason := model.OrchestrateFailed, fmt.Sprintf("review #%d was deleted before its edits were written to the file", r.ID)
		if status == model.OrchestrateDone {
			want, reason = status, ""
		}
		if got.Status != want || got.Error != reason {
			t.Errorf("%s job: %s, %q", status, got.Status, got.Error)
		}
		if status == model.OrchestrateDone {
			continue
		}
		// The edits are gone, so a retry would go on with the old text.
		if again, err := s.RetryOrchestrateJob(job.ID); !errors.Is(err, ErrJobNotFailed) || again.Status != model.OrchestrateFailed || again.Error != reason {
			t.Errorf("%s job: retry returned %+v, %v", status, again, err)
		}
	}
	// Without edits the job does not depend on the review.
	s, _ := newStore(t)
	r := approve(t, s, "docs/superpowers/specs/a-design.md", "# Spec", "")
	if err := s.DeleteReview(r.ID); err != nil {
		t.Fatal(err)
	}
	if job, err := s.OrchestrateJobForReview(r.ID); err != nil || job.Status != model.OrchestrateQueued {
		t.Errorf("job without edits: %+v, %v", job, err)
	}
	// It can be retried without it, too.
	job, _ := s.OrchestrateJobForReview(r.ID)
	if _, err := s.FinishOrchestrateJob(job.ID, "agent failed"); err != nil {
		t.Fatal(err)
	}
	if again, err := s.RetryOrchestrateJob(job.ID); err != nil || again.Status != model.OrchestrateQueued {
		t.Errorf("retry without edits: %+v, %v", again, err)
	}
}

func TestRetryingAPassThatOnlyWritesLeavesDraftsAlone(t *testing.T) {
	s, _ := newStore(t)
	_, job := approveEditedPlanWithTasks(t, s)
	if _, err := s.FinishOrchestrateJob(job.ID, "conflict"); err != nil {
		t.Fatal(err)
	}
	draft, err := s.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "place me"})
	if err != nil {
		t.Fatal(err)
	}
	// Another pass failed on this draft.
	if _, err := s.db.Exec(`UPDATE tasks SET orchestrator_needed=0, orchestrator_error='other' WHERE id=?`, draft.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`DELETE FROM orchestrate_jobs WHERE id!=?`, job.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RetryOrchestrateJob(job.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetTask(draft.ID); got.OrchestratorNeeded || got.OrchestratorError != "other" {
		t.Errorf("draft: needed=%v error=%q", got.OrchestratorNeeded, got.OrchestratorError)
	}
	var jobs int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM orchestrate_jobs`).Scan(&jobs); err != nil || jobs != 1 {
		t.Errorf("jobs: %d, %v", jobs, err)
	}
}
