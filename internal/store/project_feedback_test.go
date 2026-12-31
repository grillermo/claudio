package store

import (
	"errors"
	"strings"
	"testing"
	"time"

	"claudio/internal/lifecycle"
	"claudio/internal/model"
)

func TestQueueProjectFeedback(t *testing.T) {
	s, _ := newStore(t)
	proj, err := s.CreateProject(model.CreateProjectRequest{App: "alpha", Title: "Search"})
	if err != nil {
		t.Fatal(err)
	}
	other, err := s.CreateProject(model.CreateProjectRequest{App: "alpha", Title: "Other"})
	if err != nil {
		t.Fatal(err)
	}

	if _, _, err := s.QueueProjectFeedback(proj.ID, model.ProjectFeedbackRequest{Text: "   "}); !errors.Is(err, ErrInvalidProject) {
		t.Fatalf("blank text: %v, want ErrInvalidProject", err)
	}
	if _, _, err := s.QueueProjectFeedback(9999, model.ProjectFeedbackRequest{Text: "hi"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing project: %v, want ErrNotFound", err)
	}

	job, created, err := s.QueueProjectFeedback(proj.ID, model.ProjectFeedbackRequest{
		Text:      "  Split the indexing task  ",
		ClientKey: "fb-1",
	})
	if err != nil || !created {
		t.Fatalf("queue: %v created=%v", err, created)
	}
	if job.App != "alpha" || job.ProjectID != proj.ID || job.Summary != "Split the indexing task" || job.Status != model.OrchestrateQueued {
		t.Fatalf("job: %+v", job)
	}

	// Exact retry returns the same job without creating a second one.
	again, created, err := s.QueueProjectFeedback(proj.ID, model.ProjectFeedbackRequest{
		Text:      "Split the indexing task",
		ClientKey: "fb-1",
	})
	if err != nil || created || again.ID != job.ID {
		t.Fatalf("retry: job=%+v created=%v err=%v", again, created, err)
	}

	// Reusing the key with different text or a different project is ErrKeyReused.
	reused, created, err := s.QueueProjectFeedback(proj.ID, model.ProjectFeedbackRequest{
		Text:      "Something else",
		ClientKey: "fb-1",
	})
	if !errors.Is(err, ErrKeyReused) || created || reused.ID != job.ID {
		t.Fatalf("reused text: job=%+v created=%v err=%v", reused, created, err)
	}
	reused, created, err = s.QueueProjectFeedback(other.ID, model.ProjectFeedbackRequest{
		Text:      "Split the indexing task",
		ClientKey: "fb-1",
	})
	if !errors.Is(err, ErrKeyReused) || created || reused.ID != job.ID {
		t.Fatalf("reused project: job=%+v created=%v err=%v", reused, created, err)
	}

	// An unrelated empty orchestrate_app call does not coalesce onto a project feedback job.
	plain, err := s.QueueOrchestrate("alpha", model.OrchestrateRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if plain.ID == job.ID {
		t.Fatalf("empty QueueOrchestrate coalesced onto project feedback job #%d", job.ID)
	}
}

func TestProjectFeedbackClaimCompatibilityAndNoPlaceTask(t *testing.T) {
	s, _ := newStore(t)
	proj, err := s.CreateProject(model.CreateProjectRequest{App: "alpha", Title: "Search"})
	if err != nil {
		t.Fatal(err)
	}
	// An unrelated unplaced draft waits in the same app.
	draft, err := s.CreateTask(model.CreateTaskRequest{App: "alpha", Title: "Unrelated", Prompt: "do something else"})
	if err != nil {
		t.Fatal(err)
	}
	// Drop the auto-queued place job by claiming and finishing it, or just test order.
	fb, _, err := s.QueueProjectFeedback(proj.ID, model.ProjectFeedbackRequest{Text: "Rewrite search"})
	if err != nil {
		t.Fatal(err)
	}
	// Claim the earlier place job first and finish it.
	placeJob, err := s.ClaimOrchestrateJob("pc", time.Hour)
	if err != nil || placeJob == nil || placeJob.ID == fb.ID {
		t.Fatalf("expected place job first, got %+v err=%v", placeJob, err)
	}
	if _, err := s.FinishOrchestrateJob(placeJob.ID, ""); err != nil {
		t.Fatal(err)
	}

	// An older runner (projectFeedback=false) must not claim the project feedback job.
	if old, err := s.ClaimOrchestrateJobFor("old-runner", time.Hour, JobSupport{Documents: true}); err != nil || old != nil {
		t.Fatalf("old runner claimed project feedback: %+v err=%v", old, err)
	}

	// A new runner claims it with PlaceTaskID == 0 (leaving the unrelated draft alone).
	got, err := s.ClaimOrchestrateJobFor("new-runner", time.Hour, supportsAll)
	if err != nil || got == nil || got.ID != fb.ID {
		t.Fatalf("new runner claim: %+v err=%v", got, err)
	}
	if got.PlaceTaskID != 0 {
		t.Errorf("PlaceTaskID = %d, want 0 (draft %d must not be claimed for placement)", got.PlaceTaskID, draft.ID)
	}
}

func TestProjectFeedbackRevisionLifecycle(t *testing.T) {
	s, _ := newStore(t)
	proj, err := s.CreateProject(model.CreateProjectRequest{App: "claudio", Title: "TV remote"})
	if err != nil {
		t.Fatal(err)
	}
	check, err := s.CreateTask(model.CreateTaskRequest{App: "claudio", ProjectID: &proj.ID, Title: "Check", Prompt: "check pyatv"})
	if err != nil {
		t.Fatal(err)
	}
	build, err := s.CreateTask(model.CreateTaskRequest{App: "claudio", ProjectID: &proj.ID, Title: "Build", Prompt: "build remote"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddDependency(build.ID, model.AddDependencyRequest{DepKind: model.DepKindTask, DepID: check.ID, Source: model.DepSourceOrchestrator}); err != nil {
		t.Fatal(err)
	}
	deploy, err := s.CreateTask(model.CreateTaskRequest{App: "claudio", ProjectID: &proj.ID, Kind: model.TaskKindDeploy, Title: "Deploy", Prompt: "deploy"})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.wireFinalTask(proj.ID, nil); err != nil {
		t.Fatal(err)
	}
	// An unrelated draft waits in the same app.
	unrelated, err := s.CreateTask(model.CreateTaskRequest{App: "claudio", Title: "Unrelated", Prompt: "keep me waiting"})
	if err != nil {
		t.Fatal(err)
	}
	// Clear the place job queued by unrelated so our feedback job is claimed next.
	if pj, _ := s.ClaimOrchestrateJob("pc", time.Hour); pj != nil {
		_, _ = s.FinishOrchestrateJob(pj.ID, "")
	}

	fbJob, _, err := s.QueueProjectFeedback(proj.ID, model.ProjectFeedbackRequest{Text: "Skip the check and add a pairing task"})
	if err != nil {
		t.Fatal(err)
	}
	claimed, err := s.ClaimOrchestrateJob("pc", time.Hour)
	if err != nil || claimed == nil || claimed.ID != fbJob.ID {
		t.Fatalf("claim: %+v err=%v", claimed, err)
	}

	rev := model.ProjectRevision{
		ProjectID: proj.ID,
		Summary:   "Skip the check and add pairing.",
		Edits:     []model.RevisionEdit{{TaskID: build.ID, Prompt: "build with pyatv", Reason: "feedback"}},
		Cancels:   []model.RevisionCancel{{TaskID: check.ID, Reason: "no longer needed"}},
		NewTasks:  []model.RevisionTask{{ClientID: "pair", Title: "Pair", Prompt: "pair device", Kind: model.TaskKindTask, Reason: "needed"}},
		AddEdges:  []model.SuggestedEdge{{FromKind: model.DepKindTask, FromClientID: "pair", ToID: build.ID, Reason: "needs pairing"}},
	}
	res, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{JobID: claimed.ID, Revision: &rev})
	if err != nil {
		t.Fatalf("ApplySuggestions: %v", err)
	}
	if res.Review == nil || !res.ReviewCreated || res.Review.TaskID != nil {
		t.Fatalf("review: %+v created=%v", res.Review, res.ReviewCreated)
	}
	fullV1, err := s.GetReview(res.Review.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(fullV1.Content, "Your feedback on the project") || strings.Contains(fullV1.Content, "#0") {
		t.Errorf("unexpected v1 document:\n%s", fullV1.Content)
	}
	// Unrelated draft still waits for the orchestrator.
	if u, _ := s.GetTask(unrelated.ID); !u.OrchestratorNeeded || u.OrchestratorError != "" {
		t.Errorf("unrelated draft was settled: %+v", u)
	}

	// Send feedback on the resulting review -> queues a new pass with ProjectID and RevisionReviewID.
	decided, err := s.DecideReview(fullV1.ID, model.ReviewDecision{
		Decision: model.ReviewDecisionChangesRequested,
		Note:     "Also rename Build to Build TV remote",
		Source:   model.ReviewSourceIOS,
	}, nil)
	if err != nil {
		t.Fatalf("DecideReview changes_requested: %v", err)
	}
	if decided.Status != model.ReviewStatusRevising || decided.Revision == nil || decided.Revision.JobID == 0 {
		t.Fatalf("decided: %+v", decided)
	}
	v2Job, err := s.ClaimOrchestrateJob("pc", time.Hour)
	if err != nil || v2Job == nil || v2Job.ID != decided.Revision.JobID {
		t.Fatalf("claim v2Job: %+v err=%v", v2Job, err)
	}
	if v2Job.ProjectID != proj.ID || v2Job.InfoTaskID != 0 || v2Job.RevisionReviewID != fullV1.ID {
		t.Fatalf("v2Job fields: %+v", v2Job)
	}

	rev.Edits[0].Title = "Build TV remote"
	res2, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{JobID: v2Job.ID, Revision: &rev})
	if err != nil {
		t.Fatalf("ApplySuggestions v2: %v", err)
	}
	if res2.Review == nil || res2.Review.PreviousReviewID == nil || *res2.Review.PreviousReviewID != fullV1.ID {
		t.Fatalf("v2 review: %+v", res2.Review)
	}

	// Approve v2 -> changes applied, deploy wired.
	if _, err := s.DecideReview(res2.Review.ID, model.ReviewDecision{
		Decision: model.ReviewDecisionApproved,
		Source:   model.ReviewSourceIOS,
	}, nil); err != nil {
		t.Fatalf("approve v2: %v", err)
	}
	if b, _ := s.GetTask(build.ID); b.Title != "Build TV remote" || b.Prompt != "build with pyatv" {
		t.Errorf("build not updated: %+v", b)
	}
	if c, _ := s.GetTask(check.ID); c.Status != model.TaskStatusCancelled {
		t.Errorf("check not cancelled: %+v", c)
	}
	if d, _ := s.GetTask(deploy.ID); d.Status != model.TaskStatusDraft {
		t.Errorf("deploy status: %+v", d)
	}
}

func TestProjectFeedbackClosedProjectAndFailureRetry(t *testing.T) {
	s, _ := newStore(t)
	proj, err := s.CreateProject(model.CreateProjectRequest{App: "claudio", Title: "Done work"})
	if err != nil {
		t.Fatal(err)
	}
	t1, err := s.CreateTask(model.CreateTaskRequest{App: "claudio", ProjectID: &proj.ID, Title: "Only task", Prompt: "do it"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ApproveProject(proj.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.fire(t1.ID, lifecycle.Claim, FireOpts{Actor: lifecycle.ActorRunner}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.fire(t1.ID, lifecycle.Complete, FireOpts{Actor: lifecycle.ActorAgent, Args: lifecycle.Args{Summary: "done"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.fire(t1.ID, lifecycle.Merged, FireOpts{Actor: lifecycle.ActorRunner}); err != nil {
		t.Fatal(err)
	}

	unrelated, err := s.CreateTask(model.CreateTaskRequest{App: "claudio", Title: "Unrelated", Prompt: "stay waiting"})
	if err != nil {
		t.Fatal(err)
	}
	if pj, _ := s.ClaimOrchestrateJob("pc", time.Hour); pj != nil {
		_, _ = s.FinishOrchestrateJob(pj.ID, "")
	}

	fbJob, _, err := s.QueueProjectFeedback(proj.ID, model.ProjectFeedbackRequest{Text: "Add dark mode"})
	if err != nil {
		t.Fatal(err)
	}
	claimed, err := s.ClaimOrchestrateJob("pc", time.Hour)
	if err != nil || claimed == nil || claimed.ID != fbJob.ID {
		t.Fatalf("claim: %+v err=%v", claimed, err)
	}

	// Proposing a revision on a done project is rejected, fails the job, and leaves unrelated drafts untouched.
	_, err = s.ApplySuggestions("claudio", model.SuggestionsRequest{
		JobID: claimed.ID,
		Revision: &model.ProjectRevision{
			ProjectID: proj.ID,
			Summary:   "Try to change done project",
			NewTasks:  []model.RevisionTask{{ClientID: "a", Title: "A", Prompt: "p", Kind: model.TaskKindTask, Reason: "r"}},
		},
	})
	if !errors.Is(err, ErrInvalidTask) {
		t.Fatalf("expected ErrInvalidTask for revision on done project, got %v", err)
	}

	// Failed job stays visible in ListOrchestrateJobs and unrelated draft was not marked failed.
	jobs, err := s.ListOrchestrateJobs()
	if err != nil {
		t.Fatal(err)
	}
	var found *model.OrchestrateJob
	for i := range jobs {
		if jobs[i].ID == fbJob.ID {
			found = &jobs[i]
		}
	}
	if found == nil || found.Status != model.OrchestrateFailed || found.Error == "" {
		t.Fatalf("failed job not visible: %+v", found)
	}
	if u, _ := s.GetTask(unrelated.ID); !u.OrchestratorNeeded || u.OrchestratorError != "" {
		t.Errorf("unrelated draft marked failed by project feedback pass: %+v", u)
	}

	// Retrying puts it back in queued with ProjectID intact.
	retried, err := s.RetryOrchestrateJob(fbJob.ID)
	if err != nil {
		t.Fatalf("RetryOrchestrateJob: %v", err)
	}
	if retried.Status != model.OrchestrateQueued || retried.ProjectID != proj.ID || retried.Error != "" {
		t.Fatalf("retried job: %+v", retried)
	}

	// Re-claim and submit follow-up work under normal placement rules.
	claimed, err = s.ClaimOrchestrateJob("pc", time.Hour)
	if err != nil || claimed == nil || claimed.ID != fbJob.ID {
		t.Fatalf("re-claim: %+v err=%v", claimed, err)
	}
	res, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{
		JobID: claimed.ID,
		NewTasks: []model.SuggestedTask{
			{
				ClientID: "dark", Title: "Add dark mode", Prompt: "implement dark mode", Kind: model.TaskKindTask,
				Placement: &model.Placement{Mode: model.PlacementFollowUp, NewProjectTitle: "Dark mode", LinkedProjectID: &proj.ID, Reason: "follow-up"},
			},
			{
				ClientID: "dep", Title: "Integrate, deploy and notify", Prompt: "deploy", Kind: model.TaskKindDeploy,
				Placement: &model.Placement{Mode: model.PlacementIndependent, NewProjectTitle: "Dark mode", Reason: "deploy"},
			},
		},
		Edges: []model.SuggestedEdge{
			{FromKind: model.DepKindTask, FromID: t1.ID, ToClientID: "dark", Reason: "follows done work"},
			{FromKind: model.DepKindTask, FromClientID: "dark", ToClientID: "dep", Reason: "deploy last"},
		},
	})
	if err != nil {
		t.Fatalf("follow-up ApplySuggestions: %v", err)
	}
	if len(res.Projects) != 1 || res.Projects[0].LinkedProjectID == nil || *res.Projects[0].LinkedProjectID != proj.ID {
		t.Fatalf("expected linked follow-up project, got %+v", res.Projects)
	}
	if u, _ := s.GetTask(unrelated.ID); !u.OrchestratorNeeded {
		t.Errorf("unrelated draft was settled by closed-project feedback pass: %+v", u)
	}
}
