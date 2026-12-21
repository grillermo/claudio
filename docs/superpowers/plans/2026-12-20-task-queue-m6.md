# Dark Factory Task Queue — M6 (`claudio-runner`, Dependency Orchestrator & Superpowers Skill Integration) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use subagent-driven-development (recommended) or executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Build `claudio-runner` (slot-limited task execution daemon, headless `clauto -p` dependency orchestrator, git worktree + Rails/SQLite setup, `clauton --detached` launch, startup tmux reconciliation, and auto-merge into `main`) and wire `writing-plans` and `brainstorming` skills in `~/c/agents-configs` to invoke `orchestrate_project`.

**Architecture:**
- **`claudio-server` (`internal/store`, `internal/api`)**: Add `GET /api/tasks?status=&runner_machine=` so `claudio-runner` can list its `running` tasks on startup to reconcile orphaned tmux sessions and compute active slots accurately.
- **`internal/runner` + `cmd/claudio-runner`**: Split cleanly by responsibility into `client.go` (HTTP client for `claudio-server`), `git.go` (worktree creation, Rails+SQLite WAL-checkpointed copy, dirty-check + auto-merge + conflict abort), `orchestrator.go` (embedded validated prompt + JSON schema, `cswap` stdout banner stripping, Claude CLI envelope unwrapping, `clauto -p` runner), and `runner.go` (slot cap `-slots N`, startup tmux reconciliation, upstream context prompt composition, `clauton --detached` launch, main work loop). Built atomically by `./activate`.
- **`~/c/agents-configs`**: Update `skills/writing-plans/SKILL.md` and `skills/brainstorming/SKILL.md` so finished plans/specs call `orchestrate_project({ project, document_path })` instead of manually slicing tasks.

**Tech Stack:** Go 1.27 (`net/http`, `os/exec`, `encoding/json`), `git`, `tmux`, `clauto` / `clauton` (patched in M5), Markdown skills (`~/c/agents-configs`).

**Spec:** `docs/superpowers/specs/2026-12-20-task-queue-dependency-graph-design.md` (approved 2026-12-20).
**Scope:** Milestone M6 only, decomposed into 8 tasks (≤40% context window each) across 5 waves (up to 3x parallel).

---

## Execution DAG (Waves & Dependencies)

| Wave | Task ID | Repo | Seam | Est. Ctx | Depends On |
|---|---|---|---|---|---|
| 1 | Task 1 (`server-list-tasks`) | `claudio` | Server task listing for reconciliation | ~15% | — |
| 1 | Task 2 (`runner-client`) | `claudio` | Runner HTTP client | ~20% | — |
| 1 | Task 3 (`skills-orchestrate`) | `agents-configs` | Superpowers skill updates | ~15% | — |
| 2 | Task 4 (`runner-git`) | `claudio` | Git worktree & auto-merge | ~30% | — |
| 2 | Task 5 (`runner-orchestrator`) | `claudio` | `clauto -p` orchestrator & JSON parser | ~30% | `runner-client` |
| 3 | Task 6 (`runner-daemon`) | `claudio` | Runner loop, slots, tmux & reconciliation | ~35% | `server-list-tasks`, `runner-client`, `runner-git`, `runner-orchestrator` |
| 4 | Task 7 (`runner-cmd`) | `claudio` | `cmd/claudio-runner` CLI & `./activate` | ~15% | `runner-daemon` |
| 5 | Task 8 (`final-verify`) | `claudio` | Full race test, build & smoke check | ~10% | `runner-cmd`, `skills-orchestrate` |

---

## File Map

| Path | Responsibility |
|---|---|
| `internal/store/tasks.go`, `internal/store/tasks_test.go` | Add `ListTasks(status, runnerMachine string)` query + test |
| `internal/api/api.go`, `internal/api/tasks.go`, `internal/api/tasks_test.go` | Register and implement `GET /api/tasks` + test |
| `internal/runner/client.go`, `internal/runner/client_test.go` | HTTP client talking to `claudio-server` (`/api/runner/next`, `/api/tasks`, `/api/projects/{p}/graph`, `/suggestions`, `/claim`, `/merged`) |
| `internal/runner/git.go`, `internal/runner/git_test.go` | `PrepareWorktree` (update `main` if clean, `git worktree add`, Rails+SQLite copy) & `MergeAndCleanup` (dirty check, merge, abort on conflict, cleanup) |
| `internal/runner/orchestrator.go`, `internal/runner/orchestrator_test.go` | Embedded orchestrator prompt + JSON schema, `ParseFirstJSON`, `clauto -p` invocation, error fallback |
| `internal/runner/runner.go`, `internal/runner/runner_test.go` | `Runner` daemon: `-slots` cap, startup `tmux has-session` reconciliation, upstream context prompt, `clauton --detached`, merge + tmux kill |
| `cmd/claudio-runner/main.go` | CLI flags/env (`-url`, `-slots`, `-projects-dir`, `-machine`), signal handling, `runner.Run(ctx)` |
| `activate` | Build `claudio-runner` atomically into `~/.local/bin/claudio-runner` alongside `claudio-proxy` and `claudio` |
| `~/c/agents-configs/skills/writing-plans/SKILL.md` | Trigger `orchestrate_project` after saving a plan |
| `~/c/agents-configs/skills/brainstorming/SKILL.md` | Trigger `orchestrate_project` after finalizing/approving a spec |

Run all Go commands from `/home/grillermo/c/claudio` (or the active worktree).

---

### Task 1 (`server-list-tasks`, Wave 1): Add `GET /api/tasks` filtering by status and runner_machine (TDD)

**Repo:** `~/c/claudio` · **Depends on:** none · **Est. context:** ~15%
**Files:**
- Modify: `internal/store/tasks.go`, `internal/store/tasks_test.go`
- Modify: `internal/api/api.go`, `internal/api/tasks.go`, `internal/api/tasks_test.go`

- [ ] **Step 1: Add failing store test in `internal/store/tasks_test.go`**

```go
func TestListTasksFiltersByStatusAndRunnerMachine(t *testing.T) {
	s, _ := newStore(t)
	t1, _ := s.CreateTask(model.CreateTaskRequest{Project: "claudio", Title: "T1", Prompt: "one"})
	t2, _ := s.CreateTask(model.CreateTaskRequest{Project: "claudio", Title: "T2", Prompt: "two"})
	queued := model.TaskStatusQueued
	s.UpdateTask(t1.ID, model.UpdateTaskRequest{Status: &queued})
	s.UpdateTask(t2.ID, model.UpdateTaskRequest{Status: &queued})
	s.ClaimTask(t1.ID, model.ClaimRequest{RunnerMachine: "pc", TmuxSession: "claude-t1"})
	s.ClaimTask(t2.ID, model.ClaimRequest{RunnerMachine: "macmini", TmuxSession: "claude-t2"})

	got, err := s.ListTasks(model.TaskStatusRunning, "pc")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != t1.ID {
		t.Fatalf("want [t1], got %+v", got)
	}
}
```

- [ ] **Step 2: Run store test to verify failure**

```bash
go test ./internal/store/... -run TestListTasksFiltersByStatusAndRunnerMachine
```

Expected: compile error (`s.ListTasks undefined`).

- [ ] **Step 3: Implement `ListTasks` in `internal/store/tasks.go`**

```go
// ListTasks returns non-cancelled tasks optionally filtered by status and runner_machine.
func (s *Store) ListTasks(status, runnerMachine string) ([]model.Task, error) {
	var conds []string
	var args []any
	if status != "" {
		conds = append(conds, "t.status=?")
		args = append(args, status)
	} else {
		conds = append(conds, "t.status != 'cancelled'")
	}
	if runnerMachine != "" {
		conds = append(conds, "t.runner_machine=?")
		args = append(args, runnerMachine)
	}
	where := "WHERE " + strings.Join(conds, " AND ") + " ORDER BY t.id ASC"
	ts, err := s.queryTasks(where, args...)
	if err != nil {
		return nil, err
	}
	if ts == nil {
		ts = []model.Task{}
	}
	return ts, nil
}
```

- [ ] **Step 4: Add failing API test in `internal/api/tasks_test.go`**

```go
func TestListTasksEndpoint(t *testing.T) {
	srv := newServer(t)
	r := post(t, srv.URL+"/api/tasks", model.CreateTaskRequest{Project: "claudio", Title: "T1", Prompt: "go"})
	var task model.Task
	json.NewDecoder(r.Body).Decode(&task)
	r.Body.Close()
	req, _ := http.NewRequest("PATCH", fmt.Sprintf("%s/api/tasks/%d", srv.URL, task.ID), strings.NewReader(`{"status":"queued"}`))
	req.Header.Set("Content-Type", "application/json")
	http.DefaultClient.Do(req)
	post(t, fmt.Sprintf("%s/api/tasks/%d/claim", srv.URL, task.ID), model.ClaimRequest{RunnerMachine: "pc", TmuxSession: "claude-1"}).Body.Close()

	resp, err := http.Get(srv.URL + "/api/tasks?status=running&runner_machine=pc")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var list []model.Task
	json.NewDecoder(resp.Body).Decode(&list)
	if len(list) != 1 || list[0].ID != task.ID {
		t.Fatalf("want 1 running task for pc, got %+v", list)
	}
}
```

- [ ] **Step 5: Register `GET /api/tasks` in `internal/api/api.go` and implement `listTasks` in `internal/api/tasks.go`**

In `internal/api/api.go`:
```go
	mux.HandleFunc("GET /api/tasks", s.listTasks)
```

In `internal/api/tasks.go`:
```go
func (s *Server) listTasks(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	ts, err := s.Store.ListTasks(q.Get("status"), q.Get("runner_machine"))
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, ts)
}
```

- [ ] **Step 6: Verify and commit**

```bash
go vet ./internal/store/... ./internal/api/... && go test -race ./internal/store/... ./internal/api/...
git add internal/store internal/api
git commit -m "Add GET /api/tasks endpoint with status and runner_machine filters"
```

---

### Task 2 (`runner-client`, Wave 1): HTTP client for `claudio-server` (TDD)

**Repo:** `~/c/claudio` · **Depends on:** none · **Est. context:** ~20%
**Files:**
- Create: `internal/runner/client.go`, `internal/runner/client_test.go`

- [ ] **Step 1: Write failing client tests in `internal/runner/client_test.go`**

```go
package runner

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"claudio/internal/model"
)

func TestClientEndpoints(t *testing.T) {
	var lastPath, lastQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lastPath = r.URL.Path
		lastQuery = r.URL.RawQuery
		switch r.URL.Path {
		case "/api/runner/next":
			json.NewEncoder(w).Encode(model.RunnerWork{Kind: "none"})
		case "/api/tasks":
			json.NewEncoder(w).Encode([]model.Task{{ID: 3, Status: "running", TmuxSession: "claude-3"}})
		case "/api/projects/claudio/graph":
			json.NewEncoder(w).Encode(model.ProjectGraph{Project: "claudio"})
		case "/api/projects/claudio/suggestions":
			json.NewEncoder(w).Encode(map[string]any{"tasks": []any{}, "dependencies": []any{}})
		case "/api/tasks/3/claim":
			json.NewEncoder(w).Encode(model.Task{ID: 3, Status: "running"})
		case "/api/tasks/3/merged":
			json.NewEncoder(w).Encode(model.Task{ID: 3, Status: "done"})
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()

	c := NewClient(srv.URL, srv.Client())
	ctx := context.Background()

	w, err := c.NextWork(ctx, false, 10)
	if err != nil || w.Kind != "none" || lastQuery != "can_run=0&timeout=10" {
		t.Fatalf("NextWork: %+v %v query=%q", w, err, lastQuery)
	}
	running, err := c.ListRunningTasks(ctx, "pc")
	if err != nil || len(running) != 1 || lastPath != "/api/tasks" {
		t.Fatalf("ListRunningTasks: %+v %v", running, err)
	}
	g, err := c.ProjectGraph(ctx, "claudio")
	if err != nil || g.Project != "claudio" {
		t.Fatalf("ProjectGraph: %+v %v", g, err)
	}
	if err := c.PostSuggestions(ctx, "claudio", model.SuggestionsRequest{JobID: 1}); err != nil {
		t.Fatalf("PostSuggestions: %v", err)
	}
	claimed, err := c.ClaimTask(ctx, 3, model.ClaimRequest{RunnerMachine: "pc"})
	if err != nil || claimed.ID != 3 {
		t.Fatalf("ClaimTask: %+v %v", claimed, err)
	}
	merged, err := c.MarkMerged(ctx, 3, model.MergedRequest{OK: true})
	if err != nil || merged.Status != "done" {
		t.Fatalf("MarkMerged: %+v %v", merged, err)
	}
}
```

- [ ] **Step 2: Run test to verify failure**

```bash
go test ./internal/runner/...
```

Expected: compile error (`NewClient undefined`).

- [ ] **Step 3: Implement `internal/runner/client.go`**

```go
// Package runner implements claudio-runner: slot-limited task execution,
// dependency orchestration via clauto -p, git worktrees, and auto-merge.
package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"claudio/internal/model"
)

var ErrConflict = errors.New("conflict")

// Client calls claudio-server's HTTP API.
type Client struct {
	BaseURL string
	HTTP    *http.Client
}

func NewClient(baseURL string, httpClient *http.Client) *Client {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 65 * time.Second}
	}
	return &Client{BaseURL: strings.TrimRight(baseURL, "/"), HTTP: httpClient}
}

func (c *Client) NextWork(ctx context.Context, canRun bool, timeoutSec int) (model.RunnerWork, error) {
	q := url.Values{}
	if !canRun {
		q.Set("can_run", "0")
	}
	if timeoutSec > 0 {
		q.Set("timeout", fmt.Sprintf("%d", timeoutSec))
	}
	var out model.RunnerWork
	err := c.doJSON(ctx, http.MethodGet, "/api/runner/next?"+q.Encode(), nil, &out)
	return out, err
}

func (c *Client) ListRunningTasks(ctx context.Context, runnerMachine string) ([]model.Task, error) {
	q := url.Values{}
	q.Set("status", model.TaskStatusRunning)
	if runnerMachine != "" {
		q.Set("runner_machine", runnerMachine)
	}
	var out []model.Task
	err := c.doJSON(ctx, http.MethodGet, "/api/tasks?"+q.Encode(), nil, &out)
	return out, err
}

func (c *Client) ProjectGraph(ctx context.Context, project string) (model.ProjectGraph, error) {
	var out model.ProjectGraph
	err := c.doJSON(ctx, http.MethodGet, "/api/projects/"+url.PathEscape(project)+"/graph", nil, &out)
	return out, err
}

func (c *Client) PostSuggestions(ctx context.Context, project string, req model.SuggestionsRequest) error {
	return c.doJSON(ctx, http.MethodPost, "/api/projects/"+url.PathEscape(project)+"/suggestions", req, nil)
}

func (c *Client) ClaimTask(ctx context.Context, id int64, req model.ClaimRequest) (model.Task, error) {
	var out model.Task
	err := c.doJSON(ctx, http.MethodPost, fmt.Sprintf("/api/tasks/%d/claim", id), req, &out)
	return out, err
}

func (c *Client) MarkMerged(ctx context.Context, id int64, req model.MergedRequest) (model.Task, error) {
	var out model.Task
	err := c.doJSON(ctx, http.MethodPost, fmt.Sprintf("/api/tasks/%d/merged", id), req, &out)
	return out, err
}

func (c *Client) doJSON(ctx context.Context, method, path string, body, out any) error {
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, r)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	if resp.StatusCode == http.StatusConflict {
		return fmt.Errorf("%w: %s", ErrConflict, strings.TrimSpace(string(data)))
	}
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("HTTP %d %s: %s", resp.StatusCode, path, strings.TrimSpace(string(data)))
	}
	if out != nil && len(data) > 0 {
		return json.Unmarshal(data, out)
	}
	return nil
}
```

- [ ] **Step 4: Run tests and commit**

```bash
go vet ./internal/runner/... && go test -race ./internal/runner/...
git add internal/runner/client.go internal/runner/client_test.go
git commit -m "Add runner HTTP client for claudio-server"
```

---

### Task 3 (`skills-orchestrate`, Wave 1): Wire `writing-plans` and `brainstorming` skills to `orchestrate_project`

**Repo:** `~/c/agents-configs` · **Depends on:** none · **Est. context:** ~15%
**Files:**
- Modify: `~/c/agents-configs/skills/writing-plans/SKILL.md`
- Modify: `~/c/agents-configs/skills/brainstorming/SKILL.md`

- [ ] **Step 1: Update `~/c/agents-configs/skills/writing-plans/SKILL.md`**

In the `## Execution Handoff` section (right before offering execution options), add:

```markdown
## Claudio Task Queue Integration

When the `orchestrate_project` MCP tool (from `claudio`) is available and the user is queueing work for the Claudio task graph, call `orchestrate_project` right after saving the plan:

- `project`: basename of the current repository (e.g. `claudio`)
- `document_path`: path to the saved plan (e.g. `docs/superpowers/plans/YYYY-MM-DD-<feature>.md`)
- `summary`: 1–2 sentence summary of the plan

**Rule:** Do NOT manually create or slice Claudio tasks from this skill. Only the Claudio orchestrator decomposes plans into `draft` tasks and wires dependencies against existing tasks and open questions.
```

- [ ] **Step 2: Update `~/c/agents-configs/skills/brainstorming/SKILL.md`**

In the checklist / process section right after the spec is finalized and approved (step 8 → step 9 transition), add:

```markdown
### Claudio Task Queue Integration

When the `orchestrate_project` MCP tool (from `claudio`) is available and the user wants the approved spec queued on the Claudio task graph, call `orchestrate_project` right after the spec is finalized and approved:

- `project`: basename of the current repository
- `document_path`: path to the committed spec (`docs/superpowers/specs/YYYY-MM-DD-<topic>-design.md`)
- `summary`: 1–2 sentence summary of the spec

**Rule:** Do NOT manually slice the spec into Claudio tasks here. Only the Claudio orchestrator breaks specs into `draft` tasks and wires dependencies.
```

- [ ] **Step 3: Verify diff and commit in `~/c/agents-configs`**

```bash
cd ~/c/agents-configs && git diff
git add skills/writing-plans/SKILL.md skills/brainstorming/SKILL.md
git commit -m "Call orchestrate_project from writing-plans and brainstorming skills"
```

---

### Task 4 (`runner-git`, Wave 2): Git worktree lifecycle, Rails+SQLite WAL copy & auto-merge (TDD)

**Repo:** `~/c/claudio` · **Depends on:** none · **Est. context:** ~30%
**Files:**
- Create: `internal/runner/git.go`, `internal/runner/git_test.go`

- [ ] **Step 1: Write failing git tests in `internal/runner/git_test.go`**

```go
package runner

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func initTestRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	runGit(t, dir, "init", "-b", "main")
	runGit(t, dir, "config", "user.email", "test@example.com")
	runGit(t, dir, "config", "user.name", "Test")
	os.WriteFile(filepath.Join(dir, "README.md"), []byte("hello\n"), 0644)
	runGit(t, dir, "add", "README.md")
	runGit(t, dir, "commit", "-m", "initial")
	return dir
}

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func TestPrepareWorktreeAndCleanMerge(t *testing.T) {
	repo := initTestRepo(t)
	ctx := context.Background()

	wtPath, branch, err := PrepareWorktree(ctx, repo, 7)
	if err != nil {
		t.Fatalf("PrepareWorktree: %v", err)
	}
	if branch != "claudio/task-7" || wtPath != filepath.Join(repo, ".worktrees", "task-7") {
		t.Fatalf("got wt=%q branch=%q", wtPath, branch)
	}

	// Commit a change in the worktree.
	os.WriteFile(filepath.Join(wtPath, "feature.txt"), []byte("v1\n"), 0644)
	runGit(t, wtPath, "add", "feature.txt")
	runGit(t, wtPath, "commit", "-m", "add feature")

	if err := MergeAndCleanup(ctx, repo, wtPath, branch); err != nil {
		t.Fatalf("MergeAndCleanup: %v", err)
	}
	if _, err := os.Stat(filepath.Join(repo, "feature.txt")); err != nil {
		t.Fatalf("merged file missing on main: %v", err)
	}
	if _, err := os.Stat(wtPath); !os.IsNotExist(err) {
		t.Fatalf("worktree should be removed, stat err=%v", err)
	}
}

func TestMergeRejectsDirtyWorktree(t *testing.T) {
	repo := initTestRepo(t)
	ctx := context.Background()
	wtPath, branch, err := PrepareWorktree(ctx, repo, 8)
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(wtPath, "uncommitted.txt"), []byte("wip"), 0644)
	err = MergeAndCleanup(ctx, repo, wtPath, branch)
	if err == nil || !strings.Contains(err.Error(), "uncommitted") {
		t.Fatalf("want dirty worktree error, got %v", err)
	}
	if _, statErr := os.Stat(wtPath); statErr != nil {
		t.Fatalf("dirty worktree must be preserved: %v", statErr)
	}
}

func TestMergeAbortsOnConflictAndPreservesWorktree(t *testing.T) {
	repo := initTestRepo(t)
	ctx := context.Background()
	wtPath, branch, err := PrepareWorktree(ctx, repo, 9)
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(wtPath, "README.md"), []byte("task change\n"), 0644)
	runGit(t, wtPath, "add", "README.md")
	runGit(t, wtPath, "commit", "-m", "task edit")

	os.WriteFile(filepath.Join(repo, "README.md"), []byte("main change\n"), 0644)
	runGit(t, repo, "add", "README.md")
	runGit(t, repo, "commit", "-m", "main edit")

	err = MergeAndCleanup(ctx, repo, wtPath, branch)
	if err == nil || !strings.Contains(err.Error(), "merge conflict") {
		t.Fatalf("want merge conflict error, got %v", err)
	}
	if status := runGit(t, repo, "status", "--porcelain"); status != "" {
		t.Fatalf("main repo must be clean after merge --abort, got %q", status)
	}
	if _, statErr := os.Stat(wtPath); statErr != nil {
		t.Fatalf("conflicted worktree must be preserved: %v", statErr)
	}
}
```

- [ ] **Step 2: Run test to verify failure**

```bash
go test ./internal/runner/... -run TestPrepareWorktree
```

Expected: compile error (`PrepareWorktree undefined`).

- [ ] **Step 3: Implement `internal/runner/git.go`**

```go
package runner

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// PrepareWorktree creates `<repoDir>/.worktrees/task-<id>` on branch `claudio/task-<id>`
// branched off `main` (fast-forwarding `main` first if clean and tracking a remote).
// For Rails+SQLite repos, it invokes the WAL-checkpoint copy helper when installed.
func PrepareWorktree(ctx context.Context, repoDir string, taskID int64) (worktreePath, branch string, err error) {
	if _, err := os.Stat(filepath.Join(repoDir, ".git")); err != nil {
		return "", "", fmt.Errorf("repo %s not found: %w", repoDir, err)
	}
	// Best-effort fast-forward main if working tree is clean and on main with upstream.
	if out, gerr := gitCmd(ctx, repoDir, "status", "--porcelain"); gerr == nil && strings.TrimSpace(out) == "" {
		if cur, berr := gitCmd(ctx, repoDir, "rev-parse", "--abbrev-ref", "HEAD"); berr == nil && strings.TrimSpace(cur) == "main" {
			_, _ = gitCmd(ctx, repoDir, "pull", "--ff-only")
		}
	}

	worktreePath = filepath.Join(repoDir, ".worktrees", fmt.Sprintf("task-%d", taskID))
	branch = fmt.Sprintf("claudio/task-%d", taskID)
	if err := os.MkdirAll(filepath.Dir(worktreePath), 0755); err != nil {
		return "", "", err
	}
	if out, err := gitCmd(ctx, repoDir, "worktree", "add", worktreePath, "-b", branch, "main"); err != nil {
		return "", "", fmt.Errorf("git worktree add: %v (%s)", err, strings.TrimSpace(out))
	}

	// Copy WAL-checkpointed SQLite dev DBs for Rails+SQLite repos when helper is present.
	if isRailsSQLite(repoDir) {
		helper := filepath.Join(os.Getenv("HOME"), ".claude", "skills", "using-sqlite-worktrees", "scripts", "create_sqlite_worktree.rb")
		if _, statErr := os.Stat(helper); statErr == nil {
			cmd := exec.CommandContext(ctx, "ruby", helper, worktreePath)
			cmd.Dir = repoDir
			if out, rerr := cmd.CombinedOutput(); rerr != nil {
				return worktreePath, branch, fmt.Errorf("sqlite worktree setup: %v (%s)", rerr, strings.TrimSpace(string(out)))
			}
		}
	}
	return worktreePath, branch, nil
}

// MergeAndCleanup verifies the worktree is clean, merges branch into main,
// and removes the worktree and branch on success. On conflict, it aborts the merge
// and preserves the worktree and branch for manual review.
func MergeAndCleanup(ctx context.Context, repoDir, worktreePath, branch string) error {
	if worktreePath != "" {
		status, err := gitCmd(ctx, worktreePath, "status", "--porcelain")
		if err != nil {
			return fmt.Errorf("check worktree status: %v (%s)", err, strings.TrimSpace(status))
		}
		if strings.TrimSpace(status) != "" {
			return fmt.Errorf("worktree has uncommitted changes:\n%s", strings.TrimSpace(status))
		}
	}
	mainStatus, err := gitCmd(ctx, repoDir, "status", "--porcelain")
	if err != nil {
		return fmt.Errorf("check main status: %v (%s)", err, strings.TrimSpace(mainStatus))
	}
	if strings.TrimSpace(mainStatus) != "" {
		return fmt.Errorf("main repo has uncommitted changes:\n%s", strings.TrimSpace(mainStatus))
	}
	if cur, err := gitCmd(ctx, repoDir, "rev-parse", "--abbrev-ref", "HEAD"); err == nil && strings.TrimSpace(cur) != "main" {
		if out, err := gitCmd(ctx, repoDir, "checkout", "main"); err != nil {
			return fmt.Errorf("checkout main: %v (%s)", err, strings.TrimSpace(out))
		}
	}
	if out, err := gitCmd(ctx, repoDir, "merge", "--no-edit", branch); err != nil {
		_, _ = gitCmd(ctx, repoDir, "merge", "--abort")
		return fmt.Errorf("merge conflict merging %s into main: %s", branch, strings.TrimSpace(out))
	}
	if worktreePath != "" {
		_, _ = gitCmd(ctx, repoDir, "worktree", "remove", worktreePath)
	}
	if branch != "" {
		_, _ = gitCmd(ctx, repoDir, "branch", "-d", branch)
	}
	return nil
}

func isRailsSQLite(repoDir string) bool {
	if _, err := os.Stat(filepath.Join(repoDir, "Gemfile")); err != nil {
		return false
	}
	b, err := os.ReadFile(filepath.Join(repoDir, "config", "database.yml"))
	if err != nil {
		return false
	}
	return strings.Contains(string(b), "adapter: sqlite3")
}

func gitCmd(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}
```

- [ ] **Step 4: Run tests and commit**

```bash
go vet ./internal/runner/... && go test -race ./internal/runner/...
git add internal/runner/git.go internal/runner/git_test.go
git commit -m "Add git worktree preparation, Rails SQLite copy and auto-merge"
```

---

### Task 5 (`runner-orchestrator`, Wave 2): `clauto -p` orchestrator, prompt/schema & `cswap` banner stripping (TDD)

**Repo:** `~/c/claudio` · **Depends on:** Task 2 (`runner-client`) · **Est. context:** ~30%
**Files:**
- Create: `internal/runner/orchestrator.go`, `internal/runner/orchestrator_test.go`

- [ ] **Step 1: Write failing orchestrator tests in `internal/runner/orchestrator_test.go`**

```go
package runner

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"claudio/internal/model"
)

func TestParseOrchestratorOutputStripsCswapBannerAndEnvelope(t *testing.T) {
	raw := `Switching to account test@example.com (claude-max)...
{"type":"result","subtype":"success","structured_output":{"summary":"Split into 2 tasks","new_tasks":[{"client_id":"be","title":"Backend","repo":"claudio","seam":"api","estimated_context_pct":30,"standalone_value":"API compiles","prompt":"Build API"},{"client_id":"fe","title":"Frontend","repo":"claudio","seam":"ui","estimated_context_pct":25,"standalone_value":"UI builds","prompt":"Build UI"}],"edges":[{"from_kind":"task","from_client_id":"be","to_client_id":"fe","reason":"UI calls API"}],"titles":{"5":"Short title"}}}`

	req, err := ParseOrchestratorOutput(raw, 12)
	if err != nil {
		t.Fatalf("ParseOrchestratorOutput: %v", err)
	}
	if req.JobID != 12 || len(req.NewTasks) != 2 || len(req.Edges) != 1 || req.Titles[5] != "Short title" {
		t.Fatalf("unexpected suggestions: %+v", req)
	}
	if req.NewTasks[0].ClientID != "be" || req.Edges[0].ToClientID != "fe" {
		t.Fatalf("unexpected task/edge fields: %+v", req)
	}
}

func TestInvokeOrchestratorWithFakeClauto(t *testing.T) {
	tmp := t.TempDir()
	fake := filepath.Join(tmp, "clauto")
	script := `#!/bin/sh
echo "cswap banner: active account test@example.com"
echo '{"structured_output":{"summary":"ok","new_tasks":[{"client_id":"a","title":"Task A","prompt":"Do A"}],"edges":[]}}'
`
	os.WriteFile(fake, []byte(script), 0755)

	o := &Orchestrator{ClautoBin: fake, Model: "sonnet"}
	g := model.ProjectGraph{Project: "claudio"}
	job := model.OrchestrateJob{ID: 4, Project: "claudio"}
	req, err := o.Run(context.Background(), tmp, g, job)
	if err != nil {
		t.Fatalf("Orchestrator.Run: %v", err)
	}
	if req.JobID != 4 || len(req.NewTasks) != 1 || req.NewTasks[0].Title != "Task A" {
		t.Fatalf("got %+v", req)
	}
}
```

- [ ] **Step 2: Run test to verify failure**

```bash
go test ./internal/runner/... -run TestParseOrchestrator
```

Expected: compile error (`ParseOrchestratorOutput undefined`).

- [ ] **Step 3: Implement `internal/runner/orchestrator.go`**

Embed the validated orchestrator prompt and JSON schema from `docs/ROADMAP.md` Section 4:
- Invokes `clauto --unattended -p --model <model> --output-format json --json-schema <schema> --tools ""` with the composed prompt on stdin (avoiding `ARG_MAX` limits for large plans/specs).
- Reads `job.DocumentPath` (relative to `repoDir` if not absolute) and includes it in the prompt alongside the compact JSON of `ProjectGraph` (`nodes` and `edges`).
- `ParseOrchestratorOutput(stdout, jobID)` finds the first `{` (skipping `cswap`'s stdout banner), decodes either a Claude CLI envelope (`structured_output`) or direct schema JSON, converts string map keys in `titles` (`map[string]string`) into `map[int64]string`, and returns `model.SuggestionsRequest`.

```go
package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"claudio/internal/model"
)

const orchestratorSystemPrompt = `You are Claudio's dependency orchestrator. Analyze the project's current task/question graph and any attached spec or implementation plan, then return structured JSON describing newly decomposed draft tasks, title improvements for untitled draft tasks, and minimal acyclic dependency edges.

Rules:
1. Primary responsibility — protect the context window (prevails when in doubt): Target <=50% of an implementing agent's context window per task. Split any oversized prompt, spec, or plan into smaller dependent draft tasks (set replace_task_id when subdividing an existing oversized draft task).
2. Secondary responsibility — deliver standalone, mergeable value: Each task should leave main green (compiles, tests pass) when auto-merged. When <=50% context conflicts with full end-to-end value, keeping the task small prevails; aim for the middle ground.
3. Natural seams: Split along subsystem/repo/layer boundaries (e.g. external repo, shared model contract, store core vs. flow, API CRUD vs. runner feed, proxy, CLI, SwiftUI UI) and project steps/milestones to maximize safe parallelism.
4. Minimal acyclic edges: Only add A -> B when B genuinely needs A's merged code, schema, contract, or question answer. Every edge must include a 1-line reason. Never introduce cycles.
5. Self-contained prompts: Name exact files/components owned, tests to pass, and the handoff summary to write.`

const orchestratorJSONSchema = `{
  "type": "object",
  "required": ["summary", "new_tasks", "edges"],
  "properties": {
    "summary": { "type": "string" },
    "replace_task_id": { "type": "integer" },
    "new_tasks": {
      "type": "array",
      "items": {
        "type": "object",
        "required": ["client_id", "title", "prompt"],
        "properties": {
          "client_id": { "type": "string" },
          "title": { "type": "string" },
          "repo": { "type": "string" },
          "seam": { "type": "string" },
          "estimated_context_pct": { "type": "integer" },
          "standalone_value": { "type": "string" },
          "prompt": { "type": "string" }
        }
      }
    },
    "edges": {
      "type": "array",
      "items": {
        "type": "object",
        "required": ["from_kind", "reason"],
        "properties": {
          "from_kind": { "type": "string", "enum": ["task", "question"] },
          "from_id": { "type": "integer" },
          "from_client_id": { "type": "string" },
          "to_id": { "type": "integer" },
          "to_client_id": { "type": "string" },
          "reason": { "type": "string" }
        }
      }
    },
    "titles": {
      "type": "object",
      "additionalProperties": { "type": "string" }
    }
  }
}`

type Orchestrator struct {
	ClautoBin string
	Model     string
}

func (o *Orchestrator) Run(ctx context.Context, repoDir string, graph model.ProjectGraph, job model.OrchestrateJob) (model.SuggestionsRequest, error) {
	bin := o.ClautoBin
	if bin == "" {
		bin = "clauto"
	}
	mdl := o.Model
	if mdl == "" {
		mdl = "sonnet"
	}
	prompt, err := buildOrchestratorPrompt(repoDir, graph, job)
	if err != nil {
		return model.SuggestionsRequest{}, err
	}
	cmd := exec.CommandContext(ctx, bin,
		"--unattended", "-p",
		"--model", mdl,
		"--output-format", "json",
		"--json-schema", orchestratorJSONSchema,
		"--tools", "",
	)
	if repoDir != "" {
		if _, statErr := os.Stat(repoDir); statErr == nil {
			cmd.Dir = repoDir
		}
	}
	cmd.Stdin = strings.NewReader(prompt)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return model.SuggestionsRequest{}, fmt.Errorf("clauto -p failed: %v (stderr: %s)", err, strings.TrimSpace(stderr.String()))
	}
	return ParseOrchestratorOutput(stdout.String(), job.ID)
}

func buildOrchestratorPrompt(repoDir string, graph model.ProjectGraph, job model.OrchestrateJob) (string, error) {
	var b strings.Builder
	b.WriteString(orchestratorSystemPrompt)
	b.WriteString("\n\n## Project: ")
	b.WriteString(job.Project)
	if job.Summary != "" {
		b.WriteString("\nTrigger summary: ")
		b.WriteString(job.Summary)
	}
	gJSON, err := json.MarshalIndent(graph, "", "  ")
	if err != nil {
		return "", err
	}
	b.WriteString("\n\n## Current Project Graph (JSON)\n```json\n")
	b.Write(gJSON)
	b.WriteString("\n```\n")

	if job.DocumentPath != "" {
		docPath := job.DocumentPath
		if !filepath.IsAbs(docPath) && repoDir != "" {
			docPath = filepath.Join(repoDir, docPath)
		}
		docBytes, err := os.ReadFile(docPath)
		if err != nil {
			return "", fmt.Errorf("read document %s: %w", docPath, err)
		}
		b.WriteString("\n## Attached Document (")
		b.WriteString(job.DocumentPath)
		b.WriteString(")\n")
		b.Write(docBytes)
		b.WriteString("\n")
	}
	return b.String(), nil
}

type orchestratorPayload struct {
	Summary       string                `json:"summary"`
	ReplaceTaskID *int64                `json:"replace_task_id,omitempty"`
	NewTasks      []model.SuggestedTask `json:"new_tasks"`
	Edges         []model.SuggestedEdge `json:"edges"`
	Titles        map[string]string     `json:"titles,omitempty"`
}

type claudeEnvelope struct {
	StructuredOutput json.RawMessage `json:"structured_output"`
	Result           string          `json:"result"`
}

// ParseOrchestratorOutput strips any leading stdout banner (e.g. cswap) before the first '{',
// unwraps Claude CLI's JSON envelope when present, and converts it into a SuggestionsRequest.
func ParseOrchestratorOutput(stdout string, jobID int64) (model.SuggestionsRequest, error) {
	idx := strings.IndexByte(stdout, '{')
	if idx < 0 {
		return model.SuggestionsRequest{}, fmt.Errorf("no JSON object found in orchestrator output: %q", strings.TrimSpace(stdout))
	}
	raw := []byte(stdout[idx:])

	var env claudeEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return model.SuggestionsRequest{}, fmt.Errorf("decode orchestrator JSON: %w", err)
	}
	payloadBytes := raw
	if len(env.StructuredOutput) > 0 && string(env.StructuredOutput) != "null" {
		payloadBytes = env.StructuredOutput
	} else if rIdx := strings.IndexByte(env.Result, '{'); rIdx >= 0 {
		payloadBytes = []byte(env.Result[rIdx:])
	}

	var p orchestratorPayload
	if err := json.Unmarshal(payloadBytes, &p); err != nil {
		return model.SuggestionsRequest{}, fmt.Errorf("decode orchestrator payload: %w", err)
	}
	req := model.SuggestionsRequest{
		JobID:         jobID,
		ReplaceTaskID: p.ReplaceTaskID,
		NewTasks:      p.NewTasks,
		Edges:         p.Edges,
	}
	if len(p.Titles) > 0 {
		req.Titles = make(map[int64]string, len(p.Titles))
		for k, v := range p.Titles {
			if id, err := strconv.ParseInt(k, 10, 64); err == nil {
				req.Titles[id] = v
			}
		}
	}
	return req, nil
}
```

- [ ] **Step 4: Run tests and commit**

```bash
go vet ./internal/runner/... && go test -race ./internal/runner/...
git add internal/runner/orchestrator.go internal/runner/orchestrator_test.go
git commit -m "Add clauto -p dependency orchestrator with banner stripping and JSON schema"
```

---

### Task 6 (`runner-daemon`, Wave 3): Runner loop, slot cap, tmux reconciliation, upstream context & `clauton` launch (TDD)

**Repo:** `~/c/claudio` · **Depends on:** Tasks 1, 2, 4, 5 · **Est. context:** ~35%
**Files:**
- Create: `internal/runner/runner.go`, `internal/runner/runner_test.go`

- [ ] **Step 1: Write failing daemon tests in `internal/runner/runner_test.go`**

```go
package runner

import (
	"context"
	"encoding/json"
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
	_ = json.Marshal
}
```

- [ ] **Step 2: Run test to verify failure**

```bash
go test ./internal/runner/... -run "TestComposeTaskPrompt|TestReconcile|TestRunnerLaunch"
```

Expected: compile error (`ComposeTaskPrompt`, `Runner` undefined).

- [ ] **Step 3: Implement `internal/runner/runner.go`**

```go
package runner

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"claudio/internal/model"
)

// Runner polls claudio-server and executes orchestrate, run, and merge jobs.
type Runner struct {
	Client       *Client
	Orchestrator *Orchestrator
	ProjectsDir  string // e.g. ~/c
	Machine      string
	Slots        int
	ClautonBin   string
	TmuxBin      string
	PollTimeoutS int

	mu     sync.Mutex
	active map[int64]string // taskID -> tmux_session
}

func (r *Runner) init() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.active == nil {
		r.active = map[int64]string{}
	}
	if r.Slots <= 0 {
		r.Slots = 3
	}
	if r.PollTimeoutS <= 0 {
		r.PollTimeoutS = 30
	}
	if r.ClautonBin == "" {
		r.ClautonBin = "clauton"
	}
	if r.TmuxBin == "" {
		r.TmuxBin = "tmux"
	}
	if r.Orchestrator == nil {
		r.Orchestrator = &Orchestrator{}
	}
}

// ActiveSlots returns the current number of occupied execution slots.
func (r *Runner) ActiveSlots() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.active)
}

// Reconcile checks tmux for all running tasks owned by this runner machine.
// Live sessions are restored into the slot map; missing sessions are flagged needs_review.
func (r *Runner) Reconcile(ctx context.Context) error {
	r.init()
	tasks, err := r.Client.ListRunningTasks(ctx, r.Machine)
	if err != nil {
		return err
	}
	for _, t := range tasks {
		if t.TmuxSession != "" && r.tmuxHasSession(ctx, t.TmuxSession) {
			r.mu.Lock()
			r.active[t.ID] = t.TmuxSession
			r.mu.Unlock()
			continue
		}
		log.Printf("reconcile: task #%d (%s) tmux session %q missing -> needs_review", t.ID, t.Title, t.TmuxSession)
		_, _ = r.Client.MarkMerged(ctx, t.ID, model.MergedRequest{
			OK:    false,
			Error: fmt.Sprintf("tmux session %q not found on runner startup", t.TmuxSession),
		})
	}
	return nil
}

// Run loops until ctx is cancelled.
func (r *Runner) Run(ctx context.Context) error {
	r.init()
	if err := r.Reconcile(ctx); err != nil {
		log.Printf("reconcile warning: %v", err)
	}
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := r.Step(ctx); err != nil {
			log.Printf("runner step error: %v", err)
			select {
			case <-time.After(3 * time.Second):
			case <-ctx.Done():
				return ctx.Err()
			}
		}
	}
}

// Step fetches one work item from /api/runner/next and handles it.
func (r *Runner) Step(ctx context.Context) error {
	r.init()
	canRun := r.ActiveSlots() < r.Slots
	work, err := r.Client.NextWork(ctx, canRun, r.PollTimeoutS)
	if err != nil {
		return err
	}
	switch work.Kind {
	case "none", "":
		return nil
	case "merge":
		if work.Task != nil {
			return r.handleMerge(ctx, *work.Task)
		}
	case "orchestrate":
		if work.OrchestrateJob != nil {
			return r.handleOrchestrate(ctx, *work.OrchestrateJob)
		}
	case "run":
		if work.Task != nil {
			return r.handleRun(ctx, *work.Task, work.UpstreamTasks, work.UpstreamQs)
		}
	}
	return nil
}

func (r *Runner) handleOrchestrate(ctx context.Context, job model.OrchestrateJob) error {
	graph, err := r.Client.ProjectGraph(ctx, job.Project)
	if err != nil {
		return err
	}
	repoDir := filepath.Join(r.ProjectsDir, job.Project)
	suggestions, err := r.Orchestrator.Run(ctx, repoDir, graph, job)
	if err != nil {
		log.Printf("orchestrate %s failed: %v", job.Project, err)
		return r.Client.PostSuggestions(ctx, job.Project, model.SuggestionsRequest{
			JobID: job.ID,
			Error: err.Error(),
		})
	}
	return r.Client.PostSuggestions(ctx, job.Project, suggestions)
}

func (r *Runner) handleRun(ctx context.Context, task model.Task, upTasks []model.Task, upQs []model.Question) error {
	repoDir := filepath.Join(r.ProjectsDir, task.Project)
	wtPath, branch, err := PrepareWorktree(ctx, repoDir, task.ID)
	if err != nil {
		_, _ = r.Client.MarkMerged(ctx, task.ID, model.MergedRequest{OK: false, Error: err.Error()})
		return err
	}
	prompt := ComposeTaskPrompt(task, upTasks, upQs)
	session, err := r.launchClauton(ctx, wtPath, task.ID, prompt)
	if err != nil {
		_, _ = r.Client.MarkMerged(ctx, task.ID, model.MergedRequest{OK: false, Error: err.Error()})
		return err
	}
	_, err = r.Client.ClaimTask(ctx, task.ID, model.ClaimRequest{
		RunnerMachine: r.Machine,
		WorktreePath:  wtPath,
		Branch:        branch,
		TmuxSession:   session,
	})
	if errors.Is(err, ErrConflict) {
		r.tmuxKillSession(ctx, session)
		return nil
	}
	if err != nil {
		return err
	}
	r.mu.Lock()
	r.active[task.ID] = session
	r.mu.Unlock()
	return nil
}

func (r *Runner) handleMerge(ctx context.Context, task model.Task) error {
	repoDir := filepath.Join(r.ProjectsDir, task.Project)
	err := MergeAndCleanup(ctx, repoDir, task.WorktreePath, task.Branch)
	if err != nil {
		_, merr := r.Client.MarkMerged(ctx, task.ID, model.MergedRequest{OK: false, Error: err.Error()})
		r.freeSlot(task.ID)
		return merr
	}
	if task.TmuxSession != "" {
		r.tmuxKillSession(ctx, task.TmuxSession)
	}
	_, merr := r.Client.MarkMerged(ctx, task.ID, model.MergedRequest{OK: true})
	r.freeSlot(task.ID)
	return merr
}

func (r *Runner) freeSlot(taskID int64) {
	r.mu.Lock()
	delete(r.active, taskID)
	r.mu.Unlock()
}

func (r *Runner) launchClauton(ctx context.Context, worktreePath string, taskID int64, prompt string) (string, error) {
	cmd := exec.CommandContext(ctx, r.ClautonBin,
		"--unattended", "--detached",
		"-e", fmt.Sprintf("CLAUDIO_TASK_ID=%d", taskID),
		"--", prompt,
	)
	cmd.Dir = worktreePath
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("clauton failed: %v (stderr: %s)", err, strings.TrimSpace(stderr.String()))
	}
	lines := strings.Split(strings.TrimSpace(stdout.String()), "\n")
	session := strings.TrimSpace(lines[len(lines)-1])
	if session == "" {
		return "", fmt.Errorf("clauton did not print a tmux session name")
	}
	return session, nil
}

func (r *Runner) tmuxHasSession(ctx context.Context, session string) bool {
	return exec.CommandContext(ctx, r.TmuxBin, "has-session", "-t", "="+session).Run() == nil
}

func (r *Runner) tmuxKillSession(ctx context.Context, session string) {
	_ = exec.CommandContext(ctx, r.TmuxBin, "kill-session", "-t", "="+session).Run()
}

// ComposeTaskPrompt appends an Upstream Context section with all upstream task summaries
// and upstream question answers so the launched agent inherits prior decisions.
func ComposeTaskPrompt(task model.Task, upTasks []model.Task, upQs []model.Question) string {
	var b strings.Builder
	b.WriteString(strings.TrimSpace(task.Prompt))
	if len(upTasks) > 0 || len(upQs) > 0 {
		b.WriteString("\n\n## Upstream Context\n")
		for _, ut := range upTasks {
			b.WriteString(fmt.Sprintf("- **Task #%d (%s):** ", ut.ID, ut.Title))
			if ut.Summary != "" {
				b.WriteString(ut.Summary)
			} else {
				b.WriteString("completed")
			}
			b.WriteString("\n")
		}
		for _, q := range upQs {
			b.WriteString(fmt.Sprintf("- **Question #%d (%s):** %s → ", q.ID, q.Header, q.Question))
			if q.Answer != nil {
				var parts []string
				if len(q.Answer.Selected) > 0 {
					parts = append(parts, strings.Join(q.Answer.Selected, ", "))
				}
				if q.Answer.Text != "" {
					parts = append(parts, q.Answer.Text)
				}
				if q.Answer.Note != "" {
					parts = append(parts, "note: "+q.Answer.Note)
				}
				b.WriteString(strings.Join(parts, " — "))
			}
			b.WriteString("\n")
		}
	}
	b.WriteString(fmt.Sprintf("\n\nWhen finished and all changes are committed, call `complete_task` (or run `claudio done --summary \"...\" %d`).\n", task.ID))
	return b.String()
}
```

- [ ] **Step 4: Run tests and commit**

```bash
go vet ./internal/runner/... && go test -race ./internal/runner/...
git add internal/runner/runner.go internal/runner/runner_test.go
git commit -m "Add claudio-runner daemon loop, slot cap, tmux reconciliation and upstream context"
```

---

### Task 7 (`runner-cmd`, Wave 4): `cmd/claudio-runner/main.go` & `./activate`

**Repo:** `~/c/claudio` · **Depends on:** Task 6 (`runner-daemon`) · **Est. context:** ~15%
**Files:**
- Create: `cmd/claudio-runner/main.go`
- Modify: `activate`

- [ ] **Step 1: Create `cmd/claudio-runner/main.go`**

```go
// claudio-runner polls claudio-server for orchestrator, task-launch, and auto-merge jobs.
package main

import (
	"context"
	"flag"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"

	"claudio/internal/runner"
)

func main() {
	defaultURL := os.Getenv("CLAUDIO_URL")
	if defaultURL == "" {
		defaultURL = "http://192.168.1.1:4610"
	}
	defaultSlots := 3
	if s := os.Getenv("CLAUDIO_SLOTS"); s != "" {
		if n, err := strconv.Atoi(s); err == nil && n > 0 {
			defaultSlots = n
		}
	}
	defaultProjects := os.Getenv("CLAUDIO_PROJECTS_DIR")
	if defaultProjects == "" {
		home, _ := os.UserHomeDir()
		defaultProjects = filepath.Join(home, "c")
	}
	host, _ := os.Hostname()

	serverURL := flag.String("url", defaultURL, "claudio-server base URL")
	slots := flag.Int("slots", defaultSlots, "maximum concurrent running tasks")
	projectsDir := flag.String("projects-dir", defaultProjects, "directory containing <project> repos")
	machine := flag.String("machine", host, "runner machine name")
	clautoBin := flag.String("clauto", "clauto", "path to clauto executable")
	clautonBin := flag.String("clauton", "clauton", "path to clauton executable")
	modelName := flag.String("orchestrator-model", "sonnet", "model passed to clauto -p")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	r := &runner.Runner{
		Client:       runner.NewClient(*serverURL, nil),
		Orchestrator: &runner.Orchestrator{ClautoBin: *clautoBin, Model: *modelName},
		ProjectsDir:  *projectsDir,
		Machine:      *machine,
		Slots:        *slots,
		ClautonBin:   *clautonBin,
	}
	log.Printf("claudio-runner starting: machine=%s slots=%d projects=%s server=%s", *machine, *slots, *projectsDir, *serverURL)
	if err := r.Run(ctx); err != nil && ctx.Err() == nil {
		log.Fatalf("claudio-runner exited: %v", err)
	}
}
```

- [ ] **Step 2: Update `activate` to also build `claudio-runner` atomically**

```sh
if command -v go >/dev/null 2>&1; then
	mkdir -p "$HOME/.local/bin" &&
		go build -o "$HOME/.local/bin/claudio-proxy.new" ./cmd/claudio-proxy &&
		mv "$HOME/.local/bin/claudio-proxy.new" "$HOME/.local/bin/claudio-proxy" &&
		go build -o "$HOME/.local/bin/claudio.new" ./cmd/claudio &&
		mv "$HOME/.local/bin/claudio.new" "$HOME/.local/bin/claudio" &&
		go build -o "$HOME/.local/bin/claudio-runner.new" ./cmd/claudio-runner &&
		mv "$HOME/.local/bin/claudio-runner.new" "$HOME/.local/bin/claudio-runner" || exit 1
fi
```

- [ ] **Step 3: Verify build, `shellcheck`, and commit**

```bash
go vet ./... && shellcheck activate && ./activate && ~/.local/bin/claudio-runner -h || true
git add cmd/claudio-runner activate
git commit -m "Add claudio-runner CLI entrypoint and build in activate"
```

---

### Task 8 (`final-verify`, Wave 5): M6 integration verification

**Repo:** `~/c/claudio` & `~/c/agents-configs` · **Depends on:** Tasks 1–7 · **Est. context:** ~10%

- [ ] **Step 1: Run full Go vet + uncached race tests**

```bash
cd ~/c/claudio && go vet ./... && go test -count=1 -race ./...
```

Expected: all packages pass with `-race`.

- [ ] **Step 2: Verify binaries and skills**

```bash
ls -l ~/.local/bin/claudio-runner ~/.local/bin/claudio ~/.local/bin/claudio-proxy
git -C ~/c/agents-configs log -n 2 --oneline
```

Expected: all three binaries exist in `~/.local/bin/` and `~/c/agents-configs` has the skill integration commit.
