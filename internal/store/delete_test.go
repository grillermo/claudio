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
