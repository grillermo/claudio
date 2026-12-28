package api

import (
	"errors"
	"net/http"

	"claudio/internal/model"
	"claudio/internal/store"
)

// putChecks serves PUT /api/tasks/{id}/checks for the runner: {"checks":[…]} replaces the
// task's checks. It answers them as getChecks does, and publishes no event: the Task is the same.
func (s *Server) putChecks(w http.ResponseWriter, r *http.Request) {
	id, ok := taskID(w, r)
	if !ok {
		return
	}
	var req model.PutChecksRequest
	if !readJSON(w, r, &req) {
		return
	}
	if req.Checks == nil {
		writeErr(w, 422, `"checks" required`)
		return
	}
	checks, err := s.Store.ReplaceTaskChecks(id, req.Checks)
	writeChecks(w, checks, err)
}

// getChecks serves GET /api/tasks/{id}/checks: the tests, type checks, linters and builds the
// task's agent ran, summed up; [] when none were recorded.
func (s *Server) getChecks(w http.ResponseWriter, r *http.Request) {
	id, ok := taskID(w, r)
	if !ok {
		return
	}
	checks, err := s.Store.ListTaskChecks(id)
	writeChecks(w, checks, err)
}

func writeChecks(w http.ResponseWriter, checks []model.TaskCheck, err error) {
	switch {
	case err == nil:
		writeJSON(w, 200, checks)
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, 404, err.Error())
	case errors.Is(err, store.ErrInvalidCheck):
		writeErr(w, 422, err.Error())
	default:
		writeErr(w, 500, err.Error())
	}
}
