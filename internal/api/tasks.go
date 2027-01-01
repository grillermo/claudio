package api

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"claudio/internal/lifecycle"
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
	var task model.Task
	var created bool
	var err error
	create := func() []model.Task {
		task, created, err = s.Store.CreateTaskOnce(req)
		return nil
	}
	// In a project, its deploy task is made to wait for the new one. The project's app is the
	// stored spelling; the request's may be another ("new-app" for "New App").
	var project model.Project
	perr := store.ErrNotFound
	if req.ProjectID != nil {
		project, perr = s.Store.GetProject(*req.ProjectID)
	}
	if perr == nil {
		s.publishingChanges(project.App, create)
	} else {
		create()
	}
	conflict := func(code, msg string) {
		body := conflictBody(msg, task)
		body.Code = code
		writeJSON(w, 409, body)
	}
	switch {
	case errors.Is(err, store.ErrKeyReused):
		conflict(model.ConflictKeyReused, fmt.Sprintf("this was already created as task #%d in %s", task.ID, task.App))
	case errors.Is(err, store.ErrFixExists):
		conflict(model.ConflictFixExists, fmt.Sprintf("task #%d is already fixing this problem", task.ID))
	case errors.Is(err, store.ErrNothingToFix):
		conflict(model.ConflictNothingToFix, fmt.Sprintf("task #%d no longer needs a fix: it is %s", task.ID, words(task.Status)))
	case errors.Is(err, store.ErrNotFound), errors.Is(err, store.ErrCreatedThenDeleted):
		writeErr(w, 404, err.Error())
	case errors.Is(err, store.ErrInvalidTask):
		writeErr(w, 422, err.Error())
	case err != nil:
		writeErr(w, 500, err.Error())
	default:
		if created {
			s.Hub.Publish(model.Event{Type: "task.created", Task: &task})
		}
		writeJSON(w, 200, task)
	}
}

// updateTask serves PATCH /api/tasks/{id}: title and prompt, and only while the task is
// holdable (a started task's prompt was already handed to its agent), and app, only while the
// orchestrator has not placed the draft (else 409, code "app_locked"). With base_revision, a text
// or app
// changed by someone else since is answered 409 with code "stale". A body with status is
// the legacy way to change status: it maps to a trigger inside Store.UpdateTask until the
// cutover removes it; its refusals are 409, and needs_review has no trigger.
func (s *Server) updateTask(w http.ResponseWriter, r *http.Request) {
	id, ok := taskID(w, r)
	if !ok {
		return
	}
	var req model.UpdateTaskRequest
	if !readJSON(w, r, &req) {
		return
	}
	if req.Status != nil {
		logLegacy(r, "PATCH status")
		if *req.Status == model.TaskStatusNeedsReview { // no trigger leads there from the app
			cur, err := s.Store.GetTask(id)
			if err != nil {
				s.writeFireError(w, id, "", err)
				return
			}
			writeJSON(w, 409, conflictBody("cannot set status needs review by hand", cur))
			return
		}
	}
	var task model.Task
	var moved store.MoveEffects
	var err error
	edit := func() []model.Task {
		task, moved, err = s.Store.EditTaskEffects(id, req)
		return append([]model.Task{task}, moved.Tasks...) // published below
	}
	// A legacy status change can rewire the project's deploy task.
	if cur, gerr := s.Store.GetTask(id); req.Status != nil && gerr == nil {
		s.publishingChanges(cur.App, edit)
	} else {
		edit()
	}
	switch {
	case errors.Is(err, store.ErrStale):
		s.writeStale(w, id, err)
	case errors.Is(err, store.ErrAppLocked):
		cur, ok := s.rereadTask(w, id)
		if !ok {
			return
		}
		body := conflictBody(err.Error(), cur)
		body.Code = model.ConflictAppLocked
		writeJSON(w, 409, body)
	case errors.Is(err, store.ErrNotEditable):
		cur, ok := s.rereadTask(w, id)
		if !ok {
			return
		}
		writeJSON(w, 409, conflictBody(fmt.Sprintf("cannot edit a %s task", words(cur.Status)), cur))
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, 404, err.Error())
	case errors.Is(err, store.ErrInvalidTask):
		writeErr(w, 422, err.Error())
	case errors.Is(err, store.ErrTransitionRefused), errors.Is(err, store.ErrConflict):
		now, ok := s.rereadTask(w, id)
		if !ok {
			return
		}
		msg := fmt.Sprintf("cannot change the status of a %s task", words(now.Status))
		if now.RevisionReviewID != nil && *req.Status == model.TaskStatusQueued {
			msg = store.RevisionPending(now)
		}
		writeJSON(w, 409, conflictBody(msg, now))
	case err != nil:
		writeErr(w, 500, err.Error())
	default:
		s.Hub.Publish(model.Event{Type: "task.updated", Task: &task})
		for i := range moved.Removed {
			s.Hub.Publish(model.Event{Type: "dependency.deleted", Dependency: &moved.Removed[i]})
		}
		for i := range moved.Tasks {
			s.Hub.Publish(model.Event{Type: "task.updated", Task: &moved.Tasks[i]})
		}
		if req.Status != nil {
			s.afterTaskChanged(task)
		}
		writeJSON(w, 200, task)
	}
}

// deleteTask serves DELETE /api/tasks/{id}. ?expected_revision= refuses (409, code "stale") to
// delete a task that changed after the client read it.
func (s *Server) deleteTask(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, 400, "bad id")
		return
	}
	expected, err := expectedRevision(r)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	loopID, _ := s.Store.LoopIDForTask(id) // the delete clears the run's reference
	task, effects, err := s.Store.DeleteTaskEffects(id, expected)
	switch {
	case errors.Is(err, store.ErrStale):
		s.writeStale(w, id, err)
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, 404, err.Error())
	case err != nil:
		writeErr(w, 500, err.Error())
	default:
		s.Hub.Publish(model.Event{Type: "task.deleted", Task: &task})
		for i := range effects.DeletedQuestions {
			s.Hub.Publish(model.Event{Type: "question.deleted", Question: &effects.DeletedQuestions[i]})
		}
		for i := range effects.Demoted {
			s.Hub.Publish(model.Event{Type: "task.updated", Task: &effects.Demoted[i]})
		}
		s.publishUpdated(slices.DeleteFunc(effects.WaitingTaskIDs, func(id int64) bool {
			return slices.ContainsFunc(effects.Demoted, func(t model.Task) bool { return t.ID == id })
		}))
		if slices.ContainsFunc(effects.DeletedQuestions, func(q model.Question) bool { return q.Status == model.StatusOpen }) {
			s.notifyBadge()
		}
		s.afterLoopRunTaskDeleted(loopID)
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
	var dep model.Dependency
	var joined []model.Task
	add := func() []model.Task {
		dep, joined, err = s.Store.AddUserDependency(id, req)
		return joined // published below
	}
	// The edge changes the waiting task, and may rewire a project's deploy task.
	if cur, gerr := s.Store.GetTask(id); gerr == nil {
		s.publishingChanges(cur.App, add)
	} else {
		add()
	}
	if err != nil {
		writeAddDependencyErr(w, err)
		return
	}
	s.publishAddedDependency(dep, joined)
	writeJSON(w, 200, dep)
}

func writeAddDependencyErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, 404, err.Error())
	case errors.Is(err, store.ErrCycle), errors.Is(err, store.ErrInvalidTask):
		writeErr(w, 422, err.Error())
	case transitionErrCode(err) != 0:
		writeErr(w, transitionErrCode(err), err.Error())
	default:
		writeErr(w, 500, err.Error())
	}
}

// publishAddedDependency announces a new edge and the tasks that joined a project through it.
func (s *Server) publishAddedDependency(dep model.Dependency, joined []model.Task) {
	s.Hub.Publish(model.Event{Type: "dependency.created", Dependency: &dep})
	for i := range joined {
		s.Hub.Publish(model.Event{Type: "task.updated", Task: &joined[i]})
	}
}

// publishDeletedDependency announces a removed edge and the task that waited on it, whose
// revision the removal raised.
func (s *Server) publishDeletedDependency(dep model.Dependency) {
	s.Hub.Publish(model.Event{Type: "dependency.deleted", Dependency: &dep})
	s.publishUpdated([]int64{dep.TaskID})
}

// repointDependency serves PATCH /api/dependencies/{id}: another task waits on the edge's
// upstream instead. It answers with the edge that replaced the old one, which has a new id.
func (s *Server) repointDependency(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, 400, "bad id")
		return
	}
	var req model.RepointDependencyRequest
	if !readJSON(w, r, &req) {
		return
	}
	var old, dep model.Dependency
	var joined []model.Task
	repoint := func() []model.Task {
		old, dep, joined, err = s.Store.RepointUserDependency(id, req.TaskID)
		return append([]model.Task{{ID: old.TaskID}}, joined...) // published below
	}
	// The edge changes the new waiting task, and may rewire a project's deploy task.
	if cur, gerr := s.Store.GetTask(req.TaskID); gerr == nil {
		s.publishingChanges(cur.App, repoint)
	} else {
		repoint()
	}
	if err != nil {
		writeAddDependencyErr(w, err)
		return
	}
	if dep.ID != old.ID {
		s.publishDeletedDependency(old)
		s.publishAddedDependency(dep, joined)
	}
	writeJSON(w, 200, dep)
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
		s.publishDeletedDependency(dep)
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
	var job model.OrchestrateJob
	var err error
	// Queuing a failed job again also changes the drafts that wait for it.
	s.publishingChanges(r.PathValue("app"), func() []model.Task {
		job, err = s.Store.QueueOrchestrate(r.PathValue("app"), req)
		return nil
	})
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
	var res model.SuggestionsResult
	var err error
	s.publishingChanges(r.PathValue("app"), func() []model.Task {
		res, err = s.Store.ApplySuggestions(r.PathValue("app"), req)
		return nil
	})
	for i := range res.Tasks {
		s.Hub.Publish(model.Event{Type: "task.created", Task: &res.Tasks[i]})
	}
	for i := range res.Dependencies {
		s.Hub.Publish(model.Event{Type: "dependency.created", Dependency: &res.Dependencies[i]})
	}
	s.publishRevisionPass(res)
	if res.Review != nil { // the answer carries its address
		b := s.withURL(brief(*res.Review))
		res.Review = &b
	}
	for i := range res.RemovedDependencies { // by a move; publishingChanges announced its tasks
		s.Hub.Publish(model.Event{Type: "dependency.deleted", Dependency: &res.RemovedDependencies[i]})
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

// taskID reads {id}, writing the 400 itself.
func taskID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, 400, "bad id")
		return 0, false
	}
	return id, true
}

// claimTask serves POST /api/tasks/{id}/claim: the legacy wrapper of the claim trigger. A
// refused claim answers 409 with the task itself, as the runner reads it.
func (s *Server) claimTask(w http.ResponseWriter, r *http.Request) {
	logLegacy(r, "/claim")
	id, ok := taskID(w, r)
	if !ok {
		return
	}
	var req model.ClaimRequest
	if !readJSON(w, r, &req) {
		return
	}
	if err := validClaimAgent(req.Agent); err != nil {
		writeErr(w, 422, err.Error())
		return
	}
	task, err := s.fireTask(id, lifecycle.Claim, store.FireOpts{Actor: lifecycle.ActorRunner,
		Args: lifecycle.Args{Claim: lifecycle.ClaimArgs(req)}})
	if errors.Is(err, store.ErrTransitionRefused) || errors.Is(err, store.ErrConflict) {
		cur, gerr := s.Store.GetTask(id)
		if gerr != nil {
			writeErr(w, 500, gerr.Error())
			return
		}
		writeJSON(w, 409, cur)
		return
	}
	if err != nil {
		s.writeFireError(w, id, lifecycle.Claim, err)
		return
	}
	writeJSON(w, 200, task)
}

// completeTask serves POST /api/tasks/{id}/complete: the legacy wrapper of complete (from
// running) and retry_merge (from needs_review). A task in any other status answers 409.
func (s *Server) completeTask(w http.ResponseWriter, r *http.Request) {
	logLegacy(r, "/complete")
	id, ok := taskID(w, r)
	if !ok {
		return
	}
	var req model.CompleteRequest
	if r.ContentLength > 0 && !readJSON(w, r, &req) {
		return
	}
	cur, err := s.Store.GetTask(id)
	if err != nil {
		s.writeFireError(w, id, lifecycle.Complete, err)
		return
	}
	trigger := lifecycle.Complete
	if cur.Status == model.TaskStatusNeedsReview {
		trigger = lifecycle.RetryMerge
	}
	task, err := s.fireTask(id, trigger, store.FireOpts{Actor: lifecycle.ActorAgent,
		Args: lifecycle.Args{Summary: strings.TrimSpace(req.Summary)}})
	if err != nil {
		s.writeFireError(w, id, trigger, err)
		return
	}
	writeJSON(w, 200, task)
}

// mergedTrigger picks the trigger a legacy POST /merged stands for from the task's status.
func mergedTrigger(ok bool, status string) (lifecycle.Trigger, bool) {
	if ok {
		return lifecycle.Merged, true
	}
	switch status {
	case model.TaskStatusCompleting:
		return lifecycle.MergeFailed, true
	case model.TaskStatusRunning:
		return lifecycle.SessionLost, true
	case model.TaskStatusQueued:
		return lifecycle.LaunchFailed, true
	}
	return "", false
}

// markMerged serves POST /api/tasks/{id}/merged: the legacy wrapper of merged, merge_failed,
// session_lost and launch_failed, picked from the task's status.
func (s *Server) markMerged(w http.ResponseWriter, r *http.Request) {
	logLegacy(r, "/merged")
	id, ok := taskID(w, r)
	if !ok {
		return
	}
	var req model.MergedRequest
	if !readJSON(w, r, &req) {
		return
	}
	cur, err := s.Store.GetTask(id)
	if err != nil {
		s.writeFireError(w, id, lifecycle.Merged, err)
		return
	}
	trigger, ok := mergedTrigger(req.OK, cur.Status)
	if !ok {
		writeJSON(w, 409, conflictBody(fmt.Sprintf("cannot report a failed merge of a %s task", words(cur.Status)), cur))
		return
	}
	task, err := s.fireTask(id, trigger, store.FireOpts{Actor: lifecycle.ActorRunner, Args: lifecycle.Args{Error: req.Error}})
	if err != nil {
		s.writeFireError(w, id, trigger, err)
		return
	}
	writeJSON(w, 200, task)
}

// holdTask serves POST /api/tasks/{id}/hold: the legacy wrapper of hold (a second call is the
// heartbeat that refreshes the lease). The optional body is a model.HoldRequest.
func (s *Server) holdTask(w http.ResponseWriter, r *http.Request) {
	logLegacy(r, "/hold")
	id, ok := taskID(w, r)
	if !ok {
		return
	}
	var req model.HoldRequest
	if r.ContentLength > 0 && !readJSON(w, r, &req) {
		return
	}
	args, err := transitionArgs(lifecycle.Hold, model.TransitionRequest{LeaseSeconds: req.LeaseSeconds})
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	task, err := s.fireTask(id, lifecycle.Hold, store.FireOpts{Actor: lifecycle.ActorUser, Args: args})
	if err != nil {
		s.writeFireError(w, id, lifecycle.Hold, err)
		return
	}
	writeJSON(w, 200, task)
}

// putTaskPriority serves PUT /api/tasks/{id}/priority: where the task stands among the queued
// tasks that are ready to run (model.Task.Priority).
func (s *Server) putTaskPriority(w http.ResponseWriter, r *http.Request) {
	id, ok := taskID(w, r)
	if !ok {
		return
	}
	var req model.SetPriorityRequest
	if !readJSON(w, r, &req) {
		return
	}
	if req.Priority == nil {
		writeErr(w, 422, "priority required")
		return
	}
	task, changed, err := s.Store.SetTaskPriority(id, *req.Priority)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, 404, err.Error())
	case err != nil:
		writeErr(w, 500, err.Error())
	default:
		if changed {
			s.Hub.Publish(model.Event{Type: "task.updated", Task: &task})
		}
		writeJSON(w, 200, task)
	}
}

// putTaskOrder serves PUT /api/tasks/order: it gives the listed queued tasks the priorities that
// make them run in that order, and answers them in it.
func (s *Server) putTaskOrder(w http.ResponseWriter, r *http.Request) {
	s.putOrder(w, r, s.Store.SetTaskOrder)
}

// putPlacementOrder serves PUT /api/tasks/placement-order: the orchestrator places the listed drafts
// in that order (model.Task.PlacementOrder). It answers them in it.
func (s *Server) putPlacementOrder(w http.ResponseWriter, r *http.Request) {
	s.putOrder(w, r, s.Store.SetPlacementOrder)
}

// putOrder reads a list of tasks the user arranged, saves it with set and publishes the tasks that changed.
func (s *Server) putOrder(w http.ResponseWriter, r *http.Request, set func(ids []int64) (ordered, changed []model.Task, err error)) {
	var req model.SetTaskOrderRequest
	if !readJSON(w, r, &req) {
		return
	}
	if len(req.TaskIDs) == 0 {
		writeErr(w, 422, "task_ids required")
		return
	}
	seen := make(map[int64]bool, len(req.TaskIDs))
	for _, id := range req.TaskIDs {
		if seen[id] {
			writeErr(w, 422, fmt.Sprintf("task %d is listed twice", id))
			return
		}
		seen[id] = true
	}
	tasks, changed, err := set(req.TaskIDs)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	for i := range changed {
		s.Hub.Publish(model.Event{Type: "task.updated", Task: &changed[i]})
	}
	writeJSON(w, 200, tasks)
}

// releaseTask serves POST /api/tasks/{id}/release: the legacy wrapper of release. A task that
// is not on hold is returned unchanged with 200, as before; the new route answers 409.
func (s *Server) releaseTask(w http.ResponseWriter, r *http.Request) {
	logLegacy(r, "/release")
	id, ok := taskID(w, r)
	if !ok {
		return
	}
	cur, err := s.Store.GetTask(id)
	if err != nil {
		s.writeFireError(w, id, lifecycle.Release, err)
		return
	}
	if cur.Status != model.TaskStatusOnHold {
		writeJSON(w, 200, cur)
		return
	}
	task, err := s.fireTask(id, lifecycle.Release, store.FireOpts{Actor: lifecycle.ActorUser})
	if err != nil {
		s.writeFireError(w, id, lifecycle.Release, err)
		return
	}
	writeJSON(w, 200, task)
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

// releaseExpiredHolds releases the holds whose lease ran out and tells the app and the runner's
// long poll. ReleaseHolds, reads and the runner call it, so a hold from an app that went away does not outlive its lease.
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
