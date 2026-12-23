package store

import (
	"fmt"
	"testing"

	"claudio/internal/model"
)

func TestEveryTaskReadPathCarriesItsProjectTitle(t *testing.T) {
	s, _ := newStore(t)
	p := newProject(t, s, "claudio", "Voice task sorting")
	in := addTask(t, s, model.CreateTaskRequest{Title: "in", Prompt: "sort voice tasks", ProjectID: &p.ID})
	out := addTask(t, s, model.CreateTaskRequest{Title: "out", Prompt: "sort voice notes"})
	check := func(where string, ts []model.Task) {
		t.Helper()
		seen := 0
		for _, task := range ts {
			want := ""
			if task.ID == in.ID {
				want = "Voice task sorting"
			}
			if task.ID == in.ID || task.ID == out.ID {
				seen++
			}
			if task.ProjectTitle != want {
				t.Errorf("%s: task %d has project_title %q, want %q", where, task.ID, task.ProjectTitle, want)
			}
		}
		if seen == 0 {
			t.Errorf("%s: no task read", where)
		}
	}
	got, err := s.GetTask(in.ID)
	if err != nil {
		t.Fatal(err)
	}
	check("get", []model.Task{got})
	if in.ProjectTitle != "Voice task sorting" {
		t.Errorf("create: project_title %q", in.ProjectTitle)
	}
	list, err := s.ListTasks("", "")
	if err != nil {
		t.Fatal(err)
	}
	check("list", list)
	g, err := s.AppGraph("claudio")
	if err != nil {
		t.Fatal(err)
	}
	var nodes []model.Task
	for _, n := range g.Nodes {
		if n.Task != nil {
			nodes = append(nodes, *n.Task)
		}
	}
	check("graph", nodes)
	for _, id := range []int64{in.ID, out.ID} {
		setStatus(t, s, id, model.TaskStatusDone)
	}
	page, err := s.ListDoneTasksPage(10, nil)
	if err != nil {
		t.Fatal(err)
	}
	check("page", page.Tasks)
	found, err := s.SearchDoneTasks("sort", 10, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(found.Tasks) != 2 {
		t.Fatalf("search found %+v", found.Tasks)
	}
	check("search", found.Tasks)
}

func TestAPassTaskWithoutAProjectJoinsTheOneProjectItIsWiredTo(t *testing.T) {
	s, _ := newStore(t)
	p := newProject(t, s, "claudio", "Live")
	a := addTask(t, s, model.CreateTaskRequest{ProjectID: &p.ID})
	res, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{
		NewTasks: []model.SuggestedTask{{ClientID: "n", Title: "N", Prompt: "n"}},
		Edges:    []model.SuggestedEdge{{FromKind: "task", FromID: a.ID, ToClientID: "n", Reason: "n needs a"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	n, err := s.GetTask(res.Tasks[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if n.ProjectID == nil || *n.ProjectID != p.ID || n.ProjectTitle != "Live" {
		t.Fatalf("want task in project %d (Live), got %+v", p.ID, n)
	}
	if res.Tasks[0].ProjectID == nil || *res.Tasks[0].ProjectID != p.ID {
		t.Fatalf("the pass result should show the project: %+v", res.Tasks[0])
	}
	checkFinalTask(t, s, p.ID, a.ID, n.ID)
}

func TestAPassTaskWiredToTwoProjectsStaysWithoutOne(t *testing.T) {
	s, _ := newStore(t)
	p1, p2 := newProject(t, s, "claudio", "One"), newProject(t, s, "claudio", "Two")
	a := addTask(t, s, model.CreateTaskRequest{ProjectID: &p1.ID})
	b := addTask(t, s, model.CreateTaskRequest{ProjectID: &p2.ID})
	res, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{
		NewTasks: []model.SuggestedTask{{ClientID: "n", Title: "N", Prompt: "n"}},
		Edges: []model.SuggestedEdge{
			{FromKind: "task", FromID: a.ID, ToClientID: "n", Reason: "r"},
			{FromKind: "task", FromID: b.ID, ToClientID: "n", Reason: "r"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	n, _ := s.GetTask(res.Tasks[0].ID)
	if n.ProjectID != nil || n.ProjectTitle != "" {
		t.Fatalf("want no project, got %+v", n)
	}
}

func TestAPassTaskDoesNotJoinADoneProject(t *testing.T) {
	s, _ := newStore(t)
	p := newProject(t, s, "claudio", "M7")
	a := addTask(t, s, model.CreateTaskRequest{ProjectID: &p.ID})
	setStatus(t, s, a.ID, model.TaskStatusDone)
	res, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{
		NewTasks: []model.SuggestedTask{{ClientID: "n", Title: "N", Prompt: "n"}},
		Edges:    []model.SuggestedEdge{{FromKind: "task", FromID: a.ID, ToClientID: "n", Reason: "r"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	n, _ := s.GetTask(res.Tasks[0].ID)
	if n.ProjectID != nil {
		t.Fatalf("a done project takes no task, got %+v", n)
	}
}

func TestAHandDrawnEdgeGivesAHandTaskItsProject(t *testing.T) {
	s, _ := newStore(t)
	p := newProject(t, s, "claudio", "Live")
	a := addTask(t, s, model.CreateTaskRequest{ProjectID: &p.ID})
	final := addTask(t, s, model.CreateTaskRequest{ProjectID: &p.ID, Kind: model.TaskKindDeploy})
	hand := addTask(t, s, model.CreateTaskRequest{Title: "by hand"})
	if hand.ProjectID != nil {
		t.Fatalf("a hand task starts without a project: %+v", hand)
	}
	_, joined, err := s.AddUserDependency(a.ID, model.AddDependencyRequest{DepKind: model.DepKindTask, DepID: hand.ID, Reason: "a needs it"})
	if err != nil {
		t.Fatal(err)
	}
	if len(joined) != 1 || joined[0].ID != hand.ID || joined[0].ProjectTitle != "Live" {
		t.Fatalf("want the hand task to join Live, got %+v", joined)
	}
	if got := checkFinalTask(t, s, p.ID, a.ID, hand.ID); got.ID != final.ID {
		t.Fatalf("want the existing deploy task %d, got %d", final.ID, got.ID)
	}

	// A task that waits on a project's deploy task follows the project up: it does not join it.
	after := addTask(t, s, model.CreateTaskRequest{Title: "after"})
	_, joined, err = s.AddUserDependency(after.ID, model.AddDependencyRequest{DepKind: model.DepKindTask, DepID: final.ID})
	if err != nil || len(joined) != 0 {
		t.Fatalf("want no join, got %+v, %v", joined, err)
	}

	// Two projects involved: nothing joins.
	q := newProject(t, s, "claudio", "Other")
	b := addTask(t, s, model.CreateTaskRequest{ProjectID: &q.ID})
	loose := addTask(t, s, model.CreateTaskRequest{Title: "loose"})
	free := addTask(t, s, model.CreateTaskRequest{Title: "free"})
	if _, joined, err = s.AddUserDependency(loose.ID, model.AddDependencyRequest{DepKind: model.DepKindTask, DepID: free.ID}); err != nil || len(joined) != 0 {
		t.Fatalf("both ends without a project: %+v, %v", joined, err)
	}
	if _, err := s.AddDependency(loose.ID, model.AddDependencyRequest{DepKind: model.DepKindTask, DepID: b.ID}); err != nil {
		t.Fatal(err)
	}
	c := addTask(t, s, model.CreateTaskRequest{ProjectID: &p.ID})
	if _, joined, err = s.AddUserDependency(c.ID, model.AddDependencyRequest{DepKind: model.DepKindTask, DepID: loose.ID}); err != nil || len(joined) != 0 {
		t.Fatalf("want no join with two projects, got %+v, %v", joined, err)
	}
}

// A draft that joins an approved project is approved for whoever wired it: the orchestrator
// for a pass, the user for a hand-drawn edge.
func TestAnAdoptedDraftIsApprovedByWhoeverWiredIt(t *testing.T) {
	s, _ := newStore(t)
	p := newProject(t, s, "claudio", "Live")
	a := addTask(t, s, model.CreateTaskRequest{ProjectID: &p.ID})
	if _, err := s.ApproveProject(p.ID); err != nil {
		t.Fatal(err)
	}
	approvedBy := func(id int64) string {
		t.Helper()
		got, err := s.ListTransitions(id)
		if err != nil {
			t.Fatal(err)
		}
		for _, tr := range got {
			if tr.Trigger == "approve" {
				return tr.Actor
			}
		}
		t.Fatalf("task %d has no approve row: %+v", id, got)
		return ""
	}

	res, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{
		NewTasks: []model.SuggestedTask{{ClientID: "n", Title: "N", Prompt: "n"}},
		Edges:    []model.SuggestedEdge{{FromKind: "task", FromID: a.ID, ToClientID: "n", Reason: "n needs a"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := approvedBy(res.Tasks[0].ID); got != "orchestrator" {
		t.Fatalf("a pass approved as %q", got)
	}

	hand := addTask(t, s, model.CreateTaskRequest{Title: "by hand"})
	if _, err := s.db.Exec(`UPDATE tasks SET orchestrator_needed=0 WHERE id=?`, hand.ID); err != nil {
		t.Fatal(err)
	}
	if _, joined, err := s.AddUserDependency(a.ID, model.AddDependencyRequest{DepKind: model.DepKindTask, DepID: hand.ID}); err != nil || len(joined) != 1 {
		t.Fatalf("%+v, %v", joined, err)
	}
	if got := approvedBy(hand.ID); got != "user" {
		t.Fatalf("a hand-drawn edge approved as %q", got)
	}
}

// A follow-up always gets an edge from its originator, done or not (task #448). From a done
// task that edge leaves the done task as it was, is already satisfied, and gives the follow-up
// the originator's project only when that project can still take a task.
func TestAFollowUpEdgeFromADoneTask(t *testing.T) {
	s, _ := newStore(t)
	follow := func(original model.Task) (model.Task, []model.Task) {
		t.Helper()
		f := addTask(t, s, model.CreateTaskRequest{Title: fmt.Sprintf("follow-up to %d", original.ID)})
		_, joined, err := s.AddUserDependency(f.ID, model.AddDependencyRequest{DepKind: model.DepKindTask,
			DepID: original.ID, Reason: fmt.Sprintf("Follow-up to task #%d", original.ID)})
		if err != nil {
			t.Fatal(err)
		}
		f, _ = s.GetTask(f.ID)
		after, _ := s.GetTask(original.ID)
		if after.Status != model.TaskStatusDone || (after.ProjectID == nil) != (original.ProjectID == nil) ||
			(after.ProjectID != nil && *after.ProjectID != *original.ProjectID) {
			t.Fatalf("the done original changed: %+v", after)
		}
		return f, joined
	}

	// No project on either end: nothing joins, and the follow-up does not wait.
	loose := addTask(t, s, model.CreateTaskRequest{Title: "loose"})
	setStatus(t, s, loose.ID, model.TaskStatusDone)
	loose, _ = s.GetTask(loose.ID)
	f, joined := follow(loose)
	if len(joined) != 0 || f.ProjectID != nil {
		t.Fatalf("want no project, got %+v %+v", f, joined)
	}
	setStatus(t, s, f.ID, model.TaskStatusQueued)
	if next, err := s.NextReadyTask(); err != nil || next == nil || next.ID != f.ID {
		t.Fatalf("an edge from a done task is satisfied: want %d ready, got %+v, %v", f.ID, next, err)
	}
	setStatus(t, s, f.ID, model.TaskStatusDraft)

	// A done project takes no task.
	closed := newProject(t, s, "claudio", "Closed")
	a := addTask(t, s, model.CreateTaskRequest{ProjectID: &closed.ID})
	setStatus(t, s, a.ID, model.TaskStatusDone)
	a, _ = s.GetTask(a.ID)
	if p, _ := s.GetProject(closed.ID); p.Status != model.ProjectStatusDone {
		t.Fatalf("setup: want a done project, got %+v", p)
	}
	if f, joined = follow(a); len(joined) != 0 || f.ProjectID != nil {
		t.Fatalf("a done project takes no task, got %+v %+v", f, joined)
	}
	if p, _ := s.GetProject(closed.ID); p.Status != model.ProjectStatusDone {
		t.Fatalf("the done project changed: %+v", p)
	}

	// A live project still takes it, and its deploy task waits on it.
	live := newProject(t, s, "claudio", "Live")
	b := addTask(t, s, model.CreateTaskRequest{ProjectID: &live.ID})
	open := addTask(t, s, model.CreateTaskRequest{ProjectID: &live.ID})
	final := addTask(t, s, model.CreateTaskRequest{ProjectID: &live.ID, Kind: model.TaskKindDeploy})
	setStatus(t, s, b.ID, model.TaskStatusDone)
	b, _ = s.GetTask(b.ID)
	f, joined = follow(b)
	if len(joined) != 1 || f.ProjectID == nil || *f.ProjectID != live.ID {
		t.Fatalf("want the follow-up in Live, got %+v %+v", f, joined)
	}
	if got := checkFinalTask(t, s, live.ID, b.ID, open.ID, f.ID); got.ID != final.ID {
		t.Fatalf("want the existing deploy task %d, got %d", final.ID, got.ID)
	}
}
