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
