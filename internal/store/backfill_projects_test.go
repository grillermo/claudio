package store

import (
	"testing"

	"claudio/internal/model"
)

func TestBackfillOrphanProjectsAdoptsLinkedProject(t *testing.T) {
	s, _ := newStore(t)
	proj := newProject(t, s, "claudio", "P1")
	inProject, err := s.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "a", ProjectID: &proj.ID})
	if err != nil {
		t.Fatal(err)
	}
	orphan, err := s.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "b"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddDependency(orphan.ID, model.AddDependencyRequest{
		DepKind: model.DepKindTask, DepID: inProject.ID, Source: model.DepSourceUser,
	}); err != nil {
		t.Fatal(err)
	}
	setStatus(t, s, orphan.ID, model.TaskStatusDone)

	moved, err := s.BackfillOrphanProjects()
	if err != nil || len(moved) != 1 || moved[orphan.ID] != proj.ID {
		t.Fatalf("first: %+v %v", moved, err)
	}
	got, err := s.GetTask(orphan.ID)
	if err != nil || got.ProjectID == nil || *got.ProjectID != proj.ID {
		t.Fatalf("task: %+v %v", got, err)
	}

	// Idempotent: a second run finds nothing left to do.
	moved, err = s.BackfillOrphanProjects()
	if err != nil || len(moved) != 0 {
		t.Fatalf("second: %+v %v", moved, err)
	}
}

func TestBackfillOrphanProjectsSkipsTaskWaitingOnDeploy(t *testing.T) {
	s, _ := newStore(t)
	proj := newProject(t, s, "claudio", "P1")
	deploy, err := s.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "deploy", Kind: model.TaskKindDeploy, ProjectID: &proj.ID})
	if err != nil {
		t.Fatal(err)
	}
	orphan, err := s.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "follow-up"})
	if err != nil {
		t.Fatal(err)
	}
	// orphan depends on the project's own deploy task, the way a follow-up to a finished
	// project does: it should start a project of its own, not rejoin the closing one.
	if _, err := s.AddDependency(orphan.ID, model.AddDependencyRequest{
		DepKind: model.DepKindTask, DepID: deploy.ID, Source: model.DepSourceUser,
	}); err != nil {
		t.Fatal(err)
	}
	setStatus(t, s, orphan.ID, model.TaskStatusDone)

	moved, err := s.BackfillOrphanProjects()
	if err != nil || len(moved) != 0 {
		t.Fatalf("%+v %v", moved, err)
	}
	got, err := s.GetTask(orphan.ID)
	if err != nil || got.ProjectID != nil {
		t.Fatalf("task: %+v %v", got, err)
	}
}

func TestBackfillOrphanProjectsOnlyTouchesDoneTasks(t *testing.T) {
	s, _ := newStore(t)
	proj := newProject(t, s, "claudio", "P1")
	inProject, err := s.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "a", ProjectID: &proj.ID})
	if err != nil {
		t.Fatal(err)
	}
	orphan, err := s.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "b"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddDependency(orphan.ID, model.AddDependencyRequest{
		DepKind: model.DepKindTask, DepID: inProject.ID, Source: model.DepSourceUser,
	}); err != nil {
		t.Fatal(err)
	}
	setStatus(t, s, orphan.ID, model.TaskStatusRunning)

	moved, err := s.BackfillOrphanProjects()
	if err != nil || len(moved) != 0 {
		t.Fatalf("%+v %v", moved, err)
	}
	got, err := s.GetTask(orphan.ID)
	if err != nil || got.ProjectID != nil {
		t.Fatalf("task: %+v %v", got, err)
	}
}
