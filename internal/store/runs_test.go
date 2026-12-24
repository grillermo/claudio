package store

import (
	"path/filepath"
	"testing"

	"claudio/internal/model"
)

// queuedTask creates a task that is queued and ready to be claimed.
func queuedTask(t *testing.T, s *Store, app string) model.Task {
	t.Helper()
	task, err := s.CreateTask(model.CreateTaskRequest{App: app, Prompt: "go"})
	if err != nil {
		t.Fatal(err)
	}
	queued := model.TaskStatusQueued
	if task, err = s.UpdateTask(task.ID, model.UpdateTaskRequest{Status: &queued}); err != nil {
		t.Fatal(err)
	}
	return task
}

func TestClaimStoresAgentModelEffort(t *testing.T) {
	s, _ := newStore(t)
	task := queuedTask(t, s, "claudio")
	if _, err := s.ClaimTask(task.ID, model.ClaimRequest{RunnerMachine: "pc", WorktreePath: "/w", Branch: "b",
		TmuxSession: "claude-task-1-x", Agent: "claude", Model: "opus", Effort: "medium"}); err != nil {
		t.Fatal(err)
	}
	agent, mdl, effort, err := s.taskLaunch(task.ID)
	if err != nil || agent != "claude" || mdl != "opus" || effort != "medium" {
		t.Fatalf("taskLaunch = %q %q %q, %v", agent, mdl, effort, err)
	}
}

func TestClaimWithoutAgentLeavesColumnsEmpty(t *testing.T) {
	s, _ := newStore(t)
	task := queuedTask(t, s, "claudio")
	if _, err := s.ClaimTask(task.ID, model.ClaimRequest{RunnerMachine: "pc", TmuxSession: "s"}); err != nil {
		t.Fatal(err)
	}
	agent, mdl, effort, err := s.taskLaunch(task.ID)
	if err != nil || agent != "" || mdl != "" || effort != "" {
		t.Fatalf("taskLaunch = %q %q %q, %v; an old runner sends none", agent, mdl, effort, err)
	}
}

func TestTaskColumnsMigrationIsIdempotent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "m.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	// Make it look like a database from before this change.
	for _, c := range []string{"agent", "model", "effort"} {
		if _, err := s.db.Exec(`ALTER TABLE tasks DROP COLUMN ` + c); err != nil {
			t.Fatal(err)
		}
	}
	s.Close()
	for i := 0; i < 2; i++ { // the first open adds them, the second must not fail
		s, err = Open(path)
		if err != nil {
			t.Fatalf("open #%d: %v", i+1, err)
		}
		cols, err := s.columns("tasks")
		if err != nil || !cols["agent"] || !cols["model"] || !cols["effort"] {
			t.Fatalf("open #%d: columns %v, %v", i+1, cols, err)
		}
		s.Close()
	}
}
