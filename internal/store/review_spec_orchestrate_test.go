package store

import (
	"errors"
	"strings"
	"testing"

	"claudio/internal/model"
)

// docJobs returns the app's orchestrate jobs that attach a document (CreateTask also queues a
// "Place new tasks" job, which is not what these tests are about).
func docJobs(t *testing.T, s *Store) []model.OrchestrateJob {
	t.Helper()
	jobs, err := s.queryJobs(`WHERE j.document_path != '' ORDER BY j.id ASC`)
	if err != nil {
		t.Fatal(err)
	}
	return jobs
}

func TestSpecDocumentPath(t *testing.T) {
	for in, want := range map[string]string{
		"docs/superpowers/specs/2026-12-23-x-design.md":                           "docs/superpowers/specs/2026-12-23-x-design.md",
		"./docs/superpowers/specs/a-design.md":                                    "docs/superpowers/specs/a-design.md",
		"/home/u/c/app/.worktrees/task-9/docs/superpowers/specs/2026-x-design.md": "docs/superpowers/specs/2026-x-design.md",
		"docs/superpowers/specs/notes.md":                                         "",
		"docs/superpowers/plans/2026-x-design.md":                                 "",
		"docs/superpowers/specs/sub/a-design.md":                                  "",
		"docs/spec.md":                                                            "",
		"":                                                                        "",
	} {
		got, ok := SpecDocumentPath(in)
		if got != want || ok != (want != "") {
			t.Errorf("SpecDocumentPath(%q) = %q, %v; want %q", in, got, ok, want)
		}
	}
}

func TestApprovingSpecReviewQueuesOneOrchestrateJob(t *testing.T) {
	for _, decision := range []string{model.ReviewDecisionApproved, model.ReviewDecisionApprovedWithNote} {
		t.Run(decision, func(t *testing.T) {
			s, _ := newStore(t)
			r := mustCreate(t, s, reviewReq("docs/superpowers/specs/2026-12-23-x-design.md", "# X"))
			note := ""
			if decision == model.ReviewDecisionApprovedWithNote {
				note = "keep it to one plan"
			}
			if _, err := s.DecideReview(r.ID, decide(decision, note), nil); err != nil {
				t.Fatal(err)
			}
			// A repeat approval is refused (first decision wins) and queues nothing more.
			if _, err := s.DecideReview(r.ID, decide(decision, note), nil); !errors.Is(err, ErrReviewNotOpen) {
				t.Fatalf("repeat approval: %v", err)
			}
			jobs := docJobs(t, s)
			if len(jobs) != 1 {
				t.Fatalf("want 1 job, got %+v", jobs)
			}
			j := jobs[0]
			if j.App != "claudio" || j.DocumentPath != "docs/superpowers/specs/2026-12-23-x-design.md" || j.Status != model.OrchestrateQueued {
				t.Fatalf("job: %+v", j)
			}
			if !strings.Contains(j.Summary, "approved") || (note != "" && !strings.Contains(j.Summary, note)) {
				t.Fatalf("summary: %q", j.Summary)
			}
			if got, err := s.OrchestrateJobForReview(r.ID); err != nil || got.ID != j.ID {
				t.Fatalf("OrchestrateJobForReview: %+v %v", got, err)
			}
			// Replaying the insert for the same review is a no-op.
			if err := s.queueSpecReview(r, j.DocumentPath, ""); err != nil {
				t.Fatal(err)
			}
			if n := len(docJobs(t, s)); n != 1 {
				t.Fatalf("replayed queue made %d jobs", n)
			}
			// A session that hands the same spec on by hand joins the job instead of adding one.
			again, err := s.QueueOrchestrate("claudio", model.OrchestrateRequest{DocumentPath: j.DocumentPath})
			if err != nil || again.ID != j.ID {
				t.Fatalf("orchestrate_app after approval: %+v %v", again, err)
			}
			if n := len(docJobs(t, s)); n != 1 {
				t.Fatalf("orchestrate_app after approval made %d jobs", n)
			}
		})
	}
}

func TestApprovedSpecJobDoneStillDedupesButFailedDoesNot(t *testing.T) {
	s, _ := newStore(t)
	path := "docs/superpowers/specs/a-design.md"
	r := mustCreate(t, s, reviewReq(path, "# A"))
	if _, err := s.DecideReview(r.ID, decide(model.ReviewDecisionApproved, ""), nil); err != nil {
		t.Fatal(err)
	}
	j, _ := s.OrchestrateJobForReview(r.ID)
	if _, err := s.FinishOrchestrateJob(j.ID, ""); err != nil {
		t.Fatal(err)
	}
	if again, err := s.QueueOrchestrate("claudio", model.OrchestrateRequest{DocumentPath: path}); err != nil || again.ID != j.ID {
		t.Fatalf("done spec job should be returned: %+v %v", again, err)
	}
	if _, err := s.FinishOrchestrateJob(j.ID, "boom"); err != nil { // already done: unchanged
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE orchestrate_jobs SET status='failed' WHERE id=?`, j.ID); err != nil {
		t.Fatal(err)
	}
	again, err := s.QueueOrchestrate("claudio", model.OrchestrateRequest{DocumentPath: path})
	if err != nil || again.ID == j.ID {
		t.Fatalf("a failed spec job should not block a new one: %+v %v", again, err)
	}
}

func TestNonSpecOrRejectedOrRevisedReviewQueuesNoJob(t *testing.T) {
	s, _ := newStore(t)
	plain := mustCreate(t, s, reviewReq("docs/notes.md", "# Notes"))
	if _, err := s.DecideReview(plain.ID, decide(model.ReviewDecisionApproved, ""), nil); err != nil {
		t.Fatal(err)
	}
	rejected := mustCreate(t, s, reviewReq("docs/superpowers/specs/r-design.md", "# R"))
	if _, err := s.DecideReview(rejected.ID, decide(model.ReviewDecisionRejected, "no"), nil); err != nil {
		t.Fatal(err)
	}
	revised := mustCreate(t, s, reviewReq("docs/superpowers/specs/v-design.md", "# V"))
	rev := func(model.Review) (model.CreateTaskRequest, error) {
		return model.CreateTaskRequest{Prompt: "revise", Kind: model.TaskKindTask}, nil
	}
	if _, err := s.DecideReview(revised.ID, decide(model.ReviewDecisionChangesRequested, "fix it"), rev); err != nil {
		t.Fatal(err)
	}
	if jobs := docJobs(t, s); len(jobs) != 0 {
		t.Fatalf("want no document jobs, got %+v", jobs)
	}
	if _, err := s.OrchestrateJobForReview(plain.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("plain review job: %v", err)
	}
}
