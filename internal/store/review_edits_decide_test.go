package store

import (
	"errors"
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
// none when it ends either way, and does not stand in for a later request for the plan.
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
		if asked, err := s.QueueOrchestrate("claudio", model.OrchestrateRequest{DocumentPath: planA}); err != nil || asked.ID == job.ID {
			t.Errorf("failure %q: asking for the plan returned %+v, %v", failure, asked, err)
		}
		if failure != "" {
			if again, err := s.RetryOrchestrateJob(job.ID); err != nil || again.Status != model.OrchestrateQueued || !again.HasEdits {
				t.Errorf("retry: %+v, %v", again, err)
			}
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
