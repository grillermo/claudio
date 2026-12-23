package api

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"claudio/internal/model"
	"claudio/internal/store"
)

func (s *Server) listApps(w http.ResponseWriter, r *http.Request) {
	if err := s.releaseExpiredHolds(); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	ps, err := s.Store.ListApps()
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, ps)
}

func (s *Server) appGraph(w http.ResponseWriter, r *http.Request) {
	if err := s.releaseExpiredHolds(); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	g, err := s.Store.AppGraph(r.PathValue("app"))
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, g)
}

// maxTaskPage caps limit on GET /api/tasks?status=done&limit=N.
const maxTaskPage = 200

func (s *Server) listTasks(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if q.Has("limit") || q.Has("before") || strings.TrimSpace(q.Get("q")) != "" {
		s.listDoneTasksPage(w, r)
		return
	}
	if err := s.releaseExpiredHolds(); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	ts, err := s.Store.ListTasks(q.Get("status"), q.Get("runner_machine"))
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, ts)
}

// searchStatuses maps the status of a search (GET /api/tasks?q=...) to the statuses it
// covers: done (the Completed tab), active (every status but done and cancelled) or all
// (both). ok is false for any other status.
func searchStatuses(status string) (statuses []string, ok bool) {
	switch status {
	case model.TaskStatusDone:
		return []string{model.TaskStatusDone}, true
	case "active":
		return model.ActiveTaskStatuses, true
	case "all":
		return append([]string{model.TaskStatusDone}, model.ActiveTaskStatuses...), true
	}
	return nil, false
}

// listDoneTasksPage serves GET /api/tasks?status=done&limit=N[&before=cursor][&q=query] with a
// model.TaskPage. Without limit, before and q, listTasks answers the plain list as before.
// With a non-blank q it is a fuzzy search ranked best first (store.SearchTasks), and before
// is a model.SearchCursor; a search may also use status=active or status=all (see
// searchStatuses). A blank q pages done tasks newest first with a model.TaskCursor.
func (s *Server) listDoneTasksPage(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	query := strings.TrimSpace(q.Get("q"))
	statuses, ok := searchStatuses(q.Get("status"))
	if query == "" {
		ok = q.Get("status") == model.TaskStatusDone
	}
	if !ok || q.Get("runner_machine") != "" {
		writeErr(w, 400, "limit and before need status=done, q needs status=done, active or all, and neither takes runner_machine")
		return
	}
	limit, err := strconv.Atoi(q.Get("limit"))
	if q.Get("limit") == "" {
		limit, err = 20, nil
	}
	if err != nil || limit <= 0 {
		writeErr(w, 400, "bad limit")
		return
	}
	limit = min(limit, maxTaskPage)
	if query != "" {
		var after *model.SearchCursor
		if b := q.Get("before"); b != "" {
			c, err := model.ParseSearchCursor(b)
			if err != nil {
				writeErr(w, 400, err.Error())
				return
			}
			after = &c
		}
		page, err := s.Store.SearchTasks(query, statuses, limit, after)
		if err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		writeJSON(w, 200, page)
		return
	}
	var before *model.TaskCursor
	if b := q.Get("before"); b != "" {
		c, err := model.ParseTaskCursor(b)
		if err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		before = &c
	}
	page, err := s.Store.ListDoneTasksPage(limit, before)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, page)
}

// getTask serves GET /api/tasks/{id}: one task, any status.
func (s *Server) getTask(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, 400, "bad id")
		return
	}
	if err := s.releaseExpiredHolds(); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	task, err := s.Store.GetTask(id)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, 404, err.Error())
	case err != nil:
		writeErr(w, 500, err.Error())
	default:
		writeJSON(w, 200, task)
	}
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
	case transitionErrCode(err) != 0:
		writeErr(w, transitionErrCode(err), err.Error())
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
	dep, joined, err := s.Store.AddUserDependency(id, req)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, 404, err.Error())
	case errors.Is(err, store.ErrCycle), errors.Is(err, store.ErrInvalidTask):
		writeErr(w, 422, err.Error())
	case transitionErrCode(err) != 0:
		writeErr(w, transitionErrCode(err), err.Error())
	case err != nil:
		writeErr(w, 500, err.Error())
	default:
		s.Hub.Publish(model.Event{Type: "dependency.created", Dependency: &dep})
		for i := range joined {
			s.Hub.Publish(model.Event{Type: "task.updated", Task: &joined[i]})
		}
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
	res, err := s.Store.ApplySuggestions(r.PathValue("app"), req)
	for i := range res.Tasks {
		s.Hub.Publish(model.Event{Type: "task.created", Task: &res.Tasks[i]})
	}
	for i := range res.Dependencies {
		s.Hub.Publish(model.Event{Type: "dependency.created", Dependency: &res.Dependencies[i]})
	}
	if req.JobID > 0 { // also when the pass was rejected: its job has failed
		if job, err := s.Store.GetOrchestrateJob(req.JobID); err == nil {
			s.Hub.Publish(model.Event{Type: "orchestrate.updated", OrchestrateJob: &job})
		}
	}
	switch {
	case errors.Is(err, store.ErrStalePass):
		writeErr(w, 409, err.Error())
	case errors.Is(err, store.ErrInvalidTask), errors.Is(err, store.ErrInvalidProject):
		writeErr(w, 422, err.Error())
	case transitionErrCode(err) != 0:
		writeErr(w, transitionErrCode(err), err.Error())
	case err != nil:
		writeErr(w, 500, err.Error())
	default:
		writeJSON(w, 200, res)
	}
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
	case transitionErrCode(err) != 0:
		writeErr(w, transitionErrCode(err), err.Error())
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
	case transitionErrCode(err) != 0:
		writeErr(w, transitionErrCode(err), err.Error())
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
	case transitionErrCode(err) != 0:
		writeErr(w, transitionErrCode(err), err.Error())
	case err != nil:
		writeErr(w, 500, err.Error())
	default:
		s.Hub.Publish(model.Event{Type: "task.updated", Task: &task})
		s.notifyTask(before, task)
		writeJSON(w, 200, task)
	}
}

// holdTask serves POST /api/tasks/{id}/hold: the app holds a draft or queued task while the
// user edits it, and calls it again as a heartbeat to refresh the lease. The optional body is
// a model.HoldRequest. 409 when the task has started.
func (s *Server) holdTask(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, 400, "bad id")
		return
	}
	var req model.HoldRequest
	if r.ContentLength > 0 {
		if !readJSON(w, r, &req) {
			return
		}
	}
	if req.LeaseSeconds < 0 {
		writeErr(w, 400, "bad lease_seconds")
		return
	}
	lease := min(time.Duration(req.LeaseSeconds)*time.Second, model.MaxHoldLease)
	task, err := s.Store.HoldTask(id, lease)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, 404, err.Error())
	case errors.Is(err, store.ErrTaskStarted):
		writeErr(w, 409, err.Error())
	case transitionErrCode(err) != 0:
		writeErr(w, transitionErrCode(err), err.Error())
	case err != nil:
		writeErr(w, 500, err.Error())
	default:
		s.Hub.Publish(model.Event{Type: "task.updated", Task: &task}) // hold_until moved, at least
		writeJSON(w, 200, task)
	}
}

// releaseTask serves POST /api/tasks/{id}/release: the hold ends and the task goes back to
// its prev_status. A task that is not on hold is returned unchanged.
func (s *Server) releaseTask(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, 400, "bad id")
		return
	}
	before, _ := s.Store.GetTask(id)
	task, err := s.Store.ReleaseTask(id)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, 404, err.Error())
	case transitionErrCode(err) != 0:
		writeErr(w, transitionErrCode(err), err.Error())
	case err != nil:
		writeErr(w, 500, err.Error())
	default:
		if before.Status == model.TaskStatusOnHold {
			s.Hub.Publish(model.Event{Type: "task.updated", Task: &task})
		}
		writeJSON(w, 200, task)
	}
}

// transitionErrCode is the status for an error store.fire returned: 409 for a refused or
// conflicted transition, 400 for an unknown trigger, 0 for any other error. Every route whose
// store call can reach fire checks it before answering 500.
func transitionErrCode(err error) int {
	switch {
	case errors.Is(err, store.ErrTransitionRefused), errors.Is(err, store.ErrConflict):
		return http.StatusConflict
	case errors.Is(err, store.ErrUnknownTrigger):
		return http.StatusBadRequest
	}
	return 0
}

// releaseExpiredHolds releases the holds whose lease ran out and tells the app. Reads and
// the runner call it, so a hold from an app that went away does not outlive its lease.
func (s *Server) releaseExpiredHolds() error {
	released, err := s.Store.ReleaseExpiredHolds()
	for i := range released {
		s.Hub.Publish(model.Event{Type: "task.updated", Task: &released[i]})
	}
	return err
}

// listTransitions serves GET /api/tasks/{id}/transitions: the task's status history, oldest
// first. For debugging; nothing in the app calls it.
func (s *Server) listTransitions(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, 400, "bad id")
		return
	}
	out, err := s.Store.ListTransitions(id)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, 404, err.Error())
	case err != nil:
		writeErr(w, 500, err.Error())
	default:
		writeJSON(w, 200, out)
	}
}
