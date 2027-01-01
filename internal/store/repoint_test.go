package store

import (
	"errors"
	"testing"

	"claudio/internal/model"
)

func taskDep(t *testing.T, s *Store, taskID, depID int64) model.Dependency {
	t.Helper()
	dep, err := s.AddDependency(taskID, model.AddDependencyRequest{DepKind: model.DepKindTask, DepID: depID,
		Source: model.DepSourceOrchestrator, Reason: "b needs a"})
	if err != nil {
		t.Fatal(err)
	}
	return dep
}

func TestRepointMovesTheEdgeToAnotherTask(t *testing.T) {
	s, _ := newStore(t)
	a, b, c := addTask(t, s, model.CreateTaskRequest{}), addTask(t, s, model.CreateTaskRequest{}), addTask(t, s, model.CreateTaskRequest{})
	edge := taskDep(t, s, b.ID, a.ID)
	old, dep, joined, err := s.RepointUserDependency(edge.ID, c.ID)
	if err != nil || len(joined) != 0 {
		t.Fatalf("%+v, %v", joined, err)
	}
	if old.ID != edge.ID || old.TaskID != b.ID {
		t.Fatalf("old: %+v", old)
	}
	if dep.TaskID != c.ID || dep.DepID != a.ID || dep.Source != model.DepSourceUser || dep.Reason != "" {
		t.Fatalf("new: %+v", dep)
	}
	if got := waitsOn(t, s, b.ID); len(got) != 0 {
		t.Fatalf("the old task still waits on %v", got)
	}
	if _, ok := waitsOn(t, s, c.ID)[a.ID]; !ok {
		t.Fatal("the new task does not wait")
	}
	// The same waiting task again: nothing changes.
	old, same, _, err := s.RepointUserDependency(dep.ID, c.ID)
	if err != nil || same.ID != dep.ID || old.ID != dep.ID {
		t.Fatalf("%+v, %v", same, err)
	}
}

func TestRepointMovesAQuestionEdge(t *testing.T) {
	s, _ := newStore(t)
	b, c := addTask(t, s, model.CreateTaskRequest{}), addTask(t, s, model.CreateTaskRequest{})
	qs, _, err := s.Ask(model.AskRequest{Session: model.Session{ID: "s1", Machine: "pc", Cwd: "/c/claudio"}, Summary: "x",
		Questions: []model.QuestionInput{{Question: "Go?", Header: "Go", Options: []model.Option{{Label: "Yes"}, {Label: "No"}}}}})
	if err != nil {
		t.Fatal(err)
	}
	edge, err := s.AddDependency(b.ID, model.AddDependencyRequest{DepKind: model.DepKindQuestion, DepID: qs[0].ID})
	if err != nil {
		t.Fatal(err)
	}
	_, dep, _, err := s.RepointUserDependency(edge.ID, c.ID)
	if err != nil || dep.TaskID != c.ID || dep.DepKind != model.DepKindQuestion || dep.DepID != qs[0].ID {
		t.Fatalf("%+v, %v", dep, err)
	}
}

func TestRepointRefusesACycle(t *testing.T) {
	s, _ := newStore(t)
	a, b, c := addTask(t, s, model.CreateTaskRequest{}), addTask(t, s, model.CreateTaskRequest{}), addTask(t, s, model.CreateTaskRequest{})
	taskDep(t, s, b.ID, a.ID)
	second := taskDep(t, s, c.ID, b.ID)
	// a -> b stays, so b -> c cannot become b -> a.
	if _, _, _, err := s.RepointUserDependency(second.ID, a.ID); !errors.Is(err, ErrCycle) {
		t.Fatalf("want ErrCycle, got %v", err)
	}
	if got, err := s.getDependency(second.ID); err != nil || got != second {
		t.Fatalf("the refused edge changed: %+v, %v", got, err)
	}
	// A task outside the chain is fine.
	d := addTask(t, s, model.CreateTaskRequest{})
	if _, _, _, err := s.RepointUserDependency(second.ID, d.ID); err != nil {
		t.Fatal(err)
	}
}

func TestRepointRefusalsKeepTheEdge(t *testing.T) {
	s, _ := newStore(t)
	a, b, c := addTask(t, s, model.CreateTaskRequest{}), addTask(t, s, model.CreateTaskRequest{}), addTask(t, s, model.CreateTaskRequest{})
	edge := taskDep(t, s, b.ID, a.ID)
	refused := func(name string, taskID int64, want error) {
		t.Helper()
		if _, _, _, err := s.RepointUserDependency(edge.ID, taskID); !errors.Is(err, want) {
			t.Fatalf("%s: want %v, got %v", name, want, err)
		}
		if got, err := s.getDependency(edge.ID); err != nil || got.TaskID != b.ID {
			t.Fatalf("%s: the edge changed: %+v, %v", name, got, err)
		}
	}
	refused("itself", a.ID, ErrCycle)
	refused("missing task", 9999, ErrNotFound)
	for _, status := range []string{model.TaskStatusRunning, model.TaskStatusCompleting, model.TaskStatusDone,
		model.TaskStatusNeedsReview, model.TaskStatusCancelled} {
		setStatus(t, s, c.ID, status)
		refused(status, c.ID, ErrInvalidTask)
	}
	setStatus(t, s, c.ID, model.TaskStatusQueued)
	taskDep(t, s, c.ID, a.ID)
	refused("duplicate", c.ID, ErrInvalidTask)
	if _, _, _, err := s.RepointUserDependency(9999, c.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing edge: %v", err)
	}
}

func TestRepointGivesALooseTaskItsProject(t *testing.T) {
	s, _ := newStore(t)
	p := newProject(t, s, "claudio", "Live")
	a := addTask(t, s, model.CreateTaskRequest{ProjectID: &p.ID})
	b := addTask(t, s, model.CreateTaskRequest{ProjectID: &p.ID})
	addTask(t, s, model.CreateTaskRequest{ProjectID: &p.ID, Kind: model.TaskKindDeploy})
	loose := addTask(t, s, model.CreateTaskRequest{Title: "loose"})
	_, _, joined, err := s.RepointUserDependency(taskDep(t, s, b.ID, a.ID).ID, loose.ID)
	if err != nil || len(joined) != 1 || joined[0].ID != loose.ID || joined[0].ProjectTitle != "Live" {
		t.Fatalf("want the loose task to join Live, got %+v, %v", joined, err)
	}
	checkFinalTask(t, s, p.ID, a.ID, b.ID, loose.ID)
}
