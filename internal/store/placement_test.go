package store

import (
	"errors"
	"testing"

	"claudio/internal/model"
)

func addTask(t *testing.T, s *Store, req model.CreateTaskRequest) model.Task {
	t.Helper()
	if req.App == "" {
		req.App = "claudio"
	}
	if req.Prompt == "" {
		req.Prompt = "go"
	}
	task, err := s.CreateTask(req)
	if err != nil {
		t.Fatal(err)
	}
	return task
}

func TestInTxRollsBackEverything(t *testing.T) {
	s, _ := newStore(t)
	boom := errors.New("boom")
	err := s.inTx(func(tx *Store) error {
		// The store has one connection: a method that went around the transaction would hang here.
		if _, err := tx.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "go"}); err != nil {
			return err
		}
		if _, err := tx.CreateProject(model.CreateProjectRequest{App: "claudio", Title: "M8"}); err != nil {
			return err
		}
		return tx.inTx(func(*Store) error { return boom }) // joins the open transaction
	})
	if !errors.Is(err, boom) {
		t.Fatalf("want boom, got %v", err)
	}
	ts, _ := s.ListTasks("", "")
	ps, _ := s.ListProjects("claudio")
	jobs, _ := s.ListOrchestrateJobs()
	if len(ts) != 0 || len(ps) != 0 || len(jobs) != 0 {
		t.Fatalf("left behind: %+v %+v %+v", ts, ps, jobs)
	}
}

func TestAddDependencyTwiceReturnsTheSameEdge(t *testing.T) {
	s, _ := newStore(t)
	a, b, c := addTask(t, s, model.CreateTaskRequest{}), addTask(t, s, model.CreateTaskRequest{}), addTask(t, s, model.CreateTaskRequest{})
	first, err := s.AddDependency(b.ID, model.AddDependencyRequest{DepKind: model.DepKindTask, DepID: a.ID, Reason: "first"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddDependency(c.ID, model.AddDependencyRequest{DepKind: model.DepKindTask, DepID: a.ID}); err != nil {
		t.Fatal(err)
	}
	again, err := s.AddDependency(b.ID, model.AddDependencyRequest{
		DepKind: model.DepKindTask, DepID: a.ID, Source: model.DepSourceOrchestrator, Reason: "second"})
	if err != nil || again.ID != first.ID {
		t.Fatalf("want edge %d again, got %+v, %v", first.ID, again, err)
	}
	if again.Source != first.Source || again.Reason != "first" || !again.CreatedAt.Equal(first.CreatedAt) {
		t.Fatalf("want the stored edge %+v, got %+v", first, again)
	}
}

func TestInTxCommitsWhenFnReturnsNil(t *testing.T) {
	s, _ := newStore(t)
	err := s.inTx(func(tx *Store) error {
		_, err := tx.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "go"})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if ts, _ := s.ListTasks("", ""); len(ts) != 1 {
		t.Fatalf("want the task committed, got %+v", ts)
	}
}

func TestApplySuggestionsStoresKindAndPlanPathWithoutQueueingAnotherPass(t *testing.T) {
	s, _ := newStore(t)
	job, _ := s.QueueOrchestrate("claudio", model.OrchestrateRequest{DocumentPath: "docs/spec.md"})
	res, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{JobID: job.ID, NewTasks: []model.SuggestedTask{
		{ClientID: "a", Title: "Write plan 1", Prompt: "write", Kind: model.TaskKindPlan, PlanPath: "docs/p1.md"},
		{ClientID: "b", Title: "Old format", Prompt: "do b"},
	}})
	if err != nil || len(res.Tasks) != 2 {
		t.Fatalf("%+v, %v", res, err)
	}
	plan, old := res.Tasks[0], res.Tasks[1]
	if plan.Kind != model.TaskKindPlan || plan.PlanPath != "docs/p1.md" || plan.OrchestratorNeeded || plan.Status != model.TaskStatusDraft {
		t.Fatalf("plan: %+v", plan)
	}
	if old.Kind != model.TaskKindTask || old.PlanPath != "" || old.ProjectID != nil || old.OrchestratorNeeded {
		t.Fatalf("old format: %+v", old)
	}
	jobs, _ := s.ListOrchestrateJobs()
	if len(jobs) != 1 || jobs[0].Status != model.OrchestrateDone {
		t.Fatalf("want only the finished job, got %+v", jobs)
	}
}

func TestARejectedPassChangesNothingAndFailsItsJob(t *testing.T) {
	s, _ := newStore(t)
	draft := addTask(t, s, model.CreateTaskRequest{Title: "mine"})
	job, _ := s.NextOrchestrateJob()
	res, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{JobID: job.ID, NewTasks: []model.SuggestedTask{
		{ClientID: "a", Title: "Fine", Prompt: "do a"},
		{ClientID: "b", Title: "Bad", Prompt: "do b", Kind: "nonsense"},
	}})
	if !errors.Is(err, ErrInvalidTask) || len(res.Tasks) != 0 {
		t.Fatalf("want ErrInvalidTask and no tasks, got %+v, %v", res, err)
	}
	ts, _ := s.ListTasks("", "")
	if len(ts) != 1 || ts[0].ID != draft.ID || ts[0].OrchestratorNeeded || ts[0].OrchestratorError == "" {
		t.Fatalf("want only the draft, carrying the error, got %+v", ts)
	}
	failed, _ := s.GetOrchestrateJob(job.ID)
	if failed.Status != model.OrchestrateFailed || failed.Error == "" {
		t.Fatalf("job: %+v", failed)
	}
}

func TestAnyErrorInAPassFailsItsJob(t *testing.T) {
	s, _ := newStore(t)
	draft := addTask(t, s, model.CreateTaskRequest{Title: "mine"})
	job, _ := s.NextOrchestrateJob()
	// The edge ends at a task that is gone, which is not an invalid suggestion but still an error.
	_, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{JobID: job.ID,
		NewTasks: []model.SuggestedTask{{ClientID: "a", Title: "A", Prompt: "do a"}},
		Edges:    []model.SuggestedEdge{{FromKind: model.DepKindTask, FromClientID: "a", ToID: 9999}},
	})
	if err == nil || errors.Is(err, ErrInvalidTask) {
		t.Fatalf("want a plain error, got %v", err)
	}
	failed, _ := s.GetOrchestrateJob(job.ID)
	if failed.Status != model.OrchestrateFailed || failed.Error == "" {
		t.Fatalf("job: %+v", failed)
	}
	ts, _ := s.ListTasks("", "")
	if len(ts) != 1 || ts[0].ID != draft.ID || ts[0].OrchestratorNeeded || ts[0].OrchestratorError == "" {
		t.Fatalf("want only the draft, carrying the error, got %+v", ts)
	}
}

// staleSetup finishes a job, then adds a draft that queues a second job. It returns the
// finished job, the new draft and the second job.
func staleSetup(t *testing.T, s *Store) (done model.OrchestrateJob, draft model.Task, next model.OrchestrateJob) {
	t.Helper()
	addTask(t, s, model.CreateTaskRequest{Title: "first"})
	first, _ := s.NextOrchestrateJob()
	done = *first
	if _, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{JobID: done.ID}); err != nil {
		t.Fatal(err)
	}
	draft = addTask(t, s, model.CreateTaskRequest{Title: "second"})
	jobs, _ := s.ListOrchestrateJobs()
	for _, j := range jobs {
		if j.Status == model.OrchestrateQueued {
			next = j
		}
	}
	if next.ID == 0 {
		t.Fatalf("want a queued job, got %+v", jobs)
	}
	return done, draft, next
}

func TestALatePostForAnEndedJobChangesNothing(t *testing.T) {
	cases := map[string]model.SuggestionsRequest{
		"success": {NewTasks: []model.SuggestedTask{{ClientID: "a", Title: "A", Prompt: "do a"}}},
		"error":   {Error: "clauto failed"},
		"invalid": {NewTasks: []model.SuggestedTask{{ClientID: "a", Title: "A", Prompt: "do a", Kind: "nonsense"}}},
	}
	for name, req := range cases {
		t.Run(name, func(t *testing.T) {
			s, _ := newStore(t)
			done, draft, next := staleSetup(t, s)
			req.JobID = done.ID
			res, err := s.ApplySuggestions("claudio", req)
			if !errors.Is(err, ErrStalePass) || len(res.Tasks) != 0 || res.Tasks == nil {
				t.Fatalf("want ErrStalePass and an empty result, got %+v, %v", res, err)
			}
			ts, _ := s.ListTasks("", "")
			if len(ts) != 2 {
				t.Fatalf("want the two drafts, got %+v", ts)
			}
			got, _ := s.GetTask(draft.ID)
			if !got.OrchestratorNeeded || got.OrchestratorError != "" {
				t.Fatalf("draft was settled: %+v", got)
			}
			j, _ := s.GetOrchestrateJob(next.ID)
			if j.Status != model.OrchestrateQueued {
				t.Fatalf("next job: %+v", j)
			}
			old, _ := s.GetOrchestrateJob(done.ID)
			if old.Status != model.OrchestrateDone || old.Error != "" {
				t.Fatalf("ended job changed: %+v", old)
			}
		})
	}
}
