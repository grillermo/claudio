package api

import (
	"net/http"
	"strconv"
	"time"

	"claudio/internal/model"
)

// runnerNext long-polls until there is a merge job, orchestrator job, or ready task.
// Priority: merge > orchestrate > run (unless ?can_run=0 when all runner slots are full).
func (s *Server) runnerNext(w http.ResponseWriter, r *http.Request) {
	canRun := r.URL.Query().Get("can_run") != "0"
	timeout := s.MaxWait
	if secs, err := strconv.Atoi(r.URL.Query().Get("timeout")); err == nil && secs > 0 && time.Duration(secs)*time.Second < timeout {
		timeout = time.Duration(secs) * time.Second
	}
	deadline := time.After(timeout)
	for {
		changed := s.Hub.Changed()
		if t, err := s.Store.NextCompletingTask(); err != nil {
			writeErr(w, 500, err.Error())
			return
		} else if t != nil {
			writeJSON(w, 200, model.RunnerWork{Kind: "merge", Task: t})
			return
		}
		if job, err := s.Store.NextOrchestrateJob(); err != nil {
			writeErr(w, 500, err.Error())
			return
		} else if job != nil {
			writeJSON(w, 200, model.RunnerWork{Kind: "orchestrate", OrchestrateJob: job})
			return
		}
		if canRun {
			if t, err := s.Store.NextReadyTask(); err != nil {
				writeErr(w, 500, err.Error())
				return
			} else if t != nil {
				upTasks, upQs, err := s.Store.UpstreamForTask(t.ID)
				if err != nil {
					writeErr(w, 500, err.Error())
					return
				}
				writeJSON(w, 200, model.RunnerWork{Kind: "run", Task: t, UpstreamTasks: upTasks, UpstreamQs: upQs})
				return
			}
		}
		select {
		case <-changed:
		case <-deadline:
			writeJSON(w, 200, model.RunnerWork{Kind: "none"})
			return
		case <-r.Context().Done():
			return
		}
	}
}
