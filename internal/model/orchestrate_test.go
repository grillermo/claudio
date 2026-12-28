package model

import (
	"encoding/json"
	"testing"
	"time"
)

// The queue view (plan 8) and the old runner read these names.
func TestOrchestrateJobJSON(t *testing.T) {
	at := time.UnixMilli(1000)
	b, err := json.Marshal(OrchestrateJob{
		ID: 1, App: "claudio", Status: OrchestrateRunning, ClaimedBy: "pc",
		ClaimedAt: &at, LeaseUntil: &at, CreatedAt: at,
	})
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	if err := json.Unmarshal(b, &raw); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"id", "app", "project", "status", "claimed_by", "claimed_at", "lease_until", "created_at"} {
		if _, ok := raw[k]; !ok {
			t.Errorf("missing %q in %s", k, b)
		}
	}
	for _, k := range []string{"error", "finished_at", "document_path", "summary"} {
		if _, ok := raw[k]; ok {
			t.Errorf("%q should be omitted when empty: %s", k, b)
		}
	}

	b, _ = json.Marshal(OrchestrateQueue{Jobs: []OrchestrateJob{}, Load: AgentLoad{Running: 2, Orchestrating: true, Max: 4}})
	if string(b) != `{"jobs":[],"load":{"running":2,"forced":0,"orchestrating":true,"max":4}}` {
		t.Errorf("queue: %s", b)
	}
	b, _ = json.Marshal(Event{Type: "orchestrate.updated", OrchestrateJob: &OrchestrateJob{ID: 1}})
	raw = nil
	if err := json.Unmarshal(b, &raw); err != nil || raw["orchestrate_job"] == nil {
		t.Errorf("event: %s", b)
	}
}
