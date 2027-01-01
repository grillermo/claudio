package store

import (
	"fmt"
	"path"
	"strings"

	"claudio/internal/lifecycle"
	"claudio/internal/model"
	"claudio/internal/reviewfile"
)

// DecideReview records the user's decision on an open review. First decision wins: on a review
// that is no longer open it returns the stored review and ErrReviewNotOpen.
//
//   - approved / approved_with_note: status decided. Approved with a note, an annotation or an answer is
//     stored as approved_with_note (spec D7). The linked task gets approval_status='approved',
//     approval_note and approved_at; a draft task becomes queued.
//     When the review's path is a spec (docs/superpowers/specs/*-design.md), an orchestrator job
//     with that document_path is queued for the review's app, once per review. So is one for an
//     approved plan or plan index (PlanDocuments), unless live tasks implement its plans, and for
//     any other approved document, whose pass decides what comes next. When the user edited the
//     text a job is always queued: the runner writes the edits to the file before the pass.
//     A project revision (see project_revision.go) is instead applied, and neither its
//     information task nor an orchestrator job is queued. Rejecting one leaves that task an
//     ordinary draft, and changes_requested queues an orchestrator pass, not a revision task.
//     What happened is in the returned review's Revision.
//   - rejected: status decided; the linked task gets approval_status='rejected' and the note.
//   - changes_requested: needs a note, an annotation or an answer, and a non-nil revision callback. Status
//     becomes revising and a queued revision task is created in the same transaction from the
//     request revision returns (it sees the frozen review, annotations included; App defaults
//     to the review's). Its id is stored in revision_task_id. An error from revision rolls
//     everything back.
//
// The revision callback runs inside the transaction on a single connection: it must only use the
// review it is handed and must not call back into the Store, or it deadlocks.
//
// d.ApprovalNote, when set, builds what the task and a queued orchestrator job get instead of
// d.Note. It is under the same rule as revision. With d.Seen, a review whose annotations are not
// exactly those returns the stored review and ErrStale.
func (s *Store) DecideReview(id int64, d model.ReviewDecision, revision func(model.Review) (model.CreateTaskRequest, error)) (model.Review, error) {
	var stored model.Review
	var outcome *model.RevisionOutcome
	err := s.inTx(func(tx *Store) error {
		r, err := tx.GetReview(id)
		if err != nil {
			return err
		}
		if r.Status != model.ReviewStatusOpen {
			stored = r
			return ErrReviewNotOpen
		}
		if d.Seen != nil && !sawAll(*d.Seen, r.Annotations) {
			stored = r
			return ErrStale
		}
		proposed, err := tx.proposedRevision(id)
		if err != nil {
			return err
		}
		d.Note = strings.TrimSpace(d.Note)
		hasFeedback := d.Note != "" || len(r.Annotations) > 0 || len(r.Answers) > 0
		bad := func(format string, args ...any) error {
			return fmt.Errorf("%w: "+format, append([]any{ErrInvalidReview}, args...)...)
		}
		if d.Source != model.ReviewSourceWeb && d.Source != model.ReviewSourceIOS {
			return bad("source must be web or ios, got %q", d.Source)
		}
		if len(d.Note) > model.MaxReviewNote {
			return bad("note is over %d bytes", model.MaxReviewNote)
		}
		status := model.ReviewStatusDecided
		switch d.Decision {
		case model.ReviewDecisionApproved:
			if hasFeedback {
				d.Decision = model.ReviewDecisionApprovedWithNote // D7
			}
		case model.ReviewDecisionApprovedWithNote:
			if !hasFeedback {
				return bad("approve with note needs a note, an annotation or an answer")
			}
		case model.ReviewDecisionRejected:
		case model.ReviewDecisionChangesRequested:
			if !hasFeedback {
				return bad("send feedback needs a note, an annotation or an answer")
			}
			if revision == nil && proposed == nil {
				return bad("no revision task builder given")
			}
			status = model.ReviewStatusRevising
		default:
			return bad("unknown decision %q", d.Decision)
		}

		now := tx.Now().UnixMilli()
		if _, err := tx.db.Exec(`UPDATE reviews SET status=?, decision=?, note=?, decided_source=?, decided_at=? WHERE id=?`,
			status, d.Decision, d.Note, d.Source, now, id); err != nil {
			return err
		}
		taskNote := d.Note
		if d.ApprovalNote != nil {
			taskNote = d.ApprovalNote(r, d)
		}
		if proposed != nil {
			outcome, err = tx.decideRevision(r, *proposed, d.Decision, taskNote)
			return err
		}
		if d.Decision == model.ReviewDecisionApproved || d.Decision == model.ReviewDecisionApprovedWithNote {
			// What was approved is the text with the user's edits. An index whose links the user
			// edited names the plans that are left.
			approved, err := reviewfile.EditedText(r)
			if err != nil {
				return err
			}
			// An approved document goes straight to the orchestrator: nobody has to hand it on.
			if doc, ok := SpecDocumentPath(r.Path); ok {
				if err := tx.queueSpecReview(r, doc, taskNote); err != nil {
					return err
				}
			} else if doc, plans := PlanDocuments(r.Path, approved); doc != "" {
				if err := tx.queuePlanReview(r, doc, plans, taskNote); err != nil {
					return err
				}
			} else if err := tx.queueDocumentReview(r, taskNote); err != nil {
				return err
			}
		}
		if r.TaskID != nil {
			switch d.Decision {
			case model.ReviewDecisionApproved, model.ReviewDecisionApprovedWithNote:
				if _, err := tx.db.Exec(`UPDATE tasks SET approval_status=?, approval_note=?, approved_at=? WHERE id=?`,
					model.TaskApprovalApproved, taskNote, now, *r.TaskID); err != nil {
					return err
				}
				if err := tx.approveForReview(*r.TaskID); err != nil {
					return err
				}
			case model.ReviewDecisionRejected:
				if _, err := tx.db.Exec(`UPDATE tasks SET approval_status=?, approval_note=? WHERE id=?`,
					model.TaskApprovalRejected, taskNote, *r.TaskID); err != nil {
					return err
				}
			}
		}
		if d.Decision == model.ReviewDecisionChangesRequested {
			frozen, err := tx.GetReview(id)
			if err != nil {
				return err
			}
			req, err := revision(frozen)
			if err != nil {
				return err
			}
			if req.App == "" {
				req.App = r.App
			}
			if r.TaskID != nil {
				req.SourceTaskID = *r.TaskID
			}
			// Straight to queued, bypassing the orchestrator (spec D2/D4): not a transition.
			task, err := tx.insertTaskWithStatus(req, false, model.TaskStatusQueued)
			if err != nil {
				return err
			}
			if _, err := tx.db.Exec(`UPDATE reviews SET revision_task_id=? WHERE id=?`, task.ID, id); err != nil {
				return err
			}
		}
		return nil
	})
	if stored.ID != 0 {
		return stored, err
	}
	if err != nil {
		return model.Review{}, err
	}
	r, err := s.GetReview(id)
	r.Revision = outcome
	return r, err
}

// specGlob is where written specs live (the brainstorming skill and document-review rule).
const specGlob = "docs/superpowers/specs/*-design.md"

// SpecDocumentPath reports whether a review path is a written spec, and returns it relative to
// the repo root. A path outside the cwd is stored absolute (often inside a task's worktree,
// which is deleted after the merge), so the part from docs/superpowers/specs/ on is used.
func SpecDocumentPath(p string) (string, bool) {
	p = strings.TrimPrefix(strings.TrimSpace(p), "./")
	if i := strings.LastIndex(p, "/docs/superpowers/specs/"); i >= 0 {
		p = p[i+1:]
	}
	if ok, _ := path.Match(specGlob, p); !ok {
		return "", false
	}
	return p, true
}

// approveForReview queues the review's task when it is exactly a draft. A held draft, or a
// task that already left draft or waits for a project revision, is left as it is: the decision is recorded either way.
func (s *Store) approveForReview(taskID int64) error {
	t, err := s.GetTask(taskID)
	if err != nil || t.Status != model.TaskStatusDraft || t.RevisionReviewID != nil {
		return err
	}
	_, err = s.fire(taskID, lifecycle.Approve, FireOpts{Actor: lifecycle.ActorUser})
	return err
}

// sawAll reports whether seen is exactly the annotations in now, each in its latest version.
func sawAll(seen []model.SeenAnnotation, now []model.ReviewAnnotation) bool {
	if len(seen) != len(now) {
		return false
	}
	at := map[int64]int64{}
	for _, a := range seen {
		at[a.ID] = a.UpdatedAt.UnixMilli()
	}
	for _, a := range now {
		if ms, ok := at[a.ID]; !ok || ms != a.UpdatedAt.UnixMilli() {
			return false
		}
	}
	return true
}
