package store

import (
	"path/filepath"
	"testing"
	"time"

	"claudio/internal/lifecycle"
	"claudio/internal/model"
)

// addByUser creates a task as POST /api/tasks does.
func addByUser(t *testing.T, s *Store, req model.CreateTaskRequest) model.Task {
	t.Helper()
	if req.App == "" {
		req.App = "claudio"
	}
	if req.Prompt == "" {
		req.Prompt = "do it"
	}
	task, _, err := s.CreateTaskOnce(req)
	if err != nil {
		t.Fatal(err)
	}
	return task
}

func wantNoJob(t *testing.T, s *Store, why string) {
	t.Helper()
	if job, err := s.NextOrchestrateJob(); err != nil || job != nil {
		t.Fatalf("%s: job %+v, %v", why, job, err)
	}
}

func releaseExpired(t *testing.T, s *Store) []model.Task {
	t.Helper()
	out, err := s.ReleaseExpiredHolds()
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestANewTaskWaitsTenSecondsForTheOrchestrator(t *testing.T) {
	s, now := newStore(t)
	task := addByUser(t, s, model.CreateTaskRequest{})
	if task.Status != model.TaskStatusOnHold || task.PrevStatus != model.TaskStatusDraft || task.DisplayStatus != model.TaskStatusDraft ||
		!task.OrchestratorNeeded || task.HoldUntil == nil || !task.HoldUntil.Equal(now.Add(10*time.Second)) {
		t.Fatalf("created: %+v", task)
	}
	wantNoJob(t, s, "during the window")
	*now = now.Add(10*time.Second - time.Millisecond)
	if out := releaseExpired(t, s); len(out) != 0 {
		t.Fatalf("released early: %+v", out)
	}
	*now = now.Add(time.Millisecond)
	if out := releaseExpired(t, s); len(out) != 1 || out[0].Status != model.TaskStatusDraft || out[0].Revision != task.Revision {
		t.Fatalf("released: %+v", out)
	}
	if job, err := s.ClaimOrchestrateJob("pc", time.Hour); err != nil || job == nil || job.App != "claudio" {
		t.Fatalf("no pass after the window: %+v, %v", job, err)
	}
}

func TestAnEditorExtendsTheNewTaskWindow(t *testing.T) {
	s, now := newStore(t)
	task := addByUser(t, s, model.CreateTaskRequest{})
	*now = now.Add(5 * time.Second)
	fireAs(t, s, task.ID, lifecycle.Hold, "phone")
	*now = now.Add(time.Minute)
	if out := releaseExpired(t, s); len(out) != 0 {
		t.Fatalf("the window cut the editor short: %+v", out)
	}
	wantNoJob(t, s, "while the details are open")
	if out := fireAs(t, s, task.ID, lifecycle.Release, "phone"); out.Status != model.TaskStatusDraft {
		t.Fatalf("after the editor left: %+v", out)
	}
	if job, _ := s.NextOrchestrateJob(); job == nil {
		t.Fatal("no pass after the editor left")
	}
}

// Whoever leaves, an older app without a holder included, the ten seconds stay.
func TestAReleaseDoesNotShortenTheNewTaskWindow(t *testing.T) {
	for _, holder := range []string{"phone", ""} {
		s, now := newStore(t)
		task := addByUser(t, s, model.CreateTaskRequest{})
		end := now.Add(10 * time.Second)
		fireAs(t, s, task.ID, lifecycle.Hold, holder)
		*now = now.Add(2 * time.Second)
		if out := fireAs(t, s, task.ID, lifecycle.Release, holder); out.Status != model.TaskStatusOnHold || !out.HoldUntil.Equal(end) {
			t.Fatalf("%q released the window: %+v", holder, out)
		}
		wantNoJob(t, s, "during the window")
	}
}

func TestARepeatedCreateStartsNoNewWindow(t *testing.T) {
	s, now := newStore(t)
	req := model.CreateTaskRequest{ClientKey: "k"}
	first := addByUser(t, s, req)
	*now = now.Add(4 * time.Second)
	if again := addByUser(t, s, req); again.ID != first.ID || !again.HoldUntil.Equal(*first.HoldUntil) {
		t.Fatalf("repeat during the window: %+v", again)
	}
	*now = now.Add(6 * time.Second)
	releaseExpired(t, s)
	if again := addByUser(t, s, req); again.ID != first.ID || again.Status != model.TaskStatusDraft {
		t.Fatalf("repeat after the window: %+v", again)
	}
}

func TestTheNewTaskWindowSurvivesARestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.db")
	open := func(now time.Time) *Store {
		s, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		s.Now = func() time.Time { return now }
		return s
	}
	start := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	s := open(start)
	task := addByUser(t, s, model.CreateTaskRequest{})
	s.Close()

	s = open(start.Add(3 * time.Second))
	wantNoJob(t, s, "restarted during the window")
	if until, err := s.NextHoldExpiry(); err != nil || until == nil || !until.Equal(start.Add(10*time.Second)) {
		t.Fatalf("next expiry: %v, %v", until, err)
	}
	s.Close()

	s = open(start.Add(time.Minute))
	defer s.Close()
	if out := releaseExpired(t, s); len(out) != 1 || out[0].ID != task.ID {
		t.Fatalf("released: %+v", out)
	}
	if job, _ := s.NextOrchestrateJob(); job == nil {
		t.Fatal("no pass after the restart")
	}
	if until, err := s.NextHoldExpiry(); err != nil || until != nil {
		t.Fatalf("nothing is held: %v, %v", until, err)
	}
}

// A deploy task that joins a project needs no pass, so there is nothing to hold it from.
func TestATaskThatNeedsNoPassGetsNoWindow(t *testing.T) {
	s, _ := newStore(t)
	p, err := s.CreateProject(model.CreateProjectRequest{App: "claudio", Title: "P"})
	if err != nil {
		t.Fatal(err)
	}
	if task := addByUser(t, s, model.CreateTaskRequest{Kind: model.TaskKindDeploy, ProjectID: &p.ID}); task.Status != model.TaskStatusDraft {
		t.Fatalf("deploy: %+v", task)
	}
}

func TestTasksAPassCreatesGetNoWindow(t *testing.T) {
	s, now := newStore(t)
	draft, job := runningPass(t, s, now)
	res, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{JobID: job.ID, ReplaceTaskID: &draft.ID,
		NewTasks: []model.SuggestedTask{{ClientID: "a", Title: "A", Prompt: "a"}, {ClientID: "b", Title: "B", Prompt: "b"}}})
	if err != nil || len(res.Tasks) == 0 {
		t.Fatalf("%+v, %v", res, err)
	}
	for _, task := range res.Tasks { // the deploy task included
		if task.Status == model.TaskStatusOnHold {
			t.Fatalf("held: %+v", task)
		}
	}
}

// A pass that is running when the task is added, or that started during its window, neither
// touches it nor counts it as seen, even when the window ends before the pass does.
func TestARunningPassLeavesANewTaskAlone(t *testing.T) {
	for name, errText := range map[string]string{"placed nothing": "", "failed": "boom"} {
		for _, claimedDuringWindow := range []bool{false, true} {
			for _, endsAfterWindow := range []bool{false, true} {
				s, now := newStore(t)
				job, err := s.QueueOrchestrate("claudio", model.OrchestrateRequest{Summary: "look around"})
				if err != nil {
					t.Fatal(err)
				}
				var task model.Task
				add := func() { task = addByUser(t, s, model.CreateTaskRequest{Title: "mine"}); *now = now.Add(time.Second) }
				if claimedDuringWindow {
					add()
				}
				startJob(t, s, job.ID)
				*now = now.Add(time.Second)
				if !claimedDuringWindow {
					add()
				}
				if endsAfterWindow {
					*now = now.Add(time.Minute)
					releaseExpired(t, s)
				}
				req := model.SuggestionsRequest{JobID: job.ID, Error: errText}
				if errText == "" && !endsAfterWindow {
					req.Titles = map[int64]string{task.ID: "the pass's"}
					req.ReplaceTaskID = &task.ID
					req.NewTasks = []model.SuggestedTask{{ClientID: "a", Title: "A", Prompt: "a"}}
				}
				if res, err := s.ApplySuggestions("claudio", req); err != nil || len(res.Tasks) != 0 {
					t.Fatalf("%+v, %v", res, err)
				}
				*now = now.Add(time.Minute)
				releaseExpired(t, s)
				got, _ := s.GetTask(task.ID)
				if got.Status != model.TaskStatusDraft || !got.OrchestratorNeeded || got.OrchestratorError != "" || got.Title != "mine" {
					t.Fatalf("%s, claimed during window %v, ends after %v: %+v", name, claimedDuringWindow, endsAfterWindow, got)
				}
				if next, _ := s.NextOrchestrateJob(); next == nil {
					t.Fatalf("%s, claimed during window %v, ends after %v: no pass waits for it", name, claimedDuringWindow, endsAfterWindow)
				}
			}
		}
	}
}

// The follow-up flow: the edge added right after creating may give the task its original's project.
func TestAFollowUpKeepsItsWindowWhenItsEdgeIsAdded(t *testing.T) {
	s, now := newStore(t)
	p, err := s.CreateProject(model.CreateProjectRequest{App: "claudio", Title: "P"})
	if err != nil {
		t.Fatal(err)
	}
	orig := addTask(t, s, model.CreateTaskRequest{Title: "original", ProjectID: &p.ID})
	setStatus(t, s, orig.ID, model.TaskStatusRunning)
	task := addByUser(t, s, model.CreateTaskRequest{Title: "follow-up"})
	if _, _, err := s.AddUserDependency(task.ID, model.AddDependencyRequest{DepKind: model.DepKindTask, DepID: orig.ID}); err != nil {
		t.Fatal(err)
	}
	got, _ := s.GetTask(task.ID)
	if got.Status != model.TaskStatusOnHold || got.ProjectID == nil || !got.HoldUntil.Equal(*task.HoldUntil) {
		t.Fatalf("after the edge: %+v", got)
	}
	*now = now.Add(10 * time.Second)
	releaseExpired(t, s)
	if job, _ := s.NextOrchestrateJob(); job == nil {
		t.Fatal("no pass after the window")
	}
}
