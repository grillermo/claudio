package runner

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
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
	upTasks := []model.Task{{ID: 2, Title: "Backend", Summary: "Added /api/apps"}}
	upQs := []model.Question{{
		ID: 9, Header: "Theme", Question: "Light or dark?",
		Answer: &model.Answer{Selected: []string{"Dark"}, Note: "OLED"},
	}}
	p := ComposeTaskPrompt(task, nil, upTasks, upQs)
	for _, want := range []string{"Build the view.", "Upstream Context", "Backend", "Added /api/apps", "Light or dark?", "Dark", "OLED"} {
		if !strings.Contains(p, want) {
			t.Fatalf("missing %q in prompt:\n%s", want, p)
		}
	}
}

func TestComposeTaskPromptNeverWaitsOnATypedReply(t *testing.T) {
	task := model.Task{ID: 5, Title: "Frontend", Prompt: "Build the view."}
	p := ComposeTaskPrompt(task, nil, nil, nil)
	for _, want := range []string{
		"never assume the user is in front of the terminal",
		"Never use AskUserQuestion",
		"never end a turn waiting for a typed reply",
		"`ask_question`",
		"`create_review`",
		"~/.local/bin/claudio notify",
		"never ntfy",
	} {
		if !strings.Contains(p, want) {
			t.Fatalf("missing %q in prompt:\n%s", want, p)
		}
	}
}

func TestReconcileFlagsOrphanedTmuxSessionsAndCountsLiveSlots(t *testing.T) {
	st, ts := newTestAPI(t)
	t1, _ := st.CreateTask(model.CreateTaskRequest{App: "demo", Title: "Alive", Prompt: "a"})
	t2, _ := st.CreateTask(model.CreateTaskRequest{App: "demo", Title: "Dead", Prompt: "b"})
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
	appsDir := t.TempDir()
	repo := filepath.Join(appsDir, "demo")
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

	task, _ := st.CreateTask(model.CreateTaskRequest{App: "demo", Title: "Work", Prompt: "do work"})
	// Clear orchestrator flag and approve task.
	st.ApplySuggestions("demo", model.SuggestionsRequest{})
	q := model.TaskStatusQueued
	st.UpdateTask(task.ID, model.UpdateTaskRequest{Status: &q})

	r := &Runner{
		Client:       NewClient(ts.URL, ts.Client()),
		AppsDir:      appsDir,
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

func TestFailingCheckFlagsNeedsReviewAndAFixMerges(t *testing.T) {
	st, ts := newTestAPI(t)
	repo, wtPath, branch := gatedWorktree(t, "#!/bin/sh\ngrep -q fixed feature.txt || { echo 'FAIL: TestThing'; exit 1; }\n")
	task, _ := st.CreateTask(model.CreateTaskRequest{App: filepath.Base(repo), Title: "Work", Prompt: "do work"})
	st.ApplySuggestions(task.App, model.SuggestionsRequest{}) // clears orchestrator_needed
	q := model.TaskStatusQueued
	st.UpdateTask(task.ID, model.UpdateTaskRequest{Status: &q})
	st.ClaimTask(task.ID, model.ClaimRequest{RunnerMachine: "pc", WorktreePath: wtPath, Branch: branch, TmuxSession: "claude-work"})

	binDir := t.TempDir()
	tmuxLog := filepath.Join(binDir, "log")
	fakeTmux := filepath.Join(binDir, "tmux")
	os.WriteFile(fakeTmux, []byte("#!/bin/sh\necho \"$@\" >> '"+tmuxLog+"'\n"), 0755)
	r := &Runner{
		Client:       NewClient(ts.URL, ts.Client()),
		AppsDir:      filepath.Dir(repo),
		Machine:      "pc",
		TmuxBin:      fakeTmux,
		PollTimeoutS: 1,
		active:       map[int64]string{task.ID: "claude-work"},
	}

	st.CompleteTask(task.ID, "finished")
	if err := r.Step(context.Background()); err != nil {
		t.Fatalf("Step (failing check): %v", err)
	}
	got, _ := st.GetTask(task.ID)
	if got.Status != model.TaskStatusNeedsReview || !strings.Contains(got.Error, "FAIL: TestThing") {
		t.Fatalf("want needs_review with the check's output, got %s %q", got.Status, got.Error)
	}
	if r.ActiveSlots() != 0 {
		t.Fatalf("want the slot freed, got %d", r.ActiveSlots())
	}
	if b, _ := os.ReadFile(tmuxLog); len(b) != 0 {
		t.Fatalf("the session must stay open for a fix, tmux got %q", b)
	}

	commitFile(t, wtPath, "feature.txt", "fixed\n")
	st.CompleteTask(task.ID, "fixed it")
	if err := r.Step(context.Background()); err != nil {
		t.Fatalf("Step (fixed): %v", err)
	}
	got, _ = st.GetTask(task.ID)
	if got.Status != model.TaskStatusDone || got.Error != "" {
		t.Fatalf("want done, got %s %q", got.Status, got.Error)
	}
}

// A pass runs in the background: while it runs, Step keeps handing out merges.
func TestStepRunsTheOrchestratorInTheBackground(t *testing.T) {
	st, ts := newTestAPI(t)
	tmp := t.TempDir()
	release := filepath.Join(tmp, "release")
	fakeClauto := filepath.Join(tmp, "clauto")
	script := "#!/bin/sh\nwhile [ ! -e " + release + " ]; do sleep 0.05; done\n" +
		`echo '{"structured_output":{"summary":"ok","new_tasks":[],"edges":[]}}'` + "\n"
	os.WriteFile(fakeClauto, []byte(script), 0755)
	os.Mkdir(filepath.Join(tmp, "demo"), 0755) // the orchestrator refuses a missing app repo

	job, _ := st.QueueOrchestrate("demo", model.OrchestrateRequest{Summary: "spec approved"})
	r := &Runner{
		Client:       NewClient(ts.URL, ts.Client()),
		Orchestrator: &Orchestrator{ClautoBin: fakeClauto},
		AppsDir:      tmp,
		Machine:      "pc",
		PollTimeoutS: 1,
	}
	if err := r.Step(context.Background()); err != nil {
		t.Fatalf("Step (orchestrate): %v", err)
	}
	running, _ := st.GetOrchestrateJob(job.ID)
	if running.Status != model.OrchestrateRunning || running.ClaimedBy != "pc" {
		t.Fatalf("want the job running for pc while clauto waits, got %+v", running)
	}

	// A task finishes during the pass. Its worktree does not exist, so the merge fails fast,
	// which is enough to show the runner handled it.
	task, _ := st.CreateTask(model.CreateTaskRequest{App: "demo", Prompt: "go"})
	queued := model.TaskStatusQueued
	st.UpdateTask(task.ID, model.UpdateTaskRequest{Status: &queued})
	st.ClaimTask(task.ID, model.ClaimRequest{RunnerMachine: "pc", WorktreePath: filepath.Join(tmp, "gone"), Branch: "claudio/task-1"})
	st.CompleteTask(task.ID, "done")
	if err := r.Step(context.Background()); err != nil {
		t.Fatalf("Step (merge): %v", err)
	}
	if got, _ := st.GetTask(task.ID); got.Status != model.TaskStatusNeedsReview {
		t.Fatalf("want the merge handled during the pass, got %s", got.Status)
	}

	os.WriteFile(release, nil, 0644)
	r.WaitOrchestrator()
	if done, _ := st.GetOrchestrateJob(job.ID); done.Status != model.OrchestrateDone {
		t.Fatalf("want the job done after the pass, got %+v", done)
	}
}

func TestLaunchPromptPassesShortPromptsInlineAndLongOnesByFile(t *testing.T) {
	ctx := context.Background()
	repo := initTestRepo(t)
	wtPath, _, err := PrepareWorktree(ctx, repo, 5)
	if err != nil {
		t.Fatalf("PrepareWorktree: %v", err)
	}
	short := "do the thing"
	if got, err := launchPrompt(ctx, wtPath, 5, short); err != nil || got != short {
		t.Fatalf("short prompt: got %q err %v", got, err)
	}

	long := strings.Repeat("upstream summary line\n", 2000) // ~44 KB, past tmux's ~16 KB limit
	got, err := launchPrompt(ctx, wtPath, 5, long)
	if err != nil {
		t.Fatalf("long prompt: %v", err)
	}
	if len(got) > maxInlinePrompt || !strings.Contains(got, promptFileName) {
		t.Fatalf("long prompt was not replaced by a pointer: %d bytes: %q", len(got), got)
	}
	path := got[strings.Index(got, "/") : strings.Index(got, promptFileName)+len(promptFileName)]
	data, err := os.ReadFile(path)
	if err != nil || string(data) != long {
		t.Fatalf("prompt file %s: err=%v, same=%v", path, err, string(data) == long)
	}
	// The file lives in the worktree's git dir, so the worktree stays clean for the merge.
	if out := runGit(t, wtPath, "status", "--porcelain"); strings.TrimSpace(out) != "" {
		t.Fatalf("worktree dirty after writing the prompt file: %q", out)
	}
}

func TestModelForKind(t *testing.T) {
	defaults := TaskModels{Plan: DefaultPlanModel, Execute: DefaultExecuteModel}
	cases := []struct {
		name string
		kind string
		cfg  TaskModels
		want string
	}{
		{"plan uses opus", model.TaskKindPlan, defaults, "opus"},
		{"execute uses sonnet", model.TaskKindExecute, defaults, "sonnet"},
		{"task uses default", model.TaskKindTask, defaults, ""},
		{"deploy uses default", model.TaskKindDeploy, defaults, ""},
		{"empty kind uses default", "", defaults, ""},
		{"empty plan disables override", model.TaskKindPlan, TaskModels{Plan: "", Execute: "sonnet"}, ""},
		{"empty execute disables override", model.TaskKindExecute, TaskModels{Plan: "opus", Execute: ""}, ""},
		{"custom models", model.TaskKindPlan, TaskModels{Plan: "claude-opus-4-6", Execute: "claude-sonnet-4-6"}, "claude-opus-4-6"},
	}
	for _, c := range cases {
		if got := modelForKind(c.kind, c.cfg); got != c.want {
			t.Errorf("%s: modelForKind(%q, %+v) = %q, want %q", c.name, c.kind, c.cfg, got, c.want)
		}
	}
}

func TestLaunchClautonArgsByTaskKind(t *testing.T) {
	cases := []struct {
		name      string
		kind      string
		models    TaskModels
		wantModel string
	}{
		{"plan passes opus", model.TaskKindPlan, TaskModels{Plan: DefaultPlanModel, Execute: DefaultExecuteModel}, "opus"},
		{"execute passes sonnet", model.TaskKindExecute, TaskModels{Plan: DefaultPlanModel, Execute: DefaultExecuteModel}, "sonnet"},
		{"task omits --model", model.TaskKindTask, TaskModels{Plan: DefaultPlanModel, Execute: DefaultExecuteModel}, ""},
		{"deploy omits --model", model.TaskKindDeploy, TaskModels{Plan: DefaultPlanModel, Execute: DefaultExecuteModel}, ""},
		{"disabled plan override omits --model", model.TaskKindPlan, TaskModels{Plan: "", Execute: DefaultExecuteModel}, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			bin := t.TempDir()
			clauton := writeScript(t, filepath.Join(bin, "clauton"), `dir=$(dirname "$0")
printf '%s\0' "$@" > "$dir/args"
echo claude-task-42
`)
			r := &Runner{
				AgentCmd:   AgentCmdClauto,
				ClautonBin: clauton,
				TaskModels: c.models,
			}
			r.init()
			session, err := r.launchTask(context.Background(), t.TempDir(), "claudio/task-42", 42, c.kind, "do the thing")
			if err != nil || session != "claude-task-42" {
				t.Fatalf("launchTask = %q, %v", session, err)
			}
			got := readNUL(t, filepath.Join(bin, "args"))
			want := []string{"--unattended", "--detached", "-e", "CLAUDIO_TASK_ID=42", "--disallowedTools", "AskUserQuestion", "--settings", stopHookSettings()}
			if c.wantModel != "" {
				want = append(want, "--model", c.wantModel)
			}
			want = append(want, "--", "do the thing")
			if !slices.Equal(got, want) {
				t.Fatalf("clauton args = %q, want %q", got, want)
			}
		})
	}
}

func TestMergeTaskModels(t *testing.T) {
	base := TaskModels{Plan: "opus", PlanEffort: "medium", Execute: "sonnet", ExecuteEffort: "low"}
	got := mergeTaskModels(base, model.ModelSettings{
		PlanModel:     "claude-opus-4-6",
		ExecuteEffort: "high",
	})
	want := TaskModels{Plan: "claude-opus-4-6", PlanEffort: "medium", Execute: "sonnet", ExecuteEffort: "high"}
	if got != want {
		t.Fatalf("mergeTaskModels = %+v, want %+v", got, want)
	}
	if same := mergeTaskModels(base, model.ModelSettings{}); same != base {
		t.Fatalf("empty overrides changed base: %+v", same)
	}
}

func TestLaunchClautonUsesDBOverridesAndFallsBackOnError(t *testing.T) {
	st, ts := newTestAPI(t)
	strPtr := func(s string) *string { return &s }
	if _, err := st.SetSettings(model.UpdateModelSettingsRequest{
		PlanModel:  strPtr("claude-opus-4-6"),
		PlanEffort: strPtr("high"),
	}); err != nil {
		t.Fatal(err)
	}

	bin := t.TempDir()
	clauton := writeScript(t, filepath.Join(bin, "clauton"), `dir=$(dirname "$0")
printf '%s\0' "$@" > "$dir/args"
echo claude-task-7
`)
	r := &Runner{
		Client:     NewClient(ts.URL, ts.Client()),
		AgentCmd:   AgentCmdClauto,
		ClautonBin: clauton,
		TaskModels: TaskModels{Plan: DefaultPlanModel, Execute: DefaultExecuteModel},
	}
	r.init()

	// Plan task picks up DB plan_model and plan_effort.
	if _, err := r.launchTask(context.Background(), t.TempDir(), "claudio/task-7", 7, model.TaskKindPlan, "plan it"); err != nil {
		t.Fatalf("launchTask plan: %v", err)
	}
	got := readNUL(t, filepath.Join(bin, "args"))
	want := []string{"--unattended", "--detached", "-e", "CLAUDIO_TASK_ID=7", "--disallowedTools", "AskUserQuestion", "--settings", stopHookSettings(), "--model", "claude-opus-4-6", "--effort", "high", "--", "plan it"}
	if !slices.Equal(got, want) {
		t.Fatalf("clauton plan args = %q, want %q", got, want)
	}

	// Execute task has empty DB overrides -> falls back to runner flags (sonnet, no --effort).
	if _, err := r.launchTask(context.Background(), t.TempDir(), "claudio/task-8", 8, model.TaskKindExecute, "exec it"); err != nil {
		t.Fatalf("launchTask execute: %v", err)
	}
	got = readNUL(t, filepath.Join(bin, "args"))
	want = []string{"--unattended", "--detached", "-e", "CLAUDIO_TASK_ID=8", "--disallowedTools", "AskUserQuestion", "--settings", stopHookSettings(), "--model", "sonnet", "--", "exec it"}
	if !slices.Equal(got, want) {
		t.Fatalf("clauton execute args = %q, want %q", got, want)
	}

	// Server down -> fetch fails -> falls back to runner flags (opus, no --effort).
	ts.Close()
	if _, err := r.launchTask(context.Background(), t.TempDir(), "claudio/task-9", 9, model.TaskKindPlan, "plan offline"); err != nil {
		t.Fatalf("launchTask offline: %v", err)
	}
	got = readNUL(t, filepath.Join(bin, "args"))
	want = []string{"--unattended", "--detached", "-e", "CLAUDIO_TASK_ID=9", "--disallowedTools", "AskUserQuestion", "--settings", stopHookSettings(), "--model", "opus", "--", "plan offline"}
	if !slices.Equal(got, want) {
		t.Fatalf("clauton offline args = %q, want %q", got, want)
	}
}

func TestHandleRunFiresLaunchFailedWhenTheWorktreeFails(t *testing.T) {
	srv := newStubServer(t, nil, nil)
	r := &Runner{
		Client:  NewClient(srv.URL, srv.Client()),
		Machine: "pc",
		AppsDir: t.TempDir(), // no repo for the app, so PrepareWorktree fails
	}
	err := r.handleRun(context.Background(), model.Task{ID: 5, App: "ghost", Title: "T"}, nil, nil)
	if err == nil {
		t.Fatal("want the worktree error returned")
	}
	reqs := srv.requests()
	if len(reqs) != 1 || reqs[0].Path != "/api/tasks/5/transitions/launch_failed" {
		t.Fatalf("want exactly one launch_failed, got %+v", reqs)
	}
	if reqs[0].Body.Actor != "runner" || reqs[0].Body.Error == "" {
		t.Fatalf("want actor runner and the error text, got %+v", reqs[0].Body)
	}
}

func TestHandleRunStillReturnsTheLaunchErrorWhenTheTaskWasCancelled(t *testing.T) {
	srv := newStubServer(t, map[string]int{"/api/tasks/5/transitions/launch_failed": 409}, nil)
	r := &Runner{Client: NewClient(srv.URL, srv.Client()), Machine: "pc", AppsDir: t.TempDir()}
	if err := r.handleRun(context.Background(), model.Task{ID: 5, App: "ghost"}, nil, nil); err == nil {
		t.Fatal("the launch error must still be returned when launch_failed gets a 409")
	}
}

func TestHandleMergeFiresMergeFailedWhenTheMergeFails(t *testing.T) {
	srv := newStubServer(t, nil, nil)
	r := &Runner{
		Client:  NewClient(srv.URL, srv.Client()),
		Machine: "pc",
		AppsDir: t.TempDir(), // no repo, so the merge fails
		active:  map[int64]string{7: "claude-7"},
	}
	err := r.handleMerge(context.Background(), model.Task{ID: 7, App: "ghost", Branch: "claudio/task-7", WorktreePath: "/nope"})
	if err != nil {
		t.Fatalf("a reported merge failure is not an error: %v", err)
	}
	reqs := srv.requests()
	if len(reqs) != 1 || reqs[0].Path != "/api/tasks/7/transitions/merge_failed" {
		t.Fatalf("want exactly one merge_failed, got %+v", reqs)
	}
	if reqs[0].Body.Actor != "runner" || reqs[0].Body.Error == "" {
		t.Fatalf("want actor runner and the error text, got %+v", reqs[0].Body)
	}
	if r.ActiveSlots() != 0 {
		t.Fatalf("want the slot freed, got %d", r.ActiveSlots())
	}
}

func TestHandleMergeIgnoresAConflict(t *testing.T) {
	srv := newStubServer(t, map[string]int{"/api/tasks/7/transitions/merge_failed": 409}, nil)
	r := &Runner{
		Client:  NewClient(srv.URL, srv.Client()),
		Machine: "pc",
		AppsDir: t.TempDir(),
		active:  map[int64]string{7: "claude-7"},
	}
	if err := r.handleMerge(context.Background(), model.Task{ID: 7, App: "ghost"}); err != nil {
		t.Fatalf("a 409 means the user already moved the task; want nil, got %v", err)
	}
	if r.ActiveSlots() != 0 {
		t.Fatalf("want the slot freed, got %d", r.ActiveSlots())
	}
}

func TestReconcileFiresSessionLostForAMissingSession(t *testing.T) {
	task := model.Task{ID: 8, Title: "orphan", TmuxSession: "claude-orphan", Status: "running"}
	srv := newStubServer(t, nil, []model.Task{task})
	fakeTmux := filepath.Join(t.TempDir(), "tmux")
	if err := os.WriteFile(fakeTmux, []byte("#!/bin/sh\nexit 1\n"), 0755); err != nil {
		t.Fatal(err)
	}
	r := &Runner{Client: NewClient(srv.URL, srv.Client()), Machine: "pc", TmuxBin: fakeTmux}
	if err := r.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	var got *fired
	for _, q := range srv.requests() {
		if q.Path == "/api/tasks/8/transitions/session_lost" {
			q := q
			got = &q
		}
	}
	if got == nil || got.Body.Actor != "runner" || !strings.Contains(got.Body.Error, "not found on runner startup") {
		t.Fatalf("want session_lost by the runner with the startup reason, got %+v", srv.requests())
	}
}
