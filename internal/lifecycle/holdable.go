package lifecycle

import "slices"

// Holdable reports whether the task may be held for editing: the hold trigger is permitted.
// It is the one place that says so; the task's holdable JSON field and its edit rule come
// from here.
func Holdable(row Row) bool {
	return slices.Contains(PermittedAll(row), Hold)
}
