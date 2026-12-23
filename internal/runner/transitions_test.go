package runner

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"claudio/internal/model"
)

// fired is one request the stub server saw.
type fired struct {
	Method, Path string
	Body         model.TransitionRequest
}

// stubServer answers every request with the status in codes[path] (200 and a {"id":..} task when
// absent) and records them in order. It stands in for claudio-server in tests that only care
// which trigger the runner fired.
type stubServer struct {
	*httptest.Server
	mu    sync.Mutex
	seen  []fired
	codes map[string]int
}

func newStubServer(t *testing.T, codes map[string]int, running []model.Task) *stubServer {
	t.Helper()
	s := &stubServer{codes: codes}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body model.TransitionRequest
		if r.Method == http.MethodPost {
			json.NewDecoder(r.Body).Decode(&body)
		}
		s.mu.Lock()
		s.seen = append(s.seen, fired{r.Method, r.URL.Path, body})
		code := s.codes[r.URL.Path]
		s.mu.Unlock()
		if r.Method == http.MethodGet && r.URL.Path == "/api/tasks" {
			json.NewEncoder(w).Encode(running)
			return
		}
		if code == http.StatusConflict {
			w.WriteHeader(code)
			w.Write([]byte(`{"error":"cannot do that","status":"done","permitted":[]}`))
			return
		}
		json.NewEncoder(w).Encode(model.Task{ID: 1, Status: "running"})
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *stubServer) requests() []fired {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]fired(nil), s.seen...)
}

func TestFireOrMovedTreatsAConflictAsAlreadyMoved(t *testing.T) {
	srv := newStubServer(t, map[string]int{"/api/tasks/9/transitions/merged": 409}, nil)
	r := &Runner{Client: NewClient(srv.URL, srv.Client())}

	moved, err := r.fireOrMoved(context.Background(), 9, triggerMerged, model.TransitionRequest{Actor: actorRunner})
	if err != nil || !moved {
		t.Fatalf("a 409 is not an error: want moved=true, nil; got moved=%v err=%v", moved, err)
	}
	moved, err = r.fireOrMoved(context.Background(), 10, triggerMerged, model.TransitionRequest{Actor: actorRunner})
	if err != nil || moved {
		t.Fatalf("a 200 means it fired: want moved=false, nil; got moved=%v err=%v", moved, err)
	}
}

func TestFireOrMovedReturnsOtherErrors(t *testing.T) {
	srv := newStubServer(t, nil, nil)
	srv.Close() // connection refused
	r := &Runner{Client: NewClient(srv.URL, srv.Client())}
	if _, err := r.fireOrMoved(context.Background(), 9, triggerMerged, model.TransitionRequest{}); err == nil {
		t.Fatal("want a network failure returned")
	}
}
