# Dark Factory Task Queue — M5 (Server Graph API, `claude-menu` CLI, Proxy Tools & `claudio` CLI) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use subagent-driven-development (recommended) or executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Build the server, proxy, CLI, and `claude-menu` foundation for Claudio's project task queue and dependency graph: `claude-menu` supports headless `-p` and detached `clauton`, `claudio-server` stores tasks + first-class question dependencies with cycle checks and runner long-polling, `claudio-proxy` exposes `complete_task` and `orchestrate_project`, and the `claudio` CLI supports `claudio done` and `claudio add`.

**Architecture:**
- **`~/c/claude-menu`**: Patch `claude-menu.zsh` so `-p`/`--print` implies `--no-tmux`, `--detached` skips `tmux attach` and prints the session name, `-e KEY=VAL` forwards env vars via `env(1)`, and `--unattended` works from any arg position; add thin executable shims `bin/clauto` and `bin/clauton`.
- **`claudio-server`** (`internal/model`, `internal/store`, `internal/api`): Extend the existing SQLite DB (`data/claudio.db`) with `tasks`, `task_dependencies`, `orchestrate_jobs`, and `questions.task_id`. Expose project graph, task CRUD, cycle-checked dependency edges, runner long-poll (`/api/runner/next` in its own `runner.go`), and WebSocket events on the existing `/ws`.
- **`claudio-proxy` & `claudio` CLI**: Read `CLAUDIO_TASK_ID` in `claudio-proxy` to link mid-run questions to tasks, add `complete_task` and `orchestrate_project` MCP tools, and build `cmd/claudio` (`claudio done`, `claudio add`) via `./activate`.

**Tech Stack:** Go 1.27 (`net/http`, `modernc.org/sqlite`, `github.com/modelcontextprotocol/go-sdk`, `github.com/coder/websocket`), Zsh (`claude-menu.zsh`).

**Spec:** `docs/superpowers/specs/2026-12-20-task-queue-dependency-graph-design.md` (approved 2026-12-20).
**Scope:** Milestone M5 only, decomposed by the Sonnet orchestrator PoC into 9 tasks (≤40% context window each) and 12 dependency edges across 6 waves (up to 3x parallel). M6 (`claudio-runner`, orchestrator, skill updates) and M7 (native SwiftUI `SwiftDagre` + `GraphView`) each have their own milestone plans.

---

## Execution DAG (Waves & Dependencies)

| Wave | Task ID | Repo | Seam | Est. Ctx | Depends On |
|---|---|---|---|---|---|
| 1 | Task 1 (`claude-menu-flags`) | `claude-menu` | External CLI repo | ~35% | — |
| 1 | Task 2 (`model-contract`) | `claudio` | Shared model contract | ~15% | — |
| 2 | Task 3 (`store-core`) | `claudio` | SQLite store core | ~40% | `model-contract` |
| 3 | Task 4 (`store-flow`) | `claudio` | SQLite store runner/graph queries | ~40% | `store-core` |
| 4 | Task 5 (`api-tasks`) | `claudio` | HTTP/WebSocket API CRUD | ~35% | `store-core`, `store-flow` |
| 5 | Task 6 (`api-runner`) | `claudio` | Runner work feed | ~20% | `api-tasks` |
| 5 | Task 7 (`proxy-tools`) | `claudio` | MCP proxy | ~30% | `api-tasks` |
| 5 | Task 8 (`claudio-cli`) | `claudio` | CLI binary | ~20% | `model-contract`, `api-tasks` |
| 6 | Task 9 (`final-verify`) | `claudio` | Integration verification | ~10% | `api-runner`, `proxy-tools`, `claudio-cli`, `claude-menu-flags` |

---

## File Map

| Path | Responsibility |
|---|---|
| `~/c/claude-menu/claude-menu.zsh` | Parse `--unattended` anywhere, auto `--no-tmux` on `-p`/`--print`, add `--detached` and `-e KEY=VAL` |
| `~/c/claude-menu/bin/clauto`, `~/c/claude-menu/bin/clauton` | Executable shims on `$PATH` (symlinked into `~/.local/bin`) |
| `~/c/claude-menu/tests/flags_test.zsh` | Automated tests for `-p`, `--detached`, `-e`, and `--unattended` |
| `internal/model/model.go` | Shared types for tasks, dependencies, unified graph nodes/edges, runner work, and WebSocket events |
| `internal/store/store.go` | Add `task_id` column migration hook and persist `req.TaskID` in `Ask` |
| `internal/store/tasks.go` | SQLite schema & queries for `tasks`, `task_dependencies`, `orchestrate_jobs`, cycle DFS, readiness, atomic claim, suggestions |
| `internal/store/tasks_test.go` | Unit tests for core CRUD/cycle checks (Task 3) and flow/readiness/graph/suggestions (Task 4) |
| `internal/api/api.go` | Register task/graph routes (Task 5) and runner route (Task 6) on `Server.Handler()` |
| `internal/api/tasks.go`, `internal/api/tasks_test.go` | HTTP handlers & tests for projects, graph, tasks, dependencies, orchestrate, suggestions, claim/complete/merged |
| `internal/api/runner.go`, `internal/api/runner_test.go` | Long-polled `GET /api/runner/next` (priority: merge > orchestrate > run; `can_run=0`) & tests |
| `internal/proxy/client.go`, `internal/proxy/tools.go`, `internal/proxy/proxy_test.go` | Pass `TaskID` in `Ask`; add `complete_task` and `orchestrate_project` MCP tools + tests |
| `cmd/claudio-proxy/main.go` | Read `CLAUDIO_TASK_ID` from env into `proxy.Client` |
| `cmd/claudio/main.go`, `cmd/claudio/main_test.go` | CLI binary (`claudio done`, `claudio add`) + `httptest` unit tests |
| `activate` | Build both `claudio-proxy` and `claudio` atomically into `~/.local/bin` |

Run all Go commands from `/home/grillermo/c/claudio`.

---

### Task 1 (`claude-menu-flags`, Wave 1): Patch `~/c/claude-menu` for `-p`, `--detached`, `-e`, and `--unattended`

**Repo:** `~/c/claude-menu` · **Depends on:** none · **Est. context:** ~35%
**Files:**
- Modify: `~/c/claude-menu/claude-menu.zsh:87-168,272-292`
- Create: `~/c/claude-menu/bin/clauto`, `~/c/claude-menu/bin/clauton`, `~/c/claude-menu/tests/flags_test.zsh`

- [ ] **Step 1: Write the failing zsh test `~/c/claude-menu/tests/flags_test.zsh`**

```zsh
#!/usr/bin/env zsh
set -euo pipefail

REPO_DIR="${0:A:h:h}"
TMP_BIN=$(mktemp -d)
trap 'rm -rf "$TMP_BIN"' EXIT

# Stub cswap and tmux to record their exact argv without touching real sessions.
cat > "$TMP_BIN/cswap" <<'EOF'
#!/bin/sh
printf 'CSWAP:%s\n' "$*"
EOF
cat > "$TMP_BIN/tmux" <<'EOF'
#!/bin/sh
if [ "$1" = "has-session" ]; then
  exit 1
fi
printf 'TMUX:%s\n' "$*"
EOF
chmod +x "$TMP_BIN/cswap" "$TMP_BIN/tmux"

export PATH="$TMP_BIN:$PATH"
unset TMUX TMUX_PANE
source "$REPO_DIR/claude-menu.zsh"

# Stub _claude_menu_build and claude-menu picker.
_claude_menu_build() { return 0; }
_claude_pretrust() { return 0; }
cat > "$TMP_BIN/fake-picker" <<'EOF'
#!/bin/sh
printf 'PICKER:%s\n' "$*" >&2
printf 'test@example.com\n'
EOF
chmod +x "$TMP_BIN/fake-picker"
_CLAUDE_MENU_DIR="$TMP_BIN"
ln -sf "$TMP_BIN/fake-picker" "$TMP_BIN/claude-menu"

# 1. clauto -p must NOT call tmux and must forward -p and -e env vars.
out=$(clauto --unattended -e CLAUDIO_TASK_ID=7 -p --model sonnet "hello" 2>"$TMP_BIN/err1")
[[ "$out" == *"CSWAP:run test@example.com -- --dangerously-skip-permissions -p --model sonnet hello"* ]] || {
  print -u2 "FAIL test 1 stdout: $out"
  exit 1
}
grep -q 'PICKER:--auto --unattended' "$TMP_BIN/err1" || {
  print -u2 "FAIL test 1 picker flags: $(cat "$TMP_BIN/err1")"
  exit 1
}

# 2. clauton --unattended --detached -e KEY=VAL must NOT call tmux attach, must print session name,
#    and must pass --unattended to picker even though clauton prepends --new-session.
out=$(clauton --unattended --detached -e CLAUDIO_TASK_ID=42 "do work" 2>"$TMP_BIN/err2")
[[ "$out" != *"TMUX:attach"* ]] || { print -u2 "FAIL test 2 attached: $out"; exit 1; }
[[ "$out" == *"TMUX:new-session -d -s "* ]] || { print -u2 "FAIL test 2 no new-session: $out"; exit 1; }
[[ "$out" == *"CLAUDIO_TASK_ID=42"* ]] || { print -u2 "FAIL test 2 missing env: $out"; exit 1; }
last_line="${out##*$'\n'}"
[[ "$last_line" == claude-* ]] || { print -u2 "FAIL test 2 expected session name on last line, got: $last_line"; exit 1; }
grep -q 'PICKER:--auto --unattended' "$TMP_BIN/err2" || {
  print -u2 "FAIL test 2 picker flags: $(cat "$TMP_BIN/err2")"
  exit 1
}

print "PASS"
```

- [ ] **Step 2: Run the test to see it fail**

```bash
chmod +x ~/c/claude-menu/tests/flags_test.zsh && zsh ~/c/claude-menu/tests/flags_test.zsh
```

Expected: FAIL (because `-p` still calls `tmux`, `--detached` / `-e` are unknown, and `clauton --unattended` drops `--unattended`).

- [ ] **Step 3: Patch `~/c/claude-menu/claude-menu.zsh`**

Update `_run_claude_cswap` (lines 87–168) to parse `--detached`, `-e KEY=VAL`, and auto-disable tmux on `-p` / `--print`:

```zsh
  # --no-tmux, --new-session, --detached and -e KEY=VAL are ours, not claude's —
  # strip them before anything is forwarded. -p/--print implies --no-tmux.
  # So is --dangerously-skip-permissions, which we add ourselves.
  local -a rest=() extra_env=()
  local use_tmux=1 new_session=0 detached=0
  while (( $# )); do
    case $1 in
      --no-tmux) use_tmux=0 ;;
      --new-session) new_session=1 ;;
      --detached) detached=1 ;;
      -e|--env)
        shift
        (( $# )) && extra_env+=("$1")
        ;;
      -e=*|--env=*)
        extra_env+=("${1#*=}")
        ;;
      -p|--print)
        use_tmux=0
        rest+=("$1")
        ;;
      --dangerously-skip-permissions) ;;
      *) rest+=("$1") ;;
    esac
    shift
  done
  set -- "${rest[@]}"

  # An empty profile means the default ~/.claude login, no cswap at all.
  # Every launch turns on Claude Code's experimental code mode. It goes through
  # env(1) as part of the command, not an export: a tmux session runs with the
  # tmux server's environment, not this shell's.
  local -a cmd=(env CLAUDE_CODE_EXPERIMENTAL_CODE_MODE=1 "${extra_env[@]}")
```

And at the bottom of `_run_claude_cswap` (replacing lines 162–167):

```zsh
  if (( detached )); then
    print -r -- "$session_name"
    return 0
  fi

  # Inside tmux, move this client over; attaching would nest.
  if [[ -n $TMUX ]]; then
    tmux switch-client -t "=$session_name"
  else
    command tmux attach -t "=$session_name"
  fi
```

And update `claude()` (lines 272–286) so `--unattended` is extracted from anywhere in `$@`:

```zsh
claude() {
  # --auto, --last and --unattended are ours: drop them wherever they are.
  # --last is --auto plus claude's own --continue (the newest conversation in this directory).
  local -a auto=()
  if (( ${@[(I)--auto]} )); then
    auto+=(--auto)
    set -- "${@:#--auto}"
  fi
  if (( ${@[(I)--last]} )); then
    auto=(--auto)
    set -- "${@:#--last}"
    _claude_resumes "$@" || set -- "$@" --continue
  fi
  if (( ${@[(I)--unattended]} )); then
    auto+=(--unattended)
    set -- "${@:#--unattended}"
  fi
  _claude_menu "${auto[@]}" "$@"
}
```

- [ ] **Step 4: Add executable shims `~/c/claude-menu/bin/clauto` and `~/c/claude-menu/bin/clauton`**

`~/c/claude-menu/bin/clauto` (mode 755):

```zsh
#!/usr/bin/env zsh
set -euo pipefail
source "${0:A:h:h}/claude-menu.zsh"
clauto "$@"
```

`~/c/claude-menu/bin/clauton` (mode 755):

```zsh
#!/usr/bin/env zsh
set -euo pipefail
source "${0:A:h:h}/claude-menu.zsh"
clauton "$@"
```

Symlink them into `~/.local/bin`:

```bash
chmod +x ~/c/claude-menu/bin/clauto ~/c/claude-menu/bin/clauton
mkdir -p ~/.local/bin
ln -sf ~/c/claude-menu/bin/clauto ~/.local/bin/clauto
ln -sf ~/c/claude-menu/bin/clauton ~/.local/bin/clauton
```

- [ ] **Step 5: Run the zsh tests**

```bash
zsh ~/c/claude-menu/tests/flags_test.zsh
```

Expected: `PASS`.

- [ ] **Step 6: Commit in `~/c/claude-menu`**

```bash
cd ~/c/claude-menu
git add claude-menu.zsh bin/clauto bin/clauton tests/flags_test.zsh
git commit -m "Support -p, --detached, -e and order-independent --unattended in clauto/clauton"
```

---

### Task 2 (`model-contract`, Wave 1): Shared model types for tasks, graph & runner

**Repo:** `~/c/claudio` · **Depends on:** none · **Est. context:** ~15%
**Files:**
- Modify: `internal/model/model.go`

- [ ] **Step 1: Update `Question`, `AskRequest`, `Event`, and append task/graph/runner types in `internal/model/model.go`**

```go
// Question is a stored card.
type Question struct {
	ID          int64      `json:"id"`
	SessionID   string     `json:"session_id"`
	TaskID      *int64     `json:"task_id,omitempty"`
	Machine     string     `json:"machine"`
	Cwd         string     `json:"cwd"`
	Project     string     `json:"project"`
	Question    string     `json:"question"`
	Header      string     `json:"header"`
	Options     []Option   `json:"options"`
	MultiSelect bool       `json:"multi_select"`
	Summary     string     `json:"summary"`
	Attention   string     `json:"attention"`
	Status      string     `json:"status"` // "open" or "answered"
	Stale       bool       `json:"stale"`  // session sent no heartbeat for StaleAfter
	Answer      *Answer    `json:"answer,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
	AnsweredAt  *time.Time `json:"answered_at,omitempty"`
}

// AskRequest is the body of POST /api/questions.
type AskRequest struct {
	Session   Session         `json:"session"`
	TaskID    *int64          `json:"task_id,omitempty"`
	Summary   string          `json:"summary"`
	Attention string          `json:"attention"`
	Questions []QuestionInput `json:"questions"`
}

// Event is pushed to app clients over the WebSocket.
type Event struct {
	Type       string      `json:"type"` // question.{created,updated}, task.{created,updated}, dependency.{created,deleted}
	Question   *Question   `json:"question,omitempty"`
	Task       *Task       `json:"task,omitempty"`
	Dependency *Dependency `json:"dependency,omitempty"`
}
```

Append to `internal/model/model.go`:

```go
const (
	TaskStatusDraft       = "draft"
	TaskStatusQueued      = "queued"
	TaskStatusRunning     = "running"
	TaskStatusCompleting  = "completing"
	TaskStatusDone        = "done"
	TaskStatusNeedsReview = "needs_review"
	TaskStatusCancelled   = "cancelled"

	DepKindTask     = "task"
	DepKindQuestion = "question"

	DepSourceOrchestrator = "orchestrator"
	DepSourceUser         = "user"
)

// Task is a queued or running prompt for a project.
type Task struct {
	ID                 int64      `json:"id"`
	Project            string     `json:"project"`
	Title              string     `json:"title"`
	Prompt             string     `json:"prompt"`
	Status             string     `json:"status"`
	WaitingForAnswer   bool       `json:"waiting_for_answer"`
	OrchestratorNeeded bool       `json:"orchestrator_needed"`
	OrchestratorError  string     `json:"orchestrator_error,omitempty"`
	RunnerMachine      string     `json:"runner_machine,omitempty"`
	WorktreePath       string     `json:"worktree_path,omitempty"`
	Branch             string     `json:"branch,omitempty"`
	TmuxSession        string     `json:"tmux_session,omitempty"`
	Summary            string     `json:"summary,omitempty"`
	Error              string     `json:"error,omitempty"`
	CreatedAt          time.Time  `json:"created_at"`
	StartedAt          *time.Time `json:"started_at,omitempty"`
	CompletedAt        *time.Time `json:"completed_at,omitempty"`
}

// Dependency is a directed edge (dep_kind, dep_id) -> task_id.
type Dependency struct {
	ID        int64     `json:"id"`
	TaskID    int64     `json:"task_id"`
	DepKind   string    `json:"dep_kind"` // "task" or "question"
	DepID     int64     `json:"dep_id"`
	Source    string    `json:"source"` // "orchestrator" or "user"
	Reason    string    `json:"reason,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

// GraphNode is a first-class node on a project's dependency graph (task or question).
type GraphNode struct {
	Kind     string    `json:"kind"` // "task" or "question"
	ID       int64     `json:"id"`
	Task     *Task     `json:"task,omitempty"`
	Question *Question `json:"question,omitempty"`
}

// GraphEdge is a directed edge on a project's dependency graph.
type GraphEdge struct {
	ID       int64  `json:"id,omitempty"` // 0 for derived asking_task -> question links
	FromKind string `json:"from_kind"`    // "task" or "question"
	FromID   int64  `json:"from_id"`
	ToKind   string `json:"to_kind"` // "task" or "question"
	ToID     int64  `json:"to_id"`
	Source   string `json:"source"` // "orchestrator", "user", or "asked_by"
	Reason   string `json:"reason,omitempty"`
}

// ProjectSummary lists counts for one project on the Projects tab.
type ProjectSummary struct {
	Project          string `json:"project"`
	Draft            int    `json:"draft"`
	Queued           int    `json:"queued"`
	Running          int    `json:"running"`
	WaitingForAnswer int    `json:"waiting_for_answer"`
	NeedsReview      int    `json:"needs_review"`
	OpenQuestions    int    `json:"open_questions"`
}

// ProjectGraph is the response of GET /api/projects/{project}/graph.
type ProjectGraph struct {
	Project string      `json:"project"`
	Nodes   []GraphNode `json:"nodes"`
	Edges   []GraphEdge `json:"edges"`
}

// CreateTaskRequest is the body of POST /api/tasks.
type CreateTaskRequest struct {
	Project string `json:"project"`
	Title   string `json:"title,omitempty"`
	Prompt  string `json:"prompt"`
}

// UpdateTaskRequest is the body of PATCH /api/tasks/{id}.
type UpdateTaskRequest struct {
	Title  *string `json:"title,omitempty"`
	Prompt *string `json:"prompt,omitempty"`
	Status *string `json:"status,omitempty"`
}

// AddDependencyRequest is the body of POST /api/tasks/{id}/dependencies.
type AddDependencyRequest struct {
	DepKind string `json:"dep_kind"` // "task" or "question"
	DepID   int64  `json:"dep_id"`
	Source  string `json:"source,omitempty"`
	Reason  string `json:"reason,omitempty"`
}

// OrchestrateRequest is the body of POST /api/projects/{project}/orchestrate.
type OrchestrateRequest struct {
	DocumentPath string `json:"document_path,omitempty"`
	Summary      string `json:"summary,omitempty"`
}

// OrchestrateJob is a queued orchestrator run for claudio-runner.
type OrchestrateJob struct {
	ID           int64     `json:"id"`
	Project      string    `json:"project"`
	DocumentPath string    `json:"document_path,omitempty"`
	Summary      string    `json:"summary,omitempty"`
	CreatedAt    time.Time `json:"created_at"`
}

// SuggestedTask is a new draft task created by the orchestrator when splitting a plan/prompt.
type SuggestedTask struct {
	ClientID string `json:"client_id"`
	Title    string `json:"title"`
	Prompt   string `json:"prompt"`
}

// SuggestedEdge connects either new client_ids or existing task/question IDs.
type SuggestedEdge struct {
	FromKind     string `json:"from_kind"` // "task" or "question"
	FromID       int64  `json:"from_id,omitempty"`
	FromClientID string `json:"from_client_id,omitempty"`
	ToID         int64  `json:"to_id,omitempty"`
	ToClientID   string `json:"to_client_id,omitempty"`
	Reason       string `json:"reason,omitempty"`
}

// SuggestionsRequest is the body of POST /api/projects/{project}/suggestions.
type SuggestionsRequest struct {
	JobID         int64            `json:"job_id,omitempty"`
	ReplaceTaskID *int64           `json:"replace_task_id,omitempty"`
	NewTasks      []SuggestedTask  `json:"new_tasks,omitempty"`
	Edges         []SuggestedEdge  `json:"edges,omitempty"`
	Titles        map[int64]string `json:"titles,omitempty"`
	Error         string           `json:"error,omitempty"`
}

// ClaimRequest is the body of POST /api/tasks/{id}/claim.
type ClaimRequest struct {
	RunnerMachine string `json:"runner_machine"`
	WorktreePath  string `json:"worktree_path"`
	Branch        string `json:"branch"`
	TmuxSession   string `json:"tmux_session"`
}

// CompleteRequest is the body of POST /api/tasks/{id}/complete.
type CompleteRequest struct {
	Summary string `json:"summary,omitempty"`
}

// MergedRequest is the body of POST /api/tasks/{id}/merged.
type MergedRequest struct {
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

// RunnerWork is returned by GET /api/runner/next.
type RunnerWork struct {
	Kind           string          `json:"kind"` // "none", "orchestrate", "merge", "run"
	OrchestrateJob *OrchestrateJob `json:"orchestrate_job,omitempty"`
	Task           *Task           `json:"task,omitempty"`
	UpstreamTasks  []Task          `json:"upstream_tasks,omitempty"`
	UpstreamQs     []Question      `json:"upstream_questions,omitempty"`
}
```

- [ ] **Step 2: Verify compilation and existing tests**

```bash
go vet ./... && go test -race ./...
```

Expected: all existing packages pass.

- [ ] **Step 3: Commit**

```bash
git add internal/model/model.go
git commit -m "Add task queue, dependency graph and runner types to model"
```

---

### Task 3 (`store-core`, Wave 2): SQLite schema, migration, task CRUD, dependencies & cycle DFS (TDD)

**Repo:** `~/c/claudio` · **Depends on:** Task 2 (`model-contract`) · **Est. context:** ~40%
**Files:**
- Modify: `internal/store/store.go`
- Create: `internal/store/tasks.go`, `internal/store/tasks_test.go`

- [ ] **Step 1: Write failing core tests in `internal/store/tasks_test.go`**

```go
package store

import (
	"errors"
	"testing"

	"claudio/internal/model"
)

func TestCreateUpdateTaskAndQuestionTaskID(t *testing.T) {
	s, _ := newStore(t)
	task, err := s.CreateTask(model.CreateTaskRequest{Project: "claudio", Prompt: "Build the graph"})
	if err != nil {
		t.Fatal(err)
	}
	if task.Status != model.TaskStatusDraft || !task.OrchestratorNeeded || task.Title != "Build the graph" {
		t.Fatalf("unexpected draft task: %+v", task)
	}
	queued := model.TaskStatusQueued
	updated, err := s.UpdateTask(task.ID, model.UpdateTaskRequest{Status: &queued})
	if err != nil || updated.Status != model.TaskStatusQueued {
		t.Fatalf("update failed: %+v, %v", updated, err)
	}
	qs, _, err := s.Ask(model.AskRequest{
		Session:   model.Session{ID: "s1", Machine: "pc", Cwd: "/home/u/c/claudio"},
		TaskID:    &task.ID,
		Summary:   "test link",
		Questions: []model.QuestionInput{{Question: "Proceed?", Header: "Go", Options: []model.Option{{Label: "Yes"}, {Label: "No"}}}},
	})
	if err != nil || qs[0].TaskID == nil || *qs[0].TaskID != task.ID {
		t.Fatalf("expected task_id=%d on question, got %+v, %v", task.ID, qs, err)
	}
}

func TestCycleDetection(t *testing.T) {
	s, _ := newStore(t)
	a, _ := s.CreateTask(model.CreateTaskRequest{Project: "claudio", Title: "A", Prompt: "a"})
	b, _ := s.CreateTask(model.CreateTaskRequest{Project: "claudio", Title: "B", Prompt: "b"})
	c, _ := s.CreateTask(model.CreateTaskRequest{Project: "claudio", Title: "C", Prompt: "c"})
	if _, err := s.AddDependency(b.ID, model.AddDependencyRequest{DepKind: model.DepKindTask, DepID: a.ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddDependency(c.ID, model.AddDependencyRequest{DepKind: model.DepKindTask, DepID: b.ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddDependency(a.ID, model.AddDependencyRequest{DepKind: model.DepKindTask, DepID: c.ID}); !errors.Is(err, ErrCycle) {
		t.Fatalf("want ErrCycle, got %v", err)
	}
}
```

- [ ] **Step 2: Run store tests to verify failure**

```bash
go test ./internal/store/...
```

Expected: compile error (`s.CreateTask undefined`, etc.).

- [ ] **Step 3: Update `internal/store/store.go` for `questions.task_id` and `migrateTasks()`**

In `internal/store/store.go`:
1. In `Open()`, construct `s := &Store{db: db, Now: time.Now}` and call `if err := s.migrateTasks(); err != nil { db.Close(); return nil, err }` before returning `s, nil`.
2. In `Ask()`, include `task_id` in `INSERT INTO questions(session_id, task_id, machine, cwd, ...)` passing `req.TaskID`.
3. In `query()`, select `q.task_id` into `var taskID sql.NullInt64` and set `if taskID.Valid { id := taskID.Int64; q.TaskID = &id }`.

- [ ] **Step 4: Write `internal/store/tasks.go` (schema, migration, CRUD, `AddDependency` + DFS `wouldCycle`, `DeleteDependency`, `queryTasks`)**

```go
package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"claudio/internal/model"
)

var (
	ErrCycle          = errors.New("dependency would create a cycle")
	ErrAlreadyClaimed = errors.New("task already claimed")
	ErrInvalidTask    = errors.New("invalid task")
)

const taskSchema = `
CREATE TABLE IF NOT EXISTS tasks (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	project TEXT NOT NULL,
	title TEXT NOT NULL,
	prompt TEXT NOT NULL,
	status TEXT NOT NULL,
	orchestrator_needed INTEGER NOT NULL DEFAULT 1,
	orchestrator_error TEXT NOT NULL DEFAULT '',
	runner_machine TEXT NOT NULL DEFAULT '',
	worktree_path TEXT NOT NULL DEFAULT '',
	branch TEXT NOT NULL DEFAULT '',
	tmux_session TEXT NOT NULL DEFAULT '',
	summary TEXT NOT NULL DEFAULT '',
	error TEXT NOT NULL DEFAULT '',
	created_at INTEGER NOT NULL,
	started_at INTEGER,
	completed_at INTEGER
);
CREATE INDEX IF NOT EXISTS tasks_project_status ON tasks(project, status);

CREATE TABLE IF NOT EXISTS task_dependencies (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	task_id INTEGER NOT NULL,
	dep_kind TEXT NOT NULL,
	dep_id INTEGER NOT NULL,
	source TEXT NOT NULL,
	reason TEXT NOT NULL DEFAULT '',
	created_at INTEGER NOT NULL,
	UNIQUE(task_id, dep_kind, dep_id)
);
CREATE INDEX IF NOT EXISTS task_deps_task ON task_dependencies(task_id);

CREATE TABLE IF NOT EXISTS orchestrate_jobs (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	project TEXT NOT NULL,
	document_path TEXT NOT NULL DEFAULT '',
	summary TEXT NOT NULL DEFAULT '',
	created_at INTEGER NOT NULL
);
`

func (s *Store) migrateTasks() error {
	if _, err := s.db.Exec(taskSchema); err != nil {
		return fmt.Errorf("task schema: %w", err)
	}
	var hasTaskID bool
	rows, err := s.db.Query(`PRAGMA table_info(questions)`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var cid int
		var name, typ string
		var notnull int
		var dflt sql.NullString
		var pk int
		if err := rows.Scan(&cid, &name, &typ, &notnull, &dflt, &pk); err != nil {
			return err
		}
		if name == "task_id" {
			hasTaskID = true
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if !hasTaskID {
		if _, err := s.db.Exec(`ALTER TABLE questions ADD COLUMN task_id INTEGER`); err != nil {
			return fmt.Errorf("add questions.task_id: %w", err)
		}
	}
	return nil
}

// CreateTask inserts a draft task and flags it for orchestrator review.
func (s *Store) CreateTask(req model.CreateTaskRequest) (model.Task, error) {
	req.Project = strings.TrimSpace(req.Project)
	req.Prompt = strings.TrimSpace(req.Prompt)
	req.Title = strings.TrimSpace(req.Title)
	if req.Project == "" || req.Prompt == "" {
		return model.Task{}, fmt.Errorf("%w: project and prompt required", ErrInvalidTask)
	}
	if req.Title == "" {
		req.Title = defaultTitle(req.Prompt)
	}
	now := s.Now().UnixMilli()
	res, err := s.db.Exec(`INSERT INTO tasks(project, title, prompt, status, orchestrator_needed, created_at)
		VALUES(?,?,?,?,1,?)`, req.Project, req.Title, req.Prompt, model.TaskStatusDraft, now)
	if err != nil {
		return model.Task{}, err
	}
	id, _ := res.LastInsertId()
	return s.GetTask(id)
}

func defaultTitle(prompt string) string {
	line := strings.Split(strings.TrimSpace(prompt), "\n")[0]
	if len(line) > 60 {
		return line[:57] + "..."
	}
	return line
}

// GetTask fetches one task by ID with WaitingForAnswer computed.
func (s *Store) GetTask(id int64) (model.Task, error) {
	ts, err := s.queryTasks(`WHERE t.id=?`, id)
	if err != nil {
		return model.Task{}, err
	}
	if len(ts) == 0 {
		return model.Task{}, ErrNotFound
	}
	return ts[0], nil
}

// UpdateTask edits title, prompt, or status on a task.
func (s *Store) UpdateTask(id int64, req model.UpdateTaskRequest) (model.Task, error) {
	cur, err := s.GetTask(id)
	if err != nil {
		return model.Task{}, err
	}
	title := cur.Title
	if req.Title != nil {
		title = strings.TrimSpace(*req.Title)
	}
	prompt := cur.Prompt
	if req.Prompt != nil {
		prompt = strings.TrimSpace(*req.Prompt)
	}
	status := cur.Status
	if req.Status != nil {
		status = *req.Status
		switch status {
		case model.TaskStatusDraft, model.TaskStatusQueued, model.TaskStatusDone, model.TaskStatusNeedsReview, model.TaskStatusCancelled:
		default:
			return model.Task{}, fmt.Errorf("%w: invalid status %q", ErrInvalidTask, status)
		}
	}
	var completedAt any
	if status == model.TaskStatusDone && cur.CompletedAt == nil {
		completedAt = s.Now().UnixMilli()
	} else if cur.CompletedAt != nil {
		completedAt = cur.CompletedAt.UnixMilli()
	}
	_, err = s.db.Exec(`UPDATE tasks SET title=?, prompt=?, status=?, completed_at=? WHERE id=?`,
		title, prompt, status, completedAt, id)
	if err != nil {
		return model.Task{}, err
	}
	return s.GetTask(id)
}

// AddDependency adds a directed edge (dep_kind, dep_id) -> task_id after checking for cycles.
func (s *Store) AddDependency(taskID int64, req model.AddDependencyRequest) (model.Dependency, error) {
	if _, err := s.GetTask(taskID); err != nil {
		return model.Dependency{}, err
	}
	if req.DepKind != model.DepKindTask && req.DepKind != model.DepKindQuestion {
		return model.Dependency{}, fmt.Errorf("%w: dep_kind must be task or question", ErrInvalidTask)
	}
	if req.DepKind == model.DepKindTask {
		if req.DepID == taskID {
			return model.Dependency{}, ErrCycle
		}
		if _, err := s.GetTask(req.DepID); err != nil {
			return model.Dependency{}, err
		}
		cyclic, err := s.wouldCycle(taskID, req.DepID)
		if err != nil {
			return model.Dependency{}, err
		}
		if cyclic {
			return model.Dependency{}, ErrCycle
		}
	} else {
		qs, err := s.Get([]int64{req.DepID})
		if err != nil {
			return model.Dependency{}, err
		}
		if len(qs) == 0 {
			return model.Dependency{}, ErrNotFound
		}
	}
	source := req.Source
	if source != model.DepSourceOrchestrator {
		source = model.DepSourceUser
	}
	now := s.Now().UnixMilli()
	res, err := s.db.Exec(`INSERT OR IGNORE INTO task_dependencies(task_id, dep_kind, dep_id, source, reason, created_at)
		VALUES(?,?,?,?,?,?)`, taskID, req.DepKind, req.DepID, source, req.Reason, now)
	if err != nil {
		return model.Dependency{}, err
	}
	id, _ := res.LastInsertId()
	if id == 0 {
		_ = s.db.QueryRow(`SELECT id FROM task_dependencies WHERE task_id=? AND dep_kind=? AND dep_id=?`,
			taskID, req.DepKind, req.DepID).Scan(&id)
	}
	return model.Dependency{
		ID: id, TaskID: taskID, DepKind: req.DepKind, DepID: req.DepID,
		Source: source, Reason: req.Reason, CreatedAt: time.UnixMilli(now),
	}, nil
}

// wouldCycle reports whether adding depID -> taskID creates a cycle (i.e. taskID can already reach depID).
func (s *Store) wouldCycle(taskID, depID int64) (bool, error) {
	rows, err := s.db.Query(`SELECT dep_id, task_id FROM task_dependencies WHERE dep_kind='task'`)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	adj := map[int64][]int64{}
	for rows.Next() {
		var from, to int64
		if err := rows.Scan(&from, &to); err != nil {
			return false, err
		}
		adj[from] = append(adj[from], to)
	}
	if err := rows.Err(); err != nil {
		return false, err
	}
	seen := map[int64]bool{}
	stack := []int64{taskID}
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if n == depID {
			return true, nil
		}
		if seen[n] {
			continue
		}
		seen[n] = true
		stack = append(stack, adj[n]...)
	}
	return false, nil
}

// DeleteDependency removes one edge by id and returns it.
func (s *Store) DeleteDependency(id int64) (model.Dependency, error) {
	var d model.Dependency
	var created int64
	err := s.db.QueryRow(`SELECT id, task_id, dep_kind, dep_id, source, reason, created_at FROM task_dependencies WHERE id=?`, id).
		Scan(&d.ID, &d.TaskID, &d.DepKind, &d.DepID, &d.Source, &d.Reason, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return model.Dependency{}, ErrNotFound
	}
	if err != nil {
		return model.Dependency{}, err
	}
	d.CreatedAt = time.UnixMilli(created)
	if _, err := s.db.Exec(`DELETE FROM task_dependencies WHERE id=?`, id); err != nil {
		return model.Dependency{}, err
	}
	return d, nil
}

func (s *Store) queryTasks(where string, args ...any) ([]model.Task, error) {
	rows, err := s.db.Query(`SELECT t.id, t.project, t.title, t.prompt, t.status, t.orchestrator_needed,
		t.orchestrator_error, t.runner_machine, t.worktree_path, t.branch, t.tmux_session,
		t.summary, t.error, t.created_at, t.started_at, t.completed_at,
		EXISTS(SELECT 1 FROM questions q WHERE q.task_id=t.id AND q.status='open')
		FROM tasks t `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Task
	for rows.Next() {
		var t model.Task
		var created int64
		var started, completed sql.NullInt64
		var waiting bool
		if err := rows.Scan(&t.ID, &t.Project, &t.Title, &t.Prompt, &t.Status, &t.OrchestratorNeeded,
			&t.OrchestratorError, &t.RunnerMachine, &t.WorktreePath, &t.Branch, &t.TmuxSession,
			&t.Summary, &t.Error, &created, &started, &completed, &waiting); err != nil {
			return nil, err
		}
		t.CreatedAt = time.UnixMilli(created)
		if started.Valid {
			tm := time.UnixMilli(started.Int64)
			t.StartedAt = &tm
		}
		if completed.Valid {
			tm := time.UnixMilli(completed.Int64)
			t.CompletedAt = &tm
		}
		t.WaitingForAnswer = t.Status == model.TaskStatusRunning && waiting
		out = append(out, t)
	}
	return out, rows.Err()
}
```

- [ ] **Step 5: Run store tests**

```bash
go test -race ./internal/store/...
```

Expected: `ok  claudio/internal/store`.

- [ ] **Step 6: Commit**

```bash
git add internal/store
git commit -m "Add SQLite task schema, CRUD, questions.task_id and DFS cycle checks"
```

---

### Task 4 (`store-flow`, Wave 3): Store readiness, atomic claim/merge, project graph & orchestrate suggestions (TDD)

**Repo:** `~/c/claudio` · **Depends on:** Task 3 (`store-core`) · **Est. context:** ~40%
**Files:**
- Modify: `internal/store/tasks.go`, `internal/store/tasks_test.go`

- [ ] **Step 1: Append failing flow/graph tests to `internal/store/tasks_test.go`**

```go
func TestCreateApproveAndReadyTask(t *testing.T) {
	s, _ := newStore(t)
	task, _ := s.CreateTask(model.CreateTaskRequest{Project: "claudio", Title: "Add graph", Prompt: "Build it"})
	if ready, _ := s.NextReadyTask(); ready != nil {
		t.Fatalf("draft task must not be ready: %+v", ready)
	}
	queued := model.TaskStatusQueued
	s.UpdateTask(task.ID, model.UpdateTaskRequest{Status: &queued})
	ready, err := s.NextReadyTask()
	if err != nil || ready == nil || ready.ID != task.ID {
		t.Fatalf("want task %d ready, got %+v, %v", task.ID, ready, err)
	}
}

func TestMultiQuestionAndTaskBlocking(t *testing.T) {
	s, _ := newStore(t)
	t1, _ := s.CreateTask(model.CreateTaskRequest{Project: "claudio", Title: "T1", Prompt: "first"})
	t2, _ := s.CreateTask(model.CreateTaskRequest{Project: "claudio", Title: "T2", Prompt: "second"})
	qs, _, err := s.Ask(model.AskRequest{
		Session: model.Session{ID: "s1", Machine: "pc", Cwd: "/home/u/c/claudio"},
		Summary: "two decisions",
		Questions: []model.QuestionInput{
			{Question: "Q1?", Header: "Q1", Options: []model.Option{{Label: "A"}, {Label: "B"}}},
			{Question: "Q2?", Header: "Q2", Options: []model.Option{{Label: "X"}, {Label: "Y"}}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	s.AddDependency(t2.ID, model.AddDependencyRequest{DepKind: model.DepKindTask, DepID: t1.ID})
	for _, q := range qs {
		s.AddDependency(t2.ID, model.AddDependencyRequest{DepKind: model.DepKindQuestion, DepID: q.ID})
	}
	queued := model.TaskStatusQueued
	s.UpdateTask(t2.ID, model.UpdateTaskRequest{Status: &queued})

	if ready, _ := s.NextReadyTask(); ready != nil {
		t.Fatalf("t2 should be blocked, got %+v", ready)
	}
	done := model.TaskStatusDone
	s.UpdateTask(t1.ID, model.UpdateTaskRequest{Status: &done})
	s.Answer(qs[0].ID, model.Answer{Selected: []string{"A"}, Source: "app"})
	if ready, _ := s.NextReadyTask(); ready != nil {
		t.Fatalf("t2 should still be blocked by Q2, got %+v", ready)
	}
	s.Answer(qs[1].ID, model.Answer{Selected: []string{"Y"}, Source: "app"})
	ready, err := s.NextReadyTask()
	if err != nil || ready == nil || ready.ID != t2.ID {
		t.Fatalf("want t2 ready after all deps satisfied, got %+v, %v", ready, err)
	}
}

func TestAtomicClaimAndCompletionFlow(t *testing.T) {
	s, _ := newStore(t)
	task, _ := s.CreateTask(model.CreateTaskRequest{Project: "claudio", Title: "Run me", Prompt: "go"})
	queued := model.TaskStatusQueued
	s.UpdateTask(task.ID, model.UpdateTaskRequest{Status: &queued})

	claimed, err := s.ClaimTask(task.ID, model.ClaimRequest{RunnerMachine: "pc", WorktreePath: "/w", Branch: "claudio/task-1", TmuxSession: "claude-claudio-task-1"})
	if err != nil || claimed.Status != model.TaskStatusRunning {
		t.Fatalf("claim failed: %+v, %v", claimed, err)
	}
	if _, err := s.ClaimTask(task.ID, model.ClaimRequest{RunnerMachine: "pc"}); !errors.Is(err, ErrAlreadyClaimed) {
		t.Fatalf("want ErrAlreadyClaimed, got %v", err)
	}
	comp, err := s.CompleteTask(task.ID, "finished feature")
	if err != nil || comp.Status != model.TaskStatusCompleting || comp.Summary != "finished feature" {
		t.Fatalf("complete failed: %+v, %v", comp, err)
	}
	merged, err := s.MarkMerged(task.ID, model.MergedRequest{OK: true})
	if err != nil || merged.Status != model.TaskStatusDone {
		t.Fatalf("merge failed: %+v, %v", merged, err)
	}
}

func TestProjectGraphLinksAskedQuestionsAndWaitingState(t *testing.T) {
	s, _ := newStore(t)
	task, _ := s.CreateTask(model.CreateTaskRequest{Project: "claudio", Title: "Build UI", Prompt: "go"})
	queued := model.TaskStatusQueued
	s.UpdateTask(task.ID, model.UpdateTaskRequest{Status: &queued})
	s.ClaimTask(task.ID, model.ClaimRequest{RunnerMachine: "pc"})

	qs, _, _ := s.Ask(model.AskRequest{
		Session:   model.Session{ID: "s1", Machine: "pc", Cwd: "/home/u/c/claudio"},
		TaskID:    &task.ID,
		Summary:   "need choice",
		Questions: []model.QuestionInput{{Question: "Light or dark?", Header: "Theme", Options: []model.Option{{Label: "Light"}, {Label: "Dark"}}}},
	})
	g, err := s.ProjectGraph("claudio")
	if err != nil {
		t.Fatal(err)
	}
	if len(g.Nodes) != 2 || len(g.Edges) != 1 {
		t.Fatalf("want 2 nodes and 1 asked_by edge, got %d nodes, %d edges", len(g.Nodes), len(g.Edges))
	}
	if g.Nodes[0].Task == nil || !g.Nodes[0].Task.WaitingForAnswer {
		t.Fatalf("want running task waiting_for_answer=true, got %+v", g.Nodes[0].Task)
	}
	if g.Edges[0].FromKind != "task" || g.Edges[0].FromID != task.ID || g.Edges[0].ToKind != "question" || g.Edges[0].ToID != qs[0].ID {
		t.Fatalf("unexpected asked_by edge: %+v", g.Edges[0])
	}
}

func TestApplySuggestionsDecomposesPlanAtomically(t *testing.T) {
	s, _ := newStore(t)
	job, err := s.QueueOrchestrate("claudio", model.OrchestrateRequest{DocumentPath: "docs/plan.md"})
	if err != nil {
		t.Fatal(err)
	}
	createdTasks, createdEdges, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{
		JobID: job.ID,
		NewTasks: []model.SuggestedTask{
			{ClientID: "backend", Title: "Backend API", Prompt: "Build API"},
			{ClientID: "frontend", Title: "SwiftUI View", Prompt: "Build View"},
		},
		Edges: []model.SuggestedEdge{
			{FromKind: "task", FromClientID: "backend", ToClientID: "frontend", Reason: "UI calls API"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(createdTasks) != 2 || len(createdEdges) != 1 {
		t.Fatalf("got %d tasks, %d edges", len(createdTasks), len(createdEdges))
	}
	if next, _ := s.NextOrchestrateJob(); next != nil {
		t.Fatalf("job should be cleared, got %+v", next)
	}
}
```

- [ ] **Step 2: Run store tests to verify failure**

```bash
go test ./internal/store/...
```

Expected: compile error (`s.NextReadyTask undefined`, etc.).

- [ ] **Step 3: Append flow, orchestrate, and graph methods to `internal/store/tasks.go`**

(Add `"path/filepath"` to imports in `internal/store/tasks.go`.)

```go
// NextReadyTask returns the oldest queued task whose incoming task dependencies are all done
// and whose incoming question dependencies are all answered.
func (s *Store) NextReadyTask() (*model.Task, error) {
	ts, err := s.queryTasks(`WHERE t.status='queued'
		AND NOT EXISTS (
			SELECT 1 FROM task_dependencies d
			JOIN tasks up ON d.dep_kind='task' AND up.id=d.dep_id
			WHERE d.task_id=t.id AND up.status != 'done'
		)
		AND NOT EXISTS (
			SELECT 1 FROM task_dependencies d
			JOIN questions q ON d.dep_kind='question' AND q.id=d.dep_id
			WHERE d.task_id=t.id AND q.status != 'answered'
		)
		ORDER BY t.id ASC LIMIT 1`)
	if err != nil || len(ts) == 0 {
		return nil, err
	}
	return &ts[0], nil
}

// NextCompletingTask returns the oldest task waiting to be merged by the runner.
func (s *Store) NextCompletingTask() (*model.Task, error) {
	ts, err := s.queryTasks(`WHERE t.status='completing' ORDER BY t.id ASC LIMIT 1`)
	if err != nil || len(ts) == 0 {
		return nil, err
	}
	return &ts[0], nil
}

// UpstreamForTask returns all upstream tasks and questions feeding taskID.
func (s *Store) UpstreamForTask(taskID int64) ([]model.Task, []model.Question, error) {
	tasks, err := s.queryTasks(`WHERE t.id IN (SELECT dep_id FROM task_dependencies WHERE task_id=? AND dep_kind='task') ORDER BY t.id ASC`, taskID)
	if err != nil {
		return nil, nil, err
	}
	qs, err := s.query(`WHERE q.id IN (SELECT dep_id FROM task_dependencies WHERE task_id=? AND dep_kind='question') ORDER BY q.id ASC`, taskID)
	return tasks, qs, err
}

// ClaimTask atomically transitions a queued task to running.
func (s *Store) ClaimTask(id int64, req model.ClaimRequest) (model.Task, error) {
	res, err := s.db.Exec(`UPDATE tasks SET status='running', runner_machine=?, worktree_path=?, branch=?, tmux_session=?, started_at=?
		WHERE id=? AND status='queued'`,
		req.RunnerMachine, req.WorktreePath, req.Branch, req.TmuxSession, s.Now().UnixMilli(), id)
	if err != nil {
		return model.Task{}, err
	}
	n, _ := res.RowsAffected()
	task, err := s.GetTask(id)
	if err != nil {
		return model.Task{}, err
	}
	if n == 0 {
		return task, ErrAlreadyClaimed
	}
	return task, nil
}

// CompleteTask marks a running (or needs_review) task as completing with an optional handoff summary.
func (s *Store) CompleteTask(id int64, summary string) (model.Task, error) {
	if _, err := s.GetTask(id); err != nil {
		return model.Task{}, err
	}
	_, err := s.db.Exec(`UPDATE tasks SET status='completing', summary=? WHERE id=? AND status IN ('running','needs_review')`,
		strings.TrimSpace(summary), id)
	if err != nil {
		return model.Task{}, err
	}
	return s.GetTask(id)
}

// MarkMerged transitions a completing task to done (ok=true) or needs_review (ok=false).
func (s *Store) MarkMerged(id int64, req model.MergedRequest) (model.Task, error) {
	if _, err := s.GetTask(id); err != nil {
		return model.Task{}, err
	}
	if req.OK {
		_, err := s.db.Exec(`UPDATE tasks SET status='done', error='', completed_at=? WHERE id=?`, s.Now().UnixMilli(), id)
		if err != nil {
			return model.Task{}, err
		}
	} else {
		_, err := s.db.Exec(`UPDATE tasks SET status='needs_review', error=? WHERE id=?`, req.Error, id)
		if err != nil {
			return model.Task{}, err
		}
	}
	return s.GetTask(id)
}

// QueueOrchestrate enqueues an explicit orchestrator run (e.g. from writing-plans or brainstorming).
func (s *Store) QueueOrchestrate(project string, req model.OrchestrateRequest) (model.OrchestrateJob, error) {
	project = strings.TrimSpace(project)
	if project == "" {
		return model.OrchestrateJob{}, fmt.Errorf("%w: project required", ErrInvalidTask)
	}
	now := s.Now().UnixMilli()
	res, err := s.db.Exec(`INSERT INTO orchestrate_jobs(project, document_path, summary, created_at) VALUES(?,?,?,?)`,
		project, req.DocumentPath, req.Summary, now)
	if err != nil {
		return model.OrchestrateJob{}, err
	}
	id, _ := res.LastInsertId()
	return model.OrchestrateJob{
		ID: id, Project: project, DocumentPath: req.DocumentPath, Summary: req.Summary, CreatedAt: time.UnixMilli(now),
	}, nil
}

// NextOrchestrateJob returns the oldest queued orchestrate_job, or synthesizes one for any project
// with draft tasks that have orchestrator_needed=1.
func (s *Store) NextOrchestrateJob() (*model.OrchestrateJob, error) {
	var job model.OrchestrateJob
	var created int64
	err := s.db.QueryRow(`SELECT id, project, document_path, summary, created_at FROM orchestrate_jobs ORDER BY id ASC LIMIT 1`).
		Scan(&job.ID, &job.Project, &job.DocumentPath, &job.Summary, &created)
	if err == nil {
		job.CreatedAt = time.UnixMilli(created)
		return &job, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	var project string
	err = s.db.QueryRow(`SELECT project FROM tasks WHERE status='draft' AND orchestrator_needed=1 ORDER BY id ASC LIMIT 1`).Scan(&project)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &model.OrchestrateJob{Project: project, CreatedAt: s.Now()}, nil
}

// ApplySuggestions atomically saves newly decomposed draft tasks, optional title updates,
// and non-cyclic orchestrator edges, then clears the orchestrator job/flag.
func (s *Store) ApplySuggestions(project string, req model.SuggestionsRequest) ([]model.Task, []model.Dependency, error) {
	if req.Error != "" {
		_, _ = s.db.Exec(`UPDATE tasks SET orchestrator_needed=0, orchestrator_error=? WHERE project=? AND status='draft' AND orchestrator_needed=1`,
			req.Error, project)
		if req.JobID > 0 {
			_, _ = s.db.Exec(`DELETE FROM orchestrate_jobs WHERE id=?`, req.JobID)
		}
		return nil, nil, nil
	}
	clientMap := map[string]int64{}
	var createdTasks []model.Task
	for _, st := range req.NewTasks {
		t, err := s.CreateTask(model.CreateTaskRequest{Project: project, Title: st.Title, Prompt: st.Prompt})
		if err != nil {
			return nil, nil, err
		}
		_, _ = s.db.Exec(`UPDATE tasks SET orchestrator_needed=0 WHERE id=?`, t.ID)
		t.OrchestratorNeeded = false
		if st.ClientID != "" {
			clientMap[st.ClientID] = t.ID
		}
		createdTasks = append(createdTasks, t)
	}
	if req.ReplaceTaskID != nil && len(createdTasks) > 0 {
		cancelled := model.TaskStatusCancelled
		_, _ = s.UpdateTask(*req.ReplaceTaskID, model.UpdateTaskRequest{Status: &cancelled})
	}
	for id, title := range req.Titles {
		t := title
		_, _ = s.UpdateTask(id, model.UpdateTaskRequest{Title: &t})
	}
	var createdEdges []model.Dependency
	for _, e := range req.Edges {
		fromID := e.FromID
		if e.FromClientID != "" {
			fromID = clientMap[e.FromClientID]
		}
		toID := e.ToID
		if e.ToClientID != "" {
			toID = clientMap[e.ToClientID]
		}
		if fromID == 0 || toID == 0 {
			continue
		}
		dep, err := s.AddDependency(toID, model.AddDependencyRequest{
			DepKind: e.FromKind, DepID: fromID, Source: model.DepSourceOrchestrator, Reason: e.Reason,
		})
		if errors.Is(err, ErrCycle) {
			continue
		}
		if err != nil {
			return createdTasks, createdEdges, err
		}
		createdEdges = append(createdEdges, dep)
	}
	_, _ = s.db.Exec(`UPDATE tasks SET orchestrator_needed=0, orchestrator_error='' WHERE project=? AND status='draft' AND orchestrator_needed=1`, project)
	if req.JobID > 0 {
		_, _ = s.db.Exec(`DELETE FROM orchestrate_jobs WHERE id=?`, req.JobID)
	}
	return createdTasks, createdEdges, nil
}

// ListProjects returns every project that has tasks or questions, with status counts.
func (s *Store) ListProjects() ([]model.ProjectSummary, error) {
	byProj := map[string]*model.ProjectSummary{}
	get := func(p string) *model.ProjectSummary {
		if ps, ok := byProj[p]; ok {
			return ps
		}
		ps := &model.ProjectSummary{Project: p}
		byProj[p] = ps
		return ps
	}
	ts, err := s.queryTasks(`WHERE t.status != 'cancelled' ORDER BY t.id ASC`)
	if err != nil {
		return nil, err
	}
	for _, t := range ts {
		ps := get(t.Project)
		switch t.Status {
		case model.TaskStatusDraft:
			ps.Draft++
		case model.TaskStatusQueued:
			ps.Queued++
		case model.TaskStatusRunning:
			ps.Running++
			if t.WaitingForAnswer {
				ps.WaitingForAnswer++
			}
		case model.TaskStatusNeedsReview:
			ps.NeedsReview++
		}
	}
	qs, err := s.List(model.StatusOpen, 500)
	if err != nil {
		return nil, err
	}
	for _, q := range qs {
		get(q.Project).OpenQuestions++
	}
	out := make([]model.ProjectSummary, 0, len(byProj))
	for _, ps := range byProj {
		out = append(out, *ps)
	}
	return out, nil
}

// ProjectGraph returns all non-cancelled tasks and open/recent (24 h) questions for a project,
// along with both explicit dependency edges and asking_task -> question links.
func (s *Store) ProjectGraph(project string) (model.ProjectGraph, error) {
	ts, err := s.queryTasks(`WHERE t.project=? AND t.status != 'cancelled' ORDER BY t.id ASC`, project)
	if err != nil {
		return model.ProjectGraph{}, err
	}
	allQs, err := s.query(`WHERE q.status='open' OR q.answered_at >= ? ORDER BY q.id ASC`,
		s.Now().Add(-model.ReattachWindow).UnixMilli())
	if err != nil {
		return model.ProjectGraph{}, err
	}
	g := model.ProjectGraph{Project: project, Nodes: []model.GraphNode{}, Edges: []model.GraphEdge{}}
	taskIDs := map[int64]bool{}
	for i := range ts {
		taskIDs[ts[i].ID] = true
		t := ts[i]
		g.Nodes = append(g.Nodes, model.GraphNode{Kind: "task", ID: t.ID, Task: &t})
	}
	for i := range allQs {
		if filepath.Base(allQs[i].Cwd) != project {
			continue
		}
		q := allQs[i]
		g.Nodes = append(g.Nodes, model.GraphNode{Kind: "question", ID: q.ID, Question: &q})
		if q.TaskID != nil && taskIDs[*q.TaskID] {
			g.Edges = append(g.Edges, model.GraphEdge{
				FromKind: "task", FromID: *q.TaskID, ToKind: "question", ToID: q.ID, Source: "asked_by",
			})
		}
	}
	rows, err := s.db.Query(`SELECT d.id, d.task_id, d.dep_kind, d.dep_id, d.source, d.reason
		FROM task_dependencies d JOIN tasks t ON t.id=d.task_id
		WHERE t.project=? AND t.status != 'cancelled' ORDER BY d.id ASC`, project)
	if err != nil {
		return model.ProjectGraph{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var e model.GraphEdge
		e.ToKind = "task"
		if err := rows.Scan(&e.ID, &e.ToID, &e.FromKind, &e.FromID, &e.Source, &e.Reason); err != nil {
			return model.ProjectGraph{}, err
		}
		g.Edges = append(g.Edges, e)
	}
	return g, rows.Err()
}
```

- [ ] **Step 4: Run store tests**

```bash
go test -race ./internal/store/...
```

Expected: `ok  claudio/internal/store`.

- [ ] **Step 5: Commit**

```bash
git add internal/store
git commit -m "Add store readiness, atomic claim/merge, project graph and orchestrate suggestions"
```

---

### Task 5 (`api-tasks`, Wave 4): HTTP CRUD, graph & orchestrate routes + WebSocket events (TDD)

**Repo:** `~/c/claudio` · **Depends on:** Task 3 (`store-core`), Task 4 (`store-flow`) · **Est. context:** ~35%
**Files:**
- Modify: `internal/api/api.go`
- Create: `internal/api/tasks.go`, `internal/api/tasks_test.go`

- [ ] **Step 1: Write failing API tests in `internal/api/tasks_test.go`**

```go
package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"claudio/internal/model"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

func TestTaskGraphAndCycleRejection(t *testing.T) {
	srv := newServer(t)
	r1 := post(t, srv.URL+"/api/tasks", model.CreateTaskRequest{Project: "claudio", Title: "T1", Prompt: "one"})
	var t1 model.Task
	json.NewDecoder(r1.Body).Decode(&t1)
	r1.Body.Close()

	r2 := post(t, srv.URL+"/api/tasks", model.CreateTaskRequest{Project: "claudio", Title: "T2", Prompt: "two"})
	var t2 model.Task
	json.NewDecoder(r2.Body).Decode(&t2)
	r2.Body.Close()

	depResp := post(t, fmt.Sprintf("%s/api/tasks/%d/dependencies", srv.URL, t2.ID),
		model.AddDependencyRequest{DepKind: "task", DepID: t1.ID, Reason: "t1 first"})
	if depResp.StatusCode != 200 {
		t.Fatalf("add dep: %d", depResp.StatusCode)
	}
	depResp.Body.Close()

	cycResp := post(t, fmt.Sprintf("%s/api/tasks/%d/dependencies", srv.URL, t1.ID),
		model.AddDependencyRequest{DepKind: "task", DepID: t2.ID})
	if cycResp.StatusCode != 422 {
		t.Fatalf("want 422 on cycle, got %d", cycResp.StatusCode)
	}
	cycResp.Body.Close()

	gResp, err := http.Get(srv.URL + "/api/projects/claudio/graph")
	if err != nil {
		t.Fatal(err)
	}
	defer gResp.Body.Close()
	var g model.ProjectGraph
	json.NewDecoder(gResp.Body).Decode(&g)
	if len(g.Nodes) != 2 || len(g.Edges) != 1 {
		t.Fatalf("got %d nodes, %d edges", len(g.Nodes), len(g.Edges))
	}
}

func TestWebSocketStreamsTaskCreated(t *testing.T) {
	srv := newServer(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/ws", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	time.Sleep(50 * time.Millisecond)
	post(t, srv.URL+"/api/tasks", model.CreateTaskRequest{Project: "claudio", Title: "T1", Prompt: "go"}).Body.Close()
	var e model.Event
	if err := wsjson.Read(ctx, c, &e); err != nil {
		t.Fatal(err)
	}
	if e.Type != "task.created" || e.Task == nil || e.Task.Title != "T1" {
		t.Fatalf("got %+v", e)
	}
}
```

- [ ] **Step 2: Run API tests to verify failure**

```bash
go test ./internal/api/...
```

Expected: 404s on `/api/tasks`, `/api/projects/...`.

- [ ] **Step 3: Register routes in `internal/api/api.go` and implement `internal/api/tasks.go`**

In `internal/api/api.go` (`Handler()`), add:

```go
	mux.HandleFunc("GET /api/projects", s.listProjects)
	mux.HandleFunc("GET /api/projects/{project}/graph", s.projectGraph)
	mux.HandleFunc("POST /api/projects/{project}/orchestrate", s.orchestrateProject)
	mux.HandleFunc("POST /api/projects/{project}/suggestions", s.applySuggestions)
	mux.HandleFunc("POST /api/tasks", s.createTask)
	mux.HandleFunc("PATCH /api/tasks/{id}", s.updateTask)
	mux.HandleFunc("POST /api/tasks/{id}/dependencies", s.addDependency)
	mux.HandleFunc("DELETE /api/dependencies/{id}", s.deleteDependency)
	mux.HandleFunc("POST /api/tasks/{id}/claim", s.claimTask)
	mux.HandleFunc("POST /api/tasks/{id}/complete", s.completeTask)
	mux.HandleFunc("POST /api/tasks/{id}/merged", s.markMerged)
```

Create `internal/api/tasks.go`:

```go
package api

import (
	"errors"
	"net/http"
	"strconv"

	"claudio/internal/model"
	"claudio/internal/store"
)

func (s *Server) listProjects(w http.ResponseWriter, r *http.Request) {
	ps, err := s.Store.ListProjects()
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, ps)
}

func (s *Server) projectGraph(w http.ResponseWriter, r *http.Request) {
	g, err := s.Store.ProjectGraph(r.PathValue("project"))
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, g)
}

func (s *Server) createTask(w http.ResponseWriter, r *http.Request) {
	var req model.CreateTaskRequest
	if !readJSON(w, r, &req) {
		return
	}
	task, err := s.Store.CreateTask(req)
	switch {
	case errors.Is(err, store.ErrInvalidTask):
		writeErr(w, 422, err.Error())
	case err != nil:
		writeErr(w, 500, err.Error())
	default:
		s.Hub.Publish(model.Event{Type: "task.created", Task: &task})
		writeJSON(w, 200, task)
	}
}

func (s *Server) updateTask(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, 400, "bad id")
		return
	}
	var req model.UpdateTaskRequest
	if !readJSON(w, r, &req) {
		return
	}
	task, err := s.Store.UpdateTask(id, req)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, 404, err.Error())
	case errors.Is(err, store.ErrInvalidTask):
		writeErr(w, 422, err.Error())
	case err != nil:
		writeErr(w, 500, err.Error())
	default:
		s.Hub.Publish(model.Event{Type: "task.updated", Task: &task})
		writeJSON(w, 200, task)
	}
}

func (s *Server) addDependency(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, 400, "bad id")
		return
	}
	var req model.AddDependencyRequest
	if !readJSON(w, r, &req) {
		return
	}
	dep, err := s.Store.AddDependency(id, req)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, 404, err.Error())
	case errors.Is(err, store.ErrCycle), errors.Is(err, store.ErrInvalidTask):
		writeErr(w, 422, err.Error())
	case err != nil:
		writeErr(w, 500, err.Error())
	default:
		s.Hub.Publish(model.Event{Type: "dependency.created", Dependency: &dep})
		writeJSON(w, 200, dep)
	}
}

func (s *Server) deleteDependency(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, 400, "bad id")
		return
	}
	dep, err := s.Store.DeleteDependency(id)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, 404, err.Error())
	case err != nil:
		writeErr(w, 500, err.Error())
	default:
		s.Hub.Publish(model.Event{Type: "dependency.deleted", Dependency: &dep})
		w.WriteHeader(204)
	}
}

func (s *Server) orchestrateProject(w http.ResponseWriter, r *http.Request) {
	var req model.OrchestrateRequest
	if r.ContentLength > 0 {
		if !readJSON(w, r, &req) {
			return
		}
	}
	job, err := s.Store.QueueOrchestrate(r.PathValue("project"), req)
	if err != nil {
		writeErr(w, 422, err.Error())
		return
	}
	s.Hub.Publish(model.Event{Type: "orchestrate.queued"})
	writeJSON(w, 200, job)
}

func (s *Server) applySuggestions(w http.ResponseWriter, r *http.Request) {
	var req model.SuggestionsRequest
	if !readJSON(w, r, &req) {
		return
	}
	tasks, deps, err := s.Store.ApplySuggestions(r.PathValue("project"), req)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	for i := range tasks {
		s.Hub.Publish(model.Event{Type: "task.created", Task: &tasks[i]})
	}
	for i := range deps {
		s.Hub.Publish(model.Event{Type: "dependency.created", Dependency: &deps[i]})
	}
	writeJSON(w, 200, map[string]any{"tasks": tasks, "dependencies": deps})
}

func (s *Server) claimTask(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, 400, "bad id")
		return
	}
	var req model.ClaimRequest
	if !readJSON(w, r, &req) {
		return
	}
	task, err := s.Store.ClaimTask(id, req)
	switch {
	case errors.Is(err, store.ErrAlreadyClaimed):
		writeJSON(w, 409, task)
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, 404, err.Error())
	case err != nil:
		writeErr(w, 500, err.Error())
	default:
		s.Hub.Publish(model.Event{Type: "task.updated", Task: &task})
		writeJSON(w, 200, task)
	}
}

func (s *Server) completeTask(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, 400, "bad id")
		return
	}
	var req model.CompleteRequest
	if r.ContentLength > 0 {
		if !readJSON(w, r, &req) {
			return
		}
	}
	task, err := s.Store.CompleteTask(id, req.Summary)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, 404, err.Error())
	case err != nil:
		writeErr(w, 500, err.Error())
	default:
		s.Hub.Publish(model.Event{Type: "task.updated", Task: &task})
		writeJSON(w, 200, task)
	}
}

func (s *Server) markMerged(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, 400, "bad id")
		return
	}
	var req model.MergedRequest
	if !readJSON(w, r, &req) {
		return
	}
	task, err := s.Store.MarkMerged(id, req)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, 404, err.Error())
	case err != nil:
		writeErr(w, 500, err.Error())
	default:
		s.Hub.Publish(model.Event{Type: "task.updated", Task: &task})
		writeJSON(w, 200, task)
	}
}
```

- [ ] **Step 4: Run API tests**

```bash
go test -race ./internal/api/...
```

Expected: `ok  claudio/internal/api`.

- [ ] **Step 5: Commit**

```bash
git add internal/api
git commit -m "Add task queue, dependency graph and orchestrate HTTP endpoints"
```

---

### Task 6 (`api-runner`, Wave 5): `/api/runner/next` long-poll endpoint (TDD)

**Repo:** `~/c/claudio` · **Depends on:** Task 5 (`api-tasks`) · **Est. context:** ~20%
**Files:**
- Modify: `internal/api/api.go`
- Create: `internal/api/runner.go`, `internal/api/runner_test.go`

- [ ] **Step 1: Write failing runner tests in `internal/api/runner_test.go`**

```go
package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"claudio/internal/model"
)

func TestRunnerNextWakesOnApproval(t *testing.T) {
	srv := newServer(t)
	r := post(t, srv.URL+"/api/tasks", model.CreateTaskRequest{Project: "claudio", Title: "T1", Prompt: "go"})
	var task model.Task
	json.NewDecoder(r.Body).Decode(&task)
	r.Body.Close()

	// Clear orchestrator flag via empty suggestions so runner waits for a runnable task.
	post(t, srv.URL+"/api/projects/claudio/suggestions", model.SuggestionsRequest{}).Body.Close()

	got := make(chan model.RunnerWork, 1)
	go func() {
		resp, err := http.Get(srv.URL + "/api/runner/next?timeout=5")
		if err != nil {
			return
		}
		defer resp.Body.Close()
		var w model.RunnerWork
		json.NewDecoder(resp.Body).Decode(&w)
		got <- w
	}()
	time.Sleep(100 * time.Millisecond)

	req, _ := http.NewRequest("PATCH", fmt.Sprintf("%s/api/tasks/%d", srv.URL, task.ID),
		strings.NewReader(`{"status":"queued"}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("approve: %v %v", resp, err)
	}
	resp.Body.Close()

	select {
	case w := <-got:
		if w.Kind != "run" || w.Task == nil || w.Task.ID != task.ID {
			t.Fatalf("got %+v", w)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("runner/next did not wake on task approval")
	}
}

func TestRunnerNextRespectsCanRunZeroAndMergePriority(t *testing.T) {
	srv := newServer(t)
	r := post(t, srv.URL+"/api/tasks", model.CreateTaskRequest{Project: "claudio", Title: "T1", Prompt: "go"})
	var task model.Task
	json.NewDecoder(r.Body).Decode(&task)
	r.Body.Close()
	post(t, srv.URL+"/api/projects/claudio/suggestions", model.SuggestionsRequest{}).Body.Close()

	req, _ := http.NewRequest("PATCH", fmt.Sprintf("%s/api/tasks/%d", srv.URL, task.ID), strings.NewReader(`{"status":"queued"}`))
	req.Header.Set("Content-Type", "application/json")
	http.DefaultClient.Do(req)

	// With can_run=0, ready task is skipped and returns kind="none".
	resp, _ := http.Get(srv.URL + "/api/runner/next?can_run=0&timeout=1")
	var w model.RunnerWork
	json.NewDecoder(resp.Body).Decode(&w)
	resp.Body.Close()
	if w.Kind != "none" {
		t.Fatalf("want kind=none when can_run=0, got %+v", w)
	}

	// Claim and complete -> merge work is returned even when can_run=0.
	post(t, fmt.Sprintf("%s/api/tasks/%d/claim", srv.URL, task.ID), model.ClaimRequest{RunnerMachine: "pc"}).Body.Close()
	post(t, fmt.Sprintf("%s/api/tasks/%d/complete", srv.URL, task.ID), model.CompleteRequest{Summary: "done"}).Body.Close()

	resp, _ = http.Get(srv.URL + "/api/runner/next?can_run=0&timeout=1")
	w = model.RunnerWork{}
	json.NewDecoder(resp.Body).Decode(&w)
	resp.Body.Close()
	if w.Kind != "merge" || w.Task == nil || w.Task.ID != task.ID {
		t.Fatalf("want kind=merge, got %+v", w)
	}
}
```

- [ ] **Step 2: Run tests to verify failure**

```bash
go test ./internal/api/... -run TestRunnerNext
```

Expected: FAIL (404 on `/api/runner/next`).

- [ ] **Step 3: Register `GET /api/runner/next` in `internal/api/api.go` and create `internal/api/runner.go`**

```go
package api

import (
	"net/http"
	"strconv"
	"time"

	"claudio/internal/model"
)

// runnerNext long-polls until there is a merge job, orchestrator job, or ready task.
// Priority: merge > orchestrate > run (unless ?can_run=0 when all runner slots are full).
func (s *Server) runnerNext(w http.ResponseWriter, r *http.Request) {
	canRun := r.URL.Query().Get("can_run") != "0"
	timeout := s.MaxWait
	if secs, err := strconv.Atoi(r.URL.Query().Get("timeout")); err == nil && secs > 0 && time.Duration(secs)*time.Second < timeout {
		timeout = time.Duration(secs) * time.Second
	}
	deadline := time.After(timeout)
	for {
		changed := s.Hub.Changed()
		if t, err := s.Store.NextCompletingTask(); err != nil {
			writeErr(w, 500, err.Error())
			return
		} else if t != nil {
			writeJSON(w, 200, model.RunnerWork{Kind: "merge", Task: t})
			return
		}
		if job, err := s.Store.NextOrchestrateJob(); err != nil {
			writeErr(w, 500, err.Error())
			return
		} else if job != nil {
			writeJSON(w, 200, model.RunnerWork{Kind: "orchestrate", OrchestrateJob: job})
			return
		}
		if canRun {
			if t, err := s.Store.NextReadyTask(); err != nil {
				writeErr(w, 500, err.Error())
				return
			} else if t != nil {
				upTasks, upQs, err := s.Store.UpstreamForTask(t.ID)
				if err != nil {
					writeErr(w, 500, err.Error())
					return
				}
				writeJSON(w, 200, model.RunnerWork{Kind: "run", Task: t, UpstreamTasks: upTasks, UpstreamQs: upQs})
				return
			}
		}
		select {
		case <-changed:
		case <-deadline:
			writeJSON(w, 200, model.RunnerWork{Kind: "none"})
			return
		case <-r.Context().Done():
			return
		}
	}
}
```

- [ ] **Step 4: Run tests**

```bash
go test -race ./internal/api/...
```

Expected: `ok  claudio/internal/api`.

- [ ] **Step 5: Commit**

```bash
git add internal/api
git commit -m "Add /api/runner/next long-poll endpoint with merge/orchestrate/run priority"
```

---

### Task 7 (`proxy-tools`, Wave 5): Proxy MCP tools `complete_task` & `orchestrate_project` + `CLAUDIO_TASK_ID` (TDD)

**Repo:** `~/c/claudio` · **Depends on:** Task 5 (`api-tasks`) · **Est. context:** ~30%
**Files:**
- Modify: `internal/proxy/client.go`, `internal/proxy/tools.go`, `cmd/claudio-proxy/main.go`, `internal/proxy/proxy_test.go`

- [ ] **Step 1: Add failing MCP tests in `internal/proxy/proxy_test.go`**

```go
func TestCompleteTaskAndOrchestrateProjectTools(t *testing.T) {
	h := newHarness(t, Options{PollEvery: time.Second, MaxBlock: 500 * time.Millisecond})
	b, _ := json.Marshal(model.CreateTaskRequest{Project: "claudio", Title: "T1", Prompt: "go"})
	resp, err := http.Post(h.srv.URL+"/api/tasks", "application/json", bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	var task model.Task
	json.NewDecoder(resp.Body).Decode(&task)
	resp.Body.Close()

	res, err := h.session.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      "orchestrate_project",
		Arguments: map[string]any{"project": "claudio", "document_path": "docs/plan.md"},
	})
	if err != nil || res.IsError {
		t.Fatalf("orchestrate_project failed: %v, %+v", err, res)
	}

	res, err = h.session.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      "complete_task",
		Arguments: map[string]any{"task_id": task.ID, "summary": "all done"},
	})
	if err != nil || res.IsError {
		t.Fatalf("complete_task failed: %v, %+v", err, res)
	}
}

func TestAskPropagatesClientTaskID(t *testing.T) {
	h := newHarness(t, Options{PollEvery: time.Second, MaxBlock: 500 * time.Millisecond})
	tid := int64(42)
	c := &Client{BaseURL: h.srv.URL, HTTP: h.srv.Client(), MaxBackoff: 50 * time.Millisecond,
		Session: model.Session{ID: "s-task", Machine: "pc", Cwd: "/c/claudio"}, TaskID: &tid}
	qs, err := c.Ask(context.Background(), "sum", "silent", []model.QuestionInput{
		{Question: "Linked?", Header: "Link", Options: []model.Option{{Label: "Yes"}, {Label: "No"}}},
	})
	if err != nil || len(qs) != 1 || qs[0].TaskID == nil || *qs[0].TaskID != 42 {
		t.Fatalf("want task_id=42, got %+v, %v", qs, err)
	}
}
```

- [ ] **Step 2: Run proxy tests to verify failure**

```bash
go test ./internal/proxy/...
```

Expected: compile/test failure (`TaskID` missing, unknown tools).

- [ ] **Step 3: Extend `internal/proxy/client.go`, `internal/proxy/tools.go`, and `cmd/claudio-proxy/main.go`**

In `internal/proxy/client.go`:
- Add `TaskID *int64` to `Client`.
- Pass `TaskID: c.TaskID` in `Ask()`.
- Add `CompleteTask(ctx, id, summary)` and `OrchestrateProject(ctx, project, documentPath, summary)`.

In `internal/proxy/tools.go`:
- Add `CompleteTaskInput`, `CompleteTaskOutput`, `OrchestrateInput`, `OrchestrateOutput`.
- Register `complete_task` (defaulting `id` to `*c.TaskID`) and `orchestrate_project` in `Register()`.

In `cmd/claudio-proxy/main.go`:
- Parse `CLAUDIO_TASK_ID` with `strconv.ParseInt` into `c.TaskID`.

- [ ] **Step 4: Run proxy tests**

```bash
go test -race ./internal/proxy/...
```

Expected: `ok  claudio/internal/proxy`.

- [ ] **Step 5: Commit**

```bash
git add internal/proxy cmd/claudio-proxy
git commit -m "Add complete_task and orchestrate_project MCP tools and CLAUDIO_TASK_ID tagging"
```

---

### Task 8 (`claudio-cli`, Wave 5): `claudio` CLI (`done`, `add`) + `./activate` (TDD)

**Repo:** `~/c/claudio` · **Depends on:** Task 2 (`model-contract`), Task 5 (`api-tasks`) · **Est. context:** ~20%
**Files:**
- Create: `cmd/claudio/main.go`, `cmd/claudio/main_test.go`
- Modify: `activate`

- [ ] **Step 1: Write failing unit tests in `cmd/claudio/main_test.go`**

```go
package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"claudio/internal/model"
)

func TestCLIDoneAndAdd(t *testing.T) {
	var gotPath string
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		json.NewDecoder(r.Body).Decode(&gotBody)
		json.NewEncoder(w).Encode(model.Task{ID: 7, Project: "claudio", Title: "T", Status: "completing"})
	}))
	defer srv.Close()

	if err := run(srv.URL, srv.Client(), []string{"add", "--title", "My task", "claudio", "do", "thing"}, ""); err != nil {
		t.Fatal(err)
	}
	if gotPath != "/api/tasks" || gotBody["project"] != "claudio" || gotBody["prompt"] != "do thing" {
		t.Fatalf("unexpected add request: %s %+v", gotPath, gotBody)
	}

	if err := run(srv.URL, srv.Client(), []string{"done", "--summary", "merged ok"}, "7"); err != nil {
		t.Fatal(err)
	}
	if gotPath != "/api/tasks/7/complete" || gotBody["summary"] != "merged ok" {
		t.Fatalf("unexpected done request: %s %+v", gotPath, gotBody)
	}
}
```

- [ ] **Step 2: Write `cmd/claudio/main.go`**

```go
// claudio is the small CLI for interacting with claudio-server from any terminal or tmux pane.
// Subcommands:
//   claudio done [--summary "..."] [task-id]
//   claudio add [--title "..."] <project> "<prompt>"
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"claudio/internal/model"
)

func main() {
	baseURL := strings.TrimRight(os.Getenv("CLAUDIO_URL"), "/")
	if baseURL == "" {
		baseURL = "http://192.168.1.1:4610"
	}
	if err := run(baseURL, &http.Client{Timeout: 15 * time.Second}, os.Args[1:], os.Getenv("CLAUDIO_TASK_ID")); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(baseURL string, client *http.Client, args []string, envTaskID string) error {
	if len(args) < 1 {
		return fmt.Errorf("usage: claudio <done|add> [args...]")
	}
	switch args[0] {
	case "done":
		fs := flag.NewFlagSet("done", flag.ContinueOnError)
		summary := fs.String("summary", "", "handoff summary for downstream tasks")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		rawID := envTaskID
		if fs.NArg() > 0 {
			rawID = fs.Arg(0)
		}
		id, err := strconv.ParseInt(rawID, 10, 64)
		if err != nil || id <= 0 {
			return fmt.Errorf("claudio done: pass a task id or set CLAUDIO_TASK_ID")
		}
		var out model.Task
		if err := postJSON(client, fmt.Sprintf("%s/api/tasks/%d/complete", baseURL, id), model.CompleteRequest{Summary: *summary}, &out); err != nil {
			return err
		}
		fmt.Printf("task #%d (%s) -> %s\n", out.ID, out.Title, out.Status)
		return nil

	case "add":
		fs := flag.NewFlagSet("add", flag.ContinueOnError)
		title := fs.String("title", "", "optional short title")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if fs.NArg() < 2 {
			return fmt.Errorf("usage: claudio add [--title ...] <project> <prompt>")
		}
		project := fs.Arg(0)
		prompt := strings.Join(fs.Args()[1:], " ")
		var out model.Task
		if err := postJSON(client, baseURL+"/api/tasks", model.CreateTaskRequest{Project: project, Title: *title, Prompt: prompt}, &out); err != nil {
			return err
		}
		fmt.Printf("task #%d (%s) queued for orchestrator in %s\n", out.ID, out.Title, out.Project)
		return nil

	default:
		return fmt.Errorf("unknown subcommand %q", args[0])
	}
}

func postJSON(c *http.Client, url string, body, out any) error {
	b, _ := json.Marshal(body)
	resp, err := c.Post(url, "application/json", bytes.NewReader(b))
	if err != nil {
		return fmt.Errorf("claudio: %w", err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("claudio: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(data)))
	}
	if out != nil && len(data) > 0 {
		return json.Unmarshal(data, out)
	}
	return nil
}
```

- [ ] **Step 3: Update `activate` to build both `claudio-proxy` and `claudio`**

```sh
if command -v go >/dev/null 2>&1; then
	mkdir -p "$HOME/.local/bin" &&
		go build -o "$HOME/.local/bin/claudio-proxy.new" ./cmd/claudio-proxy &&
		mv "$HOME/.local/bin/claudio-proxy.new" "$HOME/.local/bin/claudio-proxy" &&
		go build -o "$HOME/.local/bin/claudio.new" ./cmd/claudio &&
		mv "$HOME/.local/bin/claudio.new" "$HOME/.local/bin/claudio" || exit 1
fi
```

- [ ] **Step 4: Run tests, `shellcheck`, and `./activate`**

```bash
go test -race ./cmd/... && shellcheck activate && ./activate && ls -l ~/.local/bin/claudio ~/.local/bin/claudio-proxy
```

Expected: tests pass, `shellcheck` clean, both binaries in `~/.local/bin/`.

- [ ] **Step 5: Commit**

```bash
git add cmd/claudio activate
git commit -m "Add claudio CLI (done, add) with tests and build in activate"
```

---

### Task 9 (`final-verify`, Wave 6): M5 integration verification

**Repo:** `~/c/claudio` · **Depends on:** Task 1 (`claude-menu-flags`), Task 6 (`api-runner`), Task 7 (`proxy-tools`), Task 8 (`claudio-cli`) · **Est. context:** ~10%

- [ ] **Step 1: Run all Go tests and `claude-menu` tests**

```bash
cd ~/c/claudio && go vet ./... && go test -race ./...
zsh ~/c/claude-menu/tests/flags_test.zsh
```

Expected: all Go packages pass with `-race`, and `flags_test.zsh` prints `PASS`.

- [ ] **Step 2: Post-deploy smoke test (once git-sync deploys M5 to the Mac Mini)**

```bash
curl -s http://192.168.1.1:4610/health
curl -s http://192.168.1.1:4610/api/projects
```

Expected: `{"ok":true}` and a JSON array of projects.
