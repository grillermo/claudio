package store

import (
	"testing"

	"claudio/internal/model"
)

// T7: deleting a task must not start the queued tasks that waited for its work.
func TestDeletingAnUnfinishedTaskDraftsWhatWaitedForIt(t *testing.T) {
	s, _ := newStore(t)
	x := holdFixture(t, s, model.TaskStatusQueued)
	y := holdFixture(t, s, model.TaskStatusQueued)
	held := holdFixture(t, s, model.TaskStatusQueued)
	for _, id := range []int64{y.ID, held.ID} {
		if _, err := s.AddDependency(id, model.AddDependencyRequest{DepKind: "task", DepID: x.ID}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.HoldTask(held.ID, 0); err != nil {
		t.Fatal(err)
	}
	_, demoted, err := s.DeleteTaskAt(x.ID, 0)
	if err != nil || len(demoted) != 2 {
		t.Fatalf("demoted %+v, %v", demoted, err)
	}
	wantStoredRevisions(t, s, demoted...)
	if next, err := s.NextReadyTask(); err != nil || next != nil {
		t.Fatalf("task %+v may start without the deleted work (%v)", next, err)
	}
	if got, _ := s.GetTask(y.ID); got.Status != model.TaskStatusDraft {
		t.Fatalf("dependent: %s", got.Status)
	}
	if got, _ := s.GetTask(held.ID); got.Status != model.TaskStatusOnHold || got.DisplayStatus != model.TaskStatusDraft {
		t.Fatalf("held dependent: %s/%s", got.Status, got.DisplayStatus)
	}
}

func TestDeletingADoneTaskLeavesItsDependentsQueued(t *testing.T) {
	s, _ := newStore(t)
	x := holdFixture(t, s, model.TaskStatusDone)
	y := holdFixture(t, s, model.TaskStatusQueued)
	if _, err := s.AddDependency(y.ID, model.AddDependencyRequest{DepKind: "task", DepID: x.ID}); err != nil {
		t.Fatal(err)
	}
	if _, demoted, err := s.DeleteTaskAt(x.ID, 0); err != nil || len(demoted) != 0 {
		t.Fatalf("demoted %+v, %v", demoted, err)
	}
	if next, _ := s.NextReadyTask(); next == nil || next.ID != y.ID {
		t.Fatalf("next: %+v", next)
	}
}

func TestDeletingAProjectTaskKeepsItsDeployTaskQueued(t *testing.T) {
	s, _ := newStore(t)
	p := newProject(t, s, "claudio", "P")
	x := addTask(t, s, model.CreateTaskRequest{App: "claudio", Prompt: "x", ProjectID: &p.ID})
	deploy := addTask(t, s, model.CreateTaskRequest{App: "claudio", Prompt: "ship", ProjectID: &p.ID, Kind: model.TaskKindDeploy})
	setStatus(t, s, deploy.ID, model.TaskStatusQueued)
	if _, ok := waitsOn(t, s, deploy.ID)[x.ID]; !ok {
		t.Fatal("setup: the deploy task does not wait for x")
	}
	if _, demoted, err := s.DeleteTaskAt(x.ID, 0); err != nil || len(demoted) != 0 {
		t.Fatalf("demoted %+v, %v", demoted, err)
	}
}

func TestDeletingACancelledTaskDraftsWhatWaitedForIt(t *testing.T) {
	s, _ := newStore(t)
	x := holdFixture(t, s, model.TaskStatusCancelled)
	y := holdFixture(t, s, model.TaskStatusQueued)
	if _, err := s.AddDependency(y.ID, model.AddDependencyRequest{DepKind: "task", DepID: x.ID}); err != nil {
		t.Fatal(err)
	}
	_, demoted, err := s.DeleteTaskAt(x.ID, 0)
	if err != nil || len(demoted) != 1 || demoted[0].ID != y.ID || demoted[0].Status != model.TaskStatusDraft {
		t.Fatalf("demoted %+v, %v", demoted, err)
	}
	wantStoredRevisions(t, s, demoted...)
}

// Two tasks without a project are not in the same project: a deploy task left over from a
// deleted project must not start without the work it waited for.
func TestDeletingATaskDraftsADeployTaskOfNoCommonProject(t *testing.T) {
	for name, keepDeployProject := range map[string]bool{"neither has a project": false, "only the deploy task has one": true} {
		t.Run(name, func(t *testing.T) {
			s, _ := newStore(t)
			p := newProject(t, s, "claudio", "P")
			x := addTask(t, s, model.CreateTaskRequest{App: "claudio", Prompt: "x", ProjectID: &p.ID})
			deploy := addTask(t, s, model.CreateTaskRequest{App: "claudio", Prompt: "ship", ProjectID: &p.ID, Kind: model.TaskKindDeploy})
			setStatus(t, s, deploy.ID, model.TaskStatusQueued)
			if _, err := s.DeleteProject(p.ID); err != nil {
				t.Fatal(err)
			}
			if keepDeployProject {
				other := newProject(t, s, "claudio", "Q")
				if _, err := s.db.Exec(`UPDATE tasks SET project_id=? WHERE id=?`, other.ID, deploy.ID); err != nil {
					t.Fatal(err)
				}
			}
			if _, ok := waitsOn(t, s, deploy.ID)[x.ID]; !ok {
				t.Fatal("setup: the deploy task does not wait for x")
			}
			_, demoted, err := s.DeleteTaskAt(x.ID, 0)
			if err != nil || len(demoted) != 1 || demoted[0].ID != deploy.ID || demoted[0].Status != model.TaskStatusDraft {
				t.Fatalf("demoted %+v, %v", demoted, err)
			}
			wantStoredRevisions(t, s, demoted...)
		})
	}
}

func TestDeleteTaskHidesOpenAndAnsweredQuestionsAndEdges(t *testing.T) {
	s, _ := newStore(t)
	task, err := s.CreateTask(model.CreateTaskRequest{App: "claudio", Title: "T1", Prompt: "one"})
	if err != nil {
		t.Fatal(err)
	}
	other, err := s.CreateTask(model.CreateTaskRequest{App: "claudio", Title: "T2", Prompt: "two"})
	if err != nil {
		t.Fatal(err)
	}
	cwd := "/home/u/c/claudio/.worktrees/task-1"
	qs, _, err := s.Ask(model.AskRequest{
		Session: model.Session{ID: "s1", Machine: "pc", Cwd: cwd},
		TaskID:  &task.ID,
		Questions: []model.QuestionInput{
			{Question: "Open Q?", Header: "Open", Options: []model.Option{{Label: "Yes"}, {Label: "No"}}},
			{Question: "Answered Q?", Header: "Ans", Options: []model.Option{{Label: "A"}, {Label: "B"}}},
		},
	})
	if err != nil || len(qs) != 2 {
		t.Fatalf("ask: %+v, %v", qs, err)
	}
	if _, err := s.Answer(qs[1].ID, model.Answer{Selected: []string{"A"}, Source: "app"}); err != nil {
		t.Fatal(err)
	}
	// A taskless question must stay untouched.
	taskless, _, err := s.Ask(model.AskRequest{
		Session:   model.Session{ID: "s-chat", Machine: "pc", Cwd: "/home/u/c/claudio"},
		Questions: []model.QuestionInput{{Question: "Keep me?", Header: "Keep", Options: []model.Option{{Label: "Yes"}}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Another task depends on the open question of the deleted task.
	if _, err := s.AddDependency(other.ID, model.AddDependencyRequest{DepKind: model.DepKindQuestion, DepID: qs[0].ID}); err != nil {
		t.Fatal(err)
	}

	_, effects, err := s.DeleteTaskEffects(task.ID, 0)
	if err != nil {
		t.Fatalf("DeleteTaskEffects: %v", err)
	}
	if len(effects.DeletedQuestions) != 2 {
		t.Fatalf("want 2 deleted questions, got %+v", effects.DeletedQuestions)
	}
	if len(effects.WaitingTaskIDs) != 1 || effects.WaitingTaskIDs[0] != other.ID {
		t.Fatalf("want waiting task [%d], got %+v", other.ID, effects.WaitingTaskIDs)
	}

	// Hidden from Get, List (open & answered), ForSession, OpenCount, AppGraph, ListApps.
	if got, err := s.Get([]int64{qs[0].ID, qs[1].ID}); err != nil || len(got) != 0 {
		t.Fatalf("Get: %+v, %v", got, err)
	}
	if open, err := s.List(model.StatusOpen, 50); err != nil || len(open) != 1 || open[0].ID != taskless[0].ID {
		t.Fatalf("List open: %+v, %v", open, err)
	}
	if ans, err := s.List(model.StatusAnswered, 50); err != nil || len(ans) != 0 {
		t.Fatalf("List answered: %+v, %v", ans, err)
	}
	if mine, err := s.ForSession("pc", cwd); err != nil || len(mine) != 0 {
		t.Fatalf("ForSession: %+v, %v", mine, err)
	}
	if n, err := s.OpenCount(); err != nil || n != 1 {
		t.Fatalf("OpenCount = %d (%v), want 1 (only taskless)", n, err)
	}
	g, err := s.AppGraph("claudio")
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range g.Nodes {
		if n.Kind == "question" && (n.ID == qs[0].ID || n.ID == qs[1].ID) {
			t.Fatalf("deleted question %d still in AppGraph", n.ID)
		}
	}
	if len(g.Edges) != 0 {
		t.Fatalf("dependency edge on deleted question still in graph: %+v", g.Edges)
	}
	if edges, err := s.edgesOf(other.ID); err != nil || len(edges) != 0 {
		t.Fatalf("edges of other task: %+v, %v", edges, err)
	}

	// GetAsked still sees them with Deleted=true so a waiting caller can be answered cleanly.
	asked, err := s.GetAsked([]int64{qs[0].ID, qs[1].ID})
	if err != nil || len(asked) != 2 {
		t.Fatalf("GetAsked: %+v, %v", asked, err)
	}
	if !asked[0].Deleted || asked[0].Status != model.StatusOpen {
		t.Fatalf("want open question marked Deleted, got %+v", asked[0])
	}
	if !asked[1].Deleted || asked[1].Status != model.StatusAnswered {
		t.Fatalf("want answered question marked Deleted, got %+v", asked[1])
	}

	// Re-asking the deleted open question must NOT reattach to the hidden open card.
	reasked, created, err := s.Ask(model.AskRequest{
		Session:   model.Session{ID: "s2", Machine: "pc", Cwd: cwd},
		Questions: []model.QuestionInput{{Question: "Open Q?", Header: "Open", Options: []model.Option{{Label: "Yes"}, {Label: "No"}}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(created) != 1 || reasked[0].ID == qs[0].ID {
		t.Fatalf("re-ask should create a new card, not reattach to deleted open card %d; got %+v (created %d)", qs[0].ID, reasked, len(created))
	}
}

func TestPruneOrphanedTaskQuestions(t *testing.T) {
	s, _ := newStore(t)
	// Existing task whose worktree question has task_id=NULL must NOT be touched.
	live, err := s.CreateTask(model.CreateTaskRequest{App: "daisolar", Title: "Live", Prompt: "keep"})
	if err != nil {
		t.Fatal(err)
	}
	// Taskless questions from main checkout / chat / tmp must NOT be touched.
	chatQ, _, err := s.Ask(model.AskRequest{
		Session:   model.Session{ID: "chat", Machine: "pc", Cwd: "/home/u/c/claudio"},
		Questions: []model.QuestionInput{{Question: "Chat?", Header: "Chat", Options: []model.Option{{Label: "A"}}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	liveWorktreeQ, _, err := s.Ask(model.AskRequest{
		Session:   model.Session{ID: "wt-live", Machine: "pc", Cwd: "/home/u/c/daisolar/.worktrees/task-1"},
		Questions: []model.QuestionInput{{Question: "Live WT?", Header: "Live", Options: []model.Option{{Label: "A"}}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if live.ID != 1 {
		t.Fatalf("expected live task id 1, got %d", live.ID)
	}
	// Orphaned open and answered questions from deleted task 846 (task_id=NULL).
	orphanOpen, _, err := s.Ask(model.AskRequest{
		Session:   model.Session{ID: "wt-846", Machine: "pc", Cwd: "/home/u/c/claudio/.worktrees/task-846"},
		Questions: []model.QuestionInput{{Question: "Orphan open?", Header: "O1", Options: []model.Option{{Label: "A"}}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	orphanAns, _, err := s.Ask(model.AskRequest{
		Session:   model.Session{ID: "wt-846", Machine: "pc", Cwd: "/home/u/c/claudio/.worktrees/task-846"},
		Questions: []model.QuestionInput{{Question: "Orphan ans?", Header: "O2", Options: []model.Option{{Label: "A"}}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Answer(orphanAns[0].ID, model.Answer{Selected: []string{"A"}, Source: "app"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddDependency(live.ID, model.AddDependencyRequest{DepKind: model.DepKindQuestion, DepID: orphanOpen[0].ID}); err != nil {
		t.Fatal(err)
	}

	n, err := s.PruneOrphanedTaskQuestions()
	if err != nil {
		t.Fatalf("PruneOrphanedTaskQuestions: %v", err)
	}
	if n != 2 {
		t.Fatalf("pruned %d, want 2", n)
	}
	// Idempotent on second run.
	if n2, err := s.PruneOrphanedTaskQuestions(); err != nil || n2 != 0 {
		t.Fatalf("second run pruned %d (%v), want 0", n2, err)
	}
	// Orphaned questions and their edges are gone.
	if got, _ := s.Get([]int64{orphanOpen[0].ID, orphanAns[0].ID}); len(got) != 0 {
		t.Fatalf("orphans still visible: %+v", got)
	}
	if edges, _ := s.edgesOf(live.ID); len(edges) != 0 {
		t.Fatalf("orphan dependency edge still present: %+v", edges)
	}
	// Taskless and live-task worktree questions remain intact.
	if got, _ := s.Get([]int64{chatQ[0].ID, liveWorktreeQ[0].ID}); len(got) != 2 {
		t.Fatalf("kept questions missing: %+v", got)
	}
	if count, err := s.OpenCount(); err != nil || count != 2 {
		t.Fatalf("OpenCount = %d (%v), want 2", count, err)
	}
}
