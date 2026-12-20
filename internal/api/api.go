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
	"time"

	"claudio/internal/hub"
	"claudio/internal/model"
	"claudio/internal/store"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

// Server holds the handlers' dependencies.
type Server struct {
	Store *store.Store
	Hub   *hub.Hub
	// MaxWait caps one long-poll on /api/wait.
	MaxWait time.Duration
}

// Handler returns the routes.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, map[string]bool{"ok": true}) })
	mux.HandleFunc("POST /api/sessions/heartbeat", s.heartbeat)
	mux.HandleFunc("POST /api/questions", s.ask)
	mux.HandleFunc("GET /api/questions", s.list)
	mux.HandleFunc("POST /api/questions/{id}/answer", s.answer)
	mux.HandleFunc("GET /api/wait", s.wait)
	mux.HandleFunc("GET /ws", s.ws)
	return mux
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
	for i := range created {
		s.Hub.Publish(model.Event{Type: "question.created", Question: &created[i]})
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
		writeJSON(w, 200, q)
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
		qs, err := s.Store.Get(ids)
		if err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		done := len(qs) == len(ids)
		for _, q := range qs {
			done = done && q.Status == model.StatusAnswered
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

// ws streams model.Event values as JSON text messages, with a ping every 30 s.
func (s *Server) ws(w http.ResponseWriter, r *http.Request) {
	c, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true}) // LAN-only, no browser clients
	if err != nil {
		return
	}
	defer c.CloseNow()
	events, cancel := s.Hub.Subscribe()
	defer cancel()
	ctx := c.CloseRead(r.Context()) // we never read; this handles control frames and close
	ping := time.NewTicker(30 * time.Second)
	defer ping.Stop()
	for {
		select {
		case e, ok := <-events:
			if !ok {
				c.Close(websocket.StatusTryAgainLater, "too slow; reconnect")
				return
			}
			wctx, done := context.WithTimeout(ctx, 10*time.Second)
			err := wsjson.Write(wctx, c, e)
			done()
			if err != nil {
				return
			}
		case <-ping.C:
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
