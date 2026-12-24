package runner

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"claudio/internal/apppicker"
	"claudio/internal/model"
)

// fakeGh writes a gh stand-in that logs its arguments to log. `auth status` fails (printing
// a token, which must never reach an error) unless authed; `repo view` finds a repo only when
// exists (printing its URL without .git, as gh does); `repo create ... --push` adds a local bare repo as origin and pushes to it.
func fakeGh(t *testing.T, authed, exists bool) (bin, logPath, bare string) {
	t.Helper()
	dir := t.TempDir()
	bin = filepath.Join(dir, "gh")
	logPath = filepath.Join(dir, "gh.log")
	bare = filepath.Join(dir, "remote.git")
	runGit(t, dir, "init", "--bare", "-b", "main", bare)
	authExit, viewExit := "1", "1"
	if authed {
		authExit = "0"
	}
	if exists {
		viewExit = "0"
	}
	script := `#!/bin/sh
echo "$*" >> ` + logPath + `
case "$1 $2" in
"auth status") echo "token: gho_SECRETSECRETSECRET1234" >&2; exit ` + authExit + ` ;;
"repo view") [ ` + viewExit + ` = 0 ] && echo "` + strings.TrimSuffix(bare, ".git") + `" && exit 0; echo "not found" >&2; exit 1 ;;
"repo create") git remote add origin ` + bare + ` && git push -q -u origin main ;;
esac
`
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin, logPath, bare
}

func gitIdentity(t *testing.T) {
	t.Setenv("GIT_AUTHOR_NAME", "Test")
	t.Setenv("GIT_AUTHOR_EMAIL", "test@example.com")
	t.Setenv("GIT_COMMITTER_NAME", "Test")
	t.Setenv("GIT_COMMITTER_EMAIL", "test@example.com")
}

func readLog(t *testing.T, path string) string {
	t.Helper()
	b, _ := os.ReadFile(path)
	return string(b)
}

func TestHandleRunCreatesTheNewAppAndRunsTheTaskInIt(t *testing.T) {
	gitIdentity(t)
	st, ts := newTestAPI(t)
	appsDir := t.TempDir()
	gh, ghLog, bare := fakeGh(t, true, false)
	binDir := t.TempDir()
	fakeClauton := filepath.Join(binDir, "clauton")
	os.WriteFile(fakeClauton, []byte("#!/bin/sh\necho claude-new-app-1\n"), 0o755)

	task, err := st.CreateTask(model.CreateTaskRequest{App: apppicker.NewAppName, Title: "Recipes", Prompt: "Create an app called Meal Planner"})
	if err != nil {
		t.Fatal(err)
	}
	st.ApplySuggestions(apppicker.NewAppName, model.SuggestionsRequest{})
	q := model.TaskStatusQueued
	st.UpdateTask(task.ID, model.UpdateTaskRequest{Status: &q})
	task, _ = st.GetTask(task.ID)

	r := &Runner{Client: NewClient(ts.URL, ts.Client()), AppsDir: appsDir, Machine: "pc", ClautonBin: fakeClauton, GhBin: gh, AgentCmd: AgentCmdClauto}
	r.init()
	if err := r.handleRun(context.Background(), task, nil, nil); err != nil {
		t.Fatalf("handleRun: %v", err)
	}
	repo := filepath.Join(appsDir, "meal-planner")
	if got := strings.TrimSpace(runGit(t, repo, "rev-parse", "--abbrev-ref", "HEAD")); got != "main" {
		t.Fatalf("new repo is on %q, want main", got)
	}
	if got := runGit(t, repo, "show", "main:README.md"); !strings.HasPrefix(got, "# meal-planner") {
		t.Fatalf("README = %q", got)
	}
	if got := strings.TrimSpace(runGit(t, repo, "remote", "get-url", "origin")); got != bare {
		t.Fatalf("origin = %q, want %q", got, bare)
	}
	if !strings.Contains(runGit(t, bare, "log", "--oneline", "main"), "Initial commit") {
		t.Fatal("the initial commit was not pushed")
	}
	if log := readLog(t, ghLog); !strings.Contains(log, "repo create meal-planner --private --source "+repo+" --remote origin --push") {
		t.Fatalf("gh calls:\n%s", log)
	}
	got, _ := st.GetTask(task.ID)
	if got.App != "meal-planner" || got.Status != model.TaskStatusRunning || !strings.HasPrefix(got.WorktreePath, repo+string(filepath.Separator)) {
		t.Fatalf("task after launch = %+v", got)
	}
}

func TestCreateNewAppRepoIsIdempotent(t *testing.T) {
	gitIdentity(t)
	appsDir := t.TempDir()
	gh, ghLog, _ := fakeGh(t, true, false)
	r := &Runner{AppsDir: appsDir, GhBin: gh}
	// A folder that already exists, with a file but no git, is reused.
	repo := filepath.Join(appsDir, "plant-log")
	os.MkdirAll(repo, 0o755)
	os.WriteFile(filepath.Join(repo, "notes.txt"), []byte("keep me\n"), 0o644)
	for i := range 2 {
		if err := r.createNewAppRepo(context.Background(), "plant-log", "Plants"); err != nil {
			t.Fatalf("run %d: %v", i+1, err)
		}
	}
	if n := len(strings.Split(runGit(t, repo, "log", "--oneline"), "\n")); n != 1 {
		t.Fatalf("want one commit, got %d", n)
	}
	if b, _ := os.ReadFile(filepath.Join(repo, "notes.txt")); string(b) != "keep me\n" {
		t.Fatal("existing file was touched")
	}
	if n := strings.Count(readLog(t, ghLog), "repo create"); n != 1 {
		t.Fatalf("gh repo create ran %d times, want 1", n)
	}
}

func TestCreateNewAppRepoReusesAnExistingGitHubRepo(t *testing.T) {
	gitIdentity(t)
	gh, ghLog, bare := fakeGh(t, true, true)
	r := &Runner{AppsDir: t.TempDir(), GhBin: gh}
	if err := r.createNewAppRepo(context.Background(), "recipes", ""); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(readLog(t, ghLog), "repo create") {
		t.Fatal("an existing GitHub repo must not be created again")
	}
	if got := strings.TrimSpace(runGit(t, filepath.Join(r.AppsDir, "recipes"), "remote", "get-url", "origin")); got != bare {
		t.Fatalf("origin = %q", got)
	}
}

func TestNewAppLaunchFailsWithoutGh(t *testing.T) {
	gitIdentity(t)
	unauthed, _, _ := fakeGh(t, false, false)
	cases := map[string]string{
		filepath.Join(t.TempDir(), "missing-gh"): "not installed",
		unauthed:                                 "not logged in",
	}
	for gh, want := range cases {
		st, ts := newTestAPI(t)
		task, _ := st.CreateTask(model.CreateTaskRequest{App: "new-app", Prompt: "a new app called recipes"})
		st.ApplySuggestions(apppicker.NewAppName, model.SuggestionsRequest{})
		q := model.TaskStatusQueued
		st.UpdateTask(task.ID, model.UpdateTaskRequest{Status: &q})
		task, _ = st.GetTask(task.ID)
		r := &Runner{Client: NewClient(ts.URL, ts.Client()), AppsDir: t.TempDir(), Machine: "pc", GhBin: gh}
		err := r.handleRun(context.Background(), task, nil, nil)
		if err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "gho_") {
			t.Fatalf("%s: err = %v", want, err)
		}
		got, _ := st.GetTask(task.ID)
		if got.Status != model.TaskStatusNeedsReview || got.App != apppicker.NewAppName || !strings.Contains(got.Error, want) {
			t.Fatalf("%s: task = %+v", want, got)
		}
	}
}

func TestNewAppLaunchFailsWithoutAName(t *testing.T) {
	srv := newStubServer(t, nil, nil)
	r := &Runner{Client: NewClient(srv.URL, srv.Client()), Machine: "pc", AppsDir: t.TempDir()}
	err := r.handleRun(context.Background(), model.Task{ID: 5, App: apppicker.NewAppName, Title: "A new app", Prompt: "a new app"}, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "App name:") {
		t.Fatalf("err = %v", err)
	}
	if entries, _ := os.ReadDir(r.AppsDir); len(entries) != 0 {
		t.Fatalf("nothing should be created, got %v", entries)
	}
}

func TestRedactTokens(t *testing.T) {
	in := "auth https://user:ghp_abcdefghijklmnop@github.com/x token gho_ABCDEFGHIJKLMNOP github_pat_11AAAAAAAAAA_bbbb"
	got := redactTokens(in)
	for _, secret := range []string{"ghp_", "gho_", "github_pat_", "user:"} {
		if strings.Contains(got, secret) {
			t.Fatalf("redactTokens left %q in %q", secret, got)
		}
	}
}

func TestOrchestrateNewAppRunsWithoutAFolder(t *testing.T) {
	st, ts := newTestAPI(t)
	tmp := t.TempDir()
	fakeClauto := filepath.Join(tmp, "clauto")
	os.WriteFile(fakeClauto, []byte("#!/bin/sh\n"+`echo '{"structured_output":{"summary":"ok","new_tasks":[],"edges":[]}}'`+"\n"), 0o755)
	job, err := st.QueueOrchestrate(apppicker.NewAppName, model.OrchestrateRequest{Summary: "new app"})
	if err != nil {
		t.Fatal(err)
	}
	r := &Runner{Client: NewClient(ts.URL, ts.Client()), Orchestrator: &Orchestrator{ClautoBin: fakeClauto}, AppsDir: tmp, Machine: "pc", PollTimeoutS: 1}
	if err := r.Step(context.Background()); err != nil {
		t.Fatalf("Step: %v", err)
	}
	r.WaitOrchestrator()
	if done, _ := st.GetOrchestrateJob(job.ID); done.Status != model.OrchestrateDone {
		t.Fatalf("want the New App pass done with no folder in AppsDir, got %+v", done)
	}
}
