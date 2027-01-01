package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strconv"
	"time"

	"claudio/internal/model"
	"claudio/internal/store"
)

const (
	defaultLoopTickInterval = time.Minute
	defaultLoopRunsLimit    = 50
	maxLoopRunsLimit        = 200
)

func (s *Server) listLoops(w http.ResponseWriter, r *http.Request) {
	ls, err := s.Store.ListLoops()
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, ls)
}

func (s *Server) createLoop(w http.ResponseWriter, r *http.Request) {
	var req model.CreateLoopRequest
	if !readJSON(w, r, &req) {
		return
	}
	lp, err := s.Store.CreateLoop(req)
	switch {
	case errors.Is(err, store.ErrSlugExists):
		writeErr(w, 409, err.Error())
	case errors.Is(err, store.ErrInvalidLoop):
		writeErr(w, 422, err.Error())
	case err != nil:
		writeErr(w, 500, err.Error())
	default:
		s.Hub.Publish(model.Event{Type: "loop.updated", Loop: &lp})
		writeJSON(w, 200, lp)
	}
}

func (s *Server) getLoop(w http.ResponseWriter, r *http.Request) {
	limit := defaultLoopRunsLimit
	if raw := r.URL.Query().Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n <= 0 {
			writeErr(w, 400, "bad limit")
			return
		}
		limit = min(n, maxLoopRunsLimit)
	}
	detail, err := s.Store.GetLoopDetail(r.PathValue("slug"), limit)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, 404, err.Error())
	case err != nil:
		writeErr(w, 500, err.Error())
	default:
		writeJSON(w, 200, detail)
	}
}

func (s *Server) updateLoop(w http.ResponseWriter, r *http.Request) {
	var req model.UpdateLoopRequest
	if !readJSON(w, r, &req) {
		return
	}
	lp, err := s.Store.UpdateLoop(r.PathValue("slug"), req)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, 404, err.Error())
	case errors.Is(err, store.ErrInvalidLoop):
		writeErr(w, 422, err.Error())
	case err != nil:
		writeErr(w, 500, err.Error())
	default:
		// Re-enabling an event loop may unblock waiting events immediately.
		if lp.Enabled && lp.Trigger == model.LoopTriggerEvent {
			if started, changed, derr := s.Store.DrainWaitingRuns(lp.ID); derr != nil {
				log.Printf("drain waiting runs for loop %s: %v", lp.Slug, derr)
			} else if changed {
				if started != nil {
					s.Hub.Publish(model.Event{Type: "task.created", Task: started})
				}
				if fresh, gerr := s.Store.GetLoop(lp.Slug); gerr == nil {
					lp = fresh
				}
			}
		}
		s.Hub.Publish(model.Event{Type: "loop.updated", Loop: &lp})
		writeJSON(w, 200, lp)
	}
}

func (s *Server) deleteLoop(w http.ResponseWriter, r *http.Request) {
	lp, err := s.Store.DeleteLoop(r.PathValue("slug"))
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, 404, err.Error())
	case err != nil:
		writeErr(w, 500, err.Error())
	default:
		s.Hub.Publish(model.Event{Type: "loop.deleted", Loop: &lp})
		w.WriteHeader(204)
	}
}

func (s *Server) runLoopNow(w http.ResponseWriter, r *http.Request) {
	var req model.RunLoopRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
		writeErr(w, 400, "bad json: "+err.Error())
		return
	}
	res, err := s.Store.RunLoopNow(r.PathValue("slug"), req)
	var openErr *store.LoopOpenError
	switch {
	case errors.As(err, &openErr):
		writeJSON(w, 409, model.LoopOpenConflict{
			Error:      openErr.Error(),
			OpenRunID:  openErr.OpenRunID,
			OpenTaskID: openErr.OpenTaskID,
		})
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, 404, err.Error())
	case errors.Is(err, store.ErrInvalidLoop), errors.Is(err, store.ErrInvalidTask):
		writeErr(w, 422, err.Error())
	case err != nil:
		writeErr(w, 500, err.Error())
	default:
		s.Hub.Publish(model.Event{Type: "task.created", Task: &res.Task})
		s.publishLoopBySlug(r.PathValue("slug"))
		writeJSON(w, 200, res)
	}
}

// attachLoopTasks serves POST /api/loops/{slug}/attach: it adds tasks from before the loop to it as
// past runs. Doing it again changes nothing.
func (s *Server) attachLoopTasks(w http.ResponseWriter, r *http.Request) {
	var req model.AttachLoopTasksRequest
	if !readJSON(w, r, &req) {
		return
	}
	slug := r.PathValue("slug")
	res, err := s.Store.AttachLoopTasks(slug, req)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, 404, err.Error())
	case errors.Is(err, store.ErrTaskInLoop):
		writeErr(w, 409, err.Error())
	case errors.Is(err, store.ErrInvalidLoop):
		writeErr(w, 422, err.Error())
	case err != nil:
		writeErr(w, 500, err.Error())
	default:
		if res.Attached > 0 {
			for _, run := range res.Runs {
				if task, err := s.Store.GetTask(*run.TaskID); err == nil {
					s.Hub.Publish(model.Event{Type: "task.updated", Task: &task})
				}
			}
			s.publishLoopBySlug(slug)
		}
		writeJSON(w, 200, res)
	}
}

func (s *Server) postLoopEvent(w http.ResponseWriter, r *http.Request) {
	var req model.LoopEventRequest
	if !readJSON(w, r, &req) {
		return
	}
	slug := r.PathValue("slug")
	res, createdTask, err := s.Store.HandleLoopEvent(slug, req)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, 404, err.Error())
	case errors.Is(err, store.ErrInvalidLoop), errors.Is(err, store.ErrInvalidTask):
		writeErr(w, 422, err.Error())
	case err != nil:
		writeErr(w, 500, err.Error())
	default:
		if createdTask != nil {
			s.Hub.Publish(model.Event{Type: "task.created", Task: createdTask})
		}
		if res.Result != model.LoopEventResultDuplicate {
			s.publishLoopBySlug(slug)
		}
		writeJSON(w, 200, res)
	}
}

func (s *Server) postLoopTask(w http.ResponseWriter, r *http.Request) {
	var req model.AddLoopTaskRequest
	if !readJSON(w, r, &req) {
		return
	}
	res, fx, err := s.Store.AddLoopTask(req)
	switch {
	case errors.Is(err, store.ErrNotLoopRunTask):
		writeErr(w, 403, err.Error())
	case errors.Is(err, store.ErrInvalidTask), errors.Is(err, store.ErrInvalidProject):
		writeErr(w, 422, err.Error())
	case transitionErrCode(err) != 0:
		writeErr(w, transitionErrCode(err), err.Error())
	case err != nil:
		writeErr(w, 500, err.Error())
	default:
		s.publishAddLoopTaskEffects(fx)
		writeJSON(w, 200, res)
	}
}

func (s *Server) createLoopTaskAnyway(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, 400, "bad id")
		return
	}
	res, fx, err := s.Store.CreateLoopTaskAnyway(r.PathValue("slug"), id)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, 404, err.Error())
	case errors.Is(err, store.ErrAlreadyCreated):
		writeErr(w, 409, err.Error())
	case errors.Is(err, store.ErrInvalidTask), errors.Is(err, store.ErrInvalidProject):
		writeErr(w, 422, err.Error())
	case transitionErrCode(err) != 0:
		writeErr(w, transitionErrCode(err), err.Error())
	case err != nil:
		writeErr(w, 500, err.Error())
	default:
		s.publishAddLoopTaskEffects(fx)
		writeJSON(w, 200, res)
	}
}

func (s *Server) publishAddLoopTaskEffects(fx store.AddLoopTaskEffects) {
	for i := range fx.CreatedTasks {
		s.Hub.Publish(model.Event{Type: "task.created", Task: &fx.CreatedTasks[i]})
	}
	for i := range fx.UpdatedTasks {
		s.Hub.Publish(model.Event{Type: "task.updated", Task: &fx.UpdatedTasks[i]})
	}
	for i := range fx.CreatedDeps {
		s.Hub.Publish(model.Event{Type: "dependency.created", Dependency: &fx.CreatedDeps[i]})
	}
	if fx.LoopID > 0 {
		s.publishLoopByID(fx.LoopID)
	}
}

func (s *Server) publishLoopBySlug(slug string) {
	if lp, err := s.Store.GetLoop(slug); err == nil {
		s.Hub.Publish(model.Event{Type: "loop.updated", Loop: &lp})
	}
}

func (s *Server) publishLoopByID(id int64) {
	if lp, err := s.Store.GetLoopByID(id); err == nil {
		s.Hub.Publish(model.Event{Type: "loop.updated", Loop: &lp})
	}
}

// afterTaskChanged runs loop side effects when a task transitions: marks empty finished runs
// as seen, drains waiting events on terminal transitions, and publishes loop.updated.
func (s *Server) afterTaskChanged(task model.Task) {
	fx, err := s.Store.OnLoopTaskChanged(task.ID, task.Status)
	if err != nil { // what it did before failing is committed, so it is still published
		log.Printf("loop hook for task %d: %v", task.ID, err)
	}
	if fx.LoopID == 0 {
		return
	}
	if fx.MarkedSeen {
		v := model.TaskViews{Viewed: []int64{task.ID}, Opened: []int64{}}
		s.Hub.Publish(model.Event{Type: "task_views.updated", TaskViews: &v})
	}
	if fx.StartedTask != nil {
		s.Hub.Publish(model.Event{Type: "task.created", Task: fx.StartedTask})
	}
	s.publishLoopByID(fx.LoopID)
}

// afterLoopRunTaskDeleted drains waiting events if a loop run's task was deleted.
func (s *Server) afterLoopRunTaskDeleted(loopID int64) {
	if loopID == 0 {
		return
	}
	started, _, err := s.Store.DrainWaitingRuns(loopID)
	if err != nil {
		log.Printf("drain waiting runs after task delete (loop %d): %v", loopID, err)
		return
	}
	if started != nil {
		s.Hub.Publish(model.Event{Type: "task.created", Task: started})
	}
	s.publishLoopByID(loopID)
}

// publishLoopDeps is Store.OnLoopDeps: the loop sibling edges the store added or removed
// without a caller to return them to.
func (s *Server) publishLoopDeps(added, removed []model.Dependency) {
	for _, d := range removed {
		s.publishDeletedDependency(d)
	}
	for i := range added {
		s.Hub.Publish(model.Event{Type: "dependency.created", Dependency: &added[i]})
	}
}

// TickLoops runs one scheduler tick and publishes any resulting task/loop events.
func (s *Server) TickLoops() error {
	res, err := s.Store.TickLoops() // res holds what was committed, also with an error
	for i := range res.CreatedTasks {
		s.Hub.Publish(model.Event{Type: "task.created", Task: &res.CreatedTasks[i]})
	}
	for _, id := range res.UpdatedLoopIDs {
		s.publishLoopByID(id)
	}
	return err
}

// RunLoops ticks immediately on startup and then once every LoopTickInterval (default 1 minute)
// until ctx is cancelled.
func (s *Server) RunLoops(ctx context.Context) {
	interval := s.LoopTickInterval
	if interval <= 0 {
		interval = defaultLoopTickInterval
	}
	if err := s.TickLoops(); err != nil {
		log.Printf("tick loops: %v", err)
	}
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := s.TickLoops(); err != nil {
				log.Printf("tick loops: %v", err)
			}
		}
	}
}
