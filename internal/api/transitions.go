package api

import (
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"claudio/internal/lifecycle"
	"claudio/internal/model"
	"claudio/internal/store"
)

// words turns a trigger or status name into prose: underscores become spaces.
func words(s string) string { return strings.ReplaceAll(s, "_", " ") }

// errMissingArgs is a transition request that lacks what its trigger needs (422).
var errMissingArgs = errors.New("missing arguments")

// validClaimAgent checks the agent a claim names: "" (a runner that predates run statistics),
// claude or agy. Both claim entry points use it, so both answer 422 for anything else.
func validClaimAgent(agent string) error {
	if agent != "" && agent != model.AgentClaude && agent != model.AgentAgy {
		return fmt.Errorf("%w: agent must be %s or %s", errMissingArgs, model.AgentClaude, model.AgentAgy)
	}
	return nil
}

// transitionArgs builds the arguments a trigger takes from the request body.
func transitionArgs(t lifecycle.Trigger, req model.TransitionRequest) (lifecycle.Args, error) {
	if req.LeaseSeconds < 0 {
		return lifecycle.Args{}, errors.New("bad lease_seconds")
	}
	a := lifecycle.Args{
		Lease:   min(time.Duration(req.LeaseSeconds)*time.Second, model.MaxHoldLease),
		Summary: req.Summary,
		Error:   req.Error,
		Commits: req.Commits,
	}
	if t == lifecycle.Claim {
		if req.RunnerMachine == "" || req.TmuxSession == "" {
			return a, fmt.Errorf("%w: claim needs runner_machine and tmux_session", errMissingArgs)
		}
		if err := validClaimAgent(req.Agent); err != nil {
			return a, err
		}
		a.Claim = lifecycle.ClaimArgs{RunnerMachine: req.RunnerMachine, WorktreePath: req.WorktreePath,
			Branch: req.Branch, TmuxSession: req.TmuxSession, Agent: req.Agent, Model: req.Model, Effort: req.Effort}
	}
	return a, nil
}

// transition serves POST /api/tasks/{id}/transitions/{trigger}: the one way to change a
// task's status. The lifecycle table decides; this only maps the request and the errors.
func (s *Server) transition(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, 400, "bad id")
		return
	}
	trigger := lifecycle.Trigger(r.PathValue("trigger"))
	var req model.TransitionRequest
	if r.ContentLength > 0 && !readJSON(w, r, &req) {
		return
	}
	if req.Actor == "" {
		req.Actor = "user"
	}
	if !slices.Contains(model.TransitionActors, req.Actor) {
		writeErr(w, 400, "bad actor "+strconv.Quote(req.Actor))
		return
	}
	if req.Holder == model.NewTaskHolder {
		writeErr(w, 400, "holder "+strconv.Quote(req.Holder)+" is reserved")
		return
	}
	args, err := transitionArgs(trigger, req)
	switch {
	case errors.Is(err, errMissingArgs):
		writeErr(w, 422, err.Error())
		return
	case err != nil:
		writeErr(w, 400, err.Error())
		return
	}
	task, err := s.fireTask(id, trigger, store.FireOpts{Actor: req.Actor, Args: args, ExpectedRevision: req.ExpectedRevision, Holder: req.Holder})
	if err != nil {
		s.writeFireError(w, id, trigger, err)
		return
	}
	writeJSON(w, 200, task)
}

// fireTask fires one trigger and, when it went through, tells the app (task.updated, for
// every trigger, the hold lease refresh included; task.created for a task the firing created,
// the fix task of a merge conflict) and sends the push it calls for.
func (s *Server) fireTask(id int64, t lifecycle.Trigger, o store.FireOpts) (model.Task, error) {
	var task model.Task
	var created []model.Task
	var err error
	fire := func() []model.Task {
		task, created, err = s.Store.FireCreated(id, t, o)
		return []model.Task{task} // published below
	}
	// A cancel takes the task's edge off its project's deploy task.
	if cur, gerr := s.Store.GetTask(id); t == lifecycle.Cancel && gerr == nil {
		s.publishingChanges(cur.App, fire)
	} else {
		fire()
	}
	if err != nil {
		return task, err
	}
	s.Hub.Publish(model.Event{Type: "task.updated", Task: &task})
	for i := range created {
		log.Printf("task %d: %s on a merge conflict; queued fix task %d", id, t, created[i].ID)
		s.Hub.Publish(model.Event{Type: "task.created", Task: &created[i]})
	}
	s.notifyTrigger(t, task)
	s.afterTaskChanged(task)
	return task, nil
}

// writeFireError maps a Fire error to its response: 400 unknown trigger, 404 no such task, 409
// refused or lost a race (with the permitted triggers and the task as it is now), else 500.
func (s *Server) writeFireError(w http.ResponseWriter, id int64, t lifecycle.Trigger, err error) {
	switch {
	case errors.Is(err, store.ErrUnknownTrigger):
		writeErr(w, 400, "unknown trigger "+strconv.Quote(string(t)))
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, 404, err.Error())
	case errors.Is(err, store.ErrStale):
		s.writeStale(w, id, err)
	case errors.Is(err, store.ErrTransitionRefused), errors.Is(err, store.ErrConflict):
		cur, ok := s.rereadTask(w, id)
		if !ok {
			return
		}
		msg := fmt.Sprintf("cannot %s a %s task", words(string(t)), words(cur.Status))
		if t == lifecycle.Approve && cur.RevisionReviewID != nil {
			msg = store.RevisionPending(cur)
		}
		if t == lifecycle.ForceRun && cur.Forced {
			msg = "the task is already forced to run"
		}
		writeJSON(w, 409, conflictBody(msg, cur))
	default:
		writeErr(w, 500, err.Error())
	}
}

// conflictBody is the 409 body for a task in its current state.
func conflictBody(msg string, cur model.Task) model.TransitionConflict {
	permitted := make([]string, len(cur.Actions))
	for i, a := range cur.Actions {
		permitted[i] = a.Trigger
	}
	return model.TransitionConflict{Error: msg, Status: cur.Status, Permitted: permitted, Task: &cur}
}

// rereadTask reads the task again for a 409 body. When it cannot, it answers the request
// itself (404 if the task has been deleted meanwhile, else 500) and returns false.
func (s *Server) rereadTask(w http.ResponseWriter, id int64) (model.Task, bool) {
	cur, err := s.Store.GetTask(id)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, 404, err.Error())
	case err != nil:
		writeErr(w, 500, err.Error())
	default:
		return cur, true
	}
	return model.Task{}, false
}

// writeStale answers a write made from an older revision: 409, code "stale", the changed texts
// and the task, so the client can show both versions. Both come from the error, read by the
// transaction that refused: a later read could pair the fields with a newer revision, and a
// retry from it would overwrite a text nobody saw.
func (s *Server) writeStale(w http.ResponseWriter, _ int64, err error) {
	var stale *store.StaleError
	if !errors.As(err, &stale) {
		writeErr(w, 500, err.Error())
		return
	}
	body := conflictBody(err.Error(), stale.Task)
	body.Code = model.ConflictStale
	body.Fields = stale.Fields
	writeJSON(w, 409, body)
}

// expectedRevision reads ?expected_revision=, for a request without a body; 0 when absent.
func expectedRevision(r *http.Request) (int64, error) {
	v := r.URL.Query().Get("expected_revision")
	if v == "" {
		return 0, nil
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n < 0 {
		return 0, errors.New("bad expected_revision")
	}
	return n, nil
}

// logLegacy notes a call to a legacy route so the cutover can see whether anything still
// uses it. The routes are deleted once a day goes by without a line.
func logLegacy(r *http.Request, route string) {
	log.Printf("legacy route %s used by %s", route, r.RemoteAddr)
}
