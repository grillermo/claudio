package runner

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"claudio/internal/model"
	"claudio/internal/store"
	"claudio/internal/usage"
	"claudio/internal/usage/usagetest"
)

func claimedTask(t *testing.T, st *store.Store, machine, session, worktree, agent, requested string) model.Task {
	t.Helper()
	task, err := st.CreateTask(model.CreateTaskRequest{App: "demo", Prompt: "go"})
	if err != nil {
		t.Fatal(err)
	}
	q := model.TaskStatusQueued
	if _, err := st.UpdateTask(task.ID, model.UpdateTaskRequest{Status: &q}); err != nil {
		t.Fatal(err)
	}
	task, err = st.ClaimTask(task.ID, model.ClaimRequest{RunnerMachine: machine, TmuxSession: session, WorktreePath: worktree, Agent: agent, Model: requested})
	if err != nil {
		t.Fatal(err)
	}
	return task
}

// writeTranscript writes a session titled session whose last main-thread call used mdl at at.
func writeTranscript(t *testing.T, cfg, worktree, id, session, mdl string, at time.Time) {
	t.Helper()
	dir := filepath.Join(cfg, "projects", usage.ClaudeProjectKey(worktree))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	stamp := at.UTC().Format(time.RFC3339Nano)
	body := `{"type":"custom-title","customTitle":"` + session + `"}` + "\n" +
		`{"type":"assistant","isSidechain":false,"timestamp":"` + stamp + `","message":{"id":"a","model":"` + mdl + `","usage":{"output_tokens":1}}}` + "\n" +
		`{"type":"assistant","isSidechain":true,"timestamp":"` + stamp + `","message":{"id":"b","model":"claude-haiku-5-5","usage":{"output_tokens":1}}}` + "\n"
	if err := os.WriteFile(filepath.Join(dir, id+".jsonl"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func observed(t *testing.T, st *store.Store, id int64) string {
	t.Helper()
	task, err := st.GetTask(id)
	if err != nil {
		t.Fatal(err)
	}
	return task.ModelObserved
}

func TestReportModelsFollowsClaudeAndAgySessions(t *testing.T) {
	st, ts := newTestAPI(t)
	cfg, agy := t.TempDir(), usagetest.NewAgyDir(t)
	now := time.Now()
	claude := claimedTask(t, st, "pc", "claude-task-1", "/w/task-1", "claude", "opusplan")
	agyTask := claimedTask(t, st, "pc", "agy-task-2", "/w/task-2", "agy", "")
	elsewhere := claimedTask(t, st, "mac", "claude-task-3", "/w/task-3", "claude", "")
	silent := claimedTask(t, st, "pc", "claude-task-4", "/w/task-4", "claude", "")
	// An earlier attempt left a transcript with the same title: its model is not this run's.
	writeTranscript(t, cfg, "/w/task-4", "old", "claude-task-4", "claude-sonnet-5-5", now.Add(-time.Hour))
	writeTranscript(t, cfg, "/w/task-1", "s1", "claude-task-1", "claude-opus-5-5", now)
	writeTranscript(t, cfg, "/w/task-3", "s3", "claude-task-3", "claude-opus-5-5", now)
	agy.Add(t, "c2", "", "/w/task-2", now.UTC().Format("2006-01-02 15:04:05.999999999-07:00"),
		usagetest.Blob(usagetest.Call{Model: "gemini-4-neon", In: 1, Out: 1, Peak: 1, Window: 1}))

	r := &Runner{Client: NewClient(ts.URL, nil), Machine: "pc", ClaudeConfigDirs: []string{cfg}, AgyDir: agy.Dir}
	r.ReportModels(context.Background())
	for id, want := range map[int64]string{claude.ID: "claude-opus-5-5", agyTask.ID: "gemini-4-neon", elsewhere.ID: "", silent.ID: ""} {
		if got := observed(t, st, id); got != want {
			t.Errorf("task %d observed %q, want %q", id, got, want)
		}
	}

	// opusplan moves on to Sonnet, in a second transcript (another account).
	writeTranscript(t, cfg, "/w/task-1", "s0", "claude-task-1", "claude-sonnet-5-5", now.Add(time.Minute))
	r.ReportModels(context.Background())
	if got := observed(t, st, claude.ID); got != "claude-sonnet-5-5" {
		t.Errorf("after the switch: %q", got)
	}
}

func TestReportModelsPostsOnlyChanges(t *testing.T) {
	cfg := t.TempDir()
	started := time.Now()
	writeTranscript(t, cfg, "/w/task-1", "s1", "claude-task-1", "claude-opus-5-5", started)
	var puts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut {
			puts.Add(1)
			http.Error(w, "404 page not found", http.StatusNotFound) // a server from before this route
			return
		}
		w.Write([]byte(`[{"id":1,"status":"running","tmux_session":"claude-task-1","worktree_path":"/w/task-1","model_observed":"claude-opus-5-5"},
			{"id":2,"status":"running","tmux_session":"claude-task-1","worktree_path":"/w/task-1"}]`))
	}))
	defer srv.Close()
	r := &Runner{Client: NewClient(srv.URL, nil), Machine: "pc", ClaudeConfigDirs: []string{cfg}}
	r.ReportModels(context.Background())
	if n := puts.Load(); n != 1 {
		t.Fatalf("PUTs = %d, want 1: task 1 already shows its model", n)
	}
}

func TestReportModelsFollowsTheAccount(t *testing.T) {
	st, ts := newTestAPI(t)
	home, agy := t.TempDir(), usagetest.NewAgyDir(t)
	main, swap := filepath.Join(home, ".claude"), filepath.Join(home, "sessions", "2-bob_example.com")
	now := time.Now()
	claude := claimedTask(t, st, "pc", "claude-task-1", "/w/task-1", "claude", "")
	agyTask := claimedTask(t, st, "pc", "agy-task-2", "/w/task-2", "agy", "")
	writeTranscript(t, main, "/w/task-1", "s1", "claude-task-1", "claude-opus-5-5", now)
	agy.Add(t, "c2", "", "/w/task-2", now.UTC().Format("2006-01-02 15:04:05.999999999-07:00"),
		usagetest.Blob(usagetest.Call{Model: "gemini-4-neon", In: 1, Out: 1, Peak: 1, Window: 1}))
	state := filepath.Join(home, ".claude.json")
	writeState := func(body string) {
		t.Helper()
		if err := os.WriteFile(state, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	r := &Runner{Client: NewClient(ts.URL, nil), Machine: "pc", AgyDir: agy.Dir,
		ClaudeConfigDirs: []string{main, filepath.Join(home, "sessions", "*")}}
	check := func(step string, id int64, wantModel, wantAccount string) {
		t.Helper()
		r.ReportModels(context.Background())
		task, err := st.GetTask(id)
		if err != nil || task.ModelObserved != wantModel || task.Account != wantAccount {
			t.Fatalf("%s: %q on %q, %v; want %q on %q", step, task.ModelObserved, task.Account, err, wantModel, wantAccount)
		}
	}

	writeState(`{"oauth`) // unreadable: the model is still reported
	check("broken account file", claude.ID, "claude-opus-5-5", "")
	writeState(`{"oauthAccount":{"emailAddress":"ana@example.com"}}`)
	check("account known later", claude.ID, "claude-opus-5-5", "ana@example.com")
	// The session moves to another account and keeps its model.
	writeTranscript(t, swap, "/w/task-1", "s2", "claude-task-1", "claude-opus-5-5", now.Add(time.Minute))
	check("account switch", claude.ID, "claude-opus-5-5", "bob@example.com")
	check("agy", agyTask.ID, "gemini-4-neon", "")
}
