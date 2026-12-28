package store

import (
	"claudio/internal/lifecycle"
	"claudio/internal/model"
)

// rowOf is what the lifecycle table reads of a task.
func rowOf(t model.Task) lifecycle.Row {
	return lifecycle.Row{Status: lifecycle.Status(t.Status), PrevStatus: lifecycle.Status(t.PrevStatus), Forced: t.Forced}
}

// decorate sets the read-only fields a client renders (display_status, holdable, actions)
// from the lifecycle table. queryTasks calls it for every task it returns, so every response
// that holds a task carries them.
func decorate(t *model.Task) {
	row := rowOf(*t)
	t.DisplayStatus = string(lifecycle.DisplayStatus(row))
	t.Holdable = lifecycle.Holdable(row)
	t.Actions = []model.TaskAction{}
	for _, tr := range lifecycle.Permitted(row) {
		if tr == lifecycle.Approve && t.RevisionReviewID != nil {
			continue // fire refuses it
		}
		t.Actions = append(t.Actions, model.TaskAction{Trigger: string(tr), Style: lifecycle.Style(tr),
			Confirm: lifecycle.Confirm(tr, row.Status)})
	}
}
