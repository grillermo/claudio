package store

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"claudio/internal/model"
)

func aCheck(kind, command, result string) model.TaskCheck {
	return model.TaskCheck{Kind: kind, Command: command, Runs: 2, LastResult: result, LastRunAt: t0}
}

func TestReplaceTaskChecks(t *testing.T) {
	s, _ := newStore(t)
	task, other := queuedTask(t, s, "claudio"), queuedTask(t, s, "claudio")
	if got, err := s.ListTaskChecks(task.ID); err != nil || got == nil || len(got) != 0 {
		t.Fatalf("a task without checks lists []: %#v, %v", got, err)
	}
	if _, err := s.ReplaceTaskChecks(other.ID, []model.TaskCheck{aCheck("test", "go test ./...", "failed")}); err != nil {
		t.Fatal(err)
	}
	build, vet, test := aCheck("build", "go build ./...", "passed"), aCheck("typecheck", "go vet ./...", "unknown"), aCheck("test", "go test ./...", "passed")
	got, err := s.ReplaceTaskChecks(task.ID, []model.TaskCheck{build, vet, test})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.EqualFunc(got, []model.TaskCheck{test, vet, build}, sameCheck) {
		t.Fatalf("stored checks = %+v, want test, typecheck, build", got)
	}
	// A second post replaces the first, and only this task's.
	test.LastResult, test.Runs = "failed", 5
	if got, err = s.ReplaceTaskChecks(task.ID, []model.TaskCheck{test}); err != nil || !slices.EqualFunc(got, []model.TaskCheck{test}, sameCheck) {
		t.Fatalf("replaced checks = %+v, %v", got, err)
	}
	if got, _ := s.ListTaskChecks(other.ID); len(got) != 1 {
		t.Fatalf("the other task's checks = %+v", got)
	}
}

func sameCheck(a, b model.TaskCheck) bool {
	at := a.LastRunAt.Equal(b.LastRunAt)
	a.LastRunAt, b.LastRunAt = time.Time{}, time.Time{}
	return at && a == b
}

func TestReplaceTaskChecksValidates(t *testing.T) {
	s, _ := newStore(t)
	task := queuedTask(t, s, "claudio")
	good := aCheck("test", "go test ./...", "passed")
	if _, err := s.ReplaceTaskChecks(task.ID, []model.TaskCheck{good}); err != nil {
		t.Fatal(err)
	}
	with := func(change func(*model.TaskCheck)) []model.TaskCheck {
		c := good
		change(&c)
		return []model.TaskCheck{c}
	}
	for name, checks := range map[string][]model.TaskCheck{
		"kind":      with(func(c *model.TaskCheck) { c.Kind = "deploy" }),
		"result":    with(func(c *model.TaskCheck) { c.LastResult = "ok" }),
		"command":   with(func(c *model.TaskCheck) { c.Command = " " }),
		"long":      with(func(c *model.TaskCheck) { c.Command = strings.Repeat("é", model.MaxCheckCommand+1) }),
		"runs":      with(func(c *model.TaskCheck) { c.Runs = 0 }),
		"time":      with(func(c *model.TaskCheck) { c.LastRunAt = time.Time{} }),
		"duplicate": {good, good},
	} {
		if _, err := s.ReplaceTaskChecks(task.ID, checks); !errors.Is(err, ErrInvalidCheck) {
			t.Errorf("%s: err = %v, want ErrInvalidCheck", name, err)
		}
	}
	if got, _ := s.ListTaskChecks(task.ID); len(got) != 1 {
		t.Errorf("a refused post changed the checks: %+v", got)
	}
	if _, err := s.ReplaceTaskChecks(999, nil); !errors.Is(err, ErrNotFound) {
		t.Errorf("replace on an unknown task: %v", err)
	}
	if _, err := s.ListTaskChecks(999); !errors.Is(err, ErrNotFound) {
		t.Errorf("list of an unknown task: %v", err)
	}
}

func TestDeleteTaskRemovesItsChecks(t *testing.T) {
	s, _ := newStore(t)
	task := queuedTask(t, s, "claudio")
	if _, err := s.ReplaceTaskChecks(task.ID, []model.TaskCheck{aCheck("test", "go test", "passed")}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DeleteTask(task.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	var n int
	if s.db.QueryRow(`SELECT COUNT(*) FROM task_checks`).Scan(&n); n != 0 {
		t.Fatalf("%d checks left behind", n)
	}
}
