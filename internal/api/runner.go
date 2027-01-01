package api

import (
	"cmp"
	"log"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"claudio/internal/model"
	"claudio/internal/store"
)

// DefaultMaxAgents is the cap on running agents when neither the max_agents setting nor
// Server.MaxAgents (CLAUDIO_MAX_AGENTS) is set.
const DefaultMaxAgents = 4

// DefaultOrchestrateLease is how long a runner holds a claimed orchestrate job when
// Server.OrchestrateLease is not set. It must outlast one orchestrator pass: the runner gives
// a pass 60 minutes (including time waiting on ask_question) before it reports it failed.
const DefaultOrchestrateLease = 65 * time.Minute

// agentSettings resolves the cap on running agents, read fresh on every call so a change to
// the setting takes effect without a restart: the max_agents setting if set, else
// Server.MaxAgents (CLAUDIO_MAX_AGENTS), else DefaultMaxAgents.
func (s *Server) agentSettings() (model.AgentSettings, error) {
	n, err := s.Store.GetMaxAgents()
	if err != nil {
		return model.AgentSettings{}, err
	}
	out := model.AgentSettings{MaxAgents: n}
	switch {
	case n > 0:
		out.Effective, out.Source = n, model.AgentCapSetting
	case s.MaxAgents > 0:
		out.Effective, out.Source = s.MaxAgents, model.AgentCapEnv
	default:
		out.Effective, out.Source = DefaultMaxAgents, model.AgentCapDefault
	}
	return out, nil
}

// agentLoad is Store.AgentLoad against the effective cap.
func (s *Server) agentLoad() (model.AgentLoad, error) {
	cfg, err := s.agentSettings()
	if err != nil {
		return model.AgentLoad{}, err
	}
	return s.Store.AgentLoad(cfg.Effective)
}

func (s *Server) orchestrateLease() time.Duration {
	if s.OrchestrateLease > 0 {
		return s.OrchestrateLease
	}
	return DefaultOrchestrateLease
}

// runnerNext long-polls until there is work for a runner. Priority: kill (a session of a
// deleted task on this runner's machine), merge (never capped),
// then orchestrate (when no job is claimed and a slot is free), then run (while under the
// cap). ?can_run=0 says the runner is at a cap of its own (-slots). Neither cap holds back a task
// the user forced.
// ?runner= names the runner that claims an orchestrate job, and ?documents=1 says it knows the
// jobs of approved documents that are neither a spec nor a plan. ?review_edits=1 says it writes the
// user's edits of a review to the file before the pass. ?started=1 says the runner has
// just started and has no pass in flight, so a job it still holds is queued again first.
func (s *Server) runnerNext(w http.ResponseWriter, r *http.Request) {
	canRun := r.URL.Query().Get("can_run") != "0"
	runner := runnerName(r)
	// Only a runner that asks for kills gets them: an older one would take a kill and drop it.
	killsFor := ""
	if r.URL.Query().Get("kills") == "1" {
		killsFor = strings.TrimSpace(r.URL.Query().Get("runner"))
	}
	if name := strings.TrimSpace(r.URL.Query().Get("runner")); name != "" && r.URL.Query().Get("started") == "1" {
		jobs, err := s.Store.RequeueRunnerJobs(name)
		if err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		for _, job := range jobs {
			log.Printf("runner %s restarted during orchestrate job #%d (%s): queued again", name, job.ID, job.App)
			s.publishPass(job)
		}
	}
	supports := store.JobSupport{
		Documents:       r.URL.Query().Get("documents") == "1",
		ProjectFeedback: r.URL.Query().Get("project_feedback") == "1",
		ReviewEdits:     r.URL.Query().Get("review_edits") == "1",
	}
	claimJob := func(runner string, lease time.Duration) (*model.OrchestrateJob, error) {
		return s.Store.ClaimOrchestrateJobFor(runner, lease, supports)
	}
	timeout := s.MaxWait
	if secs, err := strconv.Atoi(r.URL.Query().Get("timeout")); err == nil && secs > 0 && time.Duration(secs)*time.Second < timeout {
		timeout = time.Duration(secs) * time.Second
	}
	deadline := time.After(timeout)
	for {
		changed := s.Hub.Changed()
		// A lapsed hold goes back to draft or queued before work is handed out. NextReadyTask
		// takes queued tasks only, so a task on hold is never run.
		if err := s.releaseExpiredHolds(); err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		if killsFor != "" {
			if k, err := s.Store.NextSessionKill(killsFor); err != nil {
				writeErr(w, 500, err.Error())
				return
			} else if k != nil {
				writeJSON(w, 200, model.RunnerWork{Kind: "kill", Kill: k})
				return
			}
		}
		if t, err := s.Store.NextCompletingTask(); err != nil {
			writeErr(w, 500, err.Error())
			return
		} else if t != nil {
			writeJSON(w, 200, model.RunnerWork{Kind: "merge", Task: t})
			return
		}
		load, err := s.agentLoad()
		if err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		if load.CanOrchestrate() {
			if job, err := claimJob(runner, s.orchestrateLease()); err != nil {
				writeErr(w, 500, err.Error())
				return
			} else if job != nil {
				s.publishPass(*job)
				writeJSON(w, 200, model.RunnerWork{Kind: "orchestrate", OrchestrateJob: job})
				return
			}
		}
		nextTask := s.Store.NextForcedTask
		if canRun && load.CanRun() {
			nextTask = s.Store.NextReadyTask
		}
		if t, err := nextTask(); err != nil {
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

// publishPass announces a job that was claimed or queued again, and the draft its pass places, which
// is now being placed or waits again.
func (s *Server) publishPass(job model.OrchestrateJob) {
	s.Hub.Publish(model.Event{Type: "orchestrate.updated", OrchestrateJob: &job})
	if job.PlaceTaskID != 0 {
		s.publishUpdated([]int64{job.PlaceTaskID})
	}
}

// runnerName is ?runner=, or for a runner from before the server cap, which sends none, its
// address.
func runnerName(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	return cmp.Or(strings.TrimSpace(r.URL.Query().Get("runner")), "runner at "+host)
}
