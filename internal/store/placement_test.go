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

// placementFixture has one project of each state a placement can meet.
type placementFixture struct {
	s                        *Store
	live, finished, shipping model.Project
	started, waiting         model.Task // in live: running, and draft
	merged                   model.Task // in finished
}

func newPlacementFixture(t *testing.T) placementFixture {
	t.Helper()
	s, _ := newStore(t)
	f := placementFixture{s: s, live: newProject(t, s, "claudio", "Live"),
		finished: newProject(t, s, "claudio", "M7"), shipping: newProject(t, s, "claudio", "Shipping")}
	f.started = addTask(t, s, model.CreateTaskRequest{Title: "started", ProjectID: &f.live.ID})
	f.waiting = addTask(t, s, model.CreateTaskRequest{Title: "waiting", ProjectID: &f.live.ID})
	setStatus(t, s, f.started.ID, model.TaskStatusRunning)
	f.merged = addTask(t, s, model.CreateTaskRequest{Title: "merged", ProjectID: &f.finished.ID})
	setStatus(t, s, f.merged.ID, model.TaskStatusDone)
	// Work added by hand after the final task started: active, but too late to join.
	addTask(t, s, model.CreateTaskRequest{Title: "late", ProjectID: &f.shipping.ID})
	final := addTask(t, s, model.CreateTaskRequest{Title: "ship", ProjectID: &f.shipping.ID, Kind: model.TaskKindDeploy})
	setStatus(t, s, final.ID, model.TaskStatusRunning)
	return f
}

func TestPlacementModes(t *testing.T) {
	const newTask = "new" // stands for the new task's id in from and to
	for _, tc := range []struct {
		name   string
		place  func(f placementFixture) *model.Placement
		edge   func(f placementFixture) *model.SuggestedEdge
		joins  func(f placementFixture) int64 // 0 when it starts a project
		title  string                         // of the project it starts
		linked func(f placementFixture) int64 // 0 when that project is not a follow-up
	}{
		{name: "independent starts a project",
			place: func(f placementFixture) *model.Placement {
				return &model.Placement{Mode: model.PlacementIndependent, NewProjectTitle: " M8 ", Reason: "new"}
			}, title: "M8"},
		{name: "independent without a title takes the task's",
			place: func(f placementFixture) *model.Placement {
				return &model.Placement{Mode: model.PlacementIndependent, Reason: "new"}
			}, title: "New task"},
		{name: "dependency joins, and unstarted work waits for it",
			place: func(f placementFixture) *model.Placement {
				return &model.Placement{Mode: model.PlacementDependency, ProjectID: &f.live.ID, Reason: "Live needs it"}
			},
			edge: func(f placementFixture) *model.SuggestedEdge {
				return &model.SuggestedEdge{FromKind: "task", FromClientID: newTask, ToID: f.waiting.ID, Reason: "needs it"}
			},
			joins: func(f placementFixture) int64 { return f.live.ID }},
		{name: "dependency on a finished project starts a linked one",
			place: func(f placementFixture) *model.Placement {
				return &model.Placement{Mode: model.PlacementDependency, ProjectID: &f.finished.ID, Reason: "finished meanwhile"}
			}, title: "Follow-up to M7", linked: func(f placementFixture) int64 { return f.finished.ID }},
		{name: "follow-up joins, and waits for started work",
			place: func(f placementFixture) *model.Placement {
				return &model.Placement{Mode: model.PlacementFollowUp, ProjectID: &f.live.ID, Reason: "extends Live"}
			},
			edge: func(f placementFixture) *model.SuggestedEdge {
				return &model.SuggestedEdge{FromKind: "task", FromID: f.started.ID, ToClientID: newTask, Reason: "after it"}
			},
			joins: func(f placementFixture) int64 { return f.live.ID }},
		{name: "follow-up to a finished project starts a linked one",
			place: func(f placementFixture) *model.Placement {
				return &model.Placement{Mode: model.PlacementFollowUp, NewProjectTitle: "M7 fixes", LinkedProjectID: &f.finished.ID, Reason: "M7 is done"}
			},
			edge: func(f placementFixture) *model.SuggestedEdge {
				return &model.SuggestedEdge{FromKind: "task", FromID: f.merged.ID, ToClientID: newTask, Reason: "after it"}
			},
			title: "M7 fixes", linked: func(f placementFixture) int64 { return f.finished.ID }},
		{name: "follow-up that names a finished project as project_id",
			place: func(f placementFixture) *model.Placement {
				return &model.Placement{Mode: model.PlacementFollowUp, ProjectID: &f.finished.ID, Reason: "finished meanwhile"}
			}, title: "Follow-up to M7", linked: func(f placementFixture) int64 { return f.finished.ID }},
		{name: "follow-up linked to a project that is not finished joins it",
			place: func(f placementFixture) *model.Placement {
				return &model.Placement{Mode: model.PlacementFollowUp, NewProjectTitle: "More", LinkedProjectID: &f.live.ID, Reason: "stale graph"}
			}, joins: func(f placementFixture) int64 { return f.live.ID }},
		{name: "a project whose final task has started counts as finished",
			place: func(f placementFixture) *model.Placement {
				return &model.Placement{Mode: model.PlacementFollowUp, ProjectID: &f.shipping.ID, Reason: "too late to join"}
			}, title: "Follow-up to Shipping", linked: func(f placementFixture) int64 { return f.shipping.ID }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newPlacementFixture(t)
			req := model.SuggestionsRequest{NewTasks: []model.SuggestedTask{
				{ClientID: newTask, Title: "New task", Prompt: "do it", Placement: tc.place(f)},
			}}
			if tc.edge != nil {
				req.Edges = []model.SuggestedEdge{*tc.edge(f)}
			}
			before, _ := f.s.ListProjects("claudio")
			res, err := f.s.ApplySuggestions("claudio", req)
			if err != nil || len(res.SkippedEdges) != 0 {
				t.Fatalf("%+v, %v", res, err)
			}
			task := res.Tasks[0]
			if task.ProjectID == nil {
				t.Fatalf("no project: %+v", task)
			}
			if tc.edge != nil {
				e := req.Edges[0]
				if e.FromClientID == newTask {
					e.FromID = task.ID
				} else {
					e.ToID = task.ID
				}
				if _, ok := waitsOn(t, f.s, e.ToID)[e.FromID]; !ok {
					t.Errorf("task %d should wait for task %d", e.ToID, e.FromID)
				}
			}
			after, _ := f.s.ListProjects("claudio")
			if tc.joins != nil {
				if *task.ProjectID != tc.joins(f) || len(after) != len(before) || len(res.Projects) != 0 {
					t.Fatalf("want it in project %d and no new project, got %+v, new %+v", tc.joins(f), task, res.Projects)
				}
				return
			}
			if len(after) != len(before)+1 || len(res.Projects) != 1 || res.Projects[0].ID != *task.ProjectID {
				t.Fatalf("want one new project holding the task, got %+v, task %+v", res.Projects, task)
			}
			p := res.Projects[0]
			var linked int64
			if p.LinkedProjectID != nil {
				linked = *p.LinkedProjectID
			}
			var want int64
			if tc.linked != nil {
				want = tc.linked(f)
			}
			if p.Title != tc.title || linked != want || p.Status != model.ProjectStatusDraft {
				t.Fatalf("project %+v, want title %q linked to %d", p, tc.title, want)
			}
		})
	}
}

func TestTasksOfOnePassShareTheProjectsTheyStart(t *testing.T) {
	s, _ := newStore(t)
	place := func(title string) *model.Placement {
		return &model.Placement{Mode: model.PlacementIndependent, NewProjectTitle: title, Reason: "new"}
	}
	res, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{
		Project: &model.SuggestedProject{Title: "M8", SpecPath: "docs/m8.md"},
		NewTasks: []model.SuggestedTask{
			{ClientID: "a", Title: "A", Prompt: "a", Placement: place("M8")},
			{ClientID: "b", Title: "B", Prompt: "b"}, // no placement: the spec's project
			{ClientID: "c", Title: "C", Prompt: "c", Placement: place("")},
			{ClientID: "d", Title: "D", Prompt: "d", Placement: place("Other")},
			{ClientID: "e", Title: "E", Prompt: "e", Placement: place("Other")},
		},
	})
	if err != nil || len(res.Projects) != 2 {
		t.Fatalf("%+v, %v", res.Projects, err)
	}
	spec, other := res.Projects[0], res.Projects[1]
	if spec.Title != "M8" || spec.SpecPath != "docs/m8.md" || other.Title != "Other" || other.SpecPath != "" {
		t.Fatalf("projects: %+v", res.Projects)
	}
	for i, want := range []int64{spec.ID, spec.ID, spec.ID, other.ID, other.ID} {
		if got := res.Tasks[i].ProjectID; got == nil || *got != want {
			t.Errorf("task %s is in project %v, want %d", res.Tasks[i].Title, got, want)
		}
	}
}

func TestBadPlacementsRejectThePass(t *testing.T) {
	s, _ := newStore(t)
	theirs := newProject(t, s, "mema", "Theirs")
	missing := int64(999)
	for name, pl := range map[string]model.Placement{
		"unknown mode":          {Mode: "sideways"},
		"no mode":               {},
		"dependency on nothing": {Mode: model.PlacementDependency},
		"follow-up to nothing":  {Mode: model.PlacementFollowUp, NewProjectTitle: "X"},
		"no such project":       {Mode: model.PlacementFollowUp, ProjectID: &missing},
		"another app's project": {Mode: model.PlacementDependency, ProjectID: &theirs.ID},
	} {
		_, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{
			Project:  &model.SuggestedProject{Title: "Spec"},
			NewTasks: []model.SuggestedTask{{ClientID: "a", Title: "A", Prompt: "a", Placement: &pl}},
		})
		if !errors.Is(err, ErrInvalidTask) {
			t.Errorf("%s: want ErrInvalidTask, got %v", name, err)
		}
	}
	if ps, _ := s.ListProjects("claudio"); len(ps) != 0 {
		t.Fatalf("rejected passes left projects behind: %+v", ps)
	}
}

func TestASpecThatFollowsUpAFinishedProjectIsLinkedToIt(t *testing.T) {
	f := newPlacementFixture(t)
	res, err := f.s.ApplySuggestions("claudio", model.SuggestionsRequest{
		Project: &model.SuggestedProject{Title: "M8", SpecPath: "docs/m8.md"},
		NewTasks: []model.SuggestedTask{{ClientID: "a", Title: "A", Prompt: "a",
			Placement: &model.Placement{Mode: model.PlacementFollowUp, NewProjectTitle: "M8", LinkedProjectID: &f.finished.ID, Reason: "extends M7"}}},
	})
	if err != nil || len(res.Projects) != 1 {
		t.Fatalf("%+v, %v", res.Projects, err)
	}
	if p := res.Projects[0]; p.SpecPath != "docs/m8.md" || p.LinkedProjectID == nil || *p.LinkedProjectID != f.finished.ID {
		t.Fatalf("project: %+v", p)
	}
}

func TestSharedTitleNeedsOneLink(t *testing.T) {
	f := newPlacementFixture(t)
	other := f.shipping.ID
	for name, pls := range map[string][2]model.Placement{
		"two links": {
			{Mode: model.PlacementFollowUp, NewProjectTitle: "X", LinkedProjectID: &f.finished.ID},
			{Mode: model.PlacementFollowUp, NewProjectTitle: "X", LinkedProjectID: &other}},
		"independent and follow-up": {
			{Mode: model.PlacementIndependent, NewProjectTitle: "X"},
			{Mode: model.PlacementFollowUp, NewProjectTitle: "X", LinkedProjectID: &f.finished.ID}},
	} {
		_, err := f.s.ApplySuggestions("claudio", model.SuggestionsRequest{NewTasks: []model.SuggestedTask{
			{ClientID: "a", Title: "A", Prompt: "a", Placement: &pls[0]},
			{ClientID: "b", Title: "B", Prompt: "b", Placement: &pls[1]},
		}})
		if !errors.Is(err, ErrInvalidTask) {
			t.Errorf("%s: want ErrInvalidTask, got %v", name, err)
		}
	}
}

func TestSuggestedTaskNeedsAPrompt(t *testing.T) {
	s, _ := newStore(t)
	_, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{NewTasks: []model.SuggestedTask{{ClientID: "a", Title: "A", Prompt: " "}}})
	if !errors.Is(err, ErrInvalidTask) || !strings.Contains(err.Error(), "prompt") {
		t.Fatalf("got %v", err)
	}
}

func TestDoneProjectWithDraftDeployTaskCountsAsFinished(t *testing.T) {
	s, _ := newStore(t)
	p := newProject(t, s, "claudio", "Done")
	w := addTask(t, s, model.CreateTaskRequest{Title: "work", ProjectID: &p.ID})
	addTask(t, s, model.CreateTaskRequest{Title: "ship", ProjectID: &p.ID, Kind: model.TaskKindDeploy})
	setStatus(t, s, w.ID, model.TaskStatusDone)
	if got, _ := s.GetProject(p.ID); got.Status != model.ProjectStatusDone {
		t.Fatalf("fixture: project is %s", got.Status)
	}
	res, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{NewTasks: []model.SuggestedTask{{ClientID: "a", Title: "A", Prompt: "a",
		Placement: &model.Placement{Mode: model.PlacementFollowUp, ProjectID: &p.ID, Reason: "late"}}}})
	if err != nil || len(res.Projects) != 1 || res.Projects[0].LinkedProjectID == nil || *res.Projects[0].LinkedProjectID != p.ID {
		t.Fatalf("%+v, %v", res.Projects, err)
	}
}

func TestDependencyLinkedOnlyJoinsAnOpenProject(t *testing.T) {
	f := newPlacementFixture(t)
	res, err := f.s.ApplySuggestions("claudio", model.SuggestionsRequest{NewTasks: []model.SuggestedTask{{ClientID: "a", Title: "A", Prompt: "a",
		Placement: &model.Placement{Mode: model.PlacementDependency, LinkedProjectID: &f.live.ID, Reason: "x"}}}})
	if err != nil || len(res.Projects) != 0 || res.Tasks[0].ProjectID == nil || *res.Tasks[0].ProjectID != f.live.ID {
		t.Fatalf("%+v, %v", res, err)
	}
}
