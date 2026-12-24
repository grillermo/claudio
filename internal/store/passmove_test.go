package store

import (
	"errors"
	"slices"
	"testing"
	"time"

	"claudio/internal/lifecycle"
	"claudio/internal/model"
)

func newMoveStore(t *testing.T) (*Store, *time.Time) {
	s, now := newStore(t)
	s.AppFolders = func() ([]string, error) { return []string{"claudio", "mema", "words"}, nil }
	return s, now
}

func moves(job model.OrchestrateJob, task model.Task, app string) model.SuggestionsRequest {
	return model.SuggestionsRequest{JobID: job.ID,
		MoveTasks: []model.SuggestedMove{{TaskID: task.ID, App: app, Reason: "r", Revision: task.Revision}}}
}

func queuedApps(t *testing.T, s *Store) []string {
	t.Helper()
	jobs, err := s.ListOrchestrateJobs()
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, j := range jobs {
		if j.Status == model.OrchestrateQueued {
			out = append(out, j.App)
		}
	}
	slices.Sort(out)
	return out
}

func TestAPassMovesADraft(t *testing.T) {
	s, now := newMoveStore(t)
	other := addTask(t, s, model.CreateTaskRequest{Prompt: "other"})
	draft, job := runningPass(t, s, now)
	edge, err := s.AddDependency(other.ID, model.AddDependencyRequest{DepKind: model.DepKindTask, DepID: draft.ID})
	if err != nil {
		t.Fatal(err)
	}
	res, err := s.ApplySuggestions("claudio", moves(job, draft, "mema"))
	if err != nil {
		t.Fatal(err)
	}
	got, _ := s.GetTask(draft.ID)
	if got.App != "mema" || !got.Unplaced() || !got.AppConfirmed || got.Status != model.TaskStatusDraft || got.OrchestratorError != "" {
		t.Fatalf("moved: %+v", got)
	}
	if len(res.MovedTasks) != 1 || res.MovedTasks[0].ID != draft.ID || res.MovedTasks[0].App != "mema" {
		t.Fatalf("moved_tasks: %+v", res.MovedTasks)
	}
	if len(res.RemovedDependencies) != 1 || res.RemovedDependencies[0].ID != edge.ID {
		t.Fatalf("removed_dependencies: %+v", res.RemovedDependencies)
	}
	// The app's other draft, which this pass read and did not place, still waits for its own.
	if o, _ := s.GetTask(other.ID); !o.Unplaced() || o.OrchestratorError != "" {
		t.Fatalf("other: %+v", o)
	}
	if q := queuedApps(t, s); !slices.Equal(q, []string{"claudio", "mema"}) {
		t.Fatalf("queued passes: %v", q)
	}
	if done, _ := s.GetOrchestrateJob(job.ID); done.Status != model.OrchestrateDone {
		t.Fatalf("job: %+v", done)
	}
}

func TestAPassCanMoveOneDraftAndPlaceAnother(t *testing.T) {
	s, now := newMoveStore(t)
	mine := addTask(t, s, model.CreateTaskRequest{Prompt: "mine"})
	draft, job := runningPass(t, s, now)
	req := moves(job, draft, "mema")
	req.ReplaceTaskID = &mine.ID
	req.NewTasks = []model.SuggestedTask{{ClientID: "a", Title: "A", Prompt: "a", Kind: model.TaskKindTask,
		Placement: &model.Placement{Mode: model.PlacementIndependent, NewProjectTitle: "Mine", Reason: "r"}}}
	res, err := s.ApplySuggestions("claudio", req)
	if err != nil || len(res.Tasks) == 0 || len(res.MovedTasks) != 1 {
		t.Fatalf("%+v, %v", res, err)
	}
	if got, _ := s.GetTask(mine.ID); got.Status != model.TaskStatusCancelled {
		t.Fatalf("replaced: %+v", got)
	}
}

// Neither a pass nor a user's own move leaves a draft that a later pass may move again.
func TestAMovedDraftDoesNotBounce(t *testing.T) {
	for _, by := range []string{"pass", "user"} {
		s, now := newMoveStore(t)
		draft, job := runningPass(t, s, now)
		if by == "pass" {
			if _, err := s.ApplySuggestions("claudio", moves(job, draft, "mema")); err != nil {
				t.Fatal(err)
			}
		} else {
			finishJobs(t, s)
			moveTo(t, s, draft.ID, "mema")
		}
		next := wantNextJob(t, s, "mema")
		*now = now.Add(time.Second)
		startJob(t, s, next.ID)
		cur, _ := s.GetTask(draft.ID)
		if _, err := s.ApplySuggestions("mema", moves(next, cur, "claudio")); !errors.Is(err, ErrInvalidTask) {
			t.Fatalf("by %s: want ErrInvalidTask, got %v", by, err)
		}
		if got, _ := s.GetTask(draft.ID); got.App != "mema" {
			t.Fatalf("by %s: it bounced: %+v", by, got)
		}
		// The user still may.
		if _, err := s.RetryOrchestrateJob(next.ID); err != nil {
			t.Fatal(err)
		}
		moveTo(t, s, draft.ID, "words")
	}
}

// The user's "keep it here" is on record even when the pass could not place the draft.
func TestAKeptDraftIsRemembered(t *testing.T) {
	s, now := newMoveStore(t)
	draft, job := runningPass(t, s, now)
	fireAs(t, s, draft.ID, lifecycle.Hold, "phone")
	gone := int64(999)
	req := model.SuggestionsRequest{JobID: job.ID, KeepAppTaskIDs: []int64{draft.ID, gone}, ReplaceTaskID: &draft.ID,
		NewTasks: []model.SuggestedTask{{ClientID: "a", Title: "A", Prompt: "a"}}}
	if _, err := s.ApplySuggestions("claudio", req); err != nil {
		t.Fatal(err)
	}
	got, _ := s.GetTask(draft.ID)
	if !got.AppConfirmed || got.App != "claudio" || got.Revision != draft.Revision {
		t.Fatalf("kept: %+v", got)
	}
	g, _ := s.AppGraph("claudio")
	if len(g.Nodes) != 1 || !g.Nodes[0].Task.AppConfirmed {
		t.Fatalf("the next pass cannot see it: %+v", g.Nodes)
	}
}

func TestAPassLeavesADraftThatChangedMeanwhile(t *testing.T) {
	for name, change := range map[string]func(*testing.T, *Store, int64){
		"held":   func(t *testing.T, s *Store, id int64) { fireAs(t, s, id, lifecycle.Hold, "phone") },
		"edited": func(t *testing.T, s *Store, id int64) { s.EditTask(id, model.UpdateTaskRequest{Prompt: ptr("new")}) },
		"moved":  func(t *testing.T, s *Store, id int64) { moveTo(t, s, id, "words") },
		"moved there and back": func(t *testing.T, s *Store, id int64) {
			moveTo(t, s, id, "words")
			moveTo(t, s, id, "claudio")
		},
		"started": func(t *testing.T, s *Store, id int64) {
			fireAs(t, s, id, lifecycle.Approve, "")
			if _, err := s.ClaimTask(id, model.ClaimRequest{RunnerMachine: "pc", TmuxSession: "s"}); err != nil {
				t.Fatal(err)
			}
		},
		"cancelled": func(t *testing.T, s *Store, id int64) { fireAs(t, s, id, lifecycle.Cancel, "") },
		"deleted": func(t *testing.T, s *Store, id int64) {
			if _, err := s.DeleteTask(id); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			s, now := newMoveStore(t)
			other := addTask(t, s, model.CreateTaskRequest{Prompt: "other"})
			second := addTask(t, s, model.CreateTaskRequest{Prompt: "second"})
			draft, job := runningPass(t, s, now)
			change(t, s, draft.ID)
			before, _ := s.GetTask(draft.ID)
			req := moves(job, draft, "mema")
			req.MoveTasks = append(req.MoveTasks, model.SuggestedMove{TaskID: second.ID, App: "mema", Reason: "r", Revision: second.Revision})
			res, err := s.ApplySuggestions("claudio", req)
			if err != nil {
				t.Fatal(err)
			}
			after, _ := s.GetTask(draft.ID)
			if after.App != before.App || after.Status != before.Status || after.Revision != before.Revision || after.OrchestratorNeeded != before.OrchestratorNeeded {
				t.Fatalf("before %+v\nafter  %+v", before, after)
			}
			if len(res.MovedTasks) != 1 || res.MovedTasks[0].ID != second.ID {
				t.Fatalf("the rest of the pass: %+v", res.MovedTasks)
			}
			if o, _ := s.GetTask(other.ID); !o.Unplaced() {
				t.Fatalf("other: %+v", o)
			}
		})
	}
}

func TestTheServerRejectsBadMoves(t *testing.T) {
	edge := func(from, to int64) func(*model.SuggestionsRequest, model.Task) {
		return func(r *model.SuggestionsRequest, d model.Task) {
			e := model.SuggestedEdge{FromKind: "task", FromID: from, ToID: to, Reason: "r"}
			if from == 0 {
				e.FromID = d.ID
			} else {
				e.ToID = d.ID
			}
			r.Edges = []model.SuggestedEdge{e}
		}
	}
	to := func(app string) func(*model.SuggestionsRequest, model.Task) {
		return func(r *model.SuggestionsRequest, _ model.Task) { r.MoveTasks[0].App = app }
	}
	for name, edit := range map[string]func(*model.SuggestionsRequest, model.Task){
		"unknown app":         to("nope"),
		"no app":              to(" "),
		"same app":            to("claudio"),
		"New App":             to("New App"),
		"new-app":             to("new-app"),
		"also replaced":       func(r *model.SuggestionsRequest, d model.Task) { r.ReplaceTaskID = &d.ID },
		"also kept":           func(r *model.SuggestionsRequest, d model.Task) { r.KeepAppTaskIDs = []int64{d.ID} },
		"wired from":          edge(0, 1),
		"wired into":          edge(1, 0),
		"twice":               func(r *model.SuggestionsRequest, _ model.Task) { r.MoveTasks = append(r.MoveTasks, r.MoveTasks[0]) },
		"a placed task":       func(r *model.SuggestionsRequest, _ model.Task) { r.MoveTasks[0].TaskID, r.MoveTasks[0].Revision = 1, 1 },
		"placed, no revision": func(r *model.SuggestionsRequest, _ model.Task) { r.MoveTasks[0].TaskID, r.MoveTasks[0].Revision = 1, 0 },
	} {
		t.Run(name, func(t *testing.T) {
			s, now := newMoveStore(t)
			p := newProject(t, s, "claudio", "P")
			placed := addTask(t, s, model.CreateTaskRequest{ProjectID: &p.ID}) // task 1
			if placed.ID != 1 || placed.Revision != 1 {
				t.Fatalf("placed: %+v", placed)
			}
			draft, job := runningPass(t, s, now)
			req := moves(job, draft, "mema")
			edit(&req, draft)
			if _, err := s.ApplySuggestions("claudio", req); !errors.Is(err, ErrInvalidTask) {
				t.Fatalf("want ErrInvalidTask, got %v", err)
			}
			for _, id := range []int64{placed.ID, draft.ID} {
				if got, _ := s.GetTask(id); got.App != "claudio" {
					t.Fatalf("moved: %+v", got)
				}
			}
			if failed, _ := s.GetOrchestrateJob(job.ID); failed.Status != model.OrchestrateFailed || failed.Error == "" {
				t.Fatalf("job: %+v", failed)
			}
		})
	}
	t.Run("the apps cannot be listed", func(t *testing.T) {
		for _, list := range []func() ([]string, error){nil, func() ([]string, error) { return nil, errors.New("no disk") }} {
			s, now := newStore(t)
			s.AppFolders = list
			draft, job := runningPass(t, s, now)
			if _, err := s.ApplySuggestions("claudio", moves(job, draft, "mema")); err == nil {
				t.Fatal("an app that cannot be checked was accepted")
			}
			if got, _ := s.GetTask(draft.ID); got.App != "claudio" {
				t.Fatalf("moved: %+v", got)
			}
		}
	})
}

// A document's job that runs again must not ask about the same draft again: the move the user
// confirmed is applied although the rest of the pass is not.
func TestADocumentPassThatRunsAgainKeepsItsMoves(t *testing.T) {
	s, now := newMoveStore(t)
	job, err := s.QueueOrchestrate("claudio", model.OrchestrateRequest{DocumentPath: "docs/superpowers/specs/x.md"})
	if err != nil {
		t.Fatal(err)
	}
	misfiled := addTask(t, s, model.CreateTaskRequest{Prompt: "misfiled"})
	draft := addTask(t, s, model.CreateTaskRequest{Prompt: "go"})
	*now = now.Add(time.Second)
	startJob(t, s, job.ID)
	fireAs(t, s, draft.ID, lifecycle.Hold, "phone")
	req := moves(job, misfiled, "mema")
	req.ReplaceTaskID = &draft.ID
	req.NewTasks = []model.SuggestedTask{{ClientID: "a", Title: "A", Prompt: "part a"}}
	res, err := s.ApplySuggestions("claudio", req)
	if err != nil || len(res.Tasks) != 0 || len(res.MovedTasks) != 1 {
		t.Fatalf("%+v, %v", res, err)
	}
	if again, _ := s.GetOrchestrateJob(job.ID); again.Status != model.OrchestrateQueued {
		t.Fatalf("job: %+v", again)
	}
}

// Moving the first draft removes the edge between them, which counts as a change of the second.
func TestAPassMovesTwoLinkedDrafts(t *testing.T) {
	s, now := newMoveStore(t)
	first := addTask(t, s, model.CreateTaskRequest{Prompt: "first"})
	draft := addTask(t, s, model.CreateTaskRequest{Prompt: "second"})
	if _, err := s.AddDependency(draft.ID, model.AddDependencyRequest{DepKind: model.DepKindTask, DepID: first.ID}); err != nil {
		t.Fatal(err)
	}
	draft, _ = s.GetTask(draft.ID)
	_, job := runningPass(t, s, now)
	req := moves(job, first, "mema")
	req.MoveTasks = append(req.MoveTasks, model.SuggestedMove{TaskID: draft.ID, App: "mema", Reason: "r", Revision: draft.Revision})
	res, err := s.ApplySuggestions("claudio", req)
	if err != nil || len(res.MovedTasks) != 2 {
		t.Fatalf("%+v, %v", res.MovedTasks, err)
	}
}
