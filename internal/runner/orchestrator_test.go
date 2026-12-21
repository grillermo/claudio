package runner

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"claudio/internal/model"
)

func TestParseOrchestratorOutputStripsCswapBannerAndEnvelope(t *testing.T) {
	raw := `Switching to account test@example.com (claude-max)...
{"type":"result","subtype":"success","structured_output":{"summary":"Split into 2 tasks","new_tasks":[{"client_id":"be","title":"Backend","repo":"claudio","seam":"api","estimated_context_pct":30,"standalone_value":"API compiles","prompt":"Build API"},{"client_id":"fe","title":"Frontend","repo":"claudio","seam":"ui","estimated_context_pct":25,"standalone_value":"UI builds","prompt":"Build UI"}],"edges":[{"from_kind":"task","from_client_id":"be","to_client_id":"fe","reason":"UI calls API"}],"titles":{"5":"Short title"}}}`

	req, err := ParseOrchestratorOutput(raw, 12)
	if err != nil {
		t.Fatalf("ParseOrchestratorOutput: %v", err)
	}
	if req.JobID != 12 || len(req.NewTasks) != 2 || len(req.Edges) != 1 || req.Titles[5] != "Short title" {
		t.Fatalf("unexpected suggestions: %+v", req)
	}
	if req.NewTasks[0].ClientID != "be" || req.Edges[0].ToClientID != "fe" {
		t.Fatalf("unexpected task/edge fields: %+v", req)
	}
}

func TestInvokeOrchestratorWithFakeClauto(t *testing.T) {
	tmp := t.TempDir()
	fake := filepath.Join(tmp, "clauto")
	script := `#!/bin/sh
echo "cswap banner: active account test@example.com"
echo '{"structured_output":{"summary":"ok","new_tasks":[{"client_id":"a","title":"Task A","prompt":"Do A"}],"edges":[]}}'
`
	os.WriteFile(fake, []byte(script), 0755)

	o := &Orchestrator{ClautoBin: fake, Model: "sonnet"}
	g := model.ProjectGraph{Project: "claudio"}
	job := model.OrchestrateJob{ID: 4, Project: "claudio"}
	req, err := o.Run(context.Background(), tmp, g, job)
	if err != nil {
		t.Fatalf("Orchestrator.Run: %v", err)
	}
	if req.JobID != 4 || len(req.NewTasks) != 1 || req.NewTasks[0].Title != "Task A" {
		t.Fatalf("got %+v", req)
	}
}
