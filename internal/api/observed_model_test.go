package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"claudio/internal/model"
)

func putModel(t *testing.T, base string, id int64, body string) (int, map[string]any) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPut, fmt.Sprintf("%s/api/tasks/%d/model", base, id), bytes.NewBufferString(body))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func TestReportModelPublishesOnlyChanges(t *testing.T) {
	srv, st, h := newCappedServer(t, 4)
	task := readyTask(t, st, "claudio")
	if _, err := st.ClaimTask(task.ID, model.ClaimRequest{RunnerMachine: "pc", TmuxSession: "claude-1", Agent: "claude"}); err != nil {
		t.Fatal(err)
	}
	ch, cancel := h.Subscribe()
	defer cancel()

	const body = `{"model":" claude-opus-5-5 ","tmux_session":"claude-1"}`
	code, out := putModel(t, srv.URL, task.ID, body)
	if code != 200 || out["model_observed"] != "claude-opus-5-5" || out["agent"] != "claude" {
		t.Fatalf("report = %d %v", code, out)
	}
	if _, ok := out["model_requested"]; ok {
		t.Errorf("an empty requested model must be left out: %v", out)
	}
	select {
	case e := <-ch:
		if e.Type != "task.updated" || e.Task.ModelObserved != "claude-opus-5-5" {
			t.Fatalf("event = %+v", e)
		}
	case <-time.After(time.Second):
		t.Fatal("no task.updated for a new model")
	}
	if code, _ := putModel(t, srv.URL, task.ID, body); code != 200 {
		t.Fatalf("same report = %d", code)
	}
	select {
	case e := <-ch:
		t.Fatalf("an unchanged model published %+v", e)
	case <-time.After(50 * time.Millisecond):
	}
}

func TestReportModelRefusals(t *testing.T) {
	srv, st, _ := newCappedServer(t, 4)
	task := readyTask(t, st, "claudio")
	if code, _ := putModel(t, srv.URL, task.ID, `{"model":"m","tmux_session":"claude-1"}`); code != 409 {
		t.Errorf("queued task = %d, want 409", code)
	}
	if code, _ := putModel(t, srv.URL, 999, `{"model":"m","tmux_session":"claude-1"}`); code != 404 {
		t.Errorf("no such task = %d, want 404", code)
	}
	for _, body := range []string{`{"model":"m","account":"two words","tmux_session":"claude-1"}`, `{"tmux_session":"claude-1"}`, `{"model":"two words","tmux_session":"claude-1"}`,
		`{"model":"` + strings.Repeat("m", 201) + `","tmux_session":"claude-1"}`} {
		if code, _ := putModel(t, srv.URL, task.ID, body); code != 422 {
			t.Errorf("%.40s = %d, want 422", body, code)
		}
	}
}

func TestReportModelCarriesTheAccount(t *testing.T) {
	srv, st, h := newCappedServer(t, 4)
	task := readyTask(t, st, "claudio")
	if _, err := st.ClaimTask(task.ID, model.ClaimRequest{RunnerMachine: "pc", TmuxSession: "claude-1", Agent: "claude"}); err != nil {
		t.Fatal(err)
	}
	// An older runner sends no account, and an unknown one is left out of the task.
	const old = `{"model":"claude-opus-5-5","tmux_session":"claude-1"}`
	code, out := putModel(t, srv.URL, task.ID, old)
	if _, ok := out["account"]; code != 200 || ok {
		t.Fatalf("report without account = %d %v", code, out)
	}
	ch, cancel := h.Subscribe()
	defer cancel()
	code, out = putModel(t, srv.URL, task.ID, `{"model":"claude-opus-5-5","account":" ana@example.com ","tmux_session":"claude-1"}`)
	if code != 200 || out["account"] != "ana@example.com" {
		t.Fatalf("report = %d %v", code, out)
	}
	select {
	case e := <-ch:
		if e.Type != "task.updated" || e.Task.Account != "ana@example.com" {
			t.Fatalf("event = %+v", e)
		}
	case <-time.After(time.Second):
		t.Fatal("no task.updated for a new account")
	}
	if code, out = putModel(t, srv.URL, task.ID, old); code != 200 || out["account"] != "ana@example.com" {
		t.Fatalf("a report without account must keep it: %d %v", code, out)
	}
}
