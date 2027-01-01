package api

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"unicode"

	"claudio/internal/model"
	"claudio/internal/store"
)

// maxStatsPending caps limit on GET /api/runner/stats-pending.
const maxStatsPending = 100

// putRuns serves PUT /api/tasks/{id}/runs for the runner: {"runs":[…]} upserts them, {"none":true}
// marks a task whose agent files were gone. It answers the task's runs, and publishes no event:
// no task view shows run data.
func (s *Server) putRuns(w http.ResponseWriter, r *http.Request) {
	id, ok := taskID(w, r)
	if !ok {
		return
	}
	var req model.PutRunsRequest
	if !readJSON(w, r, &req) {
		return
	}
	if req.None == (len(req.Runs) > 0) {
		writeErr(w, 422, `send either "runs" or "none": true`)
		return
	}
	var err error
	if req.None {
		err = s.Store.MarkRunsNone(id)
	} else {
		_, err = s.Store.UpsertTaskRuns(id, req.Runs)
	}
	s.writeRuns(w, id, err)
}

// putOrchestratorRuns serves PUT /api/orchestrate/jobs/{id}/runs for the runner: {"runs":[…]}
// upserts the agent sessions of the job's pass. It answers all the job's sessions, and publishes no
// event: no queue view shows run data.
func (s *Server) putOrchestratorRuns(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, 400, "bad id")
		return
	}
	var req model.PutRunsRequest
	if !readJSON(w, r, &req) {
		return
	}
	if req.None || len(req.Runs) == 0 {
		writeErr(w, 422, `send "runs" with at least one session`)
		return
	}
	runs, err := s.Store.UpsertOrchestratorRuns(id, req.Runs)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, 404, err.Error())
	case errors.Is(err, store.ErrInvalidRun):
		writeErr(w, 422, err.Error())
	case err != nil:
		writeErr(w, 500, err.Error())
	default:
		writeJSON(w, 200, runs)
	}
}

// getRuns serves GET /api/tasks/{id}/runs: the task's runs with usage, oldest first.
func (s *Server) getRuns(w http.ResponseWriter, r *http.Request) {
	id, ok := taskID(w, r)
	if !ok {
		return
	}
	s.writeRuns(w, id, nil)
}

// writeRuns answers err when it is one, else the task's runs.
func (s *Server) writeRuns(w http.ResponseWriter, id int64, err error) {
	if err == nil {
		var runs []model.TaskRun
		if runs, err = s.Store.ListTaskRuns(id); err == nil {
			writeJSON(w, 200, runs)
			return
		}
	}
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, 404, err.Error())
	case errors.Is(err, store.ErrInvalidRun):
		writeErr(w, 422, err.Error())
	default:
		writeErr(w, 500, err.Error())
	}
}

// statsPending serves GET /api/runner/stats-pending?machine=&limit=: the tasks a runner should
// collect usage for (Store.PendingStatsTasks). limit defaults to 20.
func (s *Server) statsPending(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	machine := strings.TrimSpace(q.Get("machine"))
	if machine == "" {
		writeErr(w, 400, "machine required")
		return
	}
	limit := 20
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 {
			writeErr(w, 400, "bad limit")
			return
		}
		limit = min(n, maxStatsPending)
	}
	ts, err := s.Store.PendingStatsTasks(machine, limit)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, ts)
}

// maxModelName and maxAccount bound a reported model name and account email.
const (
	maxModelName = 200
	maxAccount   = 320
)

// oneWord says whether s holds no spaces or control characters and is at most limit bytes.
func oneWord(s string, limit int) bool {
	return len(s) <= limit && !strings.ContainsFunc(s, func(c rune) bool { return unicode.IsSpace(c) || unicode.IsControl(c) })
}

// putTaskModel serves PUT /api/tasks/{id}/model for the runner: the model a running task's
// session is using now, and the account it runs on when the runner knows it. It answers the task
// and publishes task.updated only when one of them changed. 409 means the task is not running that tmux session (any more).
func (s *Server) putTaskModel(w http.ResponseWriter, r *http.Request) {
	id, ok := taskID(w, r)
	if !ok {
		return
	}
	var req model.ReportModelRequest
	if !readJSON(w, r, &req) {
		return
	}
	mdl := strings.TrimSpace(req.Model)
	if mdl == "" || !oneWord(mdl, maxModelName) {
		writeErr(w, 422, "model must be a model name")
		return
	}
	account := strings.TrimSpace(req.Account)
	if !oneWord(account, maxAccount) {
		writeErr(w, 422, "account must be an email")
		return
	}
	task, changed, err := s.Store.ReportTaskModel(id, req.TmuxSession, mdl, account)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, 404, err.Error())
	case errors.Is(err, store.ErrConflict):
		writeErr(w, 409, "the task is not running that session")
	case err != nil:
		writeErr(w, 500, err.Error())
	default:
		if changed {
			s.Hub.Publish(model.Event{Type: "task.updated", Task: &task})
		}
		writeJSON(w, 200, task)
	}
}
