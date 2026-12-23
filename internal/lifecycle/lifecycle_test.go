package lifecycle

import (
	"testing"

	"claudio/internal/model"
)

func TestStatusConstantsMatchModel(t *testing.T) {
	pairs := map[Status]string{
		Draft: model.TaskStatusDraft, Queued: model.TaskStatusQueued, OnHold: model.TaskStatusOnHold,
		Running: model.TaskStatusRunning, Completing: model.TaskStatusCompleting,
		NeedsReview: model.TaskStatusNeedsReview, Done: model.TaskStatusDone, Cancelled: model.TaskStatusCancelled,
	}
	for s, want := range pairs {
		if string(s) != want {
			t.Errorf("%q != %q", s, want)
		}
	}
	if len(AllStatuses) != len(pairs) {
		t.Fatalf("AllStatuses has %d entries, want %d", len(AllStatuses), len(pairs))
	}
}

func TestDisplayStatus(t *testing.T) {
	cases := []struct {
		row  Row
		want Status
	}{
		{Row{Status: Draft}, Draft},
		{Row{Status: Running}, Running},
		{Row{Status: OnHold, PrevStatus: Draft}, Draft},
		{Row{Status: OnHold, PrevStatus: Queued}, Queued},
		{Row{Status: OnHold}, Draft}, // an empty prev_status falls back to draft
	}
	for _, c := range cases {
		if got := DisplayStatus(c.row); got != c.want {
			t.Errorf("DisplayStatus(%+v) = %q, want %q", c.row, got, c.want)
		}
	}
}

func TestKnownStyleAndActors(t *testing.T) {
	if !Known(Approve) || Known(Trigger("explode")) {
		t.Fatal("Known")
	}
	if Style(Cancel) != "destructive" || Style(Approve) != "default" {
		t.Fatal("Style")
	}
	if !ValidActor("runner") || ValidActor("root") {
		t.Fatal("ValidActor")
	}
}
