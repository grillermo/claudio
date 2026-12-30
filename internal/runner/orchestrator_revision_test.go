package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"claudio/internal/lifecycle"
	"claudio/internal/model"
	"claudio/internal/store"
)

// revisionGraph is the user's example. Project 1 has the done task 9, the draft check 10, the draft
// build 11 that waits for it, the queued 12 and the deploy task 13. Draft 40 follows up 11. Task 20
// is finished work of project 2, and draft 50 belongs to nothing.
func revisionGraph() model.AppGraph {
	task := func(id int64, project *int64, kind, status string) model.GraphNode {
		return model.GraphNode{Kind: "task", ID: id, Task: &model.Task{ID: id, App: "claudio", ProjectID: project, Kind: kind,
			Status: status, Title: fmt.Sprintf("Title %d", id), Prompt: fmt.Sprintf("Prompt %d.", id)}}
	}
	edge := func(from, to int64, source string) model.GraphEdge {
		return model.GraphEdge{FromKind: "task", FromID: from, ToKind: "task", ToID: to, Source: source}
	}
	g := model.AppGraph{
		App: "claudio",
		Projects: []model.Project{
			{ID: 1, App: "claudio", Title: "TV remote", Status: model.ProjectStatusDraft},
			{ID: 2, App: "claudio", Title: "Old", Status: model.ProjectStatusDone},
		},
		Nodes: []model.GraphNode{
			task(9, ptr(1), model.TaskKindTask, model.TaskStatusDone),
			task(10, ptr(1), model.TaskKindTask, model.TaskStatusDraft),
			task(11, ptr(1), model.TaskKindTask, model.TaskStatusDraft),
			task(12, ptr(1), model.TaskKindTask, model.TaskStatusQueued),
			task(13, ptr(1), model.TaskKindDeploy, model.TaskStatusDraft),
			task(20, ptr(2), model.TaskKindTask, model.TaskStatusDone),
			task(40, ptr(1), model.TaskKindTask, model.TaskStatusDraft),
			task(50, nil, model.TaskKindTask, model.TaskStatusDraft),
			{Kind: "question", ID: 30, Question: &model.Question{ID: 30, Status: model.StatusAnswered}},
		},
		Edges: []model.GraphEdge{
			edge(10, 11, model.DepSourceOrchestrator), edge(11, 13, model.DepSourceOrchestrator),
			edge(12, 13, model.DepSourceOrchestrator), edge(40, 13, model.DepSourceOrchestrator),
			edge(11, 40, model.DepSourceUser),
		},
	}
	for _, id := range []int64{40, 50} {
		graphTask(g, id).OrchestratorNeeded = true
	}
	return g
}

// followUpGraph is revisionGraph with draft 50 waiting inside project 1, so that no draft without a
// project goes before follow-up 40.
func followUpGraph() model.AppGraph {
	g := revisionGraph()
	graphTask(g, 50).ProjectID = ptr(1)
	return g
}

func graphTask(g model.AppGraph, id int64) *model.Task {
	for _, n := range g.Nodes {
		if n.Task != nil && n.Task.ID == id {
			return n.Task
		}
	}
	return nil
}

func goodRevision() *model.ProjectRevision {
	return &model.ProjectRevision{
		ProjectID: 1, InfoTaskID: 40, Summary: "pyatv works.",
		Edits:       []model.RevisionEdit{{TaskID: 12, Prompt: "Use pyatv.", Reason: "proved"}},
		Cancels:     []model.RevisionCancel{{TaskID: 10, Reason: "proved"}},
		NewTasks:    []model.RevisionTask{{ClientID: "pair", Title: "Pair", Prompt: "Pair it.", Kind: model.TaskKindTask, Reason: "needed"}},
		AddEdges:    []model.SuggestedEdge{{FromKind: "task", FromClientID: "pair", ToID: 11, Reason: "credentials"}},
		RemoveEdges: []model.SuggestedEdge{{FromKind: "task", FromID: 10, ToID: 11, Reason: "cancelled"}},
	}
}

func TestFollowUpOf(t *testing.T) {
	place := model.OrchestrateJob{App: "claudio", Summary: model.PlaceTasksSummary}
	for name, c := range map[string]struct {
		change  func(g model.AppGraph) model.AppGraph
		job     model.OrchestrateJob
		want    int64
		waiting []int64
	}{
		"follow-up of a draft":     {nil, place, 40, []int64{50}},
		"job without a summary":    {nil, model.OrchestrateJob{}, 40, []int64{50}},
		"it could join no project": {func(g model.AppGraph) model.AppGraph { graphTask(g, 40).ProjectID = nil; return g }, place, 40, []int64{50}},
		"original is queued": {func(g model.AppGraph) model.AppGraph {
			graphTask(g, 11).Status = model.TaskStatusQueued
			return g
		}, place, 40, []int64{50}},
		"original is held": {func(g model.AppGraph) model.AppGraph {
			graphTask(g, 11).Status, graphTask(g, 11).PrevStatus = model.TaskStatusOnHold, model.TaskStatusDraft
			return g
		}, place, 40, []int64{50}},
		"original has started": {func(g model.AppGraph) model.AppGraph {
			graphTask(g, 11).Status = model.TaskStatusRunning
			return g
		}, place, 0, nil},
		"original has no project": {func(g model.AppGraph) model.AppGraph {
			graphTask(g, 11).ProjectID, graphTask(g, 40).ProjectID = nil, nil
			return g
		}, place, 0, nil},
		"edge of an orchestrator": {func(g model.AppGraph) model.AppGraph {
			g.Edges[4].Source = model.DepSourceOrchestrator
			return g
		}, place, 0, nil},
		"edge not there yet": {func(g model.AppGraph) model.AppGraph {
			g.Edges = g.Edges[:4]
			graphTask(g, 40).ProjectID = nil
			graphTask(g, 40).Prompt = "pyatv works\n\nFollow-up to task #11 \"Build\" (app claudio, status draft)"
			return g
		}, place, 40, []int64{50}},
		"already decided": {func(g model.AppGraph) model.AppGraph {
			graphTask(g, 40).OrchestratorNeeded = false
			return g
		}, place, 0, nil},
		"waits for a review": {func(g model.AppGraph) model.AppGraph {
			graphTask(g, 40).RevisionReviewID = ptr(7)
			return g
		}, place, 0, nil},
		"held": {func(g model.AppGraph) model.AppGraph {
			graphTask(g, 40).Status = model.TaskStatusOnHold
			return g
		}, place, 0, nil},
		"two follow-ups": {func(g model.AppGraph) model.AppGraph {
			g.Edges = append(g.Edges, model.GraphEdge{FromKind: "task", FromID: 12, ToKind: "task", ToID: 50, Source: model.DepSourceUser})
			return g
		}, place, 40, []int64{50}},
		// Drafts without a project come before a follow-up that is in its project already.
		"an unplaced draft waits": {func(g model.AppGraph) model.AppGraph {
			graphTask(g, 50).ProjectID = nil
			return g
		}, place, 0, []int64{40}},
		"the user put another draft first": {func(g model.AppGraph) model.AppGraph {
			graphTask(g, 40).ProjectID, graphTask(g, 40).PlacementOrder = nil, 50
			graphTask(g, 50).ProjectID, graphTask(g, 50).PlacementOrder = nil, 40
			return g
		}, place, 0, []int64{40}},
		"the user put the follow-up first": {func(g model.AppGraph) model.AppGraph {
			graphTask(g, 40).ProjectID, graphTask(g, 40).PlacementOrder = nil, 40
			graphTask(g, 50).ProjectID, graphTask(g, 50).PlacementOrder = nil, 50
			return g
		}, place, 40, []int64{50}},
		"an earlier pass gave up on the unplaced draft": {func(g model.AppGraph) model.AppGraph {
			graphTask(g, 50).ProjectID, graphTask(g, 50).OrchestratorNeeded = nil, false
			return g
		}, place, 40, nil},
		"the job has a document":     {nil, model.OrchestrateJob{DocumentPath: "docs/spec.md"}, 0, []int64{40}},
		"the job has its own orders": {nil, model.OrchestrateJob{Summary: "Split project 1"}, 0, []int64{40}},
		"feedback": {func(g model.AppGraph) model.AppGraph {
			graphTask(g, 40).OrchestratorNeeded, graphTask(g, 40).RevisionReviewID = false, ptr(7)
			return g
		}, model.OrchestrateJob{Summary: "The user asked", InfoTaskID: 40}, 40, []int64{50}},
		"feedback, task approved": {func(g model.AppGraph) model.AppGraph {
			graphTask(g, 40).OrchestratorNeeded, graphTask(g, 40).Status = false, model.TaskStatusQueued
			return g
		}, model.OrchestrateJob{Summary: "The user asked", InfoTaskID: 40}, 0, []int64{50}},
	} {
		t.Run(name, func(t *testing.T) {
			g := followUpGraph()
			if c.change != nil {
				g = c.change(g)
			}
			f, waiting := followUpOf(g, c.job)
			var got int64
			if f != nil {
				got = f.info.ID
				if !slices.Equal(f.projects, []int64{1}) {
					t.Errorf("projects: %v", f.projects)
				}
			}
			if got != c.want || !slices.Equal(waiting, c.waiting) {
				t.Errorf("follow-up %d, waiting %v; want %d, %v", got, waiting, c.want, c.waiting)
			}
		})
	}
}

func TestTaskNumbers(t *testing.T) {
	for text, want := range map[string][]int64{
		"task 1040 proved it":                    {1040},
		"see #12, #13 and #12":                   {12, 13},
		"Tasks 12, 13 and 14 are done":           {12, 13, 14},
		"la tarea número 7 ya lo probó":          {7},
		"branch claudio/task-31, 25 minutes":     {31, 25},
		"it takes 10 minutes on tvOS 18":         nil,
		"task number 99999999999999999999999999": nil,
	} {
		if got := taskNumbers(text); !slices.Equal(got, want) {
			t.Errorf("taskNumbers(%q) = %v, want %v", text, got, want)
		}
	}
}

func TestAFollowUpPassSeesTheWholeProject(t *testing.T) {
	long := strings.Repeat("a long and detailed text ", 50)
	g := followUpGraph()
	graphTask(g, 9).Prompt, graphTask(g, 9).Summary = "nine "+long, "nine found "+long
	graphTask(g, 20).Summary = "twenty found " + long
	graphTask(g, 40).Prompt = "Task 20 and task #900 proved that pyatv works."
	other := model.Task{ID: 900, App: "mema", Title: "TV probe", Status: model.TaskStatusDone, Summary: "elsewhere found " + long}
	job := model.OrchestrateJob{App: "claudio", Summary: model.PlaceTasksSummary}
	got, err := buildOrchestratorPrompt(g, job, "", "2026-12-27", nil, []model.Task{other})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Draft task 40 follows up task 11 of project 1, not started yet.",
		"nine " + long, "nine found " + long, "twenty found " + long, "elsewhere found " + long,
		"## Finished Tasks of Other Apps That the Follow-up Names (JSON)",
	} {
		if !strings.Contains(got, strings.TrimSpace(want)) {
			t.Errorf("prompt lacks %.60q", want)
		}
	}
	if strings.Contains(got, "place draft task") {
		t.Error("the pass is also told to place another draft")
	}

	// Without the follow-up the finished text is cut, as before.
	graphTask(g, 40).OrchestratorNeeded = false
	if got, _ = buildOrchestratorPrompt(g, job, "", "2026-12-27", nil, nil); strings.Contains(got, strings.TrimSpace(long)) || strings.Contains(got, "twenty found") {
		t.Error("an ordinary pass got the finished tasks in full")
	}
}

func TestFinishedElsewhereReadsOnlyFinishedTasksOutsideTheGraph(t *testing.T) {
	g := followUpGraph()
	graphTask(g, 40).Prompt = "Tasks 20, 900, 901 and 902 say so."
	var asked []int64
	o := &Orchestrator{Task: func(_ context.Context, id int64) (model.Task, error) {
		asked = append(asked, id)
		if id == 902 {
			return model.Task{}, ErrNotFound
		}
		return model.Task{ID: id, Status: map[int64]string{900: model.TaskStatusDone, 901: model.TaskStatusRunning}[id]}, nil
	}}
	f, _ := followUpOf(g, model.OrchestrateJob{})
	got := o.finishedElsewhere(context.Background(), f, g, model.OrchestrateJob{})
	if len(got) != 1 || got[0].ID != 900 || !slices.Equal(asked, []int64{900, 901, 902}) {
		t.Errorf("got %+v, asked %v", got, asked)
	}
}

func TestParseOrchestratorOutputReadsTheRevision(t *testing.T) {
	b, err := json.Marshal(map[string]any{"structured_output": map[string]any{"summary": "s", "new_tasks": []any{}, "edges": []any{}, "revision": goodRevision()}})
	if err != nil {
		t.Fatal(err)
	}
	req, err := ParseOrchestratorOutput(string(b), 1)
	if err != nil || req.Revision == nil {
		t.Fatalf("%+v, %v", req, err)
	}
	if got, _ := json.Marshal(req.Revision); string(got) != string(must(json.Marshal(goodRevision()))) {
		t.Errorf("revision: %s", got)
	}
}

func must(b []byte, err error) []byte {
	if err != nil {
		panic(err)
	}
	return b
}

// Every field the server reads must be in the schema, or the model cannot return it.
func TestTheSchemaCoversTheRevision(t *testing.T) {
	type prop struct {
		Required   []string        `json:"required"`
		Properties map[string]prop `json:"properties"`
		Items      *prop           `json:"items"`
	}
	var s prop
	if err := json.Unmarshal([]byte(orchestratorJSONSchema), &s); err != nil {
		t.Fatal(err)
	}
	rev := s.Properties["revision"]
	if slices.Contains(s.Required, "revision") || !slices.Equal(rev.Required, []string{"project_id", "summary"}) {
		t.Errorf("required: %v, %v", s.Required, rev.Required)
	}
	if _, ok := rev.Properties["info_task_id"]; !ok {
		t.Errorf("revision has no info_task_id")
	}
	for list, fields := range map[string][]string{
		"edits":        {"task_id", "title", "prompt", "reason"},
		"cancels":      {"task_id", "reason"},
		"new_tasks":    {"client_id", "title", "prompt", "kind", "plan_path", "plan_client_id", "reason"},
		"add_edges":    {"from_kind", "from_id", "from_client_id", "to_id", "to_client_id", "reason"},
		"remove_edges": {"from_kind", "from_id", "to_id", "reason"},
	} {
		items := rev.Properties[list].Items
		if items == nil {
			t.Errorf("no %s", list)
			continue
		}
		if !slices.Contains(items.Required, "reason") {
			t.Errorf("%s does not require a reason", list)
		}
		for _, f := range fields {
			if _, ok := items.Properties[f]; !ok {
				t.Errorf("%s has no %s", list, f)
			}
		}
	}
}

func TestCheckSuggestionsAcceptsARevision(t *testing.T) {
	g := revisionGraph()
	if err := CheckSuggestions(model.SuggestionsRequest{Revision: goodRevision()}, g, nil); err != nil {
		t.Error(err)
	}
	pair := goodRevision()
	pair.NewTasks = []model.RevisionTask{
		{ClientID: "p", Title: "Plan", Prompt: "p", Kind: model.TaskKindPlan, PlanPath: "docs/p.md", Reason: "r"},
		{ClientID: "e", Title: "Run", Prompt: "e", Kind: model.TaskKindExecute, PlanPath: "docs/p.md", PlanClientID: "p", Reason: "r"},
	}
	pair.AddEdges = []model.SuggestedEdge{{FromKind: "question", FromID: 30, ToClientID: "e", Reason: "r"}, {FromKind: "task", FromID: 20, ToID: 11, Reason: "r"}}
	if err := CheckSuggestions(model.SuggestionsRequest{Revision: pair}, g, nil); err != nil {
		t.Error(err)
	}
	all := &model.ProjectRevision{ProjectID: 1, InfoTaskID: 40, Summary: "Not needed any more."}
	for _, id := range []int64{10, 11, 12, 13} {
		all.Cancels = append(all.Cancels, model.RevisionCancel{TaskID: id, Reason: "r"})
	}
	if err := CheckSuggestions(model.SuggestionsRequest{Revision: all}, g, nil); err != nil {
		t.Errorf("cancel everything: %v", err)
	}
}

func TestCheckSuggestionsRejectsBadRevisions(t *testing.T) {
	edge := func(kind string, from, to int64) model.SuggestedEdge {
		return model.SuggestedEdge{FromKind: kind, FromID: from, ToID: to, Reason: "r"}
	}
	for name, c := range map[string]struct {
		change func(r *model.SuggestionsRequest, g model.AppGraph)
		want   string
	}{
		"its own checks":      {func(r *model.SuggestionsRequest, _ model.AppGraph) { r.Revision.Summary = "" }, "summary required"},
		"unknown project":     {func(r *model.SuggestionsRequest, _ model.AppGraph) { r.Revision.ProjectID = 77 }, "project 77 is not one of this app's projects"},
		"unknown info task":   {func(r *model.SuggestionsRequest, _ model.AppGraph) { r.Revision.InfoTaskID = 77 }, "information task 77 is not a task"},
		"info task approved":  {func(_ *model.SuggestionsRequest, g model.AppGraph) { graphTask(g, 40).Status = model.TaskStatusQueued }, "information task 40 is queued"},
		"info task elsewhere": {func(_ *model.SuggestionsRequest, g model.AppGraph) { graphTask(g, 40).ProjectID = ptr(2) }, "information task 40 is in project 2"},
		"with a new task": {func(r *model.SuggestionsRequest, _ model.AppGraph) {
			r.NewTasks = []model.SuggestedTask{newTask("a", "", &model.Placement{Mode: model.PlacementFollowUp, ProjectID: ptr(1), Reason: "r"})}
		}, "it must be the only change of the pass"},
		"replaces the info task": {func(r *model.SuggestionsRequest, _ model.AppGraph) { r.ReplaceTaskID = ptr(40) }, "it must be the only change of the pass"},
		"edits a running task":   {func(_ *model.SuggestionsRequest, g model.AppGraph) { graphTask(g, 12).Status = model.TaskStatusRunning }, "edits task 12: it is running"},
		"edits an unknown task":  {func(r *model.SuggestionsRequest, _ model.AppGraph) { r.Revision.Edits[0].TaskID = 99 }, "edits task 99: it is not a task"},
		"edits nothing":          {func(r *model.SuggestionsRequest, _ model.AppGraph) { r.Revision.Edits[0].Prompt = "Prompt 12." }, "edits task 12: the new text is the one it has"},
		"cancels a done task":    {func(r *model.SuggestionsRequest, _ model.AppGraph) { r.Revision.Cancels[0].TaskID = 9 }, "cancels task 9: it is done"},
		"cancels another project's task": {func(r *model.SuggestionsRequest, _ model.AppGraph) { r.Revision.Cancels[0].TaskID = 50 },
			"cancels task 50: it is not in project 1"},
		"cancels only the deploy task": {func(r *model.SuggestionsRequest, _ model.AppGraph) { r.Revision.Cancels[0].TaskID = 13 }, "cancels the deploy task 13 while"},
		"deploy started":               {func(_ *model.SuggestionsRequest, g model.AppGraph) { graphTask(g, 13).Status = model.TaskStatusRunning }, "deploy task 13 of project 1 is running"},
		"second deploy task": {func(r *model.SuggestionsRequest, _ model.AppGraph) {
			r.Revision.NewTasks[0].Kind = model.TaskKindDeploy
		}, "already has the deploy task 13"},
		"unknown kind":        {func(r *model.SuggestionsRequest, _ model.AppGraph) { r.Revision.NewTasks[0].Kind = "chore" }, `unknown kind "chore"`},
		"plan without a path": {func(r *model.SuggestionsRequest, _ model.AppGraph) { r.Revision.NewTasks[0].Kind = model.TaskKindPlan }, "needs a plan_path"},
		"execute without a plan": {func(r *model.SuggestionsRequest, _ model.AppGraph) {
			r.Revision.NewTasks[0].Kind = model.TaskKindExecute
		}, "an execute task needs"},
		"edge from an unknown task": {func(r *model.SuggestionsRequest, _ model.AppGraph) {
			r.Revision.AddEdges = []model.SuggestedEdge{edge("task", 99, 11)}
		}, "add_edges from task 99"},
		"edge from an unknown question": {func(r *model.SuggestionsRequest, _ model.AppGraph) {
			r.Revision.AddEdges = []model.SuggestedEdge{edge("question", 99, 11)}
		}, "add_edges from question 99"},
		"edge of an unknown kind": {func(r *model.SuggestionsRequest, _ model.AppGraph) {
			r.Revision.AddEdges = []model.SuggestedEdge{edge("", 12, 11)}
		}, `unknown from_kind ""`},
		"edge into a done task": {func(r *model.SuggestionsRequest, _ model.AppGraph) {
			r.Revision.AddEdges = []model.SuggestedEdge{edge("task", 12, 9)}
		}, "add_edges into task 9: it is done"},
		"removes an edge that is not there": {func(r *model.SuggestionsRequest, _ model.AppGraph) {
			r.Revision.RemoveEdges = []model.SuggestedEdge{edge("task", 12, 11)}
		}, "task 11 does not wait for task 12"},
		"frees the deploy task": {func(r *model.SuggestionsRequest, _ model.AppGraph) {
			r.Revision.RemoveEdges = []model.SuggestedEdge{edge("task", 11, 13)}
		}, "the deploy task 13 waits for all the other tasks"},
	} {
		t.Run(name, func(t *testing.T) {
			req, g := model.SuggestionsRequest{Revision: goodRevision()}, revisionGraph()
			c.change(&req, g)
			if err := CheckSuggestions(req, g, nil); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("error %v, want %q", err, c.want)
			}
		})
	}
}

func newTask(id, kind string, p *model.Placement) model.SuggestedTask {
	return model.SuggestedTask{ClientID: id, Title: id, Prompt: id, Kind: kind, Placement: p}
}

func TestOnlyAFollowUpPassMayProposeARevision(t *testing.T) {
	f, _ := followUpOf(followUpGraph(), model.OrchestrateJob{})
	req := model.SuggestionsRequest{Revision: goodRevision()}
	if err := checkRevisionPass(req, f); err != nil {
		t.Error(err)
	}
	if err := checkRevisionPass(req, nil); err == nil || !strings.Contains(err.Error(), "names no follow-up") {
		t.Errorf("no follow-up: %v", err)
	}
	req.Revision.InfoTaskID, req.Revision.ProjectID = 50, 1
	if err := checkRevisionPass(req, f); err == nil || !strings.Contains(err.Error(), "info_task_id is 50") {
		t.Errorf("another draft: %v", err)
	}
	req.Revision.InfoTaskID, req.Revision.ProjectID = 40, 2
	if err := checkRevisionPass(req, f); err == nil || !strings.Contains(err.Error(), "project_id is 2") {
		t.Errorf("another project: %v", err)
	}
}

func TestOrchestratorPromptStatesTheRevisionRules(t *testing.T) {
	for _, want := range []string{
		"Without such a line in the Job section, never return a revision.",
		"it stays a normal task",
		"or which tasks it affects, ask with ask_question (rule 8)",
		"Never ask whether to propose the changes",
		"of which every task it changes must be part",
		"at least one change, each with a one-line reason",
		"Leave out the one that stays the same.",
		"A plan task needs a plan_path, and an execute task the plan_path and plan_client_id of a plan task in the same revision.",
		"the edge must be in the graph",
		"edit, cancel or add edges into only draft or queued tasks of that project, and change each task once",
		"Never edit or cancel the follow-up, or name it in an edge.",
		"Never name a cancelled task in add_edges.",
		"never remove those edges, never add a second deploy task, and cancel it only when every other unfinished task is cancelled too and none is added",
		"Once the deploy task has started, the project can no longer change.",
		"leave out project, replace_task_id and move_tasks, leave the top-level new_tasks and edges empty",
		"the Trigger summary has the feedback and the previous proposal",
	} {
		if !strings.Contains(orchestratorSystemPrompt, want) {
			t.Errorf("system prompt is missing %q", want)
		}
	}
	doc, err := os.ReadFile("../../docs/orchestrator-prompt.md")
	if err != nil {
		t.Fatal(err)
	}
	_, section, _ := strings.Cut(orchestratorSystemPrompt, "## When a follow-up may change its project\n")
	section, _, _ = strings.Cut(section, "\n## ")
	if section == "" || !strings.Contains(string(doc), section) {
		t.Error("docs/orchestrator-prompt.md differs from the section on follow-ups")
	}
}

// passes runs orchestrator passes against a real server, with a clauto that returns the given payload.
type passes struct {
	t      *testing.T
	st     *store.Store
	client *Client
	runner *Runner
	dir    string
}

func newPasses(t *testing.T) *passes {
	st, ts := newTestAPI(t)
	st.NewTaskHold = 0 // a new task waits for its pass at once
	p := &passes{t: t, st: st, client: NewClient(ts.URL, ts.Client()), dir: t.TempDir()}
	fake := filepath.Join(p.dir, "clauto")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\ncat > '"+p.dir+"/stdin'\ncat '"+p.dir+"/reply'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	apps := t.TempDir()
	if err := os.Mkdir(filepath.Join(apps, "demo"), 0o755); err != nil {
		t.Fatal(err)
	}
	p.runner = &Runner{Client: p.client, Orchestrator: &Orchestrator{ClautoBin: fake}, AppsDir: apps, Machine: "pc", PollTimeoutS: 1}
	return p
}

// run lets the next queued pass answer payload and returns the prompt it got.
func (p *passes) run(payload map[string]any) string {
	p.t.Helper()
	job, err := p.st.NextOrchestrateJob()
	if err != nil || job == nil {
		p.t.Fatalf("no pass is queued: %v", err)
	}
	out := map[string]any{"summary": "ok", "new_tasks": []any{}, "edges": []any{}}
	for k, v := range payload {
		out[k] = v
	}
	if err := os.WriteFile(filepath.Join(p.dir, "reply"), must(json.Marshal(map[string]any{"structured_output": out})), 0o644); err != nil {
		p.t.Fatal(err)
	}
	if err := p.runner.Step(context.Background()); err != nil {
		p.t.Fatal(err)
	}
	p.runner.WaitOrchestrator()
	if done, err := p.st.GetOrchestrateJob(job.ID); err != nil || done.Status != model.OrchestrateDone {
		p.t.Fatalf("pass: %+v, %v", done, err)
	}
	return string(must(os.ReadFile(filepath.Join(p.dir, "stdin"))))
}

// add creates a task as a client does, with an edge from the task it follows up, if any.
func (p *passes) add(title, prompt string, followsUp int64) model.Task {
	p.t.Helper()
	ctx := context.Background()
	var out model.Task
	if err := p.client.doJSON(ctx, "POST", "/api/tasks", model.CreateTaskRequest{App: "demo", Title: title, Prompt: prompt}, &out); err != nil {
		p.t.Fatal(err)
	}
	if followsUp != 0 {
		req := model.AddDependencyRequest{DepKind: model.DepKindTask, DepID: followsUp, Source: model.DepSourceUser, Reason: "Follow-up"}
		if err := p.client.doJSON(ctx, "POST", fmt.Sprintf("/api/tasks/%d/dependencies", out.ID), req, nil); err != nil {
			p.t.Fatal(err)
		}
	}
	return p.task(out.ID)
}

func (p *passes) task(id int64) model.Task {
	p.t.Helper()
	got, err := p.st.GetTask(id)
	if err != nil {
		p.t.Fatal(err)
	}
	return got
}

func (p *passes) decide(reviewID int64, decision, note string) {
	p.t.Helper()
	d := model.ReviewDecision{Decision: decision, Note: note, Source: model.ReviewSourceIOS}
	if err := p.client.doJSON(context.Background(), "POST", fmt.Sprintf("/api/reviews/%d/decision", reviewID), d, nil); err != nil {
		p.t.Fatal(err)
	}
}

// project has a pass place a draft as a project of three tasks and its deploy task, all drafts.
func (p *passes) project() (check, build, polish, deploy model.Task) {
	p.t.Helper()
	draft := p.add("", "Make a TV remote", 0)
	placement := map[string]any{"mode": "independent", "new_project_title": "TV remote", "reason": "new"}
	newTask := func(id, title, prompt, kind string) map[string]any {
		return map[string]any{"client_id": id, "title": title, "prompt": prompt, "kind": kind, "placement": placement}
	}
	edge := func(from, to string) map[string]any {
		return map[string]any{"from_kind": "task", "from_client_id": from, "to_client_id": to, "reason": "order"}
	}
	p.run(map[string]any{
		"replace_task_id": draft.ID,
		"new_tasks": []any{
			newTask("check", "Check pyatv", "Does pyatv work on the Apple TV?", "task"),
			newTask("build", "Build the remote", "Build it if pyatv works.", "task"),
			newTask("polish", "Polish the remote", "Make it pretty.", "task"),
			newTask("ship", "Integrate, deploy and notify", "Ship it.", "deploy"),
		},
		"edges": []any{edge("check", "build"), edge("build", "polish"), edge("polish", "ship")},
	})
	return p.task(draft.ID + 1), p.task(draft.ID + 2), p.task(draft.ID + 3), p.task(draft.ID + 4)
}

// The user's example, from the follow-up to the approved revision, with a round of feedback.
func TestAFollowUpRevisesItsProject(t *testing.T) {
	p := newPasses(t)
	proof, err := p.st.CreateTask(model.CreateTaskRequest{App: "other", Title: "Probe the TV", Prompt: "Try pyatv."})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.st.Fire(proof.ID, lifecycle.Approve, store.FireOpts{Actor: lifecycle.ActorUser}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.st.ClaimTask(proof.ID, model.ClaimRequest{RunnerMachine: "pc", TmuxSession: "s"}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.st.CompleteTask(proof.ID, "pyatv 0.16 paired and sent keys to the living room TV."); err != nil {
		t.Fatal(err)
	}
	if _, err := p.st.MarkMerged(proof.ID, model.MergedRequest{OK: true}); err != nil {
		t.Fatal(err)
	}
	// Placing "other" is not what this is about.
	for {
		job, err := p.st.NextOrchestrateJob()
		if err != nil {
			t.Fatal(err)
		}
		if job == nil {
			break
		}
		if _, err := p.st.FinishOrchestrateJob(job.ID, ""); err != nil {
			t.Fatal(err)
		}
	}

	check, build, _, _ := p.project()
	if check.Status != model.TaskStatusDraft || build.ProjectID == nil {
		t.Fatalf("the project is not a draft: %+v", check)
	}
	info := p.add("", fmt.Sprintf("Task %d proved that pyatv works on my Apple TV.", proof.ID), build.ID)
	if info.ProjectID == nil || *info.ProjectID != *build.ProjectID || !info.OrchestratorNeeded {
		t.Fatalf("follow-up: %+v", info)
	}

	revision := map[string]any{
		"project_id": *build.ProjectID, "info_task_id": info.ID, "summary": "pyatv is known to work.",
		"edits":   []any{map[string]any{"task_id": build.ID, "prompt": "Build it with pyatv 0.16.", "reason": "The check is done."}},
		"cancels": []any{map[string]any{"task_id": check.ID, "reason": "Already proved."}},
	}
	prompt := p.run(map[string]any{"revision": revision})
	for _, want := range []string{
		fmt.Sprintf("Draft task %d follows up task %d of project %d, not started yet.", info.ID, build.ID, *build.ProjectID),
		"Does pyatv work on the Apple TV?", "Make it pretty.",
		"pyatv 0.16 paired and sent keys to the living room TV.",
	} {
		if !strings.Contains(prompt, want) {
			t.Errorf("the pass did not see %q", want)
		}
	}
	v1 := p.task(info.ID).RevisionReviewID
	if v1 == nil {
		t.Fatal("no review was published")
	}
	if got := p.task(check.ID); got.Status != model.TaskStatusDraft || p.task(build.ID).Prompt != build.Prompt {
		t.Fatal("the project changed before the approval")
	}

	p.decide(*v1, model.ReviewDecisionChangesRequested, "Name the living room TV")
	revision["edits"] = []any{map[string]any{"task_id": build.ID, "prompt": "Build it with pyatv 0.16 for the living room TV.", "reason": "The check is done."}}
	prompt = p.run(map[string]any{"revision": revision})
	for _, want := range []string{
		"Name the living room TV", `"prompt":"Build it with pyatv 0.16."`,
		fmt.Sprintf("with info_task_id %d and project_id %d", info.ID, *build.ProjectID),
		"pyatv 0.16 paired and sent keys to the living room TV.",
	} {
		if !strings.Contains(prompt, want) {
			t.Errorf("the feedback pass did not see %q", want)
		}
	}
	v2 := p.task(info.ID).RevisionReviewID
	if v2 == nil || *v2 == *v1 {
		t.Fatalf("no second version: %v", v2)
	}

	p.decide(*v2, model.ReviewDecisionApproved, "")
	if got := p.task(check.ID); got.Status != model.TaskStatusCancelled {
		t.Errorf("check is %s", got.Status)
	}
	if got := p.task(build.ID); got.Prompt != "Build it with pyatv 0.16 for the living room TV." || got.Status != model.TaskStatusDraft {
		t.Errorf("build: %+v", got)
	}
	if got := p.task(info.ID); got.Status != model.TaskStatusCancelled {
		t.Errorf("the follow-up is %s", got.Status)
	}
	if job, err := p.st.NextOrchestrateJob(); err != nil || job != nil {
		t.Errorf("another pass is queued: %+v, %v", job, err)
	}
}

// The draft without a project goes first, then one follow-up per pass: the others are not forgotten. A
// follow-up that is work of its own stays where it is.
func TestEveryFollowUpGetsItsOwnPass(t *testing.T) {
	p := newPasses(t)
	_, build, polish, _ := p.project()
	first := p.add("Dark mode", "Also give it a dark mode.", build.ID)
	second := p.add("News", "The remote needs no polish.", polish.ID)
	loose := p.add("Loose", "Something else.", 0)

	if prompt := p.run(nil); !strings.Contains(prompt, fmt.Sprintf("place draft task %d, the first", loose.ID)) {
		t.Error("the first pass was not about the draft without a project")
	}
	if !p.task(first.ID).OrchestratorNeeded || !p.task(second.ID).OrchestratorNeeded || p.task(loose.ID).OrchestratorNeeded {
		t.Fatal("the first pass did not settle its own draft only")
	}

	if prompt := p.run(nil); !strings.Contains(prompt, fmt.Sprintf("Draft task %d follows up", first.ID)) {
		t.Error("the second pass did not decide on the first follow-up")
	}
	if got := p.task(first.ID); got.OrchestratorNeeded || got.Status != model.TaskStatusDraft || got.RevisionReviewID != nil || !got.NeedsApproval {
		t.Errorf("first: %+v", got)
	}
	if !p.task(second.ID).OrchestratorNeeded {
		t.Fatal("a draft the pass did not look at was settled")
	}

	prompt := p.run(map[string]any{"revision": map[string]any{
		"project_id": *polish.ProjectID, "info_task_id": second.ID, "summary": "No polish.",
		"cancels": []any{map[string]any{"task_id": polish.ID, "reason": "Not needed."}},
	}})
	if !strings.Contains(prompt, fmt.Sprintf("Draft task %d follows up", second.ID)) || p.task(second.ID).RevisionReviewID == nil {
		t.Error("the third pass did not decide on the second follow-up")
	}

	if job, err := p.st.NextOrchestrateJob(); err != nil || job != nil {
		t.Errorf("passes do not end: %+v, %v", job, err)
	}
}

func TestDraftsToPlace(t *testing.T) {
	g := revisionGraph()
	draft := func(id, order int64, needed bool, change func(*model.Task)) {
		task := &model.Task{ID: id, App: "claudio", Status: model.TaskStatusDraft, OrchestratorNeeded: needed, PlacementOrder: order}
		if change != nil {
			change(task)
		}
		g.Nodes = append(g.Nodes, model.GraphNode{Kind: "task", ID: id, Task: task})
	}
	graphTask(g, 50).PlacementOrder = 60
	draft(60, 70, true, nil)
	draft(70, 50, true, nil)
	draft(71, 1, true, func(t *model.Task) { t.Status = model.TaskStatusOnHold })
	draft(72, 2, true, func(t *model.Task) { t.RevisionReviewID = ptr(3) })
	draft(73, 0, false, nil) // an earlier pass gave up on it
	check := func(job model.OrchestrateJob, want ...int64) {
		t.Helper()
		var got []int64
		for _, d := range draftsToPlace(g, job) {
			got = append(got, d.ID)
		}
		if !slices.Equal(got, want) {
			t.Errorf("got %v, want %v", got, want)
		}
	}
	check(model.OrchestrateJob{}, 70, 50, 60)
	// The user reordered after the job was handed out: the pass keeps its draft.
	check(model.OrchestrateJob{PlaceTaskID: 60}, 60, 70, 50)
	check(model.OrchestrateJob{PlaceTaskID: 71}, 70, 50, 60) // held since

	job := model.OrchestrateJob{App: "claudio", Summary: model.PlaceTasksSummary, PlaceTaskID: 60}
	got, err := buildOrchestratorPrompt(g, job, "", "2026-12-27", nil, nil)
	if want := "No spec is attached: place draft task 60, the first in the user's order. The other drafts without a project wait for a later pass, in this order: 70, 50. Title untitled drafts."; err != nil || !strings.Contains(got, want) {
		t.Errorf("prompt lacks %q (%v)", want, err)
	}
	if !strings.Contains(got, `"placement_order": 70`) {
		t.Error("the graph lacks the order")
	}
	job = model.OrchestrateJob{App: "claudio", DocumentPath: "docs/superpowers/specs/x.md"}
	if got, err = buildOrchestratorPrompt(g, job, "text", "2026-12-27", nil, nil); err != nil || !strings.Contains(got, "without asking for confirmation. Then place draft task 70, the first in the user's order.") {
		t.Errorf("a spec's prompt does not name the draft (%v)", err)
	}

	// A server from before the order: the oldest first.
	for _, n := range g.Nodes {
		if n.Task != nil {
			n.Task.PlacementOrder = 0
		}
	}
	check(model.OrchestrateJob{}, 50, 60, 70)
	for _, id := range []int64{50, 60, 70} {
		graphTask(g, id).OrchestratorNeeded = false
	}
	check(model.OrchestrateJob{}, 50, 60, 70, 73)
}
