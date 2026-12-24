package api

import (
	"errors"
	"net/http"
	"strconv"

	"claudio/internal/model"
	"claudio/internal/store"
)

func (s *Server) listProjects(w http.ResponseWriter, r *http.Request) {
	ps, err := s.Store.ListProjects(r.PathValue("app"))
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, ps)
}

// approveProject queues every draft task of a project: approving the project approves its tasks.
// With task_ids, only the drafts the client had on screen (model.ApproveProjectRequest).
func (s *Server) approveProject(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, 400, "bad id")
		return
	}
	var req model.ApproveProjectRequest
	if r.ContentLength > 0 && !readJSON(w, r, &req) {
		return
	}
	res, err := s.Store.ApproveProjectTasks(id, req.TaskIDs)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, 404, err.Error())
		return
	case transitionErrCode(err) != 0:
		writeErr(w, transitionErrCode(err), err.Error())
		return
	case err != nil:
		writeErr(w, 500, err.Error())
		return
	}
	for i := range res.Tasks {
		s.Hub.Publish(model.Event{Type: "task.updated", Task: &res.Tasks[i]})
	}
	writeJSON(w, 200, res)
}

func (s *Server) getProject(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, 400, "bad id")
		return
	}
	p, err := s.Store.GetProject(id)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, 404, err.Error())
	case err != nil:
		writeErr(w, 500, err.Error())
	default:
		writeJSON(w, 200, p)
	}
}
