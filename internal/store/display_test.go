package store

import (
	"testing"
	"time"

	"claudio/internal/lifecycle"
	"claudio/internal/model"
)

func triggers(as []model.TaskAction) []string {
	out := []string{}
	for _, a := range as {
		out = append(out, a.Trigger)
	}
	return out
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestTaskReadsCarryDisplayFields(t *testing.T) {
	s, _ := newStore(t)
	task := holdFixture(t, s, model.TaskStatusQueued)

	got, err := s.GetTask(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.DisplayStatus != "queued" || !got.Holdable {
		t.Fatalf("queued: %+v", got)
	}
	if want := []string{"force_run", "move_to_draft", "cancel"}; !equalStrings(triggers(got.Actions), want) {
		t.Fatalf("queued actions = %v, want %v", triggers(got.Actions), want)
	}
	if got.Actions[2].Style != "destructive" || got.Actions[0].Style != "default" {
		t.Fatalf("styles: %+v", got.Actions)
	}

	held, err := s.HoldTask(task.ID, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if held.Status != model.TaskStatusOnHold || held.DisplayStatus != "queued" || !held.Holdable {
		t.Fatalf("held: %+v", held)
	}
	if want := []string{"force_run", "move_to_draft", "cancel"}; !equalStrings(triggers(held.Actions), want) {
		t.Fatalf("held actions = %v, want %v", triggers(held.Actions), want)
	}
}

func TestTaskActionsNeverNil(t *testing.T) {
	s, _ := newStore(t)
	task := holdFixture(t, s, model.TaskStatusQueued)
	if _, err := s.Fire(task.ID, lifecycle.Cancel, FireOpts{Actor: "user"}); err != nil {
		t.Fatal(err)
	}
	got, _ := s.GetTask(task.ID)
	if got.Actions == nil || len(got.Actions) != 0 || got.Holdable || got.DisplayStatus != "cancelled" {
		t.Fatalf("cancelled: %+v", got)
	}
}

// T5: only cancelling a live agent needs a confirmation.
func TestCancelAsksFirstOnlyWhileAnAgentRuns(t *testing.T) {
	s, _ := newStore(t)
	for status, want := range map[string]string{
		model.TaskStatusQueued:  "",
		model.TaskStatusRunning: "This stops the running agent.",
	} {
		cancels := 0
		for _, a := range holdFixture(t, s, status).Actions {
			if a.Trigger == "cancel" {
				cancels++
			}
			if a.Trigger == "cancel" && a.Confirm != want {
				t.Errorf("%s: confirm %q, want %q", status, a.Confirm, want)
			}
			if a.Trigger != "cancel" && a.Confirm != "" {
				t.Errorf("%s: %s asks %q", status, a.Trigger, a.Confirm)
			}
		}
		if cancels != 1 {
			t.Errorf("%s: %d cancel actions", status, cancels)
		}
	}
}
