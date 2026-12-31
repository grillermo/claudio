package model

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestReviewJSONShape(t *testing.T) {
	root, task := int64(3), int64(9)
	at := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	r := Review{
		ID: 4, RootReviewID: &root, Version: 2, TaskID: &task, App: "claudio", Title: "Spec",
		Summary: "s", Attention: "buzz", Status: ReviewStatusOpen, URL: "/r/4", CreatedAt: at,
		Annotations: []ReviewAnnotation{{ID: 1, ReviewID: 4, Kind: AnnotationKindComment, StartBlock: "b1", EndBlock: "b1", Quote: "q", Source: ReviewSourceWeb}},
	}
	b, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	for _, want := range []string{`"id":4`, `"root_review_id":3`, `"version":2`, `"task_id":9`, `"status":"open"`, `"annotation_count":0`, `"url":"/r/4"`, `"start_block":"b1"`} {
		if !strings.Contains(s, want) {
			t.Errorf("json %s lacks %s", s, want)
		}
	}
	for _, absent := range []string{`"previous_review_id"`, `"next_review_id"`, `"decision"`, `"decided_at"`, `"content"`} {
		if strings.Contains(s, absent) {
			t.Errorf("json %s should omit %s", s, absent)
		}
	}
}

func TestTaskApprovalFieldsOmittedWhenEmpty(t *testing.T) {
	b, _ := json.Marshal(Task{ID: 1})
	if strings.Contains(string(b), "approval_") || strings.Contains(string(b), "approved_at") {
		t.Fatalf("empty approval fields leaked: %s", b)
	}
	at := time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC)
	b, _ = json.Marshal(Task{ID: 1, ApprovalStatus: TaskApprovalApproved, ApprovalNote: "ok", ApprovedAt: &at})
	for _, want := range []string{`"approval_status":"approved"`, `"approval_note":"ok"`, `"approved_at"`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("json %s lacks %s", b, want)
		}
	}
}

func TestPostReviewRequestJSON(t *testing.T) {
	tid := int64(7)
	b, err := json.Marshal(PostReviewRequest{ReviewID: 3, TaskID: &tid, App: "claudio", Path: "docs/a.md", Content: "# A", ChangeSummary: "fixed"})
	if err != nil {
		t.Fatal(err)
	}
	got := string(b)
	for _, want := range []string{`"review_id":3`, `"task_id":7`, `"app":"claudio"`, `"path":"docs/a.md"`, `"content":"# A"`, `"change_summary":"fixed"`} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %s in %s", want, got)
		}
	}
	// Empty optional fields are omitted; content is always present.
	b, _ = json.Marshal(PostReviewRequest{})
	if string(b) != `{"content":""}` {
		t.Errorf("empty request = %s, want only content", b)
	}
}

func TestTextWithEditsFollowsTheEditAnnotations(t *testing.T) {
	r := Review{Content: "as written\n", Annotations: []ReviewAnnotation{{Kind: AnnotationKindComment}}}
	if got := r.TextWithEdits(); got != r.Content {
		t.Errorf("without edits: %q", got)
	}
	// Edits that delete everything leave EditedContent empty.
	r.Annotations = append(r.Annotations, ReviewAnnotation{Kind: AnnotationKindEdit})
	if got := r.TextWithEdits(); got != "" {
		t.Errorf("everything deleted: %q", got)
	}
	r.EditedContent = "rewritten\n"
	if got := r.TextWithEdits(); got != r.EditedContent {
		t.Errorf("with an edit: %q", got)
	}
}
