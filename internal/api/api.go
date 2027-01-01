// Package api is the HTTP and WebSocket interface of claudio-server.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"claudio/internal/api/reviewui"
	"claudio/internal/apppicker"
	"claudio/internal/hub"
	"claudio/internal/model"
	"claudio/internal/push"
	"claudio/internal/store"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

// Notifier sends push notifications asynchronously after state changes.
type Notifier interface {
	NotifyCreated(ctx context.Context, created []model.Question, openCount int, bellIDs ...map[int64]int64)
	NotifyBadge(ctx context.Context, openCount int)
	// NotifyTask reports a task event (model.TaskEvent*): a task that needs review, a merge
	// that failed, or a merged deploy task, which means its project is live.
	NotifyTask(ctx context.Context, task model.Task, event string, bellID ...int64)
	// NotifyReview reports a review that was just published: event is model.ReviewEventCreated
	// (v1) or model.ReviewEventRevised (v2 and later); openCount is the app icon badge.
	NotifyReview(ctx context.Context, r model.Review, event string, openCount int, bellID ...int64)
	// NotifyAgent sends an agent's notification now and returns how many devices accepted
	// it, or why none did.
	NotifyAgent(ctx context.Context, n model.Notification, projectID *int64, bellID ...int64) (int, error)
}

// Server holds the handlers' dependencies.
type Server struct {
	// ReviewBaseURL prefixes Review.URL ("/r/{id}"). Empty gives relative URLs.
	ReviewBaseURL string

	Store    *store.Store
	Hub      *hub.Hub
	Notifier Notifier
	// MaxWait caps one long-poll on /api/wait.
	MaxWait time.Duration
	// MaxAgents is CLAUDIO_MAX_AGENTS, the cap on running agents (task sessions plus the
	// orchestrator) when the max_agents setting is unset. 0 means DefaultMaxAgents.
	MaxAgents int
	// OrchestrateLease is how long a claimed orchestrate job stays claimed. 0 means DefaultOrchestrateLease.
	OrchestrateLease time.Duration
	// Picker names the app a spoken task is about (POST /api/pick-app) and lists the app
	// folders (GET /api/app-folders). nil means no picker: no pick, and only the New App entry.
	Picker *apppicker.Picker
	// IOSVersion returns the latest published iOS version without blocking, or "" when it is
	// not known. nil means the feature is off: clients get no app.version events.
	IOSVersion func() string
	// HeartbeatInterval is the time between WebSocket heartbeats. 0 means DefaultHeartbeat.
	HeartbeatInterval time.Duration
	// LoopTickInterval is the time between loop scheduler ticks. 0 means one minute.
	LoopTickInterval time.Duration
	// notifyMu keeps one agent notification at a time between the repeat lookup and the
	// record of the send, so two senders of one event cannot both push it.
	notifyMu sync.Mutex
}

// DefaultHeartbeat is the time between two heartbeats on a WebSocket.
const DefaultHeartbeat = 30 * time.Second

// Handler returns the routes. Call it before starting the server's background loops: it
// also connects the store to the hub.
func (s *Server) Handler() http.Handler {
	s.Store.OnLoopDeps = s.publishLoopDeps
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, map[string]bool{"ok": true}) })
	mux.HandleFunc("POST /api/sessions/heartbeat", s.heartbeat)
	mux.HandleFunc("POST /api/questions", s.ask)
	mux.HandleFunc("GET /api/questions", s.list)
	mux.HandleFunc("POST /api/questions/{id}/answer", s.answer)
	mux.HandleFunc("DELETE /api/questions/{id}", s.deleteQuestion)
	mux.HandleFunc("POST /api/devices", s.registerDevice)
	mux.HandleFunc("DELETE /api/devices/{token}", s.deleteDevice)
	mux.HandleFunc("GET /api/apps", s.listApps)
	mux.HandleFunc("GET /api/app-folders", s.appFolders)
	mux.HandleFunc("GET /api/skills", s.skills)
	mux.HandleFunc("POST /api/pick-app", s.pickApp)
	// /api/projects/{app}/... is the old name of these routes, for the claudio-runner and
	// claudio-proxy processes started before M8.
	for _, app := range []string{"/api/apps/{app}", "/api/projects/{app}"} {
		mux.HandleFunc("GET "+app+"/graph", s.appGraph)
		mux.HandleFunc("POST "+app+"/orchestrate", s.orchestrateApp)
		mux.HandleFunc("POST "+app+"/suggestions", s.applySuggestions)
	}
	mux.HandleFunc("GET /api/apps/{app}/projects", s.listProjects)
	mux.HandleFunc("GET /api/projects", s.listAllProjects)
	// A project's id, not an app name. It does not clash with the old routes above, which
	// all have one more path segment (graph, orchestrate, suggestions).
	mux.HandleFunc("GET /api/projects/{id}", s.getProject)
	mux.HandleFunc("POST /api/projects/{id}/approve", s.approveProject)
	mux.HandleFunc("POST /api/projects/{id}/feedback", s.projectFeedback)
	mux.HandleFunc("GET /api/task-views", s.getTaskViews)
	mux.HandleFunc("POST /api/task-views", s.addTaskViews)
	mux.HandleFunc("GET /api/tasks", s.listTasks)
	mux.HandleFunc("POST /api/tasks", s.createTask)
	mux.HandleFunc("GET /api/tasks/{id}", s.getTask)
	mux.HandleFunc("GET /api/tasks/{id}/transitions", s.listTransitions)
	mux.HandleFunc("GET /api/tasks/{id}/notifications", s.listNotifications)
	mux.HandleFunc("GET /api/notifications", s.listBellNotifications)
	mux.HandleFunc("POST /api/notifications", s.postNotification)
	mux.HandleFunc("POST /api/notifications/read-all", s.readAllBellNotifications)
	mux.HandleFunc("POST /api/notifications/{id}/read", s.readBellNotification)
	mux.HandleFunc("PATCH /api/tasks/{id}", s.updateTask)
	mux.HandleFunc("POST /api/tasks/{id}/transitions/{trigger}", s.transition)
	mux.HandleFunc("DELETE /api/tasks/{id}", s.deleteTask)
	mux.HandleFunc("POST /api/tasks/{id}/dependencies", s.addDependency)
	mux.HandleFunc("PATCH /api/dependencies/{id}", s.repointDependency)
	mux.HandleFunc("DELETE /api/dependencies/{id}", s.deleteDependency)
	mux.HandleFunc("POST /api/tasks/{id}/claim", s.claimTask)
	mux.HandleFunc("POST /api/tasks/{id}/complete", s.completeTask)
	mux.HandleFunc("POST /api/tasks/{id}/merged", s.markMerged)
	mux.HandleFunc("POST /api/tasks/{id}/hold", s.holdTask)
	mux.HandleFunc("POST /api/tasks/{id}/release", s.releaseTask)
	mux.HandleFunc("PUT /api/tasks/{id}/runs", s.putRuns)
	mux.HandleFunc("GET /api/tasks/{id}/runs", s.getRuns)
	mux.HandleFunc("PUT /api/tasks/{id}/checks", s.putChecks)
	mux.HandleFunc("GET /api/tasks/{id}/checks", s.getChecks)
	mux.HandleFunc("PUT /api/tasks/{id}/model", s.putTaskModel)
	mux.HandleFunc("PUT /api/tasks/{id}/priority", s.putTaskPriority)
	mux.HandleFunc("PUT /api/tasks/order", s.putTaskOrder)
	mux.HandleFunc("PUT /api/tasks/placement-order", s.putPlacementOrder)
	mux.HandleFunc("GET /api/runner/stats-pending", s.statsPending)
	mux.HandleFunc("GET /api/runner/weekly-limits", s.getRunnerWeeklyLimits)
	mux.HandleFunc("PUT /api/runner/weekly-limits", s.putRunnerWeeklyLimits)
	mux.HandleFunc("GET /api/stats", s.getStats)
	mux.HandleFunc("GET /api/stats/top", s.getStatsTop)
	mux.HandleFunc("GET /api/stats/tasks", s.getStatsTasks)
	mux.HandleFunc("GET /api/stats/loops", s.getStatsLoops)
	mux.HandleFunc("GET /api/stats/loops/{id}/runs", s.getStatsLoopRuns)
	mux.HandleFunc("POST /api/tasks/{id}/app", s.renameTaskApp)
	mux.HandleFunc("GET /api/runner/next", s.runnerNext)
	mux.HandleFunc("GET /api/orchestrate/jobs", s.listOrchestrateJobs)
	mux.HandleFunc("POST /api/orchestrate/jobs/{id}/retry", s.retryOrchestrateJob)
	mux.HandleFunc("PUT /api/orchestrate/jobs/{id}/runs", s.putOrchestratorRuns)
	mux.HandleFunc("GET /api/settings/agents", s.getAgentSettings)
	mux.HandleFunc("PUT /api/settings/agents", s.updateAgentSettings)
	mux.HandleFunc("GET /api/settings/explainer", s.getExplainerSettings)
	mux.HandleFunc("PUT /api/settings/explainer", s.updateExplainerSettings)
	mux.HandleFunc("GET /api/settings/models", s.getModelSettings)
	mux.HandleFunc("PUT /api/settings/models", s.updateModelSettings)
	mux.HandleFunc("GET /api/settings/models/available", s.getAvailableModels)
	mux.HandleFunc("POST /api/settings/models/available", s.postAvailableModels)
	mux.HandleFunc("POST /api/settings/models/warning", s.postModelWarning)
	mux.HandleFunc("GET /api/loops", s.listLoops)
	mux.HandleFunc("POST /api/loops", s.createLoop)
	mux.HandleFunc("POST /api/loops/tasks", s.postLoopTask)
	mux.HandleFunc("GET /api/loops/{slug}", s.getLoop)
	mux.HandleFunc("PATCH /api/loops/{slug}", s.updateLoop)
	mux.HandleFunc("DELETE /api/loops/{slug}", s.deleteLoop)
	mux.HandleFunc("POST /api/loops/{slug}/run", s.runLoopNow)
	mux.HandleFunc("POST /api/loops/{slug}/attach", s.attachLoopTasks)
	mux.HandleFunc("POST /api/loops/{slug}/events", s.postLoopEvent)
	mux.HandleFunc("POST /api/loops/{slug}/tasks/{id}/create-anyway", s.createLoopTaskAnyway)
	mux.HandleFunc("GET /api/wait", s.wait)
	mux.HandleFunc("GET /ws", s.ws)
	s.mountReviews(mux)
	reviewui.Mount(mux)
	return mux
}

func (s *Server) registerDevice(w http.ResponseWriter, r *http.Request) {
	var d model.Device
	if !readJSON(w, r, &d) {
		return
	}
	err := s.Store.RegisterDevice(d)
	switch {
	case errors.Is(err, store.ErrInvalidDevice):
		writeErr(w, 422, err.Error())
	case err != nil:
		writeErr(w, 500, err.Error())
	default:
		w.WriteHeader(204)
	}
}

func (s *Server) deleteDevice(w http.ResponseWriter, r *http.Request) {
	if err := s.Store.DeleteDevice(r.PathValue("token")); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	w.WriteHeader(204)
}

func (s *Server) heartbeat(w http.ResponseWriter, r *http.Request) {
	var sess model.Session
	if !readJSON(w, r, &sess) {
		return
	}
	if sess.ID == "" {
		writeErr(w, 400, "session id required")
		return
	}
	if err := s.Store.Heartbeat(sess); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	w.WriteHeader(204)
}

func (s *Server) ask(w http.ResponseWriter, r *http.Request) {
	var req model.AskRequest
	if !readJSON(w, r, &req) {
		return
	}
	if req.Session.ID == "" || len(req.Questions) == 0 {
		writeErr(w, 400, "session.id and at least one question required")
		return
	}
	all, created, err := s.Store.Ask(req)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	var bellIDs map[int64]int64
	for i := range created {
		s.Hub.Publish(model.Event{Type: "question.created", Question: &created[i]})
		if alert, ok := push.QuestionAlert(created[i]); ok {
			if saved, err := s.recordBell(alert); err == nil {
				if bellIDs == nil {
					bellIDs = map[int64]int64{}
				}
				bellIDs[created[i].ID] = saved.ID
			}
		}
	}
	if s.Notifier != nil && len(created) > 0 {
		if openCount, err := s.Store.OpenCount(); err == nil {
			go func(cards []model.Question, n int, ids map[int64]int64) {
				ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
				defer cancel()
				s.Notifier.NotifyCreated(ctx, cards, n, ids)
			}(created, openCount, bellIDs)
		}
	}
	writeJSON(w, 200, all)
}

// list: ?status=open|answered (default open), or ?machine=&cwd= for a session's own cards.
func (s *Server) list(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var (
		qs  []model.Question
		err error
	)
	if m := q.Get("machine"); m != "" {
		qs, err = s.Store.ForSession(m, q.Get("cwd"))
	} else {
		qs, err = s.Store.List(q.Get("status"), 200)
	}
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if qs == nil {
		qs = []model.Question{}
	}
	writeJSON(w, 200, qs)
}

func (s *Server) answer(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, 400, "bad id")
		return
	}
	var a model.Answer
	if !readJSON(w, r, &a) {
		return
	}
	q, err := s.Store.Answer(id, a)
	switch {
	case errors.Is(err, store.ErrAlreadyAnswered):
		writeJSON(w, 409, q)
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, 404, err.Error())
	case errors.Is(err, store.ErrInvalidAnswer):
		writeErr(w, 422, err.Error())
	case err != nil:
		writeErr(w, 500, err.Error())
	default:
		s.Hub.Publish(model.Event{Type: "question.updated", Question: &q})
		if s.Notifier != nil {
			if openCount, err := s.Store.OpenCount(); err == nil {
				go func(n int) {
					ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
					defer cancel()
					s.Notifier.NotifyBadge(ctx, n)
				}(openCount)
			}
		}
		writeJSON(w, 200, q)
	}
}

// deleteQuestion: DELETE /api/questions/{id} removes an answered question. An open one gets 409
// (and the question), since its session may still be waiting on it.
func (s *Server) deleteQuestion(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, 400, "bad id")
		return
	}
	// Read first: deleting removes the edges, which changes the tasks that had them.
	waiting, err := s.Store.Waiting(model.DepKindQuestion, id)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	q, err := s.Store.DeleteQuestion(id)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, 404, err.Error())
	case errors.Is(err, store.ErrQuestionOpen):
		writeErr(w, 409, err.Error())
	case err != nil:
		writeErr(w, 500, err.Error())
	default:
		s.Hub.Publish(model.Event{Type: "question.deleted", Question: &q})
		s.publishUpdated(waiting)
		w.WriteHeader(204)
	}
}

// wait: GET /api/wait?ids=1,2&timeout=30 returns {"done":bool,"questions":[...]} as soon as
// every id is answered, or with done=false when the timeout (seconds, capped at MaxWait) passes.
func (s *Server) wait(w http.ResponseWriter, r *http.Request) {
	var ids []int64
	for _, part := range strings.Split(r.URL.Query().Get("ids"), ",") {
		id, err := strconv.ParseInt(strings.TrimSpace(part), 10, 64)
		if err != nil {
			writeErr(w, 400, "ids must be comma-separated integers")
			return
		}
		ids = append(ids, id)
	}
	timeout := s.MaxWait
	if secs, err := strconv.Atoi(r.URL.Query().Get("timeout")); err == nil && time.Duration(secs)*time.Second < timeout {
		timeout = time.Duration(secs) * time.Second
	}
	deadline := time.After(timeout)
	for {
		changed := s.Hub.Changed()
		qs, err := s.Store.GetAsked(ids)
		if err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		deleted := len(qs) < len(ids)
		done := len(qs) == len(ids)
		for _, q := range qs {
			if q.Deleted && q.Status == model.StatusOpen {
				deleted = true
			}
			done = done && q.Status == model.StatusAnswered
		}
		if deleted {
			writeJSON(w, 200, map[string]any{"done": true, "deleted": true, "questions": qs})
			return
		}
		if done {
			writeJSON(w, 200, map[string]any{"done": true, "questions": qs})
			return
		}
		select {
		case <-changed:
		case <-deadline:
			writeJSON(w, 200, map[string]any{"done": false, "questions": qs})
			return
		case <-r.Context().Done():
			return
		}
	}
}

// ws streams model.Event values as JSON text messages. Every HeartbeatInterval it sends
// the latest iOS version, if known, and a protocol ping; the version also goes out on connect.
func (s *Server) ws(w http.ResponseWriter, r *http.Request) {
	c, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true}) // LAN-only, no browser clients
	if err != nil {
		return
	}
	defer c.CloseNow()
	events, cancel := s.Hub.Subscribe()
	defer cancel()
	ctx := c.CloseRead(r.Context()) // we never read; this handles control frames and close
	write := func(e model.Event) error {
		wctx, done := context.WithTimeout(ctx, 10*time.Second)
		defer done()
		return wsjson.Write(wctx, c, e)
	}
	writeVersion := func() error {
		if s.IOSVersion == nil {
			return nil
		}
		v := s.IOSVersion()
		if v == "" {
			return nil
		}
		return write(AppVersionEvent(v))
	}
	// After Subscribe, so a change in between is not missed.
	if err := writeVersion(); err != nil {
		return
	}
	interval := s.HeartbeatInterval
	if interval <= 0 {
		interval = DefaultHeartbeat
	}
	heartbeat := time.NewTicker(interval)
	defer heartbeat.Stop()
	for {
		select {
		case e, ok := <-events:
			if !ok {
				c.Close(websocket.StatusTryAgainLater, "too slow; reconnect")
				return
			}
			if err := write(e); err != nil {
				return
			}
		case <-heartbeat.C:
			if err := writeVersion(); err != nil {
				return
			}
			pctx, done := context.WithTimeout(ctx, 10*time.Second)
			err := c.Ping(pctx)
			done()
			if err != nil {
				return
			}
		case <-ctx.Done():
			return
		}
	}
}

func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(v); err != nil {
		writeErr(w, 400, "bad json: "+err.Error())
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Printf("write response: %v", err)
	}
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}
