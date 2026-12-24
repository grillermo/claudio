package runner

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"claudio/internal/model"
)

// claimRunner is a runner against url whose tmux only records its arguments.
func claimRunner(t *testing.T, url string) (r *Runner, killed func() bool) {
	t.Helper()
	dir := t.TempDir()
	log := filepath.Join(dir, "tmux.log")
	tmux := filepath.Join(dir, "tmux")
	if err := os.WriteFile(tmux, []byte("#!/bin/sh\necho \"$@\" >> "+log+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	r = &Runner{Client: NewClient(url, nil), Machine: "pc", TmuxBin: tmux, active: map[int64]string{},
		ClaimRetry: []time.Duration{time.Millisecond, time.Millisecond}}
	return r, func() bool {
		b, _ := os.ReadFile(log)
		return strings.Contains(string(b), "kill-session -t =s1")
	}
}

// T3: the prompt was edited between the hand-out and the claim.
func TestClaimOfAnEditedTaskStopsTheAgent(t *testing.T) {
	st, ts := newTestAPI(t)
	task, err := st.CreateTask(model.CreateTaskRequest{App: "demo", Prompt: "old"})
	if err != nil {
		t.Fatal(err)
	}
	queued := model.TaskStatusQueued
	if _, err := st.UpdateTask(task.ID, model.UpdateTaskRequest{Status: &queued}); err != nil {
		t.Fatal(err)
	}
	handed, err := st.NextReadyTask()
	if err != nil || handed == nil {
		t.Fatalf("hand-out: %+v, %v", handed, err)
	}
	prompt := "new"
	if _, err := st.EditTask(task.ID, model.UpdateTaskRequest{Prompt: &prompt, BaseRevision: handed.Revision}); err != nil {
		t.Fatal(err)
	}
	r, killed := claimRunner(t, ts.URL)
	if err := r.claimLaunched(context.Background(), *handed, launched{Session: "s1"}, "/w", "b"); err != nil {
		t.Fatal(err)
	}
	if !killed() || r.ActiveSlots() != 0 {
		t.Fatalf("the agent with the old prompt still runs (killed %v, slots %d)", killed(), r.ActiveSlots())
	}
	again, _ := st.NextReadyTask()
	if again == nil || again.Prompt != "new" {
		t.Fatalf("want the task handed out again with the new prompt, got %+v", again)
	}
	if err := r.claimLaunched(context.Background(), *again, launched{Session: "s2"}, "/w", "b"); err != nil || r.ActiveSlots() != 1 {
		t.Fatalf("second launch: %v, %d slots", err, r.ActiveSlots())
	}
}

// T4: the task was deleted while its agent started.
func TestClaimOfADeletedTaskStopsTheAgent(t *testing.T) {
	_, ts := newTestAPI(t)
	r, killed := claimRunner(t, ts.URL)
	if err := r.claimLaunched(context.Background(), model.Task{ID: 999}, launched{Session: "s1"}, "/w", "b"); err != nil {
		t.Fatal(err)
	}
	if !killed() {
		t.Fatal("an agent keeps running for a task that no longer exists")
	}
}

// T15: the server took the claim but its reply was lost.
func TestClaimIsRepeatedAfterALostReply(t *testing.T) {
	st, ts := newTestAPI(t)
	task, _ := st.CreateTask(model.CreateTaskRequest{App: "demo", Prompt: "go"})
	queued := model.TaskStatusQueued
	task, err := st.UpdateTask(task.ID, model.UpdateTaskRequest{Status: &queued})
	if err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	lossy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		out, _ := http.NewRequest(req.Method, ts.URL+req.URL.Path, req.Body)
		out.Header, out.ContentLength = req.Header, req.ContentLength
		resp, err := http.DefaultClient.Do(out)
		if err != nil {
			t.Error(err)
			return
		}
		defer resp.Body.Close()
		if calls.Add(1) == 1 {
			panic(http.ErrAbortHandler) // drops the connection without an answer
		}
		w.WriteHeader(resp.StatusCode)
		io.Copy(w, resp.Body)
	}))
	defer lossy.Close()
	r, killed := claimRunner(t, lossy.URL)
	if err := r.claimLaunched(context.Background(), task, launched{Session: "s1"}, "/w", "b"); err != nil {
		t.Fatal(err)
	}
	if killed() || r.ActiveSlots() != 1 {
		t.Fatalf("killed %v, slots %d; want the same agent kept", killed(), r.ActiveSlots())
	}
}

func TestAnUnclaimedAgentIsStoppedWhenTheServerStaysAway(t *testing.T) {
	down := httptest.NewServer(http.NotFoundHandler())
	down.Close()
	r, killed := claimRunner(t, down.URL)
	if err := r.claimLaunched(context.Background(), model.Task{ID: 1}, launched{Session: "s1"}, "/w", "b"); err == nil {
		t.Fatal("want the network error")
	}
	if !killed() {
		t.Fatal("the agent keeps running although the server never heard of it")
	}
}
