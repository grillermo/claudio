package proxy

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"claudio/internal/api"
	"claudio/internal/hub"
	"claudio/internal/model"
	"claudio/internal/store"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func newLoopHarness(t *testing.T, taskID *int64) (*store.Store, *mcp.ClientSession) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "proxy-loops.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	srv := httptest.NewServer((&api.Server{Store: st, Hub: hub.New(), MaxWait: 5 * time.Second}).Handler())
	t.Cleanup(srv.Close)

	c := &Client{
		BaseURL:    srv.URL,
		HTTP:       srv.Client(),
		MaxBackoff: 100 * time.Millisecond,
		Session:    model.Session{ID: "loop-sess", Machine: "pc", Cwd: "/c/server"},
		TaskID:     taskID,
	}
	server := mcp.NewServer(&mcp.Implementation{Name: "claudio", Version: "test"}, nil)
	Register(server, c, Options{PollEvery: time.Second, MaxBlock: 500 * time.Millisecond})

	ct, st2 := mcp.NewInMemoryTransports()
	ctx := context.Background()
	if _, err := server.Connect(ctx, st2, nil); err != nil {
		t.Fatal(err)
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "test"}, nil)
	sess, err := client.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sess.Close() })
	return st, sess
}

func TestAddLoopTaskRequiresLoopRunSession(t *testing.T) {
	_, sess := newLoopHarness(t, nil)
	res, err := sess.CallTool(context.Background(), &mcp.CallToolParams{
		Name: "add_loop_task",
		Arguments: map[string]any{
			"app": "readitsoon", "title": "Update", "prompt": "p",
			"subject": "readitsoon", "fingerprint": "rails@8.1.1",
		},
	})
	if err == nil && !res.IsError {
		t.Fatal("expected error without CLAUDIO_TASK_ID")
	}
}

func TestAddLoopTaskToolLifecycle(t *testing.T) {
	st, _ := newLoopHarness(t, nil)
	lp, err := st.CreateLoop(model.CreateLoopRequest{
		Name: "App updates", Trigger: model.LoopTriggerSchedule,
		Schedule:  &model.LoopSchedule{Kind: model.ScheduleDaily, Hour: 9, Minute: 0},
		App:       "server",
		Prompt:    "Check apps",
		TaskModel: "sonnet",
	})
	if err != nil {
		t.Fatal(err)
	}
	runRes, err := st.RunLoopNow(lp.Slug, model.RunLoopRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.ClaimTask(runRes.Task.ID, model.ClaimRequest{RunnerMachine: "pc", TmuxSession: "r1"}); err != nil {
		t.Fatal(err)
	}

	// Build a proxy connected to the same store/server with c.TaskID = &runRes.Task.ID.
	srv := httptest.NewServer((&api.Server{Store: st, Hub: hub.New(), MaxWait: 5 * time.Second}).Handler())
	t.Cleanup(srv.Close)
	c := &Client{
		BaseURL: srv.URL, HTTP: srv.Client(), MaxBackoff: 100 * time.Millisecond,
		Session: model.Session{ID: "run-sess", Machine: "pc", Cwd: "/c/server"},
		TaskID:  &runRes.Task.ID,
	}
	server := mcp.NewServer(&mcp.Implementation{Name: "claudio", Version: "test"}, nil)
	Register(server, c, Options{PollEvery: time.Second, MaxBlock: 500 * time.Millisecond})
	ct, st2 := mcp.NewInMemoryTransports()
	if _, err := server.Connect(context.Background(), st2, nil); err != nil {
		t.Fatal(err)
	}
	sess, err := mcp.NewClient(&mcp.Implementation{Name: "c", Version: "test"}, nil).Connect(context.Background(), ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sess.Close() })

	call := func(args map[string]any) AddLoopTaskOutput {
		t.Helper()
		res, err := sess.CallTool(context.Background(), &mcp.CallToolParams{Name: "add_loop_task", Arguments: args})
		if err != nil || res.IsError {
			t.Fatalf("add_loop_task failed: %v, %+v", err, res)
		}
		var out AddLoopTaskOutput
		b, _ := json.Marshal(res.StructuredContent)
		if err := json.Unmarshal(b, &out); err != nil {
			t.Fatal(err)
		}
		return out
	}

	// 1. created
	out1 := call(map[string]any{
		"app": "readitsoon", "title": "Update readitsoon", "prompt": "Update rails",
		"deploy_prompt": "Deploy readitsoon", "subject": "readitsoon", "fingerprint": "rails@8.1.1",
	})
	if out1.Result != model.AddLoopTaskCreated || out1.TaskID == nil || out1.DeployTaskID == nil {
		t.Fatalf("out1 = %+v", out1)
	}

	// 2. exists (same fingerprint)
	out2 := call(map[string]any{
		"app": "readitsoon", "title": "Update readitsoon", "prompt": "Update rails",
		"subject": "readitsoon", "fingerprint": "rails@8.1.1",
	})
	if out2.Result != model.AddLoopTaskExists {
		t.Fatalf("out2 = %+v", out2)
	}

	// 3. updated (different fingerprint while unstarted)
	out3 := call(map[string]any{
		"app": "readitsoon", "title": "Update readitsoon", "prompt": "Update rails 8.1.2",
		"deploy_prompt": "Deploy 8.1.2", "subject": "readitsoon", "fingerprint": "rails@8.1.2",
	})
	if out3.Result != model.AddLoopTaskUpdated {
		t.Fatalf("out3 = %+v", out3)
	}
}
