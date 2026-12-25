package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"claudio/internal/hub"
	"claudio/internal/model"
	"claudio/internal/store"
)

func TestDeleteTaskPublishesQuestionDeletedAndRefreshesBadge(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "api.db"))
	if err != nil {
		t.Fatal(err)
	}
	st.NewTaskHold = 0
	t.Cleanup(func() { st.Close() })

	h := hub.New()
	n := &fakeNotifier{created: make(chan int, 4), badges: make(chan int, 4)}
	srv := httptest.NewServer((&Server{Store: st, Hub: h, Notifier: n, MaxWait: 5 * time.Second}).Handler())
	t.Cleanup(srv.Close)

	task, err := st.CreateTask(model.CreateTaskRequest{App: "claudio", Title: "T1", Prompt: "go"})
	if err != nil {
		t.Fatal(err)
	}
	other, err := st.CreateTask(model.CreateTaskRequest{App: "claudio", Title: "T2", Prompt: "after"})
	if err != nil {
		t.Fatal(err)
	}
	qs, _, err := st.Ask(model.AskRequest{
		Session: model.Session{ID: "s1", Machine: "pc", Cwd: "/home/u/c/claudio/.worktrees/task-1"},
		TaskID:  &task.ID,
		Questions: []model.QuestionInput{
			{Question: "Open?", Header: "O", Options: []model.Option{{Label: "Yes"}}},
			{Question: "Done?", Header: "D", Options: []model.Option{{Label: "Yes"}}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Answer(qs[1].ID, model.Answer{Selected: []string{"Yes"}, Source: "app"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddDependency(other.ID, model.AddDependencyRequest{DepKind: model.DepKindQuestion, DepID: qs[0].ID}); err != nil {
		t.Fatal(err)
	}
	// A taskless open question remains so the badge drops from 2 to 1.
	if _, _, err := st.Ask(model.AskRequest{
		Session:   model.Session{ID: "s-chat", Machine: "pc", Cwd: "/home/u/c/claudio"},
		Questions: []model.QuestionInput{{Question: "Chat?", Header: "C", Options: []model.Option{{Label: "Yes"}}}},
	}); err != nil {
		t.Fatal(err)
	}

	events, cancel := h.Subscribe()
	defer cancel()

	req, _ := http.NewRequest(http.MethodDelete, fmt.Sprintf("%s/api/tasks/%d", srv.URL, task.ID), nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 204 {
		t.Fatalf("delete task: want 204, got %d", resp.StatusCode)
	}

	var deletedQIDs []int64
	var sawTaskDeleted, sawOtherUpdated bool
	deadline := time.After(time.Second)
	for len(deletedQIDs) < 2 || !sawTaskDeleted || !sawOtherUpdated {
		select {
		case e := <-events:
			switch e.Type {
			case "task.deleted":
				if e.Task != nil && e.Task.ID == task.ID {
					sawTaskDeleted = true
				}
			case "question.deleted":
				if e.Question != nil {
					deletedQIDs = append(deletedQIDs, e.Question.ID)
				}
			case "task.updated":
				if e.Task != nil && e.Task.ID == other.ID {
					sawOtherUpdated = true
				}
			}
		case <-deadline:
			t.Fatalf("missing events: taskDeleted=%v otherUpdated=%v deletedQIDs=%v", sawTaskDeleted, sawOtherUpdated, deletedQIDs)
		}
	}

	select {
	case count := <-n.badges:
		if count != 1 {
			t.Fatalf("want badge=1, got %d", count)
		}
	case <-time.After(time.Second):
		t.Fatal("Notifier.NotifyBadge not called after deleting task with open question")
	}
}

func TestWaitWakesCleanlyWhenTaskDeletesOpenQuestion(t *testing.T) {
	srv, st, _ := newCappedServer(t, 4)
	task, err := st.CreateTask(model.CreateTaskRequest{App: "claudio", Title: "T1", Prompt: "go"})
	if err != nil {
		t.Fatal(err)
	}
	qs, _, err := st.Ask(model.AskRequest{
		Session:   model.Session{ID: "s1", Machine: "pc", Cwd: "/home/u/c/claudio/.worktrees/task-1"},
		TaskID:    &task.ID,
		Questions: []model.QuestionInput{{Question: "Still there?", Header: "H", Options: []model.Option{{Label: "Yes"}}}},
	})
	if err != nil {
		t.Fatal(err)
	}

	type waitResult struct {
		Done      bool             `json:"done"`
		Deleted   bool             `json:"deleted"`
		Questions []model.Question `json:"questions"`
	}
	got := make(chan waitResult, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	go func() {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("%s/api/wait?ids=%d&timeout=5", srv.URL, qs[0].ID), nil)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return
		}
		defer resp.Body.Close()
		var wr waitResult
		_ = json.NewDecoder(resp.Body).Decode(&wr)
		got <- wr
	}()

	time.Sleep(100 * time.Millisecond)
	delReq, _ := http.NewRequest(http.MethodDelete, fmt.Sprintf("%s/api/tasks/%d", srv.URL, task.ID), nil)
	resp, err := http.DefaultClient.Do(delReq)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 204 {
		t.Fatalf("delete task: %d", resp.StatusCode)
	}

	select {
	case wr := <-got:
		if !wr.Done || !wr.Deleted {
			t.Fatalf("want done=true, deleted=true; got %+v", wr)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("/api/wait did not wake when task deleted its open question")
	}
}
