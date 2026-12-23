package api

import (
	"bytes"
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

func doReq(t *testing.T, method, url string, body any) *http.Response {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatal(err)
		}
	}
	req, err := http.NewRequest(method, url, &buf)
	if err != nil {
		t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func TestTaskGraphAndCycleRejection(t *testing.T) {
	srv := newServer(t)
	r1 := post(t, srv.URL+"/api/tasks", model.CreateTaskRequest{App: "claudio", Title: "T1", Prompt: "one"})
	if r1.StatusCode != 200 {
		t.Fatalf("create T1: %d", r1.StatusCode)
	}
	var t1 model.Task
	json.NewDecoder(r1.Body).Decode(&t1)
	r1.Body.Close()

	r2 := post(t, srv.URL+"/api/tasks", model.CreateTaskRequest{App: "claudio", Title: "T2", Prompt: "two"})
	if r2.StatusCode != 200 {
		t.Fatalf("create T2: %d", r2.StatusCode)
	}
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

	gResp, err := http.Get(srv.URL + "/api/apps/claudio/graph")
	if err != nil {
		t.Fatal(err)
	}
	defer gResp.Body.Close()
	if gResp.StatusCode != 200 {
		t.Fatalf("graph: %d", gResp.StatusCode)
	}
	var g model.AppGraph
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
	resp := post(t, srv.URL+"/api/tasks", model.CreateTaskRequest{App: "claudio", Title: "T1", Prompt: "go"})
	resp.Body.Close()
	var e model.Event
	if err := wsjson.Read(ctx, c, &e); err != nil {
		t.Fatal(err)
	}
	if e.Type != "task.created" || e.Task == nil || e.Task.Title != "T1" {
		t.Fatalf("got %+v", e)
	}
}

func TestListApps(t *testing.T) {
	srv := newServer(t)
	post(t, srv.URL+"/api/tasks", model.CreateTaskRequest{App: "alpha", Title: "A1", Prompt: "do a"}).Body.Close()
	askOne(t, srv) // adds open question in app "claudio"

	resp, err := http.Get(srv.URL + "/api/apps")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("want 200, got %d", resp.StatusCode)
	}
	var ps []model.AppSummary
	if err := json.NewDecoder(resp.Body).Decode(&ps); err != nil {
		t.Fatal(err)
	}
	byApp := map[string]model.AppSummary{}
	for _, p := range ps {
		byApp[p.App] = p
	}
	if byApp["alpha"].Draft != 1 {
		t.Fatalf("alpha summary: %+v", byApp["alpha"])
	}
	if byApp["claudio"].OpenQuestions != 1 {
		t.Fatalf("claudio summary: %+v", byApp["claudio"])
	}
}

func TestCreateAndUpdateTaskAndDeleteDependency(t *testing.T) {
	srv := newServer(t)

	// Invalid task creation -> 422
	bad := post(t, srv.URL+"/api/tasks", model.CreateTaskRequest{App: "", Prompt: ""})
	bad.Body.Close()
	if bad.StatusCode != 422 {
		t.Fatalf("want 422 on invalid task, got %d", bad.StatusCode)
	}

	r1 := post(t, srv.URL+"/api/tasks", model.CreateTaskRequest{App: "claudio", Title: "T1", Prompt: "one"})
	var t1 model.Task
	json.NewDecoder(r1.Body).Decode(&t1)
	r1.Body.Close()

	r2 := post(t, srv.URL+"/api/tasks", model.CreateTaskRequest{App: "claudio", Title: "T2", Prompt: "two"})
	var t2 model.Task
	json.NewDecoder(r2.Body).Decode(&t2)
	r2.Body.Close()

	// PATCH task -> 200
	newTitle := "T1 Updated"
	queued := model.TaskStatusQueued
	upd := doReq(t, http.MethodPatch, fmt.Sprintf("%s/api/tasks/%d", srv.URL, t1.ID),
		model.UpdateTaskRequest{Title: &newTitle, Status: &queued})
	var updated model.Task
	json.NewDecoder(upd.Body).Decode(&updated)
	upd.Body.Close()
	if upd.StatusCode != 200 || updated.Title != "T1 Updated" || updated.Status != model.TaskStatusQueued {
		t.Fatalf("patch: status=%d task=%+v", upd.StatusCode, updated)
	}

	// PATCH invalid status -> 422
	bogus := "bogus"
	badUpd := doReq(t, http.MethodPatch, fmt.Sprintf("%s/api/tasks/%d", srv.URL, t1.ID),
		model.UpdateTaskRequest{Status: &bogus})
	badUpd.Body.Close()
	if badUpd.StatusCode != 422 {
		t.Fatalf("want 422 on invalid status, got %d", badUpd.StatusCode)
	}

	// PATCH not found -> 404
	nf := doReq(t, http.MethodPatch, fmt.Sprintf("%s/api/tasks/%d", srv.URL, 99999),
		model.UpdateTaskRequest{Title: &newTitle})
	nf.Body.Close()
	if nf.StatusCode != 404 {
		t.Fatalf("want 404 on missing task, got %d", nf.StatusCode)
	}

	// Add and delete dependency
	depResp := post(t, fmt.Sprintf("%s/api/tasks/%d/dependencies", srv.URL, t2.ID),
		model.AddDependencyRequest{DepKind: "task", DepID: t1.ID, Reason: "order"})
	var dep model.Dependency
	json.NewDecoder(depResp.Body).Decode(&dep)
	depResp.Body.Close()
	if depResp.StatusCode != 200 || dep.ID == 0 {
		t.Fatalf("add dep: status=%d dep=%+v", depResp.StatusCode, dep)
	}

	delResp := doReq(t, http.MethodDelete, fmt.Sprintf("%s/api/dependencies/%d", srv.URL, dep.ID), nil)
	delResp.Body.Close()
	if delResp.StatusCode != 204 {
		t.Fatalf("want 204 on delete dep, got %d", delResp.StatusCode)
	}

	// Second delete -> 404
	delAgain := doReq(t, http.MethodDelete, fmt.Sprintf("%s/api/dependencies/%d", srv.URL, dep.ID), nil)
	delAgain.Body.Close()
	if delAgain.StatusCode != 404 {
		t.Fatalf("want 404 on missing dep, got %d", delAgain.StatusCode)
	}

	// Delete task -> 204, second delete -> 404
	delTask := doReq(t, http.MethodDelete, fmt.Sprintf("%s/api/tasks/%d", srv.URL, t2.ID), nil)
	delTask.Body.Close()
	if delTask.StatusCode != 204 {
		t.Fatalf("want 204 on delete task, got %d", delTask.StatusCode)
	}
	delTaskAgain := doReq(t, http.MethodDelete, fmt.Sprintf("%s/api/tasks/%d", srv.URL, t2.ID), nil)
	delTaskAgain.Body.Close()
	if delTaskAgain.StatusCode != 404 {
		t.Fatalf("want 404 on missing task delete, got %d", delTaskAgain.StatusCode)
	}
}

func TestOrchestrateAndSuggestions(t *testing.T) {
	srv := newServer(t)

	// Orchestrate with empty body
	emptyOrch := doReq(t, http.MethodPost, srv.URL+"/api/apps/claudio/orchestrate", nil)
	var job1 model.OrchestrateJob
	json.NewDecoder(emptyOrch.Body).Decode(&job1)
	emptyOrch.Body.Close()
	if emptyOrch.StatusCode != 200 || job1.ID == 0 || job1.App != "claudio" {
		t.Fatalf("orchestrate empty: status=%d job=%+v", emptyOrch.StatusCode, job1)
	}

	// Orchestrate with body
	orch := post(t, srv.URL+"/api/apps/claudio/orchestrate",
		model.OrchestrateRequest{DocumentPath: "docs/plan.md", Summary: "split plan"})
	var job2 model.OrchestrateJob
	json.NewDecoder(orch.Body).Decode(&job2)
	orch.Body.Close()
	if orch.StatusCode != 200 || job2.DocumentPath != "docs/plan.md" {
		t.Fatalf("orchestrate body: status=%d job=%+v", orch.StatusCode, job2)
	}

	// Apply suggestions
	claimJob(t, srv, job1.ID) // the runner takes jobs in order: finish the first
	post(t, srv.URL+"/api/apps/claudio/suggestions", model.SuggestionsRequest{JobID: job1.ID}).Body.Close()
	claimJob(t, srv, job2.ID)
	sugResp := post(t, srv.URL+"/api/apps/claudio/suggestions", model.SuggestionsRequest{
		JobID: job2.ID,
		NewTasks: []model.SuggestedTask{
			{ClientID: "a", Title: "Step A", Prompt: "do A"},
			{ClientID: "b", Title: "Step B", Prompt: "do B"},
		},
		Edges: []model.SuggestedEdge{
			{FromKind: "task", FromClientID: "a", ToClientID: "b", Reason: "B needs A"},
		},
	})
	defer sugResp.Body.Close()
	if sugResp.StatusCode != 200 {
		t.Fatalf("suggestions: %d", sugResp.StatusCode)
	}
	var sugOut struct {
		Tasks        []model.Task       `json:"tasks"`
		Dependencies []model.Dependency `json:"dependencies"`
	}
	if err := json.NewDecoder(sugResp.Body).Decode(&sugOut); err != nil {
		t.Fatal(err)
	}
	if len(sugOut.Tasks) != 2 || len(sugOut.Dependencies) != 1 {
		t.Fatalf("suggestions output: %d tasks, %d deps", len(sugOut.Tasks), len(sugOut.Dependencies))
	}
}

func TestTaskLifecycleClaimCompleteMerged(t *testing.T) {
	srv := newServer(t)

	// Create and queue a task
	r1 := post(t, srv.URL+"/api/tasks", model.CreateTaskRequest{App: "claudio", Title: "Work", Prompt: "build it"})
	var task model.Task
	json.NewDecoder(r1.Body).Decode(&task)
	r1.Body.Close()

	queued := model.TaskStatusQueued
	doReq(t, http.MethodPatch, fmt.Sprintf("%s/api/tasks/%d", srv.URL, task.ID),
		model.UpdateTaskRequest{Status: &queued}).Body.Close()

	// Claim -> 200
	claimReq := model.ClaimRequest{
		RunnerMachine: "macmini",
		WorktreePath:  "/tmp/wt",
		Branch:        "task/1",
		TmuxSession:   "claudio-1",
	}
	c1 := post(t, fmt.Sprintf("%s/api/tasks/%d/claim", srv.URL, task.ID), claimReq)
	var claimed model.Task
	json.NewDecoder(c1.Body).Decode(&claimed)
	c1.Body.Close()
	if c1.StatusCode != 200 || claimed.Status != model.TaskStatusRunning || claimed.RunnerMachine != "macmini" {
		t.Fatalf("claim 1: status=%d task=%+v", c1.StatusCode, claimed)
	}

	// Second claim -> 409 Conflict
	c2 := post(t, fmt.Sprintf("%s/api/tasks/%d/claim", srv.URL, task.ID), claimReq)
	c2.Body.Close()
	if c2.StatusCode != 409 {
		t.Fatalf("want 409 on second claim, got %d", c2.StatusCode)
	}

	// Complete -> 200
	comp := post(t, fmt.Sprintf("%s/api/tasks/%d/complete", srv.URL, task.ID), model.CompleteRequest{Summary: "all green"})
	var completed model.Task
	json.NewDecoder(comp.Body).Decode(&completed)
	comp.Body.Close()
	if comp.StatusCode != 200 || completed.Status != model.TaskStatusCompleting || completed.Summary != "all green" {
		t.Fatalf("complete: status=%d task=%+v", comp.StatusCode, completed)
	}

	// Merged (ok=false -> needs_review)
	mFail := post(t, fmt.Sprintf("%s/api/tasks/%d/merged", srv.URL, task.ID), model.MergedRequest{OK: false, Error: "conflict"})
	var failed model.Task
	json.NewDecoder(mFail.Body).Decode(&failed)
	mFail.Body.Close()
	if mFail.StatusCode != 200 || failed.Status != model.TaskStatusNeedsReview || failed.Error != "conflict" {
		t.Fatalf("merged fail: status=%d task=%+v", mFail.StatusCode, failed)
	}

	// Retry the merge (needs_review -> completing); merged ok is only permitted from completing.
	retry := post(t, fmt.Sprintf("%s/api/tasks/%d/complete", srv.URL, task.ID), model.CompleteRequest{})
	var retried model.Task
	json.NewDecoder(retry.Body).Decode(&retried)
	retry.Body.Close()
	if retry.StatusCode != 200 || retried.Status != model.TaskStatusCompleting || retried.Summary != "all green" {
		t.Fatalf("retry merge: status=%d task=%+v", retry.StatusCode, retried)
	}

	// Merged (ok=true -> done)
	mOK := post(t, fmt.Sprintf("%s/api/tasks/%d/merged", srv.URL, task.ID), model.MergedRequest{OK: true})
	var done model.Task
	json.NewDecoder(mOK.Body).Decode(&done)
	mOK.Body.Close()
	if mOK.StatusCode != 200 || done.Status != model.TaskStatusDone || done.CompletedAt == nil {
		t.Fatalf("merged ok: status=%d task=%+v", mOK.StatusCode, done)
	}

	// 404s on missing task ID
	for _, ep := range []string{"claim", "complete", "merged"} {
		resp := post(t, fmt.Sprintf("%s/api/tasks/99999/%s", srv.URL, ep), map[string]any{})
		resp.Body.Close()
		if resp.StatusCode != 404 {
			t.Fatalf("want 404 on missing task %s, got %d", ep, resp.StatusCode)
		}
	}
}

func TestListTasksEndpoint(t *testing.T) {
	srv := newServer(t)
	r := post(t, srv.URL+"/api/tasks", model.CreateTaskRequest{App: "claudio", Title: "T1", Prompt: "go"})
	var task model.Task
	json.NewDecoder(r.Body).Decode(&task)
	r.Body.Close()
	req, _ := http.NewRequest("PATCH", fmt.Sprintf("%s/api/tasks/%d", srv.URL, task.ID), strings.NewReader(`{"status":"queued"}`))
	req.Header.Set("Content-Type", "application/json")
	respPatch, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	respPatch.Body.Close()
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

func TestRejectedSuggestionsAnswer422(t *testing.T) {
	srv := newServer(t)
	post(t, srv.URL+"/api/tasks", model.CreateTaskRequest{App: "claudio", Prompt: "go"}).Body.Close()
	job := claimedJob(t, srv.URL)
	resp := post(t, srv.URL+"/api/apps/claudio/suggestions", model.SuggestionsRequest{
		JobID:    job.ID,
		NewTasks: []model.SuggestedTask{{ClientID: "a", Title: "A", Prompt: "do a", Kind: "nonsense"}},
	})
	resp.Body.Close()
	if resp.StatusCode != 422 {
		t.Fatalf("want 422, got %d", resp.StatusCode)
	}
	jr, err := http.Get(srv.URL + "/api/orchestrate/jobs")
	if err != nil {
		t.Fatal(err)
	}
	defer jr.Body.Close()
	var queue model.OrchestrateQueue
	json.NewDecoder(jr.Body).Decode(&queue)
	jobs := queue.Jobs
	if len(jobs) != 1 || jobs[0].Status != model.OrchestrateFailed {
		t.Fatalf("want the job failed, got %+v", jobs)
	}
}

func TestSuggestionsForAnEndedJobAnswer409(t *testing.T) {
	srv := newServer(t)
	post(t, srv.URL+"/api/tasks", model.CreateTaskRequest{App: "claudio", Prompt: "go"}).Body.Close()
	job := claimedJob(t, srv.URL)
	for i, want := range []int{200, 409} {
		resp := post(t, srv.URL+"/api/apps/claudio/suggestions", model.SuggestionsRequest{JobID: job.ID})
		resp.Body.Close()
		if resp.StatusCode != want {
			t.Fatalf("post %d: want %d, got %d", i, want, resp.StatusCode)
		}
	}
}

// claimedJob makes the runner claim the orchestrate job the first task queued.
func claimedJob(t *testing.T, base string) model.OrchestrateJob {
	t.Helper()
	resp, err := http.Get(base + "/api/runner/next?timeout=1")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var work model.RunnerWork
	json.NewDecoder(resp.Body).Decode(&work)
	if work.Kind != "orchestrate" || work.OrchestrateJob == nil {
		t.Fatalf("want an orchestrate job, got %+v", work)
	}
	return *work.OrchestrateJob
}
