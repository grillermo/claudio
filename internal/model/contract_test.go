package model

import (
	"encoding/json"
	"reflect"
	"testing"
)

// The orchestrator's output, as plan 4's prompt will produce it and plan 6 will apply it.
// Raw JSON on purpose: these names are the contract.
const suggestionsJSON = `{
	"job_id": 12,
	"project": {"title": "M8", "spec_path": "docs/specs/m8.md"},
	"new_tasks": [
		{"client_id": "plan-1", "title": "Write plan 1", "prompt": "write it", "kind": "plan",
		 "plan_path": "docs/plans/m8-1.md",
		 "placement": {"mode": "independent", "new_project_title": "M8", "reason": "new feature"}},
		{"client_id": "exec-1", "title": "Execute plan 1", "prompt": "run it", "kind": "execute",
		 "plan_path": "docs/plans/m8-1.md", "plan_client_id": "plan-1",
		 "placement": {"mode": "dependency", "project_id": 3, "reason": "project 3 needs it"}},
		{"client_id": "fix", "title": "Fix", "prompt": "fix it", "kind": "task",
		 "placement": {"mode": "follow_up", "linked_project_id": 2, "new_project_title": "M7 fixes", "reason": "M7 is done"}}
	]
}`

func TestSuggestionsContractRoundTrips(t *testing.T) {
	var req SuggestionsRequest
	if err := json.Unmarshal([]byte(suggestionsJSON), &req); err != nil {
		t.Fatal(err)
	}
	three, two := int64(3), int64(2)
	want := SuggestionsRequest{
		JobID:   12,
		Project: &SuggestedProject{Title: "M8", SpecPath: "docs/specs/m8.md"},
		NewTasks: []SuggestedTask{
			{ClientID: "plan-1", Title: "Write plan 1", Prompt: "write it", Kind: TaskKindPlan, PlanPath: "docs/plans/m8-1.md",
				Placement: &Placement{Mode: PlacementIndependent, NewProjectTitle: "M8", Reason: "new feature"}},
			{ClientID: "exec-1", Title: "Execute plan 1", Prompt: "run it", Kind: TaskKindExecute, PlanPath: "docs/plans/m8-1.md", PlanClientID: "plan-1",
				Placement: &Placement{Mode: PlacementDependency, ProjectID: &three, Reason: "project 3 needs it"}},
			{ClientID: "fix", Title: "Fix", Prompt: "fix it", Kind: TaskKindTask,
				Placement: &Placement{Mode: PlacementFollowUp, LinkedProjectID: &two, NewProjectTitle: "M7 fixes", Reason: "M7 is done"}},
		},
	}
	if !reflect.DeepEqual(req, want) {
		t.Fatalf("decoded:\n got %+v\nwant %+v", req, want)
	}

	b, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	var got, sent any
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(suggestionsJSON), &sent); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, sent) {
		t.Fatalf("encoded:\n got %s\nwant %s", b, suggestionsJSON)
	}
}

// What the runner built before M8 posts: none of the new fields.
func TestOldSuggestionsStillDecode(t *testing.T) {
	var req SuggestionsRequest
	if err := json.Unmarshal([]byte(`{"job_id":1,"new_tasks":[{"client_id":"a","title":"A","prompt":"do a"}]}`), &req); err != nil {
		t.Fatal(err)
	}
	if req.Project != nil || len(req.NewTasks) != 1 || req.NewTasks[0] != (SuggestedTask{ClientID: "a", Title: "A", Prompt: "do a"}) {
		t.Fatalf("got %+v", req)
	}
}

func TestTaskAndProjectFieldNames(t *testing.T) {
	three := int64(3)
	cases := []struct {
		name string
		in   any
		want map[string]any
	}{
		{"task", Task{App: "claudio", ProjectID: &three, Kind: TaskKindPlan, PlanPath: "docs/p.md"},
			map[string]any{"app": "claudio", "project": "claudio", "project_id": 3.0, "kind": "plan", "plan_path": "docs/p.md"}},
		{"create task", CreateTaskRequest{App: "claudio", ProjectID: &three, Kind: TaskKindDeploy, PlanPath: "docs/p.md"},
			map[string]any{"app": "claudio", "project": "claudio", "project_id": 3.0, "kind": "deploy", "plan_path": "docs/p.md"}},
		{"task images", Task{Images: []ReviewImage{{SHA256: "ab", Mime: "image/png", Width: 3, Height: 2, URL: "/api/review-images/ab"}}},
			map[string]any{"images": []any{map[string]any{"sha256": "ab", "mime": "image/png", "width": 3.0, "height": 2.0, "url": "/api/review-images/ab"}}}},
		{"task without images", Task{}, map[string]any{"images": nil}},
		{"create task with images", CreateTaskRequest{Images: []string{"ab", "cd"}}, map[string]any{"images": []any{"ab", "cd"}}},
		{"create task without images", CreateTaskRequest{}, map[string]any{"images": nil}},
		{"project", Project{ID: 4, App: "claudio", Title: "M8", SpecPath: "docs/s.md", Status: ProjectStatusActive, LinkedProjectID: &three},
			map[string]any{"id": 4.0, "app": "claudio", "title": "M8", "spec_path": "docs/s.md", "status": "active", "linked_project_id": 3.0}},
		{"graph", AppGraph{App: "claudio", Projects: []Project{}},
			map[string]any{"app": "claudio", "project": "claudio", "projects": []any{}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b, err := json.Marshal(tc.in)
			if err != nil {
				t.Fatal(err)
			}
			var got map[string]any
			if err := json.Unmarshal(b, &got); err != nil {
				t.Fatal(err)
			}
			for k, v := range tc.want {
				if !reflect.DeepEqual(got[k], v) {
					t.Errorf("%s = %v, want %v in %s", k, got[k], v, b)
				}
			}
		})
	}
}

func TestTaskJSONAlwaysCarriesDisplayFields(t *testing.T) {
	raw, err := json.Marshal(Task{ID: 1, Status: TaskStatusDraft})
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"display_status", "needs_approval", "holdable", "actions"} {
		if _, ok := m[k]; !ok {
			t.Errorf("task JSON has no %q: %s", k, raw)
		}
	}
	if _, ok := m["actions"].([]any); !ok {
		t.Errorf("actions must be a JSON array even when empty, got %T (%s)", m["actions"], raw)
	}
}

func TestTaskModelAndEffortJSON(t *testing.T) {
	b, err := json.Marshal(Task{ID: 1, App: "claudio", Model: "sonnet", Effort: "high"})
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	if m["model"] != "sonnet" || m["effort"] != "high" {
		t.Fatalf("got model=%v effort=%v in %s", m["model"], m["effort"], b)
	}
	empty, err := json.Marshal(Task{ID: 2, App: "claudio"})
	if err != nil {
		t.Fatal(err)
	}
	var em map[string]any
	if err := json.Unmarshal(empty, &em); err != nil {
		t.Fatal(err)
	}
	if _, ok := em["model"]; ok {
		t.Fatalf("empty model should be omitted: %s", empty)
	}
	if _, ok := em["effort"]; ok {
		t.Fatalf("empty effort should be omitted: %s", empty)
	}
}
