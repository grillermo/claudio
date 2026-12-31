package runner

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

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
echo '{"structured_output":{"summary":"ok","new_tasks":[{"client_id":"a","title":"Task A","prompt":"Do A","kind":"task","placement":{"mode":"dependency","project_id":1,"reason":"Apps needs it"}}],"edges":[]}}'
`
	if err := os.WriteFile(fake, []byte(script), 0755); err != nil {
		t.Fatal(err)
	}

	o := &Orchestrator{ClautoBin: fake, Model: "sonnet"}
	g := model.AppGraph{App: "claudio", Projects: []model.Project{{ID: 1, App: "claudio", Title: "Apps", Status: model.ProjectStatusActive}}}
	job := model.OrchestrateJob{ID: 4, App: "claudio"}
	req, err := o.Run(context.Background(), tmp, g, job)
	if err != nil {
		t.Fatalf("Orchestrator.Run: %v", err)
	}
	if req.JobID != 4 || len(req.NewTasks) != 1 || req.NewTasks[0].Title != "Task A" {
		t.Fatalf("got %+v", req)
	}
}

// claude -p --output-format json still writes its JSON result envelope to stdout when it exits
// non-zero (e.g. a request rejected as too long, task #1025/#1027); stderr alone is just the
// account picker's banner and says nothing about why. The error must surface that result.
func TestRunClautoErrorIncludesTheCLIsOwnResult(t *testing.T) {
	tmp := t.TempDir()
	fake := filepath.Join(tmp, "clauto")
	script := `#!/bin/sh
echo "Launching as test@example.com (20% 5h, 43% 7d)" >&2
echo '{"is_error":true,"result":"Prompt is too long"}'
exit 1
`
	if err := os.WriteFile(fake, []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	o := &Orchestrator{ClautoBin: fake, Model: "sonnet"}
	_, err := o.Run(context.Background(), tmp, model.AppGraph{App: "claudio"}, model.OrchestrateJob{ID: 4, App: "claudio"})
	if err == nil {
		t.Fatal("want an error")
	}
	if !strings.Contains(err.Error(), "Launching as test@example.com") {
		t.Errorf("err = %v, want the stderr banner kept", err)
	}
	if !strings.Contains(err.Error(), "result: Prompt is too long") {
		t.Errorf("err = %v, want the CLI's own result", err)
	}
}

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
	if len(req.NewTasks) != 2 {
		t.Fatalf("got %d new tasks, want 2", len(req.NewTasks))
	}
	a, b := req.NewTasks[0].Placement, req.NewTasks[1].Placement
	if a == nil || b == nil {
		t.Fatalf("placements = %+v, %+v, want both set", a, b)
	}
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
	kinds := []string{model.TaskKindTask, model.TaskKindPlan, model.TaskKindExecute, model.TaskKindDeploy, model.TaskKindExplainer}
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
	if _, ok := project.Properties["title"]; !ok || !slices.Equal(project.Required, []string{"title", "spec_path"}) {
		t.Errorf("project = %+v, want title and required [title spec_path]", project)
	}
}

func TestOrchestratorRunRejectsOutputThatBreaksTheRules(t *testing.T) {
	tmp := t.TempDir()
	fake := filepath.Join(tmp, "clauto")
	script := `#!/bin/sh
echo '{"structured_output":{"summary":"ok","new_tasks":[{"client_id":"a","title":"Task A","prompt":"Do A","kind":"task"}],"edges":[]}}'
`
	if err := os.WriteFile(fake, []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	o := &Orchestrator{ClautoBin: fake}
	_, err := o.Run(context.Background(), tmp, model.AppGraph{App: "claudio"}, model.OrchestrateJob{ID: 4, App: "claudio"})
	if err == nil || !strings.Contains(err.Error(), `task "a": no placement`) {
		t.Fatalf("Run error = %v, want the missing placement", err)
	}
}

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
			{Kind: "question", ID: 30, Question: &model.Question{ID: 30}},
		},
	}
}

func TestCheckSuggestionsAcceptsTheSpecPass(t *testing.T) {
	req, err := ParseOrchestratorOutput(specOutput, 7)
	if err != nil {
		t.Fatal(err)
	}
	if err := CheckSuggestions(req, checkGraph(), nil); err != nil {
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
	if err := CheckSuggestions(req, checkGraph(), nil); err != nil {
		t.Fatalf("CheckSuggestions: %v", err)
	}
}

// A very simple project, one task of kind task that ships no code, needs no deploy task.
func TestCheckSuggestionsAcceptsASingleTaskWithoutDeploy(t *testing.T) {
	for _, kind := range []string{model.TaskKindTask, "", model.TaskKindExplainer} {
		req := model.SuggestionsRequest{NewTasks: []model.SuggestedTask{
			{ClientID: "a", Title: "Research", Prompt: "answer by claudio notify", Kind: kind,
				Placement: &model.Placement{Mode: model.PlacementIndependent, NewProjectTitle: "React research", Reason: "a question"}},
		}}
		if err := CheckSuggestions(req, checkGraph(), nil); err != nil {
			t.Fatalf("kind %q: CheckSuggestions: %v", kind, err)
		}
	}
}

// An explainer ships no code, so a plan it names to explain does not force a deploy task.
func TestCheckSuggestionsAcceptsALoneExplainerWithAPlanPath(t *testing.T) {
	req := model.SuggestionsRequest{NewTasks: []model.SuggestedTask{
		{ClientID: "a", Title: "Explain plan", Prompt: "explain the plan", Kind: model.TaskKindExplainer, PlanPath: "docs/superpowers/plans/p.md",
			Placement: &model.Placement{Mode: model.PlacementIndependent, NewProjectTitle: "Plan explained", Reason: "a question"}},
	}}
	if err := CheckSuggestions(req, checkGraph(), nil); err != nil {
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
		{"two tasks without deploy", model.SuggestionsRequest{NewTasks: []model.SuggestedTask{
			{ClientID: "a", Kind: model.TaskKindTask, Placement: placed},
			{ClientID: "b", Kind: model.TaskKindTask, Placement: placed}}},
			`new project "New" has 0 deploy tasks, want exactly 1`},
		{"spec project without deploy", model.SuggestionsRequest{Project: &model.SuggestedProject{Title: "New", SpecPath: "s.md"}, NewTasks: []model.SuggestedTask{
			{ClientID: "plan-1", Kind: model.TaskKindPlan, PlanPath: "p.md", Placement: placed},
			{ClientID: "exec-1", Kind: model.TaskKindExecute, PlanPath: "p.md", PlanClientID: "plan-1", Placement: placed}},
			Edges: []model.SuggestedEdge{{FromKind: "task", FromClientID: "plan-1", ToClientID: "exec-1", Reason: "r"}}},
			`new project "New" has 0 deploy tasks, want exactly 1`},
		{"single-task spec project without deploy", model.SuggestionsRequest{Project: &model.SuggestedProject{Title: "New", SpecPath: "s.md"}, NewTasks: []model.SuggestedTask{
			{ClientID: "a", Kind: model.TaskKindTask, Placement: placed}}},
			`new project "New" has 0 deploy tasks, want exactly 1`},
		{"single plan task without deploy", model.SuggestionsRequest{NewTasks: []model.SuggestedTask{
			{ClientID: "plan-1", Kind: model.TaskKindPlan, PlanPath: "p.md", Placement: placed}}},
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
		{"project name is a sentence", model.SuggestionsRequest{NewTasks: []model.SuggestedTask{
			{ClientID: "a", Kind: model.TaskKindTask, Placement: &model.Placement{Mode: model.PlacementIndependent, NewProjectTitle: "Sort voice tasks into the right app", Reason: "r"}},
			{ClientID: "d", Kind: model.TaskKindDeploy, Placement: &model.Placement{Mode: model.PlacementIndependent, NewProjectTitle: "Sort voice tasks into the right app", Reason: "r"}}}},
			`new project "Sort voice tasks into the right app" has 7 words, more than 4: name it in two or three words`},
		{"project name too long in characters", model.SuggestionsRequest{NewTasks: []model.SuggestedTask{
			{ClientID: "a", Kind: model.TaskKindTask, Placement: &model.Placement{Mode: model.PlacementIndependent, NewProjectTitle: "Internationalization-and-localization overhaul", Reason: "r"}},
			{ClientID: "d", Kind: model.TaskKindDeploy, Placement: &model.Placement{Mode: model.PlacementIndependent, NewProjectTitle: "Internationalization-and-localization overhaul", Reason: "r"}}}},
			"has 46 characters, more than 40"},
		{"spec project name too long", model.SuggestionsRequest{Project: &model.SuggestedProject{Title: "Spec", SpecPath: "s.md"}, NewTasks: []model.SuggestedTask{
			{ClientID: "a", Kind: model.TaskKindTask, Placement: &model.Placement{Mode: model.PlacementIndependent, NewProjectTitle: "One two three four five", Reason: "r"}},
			{ClientID: "d", Kind: model.TaskKindDeploy, Placement: &model.Placement{Mode: model.PlacementIndependent, NewProjectTitle: "One two three four five", Reason: "r"}}}},
			`new project "One two three four five" has 5 words`},
		{"blank new_project_title", model.SuggestionsRequest{NewTasks: []model.SuggestedTask{
			{ClientID: "a", Kind: model.TaskKindTask, Placement: &model.Placement{Mode: model.PlacementIndependent, NewProjectTitle: "  ", Reason: "r"}}}},
			"independent needs new_project_title and nothing else"},
		{"edge to an unknown client_id", model.SuggestionsRequest{NewTasks: withDeploy(
			model.SuggestedTask{ClientID: "a", Kind: model.TaskKindTask, Placement: placed}),
			Edges: []model.SuggestedEdge{{FromKind: "task", FromClientID: "a", ToClientID: "b", Reason: "r"}}},
			`"b" is not a new task`},
		{"edge from an unknown client_id", model.SuggestionsRequest{NewTasks: withDeploy(),
			Edges: []model.SuggestedEdge{{FromKind: "task", FromClientID: "z", ToID: 12, Reason: "r"}}},
			`"z" is not a new task`},
		{"execute without an edge from its plan", model.SuggestionsRequest{NewTasks: withDeploy(
			model.SuggestedTask{ClientID: "plan-1", Kind: model.TaskKindPlan, PlanPath: "p.md", Placement: placed},
			model.SuggestedTask{ClientID: "exec-1", Kind: model.TaskKindExecute, PlanPath: "p.md", PlanClientID: "plan-1", Placement: placed})},
			`no edge from its plan task "plan-1"`},
		{"execute names a non-plan task", model.SuggestionsRequest{NewTasks: withDeploy(
			model.SuggestedTask{ClientID: "a", Kind: model.TaskKindTask, Placement: placed},
			model.SuggestedTask{ClientID: "exec-1", Kind: model.TaskKindExecute, PlanPath: "p.md", PlanClientID: "a", Placement: placed})},
			`plan_client_id "a" is a "task" task, not a plan task`},
		{"independent with a project_id", model.SuggestionsRequest{NewTasks: []model.SuggestedTask{
			{ClientID: "a", Kind: model.TaskKindTask, Placement: &model.Placement{Mode: model.PlacementIndependent, NewProjectTitle: "New", ProjectID: ptr(1), Reason: "r"}}}},
			"independent needs new_project_title and nothing else"},
		{"independent with a linked project", model.SuggestionsRequest{NewTasks: []model.SuggestedTask{
			{ClientID: "a", Kind: model.TaskKindTask, Placement: &model.Placement{Mode: model.PlacementIndependent, NewProjectTitle: "New", LinkedProjectID: ptr(2), Reason: "r"}}}},
			"independent needs new_project_title and nothing else"},
		{"follow_up with nothing", model.SuggestionsRequest{NewTasks: []model.SuggestedTask{
			{ClientID: "a", Kind: model.TaskKindTask, Placement: &model.Placement{Mode: model.PlacementFollowUp, Reason: "r"}}}},
			"follow_up needs project_id, or new_project_title with linked_project_id"},
		{"follow_up new project without a link", model.SuggestionsRequest{NewTasks: []model.SuggestedTask{
			{ClientID: "a", Kind: model.TaskKindTask, Placement: &model.Placement{Mode: model.PlacementFollowUp, NewProjectTitle: "X", Reason: "r"}}}},
			"follow_up needs project_id, or new_project_title with linked_project_id"},
		{"unknown linked project", model.SuggestionsRequest{NewTasks: []model.SuggestedTask{
			{ClientID: "a", Kind: model.TaskKindTask, Placement: &model.Placement{Mode: model.PlacementFollowUp, NewProjectTitle: "X", LinkedProjectID: ptr(9), Reason: "r"}}}},
			"linked project 9 is not one of this app's projects"},
		{"edge between new tasks without reason", model.SuggestionsRequest{NewTasks: withDeploy(
			model.SuggestedTask{ClientID: "a", Kind: model.TaskKindTask, Placement: placed},
			model.SuggestedTask{ClientID: "b", Kind: model.TaskKindTask, Placement: placed}),
			Edges: []model.SuggestedEdge{{FromKind: "task", FromClientID: "a", ToClientID: "b"}}},
			"edge a -> b has no reason"},
		{"unknown to_id", model.SuggestionsRequest{Edges: []model.SuggestedEdge{
			{FromKind: "task", FromID: 10, ToID: 99, Reason: "r"}}},
			"edge into task 99: it is not a task in this app's graph"},
		{"unknown task from_id", model.SuggestionsRequest{Edges: []model.SuggestedEdge{
			{FromKind: "task", FromID: 99, ToID: 12, Reason: "r"}}},
			"edge from task 99: it is not a task in this app's graph"},
		{"unknown question from_id", model.SuggestionsRequest{Edges: []model.SuggestedEdge{
			{FromKind: "question", FromID: 12, ToID: 12, Reason: "r"}}},
			"edge from question 12: it is not a question in this app's graph"},
		{"question edge with a client id", model.SuggestionsRequest{NewTasks: withDeploy(
			model.SuggestedTask{ClientID: "a", Kind: model.TaskKindTask, Placement: placed}),
			Edges: []model.SuggestedEdge{{FromKind: "question", FromClientID: "a", ToID: 12, Reason: "r"}}},
			"a question has no client id"},
		{"missing source", model.SuggestionsRequest{Edges: []model.SuggestedEdge{
			{FromKind: "task", ToID: 12, Reason: "r"}}},
			"edge #0 -> #12 has no source"},
		{"missing target", model.SuggestionsRequest{Edges: []model.SuggestedEdge{
			{FromKind: "task", FromID: 10, Reason: "r"}}},
			"edge #10 -> #0 has no target"},
		{"both ids on one end", model.SuggestionsRequest{NewTasks: withDeploy(
			model.SuggestedTask{ClientID: "a", Kind: model.TaskKindTask, Placement: placed}),
			Edges: []model.SuggestedEdge{{FromKind: "task", FromID: 10, FromClientID: "a", ToID: 12, Reason: "r"}}},
			"has both from_id and from_client_id"},
		{"replace a running task", model.SuggestionsRequest{ReplaceTaskID: ptr(10), NewTasks: withDeploy()},
			"replace_task_id 10 is running: only a draft task can be replaced"},
		{"replace an unknown task", model.SuggestionsRequest{ReplaceTaskID: ptr(99), NewTasks: withDeploy()},
			"replace_task_id 99 is not a task in this app's graph"},
		{"edge naming the replaced task", model.SuggestionsRequest{ReplaceTaskID: ptr(12), NewTasks: withDeploy(),
			Edges: []model.SuggestedEdge{{FromKind: "task", FromID: 12, ToID: 11, Reason: "r"}}},
			"edge #12 -> #11 names task 12, which replace_task_id cancels"},
		{"empty client_id", model.SuggestionsRequest{NewTasks: withDeploy(
			model.SuggestedTask{Kind: model.TaskKindTask, Placement: placed})},
			"a new task has an empty client_id"},
		{"edge with an empty from_kind", model.SuggestionsRequest{Edges: []model.SuggestedEdge{
			{FromID: 10, ToID: 12, Reason: "r"}}},
			`edge #10 -> #12 has unknown from_kind ""`},
		{"edge with an unknown from_kind", model.SuggestionsRequest{Edges: []model.SuggestedEdge{
			{FromKind: "epic", FromID: 10, ToID: 12, Reason: "r"}}},
			`edge #10 -> #12 has unknown from_kind "epic"`},
		{"edge without reason", model.SuggestionsRequest{Edges: []model.SuggestedEdge{
			{FromKind: "task", FromID: 10, ToID: 12}}},
			"edge #10 -> #12 has no reason"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := CheckSuggestions(tc.req, checkGraph(), nil)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want it to contain %q", err, tc.want)
			}
		})
	}
}

func TestCheckSuggestionsAcceptsAnEdgeFromAQuestion(t *testing.T) {
	req := model.SuggestionsRequest{Edges: []model.SuggestedEdge{
		{FromKind: "question", FromID: 30, ToID: 12, Reason: "12 needs the answer"}}}
	if err := CheckSuggestions(req, checkGraph(), nil); err != nil {
		t.Fatalf("CheckSuggestions: %v", err)
	}
}

func TestCheckSuggestionsAcceptsAnExecuteTaskWithItsPlanEdge(t *testing.T) {
	placed := &model.Placement{Mode: model.PlacementIndependent, NewProjectTitle: "New", Reason: "new"}
	req := model.SuggestionsRequest{
		NewTasks: []model.SuggestedTask{
			{ClientID: "plan-1", Kind: model.TaskKindPlan, PlanPath: "p.md", Placement: placed},
			{ClientID: "exec-1", Kind: model.TaskKindExecute, PlanPath: "p.md", PlanClientID: "plan-1", Placement: placed},
			{ClientID: "deploy", Kind: model.TaskKindDeploy, Placement: placed},
		},
		Edges: []model.SuggestedEdge{{FromKind: "task", FromClientID: "plan-1", ToClientID: "exec-1", Reason: "plan first"}},
	}
	if err := CheckSuggestions(req, checkGraph(), nil); err != nil {
		t.Fatalf("CheckSuggestions: %v", err)
	}
}

func TestCheckSuggestionsCountsAReplacedDeployTaskOnce(t *testing.T) {
	g := checkGraph()
	for _, n := range g.Nodes {
		if n.ID == 11 && n.Kind == "task" {
			n.Task.Status = model.TaskStatusDraft // only a draft can be replaced
		}
	}
	req := model.SuggestionsRequest{
		ReplaceTaskID: ptr(11),
		NewTasks: []model.SuggestedTask{
			{ClientID: "d", Kind: model.TaskKindDeploy,
				Placement: &model.Placement{Mode: model.PlacementDependency, ProjectID: ptr(1), Reason: "replaces 11"}}},
	}
	if err := CheckSuggestions(req, g, nil); err != nil {
		t.Fatalf("CheckSuggestions: %v", err)
	}
	req.ReplaceTaskID = nil
	if err := CheckSuggestions(req, g, nil); err == nil {
		t.Fatal("a second deploy task without replacing the first was accepted")
	}
}

func TestCheckSuggestionsIgnoresACancelledDeployTask(t *testing.T) {
	g := checkGraph()
	for _, n := range g.Nodes {
		if n.ID == 11 {
			n.Task.Status = model.TaskStatusCancelled
		}
	}
	req := model.SuggestionsRequest{NewTasks: []model.SuggestedTask{
		{ClientID: "d", Kind: model.TaskKindDeploy,
			Placement: &model.Placement{Mode: model.PlacementDependency, ProjectID: ptr(1), Reason: "r"}}}}
	if err := CheckSuggestions(req, g, nil); err != nil {
		t.Fatalf("CheckSuggestions: %v", err)
	}
}

func TestCheckSuggestionsReportsEveryProblem(t *testing.T) {
	req := model.SuggestionsRequest{
		NewTasks: []model.SuggestedTask{
			{ClientID: "a", Kind: "review"},
			{ClientID: "b", Kind: model.TaskKindTask, Placement: &model.Placement{Mode: "orphan"}},
		},
		Edges: []model.SuggestedEdge{{FromKind: "task", FromID: 12, ToID: 10}},
	}
	err := CheckSuggestions(req, checkGraph(), nil)
	if err == nil {
		t.Fatal("want errors")
	}
	for _, want := range []string{`unknown kind "review"`, `task "a": no placement`, `unknown placement mode "orphan"`, "placement has no reason", "edge #12 -> #10 has no reason", "edge into task 10, which is running"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q lacks %q", err, want)
		}
	}
}

// promptFor builds the prompt of a job whose document is a file in repo.
func promptFor(repo string, g model.AppGraph, job model.OrchestrateJob, today string) (string, error) {
	doc, err := (&Orchestrator{}).readDocument(context.Background(), repo, job)
	if err != nil {
		return "", err
	}
	return buildOrchestratorPrompt(g, job, doc, today, nil, nil)
}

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
	got, err := promptFor(repo, model.AppGraph{App: "claudio", Projects: []model.Project{}}, job, "2026-12-21")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"## Job\nApp: claudio\nToday: 2026-12-21\nOther apps: none listed, so move no draft in this pass\nTrigger summary: spec approved",
		"This job attaches an approved spec (below): turn it into plans without asking for confirmation.\n\n## Current App Graph",
		`"projects": []`,
		"## Approved Spec (docs/spec.md)\n# Dark mode\nEvery screen gets a dark theme.",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("prompt is missing %q", want)
		}
	}
}

func TestBuildOrchestratorPromptWithoutASpec(t *testing.T) {
	got, err := promptFor(t.TempDir(), model.AppGraph{App: "claudio"}, model.OrchestrateJob{App: "claudio"}, "2026-12-21")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "No spec is attached and no draft waits for a place: title untitled drafts.") || strings.Contains(got, "## Approved Spec") {
		t.Fatalf("prompt without a spec:\n%s", got)
	}
}

// A long-lived, self-hosting app accumulates hundreds of done tasks; without a cap, re-sending
// their full prompt and summary every pass grew claudio's own graph past clauto's token limit and
// every pass failed outright (task #1025, #1027). A done task kept in the graph (here, a
// prerequisite of the running one) must still have its text capped; the running one must not.
func TestBuildOrchestratorPromptTrimsDoneTasksButKeepsOthersInFull(t *testing.T) {
	long := strings.Repeat("a long and detailed prompt body ", 50)
	g := model.AppGraph{
		App: "claudio",
		Nodes: []model.GraphNode{
			{Kind: "task", ID: 1, Task: &model.Task{ID: 1, App: "claudio", Title: "Old work", Status: model.TaskStatusDone, Prompt: long, Summary: long}},
			{Kind: "task", ID: 2, Task: &model.Task{ID: 2, App: "claudio", Title: "In flight", Status: model.TaskStatusRunning, Prompt: long, Summary: long}},
		},
		Edges: []model.GraphEdge{
			{FromKind: "task", FromID: 1, ToKind: "task", ToID: 2, Source: model.DepSourceOrchestrator, Reason: "builds on 1"},
		},
	}
	got, err := promptFor(t.TempDir(), g, model.OrchestrateJob{App: "claudio"}, "2026-12-21")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(got, long) != 2 {
		t.Fatalf("want the running task's prompt and summary both kept in full (2 occurrences) and the done task's truncated, got:\n%s", got)
	}
	if !strings.Contains(got, "… [truncated]") {
		t.Fatalf("done task's prompt/summary was not marked truncated:\n%s", got)
	}
	if !strings.Contains(g.Nodes[0].Task.Prompt, long) {
		t.Fatalf("trimming must not mutate the caller's graph, but task #1's prompt is now %q", g.Nodes[0].Task.Prompt)
	}
}

// Narrowing (task #1040) drops a done task that nothing unfinished depends on: the orchestrator
// no longer carries the app's entire history, only what a running task or a follow-up edge
// actually reaches.
func TestBuildOrchestratorPromptDropsUnrelatedFinishedWork(t *testing.T) {
	g := model.AppGraph{
		App: "claudio",
		Projects: []model.Project{
			{ID: 1, App: "claudio", Title: "Old feature", Status: model.ProjectStatusDone},
		},
		Nodes: []model.GraphNode{
			{Kind: "task", ID: 1, Task: &model.Task{ID: 1, App: "claudio", ProjectID: ptr(1), Title: "Unrelated old work", Status: model.TaskStatusDone}},
			{Kind: "task", ID: 2, Task: &model.Task{ID: 2, App: "claudio", Title: "In flight", Status: model.TaskStatusRunning}},
		},
	}
	got, err := promptFor(t.TempDir(), g, model.OrchestrateJob{App: "claudio"}, "2026-12-21")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(got, "Unrelated old work") || strings.Contains(got, "Old feature") {
		t.Fatalf("finished project nothing points at should be dropped, got:\n%s", got)
	}
	if !strings.Contains(got, "In flight") {
		t.Fatalf("running task should stay, got:\n%s", got)
	}
}

// A follow-up's done parent task, and the finished project it belongs to, must survive the
// narrowing: the "Follow-up task" button wires a real edge from the parent into the new
// draft (internal/mcpremote/followup.go), so the orchestrator needs to see the parent to decide
// whether to join its project (if active) or link a new one to it (if done).
func TestBuildOrchestratorPromptKeepsAFollowUpsFinishedParent(t *testing.T) {
	g := model.AppGraph{
		App: "claudio",
		Projects: []model.Project{
			{ID: 5, App: "claudio", Title: "Shipped feature", Status: model.ProjectStatusDone},
		},
		Nodes: []model.GraphNode{
			{Kind: "task", ID: 100, Task: &model.Task{ID: 100, App: "claudio", ProjectID: ptr(5), Title: "Finished parent", Status: model.TaskStatusDone}},
			{Kind: "task", ID: 101, Task: &model.Task{ID: 101, App: "claudio", Title: "Follow-up draft", Status: model.TaskStatusDraft}},
		},
		Edges: []model.GraphEdge{
			{FromKind: "task", FromID: 100, ToKind: "task", ToID: 101, Source: model.DepSourceUser, Reason: "Follow-up to task #100"},
		},
	}
	got, err := promptFor(t.TempDir(), g, model.OrchestrateJob{App: "claudio"}, "2026-12-21")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Finished parent", "Shipped feature", "Follow-up draft"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q from a follow-up's kept parent chain:\n%s", want, got)
		}
	}
}

// The rules the rest of M8 relies on. If one of these changes, update docs/ROADMAP.md section 4 too.
// An approved spec job must turn into plans without the orchestrator stopping to ask the user
// whether to do so, and a spec-writing task must not plan its own, not yet approved, spec.
func TestOrchestratorPromptDoesNotBlockApprovedSpecs(t *testing.T) {
	for _, want := range []string{
		"the approval is the go-ahead, so do it in this pass and never ask whether to plan it, whether it is approved or whether to proceed.",
		"Ask (rule 8) only about real competing options the spec leaves open",
		"A task that only writes a spec is one of these: do not add plan or execute tasks for its spec, because once the user approves the spec's review the server queues a job that attaches it.",
		"Never ask to confirm a step the job already settles, such as turning an attached approved spec into plans",
	} {
		if !strings.Contains(orchestratorSystemPrompt, want) {
			t.Errorf("system prompt is missing %q", want)
		}
	}
	if !strings.Contains(orchestratorAgentFile, "turn it into plans without asking\nto confirm that step") {
		t.Error("agy orchestrator agent does not say an approved spec is the go-ahead")
	}
}

// An approved plan is implemented as it is: not planned again, not asked about, not done twice.
func TestOrchestratorPromptImplementsApprovedPlans(t *testing.T) {
	for _, want := range []string{
		"## When the job attaches an approved plan or plan index",
		"The approval is the go-ahead to implement it: create the tasks in this pass and never ask whether to implement it, whether it is approved or whether to proceed.",
		"do not write them again, and emit no plan or execute task for them",
		"Leave out every plan that is already implemented or under way",
		"When no plan is left, create nothing for the document",
		`emit exactly one task of kind "task" that carries out the whole plan, with plan_path set to the plan's path and that path in its prompt`,
		"Add edges in the order the documents give",
		"Place these tasks and one deploy task as independent in one new project, even when there is only one plan.",
		"or implementing an attached approved plan; never call any other claudio MCP tool yourself.",
	} {
		if !strings.Contains(orchestratorSystemPrompt, want) {
			t.Errorf("system prompt is missing %q", want)
		}
	}
	if !strings.Contains(orchestratorAgentFile, "So is an approved plan or plan index: create the tasks that implement it") {
		t.Error("agy orchestrator agent does not say an approved plan is the go-ahead")
	}
}

func TestBuildOrchestratorPromptForAnApprovedPlan(t *testing.T) {
	repo := t.TempDir()
	review := int64(15)
	for _, job := range []model.OrchestrateJob{
		{App: "claudio", DocumentPath: "docs/superpowers/plans/a-1.md"}, // handed on with orchestrate_app
		{App: "claudio", DocumentPath: "docs/concurrency/README.md", ReviewID: &review},
	} {
		file := filepath.Join(repo, job.DocumentPath)
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte("# The plans"), 0o644); err != nil {
			t.Fatal(err)
		}
		got, err := promptFor(repo, model.AppGraph{App: "claudio"}, job, "2026-12-24")
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{
			"This job attaches an approved plan or plan index (below): create the tasks that implement it without asking for confirmation",
			"## Approved Plan (" + job.DocumentPath + ")\n# The plans",
		} {
			if !strings.Contains(got, want) {
				t.Errorf("%s: prompt is missing %q", job.DocumentPath, want)
			}
		}
		if strings.Contains(got, "This job attaches an approved spec") || strings.Contains(got, "## Approved Spec (") {
			t.Errorf("%s: prompt calls the plan a spec", job.DocumentPath)
		}
	}
}

func TestRunAcceptsAnApprovedPlanPass(t *testing.T) {
	const plan = "docs/superpowers/plans/a-1.md"
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, filepath.Dir(plan)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, plan), []byte("# Plan"), 0o644); err != nil {
		t.Fatal(err)
	}
	place := `"placement":{"mode":"independent","new_project_title":"Dark mode","reason":"approved plan"}`
	work := `{"client_id":"a","title":"Dark mode","prompt":"p","kind":"task","plan_path":"` + plan + `",` + place + `}`
	deploy := `{"client_id":"d","title":"Integrate, deploy and notify","prompt":"p","kind":"deploy",` + place + `}`
	edge := `{"from_kind":"task","from_client_id":"a","to_client_id":"d","reason":"last"}`
	for name, c := range map[string]struct{ payload, want string }{
		"one task and its deploy": {`"new_tasks":[` + work + `,` + deploy + `],"edges":[` + edge + `]`, ""},
		"already implemented":     {`"new_tasks":[],"edges":[]`, ""},
		"no deploy task":          {`"new_tasks":[` + work + `],"edges":[]`, "has 0 deploy tasks"},
		"plan written again": {`"new_tasks":[` + strings.Replace(work, `"kind":"task"`, `"kind":"plan"`, 1) + `,` + deploy + `],"edges":[` + edge + `]`,
			"already written"},
		"named as a spec": {`"project":{"title":"Dark mode","spec_path":"` + plan + `"},"new_tasks":[` + work + `,` + deploy + `],"edges":[` + edge + `]`,
			"only for a spec"},
	} {
		t.Run(name, func(t *testing.T) {
			fake := filepath.Join(t.TempDir(), "clauto")
			if err := os.WriteFile(fake, []byte("#!/bin/sh\ncat >/dev/null\necho '{\"structured_output\":{\"summary\":\"ok\","+c.payload+"}}'\n"), 0o755); err != nil {
				t.Fatal(err)
			}
			_, err := (&Orchestrator{ClautoBin: fake}).Run(context.Background(), dir, model.AppGraph{App: "claudio"}, model.OrchestrateJob{ID: 1, App: "claudio", DocumentPath: plan})
			if c.want == "" && err != nil {
				t.Fatalf("Run: %v", err)
			}
			if c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)) {
				t.Fatalf("Run error = %v, want %q", err, c.want)
			}
		})
	}
}

func TestOrchestratorSystemPromptStatesTheRules(t *testing.T) {
	for _, want := range []string{
		"you have Read, Grep and Glob",
		"it joins an existing project that is draft or active (set project_id)",
		"Never set project_id to a done project.",
		"Add a deploy task to an existing draft or active project only when it has none.",
		"Never name the replaced task in an edge: it is cancelled, so use its replacements.",
		"Leave project out when no spec is attached.",
		"writing the plan uses at most 50% of a session's context window, and so does executing it",
		"Kinds: use kind task for ordinary work. Use plan only for a task that writes a plan to its plan_path. Use execute only together with the plan task it runs, in this same output; work that carries out a plan already written is kind task, with the plan's path in its prompt and in plan_path.",
		"Give every new task a unique client_id. In edges, from_kind is task or question; name new tasks with from_client_id and to_client_id, and existing tasks and questions with from_id and to_id.",
		"Decide how many plans it needs, from 1 to N. One plan is fine when it fits",
		`plan_path "docs/superpowers/plans/<today>-<feature>-<K>.md"`,
		`plan_client_id "plan-K", and an edge plan-K -> exec-K`,
		"- independent: it starts a new project.",
		"- dependency: it joins an existing project",
		"- follow_up: it waits on some of an existing project's tasks",
		"If it is done, start a new project linked to it",
		`exactly one task of kind "deploy"`,
		"The one exception is a very simple project: a new project with exactly one task of kind task or explainer that ships no code.",
		"Use explainer for a task that only explains something to the user",
		"Anything that changes Go or iOS code, or anything that needs a deploy, still gets the deploy task, and a spec's project (plan and execute pairs) and a project that implements an approved plan always end with one. When in doubt, keep the deploy task.",
		"at most 50% of an agent's context window",
		"Every edge has a one-line reason. Never make a cycle.",
		"an edge's to_id may only name a draft or queued task",
		"skip the Execution Handoff",
		"That summary is Markdown, because the app renders it: every prompt asks for a nicely formatted Markdown summary with short headings or bold labels, bullet lists for the changes, code spans for file, function and command names, fenced code blocks for commands, links as Markdown links, and a Tests line with the results.",
		"then call complete_task with a Markdown summary whose bullets list the versions deployed, the check results and the notification sent.",
		"do not call orchestrate_app or orchestrate_project",
		"use subagent-driven-development to execute <plan_path>",
		"replace_task_id may only name a draft task",
		"is a short name of two or three words",
		`for example "Voice task sorting", not a sentence`,
		"A task that depends on, or is depended on by, a task of a project joins that project, so that they share its name.",
		"from_id and to_id only use ids that appear in the graph",
		"Ask when there are competing options: you also have the claudio MCP server's ask_question tool.",
		"Read the code and graph first, then call ask_question whenever there are two or more reasonable, competing options",
		"State 2-4 options with the recommended one first and a short recommendation, batch related questions in one call, pass a 2-4 sentence summary so the user can answer from their phone",
		"Still proceed without asking when one option is clearly best or the choice is trivial or easily reversed, and never ask the same thing twice.",
		"Never ask to confirm a step the job already settles, such as turning an attached approved spec into plans or implementing an attached approved plan; never call any other claudio MCP tool yourself.",
		"when the user's draft includes a /skill-name",
		"a draft that also asks to build, fix or ship something is not one",
		"An explainer task's prompt is the exception: it names no files, tests, summary, commit or merge instructions (see rule 6).",
		"For an explainer task, drop /report and /overexplain: the runner delivers the page.",
		"the runner adds who the reader is and how to publish the page, notify and finish, so leave those out.",
	} {
		if !strings.Contains(orchestratorSystemPrompt, want) {
			t.Errorf("system prompt is missing %q", want)
		}
	}
	if !strings.Contains(orchestratorAgentFile, "keep /skill-name in the prompts of the tasks") {
		t.Error("agy orchestrator agent does not say to keep /skill-name in task prompts")
	}
	for _, want := range []string{
		"Use kind explainer for a task that only explains something to the user and changes nothing.",
		"An explainer task's prompt is the exception: leave the summary, complete_task and other finish steps\nout of it, since the runner adds them.",
		"For an explainer task, drop /report and /overexplain: the runner delivers the page.",
	} {
		if !strings.Contains(orchestratorAgentFile, want) {
			t.Errorf("agy orchestrator agent is missing %q", want)
		}
	}
}

func TestRunPutsTodaysDateInThePrompt(t *testing.T) {
	tmp := t.TempDir()
	saved := filepath.Join(tmp, "stdin.txt")
	fake := filepath.Join(tmp, "clauto")
	script := "#!/bin/sh\ncat > " + saved + "\necho '{\"structured_output\":{\"summary\":\"ok\",\"new_tasks\":[],\"edges\":[]}}'\n"
	if err := os.WriteFile(fake, []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	o := &Orchestrator{ClautoBin: fake, Now: func() time.Time { return time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC) }}
	if _, err := o.Run(context.Background(), tmp, model.AppGraph{App: "claudio"}, model.OrchestrateJob{ID: 1, App: "claudio"}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	got, err := os.ReadFile(saved)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(got), "Today: 2026-12-21") {
		t.Fatalf("prompt does not carry the date:\n%s", got)
	}
}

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
	wantArgs := "\n--strict-mcp-config\n--mcp-config\n{\"mcpServers\":{\"claudio\":{\"command\":\"claudio-proxy\"}}}\n--disallowedTools\n" + orchestratorDisallowedMCPTools + "\n--tools\nRead,Grep,Glob\n"
	if !strings.Contains(string(args), wantArgs) {
		t.Errorf("clauto args:\n%s\nwant it to contain:\n%s", args, wantArgs)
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

func TestRunRequiresAProjectWhenASpecIsAttached(t *testing.T) {
	dir := t.TempDir()
	spec := filepath.Join(dir, "spec.md")
	if err := os.WriteFile(spec, []byte("# Dark mode"), 0o644); err != nil {
		t.Fatal(err)
	}
	fake := func(name, output string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte("#!/bin/sh\necho '"+output+"'\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		return path
	}
	job := model.OrchestrateJob{ID: 1, App: "claudio", DocumentPath: spec}
	g := model.AppGraph{App: "claudio"}

	noProject := fake("no-project", `{"structured_output":{"summary":"ok","new_tasks":[],"edges":[]}}`)
	_, err := (&Orchestrator{ClautoBin: noProject}).Run(context.Background(), dir, g, job)
	if err == nil || !strings.Contains(err.Error(), "names no project") {
		t.Fatalf("Run error = %v, want the missing project", err)
	}

	withProject := fake("with-project", strings.ReplaceAll(specOutput, "\n", " "))
	if _, err := (&Orchestrator{ClautoBin: withProject}).Run(context.Background(), dir, g, job); err != nil {
		t.Fatalf("Run with a project: %v", err)
	}
}

func TestOrchestratorRefusesAMissingAppRepo(t *testing.T) {
	bin := t.TempDir()
	fake := filepath.Join(bin, "clauto")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\ntouch \"$(dirname \"$0\")/ran\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	o := &Orchestrator{ClautoBin: fake}
	for name, c := range map[string]struct{ dir, want string }{
		"missing path":    {filepath.Join(bin, "no-such-app"), "cannot be read"},
		"not a directory": {fake, "is not a directory"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := o.Run(context.Background(), c.dir, model.AppGraph{App: "x"}, model.OrchestrateJob{App: "x"})
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("Run error = %v, want %q", err, c.want)
			}
			if _, statErr := os.Stat(filepath.Join(bin, "ran")); statErr == nil {
				t.Fatal("clauto ran without an app repo")
			}
		})
	}
}

func TestCheckSuggestionsToleratesFourWordProjectNames(t *testing.T) {
	placed := &model.Placement{Mode: model.PlacementIndependent, NewProjectTitle: "Voice task sorting fixes", Reason: "new"}
	req := model.SuggestionsRequest{NewTasks: []model.SuggestedTask{
		{ClientID: "a", Title: "A", Prompt: "a", Kind: model.TaskKindTask, Placement: placed},
		{ClientID: "d", Title: "Deploy", Prompt: "ship", Kind: model.TaskKindDeploy, Placement: placed},
	}}
	if err := CheckSuggestions(req, checkGraph(), nil); err != nil {
		t.Fatalf("CheckSuggestions: %v", err)
	}
}

// A follow-up split into several tasks may link only its first task to the finished project
// and place the rest as independent under the same title (task #518's pass): one project.
func TestCheckSuggestionsAcceptsAFollowUpProjectLinkedByOneTask(t *testing.T) {
	indep := &model.Placement{Mode: model.PlacementIndependent, NewProjectTitle: "macOS app build", Reason: "same project"}
	req := model.SuggestionsRequest{
		NewTasks: []model.SuggestedTask{
			{ClientID: "plan-1", Title: "Write plan 1", Prompt: "p", Kind: model.TaskKindPlan, PlanPath: "docs/p1.md",
				Placement: &model.Placement{Mode: model.PlacementFollowUp, NewProjectTitle: "macOS app build", LinkedProjectID: ptr(2), Reason: "splits #20's plan"}},
			{ClientID: "exec-1", Title: "Execute plan 1", Prompt: "e", Kind: model.TaskKindExecute, PlanPath: "docs/p1.md", PlanClientID: "plan-1", Placement: indep},
			{ClientID: "deploy", Title: "Integrate, deploy and notify", Prompt: "ship", Kind: model.TaskKindDeploy, Placement: indep},
		},
		Edges: []model.SuggestedEdge{
			{FromKind: "task", FromID: 20, ToClientID: "plan-1", Reason: "builds on 20"},
			{FromKind: "task", FromClientID: "plan-1", ToClientID: "exec-1", Reason: "runs the plan"},
			{FromKind: "task", FromClientID: "exec-1", ToClientID: "deploy", Reason: "ships it"},
		},
	}
	if err := CheckSuggestions(req, checkGraph(), nil); err != nil {
		t.Fatalf("CheckSuggestions: %v", err)
	}
}

func TestCheckSuggestionsRejectsANewProjectWithTwoLinks(t *testing.T) {
	graph := checkGraph()
	graph.Projects = append(graph.Projects, model.Project{ID: 3, App: "claudio", Title: "Old", Status: model.ProjectStatusDone})
	follow := func(id string, link int64) model.SuggestedTask {
		return model.SuggestedTask{ClientID: id, Title: id, Prompt: id, Kind: model.TaskKindTask,
			Placement: &model.Placement{Mode: model.PlacementFollowUp, NewProjectTitle: "Fixes", LinkedProjectID: ptr(link), Reason: "r"}}
	}
	deploy := follow("deploy", 2)
	deploy.Kind = model.TaskKindDeploy
	req := model.SuggestionsRequest{NewTasks: []model.SuggestedTask{follow("a", 2), follow("b", 3), deploy}}
	err := CheckSuggestions(req, graph, nil)
	if err == nil || !strings.Contains(err.Error(), `new project "Fixes" is linked to projects 2 and 3`) {
		t.Fatalf("got %v", err)
	}
}

// A pass that names a draft the user has open must reach the server, which keeps the draft
// waiting: failing it here would mark every other draft of the app as failed.
func TestCheckSuggestionsLetsAHeldDraftThrough(t *testing.T) {
	held := model.Task{ID: 7, App: "claudio", Status: model.TaskStatusOnHold, PrevStatus: model.TaskStatusDraft, OrchestratorNeeded: true}
	graph := model.AppGraph{App: "claudio", Nodes: []model.GraphNode{{Kind: "task", ID: 7, Task: &held}}}
	if err := CheckSuggestions(model.SuggestionsRequest{ReplaceTaskID: ptr(7)}, graph, nil); err != nil {
		t.Fatal(err)
	}
	held.PrevStatus = model.TaskStatusQueued
	if err := CheckSuggestions(model.SuggestionsRequest{ReplaceTaskID: ptr(7)}, graph, nil); err == nil {
		t.Fatal("a held queued task is not a draft")
	}
}

func TestOrchestratorSystemPromptSaysWhichNewProjectsAreApproved(t *testing.T) {
	want := "A new project that is small (one or two tasks plus its deploy task, or a single task with none) that waits on nothing unfinished outside it (edges from done tasks and answered questions are fine, as are edges between its own tasks) and that nothing outside it waits on is approved the same way, follow-ups of finished work included, unless it is the spec's project"
	if !strings.Contains(orchestratorSystemPrompt, want) {
		t.Errorf("system prompt is missing %q", want)
	}
}

// Agents notify through Claudio: the orchestrator must not tell a task to use ntfy.
func TestOrchestratorPromptNotifiesThroughClaudio(t *testing.T) {
	for _, want := range []string{
		"a research question answered by a claudio notify notification",
		"send one notification with ~/.local/bin/claudio notify",
		"never ntfy",
		`~/.local/bin/claudio notify --title "<title>" "<message>"`,
		"add --failed",
		"attached to this task's deploy push",
	} {
		if !strings.Contains(orchestratorSystemPrompt, want) {
			t.Errorf("system prompt is missing %q", want)
		}
	}
	if strings.Contains(orchestratorSystemPrompt, "ntfy notification") {
		t.Error("system prompt still asks for an ntfy notification")
	}
}

func TestOrchestratorQuestionContextAndMCPConfigEnv(t *testing.T) {
	pid := int64(42)
	draft := model.Task{ID: 10, App: "claudio", Status: model.TaskStatusDraft, OrchestratorNeeded: true}
	projectTask := model.Task{ID: 11, App: "claudio", ProjectID: &pid, Status: model.TaskStatusDraft, OrchestratorNeeded: true}
	graph := model.AppGraph{
		App:      "claudio",
		Projects: []model.Project{{ID: pid, App: "claudio", Title: "Cards", Status: model.ProjectStatusActive}},
		Nodes: []model.GraphNode{
			{Kind: "task", ID: draft.ID, Task: &draft},
			{Kind: "task", ID: projectTask.ID, Task: &projectTask},
		},
	}

	// Project feedback job carries ProjectID.
	tid, gotPID := orchestratorQuestionContext(graph, model.OrchestrateJob{App: "claudio", ProjectID: pid}, nil)
	if tid != 0 || gotPID != pid {
		t.Fatalf("project feedback: want (0, %d), got (%d, %d)", pid, tid, gotPID)
	}

	// InfoTaskID carries both task and its project.
	tid, gotPID = orchestratorQuestionContext(graph, model.OrchestrateJob{App: "claudio", InfoTaskID: projectTask.ID}, nil)
	if tid != projectTask.ID || gotPID != pid {
		t.Fatalf("info task: want (%d, %d), got (%d, %d)", projectTask.ID, pid, tid, gotPID)
	}

	// Placement pass picks PlaceTaskID (or first unplaced draft).
	tid, gotPID = orchestratorQuestionContext(graph, model.OrchestrateJob{App: "claudio", Summary: model.PlaceTasksSummary, PlaceTaskID: draft.ID}, nil)
	if tid != draft.ID || gotPID != 0 {
		t.Fatalf("placement pass: want (%d, 0), got (%d, %d)", draft.ID, tid, gotPID)
	}

	// mcpConfigJSON embeds CLAUDIO_TASK_ID and CLAUDIO_PROJECT_ID when set, and omits env when empty.
	o := &Orchestrator{ProxyBin: "/bin/claudio-proxy"}
	cfg, err := o.mcpConfigJSON(orchestratorQuestionEnv(draft.ID, pid))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(cfg, `"CLAUDIO_TASK_ID":"10"`) || !strings.Contains(cfg, `"CLAUDIO_PROJECT_ID":"42"`) {
		t.Fatalf("mcpConfigJSON missing env vars: %s", cfg)
	}
	plainCfg, err := o.mcpConfigJSON(nil)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(plainCfg, `"env"`) {
		t.Fatalf("mcpConfigJSON should omit env when empty: %s", plainCfg)
	}
}
