package api

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"claudio/internal/model"
	"claudio/internal/store"
)

func conflictOf(t *testing.T, raw []byte) model.TransitionConflict {
	t.Helper()
	var c model.TransitionConflict
	if err := json.Unmarshal(raw, &c); err != nil {
		t.Fatalf("%s: %v", raw, err)
	}
	return c
}

// T1 over HTTP: two apps open one task, both save the prompt.
func TestPatchWithAStaleBaseAnswers409WithBothVersions(t *testing.T) {
	srv, st, _ := newCappedServer(t, 4)
	task := readyTask(t, st, "claudio")
	if code, raw := patch(t, srv.URL, task.ID, map[string]any{"prompt": "from the phone", "base_revision": task.Revision}); code != 200 {
		t.Fatalf("first save: %d %s", code, raw)
	}
	code, raw := patch(t, srv.URL, task.ID, map[string]any{"prompt": "from the Mac", "base_revision": task.Revision})
	c := conflictOf(t, raw)
	if code != 409 || c.Code != model.ConflictStale || !slices.Equal(c.Fields, []string{"prompt"}) ||
		c.Task == nil || c.Task.Prompt != "from the phone" || c.Task.Revision <= task.Revision {
		t.Fatalf("second save: %d %s", code, raw)
	}
	// Keeping the Mac's text on purpose: save again from the revision just seen.
	if code, raw := patch(t, srv.URL, task.ID, map[string]any{"prompt": "from the Mac", "base_revision": c.Task.Revision}); code != 200 {
		t.Fatalf("save over it: %d %s", code, raw)
	}
}

// T5 and T11: a tap on a screen that shows an older state changes nothing.
func TestAStaleTriggerIsRefused(t *testing.T) {
	srv, st, _ := newCappedServer(t, 4)
	task := readyTask(t, st, "claudio")
	if code, raw := transition(t, srv.URL, task.ID, "claim", legacyClaim); code != 200 {
		t.Fatalf("claim: %d %s", code, raw)
	}
	code, raw := transition(t, srv.URL, task.ID, "cancel", model.TransitionRequest{ExpectedRevision: task.Revision})
	c := conflictOf(t, raw)
	if code != 409 || c.Code != model.ConflictStale || c.Status != model.TaskStatusRunning {
		t.Fatalf("stale cancel: %d %s", code, raw)
	}
	if code, raw := transition(t, srv.URL, task.ID, "cancel", model.TransitionRequest{ExpectedRevision: c.Task.Revision}); code != 200 {
		t.Fatalf("cancel after seeing it run: %d %s", code, raw)
	}
}

func TestAStaleDeleteIsRefused(t *testing.T) {
	srv, st, _ := newCappedServer(t, 4)
	task := readyTask(t, st, "claudio")
	transition(t, srv.URL, task.ID, "claim", legacyClaim)
	del := func(id int64, query string) (int, []byte) {
		resp := doReq(t, http.MethodDelete, fmt.Sprintf("%s/api/tasks/%d%s", srv.URL, id, query), nil)
		defer resp.Body.Close()
		raw, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		return resp.StatusCode, raw
	}
	if code, raw := del(task.ID, "?expected_revision=x"); code != 400 {
		t.Fatalf("bad revision: %d %s", code, raw)
	}
	code, raw := del(task.ID, fmt.Sprintf("?expected_revision=%d", task.Revision))
	c := conflictOf(t, raw)
	if code != 409 || c.Code != model.ConflictStale || c.Task == nil || c.Task.ID != task.ID ||
		c.Task.Status != model.TaskStatusRunning || c.Task.Revision <= task.Revision {
		t.Fatalf("stale delete: %d %s", code, raw)
	}
	if _, err := st.GetTask(task.ID); err != nil {
		t.Fatalf("a refused delete removed the task: %v", err)
	}
	if code, raw := del(task.ID, fmt.Sprintf("?expected_revision=%d", c.Task.Revision)); code != 204 {
		t.Fatalf("delete at the current revision: %d %s", code, raw)
	}
	other := readyTask(t, st, "claudio")
	if code, raw := del(other.ID, ""); code != 204 { // an older client
		t.Fatalf("delete without a revision: %d %s", code, raw)
	}
}

// The 409 shows the task the refusing transaction read, even if it is deleted before the
// answer is written.
func TestAStaleAnswerUsesTheTaskCarriedByTheError(t *testing.T) {
	_, st, _ := newCappedServer(t, 4)
	task := readyTask(t, st, "claudio")
	if _, err := st.DeleteTask(task.ID); err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	(&Server{Store: st}).writeStale(w, task.ID, &store.StaleError{Fields: []string{"prompt"}, Task: task})
	c := conflictOf(t, w.Body.Bytes())
	if w.Code != 409 || c.Code != model.ConflictStale || c.Task == nil || c.Task.Revision != task.Revision {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}

func TestRereadTaskAnswers404ForADeletedTask(t *testing.T) {
	_, st, _ := newCappedServer(t, 4)
	task := readyTask(t, st, "claudio")
	s := &Server{Store: st}
	w := httptest.NewRecorder()
	if got, ok := s.rereadTask(w, task.ID); !ok || got.ID != task.ID || w.Body.Len() != 0 {
		t.Fatalf("existing task: %v %+v %s", ok, got, w.Body)
	}
	w = httptest.NewRecorder()
	if _, ok := s.rereadTask(w, task.ID+1); ok || w.Code != 404 {
		t.Fatalf("missing task: %v %d %s", ok, w.Code, w.Body)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	w = httptest.NewRecorder()
	if _, ok := s.rereadTask(w, task.ID); ok || w.Code != 500 {
		t.Fatalf("broken store: %v %d %s", ok, w.Code, w.Body)
	}
}

// A trigger the task's status forbids is an ordinary refusal even from an old revision, and a
// stale one changes nothing.
func TestARefusedTriggerFromAnOldRevisionIsNotStale(t *testing.T) {
	srv, st, _ := newCappedServer(t, 4)
	task := readyTask(t, st, "claudio")
	if code, raw := transition(t, srv.URL, task.ID, "claim", legacyClaim); code != 200 {
		t.Fatalf("claim: %d %s", code, raw)
	}
	before, err := st.GetTask(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	old := model.TransitionRequest{ExpectedRevision: task.Revision}
	code, raw := transition(t, srv.URL, task.ID, "approve", old)
	if c := conflictOf(t, raw); code != 409 || c.Code != "" || c.Status != model.TaskStatusRunning {
		t.Fatalf("forbidden approve: %d %s", code, raw)
	}
	code, raw = transition(t, srv.URL, task.ID, "cancel", old)
	if c := conflictOf(t, raw); code != 409 || c.Code != model.ConflictStale {
		t.Fatalf("stale cancel: %d %s", code, raw)
	}
	after, err := st.GetTask(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Status != before.Status || after.Revision != before.Revision {
		t.Fatalf("task changed: before %+v, after %+v", before, after)
	}
}

func TestDeleteAnnouncesTheDependentsItDrafted(t *testing.T) {
	srv, st, h := newCappedServer(t, 4)
	x, y := readyTask(t, st, "claudio"), readyTask(t, st, "claudio")
	if _, err := st.AddDependency(y.ID, model.AddDependencyRequest{DepKind: "task", DepID: x.ID}); err != nil {
		t.Fatal(err)
	}
	events, stop := h.Subscribe()
	defer stop()
	resp := doReq(t, http.MethodDelete, fmt.Sprintf("%s/api/tasks/%d", srv.URL, x.ID), nil)
	resp.Body.Close()
	if resp.StatusCode != 204 {
		t.Fatalf("delete: %d", resp.StatusCode)
	}
	next := func() model.Event {
		t.Helper()
		select {
		case e := <-events:
			return e
		case <-time.After(time.Second):
			t.Fatal("no event after the delete")
			return model.Event{}
		}
	}
	first, second := next(), next()
	if first.Type != "task.deleted" || second.Type != "task.updated" || second.Task.ID != y.ID || second.Task.Status != model.TaskStatusDraft {
		t.Fatalf("events: %+v, %+v", first, second)
	}
}

func TestApproveProjectTakesTheDraftsOnScreen(t *testing.T) {
	srv, st, _ := newCappedServer(t, 4)
	p, err := st.CreateProject(model.CreateProjectRequest{App: "claudio", Title: "P"})
	if err != nil {
		t.Fatal(err)
	}
	var ids []int64
	for range 2 {
		task, err := st.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "go", ProjectID: &p.ID})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, task.ID)
	}
	resp := post(t, fmt.Sprintf("%s/api/projects/%d/approve", srv.URL, p.ID), model.ApproveProjectRequest{TaskIDs: ids[:1]})
	defer resp.Body.Close()
	var res model.ApproveProjectResult
	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil || len(res.Tasks) != 1 || res.Tasks[0].ID != ids[0] || res.Left != 1 {
		t.Fatalf("%d %+v %v", resp.StatusCode, res, err)
	}
}

// A list that names none of the drafts approves none, also when the body has no Content-Length.
func TestApproveProjectNeverWidensTheList(t *testing.T) {
	for name, body := range map[string]io.Reader{
		"empty list":     strings.NewReader(`{"task_ids":[]}`),
		"unknown id":     strings.NewReader(`{"task_ids":[999,999]}`),
		"chunked":        io.MultiReader(strings.NewReader(`{"task_ids":[999]}`)),
		"not valid json": strings.NewReader(`{`),
	} {
		t.Run(name, func(t *testing.T) {
			srv, st, _ := newCappedServer(t, 4)
			p, err := st.CreateProject(model.CreateProjectRequest{App: "claudio", Title: "P"})
			if err != nil {
				t.Fatal(err)
			}
			task, err := st.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "go", ProjectID: &p.ID})
			if err != nil {
				t.Fatal(err)
			}
			resp, err := http.Post(fmt.Sprintf("%s/api/projects/%d/approve", srv.URL, p.ID), "application/json", body)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if want := map[bool]int{true: 400, false: 200}[name == "not valid json"]; resp.StatusCode != want {
				t.Fatalf("status %d, want %d", resp.StatusCode, want)
			}
			got, err := st.GetTask(task.ID)
			if err != nil || got.Status != model.TaskStatusDraft {
				t.Fatalf("task: %s, %v", got.Status, err)
			}
			if p, err := st.GetProject(p.ID); err != nil || p.Approved {
				t.Fatalf("project approved: %v, %v", p.Approved, err)
			}
		})
	}
}
