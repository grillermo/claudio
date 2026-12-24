package store

import (
	"testing"
	"time"

	"claudio/internal/model"
)

// runningPass adds a draft and starts the orchestrator pass that reads it.
func runningPass(t *testing.T, s *Store, now *time.Time) (model.Task, model.OrchestrateJob) {
	t.Helper()
	draft := addTask(t, s, model.CreateTaskRequest{Title: "mine", Prompt: "old text"})
	job, err := s.NextOrchestrateJob()
	if err != nil || job == nil {
		t.Fatalf("job: %+v, %v", job, err)
	}
	*now = now.Add(time.Second)
	startJob(t, s, job.ID)
	*now = now.Add(time.Second)
	return draft, *job
}

// T9: a draft edited and released during a pass must not be replaced by tasks written from the
// old text. It waits for the next pass.
func TestAPassDoesNotReplaceADraftEditedMeanwhile(t *testing.T) {
	s, now := newStore(t)
	draft, job := runningPass(t, s, now)
	if _, err := s.EditTask(draft.ID, model.UpdateTaskRequest{Prompt: ptr("new text"), BaseRevision: draft.Revision}); err != nil {
		t.Fatal(err)
	}
	res, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{JobID: job.ID, ReplaceTaskID: &draft.ID,
		NewTasks: []model.SuggestedTask{{ClientID: "a", Title: "A", Prompt: "from the old text"}}})
	if err != nil || len(res.Tasks) != 0 {
		t.Fatalf("%+v, %v", res, err)
	}
	got, _ := s.GetTask(draft.ID)
	if got.Status != model.TaskStatusDraft || got.Prompt != "new text" || !got.OrchestratorNeeded {
		t.Fatalf("draft: %+v", got)
	}
	if next, _ := s.NextOrchestrateJob(); next == nil {
		t.Fatal("no pass was queued for the new text")
	}
}

// T10: the user's title wins over the pass's.
func TestAPassKeepsATitleTheUserSetMeanwhile(t *testing.T) {
	s, now := newStore(t)
	draft, job := runningPass(t, s, now)
	if _, err := s.EditTask(draft.ID, model.UpdateTaskRequest{Title: ptr("The user's title")}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{JobID: job.ID,
		Titles: map[int64]string{draft.ID: "The pass's title"}}); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetTask(draft.ID); got.Title != "The user's title" {
		t.Fatalf("title %q", got.Title)
	}
}
