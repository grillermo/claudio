package store

import (
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"claudio/internal/model"
)

func TestOpenCreatesReviewTablesAndApprovalColumns(t *testing.T) {
	s, _ := newStore(t)
	for table, cols := range map[string][]string{
		"reviews":            {"root_review_id", "previous_review_id", "version", "task_id", "revision_task_id", "content_sha256", "status", "decision", "decided_source", "decided_at"},
		"review_annotations": {"review_id", "kind", "start_block", "quote", "prefix", "suffix", "line_start", "source", "updated_at"},
		"tasks":              {"approval_status", "approval_note", "approved_at"},
	} {
		have, err := s.columns(table)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range cols {
			if !have[c] {
				t.Errorf("%s lacks column %s", table, c)
			}
		}
	}
}

func TestReviewMigrationsAreIdempotentAndUpgradeOldDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	// A database from before reviews: tasks without the approval columns.
	raw, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(preRenameSchema); err != nil {
		t.Fatal(err)
	}
	raw.Close()
	for i := 0; i < 2; i++ { // the second Open must be a no-op
		s, err := Open(path)
		if err != nil {
			t.Fatalf("open #%d: %v", i+1, err)
		}
		cols, _ := s.columns("tasks")
		if !cols["approval_status"] || !cols["approved_at"] {
			t.Fatalf("open #%d: approval columns missing", i+1)
		}
		task, err := s.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "x"})
		if err != nil {
			t.Fatal(err)
		}
		if task.ApprovalStatus != "" || task.ApprovedAt != nil {
			t.Fatalf("new task has approval state: %+v", task)
		}
		s.Close()
	}
}

func reviewReq(path, content string) model.CreateReviewRequest {
	return model.CreateReviewRequest{App: "claudio", Path: path, Title: "Design", Summary: "please review", Content: content, Machine: "pc", Cwd: "/c/claudio"}
}

func mustCreate(t *testing.T, s *Store, req model.CreateReviewRequest) model.Review {
	t.Helper()
	r, _, err := s.CreateReview(req)
	if err != nil {
		t.Fatalf("CreateReview: %v", err)
	}
	return r
}

func TestCreateReviewStartsOpenV1(t *testing.T) {
	s, now := newStore(t)
	r, created, err := s.CreateReview(reviewReq("docs/a.md", "# A\n\nbody\n"))
	if err != nil || !created {
		t.Fatalf("created=%v err=%v", created, err)
	}
	if r.Status != model.ReviewStatusOpen || r.Version != 1 || r.RootReviewID != nil || r.PreviousReviewID != nil {
		t.Fatalf("unexpected v1: %+v", r)
	}
	if r.Attention != "buzz" || !r.CreatedAt.Equal(*now) || r.Content != "# A\n\nbody\n" {
		t.Fatalf("defaults/content wrong: %+v", r)
	}
	got, err := s.GetReview(r.ID)
	if err != nil || got.Title != "Design" || got.Machine != "pc" {
		t.Fatalf("GetReview: %+v %v", got, err)
	}
	if _, err := s.GetReview(9999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing review: err = %v, want ErrNotFound", err)
	}
}

func TestCreateReviewValidation(t *testing.T) {
	s, _ := newStore(t)
	for name, mod := range map[string]func(*model.CreateReviewRequest){
		"no app":       func(r *model.CreateReviewRequest) { r.App = " " },
		"no title":     func(r *model.CreateReviewRequest) { r.Title = "" },
		"no content":   func(r *model.CreateReviewRequest) { r.Content = "  \n" },
		"long title":   func(r *model.CreateReviewRequest) { r.Title = strings.Repeat("é", model.MaxReviewTitle+1) },
		"huge content": func(r *model.CreateReviewRequest) { r.Content = strings.Repeat("a", model.MaxReviewContent+1) },
	} {
		req := reviewReq("a.md", "x")
		mod(&req)
		if _, _, err := s.CreateReview(req); !errors.Is(err, ErrInvalidReview) {
			t.Errorf("%s: err = %v, want ErrInvalidReview", name, err)
		}
	}
	req := reviewReq("a.md", "x")
	req.Attention = "loud"
	if r := mustCreate(t, s, req); r.Attention != "buzz" {
		t.Errorf("unknown attention = %q, want buzz", r.Attention)
	}
	req = reviewReq("b.md", "y")
	req.Attention = "silent"
	if r := mustCreate(t, s, req); r.Attention != "silent" {
		t.Errorf("attention = %q, want silent", r.Attention)
	}
}

func TestCreateReviewIsIdempotentForSameContent(t *testing.T) {
	s, _ := newStore(t)
	a := mustCreate(t, s, reviewReq("a.md", "same"))
	b, created, err := s.CreateReview(reviewReq("a.md", "same"))
	if err != nil || created || b.ID != a.ID {
		t.Fatalf("repost: id=%d created=%v err=%v, want id %d created=false", b.ID, created, err, a.ID)
	}
	c, created, _ := s.CreateReview(reviewReq("a.md", "different"))
	if !created || c.ID == a.ID {
		t.Fatalf("different content must be a new review: %+v", c)
	}
	d, created, _ := s.CreateReview(reviewReq("other.md", "same"))
	if !created || d.ID == a.ID {
		t.Fatalf("same content, other path must be a new review: %+v", d)
	}
}

func TestCreateReviewLinksTaskAsPendingApproval(t *testing.T) {
	s, _ := newStore(t)
	task, _ := s.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "write spec"})
	req := reviewReq("a.md", "x")
	req.TaskID = &task.ID
	r := mustCreate(t, s, req)
	if r.TaskID == nil || *r.TaskID != task.ID {
		t.Fatalf("task_id = %v", r.TaskID)
	}
	got, _ := s.GetTask(task.ID)
	if got.ApprovalStatus != model.TaskApprovalPending {
		t.Fatalf("approval_status = %q, want pending", got.ApprovalStatus)
	}
}

func TestListAndFindLiveReviews(t *testing.T) {
	s, _ := newStore(t)
	a := mustCreate(t, s, reviewReq("a.md", "1"))
	b := mustCreate(t, s, reviewReq("b.md", "2"))
	all, err := s.ListReviews("", 10)
	if err != nil || len(all) != 2 || all[0].ID != b.ID || all[0].Content != "" {
		t.Fatalf("ListReviews = %+v %v (want newest first, no content)", all, err)
	}
	open, _ := s.ListReviews(model.ReviewStatusOpen, 1)
	if len(open) != 1 {
		t.Fatalf("limit ignored: %d", len(open))
	}
	live, err := s.FindLiveReview("claudio", "a.md")
	if err != nil || live == nil || live.ID != a.ID {
		t.Fatalf("FindLiveReview = %+v %v", live, err)
	}
	if none, _ := s.FindLiveReview("claudio", "nope.md"); none != nil {
		t.Fatalf("FindLiveReview(nope) = %+v, want nil", none)
	}
}

func TestPublishNextVersionSupersedesAndChains(t *testing.T) {
	s, _ := newStore(t)
	task, _ := s.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "spec"})
	req := reviewReq("a.md", "v1 text")
	req.TaskID = &task.ID
	v1 := mustCreate(t, s, req)

	next := model.CreateReviewRequest{PreviousReviewID: &v1.ID, Content: "v2 text", ChangeSummary: "fixed", DiffSummary: "+1 / -1 lines"}
	v2, created, err := s.CreateReview(next)
	if err != nil || !created {
		t.Fatalf("v2: created=%v err=%v", created, err)
	}
	if v2.Version != 2 || v2.RootReviewID == nil || *v2.RootReviewID != v1.ID || *v2.PreviousReviewID != v1.ID {
		t.Fatalf("v2 chain wrong: %+v", v2)
	}
	if v2.App != "claudio" || v2.Path != "a.md" || v2.Title != "Design" || v2.TaskID == nil || *v2.TaskID != task.ID {
		t.Fatalf("v2 did not inherit app/path/title/task: %+v", v2)
	}
	if v2.ChangeSummary != "fixed" || v2.DiffSummary != "+1 / -1 lines" || v2.Status != model.ReviewStatusOpen {
		t.Fatalf("v2 fields: %+v", v2)
	}
	old, _ := s.GetReview(v1.ID)
	if old.Status != model.ReviewStatusSuperseded || old.NextReviewID == nil || *old.NextReviewID != v2.ID {
		t.Fatalf("v1 after v2: %+v", old)
	}

	v3 := mustCreate(t, s, model.CreateReviewRequest{PreviousReviewID: &v2.ID, Content: "v3 text"})
	if v3.Version != 3 || *v3.RootReviewID != v1.ID || *v3.PreviousReviewID != v2.ID {
		t.Fatalf("v3 chain wrong: %+v", v3)
	}
	for _, id := range []int64{v1.ID, v2.ID, v3.ID} { // any version lists the whole history
		vs, err := s.ReviewVersions(id)
		if err != nil || len(vs) != 3 || vs[0].Version != 1 || vs[2].ID != v3.ID {
			t.Fatalf("ReviewVersions(%d) = %+v %v", id, vs, err)
		}
	}
}

func TestPublishNextVersionRules(t *testing.T) {
	s, _ := newStore(t)
	v1 := mustCreate(t, s, reviewReq("a.md", "one"))
	if _, _, err := s.CreateReview(model.CreateReviewRequest{PreviousReviewID: ptr64(999), Content: "x"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown previous: err = %v, want ErrNotFound", err)
	}
	v2 := mustCreate(t, s, model.CreateReviewRequest{PreviousReviewID: &v1.ID, Content: "two"})
	// Retrying the same publish returns v2 instead of failing or creating v3.
	again, created, err := s.CreateReview(model.CreateReviewRequest{PreviousReviewID: &v1.ID, Content: "two"})
	if err != nil || created || again.ID != v2.ID {
		t.Fatalf("retry: id=%d created=%v err=%v, want id %d created=false", again.ID, created, err, v2.ID)
	}
	// Different content on an already superseded review is refused.
	if _, _, err := s.CreateReview(model.CreateReviewRequest{PreviousReviewID: &v1.ID, Content: "other"}); !errors.Is(err, ErrReviewNotOpen) {
		t.Fatalf("publish on superseded: err = %v, want ErrReviewNotOpen", err)
	}
	// Empty content is invalid even in a chain.
	if _, _, err := s.CreateReview(model.CreateReviewRequest{PreviousReviewID: &v2.ID, Content: " "}); !errors.Is(err, ErrInvalidReview) {
		t.Fatalf("empty content: err = %v, want ErrInvalidReview", err)
	}
	if got, _ := s.GetReview(v2.ID); got.Status != model.ReviewStatusOpen {
		t.Fatalf("a failed publish must leave v2 open, got %q", got.Status)
	}
}

func ptr64(n int64) *int64 { return &n }

func TestDeleteReview(t *testing.T) {
	st, _ := newStore(t)
	v1 := mustCreate(t, st, reviewReq("docs/a.md", "# A\n\nfirst\n"))
	if err := st.DeleteReview(v1.ID); !errors.Is(err, ErrReviewLive) {
		t.Fatalf("open review: want ErrReviewLive, got %v", err)
	}
	req := reviewReq("docs/a.md", "# A\n\nsecond\n")
	req.PreviousReviewID = &v1.ID
	v2, _, err := st.CreateReview(req)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteReview(v1.ID); err != nil { // v1 is superseded now
		t.Fatalf("superseded review: %v", err)
	}
	if _, err := st.GetReview(v1.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("v1 should be gone, got %v", err)
	}
	got, err := st.GetReview(v2.ID)
	if err != nil || got.PreviousReviewID != nil {
		t.Fatalf("v2 should survive with its previous link cleared: %+v %v", got, err)
	}
	if err := st.DeleteReview(9999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing: want ErrNotFound, got %v", err)
	}
}

func TestSetAnswerReplacesClearsAndLocks(t *testing.T) {
	s, _ := newStore(t)
	r, _, err := s.CreateReview(model.CreateReviewRequest{App: "claudio", Title: "T", Content: "x"})
	if err != nil {
		t.Fatal(err)
	}
	set := func(block string, sel ...int) error {
		_, err := s.SetAnswer(r.ID, block, model.AnswerInput{Selected: sel, Source: "ios"})
		return err
	}
	for _, err := range []error{set("b10", 0), set("b2", 2, 0), set("b2", 1, 0), set("b3", 1), set("b3")} {
		if err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.GetReview(r.ID)
	if err != nil || len(got.Answers) != 2 || got.Answers[0].Block != "b2" || got.Answers[1].Block != "b10" ||
		len(got.Answers[0].Selected) != 2 || got.Answers[0].Selected[0] != 0 {
		t.Fatalf("answers: %+v, %v", got.Answers, err)
	}
	if _, err := s.DecideReview(r.ID, model.ReviewDecision{Decision: "rejected", Source: "web"}, nil); err != nil {
		t.Fatal(err)
	}
	if err := set("b2", 0); !errors.Is(err, ErrReviewNotOpen) {
		t.Fatalf("a decided review takes no answers, got %v", err)
	}
}
