package api

import (
	"errors"
	"net/http"
	"strconv"

	"claudio/internal/model"
	"claudio/internal/store"
)

func (s *Server) listApps(w http.ResponseWriter, r *http.Request) {
	ps, err := s.Store.ListApps()
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, ps)
}

func (s *Server) appGraph(w http.ResponseWriter, r *http.Request) {
	g, err := s.Store.AppGraph(r.PathValue("app"))
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, g)
}

func (s *Server) listTasks(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	ts, err := s.Store.ListTasks(q.Get("status"), q.Get("runner_machine"))
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, ts)
}

func (s *Server) createTask(w http.ResponseWriter, r *http.Request) {
	var req model.CreateTaskRequest
	if !readJSON(w, r, &req) {
		return
	}
	task, err := s.Store.CreateTask(req)
	switch {
	case errors.Is(err, store.ErrInvalidTask):
		writeErr(w, 422, err.Error())
	case err != nil:
		writeErr(w, 500, err.Error())
	default:
		s.Hub.Publish(model.Event{Type: "task.created", Task: &task})
		writeJSON(w, 200, task)
	}
}

func (s *Server) updateTask(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, 400, "bad id")
		return
	}
	var req model.UpdateTaskRequest
	if !readJSON(w, r, &req) {
		return
	}
	task, err := s.Store.UpdateTask(id, req)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, 404, err.Error())
	case errors.Is(err, store.ErrInvalidTask):
		writeErr(w, 422, err.Error())
	case err != nil:
		writeErr(w, 500, err.Error())
	default:
		s.Hub.Publish(model.Event{Type: "task.updated", Task: &task})
		writeJSON(w, 200, task)
	}
}

func (s *Server) deleteTask(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, 400, "bad id")
		return
	}
	task, err := s.Store.DeleteTask(id)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, 404, err.Error())
	case err != nil:
		writeErr(w, 500, err.Error())
	default:
		s.Hub.Publish(model.Event{Type: "task.deleted", Task: &task})
		w.WriteHeader(204)
	}
}

func (s *Server) addDependency(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, 400, "bad id")
		return
	}
	var req model.AddDependencyRequest
	if !readJSON(w, r, &req) {
		return
	}
	dep, err := s.Store.AddDependency(id, req)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, 404, err.Error())
	case errors.Is(err, store.ErrCycle), errors.Is(err, store.ErrInvalidTask):
		writeErr(w, 422, err.Error())
	case err != nil:
		writeErr(w, 500, err.Error())
	default:
		s.Hub.Publish(model.Event{Type: "dependency.created", Dependency: &dep})
		writeJSON(w, 200, dep)
	}
}

func (s *Server) deleteDependency(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, 400, "bad id")
		return
	}
	dep, err := s.Store.DeleteDependency(id)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, 404, err.Error())
	case err != nil:
		writeErr(w, 500, err.Error())
	default:
		s.Hub.Publish(model.Event{Type: "dependency.deleted", Dependency: &dep})
		w.WriteHeader(204)
	}
}

func (s *Server) orchestrateApp(w http.ResponseWriter, r *http.Request) {
	var req model.OrchestrateRequest
	if r.ContentLength > 0 {
		if !readJSON(w, r, &req) {
			return
		}
	}
	job, err := s.Store.QueueOrchestrate(r.PathValue("app"), req)
	if err != nil {
		writeErr(w, 422, err.Error())
		return
	}
	s.Hub.Publish(model.Event{Type: "orchestrate.queued", OrchestrateJob: &job})
	writeJSON(w, 200, job)
}

func (s *Server) applySuggestions(w http.ResponseWriter, r *http.Request) {
	var req model.SuggestionsRequest
	if !readJSON(w, r, &req) {
		return
	}
	tasks, deps, err := s.Store.ApplySuggestions(r.PathValue("app"), req)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	for i := range tasks {
		s.Hub.Publish(model.Event{Type: "task.created", Task: &tasks[i]})
	}
	for i := range deps {
		s.Hub.Publish(model.Event{Type: "dependency.created", Dependency: &deps[i]})
	}
	if req.JobID > 0 {
		if job, err := s.Store.GetOrchestrateJob(req.JobID); err == nil {
			s.Hub.Publish(model.Event{Type: "orchestrate.updated", OrchestrateJob: &job})
		}
	}
	writeJSON(w, 200, map[string]any{"tasks": tasks, "dependencies": deps})
}

func (s *Server) claimTask(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, 400, "bad id")
		return
	}
	var req model.ClaimRequest
	if !readJSON(w, r, &req) {
		return
	}
	task, err := s.Store.ClaimTask(id, req)
	switch {
	case errors.Is(err, store.ErrAlreadyClaimed):
		writeJSON(w, 409, task)
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, 404, err.Error())
	case err != nil:
		writeErr(w, 500, err.Error())
	default:
		s.Hub.Publish(model.Event{Type: "task.updated", Task: &task})
		writeJSON(w, 200, task)
	}
}

func (s *Server) completeTask(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, 400, "bad id")
		return
	}
	var req model.CompleteRequest
	if r.ContentLength > 0 {
		if !readJSON(w, r, &req) {
			return
		}
	}
	before, err := s.Store.GetTask(id)
	var task model.Task
	if err == nil {
		task, err = s.Store.CompleteTask(id, req.Summary)
	}
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, 404, err.Error())
	case err != nil:
		writeErr(w, 500, err.Error())
	default:
		s.Hub.Publish(model.Event{Type: "task.updated", Task: &task})
		s.notifyTask(before, task)
		writeJSON(w, 200, task)
	}
}

func (s *Server) markMerged(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, 400, "bad id")
		return
	}
	var req model.MergedRequest
	if !readJSON(w, r, &req) {
		return
	}
	before, err := s.Store.GetTask(id)
	var task model.Task
	if err == nil {
		task, err = s.Store.MarkMerged(id, req)
	}
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, 404, err.Error())
	case err != nil:
		writeErr(w, 500, err.Error())
	default:
		s.Hub.Publish(model.Event{Type: "task.updated", Task: &task})
		s.notifyTask(before, task)
		writeJSON(w, 200, task)
	}
}
