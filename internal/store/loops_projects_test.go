package store

import (
	"errors"
	"testing"
	"time"

	"claudio/internal/lifecycle"
	"claudio/internal/model"
)

func canJoin(t *testing.T, s *Store, projectID int64) bool {
	t.Helper()
	ok, err := s.canStillJoin(projectID)
	if err != nil {
		t.Fatal(err)
	}
	return ok
}

// claimJob starts the app's next orchestrator pass.
func claimJob(t *testing.T, s *Store, now *time.Time) model.OrchestrateJob {
	t.Helper()
	job, err := s.NextOrchestrateJob()
	if err != nil || job == nil {
		t.Fatalf("no job: %+v, %v", job, err)
	}
	*now = now.Add(time.Second)
	startJob(t, s, job.ID)
	*now = now.Add(time.Second)
	return *job
}

// clock gives a fixture's store a clock the test can move.
func clock(s *Store) *time.Time {
	now := s.Now()
	s.Now = func() time.Time { return now }
	return &now
}

func TestLoopRunProjectTakesNoNewTasks(t *testing.T) {
	s, _, caller := loopRunFixture(t)
	now := clock(s)
	run := mustTask(t, s, caller)
	if canJoin(t, s, *run.ProjectID) {
		t.Fatal("a loop run's project must not be joinable")
	}
	added, _ := addLoop(t, s, loopReq(caller, "a@1"))
	if !canJoin(t, s, *added.ProjectID) {
		t.Fatal("an add_loop_task project stays joinable")
	}

	// An explicit project_id goes to a linked follow-up project, which waits for approval.
	task, err := s.CreateTask(model.CreateTaskRequest{App: run.App, ProjectID: run.ProjectID, Prompt: "mine"})
	if err != nil {
		t.Fatal(err)
	}
	proj, err := s.GetProject(*task.ProjectID)
	if err != nil {
		t.Fatal(err)
	}
	if proj.ID == *run.ProjectID || proj.LinkedProjectID == nil || *proj.LinkedProjectID != *run.ProjectID ||
		proj.LoopID != nil || task.Status != model.TaskStatusDraft {
		t.Fatalf("task = %+v, project = %+v", task, proj)
	}

	// An edge drawn to the run task adopts nothing.
	loose := addTask(t, s, model.CreateTaskRequest{App: run.App})
	if _, _, err := s.AddUserDependency(loose.ID, model.AddDependencyRequest{DepKind: model.DepKindTask, DepID: caller}); err != nil {
		t.Fatal(err)
	}
	if got := mustTask(t, s, loose.ID).ProjectID; got != nil {
		t.Fatalf("adopted into project %d", *got)
	}

	// A pass that places work as a follow-up of the run starts a linked project.
	job := claimJob(t, s, now)
	res, err := s.ApplySuggestions(run.App, model.SuggestionsRequest{JobID: job.ID, NewTasks: []model.SuggestedTask{{
		ClientID: "a", Title: "A", Prompt: "a",
		Placement: &model.Placement{Mode: model.PlacementFollowUp, ProjectID: run.ProjectID, Reason: "r"}}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, got := range res.Tasks {
		if sameProject(got.ProjectID, run.ProjectID) {
			t.Fatalf("placed in the run's project: %+v", got)
		}
	}
}

func TestRevisionAddsNothingToALoopRunProject(t *testing.T) {
	for _, newTask := range []bool{false, true} {
		s, _, caller := loopRunFixture(t)
		now := clock(s)
		run := mustTask(t, s, caller)
		info := addTask(t, s, model.CreateTaskRequest{App: run.App, Prompt: "news"})
		job := claimJob(t, s, now)
		rev := model.ProjectRevision{ProjectID: *run.ProjectID, InfoTaskID: info.ID, Summary: "s",
			Cancels: []model.RevisionCancel{{TaskID: caller, Reason: "r"}}}
		if newTask {
			rev.Cancels, rev.NewTasks = nil, []model.RevisionTask{{ClientID: "n", Title: "N", Prompt: "n", Reason: "r"}}
		}
		_, err := s.ApplySuggestions(run.App, model.SuggestionsRequest{JobID: job.ID, Revision: &rev})
		if !errors.Is(err, ErrInvalidTask) {
			t.Fatalf("newTask=%v: err = %v, want ErrInvalidTask", newTask, err)
		}
		if got := mustTask(t, s, info.ID).ProjectID; got != nil {
			t.Fatalf("information task attached to project %d", *got)
		}
	}
}

func TestDeleteLoopUpdateCancelsUnstartedDeploy(t *testing.T) {
	for _, running := range []bool{false, true} {
		s, _, caller := loopRunFixture(t)
		first, _ := addLoop(t, s, loopReq(caller, "a@1"))
		if running {
			if _, err := s.ClaimTask(*first.TaskID, model.ClaimRequest{RunnerMachine: "pc", TmuxSession: "u1"}); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := s.DeleteTask(*first.TaskID); err != nil {
			t.Fatal(err)
		}
		if got := mustTask(t, s, *first.DeployTaskID).Status; got != model.TaskStatusCancelled {
			t.Fatalf("running=%v: deploy = %s, want cancelled", running, got)
		}
	}
}

func TestDeleteDoneLoopUpdateKeepsDeploy(t *testing.T) {
	s, _, caller := loopRunFixture(t)
	first, _ := addLoop(t, s, loopReq(caller, "a@1"))
	setStatus(t, s, *first.TaskID, model.TaskStatusDone)
	if _, err := s.DeleteTask(*first.TaskID); err != nil {
		t.Fatal(err)
	}
	if got := mustTask(t, s, *first.DeployTaskID).Status; got == model.TaskStatusCancelled {
		t.Fatal("merged work still needs shipping")
	}
}

func TestDeleteLoopUpdateUnblocksSibling(t *testing.T) {
	s, minor, major := siblingWaiting(t)
	if _, err := s.DeleteTask(*minor.TaskID); err != nil {
		t.Fatal(err)
	}
	if next, err := s.NextReadyTask(); err != nil || next == nil || next.ID != major {
		t.Fatalf("major must be ready: %+v, %v", next, err)
	}
}

// assertReplaced checks that the subject is still covered, by the replacement.
func assertReplaced(t *testing.T, s *Store, caller, replacement int64) {
	t.Helper()
	resp, _ := addLoop(t, s, loopReq(caller, "a@1"))
	if resp.Result != model.AddLoopTaskExists || resp.TaskID == nil || *resp.TaskID != replacement {
		t.Fatalf("resp = %+v, want exists #%d", resp, replacement)
	}
}

func TestPassReplacingALoopUpdateKeepsItsSubject(t *testing.T) {
	s, _, caller := loopRunFixture(t)
	now := clock(s)
	first, _ := addLoop(t, s, loopReq(caller, "a@1"))
	mustFire(t, s, *first.TaskID, lifecycle.MoveToDraft)
	addTask(t, s, model.CreateTaskRequest{App: "readitsoon"}) // queues a pass
	job := claimJob(t, s, now)
	res, err := s.ApplySuggestions("readitsoon", model.SuggestionsRequest{JobID: job.ID, ReplaceTaskID: first.TaskID,
		NewTasks: []model.SuggestedTask{{ClientID: "a", Title: "Better", Prompt: "better"}}})
	if err != nil || len(res.Tasks) == 0 {
		t.Fatalf("pass = %+v, %v", res, err)
	}
	assertReplaced(t, s, caller, res.Tasks[0].ID)
}

func TestRevisionReplacingALoopUpdateKeepsItsSubject(t *testing.T) {
	s, _, caller := loopRunFixture(t)
	first, _ := addLoop(t, s, loopReq(caller, "a@1"))
	mustFire(t, s, *first.TaskID, lifecycle.MoveToDraft)
	old := mustTask(t, s, *first.TaskID)
	var run *revisionRun
	err := s.inTx(func(tx *Store) error {
		var err error
		run, err = tx.applyRevision(model.ProjectRevision{ProjectID: *first.ProjectID, Summary: "s",
			Cancels:  []model.RevisionCancel{{TaskID: old.ID, Reason: "r"}},
			NewTasks: []model.RevisionTask{{ClientID: "n", Title: "Better", Prompt: "better", Reason: "r"}},
		}, map[int64]taskText{old.ID: {old.Title, old.Prompt}}, "because ", false)
		return err
	})
	if err != nil || len(run.tasks) == 0 {
		t.Fatalf("revision = %+v, %v", run, err)
	}
	assertReplaced(t, s, caller, run.tasks[0].ID)
}
