package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"claudio/internal/hub"
	"claudio/internal/model"
	"claudio/internal/store"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

func newLoopServer(t *testing.T) (*Server, *httptest.Server, *time.Time) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "loops.db"))
	if err != nil {
		t.Fatal(err)
	}
	st.NewTaskHold = 0
	now := time.Date(2027, 1, 1, 8, 0, 0, 0, time.UTC)
	st.Now = func() time.Time { return now }
	t.Cleanup(func() { st.Close() })
	s := &Server{Store: st, Hub: hub.New(), MaxWait: 5 * time.Second}
	ts := httptest.NewServer(s.Handler())
	t.Cleanup(ts.Close)
	return s, ts, &now
}

func TestLoopsCRUDAndWebSocketEvents(t *testing.T) {
	_, ts, _ := newLoopServer(t)

	// Connect WS subscriber.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	wsURL := "ws" + ts.URL[4:] + "/ws"
	conn, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()

	readEvent := func(wantType string) model.Event {
		t.Helper()
		for {
			var ev model.Event
			if err := wsjson.Read(ctx, conn, &ev); err != nil {
				t.Fatalf("read ws waiting for %s: %v", wantType, err)
			}
			if ev.Type == wantType {
				return ev
			}
		}
	}

	// POST /api/loops -> 200 + loop.updated.
	resp := doReq(t, "POST", ts.URL+"/api/loops", model.CreateLoopRequest{
		Name:    "Sentry investigations",
		Trigger: model.LoopTriggerEvent,
		App:     "daisolar-chat",
		Prompt:  "Investigate {{issue_id}}",
	})
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("POST /api/loops status = %d", resp.StatusCode)
	}
	var created model.Loop
	json.NewDecoder(resp.Body).Decode(&created)
	if created.Slug != "sentry-investigations" {
		t.Fatalf("slug = %q", created.Slug)
	}
	ev := readEvent("loop.updated")
	if ev.Loop == nil || ev.Loop.Slug != created.Slug {
		t.Fatalf("ws loop.updated = %+v", ev)
	}

	// GET /api/loops lists it; GET /api/loops/{slug} returns LoopDetail.
	getResp, err := http.Get(ts.URL + "/api/loops")
	if err != nil || getResp.StatusCode != 200 {
		t.Fatalf("GET /api/loops = %v", err)
	}
	var list []model.Loop
	json.NewDecoder(getResp.Body).Decode(&list)
	getResp.Body.Close()
	if len(list) != 1 || list[0].Slug != created.Slug {
		t.Fatalf("list = %+v", list)
	}

	// PATCH /api/loops/{slug} updates name + publishes loop.updated.
	newName := "Sentry"
	patchResp := doReq(t, "PATCH", ts.URL+"/api/loops/"+created.Slug, model.UpdateLoopRequest{Name: &newName})
	patchResp.Body.Close()
	if patchResp.StatusCode != 200 {
		t.Fatalf("PATCH status = %d", patchResp.StatusCode)
	}
	ev = readEvent("loop.updated")
	if ev.Loop == nil || ev.Loop.Name != "Sentry" {
		t.Fatalf("ws after patch = %+v", ev)
	}

	// DELETE /api/loops/{slug} -> 204 + loop.deleted; GET returns 404.
	delResp := doReq(t, "DELETE", ts.URL+"/api/loops/"+created.Slug, nil)
	delResp.Body.Close()
	if delResp.StatusCode != 204 {
		t.Fatalf("DELETE status = %d", delResp.StatusCode)
	}
	ev = readEvent("loop.deleted")
	if ev.Loop == nil || ev.Loop.Slug != created.Slug || ev.Loop.DeletedAt == nil {
		t.Fatalf("ws loop.deleted = %+v", ev)
	}
	missResp, _ := http.Get(ts.URL + "/api/loops/" + created.Slug)
	missResp.Body.Close()
	if missResp.StatusCode != 404 {
		t.Fatalf("GET deleted loop status = %d, want 404", missResp.StatusCode)
	}
}

func TestLoopEventsConcurrentAndDrainOnComplete(t *testing.T) {
	_, ts, _ := newLoopServer(t)

	resp := doReq(t, "POST", ts.URL+"/api/loops", model.CreateLoopRequest{
		Name:    "Sentry",
		Trigger: model.LoopTriggerEvent,
		App:     "daisolar-chat",
		Prompt:  "Issue {{issue_id}}",
	})
	resp.Body.Close()

	// Fire two distinct events concurrently: exactly one starts, one waits.
	var wg sync.WaitGroup
	results := make([]model.LoopEventResponse, 2)
	for i, issue := range []string{"101", "202"} {
		wg.Add(1)
		go func(idx int, id string) {
			defer wg.Done()
			r := doReq(t, "POST", ts.URL+"/api/loops/sentry/events", model.LoopEventRequest{
				Key: "k-" + id, Subject: id, Vars: map[string]string{"issue_id": id},
			})
			defer r.Body.Close()
			if r.StatusCode != 200 {
				t.Errorf("event %s status = %d", id, r.StatusCode)
			}
			json.NewDecoder(r.Body).Decode(&results[idx])
		}(i, issue)
	}
	wg.Wait()

	var startedTaskID int64
	startedCount, waitingCount := 0, 0
	for _, r := range results {
		switch r.Result {
		case model.LoopEventResultStarted:
			startedCount++
			startedTaskID = *r.TaskID
		case model.LoopEventResultWaiting:
			waitingCount++
		}
	}
	if startedCount != 1 || waitingCount != 1 {
		t.Fatalf("concurrent results = %+v, want 1 started and 1 waiting", results)
	}

	// Complete & merge the started task via HTTP transitions -> marks it seen AND starts waiting event.
	doReq(t, "POST", fmt.Sprintf("%s/api/tasks/%d/transitions/claim", ts.URL, startedTaskID),
		model.TransitionRequest{Actor: "runner", RunnerMachine: "pc", TmuxSession: "s1"}).Body.Close()
	doReq(t, "POST", fmt.Sprintf("%s/api/tasks/%d/transitions/complete", ts.URL, startedTaskID),
		model.TransitionRequest{Actor: "agent", Summary: "Done"}).Body.Close()
	doReq(t, "POST", fmt.Sprintf("%s/api/tasks/%d/transitions/merged", ts.URL, startedTaskID),
		model.TransitionRequest{Actor: "runner"}).Body.Close()

	// Check GET /api/loops/sentry: both runs are now started (second drained from waiting).
	dResp := doReq(t, "GET", ts.URL+"/api/loops/sentry", nil)
	defer dResp.Body.Close()
	var detail model.LoopDetail
	json.NewDecoder(dResp.Body).Decode(&detail)
	if len(detail.Runs) != 2 || detail.Runs[0].Status != model.LoopRunStarted || detail.Runs[1].Status != model.LoopRunStarted {
		t.Fatalf("runs after drain = %+v", detail.Runs)
	}

	// Check /api/task-views: first run (created nothing) was marked viewed.
	vResp := doReq(t, "GET", ts.URL+"/api/task-views", nil)
	defer vResp.Body.Close()
	var views model.TaskViews
	json.NewDecoder(vResp.Body).Decode(&views)
	if len(views.Viewed) != 1 || views.Viewed[0] != startedTaskID {
		t.Fatalf("views = %+v, want [%d]", views, startedTaskID)
	}
}

func TestPostLoopTasksForbiddenForNonLoopTask(t *testing.T) {
	_, ts, _ := newLoopServer(t)
	r := doReq(t, "POST", ts.URL+"/api/loops/tasks", model.AddLoopTaskRequest{
		CallerTaskID: 999, App: "readitsoon", Title: "T", Prompt: "P", Subject: "readitsoon", Fingerprint: "a@1",
	})
	defer r.Body.Close()
	if r.StatusCode != 403 {
		t.Fatalf("status = %d, want 403", r.StatusCode)
	}
}

// A drain that only skips a waiting run (nothing starts) must still show in the PATCH answer.
func TestPatchLoopRereadsLoopWhenDrainOnlySkips(t *testing.T) {
	_, ts, now := newLoopServer(t)
	post := func(path string, body any) *http.Response {
		t.Helper()
		r := doReq(t, "POST", ts.URL+path, body)
		t.Cleanup(func() { r.Body.Close() })
		if r.StatusCode != 200 {
			t.Fatalf("POST %s status = %d", path, r.StatusCode)
		}
		return r
	}
	patch := func(enabled bool) model.Loop {
		t.Helper()
		r := doReq(t, "PATCH", ts.URL+"/api/loops/sentry", model.UpdateLoopRequest{Enabled: &enabled})
		defer r.Body.Close()
		var lp model.Loop
		if err := json.NewDecoder(r.Body).Decode(&lp); err != nil || r.StatusCode != 200 {
			t.Fatalf("PATCH = %d, %v", r.StatusCode, err)
		}
		return lp
	}
	cancel := func(taskID int64) {
		t.Helper()
		post(fmt.Sprintf("/api/tasks/%d/transitions/cancel", taskID), model.TransitionRequest{Actor: "user"})
	}
	event := func(id string, occurred time.Time) model.LoopEventResponse {
		t.Helper()
		var out model.LoopEventResponse
		json.NewDecoder(post("/api/loops/sentry/events", model.LoopEventRequest{
			Key: "k-" + id, Subject: id, OccurredAt: &occurred, Vars: map[string]string{"issue_id": id},
		}).Body).Decode(&out)
		return out
	}

	start := *now
	post("/api/loops", model.CreateLoopRequest{
		Name: "Sentry", Trigger: model.LoopTriggerEvent, App: "daisolar-chat", Prompt: "Issue {{issue_id}}",
	})
	first := event("101", start)
	*now = start.Add(10 * time.Minute)
	waiting := event("202", start)
	if first.TaskID == nil || waiting.Result != model.LoopEventResultWaiting {
		t.Fatalf("events = %+v, %+v", first, waiting)
	}
	patch(false)
	cancel(*first.TaskID)
	// Cover subject 202 with a manual run dated before the waiting run, so the latter stays last_run.
	*now = start.Add(5 * time.Minute)
	var manual model.RunLoopResponse
	json.NewDecoder(post("/api/loops/sentry/run", model.RunLoopRequest{
		Subject: "202", Vars: map[string]string{"issue_id": "202"},
	}).Body).Decode(&manual)
	cancel(manual.Task.ID)

	lp := patch(true)
	if lp.LastRun == nil || lp.LastRun.ID != waiting.RunID || lp.LastRun.Status != model.LoopRunSkipped {
		t.Fatalf("last_run after re-enable = %+v, want run %d skipped", lp.LastRun, waiting.RunID)
	}
}
