package api

import (
	"slices"
	"testing"

	"claudio/internal/model"
)

func TestRevisionCancellingARunTaskRunsTheLoopHook(t *testing.T) {
	e := newLoopEnv(t)
	e.eventLoop(t)
	first := e.event(t, "1")
	second := e.event(t, "2") // waits for the first
	run, err := e.s.Store.GetTask(*first.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	job, _, err := e.s.Store.QueueProjectFeedback(*run.ProjectID, model.ProjectFeedbackRequest{Text: "drop it"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.Exec(`UPDATE orchestrate_jobs SET status='running', claimed_by='pc', claimed_at=?, lease_until=? WHERE id=?`,
		e.now.UnixMilli(), e.now.UnixMilli()+3_600_000, job.ID); err != nil {
		t.Fatal(err)
	}
	res, err := e.s.Store.ApplySuggestions(run.App, model.SuggestionsRequest{JobID: job.ID, Revision: &model.ProjectRevision{
		ProjectID: *run.ProjectID, Summary: "s", Cancels: []model.RevisionCancel{{TaskID: run.ID, Reason: "r"}}}})
	if err != nil || res.Review == nil {
		t.Fatalf("propose: %+v, %v", res, err)
	}
	e.drain()
	e.call(t, "POST", decisionPath(*res.Review), map[string]string{"decision": "approved", "source": "ios"}, 200)
	evs := e.drain()
	if !slices.ContainsFunc(evs, func(ev model.Event) bool { return ev.Type == "loop.updated" }) {
		t.Fatalf("no loop.updated: %+v", evs)
	}
	detail, err := e.s.Store.GetLoopDetail("sentry", 10)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(detail.Runs, func(r model.LoopRun) bool { return r.ID == second.RunID && r.Status == model.LoopRunStarted }) {
		t.Fatalf("the waiting run did not start: %+v", detail.Runs)
	}
}
