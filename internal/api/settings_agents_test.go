package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"claudio/internal/model"
)

func getAgentSettings(t *testing.T, srv *httptest.Server) model.AgentSettings {
	t.Helper()
	var out model.AgentSettings
	getJSON(t, srv.URL+"/api/settings/agents", &out)
	return out
}

func putAgentSettings(t *testing.T, srv *httptest.Server, body any) (int, model.AgentSettings) {
	t.Helper()
	resp := putJSON(t, srv.URL+"/api/settings/agents", body)
	defer resp.Body.Close()
	var out model.AgentSettings
	if resp.StatusCode == 200 {
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			t.Fatal(err)
		}
	}
	return resp.StatusCode, out
}

func TestAgentSettingsResolutionOrder(t *testing.T) {
	// No env value: the default.
	srv, _, _ := newCappedServer(t, 0)
	if got := getAgentSettings(t, srv); got != (model.AgentSettings{MaxAgents: 0, Effective: DefaultMaxAgents, Source: "default"}) {
		t.Fatalf("no env, no setting: %+v", got)
	}
	if _, got := putAgentSettings(t, srv, map[string]int{"max_agents": 7}); got != (model.AgentSettings{MaxAgents: 7, Effective: 7, Source: "setting"}) {
		t.Fatalf("setting over default: %+v", got)
	}

	// An env value beats the default; the setting beats the env value; 0 clears back to env.
	srv, _, _ = newCappedServer(t, 6)
	if got := getAgentSettings(t, srv); got != (model.AgentSettings{MaxAgents: 0, Effective: 6, Source: "env"}) {
		t.Fatalf("env only: %+v", got)
	}
	if _, got := putAgentSettings(t, srv, map[string]int{"max_agents": 2}); got != (model.AgentSettings{MaxAgents: 2, Effective: 2, Source: "setting"}) {
		t.Fatalf("setting over env: %+v", got)
	}
	if got := getAgentSettings(t, srv); got.Effective != 2 || got.Source != "setting" {
		t.Fatalf("GET after PUT: %+v", got)
	}
	if _, got := putAgentSettings(t, srv, map[string]int{"max_agents": 0}); got != (model.AgentSettings{MaxAgents: 0, Effective: 6, Source: "env"}) {
		t.Fatalf("cleared setting: %+v", got)
	}
}

func TestAgentSettingsEndpoints(t *testing.T) {
	srv, st, h := newCappedServer(t, 4)
	events, cancel := h.Subscribe()
	defer cancel()

	// The raw JSON has exactly the three keys.
	var raw map[string]any
	getJSON(t, srv.URL+"/api/settings/agents", &raw)
	if len(raw) != 3 || raw["max_agents"] != 0.0 || raw["effective"] != 4.0 || raw["source"] != "env" {
		t.Fatalf("GET = %v", raw)
	}

	for _, body := range []any{map[string]int{"max_agents": 33}, map[string]int{"max_agents": -1}, map[string]string{}} {
		if code, _ := putAgentSettings(t, srv, body); code != 422 {
			t.Errorf("PUT %v status = %d, want 422", body, code)
		}
	}
	if got := getAgentSettings(t, srv); got.Source != "env" {
		t.Fatalf("rejected PUTs changed the setting: %+v", got)
	}

	code, got := putAgentSettings(t, srv, map[string]int{"max_agents": 3})
	if code != 200 || got != (model.AgentSettings{MaxAgents: 3, Effective: 3, Source: "setting"}) {
		t.Fatalf("PUT 3 = %d %+v", code, got)
	}
	select {
	case e := <-events:
		if e.Type != "settings.updated" || e.AgentSettings == nil || *e.AgentSettings != got || e.Settings != nil {
			t.Fatalf("event = %+v", e)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no settings.updated event")
	}

	// GET /api/orchestrate/jobs shows the effective cap.
	var q model.OrchestrateQueue
	getJSON(t, srv.URL+"/api/orchestrate/jobs", &q)
	if q.Load.Max != 3 {
		t.Fatalf("load.max = %d, want 3", q.Load.Max)
	}

	// The model settings are untouched by max_agents.
	if ms, _ := st.GetSettings(); ms != (model.ModelSettings{}) {
		t.Fatalf("model settings = %+v", ms)
	}
	var models map[string]any
	getJSON(t, srv.URL+"/api/settings/models", &models)
	if _, ok := models["max_agents"]; ok || len(models) != 11 {
		t.Fatalf("GET /api/settings/models = %v", models)
	}
}

func TestRunnerNextUsesALiveCapChange(t *testing.T) {
	srv, st, _ := newCappedServer(t, 4)
	if _, err := st.SetMaxAgents("1"); err != nil {
		t.Fatal(err)
	}
	t1 := readyTask(t, st, "claudio")
	t2 := readyTask(t, st, "claudio")
	if w := nextWork(t, srv, "runner=pc"); w.Kind != "run" || w.Task.ID != t1.ID {
		t.Fatalf("want run %d, got %+v", t1.ID, w)
	}
	st.ClaimTask(t1.ID, model.ClaimRequest{RunnerMachine: "pc"}) // 1 of 1
	if w := nextWork(t, srv, "runner=pc"); w.Kind != "none" {
		t.Fatalf("a cap of 1 is full, got %+v", w)
	}

	// Raise the cap while a runner waits: its long poll wakes and hands out t2.
	got := make(chan model.RunnerWork, 1)
	go func() {
		var w model.RunnerWork
		resp, err := http.Get(srv.URL + "/api/runner/next?timeout=5&runner=pc")
		if err == nil {
			json.NewDecoder(resp.Body).Decode(&w)
			resp.Body.Close()
		}
		got <- w
	}()
	time.Sleep(200 * time.Millisecond)
	if code, _ := putAgentSettings(t, srv, map[string]int{"max_agents": 2}); code != 200 {
		t.Fatalf("PUT status = %d", code)
	}
	select {
	case w := <-got:
		if w.Kind != "run" || w.Task.ID != t2.ID {
			t.Fatalf("after raising the cap to 2 want run %d, got %+v", t2.ID, w)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("the waiting runner did not wake on the cap change")
	}
	st.ClaimTask(t2.ID, model.ClaimRequest{RunnerMachine: "pc"}) // 2 of 2

	// Lower it again: the next call holds work back.
	readyTask(t, st, "claudio")
	putAgentSettings(t, srv, map[string]int{"max_agents": 2})
	if w := nextWork(t, srv, "runner=pc"); w.Kind != "none" {
		t.Fatalf("a cap of 2 with 2 running is full, got %+v", w)
	}
	putAgentSettings(t, srv, map[string]int{"max_agents": 0}) // back to the env value, 4
	if w := nextWork(t, srv, "runner=pc"); w.Kind != "run" {
		t.Fatalf("clearing the setting restores the env cap of 4, got %+v", w)
	}
}
