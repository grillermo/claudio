package api

import (
	"encoding/json"
	"net/http"
	"testing"

	"claudio/internal/model"
)

func TestProjectFeedbackRoute(t *testing.T) {
	srv, st, h := newCappedServer(t, 4)
	proj, err := st.CreateProject(model.CreateProjectRequest{App: "alpha", Title: "Voice input"})
	if err != nil {
		t.Fatal(err)
	}
	other, err := st.CreateProject(model.CreateProjectRequest{App: "alpha", Title: "Other"})
	if err != nil {
		t.Fatal(err)
	}

	events, stop := h.Subscribe()
	defer stop()

	// Bad id -> 400
	if resp := post(t, srv.URL+"/api/projects/notanid/feedback", model.ProjectFeedbackRequest{Text: "hi"}); resp.StatusCode != 400 {
		resp.Body.Close()
		t.Fatalf("bad id: %d", resp.StatusCode)
	} else {
		resp.Body.Close()
	}
	// Missing project -> 404
	if resp := post(t, srv.URL+"/api/projects/9999/feedback", model.ProjectFeedbackRequest{Text: "hi"}); resp.StatusCode != 404 {
		resp.Body.Close()
		t.Fatalf("missing project: %d", resp.StatusCode)
	} else {
		resp.Body.Close()
	}
	// Blank text -> 422
	if resp := post(t, srv.URL+"/api/projects/"+itoa(proj.ID)+"/feedback", model.ProjectFeedbackRequest{Text: "   "}); resp.StatusCode != 422 {
		resp.Body.Close()
		t.Fatalf("blank text: %d", resp.StatusCode)
	} else {
		resp.Body.Close()
	}

	send := func(projectID int64, req model.ProjectFeedbackRequest) (int, []byte) {
		resp := post(t, srv.URL+"/api/projects/"+itoa(projectID)+"/feedback", req)
		defer resp.Body.Close()
		var raw json.RawMessage
		_ = json.NewDecoder(resp.Body).Decode(&raw)
		return resp.StatusCode, raw
	}

	var first, second model.OrchestrateJob
	code, raw := send(proj.ID, model.ProjectFeedbackRequest{Text: "Make it smaller", ClientKey: "pf-1"})
	if json.Unmarshal(raw, &first); code != 200 || first.ID == 0 || first.ProjectID != proj.ID || first.App != "alpha" || first.Summary != "Make it smaller" {
		t.Fatalf("first: %d %s", code, raw)
	}

	// Retry with same key and text returns the same job and emits no second event.
	code, raw = send(proj.ID, model.ProjectFeedbackRequest{Text: "Make it smaller", ClientKey: "pf-1"})
	if json.Unmarshal(raw, &second); code != 200 || second.ID != first.ID {
		t.Fatalf("retry: %d %s", code, raw)
	}

	// Reusing the key with different text or different project -> 409 key_reused.
	for name, tc := range map[string]struct {
		id   int64
		text string
	}{
		"different text":    {proj.ID, "Different request"},
		"different project": {other.ID, "Make it smaller"},
	} {
		code, raw = send(tc.id, model.ProjectFeedbackRequest{Text: tc.text, ClientKey: "pf-1"})
		var conflict struct {
			Error          string               `json:"error"`
			Code           string               `json:"code"`
			OrchestrateJob model.OrchestrateJob `json:"orchestrate_job"`
		}
		_ = json.Unmarshal(raw, &conflict)
		if code != http.StatusConflict || conflict.Code != model.ConflictKeyReused || conflict.OrchestrateJob.ID != first.ID {
			t.Fatalf("%s: %d %s", name, code, raw)
		}
	}

	e := <-events
	if e.Type != "orchestrate.queued" || e.OrchestrateJob == nil || e.OrchestrateJob.ID != first.ID {
		t.Fatalf("event: %+v", e)
	}
	select {
	case extra := <-events:
		t.Fatalf("repeat was announced: %+v", extra)
	default:
	}
}

func TestProjectFeedbackOlderRunnerSkipped(t *testing.T) {
	srv, st, _ := newCappedServer(t, 4)
	proj, err := st.CreateProject(model.CreateProjectRequest{App: "alpha", Title: "Search"})
	if err != nil {
		t.Fatal(err)
	}
	job, _, err := st.QueueProjectFeedback(proj.ID, model.ProjectFeedbackRequest{Text: "Adjust tasks"})
	if err != nil {
		t.Fatal(err)
	}

	var old model.RunnerWork
	getJSON(t, srv.URL+"/api/runner/next?runner=old&documents=1&timeout=1", &old)
	if old.Kind != "none" {
		t.Fatalf("older runner got work: %+v", old)
	}

	var cur model.RunnerWork
	getJSON(t, srv.URL+"/api/runner/next?runner=new&documents=1&project_feedback=1&timeout=1", &cur)
	if cur.Kind != "orchestrate" || cur.OrchestrateJob == nil || cur.OrchestrateJob.ID != job.ID || cur.OrchestrateJob.ProjectID != proj.ID {
		t.Fatalf("new runner got: %+v", cur)
	}
}

func TestProjectFeedbackRevisionSendFeedbackOverAPI(t *testing.T) {
	e := newReviewEnv(t)
	proj, err := e.st.CreateProject(model.CreateProjectRequest{App: "claudio", Title: "TV remote"})
	if err != nil {
		t.Fatal(err)
	}
	task, err := e.st.CreateTask(model.CreateTaskRequest{App: "claudio", ProjectID: &proj.ID, Title: "T", Prompt: "old"})
	if err != nil {
		t.Fatal(err)
	}
	if pj, _ := e.st.ClaimOrchestrateJob("pc", 60*1e9); pj != nil {
		_, _ = e.st.FinishOrchestrateJob(pj.ID, "")
	}
	var fbJob model.OrchestrateJob
	if c := e.call(t, "POST", "/api/projects/"+itoa(proj.ID)+"/feedback", model.ProjectFeedbackRequest{Text: "Rewrite T"}, &fbJob); c != 200 {
		t.Fatalf("feedback: %d", c)
	}
	claimed, err := e.st.ClaimOrchestrateJob("pc", 60*1e9)
	if err != nil || claimed == nil || claimed.ID != fbJob.ID {
		t.Fatalf("claim: %+v err=%v", claimed, err)
	}
	var res model.SuggestionsResult
	c := e.call(t, "POST", "/api/apps/claudio/suggestions", map[string]any{
		"job_id": claimed.ID,
		"revision": map[string]any{
			"project_id": proj.ID,
			"summary":    "Rewrite T.",
			"edits":      []any{map[string]any{"task_id": task.ID, "prompt": "new", "reason": "feedback"}},
		},
	}, &res)
	if c != 200 || res.Review == nil || res.Review.TaskID != nil {
		t.Fatalf("suggestions: %d %+v", c, res)
	}
	e.wantPush(t)

	var decided model.Review
	if c := e.call(t, "POST", decisionPath(*res.Review), map[string]string{
		"decision": "changes_requested",
		"note":     "Make it shorter",
		"source":   "ios",
	}, &decided); c != 200 || decided.Status != model.ReviewStatusRevising {
		t.Fatalf("decide: %d %+v", c, decided)
	}
	jobs, _ := e.st.ListOrchestrateJobs()
	last := jobs[len(jobs)-1]
	if last.ProjectID != proj.ID || last.InfoTaskID != 0 || last.RevisionReviewID != res.Review.ID {
		t.Fatalf("queued feedback job: %+v", last)
	}
}
