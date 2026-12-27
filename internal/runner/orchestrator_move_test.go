package runner

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"claudio/internal/apppicker"
	"claudio/internal/model"
)

// misfiledGraph is an app with the unplaced drafts 40 and 41, and 42, whose app is settled.
func misfiledGraph() model.AppGraph {
	g := checkGraph()
	for _, t := range []model.Task{
		{ID: 40, Revision: 3},
		{ID: 41, Revision: 1},
		{ID: 42, Revision: 1, AppConfirmed: true},
	} {
		t.App, t.Status, t.OrchestratorNeeded = "claudio", model.TaskStatusDraft, true
		g.Nodes = append(g.Nodes, model.GraphNode{Kind: "task", ID: t.ID, Task: &t})
	}
	return g
}

var someApps = []string{"claudio", "media-server", "mema"}

func move(id int64, app string) model.SuggestedMove {
	return model.SuggestedMove{TaskID: id, App: app, Reason: "it is about that app's code"}
}

func TestParseOrchestratorOutputReadsMoves(t *testing.T) {
	req, err := ParseOrchestratorOutput(`{"structured_output":{"summary":"moved","new_tasks":[],"edges":[],
		"move_tasks":[{"task_id":40,"app":"mema","reason":"transcription"}],"keep_app_task_ids":[41]}}`, 7)
	if err != nil {
		t.Fatal(err)
	}
	if want := []model.SuggestedMove{{TaskID: 40, App: "mema", Reason: "transcription"}}; !reflect.DeepEqual(req.MoveTasks, want) {
		t.Fatalf("moves: %+v", req.MoveTasks)
	}
	if !reflect.DeepEqual(req.KeepAppTaskIDs, []int64{41}) {
		t.Fatalf("kept: %+v", req.KeepAppTaskIDs)
	}
}

func TestCheckSuggestionsAcceptsMoves(t *testing.T) {
	g := misfiledGraph()
	req := model.SuggestionsRequest{MoveTasks: []model.SuggestedMove{move(40, "mema")}, KeepAppTaskIDs: []int64{41}, ReplaceTaskID: ptr(41)}
	if err := CheckSuggestions(req, g, someApps); err != nil {
		t.Fatal(err)
	}
	// The server leaves a held draft alone; the pass must not fail for it.
	for _, n := range g.Nodes {
		if n.Task != nil && n.Task.ID == 40 {
			n.Task.Status, n.Task.PrevStatus = model.TaskStatusOnHold, model.TaskStatusDraft
		}
	}
	if err := CheckSuggestions(req, g, someApps); err != nil {
		t.Fatalf("held: %v", err)
	}
}

func TestCheckSuggestionsRejectsBadMoves(t *testing.T) {
	moves := func(m ...model.SuggestedMove) model.SuggestionsRequest {
		return model.SuggestionsRequest{MoveTasks: m}
	}
	with := func(edit func(*model.SuggestionsRequest)) model.SuggestionsRequest {
		req := moves(move(40, "mema"))
		edit(&req)
		return req
	}
	for name, tc := range map[string]struct {
		req  model.SuggestionsRequest
		want string
	}{
		"unknown app":   {moves(move(40, "nope")), `"nope" is not one of the apps`},
		"no app":        {moves(move(40, " ")), "is not one of the apps"},
		"same app":      {moves(move(40, "claudio")), "already in claudio"},
		"New App":       {moves(move(40, "New App")), "New App is not an app"},
		"new-app":       {moves(move(40, "new-app")), "New App is not an app"},
		"not in graph":  {moves(move(99, "mema")), "not a task in this app's graph"},
		"placed draft":  {moves(move(12, "mema")), "not an unplaced draft"},
		"running":       {moves(move(10, "mema")), "not an unplaced draft"},
		"done":          {moves(move(20, "mema")), "not an unplaced draft"},
		"settled app":   {moves(move(42, "mema")), "app is settled"},
		"twice":         {moves(move(40, "mema"), move(40, "media-server")), "twice"},
		"no reason":     {moves(model.SuggestedMove{TaskID: 40, App: "mema"}), "no reason"},
		"also kept":     {with(func(r *model.SuggestionsRequest) { r.KeepAppTaskIDs = []int64{40} }), "both moved and kept"},
		"also replaced": {with(func(r *model.SuggestionsRequest) { r.ReplaceTaskID = ptr(40) }), "both moved and replaced"},
		"wired from it": {with(func(r *model.SuggestionsRequest) {
			r.Edges = []model.SuggestedEdge{{FromKind: "task", FromID: 40, ToID: 12, Reason: "r"}}
		}), "names task 40, which move_tasks moves"},
		"wired into it": {with(func(r *model.SuggestionsRequest) {
			r.Edges = []model.SuggestedEdge{{FromKind: "task", FromID: 12, ToID: 40, Reason: "r"}}
		}), "names task 40, which move_tasks moves"},
		"keeps a unknown": {model.SuggestionsRequest{KeepAppTaskIDs: []int64{99}}, "keep_app_task_ids 99 is not a task"},
	} {
		t.Run(name, func(t *testing.T) {
			err := CheckSuggestions(tc.req, misfiledGraph(), someApps)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want %q", err, tc.want)
			}
		})
	}
	// A question with the same id as a moved draft is not that draft.
	q := with(func(r *model.SuggestionsRequest) {
		r.MoveTasks[0].TaskID = 30
		r.Edges = []model.SuggestedEdge{{FromKind: "question", FromID: 30, ToID: 12, Reason: "r"}}
	})
	if err := CheckSuggestions(q, misfiledGraph(), someApps); err == nil || strings.Contains(err.Error(), "which move_tasks moves") {
		t.Fatalf("question edge: %v", err)
	}
}

func TestPromptNamesTheAppsADraftCanMoveTo(t *testing.T) {
	job := model.OrchestrateJob{ID: 1, App: "claudio"}
	prompt, err := buildOrchestratorPrompt(misfiledGraph(), job, "", "2026-12-24", someApps, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(prompt, "\nOther apps: media-server, mema\n") {
		t.Fatal("the Job section does not list the other apps")
	}
	if !strings.Contains(prompt, `"app_confirmed": true`) {
		t.Fatal("the graph does not show which drafts have a settled app")
	}
	prompt, _ = buildOrchestratorPrompt(misfiledGraph(), job, "", "2026-12-24", nil, nil)
	if !strings.Contains(prompt, "\nOther apps: none listed, so move no draft in this pass\n") {
		t.Fatal("without a list the prompt must rule moves out")
	}
}

func TestOrchestratorPromptStatesTheMoveRules(t *testing.T) {
	for _, want := range []string{
		"## When a draft belongs to another app",
		"clearly about another app's code",
		"When it plainly fits this app, do not ask",
		"Always call ask_question before you return a move, even when you are sure",
		"keep it in this app as the other",
		"app_confirmed: true",
		"keep_app_task_ids",
		"never one that is on_hold, placed, started or finished",
	} {
		if !strings.Contains(orchestratorSystemPrompt, want) {
			t.Errorf("the prompt lacks %q", want)
		}
	}
	if !strings.Contains(orchestratorAgentFile, "Always ask before you move a draft to another app") {
		t.Error("the agy agent does not say to ask before a move")
	}
	for _, want := range []string{`"move_tasks"`, `"keep_app_task_ids"`} {
		if !strings.Contains(orchestratorJSONSchema, want) {
			t.Errorf("the schema lacks %s", want)
		}
	}
}

// The runner lists the apps, and the move it posts carries the revision the pass read.
func TestAPassMovesADraftToAnotherApp(t *testing.T) {
	st, ts := newTestAPI(t)
	apps := t.TempDir()
	for _, app := range []string{"claudio", "mema"} {
		if err := os.Mkdir(filepath.Join(apps, app), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	st.AppFolders = (&apppicker.Picker{Root: apps}).Folders
	draft, err := st.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "transcribe faster"})
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	fake, stdin := filepath.Join(bin, "clauto"), filepath.Join(bin, "stdin")
	script := "#!/bin/sh\ncat > '" + stdin + "'\n" +
		`echo '{"structured_output":{"summary":"moved","new_tasks":[],"edges":[],"move_tasks":[{"task_id":1,"app":"mema","reason":"r"}]}}'` + "\n"
	if err := os.WriteFile(fake, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	r := &Runner{Client: NewClient(ts.URL, ts.Client()), Orchestrator: &Orchestrator{ClautoBin: fake}, AppsDir: apps, Machine: "pc", PollTimeoutS: 1}
	if err := r.Step(context.Background()); err != nil {
		t.Fatal(err)
	}
	r.WaitOrchestrator()
	if got, _ := st.GetTask(draft.ID); draft.ID != 1 || got.App != "mema" || !got.Unplaced() {
		t.Fatalf("draft: %+v", got)
	}
	if prompt, _ := os.ReadFile(stdin); !strings.Contains(string(prompt), "\nOther apps: mema\n") {
		t.Fatal("the pass was not told the other apps")
	}
}

func TestRunStampsMovesWithTheRevisionTheyWereReadAt(t *testing.T) {
	fake := filepath.Join(t.TempDir(), "clauto")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\n"+`echo '{"structured_output":{"summary":"m","new_tasks":[],"edges":[],"move_tasks":[{"task_id":40,"app":"mema","reason":"r"}]}}'`+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	o := &Orchestrator{ClautoBin: fake, Apps: func() ([]string, error) { return someApps, nil }}
	job := model.OrchestrateJob{ID: 1, App: "claudio"}
	req, err := o.Run(context.Background(), t.TempDir(), misfiledGraph(), job)
	if err != nil || len(req.MoveTasks) != 1 || req.MoveTasks[0].Revision != 3 {
		t.Fatalf("%+v, %v", req, err)
	}
	// Without the list no app can be checked.
	o.Apps = func() ([]string, error) { return nil, errors.New("no such folder") }
	if _, err := o.Run(context.Background(), t.TempDir(), misfiledGraph(), job); err == nil {
		t.Fatal("a move to an app that cannot be checked was accepted")
	}
}
