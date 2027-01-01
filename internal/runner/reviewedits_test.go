package runner

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"claudio/internal/model"
	"claudio/internal/reviewfile"
	"claudio/internal/store"
)

const (
	planPath   = "docs/superpowers/plans/a-1.md"
	planText   = "# Plan\n\nIt retries twice.\n\n## More\n\nThe end.\n"
	planEdited = "# Plan\n\nIt retries three times.\n\n## More\n\nThe end.\n"
)

func planReview() model.Review {
	return model.Review{ID: 12, App: "demo", Path: planPath, Content: planText, Annotations: []model.ReviewAnnotation{
		{Kind: model.AnnotationKindEdit, StartBlock: "b1", EndBlock: "b1", LineStart: 3, LineEnd: 3,
			Quote: "It retries twice.", Body: "It retries three times."},
	}}
}

func writeFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// planRepo is a repo on main with the plan committed.
func planRepo(t *testing.T) (repo, file string) {
	t.Helper()
	repo = initTestRepo(t)
	file = filepath.Join(repo, planPath)
	writeFile(t, file, planText)
	runGit(t, repo, "add", ".")
	runGit(t, repo, "commit", "-m", "plan")
	return repo, file
}

func commits(t *testing.T, repo string) string { return runGit(t, repo, "rev-list", "--count", "HEAD") }

func TestCommitReviewEditsCommitsOnlyTheFile(t *testing.T) {
	repo, file := planRepo(t)
	writeFile(t, filepath.Join(repo, "README.md"), "changed\n") // uncommitted
	writeFile(t, filepath.Join(repo, "staged.txt"), "new\n")
	runGit(t, repo, "add", "staged.txt")
	before := runGit(t, repo, "status", "--porcelain")
	ctx := context.Background()
	for range 2 { // the second time there is nothing to do
		if err := CommitReviewEdits(ctx, repo, planPath, planReview()); err != nil {
			t.Fatal(err)
		}
		if got := readFile(t, file); got != planEdited {
			t.Fatalf("file = %q", got)
		}
		if n := commits(t, repo); n != "3" {
			t.Fatalf("%s commits, want 3", n)
		}
	}
	if got := runGit(t, repo, "show", "--name-only", "--format=%s", "HEAD"); got != "Apply the user's edits from review #12\n\n"+planPath {
		t.Errorf("commit = %q", got)
	}
	if after := runGit(t, repo, "status", "--porcelain"); after != before {
		t.Errorf("other files: %q, were %q", after, before)
	}
}

func TestCommitReviewEditsKeepsNewerChanges(t *testing.T) {
	repo, file := planRepo(t)
	writeFile(t, file, strings.Replace(planText, "The end.", "Fin.", 1))
	runGit(t, repo, "commit", "-am", "newer")
	if err := CommitReviewEdits(context.Background(), repo, file, planReview()); err != nil { // absolute path
		t.Fatal(err)
	}
	if got := readFile(t, file); got != strings.Replace(planEdited, "The end.", "Fin.", 1) {
		t.Fatalf("file = %q", got)
	}
}

// A runner that stopped between writing and committing left the edits uncommitted.
func TestCommitReviewEditsFinishesAnInterruptedTry(t *testing.T) {
	repo, file := planRepo(t)
	writeFile(t, file, planEdited)
	if err := CommitReviewEdits(context.Background(), repo, planPath, planReview()); err != nil {
		t.Fatal(err)
	}
	if got := runGit(t, repo, "status", "--porcelain"); got != "" || commits(t, repo) != "3" {
		t.Fatalf("status %q, %s commits", got, commits(t, repo))
	}
}

func TestCommitReviewEditsRefuses(t *testing.T) {
	for name, c := range map[string]struct {
		path string
		set  func(t *testing.T, repo, file string)
		want string
	}{
		"detached HEAD":  {planPath, func(t *testing.T, repo, _ string) { runGit(t, repo, "checkout", "-q", "--detach") }, "detached HEAD"},
		"another branch": {planPath, func(t *testing.T, repo, _ string) { runGit(t, repo, "checkout", "-q", "-b", "topic") }, "is on topic, not on main"},
		"missing file":   {"docs/other.md", func(*testing.T, string, string) {}, "not on main yet"},
		"untracked file": {"docs/new.md", func(t *testing.T, repo, _ string) { writeFile(t, filepath.Join(repo, "docs/new.md"), planText) }, "not on main yet"},
		"uncommitted changes": {planPath, func(t *testing.T, _, file string) {
			writeFile(t, file, planText+"\nMine.\n")
		}, "uncommitted changes"},
		"staged changes": {planPath, func(t *testing.T, repo, file string) {
			writeFile(t, file, planText+"\nMine.\n")
			runGit(t, repo, "add", ".")
			writeFile(t, file, planText)
		}, "uncommitted changes"},
		"conflict": {planPath, func(t *testing.T, repo, file string) {
			writeFile(t, file, strings.Replace(planText, "It retries twice.", "It never retries.", 1))
			runGit(t, repo, "commit", "-am", "newer")
		}, `"It retries three times."`},
		"failing commit": {planPath, func(t *testing.T, repo, _ string) {
			setHook(t, repo, "pre-commit", "echo no commits today >&2\nexit 1")
		}, "no commits today"},
		// git commit would end the revert, and the user could no longer abort it.
		"revert in progress": {planPath, func(t *testing.T, repo, _ string) {
			writeFile(t, filepath.Join(repo, "README.md"), "changed\n")
			runGit(t, repo, "commit", "-am", "readme")
			runGit(t, repo, "revert", "--no-commit", "HEAD")
		}, "REVERT_HEAD"},
		"merge in progress": {planPath, func(t *testing.T, repo, _ string) {
			runGit(t, repo, "checkout", "-q", "-b", "topic")
			writeFile(t, filepath.Join(repo, "topic.txt"), "t\n")
			runGit(t, repo, "add", ".")
			runGit(t, repo, "commit", "-m", "topic")
			runGit(t, repo, "checkout", "-q", "main")
			runGit(t, repo, "merge", "--no-ff", "--no-commit", "topic")
		}, "MERGE_HEAD"},
		"rebase in progress": {planPath, func(t *testing.T, repo, _ string) {
			if err := os.Mkdir(filepath.Join(repo, ".git", "rebase-merge"), 0o755); err != nil {
				t.Fatal(err)
			}
		}, "rebase-merge"},
		"unreadable committed file": {planPath, func(t *testing.T, repo, _ string) {
			writeFile(t, filepath.Join(repo, ".git", "info", "attributes"), "*.md filter=broken\n")
			runGit(t, repo, "config", "filter.broken.smudge", "false")
			runGit(t, repo, "config", "filter.broken.clean", "cat")
			runGit(t, repo, "config", "filter.broken.required", "true")
		}, "cat-file"},
	} {
		t.Run(name, func(t *testing.T) {
			repo, file := planRepo(t)
			c.set(t, repo, file)
			text, status, n := readFile(t, file), runGit(t, repo, "status", "--porcelain"), commits(t, repo)
			err := CommitReviewEdits(context.Background(), repo, c.path, planReview())
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err = %v, want %q", err, c.want)
			}
			if readFile(t, file) != text || runGit(t, repo, "status", "--porcelain") != status || commits(t, repo) != n {
				t.Error("the checkout changed")
			}
		})
	}
}

func TestCommitReviewEditsOutsideTheApp(t *testing.T) {
	repo, _ := planRepo(t)
	_, other := planRepo(t)
	if err := CommitReviewEdits(context.Background(), repo, other, planReview()); err == nil || !strings.Contains(err.Error(), "outside this checkout") {
		t.Fatalf("err = %v", err)
	}
	if readFile(t, other) != planText {
		t.Error("the other repo changed")
	}
}

// putEdit saves an edit of block b1 through the API, as the page does.
func putEdit(t *testing.T, base string, reviewID int64, html string) {
	t.Helper()
	body := `{"cell":null,"html":` + strconv.Quote(html) + `,"expected_updated_at":null,"source":"ios"}`
	req, err := http.NewRequest("PUT", base+"/api/reviews/"+strconv.FormatInt(reviewID, 10)+"/edits/b1", bytes.NewReader([]byte(body)))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("PUT edit: %d", resp.StatusCode)
	}
}

// editsRunner is a server, a runner whose fake clauto keeps its prompt in the file prompt and
// creates nothing, and the app demo with the plan on main.
func editsRunner(t *testing.T) (st *store.Store, ts *httptest.Server, r *Runner, file, prompt string) {
	t.Helper()
	st, ts = newTestAPI(t)
	repo, _ := planRepo(t)
	apps := t.TempDir()
	if err := os.Rename(repo, filepath.Join(apps, "demo")); err != nil {
		t.Fatal(err)
	}
	prompt = filepath.Join(apps, "prompt")
	fake := filepath.Join(apps, "clauto")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\ncat > "+prompt+"\necho '{\"structured_output\":{\"summary\":\"ok\","+nothing+"}}'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	r = &Runner{Client: NewClient(ts.URL, ts.Client()), Orchestrator: &Orchestrator{ClautoBin: fake}, AppsDir: apps, Machine: "pc", PollTimeoutS: 1}
	return st, ts, r, filepath.Join(apps, "demo", planPath), prompt
}

func approveEdited(t *testing.T, st *store.Store, base, path string) model.Review {
	t.Helper()
	rv, _, err := st.CreateReview(model.CreateReviewRequest{App: "demo", Path: path, Title: "Plan", Summary: "s", Content: planText})
	if err != nil {
		t.Fatal(err)
	}
	putEdit(t, base, rv.ID, "<p>It retries three times.</p>")
	if _, err := st.DecideReview(rv.ID, model.ReviewDecision{Decision: model.ReviewDecisionApproved, Source: model.ReviewSourceIOS}, nil); err != nil {
		t.Fatal(err)
	}
	return rv
}

func TestStepWritesTheEditsBeforeThePass(t *testing.T) {
	st, ts, r, file, prompt := editsRunner(t)
	rv := approveEdited(t, st, ts.URL, planPath)
	if err := r.Step(context.Background()); err != nil {
		t.Fatal(err)
	}
	r.WaitOrchestrator()
	if got := readFile(t, file); got != planEdited {
		t.Fatalf("file = %q", got)
	}
	if got := readFile(t, prompt); !strings.Contains(got, planEdited) || strings.Contains(got, planText) {
		t.Error("the pass did not read the edited plan")
	}
	if job, err := st.OrchestrateJobForReview(rv.ID); err != nil || job.Status != model.OrchestrateDone {
		t.Fatalf("job: %+v, %v", job, err)
	}
}

func TestStepFailsThePassWhenTheEditsCannotBeWritten(t *testing.T) {
	st, ts, r, file, prompt := editsRunner(t)
	rv := approveEdited(t, st, ts.URL, planPath)
	writeFile(t, file, planText+"\nMine.\n")
	if err := r.Step(context.Background()); err != nil {
		t.Fatal(err)
	}
	r.WaitOrchestrator()
	job, err := st.OrchestrateJobForReview(rv.ID)
	if err != nil || job.Status != model.OrchestrateFailed || !strings.Contains(job.Error, "uncommitted changes") {
		t.Fatalf("job: %+v, %v", job, err)
	}
	if fileExists(prompt) {
		t.Fatal("the pass ran with the old text")
	}
	// The user discards the change and retries.
	writeFile(t, file, planText)
	if _, err := st.RetryOrchestrateJob(job.ID); err != nil {
		t.Fatal(err)
	}
	if err := r.Step(context.Background()); err != nil {
		t.Fatal(err)
	}
	r.WaitOrchestrator()
	if readFile(t, file) != planEdited || !fileExists(prompt) {
		t.Fatal("the retry did not write the edits and run the pass")
	}
}

func TestStepOnlyWritesTheFileOfAPlanWithTasks(t *testing.T) {
	st, ts, r, file, prompt := editsRunner(t)
	if _, err := st.CreateTask(model.CreateTaskRequest{App: "demo", Kind: model.TaskKindExecute, PlanPath: planPath, Title: "Execute", Prompt: "go"}); err != nil {
		t.Fatal(err)
	}
	rv := approveEdited(t, st, ts.URL, planPath)
	// Creating the task queued a pass that places it; end that one so the edits come next.
	jobs, err := st.ListOrchestrateJobs()
	if err != nil {
		t.Fatal(err)
	}
	for _, j := range jobs {
		if j.ReviewID == nil {
			if _, err := st.FinishOrchestrateJob(j.ID, ""); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := r.Step(context.Background()); err != nil {
		t.Fatal(err)
	}
	r.WaitOrchestrator()
	if got := readFile(t, file); got != planEdited {
		t.Fatalf("plan = %q", got)
	}
	if fileExists(prompt) {
		t.Error("an agent ran")
	}
	if job, err := st.OrchestrateJobForReview(rv.ID); err != nil || job.Status != model.OrchestrateDone {
		t.Fatalf("job: %+v, %v", job, err)
	}
}

// Without a file there is nothing to write: the pass reads the edited text from the review.
func TestPassOfAReviewWithoutAFileReadsTheEditedText(t *testing.T) {
	st, ts, r, _, prompt := editsRunner(t)
	rv := approveEdited(t, st, ts.URL, "")
	if err := r.Step(context.Background()); err != nil {
		t.Fatal(err)
	}
	r.WaitOrchestrator()
	if job, err := st.OrchestrateJobForReview(rv.ID); err != nil || job.Status != model.OrchestrateDone {
		t.Fatalf("job: %+v, %v", job, err)
	}
	if got := readFile(t, prompt); !strings.Contains(got, "\n"+planEdited) {
		t.Error("the pass did not read the edited text")
	}
}

func TestCommitReviewEditsNeverLeavesTheCheckout(t *testing.T) {
	for name, set := range map[string]func(t *testing.T, repo, file, other string) string{
		"dot dot": func(t *testing.T, repo, _, other string) string {
			rel, err := filepath.Rel(repo, other)
			if err != nil {
				t.Fatal(err)
			}
			return rel
		},
		"symlinked file": func(t *testing.T, repo, file, other string) string {
			if err := os.Remove(file); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(other, file); err != nil {
				t.Fatal(err)
			}
			return planPath
		},
		"symlinked folder": func(t *testing.T, repo, _, other string) string {
			if err := os.Symlink(filepath.Dir(other), filepath.Join(repo, "linked")); err != nil {
				t.Fatal(err)
			}
			return "linked/a-1.md"
		},
	} {
		t.Run(name, func(t *testing.T) {
			repo, file := planRepo(t)
			otherRepo, other := planRepo(t)
			path := set(t, repo, file, other)
			err := CommitReviewEdits(context.Background(), repo, path, planReview())
			if err == nil || !strings.Contains(err.Error(), "outside this checkout") {
				t.Fatalf("err = %v", err)
			}
			if readFile(t, other) != planText || commits(t, otherRepo) != "2" {
				t.Error("the other repo changed")
			}
		})
	}
}

// An app folder that is not a repo of its own must not be committed to the repo around it.
func TestCommitReviewEditsNotInARepoAroundTheApp(t *testing.T) {
	repo, _ := planRepo(t)
	app := filepath.Join(repo, "docs") // as if this folder were the app's
	err := CommitReviewEdits(context.Background(), app, "superpowers/plans/a-1.md", planReview())
	if err == nil || !strings.Contains(err.Error(), "not a git checkout") {
		t.Fatalf("err = %v", err)
	}
	if commits(t, repo) != "2" || runGit(t, repo, "status", "--porcelain") != "" {
		t.Error("the repo around the app changed")
	}
}

func TestCommitReviewEditsKeepsTheMode(t *testing.T) {
	repo, file := planRepo(t)
	if err := os.Chmod(file, 0o755); err != nil {
		t.Fatal(err)
	}
	runGit(t, repo, "commit", "-am", "mode")
	if err := CommitReviewEdits(context.Background(), repo, planPath, planReview()); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(file)
	if err != nil || info.Mode().Perm() != 0o755 || runGit(t, repo, "status", "--porcelain") != "" {
		t.Fatalf("mode %v, %v", info.Mode(), err)
	}
}

func TestCommitReviewEditsRefusesAMergeThatIsNotStable(t *testing.T) {
	repo, file := planRepo(t)
	writeFile(t, file, "167\n\n170\n\n169\n")
	runGit(t, repo, "commit", "-am", "newer")
	rv := model.Review{ID: 12, Content: "167\n\n168\n\n169\n", Annotations: []model.ReviewAnnotation{
		{Kind: model.AnnotationKindEdit, LineStart: 3, LineEnd: 3, Quote: "168", Body: "168\n\n171"},
	}}
	err := CommitReviewEdits(context.Background(), repo, planPath, rv)
	var conflict *reviewfile.EditConflict
	if !errors.As(err, &conflict) || readFile(t, file) != "167\n\n170\n\n169\n" || commits(t, repo) != "3" {
		t.Fatalf("err = %v", err)
	}
}

// The whole document deleted: a second try finds an empty file and has nothing to do.
func TestCommitReviewEditsThatDeleteEverything(t *testing.T) {
	rv := model.Review{ID: 12, Content: planText, Annotations: []model.ReviewAnnotation{
		{Kind: model.AnnotationKindEdit, LineStart: 1, LineEnd: 7, Quote: strings.TrimSuffix(planText, "\n")},
	}}
	want, err := reviewfile.EditedText(rv)
	if err != nil || strings.TrimSpace(want) != "" {
		t.Fatalf("edited = %q, %v", want, err)
	}
	for _, interrupted := range []bool{false, true} {
		repo, file := planRepo(t)
		if interrupted {
			writeFile(t, file, want)
		}
		for range 2 {
			if err := CommitReviewEdits(context.Background(), repo, planPath, rv); err != nil {
				t.Fatal(err)
			}
			if readFile(t, file) != want || commits(t, repo) != "3" || runGit(t, repo, "status", "--porcelain") != "" {
				t.Fatalf("file %q, %s commits", readFile(t, file), commits(t, repo))
			}
		}
	}
}

// Published from a subfolder, the path starts there: that file is written and read, not the one
// with the same path at the root.
func TestStepWritesAndReadsTheDocumentOfASubfolder(t *testing.T) {
	st, ts, r, atRoot, prompt := editsRunner(t)
	app := filepath.Join(r.AppsDir, "demo")
	file := filepath.Join(app, "bot", planPath)
	writeFile(t, file, planText)
	runGit(t, app, "add", ".")
	runGit(t, app, "commit", "-m", "bot plan")
	rv, _, err := st.CreateReview(model.CreateReviewRequest{App: "demo", Path: planPath, Cwd: "/home/u/c/demo/bot",
		Title: "Plan", Summary: "s", Content: planText})
	if err != nil {
		t.Fatal(err)
	}
	putEdit(t, ts.URL, rv.ID, "<p>It retries three times.</p>")
	if _, err := st.DecideReview(rv.ID, model.ReviewDecision{Decision: model.ReviewDecisionApproved, Source: model.ReviewSourceIOS}, nil); err != nil {
		t.Fatal(err)
	}
	if err := r.Step(context.Background()); err != nil {
		t.Fatal(err)
	}
	r.WaitOrchestrator()
	if readFile(t, file) != planEdited || readFile(t, atRoot) != planText {
		t.Fatalf("bot %q, root %q", readFile(t, file), readFile(t, atRoot))
	}
	if got := readFile(t, prompt); !strings.Contains(got, "## Approved Plan (bot/"+planPath+")\n"+planEdited) {
		t.Errorf("the pass did not read the written file:\n%s", got[strings.Index(got, "## Job"):])
	}
}

func setHook(t *testing.T, repo, name, script string) {
	t.Helper()
	runGit(t, repo, "config", "core.hooksPath", filepath.Join(repo, ".git", "hooks")) // over a global setting
	hook := filepath.Join(repo, ".git", "hooks", name)
	writeFile(t, hook, "#!/bin/sh\n"+script+"\n")
	if err := os.Chmod(hook, 0o755); err != nil {
		t.Fatal(err)
	}
}

func shortGitLimits(t *testing.T, commit, wait time.Duration) {
	t.Helper()
	c, w := commitTimeout, gitWaitDelay
	commitTimeout, gitWaitDelay = commit, wait
	t.Cleanup(func() { commitTimeout, gitWaitDelay = c, w })
}

func TestCommitReviewEditsWithSlowOrLeakyHooks(t *testing.T) {
	for name, c := range map[string]struct {
		hook, script string
		timeout      time.Duration
		landed       bool
	}{
		"pre-commit over the time limit":  {"pre-commit", "sleep 20", time.Second, false},
		"post-commit over the time limit": {"post-commit", "sleep 20", time.Second, true},
		"hook leaves a process behind":    {"post-commit", "sleep 20 &", time.Minute, true},
	} {
		t.Run(name, func(t *testing.T) {
			repo, file := planRepo(t)
			setHook(t, repo, c.hook, c.script)
			shortGitLimits(t, c.timeout, 500*time.Millisecond)
			start := time.Now()
			err := CommitReviewEdits(context.Background(), repo, planPath, planReview())
			if d := time.Since(start); d > 10*time.Second {
				t.Errorf("took %s", d)
			}
			if fileExists(filepath.Join(repo, ".git", "index.lock")) {
				t.Error("index.lock left behind")
			}
			want, n := planText, "2"
			if c.landed {
				want, n = planEdited, "3"
			}
			if (err == nil) != c.landed {
				t.Errorf("err = %v", err)
			}
			if readFile(t, file) != want || commits(t, repo) != n || runGit(t, repo, "status", "--porcelain") != "" {
				t.Errorf("file %q, %s commits, status %q", readFile(t, file), commits(t, repo), runGit(t, repo, "status", "--porcelain"))
			}
		})
	}
}

// Once the file is written, the commit is not cut off with the caller.
func TestCommitReviewEditsCommitOutlivesTheCaller(t *testing.T) {
	repo, _ := planRepo(t)
	setHook(t, repo, "pre-commit", "sleep 3")
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := CommitReviewEdits(ctx, repo, planPath, planReview()); err != nil {
		t.Fatal(err)
	}
	if commits(t, repo) != "3" {
		t.Fatal("not committed")
	}
}

// A failed commit must not undo what somebody wrote to the file meanwhile.
func TestCommitReviewEditsKeepsAChangeMadeDuringAFailedCommit(t *testing.T) {
	repo, file := planRepo(t)
	setHook(t, repo, "pre-commit", "echo mine > "+planPath+"\nexit 1")
	if err := CommitReviewEdits(context.Background(), repo, planPath, planReview()); err == nil {
		t.Fatal("no error")
	}
	if got := readFile(t, file); got != "mine\n" {
		t.Fatalf("file = %q", got)
	}
}

// A document that is neither a spec nor a plan needs no file: when none can ever reach main, the
// pass runs with the edited text from the review.
func TestPassOfADocumentThatCanNeverReachMain(t *testing.T) {
	for name, set := range map[string]func(t *testing.T, file string) string{
		"no such file": func(*testing.T, string) string { return "docs/scratch.md" },
		"never committed": func(t *testing.T, file string) string {
			writeFile(t, filepath.Join(filepath.Dir(file), "scratch.md"), planText)
			return "docs/superpowers/plans/../scratch.md"
		},
		"outside the app": func(t *testing.T, _ string) string {
			p := filepath.Join(t.TempDir(), "scratch.md")
			writeFile(t, p, planText)
			return p
		},
		"relative, outside the app": func(*testing.T, string) string { return "../scratch.md" },
	} {
		t.Run(name, func(t *testing.T) {
			st, ts, r, file, prompt := editsRunner(t)
			path := set(t, file)
			rv := approveEdited(t, st, ts.URL, path)
			job, err := st.OrchestrateJobForReview(rv.ID)
			if err != nil || job.DocumentKind != model.DocumentKindOther {
				t.Fatalf("job: %+v, %v", job, err)
			}
			if err := r.Step(context.Background()); err != nil {
				t.Fatal(err)
			}
			r.WaitOrchestrator()
			if job, err = st.OrchestrateJobForReview(rv.ID); err != nil || job.Status != model.OrchestrateDone {
				t.Fatalf("job: %+v, %v", job, err)
			}
			if got := readFile(t, prompt); !strings.Contains(got, "\n"+planEdited) {
				t.Error("the pass did not read the edited text")
			}
		})
	}
}

func TestPassOfADocumentOnAnotherBranchFails(t *testing.T) {
	st, ts, r, file, prompt := editsRunner(t)
	repo := strings.TrimSuffix(file, "/"+planPath)
	runGit(t, repo, "checkout", "-q", "-b", "topic")
	writeFile(t, filepath.Join(repo, "notes/new.md"), planText)
	runGit(t, repo, "add", ".")
	runGit(t, repo, "commit", "-qm", "notes")
	runGit(t, repo, "checkout", "-q", "main")
	rv := approveEdited(t, st, ts.URL, "notes/new.md")
	if err := r.Step(context.Background()); err != nil {
		t.Fatal(err)
	}
	r.WaitOrchestrator()
	job, err := st.OrchestrateJobForReview(rv.ID)
	if err != nil || job.Status != model.OrchestrateFailed || !strings.Contains(job.Error, "not on main yet") {
		t.Fatalf("job: %+v, %v", job, err)
	}
	if fileExists(prompt) {
		t.Fatal("the pass ran")
	}
}
