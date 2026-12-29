package api

import (
	"net/http"

	"claudio/internal/model"
)

// getTaskViews lists the done tasks seen on any device.
func (s *Server) getTaskViews(w http.ResponseWriter, r *http.Request) {
	v, err := s.Store.TaskViews()
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, v)
}

// maxTaskViewIDs is how many ids one list may hold; the app keeps no more marks than this.
const maxTaskViewIDs = 2000

// addTaskViews adds one device's marks and tells the others about them.
func (s *Server) addTaskViews(w http.ResponseWriter, r *http.Request) {
	var v model.TaskViews
	if !readJSON(w, r, &v) {
		return
	}
	if len(v.Viewed) > maxTaskViewIDs || len(v.Opened) > maxTaskViewIDs {
		writeErr(w, 400, "too many task ids")
		return
	}
	// The event repeats v, and clients cannot decode a null list.
	if v.Viewed == nil {
		v.Viewed = []int64{}
	}
	if v.Opened == nil {
		v.Opened = []int64{}
	}
	v.Baseline = max(v.Baseline, 0)
	v.ViewedBefore = max(v.ViewedBefore, 0)
	if err := s.Store.AddTaskViews(v); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	s.Hub.Publish(model.Event{Type: "task_views.updated", TaskViews: &v})
	w.WriteHeader(204)
}
