package proxy

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// orchestrate_app is the tool; orchestrate_project is its old name, which skills and prompts
// written before M8 still call. Both must queue the same job and return both app names.
func TestOrchestrateAppAndItsOldName(t *testing.T) {
	h := newHarness(t, Options{PollEvery: time.Second, MaxBlock: 500 * time.Millisecond})
	for tool, arg := range map[string]string{"orchestrate_app": "app", "orchestrate_project": "project"} {
		t.Run(tool, func(t *testing.T) {
			res, err := h.session.CallTool(context.Background(), &mcp.CallToolParams{
				Name:      tool,
				Arguments: map[string]any{arg: "claudio", "document_path": "docs/plan.md", "summary": "plan ready"},
			})
			if err != nil || res.IsError {
				t.Fatalf("%s failed: %v, %+v", tool, err, res)
			}
			var out struct {
				Job struct {
					ID           int64  `json:"id"`
					App          string `json:"app"`
					Project      string `json:"project"`
					DocumentPath string `json:"document_path"`
					Summary      string `json:"summary"`
				} `json:"job"`
			}
			b, _ := json.Marshal(res.StructuredContent)
			if err := json.Unmarshal(b, &out); err != nil {
				t.Fatal(err)
			}
			j := out.Job
			if j.ID == 0 || j.App != "claudio" || j.Project != "claudio" || j.DocumentPath != "docs/plan.md" || j.Summary != "plan ready" {
				t.Fatalf("unexpected job: %s", b)
			}

			res, err = h.session.CallTool(context.Background(), &mcp.CallToolParams{
				Name: tool, Arguments: map[string]any{arg: ""},
			})
			if err == nil && !res.IsError {
				t.Fatalf("%s accepted an empty %s", tool, arg)
			}
		})
	}
}
