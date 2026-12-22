package store

import (
	"testing"
	"time"

	"claudio/internal/model"
)

func TestOpenCountIncludesOpenReviews(t *testing.T) {
	s, _ := newStore(t)
	if _, _, err := s.Ask(ask("s1", "Which color?")); err != nil {
		t.Fatal(err)
	}
	r := mustCreate(t, s, reviewReq("a.md", "x"))
	mustCreate(t, s, reviewReq("b.md", "y"))
	if n, err := s.OpenCount(); err != nil || n != 3 {
		t.Fatalf("OpenCount = %d %v, want 3 (1 question + 2 reviews)", n, err)
	}
	if _, err := s.DecideReview(r.ID, decide(model.ReviewDecisionRejected, ""), nil); err != nil {
		t.Fatal(err)
	}
	if n, _ := s.OpenCount(); n != 2 {
		t.Fatalf("OpenCount after deciding one = %d, want 2", n)
	}
	// A revising review is waiting on the agent, not on the user: it is not counted.
	r2 := mustCreate(t, s, reviewReq("c.md", "z"))
	if _, err := s.DecideReview(r2.ID, decide(model.ReviewDecisionChangesRequested, "n"), nopRevision); err != nil {
		t.Fatal(err)
	}
	if n, _ := s.OpenCount(); n != 2 {
		t.Fatalf("OpenCount with a revising review = %d, want 2", n)
	}
}

func TestPruneReviewsDropsOldDecidedAndSuperseded(t *testing.T) {
	s, now := newStore(t)
	old := mustCreate(t, s, reviewReq("old.md", "old"))
	if _, err := s.AddAnnotation(old.ID, comment("b1", 1, "q")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DecideReview(old.ID, decide(model.ReviewDecisionRejected, ""), nil); err != nil {
		t.Fatal(err)
	}
	v1 := mustCreate(t, s, reviewReq("chain.md", "one"))
	v2 := mustCreate(t, s, model.CreateReviewRequest{PreviousReviewID: &v1.ID, Content: "two"}) // supersedes v1 now

	*now = now.Add(model.ReviewRetention - time.Hour) // 1h short of 90 days: nothing goes yet
	if n, err := s.PruneReviews(); err != nil || n != 0 {
		t.Fatalf("early prune = %d %v, want 0", n, err)
	}

	*now = now.Add(2 * time.Hour) // now old and v1 are past retention; v2 is open
	n, err := s.PruneReviews()
	if err != nil || n != 2 {
		t.Fatalf("prune = %d %v, want 2 (old decided + superseded v1)", n, err)
	}
	if _, err := s.GetReview(old.ID); err == nil {
		t.Error("old decided review should be gone")
	}
	var annotations int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM review_annotations`).Scan(&annotations); err != nil || annotations != 0 {
		t.Errorf("annotations left after cascade: %d %v", annotations, err)
	}
	kept, err := s.GetReview(v2.ID)
	if err != nil || kept.Status != model.ReviewStatusOpen {
		t.Fatalf("an open review must survive: %+v %v", kept, err)
	}
	if kept.PreviousReviewID != nil || kept.RootReviewID != nil {
		t.Errorf("links to the pruned v1 should be cleared: prev=%v root=%v", kept.PreviousReviewID, kept.RootReviewID)
	}
	if vs, err := s.ReviewVersions(v2.ID); err != nil || len(vs) != 1 {
		t.Errorf("ReviewVersions after prune = %+v %v", vs, err)
	}
}

func TestPruneKeepsRevisingAndRecentReviews(t *testing.T) {
	s, now := newStore(t)
	r := mustCreate(t, s, reviewReq("a.md", "x"))
	if _, err := s.DecideReview(r.ID, decide(model.ReviewDecisionChangesRequested, "n"), nopRevision); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(2 * model.ReviewRetention)
	if n, err := s.PruneReviews(); err != nil || n != 0 {
		t.Fatalf("prune = %d %v, want 0: a revising review waits on a task", n, err)
	}
}

func TestPruneKeepsSurvivingChainTogether(t *testing.T) {
	s, now := newStore(t)
	v1 := mustCreate(t, s, reviewReq("c.md", "one"))
	v2 := mustCreate(t, s, model.CreateReviewRequest{PreviousReviewID: &v1.ID, Content: "two"})
	*now = now.Add(model.ReviewRetention - time.Hour)
	v3 := mustCreate(t, s, model.CreateReviewRequest{PreviousReviewID: &v2.ID, Content: "three"})
	*now = now.Add(2 * time.Hour) // v1 is past retention, v2 (superseded by v3 an hour+ ago) is not
	if n, err := s.PruneReviews(); err != nil || n != 1 {
		t.Fatalf("prune = %d %v, want 1", n, err)
	}
	vs, err := s.ReviewVersions(v3.ID)
	if err != nil || len(vs) != 2 || vs[0].ID != v2.ID || vs[1].ID != v3.ID {
		t.Fatalf("surviving chain = %+v %v, want v2,v3", vs, err)
	}
}
