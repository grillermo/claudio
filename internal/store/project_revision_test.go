package store

import (
	"errors"
	"strings"
	"testing"
	"time"

	"claudio/internal/lifecycle"
	"claudio/internal/model"
	"claudio/internal/review"
)

// revisionFixture is the user's example: a project whose first task checks something that a
// follow-up of its next draft reports as already proved.
type revisionFixture struct {
	s                          *Store
	now                        *time.Time
	proj                       model.Project
	check, build, deploy, info model.Task
	job                        model.OrchestrateJob // the running pass that read the follow-up
}

func newRevisionFixture(t *testing.T) *revisionFixture {
	t.Helper()
	s, now := newStore(t)
	f := &revisionFixture{s: s, now: now, proj: newProject(t, s, "claudio", "TV remote")}
	insert := func(title, prompt, kind string) model.Task {
		task, err := s.insertTask(model.CreateTaskRequest{App: "claudio", ProjectID: &f.proj.ID, Title: title, Prompt: prompt, Kind: kind}, false)
		if err != nil {
			t.Fatal(err)
		}
		return task
	}
	f.check = insert("Check pyatv", "Does pyatv work?", "")
	f.build = insert("Build the remote", "Build it if <pyatv> works.", "")
	f.deploy = insert("Deploy", "ship", model.TaskKindDeploy)
	if _, err := s.AddDependency(f.build.ID, model.AddDependencyRequest{DepKind: model.DepKindTask, DepID: f.check.ID}); err != nil {
		t.Fatal(err)
	}
	f.info = addTask(t, s, model.CreateTaskRequest{Title: "pyatv is proved", Prompt: "Another task proved pyatv works."})
	if _, _, err := s.AddUserDependency(f.info.ID, model.AddDependencyRequest{DepKind: model.DepKindTask, DepID: f.build.ID}); err != nil {
		t.Fatal(err)
	}
	f.job = f.startPass(t)
	return f
}

func (f *revisionFixture) startPass(t *testing.T) model.OrchestrateJob {
	t.Helper()
	job, err := f.s.NextOrchestrateJob()
	if err != nil || job == nil {
		t.Fatalf("no job: %+v, %v", job, err)
	}
	*f.now = f.now.Add(time.Second)
	startJob(t, f.s, job.ID)
	*f.now = f.now.Add(time.Second)
	return *job
}

func (f *revisionFixture) task(t *testing.T, id int64) model.Task {
	t.Helper()
	got, err := f.s.GetTask(id)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// revision cancels the check, rewrites the build and adds a task before it.
func (f *revisionFixture) revision() model.ProjectRevision {
	return model.ProjectRevision{
		ProjectID: f.proj.ID, InfoTaskID: f.info.ID, Summary: "pyatv is known to work.",
		Edits:    []model.RevisionEdit{{TaskID: f.build.ID, Title: "Build it with pyatv", Prompt: "Use pyatv.\n```radio\nq?\n- a\n- b\n```", Reason: "No need to check first."}},
		Cancels:  []model.RevisionCancel{{TaskID: f.check.ID, Reason: "Already proved."}},
		NewTasks: []model.RevisionTask{{ClientID: "pair", Title: "Pair the TV", Prompt: "Pair it.", Reason: "pyatv needs a pairing."}},
		AddEdges: []model.SuggestedEdge{{FromKind: model.DepKindTask, FromClientID: "pair", ToID: f.build.ID, Reason: "Needs the credentials."}},
	}
}

func (f *revisionFixture) apply(req model.ProjectRevision) (model.SuggestionsResult, error) {
	return f.s.ApplySuggestions("claudio", model.SuggestionsRequest{JobID: f.job.ID, Revision: &req})
}

func (f *revisionFixture) propose(t *testing.T) model.Review {
	t.Helper()
	res, err := f.apply(f.revision())
	if err != nil {
		t.Fatal(err)
	}
	if res.Review == nil || !res.ReviewCreated {
		t.Fatalf("no review: %+v", res)
	}
	r, err := f.s.GetReview(res.Review.ID)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func (f *revisionFixture) decide(t *testing.T, r model.Review, decision, note string) model.Review {
	t.Helper()
	got, err := f.s.DecideReview(r.ID, decide(decision, note), nil)
	if err != nil {
		t.Fatal(err)
	}
	if got.Revision == nil {
		t.Fatal("no outcome")
	}
	return got
}

func liveTasks(t *testing.T, s *Store) int {
	t.Helper()
	ts, err := s.ListTasks("", "")
	if err != nil {
		t.Fatal(err)
	}
	return len(ts)
}

func TestARevisionIsPublishedAndChangesNothing(t *testing.T) {
	f := newRevisionFixture(t)
	before := liveTasks(t, f.s)
	r := f.propose(t)
	if r.Status != model.ReviewStatusOpen || r.TaskID == nil || *r.TaskID != f.info.ID || r.Title != "Changes to TV remote" {
		t.Fatalf("review: %+v", r)
	}
	for _, want := range []string{"pyatv is known to work.", "Build it if <pyatv> works.", "Use pyatv.", "Build it with pyatv", "No need to check first.",
		"Already proved.", "Pair the TV", "pyatv needs a pairing.", "**now waits** for “Pair the TV” (new): Needs the credentials.", "**no longer waits** for"} {
		if !strings.Contains(r.Content, want) {
			t.Errorf("document lacks %q:\n%s", want, r.Content)
		}
	}
	if qs, err := review.Questions(r.Content); err != nil || len(qs) != 0 {
		t.Errorf("a task's text became a question of the review: %+v, %v", qs, err)
	}
	for _, old := range []model.Task{f.check, f.build} {
		if got := f.task(t, old.ID); got.Title != old.Title || got.Prompt != old.Prompt || got.Status != old.Status {
			t.Errorf("task changed: %+v", got)
		}
	}
	if n := liveTasks(t, f.s); n != before {
		t.Errorf("%d tasks, had %d", n, before)
	}
	if w := waitsOn(t, f.s, f.build.ID); len(w) != 1 {
		t.Errorf("build waits on %v", w)
	}
	if job, _ := f.s.GetOrchestrateJob(f.job.ID); job.Status != model.OrchestrateDone {
		t.Errorf("job: %+v", job)
	}
	if next, _ := f.s.NextOrchestrateJob(); next != nil {
		t.Errorf("another pass was queued: %+v", next)
	}
}

func TestTheInformationTaskCannotBeApprovedWhileTheReviewIsOpen(t *testing.T) {
	f := newRevisionFixture(t)
	if _, err := f.s.db.Exec(`UPDATE projects SET approved=1 WHERE id=?`, f.proj.ID); err != nil {
		t.Fatal(err)
	}
	r := f.propose(t) // settleDrafts approves the drafts of an approved project
	info := f.task(t, f.info.ID)
	if info.Status != model.TaskStatusDraft || info.NeedsApproval || info.RevisionReviewID == nil || *info.RevisionReviewID != r.ID {
		t.Fatalf("info: %+v", info)
	}
	for _, a := range info.Actions {
		if a.Trigger == string(lifecycle.Approve) {
			t.Error("approve is offered")
		}
	}
	if _, err := f.s.Fire(f.info.ID, lifecycle.Approve, FireOpts{}); !errors.Is(err, ErrTransitionRefused) || !strings.Contains(err.Error(), "review #") {
		t.Errorf("approve: %v", err)
	}
	if _, err := f.s.ApproveProject(f.proj.ID); err != nil {
		t.Fatal(err)
	}
	// An ordinary document linked to the same task must not queue it either.
	req := reviewReq("a.md", "text")
	req.TaskID = &f.info.ID
	if _, err := f.s.DecideReview(mustCreate(t, f.s, req).ID, decide(model.ReviewDecisionApproved, ""), nil); err != nil {
		t.Fatal(err)
	}
	if got := f.task(t, f.info.ID); got.Status != model.TaskStatusDraft {
		t.Errorf("info is %s", got.Status)
	}
	if got := f.task(t, f.build.ID); got.Status != model.TaskStatusQueued {
		t.Errorf("the project's other drafts are approved: build is %s", got.Status)
	}
}

func TestApprovingARevisionAppliesIt(t *testing.T) {
	for _, note := range []string{"", "go"} {
		f := newRevisionFixture(t)
		r := f.propose(t)
		got := f.decide(t, r, model.ReviewDecisionApproved, note)
		if got.Status != model.ReviewStatusDecided || len(got.Revision.Skipped) != 0 || len(got.Revision.Tasks) != 1 {
			t.Fatalf("outcome: %+v %+v", got, got.Revision)
		}
		added := got.Revision.Tasks[0]
		if added.Title != "Pair the TV" || !sameProject(added.ProjectID, &f.proj.ID) || added.Status != model.TaskStatusDraft {
			t.Errorf("added: %+v", added)
		}
		build := f.task(t, f.build.ID)
		if build.Title != "Build it with pyatv" || !strings.HasPrefix(build.Prompt, "Use pyatv.") || build.Status != model.TaskStatusDraft {
			t.Errorf("build: %+v", build)
		}
		if c := f.task(t, f.check.ID); c.Status != model.TaskStatusCancelled {
			t.Errorf("check is %s", c.Status)
		}
		if i := f.task(t, f.info.ID); i.Status != model.TaskStatusCancelled {
			t.Errorf("info is %s", i.Status)
		}
		if w := waitsOn(t, f.s, f.build.ID); len(w) != 1 || w[added.ID] == "" {
			t.Errorf("build waits on %v", w)
		}
		checkFinalTask(t, f.s, f.proj.ID, f.build.ID, added.ID)
		if next, _ := f.s.NextOrchestrateJob(); next != nil {
			t.Errorf("approving queued an orchestrator pass: %+v", next)
		}
	}
}

func TestARevisionOfAnApprovedProjectQueuesItsNewTasks(t *testing.T) {
	f := newRevisionFixture(t)
	r := f.propose(t)
	if _, err := f.s.ApproveProject(f.proj.ID); err != nil {
		t.Fatal(err)
	}
	got := f.decide(t, r, model.ReviewDecisionApproved, "")
	if got.Revision.Tasks[0].Status != model.TaskStatusQueued || f.task(t, f.build.ID).Status != model.TaskStatusQueued {
		t.Fatalf("not queued: %+v", got.Revision.Tasks)
	}
	if next, err := f.s.NextReadyTask(); err != nil || next == nil || next.ID != got.Revision.Tasks[0].ID {
		t.Fatalf("next ready: %+v, %v", next, err)
	}
}

func TestStartedAndEditedTasksAreSkippedAndReported(t *testing.T) {
	f := newRevisionFixture(t)
	r := f.propose(t)
	setStatus(t, f.s, f.check.ID, model.TaskStatusRunning)
	if _, err := f.s.EditTask(f.build.ID, model.UpdateTaskRequest{Prompt: ptr("mine")}); err != nil {
		t.Fatal(err)
	}
	got := f.decide(t, r, model.ReviewDecisionApproved, "")
	if len(got.Revision.Skipped) != 3 || len(got.Revision.Tasks) != 1 { // the edit, the cancel and the edge into build
		t.Fatalf("outcome: %+v", got.Revision)
	}
	all := strings.Join(got.Revision.Skipped, "\n")
	for _, want := range []string{"has started", "edited after this was proposed"} {
		if !strings.Contains(all, want) {
			t.Errorf("report lacks %q: %s", want, all)
		}
	}
	if !strings.HasPrefix(got.Content, r.Content) || !strings.Contains(got.Content, "Skipped when you approved this") {
		t.Errorf("the document does not report them:\n%s", got.Content)
	}
	if b := f.task(t, f.build.ID); b.Prompt != "mine" || b.Title != f.build.Title {
		t.Errorf("build was forced: %+v", b)
	}
	if c := f.task(t, f.check.ID); c.Status != model.TaskStatusRunning {
		t.Errorf("check is %s", c.Status)
	}
	w := waitsOn(t, f.s, f.build.ID)
	if _, ok := w[f.check.ID]; !ok || len(w) != 1 {
		t.Errorf("build waits on %v, want only the check", w)
	}
	if i := f.task(t, f.info.ID); i.Status != model.TaskStatusCancelled {
		t.Errorf("info is %s", i.Status)
	}
	checkFinalTask(t, f.s, f.proj.ID, f.check.ID, f.build.ID, got.Revision.Tasks[0].ID)
}

func TestTheInformationTaskStaysWhenNothingIsAppliedOrItWasEdited(t *testing.T) {
	t.Run("nothing applied", func(t *testing.T) {
		f := newRevisionFixture(t)
		rev := f.revision()
		rev.Edits, rev.NewTasks, rev.AddEdges = nil, nil, nil
		res, err := f.apply(rev)
		if err != nil {
			t.Fatal(err)
		}
		setStatus(t, f.s, f.check.ID, model.TaskStatusRunning)
		got := f.decide(t, *res.Review, model.ReviewDecisionApproved, "")
		if i := f.task(t, f.info.ID); i.Status != model.TaskStatusDraft || !i.NeedsApproval || len(got.Revision.Skipped) != 2 {
			t.Errorf("info %+v, %+v", i, got.Revision)
		}
	})
	t.Run("edited", func(t *testing.T) {
		f := newRevisionFixture(t)
		r := f.propose(t)
		if _, err := f.s.EditTask(f.info.ID, model.UpdateTaskRequest{Prompt: ptr("more news")}); err != nil {
			t.Fatal(err)
		}
		got := f.decide(t, r, model.ReviewDecisionApproved, "")
		if i := f.task(t, f.info.ID); i.Status != model.TaskStatusDraft || len(got.Revision.Skipped) != 1 || len(got.Revision.Tasks) != 1 {
			t.Errorf("info %+v, %+v", i, got.Revision)
		}
	})
	t.Run("project deleted", func(t *testing.T) {
		f := newRevisionFixture(t)
		r := f.propose(t)
		if _, err := f.s.DeleteProject(f.proj.ID); err != nil {
			t.Fatal(err)
		}
		got := f.decide(t, r, model.ReviewDecisionApproved, "")
		if i := f.task(t, f.info.ID); i.Status != model.TaskStatusDraft || len(got.Revision.Skipped) != 1 {
			t.Errorf("info %+v, %+v", i, got.Revision)
		}
	})
}

func TestNothingIsAddedOnceTheDeployTaskStarted(t *testing.T) {
	f := newRevisionFixture(t)
	r := f.propose(t)
	setStatus(t, f.s, f.deploy.ID, model.TaskStatusRunning)
	got := f.decide(t, r, model.ReviewDecisionApproved, "")
	if len(got.Revision.Tasks) != 0 || len(got.Revision.Skipped) != 1 || !strings.Contains(got.Revision.Skipped[0], "Pair the TV") {
		t.Fatalf("outcome: %+v", got.Revision)
	}
}

func TestRejectingARevisionLeavesAnOrdinaryDraft(t *testing.T) {
	f := newRevisionFixture(t)
	r := f.propose(t)
	before := liveTasks(t, f.s)
	f.decide(t, r, model.ReviewDecisionRejected, "no")
	info := f.task(t, f.info.ID)
	if info.Status != model.TaskStatusDraft || !info.NeedsApproval || info.RevisionReviewID != nil || info.ApprovalStatus != "" {
		t.Fatalf("info: %+v", info)
	}
	if b := f.task(t, f.build.ID); b.Prompt != f.build.Prompt || liveTasks(t, f.s) != before {
		t.Errorf("the project changed: %+v", b)
	}
	if next, _ := f.s.NextOrchestrateJob(); next != nil {
		t.Errorf("a pass was queued: %+v", next)
	}
	if _, err := f.s.Fire(f.info.ID, lifecycle.Approve, FireOpts{}); err != nil {
		t.Errorf("approve afterwards: %v", err)
	}
}

func TestChangesRequestedQueuesAPassThatProposesAgain(t *testing.T) {
	f := newRevisionFixture(t)
	v1 := f.propose(t)
	before := liveTasks(t, f.s)
	got := f.decide(t, v1, model.ReviewDecisionChangesRequested, "keep the check")
	if got.Status != model.ReviewStatusRevising || got.RevisionTaskID != nil || liveTasks(t, f.s) != before {
		t.Fatalf("review: %+v", got)
	}
	f.job = f.startPass(t)
	if f.job.ID != got.Revision.JobID || f.job.AttachesDocument() { // an old runner would implement a document
		t.Fatalf("job: %+v", f.job)
	}
	for _, want := range []string{"keep the check", `"client_id":"pair"`, "info_task_id"} {
		if !strings.Contains(f.job.Summary, want) {
			t.Errorf("summary lacks %q: %s", want, f.job.Summary)
		}
	}
	if i := f.task(t, f.info.ID); i.RevisionReviewID == nil {
		t.Error("the information task is free while its pass runs")
	}
	rev := f.revision()
	rev.Cancels = nil
	res, err := f.apply(rev)
	if err != nil {
		t.Fatal(err)
	}
	if res.Review.Version != 2 || res.Review.DiffSummary == "" || res.ClosedReview != nil {
		t.Fatalf("v2: %+v", res.Review)
	}
	if old, _ := f.s.GetReview(v1.ID); old.Status != model.ReviewStatusSuperseded {
		t.Errorf("v1 is %s", old.Status)
	}
	f.decide(t, *res.Review, model.ReviewDecisionApproved, "")
	if c := f.task(t, f.check.ID); c.Status != model.TaskStatusDraft {
		t.Errorf("check is %s", c.Status)
	}
}

func TestAFeedbackPassWithoutAProposalFreesTheInformationTask(t *testing.T) {
	for name, req := range map[string]model.SuggestionsRequest{"nothing proposed": {}, "failed": {Error: "boom"}} {
		t.Run(name, func(t *testing.T) {
			f := newRevisionFixture(t)
			r := f.propose(t)
			f.decide(t, r, model.ReviewDecisionChangesRequested, "do it as a task")
			f.job = f.startPass(t)
			req.JobID = f.job.ID
			res, err := f.s.ApplySuggestions("claudio", req)
			if err != nil {
				t.Fatal(err)
			}
			if i := f.task(t, f.info.ID); i.RevisionReviewID != nil || !i.NeedsApproval {
				t.Errorf("info: %+v", i)
			}
			if req.Error == "" && (res.ClosedReview == nil || res.ClosedReview.Status != model.ReviewStatusDecided) {
				t.Errorf("review not closed: %+v", res.ClosedReview)
			}
		})
	}
}

func TestInvalidRevisionsFailThePassAndPublishNothing(t *testing.T) {
	for name, change := range map[string]func(*testing.T, *revisionFixture, *model.ProjectRevision){
		"no summary":      func(_ *testing.T, _ *revisionFixture, r *model.ProjectRevision) { r.Summary = " " },
		"no reason":       func(_ *testing.T, _ *revisionFixture, r *model.ProjectRevision) { r.Cancels[0].Reason = "" },
		"unknown project": func(_ *testing.T, _ *revisionFixture, r *model.ProjectRevision) { r.ProjectID = 999 },
		"unknown task":    func(_ *testing.T, _ *revisionFixture, r *model.ProjectRevision) { r.Cancels[0].TaskID = 999 },
		"edits the information task": func(_ *testing.T, f *revisionFixture, r *model.ProjectRevision) {
			r.Edits[0].TaskID = f.info.ID
		},
		"edit without a change": func(_ *testing.T, f *revisionFixture, r *model.ProjectRevision) {
			r.Edits[0].Title, r.Edits[0].Prompt = f.build.Title, ""
		},
		"started task": func(t *testing.T, f *revisionFixture, _ *model.ProjectRevision) {
			setStatus(t, f.s, f.check.ID, model.TaskStatusRunning)
		},
		"started edge target": func(t *testing.T, f *revisionFixture, r *model.ProjectRevision) {
			r.Edits, r.Cancels = nil, nil
			setStatus(t, f.s, f.build.ID, model.TaskStatusDone)
		},
		"task of another project": func(t *testing.T, f *revisionFixture, r *model.ProjectRevision) {
			other := newProject(t, f.s, "claudio", "Other")
			task := addTask(t, f.s, model.CreateTaskRequest{ProjectID: &other.ID})
			r.Cancels[0].TaskID = task.ID
		},
		"project of another app": func(t *testing.T, f *revisionFixture, r *model.ProjectRevision) {
			r.ProjectID = newProject(t, f.s, "mema", "Other").ID
		},
		"cycle": func(_ *testing.T, f *revisionFixture, r *model.ProjectRevision) {
			r.AddEdges = append(r.AddEdges, model.SuggestedEdge{FromID: f.build.ID, ToClientID: "pair", Reason: "round"})
		},
		"second deploy": func(_ *testing.T, _ *revisionFixture, r *model.ProjectRevision) {
			r.NewTasks[0].Kind = model.TaskKindDeploy
		},
		"missing edge": func(_ *testing.T, f *revisionFixture, r *model.ProjectRevision) {
			r.RemoveEdges = []model.SuggestedEdge{{FromID: f.build.ID, ToID: f.check.ID, Reason: "x"}}
		},
		"deploy edge": func(_ *testing.T, f *revisionFixture, r *model.ProjectRevision) {
			r.RemoveEdges = []model.SuggestedEdge{{FromID: f.build.ID, ToID: f.deploy.ID, Reason: "x"}}
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newRevisionFixture(t)
			rev := f.revision()
			change(t, f, &rev)
			before := liveTasks(t, f.s)
			if _, err := f.apply(rev); !errors.Is(err, ErrInvalidTask) {
				t.Fatalf("err = %v, want ErrInvalidTask", err)
			}
			if rs, _ := f.s.ListReviews("", 10); len(rs) != 0 || liveTasks(t, f.s) != before {
				t.Errorf("left behind: %+v", rs)
			}
			if job, _ := f.s.GetOrchestrateJob(f.job.ID); job.Status != model.OrchestrateFailed {
				t.Errorf("job: %+v", job)
			}
		})
	}
}

func TestARevisionWrittenFromOldTextsRunsAgain(t *testing.T) {
	for _, info := range []bool{true, false} {
		f := newRevisionFixture(t)
		id := f.build.ID
		if info {
			id = f.info.ID
		}
		if _, err := f.s.EditTask(id, model.UpdateTaskRequest{Prompt: ptr("newer")}); err != nil {
			t.Fatal(err)
		}
		res, err := f.apply(f.revision())
		if err != nil || res.Review != nil {
			t.Fatalf("%+v, %v", res, err)
		}
		if next, _ := f.s.NextOrchestrateJob(); next == nil || next.ID != f.job.ID {
			t.Errorf("the pass does not run again: %+v", next)
		}
	}
}

func TestAnOpenProposalStandsWhenAPassProposesAgain(t *testing.T) {
	f := newRevisionFixture(t)
	first := f.propose(t)
	addTask(t, f.s, model.CreateTaskRequest{Title: "unrelated"})
	f.job = f.startPass(t)
	res, err := f.apply(f.revision())
	if err != nil || res.ReviewCreated || res.Review == nil || res.Review.ID != first.ID {
		t.Fatalf("%+v, %v", res, err)
	}
	if next, _ := f.s.NextOrchestrateJob(); next != nil {
		t.Errorf("passes never end: %+v", next)
	}
}

func TestAPassMayNotReplaceTheInformationTask(t *testing.T) {
	f := newRevisionFixture(t)
	r := f.propose(t)
	replace := func() error {
		_, err := f.s.ApplySuggestions("claudio", model.SuggestionsRequest{JobID: f.job.ID, ReplaceTaskID: &f.info.ID,
			NewTasks: []model.SuggestedTask{{ClientID: "a", Title: "A", Prompt: "a"}}})
		return err
	}
	addTask(t, f.s, model.CreateTaskRequest{Title: "unrelated"})
	f.job = f.startPass(t)
	if err := replace(); !errors.Is(err, ErrInvalidTask) {
		t.Fatalf("err = %v", err)
	}
	// The pass that got the user's feedback may: that is how an old runner answers it.
	f.decide(t, r, model.ReviewDecisionChangesRequested, "make it a task")
	f.job = f.startPass(t)
	if err := replace(); err != nil {
		t.Fatal(err)
	}
}

func TestAnUnplacedInformationTaskJoinsTheProject(t *testing.T) {
	f := newRevisionFixture(t)
	f.info = addTask(t, f.s, model.CreateTaskRequest{Title: "news", Prompt: "news"})
	rev := f.revision()
	if _, err := f.apply(rev); err != nil {
		t.Fatal(err)
	}
	if i := f.task(t, f.info.ID); !sameProject(i.ProjectID, &f.proj.ID) || i.OrchestratorNeeded {
		t.Errorf("info: %+v", i)
	}
	if w := waitsOn(t, f.s, f.deploy.ID); w[f.info.ID] == "" {
		t.Errorf("the deploy task does not wait for the decision: %v", w)
	}
}

func TestOnlyAPassPublishesTheNextVersionOfARevision(t *testing.T) {
	f := newRevisionFixture(t)
	r := f.propose(t)
	req := reviewReq("", "other")
	req.PreviousReviewID = &r.ID
	if _, _, err := f.s.CreateReview(req); !errors.Is(err, ErrInvalidReview) {
		t.Fatalf("err = %v", err)
	}
}

func TestTheFeedbackJobNamesTheInformationTask(t *testing.T) {
	f := newRevisionFixture(t)
	if f.job.InfoTaskID != 0 {
		t.Errorf("an ordinary job names task %d", f.job.InfoTaskID)
	}
	f.decide(t, f.propose(t), model.ReviewDecisionChangesRequested, "smaller")
	if job := f.startPass(t); job.InfoTaskID != f.info.ID {
		t.Errorf("job: %+v", job)
	}
}

// A draft the pass left for a later one keeps waiting, in a project or not, and gets a pass. When
// the pass fails it is told so, like the others.
func TestDraftsLeftForALaterPassKeepWaiting(t *testing.T) {
	for _, failed := range []bool{false, true} {
		f := newRevisionFixture(t)
		req := model.SuggestionsRequest{JobID: f.job.ID, WaitingTaskIDs: []int64{f.info.ID}}
		if failed {
			req.Error = "boom"
		}
		if _, err := f.s.ApplySuggestions("claudio", req); err != nil {
			t.Fatal(err)
		}
		next, err := f.s.NextOrchestrateJob()
		if err != nil {
			t.Fatal(err)
		}
		if info := f.task(t, f.info.ID); info.OrchestratorNeeded == failed || (next == nil) != failed {
			t.Errorf("failed %v: needed %v, next job %+v", failed, info.OrchestratorNeeded, next)
		}
	}
}
