package model

import (
	"fmt"
	"slices"
	"strings"

	"claudio/internal/apppicker"
)

// CheckMoves returns what is wrong with the request's moves out of app, as far as the request and
// the list of apps tell. The runner checks a pass with it and the server checks again. Whether each
// task is an unplaced draft is left to the caller.
func (r SuggestionsRequest) CheckMoves(app string, apps []string) []error {
	var errs []error
	seen := map[int64]bool{}
	for _, m := range r.MoveTasks {
		fail := func(format string, a ...any) {
			errs = append(errs, fmt.Errorf("move_tasks: task %d "+format, append([]any{m.TaskID}, a...)...))
		}
		if seen[m.TaskID] {
			fail("is moved twice")
		}
		seen[m.TaskID] = true
		if strings.TrimSpace(m.Reason) == "" {
			fail("has no reason")
		}
		switch {
		case apppicker.IsNewApp(m.App):
			fail("cannot move to New App: New App is not an app")
		case m.App == app:
			fail("is already in %s", app)
		case !slices.Contains(apps, m.App):
			fail("cannot move: %q is not one of the apps", m.App)
		}
		if slices.Contains(r.KeepAppTaskIDs, m.TaskID) {
			fail("is both moved and kept")
		}
		if r.ReplaceTaskID != nil && *r.ReplaceTaskID == m.TaskID {
			fail("is both moved and replaced")
		}
		for _, e := range r.Edges {
			if e.ToID == m.TaskID || (e.FromKind == DepKindTask && e.FromID == m.TaskID) {
				errs = append(errs, fmt.Errorf("an edge names task %d, which move_tasks moves", m.TaskID))
			}
		}
	}
	return errs
}
