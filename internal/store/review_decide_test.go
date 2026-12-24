package store

import (
	"errors"
	"testing"

	"claudio/internal/model"
)

func decide(d, note string) model.ReviewDecision {
	return model.ReviewDecision{Decision: d, Note: note, Source: model.ReviewSourceIOS}
}

func reviewWithTask(t *testing.T, s *Store, status string) (model.Review, model.Task) {
	t.Helper()
	task, err := s.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "write spec"})
	if err != nil {
		t.Fatal(err)
	}
	if status != model.TaskStatusDraft {
		if _, err := s.db.Exec(`UPDATE tasks SET status=? WHERE id=?`, status, task.ID); err != nil {
			t.Fatal(err)
		}
	}
	req := reviewReq("a.md", "text")
	req.TaskID = &task.ID
	return mustCreate(t, s, req), task
}

func TestApproveMarksTaskApprovedAndQueuesDraft(t *testing.T) {
	s, now := newStore(t)
	r, task := reviewWithTask(t, s, model.TaskStatusDraft)
	got, err := s.DecideReview(r.ID, decide(model.ReviewDecisionApproved, ""), nil)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != model.ReviewStatusDecided || got.Decision != model.ReviewDecisionApproved || got.DecidedSource != "ios" ||
		got.DecidedAt == nil || !got.DecidedAt.Equal(*now) {
		t.Fatalf("decided review: %+v", got)
	}
	tk, _ := s.GetTask(task.ID)
	if tk.ApprovalStatus != model.TaskApprovalApproved || tk.ApprovedAt == nil || tk.Status != model.TaskStatusQueued {
		t.Fatalf("task after approve: %+v", tk)
	}
}

func TestApproveLeavesDoneTaskDone(t *testing.T) {
	s, _ := newStore(t)
	r, task := reviewWithTask(t, s, model.TaskStatusDone)
	if _, err := s.DecideReview(r.ID, decide(model.ReviewDecisionApproved, ""), nil); err != nil {
		t.Fatal(err)
	}
	tk, _ := s.GetTask(task.ID)
	if tk.Status != model.TaskStatusDone || tk.ApprovalStatus != model.TaskApprovalApproved {
		t.Fatalf("done task: %+v", tk)
	}
}

func TestApproveWithNoteOrAnnotationsIsApprovedWithNote(t *testing.T) {
	s, _ := newStore(t)
	r, task := reviewWithTask(t, s, model.TaskStatusDone)
	got, err := s.DecideReview(r.ID, decide(model.ReviewDecisionApproved, "ship it, but rename X"), nil)
	if err != nil || got.Decision != model.ReviewDecisionApprovedWithNote {
		t.Fatalf("note upgrade (D7): %+v %v", got, err)
	}
	if tk, _ := s.GetTask(task.ID); tk.ApprovalNote != "ship it, but rename X" {
		t.Fatalf("approval_note = %q", tk.ApprovalNote)
	}

	r2 := mustCreate(t, s, reviewReq("b.md", "text2"))
	if _, err := s.AddAnnotation(r2.ID, comment("b1", 1, "q")); err != nil {
		t.Fatal(err)
	}
	got, err = s.DecideReview(r2.ID, decide(model.ReviewDecisionApproved, ""), nil)
	if err != nil || got.Decision != model.ReviewDecisionApprovedWithNote {
		t.Fatalf("annotation upgrade (D7): %+v %v", got, err)
	}

	r3, task3 := reviewWithTask(t, s, model.TaskStatusDone)
	d := decide(model.ReviewDecisionApprovedWithNote, "n")
	const formatted = "n\n\nFeedback on: \"q\"" // the caller's formatted note wins for the task
	d.ApprovalNote = func(model.Review, model.ReviewDecision) string { return formatted }
	if _, err := s.DecideReview(r3.ID, d, nil); err != nil {
		t.Fatal(err)
	}
	if tk, _ := s.GetTask(task3.ID); tk.ApprovalNote != formatted {
		t.Fatalf("approval_note = %q, want %q", tk.ApprovalNote, formatted)
	}
}

func TestDecisionValidation(t *testing.T) {
	s, _ := newStore(t)
	r := mustCreate(t, s, reviewReq("a.md", "x"))
	for name, d := range map[string]model.ReviewDecision{
		"unknown":                decide("maybe", ""),
		"with_note needs a note": decide(model.ReviewDecisionApprovedWithNote, ""),
		"feedback needs a note":  decide(model.ReviewDecisionChangesRequested, " "),
		"bad source":             {Decision: model.ReviewDecisionRejected, Source: "cli"},
	} {
		if _, err := s.DecideReview(r.ID, d, nopRevision); !errors.Is(err, ErrInvalidReview) {
			t.Errorf("%s: err = %v, want ErrInvalidReview", name, err)
		}
	}
	if got, _ := s.GetReview(r.ID); got.Status != model.ReviewStatusOpen {
		t.Fatalf("invalid decisions must not change the review: %q", got.Status)
	}
	if _, err := s.DecideReview(9999, decide(model.ReviewDecisionRejected, ""), nil); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown review: err = %v, want ErrNotFound", err)
	}
}

func nopRevision(r model.Review) (model.CreateTaskRequest, error) {
	return model.CreateTaskRequest{App: r.App, Title: "Revise", Prompt: "revise"}, nil
}

func TestRejectMarksTaskRejectedWithoutRevision(t *testing.T) {
	s, _ := newStore(t)
	r, task := reviewWithTask(t, s, model.TaskStatusDone)
	got, err := s.DecideReview(r.ID, decide(model.ReviewDecisionRejected, "wrong direction"), nopRevision)
	if err != nil || got.Status != model.ReviewStatusDecided || got.RevisionTaskID != nil {
		t.Fatalf("reject: %+v %v", got, err)
	}
	tk, _ := s.GetTask(task.ID)
	if tk.ApprovalStatus != model.TaskApprovalRejected || tk.ApprovalNote != "wrong direction" || tk.ApprovedAt != nil {
		t.Fatalf("task after reject: %+v", tk)
	}
}

func TestFeedbackFreezesReviewAndQueuesRevisionTask(t *testing.T) {
	s, _ := newStore(t)
	r, task := reviewWithTask(t, s, model.TaskStatusDone)
	if _, err := s.AddAnnotation(r.ID, comment("b2", 5, "clarify me")); err != nil {
		t.Fatal(err)
	}
	var seen model.Review
	got, err := s.DecideReview(r.ID, decide(model.ReviewDecisionChangesRequested, "see inline"), func(rv model.Review) (model.CreateTaskRequest, error) {
		seen = rv
		return model.CreateTaskRequest{App: rv.App, Title: "Revise Design (v2)", Prompt: "fix: " + rv.Annotations[0].Quote}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(seen.Annotations) != 1 || seen.Status != model.ReviewStatusRevising {
		t.Fatalf("callback must see the frozen review with annotations: %+v", seen)
	}
	if got.Status != model.ReviewStatusRevising || got.Decision != model.ReviewDecisionChangesRequested || got.RevisionTaskID == nil {
		t.Fatalf("feedback: %+v", got)
	}
	rt, err := s.GetTask(*got.RevisionTaskID)
	if err != nil || rt.Status != model.TaskStatusQueued || rt.OrchestratorNeeded || rt.Prompt != "fix: clarify me" {
		t.Fatalf("revision task: %+v %v", rt, err)
	}
	if tk, _ := s.GetTask(task.ID); tk.ApprovalStatus != model.TaskApprovalPending {
		t.Fatalf("the original task must stay pending, got %q", tk.ApprovalStatus)
	}
	if _, err := s.AddAnnotation(r.ID, comment("b1", 1, "q")); !errors.Is(err, ErrReviewNotOpen) {
		t.Fatalf("a revising review is frozen: err = %v", err)
	}
}

func TestFeedbackRollsBackWhenRevisionFails(t *testing.T) {
	s, _ := newStore(t)
	r := mustCreate(t, s, reviewReq("a.md", "x"))
	boom := errors.New("boom")
	if _, err := s.DecideReview(r.ID, decide(model.ReviewDecisionChangesRequested, "n"), func(model.Review) (model.CreateTaskRequest, error) {
		return model.CreateTaskRequest{}, boom
	}); !errors.Is(err, boom) {
		t.Fatalf("err = %v, want boom", err)
	}
	if got, _ := s.GetReview(r.ID); got.Status != model.ReviewStatusOpen || got.Decision != "" {
		t.Fatalf("rolled back review: %+v", got)
	}
	if _, err := s.DecideReview(r.ID, decide(model.ReviewDecisionChangesRequested, "n"), nil); !errors.Is(err, ErrInvalidReview) {
		t.Fatalf("feedback without a revision callback: err = %v, want ErrInvalidReview", err)
	}
}

func TestFirstDecisionWins(t *testing.T) {
	s, _ := newStore(t)
	r := mustCreate(t, s, reviewReq("a.md", "x"))
	if _, err := s.DecideReview(r.ID, decide(model.ReviewDecisionRejected, "no"), nil); err != nil {
		t.Fatal(err)
	}
	stored, err := s.DecideReview(r.ID, decide(model.ReviewDecisionApproved, ""), nil)
	if !errors.Is(err, ErrReviewNotOpen) || stored.Decision != model.ReviewDecisionRejected {
		t.Fatalf("second decision: %+v %v, want the stored rejection and ErrReviewNotOpen", stored, err)
	}
}

func TestReopenRevisingReview(t *testing.T) {
	s, _ := newStore(t)
	r := mustCreate(t, s, reviewReq("a.md", "x"))
	if _, err := s.ReopenReview(r.ID); !errors.Is(err, ErrReviewNotOpen) {
		t.Fatalf("reopen an open review: err = %v, want ErrReviewNotOpen", err)
	}
	if _, err := s.DecideReview(r.ID, decide(model.ReviewDecisionChangesRequested, "n"), nopRevision); err != nil {
		t.Fatal(err)
	}
	got, err := s.ReopenReview(r.ID)
	if err != nil || got.Status != model.ReviewStatusOpen || got.Decision != "" || got.DecidedAt != nil || got.RevisionTaskID != nil || got.Note != "" {
		t.Fatalf("reopened: %+v %v", got, err)
	}
	if _, err := s.AddAnnotation(r.ID, comment("b1", 1, "q")); err != nil {
		t.Fatalf("annotating a reopened review: %v", err)
	}
	if _, err := s.ReopenReview(9999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown: err = %v, want ErrNotFound", err)
	}
}
