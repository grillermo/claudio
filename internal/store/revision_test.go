package store

import (
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"claudio/internal/lifecycle"
	"claudio/internal/model"
)

func revisionOf(t *testing.T, s *Store, id int64) int64 {
	t.Helper()
	task, err := s.GetTask(id)
	if err != nil {
		t.Fatal(err)
	}
	return task.Revision
}

func TestRevisionCountsWhatAUserSees(t *testing.T) {
	s, _ := newStore(t)
	task := holdFixture(t, s, model.TaskStatusDraft)
	up, _ := s.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "upstream"})
	step := func(name string, bumps bool, f func() error) {
		t.Helper()
		before := revisionOf(t, s, task.ID)
		if err := f(); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if after := revisionOf(t, s, task.ID); (after > before) != bumps {
			t.Errorf("%s: revision %d -> %d, want bumped=%v", name, before, after, bumps)
		}
	}
	step("same title", false, func() error {
		_, err := s.UpdateTask(task.ID, model.UpdateTaskRequest{Title: &task.Title})
		return err
	})
	step("title", true, func() error {
		_, err := s.UpdateTask(task.ID, model.UpdateTaskRequest{Title: ptr("new")})
		return err
	})
	step("prompt", true, func() error {
		_, err := s.UpdateTask(task.ID, model.UpdateTaskRequest{Prompt: ptr("new")})
		return err
	})
	step("hold", false, func() error { _, err := s.HoldTask(task.ID, 0); return err })
	step("release", false, func() error { _, err := s.ReleaseTask(task.ID); return err })
	step("approve", true, func() error { _, err := s.Fire(task.ID, lifecycle.Approve, FireOpts{}); return err })
	var dep model.Dependency
	step("add edge", true, func() (err error) {
		dep, err = s.AddDependency(task.ID, model.AddDependencyRequest{DepKind: "task", DepID: up.ID})
		return err
	})
	step("remove edge", true, func() error { _, err := s.DeleteDependency(dep.ID); return err })
}

// T1: a save from an older screen must not undo the other device's edit of the same text.
func TestEditTaskRefusesAStaleText(t *testing.T) {
	s, _ := newStore(t)
	task := holdFixture(t, s, model.TaskStatusDraft)
	base := task.Revision
	if _, err := s.EditTask(task.ID, model.UpdateTaskRequest{Prompt: ptr("A's prompt"), BaseRevision: base}); err != nil {
		t.Fatal(err)
	}
	_, err := s.EditTask(task.ID, model.UpdateTaskRequest{Title: ptr("B's title"), Prompt: ptr("B's prompt"), BaseRevision: base})
	var stale *StaleError
	if !errors.As(err, &stale) || !slices.Equal(stale.Fields, []string{"prompt"}) {
		t.Fatalf("want a stale prompt, got %v", err)
	}
	wantTaskAsItIs(t, s, stale)
	if got, _ := s.GetTask(task.ID); got.Prompt != "A's prompt" || got.Title == "B's title" {
		t.Fatalf("a refused edit changed the task: %+v", got)
	}
	// Different fields do not conflict: both edits survive.
	got, err := s.EditTask(task.ID, model.UpdateTaskRequest{Title: ptr("B's title"), BaseRevision: base})
	if err != nil || got.Title != "B's title" || got.Prompt != "A's prompt" {
		t.Fatalf("title-only edit: %+v, %v", got, err)
	}
	// Repeating a save whose reply was lost is not a conflict.
	if _, err := s.EditTask(task.ID, model.UpdateTaskRequest{Title: ptr("B's title"), BaseRevision: base}); err != nil {
		t.Fatalf("repeated save: %v", err)
	}
	// An older client sends no base revision and keeps last write wins.
	if got, err := s.EditTask(task.ID, model.UpdateTaskRequest{Prompt: ptr("old client")}); err != nil || got.Prompt != "old client" {
		t.Fatalf("old client: %+v, %v", got, err)
	}
}

// wantTaskAsItIs fails unless the error carries the task as the refusing transaction read it,
// which is what the 409 shows.
func wantTaskAsItIs(t *testing.T, s *Store, stale *StaleError) {
	t.Helper()
	now, err := s.GetTask(stale.Task.ID)
	if err != nil || !reflect.DeepEqual(stale.Task, now) {
		t.Fatalf("StaleError carries %+v, task is %+v (%v)", stale.Task, now, err)
	}
}

// A refused trigger or delete carries the task too.
func TestAStaleTriggerOrDeleteCarriesTheTask(t *testing.T) {
	s, _ := newStore(t)
	task := holdFixture(t, s, model.TaskStatusDraft)
	old := task.Revision
	if _, err := s.EditTask(task.ID, model.UpdateTaskRequest{Prompt: ptr("newer")}); err != nil {
		t.Fatal(err)
	}
	writes := map[string]func() error{
		"trigger": func() error {
			_, err := s.Fire(task.ID, lifecycle.Approve, FireOpts{ExpectedRevision: old})
			return err
		},
		"delete": func() error { _, _, err := s.DeleteTaskAt(task.ID, old); return err },
	}
	for name, write := range writes {
		var stale *StaleError
		if err := write(); !errors.As(err, &stale) {
			t.Fatalf("%s: want a StaleError, got %v", name, err)
		}
		wantTaskAsItIs(t, s, stale)
	}
}

// T16: the editable check and the write share a transaction.
func TestEditTaskRefusesAStartedTask(t *testing.T) {
	s, _ := newStore(t)
	task := holdFixture(t, s, model.TaskStatusRunning)
	if _, err := s.EditTask(task.ID, model.UpdateTaskRequest{Prompt: ptr("late")}); !errors.Is(err, ErrNotEditable) {
		t.Fatalf("got %v", err)
	}
	if _, err := s.EditTask(task.ID, model.UpdateTaskRequest{Prompt: &task.Prompt}); err != nil {
		t.Fatalf("an unchanged text is not an edit: %v", err)
	}
}

// wantStoredRevisions fails when a returned task carries another revision than the stored one:
// a client that sends it back would be refused as stale.
func wantStoredRevisions(t *testing.T, s *Store, tasks ...model.Task) {
	t.Helper()
	for _, task := range tasks {
		if stored := revisionOf(t, s, task.ID); task.Revision != stored {
			t.Errorf("task %d (%s): returned revision %d, stored %d", task.ID, task.Title, task.Revision, stored)
		}
	}
}

func TestCreateTaskReturnsTheRevisionAfterItsEdges(t *testing.T) {
	s, _ := newStore(t)
	p, err := s.CreateProject(model.CreateProjectRequest{App: "claudio", Title: "M8"})
	if err != nil {
		t.Fatal(err)
	}
	addTask(t, s, model.CreateTaskRequest{ProjectID: &p.ID})
	addTask(t, s, model.CreateTaskRequest{ProjectID: &p.ID})
	deploy := addTask(t, s, model.CreateTaskRequest{ProjectID: &p.ID, Kind: model.TaskKindDeploy})
	if len(waitsOn(t, s, deploy.ID)) != 2 {
		t.Fatal("the deploy task should wait on both tasks")
	}
	wantStoredRevisions(t, s, deploy)
}

func TestAPassReturnsTheRevisionsAfterItsEdges(t *testing.T) {
	s, _ := newStore(t)
	res, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{
		Project: &model.SuggestedProject{Title: "M8", SpecPath: "docs/m8.md"},
		NewTasks: []model.SuggestedTask{
			{ClientID: "a", Title: "A", Prompt: "a"},
			{ClientID: "b", Title: "B", Prompt: "b"},
		},
		Edges: []model.SuggestedEdge{{FromKind: "task", FromClientID: "a", ToClientID: "b", Reason: "b needs a"}},
	})
	if err != nil || len(res.Tasks) != 3 {
		t.Fatalf("%+v, %v", res, err)
	}
	if res.Tasks[0].Title != "A" || res.Tasks[1].Title != "B" || res.Tasks[2].Kind != model.TaskKindDeploy {
		t.Fatalf("order changed: %+v", res.Tasks)
	}
	wantStoredRevisions(t, s, res.Tasks...)
}

// Approving a project changes what a held draft will be on release, so it counts.
func TestApproveProjectBumpsAHeldDraft(t *testing.T) {
	s, _ := newStore(t)
	p, err := s.CreateProject(model.CreateProjectRequest{App: "claudio", Title: "M8"})
	if err != nil {
		t.Fatal(err)
	}
	task := addTask(t, s, model.CreateTaskRequest{ProjectID: &p.ID})
	if _, err := s.HoldTask(task.ID, 0); err != nil {
		t.Fatal(err)
	}
	before := revisionOf(t, s, task.ID)
	if _, err := s.ApproveProject(p.ID); err != nil {
		t.Fatal(err)
	}
	if after := revisionOf(t, s, task.ID); after <= before {
		t.Errorf("revision %d -> %d, want bumped", before, after)
	}
}

func TestOpenCountsRevisionsInAnExistingDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	raw, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(preRenameSchema); err != nil {
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}
	// Twice: the columns and triggers are added once and kept at every restart.
	for i := int64(1); i <= 2; i++ {
		s, err := Open(path)
		if err != nil {
			t.Fatalf("open %d: %v", i, err)
		}
		if got := revisionOf(t, s, 5); got != i {
			t.Fatalf("open %d: revision %d, want %d", i, got, i)
		}
		if _, err := s.UpdateTask(5, model.UpdateTaskRequest{Title: ptr(fmt.Sprint("title ", i))}); err != nil {
			t.Fatal(err)
		}
		if got := revisionOf(t, s, 5); got != i+1 {
			t.Fatalf("open %d: revision after an edit %d, want %d", i, got, i+1)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

// T6: approving a project queues the drafts the user saw, not one added meanwhile.
func TestApproveProjectTasksLeavesUnseenDrafts(t *testing.T) {
	s, _ := newStore(t)
	p := newProject(t, s, "claudio", "P")
	mk := func() model.Task {
		return addTask(t, s, model.CreateTaskRequest{App: "claudio", Prompt: "go", ProjectID: &p.ID})
	}
	seen, held, unseen := mk(), mk(), mk()
	if _, err := s.HoldTask(held.ID, 0); err != nil {
		t.Fatal(err)
	}
	res, err := s.ApproveProjectTasks(p.ID, []int64{seen.ID, held.ID})
	if err != nil || len(res.Tasks) != 1 || res.Tasks[0].ID != seen.ID || res.Left != 1 || res.Project.Approved {
		t.Fatalf("%+v, %v", res, err)
	}
	for id, want := range map[int64]string{seen.ID: "queued", held.ID: "queued", unseen.ID: "draft"} {
		if got, _ := s.GetTask(id); got.DisplayStatus != want {
			t.Errorf("task %d shows %s, want %s", id, got.DisplayStatus, want)
		}
	}
	if res, err = s.ApproveProjectTasks(p.ID, []int64{unseen.ID}); err != nil || res.Left != 0 || !res.Project.Approved {
		t.Fatalf("the rest: %+v, %v", res, err)
	}
}
