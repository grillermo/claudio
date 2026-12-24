package runner

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"
	"time"

	"claudio/internal/model"
	"claudio/internal/usage/usagetest"
)

// statsServer fakes the three server routes the sweep uses. batches are handed out one per
// stats-pending call (then an empty list); every PUT body is recorded by task id.
type statsServer struct {
	mu       sync.Mutex
	batches  [][]model.Task
	gets     int
	machines []string
	puts     map[int64]statsPut
	failPut  bool
}

type statsPut struct {
	Runs []model.TaskRun `json:"runs"`
	None bool            `json:"none"`
}

func newStatsServer(t *testing.T, batches ...[]model.Task) (*statsServer, *Client) {
	t.Helper()
	s := &statsServer{batches: batches, puts: map[int64]statsPut{}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/runner/stats-pending", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.gets++
		s.machines = append(s.machines, r.URL.Query().Get("machine"))
		batch := []model.Task{}
		if len(s.batches) > 0 {
			batch, s.batches = s.batches[0], s.batches[1:]
		}
		json.NewEncoder(w).Encode(batch)
	})
	mux.HandleFunc("PUT /api/tasks/{id}/runs", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.failPut {
			http.Error(w, "boom", http.StatusInternalServerError)
			return
		}
		id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
		var p statsPut
		b, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(b, &p); err != nil {
			t.Errorf("bad body %s: %v", b, err)
		}
		s.puts[id] = p
		w.WriteHeader(http.StatusNoContent)
	})
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	return s, NewClient(ts.URL, nil)
}

func (s *statsServer) put(id int64) (statsPut, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.puts[id]
	return p, ok
}

func (s *statsServer) getCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.gets
}

const sweepTime = "2026-12-22 19:00:00+00:00"

func agyTask(id int64, worktree string) model.Task {
	started := time.Date(2026, 12, 22, 18, 0, 0, 0, time.UTC)
	done := time.Date(2026, 12, 22, 19, 5, 0, 0, time.UTC)
	return model.Task{
		ID: id, TmuxSession: "agy-task-" + strconv.FormatInt(id, 10) + "-x", WorktreePath: worktree,
		Status: model.TaskStatusDone, StartedAt: &started, CompletedAt: &done,
		CreatedAt: started.Add(-time.Minute),
	}
}

func TestSweepPostsAgyRunsWithTimesFromTheTaskRow(t *testing.T) {
	d := usagetest.NewAgyDir(t)
	d.Add(t, "c7", "", "/w/task-7", sweepTime,
		usagetest.Blob(usagetest.Call{Model: "gemini-4-neon", In: 100, Out: 20, CacheRead: 300, Peak: 4000, Window: 512000}))
	srv, client := newStatsServer(t, []model.Task{agyTask(7, "/w/task-7")})
	r := &Runner{Client: client, Machine: "PC", AgyDir: d.Dir}

	done, err := r.Sweep(context.Background())
	if err != nil || done != 1 {
		t.Fatalf("done %d err %v, want 1", done, err)
	}
	p, ok := srv.put(7)
	if !ok || p.None || len(p.Runs) != 1 {
		t.Fatalf("put = %+v ok=%v", p, ok)
	}
	run := p.Runs[0]
	if run.Agent != "agy" || run.SourceRef != "c7" || run.InputTokens != 100 || run.PeakContextTokens != 4000 {
		t.Fatalf("run = %+v", run)
	}
	if want := time.Date(2026, 12, 22, 18, 0, 0, 0, time.UTC); !run.StartedAt.Equal(want) {
		t.Fatalf("started %v, want the task's started_at %v", run.StartedAt, want)
	}
	if want := time.Date(2026, 12, 22, 19, 0, 0, 0, time.UTC); !run.EndedAt.Equal(want) {
		t.Fatalf("ended %v, want agy's last_modified_time %v", run.EndedAt, want)
	}
	if srv.machines[0] != "PC" {
		t.Fatalf("asked for machine %q", srv.machines[0])
	}
}

func TestSweepMarksTasksWithNothingOnDiskAsNone(t *testing.T) {
	d := usagetest.NewAgyDir(t)
	noSession := agyTask(8, "/w/task-8")
	noSession.TmuxSession = "" // cancelled before it ever launched
	claude := agyTask(9, "/w/task-9")
	claude.TmuxSession = "claude-task-9-x" // its transcript was deleted
	srv, client := newStatsServer(t, []model.Task{agyTask(7, "/w/task-7"), noSession, claude})
	r := &Runner{Client: client, Machine: "PC", AgyDir: d.Dir, ClaudeConfigDirs: []string{t.TempDir()}}

	done, err := r.Sweep(context.Background())
	if err != nil || done != 3 {
		t.Fatalf("done %d err %v, want 3", done, err)
	}
	for _, id := range []int64{7, 8, 9} {
		if p, ok := srv.put(id); !ok || !p.None || len(p.Runs) != 0 {
			t.Fatalf("task %d put = %+v ok=%v, want the none mark", id, p, ok)
		}
	}
}

func TestSweepSkipsATaskItCannotPostAndKeepsGoing(t *testing.T) {
	d := usagetest.NewAgyDir(t)
	srv, client := newStatsServer(t, []model.Task{agyTask(7, "/w/task-7")})
	srv.failPut = true
	r := &Runner{Client: client, Machine: "PC", AgyDir: d.Dir}

	done, err := r.Sweep(context.Background())
	if err != nil || done != 0 {
		t.Fatalf("done %d err %v, want 0 and no error (the failure is logged)", done, err)
	}
}

func TestSweepAllDrainsBatchesAndStopsWhenNothingProgresses(t *testing.T) {
	d := usagetest.NewAgyDir(t)
	srv, client := newStatsServer(t,
		[]model.Task{agyTask(1, "/w/task-1")},
		[]model.Task{agyTask(2, "/w/task-2")},
	)
	r := &Runner{Client: client, Machine: "PC", AgyDir: d.Dir}
	r.sweepAll(context.Background())
	if _, ok := srv.put(1); !ok {
		t.Fatal("task 1 not posted")
	}
	if _, ok := srv.put(2); !ok {
		t.Fatal("task 2 not posted")
	}
	if srv.getCount() != 3 {
		t.Fatalf("stats-pending called %d times, want 3 (two batches, then the empty one)", srv.getCount())
	}

	// A task that can never be posted must not keep the sweep spinning.
	stuck, client2 := newStatsServer(t)
	stuck.failPut = true
	stuck.batches = [][]model.Task{
		{agyTask(5, "/w/task-5")}, {agyTask(5, "/w/task-5")}, {agyTask(5, "/w/task-5")},
	}
	r2 := &Runner{Client: client2, Machine: "PC", AgyDir: d.Dir}
	r2.sweepAll(context.Background())
	if stuck.getCount() != 1 {
		t.Fatalf("stats-pending called %d times, want 1: a pass that posts nothing ends the sweep", stuck.getCount())
	}
}

func TestSweepWithoutConfiguredDirsMarksNothingFoundButDoesNotCrash(t *testing.T) {
	srv, client := newStatsServer(t, []model.Task{agyTask(7, "/w/task-7")})
	r := &Runner{Client: client, Machine: "PC"} // no AgyDir, no ClaudeConfigDirs
	done, err := r.Sweep(context.Background())
	if err != nil || done != 1 {
		t.Fatalf("done %d err %v", done, err)
	}
	if p, _ := srv.put(7); !p.None {
		t.Fatalf("put = %+v, want none", p)
	}
}

func TestSweepPostsClaudeRunsFoundInTheConfigDirs(t *testing.T) {
	cfg := t.TempDir()
	const wt = "/w/c/demo/.worktrees/task-9"
	copyFixture(t, cfg, wt, "costed.jsonl", "sess-1") // titled claude-task-9-demo
	task := agyTask(9, wt)
	task.TmuxSession = "claude-task-9-demo"
	srv, client := newStatsServer(t, []model.Task{task})
	r := &Runner{Client: client, Machine: "PC", ClaudeConfigDirs: []string{cfg}}

	done, err := r.Sweep(context.Background())
	if err != nil || done != 1 {
		t.Fatalf("done %d err %v", done, err)
	}
	p, _ := srv.put(9)
	if p.None || len(p.Runs) != 1 || p.Runs[0].Agent != "claude" || p.Runs[0].SourceRef != "sess-1" {
		t.Fatalf("put = %+v", p)
	}
}
func TestStatsLoopSweepsAtStartAndEveryInterval(t *testing.T) {
	d := usagetest.NewAgyDir(t)
	srv, client := newStatsServer(t)
	r := &Runner{Client: client, Machine: "PC", AgyDir: d.Dir, StatsInterval: 20 * time.Millisecond}

	ctx, cancel := context.WithCancel(context.Background())
	finished := make(chan struct{})
	go func() { r.statsLoop(ctx); close(finished) }()

	deadline := time.Now().Add(3 * time.Second)
	for srv.getCount() < 3 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if srv.getCount() < 3 {
		t.Fatalf("stats-pending called %d times, want at least 3 (one at start, then every interval)", srv.getCount())
	}
	cancel()
	select {
	case <-finished:
	case <-time.After(3 * time.Second):
		t.Fatal("statsLoop did not stop when its context ended")
	}
}

func TestStatsEnabledOnlyWithADataDir(t *testing.T) {
	if (&Runner{}).statsEnabled() {
		t.Fatal("no data dir: the loop must stay off, so runners that do not run agents are untouched")
	}
	if !(&Runner{AgyDir: "/x"}).statsEnabled() || !(&Runner{ClaudeConfigDirs: []string{"/x"}}).statsEnabled() {
		t.Fatal("a configured data dir turns the loop on")
	}
}
