package api

import (
	"reflect"

	"claudio/internal/model"
)

// publishingChanges runs work, which may change any of the app's unfinished tasks, and then
// publishes task.updated for each one that came out different. Use it where the store does not
// say which tasks it touched: an orchestrator pass renames, places, approves and cancels
// drafts, and an edit of one task can rewire its project's deploy task. work returns the tasks
// the caller announces itself, which are left out here; so are tasks work created
// (task.created).
func (s *Server) publishingChanges(app string, work func() (own []model.Task)) {
	before, err := s.Store.UnfinishedTasks(app)
	own := work()
	if err != nil {
		return
	}
	skip := map[int64]bool{}
	for _, t := range own {
		skip[t.ID] = true
	}
	for _, old := range before {
		if skip[old.ID] {
			continue
		}
		now, err := s.Store.GetTask(old.ID)
		if err != nil || reflect.DeepEqual(old, now) {
			continue
		}
		s.Hub.Publish(model.Event{Type: "task.updated", Task: &now})
	}
}

// publishUpdated publishes task.updated for each of these tasks, as it is now.
func (s *Server) publishUpdated(ids []int64) {
	for _, id := range ids {
		if t, err := s.Store.GetTask(id); err == nil {
			s.Hub.Publish(model.Event{Type: "task.updated", Task: &t})
		}
	}
}
