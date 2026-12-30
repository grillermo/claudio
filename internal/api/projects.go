package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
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

func (s *Server) listAllProjects(w http.ResponseWriter, r *http.Request) {
	ps, err := s.Store.ListAllProjects()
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
	// Not ContentLength > 0: a chunked body has none, and ignoring its task_ids approves everything.
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
		writeErr(w, 400, "bad json: "+err.Error())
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

// projectFeedback serves POST /api/projects/{id}/feedback: queues an orchestrator pass with the
// user's feedback on the whole project. With client_key, a resent request returns the same job
// without queueing a second pass (or 409 key_reused if the key was used for other content).
func (s *Server) projectFeedback(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, 400, "bad id")
		return
	}
	var req model.ProjectFeedbackRequest
	if !readJSON(w, r, &req) {
		return
	}
	job, created, err := s.Store.QueueProjectFeedback(id, req)
	switch {
	case errors.Is(err, store.ErrKeyReused):
		writeJSON(w, 409, map[string]any{
			"error":           fmt.Sprintf("this was already queued as orchestrate job #%d in %s", job.ID, job.App),
			"code":            model.ConflictKeyReused,
			"orchestrate_job": job,
		})
	case errors.Is(err, store.ErrNotFound), errors.Is(err, store.ErrCreatedThenDeleted):
		writeErr(w, 404, err.Error())
	case errors.Is(err, store.ErrInvalidProject), errors.Is(err, store.ErrInvalidTask):
		writeErr(w, 422, err.Error())
	case err != nil:
		writeErr(w, 500, err.Error())
	default:
		if created {
			s.Hub.Publish(model.Event{Type: "orchestrate.queued", OrchestrateJob: &job})
		}
		writeJSON(w, 200, job)
	}
}
