package store

import (
	"errors"
	"testing"

	"claudio/internal/model"
)

func newProject(t *testing.T, s *Store, app, title string) model.Project {
	t.Helper()
	p, err := s.CreateProject(model.CreateProjectRequest{App: app, Title: title})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestCreateGetAndListProjects(t *testing.T) {
	s, now := newStore(t)
	first, err := s.CreateProject(model.CreateProjectRequest{App: " claudio ", Title: " M8 ", SpecPath: " docs/m8.md "})
	if err != nil {
		t.Fatal(err)
	}
	if first.ID == 0 || first.App != "claudio" || first.Title != "M8" || first.SpecPath != "docs/m8.md" ||
		first.Status != model.ProjectStatusDraft || first.LinkedProjectID != nil || !first.CreatedAt.Equal(*now) {
		t.Fatalf("created: %+v", first)
	}
	second, err := s.CreateProject(model.CreateProjectRequest{App: "claudio", Title: "M8 fixes", LinkedProjectID: &first.ID})
	if err != nil || second.LinkedProjectID == nil || *second.LinkedProjectID != first.ID {
		t.Fatalf("linked: %+v, %v", second, err)
	}
	newProject(t, s, "mema", "Other")

	got, err := s.GetProject(first.ID)
	if err != nil || got.Title != "M8" {
		t.Fatalf("get: %+v, %v", got, err)
	}
	ps, err := s.ListProjects("claudio")
	if err != nil || len(ps) != 2 || ps[0].ID != first.ID || ps[1].ID != second.ID {
		t.Fatalf("list: %+v, %v", ps, err)
	}
	if none, err := s.ListProjects("nothing"); err != nil || none == nil || len(none) != 0 {
		t.Fatalf("want an empty non-nil list, got %#v, %v", none, err)
	}
}

func TestProjectValidation(t *testing.T) {
	s, _ := newStore(t)
	other := newProject(t, s, "mema", "Other")
	missing := int64(999)
	for name, req := range map[string]model.CreateProjectRequest{
		"no app":            {Title: "x"},
		"no title":          {App: "claudio", Title: " "},
		"unknown link":      {App: "claudio", Title: "x", LinkedProjectID: &missing},
		"link in other app": {App: "claudio", Title: "x", LinkedProjectID: &other.ID},
	} {
		if _, err := s.CreateProject(req); !errors.Is(err, ErrInvalidProject) {
			t.Errorf("%s: want ErrInvalidProject, got %v", name, err)
		}
	}
	empty, bogus := " ", "paused"
	for name, req := range map[string]model.UpdateProjectRequest{"empty title": {Title: &empty}, "bad status": {Status: &bogus}} {
		if _, err := s.UpdateProject(other.ID, req); !errors.Is(err, ErrInvalidProject) {
			t.Errorf("%s: want ErrInvalidProject, got %v", name, err)
		}
	}
	if _, err := s.GetProject(missing); !errors.Is(err, ErrNotFound) {
		t.Errorf("get: want ErrNotFound, got %v", err)
	}
	if _, err := s.UpdateProject(missing, model.UpdateProjectRequest{}); !errors.Is(err, ErrNotFound) {
		t.Errorf("update: want ErrNotFound, got %v", err)
	}
	if _, err := s.DeleteProject(missing); !errors.Is(err, ErrNotFound) {
		t.Errorf("delete: want ErrNotFound, got %v", err)
	}
}

func TestUpdateProject(t *testing.T) {
	s, _ := newStore(t)
	p := newProject(t, s, "claudio", "M8")
	title, spec, done := "Apps", "docs/new.md", model.ProjectStatusDone
	got, err := s.UpdateProject(p.ID, model.UpdateProjectRequest{Title: &title, SpecPath: &spec, Status: &done})
	if err != nil || got.Title != title || got.SpecPath != spec || got.Status != done {
		t.Fatalf("updated: %+v, %v", got, err)
	}
	// Once it has a live task, the status comes from the task.
	if _, err := s.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "go", ProjectID: &p.ID}); err != nil {
		t.Fatal(err)
	}
	if got, err = s.GetProject(p.ID); err != nil || got.Status != model.ProjectStatusDraft || got.Title != title {
		t.Fatalf("with a draft task: %+v, %v", got, err)
	}
}

func TestDeleteProjectKeepsTasksAndFollowUps(t *testing.T) {
	s, _ := newStore(t)
	p := newProject(t, s, "claudio", "M8")
	next, err := s.CreateProject(model.CreateProjectRequest{App: "claudio", Title: "M8 fixes", LinkedProjectID: &p.ID})
	if err != nil {
		t.Fatal(err)
	}
	task, err := s.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "go", ProjectID: &p.ID})
	if err != nil {
		t.Fatal(err)
	}
	if deleted, err := s.DeleteProject(p.ID); err != nil || deleted.ID != p.ID {
		t.Fatalf("delete: %+v, %v", deleted, err)
	}
	if task, err = s.GetTask(task.ID); err != nil || task.ProjectID != nil {
		t.Fatalf("task should stay, without a project: %+v, %v", task, err)
	}
	if next, err = s.GetProject(next.ID); err != nil || next.LinkedProjectID != nil {
		t.Fatalf("follow-up should stay, without a link: %+v, %v", next, err)
	}
}

func TestCreateTaskInProject(t *testing.T) {
	s, _ := newStore(t)
	p := newProject(t, s, "claudio", "M8")
	task, err := s.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "go", ProjectID: &p.ID})
	if err != nil || task.ProjectID == nil || *task.ProjectID != p.ID {
		t.Fatalf("task: %+v, %v", task, err)
	}
	if got, err := s.GetTask(task.ID); err != nil || got.ProjectID == nil || *got.ProjectID != p.ID {
		t.Fatalf("read back: %+v, %v", got, err)
	}
	missing := int64(999)
	for name, req := range map[string]model.CreateTaskRequest{
		"unknown project":      {App: "claudio", Prompt: "go", ProjectID: &missing},
		"project in other app": {App: "mema", Prompt: "go", ProjectID: &p.ID},
	} {
		if _, err := s.CreateTask(req); !errors.Is(err, ErrInvalidTask) {
			t.Errorf("%s: want ErrInvalidTask, got %v", name, err)
		}
	}
}

func TestProjectStatusFollowsItsTasks(t *testing.T) {
	type task struct{ kind, status string }
	const (
		work, deploy             = model.TaskKindTask, model.TaskKindDeploy
		draft, queued, running   = model.TaskStatusDraft, model.TaskStatusQueued, model.TaskStatusRunning
		completing, review, done = model.TaskStatusCompleting, model.TaskStatusNeedsReview, model.TaskStatusDone
		cancelled                = model.TaskStatusCancelled
	)
	cases := []struct {
		name  string
		tasks []task
		want  string
	}{
		{"no tasks", nil, model.ProjectStatusDraft},
		{"only cancelled", []task{{work, cancelled}}, model.ProjectStatusDraft},
		{"all draft", []task{{work, draft}, {deploy, draft}}, model.ProjectStatusDraft},
		{"approved", []task{{work, queued}, {deploy, draft}}, model.ProjectStatusActive},
		{"running", []task{{work, running}, {deploy, queued}}, model.ProjectStatusActive},
		{"merging", []task{{work, completing}, {deploy, queued}}, model.ProjectStatusActive},
		{"needs review", []task{{work, done}, {work, review}}, model.ProjectStatusActive},
		{"half done, rest draft", []task{{work, done}, {work, draft}}, model.ProjectStatusActive},
		{"final task can run", []task{{work, done}, {work, done}, {deploy, queued}}, model.ProjectStatusDone},
		{"final task done", []task{{work, done}, {deploy, done}}, model.ProjectStatusDone},
		{"no final task, all done", []task{{work, done}, {work, cancelled}}, model.ProjectStatusDone},
		{"final task ran, a task joined later", []task{{work, queued}, {deploy, done}}, model.ProjectStatusDone},
		{"only a draft final task", []task{{deploy, draft}}, model.ProjectStatusDraft},
		{"only a queued final task", []task{{deploy, queued}}, model.ProjectStatusDone},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := newStore(t)
			p := newProject(t, s, "claudio", "M8")
			for _, tk := range tc.tasks {
				created, err := s.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "go", Kind: tk.kind, ProjectID: &p.ID})
				if err != nil {
					t.Fatal(err)
				}
				// Straight to the column: some statuses are only reachable through the runner.
				if _, err := s.db.Exec(`UPDATE tasks SET status=? WHERE id=?`, tk.status, created.ID); err != nil {
					t.Fatal(err)
				}
			}
			got, err := s.GetProject(p.ID)
			if err != nil || got.Status != tc.want {
				t.Fatalf("got %q, %v; want %q", got.Status, err, tc.want)
			}
		})
	}
}

func TestListProjectsDerivesEachStatusSeparately(t *testing.T) {
	s, _ := newStore(t)
	drafts := newProject(t, s, "claudio", "Drafts")
	busy := newProject(t, s, "claudio", "Busy")
	for _, c := range []struct {
		id     int64
		status string
	}{{drafts.ID, model.TaskStatusDraft}, {drafts.ID, model.TaskStatusDraft}, {busy.ID, model.TaskStatusDraft}, {busy.ID, model.TaskStatusQueued}} {
		id := c.id
		created, err := s.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "go", ProjectID: &id})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.db.Exec(`UPDATE tasks SET status=? WHERE id=?`, c.status, created.ID); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.ListProjects("claudio")
	if err != nil || len(got) != 2 {
		t.Fatalf("got %+v, %v", got, err)
	}
	if got[0].ID != drafts.ID || got[0].Status != model.ProjectStatusDraft || got[1].ID != busy.ID || got[1].Status != model.ProjectStatusActive {
		t.Fatalf("statuses: %+v", got)
	}
}

func TestApproveProjectQueuesItsDrafts(t *testing.T) {
	s, _ := newStore(t)
	p := newProject(t, s, "claudio", "M9")
	other := newProject(t, s, "claudio", "Other")
	mk := func(projectID int64) model.Task {
		t.Helper()
		task, err := s.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "go", ProjectID: &projectID})
		if err != nil {
			t.Fatal(err)
		}
		return task
	}
	a, b, done, cancelled, elsewhere := mk(p.ID), mk(p.ID), mk(p.ID), mk(p.ID), mk(other.ID)
	setStatus(t, s, done.ID, model.TaskStatusNeedsReview) // PATCH done resolves only a task that needs review
	for id, status := range map[int64]string{done.ID: model.TaskStatusDone, cancelled.ID: model.TaskStatusCancelled} {
		if _, err := s.UpdateTask(id, model.UpdateTaskRequest{Status: &status}); err != nil {
			t.Fatal(err)
		}
	}

	res, err := s.ApproveProject(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Tasks) != 2 || res.Tasks[0].ID != a.ID || res.Tasks[1].ID != b.ID || res.Project.Status != model.ProjectStatusActive {
		t.Fatalf("approve: %+v", res)
	}
	for id, want := range map[int64]string{a.ID: model.TaskStatusQueued, b.ID: model.TaskStatusQueued,
		done.ID: model.TaskStatusDone, cancelled.ID: model.TaskStatusCancelled, elsewhere.ID: model.TaskStatusDraft} {
		if got, _ := s.GetTask(id); got.Status != want {
			t.Errorf("task %d: %s, want %s", id, got.Status, want)
		}
	}
	if again, err := s.ApproveProject(p.ID); err != nil || len(again.Tasks) != 0 {
		t.Fatalf("second approve: %+v, %v", again, err)
	}
	if proj, _ := s.GetProject(p.ID); !proj.Approved {
		t.Fatal("project not marked approved")
	}
	if o, _ := s.GetProject(other.ID); o.Approved {
		t.Fatal("other project approved")
	}
	if _, err := s.ApproveProject(999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown project: %v", err)
	}
}

func TestTasksPlacedInAnApprovedProjectStartQueued(t *testing.T) {
	s, _ := newStore(t)
	p := newProject(t, s, "claudio", "M9")
	open := newProject(t, s, "claudio", "Not approved")
	if _, err := s.ApproveProject(p.ID); err != nil {
		t.Fatal(err)
	}
	// Already placed (a deploy task needs no pass): queued at once, only in the approved project.
	deploy, err := s.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "ship", ProjectID: &p.ID, Kind: model.TaskKindDeploy})
	if err != nil || deploy.Status != model.TaskStatusQueued {
		t.Fatalf("deploy in approved project: %+v, %v", deploy, err)
	}
	other, err := s.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "ship", ProjectID: &open.ID, Kind: model.TaskKindDeploy})
	if err != nil || other.Status != model.TaskStatusDraft {
		t.Fatalf("deploy in other project: %+v, %v", other, err)
	}
	// Waiting for the orchestrator: a draft until its pass settles, then queued.
	waiting, err := s.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "more", ProjectID: &p.ID})
	if err != nil || waiting.Status != model.TaskStatusDraft {
		t.Fatalf("new task: %+v, %v", waiting, err)
	}
	elsewhere, err := s.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "more", ProjectID: &open.ID})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.settleDrafts("claudio", model.OrchestrateJob{}, "", false, nil); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetTask(waiting.ID); got.Status != model.TaskStatusQueued || got.OrchestratorNeeded {
		t.Fatalf("settled in approved project: %+v", got)
	}
	if got, _ := s.GetTask(elsewhere.ID); got.Status != model.TaskStatusDraft {
		t.Fatalf("settled elsewhere: %+v", got)
	}
	// A failed pass leaves the draft for the user to look at.
	failed, _ := s.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "again", ProjectID: &p.ID})
	if err := s.settleDrafts("claudio", model.OrchestrateJob{}, "boom", false, nil); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetTask(failed.ID); got.Status != model.TaskStatusDraft || got.OrchestratorError != "boom" {
		t.Fatalf("failed pass: %+v", got)
	}
}

func TestNeedsApprovalFollowsDraftsAndProjectApproval(t *testing.T) {
	s, _ := newStore(t)
	p := newProject(t, s, "claudio", "Feature")
	needs := func(id int64) bool {
		t.Helper()
		got, err := s.GetTask(id)
		if err != nil {
			t.Fatal(err)
		}
		return got.NeedsApproval
	}
	unplaced, _ := s.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "place me"})
	if unplaced.NeedsApproval {
		t.Fatalf("a draft the orchestrator has yet to place waits on the orchestrator: %+v", unplaced)
	}
	draft, _ := s.CreateTask(model.CreateTaskRequest{App: "claudio", ProjectID: &p.ID, Prompt: "a"})
	if !draft.NeedsApproval || !needs(draft.ID) {
		t.Fatalf("draft in an unapproved project: %+v", draft)
	}
	if _, err := s.HoldTask(draft.ID, 0); err != nil {
		t.Fatal(err)
	}
	if !needs(draft.ID) {
		t.Fatal("a held draft still needs approval")
	}
	if _, err := s.ReleaseTask(draft.ID); err != nil {
		t.Fatal(err)
	}
	if ts, _ := s.ListTasks("", ""); len(ts) != 2 || ts[0].NeedsApproval == ts[1].NeedsApproval {
		t.Fatalf("list: %+v", ts)
	}
	if _, err := s.ApproveProject(p.ID); err != nil {
		t.Fatal(err)
	}
	if needs(draft.ID) {
		t.Fatal("approved project: its tasks are queued")
	}
	later, _ := s.CreateTask(model.CreateTaskRequest{App: "claudio", ProjectID: &p.ID, Prompt: "b"})
	if later.Status != model.TaskStatusDraft || later.NeedsApproval {
		t.Fatalf("a draft in an approved project is queued by its pass, not by the user: %+v", later)
	}
	if err := s.settleDrafts("claudio", model.OrchestrateJob{}, "boom", false, nil); err != nil {
		t.Fatal(err)
	}
	if !needs(later.ID) {
		t.Fatal("a draft whose pass failed waits for the user")
	}
}

func TestListAllProjects(t *testing.T) {
	s, _ := newStore(t)

	// Empty database returns an empty, non-nil slice so JSON encodes as [].
	empty, err := s.ListAllProjects()
	if err != nil || empty == nil || len(empty) != 0 {
		t.Fatalf("empty db: want non-nil empty slice, got %#v, %v", empty, err)
	}

	pDraft := newProject(t, s, "claudio", "Draft Feature")
	pActive := newProject(t, s, "mema", "Active Feature")
	pDone := newProject(t, s, "claudio", "Done Feature")

	addTask := func(app string, projectID int64, kind, status string) {
		t.Helper()
		tk, err := s.CreateTask(model.CreateTaskRequest{
			App: app, Prompt: "go", Kind: kind, ProjectID: &projectID,
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.db.Exec(`UPDATE tasks SET status=? WHERE id=?`, status, tk.ID); err != nil {
			t.Fatal(err)
		}
	}

	// pDraft: draft task + cancelled task (cancelled must be ignored).
	addTask("claudio", pDraft.ID, model.TaskKindTask, model.TaskStatusDraft)
	addTask("claudio", pDraft.ID, model.TaskKindTask, model.TaskStatusCancelled)

	// pActive: approved project with running work + queued deploy.
	addTask("mema", pActive.ID, model.TaskKindTask, model.TaskStatusDraft)
	if _, err := s.ApproveProject(pActive.ID); err != nil {
		t.Fatal(err)
	}
	addTask("mema", pActive.ID, model.TaskKindTask, model.TaskStatusRunning)
	addTask("mema", pActive.ID, model.TaskKindDeploy, model.TaskStatusQueued)

	// pDone: all work done + deploy done + cancelled task ignored.
	addTask("claudio", pDone.ID, model.TaskKindTask, model.TaskStatusDone)
	addTask("claudio", pDone.ID, model.TaskKindDeploy, model.TaskStatusDone)
	addTask("claudio", pDone.ID, model.TaskKindTask, model.TaskStatusCancelled)

	got, err := s.ListAllProjects()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("want 3 projects, got %d: %+v", len(got), got)
	}
	// Ordered newest first (id DESC).
	if got[0].ID != pDone.ID || got[1].ID != pActive.ID || got[2].ID != pDraft.ID {
		t.Fatalf("order: got ids [%d, %d, %d], want [%d, %d, %d]",
			got[0].ID, got[1].ID, got[2].ID, pDone.ID, pActive.ID, pDraft.ID)
	}
	if got[0].App != "claudio" || got[0].Status != model.ProjectStatusDone || got[0].Approved {
		t.Errorf("pDone: %+v", got[0])
	}
	if got[1].App != "mema" || got[1].Status != model.ProjectStatusActive || !got[1].Approved {
		t.Errorf("pActive: %+v", got[1])
	}
	if got[2].App != "claudio" || got[2].Status != model.ProjectStatusDraft || got[2].Approved {
		t.Errorf("pDraft: %+v", got[2])
	}
}
