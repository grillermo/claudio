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
			if len(ts) != len(tc.tasks)+1 {
				t.Fatalf("want the tasks and their deploy task, got %+v", ts)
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

func TestSpecAndLinkedProjectsStillNeedApproval(t *testing.T) {
	t.Run("spec project", func(t *testing.T) {
		s, _ := newStore(t)
		res, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{
			Project:  &model.SuggestedProject{Title: "M8", SpecPath: "docs/m8.md"},
			NewTasks: []model.SuggestedTask{{ClientID: "a", Title: "A", Prompt: "do A"}},
		})
		if err != nil {
			t.Fatal(err)
		}
		assertUnapproved(t, s, res)
	})
	t.Run("follow-up linked to a finished project", func(t *testing.T) {
		s, _ := newStore(t)
		done := newProject(t, s, "claudio", "M7")
		merged := addTask(t, s, model.CreateTaskRequest{Title: "merged", ProjectID: &done.ID})
		setStatus(t, s, merged.ID, model.TaskStatusDone)
		res, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{NewTasks: []model.SuggestedTask{
			{ClientID: "a", Title: "A", Prompt: "do A", Placement: &model.Placement{Mode: model.PlacementFollowUp,
				NewProjectTitle: "M7 fixes", LinkedProjectID: &done.ID, Reason: "M7 is done"}},
		}})
		if err != nil {
			t.Fatal(err)
		}
		assertUnapproved(t, s, res)
	})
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
