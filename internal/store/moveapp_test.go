package store

import (
	"errors"
	"slices"
	"testing"
	"time"

	"claudio/internal/apppicker"
	"claudio/internal/lifecycle"
	"claudio/internal/model"
)

func moveTo(t *testing.T, s *Store, id int64, app string) (model.Task, MoveEffects) {
	t.Helper()
	got, effects, err := s.EditTaskEffects(id, model.UpdateTaskRequest{App: &app})
	if err != nil {
		t.Fatalf("move %d to %s: %v", id, app, err)
	}
	return got, effects
}

// finishJobs ends every queued or running job, so a test sees only the jobs that follow.
func finishJobs(t *testing.T, s *Store) {
	t.Helper()
	if _, err := s.db.Exec(`UPDATE orchestrate_jobs SET status='done'`); err != nil {
		t.Fatal(err)
	}
}

func wantNextJob(t *testing.T, s *Store, app string) model.OrchestrateJob {
	t.Helper()
	job, err := s.NextOrchestrateJob()
	if err != nil {
		t.Fatal(err)
	}
	if job == nil {
		if app != "" {
			t.Fatalf("no pass is queued, want one for %s", app)
		}
		return model.OrchestrateJob{}
	}
	if job.App != app {
		t.Fatalf("next pass is for %q, want %q", job.App, app)
	}
	return *job
}

func TestMovingADraftQueuesThePassOfTheNewApp(t *testing.T) {
	s, _ := newStore(t)
	draft := addTask(t, s, model.CreateTaskRequest{Prompt: "go"})
	got, _ := moveTo(t, s, draft.ID, " mema ")
	if got.App != "mema" || got.Status != model.TaskStatusDraft || !got.Unplaced() || got.Revision <= draft.Revision {
		t.Fatalf("moved: %+v", got)
	}
	wantNextJob(t, s, "mema") // the old app's job has nothing left to place
}

func TestMovingAHeldDraftQueuesThePassOnRelease(t *testing.T) {
	for _, how := range []string{"released", "expired"} {
		t.Run(how, func(t *testing.T) {
			s, now := newStore(t)
			draft := addTask(t, s, model.CreateTaskRequest{Prompt: "go"})
			fireAs(t, s, draft.ID, lifecycle.Hold, "phone")
			got, _ := moveTo(t, s, draft.ID, "mema")
			if got.Status != model.TaskStatusOnHold || got.App != "mema" || got.HoldUntil == nil {
				t.Fatalf("moved: %+v", got)
			}
			wantNextJob(t, s, "")
			if how == "released" {
				fireAs(t, s, draft.ID, lifecycle.Release, "phone")
			} else {
				*now = now.Add(2 * model.DefaultHoldLease)
				if out, err := s.ReleaseExpiredHolds(); err != nil || len(out) != 1 {
					t.Fatalf("%+v, %v", out, err)
				}
			}
			wantNextJob(t, s, "mema")
		})
	}
}

func TestMoveNormalizesAndValidatesTheApp(t *testing.T) {
	s, _ := newStore(t)
	draft := addTask(t, s, model.CreateTaskRequest{Prompt: "go"})
	if got, _ := moveTo(t, s, draft.ID, "new-app"); got.App != apppicker.NewAppName {
		t.Fatalf("app %q", got.App)
	}
	if _, err := s.EditTask(draft.ID, model.UpdateTaskRequest{App: ptr("  ")}); !errors.Is(err, ErrInvalidTask) {
		t.Fatalf("blank app: %v", err)
	}
}

func TestOnlyAnUnplacedDraftCanMove(t *testing.T) {
	s, _ := newStore(t)
	p := newProject(t, s, "claudio", "P")
	tasks := map[string]int64{}
	add := func(name string, req model.CreateTaskRequest, set string) {
		task := addTask(t, s, req)
		if set != "" {
			if _, err := s.db.Exec(`UPDATE tasks SET `+set+` WHERE id=?`, task.ID); err != nil {
				t.Fatal(err)
			}
		}
		tasks[name] = task.ID
	}
	add("placed", model.CreateTaskRequest{ProjectID: &p.ID}, "")
	add("seen by a pass", model.CreateTaskRequest{}, "orchestrator_needed=0")
	add("held from queued", model.CreateTaskRequest{}, "status='on_hold', prev_status='queued'")
	for _, status := range []string{"queued", "running", "completing", "needs_review", "done", "cancelled"} {
		add(status, model.CreateTaskRequest{}, "status='"+status+"'")
	}
	for name, id := range tasks {
		before, _ := s.GetTask(id)
		// The title goes with the app: neither may be saved.
		if _, err := s.EditTask(id, model.UpdateTaskRequest{App: ptr("mema"), Title: ptr(before.Title)}); !errors.Is(err, ErrAppLocked) {
			t.Errorf("%s: want ErrAppLocked, got %v", name, err)
		}
		if after, _ := s.GetTask(id); after.App != "claudio" || after.Revision != before.Revision {
			t.Errorf("%s changed: %+v", name, after)
		}
		if _, err := s.EditTask(id, model.UpdateTaskRequest{App: ptr("claudio")}); err != nil {
			t.Errorf("%s: its own app is no change: %v", name, err)
		}
	}
}

func TestMoveFollowsTheRevisionRules(t *testing.T) {
	s, _ := newStore(t)
	draft := addTask(t, s, model.CreateTaskRequest{Prompt: "go"})
	if _, err := s.EditTask(draft.ID, model.UpdateTaskRequest{Title: ptr("from the Mac")}); err != nil {
		t.Fatal(err)
	}
	// Someone else's title does not conflict with a new app.
	got, err := s.EditTask(draft.ID, model.UpdateTaskRequest{App: ptr("mema"), BaseRevision: draft.Revision})
	if err != nil || got.App != "mema" || got.Title != "from the Mac" {
		t.Fatalf("%+v, %v", got, err)
	}
	_, err = s.EditTask(draft.ID, model.UpdateTaskRequest{App: ptr("words"), Prompt: ptr("new"), BaseRevision: draft.Revision})
	var stale *StaleError
	if !errors.As(err, &stale) || !slices.Equal(stale.Fields, []string{"app"}) || stale.Task.App != "mema" {
		t.Fatalf("stale move: %v", err)
	}
	if after, _ := s.GetTask(draft.ID); after.App != "mema" || after.Prompt != "go" {
		t.Fatalf("a refused edit was applied: %+v", after)
	}
	if _, err := s.EditTask(draft.ID, model.UpdateTaskRequest{App: ptr("mema"), BaseRevision: draft.Revision}); err != nil {
		t.Fatalf("the same move twice: %v", err)
	}
	if _, err := s.EditTask(draft.ID, model.UpdateTaskRequest{App: ptr("words"), BaseRevision: got.Revision}); err != nil {
		t.Fatalf("move from the current revision: %v", err)
	}
}

// The pass of the old app read the graph before the move: it must leave the task alone, and the
// app's other drafts must still be placed.
func TestAPassOfTheOldAppLeavesAMovedDraftAlone(t *testing.T) {
	for _, held := range []bool{false, true} {
		for _, errText := range []string{"", "agent failed"} {
			s, now := newStore(t)
			draft, job := runningPass(t, s, now)
			other := addTask(t, s, model.CreateTaskRequest{Prompt: "other"})
			if held {
				fireAs(t, s, draft.ID, lifecycle.Hold, "phone")
			}
			before, _ := moveTo(t, s, draft.ID, "mema")
			res, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{JobID: job.ID, Error: errText, ReplaceTaskID: &draft.ID,
				NewTasks: []model.SuggestedTask{{ClientID: "a", Title: "A", Prompt: "part a"}},
				Titles:   map[int64]string{draft.ID: "The pass's title"},
				Edges:    []model.SuggestedEdge{{FromKind: "task", FromID: other.ID, ToID: draft.ID, Reason: "r"}}})
			if err != nil || len(res.Tasks) != 0 || len(res.Dependencies) != 0 {
				t.Fatalf("held %v: %+v, %v", held, res, err)
			}
			after, _ := s.GetTask(draft.ID)
			if after.Revision != before.Revision || after.Status != before.Status || !after.Unplaced() || after.OrchestratorError != "" {
				t.Fatalf("held %v: moved draft: %+v", held, after)
			}
			if got, _ := s.GetTask(other.ID); !got.Unplaced() || got.OrchestratorError != "" {
				t.Fatalf("held %v: other draft lost its place in line: %+v", held, got)
			}
			if held {
				fireAs(t, s, draft.ID, lifecycle.Release, "phone")
			}
			var queued []string
			jobs, _ := s.ListOrchestrateJobs()
			for _, j := range jobs {
				if j.Status == model.OrchestrateQueued {
					queued = append(queued, j.App)
				}
			}
			slices.Sort(queued)
			if !slices.Equal(queued, []string{"claudio", "mema"}) {
				t.Fatalf("held %v: queued passes %v", held, queued)
			}
		}
	}
}

// The drafts the pass did read keep waiting too: it placed nothing.
func TestAPassThatLostItsDraftKeepsTheOthersWaiting(t *testing.T) {
	s, now := newStore(t)
	other := addTask(t, s, model.CreateTaskRequest{Prompt: "other"})
	draft, job := runningPass(t, s, now)
	moveTo(t, s, draft.ID, "mema")
	if _, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{JobID: job.ID, ReplaceTaskID: &draft.ID,
		NewTasks: []model.SuggestedTask{{ClientID: "a", Title: "A", Prompt: "part a"}}}); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetTask(other.ID); !got.Unplaced() {
		t.Fatalf("other: %+v", got)
	}
}

func TestADocumentPassRunsAgainWhenItsDraftMoved(t *testing.T) {
	s, now := newStore(t)
	job, err := s.QueueOrchestrate("claudio", model.OrchestrateRequest{DocumentPath: "docs/superpowers/specs/x.md"})
	if err != nil {
		t.Fatal(err)
	}
	draft := addTask(t, s, model.CreateTaskRequest{Prompt: "go"})
	*now = now.Add(time.Second)
	startJob(t, s, job.ID)
	moveTo(t, s, draft.ID, "mema")
	res, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{JobID: job.ID, ReplaceTaskID: &draft.ID,
		NewTasks: []model.SuggestedTask{{ClientID: "a", Title: "A", Prompt: "part a"}}})
	if err != nil || len(res.Tasks) != 0 {
		t.Fatalf("%+v, %v", res, err)
	}
	if again, _ := s.GetOrchestrateJob(job.ID); again.Status != model.OrchestrateQueued {
		t.Fatalf("job: %+v", again)
	}
}

// A pass of the new app that was already running did not read the task: it must not settle it.
func TestARunningPassOfTheNewAppDoesNotSettleTheMovedDraft(t *testing.T) {
	for _, errText := range []string{"", "agent failed"} {
		s, now := newStore(t)
		draft := addTask(t, s, model.CreateTaskRequest{App: "mema", Prompt: "go"})
		finishJobs(t, s)
		_, job := runningPass(t, s, now) // claudio's
		moveTo(t, s, draft.ID, "claudio")
		if _, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{JobID: job.ID, Error: errText}); err != nil {
			t.Fatal(err)
		}
		if got, _ := s.GetTask(draft.ID); !got.Unplaced() || got.OrchestratorError != "" {
			t.Fatalf("%+v", got)
		}
		wantNextJob(t, s, "claudio")
	}
}

func TestMoveDropsTheEdgesThatWouldCrossApps(t *testing.T) {
	s, _ := newStore(t)
	draft := addTask(t, s, model.CreateTaskRequest{Prompt: "go"})
	upstream := addTask(t, s, model.CreateTaskRequest{})
	waiting := addTask(t, s, model.CreateTaskRequest{})
	approved := addTask(t, s, model.CreateTaskRequest{})
	held := addTask(t, s, model.CreateTaskRequest{})
	theirs := addTask(t, s, model.CreateTaskRequest{App: "mema"})
	edge := func(from, to int64) {
		t.Helper()
		if _, err := s.AddDependency(to, model.AddDependencyRequest{DepKind: model.DepKindTask, DepID: from}); err != nil {
			t.Fatal(err)
		}
	}
	edge(upstream.ID, draft.ID)
	for _, id := range []int64{waiting.ID, approved.ID, held.ID, theirs.ID} {
		edge(draft.ID, id)
	}
	for _, id := range []int64{approved.ID, held.ID, theirs.ID} {
		setStatus(t, s, id, model.TaskStatusQueued)
	}
	fireAs(t, s, held.ID, lifecycle.Hold, "phone")

	_, effects := moveTo(t, s, draft.ID, "mema")
	if len(effects.Removed) != 4 {
		t.Fatalf("removed %+v", effects.Removed)
	}
	got := map[int64]string{}
	for _, task := range effects.Tasks {
		got[task.ID] = task.Status + "/" + task.DisplayStatus
	}
	if len(got) != 3 || got[waiting.ID] != "draft/draft" || got[approved.ID] != "draft/draft" || got[held.ID] != "on_hold/draft" {
		t.Fatalf("tasks that waited: %v", got)
	}
	if after, _ := s.GetTask(theirs.ID); after.Status != model.TaskStatusQueued || len(waitsOn(t, s, theirs.ID)) != 1 {
		t.Fatalf("an edge inside the new app must stay: %+v", after)
	}
	old, _ := s.AppGraph("claudio")
	if len(old.Nodes) != 4 || len(old.Edges) != 0 {
		t.Fatalf("old graph: %+v", old)
	}
	now, _ := s.AppGraph("mema")
	if len(now.Nodes) != 2 || len(now.Edges) != 1 {
		t.Fatalf("new graph: %+v", now)
	}
}

// Nothing a pass does to a held draft may place it: no project through an edge, no approval.
func TestAPassDoesNotPlaceAHeldDraftThroughAnEdge(t *testing.T) {
	s, now := newStore(t)
	p := newProject(t, s, "claudio", "P")
	placed := addTask(t, s, model.CreateTaskRequest{ProjectID: &p.ID})
	if _, err := s.db.Exec(`UPDATE projects SET approved=1`); err != nil {
		t.Fatal(err)
	}
	draft, job := runningPass(t, s, now)
	fireAs(t, s, draft.ID, lifecycle.Hold, "phone")
	if _, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{JobID: job.ID,
		Edges: []model.SuggestedEdge{{FromKind: "task", FromID: placed.ID, ToID: draft.ID, Reason: "r"}}}); err != nil {
		t.Fatal(err)
	}
	got, _ := s.GetTask(draft.ID)
	if got.Status != model.TaskStatusOnHold || !got.Unplaced() {
		t.Fatalf("held draft: %+v", got)
	}
	fireAs(t, s, draft.ID, lifecycle.Release, "phone")
	wantNextJob(t, s, "claudio")
}

func TestRetryingAFailedPassReachesAHeldDraft(t *testing.T) {
	s, now := newStore(t)
	draft, job := runningPass(t, s, now)
	if _, err := s.ApplySuggestions("claudio", model.SuggestionsRequest{JobID: job.ID, Error: "agent failed"}); err != nil {
		t.Fatal(err)
	}
	fireAs(t, s, draft.ID, lifecycle.Hold, "phone")
	if _, err := s.RetryOrchestrateJob(job.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetTask(draft.ID); !got.Unplaced() || got.OrchestratorError != "" {
		t.Fatalf("held draft: %+v", got)
	}
	finishJobs(t, s) // the claim drops it while the draft is held
	fireAs(t, s, draft.ID, lifecycle.Release, "phone")
	wantNextJob(t, s, "claudio")
}
