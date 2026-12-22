package model

import "testing"

func TestTaskAwaitsApproval(t *testing.T) {
	pid := int64(7)
	cases := []struct {
		name            string
		task            Task
		projectApproved bool
		want            bool
	}{
		{"placed draft in an unapproved project", Task{Status: TaskStatusDraft, ProjectID: &pid}, false, true},
		{"draft whose orchestrator pass failed", Task{Status: TaskStatusDraft, ProjectID: &pid, OrchestratorError: "boom"}, true, true},
		{"placed draft with no project", Task{Status: TaskStatusDraft}, false, true},
		{"pending draft in an unapproved project", Task{Status: TaskStatusDraft, ProjectID: &pid, OrchestratorNeeded: true}, false, true},
		{"pending draft in an approved project", Task{Status: TaskStatusDraft, ProjectID: &pid, OrchestratorNeeded: true}, true, false},
		{"unplaced draft waiting for the orchestrator", Task{Status: TaskStatusDraft, OrchestratorNeeded: true}, false, false},
		{"held draft", Task{Status: TaskStatusOnHold, PrevStatus: TaskStatusDraft, ProjectID: &pid}, false, true},
		{"held queued task", Task{Status: TaskStatusOnHold, PrevStatus: TaskStatusQueued, ProjectID: &pid}, false, false},
		{"queued", Task{Status: TaskStatusQueued, ProjectID: &pid}, false, false},
		{"running", Task{Status: TaskStatusRunning, ProjectID: &pid}, false, false},
		{"needs review", Task{Status: TaskStatusNeedsReview, ProjectID: &pid}, false, false},
		{"done", Task{Status: TaskStatusDone}, false, false},
		{"cancelled draft", Task{Status: TaskStatusCancelled, PrevStatus: TaskStatusDraft}, false, false},
	}
	for _, c := range cases {
		if got := c.task.AwaitsApproval(c.projectApproved); got != c.want {
			t.Errorf("%s: AwaitsApproval(%v) = %v, want %v", c.name, c.projectApproved, got, c.want)
		}
	}
}
