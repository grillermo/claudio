package api

import (
	"encoding/json"
	"fmt"
	"testing"

	"claudio/internal/model"
)

func legacy(t *testing.T, srvURL string, id int64, route string, body any) (int, model.Task) {
	t.Helper()
	resp := post(t, fmt.Sprintf("%s/api/tasks/%d/%s", srvURL, id, route), body)
	defer resp.Body.Close()
	var task model.Task
	_ = json.NewDecoder(resp.Body).Decode(&task)
	return resp.StatusCode, task
}

var legacyClaim = model.ClaimRequest{RunnerMachine: "pc", WorktreePath: "/w", Branch: "b", TmuxSession: "s"}

func TestLegacyClaimComplete(t *testing.T) {
	srv, st, _ := newCappedServer(t, 4)
	task := readyTask(t, st, "claudio")
	if code, got := legacy(t, srv.URL, task.ID, "claim", legacyClaim); code != 200 || got.Status != model.TaskStatusRunning {
		t.Fatalf("claim: %d %+v", code, got)
	}
	// A second claim is refused with the task itself as the body, as the runner expects.
	if code, got := legacy(t, srv.URL, task.ID, "claim", legacyClaim); code != 409 || got.ID != task.ID {
		t.Fatalf("second claim: %d %+v", code, got)
	}
	if code, got := legacy(t, srv.URL, task.ID, "complete", model.CompleteRequest{Summary: "s"}); code != 200 || got.Status != model.TaskStatusCompleting {
		t.Fatalf("complete: %d %+v", code, got)
	}
	// complete on a completing task used to answer a silent 200.
	if code, _ := legacy(t, srv.URL, task.ID, "complete", nil); code != 409 {
		t.Fatalf("second complete: %d, want 409", code)
	}
}

func TestLegacyMergedPicksTheTrigger(t *testing.T) {
	srv, st, _ := newCappedServer(t, 4)

	merged := readyTask(t, st, "claudio")
	legacy(t, srv.URL, merged.ID, "claim", legacyClaim)
	legacy(t, srv.URL, merged.ID, "complete", nil)
	if code, got := legacy(t, srv.URL, merged.ID, "merged", model.MergedRequest{OK: true}); code != 200 || got.Status != model.TaskStatusDone {
		t.Fatalf("merged ok: %d %+v", code, got)
	}

	failedMerge := readyTask(t, st, "claudio")
	legacy(t, srv.URL, failedMerge.ID, "claim", legacyClaim)
	legacy(t, srv.URL, failedMerge.ID, "complete", nil)
	code, got := legacy(t, srv.URL, failedMerge.ID, "merged", model.MergedRequest{Error: "conflict"})
	if code != 200 || got.Status != model.TaskStatusNeedsReview || got.Error != "conflict" {
		t.Fatalf("merge failed: %d %+v", code, got)
	}

	lost := readyTask(t, st, "claudio")
	legacy(t, srv.URL, lost.ID, "claim", legacyClaim)
	if code, got := legacy(t, srv.URL, lost.ID, "merged", model.MergedRequest{Error: "gone"}); code != 200 || got.Status != model.TaskStatusNeedsReview {
		t.Fatalf("session lost: %d %+v", code, got)
	}

	never := readyTask(t, st, "claudio")
	if code, got := legacy(t, srv.URL, never.ID, "merged", model.MergedRequest{Error: "no worktree"}); code != 200 || got.Status != model.TaskStatusNeedsReview {
		t.Fatalf("launch failed: %d %+v", code, got)
	}

	// ok=false on a done task has no trigger: refused.
	if code, _ := legacy(t, srv.URL, merged.ID, "merged", model.MergedRequest{Error: "x"}); code != 409 {
		t.Fatalf("merged on done: %d", code)
	}
}

func TestLegacyCompleteFromNeedsReviewRetriesTheMerge(t *testing.T) {
	srv, st, _ := newCappedServer(t, 4)
	task := readyTask(t, st, "claudio")
	legacy(t, srv.URL, task.ID, "claim", legacyClaim)
	legacy(t, srv.URL, task.ID, "merged", model.MergedRequest{Error: "gone"}) // running → needs_review
	if code, got := legacy(t, srv.URL, task.ID, "complete", nil); code != 200 || got.Status != model.TaskStatusCompleting {
		t.Fatalf("retry: %d %+v", code, got)
	}
}

func TestLegacyReleaseOfAFreeTaskIsANoOp(t *testing.T) {
	srv, st, h := newCappedServer(t, 4)
	task := readyTask(t, st, "claudio")
	events, stop := h.Subscribe()
	defer stop()
	code, got := legacy(t, srv.URL, task.ID, "release", nil)
	if code != 200 || got.Status != model.TaskStatusQueued {
		t.Fatalf("release: %d %+v", code, got)
	}
	select {
	case e := <-events:
		t.Fatalf("a no-op release must not publish: %+v", e)
	default:
	}
}
