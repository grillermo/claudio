package runner

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"claudio/internal/api"
	"claudio/internal/hub"
	"claudio/internal/model"
	"claudio/internal/store"
)

func newTestAPI(t *testing.T) (*store.Store, *httptest.Server) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	srv := &api.Server{Store: st, Hub: hub.New(), MaxWait: 2 * time.Second}
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return st, ts
}

func TestComposeTaskPromptIncludesUpstreamContext(t *testing.T) {
	task := model.Task{ID: 5, Title: "Frontend", Prompt: "Build the view."}
	upTasks := []model.Task{{ID: 2, Title: "Backend", Summary: "Added /api/projects"}}
	upQs := []model.Question{{
		ID: 9, Header: "Theme", Question: "Light or dark?",
		Answer: &model.Answer{Selected: []string{"Dark"}, Note: "OLED"},
	}}
	p := ComposeTaskPrompt(task, upTasks, upQs)
	for _, want := range []string{"Build the view.", "Upstream Context", "Backend", "Added /api/projects", "Light or dark?", "Dark", "OLED"} {
		if !strings.Contains(p, want) {
			t.Fatalf("missing %q in prompt:\n%s", want, p)
		}
	}
}

func TestReconcileFlagsOrphanedTmuxSessionsAndCountsLiveSlots(t *testing.T) {
	st, ts := newTestAPI(t)
	t1, _ := st.CreateTask(model.CreateTaskRequest{Project: "demo", Title: "Alive", Prompt: "a"})
	t2, _ := st.CreateTask(model.CreateTaskRequest{Project: "demo", Title: "Dead", Prompt: "b"})
	q := model.TaskStatusQueued
	st.UpdateTask(t1.ID, model.UpdateTaskRequest{Status: &q})
	st.UpdateTask(t2.ID, model.UpdateTaskRequest{Status: &q})
	st.ClaimTask(t1.ID, model.ClaimRequest{RunnerMachine: "pc", TmuxSession: "claude-alive"})
	st.ClaimTask(t2.ID, model.ClaimRequest{RunnerMachine: "pc", TmuxSession: "claude-dead"})

	tmp := t.TempDir()
	fakeTmux := filepath.Join(tmp, "tmux")
	os.WriteFile(fakeTmux, []byte("#!/bin/sh\n[ \"$1\" = \"has-session\" ] && [ \"$3\" = \"=claude-alive\" ] && exit 0\nexit 1\n"), 0755)

	r := &Runner{
		Client:  NewClient(ts.URL, ts.Client()),
		Machine: "pc",
		Slots:   3,
		TmuxBin: fakeTmux,
	}
	if err := r.Reconcile(context.Background()); err != nil {
		t.Fatalf("Reconcile: %v", err)
	}
	if r.ActiveSlots() != 1 {
		t.Fatalf("want 1 active slot, got %d", r.ActiveSlots())
	}
	got2, _ := st.GetTask(t2.ID)
	if got2.Status != model.TaskStatusNeedsReview {
		t.Fatalf("dead session task should be needs_review, got %s", got2.Status)
	}
}

func TestRunnerLaunchAndAutoMergeEndToEnd(t *testing.T) {
	st, ts := newTestAPI(t)
	projectsDir := t.TempDir()
	repo := filepath.Join(projectsDir, "demo")
	os.MkdirAll(repo, 0755)
	runGit(t, repo, "init", "-b", "main")
	runGit(t, repo, "config", "user.email", "test@example.com")
	runGit(t, repo, "config", "user.name", "Test")
	os.WriteFile(filepath.Join(repo, "README.md"), []byte("init\n"), 0644)
	runGit(t, repo, "add", "README.md")
	runGit(t, repo, "commit", "-m", "init")

	binDir := t.TempDir()
	// Fake clauton commits a file in the current worktree dir and prints a session name.
	fakeClauton := filepath.Join(binDir, "clauton")
	os.WriteFile(fakeClauton, []byte(`#!/bin/sh
echo "done" > result.txt
git add result.txt
git commit -m "task work" >/dev/null
echo "claude-demo-task-1"
`), 0755)
	fakeTmux := filepath.Join(binDir, "tmux")
	os.WriteFile(fakeTmux, []byte("#!/bin/sh\nexit 0\n"), 0755)

	task, _ := st.CreateTask(model.CreateTaskRequest{Project: "demo", Title: "Work", Prompt: "do work"})
	// Clear orchestrator flag and approve task.
	st.ApplySuggestions("demo", model.SuggestionsRequest{})
	q := model.TaskStatusQueued
	st.UpdateTask(task.ID, model.UpdateTaskRequest{Status: &q})

	r := &Runner{
		Client:       NewClient(ts.URL, ts.Client()),
		ProjectsDir:  projectsDir,
		Machine:      "pc",
		Slots:        1,
		ClautonBin:   fakeClauton,
		TmuxBin:      fakeTmux,
		PollTimeoutS: 1,
	}
	// 1. Step claims and launches the task -> active slots = 1.
	if err := r.Step(context.Background()); err != nil {
		t.Fatalf("Step 1 (run): %v", err)
	}
	got, _ := st.GetTask(task.ID)
	if got.Status != model.TaskStatusRunning || got.TmuxSession != "claude-demo-task-1" || r.ActiveSlots() != 1 {
		t.Fatalf("after launch: task=%+v slots=%d", got, r.ActiveSlots())
	}

	// 2. Signal completion -> Step merges cleanly into main and frees slot.
	st.CompleteTask(task.ID, "finished")
	if err := r.Step(context.Background()); err != nil {
		t.Fatalf("Step 2 (merge): %v", err)
	}
	got, _ = st.GetTask(task.ID)
	if got.Status != model.TaskStatusDone || r.ActiveSlots() != 0 {
		t.Fatalf("after merge: task=%+v slots=%d", got, r.ActiveSlots())
	}
	if _, err := os.Stat(filepath.Join(repo, "result.txt")); err != nil {
		t.Fatalf("merged result.txt missing on main: %v", err)
	}
}
