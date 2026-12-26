package api

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"claudio/internal/model"
)

func postJSONBody(t *testing.T, url string, body any) (*http.Response, []byte) {
	t.Helper()
	b, _ := json.Marshal(body)
	resp, err := http.Post(url, "application/json", bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	return resp, data
}

func getAvailable(t *testing.T, base string) (map[string]any, model.AvailableModels) {
	t.Helper()
	resp, err := http.Get(base + "/api/settings/models/available")
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("GET available status = %d: %s", resp.StatusCode, data)
	}
	var raw map[string]any
	var typed model.AvailableModels
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &typed); err != nil {
		t.Fatal(err)
	}
	return raw, typed
}

func TestAvailableModelsEndpoints(t *testing.T) {
	srv, _, h := newCappedServer(t, 4)
	events, cancel := h.Subscribe()
	defer cancel()

	// Nothing posted yet: empty lists (not null), null fetched_at and model_warning.
	raw, _ := getAvailable(t, srv.URL)
	for _, k := range []string{"claude", "agy"} {
		if l, ok := raw[k].([]any); !ok || len(l) != 0 {
			t.Fatalf("%s = %#v, want []", k, raw[k])
		}
	}
	eff, _ := raw["efforts"].(map[string]any)
	if l, ok := eff["claude"].([]any); !ok || len(l) != 0 {
		t.Fatalf("efforts = %#v, want empty lists", raw["efforts"])
	}
	if raw["model_warning"] != nil || raw["fetched_at"] != nil {
		t.Fatalf("model_warning/fetched_at = %#v/%#v, want null", raw["model_warning"], raw["fetched_at"])
	}

	// Any model is accepted while the lists are empty.
	resp := putJSON(t, srv.URL+"/api/settings/models", map[string]string{"agy_task_model": "anything-goes", "plan_model": "whatever"})
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("PUT with empty lists = %d, want 200", resp.StatusCode)
	}
	<-events

	lists := model.AvailableModels{
		Claude:       []string{"default", "claude-opus-5-6", "claude-sonnet-5-6"},
		ClaudeLabels: map[string]string{"default": "Default (recommended)", "claude-opus-5-6": "Opus 5.6", "claude-sonnet-5-6": "Sonnet 5.6"},
		Agy:          []string{"gemini-4-neon-high", "claude-sonnet-5-5-medium"},
		Efforts:      model.AgentEfforts{Claude: []string{"low", "high"}, Agy: []string{"none", "low"}},
		Sources:      map[string]string{"claude": "claude model-catalog", "agy": "agy models"},
	}
	resp, data := postJSONBody(t, srv.URL+"/api/settings/models/available", lists)
	if resp.StatusCode != 200 {
		t.Fatalf("POST available = %d: %s", resp.StatusCode, data)
	}
	select {
	case ev := <-events:
		if ev.Type != "settings.updated" || ev.AvailableModels == nil || len(ev.AvailableModels.Agy) != 2 || ev.AvailableModels.ClaudeLabels["claude-opus-5-6"] != "Opus 5.6" {
			t.Fatalf("event = %+v", ev)
		}
	default:
		t.Fatal("expected settings.updated after the first POST")
	}
	_, got := getAvailable(t, srv.URL)
	if strings.Join(got.Agy, ",") != "gemini-4-neon-high,claude-sonnet-5-5-medium" || got.FetchedAt == nil || got.Sources["agy"] != "agy models" || got.ClaudeLabels["default"] != "Default (recommended)" {
		t.Fatalf("GET after POST = %+v", got)
	}

	// Posting the same lists again publishes nothing.
	resp, _ = postJSONBody(t, srv.URL+"/api/settings/models/available", lists)
	if resp.StatusCode != 200 || len(events) != 0 {
		t.Fatalf("repeat POST status=%d events=%d, want 200 and none", resp.StatusCode, len(events))
	}

	// Changing only a label publishes settings.updated.
	lists.ClaudeLabels = map[string]string{"default": "Default (recommended)", "claude-opus-5-6": "Opus 5.6 (new)", "claude-sonnet-5-6": "Sonnet 5.6"}
	resp, _ = postJSONBody(t, srv.URL+"/api/settings/models/available", lists)
	if resp.StatusCode != 200 {
		t.Fatalf("label update POST = %d", resp.StatusCode)
	}
	select {
	case ev := <-events:
		if ev.AvailableModels == nil || ev.AvailableModels.ClaudeLabels["claude-opus-5-6"] != "Opus 5.6 (new)" {
			t.Fatalf("label update event = %+v", ev)
		}
	default:
		t.Fatal("expected settings.updated when claude_labels changed")
	}

	// PUT validates model keys against the lists.
	for _, c := range []struct {
		body map[string]string
		want int
	}{
		{map[string]string{"agy_plan_model": "gemini-3-retired"}, 422},
		{map[string]string{"agy_task_model": "sonnet"}, 422},
		{map[string]string{"plan_model": "gpt-5"}, 422},
		{map[string]string{"agy_plan_model": "gemini-4-neon-high"}, 200},
		{map[string]string{"plan_model": "default"}, 200},
		{map[string]string{"plan_model": "claude-opus-5-6"}, 200},
		{map[string]string{"execute_model": "claude-opus-5-5"}, 200}, // full Claude names pass by shape
		{map[string]string{"agy_execute_model": ""}, 200},            // empty always clears
	} {
		resp := putJSON(t, srv.URL+"/api/settings/models", c.body)
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != c.want {
			t.Errorf("PUT %v = %d (%s), want %d", c.body, resp.StatusCode, body, c.want)
		}
		if c.want == 422 && !strings.Contains(string(body), "GET /api/settings/models/available") {
			t.Errorf("422 message %q does not say where the choices are", body)
		}
	}
	for len(events) > 0 {
		<-events
	}

	// A model warning shows up on GET and is published.
	resp, data = postJSONBody(t, srv.URL+"/api/settings/models/warning", model.ModelWarning{
		Agent: "agy", Model: "gemini-3-retired", Fallback: "gemini-4-neon-high", TaskID: 7, Message: "agy does not offer it",
	})
	if resp.StatusCode != 200 {
		t.Fatalf("POST warning = %d: %s", resp.StatusCode, data)
	}
	if ev := <-events; ev.AvailableModels == nil || ev.AvailableModels.ModelWarning == nil {
		t.Fatalf("warning event = %+v", ev)
	}
	_, got = getAvailable(t, srv.URL)
	if w := got.ModelWarning; w == nil || w.Model != "gemini-3-retired" || w.TaskID != 7 || w.At.IsZero() {
		t.Fatalf("model_warning = %+v", got.ModelWarning)
	}

	// A bad warning is refused.
	if resp, _ := postJSONBody(t, srv.URL+"/api/settings/models/warning", model.ModelWarning{Agent: "gpt", Model: "x", Message: "y"}); resp.StatusCode != 422 {
		t.Fatalf("bad agent = %d, want 422", resp.StatusCode)
	}

	// Saving a model setting clears the warning; saving only an effort does not.
	resp = putJSON(t, srv.URL+"/api/settings/models", map[string]string{"plan_effort": "high"})
	resp.Body.Close()
	if _, got = getAvailable(t, srv.URL); got.ModelWarning == nil {
		t.Fatal("effort-only PUT cleared the warning")
	}
	resp = putJSON(t, srv.URL+"/api/settings/models", map[string]string{"agy_plan_model": "claude-sonnet-5-5-medium"})
	resp.Body.Close()
	if _, got = getAvailable(t, srv.URL); got.ModelWarning != nil {
		t.Fatalf("model PUT kept the warning: %+v", got.ModelWarning)
	}

	// The existing GET /api/settings/models still returns exactly its 9 keys.
	r2, _ := http.Get(srv.URL + "/api/settings/models")
	var keys map[string]any
	json.NewDecoder(r2.Body).Decode(&keys)
	r2.Body.Close()
	if len(keys) != 11 {
		t.Fatalf("GET /api/settings/models keys = %v", keys)
	}
}
