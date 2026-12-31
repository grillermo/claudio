package store

import (
	"errors"
	"strings"
	"testing"
	"time"

	"claudio/internal/model"
)

const editDoc = "# Title\n\nFirst text.\n\nSecond text.\n"

// blockEdit is an edit of the paragraph on line 3 of editDoc.
func blockEdit(body string, expected *time.Time) BlockEdit {
	return BlockEdit{Block: "b1", LineStart: 3, LineEnd: 3, Quote: "First text.", Body: body, ExpectedUpdatedAt: expected, Source: model.ReviewSourceIOS}
}

func mustEdit(t *testing.T, s *Store, review int64, e BlockEdit) *model.ReviewAnnotation {
	t.Helper()
	_, after, err := s.SetEdit(review, e)
	if err != nil {
		t.Fatalf("SetEdit: %v", err)
	}
	return after
}

func TestSetEditSavesReplacesAndRemoves(t *testing.T) {
	s, _ := newStore(t) // the clock stands still: updated_at must move all the same
	r := mustCreate(t, s, reviewReq("a.md", editDoc))
	if got, _ := s.GetReview(r.ID); got.EditedContent != "" || got.TextWithEdits() != editDoc {
		t.Fatalf("without edits: %+v", got)
	}

	first := mustEdit(t, s, r.ID, blockEdit("One.", nil))
	if first == nil || first.Kind != model.AnnotationKindEdit || first.StartBlock != "b1" || first.EndBlock != "b1" ||
		first.LineStart != 3 || first.Quote != "First text." || first.Body != "One." || first.Source != "ios" {
		t.Fatalf("first: %+v", first)
	}
	second := mustEdit(t, s, r.ID, blockEdit("Two.", &first.UpdatedAt))
	if second.ID != first.ID || second.Body != "Two." || !second.UpdatedAt.After(first.UpdatedAt) {
		t.Fatalf("second: %+v after %+v", second, first)
	}
	got, _ := s.GetReview(r.ID)
	if want := "# Title\n\nTwo.\n\nSecond text.\n"; got.Content != editDoc || got.EditedContent != want || got.TextWithEdits() != want {
		t.Fatalf("content %q, edited %q", got.Content, got.EditedContent)
	}
	if len(got.Annotations) != 1 {
		t.Fatalf("a block has one edit, got %+v", got.Annotations)
	}

	before, after, err := s.SetEdit(r.ID, blockEdit("First text.", &second.UpdatedAt))
	if err != nil || after != nil || before == nil || before.ID != first.ID {
		t.Fatalf("back to the original: %+v %+v %v", before, after, err)
	}
	if got, _ := s.GetReview(r.ID); len(got.Annotations) != 0 || got.EditedContent != "" {
		t.Fatalf("the edit stayed: %+v", got)
	}
}

func TestSetEditRepeatsAndStaleSaves(t *testing.T) {
	s, _ := newStore(t)
	r := mustCreate(t, s, reviewReq("a.md", editDoc))
	first := mustEdit(t, s, r.ID, blockEdit("One.", nil))
	// The reply was lost, so the page sends it again with what it knew.
	if again := mustEdit(t, s, r.ID, blockEdit("One.", nil)); again.ID != first.ID || !again.UpdatedAt.Equal(first.UpdatedAt) {
		t.Fatalf("a repeat changed the edit: %+v", again)
	}
	_, now, err := s.SetEdit(r.ID, blockEdit("Other.", nil))
	if !errors.Is(err, ErrStale) || now == nil || now.Body != "One." {
		t.Fatalf("stale: %+v %v", now, err)
	}
	// Reverted on another device.
	if err := s.DeleteAnnotation(first.ID); err != nil {
		t.Fatal(err)
	}
	if _, now, err = s.SetEdit(r.ID, blockEdit("Other.", &first.UpdatedAt)); !errors.Is(err, ErrStale) || now != nil {
		t.Fatalf("stale after a revert: %+v %v", now, err)
	}
	if after := mustEdit(t, s, r.ID, blockEdit("First text.", &first.UpdatedAt)); after != nil {
		t.Fatalf("the original text makes no edit: %+v", after)
	}
}

func TestSetEditLimitsAndRefusals(t *testing.T) {
	s, _ := newStore(t)
	r := mustCreate(t, s, reviewReq("a.md", editDoc))
	if _, _, err := s.SetEdit(9999, blockEdit("x", nil)); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown review: %v", err)
	}
	if _, _, err := s.SetEdit(r.ID, blockEdit(strings.Repeat("a", model.MaxEditBody+1), nil)); !errors.Is(err, ErrInvalidReview) {
		t.Errorf("too long: %v", err)
	}
	bad := blockEdit("x", nil)
	bad.Source = "cli"
	if _, _, err := s.SetEdit(r.ID, bad); !errors.Is(err, ErrInvalidReview) {
		t.Errorf("bad source: %v", err)
	}
	// Longer than a comment may be, and still fine.
	a := mustEdit(t, s, r.ID, blockEdit(strings.Repeat("a", model.MaxEditBody), nil))

	if _, err := s.UpdateAnnotation(a.ID, "x"); !errors.Is(err, ErrInvalidReview) {
		t.Errorf("an edit changed as a comment: %v", err)
	}
	kind := comment("b1", 3, "q")
	kind.Kind = model.AnnotationKindEdit
	if _, err := s.AddAnnotation(r.ID, kind); !errors.Is(err, ErrInvalidReview) {
		t.Errorf("an edit added as a comment: %v", err)
	}
	if _, err := s.db.Exec(`INSERT INTO review_annotations(review_id, kind, start_block, end_block, start_offset, end_offset, quote, line_start, line_end, source, created_at, updated_at)
		VALUES(?, 'edit', 'b1', 'b1', -1, -1, 'q', 3, 3, 'web', 1, 1)`, r.ID); err == nil {
		t.Error("the database took a second edit of a block")
	}

	full := mustCreate(t, s, reviewReq("b.md", editDoc))
	for range model.MaxReviewAnnotations {
		if _, err := s.AddAnnotation(full.ID, comment("b1", 3, "q")); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := s.SetEdit(full.ID, blockEdit("x", nil)); !errors.Is(err, ErrInvalidReview) {
		t.Errorf("a full review: %v", err)
	}
	if _, err := s.DecideReview(r.ID, decide(model.ReviewDecisionRejected, ""), nil); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.SetEdit(r.ID, blockEdit("y", &a.UpdatedAt)); !errors.Is(err, ErrReviewNotOpen) {
		t.Errorf("a decided review: %v", err)
	}
}

func TestDecidingWithOnlyAnEdit(t *testing.T) {
	for decision, want := range map[string]string{
		model.ReviewDecisionApproved:         model.ReviewDecisionApprovedWithNote,
		model.ReviewDecisionApprovedWithNote: model.ReviewDecisionApprovedWithNote,
		model.ReviewDecisionChangesRequested: model.ReviewDecisionChangesRequested,
		model.ReviewDecisionRejected:         model.ReviewDecisionRejected,
	} {
		s, _ := newStore(t)
		r := mustCreate(t, s, reviewReq("a.md", editDoc))
		a := mustEdit(t, s, r.ID, blockEdit("One.", nil))
		d := decide(decision, "")
		d.Seen = &[]model.SeenAnnotation{}
		if _, err := s.DecideReview(r.ID, d, nopRevision); !errors.Is(err, ErrStale) {
			t.Errorf("%s without having seen the edit: %v", decision, err)
		}
		d.Seen = &[]model.SeenAnnotation{{ID: a.ID, UpdatedAt: a.UpdatedAt}}
		got, err := s.DecideReview(r.ID, d, nopRevision)
		if err != nil || got.Decision != want || got.EditedContent == "" || len(got.Annotations) != 1 {
			t.Errorf("%s: %+v %v", decision, got, err)
		}
	}
}

func TestCommentsSurviveAnEditAndItsRevert(t *testing.T) {
	s, _ := newStore(t)
	r := mustCreate(t, s, reviewReq("a.md", editDoc))
	old, err := s.AddAnnotation(r.ID, comment("b1", 3, "First text."))
	if err != nil {
		t.Fatal(err)
	}
	edit := mustEdit(t, s, r.ID, blockEdit("One.", nil))
	added, err := s.AddAnnotation(r.ID, comment("b1", 3, "One.")) // quotes the new words
	if err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteAnnotation(edit.ID); err != nil {
		t.Fatal(err)
	}
	got, _ := s.ListAnnotations(r.ID)
	if len(got) != 2 || got[0] != old || got[1] != added {
		t.Fatalf("comments: %+v", got)
	}
}
