package store

import (
	"errors"
	"fmt"
	"slices"
	"strings"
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
	// A missing target is now a skipped edge, so break the database instead: this is an error
	// no suggestion caused.
	if _, err := s.db.Exec("DROP TABLE task_dependencies"); err != nil {
		t.Fatal(err)
	}
	_, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{JobID: job.ID,
		NewTasks: []model.SuggestedTask{{ClientID: "a", Title: "A", Prompt: "do a"}},
		Edges:    []model.SuggestedEdge{{FromKind: model.DepKindTask, FromClientID: "a", ToID: draft.ID}},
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

func setStatus(t *testing.T, s *Store, id int64, status string) {
	t.Helper()
	if _, err := s.db.Exec(`UPDATE tasks SET status=? WHERE id=?`, status, id); err != nil {
		t.Fatal(err)
	}
}

// waitsOn returns the tasks that id waits on, with each edge's reason.
func waitsOn(t *testing.T, s *Store, id int64) map[int64]string {
	t.Helper()
	rows, err := s.db.Query(`SELECT dep_id, reason FROM task_dependencies WHERE task_id=? AND dep_kind='task'`, id)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[int64]string{}
	for rows.Next() {
		var dep int64
		var reason string
		if err := rows.Scan(&dep, &reason); err != nil {
			t.Fatal(err)
		}
		out[dep] = reason
	}
	return out
}

func TestEdgesOnlyGoIntoTasksThatHaveNotStarted(t *testing.T) {
	for status, allowed := range map[string]bool{
		model.TaskStatusDraft:       true,
		model.TaskStatusQueued:      true,
		model.TaskStatusRunning:     false,
		model.TaskStatusCompleting:  false,
		model.TaskStatusDone:        false, // merged
		model.TaskStatusNeedsReview: false,
		model.TaskStatusCancelled:   false,
	} {
		t.Run(status, func(t *testing.T) {
			s, _ := newStore(t)
			target := addTask(t, s, model.CreateTaskRequest{})
			setStatus(t, s, target.ID, status)
			job, _ := s.QueueOrchestrate("claudio", model.OrchestrateRequest{Summary: "place"})
			res, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{
				JobID:    job.ID,
				NewTasks: []model.SuggestedTask{{ClientID: "a", Title: "A", Prompt: "do a"}},
				Edges:    []model.SuggestedEdge{{FromKind: "task", FromClientID: "a", ToID: target.ID, Reason: "needs a"}},
			})
			if err != nil || len(res.Tasks) != 1 {
				t.Fatalf("the pass itself must apply: %+v, %v", res, err)
			}
			a := res.Tasks[0].ID
			if _, ok := waitsOn(t, s, target.ID)[a]; ok != allowed {
				t.Fatalf("edge added: %v, want %v", ok, allowed)
			}
			done, _ := s.GetOrchestrateJob(job.ID)
			if allowed {
				if len(res.SkippedEdges) != 0 || len(done.SkippedEdges) != 0 {
					t.Fatalf("skipped: %+v, on the job %+v", res.SkippedEdges, done.SkippedEdges)
				}
				return
			}
			if len(res.SkippedEdges) != 1 || len(done.SkippedEdges) != 1 || done.SkippedEdges[0] != res.SkippedEdges[0] {
				t.Fatalf("skipped: %+v, on the job %+v", res.SkippedEdges, done.SkippedEdges)
			}
			got := res.SkippedEdges[0]
			if got.FromID != a || got.ToID != target.ID || got.Reason != "needs a" || !strings.Contains(got.Why, status) {
				t.Fatalf("skipped edge: %+v", got)
			}
		})
	}
}

func TestUnusableEdgesAreSkippedAndRecorded(t *testing.T) {
	s, _ := newStore(t)
	x, y := addTask(t, s, model.CreateTaskRequest{}), addTask(t, s, model.CreateTaskRequest{})
	gone := addTask(t, s, model.CreateTaskRequest{})
	setStatus(t, s, gone.ID, model.TaskStatusCancelled)
	other := addTask(t, s, model.CreateTaskRequest{App: "mema"})
	job, _ := s.QueueOrchestrate("claudio", model.OrchestrateRequest{Summary: "place"})
	res, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{JobID: job.ID, Edges: []model.SuggestedEdge{
		{FromKind: "task", FromID: x.ID, ToID: y.ID, Reason: "good"},
		{FromKind: "task", FromID: y.ID, ToID: x.ID, Reason: "cycle"},
		{FromKind: "task", FromClientID: "typo", ToID: y.ID, Reason: "unknown client_id"},
		{FromKind: "task", FromID: 999, ToID: y.ID, Reason: "no such task"},
		{FromKind: "task", FromID: x.ID, ToID: 999, Reason: "no such target"},
		{FromKind: "question", FromID: 999, ToID: y.ID, Reason: "no such question"},
		{FromKind: "task", FromID: gone.ID, ToID: y.ID, Reason: "cancelled upstream"},
		{FromKind: "task", FromID: x.ID, ToID: other.ID, Reason: "another app"},
		{FromKind: "task", FromID: other.ID, ToID: y.ID, Reason: "upstream another app"},
	}})
	if err != nil || len(res.Dependencies) != 1 || res.Dependencies[0].Reason != "good" {
		t.Fatalf("added: %+v, %v", res.Dependencies, err)
	}
	var skipped []string
	for _, e := range res.SkippedEdges {
		if e.Why == "" {
			t.Errorf("no explanation on %+v", e)
		}
		skipped = append(skipped, e.Reason)
	}
	want := []string{"cycle", "unknown client_id", "no such task", "no such target", "no such question", "cancelled upstream", "another app", "upstream another app"}
	if !slices.Equal(skipped, want) {
		t.Fatalf("skipped %q, want %q", skipped, want)
	}
	for _, e := range res.SkippedEdges {
		switch e.Reason {
		case "no such question":
			if e.Why != "there is no question 999" {
				t.Errorf("why: %q", e.Why)
			}
		case "upstream another app":
			if e.Why != fmt.Sprintf("task %d belongs to mema", other.ID) {
				t.Errorf("why: %q", e.Why)
			}
		}
	}
	done, _ := s.GetOrchestrateJob(job.ID)
	if !slices.Equal(done.SkippedEdges, res.SkippedEdges) {
		t.Fatalf("on the job %+v, in the response %+v", done.SkippedEdges, res.SkippedEdges)
	}
	bad, _ := s.ApplySuggestions("claudio", model.SuggestionsRequest{Edges: []model.SuggestedEdge{
		{FromKind: "idea", FromID: 1, ToID: y.ID, Reason: "odd kind"},
	}})
	if len(bad.SkippedEdges) != 1 || !strings.Contains(bad.SkippedEdges[0].Why, "from_kind") {
		t.Fatalf("unknown kind: %+v", bad.SkippedEdges)
	}
}

func TestAnExecuteTaskWaitsForTheTaskThatWritesItsPlan(t *testing.T) {
	edge := model.SuggestedEdge{FromKind: "task", FromClientID: "plan-1", ToClientID: "exec-1", Reason: "executes the plan"}
	for name, edges := range map[string][]model.SuggestedEdge{"edge given": {edge}, "edge left out": nil} {
		t.Run(name, func(t *testing.T) {
			s, _ := newStore(t)
			res, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{
				NewTasks: []model.SuggestedTask{
					{ClientID: "exec-1", Title: "Execute", Prompt: "run", Kind: model.TaskKindExecute, PlanPath: "docs/p.md", PlanClientID: "plan-1"},
					{ClientID: "plan-1", Title: "Write", Prompt: "write", Kind: model.TaskKindPlan, PlanPath: "docs/p.md"},
				},
				Edges: edges,
			})
			if err != nil || len(res.Tasks) != 2 || len(res.Dependencies) != 1 || len(res.SkippedEdges) != 0 {
				t.Fatalf("%+v, %v", res, err)
			}
			if d := res.Dependencies[0]; d.TaskID != res.Tasks[0].ID || d.DepID != res.Tasks[1].ID || d.Reason == "" {
				t.Fatalf("want the execute task to wait for the plan task, got %+v", d)
			}
		})
	}
}

func TestAPlanClientIDOfNoTaskIsSkipped(t *testing.T) {
	s, _ := newStore(t)
	res, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{NewTasks: []model.SuggestedTask{
		{ClientID: "exec-1", Title: "Execute", Prompt: "run", Kind: model.TaskKindExecute, PlanPath: "p.md", PlanClientID: "nope"},
	}})
	if err != nil || len(res.Tasks) != 1 || len(res.Dependencies) != 0 || len(res.SkippedEdges) != 1 {
		t.Fatalf("%+v, %v", res, err)
	}
	if why := res.SkippedEdges[0].Why; !strings.Contains(why, "plan_client_id") || !strings.Contains(why, "nope") {
		t.Fatalf("why: %q", why)
	}
}

func TestTheReverseEdgeMakesThePlanEdgeACycle(t *testing.T) {
	s, _ := newStore(t)
	res, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{
		NewTasks: []model.SuggestedTask{
			{ClientID: "exec-1", Title: "Execute", Prompt: "run", Kind: model.TaskKindExecute, PlanPath: "p.md", PlanClientID: "plan-1"},
			{ClientID: "plan-1", Title: "Write", Prompt: "write", Kind: model.TaskKindPlan, PlanPath: "p.md"},
		},
		Edges: []model.SuggestedEdge{{FromKind: "task", FromClientID: "exec-1", ToClientID: "plan-1", Reason: "backwards"}},
	})
	if err != nil || len(res.Dependencies) != 1 || res.Dependencies[0].Reason != "backwards" {
		t.Fatalf("%+v, %v", res, err)
	}
	if len(res.SkippedEdges) != 1 || res.SkippedEdges[0].Reason != "Executes the plan this task writes" ||
		!strings.Contains(res.SkippedEdges[0].Why, "cycle") {
		t.Fatalf("skipped: %+v", res.SkippedEdges)
	}
}

func TestTitlesRenameOnlyTasksOfThisApp(t *testing.T) {
	s, _ := newStore(t)
	mine := addTask(t, s, model.CreateTaskRequest{Title: "old"})
	running := addTask(t, s, model.CreateTaskRequest{Title: "busy"})
	setStatus(t, s, running.ID, model.TaskStatusRunning)
	other := addTask(t, s, model.CreateTaskRequest{App: "mema", Title: "theirs"})
	blank := addTask(t, s, model.CreateTaskRequest{Title: "keep"})
	_, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{Titles: map[int64]string{
		mine.ID: "new", running.ID: "renamed", other.ID: "hijacked", blank.ID: "  ", 999: "ghost",
	}})
	if err != nil {
		t.Fatal(err)
	}
	for id, want := range map[int64]string{mine.ID: "new", running.ID: "renamed", other.ID: "theirs", blank.ID: "keep"} {
		got, _ := s.GetTask(id)
		if got.Title != want {
			t.Errorf("task %d: title %q, want %q", id, got.Title, want)
		}
	}
}
