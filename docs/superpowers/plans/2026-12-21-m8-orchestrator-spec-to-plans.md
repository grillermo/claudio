# M8 Plan 4: The Orchestrator Turns a Spec into Plans Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use subagent-driven-development (recommended) or executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** One orchestrator pass turns an approved spec into "write plan K" / "execute plan K" task pairs, places every new task in a project, ends each new project with one deploy task, and reads the app's code to do it.

**Architecture:** All of it lives in `internal/runner`. A rewritten `orchestratorSystemPrompt` and an extended `orchestratorJSONSchema` ask Claude for the plan 3 contract (`project`, `kind`, `plan_path`, `plan_client_id`, `placement`). `ParseOrchestratorOutput` passes the top-level `project` through, and a new `CheckSuggestions` rejects output that breaks the prompt's hard rules before the runner posts it. `clauto -p` gets `--tools Read,Grep,Glob` and always runs in the app's repo.

**Tech Stack:** Go 1.27, `os/exec`, `encoding/json`; Claude Code CLI 2.1 (`--tools`, `--json-schema`, `--output-format json`) through the `clauto` wrapper.

**Spec:** `docs/superpowers/specs/2026-12-21-orchestrator-pipeline-gaps.md`: gap 3 (every bullet except the `writing-plans` skill edit, which is plan 10), gap 1 "The orchestrator places every new task" (the prompt side), gap 5 "every project ends with one integrate, deploy, notify task" (the prompt side), and Decisions.

**Requires:** plan 3 (`docs/superpowers/plans/2026-12-21-m8-projects-schema.md`) Task 1 merged. This plan uses `model.SuggestedProject`, `model.Placement`, `model.Project`, `AppGraph.Projects`, `Task.ProjectID`, `Task.Kind` and the `TaskKind*`, `ProjectStatus*` and `Placement*` constants. Check with `grep -n "type Placement struct" internal/model/model.go` before you start. The live graph only carries projects once plan 3 Task 3 is merged too; the tests here build their graphs by hand.

---

## What the orchestrator is told

Task 3 has the wording; these are the rules it states.

**An approved spec.** A job with a `document_path` attaches a spec the user approved. The orchestrator decides how many implementation plans it needs, 1 to N. One is fine when writing the plan fits in a session and so does executing it; it splits only when a plan or its execution would not fit, along natural seams so plans can run in parallel. For each plan K it emits:

- `plan-K`: kind `plan`, `plan_path` `docs/superpowers/plans/<today>-<feature>-<K>.md` (the date comes from the prompt's Job section, `<feature>` is one kebab-case name for the spec);
- `exec-K`: kind `execute`, the same `plan_path`, `plan_client_id` `plan-K`, and an edge `plan-K -> exec-K`.

Edges between execute tasks only where one plan's code needs another's. The top-level `project` is `{title, spec_path}`, and every task from the spec is placed `independent` with that `new_project_title`.

**Placing every new task.** Every task in `new_tasks` has a `placement` with a one-line reason:

| mode | fields | edges |
|---|---|---|
| `independent` | `new_project_title` | none required |
| `dependency` | `project_id` (a draft or active project) | from it into that project's unstarted tasks |
| `follow_up`, project not done | `project_id` | from some of that project's tasks into it |
| `follow_up`, project done | `new_project_title` + `linked_project_id` | from the finished project's tasks into it |

A draft task with no `project_id` was added by the user. The orchestrator places the oldest one per pass: it sets `replace_task_id` to it and emits it again with a placement, split if too big. `ApplySuggestions` already cancels the replaced draft.

**One deploy task per project.** Each new project gets exactly one `deploy` task, "Integrate, deploy and notify", with edges into it from every task of the project that nothing else waits on. A task joining an existing project gets an edge into that project's deploy task while it is draft or queued. Its prompt: run the tests, deploy the way the app ships, start or restart servers, send an ntfy message saying what is new and how to try it, call `complete_task`.

**Every task.** At most 50% of a context window (`estimated_context_pct`). Leaves main green. Minimal acyclic edges, each with a reason. Never an edge into a task that has started: an edge's `to_id` names a draft or queued task only. Self-contained prompts that also say: commit and leave a clean tree, do not merge or run `finishing-a-development-branch`, do not call `orchestrate_app`/`orchestrate_project`; only the deploy task deploys. Plan tasks use `writing-plans`, save to their `plan_path`, commit, skip the Execution Handoff. Execute tasks use `subagent-driven-development` on their `plan_path`.

## Decisions

- **The runner checks the output before posting it.** `CheckSuggestions` catches what the runner can see: unknown kinds and modes; a placement that is missing or has no reason; placement fields that do not fit the mode; joining a done project, or linking one that is not done; a project id not in the app; a plan task with no `plan_path`; an execute task whose `plan_client_id` is not a new plan task with the same `plan_path`; duplicate `client_id`s; a new project without exactly one deploy task; a second live deploy task in an existing project; a top-level `project` that no task starts; an edge into a started task; an edge with no reason. It returns every problem at once, and the runner posts them as the job's error. It does not check cycles (`AddDependency` already rejects them) and rewrites nothing. Plan 6 repeats the graph checks in the server, where they are authoritative.
- **No spec, still placed.** A job without a document places unplaced drafts and titles untitled ones. The Job section says which case applies.
- **`--tools Read,Grep,Glob`.** `claude --help` (2.1.346) reads: `--tools <tools...>  Built-in tools to make available: "" for none, "default" for the default set, or tool names (e.g. "Bash,Edit,Read")`. It takes one comma-separated argument. The prompt goes in on stdin, so the variadic flag swallows nothing after it.
- **The repo must exist.** `Run` returns an error before starting `clauto` when `~/c/<app>` is missing, instead of running in the runner's own directory and reading the wrong code.
- **Today's date is injected** through `Orchestrator.Now` (nil means `time.Now`), so plan paths are dated and tests are stable.

## Not in this plan

- The `writing-plans` skill edit (plan 10). Until then a plan task's prompt tells the session to skip the orchestrate call and the Execution Handoff.
- Creating projects from placements, linking follow-ups, re-wiring deploy tasks and the server-side edge guard (plan 6, `ApplySuggestions`). Until then the server stores suggested tasks as kind `task` with no project.
- The orchestrate job queue and its statuses (plan 5), notifying on the deploy task (plan 7), drawing projects in the app (plan 8).
- A live run against Claude. The tests use a fake `clauto`.

## Files

| File | Change |
|---|---|
| `internal/runner/orchestrator.go` | Prompt, schema, `project` in the payload, `Now`, `--tools`, `cmd.Dir`, `CheckSuggestions` call |
| `internal/runner/orchestrator_test.go` | Parsing, schema, prompt and invocation tests |
| `internal/runner/suggestions_check.go` (new) | `CheckSuggestions` and its helpers |
| `internal/runner/suggestions_check_test.go` (new) | Accepts good passes, rejects each broken rule |
| `docs/ROADMAP.md` | Sections 4 and 5, the M6 entry, the M8 tracker |

## Order

Run the tasks in order; each leaves the tree green. A `diff` block is an edit against the file as the previous task left it; if the context has moved, apply the same change by hand. This plan's code was built in a scratch clone with plan 3 Task 1 applied first, and `go vet ./... && go test -race ./...` passed after each task.

---

### Task 1: Parse the project, kinds and placements

**Files:**
- Modify: `internal/runner/orchestrator.go` (`orchestratorJSONSchema`, `orchestratorPayload`, `ParseOrchestratorOutput`)
- Test: `internal/runner/orchestrator_test.go`

- [ ] **Step 1: Write the failing tests**

In `internal/runner/orchestrator_test.go`, replace the import block with:

```go
import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"claudio/internal/model"
)
```

and append:

```go
// What the new prompt asks for: a project from the spec, a plan/execute pair, its deploy task.
const specOutput = `{"structured_output":{
  "summary": "One plan is enough.",
  "project": {"title": "Dark mode", "spec_path": "docs/superpowers/specs/2026-12-21-dark-mode.md"},
  "new_tasks": [
    {"client_id": "plan-1", "title": "Write plan 1", "prompt": "write it", "kind": "plan",
     "plan_path": "docs/superpowers/plans/2026-12-21-dark-mode-1.md", "estimated_context_pct": 30,
     "placement": {"mode": "independent", "new_project_title": "Dark mode", "reason": "new feature"}},
    {"client_id": "exec-1", "title": "Execute plan 1", "prompt": "run it", "kind": "execute",
     "plan_path": "docs/superpowers/plans/2026-12-21-dark-mode-1.md", "plan_client_id": "plan-1",
     "placement": {"mode": "independent", "new_project_title": "Dark mode", "reason": "new feature"}},
    {"client_id": "deploy", "title": "Integrate, deploy and notify", "prompt": "ship it", "kind": "deploy",
     "placement": {"mode": "independent", "new_project_title": "Dark mode", "reason": "ends the project"}}
  ],
  "edges": [
    {"from_kind": "task", "from_client_id": "plan-1", "to_client_id": "exec-1", "reason": "executes the plan"},
    {"from_kind": "task", "from_client_id": "exec-1", "to_client_id": "deploy", "reason": "ships the code"}
  ]
}}`

func TestParseOrchestratorOutputReadsProjectKindsAndPlacement(t *testing.T) {
	req, err := ParseOrchestratorOutput(specOutput, 7)
	if err != nil {
		t.Fatalf("ParseOrchestratorOutput: %v", err)
	}
	planPath := "docs/superpowers/plans/2026-12-21-dark-mode-1.md"
	placed := func(reason string) *model.Placement {
		return &model.Placement{Mode: model.PlacementIndependent, NewProjectTitle: "Dark mode", Reason: reason}
	}
	want := model.SuggestionsRequest{
		JobID:   7,
		Project: &model.SuggestedProject{Title: "Dark mode", SpecPath: "docs/superpowers/specs/2026-12-21-dark-mode.md"},
		NewTasks: []model.SuggestedTask{
			{ClientID: "plan-1", Title: "Write plan 1", Prompt: "write it", Kind: model.TaskKindPlan, PlanPath: planPath, Placement: placed("new feature")},
			{ClientID: "exec-1", Title: "Execute plan 1", Prompt: "run it", Kind: model.TaskKindExecute, PlanPath: planPath, PlanClientID: "plan-1", Placement: placed("new feature")},
			{ClientID: "deploy", Title: "Integrate, deploy and notify", Prompt: "ship it", Kind: model.TaskKindDeploy, Placement: placed("ends the project")},
		},
		Edges: []model.SuggestedEdge{
			{FromKind: "task", FromClientID: "plan-1", ToClientID: "exec-1", Reason: "executes the plan"},
			{FromKind: "task", FromClientID: "exec-1", ToClientID: "deploy", Reason: "ships the code"},
		},
	}
	if !reflect.DeepEqual(req, want) {
		t.Fatalf("got  %+v\nwant %+v", req, want)
	}
}

func TestParseOrchestratorOutputPlacesIntoExistingProjects(t *testing.T) {
	raw := `{"structured_output":{"summary":"placed","new_tasks":[
	  {"client_id":"a","title":"A","prompt":"do a","kind":"task","placement":{"mode":"dependency","project_id":3,"reason":"3 needs it"}},
	  {"client_id":"b","title":"B","prompt":"do b","kind":"task","placement":{"mode":"follow_up","new_project_title":"M7 fixes","linked_project_id":2,"reason":"M7 is done"}}
	],"edges":[]}}`
	req, err := ParseOrchestratorOutput(raw, 1)
	if err != nil {
		t.Fatal(err)
	}
	if req.Project != nil {
		t.Fatalf("project = %+v, want none", req.Project)
	}
	a, b := req.NewTasks[0].Placement, req.NewTasks[1].Placement
	if a.Mode != model.PlacementDependency || a.ProjectID == nil || *a.ProjectID != 3 || a.Reason != "3 needs it" {
		t.Fatalf("a placement = %+v", a)
	}
	if b.Mode != model.PlacementFollowUp || b.LinkedProjectID == nil || *b.LinkedProjectID != 2 || b.NewProjectTitle != "M7 fixes" || b.ProjectID != nil {
		t.Fatalf("b placement = %+v", b)
	}
}

// The schema is what makes the model emit these names, so pin them to the plan 3 contract.
func TestOrchestratorSchemaAsksForTheContract(t *testing.T) {
	type prop struct {
		Required   []string        `json:"required"`
		Enum       []string        `json:"enum"`
		Properties map[string]prop `json:"properties"`
		Items      *prop           `json:"items"`
	}
	var s prop
	if err := json.Unmarshal([]byte(orchestratorJSONSchema), &s); err != nil {
		t.Fatalf("schema is not JSON: %v", err)
	}
	task := s.Properties["new_tasks"].Items
	if task == nil {
		t.Fatal("new_tasks has no items")
	}
	for _, f := range []string{"client_id", "title", "prompt", "kind", "placement"} {
		if !slices.Contains(task.Required, f) {
			t.Errorf("new_tasks[] does not require %s", f)
		}
	}
	for _, f := range []string{"plan_path", "plan_client_id", "estimated_context_pct"} {
		if _, ok := task.Properties[f]; !ok {
			t.Errorf("new_tasks[] has no %s", f)
		}
	}
	kinds := []string{model.TaskKindTask, model.TaskKindPlan, model.TaskKindExecute, model.TaskKindDeploy}
	if got := task.Properties["kind"].Enum; !slices.Equal(got, kinds) {
		t.Errorf("kind enum = %v, want %v", got, kinds)
	}
	placement := task.Properties["placement"]
	modes := []string{model.PlacementIndependent, model.PlacementDependency, model.PlacementFollowUp}
	if got := placement.Properties["mode"].Enum; !slices.Equal(got, modes) {
		t.Errorf("placement.mode enum = %v, want %v", got, modes)
	}
	for _, f := range []string{"project_id", "new_project_title", "linked_project_id", "reason"} {
		if _, ok := placement.Properties[f]; !ok {
			t.Errorf("placement has no %s", f)
		}
	}
	if !slices.Equal(placement.Required, []string{"mode", "reason"}) {
		t.Errorf("placement requires %v, want [mode reason]", placement.Required)
	}
	project := s.Properties["project"]
	if _, ok := project.Properties["title"]; !ok || !slices.Contains(project.Required, "spec_path") {
		t.Errorf("project = %+v, want title and a required spec_path", project)
	}
}
```

- [ ] **Step 2: Run them to see them fail**

Run: `go test ./internal/runner/ -run 'ReadsProject|SchemaAsksFor'`
Expected: FAIL. `TestParseOrchestratorOutputReadsProjectKindsAndPlacement` shows `Project:<nil>` on the got line; `TestOrchestratorSchemaAsksForTheContract` reports `new_tasks[] does not require kind` and the missing enums.

- [ ] **Step 3: Extend the schema and the payload**

```diff
diff --git a/internal/runner/orchestrator.go b/internal/runner/orchestrator.go
index 7f5a1e3..597d5db 100644
--- a/internal/runner/orchestrator.go
+++ b/internal/runner/orchestrator.go
@@ -28,15 +28,37 @@ const orchestratorJSONSchema = `{
   "required": ["summary", "new_tasks", "edges"],
   "properties": {
     "summary": { "type": "string" },
+    "project": {
+      "type": "object",
+      "required": ["title", "spec_path"],
+      "properties": {
+        "title": { "type": "string" },
+        "spec_path": { "type": "string" }
+      }
+    },
     "replace_task_id": { "type": "integer" },
     "new_tasks": {
       "type": "array",
       "items": {
         "type": "object",
-        "required": ["client_id", "title", "prompt"],
+        "required": ["client_id", "title", "prompt", "kind", "placement"],
         "properties": {
           "client_id": { "type": "string" },
           "title": { "type": "string" },
+          "kind": { "type": "string", "enum": ["task", "plan", "execute", "deploy"] },
+          "plan_path": { "type": "string" },
+          "plan_client_id": { "type": "string" },
+          "placement": {
+            "type": "object",
+            "required": ["mode", "reason"],
+            "properties": {
+              "mode": { "type": "string", "enum": ["independent", "dependency", "follow_up"] },
+              "project_id": { "type": "integer" },
+              "new_project_title": { "type": "string" },
+              "linked_project_id": { "type": "integer" },
+              "reason": { "type": "string" }
+            }
+          },
           "repo": { "type": "string" },
           "seam": { "type": "string" },
           "estimated_context_pct": { "type": "integer" },
@@ -143,11 +165,12 @@ func buildOrchestratorPrompt(repoDir string, graph model.AppGraph, job model.Orc
 }
 
 type orchestratorPayload struct {
-	Summary       string                `json:"summary"`
-	ReplaceTaskID *int64                `json:"replace_task_id,omitempty"`
-	NewTasks      []model.SuggestedTask `json:"new_tasks"`
-	Edges         []model.SuggestedEdge `json:"edges"`
-	Titles        map[string]string     `json:"titles,omitempty"`
+	Summary       string                  `json:"summary"`
+	Project       *model.SuggestedProject `json:"project,omitempty"`
+	ReplaceTaskID *int64                  `json:"replace_task_id,omitempty"`
+	NewTasks      []model.SuggestedTask   `json:"new_tasks"`
+	Edges         []model.SuggestedEdge   `json:"edges"`
+	Titles        map[string]string       `json:"titles,omitempty"`
 }
 
 type claudeEnvelope struct {
@@ -181,6 +204,7 @@ func ParseOrchestratorOutput(stdout string, jobID int64) (model.SuggestionsReque
 	}
 	req := model.SuggestionsRequest{
 		JobID:         jobID,
+		Project:       p.Project,
 		ReplaceTaskID: p.ReplaceTaskID,
 		NewTasks:      p.NewTasks,
 		Edges:         p.Edges,
```

- [ ] **Step 4: Run the tests**

Run: `go vet ./internal/runner/ && go test ./internal/runner/`
Expected: `ok  	claudio/internal/runner`.

- [ ] **Step 5: Commit**

```bash
git add internal/runner/orchestrator.go internal/runner/orchestrator_test.go
git commit -m "Orchestrator schema asks for project, kind, plan path and placement" -m "Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---

### Task 2: Reject output that breaks the rules

**Files:**
- Create: `internal/runner/suggestions_check.go`, `internal/runner/suggestions_check_test.go`
- Modify: `internal/runner/orchestrator.go` (`Run`)
- Test: `internal/runner/orchestrator_test.go`

- [ ] **Step 1: Write the failing tests**

Create `internal/runner/suggestions_check_test.go`:

```go
package runner

import (
	"strings"
	"testing"

	"claudio/internal/model"
)

func ptr(v int64) *int64 { return &v }

// checkGraph has an active project 1 (a running task 10, its queued deploy task 11, a draft 12)
// and a done project 2 (a done task 20 and its done deploy task 21).
func checkGraph() model.AppGraph {
	task := func(id, project int64, kind, status string) model.GraphNode {
		return model.GraphNode{Kind: "task", ID: id, Task: &model.Task{ID: id, App: "claudio", ProjectID: ptr(project), Kind: kind, Status: status}}
	}
	return model.AppGraph{
		App: "claudio",
		Projects: []model.Project{
			{ID: 1, App: "claudio", Title: "Apps", Status: model.ProjectStatusActive},
			{ID: 2, App: "claudio", Title: "Graph UI", Status: model.ProjectStatusDone},
		},
		Nodes: []model.GraphNode{
			task(10, 1, model.TaskKindTask, model.TaskStatusRunning),
			task(11, 1, model.TaskKindDeploy, model.TaskStatusQueued),
			task(12, 1, model.TaskKindTask, model.TaskStatusDraft),
			task(20, 2, model.TaskKindTask, model.TaskStatusDone),
			task(21, 2, model.TaskKindDeploy, model.TaskStatusDone),
		},
	}
}

func TestCheckSuggestionsAcceptsTheSpecPass(t *testing.T) {
	req, err := ParseOrchestratorOutput(specOutput, 7)
	if err != nil {
		t.Fatal(err)
	}
	if err := CheckSuggestions(req, checkGraph()); err != nil {
		t.Fatalf("CheckSuggestions: %v", err)
	}
}

func TestCheckSuggestionsAcceptsPlacementsIntoExistingProjects(t *testing.T) {
	req := model.SuggestionsRequest{
		NewTasks: []model.SuggestedTask{
			{ClientID: "a", Title: "A", Prompt: "a", Kind: model.TaskKindTask,
				Placement: &model.Placement{Mode: model.PlacementDependency, ProjectID: ptr(1), Reason: "12 needs it"}},
			{ClientID: "b", Title: "B", Prompt: "b", Kind: model.TaskKindTask,
				Placement: &model.Placement{Mode: model.PlacementFollowUp, ProjectID: ptr(1), Reason: "waits on 10"}},
			{ClientID: "c", Title: "C", Prompt: "c", Kind: model.TaskKindTask,
				Placement: &model.Placement{Mode: model.PlacementFollowUp, NewProjectTitle: "Graph UI fixes", LinkedProjectID: ptr(2), Reason: "Graph UI is done"}},
			{ClientID: "c-deploy", Title: "Integrate, deploy and notify", Prompt: "ship", Kind: model.TaskKindDeploy,
				Placement: &model.Placement{Mode: model.PlacementFollowUp, NewProjectTitle: "Graph UI fixes", LinkedProjectID: ptr(2), Reason: "ends the project"}},
		},
		Edges: []model.SuggestedEdge{
			{FromKind: "task", FromClientID: "a", ToID: 12, Reason: "12 uses a"},
			{FromKind: "task", FromClientID: "a", ToID: 11, Reason: "the deploy task ships a"},
			{FromKind: "task", FromID: 10, ToClientID: "b", Reason: "b builds on 10"},
			{FromKind: "task", FromClientID: "b", ToID: 11, Reason: "the deploy task ships b"},
			{FromKind: "task", FromID: 20, ToClientID: "c", Reason: "c fixes 20"},
			{FromKind: "task", FromClientID: "c", ToClientID: "c-deploy", Reason: "ships c"},
		},
	}
	if err := CheckSuggestions(req, checkGraph()); err != nil {
		t.Fatalf("CheckSuggestions: %v", err)
	}
}

func TestCheckSuggestionsRejectsBrokenRules(t *testing.T) {
	placed := &model.Placement{Mode: model.PlacementIndependent, NewProjectTitle: "New", Reason: "new"}
	deploy := model.SuggestedTask{ClientID: "deploy", Title: "Deploy", Prompt: "ship", Kind: model.TaskKindDeploy, Placement: placed}
	withDeploy := func(ts ...model.SuggestedTask) []model.SuggestedTask { return append(ts, deploy) }
	cases := []struct {
		name string
		req  model.SuggestionsRequest
		want string
	}{
		{"no placement", model.SuggestionsRequest{NewTasks: []model.SuggestedTask{
			{ClientID: "a", Kind: model.TaskKindTask}}},
			`task "a": no placement`},
		{"no reason", model.SuggestionsRequest{NewTasks: withDeploy(
			model.SuggestedTask{ClientID: "a", Kind: model.TaskKindTask, Placement: &model.Placement{Mode: model.PlacementIndependent, NewProjectTitle: "New"}})},
			"placement has no reason"},
		{"unknown kind", model.SuggestionsRequest{NewTasks: withDeploy(
			model.SuggestedTask{ClientID: "a", Kind: "review", Placement: placed})},
			`unknown kind "review"`},
		{"unknown mode", model.SuggestionsRequest{NewTasks: []model.SuggestedTask{
			{ClientID: "a", Kind: model.TaskKindTask, Placement: &model.Placement{Mode: "orphan", Reason: "r"}}}},
			`unknown placement mode "orphan"`},
		{"plan without path", model.SuggestionsRequest{NewTasks: withDeploy(
			model.SuggestedTask{ClientID: "plan-1", Kind: model.TaskKindPlan, Placement: placed})},
			"a plan task needs a plan_path"},
		{"execute without its plan", model.SuggestionsRequest{NewTasks: withDeploy(
			model.SuggestedTask{ClientID: "exec-1", Kind: model.TaskKindExecute, PlanPath: "p.md", PlanClientID: "plan-1", Placement: placed})},
			`plan_client_id "plan-1" is not a new task`},
		{"execute reads another path", model.SuggestionsRequest{NewTasks: withDeploy(
			model.SuggestedTask{ClientID: "plan-1", Kind: model.TaskKindPlan, PlanPath: "p1.md", Placement: placed},
			model.SuggestedTask{ClientID: "exec-1", Kind: model.TaskKindExecute, PlanPath: "p2.md", PlanClientID: "plan-1", Placement: placed})},
			`plan_path "p2.md" is not its plan task's "p1.md"`},
		{"duplicate client_id", model.SuggestionsRequest{NewTasks: withDeploy(
			model.SuggestedTask{ClientID: "a", Kind: model.TaskKindTask, Placement: placed},
			model.SuggestedTask{ClientID: "a", Kind: model.TaskKindTask, Placement: placed})},
			`client_id "a" is used by two tasks`},
		{"new project without deploy", model.SuggestionsRequest{NewTasks: []model.SuggestedTask{
			{ClientID: "a", Kind: model.TaskKindTask, Placement: placed}}},
			`new project "New" has 0 deploy tasks, want exactly 1`},
		{"new project with two deploys", model.SuggestionsRequest{NewTasks: withDeploy(
			model.SuggestedTask{ClientID: "deploy-2", Kind: model.TaskKindDeploy, Placement: placed})},
			`new project "New" has 2 deploy tasks`},
		{"second deploy in an existing project", model.SuggestionsRequest{NewTasks: []model.SuggestedTask{
			{ClientID: "d", Kind: model.TaskKindDeploy, Placement: &model.Placement{Mode: model.PlacementDependency, ProjectID: ptr(1), Reason: "r"}}}},
			"project 1 (Apps) would have 2 deploy tasks"},
		{"join a done project", model.SuggestionsRequest{NewTasks: []model.SuggestedTask{
			{ClientID: "a", Kind: model.TaskKindTask, Placement: &model.Placement{Mode: model.PlacementFollowUp, ProjectID: ptr(2), Reason: "r"}}}},
			"project 2 is done: start a new project linked to it instead"},
		{"link an active project", model.SuggestionsRequest{NewTasks: []model.SuggestedTask{
			{ClientID: "a", Kind: model.TaskKindTask, Placement: &model.Placement{Mode: model.PlacementFollowUp, NewProjectTitle: "X", LinkedProjectID: ptr(1), Reason: "r"}},
			{ClientID: "d", Kind: model.TaskKindDeploy, Placement: &model.Placement{Mode: model.PlacementFollowUp, NewProjectTitle: "X", LinkedProjectID: ptr(1), Reason: "r"}}}},
			"linked project 1 is active, not done"},
		{"unknown project", model.SuggestionsRequest{NewTasks: []model.SuggestedTask{
			{ClientID: "a", Kind: model.TaskKindTask, Placement: &model.Placement{Mode: model.PlacementDependency, ProjectID: ptr(9), Reason: "r"}}}},
			"project 9 is not one of this app's projects"},
		{"dependency without project", model.SuggestionsRequest{NewTasks: withDeploy(
			model.SuggestedTask{ClientID: "a", Kind: model.TaskKindTask, Placement: &model.Placement{Mode: model.PlacementDependency, NewProjectTitle: "New", Reason: "r"}})},
			"dependency needs project_id and nothing else"},
		{"spec project nobody starts", model.SuggestionsRequest{Project: &model.SuggestedProject{Title: "Spec", SpecPath: "s.md"}, NewTasks: withDeploy()},
			`project "Spec" is not started by any new task`},
		{"edge into a running task", model.SuggestionsRequest{Edges: []model.SuggestedEdge{
			{FromKind: "task", FromID: 12, ToID: 10, Reason: "r"}}},
			"edge into task 10, which is running"},
		{"edge into a done task", model.SuggestionsRequest{Edges: []model.SuggestedEdge{
			{FromKind: "task", FromID: 12, ToID: 20, Reason: "r"}}},
			"edge into task 20, which is done"},
		{"edge without reason", model.SuggestionsRequest{Edges: []model.SuggestedEdge{
			{FromKind: "task", FromID: 10, ToID: 12}}},
			"edge #10 -> #12 has no reason"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := CheckSuggestions(tc.req, checkGraph())
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want it to contain %q", err, tc.want)
			}
		})
	}
}
```

`specOutput` is the constant Task 1 added to `orchestrator_test.go`.

In `internal/runner/orchestrator_test.go`, give the existing fake `clauto` a placed task and the graph its project, and add a test that `Run` refuses a pass with no placement:

```diff
diff --git a/internal/runner/orchestrator_test.go b/internal/runner/orchestrator_test.go
index 77c54ff..79f1a44 100644
--- a/internal/runner/orchestrator_test.go
+++ b/internal/runner/orchestrator_test.go
@@ -7,6 +7,7 @@ import (
 	"path/filepath"
 	"reflect"
 	"slices"
+	"strings"
 	"testing"
 
 	"claudio/internal/model"
@@ -33,12 +34,12 @@ func TestInvokeOrchestratorWithFakeClauto(t *testing.T) {
 	fake := filepath.Join(tmp, "clauto")
 	script := `#!/bin/sh
 echo "cswap banner: active account test@example.com"
-echo '{"structured_output":{"summary":"ok","new_tasks":[{"client_id":"a","title":"Task A","prompt":"Do A"}],"edges":[]}}'
+echo '{"structured_output":{"summary":"ok","new_tasks":[{"client_id":"a","title":"Task A","prompt":"Do A","kind":"task","placement":{"mode":"dependency","project_id":1,"reason":"Apps needs it"}}],"edges":[]}}'
 `
 	os.WriteFile(fake, []byte(script), 0755)
 
 	o := &Orchestrator{ClautoBin: fake, Model: "sonnet"}
-	g := model.AppGraph{App: "claudio"}
+	g := model.AppGraph{App: "claudio", Projects: []model.Project{{ID: 1, App: "claudio", Title: "Apps", Status: model.ProjectStatusActive}}}
 	job := model.OrchestrateJob{ID: 4, App: "claudio"}
 	req, err := o.Run(context.Background(), tmp, g, job)
 	if err != nil {
@@ -165,3 +166,19 @@ func TestOrchestratorSchemaAsksForTheContract(t *testing.T) {
 		t.Errorf("project = %+v, want title and a required spec_path", project)
 	}
 }
+
+func TestOrchestratorRunRejectsOutputThatBreaksTheRules(t *testing.T) {
+	tmp := t.TempDir()
+	fake := filepath.Join(tmp, "clauto")
+	script := `#!/bin/sh
+echo '{"structured_output":{"summary":"ok","new_tasks":[{"client_id":"a","title":"Task A","prompt":"Do A","kind":"task"}],"edges":[]}}'
+`
+	if err := os.WriteFile(fake, []byte(script), 0755); err != nil {
+		t.Fatal(err)
+	}
+	o := &Orchestrator{ClautoBin: fake}
+	_, err := o.Run(context.Background(), tmp, model.AppGraph{App: "claudio"}, model.OrchestrateJob{ID: 4, App: "claudio"})
+	if err == nil || !strings.Contains(err.Error(), `task "a": no placement`) {
+		t.Fatalf("Run error = %v, want the missing placement", err)
+	}
+}
```

- [ ] **Step 2: Run them to see them fail**

Run: `go test ./internal/runner/`
Expected: build failure, `undefined: CheckSuggestions`.

- [ ] **Step 3: Write `CheckSuggestions`**

Create `internal/runner/suggestions_check.go`:

```go
package runner

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"claudio/internal/model"
)

// CheckSuggestions rejects orchestrator output that breaks the prompt's hard rules, so a bad pass
// fails where the user can see it instead of wiring a broken graph. It checks what the runner
// can see: the output itself and the app graph the pass was given. It returns every problem at once.
func CheckSuggestions(req model.SuggestionsRequest, graph model.AppGraph) error {
	var errs []error
	fail := func(format string, a ...any) { errs = append(errs, fmt.Errorf(format, a...)) }

	tasks := map[int64]model.Task{}
	liveDeploys := map[int64]int{} // project id -> deploy tasks that are not cancelled
	for _, n := range graph.Nodes {
		if n.Task == nil {
			continue
		}
		tasks[n.Task.ID] = *n.Task
		if n.Task.ProjectID != nil && n.Task.Kind == model.TaskKindDeploy && n.Task.Status != model.TaskStatusCancelled {
			liveDeploys[*n.Task.ProjectID]++
		}
	}
	projects := map[int64]model.Project{}
	for _, p := range graph.Projects {
		projects[p.ID] = p
	}

	byClientID := map[string]model.SuggestedTask{}
	for _, t := range req.NewTasks {
		if _, dup := byClientID[t.ClientID]; dup {
			fail("client_id %q is used by two tasks", t.ClientID)
		}
		byClientID[t.ClientID] = t
	}

	newDeploys := map[string]int{} // project key -> deploy tasks in this output
	var newProjects []string       // titles of the projects this output starts, in order
	for _, t := range req.NewTasks {
		errs = append(errs, checkTask(t, byClientID, projects)...)
		if t.Placement == nil {
			continue
		}
		key := projectKey(t.Placement)
		if t.Placement.ProjectID == nil && t.Placement.NewProjectTitle != "" && !slices.Contains(newProjects, t.Placement.NewProjectTitle) {
			newProjects = append(newProjects, t.Placement.NewProjectTitle)
		}
		if t.Kind == model.TaskKindDeploy {
			newDeploys[key]++
		}
	}
	for _, title := range newProjects {
		if n := newDeploys["new:"+title]; n != 1 {
			fail("new project %q has %d deploy tasks, want exactly 1", title, n)
		}
	}
	for id, p := range projects {
		added := newDeploys[fmt.Sprintf("id:%d", id)]
		if added > 0 && liveDeploys[id]+added > 1 {
			fail("project %d (%s) would have %d deploy tasks, want exactly 1", id, p.Title, liveDeploys[id]+added)
		}
	}
	if req.Project != nil && !slices.Contains(newProjects, req.Project.Title) {
		fail("project %q is not started by any new task (placement independent with that new_project_title)", req.Project.Title)
	}

	for _, e := range req.Edges {
		if strings.TrimSpace(e.Reason) == "" {
			fail("edge %s -> %s has no reason", edgeEnd(e.FromID, e.FromClientID), edgeEnd(e.ToID, e.ToClientID))
		}
		if e.ToID == 0 {
			continue
		}
		if to, ok := tasks[e.ToID]; ok && to.Status != model.TaskStatusDraft && to.Status != model.TaskStatusQueued {
			fail("edge into task %d, which is %s: only draft or queued tasks can gain a dependency", e.ToID, to.Status)
		}
	}
	return errors.Join(errs...)
}

// checkTask checks one new task's kind, plan fields and placement.
func checkTask(t model.SuggestedTask, byClientID map[string]model.SuggestedTask, projects map[int64]model.Project) []error {
	var errs []error
	fail := func(format string, a ...any) {
		errs = append(errs, fmt.Errorf("task %q: "+format, append([]any{t.ClientID}, a...)...))
	}

	switch t.Kind {
	case "", model.TaskKindTask, model.TaskKindDeploy:
	case model.TaskKindPlan:
		if t.PlanPath == "" {
			fail("a plan task needs a plan_path")
		}
	case model.TaskKindExecute:
		plan, ok := byClientID[t.PlanClientID]
		switch {
		case !ok:
			fail("plan_client_id %q is not a new task", t.PlanClientID)
		case plan.Kind != model.TaskKindPlan:
			fail("plan_client_id %q is a %q task, not a plan task", t.PlanClientID, plan.Kind)
		case plan.PlanPath != t.PlanPath:
			fail("plan_path %q is not its plan task's %q", t.PlanPath, plan.PlanPath)
		}
	default:
		fail("unknown kind %q", t.Kind)
	}

	p := t.Placement
	if p == nil {
		fail("no placement")
		return errs
	}
	if strings.TrimSpace(p.Reason) == "" {
		fail("placement has no reason")
	}
	joins := p.ProjectID != nil && p.NewProjectTitle == "" && p.LinkedProjectID == nil
	starts := p.ProjectID == nil && p.NewProjectTitle != ""
	switch p.Mode {
	case model.PlacementIndependent:
		if !starts || p.LinkedProjectID != nil {
			fail("independent needs new_project_title and nothing else")
		}
	case model.PlacementDependency:
		if !joins {
			fail("dependency needs project_id and nothing else")
		}
	case model.PlacementFollowUp:
		if !joins && !(starts && p.LinkedProjectID != nil) {
			fail("follow_up needs project_id, or new_project_title with linked_project_id")
		}
	default:
		fail("unknown placement mode %q", p.Mode)
	}
	if p.ProjectID != nil {
		switch pr, ok := projects[*p.ProjectID]; {
		case !ok:
			fail("project %d is not one of this app's projects", *p.ProjectID)
		case pr.Status == model.ProjectStatusDone:
			fail("project %d is done: start a new project linked to it instead", *p.ProjectID)
		}
	}
	if p.LinkedProjectID != nil {
		switch pr, ok := projects[*p.LinkedProjectID]; {
		case !ok:
			fail("linked project %d is not one of this app's projects", *p.LinkedProjectID)
		case pr.Status != model.ProjectStatusDone:
			fail("linked project %d is %s, not done: join it with project_id instead", *p.LinkedProjectID, pr.Status)
		}
	}
	return errs
}

// projectKey names the project a placement puts its task in: an existing one by id, a new one by title.
func projectKey(p *model.Placement) string {
	if p.ProjectID != nil {
		return fmt.Sprintf("id:%d", *p.ProjectID)
	}
	return "new:" + p.NewProjectTitle
}

func edgeEnd(id int64, clientID string) string {
	if clientID != "" {
		return clientID
	}
	return fmt.Sprintf("#%d", id)
}
```

- [ ] **Step 4: Check the output in `Run`**

```diff
diff --git a/internal/runner/orchestrator.go b/internal/runner/orchestrator.go
index 597d5db..ae8bff0 100644
--- a/internal/runner/orchestrator.go
+++ b/internal/runner/orchestrator.go
@@ -126,7 +126,14 @@ func (o *Orchestrator) Run(ctx context.Context, repoDir string, graph model.AppG
 	if err := cmd.Run(); err != nil {
 		return model.SuggestionsRequest{}, fmt.Errorf("clauto -p failed: %v (stderr: %s)", err, strings.TrimSpace(stderr.String()))
 	}
-	return ParseOrchestratorOutput(stdout.String(), job.ID)
+	req, err := ParseOrchestratorOutput(stdout.String(), job.ID)
+	if err != nil {
+		return model.SuggestionsRequest{}, err
+	}
+	if err := CheckSuggestions(req, graph); err != nil {
+		return model.SuggestionsRequest{}, fmt.Errorf("orchestrator output breaks the rules: %w", err)
+	}
+	return req, nil
 }
 
 func buildOrchestratorPrompt(repoDir string, graph model.AppGraph, job model.OrchestrateJob) (string, error) {
```

- [ ] **Step 5: Run the tests**

Run: `go vet ./internal/runner/ && go test ./internal/runner/`
Expected: `ok  	claudio/internal/runner`. A failing `TestCheckSuggestionsRejectsBrokenRules/<case>` names the case and the error that came back.

- [ ] **Step 6: Commit**

```bash
git add internal/runner/suggestions_check.go internal/runner/suggestions_check_test.go internal/runner/orchestrator.go internal/runner/orchestrator_test.go
git commit -m "Runner rejects orchestrator output that breaks its rules" -m "A bad pass now fails as the job's error instead of wiring a broken graph." -m "Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---

### Task 3: The spec-to-plans prompt

**Files:**
- Modify: `internal/runner/orchestrator.go` (`orchestratorSystemPrompt`, `Orchestrator`, `Run`, `buildOrchestratorPrompt`)
- Test: `internal/runner/orchestrator_test.go`

- [ ] **Step 1: Write the failing tests**

Append to `internal/runner/orchestrator_test.go`:

```go
func TestBuildOrchestratorPromptForAnApprovedSpec(t *testing.T) {
	repo := t.TempDir()
	spec := filepath.Join(repo, "docs", "spec.md")
	if err := os.MkdirAll(filepath.Dir(spec), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(spec, []byte("# Dark mode\nEvery screen gets a dark theme."), 0o644); err != nil {
		t.Fatal(err)
	}
	job := model.OrchestrateJob{ID: 3, App: "claudio", DocumentPath: "docs/spec.md", Summary: "spec approved"}
	got, err := buildOrchestratorPrompt(repo, model.AppGraph{App: "claudio", Projects: []model.Project{}}, job, "2026-12-21")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"## Job\nApp: claudio\nToday: 2026-12-21\nTrigger summary: spec approved",
		"This job attaches an approved spec",
		`"projects": []`,
		"## Approved Spec (docs/spec.md)\n# Dark mode\nEvery screen gets a dark theme.",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("prompt is missing %q", want)
		}
	}
}

func TestBuildOrchestratorPromptWithoutASpec(t *testing.T) {
	got, err := buildOrchestratorPrompt(t.TempDir(), model.AppGraph{App: "claudio"}, model.OrchestrateJob{App: "claudio"}, "2026-12-21")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "No spec is attached") || strings.Contains(got, "## Approved Spec") {
		t.Fatalf("prompt without a spec:\n%s", got)
	}
}

// The rules the rest of M8 relies on. If one of these changes, update docs/ROADMAP.md section 4 too.
func TestOrchestratorSystemPromptStatesTheRules(t *testing.T) {
	for _, want := range []string{
		"you have Read, Grep and Glob",
		"Decide how many plans it needs, from 1 to N. One plan is fine when it fits",
		`plan_path "docs/superpowers/plans/<today>-<feature>-<K>.md"`,
		`plan_client_id "plan-K", and an edge plan-K -> exec-K`,
		"- independent: it starts a new project.",
		"- dependency: it joins an existing project",
		"- follow_up: it waits on some of an existing project's tasks",
		"If it is done, start a new project linked to it",
		`exactly one task of kind "deploy"`,
		"at most 50% of an agent's context window",
		"Every edge has a one-line reason. Never make a cycle.",
		"an edge's to_id may only name a draft or queued task",
		"skip the Execution Handoff",
		"do not call orchestrate_app or orchestrate_project",
		"use subagent-driven-development to execute <plan_path>",
	} {
		if !strings.Contains(orchestratorSystemPrompt, want) {
			t.Errorf("system prompt is missing %q", want)
		}
	}
}
```

- [ ] **Step 2: Run them to see them fail**

Run: `go test ./internal/runner/`
Expected: build failure, `too many arguments in call to buildOrchestratorPrompt`.

- [ ] **Step 3: Replace the prompt**

In `internal/runner/orchestrator.go`, replace the whole `orchestratorSystemPrompt` constant with:

```go
const orchestratorSystemPrompt = `You are Claudio's orchestrator. Each job is one pass over one app. You read the app's task graph, and the approved spec when the job attaches one, and return JSON that adds draft tasks, places each of them in a project, and wires the edges between tasks. You change nothing yourself. Your working directory is the app's repository and you have Read, Grep and Glob: look at the code before you decide how big the work is and where it belongs.

Words. An app is one repository. A project is a group of interdependent tasks inside an app, such as one feature. The graph lists the app's projects (id, title, status draft|active|done) and every task with its project_id, kind (task|plan|execute|deploy) and status. A project is done once its deploy task can run or has run. Everything you create is a draft: nothing runs until the user approves it.

## When the job attaches an approved spec
The attached document is a spec the user has approved. Turn it into implementation plans:
1. Decide how many plans it needs, from 1 to N. One plan is fine when it fits: writing the plan fits in one session, and so does executing it. Split into more plans only when one plan, or its execution, would not fit in a session's context window. Split along natural seams (subsystem, layer, repo, milestone) so plans can run in parallel.
2. For each plan K, emit a pair of tasks:
   - "Write plan K": kind "plan", client_id "plan-K", plan_path "docs/superpowers/plans/<today>-<feature>-<K>.md", where <today> is the date in the Job section and <feature> is one short kebab-case name for the whole spec.
   - "Execute plan K": kind "execute", client_id "exec-K", the same plan_path, plan_client_id "plan-K", and an edge plan-K -> exec-K.
   Add an edge exec-J -> exec-K only when plan K's code needs plan J's merged code. A plan task waits on another task only when it cannot be written without that task's result.
3. Set the top-level project to {"title": <a short title for the feature>, "spec_path": <the attached document's path>}, and place every task made from the spec, the deploy task included, as independent with new_project_title equal to that title.

## Place every new task
Give every task in new_tasks a placement with a one-line reason:
- independent: it starts a new project. Set new_project_title; tasks that start the same project use the same title.
- dependency: it joins an existing project (set project_id), and some of that project's tasks that have not started (draft or queued) now wait on it: add edges from it into them.
- follow_up: it waits on some of an existing project's tasks: add edges from those tasks into it. If that project is draft or active, join it with project_id. If it is done, start a new project linked to it: set new_project_title and linked_project_id, not project_id.
A draft task with no project_id was added by the user and still needs a place. Set replace_task_id to the oldest such task and emit it again in new_tasks with its placement, split into several tasks if it is too big. Any others wait for the next pass.

## Every project ends with one deploy task
- Each new project gets exactly one task of kind "deploy", titled "Integrate, deploy and notify" and placed like the project's other tasks. Add an edge into it from every task of the project that no other task of the project waits on, so it runs last.
- When a task joins an existing project, add an edge from it into that project's deploy task, if the deploy task is draft or queued. Add a deploy task to an existing project only when it has none.
- The deploy task's prompt says: run the app's tests on this branch, which starts from main after every other task of the project has merged; deploy the app the way it ships (read its README, CLAUDE.md and scripts: for example the deploy-ios skill or ./deploy for an iOS app, ./activate and ./serve for a server, git-sync for the macmini); start or restart its servers; send an ntfy notification that says what is new and how to try it; then call complete_task.

## Rules for every task
1. Protect the context window (this prevails when in doubt): each task, plan writing and plan execution alike, uses at most 50% of an agent's context window. Set estimated_context_pct, and split anything bigger.
2. Deliver standalone, mergeable value: each task leaves main green (it builds and its tests pass) when merged on its own. When that conflicts with rule 1, keep the task small.
3. Minimal acyclic edges: add A -> B only when B needs A's merged code, schema, contract, written plan or answered question. Every edge has a one-line reason. Never make a cycle.
4. Never add an edge into an existing task that has started: an edge's to_id may only name a draft or queued task. Edges out of running or done tasks are fine.
5. Self-contained prompts: a fresh session reads each prompt and knows nothing else. Name the spec or plan path and the part of it the task covers, the files it owns, the tests to run, and the summary to hand off with complete_task. Every session runs unattended in its own worktree and the runner merges it, so every prompt also says: commit and leave a clean tree; do not merge, and do not run finishing-a-development-branch; do not call orchestrate_app or orchestrate_project. Only the deploy task deploys.
   - A plan task's prompt says: use the writing-plans skill on <these sections> of <spec path>, save the plan to <plan_path>, commit it, do not execute it, skip the Execution Handoff, then call complete_task with a summary of the plan and the names other plans rely on.
   - An execute task's prompt says: use subagent-driven-development to execute <plan_path> task by task, run <tests>, then call complete_task with a summary of what changed.
6. Titles: give short titles to existing draft tasks that have none, in titles.`
```

- [ ] **Step 4: Add `Now` and pass today's date**

Add `"time"` to the imports, after `"strings"`. Then:

```diff
 type Orchestrator struct {
 	ClautoBin string
 	Model     string
+	Now       func() time.Time // the date the orchestrator puts in plan paths; time.Now when nil
 }
```

```diff
-	prompt, err := buildOrchestratorPrompt(repoDir, graph, job)
+	now := o.Now
+	if now == nil {
+		now = time.Now
+	}
+	prompt, err := buildOrchestratorPrompt(repoDir, graph, job, now().Format("2006-01-02"))
```

- [ ] **Step 5: Add the Job section**

Replace the whole `buildOrchestratorPrompt` function with:

```go
func buildOrchestratorPrompt(repoDir string, graph model.AppGraph, job model.OrchestrateJob, today string) (string, error) {
	var b strings.Builder
	b.WriteString(orchestratorSystemPrompt)
	b.WriteString("\n\n## Job\nApp: ")
	b.WriteString(job.App)
	b.WriteString("\nToday: ")
	b.WriteString(today)
	if job.Summary != "" {
		b.WriteString("\nTrigger summary: ")
		b.WriteString(job.Summary)
	}
	if job.DocumentPath != "" {
		b.WriteString("\nThis job attaches an approved spec (below): turn it into plans, then place any draft tasks that have no project.")
	} else {
		b.WriteString("\nNo spec is attached: place the draft tasks that have no project, and title untitled drafts.")
	}
	gJSON, err := json.MarshalIndent(graph, "", "  ")
	if err != nil {
		return "", err
	}
	b.WriteString("\n\n## Current App Graph (JSON)\n```json\n")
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
		b.WriteString("\n## Approved Spec (")
		b.WriteString(job.DocumentPath)
		b.WriteString(")\n")
		b.Write(docBytes)
		b.WriteString("\n")
	}
	return b.String(), nil
}
```

- [ ] **Step 6: Run the tests**

Run: `go vet ./internal/runner/ && go test ./internal/runner/`
Expected: `ok  	claudio/internal/runner`.

- [ ] **Step 7: Commit**

```bash
git add internal/runner/orchestrator.go internal/runner/orchestrator_test.go
git commit -m "Orchestrator prompt: approved spec to plan/execute pairs, placement, one deploy task" -m "Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---

### Task 4: Read-only tools, in the app's repo

**Files:**
- Modify: `internal/runner/orchestrator.go` (`Run`)
- Test: `internal/runner/orchestrator_test.go`

- [ ] **Step 1: Write the failing tests**

Append to `internal/runner/orchestrator_test.go`:

```go
func TestOrchestratorRunsInTheAppRepoWithReadOnlyTools(t *testing.T) {
	bin, repo := t.TempDir(), t.TempDir()
	fake := filepath.Join(bin, "clauto")
	// Records its arguments one per line, and its working directory, next to itself.
	script := `#!/bin/sh
dir=$(dirname "$0")
printf '%s\n' "$@" > "$dir/args"
pwd -P > "$dir/pwd"
echo '{"structured_output":{"summary":"ok","new_tasks":[],"edges":[]}}'
`
	if err := os.WriteFile(fake, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	o := &Orchestrator{ClautoBin: fake}
	if _, err := o.Run(context.Background(), repo, model.AppGraph{App: "claudio"}, model.OrchestrateJob{ID: 1, App: "claudio"}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	args, err := os.ReadFile(filepath.Join(bin, "args"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(args), "\n--tools\nRead,Grep,Glob\n") {
		t.Errorf("clauto args:\n%s\nwant --tools Read,Grep,Glob", args)
	}
	pwd, err := os.ReadFile(filepath.Join(bin, "pwd"))
	if err != nil {
		t.Fatal(err)
	}
	wantDir, err := filepath.EvalSymlinks(repo)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(string(pwd)); got != wantDir {
		t.Errorf("clauto ran in %s, want the app repo %s", got, wantDir)
	}
}

func TestOrchestratorRefusesAMissingAppRepo(t *testing.T) {
	bin := t.TempDir()
	fake := filepath.Join(bin, "clauto")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\ntouch \"$(dirname \"$0\")/ran\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	o := &Orchestrator{ClautoBin: fake}
	_, err := o.Run(context.Background(), filepath.Join(bin, "no-such-app"), model.AppGraph{App: "no-such-app"}, model.OrchestrateJob{App: "no-such-app"})
	if err == nil || !strings.Contains(err.Error(), "is not a directory") {
		t.Fatalf("Run error = %v, want the missing repo", err)
	}
	if _, statErr := os.Stat(filepath.Join(bin, "ran")); statErr == nil {
		t.Fatal("clauto ran without an app repo")
	}
}
```

- [ ] **Step 2: Run them to see them fail**

Run: `go test ./internal/runner/ -run 'AppRepo'`
Expected: FAIL. The first test prints the recorded args with an empty line after `--tools` (today's `--tools ""`); the second gets `no JSON object found in orchestrator output`, because `clauto` ran.

- [ ] **Step 3: Pass the tools and require the repo**

```diff
diff --git a/internal/runner/orchestrator.go b/internal/runner/orchestrator.go
index 5c60d71..46b0667 100644
--- a/internal/runner/orchestrator.go
+++ b/internal/runner/orchestrator.go
@@ -116,6 +116,10 @@ const orchestratorJSONSchema = `{
   }
 }`
 
+// orchestratorTools are the built-in tools the orchestrator gets (claude --tools): enough to read
+// the app's code when it sizes plans and places tasks, and nothing that changes it.
+const orchestratorTools = "Read,Grep,Glob"
+
 type Orchestrator struct {
 	ClautoBin string
 	Model     string
@@ -131,6 +135,9 @@ func (o *Orchestrator) Run(ctx context.Context, repoDir string, graph model.AppG
 	if mdl == "" {
 		mdl = "sonnet"
 	}
+	if info, err := os.Stat(repoDir); err != nil || !info.IsDir() {
+		return model.SuggestionsRequest{}, fmt.Errorf("app repo %q is not a directory: the orchestrator reads its code there", repoDir)
+	}
 	now := o.Now
 	if now == nil {
 		now = time.Now
@@ -144,13 +151,9 @@ func (o *Orchestrator) Run(ctx context.Context, repoDir string, graph model.AppG
 		"--model", mdl,
 		"--output-format", "json",
 		"--json-schema", orchestratorJSONSchema,
-		"--tools", "",
+		"--tools", orchestratorTools,
 	)
-	if repoDir != "" {
-		if _, statErr := os.Stat(repoDir); statErr == nil {
-			cmd.Dir = repoDir
-		}
-	}
+	cmd.Dir = repoDir
 	cmd.Stdin = strings.NewReader(prompt)
 	var stdout, stderr bytes.Buffer
 	cmd.Stdout = &stdout
```

- [ ] **Step 4: Run every test**

Run: `go vet ./... && go test -race ./...`
Expected: every package `ok` (`cmd/claudio-proxy` and `cmd/claudio-server` have no test files).

- [ ] **Step 5: Commit**

```bash
git add internal/runner/orchestrator.go internal/runner/orchestrator_test.go
git commit -m "Orchestrator reads the app's code: --tools Read,Grep,Glob in the app repo" -m "Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---

### Task 5: ROADMAP sections 4 and 5

**Files:**
- Modify: `docs/ROADMAP.md`

- [ ] **Step 1: Replace section 4**

Replace everything from the heading `## 4. Validated Orchestrator Prompt & Schema (for M6)` up to, not including, the `---` line before `## 5.` with:

```markdown
## 4. Orchestrator Prompt & Schema (M8)

The prompt and schema live in `internal/runner/orchestrator.go` (`orchestratorSystemPrompt`, `orchestratorJSONSchema`); `TestOrchestratorSystemPromptStatesTheRules` pins the rules below, so change both together. The M6 prompt it replaced was validated in a live Sonnet PoC (2026-12-20: 36.1 s, $0.32, M5 split into 9 tasks and 12 edges).

### How it runs
- One pass per orchestrate job, one app at a time: `clauto --unattended -p --model sonnet --output-format json --json-schema <schema> --tools Read,Grep,Glob`, with the prompt on stdin and `cmd.Dir` set to the app's repo (`~/c/<app>`). The job fails before `clauto` starts if that repo is missing. Read, Grep and Glob let it look at the code; it changes nothing.
- The prompt is the rules, a Job section (app, today's date, trigger summary, whether a spec is attached), the app graph as JSON (projects, tasks with `project_id`, `kind` and `status`, questions, edges) and the attached spec.
- The runner strips `cswap`'s banner, parses the output (`ParseOrchestratorOutput`), checks it (`CheckSuggestions`), and posts it to `POST /api/apps/{app}/suggestions`, or posts the problems as the job's `error`.

### Prompt rules
- **Approved spec to plans:** a job with a `document_path` attaches a spec the user approved. Decide how many plans it needs, 1 to N. One plan is fine when writing it and executing it each fit in a session; split only when one would not, along natural seams so plans run in parallel.
- **Plan/execute pairs:** for each plan K, `plan-K` (kind `plan`, `plan_path` `docs/superpowers/plans/<date>-<feature>-<K>.md`) and `exec-K` (kind `execute`, same `plan_path`, `plan_client_id` `plan-K`), with an edge `plan-K -> exec-K`. Edges between execute tasks only where one plan's code needs another's. The top-level `project` is `{title, spec_path}`.
- **Placement:** every new task is `independent` (starts a project: `new_project_title`), `dependency` (joins `project_id`; some of its unstarted tasks wait on it) or `follow_up` (waits on some of a project's tasks: joins it with `project_id`, or, when that project is done, starts a new one with `new_project_title` and `linked_project_id`), each with a one-line reason. A draft with no project was added by the user: the oldest one per pass is placed through `replace_task_id`.
- **One deploy task per project:** each new project gets exactly one `deploy` task, "Integrate, deploy and notify", that waits on every task nothing else in the project waits on. A task joining a project gets an edge into its deploy task while that is draft or queued. It runs the tests, deploys the way the app ships, starts or restarts servers, sends an ntfy message saying what is new and how to try it, and calls `complete_task`.
- **Every task:** at most 50% of a context window (`estimated_context_pct`); leaves `main` green when merged alone (small wins over complete); minimal acyclic edges, each with a one-line reason; never an edge into a task that has started (`to_id` names a draft or queued task only); a self-contained prompt naming the spec or plan path and part, files, tests and handoff summary, and saying: commit and leave a clean tree, do not merge or run `finishing-a-development-branch`, do not call `orchestrate_app` / `orchestrate_project`; only the deploy task deploys. Plan tasks run `writing-plans`, save to their `plan_path`, commit and skip the Execution Handoff; execute tasks run `subagent-driven-development` on their `plan_path`.
- **Titles:** short titles for untitled drafts.

### Structured output schema (names from the plan 3 contract)
- `summary`: a short overview of the pass.
- `project` *(optional)*: `{ title, spec_path }`, the project an approved spec turns into.
- `replace_task_id` *(optional int64)*: an existing draft the new tasks replace (it is cancelled).
- `new_tasks[]`: `{ client_id, title, prompt, kind ("task"|"plan"|"execute"|"deploy"), plan_path?, plan_client_id?, placement, repo?, seam?, estimated_context_pct?, standalone_value? }`; `kind` and `placement` are required.
- `placement`: `{ mode ("independent"|"dependency"|"follow_up"), project_id?, new_project_title?, linked_project_id?, reason }`.
- `edges[]`: `{ from_kind ("task"|"question"), from_id?, from_client_id?, to_id?, to_client_id?, reason }`.
- `titles` *(optional map `task_id -> title`)*.

### What `CheckSuggestions` rejects
Unknown kinds or modes; a missing placement or reason; placement fields that do not fit the mode; joining a done project, or linking one that is not done; a project id not in the app; a plan task with no `plan_path`; an execute task whose `plan_client_id` is not a new plan task with the same `plan_path`; duplicate `client_id`s; a new project without exactly one deploy task; a second live deploy task in an existing project; a top-level `project` that no task starts; an edge into a started task; an edge with no reason. Cycles are left to `AddDependency`; plan 6 repeats the graph checks in the server.
```

- [ ] **Step 2: Replace section 5**

Replace everything from `## 5. Non-Negotiable Architecture Decisions (Do Not Drift)` up to, not including, the `---` line before `## 6.` with:

```markdown
## 5. Non-Negotiable Architecture Decisions (Do Not Drift)

1. **No React / web graph UI:** Native SwiftUI (`Custom SwiftUI Canvas` + `lukilabs/dagre-swift`) inside the Claudio iOS/macOS app.
2. **Questions are first-class graph nodes:** A task can be blocked by **multiple** questions (and/or tasks) and only unblocks when **all** of them are `answered`/`done`, receiving all answers/summaries in its upstream context.
3. **Human approval gate:** Orchestrator always creates/wires `draft` tasks; nothing executes until approved (`queued`) on the graph.
4. **Orchestrator owns decomposition, once per spec:** `brainstorming` calls `orchestrate_app` (old name: `orchestrate_project`) once the spec is approved in Plannotator, and that single pass creates every plan/execute pair and the deploy task (section 4). `writing-plans` runs inside a "write plan K" task, writes only its part to the given path and does not call the orchestrator (skill edit: M8 plan 10). No skill slices tasks by hand.
5. **Runner uses `clauto -p` & `clauton --detached`:** The orchestrator runs `clauto -p --tools Read,Grep,Glob` in the app's repo (read-only tools, never `--tools ""` again); tasks run in `clauton --detached` worktrees. Strip `cswap`'s leading stdout banner (parse JSON from first `{`); signal completion manually via `complete_task` MCP tool, `claudio done`, or app button; auto-merge cleanly into `main` or flag `needs_review` on conflict.
6. **Free-form app mapping:** App name `<name>` maps directly to `~/c/<name>` on the runner machine; global concurrency cap (`-slots N`).
7. **Apps hold projects, and every task is placed:** an app is one repo; a project is a group of interdependent tasks inside it. The orchestrator places every new task as `independent`, `dependency` or `follow_up`, with a reason. A follow-up to a finished project starts a new project linked to it.
8. **Every project ends with exactly one deploy task** (`kind: deploy`, "Integrate, deploy and notify"), which waits on all the project's other tasks and is re-wired when a task joins. It is the only task that deploys; "the project is done" means it can run.
9. **Edges only into tasks that have not started:** never add a dependency to a `running`, `completing`, `done`, `needs_review` or `cancelled` task.
10. **Merging:** each task merges straight into `main` when it finishes; deploys go out through git-sync and `./activate`. No feature branches.
```

- [ ] **Step 3: The M6 entry and the M8 tracker**

In the Phase M6 bullet that starts `**Orchestrator execution:**`, add a note right after the clauto command, so that part reads:

```markdown
--output-format json --json-schema <schema> --tools ""` (M8 plan 4: now `--tools Read,Grep,Glob` in the app repo, see section 4) with the embedded orchestrator prompt
```

In Phase M8, add this line after the last `- [x] **Plan …` line:

```markdown
- [x] **Plan 4, the orchestrator turns a spec into plans:** `docs/superpowers/plans/2026-12-21-m8-orchestrator-spec-to-plans.md`. New prompt and schema (plan/execute pairs, placement, one deploy task per project), `CheckSuggestions`, `--tools Read,Grep,Glob` in the app repo.
```

- [ ] **Step 4: Check the rules match the code**

Run: `grep -c "Read,Grep,Glob" docs/ROADMAP.md && go test ./internal/runner/ -run StatesTheRules`
Expected: `4` (at least 3 if wording moved), then `ok`.

- [ ] **Step 5: Commit**

```bash
git add docs/ROADMAP.md
git commit -m "ROADMAP: the M8 orchestrator prompt, schema and rules" -m "Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
```

---

### Task 6: Final check

- [ ] **Step 1: Vet and race tests**

Run: `go vet ./... && go test -race ./...`
Expected: every package `ok`.

- [ ] **Step 2: Clean tree**

Run: `git status --porcelain`
Expected: no output.

---

## Notes for later plans

- **Plan 5 (queue):** a pass places only the oldest unplaced draft, because `replace_task_id` takes one id. When new tasks join a waiting job, the job should list them, and the payload may then need a list of tasks to place instead of `replace_task_id`.
- **Plan 6 (apply):** create one project per distinct `new_project_title` (with `linked_project_id`, and `SuggestionsRequest.Project.SpecPath` as `spec_path` for the spec's project); set `project_id`, `kind` and `plan_path` on created tasks; and repeat in the server the guards `CheckSuggestions` applies in the runner: edges only into draft or queued tasks, exactly one deploy task per project, wired after every other task.
- **Plan 7 (notify):** the deploy task's prompt sends an ntfy message itself; the server-side notification is still plan 7's.
- **Plan 10 (`writing-plans`):** a plan task's prompt already tells the session to skip the orchestrate call and the Execution Handoff, so it works before and after the skill edit.
