package runner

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
	g := model.AppGraph{App: "claudio"}
	job := model.OrchestrateJob{ID: 4, App: "claudio"}
	req, err := o.Run(context.Background(), tmp, g, job)
	if err != nil {
		t.Fatalf("Orchestrator.Run: %v", err)
	}
	if req.JobID != 4 || len(req.NewTasks) != 1 || req.NewTasks[0].Title != "Task A" {
		t.Fatalf("got %+v", req)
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
	if _, ok := project.Properties["title"]; !ok || !slices.Equal(project.Required, []string{"title", "spec_path"}) {
		t.Errorf("project = %+v, want title and required [title spec_path]", project)
	}
}
