package store

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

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
	startJob(t, s, job.ID)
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
	startJob(t, s, job.ID)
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
	startJob(t, s, job.ID)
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
	startJob(t, s, first.ID)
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
		"error":   {Error: "agent failed"},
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

// startJob puts a queued job in the running state, as a runner claiming it would.
func startJob(t *testing.T, s *Store, id int64) {
	t.Helper()
	now := s.Now().UnixMilli()
	if _, err := s.db.Exec(`UPDATE orchestrate_jobs SET status='running', claimed_by='pc', claimed_at=?, lease_until=? WHERE id=? AND status='queued'`,
		now, now+time.Hour.Milliseconds(), id); err != nil {
		t.Fatal(err)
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
			startJob(t, s, job.ID)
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
	startJob(t, s, job.ID)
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
			// A lone task that waits on nothing unfinished is a small project, follow-ups of
			// finished work included: approved at once.
			if p.Title != tc.title || linked != want || p.Status != model.ProjectStatusActive || !p.Approved {
				t.Fatalf("project %+v, want title %q linked to %d, active and approved", p, tc.title, want)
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
	_, err := f.s.ApplySuggestions("claudio", model.SuggestionsRequest{NewTasks: []model.SuggestedTask{
		{ClientID: "a", Title: "A", Prompt: "a", Placement: &model.Placement{Mode: model.PlacementFollowUp, NewProjectTitle: "X", LinkedProjectID: &f.finished.ID, Reason: "r"}},
		{ClientID: "b", Title: "B", Prompt: "b", Placement: &model.Placement{Mode: model.PlacementFollowUp, NewProjectTitle: "X", LinkedProjectID: &other, Reason: "r"}},
	}})
	if !errors.Is(err, ErrInvalidTask) {
		t.Errorf("two links: want ErrInvalidTask, got %v", err)
	}
}

// A follow-up split into several tasks: the orchestrator links the first one to the finished
// project and places the rest as independent under the same title (task #518's pass). In either
// order they share one project, linked to the finished one.
func TestSharedTitleWithOneLinkedTaskTakesItsLink(t *testing.T) {
	for name, first := range map[string]bool{"follow-up first": true, "independent first": false} {
		f := newPlacementFixture(t)
		follow := model.SuggestedTask{ClientID: "plan-1", Title: "Plan", Prompt: "p",
			Placement: &model.Placement{Mode: model.PlacementFollowUp, NewProjectTitle: "X", LinkedProjectID: &f.finished.ID, Reason: "r"}}
		indep := model.SuggestedTask{ClientID: "exec-1", Title: "Exec", Prompt: "e",
			Placement: &model.Placement{Mode: model.PlacementIndependent, NewProjectTitle: "X", Reason: "same project"}}
		tasks := []model.SuggestedTask{indep, follow}
		if first {
			tasks = []model.SuggestedTask{follow, indep}
		}
		res, err := f.s.ApplySuggestions("claudio", model.SuggestionsRequest{NewTasks: tasks})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(res.Projects) != 1 || res.Projects[0].LinkedProjectID == nil || *res.Projects[0].LinkedProjectID != f.finished.ID {
			t.Fatalf("%s: projects %+v", name, res.Projects)
		}
		for _, tk := range res.Tasks {
			if tk.ProjectID == nil || *tk.ProjectID != res.Projects[0].ID {
				t.Fatalf("%s: task %q is in project %v, want %d", name, tk.Title, tk.ProjectID, res.Projects[0].ID)
			}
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

func deployTasks(t *testing.T, s *Store, projectID int64) []model.Task {
	t.Helper()
	ts, err := s.queryTasks(`WHERE t.project_id=? AND t.kind='deploy' AND t.status!='cancelled' ORDER BY t.id`, projectID)
	if err != nil {
		t.Fatal(err)
	}
	return ts
}

// checkFinalTask fails unless the project has exactly one live deploy task and it waits on
// exactly the given tasks.
func checkFinalTask(t *testing.T, s *Store, projectID int64, want ...int64) model.Task {
	t.Helper()
	finals := deployTasks(t, s, projectID)
	if len(finals) != 1 {
		t.Fatalf("want one deploy task, got %+v", finals)
	}
	got := slices.Sorted(maps.Keys(waitsOn(t, s, finals[0].ID)))
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("the deploy task waits on %v, want %v", got, want)
	}
	return finals[0]
}

func TestANewProjectGetsAFinalTask(t *testing.T) {
	s, _ := newStore(t)
	res, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{
		Project: &model.SuggestedProject{Title: "M8", SpecPath: "docs/m8.md"},
		NewTasks: []model.SuggestedTask{
			{ClientID: "a", Title: "A", Prompt: "a"},
			{ClientID: "b", Title: "B", Prompt: "b"},
		},
		Edges: []model.SuggestedEdge{{FromKind: "task", FromClientID: "a", ToClientID: "b", Reason: "b needs a"}},
	})
	if err != nil || len(res.Tasks) != 3 || len(res.Dependencies) != 3 {
		t.Fatalf("%+v, %v", res, err)
	}
	final := checkFinalTask(t, s, res.Projects[0].ID, res.Tasks[0].ID, res.Tasks[1].ID)
	if final.ID != res.Tasks[2].ID || final.Status != model.TaskStatusDraft || final.OrchestratorNeeded || final.Title != finalTaskTitle {
		t.Fatalf("final task: %+v", final)
	}
	for _, want := range []string{"M8", "docs/m8.md", "~/.local/bin/claudio notify", "complete_task",
		"--failed", "Leave out both --link and --label when there is nothing to open", "attached to this task's deploy push"} {
		if !strings.Contains(final.Prompt, want) {
			t.Errorf("the final task's prompt does not mention %q", want)
		}
	}
	if strings.Contains(final.Prompt, "send an ntfy") || strings.Contains(final.Prompt, "ntfy skill") {
		t.Errorf("the final task's prompt still asks for ntfy: %s", final.Prompt)
	}
}

func TestTheOrchestratorsDeployTaskIsKeptAndASecondOneFolded(t *testing.T) {
	s, _ := newStore(t)
	place := &model.Placement{Mode: model.PlacementIndependent, NewProjectTitle: "M8", Reason: "new"}
	res, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{
		NewTasks: []model.SuggestedTask{
			{ClientID: "ship", Title: "Ship it", Prompt: "deploy my way", Kind: model.TaskKindDeploy, Placement: place},
			{ClientID: "a", Title: "A", Prompt: "a", Placement: place},
			{ClientID: "b", Title: "B", Prompt: "b", Placement: place},
			{ClientID: "ship2", Title: "Ship again", Prompt: "twice", Kind: model.TaskKindDeploy, Placement: place},
		},
		Edges: []model.SuggestedEdge{{FromKind: "task", FromClientID: "a", ToClientID: "ship2", Reason: "ships a"}},
	})
	if err != nil || len(res.Tasks) != 3 || len(res.SkippedEdges) != 0 {
		t.Fatalf("%+v, %v", res, err)
	}
	final := checkFinalTask(t, s, res.Projects[0].ID, res.Tasks[1].ID, res.Tasks[2].ID)
	if final.Prompt != "deploy my way" || waitsOn(t, s, final.ID)[res.Tasks[1].ID] != "ships a" {
		t.Fatalf("want the first deploy task with the orchestrator's own edge, got %+v", final)
	}
}

func TestTheFinalTaskIsRewiredWhenATaskJoins(t *testing.T) {
	for _, status := range []string{model.TaskStatusDraft, model.TaskStatusQueued, ""} {
		t.Run("final task "+status, func(t *testing.T) { // "": the project has none yet
			s, _ := newStore(t)
			p := newProject(t, s, "claudio", "Live")
			running := addTask(t, s, model.CreateTaskRequest{ProjectID: &p.ID})
			dropped := addTask(t, s, model.CreateTaskRequest{ProjectID: &p.ID})
			setStatus(t, s, running.ID, model.TaskStatusRunning)
			setStatus(t, s, dropped.ID, model.TaskStatusCancelled)
			var final model.Task
			if status != "" {
				final = addTask(t, s, model.CreateTaskRequest{ProjectID: &p.ID, Kind: model.TaskKindDeploy})
				setStatus(t, s, final.ID, status)
			}
			res, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{NewTasks: []model.SuggestedTask{
				{ClientID: "a", Title: "A", Prompt: "a", Placement: &model.Placement{Mode: model.PlacementDependency, ProjectID: &p.ID, Reason: "Live needs it"}},
			}})
			if err != nil {
				t.Fatal(err)
			}
			got := checkFinalTask(t, s, p.ID, running.ID, res.Tasks[0].ID)
			if status != "" && got.ID != final.ID {
				t.Fatalf("want the existing final task %d, got %d", final.ID, got.ID)
			}
			if reason := waitsOn(t, s, got.ID)[res.Tasks[0].ID]; reason != "Joined as dependency: Live needs it" {
				t.Fatalf("the edge should carry the placement's reason, got %q", reason)
			}
		})
	}
}

func TestNothingInAProjectWaitsForItsFinalTask(t *testing.T) {
	s, _ := newStore(t)
	p := newProject(t, s, "claudio", "Live")
	work := addTask(t, s, model.CreateTaskRequest{ProjectID: &p.ID})
	final := addTask(t, s, model.CreateTaskRequest{ProjectID: &p.ID, Kind: model.TaskKindDeploy})
	res, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{
		NewTasks: []model.SuggestedTask{{ClientID: "a", Title: "A", Prompt: "a",
			Placement: &model.Placement{Mode: model.PlacementFollowUp, ProjectID: &p.ID, Reason: "after it ships"}}},
		Edges: []model.SuggestedEdge{{FromKind: "task", FromID: final.ID, ToClientID: "a", Reason: "after it ships"}},
	})
	if err != nil || len(res.SkippedEdges) != 1 {
		t.Fatalf("%+v, %v", res, err)
	}
	checkFinalTask(t, s, p.ID, work.ID, res.Tasks[0].ID)
}

func TestTasksAddedOrCancelledByHandKeepTheFinalTaskWired(t *testing.T) {
	s, _ := newStore(t)
	p := newProject(t, s, "claudio", "Live")
	first := addTask(t, s, model.CreateTaskRequest{ProjectID: &p.ID})
	if finals := deployTasks(t, s, p.ID); len(finals) != 0 {
		t.Fatalf("only the orchestrator starts a final task, got %+v", finals)
	}
	final := addTask(t, s, model.CreateTaskRequest{ProjectID: &p.ID, Kind: model.TaskKindDeploy})
	second := addTask(t, s, model.CreateTaskRequest{ProjectID: &p.ID})
	checkFinalTask(t, s, p.ID, first.ID, second.ID)

	if _, err := s.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "again", ProjectID: &p.ID, Kind: model.TaskKindDeploy}); !errors.Is(err, ErrInvalidTask) {
		t.Fatalf("want ErrInvalidTask for a second final task, got %v", err)
	}

	cancelled, queued := model.TaskStatusCancelled, model.TaskStatusQueued
	update := func(id int64, status *string) {
		t.Helper()
		if _, err := s.UpdateTask(id, model.UpdateTaskRequest{Status: status}); err != nil {
			t.Fatal(err)
		}
	}
	update(second.ID, &cancelled)
	checkFinalTask(t, s, p.ID, first.ID)

	// A cancelled task no longer holds the final task back. (A cancelled task cannot be
	// un-cancelled any more: there is no trigger out of cancelled.)
	update(final.ID, &queued)
	if ready, _ := s.NextReadyTask(); ready != nil {
		t.Fatalf("the final task must wait for task %d, got %+v", first.ID, ready)
	}
	setStatus(t, s, first.ID, model.TaskStatusDone)
	if ready, _ := s.NextReadyTask(); ready == nil || ready.ID != final.ID {
		t.Fatalf("want the final task ready, got %+v", ready)
	}
}

func TestAReplacementJoiningTheDraftsProjectCarriesItsReason(t *testing.T) {
	s, _ := newStore(t)
	p := newProject(t, s, "claudio", "Live")
	draft := addTask(t, s, model.CreateTaskRequest{ProjectID: &p.ID})
	final := addTask(t, s, model.CreateTaskRequest{ProjectID: &p.ID, Kind: model.TaskKindDeploy})
	res, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{
		ReplaceTaskID: &draft.ID,
		NewTasks: []model.SuggestedTask{{ClientID: "a", Title: "A", Prompt: "a",
			Placement: &model.Placement{Mode: model.PlacementDependency, ProjectID: &p.ID, Reason: "split it"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	checkFinalTask(t, s, p.ID, res.Tasks[0].ID)
	if reason := waitsOn(t, s, final.ID)[res.Tasks[0].ID]; reason != "Joined as dependency: split it" {
		t.Fatalf("got reason %q", reason)
	}
	if len(res.Dependencies) != 1 || res.Dependencies[0].DepID != res.Tasks[0].ID {
		t.Fatalf("the edge should be in the result: %+v", res.Dependencies)
	}
}

func TestACancelledReplacementRewiresItsProjectWhenNothingJoins(t *testing.T) {
	s, _ := newStore(t)
	p := newProject(t, s, "claudio", "Live")
	draft := addTask(t, s, model.CreateTaskRequest{ProjectID: &p.ID})
	other := addTask(t, s, model.CreateTaskRequest{ProjectID: &p.ID})
	addTask(t, s, model.CreateTaskRequest{ProjectID: &p.ID, Kind: model.TaskKindDeploy})
	_, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{
		ReplaceTaskID: &draft.ID,
		NewTasks:      []model.SuggestedTask{{ClientID: "a", Title: "A", Prompt: "a", Placement: &model.Placement{Mode: model.PlacementIndependent, NewProjectTitle: "Else"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	checkFinalTask(t, s, p.ID, other.ID)
}

// Un-cancelling is gone altogether (no trigger leaves cancelled), so the old rule against
// restoring a second deploy task is now the general refusal.
func TestACancelledDeployTaskCannotBeRestoredBesideALiveOne(t *testing.T) {
	s, _ := newStore(t)
	p := newProject(t, s, "claudio", "Live")
	old := addTask(t, s, model.CreateTaskRequest{ProjectID: &p.ID, Kind: model.TaskKindDeploy})
	cancelled, draft := model.TaskStatusCancelled, model.TaskStatusDraft
	if _, err := s.UpdateTask(old.ID, model.UpdateTaskRequest{Status: &cancelled}); err != nil {
		t.Fatal(err)
	}
	addTask(t, s, model.CreateTaskRequest{ProjectID: &p.ID, Kind: model.TaskKindDeploy})
	if _, err := s.UpdateTask(old.ID, model.UpdateTaskRequest{Status: &draft}); !errors.Is(err, ErrTransitionRefused) {
		t.Fatalf("want ErrTransitionRefused, got %v", err)
	}
	if got, _ := s.GetTask(old.ID); got.Status != model.TaskStatusCancelled {
		t.Fatalf("status changed: %+v", got)
	}
}

func TestAReplacedDraftHandsOverItsEdges(t *testing.T) {
	s, _ := newStore(t)
	before, after := addTask(t, s, model.CreateTaskRequest{}), addTask(t, s, model.CreateTaskRequest{})
	draft := addTask(t, s, model.CreateTaskRequest{})
	for _, e := range []struct{ from, to int64 }{{before.ID, draft.ID}, {draft.ID, after.ID}} {
		if _, err := s.AddDependency(e.to, model.AddDependencyRequest{DepKind: model.DepKindTask, DepID: e.from, Reason: "by hand"}); err != nil {
			t.Fatal(err)
		}
	}
	place := &model.Placement{Mode: model.PlacementIndependent, NewProjectTitle: "Split", Reason: "new"}
	res, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{
		ReplaceTaskID: &draft.ID,
		NewTasks: []model.SuggestedTask{
			{ClientID: "a", Title: "A", Prompt: "a", Placement: place},
			{ClientID: "b", Title: "B", Prompt: "b", Placement: place},
			{ClientID: "ship", Title: "Ship", Prompt: "s", Kind: model.TaskKindDeploy, Placement: place},
		},
		Edges: []model.SuggestedEdge{{FromKind: "task", FromClientID: "a", ToClientID: "b", Reason: "b needs a"}},
	})
	if err != nil || len(res.SkippedEdges) != 0 {
		t.Fatalf("%+v, %v", res, err)
	}
	a, b, ship := res.Tasks[0].ID, res.Tasks[1].ID, res.Tasks[2].ID
	for id, want := range map[int64]map[int64]string{
		a:        {before.ID: "by hand"},
		b:        {before.ID: "by hand", a: "b needs a"},
		after.ID: {a: "by hand", b: "by hand"}, // not ship, and no longer the cancelled draft
		draft.ID: {},
	} {
		if got := waitsOn(t, s, id); !maps.Equal(got, want) {
			t.Errorf("task %d waits on %v, want %v", id, got, want)
		}
	}
	checkFinalTask(t, s, res.Projects[0].ID, a, b)
	if got, _ := s.GetTask(draft.ID); got.Status != model.TaskStatusCancelled || ship == 0 {
		t.Fatalf("draft: %+v", got)
	}
}

func TestReplacementsWithoutAPlacementStayInTheProject(t *testing.T) {
	s, _ := newStore(t)
	p := newProject(t, s, "claudio", "Live")
	draft := addTask(t, s, model.CreateTaskRequest{ProjectID: &p.ID})
	res, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{
		ReplaceTaskID: &draft.ID,
		NewTasks:      []model.SuggestedTask{{ClientID: "a", Title: "A", Prompt: "a"}, {ClientID: "b", Title: "B", Prompt: "b"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	checkFinalTask(t, s, p.ID, res.Tasks[0].ID, res.Tasks[1].ID)
}

func TestOnlyADraftOfTheAppCanBeReplaced(t *testing.T) {
	s, _ := newStore(t)
	approved, other := addTask(t, s, model.CreateTaskRequest{}), addTask(t, s, model.CreateTaskRequest{App: "mema"})
	setStatus(t, s, approved.ID, model.TaskStatusQueued)
	for name, id := range map[string]int64{"approved meanwhile": approved.ID, "another app's": other.ID, "deleted": 999} {
		_, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{
			ReplaceTaskID: &id, NewTasks: []model.SuggestedTask{{ClientID: "a", Title: "A", Prompt: "a"}},
		})
		if !errors.Is(err, ErrInvalidTask) {
			t.Errorf("%s: want ErrInvalidTask, got %v", name, err)
		}
	}
	if ts, _ := s.ListTasks("", ""); len(ts) != 2 || ts[0].Status != model.TaskStatusQueued {
		t.Fatalf("tasks changed: %+v", ts)
	}
}

func TestDraftsAPassDidNotPlaceWaitForTheNextOne(t *testing.T) {
	placed := func(replace *int64) model.SuggestionsRequest {
		return model.SuggestionsRequest{ReplaceTaskID: replace, NewTasks: []model.SuggestedTask{
			{ClientID: "a", Title: "A", Prompt: "a", Placement: &model.Placement{Mode: model.PlacementIndependent, NewProjectTitle: "A", Reason: "new"}},
		}}
	}
	for _, tc := range []struct {
		name string
		doc  string                                          // the job's document
		req  func(first model.Task) model.SuggestionsRequest // what the pass posts
		wait bool                                            // the second draft still waits, with a job
	}{
		{"placed the first draft", "", func(first model.Task) model.SuggestionsRequest { return placed(&first.ID) }, true},
		{"worked on a spec", "docs/spec.md", func(model.Task) model.SuggestionsRequest { return placed(nil) }, true},
		{"placed nothing", "", func(model.Task) model.SuggestionsRequest { return model.SuggestionsRequest{} }, false},
		{"failed", "", func(model.Task) model.SuggestionsRequest { return model.SuggestionsRequest{Error: "agent failed"} }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, now := newStore(t)
			if tc.doc != "" {
				if _, err := s.QueueOrchestrate("claudio", model.OrchestrateRequest{DocumentPath: tc.doc}); err != nil {
					t.Fatal(err)
				}
			}
			first, second := addTask(t, s, model.CreateTaskRequest{}), addTask(t, s, model.CreateTaskRequest{})
			job, err := s.ClaimOrchestrateJob("pc", time.Hour)
			if err != nil || job == nil {
				t.Fatalf("claim: %+v, %v", job, err)
			}
			*now = now.Add(time.Minute)
			during := addTask(t, s, model.CreateTaskRequest{Title: "added during the pass"})

			req := tc.req(first)
			req.JobID = job.ID
			if _, err := s.ApplySuggestions("claudio", req); err != nil {
				t.Fatal(err)
			}
			if got, _ := s.GetTask(during.ID); !got.OrchestratorNeeded || got.OrchestratorError != "" {
				t.Fatalf("the pass never saw this draft: %+v", got)
			}
			if got, _ := s.GetTask(second.ID); got.OrchestratorNeeded != tc.wait {
				t.Fatalf("second draft waits: %v, want %v", got.OrchestratorNeeded, tc.wait)
			}
			if next, _ := s.NextOrchestrateJob(); next == nil || next.ID == job.ID {
				t.Fatalf("want another pass queued, got %+v", next)
			}
		})
	}
}

func TestPlacingDraftsOneByOneEnds(t *testing.T) {
	s, _ := newStore(t)
	for range 3 {
		addTask(t, s, model.CreateTaskRequest{})
	}
	passes := 0
	for {
		job, err := s.ClaimOrchestrateJob("pc", time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		if job == nil {
			break
		}
		if passes++; passes > 10 {
			t.Fatal("the passes never end")
		}
		ts, _ := s.queryTasks(`WHERE t.status='draft' AND t.project_id IS NULL ORDER BY t.id LIMIT 1`)
		if _, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{JobID: job.ID, ReplaceTaskID: &ts[0].ID,
			NewTasks: []model.SuggestedTask{{ClientID: "a", Title: ts[0].Title, Prompt: ts[0].Prompt,
				Placement: &model.Placement{Mode: model.PlacementIndependent, NewProjectTitle: "P", Reason: "new"}}}}); err != nil {
			t.Fatal(err)
		}
	}
	if ps, _ := s.ListProjects("claudio"); passes != 3 || len(ps) != 3 {
		t.Fatalf("want 3 passes and 3 projects, got %d and %+v", passes, ps)
	}
}

func TestAReplacedDeployDraftIsReplacedByTheOrchestratorsDeployTask(t *testing.T) {
	s, _ := newStore(t)
	p := newProject(t, s, "claudio", "Live")
	first := addTask(t, s, model.CreateTaskRequest{ProjectID: &p.ID})
	old := addTask(t, s, model.CreateTaskRequest{ProjectID: &p.ID, Kind: model.TaskKindDeploy, Prompt: "generic"})
	res, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{
		ReplaceTaskID: &old.ID,
		NewTasks: []model.SuggestedTask{{ClientID: "ship", Title: "Ship", Prompt: "ship it my way", Kind: model.TaskKindDeploy,
			Placement: &model.Placement{Mode: model.PlacementDependency, ProjectID: &p.ID, Reason: "same project"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Tasks) != 1 || res.Tasks[0].Prompt != "ship it my way" {
		t.Fatalf("the orchestrator's deploy task should be created: %+v", res.Tasks)
	}
	if finals := deployTasks(t, s, p.ID); len(finals) != 1 || finals[0].ID != res.Tasks[0].ID {
		t.Fatalf("want only the new deploy task live, got %+v", finals)
	}
	checkFinalTask(t, s, p.ID, first.ID)
	if got, _ := s.GetTask(old.ID); got.Status != model.TaskStatusCancelled {
		t.Fatalf("old deploy task: %+v", got)
	}
}

func TestADeployTaskAddedByHandQueuesNoPass(t *testing.T) {
	s, _ := newStore(t)
	p := newProject(t, s, "claudio", "Live")
	task := addTask(t, s, model.CreateTaskRequest{ProjectID: &p.ID, Kind: model.TaskKindDeploy})
	if task.OrchestratorNeeded {
		t.Fatalf("a deploy task needs no placement: %+v", task)
	}
	if next, _ := s.NextOrchestrateJob(); next != nil {
		t.Fatalf("want no pass, got %+v", next)
	}
}

func TestADeployTaskNeedsAProject(t *testing.T) {
	s, _ := newStore(t)
	if _, err := s.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "ship", Kind: model.TaskKindDeploy}); !errors.Is(err, ErrInvalidTask) {
		t.Fatalf("want ErrInvalidTask, got %v", err)
	}
}

func TestWhatWaitedForAReplacedDeployDraftWaitsForTheNewDeployTask(t *testing.T) {
	s, _ := newStore(t)
	p := newProject(t, s, "claudio", "Live")
	addTask(t, s, model.CreateTaskRequest{ProjectID: &p.ID})
	old := addTask(t, s, model.CreateTaskRequest{ProjectID: &p.ID, Kind: model.TaskKindDeploy})
	outside := addTask(t, s, model.CreateTaskRequest{})
	if _, err := s.AddDependency(outside.ID, model.AddDependencyRequest{DepKind: model.DepKindTask, DepID: old.ID, Reason: "after it ships"}); err != nil {
		t.Fatal(err)
	}
	res, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{
		ReplaceTaskID: &old.ID,
		NewTasks: []model.SuggestedTask{{ClientID: "ship", Title: "Ship", Prompt: "ship my way", Kind: model.TaskKindDeploy,
			Placement: &model.Placement{Mode: model.PlacementDependency, ProjectID: &p.ID, Reason: "same project"}}},
	})
	if err != nil || len(res.Tasks) != 1 || len(res.SkippedEdges) != 0 {
		t.Fatalf("%+v, %v", res, err)
	}
	if got := waitsOn(t, s, outside.ID); !maps.Equal(got, map[int64]string{res.Tasks[0].ID: "after it ships"}) {
		t.Fatalf("the outside task waits on %v", got)
	}
}

func TestAReplacedDraftHandsItsEdgesToATaskFoldedIntoTheDeployTask(t *testing.T) {
	s, _ := newStore(t)
	p := newProject(t, s, "claudio", "Live")
	draft := addTask(t, s, model.CreateTaskRequest{ProjectID: &p.ID})
	final := addTask(t, s, model.CreateTaskRequest{ProjectID: &p.ID, Kind: model.TaskKindDeploy})
	before, after := addTask(t, s, model.CreateTaskRequest{}), addTask(t, s, model.CreateTaskRequest{})
	for _, e := range []struct{ from, to int64 }{{before.ID, draft.ID}, {draft.ID, after.ID}} {
		if _, err := s.AddDependency(e.to, model.AddDependencyRequest{DepKind: model.DepKindTask, DepID: e.from, Reason: "by hand"}); err != nil {
			t.Fatal(err)
		}
	}
	res, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{
		ReplaceTaskID: &draft.ID,
		NewTasks: []model.SuggestedTask{{ClientID: "ship", Title: "Ship", Prompt: "ship", Kind: model.TaskKindDeploy,
			Placement: &model.Placement{Mode: model.PlacementDependency, ProjectID: &p.ID, Reason: "same project"}}},
	})
	if err != nil || len(res.Tasks) != 0 || len(res.SkippedEdges) != 0 {
		t.Fatalf("%+v, %v", res, err)
	}
	if got := waitsOn(t, s, after.ID); !maps.Equal(got, map[int64]string{final.ID: "by hand"}) {
		t.Fatalf("after waits on %v", got)
	}
	if got := waitsOn(t, s, final.ID)[before.ID]; got != "by hand" {
		t.Fatalf("the deploy task should wait on the task that the draft waited on, got %q", got)
	}
}

func TestPassesThatReplaceDraftsOfAProjectEnd(t *testing.T) {
	s, _ := newStore(t)
	p := newProject(t, s, "claudio", "Live")
	x := addTask(t, s, model.CreateTaskRequest{})
	addTask(t, s, model.CreateTaskRequest{ProjectID: &p.ID})
	passes := 0
	for {
		job, err := s.ClaimOrchestrateJob("pc", time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		if job == nil {
			break
		}
		if passes++; passes > 5 {
			t.Fatal("the passes never end")
		}
		ts, err := s.queryTasks(`WHERE t.status='draft' AND t.project_id=? ORDER BY t.id DESC LIMIT 1`, p.ID)
		if err != nil || len(ts) != 1 {
			t.Fatalf("want a draft of the project to replace, got %+v, %v", ts, err)
		}
		if _, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{JobID: job.ID, ReplaceTaskID: &ts[0].ID,
			NewTasks: []model.SuggestedTask{{ClientID: "a", Title: "A", Prompt: "a"}}}); err != nil {
			t.Fatal(err)
		}
	}
	if got, _ := s.GetTask(x.ID); got.OrchestratorNeeded {
		t.Fatalf("the unplaced draft was never settled: %+v", got)
	}
}

func TestAReplacedDeployDraftHandsItsIncomingEdgesToTheNewDeployTask(t *testing.T) {
	s, _ := newStore(t)
	p := newProject(t, s, "claudio", "Live")
	old := addTask(t, s, model.CreateTaskRequest{ProjectID: &p.ID, Kind: model.TaskKindDeploy})
	outside := addTask(t, s, model.CreateTaskRequest{})
	_, qs, err := s.Ask(ask("s1", "which host?"))
	if err != nil || len(qs) != 1 {
		t.Fatalf("%+v, %v", qs, err)
	}
	for _, e := range []model.AddDependencyRequest{
		{DepKind: model.DepKindTask, DepID: outside.ID, Reason: "needs it first"},
		{DepKind: model.DepKindQuestion, DepID: qs[0].ID, Reason: "needs the answer"},
	} {
		if _, err := s.AddDependency(old.ID, e); err != nil {
			t.Fatal(err)
		}
	}
	res, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{
		ReplaceTaskID: &old.ID,
		NewTasks: []model.SuggestedTask{{ClientID: "ship", Title: "Ship", Prompt: "ship my way", Kind: model.TaskKindDeploy,
			Placement: &model.Placement{Mode: model.PlacementDependency, ProjectID: &p.ID, Reason: "same project"}}},
	})
	if err != nil || len(res.Tasks) != 1 || len(res.SkippedEdges) != 0 {
		t.Fatalf("%+v, %v", res, err)
	}
	ship := res.Tasks[0].ID
	if got := waitsOn(t, s, ship); got[outside.ID] != "needs it first" {
		t.Fatalf("the new deploy task waits on %v", got)
	}
	var reason string
	if err := s.db.QueryRow(`SELECT reason FROM task_dependencies WHERE task_id=? AND dep_kind='question' AND dep_id=?`, ship, qs[0].ID).Scan(&reason); err != nil || reason != "needs the answer" {
		t.Fatalf("the question edge: %q, %v", reason, err)
	}
}

func TestInheritedWaitsAreGuarded(t *testing.T) {
	s, _ := newStore(t)
	gone, draft := addTask(t, s, model.CreateTaskRequest{}), addTask(t, s, model.CreateTaskRequest{})
	if _, err := s.AddDependency(draft.ID, model.AddDependencyRequest{DepKind: model.DepKindTask, DepID: gone.ID, Reason: "by hand"}); err != nil {
		t.Fatal(err)
	}
	setStatus(t, s, gone.ID, model.TaskStatusCancelled)
	res, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{
		ReplaceTaskID: &draft.ID, NewTasks: []model.SuggestedTask{{ClientID: "a", Title: "A", Prompt: "a"}},
	})
	if err != nil || len(res.SkippedEdges) != 1 || res.SkippedEdges[0].FromID != gone.ID {
		t.Fatalf("want the wait on a cancelled task skipped, got %+v, %v", res.SkippedEdges, err)
	}
	if got := waitsOn(t, s, res.Tasks[0].ID); len(got) != 0 {
		t.Fatalf("the new task waits on %v", got)
	}
}

func TestAReplacementWithoutNewTasksNeedsNoDraft(t *testing.T) {
	s, _ := newStore(t)
	gone := int64(999)
	if _, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{ReplaceTaskID: &gone}); err != nil {
		t.Fatalf("a pass that places nothing has nothing to reject: %v", err)
	}
}

func TestAnUnplacedReplacementOfAFinishedProjectFollowsItUp(t *testing.T) {
	s, _ := newStore(t)
	p := newProject(t, s, "claudio", "Live")
	draft := addTask(t, s, model.CreateTaskRequest{ProjectID: &p.ID})
	final := addTask(t, s, model.CreateTaskRequest{ProjectID: &p.ID, Kind: model.TaskKindDeploy})
	setStatus(t, s, final.ID, model.TaskStatusRunning)
	res, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{
		ReplaceTaskID: &draft.ID, NewTasks: []model.SuggestedTask{{ClientID: "a", Title: "A", Prompt: "a"}},
	})
	if err != nil || len(res.Projects) != 1 {
		t.Fatalf("%+v, %v", res, err)
	}
	if proj := res.Projects[0]; proj.Title != "Follow-up to Live" || proj.LinkedProjectID == nil || *proj.LinkedProjectID != p.ID {
		t.Fatalf("project: %+v", proj)
	}
	if res.Tasks[0].ProjectID == nil || *res.Tasks[0].ProjectID != res.Projects[0].ID {
		t.Fatalf("task: %+v", res.Tasks[0])
	}
}

func TestARejectedPassFailsTheJobButKeepsLateDraftsWaiting(t *testing.T) {
	s, now := newStore(t)
	first, approved := addTask(t, s, model.CreateTaskRequest{}), addTask(t, s, model.CreateTaskRequest{})
	setStatus(t, s, approved.ID, model.TaskStatusQueued)
	job, err := s.ClaimOrchestrateJob("pc", time.Hour)
	if err != nil || job == nil {
		t.Fatalf("claim: %+v, %v", job, err)
	}
	*now = now.Add(time.Minute)
	during := addTask(t, s, model.CreateTaskRequest{})
	_, err = s.ApplySuggestions("claudio", model.SuggestionsRequest{JobID: job.ID, ReplaceTaskID: &approved.ID,
		NewTasks: []model.SuggestedTask{{ClientID: "a", Title: "A", Prompt: "a"}}})
	if !errors.Is(err, ErrInvalidTask) {
		t.Fatalf("want ErrInvalidTask, got %v", err)
	}
	if got, _ := s.GetOrchestrateJob(job.ID); got.Status != model.OrchestrateFailed || got.Error == "" {
		t.Fatalf("job: %+v", got)
	}
	if got, _ := s.GetTask(first.ID); got.OrchestratorNeeded || got.OrchestratorError == "" {
		t.Fatalf("the draft the pass saw: %+v", got)
	}
	if got, _ := s.GetTask(during.ID); !got.OrchestratorNeeded || got.OrchestratorError != "" {
		t.Fatalf("the draft added during the pass: %+v", got)
	}
}

func TestReplacingTheLastOpenDraftKeepsTheReplacementInTheProject(t *testing.T) {
	for name, place := range map[string]func(p model.Project) *model.Placement{
		"placed": func(p model.Project) *model.Placement {
			return &model.Placement{Mode: model.PlacementDependency, ProjectID: &p.ID, Reason: "same"}
		},
		"unplaced": func(model.Project) *model.Placement { return nil },
	} {
		t.Run(name, func(t *testing.T) {
			s, _ := newStore(t)
			p := newProject(t, s, "claudio", "Live")
			done := addTask(t, s, model.CreateTaskRequest{ProjectID: &p.ID})
			setStatus(t, s, done.ID, model.TaskStatusDone)
			addTask(t, s, model.CreateTaskRequest{ProjectID: &p.ID, Kind: model.TaskKindDeploy})
			x := addTask(t, s, model.CreateTaskRequest{ProjectID: &p.ID})
			res, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{ReplaceTaskID: &x.ID,
				NewTasks: []model.SuggestedTask{{ClientID: "y", Title: "Y", Prompt: "y", Placement: place(p)}}})
			if err != nil || len(res.Projects) != 0 || len(res.Tasks) != 1 {
				t.Fatalf("%+v, %v", res, err)
			}
			if got := res.Tasks[0].ProjectID; got == nil || *got != p.ID {
				t.Fatalf("the replacement left the project: %+v", res.Tasks[0])
			}
			checkFinalTask(t, s, p.ID, done.ID, res.Tasks[0].ID)
		})
	}
}

func TestAPostForAJobThatIsNotRunningIsStale(t *testing.T) {
	s, _ := newStore(t)
	addTask(t, s, model.CreateTaskRequest{})
	job, err := s.NextOrchestrateJob()
	if err != nil || job == nil {
		t.Fatalf("%+v, %v", job, err)
	}
	_, err = s.ApplySuggestions("claudio", model.SuggestionsRequest{JobID: job.ID,
		NewTasks: []model.SuggestedTask{{ClientID: "a", Title: "A", Prompt: "a"}}})
	if !errors.Is(err, ErrStalePass) {
		t.Fatalf("want ErrStalePass, got %v", err)
	}
	if ts, _ := s.ListTasks("", ""); len(ts) != 1 {
		t.Fatalf("tasks changed: %+v", ts)
	}
	if got, _ := s.GetOrchestrateJob(job.ID); got.Status != model.OrchestrateQueued {
		t.Fatalf("job: %+v", got)
	}
}

func TestAFailingJobDoesNotTurnAServerErrorIntoAnInvalidOne(t *testing.T) {
	s, _ := newStore(t)
	addTask(t, s, model.CreateTaskRequest{})
	job, err := s.ClaimOrchestrateJob("pc", time.Hour)
	if err != nil || job == nil {
		t.Fatalf("%+v, %v", job, err)
	}
	if _, err := s.db.Exec(`CREATE TRIGGER no_finish BEFORE UPDATE ON orchestrate_jobs BEGIN SELECT RAISE(ABORT, 'disk full'); END`); err != nil {
		t.Fatal(err)
	}
	gone := int64(999)
	_, err = s.ApplySuggestions("claudio", model.SuggestionsRequest{JobID: job.ID, ReplaceTaskID: &gone,
		NewTasks: []model.SuggestedTask{{ClientID: "a", Title: "A", Prompt: "a"}}})
	if err == nil || errors.Is(err, ErrInvalidTask) {
		t.Fatalf("want a plain error, got %v", err)
	}
}
