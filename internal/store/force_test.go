package store

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"claudio/internal/lifecycle"
	"claudio/internal/model"
)

func force(t *testing.T, s *Store, id int64) model.Task {
	t.Helper()
	task, err := s.Fire(id, lifecycle.ForceRun, FireOpts{})
	if err != nil || !task.Forced {
		t.Fatalf("force %d: %+v, %v", id, task, err)
	}
	return task
}

// wantNext checks what a runner gets with a free slot, and with none; 0 is nothing.
func wantNext(t *testing.T, s *Store, free, full int64) {
	t.Helper()
	for _, c := range []struct {
		name string
		next func() (*model.Task, error)
		want int64
	}{{"free", s.NextReadyTask, free}, {"full", s.NextForcedTask, full}} {
		got, err := c.next()
		if err != nil {
			t.Fatal(err)
		}
		var id int64
		if got != nil {
			id = got.ID
		}
		if id != c.want {
			t.Fatalf("%s cap: next is %d, want %d", c.name, id, c.want)
		}
	}
}

func TestForcedTasksArePickedFirst(t *testing.T) {
	s, _ := newStore(t)
	a, b, c := taskIn(t, s, "queued", ""), taskIn(t, s, "queued", ""), taskIn(t, s, "queued", "")
	if _, _, err := s.SetTaskPriority(a.ID, 9); err != nil {
		t.Fatal(err)
	}
	wantNext(t, s, a.ID, 0)
	if got := force(t, s, c.ID); got.Revision != c.Revision || got.Status != "queued" {
		t.Fatalf("forcing is not an edit nor a move: %+v, was %+v", got, c)
	}
	wantNext(t, s, c.ID, c.ID)
	force(t, s, b.ID) // among forced ones: priority, then age
	wantNext(t, s, b.ID, b.ID)
	if _, _, err := s.SetTaskPriority(c.ID, 1); err != nil {
		t.Fatal(err)
	}
	wantNext(t, s, c.ID, c.ID)
}

func TestForcedTaskStillWaitsForItsDependencies(t *testing.T) {
	s, _ := newStore(t)
	up, other, task := taskIn(t, s, "running", ""), taskIn(t, s, "queued", ""), taskIn(t, s, "queued", "")
	qs, _, err := s.Ask(ask("s1", "which?"))
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []model.AddDependencyRequest{{DepKind: "task", DepID: up.ID}, {DepKind: "question", DepID: qs[0].ID}} {
		if _, err := s.AddDependency(task.ID, d); err != nil {
			t.Fatal(err)
		}
	}
	force(t, s, task.ID)
	wantNext(t, s, other.ID, 0)
	setStatus(t, s, up.ID, "done")
	wantNext(t, s, other.ID, 0) // the question is still open
	if _, err := s.db.Exec(`UPDATE questions SET status='answered' WHERE id=?`, qs[0].ID); err != nil {
		t.Fatal(err)
	}
	wantNext(t, s, task.ID, task.ID)
}

func TestAgentLoadLeavesForcedTasksOut(t *testing.T) {
	s, _ := newStore(t)
	taskIn(t, s, "running", "")
	forced := taskIn(t, s, "queued", "")
	force(t, s, forced.ID)
	load := func(want model.AgentLoad) {
		t.Helper()
		if got, err := s.AgentLoad(2); err != nil || got != want {
			t.Fatalf("load = %+v, %v, want %+v", got, err, want)
		}
	}
	load(model.AgentLoad{Running: 1, Max: 2}) // only running tasks count, forced or not
	if _, err := s.ClaimTask(forced.ID, model.ClaimRequest{RunnerMachine: "pc", TmuxSession: "x"}); err != nil {
		t.Fatal(err)
	}
	load(model.AgentLoad{Running: 1, Forced: 1, Max: 2})
	if _, err := s.CompleteTask(forced.ID, ""); err != nil {
		t.Fatal(err)
	}
	load(model.AgentLoad{Running: 1, Max: 2})
}

func TestForceRunIsOfferedOnceAndOnlyInTheQueue(t *testing.T) {
	s, _ := newStore(t)
	offers := func(task model.Task) bool {
		for _, a := range task.Actions {
			if a.Trigger == "force_run" {
				return true
			}
		}
		return false
	}
	for _, c := range []struct {
		status, prev string
		want         bool
	}{
		{"draft", "", false}, {"queued", "", true}, {"on_hold", "queued", true}, {"on_hold", "draft", false},
		{"running", "", false}, {"completing", "", false}, {"needs_review", "", false}, {"done", "", false}, {"cancelled", "", false},
	} {
		task := taskIn(t, s, c.status, c.prev)
		if offers(task) != c.want {
			t.Errorf("%s/%s offers force_run: %v, want %v", c.status, c.prev, !c.want, c.want)
		}
		got, err := s.Fire(task.ID, lifecycle.ForceRun, FireOpts{})
		if !c.want {
			if !errors.Is(err, ErrTransitionRefused) {
				t.Errorf("%s/%s: force_run gave %v, want a refusal", c.status, c.prev, err)
			}
			continue
		}
		if err != nil || !got.Forced || got.Status != c.status || got.PrevStatus != c.prev || offers(got) {
			t.Errorf("%s/%s forced: %+v, %v", c.status, c.prev, got, err)
		}
		if _, err := s.Fire(task.ID, lifecycle.ForceRun, FireOpts{}); !errors.Is(err, ErrTransitionRefused) {
			t.Errorf("%s/%s: a second force_run gave %v", c.status, c.prev, err)
		}
	}
}

// The flag lives while the task is queued, held on its way back there, or running.
func TestForcedFlagLifetime(t *testing.T) {
	claim := lifecycle.Args{Claim: lifecycle.ClaimArgs{RunnerMachine: "pc", TmuxSession: "x"}}
	type step struct {
		trig lifecycle.Trigger
		want bool
	}
	for name, steps := range map[string][]step{
		"draft":         {{lifecycle.MoveToDraft, false}, {lifecycle.Approve, false}}, // approving again does not restore it
		"cancel":        {{lifecycle.Cancel, false}},
		"edit":          {{lifecycle.Hold, true}, {lifecycle.Release, true}},
		"held to draft": {{lifecycle.Hold, true}, {lifecycle.MoveToDraft, false}},
		"held cancel":   {{lifecycle.Hold, true}, {lifecycle.Cancel, false}},
		"launch failed": {{lifecycle.LaunchFailed, false}, {lifecycle.RetryMerge, false}},
		"done":          {{lifecycle.Claim, true}, {lifecycle.Complete, false}, {lifecycle.Merged, false}},
		"session lost":  {{lifecycle.Claim, true}, {lifecycle.SessionLost, false}, {lifecycle.RetryMerge, false}},
		"stopped":       {{lifecycle.Claim, true}, {lifecycle.Cancel, false}},
	} {
		t.Run(name, func(t *testing.T) {
			s, _ := newStore(t)
			id := taskIn(t, s, "queued", "").ID
			force(t, s, id)
			for _, st := range steps {
				got, err := s.Fire(id, st.trig, FireOpts{Args: claim})
				if err != nil || got.Forced != st.want {
					t.Fatalf("after %s: forced %v, %v, want %v", st.trig, got.Forced, err, st.want)
				}
			}
		})
	}
}

// Two writes change what a held task goes back to without a transition: both clear the flag.
func TestForcedFlagClearsWhenAHeldTaskWillReturnToDraft(t *testing.T) {
	s, _ := newStore(t)
	shared := taskIn(t, s, "queued", "").ID
	force(t, s, shared)
	for _, h := range []string{"phone", "mac"} {
		if _, err := s.Fire(shared, lifecycle.Hold, FireOpts{Holder: h, Args: lifecycle.Args{Lease: time.Minute}}); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.Fire(shared, lifecycle.MoveToDraft, FireOpts{Holder: "mac"})
	if err != nil || got.Status != "on_hold" || got.PrevStatus != "draft" || got.Forced {
		t.Fatalf("moved to draft under another editor: %+v, %v", got, err)
	}

	up, waiting := taskIn(t, s, "queued", ""), taskIn(t, s, "queued", "").ID
	if _, err := s.AddDependency(waiting, model.AddDependencyRequest{DepKind: "task", DepID: up.ID}); err != nil {
		t.Fatal(err)
	}
	force(t, s, waiting)
	if _, err := s.HoldTask(waiting, time.Minute); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DeleteTask(up.ID); err != nil { // demotes what waited for it
		t.Fatal(err)
	}
	if got, err := s.GetTask(waiting); err != nil || got.PrevStatus != "draft" || got.Forced {
		t.Fatalf("demoted while held: %+v, %v", got, err)
	}
}

// A launch refused because the task was edited leaves it queued: the relaunch is still forced.
func TestForcedTaskStaysForcedForARelaunch(t *testing.T) {
	s, _ := newStore(t)
	id := taskIn(t, s, "queued", "").ID
	handed := force(t, s, id)
	prompt := "new"
	if _, err := s.EditTask(id, model.UpdateTaskRequest{Prompt: &prompt, BaseRevision: handed.Revision}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Fire(id, lifecycle.Claim, FireOpts{ExpectedRevision: handed.Revision}); !errors.Is(err, ErrStale) {
		t.Fatalf("claim of the old prompt: %v", err)
	}
	wantNext(t, s, id, id)
}

func TestForcedFlagSurvivesAReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "c.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	id := taskIn(t, s, "queued", "").ID
	force(t, s, id)
	s.Close()
	if s, err = Open(path); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if got, err := s.GetTask(id); err != nil || !got.Forced {
		t.Fatalf("%+v, %v", got, err)
	}
}
