package store

import (
	"errors"
	"testing"
	"time"

	"claudio/internal/lifecycle"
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

// A document's pass mixes the document's tasks with the replacement of a draft. When that draft
// was held or edited meanwhile, nothing is applied and the same job runs again.
func TestADocumentPassIsRunAgainWhenItsDraftWasHeldOrEdited(t *testing.T) {
	for name, touch := range map[string]func(t *testing.T, s *Store, draft model.Task){
		"edited": func(t *testing.T, s *Store, draft model.Task) {
			if _, err := s.EditTask(draft.ID, model.UpdateTaskRequest{Prompt: ptr("new text")}); err != nil {
				t.Fatal(err)
			}
		},
		"held": func(t *testing.T, s *Store, draft model.Task) {
			fireAs(t, s, draft.ID, lifecycle.Hold, "phone")
		},
	} {
		t.Run(name, func(t *testing.T) {
			s, now := newStore(t)
			job, err := s.QueueOrchestrate("claudio", model.OrchestrateRequest{DocumentPath: "docs/superpowers/specs/x.md"})
			if err != nil {
				t.Fatal(err)
			}
			draft := addTask(t, s, model.CreateTaskRequest{Title: "mine", Prompt: "old text"})
			*now = now.Add(time.Second)
			startJob(t, s, job.ID)
			*now = now.Add(time.Second)
			touch(t, s, draft)
			pass := model.SuggestionsRequest{JobID: job.ID, ReplaceTaskID: &draft.ID,
				Project: &model.SuggestedProject{Title: "Voice sorting", SpecPath: job.DocumentPath},
				NewTasks: []model.SuggestedTask{{ClientID: "plan", Title: "Plan", Prompt: "plan it",
					Placement: &model.Placement{Mode: "independent", NewProjectTitle: "Voice sorting", Reason: "new"}}}}

			res, err := s.ApplySuggestions("claudio", pass)
			if err != nil || len(res.Tasks) != 0 || len(res.Projects) != 0 {
				t.Fatalf("%+v, %v", res, err)
			}
			if projects, err := s.ListProjects("claudio"); err != nil || len(projects) != 0 {
				t.Fatalf("projects %+v, %v", projects, err)
			}
			again, err := s.GetOrchestrateJob(job.ID)
			if err != nil || again.Status != model.OrchestrateQueued || again.ClaimedAt != nil || again.ClaimedBy != "" ||
				again.LeaseUntil != nil || again.DocumentPath != job.DocumentPath {
				t.Fatalf("job: %+v, %v", again, err)
			}
			if _, err := s.ApplySuggestions("claudio", pass); !errors.Is(err, ErrStalePass) {
				t.Fatalf("the result posted twice: %v", err)
			}

			*now = now.Add(time.Second)
			startJob(t, s, job.ID)
			pass.ReplaceTaskID = nil
			res, err = s.ApplySuggestions("claudio", pass)
			if err != nil || len(res.Tasks) == 0 || len(res.Projects) != 1 {
				t.Fatalf("second pass: %+v, %v", res, err)
			}
		})
	}
}

// A draft the orchestrator had given up on (say after a failed pass) still gets another pass
// when a pass skips it.
func TestASkippedDraftWaitsForAnotherPass(t *testing.T) {
	for _, name := range []string{"edited", "held"} {
		t.Run(name, func(t *testing.T) {
			s, now := newStore(t)
			draft, job := runningPass(t, s, now)
			if _, err := s.db.Exec(`UPDATE tasks SET orchestrator_needed=0, orchestrator_error='boom' WHERE id=?`, draft.ID); err != nil {
				t.Fatal(err)
			}
			if name == "held" {
				fireAs(t, s, draft.ID, lifecycle.Hold, "phone")
			} else if _, err := s.EditTask(draft.ID, model.UpdateTaskRequest{Prompt: ptr("new text")}); err != nil {
				t.Fatal(err)
			}
			if _, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{JobID: job.ID, ReplaceTaskID: &draft.ID,
				NewTasks: []model.SuggestedTask{{ClientID: "a", Title: "A", Prompt: "from the old text"}}}); err != nil {
				t.Fatal(err)
			}
			if got, _ := s.GetTask(draft.ID); !got.OrchestratorNeeded || got.OrchestratorError != "" {
				t.Fatalf("draft: %+v", got)
			}
			if name == "held" {
				fireAs(t, s, draft.ID, lifecycle.Release, "phone")
			}
			if next, err := s.NextOrchestrateJob(); err != nil || next == nil {
				t.Fatalf("no pass queued: %v", err)
			}
		})
	}
}
