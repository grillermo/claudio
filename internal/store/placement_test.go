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
