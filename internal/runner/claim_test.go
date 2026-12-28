package runner

import (
	"bytes"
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

	"claudio/internal/lifecycle"
	"claudio/internal/model"
	"claudio/internal/store"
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

// claimProxy forwards to the API at target. The reply of the first claim is lost, after
// committed (if set) has run. get, when it returns true, has answered a GET itself, and
// rewrite changes the body of later replies.
type claimProxy struct {
	target    string
	committed func()
	get       func(w http.ResponseWriter) bool
	rewrite   func([]byte) []byte
	posts     atomic.Int32
}

func (p *claimProxy) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	if req.Method == http.MethodGet && p.get != nil && p.get(w) {
		return
	}
	out, _ := http.NewRequest(req.Method, p.target+req.URL.Path, req.Body)
	out.Header, out.ContentLength = req.Header, req.ContentLength
	resp, err := http.DefaultClient.Do(out)
	if err != nil {
		panic(http.ErrAbortHandler)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if req.Method == http.MethodPost && p.posts.Add(1) == 1 {
		if p.committed != nil {
			p.committed()
		}
		panic(http.ErrAbortHandler)
	}
	if p.rewrite != nil {
		body = p.rewrite(body)
	}
	w.WriteHeader(resp.StatusCode)
	w.Write(body)
}

func queuedTask(t *testing.T, st *store.Store) model.Task {
	t.Helper()
	task, err := st.CreateTask(model.CreateTaskRequest{App: "demo", Prompt: "go"})
	if err != nil {
		t.Fatal(err)
	}
	queued := model.TaskStatusQueued
	task, err = st.UpdateTask(task.ID, model.UpdateTaskRequest{Status: &queued})
	if err != nil {
		t.Fatal(err)
	}
	return task
}

// claimThrough claims a queued task through p and reports what happened to its agent.
func claimThrough(t *testing.T, ctx context.Context, st *store.Store, p *claimProxy) (slots int, killed bool) {
	t.Helper()
	task := queuedTask(t, st)
	srv := httptest.NewServer(p)
	t.Cleanup(srv.Close)
	r, wasKilled := claimRunner(t, srv.URL)
	if err := r.claimLaunched(ctx, task, launched{Session: "s1"}, "/w", "b"); err != nil {
		t.Fatal(err)
	}
	return r.ActiveSlots(), wasKilled()
}

func unavailable(w http.ResponseWriter) bool {
	w.WriteHeader(http.StatusBadGateway)
	return true
}

// The 409 to a repeated claim carries the task, so a failing GET does not matter.
func TestARepeatedClaimNeedsNoLookup(t *testing.T) {
	st, ts := newTestAPI(t)
	slots, killed := claimThrough(t, context.Background(), st, &claimProxy{target: ts.URL, get: unavailable})
	if killed || slots != 1 {
		t.Fatalf("killed %v, slots %d; want the claimed agent kept", killed, slots)
	}
}

// An older server's 409 has no task: it is looked up, and a failed lookup is tried again.
func TestAFailedLookupOfARepeatedClaimIsRetried(t *testing.T) {
	st, ts := newTestAPI(t)
	var gets atomic.Int32
	slots, killed := claimThrough(t, context.Background(), st, &claimProxy{
		target: ts.URL,
		get:    func(w http.ResponseWriter) bool { return gets.Add(1) == 1 && unavailable(w) },
		rewrite: func(b []byte) []byte {
			if bytes.Contains(b, []byte(`"error"`)) {
				return []byte(`{"error":"refused"}`)
			}
			return b
		},
	})
	if killed || slots != 1 || gets.Load() != 2 {
		t.Fatalf("killed %v, slots %d, lookups %d; want the agent kept after a second lookup", killed, slots, gets.Load())
	}
}

// The runner is told to stop while its claim, already committed, is in flight.
func TestAClaimCommittedBeforeShutdownKeepsItsAgent(t *testing.T) {
	st, ts := newTestAPI(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	slots, killed := claimThrough(t, ctx, st, &claimProxy{target: ts.URL, committed: cancel})
	if killed || slots != 1 {
		t.Fatalf("killed %v, slots %d; want the claimed agent kept", killed, slots)
	}
}

func TestARefusedClaimStopsTheAgentDuringShutdown(t *testing.T) {
	_, ts := newTestAPI(t)
	r, killed := claimRunner(t, ts.URL)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := r.claimLaunched(ctx, model.Task{ID: 999}, launched{Session: "s1"}, "/w", "b"); err != nil {
		t.Fatal(err)
	}
	if !killed() {
		t.Fatal("the refused agent keeps running")
	}
}

// The agent finished before the runner could repeat its claim: it is ours, but needs no slot.
func TestARepeatedClaimOfACompletingTaskKeepsTheAgentWithoutASlot(t *testing.T) {
	st, ts := newTestAPI(t)
	complete := func() {
		tasks, err := NewClient(ts.URL, nil).ListRunningTasks(context.Background(), "pc")
		if err != nil || len(tasks) != 1 {
			t.Errorf("running: %+v, %v", tasks, err)
			return
		}
		if _, err := st.Fire(tasks[0].ID, lifecycle.Complete, store.FireOpts{Args: lifecycle.Args{Summary: "done"}}); err != nil {
			t.Error(err)
		}
	}
	slots, killed := claimThrough(t, context.Background(), st, &claimProxy{target: ts.URL, committed: complete})
	if killed || slots != 0 {
		t.Fatalf("killed %v, slots %d; want the agent left alone and no slot", killed, slots)
	}
}

// A task the user forced takes no slot of a runner started with -slots, neither when it is
// claimed nor when a restarted runner finds it running.
func TestForcedTaskTakesNoRunnerSlot(t *testing.T) {
	st, ts := newTestAPI(t)
	normal, forced := queuedTask(t, st), queuedTask(t, st)
	if _, err := st.Fire(forced.ID, lifecycle.ForceRun, store.FireOpts{}); err != nil {
		t.Fatal(err)
	}
	r, _ := claimRunner(t, ts.URL)
	// The task as it was handed out: the claim's reply says whether it is forced by now.
	if err := r.claimLaunched(context.Background(), forced, launched{Session: "s2"}, "/w", "b"); err != nil {
		t.Fatal(err)
	}
	if r.ActiveSlots() != 0 {
		t.Fatalf("a forced task took a slot: %d", r.ActiveSlots())
	}
	if err := r.claimLaunched(context.Background(), normal, launched{Session: "s3"}, "/w", "b"); err != nil {
		t.Fatal(err)
	}
	if r.ActiveSlots() != 1 {
		t.Fatalf("want the normal task counted, got %d", r.ActiveSlots())
	}

	again, _ := claimRunner(t, ts.URL) // its tmux finds every session
	if err := again.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	if again.ActiveSlots() != 1 {
		t.Fatalf("after a restart: %d slots, want 1", again.ActiveSlots())
	}
}
