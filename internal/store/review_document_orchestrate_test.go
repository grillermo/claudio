package store

import (
	"errors"
	"strings"
	"testing"
	"time"

	"claudio/internal/model"
)

// reviewJobs returns the jobs that approved reviews queued, a document without a path included.
func reviewJobs(t *testing.T, s *Store) []model.OrchestrateJob {
	t.Helper()
	jobs, err := s.queryJobs(`WHERE j.review_id IS NOT NULL ORDER BY j.id ASC`)
	if err != nil {
		t.Fatal(err)
	}
	return jobs
}

func TestApprovingAnyOtherDocumentQueuesOneOrchestrateJob(t *testing.T) {
	for name, c := range map[string]struct{ path, content, note, doc string }{
		"evaluation":           {"docs/apple-tv-evaluation.md", "# Apple TV", "", "docs/apple-tv-evaluation.md"},
		"with note":            {"docs/apple-tv-evaluation.md", "# Apple TV", "option B only", "docs/apple-tv-evaluation.md"},
		"in a worktree":        {"/home/u/c/app/.worktrees/task-9/docs/notes.md", "# Notes", "", "docs/notes.md"},
		"published as content": {"", "# Proposal", "", ""},
		"among the specs":      {"docs/superpowers/specs/gaps.md", "# Gaps", "", "docs/superpowers/specs/gaps.md"},
		"among the plans":      {"docs/superpowers/plans/README.md", "# No links", "", "docs/superpowers/plans/README.md"},
	} {
		t.Run(name, func(t *testing.T) {
			s, _ := newStore(t)
			r := approve(t, s, c.path, c.content, c.note)
			if _, err := s.DecideReview(r.ID, decide(model.ReviewDecisionApproved, ""), nil); !errors.Is(err, ErrReviewNotOpen) {
				t.Fatalf("repeat approval: %v", err)
			}
			if err := s.queueDocumentReview(r, "again"); err != nil { // a replay is a no-op
				t.Fatal(err)
			}
			jobs := reviewJobs(t, s)
			if len(jobs) != 1 {
				t.Fatalf("want 1 job, got %+v", jobs)
			}
			j := jobs[0]
			if j.App != "claudio" || j.DocumentPath != c.doc || j.DocumentKind != model.DocumentKindOther ||
				j.Status != model.OrchestrateQueued || *j.ReviewID != r.ID {
				t.Fatalf("job: %+v", j)
			}
			for _, want := range []string{"Document review #", r.Title, "approved", c.note} {
				if !strings.Contains(j.Summary, want) {
					t.Errorf("summary %q is missing %q", j.Summary, want)
				}
			}
			if strings.Contains(j.Summary, "again") {
				t.Errorf("the replay changed the job: %q", j.Summary)
			}
		})
	}
}

func TestDocumentJobNamesTheTaskThatPublishedIt(t *testing.T) {
	s, _ := newStore(t)
	task, err := s.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "evaluate"})
	if err != nil {
		t.Fatal(err)
	}
	req := reviewReq("docs/evaluation.md", "# E")
	req.TaskID = &task.ID
	r := mustCreate(t, s, req)
	if _, err := s.DecideReview(r.ID, decide(model.ReviewDecisionApproved, ""), nil); err != nil {
		t.Fatal(err)
	}
	if jobs := reviewJobs(t, s); len(jobs) != 1 || !strings.Contains(jobs[0].Summary, "published by task #") {
		t.Fatalf("jobs: %+v", jobs)
	}
}

func TestSpecAndPlanJobsSayWhatTheyAttach(t *testing.T) {
	s, _ := newStore(t)
	approve(t, s, "docs/superpowers/specs/a-design.md", "# A", "")
	approve(t, s, planA, "# P", "")
	jobs := reviewJobs(t, s)
	if len(jobs) != 2 || jobs[0].DocumentKind != model.DocumentKindSpec || jobs[1].DocumentKind != model.DocumentKindPlan {
		t.Fatalf("jobs: %+v", jobs)
	}
}

func TestRejectedOrRevisedDocumentQueuesNoJob(t *testing.T) {
	s, _ := newStore(t)
	rejected := mustCreate(t, s, reviewReq("docs/a.md", "# A"))
	if _, err := s.DecideReview(rejected.ID, decide(model.ReviewDecisionRejected, "no"), nil); err != nil {
		t.Fatal(err)
	}
	revised := mustCreate(t, s, reviewReq("docs/b.md", "# B"))
	if _, err := s.DecideReview(revised.ID, decide(model.ReviewDecisionChangesRequested, "fix it"), nopRevision); err != nil {
		t.Fatal(err)
	}
	if jobs := reviewJobs(t, s); len(jobs) != 0 {
		t.Fatalf("want no jobs, got %+v", jobs)
	}
}

// A runner from before document jobs would take one for a plan, so it is never handed one, and
// the job does not keep it from the rest of the queue.
func TestDocumentJobWaitsForARunnerThatKnowsIt(t *testing.T) {
	s, _ := newStore(t)
	r := approve(t, s, "docs/evaluation.md", "# E", "")
	if j, err := s.ClaimSpecOrPlanJob("old", time.Minute); err != nil || j != nil {
		t.Fatalf("old runner got %+v, %v", j, err)
	}
	spec, err := s.QueueOrchestrate("claudio", model.OrchestrateRequest{DocumentPath: "docs/superpowers/specs/a-design.md"})
	if err != nil {
		t.Fatal(err)
	}
	if j, err := s.ClaimSpecOrPlanJob("old", time.Minute); err != nil || j == nil || j.ID != spec.ID {
		t.Fatalf("old runner got %+v, %v; want the spec", j, err)
	}
	if _, err := s.FinishOrchestrateJob(spec.ID, ""); err != nil {
		t.Fatal(err)
	}
	j, err := s.ClaimOrchestrateJob("new", time.Minute)
	if err != nil || j == nil || j.ReviewID == nil || *j.ReviewID != r.ID {
		t.Fatalf("new runner got %+v, %v", j, err)
	}
}

// A document pass that creates nothing is done, and the app's unplaced draft waits for the next
// pass, also when the document has no path.
func TestEmptyDocumentPassSucceedsAndKeepsTheDraftWaiting(t *testing.T) {
	for _, path := range []string{"docs/guide.md", ""} {
		s, clock := newStore(t)
		draft, err := s.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "later"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.db.Exec(`DELETE FROM orchestrate_jobs`); err != nil { // the draft's own job
			t.Fatal(err)
		}
		approve(t, s, path, "# Guide", "")
		*clock = clock.Add(time.Second)
		job, err := s.ClaimOrchestrateJob("pc", time.Minute)
		if err != nil || job == nil {
			t.Fatalf("claim: %+v %v", job, err)
		}
		if _, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{JobID: job.ID}); err != nil {
			t.Fatalf("%q: an empty pass failed: %v", path, err)
		}
		if done, _ := s.GetOrchestrateJob(job.ID); done.Status != model.OrchestrateDone || done.Error != "" {
			t.Fatalf("%q: job: %+v", path, done)
		}
		if got, _ := s.GetTask(draft.ID); !got.Unplaced() {
			t.Fatalf("%q: the draft no longer waits: %+v", path, got)
		}
		if next, err := s.NextOrchestrateJob(); err != nil || next == nil || next.Summary != placeTasksSummary {
			t.Fatalf("%q: next job: %+v %v", path, next, err)
		}
	}
}

func TestReviewsApprovedBeforeTheChangeQueueNothing(t *testing.T) {
	s, _ := newStore(t)
	approve(t, s, "docs/old.md", "# Old", "")
	if _, err := s.db.Exec(`DELETE FROM orchestrate_jobs`); err != nil { // as the old server left it
		t.Fatal(err)
	}
	if err := s.addOrchestrateColumns(); err != nil { // what Open runs
		t.Fatal(err)
	}
	if jobs := reviewJobs(t, s); len(jobs) != 0 {
		t.Fatalf("jobs: %+v", jobs)
	}
}

// orchestrate_app joins a document's job while it waits or runs, but once that pass is over,
// perhaps having created nothing, asking for the same document again starts a new one.
func TestOrchestrateAppAfterADocumentPass(t *testing.T) {
	s, _ := newStore(t)
	approve(t, s, "docs/evaluation.md", "# E", "")
	first := reviewJobs(t, s)[0]
	req := model.OrchestrateRequest{DocumentPath: "docs/evaluation.md"}
	if j, err := s.QueueOrchestrate("claudio", req); err != nil || j.ID != first.ID {
		t.Fatalf("queued: %+v %v", j, err)
	}
	if _, err := s.FinishOrchestrateJob(first.ID, ""); err != nil {
		t.Fatal(err)
	}
	if j, err := s.QueueOrchestrate("claudio", req); err != nil || j.ID == first.ID {
		t.Fatalf("done: %+v %v", j, err)
	}
}
