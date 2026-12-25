package store

import (
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"claudio/internal/model"
)

func TestCreateTaskJoinsTheAppsQueuedJob(t *testing.T) {
	s, _ := newStore(t)
	for _, app := range []string{"claudio", "claudio", "mema"} {
		if _, err := s.CreateTask(model.CreateTaskRequest{App: app, Prompt: "go"}); err != nil {
			t.Fatal(err)
		}
	}
	jobs, err := s.ListOrchestrateJobs()
	if err != nil || len(jobs) != 2 {
		t.Fatalf("want one job per app, got %+v, %v", jobs, err)
	}
	for i, app := range []string{"claudio", "mema"} {
		if jobs[i].App != app || jobs[i].Status != model.OrchestrateQueued || jobs[i].Summary != placeTasksSummary {
			t.Fatalf("job %d: %+v", i, jobs[i])
		}
	}
}

func TestQueueOrchestrateJoinsOnlyWhenEmpty(t *testing.T) {
	s, _ := newStore(t)
	if _, err := s.QueueOrchestrate(" ", model.OrchestrateRequest{}); !errors.Is(err, ErrInvalidTask) {
		t.Fatalf("want ErrInvalidTask without an app, got %v", err)
	}
	s.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "go"})
	placed, _ := s.NextOrchestrateJob()
	rerun, err := s.QueueOrchestrate("claudio", model.OrchestrateRequest{})
	if err != nil || rerun.ID != placed.ID {
		t.Fatalf("an empty request should join job %d, got %+v, %v", placed.ID, rerun, err)
	}
	spec, err := s.QueueOrchestrate("claudio", model.OrchestrateRequest{DocumentPath: " docs/spec.md ", Summary: "approved"})
	if err != nil || spec.ID == placed.ID || spec.DocumentPath != "docs/spec.md" || spec.Status != model.OrchestrateQueued {
		t.Fatalf("a spec should get its own job, got %+v, %v", spec, err)
	}
}

func TestNextSkipsJobsWithNothingToPlace(t *testing.T) {
	s, _ := newStore(t)
	task, _ := s.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "go"})
	queued := model.TaskStatusQueued
	s.UpdateTask(task.ID, model.UpdateTaskRequest{Status: &queued}) // approved without the orchestrator
	if next, _ := s.NextOrchestrateJob(); next != nil {
		t.Fatalf("nothing left to place, got %+v", next)
	}
}

func TestApplySuggestionsFinishesTheJob(t *testing.T) {
	s, _ := newStore(t)
	s.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "go"})
	job, _ := s.NextOrchestrateJob()
	startJob(t, s, job.ID)
	_, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{
		JobID:    job.ID,
		NewTasks: []model.SuggestedTask{{ClientID: "a", Title: "A", Prompt: "do a"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	done, _ := s.GetOrchestrateJob(job.ID)
	if done.Status != model.OrchestrateDone || done.FinishedAt == nil {
		t.Fatalf("want done, got %+v", done)
	}
	if next, _ := s.NextOrchestrateJob(); next != nil {
		t.Fatalf("want nothing queued, got %+v", next)
	}

	failing, _ := s.QueueOrchestrate("claudio", model.OrchestrateRequest{Summary: "spec"})
	startJob(t, s, failing.ID)
	s.ApplySuggestions("claudio", model.SuggestionsRequest{JobID: failing.ID, Error: "agent failed"})
	failed, _ := s.GetOrchestrateJob(failing.ID)
	if failed.Status != model.OrchestrateFailed || failed.Error != "agent failed" {
		t.Fatalf("want failed, got %+v", failed)
	}
	if again, _ := s.FinishOrchestrateJob(failing.ID, ""); again.Status != model.OrchestrateFailed {
		t.Fatalf("a finished job must not change: %+v", again)
	}
	if _, err := s.FinishOrchestrateJob(999, ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
}

func TestOpenQueuesJobsForDraftsThatHaveNone(t *testing.T) {
	path := filepath.Join(t.TempDir(), "c.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	s.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "go"})
	// A database from before the queue: a waiting draft and no job.
	if _, err := s.db.Exec(`DELETE FROM orchestrate_jobs`); err != nil {
		t.Fatal(err)
	}
	s.Close()
	for i := 0; i < 2; i++ { // and again: no duplicate
		s, err = Open(path)
		if err != nil {
			t.Fatal(err)
		}
		jobs, _ := s.ListOrchestrateJobs()
		if len(jobs) != 1 || jobs[0].App != "claudio" || jobs[0].Status != model.OrchestrateQueued {
			t.Fatalf("open %d: %+v", i, jobs)
		}
		s.Close()
	}
}

func TestTaskAddedDuringAPassQueuesAnotherJob(t *testing.T) {
	s, _ := newStore(t)
	s.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "go"})
	claimed, err := s.ClaimOrchestrateJob("pc", time.Minute)
	if err != nil || claimed == nil {
		t.Fatalf("claim: %+v, %v", claimed, err)
	}
	// A running job does not take new tasks: its pass read the graph before they existed.
	if _, err := s.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "later"}); err != nil {
		t.Fatal(err)
	}
	next, _ := s.NextOrchestrateJob()
	if next == nil || next.ID == claimed.ID || next.App != "claudio" {
		t.Fatalf("want a second claudio job, got %+v", next)
	}
}

func TestClaimRunsOneJobAtATimeOldestFirst(t *testing.T) {
	s, now := newStore(t)
	a, _ := s.QueueOrchestrate("claudio", model.OrchestrateRequest{Summary: "a"})
	b, _ := s.QueueOrchestrate("mema", model.OrchestrateRequest{Summary: "b"})

	got, err := s.ClaimOrchestrateJob("pc", 10*time.Minute)
	if err != nil || got == nil || got.ID != a.ID || got.Status != model.OrchestrateRunning || got.ClaimedBy != "pc" {
		t.Fatalf("first claim: %+v, %v", got, err)
	}
	if got.ClaimedAt == nil || !got.ClaimedAt.Equal(*now) || got.LeaseUntil == nil || !got.LeaseUntil.Equal(now.Add(10*time.Minute)) {
		t.Fatalf("claim times: %+v", got)
	}
	if again, err := s.ClaimOrchestrateJob("mac", 10*time.Minute); err != nil || again != nil {
		t.Fatalf("a second job must wait while one runs, got %+v, %v", again, err)
	}
	done, err := s.FinishOrchestrateJob(a.ID, "")
	if err != nil || done.Status != model.OrchestrateDone || done.FinishedAt == nil || done.LeaseUntil != nil {
		t.Fatalf("finish: %+v, %v", done, err)
	}
	if next, err := s.ClaimOrchestrateJob("mac", 10*time.Minute); err != nil || next == nil || next.ID != b.ID {
		t.Fatalf("after finishing, want job %d, got %+v, %v", b.ID, next, err)
	}
	if _, err := s.FinishOrchestrateJob(999, ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
}

func TestClaimIsAtomicAcrossRunners(t *testing.T) {
	s, _ := newStore(t)
	for _, app := range []string{"a", "b", "c"} {
		s.QueueOrchestrate(app, model.OrchestrateRequest{Summary: "go"})
	}
	var wg sync.WaitGroup
	got := make(chan int64, 20)
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			job, err := s.ClaimOrchestrateJob("runner", time.Minute)
			if err != nil {
				t.Error(err)
				return
			}
			if job != nil {
				got <- job.ID
			}
		}()
	}
	wg.Wait()
	close(got)
	var ids []int64
	for id := range got {
		ids = append(ids, id)
	}
	if len(ids) != 1 {
		t.Fatalf("want exactly one claim among 20 runners, got %v", ids)
	}
}

func TestExpiredLeaseGoesBackToTheQueue(t *testing.T) {
	s, now := newStore(t)
	job, _ := s.QueueOrchestrate("claudio", model.OrchestrateRequest{Summary: "go"})
	if _, err := s.ClaimOrchestrateJob("dead", time.Minute); err != nil {
		t.Fatal(err)
	}
	load, _ := s.AgentLoad(4)
	if !load.Orchestrating {
		t.Fatalf("a live lease counts: %+v", load)
	}

	*now = now.Add(time.Minute) // the lease ends now
	load, _ = s.AgentLoad(4)
	if load.Orchestrating {
		t.Fatalf("an expired lease does not count: %+v", load)
	}
	jobs, _ := s.ListOrchestrateJobs()
	if len(jobs) != 1 || jobs[0].Status != model.OrchestrateQueued || jobs[0].ClaimedBy != "" || jobs[0].LeaseUntil != nil {
		t.Fatalf("want the job queued again, got %+v", jobs)
	}
	again, err := s.ClaimOrchestrateJob("alive", time.Minute)
	if err != nil || again == nil || again.ID != job.ID || again.ClaimedBy != "alive" {
		t.Fatalf("reclaim: %+v, %v", again, err)
	}

	// The first runner was only slow: its late result still ends the job.
	late, err := s.FinishOrchestrateJob(job.ID, "")
	if err != nil || late.Status != model.OrchestrateDone {
		t.Fatalf("late finish: %+v, %v", late, err)
	}
	if again, _ := s.FinishOrchestrateJob(job.ID, "boom"); again.Status != model.OrchestrateDone || again.Error != "" {
		t.Fatalf("a finished job must not change: %+v", again)
	}
}

func TestClaimDropsJobsWithNothingToPlace(t *testing.T) {
	s, _ := newStore(t)
	task, _ := s.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "go"})
	queued := model.TaskStatusQueued
	s.UpdateTask(task.ID, model.UpdateTaskRequest{Status: &queued}) // approved without the orchestrator
	if next, _ := s.NextOrchestrateJob(); next != nil {
		t.Fatalf("nothing left to place, got %+v", next)
	}
	if job, err := s.ClaimOrchestrateJob("pc", time.Minute); err != nil || job != nil {
		t.Fatalf("want no job, got %+v, %v", job, err)
	}
	if jobs, _ := s.ListOrchestrateJobs(); len(jobs) != 0 {
		t.Fatalf("the empty job should be gone, got %+v", jobs)
	}
}

func TestFinishedPassLeavesNothingQueued(t *testing.T) {
	s, _ := newStore(t)
	s.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "go"})
	job, _ := s.ClaimOrchestrateJob("pc", time.Minute)
	// The pass placed the task it suggests, so that task queues no job of its own.
	if _, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{
		JobID:    job.ID,
		NewTasks: []model.SuggestedTask{{ClientID: "a", Title: "A", Prompt: "do a"}},
	}); err != nil {
		t.Fatal(err)
	}
	if next, _ := s.NextOrchestrateJob(); next != nil {
		t.Fatalf("want nothing to claim, got %+v", next)
	}
	if again, _ := s.ClaimOrchestrateJob("pc", time.Minute); again != nil {
		t.Fatalf("want nothing to claim, got %+v", again)
	}
}

func TestFailedJobRetry(t *testing.T) {
	s, _ := newStore(t)
	draft, _ := s.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "go"})
	job, _ := s.ClaimOrchestrateJob("pc", time.Minute)
	if _, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{JobID: job.ID, Error: "agent failed"}); err != nil {
		t.Fatal(err)
	}
	failed, _ := s.GetOrchestrateJob(job.ID)
	if failed.Status != model.OrchestrateFailed || failed.Error != "agent failed" || failed.FinishedAt == nil {
		t.Fatalf("want failed, got %+v", failed)
	}

	retried, err := s.RetryOrchestrateJob(job.ID)
	if err != nil || retried.Status != model.OrchestrateQueued || retried.Error != "" || retried.FinishedAt != nil || retried.ClaimedBy != "" {
		t.Fatalf("retry: %+v, %v", retried, err)
	}
	if d, _ := s.GetTask(draft.ID); !d.OrchestratorNeeded || d.OrchestratorError != "" {
		t.Fatalf("the draft should wait for the orchestrator again: %+v", d)
	}
	if next, _ := s.NextOrchestrateJob(); next == nil || next.ID != job.ID {
		t.Fatalf("the retried job should be next, got %+v", next)
	}
	if _, err := s.RetryOrchestrateJob(job.ID); !errors.Is(err, ErrJobNotFailed) {
		t.Fatalf("want ErrJobNotFailed for a queued job, got %v", err)
	}
	if _, err := s.RetryOrchestrateJob(999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
}

func TestAgentLoadCountsRunningTasks(t *testing.T) {
	s, _ := newStore(t)
	queued := model.TaskStatusQueued
	for i, status := range []string{"running", "running", "completing", "queued"} {
		task, _ := s.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "go"})
		s.UpdateTask(task.ID, model.UpdateTaskRequest{Status: &queued})
		switch status {
		case "running":
			s.ClaimTask(task.ID, model.ClaimRequest{RunnerMachine: "pc"})
		case "completing":
			s.ClaimTask(task.ID, model.ClaimRequest{RunnerMachine: "pc"})
			s.CompleteTask(task.ID, "done")
		}
		if i == 0 { // waiting for an answer is still running
			s.Ask(model.AskRequest{
				Session: model.Session{ID: "s1", Machine: "pc", Cwd: "/c/claudio"}, TaskID: &task.ID,
				Questions: []model.QuestionInput{{Question: "Q?", Header: "Q", Options: []model.Option{{Label: "A"}, {Label: "B"}}}},
			})
		}
	}
	load, err := s.AgentLoad(3)
	if err != nil || load != (model.AgentLoad{Running: 2, Max: 3}) {
		t.Fatalf("load: %+v, %v", load, err)
	}
}

func TestRequeueRunnerJobsFreesOnlyThatRunnersJob(t *testing.T) {
	s, _ := newStore(t)
	job, _ := s.QueueOrchestrate("claudio", model.OrchestrateRequest{Summary: "go"})
	if _, err := s.ClaimOrchestrateJob("pc", time.Hour); err != nil {
		t.Fatal(err)
	}
	if out, err := s.RequeueRunnerJobs("mac"); err != nil || len(out) != 0 {
		t.Fatalf("another runner's job must stay claimed: %+v, %v", out, err)
	}
	if got, _ := s.GetOrchestrateJob(job.ID); got.Status != model.OrchestrateRunning || got.ClaimedBy != "pc" {
		t.Fatalf("still running on pc, got %+v", got)
	}
	out, err := s.RequeueRunnerJobs("pc")
	if err != nil || len(out) != 1 || out[0].ID != job.ID || out[0].Status != model.OrchestrateQueued ||
		out[0].ClaimedBy != "" || out[0].ClaimedAt != nil || out[0].LeaseUntil != nil {
		t.Fatalf("requeue: %+v, %v", out, err)
	}
	if again, err := s.ClaimOrchestrateJob("pc", time.Hour); err != nil || again == nil || again.ID != job.ID {
		t.Fatalf("reclaim: %+v, %v", again, err)
	}
}
