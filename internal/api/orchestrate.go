package api

import (
	"errors"
	"net/http"
	"strconv"

	"claudio/internal/model"
	"claudio/internal/store"
)

// listOrchestrateJobs: GET /api/orchestrate/jobs, the orchestrator queue and the agent count.
func (s *Server) listOrchestrateJobs(w http.ResponseWriter, r *http.Request) {
	jobs, err := s.Store.ListOrchestrateJobs()
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	load, err := s.agentLoad()
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, model.OrchestrateQueue{Jobs: jobs, Load: load})
}

// retryOrchestrateJob: POST /api/orchestrate/jobs/{id}/retry queues a failed job again.
func (s *Server) retryOrchestrateJob(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, 400, "bad id")
		return
	}
	job, err := s.Store.GetOrchestrateJob(id)
	if err == nil {
		s.publishingChanges(job.App, func() []model.Task {
			job, err = s.Store.RetryOrchestrateJob(id)
			return nil
		})
	}
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, 404, err.Error())
	case errors.Is(err, store.ErrJobNotFailed):
		writeJSON(w, 409, job)
	case err != nil:
		writeErr(w, 500, err.Error())
	default:
		s.Hub.Publish(model.Event{Type: "orchestrate.updated", OrchestrateJob: &job})
		writeJSON(w, 200, job)
	}
}
