package runner

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"claudio/internal/model"
)

func TestDocumentKind(t *testing.T) {
	const spec, plan, other = model.DocumentKindSpec, model.DocumentKindPlan, model.DocumentKindOther
	review := ptr(17)
	for name, c := range map[string]struct {
		job  model.OrchestrateJob
		want string
	}{
		"no document":                 {model.OrchestrateJob{Summary: "Place new tasks"}, ""},
		"spec review":                 {model.OrchestrateJob{DocumentKind: spec, DocumentPath: "docs/superpowers/specs/a-design.md", ReviewID: review}, spec},
		"plan index review":           {model.OrchestrateJob{DocumentKind: plan, DocumentPath: "docs/x/README.md", ReviewID: review}, plan},
		"document review":             {model.OrchestrateJob{DocumentKind: other, DocumentPath: "docs/evaluation.md", ReviewID: review}, other},
		"document without a path":     {model.OrchestrateJob{DocumentKind: other, ReviewID: review}, other},
		"document among the plans":    {model.OrchestrateJob{DocumentKind: other, DocumentPath: "docs/superpowers/plans/README.md", ReviewID: review}, other},
		"document among the specs":    {model.OrchestrateJob{DocumentKind: other, DocumentPath: "docs/superpowers/specs/gaps.md", ReviewID: review}, other},
		"old server, spec":            {model.OrchestrateJob{DocumentPath: "docs/superpowers/specs/a-design.md", ReviewID: review}, spec},
		"old server, index":           {model.OrchestrateJob{DocumentPath: "docs/x/README.md", ReviewID: review}, plan},
		"orchestrate_app with a plan": {model.OrchestrateJob{DocumentPath: "docs/superpowers/plans/a.md"}, plan},
		"orchestrate_app":             {model.OrchestrateJob{DocumentPath: "docs/spec.md"}, spec},
	} {
		if got := documentKind(c.job); got != c.want {
			t.Errorf("%s: documentKind = %q, want %q", name, got, c.want)
		}
	}
}

// documentRun runs one pass over an approved document that has no file in the repo, with a fake
// clauto that answers payload, and returns the prompt it was given.
func documentRun(t *testing.T, job model.OrchestrateJob, payload string, review func(context.Context, int64) (model.Review, error)) (string, model.SuggestionsRequest, error) {
	t.Helper()
	bin := t.TempDir()
	fake := filepath.Join(bin, "clauto")
	script := "#!/bin/sh\ncat > " + bin + "/stdin\necho '{\"structured_output\":{\"summary\":\"ok\"," + payload + "}}'\n"
	if err := os.WriteFile(fake, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	req, err := (&Orchestrator{ClautoBin: fake, Review: review}).Run(context.Background(), t.TempDir(), model.AppGraph{App: "media-server"}, job)
	prompt, _ := os.ReadFile(filepath.Join(bin, "stdin"))
	return string(prompt), req, err
}

func evaluation(_ context.Context, id int64) (model.Review, error) {
	return model.Review{ID: id, Content: "# Apple TV\nBuild option B."}, nil
}

const (
	nothing  = `"new_tasks":[],"edges":[]`
	specTask = `"new_tasks":[{"client_id":"a","title":"Write the spec","prompt":"p","kind":"task","placement":{"mode":"independent","new_project_title":"Apple TV app","reason":"approved evaluation"}}],"edges":[]`
)

func TestDocumentPassReadsTheApprovedTextFromTheReview(t *testing.T) {
	for name, c := range map[string]struct{ path, heading string }{
		"missing file": {"docs/apple-tv-evaluation.md", "## Approved Document (review #17, published from docs/apple-tv-evaluation.md)\n# Apple TV\nBuild option B."},
		"no path":      {"", "## Approved Document (review #17)\n# Apple TV\nBuild option B."},
	} {
		t.Run(name, func(t *testing.T) {
			job := model.OrchestrateJob{ID: 1, App: "media-server", DocumentKind: model.DocumentKindOther, DocumentPath: c.path, ReviewID: ptr(17), Summary: "approved. Note:\noption B"}
			prompt, req, err := documentRun(t, job, specTask, evaluation)
			if err != nil || len(req.NewTasks) != 1 {
				t.Fatalf("Run: %+v %v", req, err)
			}
			for _, want := range []string{
				c.heading, "option B", "This job attaches an approved document that is neither a spec nor a plan",
				"The review id for get_review is 17.", "then place the oldest draft task that has no project",
			} {
				if !strings.Contains(prompt, want) {
					t.Errorf("prompt is missing %q", want)
				}
			}
			for _, not := range []string{"This job attaches an approved plan", "This job attaches an approved spec", "No spec is attached:"} {
				if strings.Contains(prompt, not) {
					t.Errorf("prompt says %q", not)
				}
			}
		})
	}
}

func TestDocumentPassResults(t *testing.T) {
	job := model.OrchestrateJob{ID: 1, App: "media-server", DocumentKind: model.DocumentKindOther, DocumentPath: "docs/guide.md", ReviewID: ptr(17)}
	if _, req, err := documentRun(t, job, nothing, evaluation); err != nil || len(req.NewTasks) != 0 {
		t.Errorf("a pass that creates nothing: %+v %v", req, err)
	}
	place := `"placement":{"mode":"independent","new_project_title":"Apple TV app","reason":"r"}`
	asSpec := `"project":{"title":"Apple TV app","spec_path":"docs/guide.md"},"new_tasks":[` +
		`{"client_id":"a","title":"Spec","prompt":"p","kind":"task",` + place + `},{"client_id":"d","title":"Deploy","prompt":"p","kind":"deploy",` + place + `}],` +
		`"edges":[{"from_kind":"task","from_client_id":"a","to_client_id":"d","reason":"last"}]`
	if _, _, err := documentRun(t, job, asSpec, evaluation); err == nil || !strings.Contains(err.Error(), "only for a spec") {
		t.Errorf("a document treated as a spec: %v", err)
	}
	gone := func(context.Context, int64) (model.Review, error) { return model.Review{}, errors.New("server down") }
	if prompt, _, err := documentRun(t, job, nothing, gone); err == nil || !strings.Contains(err.Error(), "review #17: server down") || prompt != "" {
		t.Errorf("an unreadable review: %v", err)
	}
}

func TestOrchestratorPromptFollowsUpOtherDocuments(t *testing.T) {
	for _, want := range []string{
		"## When the job attaches another approved document",
		"create one task that writes a spec from it",
		"get_review tool, passing the review id from the Job section and include_content true",
		"docs/superpowers/specs/<today>-<name>-design.md",
		"publish it with the create_review tool",
		"Put the approval note from the Trigger summary in the prompt, word for word",
		"Create nothing for the document, and say why in summary, when it needs no follow-up (a guide, a report, a record, a sample",
		"already does the work it calls for",
		"When it is unclear what should come next, or whether anything should, ask with ask_question",
	} {
		if !strings.Contains(orchestratorSystemPrompt, want) {
			t.Errorf("system prompt is missing %q", want)
		}
	}
	if !strings.Contains(orchestratorAgentFile, "For any other approved document decide what comes next") {
		t.Error("agy orchestrator agent does not say what to do with other documents")
	}
	for _, tool := range []string{"create_review", "get_review"} {
		if !strings.Contains(orchestratorDisallowedMCPTools, "mcp__claudio__"+tool) {
			t.Errorf("the orchestrator itself may call %s", tool)
		}
	}
}

// The whole path: approve a review published as content, and the runner's pass creates the
// spec-writing task, which runs without another approval.
func TestApprovedDocumentGetsItsSpecTask(t *testing.T) {
	st, ts := newTestAPI(t)
	tmp := t.TempDir()
	fake := filepath.Join(tmp, "clauto")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\ncat > "+tmp+"/stdin\necho '{\"structured_output\":{\"summary\":\"ok\","+specTask+"}}'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(tmp, "demo"), 0o755); err != nil {
		t.Fatal(err)
	}
	r, _, err := st.CreateReview(model.CreateReviewRequest{App: "demo", Title: "Apple TV", Summary: "s", Content: "# Apple TV\nBuild option B."})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.DecideReview(r.ID, model.ReviewDecision{Decision: model.ReviewDecisionApproved, Source: model.ReviewSourceIOS}, nil); err != nil {
		t.Fatal(err)
	}
	run := &Runner{Client: NewClient(ts.URL, ts.Client()), Orchestrator: &Orchestrator{ClautoBin: fake}, AppsDir: tmp, Machine: "pc", PollTimeoutS: 1}
	if err := run.Step(context.Background()); err != nil {
		t.Fatal(err)
	}
	run.WaitOrchestrator()
	job, err := st.OrchestrateJobForReview(r.ID)
	if err != nil || job.Status != model.OrchestrateDone {
		t.Fatalf("job: %+v %v", job, err)
	}
	if prompt, _ := os.ReadFile(filepath.Join(tmp, "stdin")); !strings.Contains(string(prompt), "Build option B.") {
		t.Error("the pass did not see the approved text")
	}
	g, err := st.AppGraph("demo")
	if err != nil {
		t.Fatal(err)
	}
	if len(g.Nodes) != 1 || g.Nodes[0].Task == nil || g.Nodes[0].Task.Status != model.TaskStatusQueued {
		t.Fatalf("graph: %+v", g.Nodes)
	}
}
