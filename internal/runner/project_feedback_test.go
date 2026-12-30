package runner

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"claudio/internal/model"
)

func TestProjectFeedbackPromptIncludesContextAndRequestAtEnd(t *testing.T) {
	longPrompt := strings.Repeat("p", orchestratorDoneTaskTextCap+200)
	longSummary := strings.Repeat("s", orchestratorDoneTaskTextCap+200)
	linked := int64(99)
	g := revisionGraph()
	g.Projects[0].SpecPath = "docs/superpowers/specs/tv-remote.md"
	g.Projects[0].Approved = true
	g.Projects[0].LinkedProjectID = &linked
	graphTask(g, 9).Prompt = longPrompt
	graphTask(g, 9).Summary = longSummary

	userReq := "Please cancel the check task and rewrite Build to use pyatv."
	job := model.OrchestrateJob{
		ID:        7,
		App:       "claudio",
		ProjectID: 1,
		Summary:   userReq,
	}

	prompt, err := buildOrchestratorPrompt(g, job, "", "2026-12-30", []string{"claudio", "other"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(prompt, "Trigger summary:") {
		t.Errorf("project feedback prompt must not put the request in Trigger summary")
	}
	wantSuffix := "\n## User Request\n" + userReq + "\n"
	if !strings.HasSuffix(prompt, wantSuffix) {
		t.Errorf("prompt does not end with User Request; tail:\n%s", prompt[max(0, len(prompt)-200):])
	}

	// Parse the Project Context JSON block and verify all required fields.
	_, after, ok := strings.Cut(prompt, "## Project Context (JSON)\n```json\n")
	if !ok {
		t.Fatalf("missing Project Context section in prompt")
	}
	rawJSON, _, ok := strings.Cut(after, "\n```")
	if !ok {
		t.Fatalf("unterminated Project Context JSON block")
	}
	var ctx struct {
		ID              int64  `json:"id"`
		Title           string `json:"title"`
		Status          string `json:"status"`
		Approved        bool   `json:"approved"`
		SpecPath        string `json:"spec_path"`
		LinkedProjectID *int64 `json:"linked_project_id"`
		Tasks           []struct {
			ID      int64  `json:"id"`
			Title   string `json:"title"`
			Kind    string `json:"kind"`
			Status  string `json:"status"`
			Prompt  string `json:"prompt"`
			Summary string `json:"summary"`
		} `json:"tasks"`
		Edges []struct {
			FromKind string `json:"from_kind"`
			FromID   int64  `json:"from_id"`
			ToKind   string `json:"to_kind"`
			ToID     int64  `json:"to_id"`
			Source   string `json:"source"`
		} `json:"edges"`
	}
	if err := json.Unmarshal([]byte(rawJSON), &ctx); err != nil {
		t.Fatalf("unmarshal project context: %v\n%s", err, rawJSON)
	}
	if ctx.ID != 1 || ctx.Title != "TV remote" || ctx.Status != model.ProjectStatusDraft || !ctx.Approved ||
		ctx.SpecPath != "docs/superpowers/specs/tv-remote.md" || ctx.LinkedProjectID == nil || *ctx.LinkedProjectID != 99 {
		t.Fatalf("project metadata mismatch: %+v", ctx)
	}
	if len(ctx.Tasks) != 6 { // tasks 9, 10, 11, 12, 13, 40
		t.Fatalf("got %d tasks, want 6: %+v", len(ctx.Tasks), ctx.Tasks)
	}
	if ctx.Tasks[0].ID != 9 || ctx.Tasks[0].Prompt != longPrompt || ctx.Tasks[0].Summary != longSummary {
		t.Errorf("done task 9 was truncated or missing in Project Context: len(prompt)=%d len(summary)=%d",
			len(ctx.Tasks[0].Prompt), len(ctx.Tasks[0].Summary))
	}
	if len(ctx.Edges) != 5 {
		t.Fatalf("got %d edges, want 5: %+v", len(ctx.Edges), ctx.Edges)
	}

	// Done project context is also retained in both Project Context and Current App Graph.
	doneJob := model.OrchestrateJob{ID: 8, App: "claudio", ProjectID: 2, Summary: "Add follow-up"}
	donePrompt, err := buildOrchestratorPrompt(g, doneJob, "", "2026-12-30", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(donePrompt, "which can no longer change") || !strings.Contains(donePrompt, `"Title 20"`) {
		t.Errorf("done project prompt missing closed-project instruction or task 20")
	}
	if !strings.HasSuffix(donePrompt, "\n## User Request\nAdd follow-up\n") {
		t.Errorf("done project prompt does not end with User Request")
	}
}

func TestProjectFeedbackFollowUpOfAndChecks(t *testing.T) {
	g := revisionGraph()
	openJob := model.OrchestrateJob{ID: 1, App: "claudio", ProjectID: 1, Summary: "Adjust"}
	f, waiting := followUpOf(g, openJob)
	if f == nil || !f.projectFeedback || f.projectClosed || f.feedback || !slices.Equal(f.projects, []int64{1}) {
		t.Fatalf("open project followUpOf: %+v", f)
	}
	if !slices.Contains(waiting, 40) || !slices.Contains(waiting, 50) {
		t.Errorf("waiting drafts should include all waiting drafts (40, 50), got %v", waiting)
	}

	// Valid revision without info_task_id passes both CheckSuggestions and checkRevisionPass.
	rev := goodRevision()
	rev.InfoTaskID = 0
	req := model.SuggestionsRequest{Revision: rev}
	if err := CheckSuggestions(req, g, nil); err != nil {
		t.Errorf("CheckSuggestions rejected valid project feedback revision: %v", err)
	}
	if err := checkRevisionPass(req, f); err != nil {
		t.Errorf("checkRevisionPass rejected valid project feedback revision: %v", err)
	}

	// Rejects info_task_id != 0 on project feedback pass.
	withInfo := goodRevision()
	if err := checkRevisionPass(model.SuggestionsRequest{Revision: withInfo}, f); err == nil || !strings.Contains(err.Error(), "info_task_id must be omitted") {
		t.Errorf("expected info_task_id error, got %v", err)
	}

	// Rejects wrong project_id.
	wrongProj := goodRevision()
	wrongProj.InfoTaskID = 0
	wrongProj.ProjectID = 2
	if err := checkRevisionPass(model.SuggestionsRequest{Revision: wrongProj}, f); err == nil || !strings.Contains(err.Error(), "project_id is 2") {
		t.Errorf("expected project_id error, got %v", err)
	}

	// Rejects replacing or moving unrelated drafts.
	if err := checkRevisionPass(model.SuggestionsRequest{ReplaceTaskID: ptr(50)}, f); err == nil || !strings.Contains(err.Error(), "replace") {
		t.Errorf("expected replace error, got %v", err)
	}
	if err := checkRevisionPass(model.SuggestionsRequest{MoveTasks: []model.SuggestedMove{{TaskID: 50, App: "other", Reason: "r"}}}, f); err == nil || !strings.Contains(err.Error(), "move") {
		t.Errorf("expected move error, got %v", err)
	}

	// Closed project (done): followUpOf marks projectClosed, revision is rejected, follow-up task is accepted.
	doneJob := model.OrchestrateJob{ID: 2, App: "claudio", ProjectID: 2, Summary: "Add follow-up"}
	fDone, _ := followUpOf(g, doneJob)
	if fDone == nil || !fDone.projectFeedback || !fDone.projectClosed {
		t.Fatalf("done project followUpOf: %+v", fDone)
	}
	doneRev := &model.ProjectRevision{
		ProjectID: 2, Summary: "nope",
		NewTasks: []model.RevisionTask{{ClientID: "a", Title: "A", Prompt: "p", Kind: model.TaskKindTask, Reason: "r"}},
	}
	if err := checkRevisionPass(model.SuggestionsRequest{Revision: doneRev}, fDone); err == nil || !strings.Contains(err.Error(), "can no longer change") {
		t.Errorf("expected closed-project revision error, got %v", err)
	}
	if err := CheckSuggestions(model.SuggestionsRequest{Revision: doneRev}, g, nil); err == nil || !strings.Contains(err.Error(), "project 2 is done") {
		t.Errorf("expected CheckSuggestions done-project revision error, got %v", err)
	}
	followUpReq := model.SuggestionsRequest{
		NewTasks: []model.SuggestedTask{{
			ClientID: "f1", Title: "Follow up", Prompt: "do it", Kind: model.TaskKindTask,
			Placement: &model.Placement{Mode: model.PlacementFollowUp, NewProjectTitle: "More work", LinkedProjectID: ptr(2), Reason: "follows old"},
		}},
		Edges: []model.SuggestedEdge{{FromKind: model.DepKindTask, FromID: 20, ToClientID: "f1", Reason: "after 20"}},
	}
	if err := CheckSuggestions(followUpReq, g, nil); err != nil {
		t.Errorf("CheckSuggestions rejected closed-project follow-up: %v", err)
	}
	if err := checkRevisionPass(followUpReq, fDone); err != nil {
		t.Errorf("checkRevisionPass rejected closed-project follow-up: %v", err)
	}

	// Closed project (deploy task running while project status is active): also allows linked_project_id follow-up!
	gDeploy := revisionGraph()
	gDeploy.Projects[0].Status = model.ProjectStatusActive
	graphTask(gDeploy, 13).Status = model.TaskStatusRunning
	fDeploy, _ := followUpOf(gDeploy, openJob)
	if fDeploy == nil || !fDeploy.projectClosed {
		t.Fatalf("deploy-started project should be closed: %+v", fDeploy)
	}
	deployFollowUp := model.SuggestionsRequest{
		NewTasks: []model.SuggestedTask{{
			ClientID: "f1", Title: "Follow up", Prompt: "do it", Kind: model.TaskKindTask,
			Placement: &model.Placement{Mode: model.PlacementFollowUp, NewProjectTitle: "More work", LinkedProjectID: ptr(1), Reason: "deploy started"},
		}},
		Edges: []model.SuggestedEdge{{FromKind: model.DepKindTask, FromID: 13, ToClientID: "f1", Reason: "after deploy"}},
	}
	if err := CheckSuggestions(deployFollowUp, gDeploy, nil); err != nil {
		t.Errorf("CheckSuggestions rejected deploy-started follow-up: %v", err)
	}
}

func TestProjectFeedbackOrchestratorRunEndToEnd(t *testing.T) {
	dir := t.TempDir()
	g := revisionGraph()

	writeMock := func(name string, payload any) string {
		b, err := json.Marshal(map[string]any{"structured_output": payload})
		if err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(dir, name)
		script := "#!/bin/sh\ncat >/dev/null\nprintf '%s' '" + strings.ReplaceAll(string(b), "'", "'\\''") + "'\n"
		if err := os.WriteFile(p, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		return p
	}

	// 1. Open project feedback returns a revision with InfoTaskID == 0 and leaves drafts in WaitingTaskIDs.
	rev := goodRevision()
	rev.InfoTaskID = 0
	o := &Orchestrator{ClautoBin: writeMock("clauto-open", map[string]any{
		"summary": "Proposed revision", "new_tasks": []any{}, "edges": []any{}, "revision": rev,
	})}
	req, err := o.Run(context.Background(), dir, g, model.OrchestrateJob{ID: 10, App: "claudio", ProjectID: 1, Summary: "Skip check"})
	if err != nil {
		t.Fatalf("open project Run: %v", err)
	}
	if req.Revision == nil || req.Revision.ProjectID != 1 || req.Revision.InfoTaskID != 0 {
		t.Fatalf("revision: %+v", req.Revision)
	}
	if !slices.Contains(req.WaitingTaskIDs, 50) {
		t.Errorf("unrelated draft 50 missing from WaitingTaskIDs: %v", req.WaitingTaskIDs)
	}

	// 2. Closed (done) project feedback returns follow-up tasks instead of a revision.
	oDone := &Orchestrator{ClautoBin: writeMock("clauto-done", map[string]any{
		"summary": "Created follow-up",
		"new_tasks": []any{map[string]any{
			"client_id": "f1", "title": "Follow up", "prompt": "do it", "kind": "task",
			"placement": map[string]any{"mode": "follow_up", "new_project_title": "Follow up", "linked_project_id": 2, "reason": "project is done"},
		}},
		"edges": []any{map[string]any{"from_kind": "task", "from_id": 20, "to_client_id": "f1", "reason": "after 20"}},
	})}
	req2, err := oDone.Run(context.Background(), dir, g, model.OrchestrateJob{ID: 11, App: "claudio", ProjectID: 2, Summary: "Do more"})
	if err != nil {
		t.Fatalf("done project Run: %v", err)
	}
	if req2.Revision != nil || len(req2.NewTasks) != 1 || !slices.Contains(req2.WaitingTaskIDs, 50) {
		t.Fatalf("done project result: %+v", req2)
	}
}
