package lifecycle

import "testing"

func TestHoldable(t *testing.T) {
	want := map[Status]bool{
		"draft": true, "queued": true, "on_hold": true,
		"running": false, "completing": false, "needs_review": false, "done": false, "cancelled": false,
	}
	for status, ok := range want {
		if got := Holdable(Row{Status: status}); got != ok {
			t.Errorf("Holdable(%s) = %v, want %v", status, got, ok)
		}
	}
}
