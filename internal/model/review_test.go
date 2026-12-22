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
	if strings.Contains(string(b), "approval") || strings.Contains(string(b), "approved_at") {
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
