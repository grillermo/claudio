package store

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"claudio/internal/lifecycle"
	"claudio/internal/model"
)

func TestCreateUpdateTaskAndQuestionTaskID(t *testing.T) {
	s, _ := newStore(t)
	task, err := s.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "Build the graph"})
	if err != nil {
		t.Fatal(err)
	}
	if task.Status != model.TaskStatusDraft || !task.OrchestratorNeeded || task.Title != "Build the graph" {
		t.Fatalf("unexpected draft task: %+v", task)
	}
	queued := model.TaskStatusQueued
	updated, err := s.UpdateTask(task.ID, model.UpdateTaskRequest{Status: &queued})
	if err != nil || updated.Status != model.TaskStatusQueued {
		t.Fatalf("update failed: %+v, %v", updated, err)
	}
	qs, _, err := s.Ask(model.AskRequest{
		Session:   model.Session{ID: "s1", Machine: "pc", Cwd: "/home/u/c/claudio"},
		TaskID:    &task.ID,
		Summary:   "test link",
		Questions: []model.QuestionInput{{Question: "Proceed?", Header: "Go", Options: []model.Option{{Label: "Yes"}, {Label: "No"}}}},
	})
	if err != nil || qs[0].TaskID == nil || *qs[0].TaskID != task.ID {
		t.Fatalf("expected task_id=%d on question, got %+v, %v", task.ID, qs, err)
	}
}

func TestCycleDetection(t *testing.T) {
	s, _ := newStore(t)
	a, _ := s.CreateTask(model.CreateTaskRequest{App: "claudio", Title: "A", Prompt: "a"})
	b, _ := s.CreateTask(model.CreateTaskRequest{App: "claudio", Title: "B", Prompt: "b"})
	c, _ := s.CreateTask(model.CreateTaskRequest{App: "claudio", Title: "C", Prompt: "c"})
	if _, err := s.AddDependency(b.ID, model.AddDependencyRequest{DepKind: model.DepKindTask, DepID: a.ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddDependency(c.ID, model.AddDependencyRequest{DepKind: model.DepKindTask, DepID: b.ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddDependency(a.ID, model.AddDependencyRequest{DepKind: model.DepKindTask, DepID: c.ID}); !errors.Is(err, ErrCycle) {
		t.Fatalf("want ErrCycle, got %v", err)
	}
	// Self-cycle should also be rejected.
	if _, err := s.AddDependency(a.ID, model.AddDependencyRequest{DepKind: model.DepKindTask, DepID: a.ID}); !errors.Is(err, ErrCycle) {
		t.Fatalf("want ErrCycle for self-dependency, got %v", err)
	}
}

func TestDeleteDependencyAndValidation(t *testing.T) {
	s, _ := newStore(t)

	// Invalid CreateTask inputs.
	if _, err := s.CreateTask(model.CreateTaskRequest{App: " ", Prompt: "x"}); !errors.Is(err, ErrInvalidTask) {
		t.Fatalf("want ErrInvalidTask for empty app, got %v", err)
	}
	if _, err := s.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: ""}); !errors.Is(err, ErrInvalidTask) {
		t.Fatalf("want ErrInvalidTask for empty prompt, got %v", err)
	}

	// Long prompt default title truncation.
	longPrompt := strings.Repeat("a", 80) + "\nsecond line"
	longTask, err := s.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: longPrompt})
	if err != nil {
		t.Fatal(err)
	}
	if len(longTask.Title) != 60 || !strings.HasSuffix(longTask.Title, "...") {
		t.Fatalf("unexpected truncated title: %q", longTask.Title)
	}

	// Invalid status update.
	badStatus := model.TaskStatusRunning
	if _, err := s.UpdateTask(longTask.ID, model.UpdateTaskRequest{Status: &badStatus}); !errors.Is(err, ErrInvalidTask) {
		t.Fatalf("want ErrInvalidTask for status=running, got %v", err)
	}

	// Marking done sets CompletedAt.
	// PATCH done only resolves a task that needs review: draft -> done is refused.
	setStatus(t, s, longTask.ID, model.TaskStatusNeedsReview)
	doneStatus := model.TaskStatusDone
	doneTask, err := s.UpdateTask(longTask.ID, model.UpdateTaskRequest{Status: &doneStatus})
	if err != nil || doneTask.CompletedAt == nil {
		t.Fatalf("expected CompletedAt to be set, got %+v, %v", doneTask, err)
	}

	// Dependencies: invalid dep_kind, question dependency, delete dependency.
	a, _ := s.CreateTask(model.CreateTaskRequest{App: "claudio", Title: "A", Prompt: "a"})
	b, _ := s.CreateTask(model.CreateTaskRequest{App: "claudio", Title: "B", Prompt: "b"})
	if _, err := s.AddDependency(b.ID, model.AddDependencyRequest{DepKind: "other", DepID: a.ID}); !errors.Is(err, ErrInvalidTask) {
		t.Fatalf("want ErrInvalidTask for invalid dep_kind, got %v", err)
	}

	dep, err := s.AddDependency(b.ID, model.AddDependencyRequest{DepKind: model.DepKindTask, DepID: a.ID, Reason: "needs A"})
	if err != nil || dep.ID == 0 || dep.Source != model.DepSourceUser {
		t.Fatalf("unexpected dep: %+v, %v", dep, err)
	}
	// Duplicate insert returns existing ID.
	dup, err := s.AddDependency(b.ID, model.AddDependencyRequest{DepKind: model.DepKindTask, DepID: a.ID})
	if err != nil || dup.ID != dep.ID {
		t.Fatalf("want existing dep id %d, got %+v, %v", dep.ID, dup, err)
	}

	deleted, err := s.DeleteDependency(dep.ID)
	if err != nil || deleted.ID != dep.ID || deleted.TaskID != b.ID || deleted.DepID != a.ID {
		t.Fatalf("unexpected deleted dep: %+v, %v", deleted, err)
	}
	if _, err := s.DeleteDependency(dep.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound on second delete, got %v", err)
	}
	// Now a -> b (b as dep of a) should succeed since the edge was removed.
	if _, err := s.AddDependency(a.ID, model.AddDependencyRequest{DepKind: model.DepKindTask, DepID: b.ID}); err != nil {
		t.Fatalf("expected reverse dependency to succeed after deletion, got %v", err)
	}

	// Question dependency.
	qs, _, err := s.Ask(ask("s1", "Which DB?"))
	if err != nil {
		t.Fatal(err)
	}
	qDep, err := s.AddDependency(a.ID, model.AddDependencyRequest{DepKind: model.DepKindQuestion, DepID: qs[0].ID, Source: model.DepSourceOrchestrator})
	if err != nil || qDep.Source != model.DepSourceOrchestrator {
		t.Fatalf("unexpected question dep: %+v, %v", qDep, err)
	}
	if _, err := s.AddDependency(a.ID, model.AddDependencyRequest{DepKind: model.DepKindQuestion, DepID: 99999}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound for unknown question dep, got %v", err)
	}
}

func TestMigrateTasksIdempotent(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "reopen.db")
	s1, err := Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := s1.Close(); err != nil {
		t.Fatal(err)
	}
	s2, err := Open(dbPath)
	if err != nil {
		t.Fatalf("reopen failed: %v", err)
	}
	defer s2.Close()
}

func TestCreateApproveAndReadyTask(t *testing.T) {
	s, _ := newStore(t)
	task, _ := s.CreateTask(model.CreateTaskRequest{App: "claudio", Title: "Add graph", Prompt: "Build it"})
	if ready, _ := s.NextReadyTask(); ready != nil {
		t.Fatalf("draft task must not be ready: %+v", ready)
	}
	queued := model.TaskStatusQueued
	s.UpdateTask(task.ID, model.UpdateTaskRequest{Status: &queued})
	ready, err := s.NextReadyTask()
	if err != nil || ready == nil || ready.ID != task.ID {
		t.Fatalf("want task %d ready, got %+v, %v", task.ID, ready, err)
	}
}

func TestMultiQuestionAndTaskBlocking(t *testing.T) {
	s, _ := newStore(t)
	t1, _ := s.CreateTask(model.CreateTaskRequest{App: "claudio", Title: "T1", Prompt: "first"})
	t2, _ := s.CreateTask(model.CreateTaskRequest{App: "claudio", Title: "T2", Prompt: "second"})
	qs, _, err := s.Ask(model.AskRequest{
		Session: model.Session{ID: "s1", Machine: "pc", Cwd: "/home/u/c/claudio"},
		Summary: "two decisions",
		Questions: []model.QuestionInput{
			{Question: "Q1?", Header: "Q1", Options: []model.Option{{Label: "A"}, {Label: "B"}}},
			{Question: "Q2?", Header: "Q2", Options: []model.Option{{Label: "X"}, {Label: "Y"}}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	s.AddDependency(t2.ID, model.AddDependencyRequest{DepKind: model.DepKindTask, DepID: t1.ID})
	for _, q := range qs {
		s.AddDependency(t2.ID, model.AddDependencyRequest{DepKind: model.DepKindQuestion, DepID: q.ID})
	}
	queued := model.TaskStatusQueued
	s.UpdateTask(t2.ID, model.UpdateTaskRequest{Status: &queued})

	if ready, _ := s.NextReadyTask(); ready != nil {
		t.Fatalf("t2 should be blocked, got %+v", ready)
	}
	done := model.TaskStatusDone
	setStatus(t, s, t1.ID, model.TaskStatusNeedsReview) // PATCH done resolves only a task that needs review
	s.UpdateTask(t1.ID, model.UpdateTaskRequest{Status: &done})
	s.Answer(qs[0].ID, model.Answer{Selected: []string{"A"}, Source: "app"})
	if ready, _ := s.NextReadyTask(); ready != nil {
		t.Fatalf("t2 should still be blocked by Q2, got %+v", ready)
	}
	s.Answer(qs[1].ID, model.Answer{Selected: []string{"Y"}, Source: "app"})
	ready, err := s.NextReadyTask()
	if err != nil || ready == nil || ready.ID != t2.ID {
		t.Fatalf("want t2 ready after all deps satisfied, got %+v, %v", ready, err)
	}

	upTasks, upQs, err := s.UpstreamForTask(t2.ID)
	if err != nil || len(upTasks) != 1 || upTasks[0].ID != t1.ID || len(upQs) != 2 {
		t.Fatalf("unexpected upstream for t2: tasks=%+v qs=%+v err=%v", upTasks, upQs, err)
	}
}

func TestAtomicClaimAndCompletionFlow(t *testing.T) {
	s, _ := newStore(t)
	task, _ := s.CreateTask(model.CreateTaskRequest{App: "claudio", Title: "Run me", Prompt: "go"})
	queued := model.TaskStatusQueued
	s.UpdateTask(task.ID, model.UpdateTaskRequest{Status: &queued})

	claimed, err := s.ClaimTask(task.ID, model.ClaimRequest{RunnerMachine: "pc", WorktreePath: "/w", Branch: "claudio/task-1", TmuxSession: "claude-claudio-task-1"})
	if err != nil || claimed.Status != model.TaskStatusRunning {
		t.Fatalf("claim failed: %+v, %v", claimed, err)
	}
	if _, err := s.ClaimTask(task.ID, model.ClaimRequest{RunnerMachine: "pc"}); !errors.Is(err, ErrAlreadyClaimed) {
		t.Fatalf("want ErrAlreadyClaimed, got %v", err)
	}
	comp, err := s.CompleteTask(task.ID, "finished feature")
	if err != nil || comp.Status != model.TaskStatusCompleting || comp.Summary != "finished feature" {
		t.Fatalf("complete failed: %+v, %v", comp, err)
	}
	nextComp, err := s.NextCompletingTask()
	if err != nil || nextComp == nil || nextComp.ID != task.ID {
		t.Fatalf("want completing task %d, got %+v, %v", task.ID, nextComp, err)
	}
	// Merge failure transitions to needs_review with error, then can be completed and merged cleanly.
	failed, err := s.MarkMerged(task.ID, model.MergedRequest{OK: false, Error: "merge conflict"})
	if err != nil || failed.Status != model.TaskStatusNeedsReview || failed.Error != "merge conflict" {
		t.Fatalf("failed merge unexpected: %+v, %v", failed, err)
	}
	recomp, err := s.CompleteTask(task.ID, "resolved conflict")
	if err != nil || recomp.Status != model.TaskStatusCompleting || recomp.Summary != "resolved conflict" {
		t.Fatalf("re-complete failed: %+v, %v", recomp, err)
	}
	merged, err := s.MarkMerged(task.ID, model.MergedRequest{OK: true})
	if err != nil || merged.Status != model.TaskStatusDone || merged.Error != "" || merged.CompletedAt == nil {
		t.Fatalf("merge failed: %+v, %v", merged, err)
	}
}

func TestAppGraphLinksAskedQuestionsAndWaitingState(t *testing.T) {
	s, _ := newStore(t)
	task, _ := s.CreateTask(model.CreateTaskRequest{App: "claudio", Title: "Build UI", Prompt: "go"})
	queued := model.TaskStatusQueued
	s.UpdateTask(task.ID, model.UpdateTaskRequest{Status: &queued})
	s.ClaimTask(task.ID, model.ClaimRequest{RunnerMachine: "pc"})

	qs, _, _ := s.Ask(model.AskRequest{
		Session:   model.Session{ID: "s1", Machine: "pc", Cwd: "/home/u/c/claudio"},
		TaskID:    &task.ID,
		Summary:   "need choice",
		Questions: []model.QuestionInput{{Question: "Light or dark?", Header: "Theme", Options: []model.Option{{Label: "Light"}, {Label: "Dark"}}}},
	})
	g, err := s.AppGraph("claudio")
	if err != nil {
		t.Fatal(err)
	}
	if len(g.Nodes) != 2 || len(g.Edges) != 1 {
		t.Fatalf("want 2 nodes and 1 asked_by edge, got %d nodes, %d edges", len(g.Nodes), len(g.Edges))
	}
	if g.Nodes[0].Task == nil || !g.Nodes[0].Task.WaitingForAnswer {
		t.Fatalf("want running task waiting_for_answer=true, got %+v", g.Nodes[0].Task)
	}
	if g.Edges[0].FromKind != "task" || g.Edges[0].FromID != task.ID || g.Edges[0].ToKind != "question" || g.Edges[0].ToID != qs[0].ID {
		t.Fatalf("unexpected asked_by edge: %+v", g.Edges[0])
	}
}

func TestApplySuggestionsDecomposesPlanAtomically(t *testing.T) {
	s, _ := newStore(t)
	job, err := s.QueueOrchestrate("claudio", model.OrchestrateRequest{DocumentPath: "docs/plan.md"})
	if err != nil {
		t.Fatal(err)
	}
	startJob(t, s, job.ID)
	res, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{
		JobID: job.ID,
		NewTasks: []model.SuggestedTask{
			{ClientID: "backend", Title: "Backend API", Prompt: "Build API"},
			{ClientID: "frontend", Title: "SwiftUI View", Prompt: "Build View"},
		},
		Edges: []model.SuggestedEdge{
			{FromKind: "task", FromClientID: "backend", ToClientID: "frontend", Reason: "UI calls API"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Tasks) != 2 || len(res.Dependencies) != 1 {
		t.Fatalf("got %d tasks, %d edges", len(res.Tasks), len(res.Dependencies))
	}
	if next, _ := s.NextOrchestrateJob(); next != nil {
		t.Fatalf("job should be cleared, got %+v", next)
	}
}

func TestOrchestrateSynthesisReplaceErrorAndListApps(t *testing.T) {
	s, _ := newStore(t)

	// A new draft task queues a real job for its app.
	orig, err := s.CreateTask(model.CreateTaskRequest{App: "claudio", Title: "Big task", Prompt: "split me"})
	if err != nil {
		t.Fatal(err)
	}
	job, err := s.NextOrchestrateJob()
	if err != nil || job == nil || job.ID == 0 || job.App != "claudio" || job.Summary != placeTasksSummary {
		t.Fatalf("expected a queued job for claudio, got %+v, %v", job, err)
	}

	// ApplySuggestions with ReplaceTaskID cancels original and creates replacements.
	res, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{
		ReplaceTaskID: &orig.ID,
		NewTasks:      []model.SuggestedTask{{ClientID: "sub1", Title: "Sub 1", Prompt: "part 1"}},
	})
	if err != nil || len(res.Tasks) != 1 {
		t.Fatalf("replace failed: %+v, %v", res, err)
	}
	origAfter, _ := s.GetTask(orig.ID)
	if origAfter.Status != model.TaskStatusCancelled {
		t.Fatalf("expected original task cancelled, got %s", origAfter.Status)
	}
	if next, _ := s.NextOrchestrateJob(); next != nil {
		t.Fatalf("expected no pending orchestrate job after apply, got %+v", next)
	}

	// ApplySuggestions with Error clears orchestrator_needed and records orchestrator_error.
	errTask, _ := s.CreateTask(model.CreateTaskRequest{App: "other", Title: "Draft", Prompt: "p"})
	errJob, _ := s.QueueOrchestrate("other", model.OrchestrateRequest{Summary: "plan"})
	startJob(t, s, errJob.ID)
	if _, err := s.ApplySuggestions("other", model.SuggestionsRequest{JobID: errJob.ID, Error: "llm timeout"}); err != nil {
		t.Fatal(err)
	}
	errTaskAfter, _ := s.GetTask(errTask.ID)
	if errTaskAfter.OrchestratorNeeded || errTaskAfter.OrchestratorError != "llm timeout" {
		t.Fatalf("unexpected task after error suggestion: %+v", errTaskAfter)
	}

	// ListApps summarizes tasks and open questions per app.
	queued := model.TaskStatusQueued
	s.UpdateTask(res.Tasks[0].ID, model.UpdateTaskRequest{Status: &queued})
	s.ClaimTask(res.Tasks[0].ID, model.ClaimRequest{RunnerMachine: "pc"})
	s.Ask(model.AskRequest{
		Session:   model.Session{ID: "s1", Machine: "pc", Cwd: "/home/u/c/claudio"},
		TaskID:    &res.Tasks[0].ID,
		Questions: []model.QuestionInput{{Question: "Wait?", Header: "W", Options: []model.Option{{Label: "Yes"}, {Label: "No"}}}},
	})

	apps, err := s.ListApps()
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]model.AppSummary{}
	for _, p := range apps {
		byName[p.App] = p
	}
	if got := byName["claudio"]; got.Running != 1 || got.WaitingForAnswer != 1 || got.OpenQuestions != 1 {
		t.Fatalf("unexpected claudio summary: %+v", got)
	}
	if got := byName["other"]; got.Draft != 1 {
		t.Fatalf("unexpected other summary: %+v", got)
	}
}

func TestListTasksFiltersByStatusAndRunnerMachine(t *testing.T) {
	s, _ := newStore(t)
	t1, _ := s.CreateTask(model.CreateTaskRequest{App: "claudio", Title: "T1", Prompt: "one"})
	t2, _ := s.CreateTask(model.CreateTaskRequest{App: "claudio", Title: "T2", Prompt: "two"})
	queued := model.TaskStatusQueued
	s.UpdateTask(t1.ID, model.UpdateTaskRequest{Status: &queued})
	s.UpdateTask(t2.ID, model.UpdateTaskRequest{Status: &queued})
	s.ClaimTask(t1.ID, model.ClaimRequest{RunnerMachine: "pc", TmuxSession: "claude-t1"})
	s.ClaimTask(t2.ID, model.ClaimRequest{RunnerMachine: "macmini", TmuxSession: "claude-t2"})

	got, err := s.ListTasks(model.TaskStatusRunning, "pc")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != t1.ID {
		t.Fatalf("want [t1], got %+v", got)
	}
}

func TestDeleteTaskCleansDependenciesAndQuestions(t *testing.T) {
	s, _ := newStore(t)
	t1, _ := s.CreateTask(model.CreateTaskRequest{App: "claudio", Title: "T1", Prompt: "one"})
	t2, _ := s.CreateTask(model.CreateTaskRequest{App: "claudio", Title: "T2", Prompt: "two"})
	if _, err := s.AddDependency(t2.ID, model.AddDependencyRequest{DepKind: "task", DepID: t1.ID}); err != nil {
		t.Fatal(err)
	}
	qs, _, err := s.Ask(model.AskRequest{
		Session:   model.Session{ID: "s1", Machine: "pc", Cwd: "/home/u/c/claudio"},
		TaskID:    &t1.ID,
		Questions: []model.QuestionInput{{Question: "Q?", Header: "H", Options: []model.Option{{Label: "A"}, {Label: "B"}}}},
	})
	if err != nil {
		t.Fatal(err)
	}

	deleted, err := s.DeleteTask(t1.ID)
	if err != nil || deleted.ID != t1.ID {
		t.Fatalf("DeleteTask failed: %+v, %v", deleted, err)
	}
	if _, err := s.GetTask(t1.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound after delete, got %v", err)
	}
	if _, err := s.DeleteTask(t1.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound on second delete, got %v", err)
	}

	g, err := s.AppGraph("claudio")
	if err != nil {
		t.Fatal(err)
	}
	if len(g.Edges) != 0 {
		t.Fatalf("expected all edges for deleted task removed, got %+v", g.Edges)
	}
	gotQs, err := s.Get([]int64{qs[0].ID})
	if err != nil || len(gotQs) != 0 {
		t.Fatalf("expected task's question hidden on delete, got %+v, %v", gotQs, err)
	}
	if open, err := s.List(model.StatusOpen, 50); err != nil || len(open) != 0 {
		t.Fatalf("expected open list empty, got %+v, %v", open, err)
	}
	if n, err := s.OpenCount(); err != nil || n != 0 {
		t.Fatalf("expected OpenCount=0, got %d, %v", n, err)
	}
}

func TestCreateTaskKindAndPlanPath(t *testing.T) {
	s, _ := newStore(t)
	plain, err := s.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "go"})
	if err != nil || plain.Kind != model.TaskKindTask || plain.PlanPath != "" || plain.ProjectID != nil {
		t.Fatalf("plain task: %+v, %v", plain, err)
	}
	proj := newProject(t, s, "claudio", "Live")
	for _, kind := range []string{model.TaskKindTask, model.TaskKindPlan, model.TaskKindExecute, model.TaskKindDeploy, model.TaskKindExplainer} {
		got, err := s.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "go", Kind: kind, PlanPath: " docs/p.md ", ProjectID: &proj.ID})
		if err != nil || got.Kind != kind || got.PlanPath != "docs/p.md" {
			t.Fatalf("%s: %+v, %v", kind, got, err)
		}
	}
	if _, err := s.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "go", Kind: "review"}); !errors.Is(err, ErrInvalidTask) {
		t.Fatalf("want ErrInvalidTask for an unknown kind, got %v", err)
	}
}

func TestAppGraphListsItsProjects(t *testing.T) {
	s, _ := newStore(t)
	empty, err := s.AppGraph("claudio")
	if err != nil || empty.Projects == nil || len(empty.Projects) != 0 {
		t.Fatalf("want an empty non-nil list, got %#v, %v", empty.Projects, err)
	}
	p, err := s.CreateProject(model.CreateProjectRequest{App: "claudio", Title: "M8"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateProject(model.CreateProjectRequest{App: "mema", Title: "Other"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "go", Kind: model.TaskKindPlan, ProjectID: &p.ID}); err != nil {
		t.Fatal(err)
	}
	g, err := s.AppGraph("claudio")
	if err != nil || len(g.Projects) != 1 || g.Projects[0].ID != p.ID {
		t.Fatalf("projects: %+v, %v", g.Projects, err)
	}
	if len(g.Nodes) != 1 || g.Nodes[0].Task.ProjectID == nil || *g.Nodes[0].Task.ProjectID != p.ID || g.Nodes[0].Task.Kind != model.TaskKindPlan {
		t.Fatalf("nodes: %+v", g.Nodes)
	}
}

func TestDeleteTaskQueuesSessionKillOnlyForLiveSessions(t *testing.T) {
	s, _ := newStore(t)
	draft, _ := s.CreateTask(model.CreateTaskRequest{App: "claudio", Title: "D", Prompt: "d"})
	run, _ := s.CreateTask(model.CreateTaskRequest{App: "claudio", Title: "R", Prompt: "r"})
	q := model.TaskStatusQueued
	if _, err := s.UpdateTask(run.ID, model.UpdateTaskRequest{Status: &q}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ClaimTask(run.ID, model.ClaimRequest{RunnerMachine: "pc", TmuxSession: "claude-r"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DeleteTask(draft.ID); err != nil {
		t.Fatal(err)
	}
	if k, err := s.NextSessionKill("pc"); err != nil || k != nil {
		t.Fatalf("a draft has no session to kill, got %+v, %v", k, err)
	}
	if _, err := s.DeleteTask(run.ID); err != nil {
		t.Fatal(err)
	}
	if k, err := s.NextSessionKill("mac"); err != nil || k != nil {
		t.Fatalf("another machine must not get pc's kill, got %+v, %v", k, err)
	}
	k, err := s.NextSessionKill("pc")
	if err != nil || k == nil || k.TaskID != run.ID || k.TmuxSession != "claude-r" {
		t.Fatalf("want a kill of claude-r for task %d, got %+v, %v", run.ID, k, err)
	}
	if k, err := s.NextSessionKill("pc"); err != nil || k != nil {
		t.Fatalf("want the kill taken once, got %+v, %v", k, err)
	}
}

// Retrying the merge of a needs_review task with no summary (`claudio done 89`) must keep the
// handoff summary the agent left: downstream tasks read it.
func TestRecompleteWithoutSummaryKeepsTheSummary(t *testing.T) {
	s, _ := newStore(t)
	task, _ := s.CreateTask(model.CreateTaskRequest{App: "claudio", Title: "Spec", Prompt: "go"})
	queued := model.TaskStatusQueued
	s.UpdateTask(task.ID, model.UpdateTaskRequest{Status: &queued})
	s.ClaimTask(task.ID, model.ClaimRequest{RunnerMachine: "pc"})
	s.CompleteTask(task.ID, "spec at docs/x.md; open questions: 1, 2")
	s.MarkMerged(task.ID, model.MergedRequest{OK: false, Error: "main repo has uncommitted changes"})

	recomp, err := s.CompleteTask(task.ID, "  ")
	if err != nil || recomp.Status != model.TaskStatusCompleting {
		t.Fatalf("re-complete failed: %+v, %v", recomp, err)
	}
	if recomp.Summary != "spec at docs/x.md; open questions: 1, 2" {
		t.Fatalf("summary = %q, want the original kept", recomp.Summary)
	}
}

func TestTaskConfiguredModelAndEffortSurviveClaim(t *testing.T) {
	s, _ := newStore(t)
	task, err := s.CreateTask(model.CreateTaskRequest{
		App:    "claudio",
		Title:  "Sonnet task",
		Prompt: "do work",
		Model:  "sonnet",
		Effort: "medium",
	})
	if err != nil {
		t.Fatal(err)
	}
	if task.Model != "sonnet" || task.Effort != "medium" {
		t.Fatalf("got model=%q effort=%q, want sonnet/medium", task.Model, task.Effort)
	}
	if _, err := s.Fire(task.ID, lifecycle.Approve, FireOpts{}); err != nil {
		t.Fatal(err)
	}
	claimed, err := s.ClaimTask(task.ID, model.ClaimRequest{
		RunnerMachine: "pc", TmuxSession: "t1", Agent: model.AgentClaude, Model: "opus", Effort: "high",
	})
	if err != nil {
		t.Fatal(err)
	}
	if claimed.Model != "sonnet" || claimed.Effort != "medium" {
		t.Fatalf("claim overwrote configured model/effort: got %q/%q", claimed.Model, claimed.Effort)
	}
	if claimed.ModelRequested != "opus" {
		t.Fatalf("claim ModelRequested = %q, want opus", claimed.ModelRequested)
	}
	if _, err := s.CreateTask(model.CreateTaskRequest{
		App: "claudio", Prompt: "bad effort", Effort: "extreme",
	}); !errors.Is(err, ErrInvalidTask) {
		t.Fatalf("bad effort err = %v, want ErrInvalidTask", err)
	}
	if _, err := s.CreateTask(model.CreateTaskRequest{
		App: "claudio", Prompt: "bad model", Model: "Claude Sonnet",
	}); !errors.Is(err, ErrInvalidTask) {
		t.Fatalf("bad model err = %v, want ErrInvalidTask", err)
	}
}

func TestTaskModelNameLimits(t *testing.T) {
	s, _ := newStore(t)
	create := func(m string) error {
		_, err := s.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "do work", Model: m})
		return err
	}
	for _, m := range []string{"claude-sonnet-4-6[1m]", strings.Repeat("a", 128)} {
		if err := create(m); err != nil {
			t.Errorf("model %q: %v", m, err)
		}
	}
	for _, m := range []string{"--dangerously-skip-permissions", "-m", strings.Repeat("a", 129)} {
		if err := create(m); !errors.Is(err, ErrInvalidTask) {
			t.Errorf("model %q err = %v, want ErrInvalidTask", m, err)
		}
	}
}

func TestReplacementTasksKeepModelAndEffort(t *testing.T) {
	s, now := newStore(t)
	draft := addTask(t, s, model.CreateTaskRequest{Prompt: "two things", Model: "sonnet", Effort: "high"})
	job, err := s.NextOrchestrateJob()
	if err != nil || job == nil {
		t.Fatalf("job: %+v, %v", job, err)
	}
	*now = now.Add(time.Second)
	startJob(t, s, job.ID)
	*now = now.Add(time.Second)
	res, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{
		JobID:         job.ID,
		ReplaceTaskID: &draft.ID,
		NewTasks: []model.SuggestedTask{
			{ClientID: "a", Title: "A", Prompt: "part a", Placement: &model.Placement{Mode: model.PlacementIndependent, NewProjectTitle: "P", Reason: "r"}},
			{ClientID: "b", Title: "B", Prompt: "part b"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Tasks) != 2 {
		t.Fatalf("got %d replacement tasks, want 2: %+v", len(res.Tasks), res.Tasks)
	}
	for _, task := range res.Tasks {
		if task.Model != "sonnet" || task.Effort != "high" {
			t.Errorf("task %q: model=%q effort=%q, want sonnet/high", task.Title, task.Model, task.Effort)
		}
	}
}
