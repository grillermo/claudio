package store

import (
	"testing"

	"claudio/internal/model"
)

// placeDraft runs one orchestrator pass that replaces the user's unplaced draft with tasks.
func placeDraft(t *testing.T, s *Store, draft model.Task, tasks []model.SuggestedTask, edges []model.SuggestedEdge) model.SuggestionsResult {
	t.Helper()
	jobs, _ := s.ListOrchestrateJobs()
	startJob(t, s, jobs[len(jobs)-1].ID)
	res, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{
		JobID: jobs[len(jobs)-1].ID, ReplaceTaskID: &draft.ID, NewTasks: tasks, Edges: edges,
	})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func independent(id, title string) model.SuggestedTask {
	return model.SuggestedTask{ClientID: id, Title: title, Prompt: "do " + title,
		Placement: &model.Placement{Mode: model.PlacementIndependent, NewProjectTitle: "Solo", Reason: "stands alone"}}
}

func projectTasks(t *testing.T, s *Store, projectID int64) []model.Task {
	t.Helper()
	ts, err := s.queryTasks(`WHERE t.project_id=? AND t.status!='cancelled' ORDER BY t.id ASC`, projectID)
	if err != nil {
		t.Fatal(err)
	}
	return ts
}

func TestSmallProjectsAreApprovedAndQueued(t *testing.T) {
	for _, tc := range []struct {
		name  string
		tasks []model.SuggestedTask
		edges []model.SuggestedEdge
	}{
		{name: "one task", tasks: []model.SuggestedTask{independent("a", "Typo")}},
		{name: "two tasks", tasks: []model.SuggestedTask{independent("a", "A"), independent("b", "B")}},
		{name: "two tasks, one waiting on the other",
			tasks: []model.SuggestedTask{independent("a", "A"), independent("b", "B")},
			edges: []model.SuggestedEdge{{FromKind: "task", FromClientID: "a", ToClientID: "b", Reason: "b needs a"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := newStore(t)
			draft := addTask(t, s, model.CreateTaskRequest{Prompt: "fix the typo"})
			res := placeDraft(t, s, draft, tc.tasks, tc.edges)
			if len(res.Projects) != 1 || !res.Projects[0].Approved || len(res.SkippedEdges) != 0 {
				t.Fatalf("want one approved project, got %+v (skipped %+v)", res.Projects, res.SkippedEdges)
			}
			ts := projectTasks(t, s, res.Projects[0].ID)
			want := len(tc.tasks) + 1 // and the deploy task
			if len(tc.tasks) == 1 {
				want = 1 // a very simple project has no deploy task
			}
			if len(ts) != want {
				t.Fatalf("want %d tasks, got %+v", want, ts)
			}
			for _, tk := range ts {
				if tk.Status != model.TaskStatusQueued {
					t.Errorf("task %d (%s) is %s, want queued", tk.ID, tk.Title, tk.Status)
				}
			}
			for _, tk := range res.Tasks {
				if tk.Status != model.TaskStatusQueued {
					t.Errorf("result reports task %d as %s, want queued", tk.ID, tk.Status)
				}
			}
		})
	}
}

// A very simple project, one task and nothing else, gets no deploy task until a second task joins.
func TestASingleTaskProjectHasNoDeployTaskUntilASecondTaskJoins(t *testing.T) {
	s, _ := newStore(t)
	draft := addTask(t, s, model.CreateTaskRequest{Prompt: "research React libraries"})
	res := placeDraft(t, s, draft, []model.SuggestedTask{independent("a", "Research")}, nil)
	if len(res.Projects) != 1 || !res.Projects[0].Approved {
		t.Fatalf("want one approved project, got %+v", res.Projects)
	}
	proj := res.Projects[0]
	ts := projectTasks(t, s, proj.ID)
	if len(ts) != 1 || ts[0].Kind != model.TaskKindTask || ts[0].Status != model.TaskStatusQueued {
		t.Fatalf("want only the queued research task, got %+v", ts)
	}
	for _, tk := range res.Tasks {
		if tk.Kind == model.TaskKindDeploy {
			t.Fatalf("the pass created a deploy task: %+v", tk)
		}
	}

	second := addTask(t, s, model.CreateTaskRequest{Prompt: "now ship a demo"})
	placeDraft(t, s, second, []model.SuggestedTask{{ClientID: "b", Title: "Demo", Prompt: "ship a demo",
		Placement: &model.Placement{Mode: model.PlacementFollowUp, ProjectID: &proj.ID, Reason: "builds on the research"}}},
		[]model.SuggestedEdge{{FromKind: "task", FromID: ts[0].ID, ToClientID: "b", Reason: "needs the research"}})
	ts = projectTasks(t, s, proj.ID)
	if len(ts) != 3 || ts[2].Kind != model.TaskKindDeploy {
		t.Fatalf("want the two tasks and a new deploy task, got %+v", ts)
	}
	deps, err := s.edgesOf(ts[2].ID)
	if err != nil {
		t.Fatal(err)
	}
	waits := map[int64]bool{}
	for _, d := range deps {
		if d.TaskID == ts[2].ID && d.DepKind == model.DepKindTask {
			waits[d.DepID] = true
		}
	}
	if !waits[ts[0].ID] || !waits[ts[1].ID] {
		t.Fatalf("the deploy task should wait for both tasks, got %+v", deps)
	}
}

func TestASingleTaskProjectIsDoneWhenItsTaskIs(t *testing.T) {
	s, _ := newStore(t)
	draft := addTask(t, s, model.CreateTaskRequest{Prompt: "answer a question"})
	res := placeDraft(t, s, draft, []model.SuggestedTask{independent("a", "Question")}, nil)
	ts := projectTasks(t, s, res.Projects[0].ID)
	if len(ts) != 1 {
		t.Fatalf("want one task, got %+v", ts)
	}
	if p, err := s.GetProject(res.Projects[0].ID); err != nil || p.Status != model.ProjectStatusActive {
		t.Fatalf("before: %+v, %v; want active", p, err)
	}
	setStatus(t, s, ts[0].ID, model.TaskStatusDone)
	if p, err := s.GetProject(res.Projects[0].ID); err != nil || p.Status != model.ProjectStatusDone {
		t.Fatalf("after: %+v, %v; want done", p, err)
	}
}

func TestSpecProjectsStillNeedApproval(t *testing.T) {
	s, _ := newStore(t)
	res, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{
		Project:  &model.SuggestedProject{Title: "M8", SpecPath: "docs/m8.md"},
		NewTasks: []model.SuggestedTask{{ClientID: "a", Title: "A", Prompt: "do A"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	assertUnapproved(t, s, res)
}

// finishedWork returns a finished project and its done task.
func finishedWork(t *testing.T, s *Store) (model.Project, model.Task) {
	t.Helper()
	done := newProject(t, s, "claudio", "M7")
	merged := addTask(t, s, model.CreateTaskRequest{Title: "merged", ProjectID: &done.ID})
	setStatus(t, s, merged.ID, model.TaskStatusDone)
	return done, merged
}

func followUp(id string, linked int64) model.SuggestedTask {
	return model.SuggestedTask{ClientID: id, Title: id, Prompt: "do " + id, Placement: &model.Placement{
		Mode: model.PlacementFollowUp, NewProjectTitle: "M7 fixes", LinkedProjectID: &linked, Reason: "M7 is done"}}
}

func TestSmallFollowUpsOfFinishedWorkAreApproved(t *testing.T) {
	for _, tc := range []struct {
		name     string
		edge     bool // from the done task
		question bool // an edge from an answered question
		tasks    []string
	}{
		{name: "linked, no edge", tasks: []string{"a"}},
		{name: "waits on a done task", edge: true, tasks: []string{"a"}},
		{name: "two tasks waiting on a done task", edge: true, tasks: []string{"a", "b"}},
		{name: "waits on an answered question", question: true, tasks: []string{"a"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := newStore(t)
			done, merged := finishedWork(t, s)
			var tasks []model.SuggestedTask
			var edges []model.SuggestedEdge
			for _, id := range tc.tasks {
				tasks = append(tasks, followUp(id, done.ID))
				if tc.edge {
					edges = append(edges, model.SuggestedEdge{FromKind: "task", FromID: merged.ID, ToClientID: id, Reason: "fixes it"})
				}
			}
			if tc.question {
				qs, _, err := s.Ask(model.AskRequest{Session: model.Session{ID: "s", Machine: "pc", Cwd: "/c/claudio"}, Summary: "sum",
					Questions: []model.QuestionInput{{Question: "Which?", Header: "H", Options: []model.Option{{Label: "x"}}}}})
				if err != nil {
					t.Fatal(err)
				}
				if _, err := s.db.Exec(`UPDATE questions SET status='answered' WHERE id=?`, qs[0].ID); err != nil {
					t.Fatal(err)
				}
				edges = append(edges, model.SuggestedEdge{FromKind: "question", FromID: qs[0].ID, ToClientID: "a", Reason: "answered"})
			}
			draft := addTask(t, s, model.CreateTaskRequest{Prompt: "fix it"})
			res := placeDraft(t, s, draft, tasks, edges)
			if len(res.Projects) != 1 || !res.Projects[0].Approved || len(res.SkippedEdges) != 0 {
				t.Fatalf("want one approved project, got %+v (skipped %+v)", res.Projects, res.SkippedEdges)
			}
			for _, tk := range projectTasks(t, s, res.Projects[0].ID) {
				if tk.Status != model.TaskStatusQueued {
					t.Errorf("task %d (%s) is %s, want queued", tk.ID, tk.Title, tk.Status)
				}
			}
		})
	}
}

// A follow-up of finished work that also waits on unfinished work, or is too big, stays a draft.
func TestOtherFollowUpsStillNeedApproval(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status string // of the other task it waits on
		tasks  []string
	}{
		{name: "draft upstream", status: model.TaskStatusDraft, tasks: []string{"a"}},
		{name: "running upstream", status: model.TaskStatusRunning, tasks: []string{"a"}},
		{name: "three tasks", status: model.TaskStatusDone, tasks: []string{"a", "b", "c"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := newStore(t)
			done, merged := finishedWork(t, s)
			proj := newProject(t, s, "claudio", "Other")
			other := addTask(t, s, model.CreateTaskRequest{Title: "other", ProjectID: &proj.ID})
			setStatus(t, s, other.ID, tc.status)
			var tasks []model.SuggestedTask
			var edges []model.SuggestedEdge
			for _, id := range tc.tasks {
				tasks = append(tasks, followUp(id, done.ID))
				edges = append(edges, model.SuggestedEdge{FromKind: "task", FromID: merged.ID, ToClientID: id, Reason: "fixes it"})
			}
			edges = append(edges, model.SuggestedEdge{FromKind: "task", FromID: other.ID, ToClientID: "a", Reason: "after it"})
			draft := addTask(t, s, model.CreateTaskRequest{Prompt: "fix it"})
			assertUnapproved(t, s, placeDraft(t, s, draft, tasks, edges))
		})
	}
}

// assertUnapproved checks that a pass started one project, left it unapproved and its tasks draft.
func assertUnapproved(t *testing.T, s *Store, res model.SuggestionsResult) {
	t.Helper()
	if len(res.Projects) != 1 || res.Projects[0].Approved {
		t.Fatalf("want one unapproved project, got %+v (skipped %+v)", res.Projects, res.SkippedEdges)
	}
	for _, tk := range projectTasks(t, s, res.Projects[0].ID) {
		if tk.Status != model.TaskStatusDraft {
			t.Errorf("task %d (%s) is %s, want draft", tk.ID, tk.Title, tk.Status)
		}
	}
}

func TestTasksWithEdgesOrCompanionsStillNeedApproval(t *testing.T) {
	for _, tc := range []struct {
		name  string
		tasks []model.SuggestedTask
		edges func(other, q int64) []model.SuggestedEdge
	}{
		{name: "three tasks in the project",
			tasks: []model.SuggestedTask{independent("a", "A"), independent("b", "B"), independent("c", "C")}},
		{name: "two tasks, and another task waits on one",
			tasks: []model.SuggestedTask{independent("a", "A"), independent("b", "B")},
			edges: func(other, _ int64) []model.SuggestedEdge {
				return []model.SuggestedEdge{
					{FromKind: "task", FromClientID: "a", ToClientID: "b", Reason: "b needs a"},
					{FromKind: "task", FromClientID: "b", ToID: other, Reason: "needs b"},
				}
			}},
		{name: "another task waits on it",
			tasks: []model.SuggestedTask{independent("a", "A")},
			edges: func(other, _ int64) []model.SuggestedEdge {
				return []model.SuggestedEdge{{FromKind: "task", FromClientID: "a", ToID: other, Reason: "needs a"}}
			}},
		{name: "it waits on another task",
			tasks: []model.SuggestedTask{independent("a", "A")},
			edges: func(other, _ int64) []model.SuggestedEdge {
				return []model.SuggestedEdge{{FromKind: "task", FromID: other, ToClientID: "a", Reason: "after it"}}
			}},
		{name: "it waits on a question",
			tasks: []model.SuggestedTask{independent("a", "A")},
			edges: func(_, q int64) []model.SuggestedEdge {
				return []model.SuggestedEdge{{FromKind: "question", FromID: q, ToClientID: "a", Reason: "needs the answer"}}
			}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := newStore(t)
			proj := newProject(t, s, "claudio", "Other")
			other := addTask(t, s, model.CreateTaskRequest{Title: "other", ProjectID: &proj.ID})
			qs, _, err := s.Ask(model.AskRequest{Session: model.Session{ID: "s", Machine: "pc", Cwd: "/c/claudio"}, Summary: "sum",
				Questions: []model.QuestionInput{{Question: "Which?", Header: "H", Options: []model.Option{{Label: "x"}}}}})
			if err != nil {
				t.Fatal(err)
			}
			draft := addTask(t, s, model.CreateTaskRequest{Prompt: "something"})
			var edges []model.SuggestedEdge
			if tc.edges != nil {
				edges = tc.edges(other.ID, qs[0].ID)
			}
			assertUnapproved(t, s, placeDraft(t, s, draft, tc.tasks, edges))
		})
	}
}
