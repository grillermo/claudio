package store

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"claudio/internal/model"
)

const (
	planA = "docs/superpowers/plans/2026-12-24-x-1.md"
	planB = "docs/superpowers/plans/2026-12-24-x-2.md"
	index = "# Plans\n\n| 1 | [one](../superpowers/plans/2026-12-24-x-1.md) |\n|---|---|\n| 2 | [two](../superpowers/plans/2026-12-24-x-2.md#order) |\n\nAgain [one](../superpowers/plans/2026-12-24-x-1.md), and the [design](design.md).\n"
)

func TestPlanDocuments(t *testing.T) {
	for name, c := range map[string]struct {
		path, content, doc string
		plans              []string
	}{
		"plan":                  {planA, "# P\n\n[sibling](2026-12-24-x-2.md)", planA, []string{planA}},
		"plan with dot":         {"./" + planA, "# P", planA, []string{planA}},
		"plan in a worktree":    {"/home/u/c/app/.worktrees/task-9/" + planA, "# P", planA, []string{planA}},
		"absolute plan":         {"/home/u/c/app/" + planA, "# P", planA, []string{planA}},
		"plan of a subfolder":   {"bot/" + planA, "# P", "bot/" + planA, []string{"bot/" + planA}},
		"index":                 {"docs/concurrency/README.md", index, "docs/concurrency/README.md", []string{planA, planB}},
		"index in a worktree":   {"/home/u/c/app/.worktrees/task-9/docs/concurrency/README.md", index, "docs/concurrency/README.md", []string{planA, planB}},
		"index beside plans":    {"docs/superpowers/plans/README.md", "[one](2026-12-24-x-1.md) [me](README.md)", "docs/superpowers/plans/README.md", []string{planA}},
		"links from the root":   {"docs/a/index.md", "[one](" + planA + ") [two](/" + planB + ")", "docs/a/index.md", []string{planA, planB}},
		"index at the root":     {"PLANS.md", "[one](" + planA + ")", "PLANS.md", []string{planA}},
		"web link":              {"docs/a.md", "[one](https://example.com/" + planA + ")", "", nil},
		"plan path, not linked": {"docs/a.md", "Wrote `" + planA + "`.", "", nil},
		"unrelated":             {"docs/notes.md", "[design](design.md)", "", nil},
		"plan in a subfolder":   {"docs/superpowers/plans/sub/a.md", "# P", "", nil},
		"not markdown":          {"docs/superpowers/plans/a.json", "{}", "", nil},
		"no path":               {"", "# P", "", nil},
	} {
		doc, plans := PlanDocuments(c.path, c.content)
		if doc != c.doc || !slices.Equal(plans, c.plans) {
			t.Errorf("%s: PlanDocuments = %q, %q; want %q, %q", name, doc, plans, c.doc, c.plans)
		}
	}
}

func approve(t *testing.T, s *Store, path, content, note string) model.Review {
	t.Helper()
	r := mustCreate(t, s, reviewReq(path, content))
	d := model.ReviewDecisionApproved
	if note != "" {
		d = model.ReviewDecisionApprovedWithNote
	}
	if _, err := s.DecideReview(r.ID, decide(d, note), nil); err != nil {
		t.Fatal(err)
	}
	return r
}

func TestApprovingPlanOrIndexQueuesOneOrchestrateJob(t *testing.T) {
	for name, c := range map[string]struct {
		path, content, note string
		plans               []string
	}{
		"plan":            {planA, "# P", "", []string{planA}},
		"plan with note":  {planA, "# P", "start with the server", []string{planA}},
		"index":           {"docs/concurrency/README.md", index, "", []string{planA, planB}},
		"index with note": {"docs/concurrency/README.md", index, "drop plan 2", []string{planA, planB}},
	} {
		t.Run(name, func(t *testing.T) {
			s, _ := newStore(t)
			r := approve(t, s, c.path, c.content, c.note)
			if _, err := s.DecideReview(r.ID, decide(model.ReviewDecisionApproved, ""), nil); !errors.Is(err, ErrReviewNotOpen) {
				t.Fatalf("repeat approval: %v", err)
			}
			if err := s.queueReviewJob(r, c.path, "again"); err != nil { // a replay is a no-op
				t.Fatal(err)
			}
			jobs := docJobs(t, s)
			if len(jobs) != 1 {
				t.Fatalf("want 1 job, got %+v", jobs)
			}
			j := jobs[0]
			if j.App != "claudio" || j.DocumentPath != c.path || j.Status != model.OrchestrateQueued || j.ReviewID == nil || *j.ReviewID != r.ID {
				t.Fatalf("job: %+v", j)
			}
			for _, want := range append([]string{"Plan review #", "approved: implement", c.note}, c.plans...) {
				if !strings.Contains(j.Summary, want) {
					t.Errorf("summary %q is missing %q", j.Summary, want)
				}
			}
			again, err := s.QueueOrchestrate("claudio", model.OrchestrateRequest{DocumentPath: c.path})
			if err != nil || again.ID != j.ID {
				t.Fatalf("orchestrate_app after approval: %+v %v", again, err)
			}
		})
	}
}

func addPlanTask(t *testing.T, s *Store, app, kind, plan, status string) {
	t.Helper()
	task, err := s.CreateTask(model.CreateTaskRequest{App: app, Kind: kind, PlanPath: plan, Title: kind, Prompt: "work"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE tasks SET status=? WHERE id=?`, status, task.ID); err != nil {
		t.Fatal(err)
	}
}

func TestApprovingImplementedPlansQueuesNoJob(t *testing.T) {
	for _, status := range []string{model.TaskStatusDraft, model.TaskStatusQueued, model.TaskStatusRunning, model.TaskStatusNeedsReview, model.TaskStatusDone} {
		s, _ := newStore(t)
		addPlanTask(t, s, "claudio", model.TaskKindExecute, planA, status)
		addPlanTask(t, s, "claudio", model.TaskKindTask, planB, status)
		r := approve(t, s, planA, "# P", "")
		approve(t, s, "docs/concurrency/README.md", index, "")
		if jobs := docJobs(t, s); len(jobs) != 0 {
			t.Fatalf("%s tasks: want no job, got %+v", status, jobs)
		}
		if _, err := s.OrchestrateJobForReview(r.ID); !errors.Is(err, ErrNotFound) {
			t.Fatalf("%s: job for review: %v", status, err)
		}
	}
}

func TestApprovingPartlyImplementedIndexNamesTheRest(t *testing.T) {
	s, _ := newStore(t)
	addPlanTask(t, s, "claudio", model.TaskKindExecute, planA, model.TaskStatusDone)
	approve(t, s, "docs/concurrency/README.md", index, "")
	jobs := docJobs(t, s)
	if len(jobs) != 1 || strings.Contains(jobs[0].Summary, planA) || !strings.Contains(jobs[0].Summary, planB) {
		t.Fatalf("want one job for plan 2 only, got %+v", jobs)
	}
}

func TestTasksThatDoNotImplementThePlanDoNotBlockIt(t *testing.T) {
	s, _ := newStore(t)
	addPlanTask(t, s, "claudio", model.TaskKindPlan, planA, model.TaskStatusDone)         // wrote it
	addPlanTask(t, s, "claudio", model.TaskKindExecute, planA, model.TaskStatusCancelled) // given up
	addPlanTask(t, s, "other", model.TaskKindExecute, planA, model.TaskStatusDone)        // another repo
	approve(t, s, planA, "# P", "")
	if jobs := docJobs(t, s); len(jobs) != 1 {
		t.Fatalf("want 1 job, got %+v", jobs)
	}
}

func TestUnrelatedOrUnapprovedPlanReviewQueuesNoJob(t *testing.T) {
	s, _ := newStore(t)
	approve(t, s, "docs/notes.md", "# Notes\n\n[design](design.md)", "")
	rejected := mustCreate(t, s, reviewReq(planA, "# P"))
	if _, err := s.DecideReview(rejected.ID, decide(model.ReviewDecisionRejected, "no"), nil); err != nil {
		t.Fatal(err)
	}
	revised := mustCreate(t, s, reviewReq("docs/concurrency/README.md", index))
	if _, err := s.DecideReview(revised.ID, decide(model.ReviewDecisionChangesRequested, "fix it"), nopRevision); err != nil {
		t.Fatal(err)
	}
	if jobs := docJobs(t, s); len(jobs) != 0 {
		t.Fatalf("want no document jobs, got %+v", jobs)
	}
}

// A spec that links to plans is still a spec: it is turned into plans, as before.
func TestSpecLinkingPlansStaysASpec(t *testing.T) {
	s, _ := newStore(t)
	approve(t, s, "docs/superpowers/specs/2026-x-design.md", "[p](../plans/2026-12-24-x-1.md)", "")
	jobs := docJobs(t, s)
	if len(jobs) != 1 || !strings.HasPrefix(jobs[0].Summary, "Spec review #") {
		t.Fatalf("jobs: %+v", jobs)
	}
}
