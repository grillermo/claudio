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

// addTaskViews adds one device's marks and tells the others about them.
func (s *Server) addTaskViews(w http.ResponseWriter, r *http.Request) {
	var v model.TaskViews
	if !readJSON(w, r, &v) {
		return
	}
	if err := s.Store.AddTaskViews(v); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	s.Hub.Publish(model.Event{Type: "task_views.updated", TaskViews: &v})
	w.WriteHeader(204)
}
