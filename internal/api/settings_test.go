package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"testing"

	"claudio/internal/model"
)

func putJSON(t *testing.T, url string, body any) *http.Response {
	t.Helper()
	b, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequest(http.MethodPut, url, bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func TestModelSettingsEndpoints(t *testing.T) {
	srv, _, h := newCappedServer(t, 4)
	events, cancel := h.Subscribe()
	defer cancel()

	// GET returns all 11 keys with empty strings when unset.
	resp, err := http.Get(srv.URL + "/api/settings/models")
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("GET status = %d", resp.StatusCode)
	}
	wantKeys := []string{
		"plan_model", "plan_effort", "execute_model", "execute_effort",
		"agy_plan_model", "agy_plan_effort", "agy_execute_model", "agy_execute_effort",
		"agy_task_model", "agy_explainer_model", "agy_explainer_effort",
	}
	if len(raw) != len(wantKeys) {
		t.Fatalf("GET keys = %v, want %v", raw, wantKeys)
	}
	for _, k := range wantKeys {
		if v, ok := raw[k]; !ok || v != "" {
			t.Fatalf("key %q = %#v (present=%v), want empty string", k, v, ok)
		}
	}

	// PUT updates only the given keys and publishes settings.updated.
	resp = putJSON(t, srv.URL+"/api/settings/models", map[string]string{
		"plan_model":      "opus",
		"plan_effort":     "high",
		"agy_plan_model":  "claude-opus-4-6",
		"agy_plan_effort": "max",

		"agy_explainer_model":  "gemini-4-neon-high",
		"agy_explainer_effort": "low",
	})
	var got model.ModelSettings
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("PUT status = %d", resp.StatusCode)
	}
	if got.PlanModel != "opus" || got.PlanEffort != "high" || got.AgyPlanModel != "claude-opus-4-6" || got.AgyPlanEffort != "max" || got.ExecuteModel != "" ||
		got.AgyExplainerModel != "gemini-4-neon-high" || got.AgyExplainerEffort != "low" {
		t.Fatalf("PUT response = %+v", got)
	}

	// WebSocket event settings.updated carries the updated settings.
	select {
	case ev := <-events:
		if ev.Type != "settings.updated" || ev.Settings == nil || *ev.Settings != got {
			t.Fatalf("ws event = %+v, want settings.updated with %+v", ev, got)
		}
	default:
		t.Fatal("expected settings.updated event")
	}

	// Invalid effort returns 422 and publishes no event.
	resp = putJSON(t, srv.URL+"/api/settings/models", map[string]string{
		"execute_effort": "extreme",
	})
	resp.Body.Close()
	if resp.StatusCode != 422 {
		t.Fatalf("invalid effort status = %d, want 422", resp.StatusCode)
	}
	if len(events) != 0 {
		t.Fatalf("unexpected event on 422: %+v", <-events)
	}

	// Bad JSON returns 400.
	req, _ := http.NewRequest(http.MethodPut, srv.URL+"/api/settings/models", bytes.NewBufferString("{bad"))
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 400 {
		t.Fatalf("bad json status = %d, want 400", resp.StatusCode)
	}
}

func TestExplainerSettingsEndpoints(t *testing.T) {
	srv, _, h := newCappedServer(t, 4)
	events, cancel := h.Subscribe()
	defer cancel()
	url := srv.URL + "/api/settings/explainer"
	get := func(want string) {
		t.Helper()
		var got map[string]any
		getJSON(t, url, &got)
		if len(got) != 1 || got["profile"] != want {
			t.Fatalf("GET = %v, want only profile %q", got, want)
		}
	}
	get("")
	for _, c := range []struct {
		body any
		code int
		want string
	}{
		{map[string]string{"profile": " Knows Rails. "}, 200, "Knows Rails."},
		{map[string]string{}, 422, "Knows Rails."}, // a missing field must not wipe the profile
		{map[string]string{"profile": ""}, 200, ""},
	} {
		resp := putJSON(t, url, c.body)
		resp.Body.Close()
		if resp.StatusCode != c.code {
			t.Fatalf("PUT %v = %d, want %d", c.body, resp.StatusCode, c.code)
		}
		get(c.want)
	}
	if len(events) != 0 {
		t.Errorf("the profile was published: %+v", <-events)
	}
}
