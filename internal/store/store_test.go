package store

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"claudio/internal/model"
)

func newStore(t *testing.T) (*Store, *time.Time) {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	s.Now = func() time.Time { return now }
	return s, &now
}

func ask(sessionID, question string) model.AskRequest {
	return model.AskRequest{
		Session:   model.Session{ID: sessionID, Machine: "pc", Cwd: "/home/u/c/claudio"},
		Summary:   "choosing a color",
		Questions: []model.QuestionInput{{Question: question, Header: "Color", Options: []model.Option{{Label: "Red"}, {Label: "Blue"}}}},
	}
}

func TestAskCreatesOpenCard(t *testing.T) {
	s, _ := newStore(t)
	all, created, err := s.Ask(ask("s1", "Which color?"))
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 1 || len(created) != 1 {
		t.Fatalf("got %d cards, %d created; want 1, 1", len(all), len(created))
	}
	q := all[0]
	if q.Status != model.StatusOpen || q.App != "claudio" || q.Attention != "silent" || len(q.Options) != 2 {
		t.Fatalf("unexpected card: %+v", q)
	}
}

func TestAskReattachesOpenQuestionToNewSession(t *testing.T) {
	s, _ := newStore(t)
	first, _, _ := s.Ask(ask("s1", "Which color?"))
	again, created, err := s.Ask(ask("s2", "Which color?"))
	if err != nil {
		t.Fatal(err)
	}
	if len(created) != 0 || again[0].ID != first[0].ID || again[0].SessionID != "s2" {
		t.Fatalf("want reattach to card %d in s2, got %+v (created %d)", first[0].ID, again[0], len(created))
	}
}

func TestAskReattachesRecentAnswerButNotOldOne(t *testing.T) {
	s, now := newStore(t)
	first, _, _ := s.Ask(ask("s1", "Which color?"))
	if _, err := s.Answer(first[0].ID, model.Answer{Selected: []string{"Blue"}, Source: "app"}); err != nil {
		t.Fatal(err)
	}
	again, _, _ := s.Ask(ask("s2", "Which color?"))
	if again[0].ID != first[0].ID || again[0].Answer == nil {
		t.Fatalf("want the answered card back, got %+v", again[0])
	}
	*now = now.Add(model.ReattachWindow + time.Minute)
	later, created, _ := s.Ask(ask("s3", "Which color?"))
	if len(created) != 1 || later[0].ID == first[0].ID {
		t.Fatalf("want a new card after the window, got %+v", later[0])
	}
}

func TestFirstAnswerWins(t *testing.T) {
	s, _ := newStore(t)
	all, _, _ := s.Ask(ask("s1", "Which color?"))
	id := all[0].ID
	if _, err := s.Answer(id, model.Answer{Selected: []string{"Red"}, Source: "terminal"}); err != nil {
		t.Fatal(err)
	}
	q, err := s.Answer(id, model.Answer{Selected: []string{"Blue"}, Source: "app"})
	if !errors.Is(err, ErrAlreadyAnswered) {
		t.Fatalf("want ErrAlreadyAnswered, got %v", err)
	}
	if q.Answer.Selected[0] != "Red" || q.Answer.Source != "terminal" {
		t.Fatalf("stored answer changed: %+v", q.Answer)
	}
}

func TestAnswerValidation(t *testing.T) {
	s, _ := newStore(t)
	all, _, _ := s.Ask(ask("s1", "Which color?"))
	id := all[0].ID
	cases := map[string]model.Answer{
		"empty":       {Source: "app"},
		"unknown":     {Selected: []string{"Green"}, Source: "app"},
		"two for one": {Selected: []string{"Red", "Blue"}, Source: "app"},
		"bad source":  {Selected: []string{"Red"}, Source: "phone"},
	}
	for name, a := range cases {
		if _, err := s.Answer(id, a); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
	if _, err := s.Answer(id, model.Answer{Text: "neither, use green", Note: "", Source: "app"}); err != nil {
		t.Fatalf("free text should be accepted: %v", err)
	}
	if _, err := s.Answer(999, model.Answer{Text: "x", Source: "app"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
}

func TestStaleAfterMissedHeartbeats(t *testing.T) {
	s, now := newStore(t)
	all, _, _ := s.Ask(ask("s1", "Which color?"))
	*now = now.Add(model.StaleAfter + time.Second)
	qs, _ := s.Get([]int64{all[0].ID})
	if !qs[0].Stale {
		t.Fatal("want stale after missed heartbeats")
	}
	s.Heartbeat(model.Session{ID: "s1", Machine: "pc", Cwd: "/home/u/c/claudio"})
	qs, _ = s.Get([]int64{all[0].ID})
	if qs[0].Stale {
		t.Fatal("want fresh after a heartbeat")
	}
}

func TestListAndForSession(t *testing.T) {
	s, _ := newStore(t)
	a, _, _ := s.Ask(ask("s1", "Q1"))
	s.Ask(ask("s1", "Q2"))
	s.Answer(a[0].ID, model.Answer{Text: "done", Source: "app"})
	open, _ := s.List(model.StatusOpen, 100)
	answered, _ := s.List(model.StatusAnswered, 100)
	mine, _ := s.ForSession("pc", "/home/u/c/claudio")
	if len(open) != 1 || open[0].Question != "Q2" || len(answered) != 1 || len(mine) != 2 {
		t.Fatalf("open=%d answered=%d mine=%d", len(open), len(answered), len(mine))
	}
}

func TestRegisterListAndDeleteDevices(t *testing.T) {
	s, _ := newStore(t)
	d := model.Device{Token: "deadbeef01", Environment: "production", Platform: "ios"}
	if err := s.RegisterDevice(d); err != nil {
		t.Fatal(err)
	}
	// Upsert updates environment without duplicating the token.
	d.Environment = "sandbox"
	if err := s.RegisterDevice(d); err != nil {
		t.Fatal(err)
	}
	devs, err := s.ListDevices()
	if err != nil {
		t.Fatal(err)
	}
	if len(devs) != 1 || devs[0].Token != "deadbeef01" || devs[0].Environment != "sandbox" || devs[0].Platform != "ios" {
		t.Fatalf("got %+v", devs)
	}
	if err := s.DeleteDevice("deadbeef01"); err != nil {
		t.Fatal(err)
	}
	devs, err = s.ListDevices()
	if err != nil {
		t.Fatal(err)
	}
	if len(devs) != 0 {
		t.Fatalf("want 0 devices after delete, got %+v", devs)
	}
}

func TestRegisterDeviceValidation(t *testing.T) {
	s, _ := newStore(t)
	bad := []model.Device{
		{Token: "", Environment: "production", Platform: "ios"},
		{Token: "abc", Environment: "staging", Platform: "ios"},
		{Token: "abc", Environment: "production", Platform: "android"},
	}
	for _, d := range bad {
		if err := s.RegisterDevice(d); !errors.Is(err, ErrInvalidDevice) {
			t.Errorf("device %+v: want ErrInvalidDevice, got %v", d, err)
		}
	}
}

func TestOpenCount(t *testing.T) {
	s, _ := newStore(t)
	n, err := s.OpenCount()
	if err != nil || n != 0 {
		t.Fatalf("want 0, got %d (%v)", n, err)
	}
	q1, _, _ := s.Ask(ask("s1", "Q1"))
	s.Ask(ask("s1", "Q2"))
	if n, err = s.OpenCount(); err != nil || n != 2 {
		t.Fatalf("want 2, got %d (%v)", n, err)
	}
	if _, err := s.Answer(q1[0].ID, model.Answer{Selected: []string{"Red"}, Source: "app"}); err != nil {
		t.Fatal(err)
	}
	if n, err = s.OpenCount(); err != nil || n != 1 {
		t.Fatalf("want 1, got %d (%v)", n, err)
	}
}

func TestDeleteQuestionRefusesOpenAndRemovesAnsweredWithItsEdges(t *testing.T) {
	s, _ := newStore(t)
	qs, _, err := s.Ask(ask("s1", "Which color?"))
	if err != nil {
		t.Fatal(err)
	}
	id := qs[0].ID
	task, _ := s.CreateTask(model.CreateTaskRequest{App: "claudio", Title: "T", Prompt: "p"})
	if _, err := s.AddDependency(task.ID, model.AddDependencyRequest{DepKind: "question", DepID: id}); err != nil {
		t.Fatal(err)
	}

	if _, err := s.DeleteQuestion(id); !errors.Is(err, ErrQuestionOpen) {
		t.Fatalf("open question: want ErrQuestionOpen, got %v", err)
	}
	if got, _ := s.Get([]int64{id}); len(got) != 1 {
		t.Fatalf("open question must survive a refused delete")
	}

	if _, err := s.Answer(id, model.Answer{Selected: []string{"Red"}, Source: "app"}); err != nil {
		t.Fatal(err)
	}
	deleted, err := s.DeleteQuestion(id)
	if err != nil || deleted.ID != id {
		t.Fatalf("DeleteQuestion: %+v, %v", deleted, err)
	}
	if got, _ := s.Get([]int64{id}); len(got) != 0 {
		t.Fatalf("question still stored: %+v", got)
	}
	if edges, _ := s.edgesOf(task.ID); len(edges) != 0 {
		t.Fatalf("edges waiting on the question must go too, got %+v", edges)
	}
	if _, err := s.DeleteQuestion(id); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second delete: want ErrNotFound, got %v", err)
	}
}

func TestQuestionProjectIDPersistedDerivedFromTaskAndClearedOnDelete(t *testing.T) {
	s, _ := newStore(t)
	proj, err := s.CreateProject(model.CreateProjectRequest{App: "claudio", Title: "Cards"})
	if err != nil {
		t.Fatal(err)
	}
	task, err := s.CreateTask(model.CreateTaskRequest{App: "claudio", Title: "Work", Prompt: "p", ProjectID: &proj.ID})
	if err != nil {
		t.Fatal(err)
	}

	// 1. Direct project_id on a taskless question (e.g. orchestrator pass on a project).
	reqDirect := ask("s-orch", "Which approach?")
	reqDirect.Questions = append(reqDirect.Questions, model.QuestionInput{
		Question: "And which fallback?",
		Header:   "Fallback",
		Options:  []model.Option{{Label: "A"}, {Label: "B"}},
	})
	reqDirect.ProjectID = &proj.ID
	direct, _, err := s.Ask(reqDirect)
	if err != nil {
		t.Fatal(err)
	}
	if len(direct) != 2 {
		t.Fatalf("want 2 questions, got %d", len(direct))
	}
	for _, q := range direct {
		if q.ProjectID == nil || *q.ProjectID != proj.ID {
			t.Fatalf("question %d: want project_id=%d, got %v", q.ID, proj.ID, q.ProjectID)
		}
		if q.TaskID != nil {
			t.Fatalf("question %d: want nil task_id, got %v", q.ID, *q.TaskID)
		}
	}

	// 2. Question with task_id only inherits its task's project_id on read.
	reqTask := ask("s-task", "Task question?")
	reqTask.TaskID = &task.ID
	fromTask, _, err := s.Ask(reqTask)
	if err != nil {
		t.Fatal(err)
	}
	if fromTask[0].ProjectID == nil || *fromTask[0].ProjectID != proj.ID {
		t.Fatalf("task question: want derived project_id=%d, got %v", proj.ID, fromTask[0].ProjectID)
	}

	// 3. Reattaching an older question without project_id fills it in via COALESCE.
	reqOld := ask("s-old", "Reattached?")
	old, _, err := s.Ask(reqOld)
	if err != nil {
		t.Fatal(err)
	}
	if old[0].ProjectID != nil {
		t.Fatalf("want nil project_id before reattach, got %v", *old[0].ProjectID)
	}
	reqOld.Session.ID = "s-new"
	reqOld.ProjectID = &proj.ID
	reattached, _, err := s.Ask(reqOld)
	if err != nil {
		t.Fatal(err)
	}
	if reattached[0].ID != old[0].ID || reattached[0].ProjectID == nil || *reattached[0].ProjectID != proj.ID {
		t.Fatalf("reattach: want id=%d project_id=%d, got %+v", old[0].ID, proj.ID, reattached[0])
	}

	// 4. Deleting the project clears questions.project_id.
	if _, err := s.DeleteProject(proj.ID); err != nil {
		t.Fatal(err)
	}
	afterDelete, err := s.Get([]int64{direct[0].ID, fromTask[0].ID})
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range afterDelete {
		if q.ProjectID != nil {
			t.Fatalf("after DeleteProject, question %d still has project_id=%d", q.ID, *q.ProjectID)
		}
	}
}
