package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"claudio/internal/hub"
	"claudio/internal/lifecycle"
	"claudio/internal/model"
	"claudio/internal/store"
)

func TestTriggerEvent(t *testing.T) {
	deploy := model.Task{Kind: model.TaskKindDeploy}
	plain := model.Task{Kind: model.TaskKindTask}
	cases := []struct {
		name    string
		trigger lifecycle.Trigger
		task    model.Task
		want    string
	}{
		{"merge failed", lifecycle.MergeFailed, plain, model.TaskEventMergeFailed},
		{"session lost", lifecycle.SessionLost, plain, model.TaskEventNeedsReview},
		{"launch failed", lifecycle.LaunchFailed, plain, model.TaskEventNeedsReview},
		{"deploy merged", lifecycle.Merged, deploy, model.TaskEventProjectDone},
		{"plain merged", lifecycle.Merged, plain, ""},
		{"deploy resolved by the user", lifecycle.Resolve, deploy, ""},
		{"complete", lifecycle.Complete, plain, ""},
		{"hold refresh", lifecycle.Hold, plain, ""},
		{"cancel", lifecycle.Cancel, plain, ""},
	}
	for _, c := range cases {
		if got := triggerEvent(c.trigger, c.task); got != c.want {
			t.Errorf("%s: triggerEvent = %q, want %q", c.name, got, c.want)
		}
	}
}

func TestTaskEvent(t *testing.T) {
	task := func(status, kind string) model.Task { return model.Task{Status: status, Kind: kind} }
	const (
		queued     = model.TaskStatusQueued
		running    = model.TaskStatusRunning
		completing = model.TaskStatusCompleting
		review     = model.TaskStatusNeedsReview
		done       = model.TaskStatusDone
		plain      = model.TaskKindTask
		plan       = model.TaskKindPlan
		execute    = model.TaskKindExecute
		deploy     = model.TaskKindDeploy
	)
	cases := []struct {
		name          string
		before, after model.Task
		want          string
	}{
		{"could not start", task(queued, plain), task(review, plain), model.TaskEventNeedsReview},
		{"session gone or idle", task(running, plain), task(review, plain), model.TaskEventNeedsReview},
		{"merge failed", task(completing, plain), task(review, plain), model.TaskEventMergeFailed},
		{"deploy merged", task(completing, deploy), task(done, deploy), model.TaskEventProjectDone},
		{"task merged", task(completing, plain), task(done, plain), ""},
		{"plan merged", task(completing, plan), task(done, plan), ""},
		{"execute merged", task(completing, execute), task(done, execute), ""},
		{"completed", task(running, plain), task(completing, plain), ""},
		{"completed after review", task(review, deploy), task(completing, deploy), ""},
		{"already in review", task(review, plain), task(review, plain), ""},
		{"already done", task(done, deploy), task(done, deploy), ""},
		{"already done task", task(done, plain), task(done, plain), ""},
	}
	for _, c := range cases {
		if got := taskEvent(c.before, c.after); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

// startTask creates a task of the given kind and takes it to running, as the runner does.
func startTask(t *testing.T, url, kind string, project ...int64) model.Task {
	t.Helper()
	req := model.CreateTaskRequest{App: "claudio", Kind: kind, Title: kind + " work", Prompt: "do it"}
	if len(project) > 0 {
		req.ProjectID = &project[0]
	}
	r := post(t, url+"/api/tasks", req)
	defer r.Body.Close()
	if r.StatusCode != 201 && r.StatusCode != 200 {
		t.Fatalf("create %s task: %d", kind, r.StatusCode)
	}
	var task model.Task
	if err := json.NewDecoder(r.Body).Decode(&task); err != nil {
		t.Fatalf("decode created %s task: %v", kind, err)
	}
	queued := model.TaskStatusQueued
	p := doReq(t, http.MethodPatch, fmt.Sprintf("%s/api/tasks/%d", url, task.ID), model.UpdateTaskRequest{Status: &queued})
	p.Body.Close()
	if p.StatusCode != 200 {
		t.Fatalf("queue task #%d: %d", task.ID, p.StatusCode)
	}
	c := post(t, fmt.Sprintf("%s/api/tasks/%d/claim", url, task.ID), model.ClaimRequest{RunnerMachine: "pc", TmuxSession: "s"})
	c.Body.Close()
	if c.StatusCode != 200 {
		t.Fatalf("claim: %d", c.StatusCode)
	}
	return task
}

func TestCompleteAndMergedNotifyTaskEvents(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "notify.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	n := &fakeNotifier{tasks: make(chan taskNote, 8)}
	srv := httptest.NewServer((&Server{Store: st, Hub: hub.New(), Notifier: n, MaxWait: 5 * time.Second}).Handler())
	t.Cleanup(srv.Close)
	step := func(task model.Task, endpoint string, body any) {
		t.Helper()
		r := post(t, fmt.Sprintf("%s/api/tasks/%d/%s", srv.URL, task.ID, endpoint), body)
		r.Body.Close()
		if r.StatusCode != 200 {
			t.Fatalf("%s #%d: %d", endpoint, task.ID, r.StatusCode)
		}
	}

	// A session that dies: the runner flags the running task.
	stuck := startTask(t, srv.URL, model.TaskKindTask)
	step(stuck, "merged", model.MergedRequest{OK: false, Error: "tmux session gone"})
	// A task whose merge fails, then is fixed and merges: only the failure is pushed.
	conflict := startTask(t, srv.URL, model.TaskKindTask)
	step(conflict, "complete", model.CompleteRequest{Summary: "built it"})
	step(conflict, "merged", model.MergedRequest{OK: false, Error: "conflict"})
	step(conflict, "complete", model.CompleteRequest{Summary: "fixed it"})
	step(conflict, "merged", model.MergedRequest{OK: true})
	// The deploy task merges: its project is live.
	proj, err := st.CreateProject(model.CreateProjectRequest{App: "claudio", Title: "Live"})
	if err != nil {
		t.Fatal(err)
	}
	deploy := startTask(t, srv.URL, model.TaskKindDeploy, proj.ID)
	step(deploy, "complete", model.CompleteRequest{Summary: "New: task pushes. Try: break a merge."})
	step(deploy, "merged", model.MergedRequest{OK: true})

	got := map[string]taskNote{}
	for len(got) < 3 {
		select {
		case note := <-n.tasks:
			if _, dup := got[note.event]; dup {
				t.Fatalf("%s pushed twice", note.event)
			}
			got[note.event] = note
		case <-time.After(time.Second):
			t.Fatalf("want 3 task pushes, got %+v", got)
		}
	}
	if note := got[model.TaskEventNeedsReview]; note.task.ID != stuck.ID || note.task.Error != "tmux session gone" {
		t.Fatalf("needs_review: %+v", note)
	}
	if note := got[model.TaskEventMergeFailed]; note.task.ID != conflict.ID || note.task.Error != "conflict" {
		t.Fatalf("merge_failed: %+v", note)
	}
	if note := got[model.TaskEventProjectDone]; note.task.ID != deploy.ID || note.task.Summary != "New: task pushes. Try: break a merge." {
		t.Fatalf("project_done: %+v", note)
	}
	select {
	case note := <-n.tasks:
		t.Fatalf("unexpected push %+v", note)
	case <-time.After(100 * time.Millisecond):
	}
}
