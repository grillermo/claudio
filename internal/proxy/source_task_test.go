package proxy

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"claudio/internal/model"
)

// Work that an agent queues from a task's session names that task; outside a task it names none.
func TestQueueToolsNameTheSessionsTask(t *testing.T) {
	id := int64(41)
	for name, c := range map[string]struct {
		taskID *int64
		want   any
	}{"in a task": {&id, float64(41)}, "outside": {nil, nil}} {
		t.Run(name, func(t *testing.T) {
			sent := map[string]map[string]any{}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				raw, _ := io.ReadAll(r.Body)
				var body map[string]any
				_ = json.Unmarshal(raw, &body)
				sent[r.URL.Path] = body
				_ = json.NewEncoder(w).Encode(map[string]any{"id": 7, "app": "claudio", "status": "queued"})
			}))
			defer srv.Close()
			cl := &Client{BaseURL: srv.URL, HTTP: srv.Client(), Session: model.Session{Machine: "pc", Cwd: "/c/claudio"}, TaskID: c.taskID}
			server := mcp.NewServer(&mcp.Implementation{Name: "claudio", Version: "test"}, nil)
			Register(server, cl, Options{})
			ct, st := mcp.NewInMemoryTransports()
			ctx := context.Background()
			if _, err := server.Connect(ctx, st, nil); err != nil {
				t.Fatal(err)
			}
			sess, err := mcp.NewClient(&mcp.Implementation{Name: "c", Version: "test"}, nil).Connect(ctx, ct, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer sess.Close()
			for tool, args := range map[string]map[string]any{
				"add_to_queue":    {"app": "claudio", "title": "T", "prompt": "p"},
				"orchestrate_app": {"app": "claudio", "summary": "Plan it"},
			} {
				if res, err := sess.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: args}); err != nil || res.IsError {
					t.Fatalf("%s: %+v, %v", tool, res, err)
				}
			}
			for _, path := range []string{"/api/tasks", "/api/apps/claudio/orchestrate"} {
				body, ok := sent[path]
				if !ok || body["source_task_id"] != c.want {
					t.Errorf("%s: body %v, want source_task_id %v", path, body, c.want)
				}
			}
		})
	}
}
