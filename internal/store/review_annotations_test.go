package store

import (
	"errors"
	"strings"
	"testing"
	"time"

	"claudio/internal/model"
)

func comment(block string, line int, quote string) model.AnnotationInput {
	return model.AnnotationInput{Kind: model.AnnotationKindComment, StartBlock: block, EndBlock: block, StartOffset: 0, EndOffset: len(quote),
		Quote: quote, Prefix: "before ", Suffix: " after", LineStart: line, LineEnd: line, Body: "why?", Source: model.ReviewSourceWeb}
}

func TestAnnotationCRUD(t *testing.T) {
	s, now := newStore(t)
	r := mustCreate(t, s, reviewReq("a.md", "x"))

	late, err := s.AddAnnotation(r.ID, comment("b9", 20, "late"))
	if err != nil || late.ID == 0 || late.ReviewID != r.ID || !late.CreatedAt.Equal(*now) {
		t.Fatalf("AddAnnotation: %+v %v", late, err)
	}
	del := comment("b1", 3, "early")
	del.Kind, del.Body = model.AnnotationKindDeletion, ""
	early, err := s.AddAnnotation(r.ID, del)
	if err != nil {
		t.Fatal(err)
	}

	got, _ := s.GetReview(r.ID)
	if got.AnnotationCount != 2 || len(got.Annotations) != 2 || got.Annotations[0].ID != early.ID {
		t.Fatalf("annotations must come in document order (line_start): %+v", got.Annotations)
	}

	*now = now.Add(time.Minute)
	upd, err := s.UpdateAnnotation(late.ID, "new body")
	if err != nil || upd.Body != "new body" || !upd.UpdatedAt.After(upd.CreatedAt) {
		t.Fatalf("UpdateAnnotation: %+v %v", upd, err)
	}
	if err := s.DeleteAnnotation(late.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteAnnotation(late.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second delete: err = %v, want ErrNotFound", err)
	}
	if _, err := s.UpdateAnnotation(late.ID, "x"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("update deleted: err = %v, want ErrNotFound", err)
	}
	if _, err := s.AddAnnotation(9999, comment("b1", 1, "q")); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown review: err = %v, want ErrNotFound", err)
	}
}

func TestAnnotationValidation(t *testing.T) {
	s, _ := newStore(t)
	r := mustCreate(t, s, reviewReq("a.md", "x"))
	for name, mod := range map[string]func(*model.AnnotationInput){
		"bad kind":   func(a *model.AnnotationInput) { a.Kind = "replacement" },
		"bad block":  func(a *model.AnnotationInput) { a.StartBlock = "4" },
		"bad end":    func(a *model.AnnotationInput) { a.EndBlock = "" },
		"no quote":   func(a *model.AnnotationInput) { a.Quote = "" },
		"bad offset": func(a *model.AnnotationInput) { a.StartOffset = -2 },
		"zero line":  func(a *model.AnnotationInput) { a.LineStart = 0 },
		"line order": func(a *model.AnnotationInput) { a.LineEnd = a.LineStart - 1 },
		"bad source": func(a *model.AnnotationInput) { a.Source = "cli" },
		"big body":   func(a *model.AnnotationInput) { a.Body = strings.Repeat("a", model.MaxAnnotationBody+1) },
	} {
		a := comment("b1", 2, "q")
		mod(&a)
		if _, err := s.AddAnnotation(r.ID, a); !errors.Is(err, ErrInvalidReview) {
			t.Errorf("%s: err = %v, want ErrInvalidReview", name, err)
		}
	}
	whole := comment("b1", 2, "whole block")
	whole.StartOffset, whole.EndOffset = -1, -1 // -1 means the whole block
	if _, err := s.AddAnnotation(r.ID, whole); err != nil {
		t.Errorf("whole-block annotation: %v", err)
	}
}

func TestAnnotationsOnlyWhileOpenAndCapped(t *testing.T) {
	s, _ := newStore(t)
	r := mustCreate(t, s, reviewReq("a.md", "x"))
	a, _ := s.AddAnnotation(r.ID, comment("b1", 1, "q"))
	if _, err := s.db.Exec(`UPDATE reviews SET status='decided' WHERE id=?`, r.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddAnnotation(r.ID, comment("b1", 1, "q")); !errors.Is(err, ErrReviewNotOpen) {
		t.Errorf("add on decided: err = %v, want ErrReviewNotOpen", err)
	}
	if _, err := s.UpdateAnnotation(a.ID, "x"); !errors.Is(err, ErrReviewNotOpen) {
		t.Errorf("update on decided: err = %v, want ErrReviewNotOpen", err)
	}
	if err := s.DeleteAnnotation(a.ID); !errors.Is(err, ErrReviewNotOpen) {
		t.Errorf("delete on decided: err = %v, want ErrReviewNotOpen", err)
	}

	r2 := mustCreate(t, s, reviewReq("b.md", "y"))
	for i := 0; i < model.MaxReviewAnnotations; i++ {
		if _, err := s.AddAnnotation(r2.ID, comment("b1", 1, "q")); err != nil {
			t.Fatalf("annotation %d: %v", i, err)
		}
	}
	if _, err := s.AddAnnotation(r2.ID, comment("b1", 1, "q")); !errors.Is(err, ErrInvalidReview) {
		t.Errorf("annotation %d: err = %v, want ErrInvalidReview", model.MaxReviewAnnotations+1, err)
	}
}
