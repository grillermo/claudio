package store

import (
	"database/sql"
	"path/filepath"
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
